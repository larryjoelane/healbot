# Log Analytics schema

Healbot reads a Log Analytics workspace through `azlogs.QueryWorkspace`. It does not call the Application Insights query API. A workspace query has to use the workspace table and column names. The classic names (`exceptions`, `timestamp`, `problemId`, `customDimensions`, `operation_Name`) still run in the Application Insights Logs blade, and they fail with "failed to resolve table or column" in the workspace.

Microsoft's [classic to workspace migration](https://learn.microsoft.com/en-us/previous-versions/azure/azure-monitor/app/convert-classic-resource) says the new names are required when you query from the Log Analytics workspace. [Query scope](https://learn.microsoft.com/azure/azure-monitor/logs/scope) is the same distinction: the workspace uses `TimeGenerated`. The field mapping for each telemetry type is in the [data model](https://learn.microsoft.com/azure/azure-monitor/app/data-model-complete).

The shipped poller query is:

```kql
AppExceptions
| where TimeGenerated > ago(15m)
| project TimeGenerated, ProblemId, OuterMessage, OperationName, ResourceId=_ResourceId, Details
| take 200
```

`poller.lookback` is the Query API timespan. The default is 15 minutes, which is also the `ago()` filter in that query. The `ago()` clause is part of `poller.kql` and is not rewritten; if you change `lookback`, change the `ago()` window to match. The narrower of the two is what you get back.

A failed poll is logged and kept on the poller. `GET /v1/control/status` returns it as `poller.last_error`. The first time a given error text appears, it is also an audit event `poller.failed`. The same text on the next tick does not append another audit row. The process keeps serving. The next successful poll clears the error.

`_ResourceId` on `AppExceptions` is the Application Insights component, not the App Service or Container App. The poller aliases it to `ResourceId`. Until the application resource id is available another way, for example in `Properties`, a poller incident stays at tier 1.

`Details` is a dynamic column. Healbot keeps it as JSON so the stack trace stays readable.

## Checked in CI

`testdata/schema/azure-monitor-tables.json` holds the columns and types for the tables below. `testdata/schema/fixtures/` holds one Log Analytics query response per table (`tables[].columns[].name` and `type`, plus `rows`), including dynamic values as JSON. `go test ./...` loads every shipped `poller.kql` and fails if a table or column is not in the schema, then parses each fixture through the same client the poller uses. That job needs no Azure credentials and no Docker.

The App* tables and ContainerLogV2 are marked ingestion-API unsupported in those docs, so a workspace cannot be seeded by posting rows at the Logs Ingestion API. The fixtures in this repo are the offline stand-in.

Refresh the files from the published docs:

```bash
go run ./scripts/refresh-azure-schema
```

The script reads the markdown under [MicrosoftDocs/azure-monitor-docs](https://github.com/MicrosoftDocs/azure-monitor-docs/tree/main/articles/azure-monitor/reference/tables). A workspace you own, including its custom columns, is the other source of truth:

```bash
az monitor log-analytics workspace get-schema \
  --resource-group RG --workspace-name NAME -o json
```

Command reference: [az monitor log-analytics workspace get-schema](https://learn.microsoft.com/cli/azure/monitor/log-analytics/workspace#az-monitor-log-analytics-workspace-get-schema).

## Tables

| Table | Used for | Reference |
| --- | --- | --- |
| AppExceptions | Exceptions. The default poller reads this | [AppExceptions](https://learn.microsoft.com/azure/azure-monitor/reference/tables/appexceptions) |
| AppRequests | Inbound requests | [AppRequests](https://learn.microsoft.com/azure/azure-monitor/reference/tables/apprequests) |
| AppDependencies | Outbound calls | [AppDependencies](https://learn.microsoft.com/azure/azure-monitor/reference/tables/appdependencies) |
| AppTraces | Application log lines | [AppTraces](https://learn.microsoft.com/azure/azure-monitor/reference/tables/apptraces) |
| AppMetrics | Custom and standard metrics | [AppMetrics](https://learn.microsoft.com/azure/azure-monitor/reference/tables/appmetrics) |
| AppAvailabilityResults | Availability tests | [AppAvailabilityResults](https://learn.microsoft.com/azure/azure-monitor/reference/tables/appavailabilityresults) |
| ContainerLogV2 | AKS container logs | [ContainerLogV2](https://learn.microsoft.com/azure/azure-monitor/reference/tables/containerlogv2) |
| AppServiceConsoleLogs | App Service stdout and stderr | [AppServiceConsoleLogs](https://learn.microsoft.com/azure/azure-monitor/reference/tables/appserviceconsolelogs) |
| ContainerAppConsoleLogs | Container Apps stdout and stderr | [ContainerAppConsoleLogs](https://learn.microsoft.com/azure/azure-monitor/reference/tables/containerappconsolelogs) |
| ContainerAppSystemLogs | Container Apps platform events | [ContainerAppSystemLogs](https://learn.microsoft.com/azure/azure-monitor/reference/tables/containerappsystemlogs) |
| AzureActivity | Subscription activity (deploys, restarts, swaps) | [AzureActivity](https://learn.microsoft.com/azure/azure-monitor/reference/tables/azureactivity) |

Index of every table: [by resource type](https://learn.microsoft.com/azure/azure-monitor/reference/tables-index) and [by category](https://learn.microsoft.com/azure/azure-monitor/reference/tables-category). Columns that exist on every record, including `TimeGenerated` and `_ResourceId`: [standard columns](https://learn.microsoft.com/azure/azure-monitor/logs/log-standard-columns). The query HTTP shape is [the Log Analytics Query API](https://learn.microsoft.com/azure/azure-monitor/logs/api/overview).
