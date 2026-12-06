using BuggyApi.Data;
using Microsoft.EntityFrameworkCore;

namespace BuggyApi.Bugs;

public sealed record WidgetNotes(int Id, string Name, IReadOnlyList<string> Notes);

public static class NPlusOneBug
{
    public static async Task<IResult> WithNotes(CatalogDb db, BugToggles bugs, CancellationToken cancellationToken)
    {
        if (!bugs.NPlusOne)
        {
            var eager = await db.Widgets.AsNoTracking()
                .Include(widget => widget.Notes)
                .OrderBy(widget => widget.Id)
                .ToListAsync(cancellationToken);
            return Results.Ok(eager.Select(widget => new WidgetNotes(
                widget.Id,
                widget.Name,
                widget.Notes.Select(note => note.Body).ToList())));
        }

        // HEALBOT-SAMPLE-BUG: NPlusOne loads each widget's notes with its own query.
        var widgets = await db.Widgets.AsNoTracking().OrderBy(widget => widget.Id).ToListAsync(cancellationToken);
        var result = new List<WidgetNotes>(widgets.Count);
        foreach (var widget in widgets)
        {
            var notes = await db.Notes.AsNoTracking()
                .Where(note => note.WidgetId == widget.Id)
                .Select(note => note.Body)
                .ToListAsync(cancellationToken);
            result.Add(new WidgetNotes(widget.Id, widget.Name, notes));
        }

        return Results.Ok(result);
    }
}
