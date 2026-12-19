# Dev Session Spec: Multi-View OPML Export

## Current State

`linkding-to-opml export` produces exactly one OPML file per run: it fetches
bookmarks from Linkding (optionally filtered by tags), discovers RSS/Atom feeds
from those bookmark URLs, and writes a single document described by `output`.

One container invocation therefore equals one OPML file. Producing several
scoped lists from the same bookmark collection means running the whole export
several times, each repeating the paged fetch and the concurrent feed-discovery
pass.

## Goal

Let one export run produce **several scoped OPML files** — a "view" per file —
from a **single fetch and a single discovery pass**, with an optional
per-view restriction to bookmarks marked *shared* in Linkding.

This exists to serve a specific need: a blogroll for a public site, sourced from
Linkding bookmarks and delivered as OPML, must be publishable without exposing
private reading. The private feed list consumed by an aggregator must keep
behaving exactly as it does today.

## Requirements

### Core Functionality

- A views config file describes N views, each with an output path, a title, an
  optional tag set, and an optional `shared_only` flag.
- One run fetches bookmarks once and discovers feeds once; each view then
  *selects* results from that shared pool.
- The existing single-output path is unchanged. A run without a views file
  behaves exactly as before, including cache usage.

### Filtering Semantics

- A view's `tags` are ANDed: a bookmark must carry every listed tag. Matching is
  case-insensitive, and a leading `#` (Linkding's search syntax) is accepted.
- `shared_only` restricts a view to bookmarks marked shared in Linkding.
- An empty tag list means every fetched bookmark is eligible.

### Correctness and Safety

- **No cache leak into a published view.** The discovery cache keys on bookmark
  URL and stores only a feed URL and title; it records nothing about sharing. A
  cached entry for an unshared bookmark must not reach a shared-only view.
- **Never blank a served file.** A view that selects no feeds is an error, not
  an empty document written over a previously good one.
- **Atomic writes.** Each OPML is staged in a temporary file and renamed into
  place, so a concurrent reader never observes a partial document.
- **Fail fast on a bad views file.** Missing required fields, a title carrying
  OPML-unfriendly characters, and two views writing the same path are all
  rejected before any file is written.

### Configuration Options

#### CLI Arguments

- `--views-file PATH`: multi-view config file. Supersedes `--output`/`--tags`.
- `--shared-only`: single-view path only; export just shared bookmarks.

#### Config File / Environment

- `views_file` (`LINKDING_TO_OPML_VIEWS_FILE`)
- `shared_only` (`LINKDING_TO_OPML_SHARED_ONLY`)

### Out of Scope

- Changing how the discovery cache is keyed or stored.
- Any network fetch of view definitions.
- Per-view concurrency or cache-age overrides (a shared-only view forces fresh
  discovery for the whole run instead).

## Success Criteria

- A views file with a private view and a shared-only view yields two OPML files
  from one fetch and one discovery pass.
- An unshared bookmark never appears in a shared-only view, including when a
  cached discovery for it already exists.
- A run without a views file is byte-for-byte equivalent in behaviour to the
  previous release.
- `go test -race ./...` and `golangci-lint` pass.
