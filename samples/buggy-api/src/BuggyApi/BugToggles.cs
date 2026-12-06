using System.Text.Json.Serialization;

namespace BuggyApi;

// App settings use the form Bugs__NullRef=true. The admin routes mutate this
// singleton until the process restarts, which on F1 happens whenever the worker
// is idle because Always On is not available.
public sealed class BugToggles
{
    public bool NullRef { get; set; }
    public bool OffByOne { get; set; }
    public bool SqlBadColumn { get; set; }
    public bool NPlusOne { get; set; }
    public bool SqlInjection { get; set; }
    public bool SecretInLogs { get; set; }
    public bool SlowLeak { get; set; }
    public bool Swallowed { get; set; }
    public bool BadContainer { get; set; }
    public bool RetryStorm { get; set; }

    public int SlowLeakMegabytes { get; set; } = 16;
    public int SlowLeakDelaySeconds { get; set; } = 20;
    public int RetryCount { get; set; } = 15;
    public string StorageContainer { get; set; } = "notes";

    [JsonIgnore]
    public string AdminToken { get; set; } = "";

    public void Apply(BugPatch patch)
    {
        if (patch.NullRef is { } nullRef) NullRef = nullRef;
        if (patch.OffByOne is { } offByOne) OffByOne = offByOne;
        if (patch.SqlBadColumn is { } sqlBadColumn) SqlBadColumn = sqlBadColumn;
        if (patch.NPlusOne is { } nPlusOne) NPlusOne = nPlusOne;
        if (patch.SqlInjection is { } sqlInjection) SqlInjection = sqlInjection;
        if (patch.SecretInLogs is { } secretInLogs) SecretInLogs = secretInLogs;
        if (patch.SlowLeak is { } slowLeak) SlowLeak = slowLeak;
        if (patch.Swallowed is { } swallowed) Swallowed = swallowed;
        if (patch.BadContainer is { } badContainer) BadContainer = badContainer;
        if (patch.RetryStorm is { } retryStorm) RetryStorm = retryStorm;
    }

    public void Reset()
    {
        NullRef = false;
        OffByOne = false;
        SqlBadColumn = false;
        NPlusOne = false;
        SqlInjection = false;
        SecretInLogs = false;
        SlowLeak = false;
        Swallowed = false;
        BadContainer = false;
        RetryStorm = false;
    }

    public BugSnapshot Snapshot() => new(
        NullRef,
        OffByOne,
        SqlBadColumn,
        NPlusOne,
        SqlInjection,
        SecretInLogs,
        SlowLeak,
        Swallowed,
        BadContainer,
        RetryStorm);

    public static IResult? Gate(BugToggles bugs, HttpRequest request)
    {
        if (string.IsNullOrEmpty(bugs.AdminToken))
            return Results.NotFound();
        if (!string.Equals(request.Headers["X-Admin-Token"].ToString(), bugs.AdminToken, StringComparison.Ordinal))
            return Results.Unauthorized();
        return null;
    }
}

public sealed class BugPatch
{
    public bool? NullRef { get; set; }
    public bool? OffByOne { get; set; }
    public bool? SqlBadColumn { get; set; }
    public bool? NPlusOne { get; set; }
    public bool? SqlInjection { get; set; }
    public bool? SecretInLogs { get; set; }
    public bool? SlowLeak { get; set; }
    public bool? Swallowed { get; set; }
    public bool? BadContainer { get; set; }
    public bool? RetryStorm { get; set; }
}

public sealed record BugSnapshot(
    bool NullRef,
    bool OffByOne,
    bool SqlBadColumn,
    bool NPlusOne,
    bool SqlInjection,
    bool SecretInLogs,
    bool SlowLeak,
    bool Swallowed,
    bool BadContainer,
    bool RetryStorm);
