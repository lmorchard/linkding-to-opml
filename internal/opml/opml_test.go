package opml

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"linkding-to-opml/internal/feeds"
)

func result(bookmarkURL, feedURL, feedTitle string) *feeds.FeedDiscoveryResult {
	return &feeds.FeedDiscoveryResult{
		URL:       bookmarkURL,
		FeedURL:   feedURL,
		FeedTitle: feedTitle,
	}
}

func xmlURLs(o *OPML) []string {
	urls := make([]string, 0, len(o.Body.Outlines))
	for _, outline := range o.Body.Outlines {
		urls = append(urls, outline.XMLURL)
	}
	return urls
}

// TestGenerateOPMLDeduplicatesByFeedURL covers the common case where several
// bookmarks on the same site all resolve to that site's single feed. Emitting
// one outline per bookmark would subscribe a reader to the same feed repeatedly.
func TestGenerateOPMLDeduplicatesByFeedURL(t *testing.T) {
	results := []*feeds.FeedDiscoveryResult{
		result("https://news.ycombinator.com/item?id=1", "https://news.ycombinator.com/rss", "Hacker News"),
		result("https://adactio.com/journal/1", "https://adactio.com/journal/rss", "Adactio"),
		result("https://news.ycombinator.com/item?id=2", "https://news.ycombinator.com/rss", "Hacker News"),
		result("https://news.ycombinator.com/item?id=3", "https://news.ycombinator.com/rss", "Hacker News"),
	}

	got := GenerateOPML(results, "Test")

	want := []string{"https://news.ycombinator.com/rss", "https://adactio.com/journal/rss"}
	urls := xmlURLs(got)
	if len(urls) != len(want) {
		t.Fatalf("GenerateOPML() produced %d outlines (%v), want %d", len(urls), urls, len(want))
	}
	for i, w := range want {
		if urls[i] != w {
			t.Errorf("outline %d has xmlUrl %q, want %q", i, urls[i], w)
		}
	}
}

// TestGenerateOPMLKeepsFirstOccurrenceOfDuplicateFeed pins down which duplicate
// survives, so the htmlUrl a reader shows stays stable between runs.
func TestGenerateOPMLKeepsFirstOccurrenceOfDuplicateFeed(t *testing.T) {
	results := []*feeds.FeedDiscoveryResult{
		result("https://example.com/first", "https://example.com/feed", "First"),
		result("https://example.com/second", "https://example.com/feed", "Second"),
	}

	got := GenerateOPML(results, "Test")

	if len(got.Body.Outlines) != 1 {
		t.Fatalf("GenerateOPML() produced %d outlines, want 1", len(got.Body.Outlines))
	}
	outline := got.Body.Outlines[0]
	if outline.HTMLURL != "https://example.com/first" {
		t.Errorf("outline htmlUrl = %q, want the first occurrence %q", outline.HTMLURL, "https://example.com/first")
	}
	if outline.Title != "First" {
		t.Errorf("outline title = %q, want %q", outline.Title, "First")
	}
}

// TestGenerateOPMLKeepsDistinctFeeds guards against the dedup collapsing feeds
// that merely share a site.
func TestGenerateOPMLKeepsDistinctFeeds(t *testing.T) {
	results := []*feeds.FeedDiscoveryResult{
		result("https://example.com/a", "https://example.com/feed/a", "A"),
		result("https://example.com/b", "https://example.com/feed/b", "B"),
		result("https://example.com/c", "https://example.com/feed/c", "C"),
	}

	got := GenerateOPML(results, "Test")

	if len(got.Body.Outlines) != 3 {
		t.Errorf("GenerateOPML() produced %d outlines (%v), want 3", len(got.Body.Outlines), xmlURLs(got))
	}
}

// TestGenerateOPMLSkipsUnsuccessfulResults confirms dedup did not disturb the
// existing filter on failed discoveries.
func TestGenerateOPMLSkipsUnsuccessfulResults(t *testing.T) {
	failed := result("https://example.com/broken", "", "")
	failed.Error = errors.New("discovery failed")

	results := []*feeds.FeedDiscoveryResult{
		failed,
		result("https://example.com/missing-title", "https://example.com/feed", ""),
		result("https://example.com/ok", "https://example.com/good-feed", "Good"),
	}

	got := GenerateOPML(results, "Test")

	want := []string{"https://example.com/good-feed"}
	if urls := xmlURLs(got); len(urls) != 1 || urls[0] != want[0] {
		t.Errorf("GenerateOPML() produced %v, want %v", urls, want)
	}
}

