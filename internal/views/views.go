// Package views loads a multi-view export configuration and selects the
// discovered feeds that belong to each view.
//
// A "view" is one OPML file: a tag-selected slice of the Linkding bookmarks,
// optionally restricted to shared bookmarks. Exporting several views from one
// run lets a single paged fetch and a single concurrent discovery pass feed
// many OPML files, so producing N views does not cost N discovery passes.
package views

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"linkding-to-opml/internal/feeds"
	"linkding-to-opml/internal/linkding"

	"github.com/spf13/viper"
)

// View describes a single OPML file to produce.
type View struct {
	// Output is the OPML file path to write (required).
	Output string `mapstructure:"output"`

	// Title is the OPML document title (required).
	Title string `mapstructure:"title"`

	// Tags restricts the view to bookmarks carrying ALL of these tags (AND).
	// An empty list means every fetched bookmark is eligible.
	Tags []string `mapstructure:"tags"`

	// SharedOnly restricts the view to bookmarks marked shared in Linkding.
	// This is what keeps a published view (a blogroll) from leaking private
	// reading onto a public page.
	SharedOnly bool `mapstructure:"shared_only"`
}

// ViewsFile is the top-level shape of a views configuration file.
type ViewsFile struct {
	Views []View `mapstructure:"views"`
}

// LoadViewsFile reads and validates a views configuration file. It uses a fresh
// Viper instance rather than the global one so loading a views file cannot
// disturb the main configuration.
func LoadViewsFile(path string) (*ViewsFile, error) {
	v := viper.New()
	v.SetConfigFile(path)

	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("reading views file %s: %w", path, err)
	}

	var vf ViewsFile
	if err := v.Unmarshal(&vf); err != nil {
		return nil, fmt.Errorf("parsing views file %s: %w", path, err)
	}

	if err := vf.Validate(); err != nil {
		return nil, fmt.Errorf("invalid views file %s: %w", path, err)
	}

	return &vf, nil
}

// Validate normalizes every view in place and reports the first problem found.
// It fails fast on duplicate outputs because two views writing the same path
// would make which document wins depend on iteration order.
func (vf *ViewsFile) Validate() error {
	if vf == nil || len(vf.Views) == 0 {
		return fmt.Errorf("no views defined")
	}

	seen := make(map[string]int, len(vf.Views))
	for i := range vf.Views {
		view := &vf.Views[i]

		if strings.TrimSpace(view.Output) == "" {
			return fmt.Errorf("view %d: output path is required", i)
		}
		if strings.TrimSpace(view.Title) == "" {
			return fmt.Errorf("view %d (%s): title is required", i, view.Output)
		}
		if err := validateTitle(view.Title); err != nil {
			return fmt.Errorf("view %d (%s): %w", i, view.Output, err)
		}

		view.Output = filepath.Clean(view.Output)
		if prev, dup := seen[view.Output]; dup {
			return fmt.Errorf("views %d and %d both write %s", prev, i, view.Output)
		}
		seen[view.Output] = i

		view.Tags = normalizeTags(view.Tags)
	}

	return nil
}

// validateTitle rejects characters the OPML spec advises against in a text
// attribute. The XML encoder would escape them anyway, but a title carrying an
// angle bracket or ampersand almost always signals a mistake worth catching
// before the file is written.
func validateTitle(title string) error {
	for _, r := range title {
		switch {
		case r == '<' || r == '>' || r == '&':
			return fmt.Errorf("title %q contains %q, which the OPML spec advises against", title, r)
		case r < 0x20 && r != '\t':
			return fmt.Errorf("title %q contains a control character", title)
		}
	}
	return nil
}

// normalizeTags trims each tag, drops a leading "#" (Linkding's search syntax),
// and removes blanks and case-insensitive duplicates while preserving order.
func normalizeTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))

	for _, tag := range tags {
		tag = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
		if tag == "" {
			continue
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tag)
	}

	return out
}

// RequiresAllBookmarks reports whether any view has no tag filter. Such a view
// needs the whole collection, so the run cannot narrow its fetch to a tag query.
func (vf *ViewsFile) RequiresAllBookmarks() bool {
	for _, view := range vf.Views {
		if len(view.Tags) == 0 {
			return true
		}
	}
	return false
}

