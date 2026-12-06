using System.Text.Json.Serialization;
using Microsoft.EntityFrameworkCore;

namespace BuggyApi.Data;

public sealed class Widget
{
    public int Id { get; set; }
    public string Name { get; set; } = "";
    public string Sku { get; set; } = "";
    public List<Note> Notes { get; set; } = [];
}

public sealed class Note
{
    public int Id { get; set; }
    public int WidgetId { get; set; }
    public string Body { get; set; } = "";

    [JsonIgnore]
    public Widget? Widget { get; set; }
}

public sealed class WidgetRow
{
    public int Id { get; set; }
    public string Name { get; set; } = "";
    public string Sku { get; set; } = "";
}

public sealed class CatalogDb(DbContextOptions<CatalogDb> options) : DbContext(options)
{
    public DbSet<Widget> Widgets => Set<Widget>();
    public DbSet<Note> Notes => Set<Note>();

    protected override void OnModelCreating(ModelBuilder modelBuilder)
    {
        modelBuilder.Entity<Widget>().ToTable("Widgets");
        modelBuilder.Entity<Note>().ToTable("Notes");
        modelBuilder.Entity<Widget>()
            .HasMany(widget => widget.Notes)
            .WithOne(note => note.Widget!)
            .HasForeignKey(note => note.WidgetId);
    }
}
