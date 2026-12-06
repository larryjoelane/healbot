using System.Collections.Concurrent;
using System.Data.Common;
using System.Net;
using Azure;
using System.Net.Http.Headers;
using System.Text;
using Azure.Core.Pipeline;
using Azure.Storage;
using Azure.Storage.Blobs;
using BuggyApi.Bugs;
using BuggyApi.Data;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Mvc.Testing;
using Microsoft.AspNetCore.TestHost;
using Microsoft.Data.Sqlite;
using Microsoft.EntityFrameworkCore;
using Microsoft.EntityFrameworkCore.Diagnostics;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Logging;

namespace BuggyApi.Tests;

public sealed class ApiFactory : WebApplicationFactory<Program>
{
    private readonly SqliteConnection _connection = new("Data Source=file:buggyapi-tests?mode=memory&cache=shared");
    private HttpClient? _client;

    public CountingInterceptor Queries { get; } = new();
    public LogCapture Logs { get; } = new();
    public CallCounter Calls { get; } = new();
    public HttpClient Client => _client ??= CreateClient();

    public ApiFactory()
    {
        _connection.Open();
    }

    protected override void ConfigureWebHost(IWebHostBuilder builder)
    {
        builder.UseEnvironment("Production");
        builder.UseSetting("Seed:Block", "true");
        builder.UseSetting("Bugs:AdminToken", "test-admin");
        builder.UseSetting("Bugs:SlowLeakMegabytes", "1");
        builder.UseSetting("Bugs:SlowLeakDelaySeconds", "0");
        builder.UseSetting("ConnectionStrings:Sql", "Server=localhost;Database=BuggyCatalog;Trusted_Connection=True;TrustServerCertificate=True");
        builder.UseSetting("ConnectionStrings:Storage", "");

        builder.ConfigureLogging(logging => logging.AddProvider(Logs));
        builder.ConfigureTestServices(services =>
        {
            RemoveDbContext(services);
            services.AddDbContext<CatalogDb>(options => options.UseSqlite(_connection).AddInterceptors(Queries));
            services.AddSingleton(CreateBlobs());
            services.AddHttpClient("deps").ConfigurePrimaryHttpMessageHandler(() => new LoopbackHandler(Calls));
        });
    }

    protected override void Dispose(bool disposing)
    {
        if (disposing)
        {
            _client?.Dispose();
            _connection.Dispose();
        }

        base.Dispose(disposing);
    }

    private static void RemoveDbContext(IServiceCollection services)
    {
        var doomed = services.Where(descriptor =>
            descriptor.ServiceType == typeof(CatalogDb)
            || descriptor.ServiceType == typeof(DbContextOptions<CatalogDb>)
            || descriptor.ServiceType == typeof(DbContextOptions)
            || (descriptor.ServiceType.IsGenericType
                && descriptor.ServiceType.GenericTypeArguments.Contains(typeof(CatalogDb)))).ToList();
        foreach (var descriptor in doomed)
            services.Remove(descriptor);
    }

    private static BlobServiceClient CreateBlobs()
    {
        var options = new BlobClientOptions
        {
            Transport = new HttpClientTransport(new HttpClient(new StubBlobHandler(), disposeHandler: true)),
        };
        options.Retry.MaxRetries = 0;
        return new BlobServiceClient(
            new Uri("https://buggytest.blob.core.windows.net"),
            new AzureSasCredential("sv=2024-11-04&sig=not-a-real-signature&spr=https"),
            options);
    }
}

public sealed class CountingInterceptor : DbCommandInterceptor
{
    public int Count;

    public override InterceptionResult<DbDataReader> ReaderExecuting(
        DbCommand command,
        CommandEventData eventData,
        InterceptionResult<DbDataReader> result)
    {
        Interlocked.Increment(ref Count);
        return base.ReaderExecuting(command, eventData, result);
    }

    public override ValueTask<InterceptionResult<DbDataReader>> ReaderExecutingAsync(
        DbCommand command,
        CommandEventData eventData,
        InterceptionResult<DbDataReader> result,
        CancellationToken cancellationToken = default)
    {
        Interlocked.Increment(ref Count);
        return base.ReaderExecutingAsync(command, eventData, result, cancellationToken);
    }
}

public sealed class CallCounter
{
    public int Ok;
    public int Fail;

    public void Reset()
    {
        Interlocked.Exchange(ref Ok, 0);
        Interlocked.Exchange(ref Fail, 0);
    }
}

public sealed class LoopbackHandler(CallCounter counter) : HttpMessageHandler
{
    protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken cancellationToken)
    {
        var path = request.RequestUri?.AbsolutePath ?? "";
        if (path.Contains("/internal/fail", StringComparison.Ordinal))
        {
            Interlocked.Increment(ref counter.Fail);
            return Task.FromResult(new HttpResponseMessage(HttpStatusCode.InternalServerError));
        }

        Interlocked.Increment(ref counter.Ok);
        return Task.FromResult(new HttpResponseMessage(HttpStatusCode.OK));
    }
}

public sealed class StubBlobHandler : HttpMessageHandler
{
    protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken cancellationToken)
    {
        var path = request.RequestUri?.AbsolutePath ?? "";
        if (path.Contains(BadContainerBug.MissingContainer, StringComparison.Ordinal))
        {
            var missing = new HttpResponseMessage(HttpStatusCode.NotFound)
            {
                Content = new StringContent(
                    "<Error><Code>ContainerNotFound</Code><Message>The container does not exist.</Message></Error>",
                    Encoding.UTF8,
                    "application/xml"),
            };
            missing.Headers.TryAddWithoutValidation("x-ms-request-id", "stub");
            missing.Headers.TryAddWithoutValidation("x-ms-error-code", "ContainerNotFound");
            return Task.FromResult(missing);
        }

        var created = new HttpResponseMessage(HttpStatusCode.Created)
        {
            Content = new StringContent(string.Empty),
        };
        created.Headers.TryAddWithoutValidation("x-ms-request-id", "stub");
        created.Headers.ETag = new EntityTagHeaderValue("\"stub\"");
        created.Content.Headers.ContentLength = 0;
        return Task.FromResult(created);
    }
}

public sealed class LogCapture : ILoggerProvider
{
    public ConcurrentQueue<string> Lines { get; } = new();

    public ILogger CreateLogger(string categoryName) => new Logger(Lines);

    public void Dispose()
    {
    }

    private sealed class Logger(ConcurrentQueue<string> lines) : ILogger
    {
        public IDisposable? BeginScope<TState>(TState state) where TState : notnull => null;

        public bool IsEnabled(LogLevel logLevel) => true;

        public void Log<TState>(LogLevel logLevel, EventId eventId, TState state, Exception? exception, Func<TState, Exception?, string> formatter)
            => lines.Enqueue(formatter(state, exception));
    }
}
