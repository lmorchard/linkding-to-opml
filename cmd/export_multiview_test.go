package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"linkding-to-opml/internal/config"
)

// fakeBookmark is the minimal shape the fake Linkding server serves.
type fakeBookmark struct {
	ID       int      `json:"id"`
	URL      string   `json:"url"`
	Title    string   `json:"title"`
	TagNames []string `json:"tag_names"`
	Shared   bool     `json:"shared"`
}

// matchesQuery reproduces Linkding's tag search: a "#tag" token is an exact tag
// match and multiple tokens are ANDed. This AND semantics is the whole reason a
// single fetch cannot cover several views with disjoint tag sets.
func matchesQuery(b fakeBookmark, query string) bool {
	for _, token := range strings.Fields(query) {
		if !strings.HasPrefix(token, "#") {
			continue
		}
		want := strings.ToLower(strings.TrimPrefix(token, "#"))
		found := false
		for _, tag := range b.TagNames {
			if strings.ToLower(tag) == want {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// startFakeLinkding serves a bookmark collection over the real API path.
func startFakeLinkding(t *testing.T, bookmarks []fakeBookmark) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/bookmarks/", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()

		limit := 100
		if v := q.Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				limit = n
			}
		}
		offset := 0
		if v := q.Get("offset"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				offset = n
			}
		}

		matched := make([]fakeBookmark, 0, len(bookmarks))
		for _, b := range bookmarks {
			if matchesQuery(b, q.Get("q")) {
				matched = append(matched, b)
			}
		}

		start := offset
		if start > len(matched) {
			start = len(matched)
		}
		end := start + limit
		if end > len(matched) {
			end = len(matched)
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"count":    len(matched),
			"next":     "",
			"previous": "",
			"results":  matched[start:end],
		})
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// startFakeSite serves, per path, an HTML page carrying an RSS autodiscovery
// link and the feed it points at, so feed discovery succeeds against it.
func startFakeSite(t *testing.T, sites map[string]string) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	for path, feedTitle := range sites {
		page, feed := path, path+"feed.xml"
		title := feedTitle

		mux.HandleFunc(feed, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/rss+xml")
			fmt.Fprintf(w,
				`<?xml version="1.0"?><rss version="2.0"><channel>`+
					`<title>%s</title><link>http://example.invalid/</link>`+
					`<description>d</description></channel></rss>`, title)
		})

		html := fmt.Sprintf(
			`<html><head><link rel="alternate" type="application/rss+xml" href="%s"></head>`+
				`<body>%s</body></html>`, feed, title)

		mux.HandleFunc(page, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, html)
		})
	}

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// multiViewConfig points a run at the two fakes and a views file.
func multiViewConfig(linkdingURL, viewsPath, cachePath string) *config.Config {
	cfg := &config.Config{}
	cfg.Linkding.URL = linkdingURL
	cfg.Linkding.Token = "test-token"
	cfg.Linkding.Timeout = 10 * time.Second
	cfg.Cache.FilePath = cachePath
	cfg.Cache.MaxAge = 720
	cfg.HTTP.Timeout = 10 * time.Second
	cfg.HTTP.MaxRedirects = 3
	cfg.Concurrency = 4
	cfg.ViewsFile = viewsPath
	cfg.Quiet = true
	return cfg
}

