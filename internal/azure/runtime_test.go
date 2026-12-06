package azure

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/larryjoelane/healbot/internal/model"
	"github.com/larryjoelane/healbot/internal/platform"
)

type staticCred struct{}

func (staticCred) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "test-token", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) Do(req *http.Request) (*http.Response, error) { return f(req) }

func jsonResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func TestRestartAndDeploymentsUseARM(t *testing.T) {
	const id = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Web/sites/example-api"
	var paths []string
	opts := &arm.ClientOptions{}
	opts.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		paths = append(paths, req.Method+" "+req.URL.Path)
		if !strings.HasPrefix(req.Header.Get("Authorization"), "Bearer ") {
			t.Errorf("missing bearer token on %s", req.URL.Path)
		}
		switch {
		case strings.HasSuffix(req.URL.Path, "/restart"):
			return jsonResponse(req, 200, ""), nil
		case strings.HasSuffix(req.URL.Path, "/slotsswap"):
			return jsonResponse(req, 200, `{}`), nil
		case strings.HasSuffix(req.URL.Path, "/deployments"):
			return jsonResponse(req, 200, `{"value":[{"name":"v1.4.2","properties":{"active":true,"startTime":"2026-11-13T13:50:00Z"}}]}`), nil
		default:
			t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
			return jsonResponse(req, 500, `{}`), nil
		}
	})
	rt, err := NewRuntime("sub", staticCred{}, "", opts)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := rt.Restart(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := rt.SwapSlot(ctx, id, "staging"); err != nil {
		t.Fatal(err)
	}
	deps, err := rt.ListChanges(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 1 || deps[0].Name != "v1.4.2" || !deps[0].Active {
		t.Fatalf("%+v", deps)
	}
	joined := strings.Join(paths, "\n")
	for _, want := range []string{"/restart", "/slotsswap", "/deployments"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %s", want, joined)
		}
	}
}

func TestQuerySignals(t *testing.T) {
	opts := &arm.ClientOptions{}
	opts.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if !strings.Contains(req.URL.Path, "/query") {
			t.Fatalf("path %s", req.URL.Path)
		}
		return jsonResponse(req, 200, `{
		  "tables": [{
		    "name": "PrimaryResult",
		    "columns": [
		      {"name": "TimeGenerated", "type": "datetime"},
		      {"name": "ProblemId", "type": "string"},
		      {"name": "OuterMessage", "type": "string"},
		      {"name": "OperationName", "type": "string"},
		      {"name": "ResourceId", "type": "string"},
		      {"name": "Details", "type": "dynamic"}
		    ],
		    "rows": [[
		      "2026-11-13T14:02:01.123Z",
		      "System.NullReferenceException",
		      "Object reference not set",
		      "POST /v1/orders",
		      "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Web/sites/example-api",
		      [{"rawStack":"at OrderService.Place(Order.cs:42)"}]
		    ]]
		  }]
		}`), nil
	})
	rt, err := NewRuntime("sub", staticCred{}, "workspace-1", opts)
	if err != nil {
		t.Fatal(err)
	}
	sigs, err := rt.QuerySignals(context.Background(), "AppExceptions | take 1", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(sigs) != 1 || sigs[0].ExceptionType != "System.NullReferenceException" || sigs[0].ResourceName != "example-api" {
		t.Fatalf("%+v", sigs)
	}
	if sigs[0].ResourceType != model.TypeWebSite || sigs[0].Operation != "POST /v1/orders" {
		t.Fatalf("%+v", sigs[0])
	}
	if !strings.Contains(sigs[0].StackTrace, "rawStack") || strings.Contains(sigs[0].StackTrace, "map[") {
		t.Fatalf("details %q", sigs[0].StackTrace)
	}
	if sigs[0].OccurredAt.IsZero() {
		t.Fatal("TimeGenerated was not parsed")
	}
}

func TestFormatCellRendersDynamicAsJSON(t *testing.T) {
	value := []any{map[string]any{"rawStack": "at OrderService.Place"}}
	got := formatCell(value)
	if !json.Valid([]byte(got)) || strings.Contains(got, "map[") {
		t.Fatalf("dynamic cell %q", got)
	}
	legacy := fmt.Sprint(value)
	if !strings.Contains(legacy, "map[") {
		t.Fatalf("fmt.Sprint form changed: %q", legacy)
	}
	if formatCell("  hello ") != "hello" || formatCell(nil) != "" {
		t.Fatal(formatCell("  hello "), formatCell(nil))
	}
}

