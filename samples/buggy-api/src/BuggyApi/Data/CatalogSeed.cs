using Microsoft.EntityFrameworkCore;

namespace BuggyApi.Data;

public static class CatalogSeed
{
    private static readonly SemaphoreSlim Gate = new(1, 1);

    public static async Task EnsureAsync(CatalogDb db, CancellationToken cancellationToken)
    {
        await Gate.WaitAsync(cancellationToken);
        try
        {
            await db.Database.EnsureCreatedAsync(cancellationToken);
            if (await db.Widgets.AnyAsync(cancellationToken))
                return;

            db.Widgets.AddRange(
                new Widget
                {
                    Name = "bolt",
                    Sku = "BOLT-1",
                    Notes = [new Note { Body = "loose bolt" }],
                },
                new Widget
                {
                    Name = "gear",
                    Sku = "GEAR-2",
                    Notes = [new Note { Body = "spare gear" }],
                },
                new Widget
                {
                    Name = "axle",
                    Sku = "AXLE-3",
                    Notes = [new Note { Body = "rear axle" }],
                });
            await db.SaveChangesAsync(cancellationToken);
        }
        finally
        {
            Gate.Release();
        }
    }
}

public sealed class CatalogSeedHostedService(
    IServiceScopeFactory scopes,
    IConfiguration configuration,
    ILogger<CatalogSeedHostedService> logger) : IHostedService
{
    public Task StartAsync(CancellationToken cancellationToken)
    {
        if (configuration.GetValue("Seed:Block", false))
            return RunAsync(cancellationToken);

        // F1 has no Always On. Blocking startup on a paused free-tier database
        // would burn the request budget before /health can answer.
        _ = Task.Run(() => RunAsync(cancellationToken), cancellationToken);
        return Task.CompletedTask;
    }

    public Task StopAsync(CancellationToken cancellationToken) => Task.CompletedTask;

    private async Task RunAsync(CancellationToken cancellationToken)
    {
        const int attempts = 3;
        for (var attempt = 1; attempt <= attempts; attempt++)
        {
            try
            {
                await using var scope = scopes.CreateAsyncScope();
                var db = scope.ServiceProvider.GetRequiredService<CatalogDb>();
                await CatalogSeed.EnsureAsync(db, cancellationToken);
                return;
            }
            catch (OperationCanceledException) when (cancellationToken.IsCancellationRequested)
            {
                return;
            }
            catch (Exception ex)
            {
                if (attempt == attempts)
                {
                    logger.LogError(ex, "Catalog database is not ready. SQL routes fail until Azure SQL accepts connections.");
                    return;
                }

                logger.LogWarning(ex, "Catalog seed attempt {Attempt} failed.", attempt);
                try
                {
                    await Task.Delay(TimeSpan.FromSeconds(5), cancellationToken);
                }
                catch (OperationCanceledException)
                {
                    return;
                }
            }
        }
    }
}
