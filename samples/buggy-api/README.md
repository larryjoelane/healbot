# Buggy API

A small ASP.NET Core 10 Web API with intentional bugs, plus a Node page that calls it. Healbot can watch the API through a Log Analytics workspace. Every bug is off until an app setting or the admin route turns it on. Each bug is marked in code with `// HEALBOT-SAMPLE-BUG:` so a fix pull request is easy to judge.

The API targets `net10.0`. It uses EF Core 10 against Azure SQL for the catalog, Dapper for the search query, Blob Storage for a note upload, and `Azure.Monitor.OpenTelemetry.AspNetCore` when `APPLICATIONINSIGHTS_CONNECTION_STRING` is set. Sampling is 100% and live metrics are off, so a short trigger is not dropped and the app does not keep an extra live stream open.

Workspace tables, not the classic Application Insights names, are what healbot queries. See [docs/log-analytics.md](../../docs/log-analytics.md).

## Run the tests

From this directory:

```bash
dotnet test
```

CI runs `dotnet build` and `dotnet test` on `net10.0` with `actions/setup-dotnet` `10.0.x`. That job does not call Azure. The test host swaps in SQLite and a stub blob client. A missing column or a broken quote raises `SqliteException` there. On Azure SQL the same statements raise `SqlException` (`Invalid column name 'UnitPrice'`, or a syntax error). App Service turns an unhandled exception into HTTP 500 and an `AppExceptions` row. The test host surfaces the exception instead of hiding it behind a status code.

`dotnet run --project src/BuggyApi` listens on `http://localhost:5088`. `/health` works without Azure. Catalog routes need a SQL Server the process can reach, or the deploy path below. The UI, from `ui/`:

```bash
API_BASE_URL=http://localhost:5088 node server.js
```

Open `http://localhost:8080`. Leave the admin token empty and the switches stay off.

## Bugs

App settings use a double underscore: `Bugs__NullRef=true`. That is `Bugs:NullRef` in configuration. The process also keeps an in-memory copy. `POST /api/admin/bugs` changes that copy until the worker restarts. F1 has no Always On, so an idle worker recycles and the switches return to the app settings. Deploy leaves every switch false and sets `Bugs__AdminToken`. Send that token in `X-Admin-Token`. An empty token makes the admin routes respond 404.

