# linkding-to-opml

A bidirectional command-line tool for working with [Linkding](https://github.com/sissbruecker/linkding) bookmarks and OPML feeds:

- **Export**: Fetch bookmarks from Linkding, discover RSS/Atom feeds, and export as OPML
- **Import**: Convert OPML feeds to HTML bookmarks for importing into Linkding

## Features

### Export (Linkding → OPML)
- 🔗 Fetches bookmarks from Linkding API with optional tag filtering
- 📡 Automatically discovers RSS/Atom feeds using standard autodiscovery methods
- 📄 Generates OPML 2.0 compatible files for feed readers
- 💾 Intelligent caching system to avoid repeated network requests
- 🔓 Optional `--shared-only` filter, for exports that are served publicly
- 🗂️ Optional multi-view export: several scoped OPML files in one pass

### Import (OPML → Linkding)
- 📥 Converts OPML feeds to HTML bookmark files
- 🔍 Discovers website URLs from RSS/Atom feeds
- 🏷️ Supports adding tags to all imported bookmarks
- 📋 Generates Netscape HTML format compatible with Linkding import

### Shared Features
- ⚡ Concurrent processing for fast operation (configurable worker pool)
- 🛡️ Comprehensive error handling and logging
- ⚙️ Flexible configuration via YAML files or command-line flags

## Installation

### From Source

```bash
git clone <repository-url>
cd linkding-to-opml
go build -o linkding-to-opml
```

## Quick Start

### Export (Linkding → OPML)

1. **Basic usage with command-line flags:**
   ```bash
   ./linkding-to-opml export \
     --linkding-url https://your-linkding-instance.com \
     --linkding-token your-api-token
   ```

2. **Using a configuration file:**
   ```bash
   # Copy the example configuration
   cp linkding-to-opml.yaml.example linkding-to-opml.yaml

   # Edit with your settings
   nano linkding-to-opml.yaml

   # Run the export
   ./linkding-to-opml export
   ```

### Import (OPML → Linkding)

1. **Convert OPML to HTML bookmarks:**
   ```bash
   ./linkding-to-opml tohtml feeds.opml bookmarks.html
   ```

2. **Add tags to imported bookmarks:**
   ```bash
   ./linkding-to-opml tohtml --tags "imported,rss" feeds.opml bookmarks.html
   ```

3. **Import the HTML file into Linkding:**
   - Open your Linkding web interface
   - Go to Settings → Import
   - Upload the generated `bookmarks.html` file
   - Linkding will import the bookmarks with deduplication

## Configuration

### Configuration File

Create a `linkding-to-opml.yaml` file in your current directory:

```yaml
# Required: Linkding API settings
linkding:
  token: "your-api-token-here"
  url: "https://your-linkding-instance.com"
  timeout: "30s"

# Optional: Cache settings
cache:
  file_path: "./linkding-to-opml.gob"
  max_age: 720  # hours (30 days)

# Optional: HTTP client settings
http:
  timeout: "30s"
  user_agent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
  max_redirects: 3

# Optional: Processing settings
output: "feeds.opml"
concurrency: 16
tags: []  # Empty = all bookmarks
shared_only: false  # true = only bookmarks marked shared in Linkding

# Optional: export several scoped OPML files in one pass. When set this
# supersedes `output` and `tags` above. See views.example.yaml.
# views_file: "views.yaml"

# Optional: Logging
verbose: false
debug: false
quiet: false
```

### Command-Line Flags

All configuration options can be overridden with command-line flags:

```bash
# Required
--linkding-token string     Linkding API token
--linkding-url string       Linkding server URL

# Optional
--tags strings              Filter by tags (comma-separated)
--output string             Output OPML file path (default: feeds.opml)
--shared-only               Only export bookmarks marked shared in Linkding
--views-file string         Multi-view config: one scoped OPML per view, one pass
--cache string              Cache file path
--max-age int               Cache max-age in hours (default: 720)
--concurrency int           Number of concurrent workers (default: 16)
--config string             Configuration file path

# Logging
--verbose                   Enable verbose logging
--debug                     Enable debug logging  
--quiet                     Suppress summary output
```

## Usage Examples

### Export Examples (Linkding → OPML)

#### Export all bookmarks
```bash
./linkding-to-opml export --linkding-url https://linkding.example.com --linkding-token abc123
```

#### Export bookmarks with specific tags (AND operation)
```bash
./linkding-to-opml export --tags "rss,tech" --output tech-feeds.opml
```

#### Use custom cache location and max-age
```bash
./linkding-to-opml export --cache /tmp/my-cache.gob --max-age 168  # 1 week
```

#### Enable verbose logging to see progress
```bash
./linkding-to-opml export --verbose
```

#### Export with custom concurrency
```bash
./linkding-to-opml export --concurrency 8  # Use 8 workers instead of 16
```

#### Export only bookmarks you have marked shared
```bash
./linkding-to-opml export --shared-only
```

#### Export several scoped OPML files in one pass

Use a views file when you want more than one OPML from the same bookmarks — for
example a private feed list plus a public blogroll. The whole collection is
fetched once and feeds are discovered once, then each view selects the
bookmarks that match it:

```yaml
# views.yaml
views:
  - output: /out/opml/feeds.opml
    title: Feeds exported from Linkding
    tags: []
    shared_only: false
  - output: /out/opml/blogroll.opml
    title: Blogroll
    tags: [blogroll]
    shared_only: true
```

```bash
./linkding-to-opml export --views-file views.yaml
```

Each view's `tags` are ANDed (a bookmark must carry all of them) and
case-insensitive; a leading `#` is accepted and ignored. `shared_only` restricts
a view to bookmarks marked shared in Linkding. Because the discovery cache stores
no record of sharing, **any shared-only view forces fresh feed discovery for the
whole run** — so keep `shared_only: false` on views that do not need it.

A view that selects no feeds is treated as an error rather than writing an empty
OPML, so a served file is never silently blanked. Writes are atomic: each OPML is
staged in a temporary file and renamed into place, so a reader fetching one
mid-run sees either the previous document or the complete new one.

### Import Examples (OPML → Linkding)

#### Basic OPML to HTML conversion
```bash
./linkding-to-opml tohtml feeds.opml bookmarks.html
```

#### Preview conversion without creating file
```bash
./linkding-to-opml tohtml --dry-run feeds.opml bookmarks.html
```

#### Add tags to all converted bookmarks
```bash
./linkding-to-opml tohtml --tags "imported,feeds" my-feeds.opml import.html
```

#### Use custom concurrency for feed processing
```bash
./linkding-to-opml tohtml --concurrency 8 feeds.opml bookmarks.html
```

#### Process with verbose logging
```bash
./linkding-to-opml tohtml --verbose feeds.opml bookmarks.html
```

## Container Usage (One-Shot)

The container image runs `export` once by default using environment variables (no YAML file required), storing cache state under `/data` and writing `/out/feeds.opml`:

```bash
docker build -t linkding-to-opml .
docker run --rm \
  -e LINKDING_URL=http://linkding:9090 \
  -e LINKDING_TOKEN=... \
  -e LINKDING_TO_OPML_TAGS=feeds:subscriptions \
  -v /path/to/data:/data \
  -v /path/to/out:/out \
  linkding-to-opml
```

For standalone scheduled use outside an orchestrator, drive the one-shot container from host cron (e.g. `55 * * * * docker run --rm ... linkding-to-opml`).

Every configuration option has an environment variable equivalent (prefix
`LINKDING_TO_OPML_`, dots as underscores), so the single-view export can be
configured entirely without a YAML file:

```bash
docker run --rm \
  -e LINKDING_URL=http://linkding:9090 \
  -e LINKDING_TOKEN=... \
  -e LINKDING_TO_OPML_TAGS=blogroll \
  -e LINKDING_TO_OPML_SHARED_ONLY=true \
  -e LINKDING_TO_OPML_OUTPUT=/out/blogroll.opml \
  -v /path/to/data:/data \
  -v /path/to/out:/out \
  linkding-to-opml
```

For several views in one run, mount a views file and point at it with
`LINKDING_TO_OPML_VIEWS_FILE=/config/views.yaml`. When that variable is set the
views file supersedes `OUTPUT` and `TAGS`.

## License

This project is licensed under the MIT License - see the LICENSE file for details.