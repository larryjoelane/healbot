package azure

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/larryjoelane/healbot/internal/config"
	"gopkg.in/yaml.v3"
)

// requiredSchemaTables are the workspace tables the offline check covers.
var requiredSchemaTables = []string{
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

// classicPollerKQL is the query the shipped configs used before the workspace
// names. It has to keep failing this check.
const classicPollerKQL = `exceptions
| where timestamp > ago(15m)
| extend ResourceId = tostring(customDimensions["ResourceId"])
| project timestamp, problemId, outerMessage, operation_Name, ResourceId, details
| take 200`

func TestSchemaFileCoversHealbotTables(t *testing.T) {
	cat := mustCatalog(t)
	if cat.Source == "" || cat.Refresh == "" {
		t.Fatalf("schema is missing source metadata: %+v", cat.Source)
	}
	for _, name := range requiredSchemaTables {
		doc, ok := cat.Tables[name]
		if !ok || len(doc.Columns) == 0 {
			t.Errorf("schema is missing %s", name)
			continue
		}
		if doc.Learn == "" || doc.Source == "" {
			t.Errorf("%s is missing its doc links", name)
		}
		seen := map[string]bool{}
		for _, col := range doc.Columns {
			if col.Name == "" || col.Type == "" {
				t.Errorf("%s has an empty column: %+v", name, col)
			}
			if seen[col.Name] {
				t.Errorf("%s column %s is duplicated", name, col.Name)
			}
			seen[col.Name] = true
		}
	}
	exceptions := cat.Tables["AppExceptions"]
	for _, name := range []string{"TimeGenerated", "ProblemId", "OuterMessage", "OperationName", "_ResourceId", "Details"} {
		if !hasColumn(exceptions, name) {
			t.Errorf("AppExceptions is missing %s", name)
		}
	}
	if hasColumn(exceptions, "ResourceId") {
		t.Fatal("AppExceptions gained a ResourceId column; the poller alias needs another look")
	}
	for _, col := range exceptions.Columns {
		if col.Name == "Details" && col.Type != "dynamic" {
			t.Fatalf("Details type %s", col.Type)
		}
	}
}

func TestClassicApplicationInsightsQueryIsRejected(t *testing.T) {
	problems := schemaProblems(mustCatalog(t), classicPollerKQL)
	t.Logf("classic query problems:\n%s", strings.Join(problems, "\n"))
	if len(problems) == 0 {
		t.Fatal("classic Application Insights query matched the workspace schema")
	}
	joined := strings.Join(problems, "\n")
	for _, want := range []string{
		`unknown table "exceptions"`,
		"AppExceptions",
		`unknown column "timestamp"`,
		"TimeGenerated",
		`unknown column "customDimensions"`,
		"Properties",
		`unknown column "problemId"`,
		"ProblemId",
		`unknown column "outerMessage"`,
		`unknown column "operation_Name"`,
		"OperationName",
		`unknown column "details"`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("problems missing %s", want)
		}
	}
	if strings.Contains(joined, `unknown column "ResourceId"`) {
		t.Fatal("extend alias ResourceId was treated as a source column")
	}
	if strings.Contains(joined, `unknown column "tostring"`) || strings.Contains(joined, `unknown column "ago"`) {
		t.Fatal(joined)
	}
}

func TestShippedPollerQueriesMatchWorkspaceSchema(t *testing.T) {
	cat := mustCatalog(t)
	root := filepath.Join("..", "..")
	matches, err := filepath.Glob(filepath.Join(root, "config*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) < 2 {
		t.Fatalf("config files: %v", matches)
	}
	queries := map[string]string{
		"config.Demo": config.Demo().Poller.KQL,
	}
	for _, path := range matches {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Poller struct {
				KQL string `yaml:"kql"`
			} `yaml:"poller"`
		}
		if err := yaml.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		kql := strings.TrimSpace(doc.Poller.KQL)
		if kql == "" {
			t.Errorf("%s has no poller.kql", path)
			continue
		}
		queries[filepath.Base(path)] = kql
		if kql != strings.TrimSpace(config.DefaultPollerKQL) {
			t.Errorf("%s poller.kql drifted from config.DefaultPollerKQL:\n%s", path, kql)
		}
	}
	if strings.TrimSpace(queries["config.Demo"]) != strings.TrimSpace(config.DefaultPollerKQL) {
		t.Fatal("Demo() poller query drifted")
	}
	for name, kql := range queries {
		problems := schemaProblems(cat, kql)
		if len(problems) != 0 {
			t.Errorf("%s\n%s", name, strings.Join(problems, "\n"))
		}
	}
}

func TestKQLTokenizerIgnoresCommentsStringsAndAliases(t *testing.T) {
	cat := mustCatalog(t)
	ok := "AppExceptions // exceptions\n| where TimeGenerated > ago(15m) and Message has \"timestamp\"\n| project TimeGenerated, ProblemId, ResourceId=_ResourceId, Details\n| take 10"
	if problems := schemaProblems(cat, ok); len(problems) != 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
	bad := "AppExceptions | project NotAColumn"
	problems := schemaProblems(cat, bad)
	if len(problems) != 1 || !strings.Contains(problems[0], "NotAColumn") {
		t.Fatal(problems)
	}
	joined := "AppExceptions | join kind=inner AppRequests on OperationId | project TimeGenerated, Name"
	if problems := schemaProblems(cat, joined); len(problems) != 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
	missing := "AppExceptions | join kind=inner AppRequests on NotAColumn"
	problems = schemaProblems(cat, missing)
	if len(problems) != 1 || !strings.Contains(problems[0], "NotAColumn") || strings.Contains(strings.Join(problems, "\n"), "AppRequests") {
		t.Fatal(problems)
	}
}

func mustCatalog(t *testing.T) catalog {
	t.Helper()
	cat, err := loadCatalog(filepath.Join("..", "..", "testdata", "schema", "azure-monitor-tables.json"))
	if err != nil {
		t.Fatal(err)
	}
	return cat
}
