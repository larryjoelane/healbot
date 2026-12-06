using BuggyApi.Data;
using Microsoft.EntityFrameworkCore;

namespace BuggyApi.Bugs;

public static class NullRefBug
{
    public static async Task<IResult> Get(CatalogDb db, int id, BugToggles bugs, CancellationToken cancellationToken)
    {
        var widget = await db.Widgets.AsNoTracking().FirstOrDefaultAsync(row => row.Id == id, cancellationToken);
        if (!bugs.NullRef)
        {
            if (widget is null)
                return Results.NotFound();
            return Results.Ok(new WidgetRow { Id = widget.Id, Name = widget.Name, Sku = widget.Sku });
        }

        // HEALBOT-SAMPLE-BUG: NullRef treats a missing widget as present and dereferences it.
        var name = widget!.Name.Trim();
        return Results.Ok(new { id, name });
    }
}
