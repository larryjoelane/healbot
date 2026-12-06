using BuggyApi.Data;
using Microsoft.EntityFrameworkCore;

namespace BuggyApi.Bugs;

public static class OffByOneBug
{
    public static async Task<IResult> List(CatalogDb db, BugToggles bugs, CancellationToken cancellationToken)
    {
        var widgets = await db.Widgets.AsNoTracking()
            .OrderBy(row => row.Id)
            .Select(row => new WidgetRow { Id = row.Id, Name = row.Name, Sku = row.Sku })
            .ToListAsync(cancellationToken);

        if (!bugs.OffByOne)
            return Results.Ok(widgets);

        // HEALBOT-SAMPLE-BUG: OffByOne reads one past the last element of the list.
        var items = widgets.ToArray();
        var extra = items[items.Length];
        widgets.Add(extra);
        return Results.Ok(widgets);
    }
}