// TestWriteOPMLMakesDestinationWorldReadable pins the file mode of a written
// OPML. It is a published artifact — the blogroll web component fetches it from
// a different origin — so it must be readable by the web server, which runs as a
// different user than this exporter.
//
// os.CreateTemp always creates its file 0600 regardless of umask, and the
// document is renamed into place, so the published file inherited 0600 and the
// server answered 403. Asserting the mode directly is the point: a functional
// test that only reads the file back as root would have passed while the file
// was unusable over HTTP.
func TestWriteOPMLMakesDestinationWorldReadable(t *testing.T) {
	out := filepath.Join(t.TempDir(), "blogroll.opml")

	doc := GenerateOPML([]*feeds.FeedDiscoveryResult{
		result("https://example.com/", "https://example.com/feed", "Example"),
	}, "Test")

	if err := WriteOPML(doc, out); err != nil {
		t.Fatalf("WriteOPML() returned unexpected error: %v", err)
	}

	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Errorf("written OPML mode = %#o, want 0644 (a 0600 file is unreadable "+
			"by a web server running as another user)", perm)
	}
	if perm := info.Mode().Perm(); perm&0o044 == 0 {
		t.Errorf("written OPML mode %#o grants no group/other read bit; a "+
			"published file served over HTTP would 403", perm)
	}
}

// TestWriteOPMLLeavesNoTempFiles checks that a successful write leaves only the
// destination behind, so a served directory cannot accumulate stray .tmp files.
func TestWriteOPMLLeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "feeds.opml")

	doc := GenerateOPML([]*feeds.FeedDiscoveryResult{
		result("https://example.com/", "https://example.com/feed", "Example"),
	}, "Test")

	if err := WriteOPML(doc, out); err != nil {
		t.Fatalf("WriteOPML() returned unexpected error: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "feeds.opml" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("directory contains %v, want only feeds.opml", names)
	}
}

// TestWriteOPMLCreatesMissingDirectory covers the nested-output case used by
// multi-view exports, where a view writes into a directory that does not exist.
func TestWriteOPMLCreatesMissingDirectory(t *testing.T) {
	out := filepath.Join(t.TempDir(), "nested", "deep", "blogroll.opml")

	doc := GenerateOPML([]*feeds.FeedDiscoveryResult{
		result("https://example.com/", "https://example.com/feed", "Example"),
	}, "Test")

	if err := WriteOPML(doc, out); err != nil {
		t.Fatalf("WriteOPML() returned unexpected error: %v", err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Errorf("WriteOPML() did not create %s: %v", out, err)
	}
}

// TestWriteOPMLReplacesExistingFileAtomically is the regression test for the
// served-file case: writing over an existing OPML must leave the *new* complete
// document, not a truncated one, and must not leave temp files behind.
func TestWriteOPMLReplacesExistingFileAtomically(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "blogroll.opml")

	old := GenerateOPML([]*feeds.FeedDiscoveryResult{
		result("https://old.example.com/", "https://old.example.com/feed", "Old"),
	}, "Old")
	if err := WriteOPML(old, out); err != nil {
		t.Fatalf("seeding WriteOPML() error: %v", err)
	}

	fresh := GenerateOPML([]*feeds.FeedDiscoveryResult{
		result("https://new.example.com/", "https://new.example.com/feed", "New"),
	}, "New")
	if err := WriteOPML(fresh, out); err != nil {
		t.Fatalf("replacing WriteOPML() error: %v", err)
	}

	content, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "new.example.com/feed") {
		t.Error("replacement did not contain the new feed")
	}
	if strings.Contains(string(content), "old.example.com/feed") {
		t.Error("replacement still contained the old feed")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("directory has %d entries, want 1 (no leftover temp files)", len(entries))
	}
}
