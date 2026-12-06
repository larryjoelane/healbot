namespace BuggyApi.Bugs;

public static class SlowLeakBug
{
    internal static List<byte[]> Retained { get; } = [];

    internal static void Reset()
    {
        lock (Retained)
            Retained.Clear();
    }

    public static async Task<IResult> Handle(BugToggles bugs, CancellationToken cancellationToken)
    {
        if (!bugs.SlowLeak)
            return Results.Ok(new { status = "fast" });

        var megabytes = Math.Clamp(bugs.SlowLeakMegabytes, 1, 64);
        var seconds = Math.Max(0, bugs.SlowLeakDelaySeconds);
        // HEALBOT-SAMPLE-BUG: SlowLeak keeps every buffer it allocates and then fails the request.
        var buffer = new byte[megabytes * 1024 * 1024];
        lock (Retained)
            Retained.Add(buffer);
        if (seconds > 0)
            await Task.Delay(TimeSpan.FromSeconds(seconds), cancellationToken);
        throw new TimeoutException("SlowLeak held the request past the latency budget");
    }
}
