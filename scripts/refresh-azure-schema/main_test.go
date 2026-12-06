package main

import "testing"

func TestParseMarkdownColumns(t *testing.T) {
	const md = `
## Table attributes

|Attribute|Value|
|---|---|
|**Resource types**|microsoft.insights/components|
|**Ingestion API** support|No|

## Columns

| Column | Type | Description |
|---|---|---|
| TimeGenerated | datetime | When it happened. |
| Details | dynamic | Details of the exception. |
| _ResourceId | string | The resource |
`
	attrs, cols, err := parseMarkdown(md)
	if err != nil {
		t.Fatal(err)
	}
	if attrs["Resource types"] != "microsoft.insights/components" {
		t.Fatalf("attributes %+v", attrs)
	}
	if attrs["Ingestion API support"] != "No" {
		t.Fatalf("ingestion attribute %+v", attrs)
	}
	if len(cols) != 3 || cols[0].Name != "TimeGenerated" || cols[0].Type != "datetime" {
		t.Fatalf("%+v", cols)
	}
	if cols[1].Name != "Details" || cols[1].Type != "dynamic" || cols[2].Name != "_ResourceId" {
		t.Fatalf("%+v", cols)
	}
}
