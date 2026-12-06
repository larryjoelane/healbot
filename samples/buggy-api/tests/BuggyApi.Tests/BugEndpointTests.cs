using System.Net;
using System.Text;
using System.Text.Json;
using Azure;
using BuggyApi.Bugs;
using Microsoft.Data.Sqlite;

[assembly: CollectionBehavior(DisableTestParallelization = true)]

namespace BuggyApi.Tests;

public sealed class BugEndpointTests(ApiFactory factory) : IClassFixture<ApiFactory>
{
    private const string Token = "test-admin";

    [Fact]
    public void BugMarkersArePresent()
    {
        var directory = BugsDirectory();
        var text = string.Join('\n', Directory.GetFiles(directory, "*.cs").Select(File.ReadAllText));
        foreach (var name in new[]
        {
            "NullRef",
            "OffByOne",
            "SqlBadColumn",
            "NPlusOne",
            "SqlInjection",
            "SecretInLogs",
            "SlowLeak",
            "Swallowed",
            "BadContainer",
            "RetryStorm",
        })
        {
            Assert.Contains("// HEALBOT-SAMPLE-BUG: " + name, text, StringComparison.Ordinal);
        }
    }

    [Fact]
    public async Task HealthAndDefaults()
    {
        var health = await Send(HttpMethod.Get, "/health");
        Assert.Equal(HttpStatusCode.OK, health.Status);

        await ResetAsync();
        var bugs = await Send(HttpMethod.Get, "/api/admin/bugs", authorize: true);
        Assert.Equal(HttpStatusCode.OK, bugs.Status);
        using var doc = JsonDocument.Parse(bugs.Body);
        foreach (var property in doc.RootElement.EnumerateObject())
            Assert.False(property.Value.GetBoolean(), property.Name);
    }

    [Fact]
    public async Task AdminRejectsAMissingToken()
    {
        var missing = await Send(HttpMethod.Get, "/api/admin/bugs");
        Assert.Equal(HttpStatusCode.Unauthorized, missing.Status);

        var wrong = await Send(HttpMethod.Post, "/api/admin/bugs", """{"nullRef":true}""", "nope");
        Assert.Equal(HttpStatusCode.Unauthorized, wrong.Status);
    }

    [Fact]
    public async Task NullRefOnlyThrowsWhenTheWidgetIsMissing()
    {
        await ResetAsync();
        var missing = await Send(HttpMethod.Get, "/api/widgets/99999");
        Assert.Equal(HttpStatusCode.NotFound, missing.Status);

        await EnableAsync("""{"nullRef":true}""");
        var present = await Send(HttpMethod.Get, "/api/widgets/1");
        Assert.Equal(HttpStatusCode.OK, present.Status);

        // TestServer surfaces the exception App Service turns into HTTP 500.
        await Assert.ThrowsAsync<NullReferenceException>(() => Send(HttpMethod.Get, "/api/widgets/99999"));
    }

    [Fact]
    public async Task OffByOneReadsPastTheEnd()
    {
        await ResetAsync();
        var safe = await Send(HttpMethod.Get, "/api/widgets");
        Assert.Equal(HttpStatusCode.OK, safe.Status);
        using (var doc = JsonDocument.Parse(safe.Body))
        {
            Assert.Equal(3, doc.RootElement.GetArrayLength());
            Assert.Equal("bolt", doc.RootElement[0].GetProperty("name").GetString());
        }

        await EnableAsync("""{"offByOne":true}""");
        await Assert.ThrowsAsync<IndexOutOfRangeException>(() => Send(HttpMethod.Get, "/api/widgets"));
    }

    [Fact]
    public async Task SqlBadColumnFailsTheReport()
    {
        await ResetAsync();
        var safe = await Send(HttpMethod.Get, "/api/reports/prices");
        Assert.Equal(HttpStatusCode.OK, safe.Status);
        using (var doc = JsonDocument.Parse(safe.Body))
            Assert.Equal(10, doc.RootElement[0].GetProperty("unitPrice").GetDecimal());

        await EnableAsync("""{"sqlBadColumn":true}""");
        var crashed = await Assert.ThrowsAsync<SqliteException>(() => Send(HttpMethod.Get, "/api/reports/prices"));
        Assert.Contains("UnitPrice", crashed.Message, StringComparison.Ordinal);
    }

