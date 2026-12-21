package feedspool

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const validSidecar = `{
  "formatVersion": 1,
  "generatedAt": "2026-12-20T04:11:34Z",
  "feedCount": 2,
  "feeds": {
    "https://a.example/feed": {"title":"A","lastPost":"2026-12-20T03:00:00Z","lastFetch":"2026-12-20T04:01:00Z","errorCount":0},
    "https://b.example/feed": {"title":"B","lastPost":"2019-01-01T00:00:00Z","errorCount":64}
  }
}`

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "feeds.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadReadsValidSidecar(t *testing.T) {
	doc, err := Load(writeTemp(t, validSidecar))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if doc.FormatVersion != SupportedFormatVersion {
		t.Errorf("FormatVersion = %d, want %d", doc.FormatVersion, SupportedFormatVersion)
	}
	if len(doc.Feeds) != 2 {
		t.Errorf("feeds = %d, want 2", len(doc.Feeds))
	}
}

func TestLookupMatchesExactly(t *testing.T) {
	doc, err := Load(writeTemp(t, validSidecar))
	if err != nil {
		t.Fatal(err)
	}

	entry, ok := doc.Lookup("https://a.example/feed")
	if !ok {
		t.Fatal("expected a match for a feed URL present in the sidecar")
	}
	if entry.ErrorCount != 0 || entry.LastPost == "" {
		t.Errorf("entry = %+v, want zero errors and a lastPost", entry)
	}

	// A key mismatch is a miss, never a fuzzy match: reporting the wrong feed's
	// freshness would be worse than reporting none.
	for _, miss := range []string{
		"https://a.example/feed/", // trailing slash
		"http://a.example/feed",   // scheme difference
		"https://A.EXAMPLE/feed",  // case
		"",
	} {
		if _, ok := doc.Lookup(miss); ok {
			t.Errorf("Lookup(%q) matched; want an exact-match miss", miss)
		}
	}
}

func TestLoadRejectsUnsupportedFormatVersion(t *testing.T) {
	// A future producer may change a field's meaning rather than add one, so an
	// unrecognized version is refused instead of half-understood.
	doc, err := Load(writeTemp(t, `{"formatVersion":99,"feeds":{"https://a.example/feed":{}}}`))
	if err == nil {
		t.Fatal("expected an error for an unsupported format version")
	}
	if doc != nil {
		t.Error("expected a nil document alongside the error")
	}
}

func TestLoadRejectsMalformedAndEmptySidecars(t *testing.T) {
	for name, content := range map[string]string{
		"truncated json":  `{"formatVersion":1,"feeds":{`,
		"empty object":    `{}`,
		"no feeds":        `{"formatVersion":1,"feedCount":0,"feeds":{}}`,
		"not json at all": `this is not json`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeTemp(t, content)); err == nil {
				t.Errorf("expected an error for %s", name)
			}
		})
	}
}

func TestLoadReportsMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "absent.json")); err == nil {
		t.Error("expected an error for a missing sidecar")
	}
}

func TestAgeReportsStaleness(t *testing.T) {
	doc, err := Load(writeTemp(t, validSidecar))
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 20, 5, 11, 34, 0, time.UTC)
	age, ok := doc.Age(now)
	if !ok {
		t.Fatal("expected a parseable generatedAt")
	}
	if want := time.Hour; age != want {
		t.Errorf("Age = %v, want %v", age, want)
	}
}

func TestAgeIsUnknownWithoutAGeneratedAt(t *testing.T) {
	doc := &Document{FormatVersion: 1, Feeds: map[string]Entry{"https://a.example/feed": {}}}
	if _, ok := doc.Age(time.Now()); ok {
		t.Error("expected Age to report unknown when generatedAt is absent")
	}
}
