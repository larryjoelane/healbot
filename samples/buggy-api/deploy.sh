#!/usr/bin/env bash
# Stand up the buggy-api sample on a free or near-free Azure footprint.
# Never retries SQL creation without the free-offer flags.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage:
  deploy.sh --resource-group NAME --location REGION --suffix SUFFIX [--subscription ID]
  deploy.sh --teardown --resource-group NAME [--subscription ID]

Creates one resource group:
  Linux F1 plan shared by the API (DOTNETCORE:10.0) and the UI (NODE:22-lts)
  Storage account, Standard_LRS, private blobs
  Azure SQL serverless General Purpose Gen5 database on the free offer
  Log Analytics workspace and a workspace-based Application Insights resource

F1: one free Linux plan per region per subscription, 60 CPU minutes per day
for both apps, no Always On, no slots, no scale-out. Linux workers are
64-bit. The 32-bit worker switch applies to Windows Free and Shared plans
and is not set here.

SQL is created with --use-free-limit true and
--free-limit-exhaustion-behavior AutoPause. There is no paid fallback.
The free allowance is 100,000 vCore seconds, 32 GB of data, and 32 GB of
backup per month. AutoPause makes the database unavailable until next month
instead of billing overage. A subscription can hold a limited number of
these databases (10 on the current offer).

az webapp create --runtime takes DOTNETCORE:10.0. az webapp list-runtimes
prints DOTNETCORE|10.0. Current CLI:
  az webapp list-runtimes --os-type linux --runtime dotnet --output table
CLI before 2.87 (June 2026) used --os linux instead of --os-type linux.

Prints the site URLs, the Log Analytics workspace customer id (HEALBOT_WORKSPACE_ID),
the admin token, and the SQL password only when this run creates the server.
EOF
}

require_cmd() {
  local cmd="$1"
  if ! command -v "$cmd" >/dev/null 2>&1; then
    printf 'Missing required command: %s\n' "$cmd" >&2
    exit 1
  fi
}

random_alnum() {
  local raw trimmed
  raw="$(openssl rand -base64 48)"
  trimmed="$(printf '%s' "$raw" | tr -dc 'AZa-z0-9' | cut -c1-24)"
  if [[ ${#trimmed} -lt 16 ]]; then
    printf 'Could not generate a random token.\n' >&2
    exit 1
  fi
  printf '%s' "$trimmed"
}

RG=""
LOCATION=""
SUFFIX=""
SUBSCRIPTION=""
TEARDOWN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    -g|--resource-group)
      RG="${2:-}"
      shift 2
      ;;
    -l|--location)
      LOCATION="${2:-}"
      shift 2
      ;;
    -s|--suffix)
      SUFFIX="${2:-}"
      shift 2
      ;;
    --subscription)
      SUBSCRIPTION="${2:-}"
      shift 2
      ;;
    --teardown)
      TEARDOWN=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      printf 'Unknown argument: %s\n' "$1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [[ -z "$RG" ]]; then
  usage >&2
  exit 2
fi

require_cmd az
if [[ -n "$SUBSCRIPTION" ]]; then
  az account set --subscription "$SUBSCRIPTION"
fi
az account show --output none

if [[ "$TEARDOWN" -eq 1 ]]; then
  az group delete --name "$RG" --yes --no-wait --output none
  printf 'Deleting resource group %s. Azure finishes in the background.\n' "$RG"
  printf 'Watch it with: az group show --name %s\n' "$RG"
  exit 0
fi

if [[ -z "$LOCATION" || -z "$SUFFIX" ]]; then
  usage >&2
  exit 2
fi

require_cmd dotnet
require_cmd zip
require_cmd openssl
require_cmd curl

SUFFIX="$(printf '%s' "$SUFFIX" | tr '[:upper:]' '[:lower:]')"
LOCATION="$(printf '%s' "$LOCATION" | tr '[:upper:]' '[:lower:]')"
if [[ ! "$SUFFIX" =~ ^[a-z0-9]{3,13}$ ]]; then
  printf 'suffix must be 3-13 characters, a-z and 0-9.\n' >&2
  exit 2
fi
if [[ ! "$LOCATION" =~ ^[a-z0-9]+$ ]]; then
  printf 'location must look like eastus or westeurope.\n' >&2
  exit 2
fi
if [[ ! "$RG" =~ ^[A-Za-z0-9._()-]{1,90}$ ]]; then
  printf 'resource group name has unsupported characters.\n' >&2
  exit 2
fi

storage_name="buggy${SUFFIX}"
sql_server="buggy-sql-${SUFFIX}"
db_name="buggycatalog"
plan_name="buggy-plan-${SUFFIX}"
api_app="buggy-api-${SUFFIX}"
ui_app="buggy-ui-${SUFFIX}"
workspace_name="buggy-logs-${SUFFIX}"
ai_name="buggy-ai-${SUFFIX}"
sql_admin="buggyadmin"

