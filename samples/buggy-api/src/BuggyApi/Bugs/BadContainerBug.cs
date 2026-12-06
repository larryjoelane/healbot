using Azure.Storage.Blobs;

namespace BuggyApi.Bugs;

public sealed record NoteRequest(string? Name, string? Body);

public static class BadContainerBug
{
    public const string MissingContainer = "missing-notes-container";

    public static async Task<IResult> Upload(BlobServiceClient blobs, BugToggles bugs, NoteRequest note, CancellationToken cancellationToken)
    {
        var containerName = string.IsNullOrWhiteSpace(bugs.StorageContainer) ? "notes" : bugs.StorageContainer;
        if (bugs.BadContainer)
        {
            // HEALBOT-SAMPLE-BUG: BadContainer requests a container this sample never creates.
            containerName = MissingContainer;
        }

        var container = blobs.GetBlobContainerClient(containerName);
        var blobName = string.IsNullOrWhiteSpace(note.Name)
            ? Guid.NewGuid().ToString("n") + ".txt"
            : note.Name;
        await container.UploadBlobAsync(blobName, BinaryData.FromString(note.Body ?? ""), cancellationToken);
        return Results.Ok(new { container = containerName, blob = blobName });
    }
}