| Bug | Toggle | Call | What you should see |
| --- | --- | --- | --- |
| NullRef | `Bugs__NullRef=true` or `{"nullRef":true}` | `GET /api/widgets/99999` | `AppExceptions` `ExceptionType == "System.NullReferenceException"`, `ProblemId` contains that name, `OuterMessage` is "Object reference not set to an instance of an object.", `OperationName` contains `GET /api/widgets`. `AppRequests` `ResultCode == "500"` and `Success == false`. A real id still returns 200. |
| OffByOne | `Bugs__OffByOne=true` | `GET /api/widgets` | `AppExceptions` `ExceptionType == "System.IndexOutOfRangeException"`. `AppRequests` `ResultCode == "500"`. With the switch off the route returns the three seed rows. |
| SqlBadColumn | `Bugs__SqlBadColumn=true` | `GET /api/reports/prices` | `AppExceptions` for `SqlException`, `OuterMessage` contains `Invalid column name 'UnitPrice'`. `AppDependencies` `DependencyType == "SQL"`, `Success == false`. With the switch off, `UnitPrice` is a constant 10 and there is no raw SQL. |
| NPlusOne | `Bugs__NPlusOne=true` | `GET /api/widgets/with-notes` | HTTP 200. `AppDependencies` has one SQL call plus one more per widget (4 for the seed), sharing one `OperationId`. With the switch off, EF Core loads widgets and notes in a single query. |
| SqlInjection | `Bugs__SqlInjection=true` | `GET /api/widgets/search?q='` and `q=' OR '1'='1' -- ` | The quote breaks the concatenated statement: `AppExceptions` (`SqlException`) and a failed SQL row in `AppDependencies`. `Data` may contain the statement text. The tautology returns HTTP 200 and every row. With the switch off the same text is a parameter and matches nothing. This endpoint is for the sample database only. |
| SecretInLogs | `Bugs__SecretInLogs=true` | `GET /api/diag/connection` | HTTP 200. `AppTraces` `Message` contains the SQL connection string, including the password deploy.sh stored. The default poller does not read `AppTraces`. The response body does not include the secret. |
| SlowLeak | `Bugs__SlowLeak=true` | `GET /api/reports/latency` | One call keeps a 16 MB buffer (capped at 64 MB per call) and waits `Bugs__SlowLeakDelaySeconds` (default 20), then throws `System.TimeoutException`. `AppRequests` `DurationMs` is about 20000 and `ResultCode == "500"`. `AppExceptions` `ExceptionType` contains `TimeoutException`. Repeating the call grows the retained list until the worker recycles. Do not loop it on F1. |
| Swallowed | `Bugs__Swallowed=true` | `POST /api/widgets/1/price` | HTTP 200 with `price` 0. `AppRequests` `ResultCode == "200"` and `Success == true`. `AppTraces` `Message` contains `Swallowed pricing failure` and does not include the parse exception. The audit write is not awaited, so the failure is not on that request's exception row. With the switch off, `price` is 60. |
| BadContainer | `Bugs__BadContainer=true` | `POST /api/notes` with `{"name":"note.txt","body":"hello"}` | `RequestFailedException` / HTTP 404 from Blob Storage. `AppDependencies` `Target` contains `blob` and `ResultCode == "404"`. `AppExceptions` names `RequestFailedException`. The container is `missing-notes-container`. Deploy creates `notes`, which is the path used when the switch is off. |
| RetryStorm | `Bugs__RetryStorm=true` | `GET /api/dependencies/check` | Fifteen HTTP calls to `/internal/fail` with no delay. `AppDependencies` `DependencyType == "HTTP"` and `ResultCode == "500"`, many rows with one `OperationId`. Then `AppExceptions` `InvalidOperationException`, `OuterMessage` contains `RetryStorm gave up after 15`. `AppRequests` for the check route is 500. With the switch off there is one call to `/internal/ok` and HTTP 200. |

A SQL command timeout (`WAITFOR`) is not a separate switch. It would hold an Azure SQL request open and spend the free vCore-seconds and the F1 CPU budget. `SqlBadColumn` is the SQL exception instead: it fails immediately and still lands in `AppExceptions` and `AppDependencies`.

Rough KQL. Give ingestion a few minutes. Filter `AppRoleName == "buggy-api"` when that column is set (`OTEL_SERVICE_NAME`).

```kusto
AppExceptions
| where TimeGenerated > ago(30m)
| where AppRoleName == "buggy-api" or OperationName has "api/"
| project TimeGenerated, ExceptionType, ProblemId, OuterMessage, OperationName, Details
| take 50
```

```kusto
AppRequests
| where TimeGenerated > ago(30m)
| where ResultCode !in ("200", "404")
| project TimeGenerated, Name, Url, ResultCode, Success, DurationMs, OperationName
| take 50
```

```kusto
AppDependencies
| where TimeGenerated > ago(30m)
| where Success == false or DependencyType == "SQL"
| summarize calls = count() by OperationId, OperationName, DependencyType, ResultCode
| take 50
```

```kusto
AppTraces
| where TimeGenerated > ago(30m)
| where Message has "connection string" or Message has "Swallowed pricing"
| project TimeGenerated, Message, SeverityLevel, OperationName
| take 20
```

`_ResourceId` on these tables is the Application Insights component, not the App Service. Healbot's shipped poller aliases that column to `ResourceId`, so a poller incident stays at tier 1. See [docs/log-analytics.md](../../docs/log-analytics.md). The API also tags the request activity with `ResourceId` from `Azure__ResourceId` (the API web app resource id printed by `deploy.sh`). Confirm the tag landed:

