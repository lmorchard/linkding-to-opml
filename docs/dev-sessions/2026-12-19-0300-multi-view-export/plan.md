# Dev Session Plan: Multi-View OPML Export

## Approach

Fetch once, discover once, then filter per view. The exporter already separates
"what bookmarks" from "what OPML", so the change is mostly about turning one
output into N while keeping the single-output path untouched.

```
tagQuery = union of every view's tags      -> ONE paged fetch
ProcessBookmarks(bookmarks, cache, ...)    -> ONE discovery pass, shared cache
for each view:
    results where bookmark matches view    -> pure filter, no network
    GenerateOPML(selection, view.Title)    -> view.output
```

The alternative — looping the whole export per view — would repeat the paged
fetch and the concurrent discovery pass N times, multiplying load on the
Linkding instance for no gain.

## Steps

1. **Carry the `shared` flag.** `internal/linkding/client.go`'s `Bookmark`
   already sits downstream of `go-linkding`'s own struct, which exposes
   `Shared bool` (`json:"shared"`). Add the field and populate it at the three
   conversion sites. Keep `FetchBookmarks(tags)`'s signature: filtering happens
   in the views layer, so no existing call site changes.

2. **Make writes atomic.** `WriteOPML` currently `os.Create`s the destination,
   which truncates a live file before the new document is written. Stage in a
   temp file in the same directory, then `os.Rename` into place.

3. **New `internal/views` package.** `View`/`ViewsFile` types, a loader over an
   isolated Viper instance (so it cannot disturb global config), validation,
   tag normalisation, and the selection logic.

4. **Wire the CLI.** `--views-file` and `--shared-only` flags, the two config
   fields, and a dispatch in `runExport` that keeps the original path intact.

5. **Docs.** `views.example.yaml`, README sections, and the example config.

## Design Notes

### Why selection lives in its own package

`FeedDiscoveryResult` carries only a bookmark URL; whether a bookmark carries a
tag, or is shared, lives on the bookmark. `views` therefore takes the fetched
bookmarks as an index and joins the two. That keeps `feeds` unaware of views
and keeps the join testable without a network.

### The cache/shared interaction

`cache.Get(url, maxAge)` returns a stored feed URL and title, or a "failed"
marker, keyed by bookmark URL. Nothing in the cache records sharing. Serving a
cached entry for an unshared bookmark into a shared-only view would publish a
feed that was never shared.

Two options were weighed:

- **Per-URL cache suppression.** Skip cached entries for unshared bookmarks.
  More precise, but it plumbs view knowledge into the discovery loop.
- **Force fresh discovery for the run.** `isStale` is `since(ts) > maxAge`, so
  `maxAge = 0` makes every entry stale. A shared-only view anywhere sets it.

The second is chosen: it is one line, impossible to misapply per URL, and it
costs only extra fetches on runs that publish. The single-view path never takes
this branch, so a private export keeps its cache.

### Fail closed on an empty view

Writing an empty OPML over a served one is a silent outage: the file still
exists and still parses, it is just blank. A view that selects nothing aborts
the run with a clear error instead. The cost is that adding a new view whose tag
is not yet used fails the whole export — which is the correct direction to fail,
since the alternative is publishing an empty list.

### Ordering

Views are processed in file order, and each output is written atomically as it
is produced. All selection happens before any write, so a selection error
surfaces before the first file is touched.

## Testing

- `internal/linkding`: a fake server already exists; extend its bookmark shape
  with `shared` and assert the flag survives conversion.
- `internal/opml`: no temp-file leftovers, nested output directory creation, and
  atomic replacement of an existing document.
- `internal/views`: load/validate/normalise, duplicate-output rejection, union
  tags, fresh-discovery detection, and selection under tag/shared filters.
- `cmd`: the shared-bookmark filter, including nil entries.

Run with `go test -v -race ./...` plus `golangci-lint run` — the CI gate.