// TagSets returns each distinct view tag-set exactly once, in first-seen order.
//
// Callers fetch once per tag-set and merge, because each view is its own
// intersection and Linkding ANDs a multi-token query — so a single query over
// every view's tags would return only bookmarks carrying *all* of them.
//
// Sets are compared case-insensitively and without regard to order, since
// `#a #b` and `#b #a` are the same Linkding query. Views with no tags are
// omitted: an unbounded view needs the whole collection, which is a separate
// fetch (see RequiresAllBookmarks).
func (vf *ViewsFile) TagSets() [][]string {
	var out [][]string
	seen := make(map[string]bool)

	for _, view := range vf.Views {
		if len(view.Tags) == 0 {
			continue
		}

		key := canonicalTagKey(view.Tags)
		if seen[key] {
			continue
		}
		seen[key] = true

		out = append(out, view.Tags)
	}

	return out
}

// canonicalTagKey renders a tag set to an order-independent, case-folded key so
// two views that ask for the same thing share one fetch.
func canonicalTagKey(tags []string) string {
	folded := make([]string, 0, len(tags))
	for _, tag := range tags {
		folded = append(folded, strings.ToLower(strings.TrimSpace(tag)))
	}
	sort.Strings(folded)

	return strings.Join(folded, "\x00")
}

// NeedsFreshDiscovery reports whether any view restricts to shared bookmarks.
//
// The discovery cache stores a feed URL and title keyed by bookmark URL, and
// nothing about sharing. Serving a cached entry for an unshared bookmark into a
// shared-only view would therefore publish a feed that was never shared, so a
// run containing such a view must not trust cached results and should force
// fresh discovery.
func (vf *ViewsFile) NeedsFreshDiscovery() bool {
	for _, view := range vf.Views {
		if view.SharedOnly {
			return true
		}
	}
	return false
}

// BookmarkIndex maps bookmark URL to bookmark, so each view can select its
// bookmarks without rescanning the full list per result.
type BookmarkIndex map[string]*linkding.Bookmark

// NewBookmarkIndex builds a lookup from the fetched bookmarks. A later bookmark
// with the same URL replaces an earlier one; URLs are the identity a discovery
// result carries.
func NewBookmarkIndex(bookmarks []*linkding.Bookmark) BookmarkIndex {
	index := make(BookmarkIndex, len(bookmarks))
	for _, b := range bookmarks {
		if b == nil || b.URL == "" {
			continue
		}
		index[b.URL] = b
	}
	return index
}

// Select returns the discovery results belonging to this view: successful
// discoveries whose bookmark carries every view tag and, when SharedOnly is
// set, is shared. Order is preserved from the input.
func (view View) Select(results []*feeds.FeedDiscoveryResult, index BookmarkIndex) []*feeds.FeedDiscoveryResult {
	selected := make([]*feeds.FeedDiscoveryResult, 0, len(results))

	for _, result := range results {
		if result == nil || !result.IsSuccessful() {
			continue
		}
		if !view.matchesBookmark(index[result.URL]) {
			continue
		}
		selected = append(selected, result)
	}

	return selected
}

// matchesBookmark applies the view's filters to one bookmark. A bookmark absent
// from the index (an unknown URL) matches nothing.
func (view View) matchesBookmark(bookmark *linkding.Bookmark) bool {
	if bookmark == nil {
		return false
	}
	if view.SharedOnly && !bookmark.Shared {
		return false
	}
	return hasAllTags(bookmark.Tags, view.Tags)
}

// hasAllTags reports whether bookmarkTags contains every required tag, compared
// case-insensitively. It mirrors the AND semantics the Linkding client applies
// to its own tag filter.
func hasAllTags(bookmarkTags, required []string) bool {
	if len(required) == 0 {
		return true
	}

	have := make(map[string]bool, len(bookmarkTags))
	for _, tag := range bookmarkTags {
		have[strings.ToLower(tag)] = true
	}

	for _, tag := range required {
		if !have[strings.ToLower(tag)] {
			return false
		}
	}

	return true
}
