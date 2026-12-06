using BuggyApi.Data;
using Microsoft.EntityFrameworkCore;

namespace BuggyApi.Bugs;

public sealed class PriceReport
{
    public int Id { get; set; }
    public string Name { get; set; } = "";
    public decimal UnitPrice { get; set; }
}

public static class SqlBadColumnBug
{
    public static async Task<IResult> Prices(CatalogDb db, BugToggles bugs, CancellationToken cancellationToken)
    {
        if (!bugs.SqlBadColumn)
        {
            var safe = await db.Widgets.AsNoTracking()
                .OrderBy(row => row.Id)
                .Select(row => new PriceReport { Id = row.Id, Name = row.Name, UnitPrice = 10 })
                .ToListAsync(cancellationToken);
            return Results.Ok(safe);
        }

        // HEALBOT-SAMPLE-BUG: SqlBadColumn selects UnitPrice, which is not a column on Widgets.
        var broken = await db.Database
            .SqlQueryRaw<PriceReport>("SELECT Id, Name, UnitPrice FROM Widgets")
            .ToListAsync(cancellationToken);
        return Results.Ok(broken);
    }
}
