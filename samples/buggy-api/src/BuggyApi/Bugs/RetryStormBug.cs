namespace BuggyApi.Bugs;

public static class RetryStormBug
{
    public static async Task<IResult> Check(
        HttpContext context,
        IHttpClientFactory httpFactory,
        BugToggles bugs,
        CancellationToken cancellationToken)
    {
        var client = httpFactory.CreateClient("deps");
        if (!bugs.RetryStorm)
        {
            using var ok = await client.GetAsync(Endpoint(context, "/internal/ok"), cancellationToken);
            return Results.Ok(new { status = (int)ok.StatusCode, calls = 1 });
        }

        // HEALBOT-SAMPLE-BUG: RetryStorm calls a failing dependency in a tight loop with no backoff.
        var failures = 0;
        var attempts = Math.Clamp(bugs.RetryCount, 1, 50);
        for (var attempt = 0; attempt < attempts; attempt++)
        {
            using var response = await client.GetAsync(Endpoint(context, "/internal/fail"), cancellationToken);
            if (!response.IsSuccessStatusCode)
                failures++;
        }

        throw new InvalidOperationException($"RetryStorm gave up after {failures} failed dependency calls");
    }

    private static Uri Endpoint(HttpContext context, string path)
    {
        var websiteHost = Environment.GetEnvironmentVariable("WEBSITE_HOSTNAME");
        var root = string.IsNullOrEmpty(websiteHost)
            ? $"{context.Request.Scheme}://{context.Request.Host}"
            : "https://" + websiteHost;
        return new Uri(root + path);
    }
}
