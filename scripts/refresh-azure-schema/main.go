// Command refresh-azure-schema rewrites the committed Log Analytics table
// schema and the golden query-response fixtures from MicrosoftDocs.
//
// The pages live at
// https://github.com/MicrosoftDocs/azure-monitor-docs/tree/main/articles/azure-monitor/reference/tables
// A workspace's own columns, including custom ones, come from
// `az monitor log-analytics workspace get-schema`.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// tables are the workspace tables Healbot's schema check covers.
var tables = []string{
	"AppExceptions",
	"AppRequests",
	"AppDependencies",
	"AppTraces",
	"AppMetrics",
	"AppAvailabilityResults",
	"ContainerLogV2",
	"AppServiceConsoleLogs",
	"ContainerAppConsoleLogs",
	"ContainerAppSystemLogs",
	"AzureActivity",
}

const docsRaw = "https://raw.githubusercontent.com/MicrosoftDocs/azure-monitor-docs/main/articles/azure-monitor/reference/tables/"

func main() {
	dir := flag.String("dir", "testdata/schema", "directory for azure-monitor-tables.json and fixtures/")
	flag.Parse()
	root, err := moduleRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	outDir := *dir
	if !filepath.IsAbs(outDir) {
		outDir = filepath.Join(root, outDir)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	catalog := catalogFile{
		Source:    "https://github.com/MicrosoftDocs/azure-monitor-docs/tree/main/articles/azure-monitor/reference/tables",
		Retrieved: time.Now().UTC().Format("2006-01-02"),
		Refresh:   "go run ./scripts/refresh-azure-schema",
		Tables:    map[string]tableDoc{},
	}
	for _, name := range tables {
		doc, err := fetchTable(client, name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
			os.Exit(1)
		}
		catalog.Tables[name] = doc
		fmt.Printf("%s: %d columns\n", name, len(doc.Columns))
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := writeJSON(filepath.Join(outDir, "azure-monitor-tables.json"), catalog); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fixDir := filepath.Join(outDir, "fixtures")
	if err := os.MkdirAll(fixDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, name := range tables {
		body := buildFixture(name, catalog.Tables[name])
		if err := writeJSON(filepath.Join(fixDir, name+".json"), body); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

type catalogFile struct {
	Source    string              `json:"source"`
	Retrieved string              `json:"retrieved"`
	Refresh   string              `json:"refresh"`
	Tables    map[string]tableDoc `json:"tables"`
}

type tableDoc struct {
	Source     string            `json:"source"`
	Learn      string            `json:"learn"`
	Attributes map[string]string `json:"attributes,omitempty"`
	Columns    []columnDoc       `json:"columns"`
}

type columnDoc struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
}

type queryFixture struct {
	Tables []fixtureTable `json:"tables"`
}

type fixtureTable struct {
	Name    string       `json:"name"`
	Columns []fixtureCol `json:"columns"`
	Rows    [][]any      `json:"rows"`
}

type fixtureCol struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

func fetchTable(client *http.Client, name string) (tableDoc, error) {
	slug := strings.ToLower(name)
	rawURL := docsRaw + slug + ".md"
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return tableDoc{}, err
	}
	req.Header.Set("User-Agent", "healbot-schema-refresh")
	resp, err := client.Do(req)
	if err != nil {
		return tableDoc{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return tableDoc{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return tableDoc{}, fmt.Errorf("%s: %s", rawURL, resp.Status)
	}
	attrs, cols, err := parseMarkdown(string(body))
	if err != nil {
		return tableDoc{}, fmt.Errorf("%s: %w", name, err)
	}
	return tableDoc{
		Source:     rawURL,
		Learn:      "https://learn.microsoft.com/azure/azure-monitor/reference/tables/" + slug,
		Attributes: attrs,
		Columns:    cols,
	}, nil
}

func parseMarkdown(md string) (map[string]string, []columnDoc, error) {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	attrs := map[string]string{}
	var cols []columnDoc
	section := ""
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "## ") {
			switch {
			case strings.Contains(strings.ToLower(trim), "table attributes"):
				section = "attrs"
			case strings.Contains(strings.ToLower(trim), "columns"):
				section = "columns"
			default:
				section = ""
			}
			continue
		}
		cells := splitRow(trim)
		if len(cells) < 2 || isSeparator(cells) || isHeader(cells) {
			continue
		}
		switch section {
		case "attrs":
			attrs[cells[0]] = cells[1]
		case "columns":
			if cells[0] == "" || cells[1] == "" {
				continue
			}
			desc := ""
			if len(cells) > 2 {
				desc = cells[2]
			}
			cols = append(cols, columnDoc{Name: cells[0], Type: cells[1], Description: desc})
		}
	}
	if len(cols) == 0 {
		return nil, nil, fmt.Errorf("no columns table found")
	}
	return attrs, cols, nil
}

func splitRow(line string) []string {
	if !strings.HasPrefix(line, "|") {
		return nil
	}
	line = strings.Trim(line, "|")
	parts := strings.Split(line, "|")
	out := make([]string, len(parts))
	for i, p := range parts {
		p = strings.TrimSpace(p)
		p = strings.ReplaceAll(p, "**", "")
		out[i] = p
	}
	return out
}

func isSeparator(cells []string) bool {
	dashed := false
	for _, c := range cells {
		if c == "" {
			continue
		}
		if strings.Trim(c, "-: ") == "" {
			dashed = true
			continue
		}
		return false
	}
	return dashed
}

func isHeader(cells []string) bool {
	return strings.EqualFold(cells[0], "column") || strings.EqualFold(cells[0], "attribute")
}

func buildFixture(table string, doc tableDoc) queryFixture {
	cols := make([]fixtureCol, len(doc.Columns))
	row := make([]any, len(doc.Columns))
	for i, c := range doc.Columns {
		cols[i] = fixtureCol{Name: c.Name, Type: c.Type}
		row[i] = sampleValue(table, c.Name, c.Type)
	}
	return queryFixture{Tables: []fixtureTable{{
		Name:    "PrimaryResult",
		Columns: cols,
		Rows:    [][]any{row},
	}}}
}

func sampleValue(table, name, typ string) any {
	switch strings.ToLower(typ) {
	case "datetime":
		return "2026-11-13T14:02:01.123Z"
	case "bool":
		return true
	case "int", "long":
		return 1
	case "real", "decimal", "float":
		return 1.5
	case "timespan":
		return "00:00:01.5000000"
	case "guid":
		return "11111111-1111-1111-1111-111111111111"
	case "dynamic":
		return sampleDynamic(table, name)
	default:
		return sampleString(table, name)
	}
}

func sampleString(table, name string) string {
	switch name {
	case "ProblemId", "ExceptionType", "OuterType", "InnermostType":
		return "System.NullReferenceException"
	case "OuterMessage", "Message", "InnermostMessage", "Log", "ResultDescription":
		return "Object reference not set to an instance of an object."
	case "OperationName":
		return "POST /v1/orders"
	case "ResourceId":
		return "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/example-rg/providers/Microsoft.Web/sites/example-api"
	case "_ResourceId":
		return "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/example-rg/providers/microsoft.insights/components/example-ai"
	case "Type":
		return table
	default:
		return "example"
	}
}

func sampleDynamic(table, name string) any {
	if name == "Details" {
		return []any{map[string]any{
			"outerId":  "0",
			"message":  "Object reference not set to an instance of an object.",
			"type":     "System.NullReferenceException",
			"id":       "0",
			"rawStack": "at OrderService.Place(Order.cs:42)",
			"parsedStack": []any{map[string]any{
				"assembly": "example",
				"method":   "OrderService.Place",
				"level":    0,
				"line":     42,
			}},
		}}
	}
	if name == "Properties" && strings.HasPrefix(table, "App") {
		return map[string]any{
			"ResourceId": "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/example-rg/providers/Microsoft.Web/sites/example-api",
		}
	}
	return map[string]any{"source": "healbot-fixture"}
}

func writeJSON(path string, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found from %s", dir)
		}
		dir = parent
	}
}
