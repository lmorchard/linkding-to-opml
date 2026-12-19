package views

import (
	"os"
	"path/filepath"
	"testing"

	"linkding-to-opml/internal/feeds"
	"linkding-to-opml/internal/linkding"
)

func writeViews(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "views.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadViewsFileValid(t *testing.T) {
	path := writeViews(t, `
views:
  - output: /out/opml/feeds.opml
    title: Feeds
    tags: []
    shared_only: false
  - output: /out/opml/blogroll.opml
    title: Blogroll
    tags: [blogroll]
    shared_only: true
`)

	vf, err := LoadViewsFile(path)
	if err != nil {
		t.Fatalf("LoadViewsFile() returned unexpected error: %v", err)
	}
	if len(vf.Views) != 2 {
		t.Fatalf("loaded %d views, want 2", len(vf.Views))
	}
	if vf.Views[1].Title != "Blogroll" || !vf.Views[1].SharedOnly {
		t.Errorf("second view = %+v, want title Blogroll with shared_only", vf.Views[1])
	}
	if got := vf.Views[1].Tags; len(got) != 1 || got[0] != "blogroll" {
		t.Errorf("second view tags = %v, want [blogroll]", got)
	}
}

func TestLoadViewsFileMissing(t *testing.T) {
	if _, err := LoadViewsFile(filepath.Join(t.TempDir(), "nope.yaml")); err == nil {
		t.Error("LoadViewsFile() of a missing file returned nil error")
	}
}

func TestLoadViewsFileMalformed(t *testing.T) {
	path := writeViews(t, "views: [this is not a list of views: {\n")
	if _, err := LoadViewsFile(path); err == nil {
		t.Error("LoadViewsFile() of malformed YAML returned nil error")
	}
}

func TestLoadViewsFileRejectsEmptyAndIncomplete(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "no views key", content: "unrelated: true\n"},
		{name: "empty list", content: "views: []\n"},
		{name: "missing output", content: "views:\n  - title: Only a title\n"},
		{name: "missing title", content: "views:\n  - output: /out/a.opml\n"},
		{name: "blank title", content: "views:\n  - output: /out/a.opml\n    title: \"   \"\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := LoadViewsFile(writeViews(t, tt.content)); err == nil {
				t.Error("LoadViewsFile() returned nil error, want a validation error")
			}
		})
	}
}

func TestValidateRejectsDuplicateOutput(t *testing.T) {
	path := writeViews(t, `
views:
  - output: /out/blogroll.opml
    title: One
  - output: /out/./blogroll.opml
    title: Two
`)
	// The two paths differ textually but resolve to the same file, so this must
	// be caught rather than letting iteration order decide which document wins.
	if _, err := LoadViewsFile(path); err == nil {
		t.Error("LoadViewsFile() accepted duplicate output paths")
	}
}

func TestValidateRejectsSpecUnfriendlyTitle(t *testing.T) {
	path := writeViews(t, "views:\n  - output: /out/a.opml\n    title: \"Feeds & Blogs\"\n")
	if _, err := LoadViewsFile(path); err == nil {
		t.Error("LoadViewsFile() accepted a title containing '&'")
	}
}

