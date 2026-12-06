using System.Diagnostics;
using Azure.Monitor.OpenTelemetry.AspNetCore;
using Azure.Storage.Blobs;
using BuggyApi;
using BuggyApi.Bugs;
using BuggyApi.Data;
using Microsoft.EntityFrameworkCore;

var builder = WebApplication.CreateBuilder(args);

var toggles = new BugToggles();
builder.Configuration.GetSection("Bugs").Bind(toggles);
builder.Services.AddSingleton(toggles);

var sql = builder.Configuration.GetConnectionString("Sql");
if (string.IsNullOrWhiteSpace(sql))
{
    sql = "Server=localhost;Database=BuggyCatalog;Trusted_Connection=True;TrustServerCertificate=True;Connect Timeout=5";
}

builder.Services.AddDbContext<CatalogDb>(options => options.UseSqlServer(sql));

var storage = builder.Configuration.GetConnectionString("Storage");
if (!string.IsNullOrWhiteSpace(storage))
    builder.Services.AddSingleton(new BlobServiceClient(storage));

builder.Services.AddHttpClient("deps", client => client.Timeout = TimeSpan.FromSeconds(30));
builder.Services.AddHostedService<CatalogSeedHostedService>();

var origins = (builder.Configuration["Cors:Origins"] ?? "")
    .Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries);
builder.Services.AddCors(options => options.AddDefaultPolicy(policy =>
{
    policy.AllowAnyHeader().AllowAnyMethod();
    if (origins.Length == 0)
        policy.AllowAnyOrigin();
    else
        policy.WithOrigins(origins);
}));

var appInsights = builder.Configuration["APPLICATIONINSIGHTS_CONNECTION_STRING"];
if (string.IsNullOrWhiteSpace(appInsights))
    appInsights = builder.Configuration["ApplicationInsights:ConnectionString"];
if (!string.IsNullOrWhiteSpace(appInsights))
{
    builder.Services.AddOpenTelemetry().UseAzureMonitor(options =>
    {
        options.ConnectionString = appInsights;
        options.SamplingRatio = 1.0f;
        options.EnableLiveMetrics = false;
    });
}

var app = builder.Build();
app.UseCors();
app.Use(async (context, next) =>
{
    var resourceId = context.RequestServices.GetRequiredService<IConfiguration>()["Azure:ResourceId"];
    if (!string.IsNullOrEmpty(resourceId) && Activity.Current is { } activity)
        activity.SetTag("ResourceId", resourceId);
    await next();
});

app.MapGet("/", () => Results.Ok(new { name = "buggy-api", health = "/health" }));
app.MapGet("/health", () => Results.Ok(new { status = "ok" }));
app.MapGet("/internal/ok", () => Results.Ok(new { status = "ok" }));
app.MapGet("/internal/fail", () => Results.StatusCode(StatusCodes.Status500InternalServerError));

app.MapGet("/api/widgets", OffByOneBug.List);
app.MapGet("/api/widgets/with-notes", NPlusOneBug.WithNotes);
app.MapGet("/api/widgets/search", SqlInjectionBug.Search);
app.MapGet("/api/widgets/{id:int}", NullRefBug.Get);
app.MapPost("/api/widgets/{id:int}/price", SwallowedBug.Handle);
app.MapGet("/api/reports/prices", SqlBadColumnBug.Prices);
app.MapGet("/api/reports/latency", SlowLeakBug.Handle);
app.MapGet("/api/diag/connection", SecretLogBug.Handle);
app.MapGet("/api/dependencies/check", RetryStormBug.Check);
app.MapPost("/api/notes", async (NoteRequest note, BugToggles bugs, IServiceProvider services, CancellationToken cancellationToken) =>
{
    var blobs = services.GetService<BlobServiceClient>();
    if (blobs is null)
        return Results.Problem(title: "Storage is not configured", statusCode: StatusCodes.Status503ServiceUnavailable);
    return await BadContainerBug.Upload(blobs, bugs, note, cancellationToken);
});

app.MapGet("/api/admin/bugs", (BugToggles bugs, HttpRequest request) =>
{
    if (BugToggles.Gate(bugs, request) is { } denied)
        return denied;
    return Results.Ok(bugs.Snapshot());
});
app.MapPost("/api/admin/bugs", (BugToggles bugs, BugPatch patch, HttpRequest request) =>
{
    if (BugToggles.Gate(bugs, request) is { } denied)
        return denied;
    bugs.Apply(patch);
    return Results.Ok(bugs.Snapshot());
});
app.MapPost("/api/admin/bugs/reset", (BugToggles bugs, HttpRequest request) =>
{
    if (BugToggles.Gate(bugs, request) is { } denied)
        return denied;
    bugs.Reset();
    return Results.Ok(bugs.Snapshot());
});

app.Run();

public partial class Program;
