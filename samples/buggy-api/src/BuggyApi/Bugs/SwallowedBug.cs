using System.Globalization;
using BuggyApi.Data;
using Microsoft.EntityFrameworkCore;

namespace BuggyApi.Bugs;

public sealed class SwallowedBug
{
    private SwallowedBug()
    {
    }

    internal static Task? LastAudit;

    public static async Task<IResult> Handle(CatalogDb db, int id, BugToggles bugs, ILogger<SwallowedBug> logger, CancellationToken cancellationToken)
    {
        var widget = await db.Widgets.AsNoTracking().FirstOrDefaultAsync(row => row.Id == id, cancellationToken);
        if (widget is null)
            return Results.NotFound();
        if (!bugs.Swallowed)
            return Results.Ok(new { id = widget.Id, price = widget.Sku.Length * 10 });

        try
        {
            var body = await db.Notes.AsNoTracking()
                .Where(note => note.WidgetId == widget.Id)
                .Select(note => note.Body)
                .FirstAsync(cancellationToken);
            var price = decimal.Parse(body, CultureInfo.InvariantCulture);
            return Results.Ok(new { id = widget.Id, price });
        }
        catch (Exception ex)
        {
            // HEALBOT-SAMPLE-BUG: Swallowed drops the pricing exception, does not await the audit write, and returns HTTP 200 with price 0.
            logger.LogWarning("Swallowed pricing failure for widget {WidgetId} and returned price 0", widget.Id);
            _ = LastAudit = WriteAuditAsync(ex);
            return Results.Ok(new { id = widget.Id, price = 0 });
        }
    }

    private static async Task WriteAuditAsync(Exception ex)
    {
        await Task.Yield();
        throw new InvalidOperationException("audit write failed: " + ex.Message, ex);
    }
}