```kusto
AppExceptions
| where TimeGenerated > ago(1h)
| project TimeGenerated, ProblemId, OperationName, Properties
| take 5
```

If `Properties` contains `ResourceId`, this poller query attaches the signal to the web app. Keep `poller.lookback` and `ago()` the same length.

```kusto
AppExceptions
| where TimeGenerated > ago(15m)
| extend fromProps = tostring(Properties.ResourceId)
| extend ResourceId = iff(isempty(fromProps), _ResourceId, fromProps)
| project TimeGenerated, ProblemId, OuterMessage, OperationName, ResourceId, Details
| take 200
```

## Deploy

You need Azure CLI, `az login`, the .NET 10 SDK, `zip`, `openssl`, and `curl`. Pick a suffix that is not already taken. Names are global for the web apps, the storage account, and the SQL server.

```bash
./deploy.sh --resource-group buggy-rg --location eastus --suffix demo123
```

Teardown deletes that resource group. It does not need the suffix:

```bash
./deploy.sh --teardown --resource-group buggy-rg
```

What the script creates, all in the one group:

| Resource | Choice |
| --- | --- |
| App Service plan | Linux `F1`. Both web apps use this plan. |
| API | `az webapp create --runtime DOTNETCORE:10.0`. Zip deploy of `dotnet publish` output, framework-dependent, so the platform supplies the runtime. `linuxFxVersion` is `DOTNETCORE\|10.0`. |
| UI | `NODE:22-lts` (list-runtimes prints `NODE\|22-lts`). `node server.js` reads `API_BASE_URL`. |
| Storage | `Standard_LRS`, HTTPS, TLS 1.2, no public blob access. Container `notes`. |
| SQL | Serverless General Purpose, Gen5, 2 vCores, `--use-free-limit true`, `--free-limit-exhaustion-behavior AutoPause`, backup redundancy `Local`. |
| Log Analytics | `PerGB2018`, 30-day retention, daily cap 0.2 GB. |
| Application Insights | Workspace-based, pointed at that workspace. |

`az webapp create --runtime` wants the colon form `DOTNETCORE:10.0`. `az webapp list-runtimes --os-type linux --runtime dotnet --output table` prints `DOTNETCORE|10.0`. Azure CLI older than 2.87 used `--os linux` instead of `--os-type`. If `NODE:22-lts` is rejected, list `--runtime node` and use the colon form of a current Node LTS.

F1 limits the script stays inside:

- One free Linux plan per region per subscription. If create fails, delete the existing free plan or pass another `--location`. Both apps share that plan on purpose.
- 60 CPU minutes per day, shared. The trigger script calls each bug once.
- Always On is not available. The script sets it false and continues if the CLI refuses the property. The first request after idle is a cold start.
- No deployment slots and no scale-out.
- Linux App Service runs 64-bit processes, including F1. `--use-32bit-worker-process` is a Windows platform setting. The script does not set it. A 32-bit publish would not match the Linux .NET 10 runtime.

Other cost notes:

- The SQL flags are required. The script does not retry without `--use-free-limit`. AutoPause stops the database for the rest of the month when the allowance is used (100,000 vCore seconds, 32 GB data, 32 GB backup). The current offer allows up to 10 free databases per subscription. A paused serverless database can take about a minute to wake.
- F1 cannot use a private endpoint or VNet integration. The SQL firewall rule `0.0.0.0`–`0.0.0.0` allows Azure services, not only this app. Do not put a real database behind it.
- Storage `Standard_LRS` is near-free while the container is almost empty. It is not a zero-cost resource.
- Log Analytics is `PerGB2018`. Some subscriptions include 5 GB of ingestion a month. That is not a promise. The 0.2 GB daily cap stops further ingestion for the rest of the day if something loops. A cap hit hides new bugs until the cap resets.
- The SQL admin password is printed only when this run creates the server. A later run leaves the password and `ConnectionStrings__Sql` alone. The admin token is rotated and printed on every run. The storage connection string is written to app settings and not printed. `SecretInLogs` will copy the SQL connection string into `AppTraces` when you enable it. Treat the workspace as sensitive after that.