    [Fact]
    public async Task NPlusOneIssuesMoreQueries()
    {
        await ResetAsync();
        factory.Queries.Count = 0;
        var eager = await Send(HttpMethod.Get, "/api/widgets/with-notes");
        Assert.Equal(HttpStatusCode.OK, eager.Status);
        var eagerCount = factory.Queries.Count;

        await EnableAsync("""{"nPlusOne":true}""");
        factory.Queries.Count = 0;
        var lazy = await Send(HttpMethod.Get, "/api/widgets/with-notes");
        Assert.Equal(HttpStatusCode.OK, lazy.Status);
        Assert.True(factory.Queries.Count >= eagerCount + 3, $"eager={eagerCount} lazy={factory.Queries.Count}");
    }

    [Fact]
    public async Task SqlInjectionChangesTheResultAndCanThrow()
    {
        var exploit = "' OR '1'='1' -- ";
        await ResetAsync();
        var safe = await Send(HttpMethod.Get, "/api/widgets/search?q=" + Uri.EscapeDataString(exploit));
        Assert.Equal(HttpStatusCode.OK, safe.Status);
        using (var doc = JsonDocument.Parse(safe.Body))
            Assert.Equal(0, doc.RootElement.GetArrayLength());

        await EnableAsync("""{"sqlInjection":true}""");
        var injected = await Send(HttpMethod.Get, "/api/widgets/search?q=" + Uri.EscapeDataString(exploit));
        Assert.Equal(HttpStatusCode.OK, injected.Status);
        using (var doc = JsonDocument.Parse(injected.Body))
            Assert.Equal(3, doc.RootElement.GetArrayLength());

        var broken = await Assert.ThrowsAsync<SqliteException>(() => Send(HttpMethod.Get, "/api/widgets/search?q=" + Uri.EscapeDataString("'")));
        Assert.Contains("'", broken.Message, StringComparison.Ordinal);
    }

    [Fact]
    public async Task SecretInLogsWritesTheConnectionStringOnlyWhenEnabled()
    {
        await ResetAsync();
        factory.Logs.Lines.Clear();
        var off = await Send(HttpMethod.Get, "/api/diag/connection");
        Assert.Equal(HttpStatusCode.OK, off.Status);
        Assert.DoesNotContain(factory.Logs.Lines, line => line.Contains("Trusted_Connection", StringComparison.Ordinal));

        await EnableAsync("""{"secretInLogs":true}""");
        factory.Logs.Lines.Clear();
        var on = await Send(HttpMethod.Get, "/api/diag/connection");
        Assert.Equal(HttpStatusCode.OK, on.Status);
        using (var doc = JsonDocument.Parse(on.Body))
            Assert.True(doc.RootElement.GetProperty("logged").GetBoolean());
        Assert.Contains(factory.Logs.Lines, line => line.Contains("Trusted_Connection", StringComparison.Ordinal));
    }

    [Fact]
    public async Task SlowLeakFailsAndRetainsABuffer()
    {
        await ResetAsync();
        SlowLeakBug.Reset();
        var fast = await Send(HttpMethod.Get, "/api/reports/latency");
        Assert.Equal(HttpStatusCode.OK, fast.Status);
        Assert.Empty(SlowLeakBug.Retained);

        await EnableAsync("""{"slowLeak":true}""");
        await Assert.ThrowsAsync<TimeoutException>(() => Send(HttpMethod.Get, "/api/reports/latency"));
        Assert.NotEmpty(SlowLeakBug.Retained);
        SlowLeakBug.Reset();
    }