// TestMultiViewExportFetchesEachViewTagSet is the regression test for the
// cross-view intersection bug.
//
// Each view expresses its own intersection (feeds:subscriptions AND its own
// tag), which is the intended semantics. But a single fetch cannot serve two
// views whose tag sets differ: Linkding ANDs a multi-token tag query, so
// querying the union of both views' tags returns only bookmarks carrying
// *every* view's tags — usually none. Both views then select nothing.
//
// With two disjoint tag sets this must still produce a populated OPML per view.
func TestMultiViewExportFetchesEachViewTagSet(t *testing.T) {
	sites := startFakeSite(t, map[string]string{
		"/site-blog/":    "Blog Feed",
		"/site-podcast/": "Podcast Feed",
	})
	ld := startFakeLinkding(t, []fakeBookmark{
		{
			ID: 1, URL: sites.URL + "/site-blog/", Title: "A Blog",
			TagNames: []string{"feeds:subscriptions", "blogroll"}, Shared: true,
		},
		{
			ID: 2, URL: sites.URL + "/site-podcast/", Title: "A Podcast",
			TagNames: []string{"feeds:subscriptions", "podcasts"}, Shared: true,
		},
	})

	dir := t.TempDir()
	viewsPath := filepath.Join(dir, "views.yaml")
	viewsYAML := fmt.Sprintf(`
views:
  - output: %s/blogroll.opml
    title: Blogroll
    tags: [feeds:subscriptions, blogroll]
    shared_only: true
  - output: %s/podcasts.opml
    title: Podcasts
    tags: [feeds:subscriptions, podcasts]
    shared_only: true
`, dir, dir)
	if err := os.WriteFile(viewsPath, []byte(viewsYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := multiViewConfig(ld.URL, viewsPath, filepath.Join(dir, "cache.gob"))

	if err := runMultiViewExport(cfg); err != nil {
		t.Fatalf("runMultiViewExport() returned unexpected error: %v", err)
	}

	blogroll, err := os.ReadFile(filepath.Join(dir, "blogroll.opml"))
	if err != nil {
		t.Fatalf("blogroll view was not written: %v", err)
	}
	podcasts, err := os.ReadFile(filepath.Join(dir, "podcasts.opml"))
	if err != nil {
		t.Fatalf("podcasts view was not written: %v", err)
	}

	// Each view must contain its own feed and nothing else.
	if !strings.Contains(string(blogroll), "Blog Feed") {
		t.Errorf("blogroll view is missing its own feed.\nblogroll.opml:\n%s", blogroll)
	}
	if strings.Contains(string(blogroll), "Podcast Feed") {
		t.Errorf("blogroll view contains a feed from another view.\nblogroll.opml:\n%s", blogroll)
	}
	if !strings.Contains(string(podcasts), "Podcast Feed") {
		t.Errorf("podcasts view is missing its own feed.\npodcasts.opml:\n%s", podcasts)
	}
	if strings.Contains(string(podcasts), "Blog Feed") {
		t.Errorf("podcasts view contains a feed from another view.\npodcasts.opml:\n%s", podcasts)
	}
}

// TestMultiViewExportOverlappingTags pins the per-view semantics: a bookmark
// carrying every tag of several views belongs to all of them. Views are
// independent intersections, not a partition of the collection.
func TestMultiViewExportOverlappingTags(t *testing.T) {
	sites := startFakeSite(t, map[string]string{
		"/site-both/": "Both Feed",
	})
	ld := startFakeLinkding(t, []fakeBookmark{
		{
			ID: 1, URL: sites.URL + "/site-both/", Title: "Both",
			TagNames: []string{"feeds:subscriptions", "blogroll", "podcasts"}, Shared: true,
		},
	})

	dir := t.TempDir()
	viewsPath := filepath.Join(dir, "views.yaml")
	viewsYAML := fmt.Sprintf(`
views:
  - output: %s/blogroll.opml
    title: Blogroll
    tags: [feeds:subscriptions, blogroll]
    shared_only: true
  - output: %s/podcasts.opml
    title: Podcasts
    tags: [feeds:subscriptions, podcasts]
    shared_only: true
`, dir, dir)
	if err := os.WriteFile(viewsPath, []byte(viewsYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := multiViewConfig(ld.URL, viewsPath, filepath.Join(dir, "cache.gob"))

	if err := runMultiViewExport(cfg); err != nil {
		t.Fatalf("runMultiViewExport() returned unexpected error: %v", err)
	}

	for _, name := range []string{"blogroll.opml", "podcasts.opml"} {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s was not written: %v", name, err)
		}
		if !strings.Contains(string(content), "Both Feed") {
			t.Errorf("%s should contain the shared feed.\n%s", name, content)
		}
	}
}
