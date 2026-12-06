namespace BuggyApi.Bugs;

public sealed class SecretLogBug
{
    private SecretLogBug()
    {
    }

    public static IResult Handle(BugToggles bugs, IConfiguration configuration, ILogger<SecretLogBug> logger)
    {
        if (!bugs.SecretInLogs)
            return Results.Ok(new { logged = false });

        var connectionString = configuration.GetConnectionString("Sql") ?? "";
        // HEALBOT-SAMPLE-BUG: SecretInLogs writes the SQL connection string into the application log.
        logger.LogWarning("Db connection string is {ConnectionString}", connectionString);
        return Results.Ok(new { logged = true });
    }
}