    [Fact]
    public async Task SwallowedReturns200WithAZeroPrice()
    {
        await ResetAsync();
        var healthy = await Send(HttpMethod.Post, "/api/widgets/1/price");
        Assert.Equal(HttpStatusCode.OK, healthy.Status);
        using (var doc = JsonDocument.Parse(healthy.Body))
            Assert.Equal(60, doc.RootElement.GetProperty("price").GetDecimal());

        await EnableAsync("""{"swallowed":true}""");
        factory.Logs.Lines.Clear();
        var hidden = await Send(HttpMethod.Post, "/api/widgets/1/price");
        Assert.Equal(HttpStatusCode.OK, hidden.Status);
        using (var doc = JsonDocument.Parse(hidden.Body))
            Assert.Equal(0, doc.RootElement.GetProperty("price").GetDecimal());
        Assert.Contains(factory.Logs.Lines, line => line.Contains("Swallowed pricing failure", StringComparison.Ordinal));

        var audit = SwallowedBug.LastAudit;
        Assert.NotNull(audit);
        await Task.WhenAny(audit!, Task.Delay(TimeSpan.FromSeconds(2)));
        Assert.True(audit!.IsFaulted);
    }

    [Fact]
    public async Task BadContainerFailsTheUpload()
    {
        await ResetAsync();
        var saved = await Send(HttpMethod.Post, "/api/notes", """{"name":"hello.txt","body":"hello"}""");
        Assert.Equal(HttpStatusCode.OK, saved.Status);

        await EnableAsync("""{"badContainer":true}""");
        var missing = await Assert.ThrowsAsync<RequestFailedException>(() => Send(HttpMethod.Post, "/api/notes", """{"name":"other.txt","body":"hello"}"""));
        Assert.Equal(404, missing.Status);
    }

    [Fact]
    public async Task RetryStormCallsTheDependencyOnceOrManyTimes()
    {
        await ResetAsync();
        factory.Calls.Reset();
        var once = await Send(HttpMethod.Get, "/api/dependencies/check");
        Assert.Equal(HttpStatusCode.OK, once.Status);
        Assert.Equal(1, factory.Calls.Ok);
        Assert.Equal(0, factory.Calls.Fail);

        await EnableAsync("""{"retryStorm":true}""");
        factory.Calls.Reset();
        var storm = await Assert.ThrowsAsync<InvalidOperationException>(() => Send(HttpMethod.Get, "/api/dependencies/check"));
        Assert.Contains("15", storm.Message, StringComparison.Ordinal);
        Assert.Equal(15, factory.Calls.Fail);
        Assert.Equal(0, factory.Calls.Ok);
    }

    private async Task ResetAsync()
    {
        SlowLeakBug.Reset();
        factory.Calls.Reset();
        var response = await Send(HttpMethod.Post, "/api/admin/bugs/reset", authorize: true);
        Assert.Equal(HttpStatusCode.OK, response.Status);
    }

    private async Task EnableAsync(string json)
    {
        await ResetAsync();
        var response = await Send(HttpMethod.Post, "/api/admin/bugs", json, Token);
        Assert.Equal(HttpStatusCode.OK, response.Status);
    }

    private async Task<HttpResult> Send(HttpMethod method, string path, string? json = null, string? token = null, bool authorize = false)
    {
        using var request = new HttpRequestMessage(method, path);
        if (authorize)
            request.Headers.Add("X-Admin-Token", Token);
        else if (token is not null)
            request.Headers.Add("X-Admin-Token", token);
        if (json is not null)
            request.Content = new StringContent(json, Encoding.UTF8, "application/json");
        using var response = await factory.Client.SendAsync(request);
        var body = await response.Content.ReadAsStringAsync();
        return new HttpResult(response.StatusCode, body);
    }

    private static string BugsDirectory()
    {
        var dir = new DirectoryInfo(AppContext.BaseDirectory);
        while (dir is not null)
        {
            var candidate = Path.Combine(dir.FullName, "src", "BuggyApi", "Bugs");
            if (Directory.Exists(candidate))
                return candidate;
            dir = dir.Parent;
        }

        throw new DirectoryNotFoundException("src/BuggyApi/Bugs");
    }

    private sealed record HttpResult(HttpStatusCode Status, string Body);
}