The API app settings include `APPLICATIONINSIGHTS_CONNECTION_STRING`, `ConnectionStrings__Sql`, `ConnectionStrings__Storage`, `Bugs__AdminToken`, `Azure__ResourceId`, `Cors__Origins` (the UI origin), and `OTEL_SERVICE_NAME=buggy-api`.

## Trigger telemetry

```bash
./scripts/trigger-bugs.sh --api-url https://buggy-api-demo123.azurewebsites.net --admin-token TOKEN --bug null-ref
./scripts/trigger-bugs.sh --api-url https://buggy-api-demo123.azurewebsites.net --admin-token TOKEN --all
```

The script warms `/health` and `/api/widgets` first, because F1 is cold and the free SQL database may be paused. It then enables one switch, calls the route, and turns every switch off. `--all` includes one slow-leak call. HTTP 500 is the expected result for the exception bugs.

## Point healbot at the workspace

`deploy.sh` prints the workspace customer id. That GUID is `HEALBOT_WORKSPACE_ID`, not the resource id. Copy [config.azure.example.yaml](../../config.azure.example.yaml) and set:

```bash
export HEALBOT_MODE=azure
export HEALBOT_WORKSPACE_ID="<workspace customer id>"
export HEALBOT_SUBSCRIPTION_ID="<subscription guid>"
export HEALBOT_WEBHOOK_TOKEN="<ingest token>"
export HEALBOT_ADMIN_TOKEN="<healbot admin token>"
export HEALBOT_DRY_RUN=true
```

In the yaml file, set `poller.enabled: true` and keep `poller.kql` on workspace names (`AppExceptions`, `TimeGenerated`, `ProblemId`, `OuterMessage`, `OperationName`). Classic names such as `exceptions` and `timestamp` fail in the workspace. `poller.lookback` and the `ago()` window should match. The default poller sees `NullRef`, `OffByOne`, `SqlBadColumn`, the quote form of `SqlInjection`, `SlowLeak`, `BadContainer`, and `RetryStorm`. It does not see `NPlusOne` (successful extra SQL), `SecretInLogs` (`AppTraces`), `Swallowed` (HTTP 200), or the tautology form of `SqlInjection` (HTTP 200). Use the queries above for those.

Leave `dry_run: true`. An unknown resource stays at tier 1. To let healbot open a pull request against this repository, add a `resources` entry for the API resource id, set `fix_mode`, and point `repo` at the GitHub repository. Healbot still does not merge.

```yaml
resources:
  - id: /subscriptions/<sub>/resourceGroups/buggy-rg/providers/Microsoft.Web/sites/buggy-api-<suffix>
    max_tier: 1
    dry_run: true
    health_url: https://buggy-api-<suffix>.azurewebsites.net/health
```

The identity healbot runs as needs `Microsoft.OperationalInsights/workspaces/query/action` on this workspace if the workspace is outside healbot's own resource group. See [docs/rbac.md](../../docs/rbac.md).

## What this environment did not verify

`deploy.sh` was not run against a subscription. The runtime string, the free-tier SQL flags, and the F1 limits were checked against Microsoft Learn and the current Azure CLI reference: `az webapp create --runtime DOTNETCORE:10.0`, list output `DOTNETCORE|10.0`, and `az sql db create --use-free-limit true --free-limit-exhaustion-behavior AutoPause`. `shellcheck` passed on `deploy.sh` and `scripts/trigger-bugs.sh`. `dotnet test` passed here. Live ingestion into `AppExceptions`, `AppRequests`, `AppDependencies`, and `AppTraces` still has to be confirmed in the workspace after a real deploy.