if ((${#storage_name} < 3 || ${#storage_name} > 24)); then
  printf 'Storage account name %s must be 3-24 characters.\n' "$storage_name" >&2
  exit 2
fi

printf 'API runtime DOTNETCORE:10.0. list-runtimes prints DOTNETCORE|10.0.\n'
printf 'Check this region: az webapp list-runtimes --os-type linux --runtime dotnet --output table\n'

az group create --name "$RG" --location "$LOCATION" --output none
actual_location="$(az group show --name "$RG" --query location --output tsv)"
actual_location="$(printf '%s' "$actual_location" | tr '[:upper:]' '[:lower:]')"
if [[ "$actual_location" != "$LOCATION" ]]; then
  printf 'Resource group %s is in %s. Using that location.\n' "$RG" "$actual_location"
  LOCATION="$actual_location"
fi

if ! az monitor log-analytics workspace show --resource-group "$RG" --workspace-name "$workspace_name" --output none 2>/dev/null; then
  az monitor log-analytics workspace create \
    --resource-group "$RG" \
    --workspace-name "$workspace_name" \
    --location "$LOCATION" \
    --sku PerGB2018 \
    --retention-time 30 \
    --output none
fi
az monitor log-analytics workspace update \
  --resource-group "$RG" \
  --workspace-name "$workspace_name" \
  --retention-time 30 \
  --quota 0.2 \
  --output none
workspace_resource_id="$(az monitor log-analytics workspace show --resource-group "$RG" --workspace-name "$workspace_name" --query id --output tsv)"
workspace_customer_id="$(az monitor log-analytics workspace show --resource-group "$RG" --workspace-name "$workspace_name" --query customerId --output tsv)"

if ! az monitor app-insights component show --app "$ai_name" --resource-group "$RG" --output none 2>/dev/null; then
  az monitor app-insights component create \
    --app "$ai_name" \
    --location "$LOCATION" \
    --resource-group "$RG" \
    --workspace "$workspace_resource_id" \
    --kind web \
    --application-type web \
    --output none
fi

ai_cs=""
attempt=0
while [[ "$attempt" -lt 6 ]]; do
  attempt=$((attempt + 1))
  ai_cs="$(az monitor app-insights component show --app "$ai_name" --resource-group "$RG" --query connectionString --output tsv || true)"
  if [[ -n "$ai_cs" ]]; then
    break
  fi
  sleep 5
done
if [[ -z "$ai_cs" ]]; then
  printf 'Application Insights did not return a connection string.\n' >&2
  exit 1
fi

if ! az storage account show --resource-group "$RG" --name "$storage_name" --output none 2>/dev/null; then
  az storage account create \
    --resource-group "$RG" \
    --name "$storage_name" \
    --location "$LOCATION" \
    --sku Standard_LRS \
    --kind StorageV2 \
    --min-tls-version TLS1_2 \
    --allow-blob-public-access false \
    --output none
fi
storage_cs="$(az storage account show-connection-string --resource-group "$RG" --name "$storage_name" --query connectionString --output tsv)"
az storage container create --name notes --connection-string "$storage_cs" --output none

sql_created=0
sql_password=""
if ! az sql server show --resource-group "$RG" --name "$sql_server" --output none 2>/dev/null; then
  sql_created=1
  sql_password="$(random_alnum)Aa1"
  # F1 cannot use a private endpoint, so the logical server allows Azure services.
  az sql server create \
    --resource-group "$RG" \
    --name "$sql_server" \
    --location "$LOCATION" \
    --admin-user "$sql_admin" \
    --admin-password "$sql_password" \
    --minimal-tls-version 1.2 \
    --public-network-access Enabled \
    --output none
fi

if ! az sql server firewall-rule show --resource-group "$RG" --server "$sql_server" --name AllowAzureServices --output none 2>/dev/null; then
  az sql server firewall-rule create \
    --resource-group "$RG" \
    --server "$sql_server" \
    --name AllowAzureServices \
    --start-ip-address 0.0.0.0 \
    --end-ip-address 0.0.0.0 \
    --output none
fi

if ! az sql db show --resource-group "$RG" --server "$sql_server" --name "$db_name" --output none 2>/dev/null; then
  printf 'Creating the free-tier database. This script does not fall back to a paid SKU.\n'
  az sql db create \
    --resource-group "$RG" \
    --server "$sql_server" \
    --name "$db_name" \
    --edition GeneralPurpose \
    --family Gen5 \
    --capacity 2 \
    --compute-model Serverless \
    --use-free-limit true \
    --free-limit-exhaustion-behavior AutoPause \
    --backup-storage-redundancy Local \
    --output none
fi

if ! az appservice plan show --resource-group "$RG" --name "$plan_name" --output none 2>/dev/null; then
  printf 'Creating Linux F1 plan %s. One free Linux plan is allowed per region per subscription.\n' "$plan_name"
  if ! az appservice plan create \
    --resource-group "$RG" \
    --name "$plan_name" \
    --location "$LOCATION" \
    --sku F1 \
    --is-linux \
    --output none; then
    printf 'Could not create the F1 plan in %s. Delete the existing free Linux plan or choose another --location.\n' "$LOCATION" >&2
    exit 1
  fi
fi

if ! az webapp show --resource-group "$RG" --name "$api_app" --output none 2>/dev/null; then
  az webapp create \
    --resource-group "$RG" \
    --plan "$plan_name" \
    --name "$api_app" \
    --runtime "DOTNETCORE:10.0" \
    --output none
fi
if ! az webapp show --resource-group "$RG" --name "$ui_app" --output none 2>/dev/null; then
  az webapp create \
    --resource-group "$RG" \
    --plan "$plan_name" \
    --name "$ui_app" \
    --runtime "NODE:22-lts" \
    --output none
fi

for app in "$api_app" "$ui_app"; do
  az webapp update --resource-group "$RG" --name "$app" --https-only true --output none
  if ! az webapp config set --resource-group "$RG" --name "$app" --always-on false --output none; then
    printf 'Left Always On unset on %s. F1 does not support Always On.\n' "$app"
  fi
done
az webapp config set --resource-group "$RG" --name "$ui_app" --startup-file "node server.js" --output none

api_id="$(az webapp show --resource-group "$RG" --name "$api_app" --query id --output tsv)"
api_url="https://${api_app}.azurewebsites.net"
ui_url="https://${ui_app}.azurewebsites.net"
admin_token="$(random_alnum)"

api_settings=(
  "APPLICATIONINSIGHTS_CONNECTION_STRING=${ai_cs}"
  "Bugs__AdminToken=${admin_token}"
  "Azure__ResourceId=${api_id}"
  "Cors__Origins=${ui_url}"
  "ASPNETCORE_ENVIRONMENT=Production"
  "OTEL_SERVICE_NAME=buggy-api"
  "SCM_DO_BUILD_DURING_DEPLOYMENT=false"
  "ConnectionStrings__Storage=${storage_cs}"
)
if [[ "$sql_created" -eq 1 ]]; then
  sql_cs="Server=tcp:${sql_server}.database.windows.net,1433;Initial Catalog=${db_name};User ID=${sql_admin};Password=${sql_password};Encrypt=True;TrustServerCertificate=False;Connection Timeout=60;"
  api_settings+=("ConnectionStrings__Sql=${sql_cs}")
else
  printf 'SQL server %s already exists. The admin password was not changed, and ConnectionStrings__Sql was left as-is.\n' "$sql_server"
fi

az webapp config appsettings set \
  --resource-group "$RG" \
  --name "$api_app" \
  --settings "${api_settings[@]}" \
  --output none
az webapp config appsettings set \
  --resource-group "$RG" \
  --name "$ui_app" \
  --settings "API_BASE_URL=${api_url}" "SCM_DO_BUILD_DURING_DEPLOYMENT=false" \
  --output none

root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
cleanup() {
  rm -rf "$tmp"
}
trap cleanup EXIT

publish="${tmp}/publish"
api_zip="${tmp}/api.zip"
ui_zip="${tmp}/ui.zip"
dotnet publish "${root}/src/BuggyApi/BuggyApi.csproj" -c Release -o "$publish" --nologo
(
  cd "$publish"
  zip -qr "$api_zip" .
)
(
  cd "${root}/ui"
  zip -qr "$ui_zip" server.js package.json public
)
az webapp deploy --resource-group "$RG" --name "$api_app" --src-path "$api_zip" --type zip --clean true
az webapp deploy --resource-group "$RG" --name "$ui_app" --src-path "$ui_zip" --type zip --clean true

printf 'Waiting for %s/health. F1 has no Always On, so the first start is slow.\n' "$api_url"
healthy=0
for _ in 1 2 3 4 5 6 7 8 9 10 11 12; do
  code="$(curl -sS --max-time 20 -o /dev/null -w '%{http_code}' "${api_url}/health" || true)"
  if [[ "$code" == "200" ]]; then
    healthy=1
    break
  fi
  sleep 10
done
if [[ "$healthy" -ne 1 ]]; then
  printf 'The API did not answer /health yet. A paused free SQL database can take about a minute to resume. The resources are still in place.\n'
fi

printf '\nAPI: %s\n' "$api_url"
printf 'UI: %s\n' "$ui_url"
printf 'API resource id: %s\n' "$api_id"
printf 'Workspace id (HEALBOT_WORKSPACE_ID): %s\n' "$workspace_customer_id"
printf 'Admin token: %s\n' "$admin_token"
if [[ "$sql_created" -eq 1 ]]; then
  printf 'SQL admin: %s\n' "$sql_admin"
  printf 'SQL server: %s.database.windows.net\n' "$sql_server"
  printf 'SQL password: %s\n' "$sql_password"
fi
printf 'Teardown: %s --teardown --resource-group %s\n' "$0" "$RG"
printf 'Trigger: %s/scripts/trigger-bugs.sh --api-url %s --admin-token <token> --all\n' "$root" "$api_url"
