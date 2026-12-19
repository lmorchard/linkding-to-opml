package cmd

import (
	"testing"

	"linkding-to-opml/internal/linkding"
)

// TestFilterSharedBookmarks covers the gate a published export depends on: if
// this ever lets an unshared bookmark through, the blogroll view would publish
// a feed the operator never marked shared.
func TestFilterSharedBookmarks(t *testing.T) {
	in := []*linkding.Bookmark{
		{URL: "https://shared.example/", Shared: true},
		{URL: "https://private.example/", Shared: false},
		nil, // a nil entry must not panic or be treated as shared
		{URL: "https://also-shared.example/", Shared: true},
	}

	got := filterSharedBookmarks(in)

	if len(got) != 2 {
		t.Fatalf("filterSharedBookmarks() kept %d bookmarks, want 2", len(got))
	}
	for _, b := range got {
		if !b.Shared {
			t.Errorf("filterSharedBookmarks() kept unshared bookmark %q", b.URL)
		}
	}
}

func TestFilterSharedBookmarksEmptyAndAllPrivate(t *testing.T) {
	if got := filterSharedBookmarks(nil); len(got) != 0 {
		t.Errorf("filterSharedBookmarks(nil) = %v, want empty", got)
	}

	allPrivate := []*linkding.Bookmark{
		{URL: "https://a.example/"},
		{URL: "https://b.example/"},
	}
	if got := filterSharedBookmarks(allPrivate); len(got) != 0 {
		t.Errorf("filterSharedBookmarks(all private) kept %d, want 0", len(got))
	}
}