func TestQuerySignalsUsesLookback(t *testing.T) {
	var body []byte
	opts := &arm.ClientOptions{}
	opts.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		var err error
		body, err = io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		return jsonResponse(req, 200, `{"tables":[]}`), nil
	})
	rt, err := NewRuntime("sub", staticCred{}, "workspace-1", opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.QuerySignals(context.Background(), "AppExceptions | take 1", 45*time.Minute); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Timespan string `json:"timespan"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err, string(body))
	}
	start, end, err := parseTimespan(decoded.Timespan)
	if err != nil {
		t.Fatal(err, decoded.Timespan)
	}
	if delta := end.Sub(start); delta < 45*time.Minute-time.Second || delta > 45*time.Minute+time.Second {
		t.Fatalf("timespan %s delta %s", decoded.Timespan, delta)
	}
	body = nil
	if _, err := rt.QuerySignals(context.Background(), "AppExceptions | take 1", 0); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	start, end, err = parseTimespan(decoded.Timespan)
	if err != nil {
		t.Fatal(err)
	}
	if delta := end.Sub(start); delta < platform.DefaultQueryLookback-time.Second || delta > platform.DefaultQueryLookback+time.Second {
		t.Fatalf("default timespan %s delta %s", decoded.Timespan, delta)
	}
}

func parseTimespan(v string) (time.Time, time.Time, error) {
	parts := strings.Split(v, "/")
	if len(parts) != 2 {
		return time.Time{}, time.Time{}, fmt.Errorf("timespan %q", v)
	}
	start, err := time.Parse(time.RFC3339, parts[0])
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	end, err := time.Parse(time.RFC3339, parts[1])
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return start, end, nil
}

func TestQuerySignalsSchemaFixtures(t *testing.T) {
	cat := mustCatalog(t)
	dir := filepath.Join("..", "..", "testdata", "schema", "fixtures")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		table := strings.TrimSuffix(entry.Name(), ".json")
		seen[table] = true
		doc, ok := cat.Tables[table]
		if !ok {
			t.Errorf("fixture %s has no schema table", table)
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var decoded struct {
			Tables []struct {
				Columns []struct {
					Name string `json:"name"`
					Type string `json:"type"`
				} `json:"columns"`
				Rows [][]any `json:"rows"`
			} `json:"tables"`
		}
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		if len(decoded.Tables) != 1 || len(decoded.Tables[0].Rows) != 1 {
			t.Fatalf("%s shape", table)
		}
		cols := decoded.Tables[0].Columns
		row := decoded.Tables[0].Rows[0]
		if len(cols) != len(doc.Columns) || len(row) != len(cols) {
			t.Fatalf("%s columns fixture=%d schema=%d", table, len(cols), len(doc.Columns))
		}
		for i, col := range cols {
			if col.Name != doc.Columns[i].Name || col.Type != doc.Columns[i].Type {
				t.Fatalf("%s column %d fixture=%s %s schema=%s %s", table, i, col.Name, col.Type, doc.Columns[i].Name, doc.Columns[i].Type)
			}
			if strings.EqualFold(col.Type, "dynamic") {
				switch row[i].(type) {
				case map[string]any, []any:
				default:
					t.Fatalf("%s.%s dynamic value is %T, want object or array", table, col.Name, row[i])
				}
			}
		}
		opts := &arm.ClientOptions{}
		opts.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
			if !strings.Contains(req.URL.Path, "/workspaces/workspace-1/query") {
				t.Errorf("%s path %s", table, req.URL.Path)
			}
			return jsonResponse(req, 200, string(raw)), nil
		})
		rt, err := NewRuntime("sub", staticCred{}, "workspace-1", opts)
		if err != nil {
			t.Fatal(err)
		}
		sigs, err := rt.QuerySignals(context.Background(), table+" | take 1", 15*time.Minute)
		if err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if len(sigs) != 1 {
			t.Fatalf("%s signals %+v", table, sigs)
		}
		if sigs[0].OccurredAt.IsZero() {
			t.Fatalf("%s TimeGenerated was not parsed", table)
		}
		switch table {
		case "AppExceptions":
			if sigs[0].ExceptionType != "System.NullReferenceException" || sigs[0].Operation != "POST /v1/orders" {
				t.Fatalf("%+v", sigs[0])
			}
			if !strings.Contains(sigs[0].Message, "Object reference not set") {
				t.Fatal(sigs[0].Message)
			}
			if !json.Valid([]byte(sigs[0].StackTrace)) || !strings.Contains(sigs[0].StackTrace, "rawStack") || strings.Contains(sigs[0].StackTrace, "map[") {
				t.Fatalf("details %s", sigs[0].StackTrace)
			}
			if !strings.Contains(sigs[0].ResourceID, "microsoft.insights/components/example-ai") {
				t.Fatalf("resource %s", sigs[0].ResourceID)
			}
		case "AzureActivity":
			if !strings.Contains(sigs[0].ResourceID, "Microsoft.Web/sites/example-api") {
				t.Fatalf("activity resource %s", sigs[0].ResourceID)
			}
			if sigs[0].ResourceType != model.TypeWebSite {
				t.Fatal(sigs[0].ResourceType)
			}
		}
	}
	for _, name := range requiredSchemaTables {
		if !seen[name] {
			t.Errorf("missing fixture for %s", name)
		}
	}
}

func TestWebHealthRequiresProbe(t *testing.T) {
	opts := &arm.ClientOptions{}
	opts.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("health must not call ARM for a web app, got %s", req.URL.Path)
		return nil, nil
	})
	rt, err := NewRuntime("sub", staticCred{}, "", opts)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.Health(context.Background(), "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Web/sites/example-api")
	if err == nil || !strings.Contains(err.Error(), "health_url") {
		t.Fatal(err)
	}
}