func TestNormalizeTags(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{name: "empty", in: nil, want: []string{}},
		{name: "trims whitespace", in: []string{"  rss  "}, want: []string{"rss"}},
		{name: "strips leading hash", in: []string{"#rss"}, want: []string{"rss"}},
		{name: "drops blanks", in: []string{"", "  ", "rss"}, want: []string{"rss"}},
		{name: "dedupes case-insensitively keeping first", in: []string{"RSS", "rss"}, want: []string{"RSS"}},
		{name: "keeps colons", in: []string{"feeds:subscriptions"}, want: []string{"feeds:subscriptions"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeTags(tt.in)
			if len(got) != len(tt.want) {
				t.Fatalf("normalizeTags(%v) = %v, want %v", tt.in, got, tt.want)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Errorf("normalizeTags(%v)[%d] = %q, want %q", tt.in, i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestTagSetsArePerViewAndDeduped(t *testing.T) {
	vf := &ViewsFile{Views: []View{
		{Output: "/a", Title: "A", Tags: []string{"feeds:subscriptions", "blogroll"}},
		{Output: "/b", Title: "B", Tags: []string{"feeds:subscriptions", "podcasts"}},
		// Same set as view A, written in a different order and case. It must
		// share A's fetch rather than issuing a second identical query.
		{Output: "/c", Title: "C", Tags: []string{"BlogRoll", "FEEDS:SUBSCRIPTIONS"}},
		// Unbounded: needs the whole collection, not a tag query.
		{Output: "/d", Title: "D"},
	}}

	if !vf.RequiresAllBookmarks() {
		t.Error("RequiresAllBookmarks() = false, want true when a view has no tags")
	}

	got := vf.TagSets()
	if len(got) != 2 {
		t.Fatalf("TagSets() returned %d sets (%v), want 2", len(got), got)
	}
	if got[0][0] != "feeds:subscriptions" || got[0][1] != "blogroll" {
		t.Errorf("TagSets()[0] = %v, want the first view's set", got[0])
	}
	if got[1][0] != "feeds:subscriptions" || got[1][1] != "podcasts" {
		t.Errorf("TagSets()[1] = %v, want the second view's set", got[1])
	}
}

func TestTagSetsOmitsUnboundedViews(t *testing.T) {
	vf := &ViewsFile{Views: []View{
		{Output: "/a", Title: "A"},
		{Output: "/b", Title: "B", Tags: []string{"blogroll"}},
	}}

	got := vf.TagSets()
	if len(got) != 1 || got[0][0] != "blogroll" {
		t.Errorf("TagSets() = %v, want just the tag-bounded view's set", got)
	}
}

func TestRequiresAllBookmarksFalseWhenAllBounded(t *testing.T) {
	vf := &ViewsFile{Views: []View{
		{Output: "/a", Title: "A", Tags: []string{"blogroll"}},
		{Output: "/b", Title: "B", Tags: []string{"tech"}},
	}}

	if vf.RequiresAllBookmarks() {
		t.Error("RequiresAllBookmarks() = true, want false when every view is tag-bounded")
	}
}

func TestNeedsFreshDiscovery(t *testing.T) {
	if (&ViewsFile{Views: []View{{Output: "/a", Title: "A", Tags: []string{"x"}}}}).NeedsFreshDiscovery() {
		t.Error("NeedsFreshDiscovery() = true, want false with no shared-only view")
	}
	if !(&ViewsFile{Views: []View{{Output: "/a", Title: "A", Tags: []string{"x"}, SharedOnly: true}}}).NeedsFreshDiscovery() {
		t.Error("NeedsFreshDiscovery() = false, want true when a view is shared-only")
	}
}

func okResult(bookmarkURL, feedURL string) *feeds.FeedDiscoveryResult {
	return &feeds.FeedDiscoveryResult{URL: bookmarkURL, FeedURL: feedURL, FeedTitle: "Title"}
}

func TestSelectAppliesTagAndSharedFilters(t *testing.T) {
	bookmarks := []*linkding.Bookmark{
		{URL: "https://shared-blog.example/", Tags: []string{"feeds:subscriptions", "blogroll"}, Shared: true},
		{URL: "https://private-blog.example/", Tags: []string{"feeds:subscriptions", "blogroll"}, Shared: false},
		{URL: "https://shared-not-blog.example/", Tags: []string{"feeds:subscriptions"}, Shared: true},
	}
	index := NewBookmarkIndex(bookmarks)

	results := []*feeds.FeedDiscoveryResult{
		okResult("https://shared-blog.example/", "https://shared-blog.example/feed"),
		okResult("https://private-blog.example/", "https://private-blog.example/feed"),
		okResult("https://shared-not-blog.example/", "https://shared-not-blog.example/feed"),
	}

	blogroll := View{Output: "/b", Title: "Blogroll", Tags: []string{"blogroll"}, SharedOnly: true}
	got := blogroll.Select(results, index)

	if len(got) != 1 {
		names := make([]string, 0, len(got))
		for _, r := range got {
			names = append(names, r.URL)
		}
		t.Fatalf("blogroll view selected %v, want only the shared blogroll bookmark", names)
	}
	if got[0].URL != "https://shared-blog.example/" {
		t.Errorf("blogroll view selected %q, want the shared blogroll bookmark", got[0].URL)
	}
}

func TestSelectSharedOnlyFalseKeepsUnshared(t *testing.T) {
	index := NewBookmarkIndex([]*linkding.Bookmark{
		{URL: "https://private.example/", Tags: []string{"blogroll"}, Shared: false},
	})
	results := []*feeds.FeedDiscoveryResult{okResult("https://private.example/", "https://private.example/feed")}

	// feeds.opml stays private and ungated: this is the single-view shape the
	// private pipeline relies on.
	view := View{Output: "/f", Title: "Feeds", Tags: []string{"blogroll"}, SharedOnly: false}
	if got := view.Select(results, index); len(got) != 1 {
		t.Errorf("ungated view selected %d results, want 1", len(got))
	}
}

func TestSelectSkipsFailedAndUnknown(t *testing.T) {
	index := NewBookmarkIndex([]*linkding.Bookmark{
		{URL: "https://known.example/", Tags: []string{"blogroll"}},
	})

	failed := okResult("https://known.example/", "https://known.example/feed")
	failed.Error = os.ErrNotExist

	results := []*feeds.FeedDiscoveryResult{
		failed,
		okResult("https://unknown.example/", "https://unknown.example/feed"),
		okResult("https://known.example/", "https://known.example/feed"),
	}

	view := View{Output: "/b", Title: "Blogroll", Tags: []string{"blogroll"}}
	got := view.Select(results, index)

	if len(got) != 1 {
		t.Fatalf("Select() returned %d results, want 1", len(got))
	}
	if got[0].URL != "https://known.example/" {
		t.Errorf("Select() returned %q, want the successful known bookmark", got[0].URL)
	}
}

func TestSelectTagMatchingIsCaseInsensitive(t *testing.T) {
	index := NewBookmarkIndex([]*linkding.Bookmark{
		{URL: "https://x.example/", Tags: []string{"BlogRoll"}},
	})
	results := []*feeds.FeedDiscoveryResult{okResult("https://x.example/", "https://x.example/feed")}

	view := View{Output: "/b", Title: "Blogroll", Tags: []string{"blogroll"}}
	if got := view.Select(results, index); len(got) != 1 {
		t.Errorf("Select() with differing tag case returned %d results, want 1", len(got))
	}
}
