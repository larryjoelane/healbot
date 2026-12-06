using System.Data;
using BuggyApi.Data;
using Dapper;
using Microsoft.EntityFrameworkCore;

namespace BuggyApi.Bugs;

public static class SqlInjectionBug
{
    public static async Task<IResult> Search(CatalogDb db, string? q, BugToggles bugs, CancellationToken cancellationToken)
    {
        if (string.IsNullOrEmpty(q))
            return Results.BadRequest(new { error = "q is required" });

        var connection = db.Database.GetDbConnection();
        if (connection.State != ConnectionState.Open)
            await connection.OpenAsync(cancellationToken);

        IEnumerable<WidgetRow> rows;
        if (bugs.SqlInjection)
        {
            // HEALBOT-SAMPLE-BUG: SqlInjection concatenates the caller's text into SQL. This database is the sample catalog only.
            var sql = "SELECT Id, Name, Sku FROM Widgets WHERE Name LIKE '%" + q + "%'";
            rows = await connection.QueryAsync<WidgetRow>(new CommandDefinition(sql, cancellationToken: cancellationToken));
        }
        else
        {
            rows = await connection.QueryAsync<WidgetRow>(new CommandDefinition(
                "SELECT Id, Name, Sku FROM Widgets WHERE Name LIKE @term",
                new { term = "%" + q + "%" },
                cancellationToken: cancellationToken));
        }

        return Results.Ok(rows);
    }
}
