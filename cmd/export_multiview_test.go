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
	"sync/atomic"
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

// countingSite wraps startFakeSite with a count of page fetches, so a test can
// tell a cache hit from a re-discovery. The discovery pass fetches the page,
// not the feed, when it looks for a rel=alternate link.
type countingSite struct {
	*httptest.Server
	hits *int32
}

func startCountingSite(t *testing.T, sites map[string]string) *countingSite {
	t.Helper()

	var hits int32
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
			atomic.AddInt32(&hits, 1)
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, html)
		})
	}

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &countingSite{Server: srv, hits: &hits}
}

func (s *countingSite) count() int32 { return atomic.LoadInt32(s.hits) }

// sharedOnlyViewsYAML builds a one-view shared-only views file, the blogroll shape.
func sharedOnlyViewsYAML(dir string) string {
	return fmt.Sprintf(`
views:
  - output: %s/blogroll.opml
    title: Blogroll
    tags: [feeds:subscriptions, blogroll]
    shared_only: true
`, dir)
}

// TestSharedOnlyViewReusesWarmCache is the regression test for the piggyback
// Les asked for: the blogroll view must ride the discovery already done for
// feedspool's subscriptions rather than re-fetching every URL every run.
//
// The bypass this pins was `NeedsFreshDiscovery()` -> maxAge = 0 for the whole
// run whenever any view is shared-only, which forced a full re-discovery on
// every tick. The sharing gate that actually protects the published view lives
// in View.Select/matchesBookmark and reads the freshly-fetched bookmark, so a
// warm cache cannot leak an unshared bookmark's discovery into a published
// view (see TestSharedOnlyViewDoesNotLeakUnsharedFromWarmCache). This test
// therefore asserts the cache IS used: after one warming run, a second run with
// a genuinely fresh entry must not re-fetch the site.
func TestSharedOnlyViewReusesWarmCache(t *testing.T) {
	site := startCountingSite(t, map[string]string{"/site-blog/": "Blog Feed"})
	ld := startFakeLinkding(t, []fakeBookmark{{
		ID: 1, URL: site.URL + "/site-blog/", Title: "A Blog",
		TagNames: []string{"feeds:subscriptions", "blogroll"}, Shared: true,
	}})

	dir := t.TempDir()
	viewsPath := filepath.Join(dir, "views.yaml")
	if err := os.WriteFile(viewsPath, []byte(sharedOnlyViewsYAML(dir)), 0o644); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(dir, "cache.gob")

	// First run discovers and populates the cache.
	cfg := multiViewConfig(ld.URL, viewsPath, cachePath)
	if err := runMultiViewExport(cfg); err != nil {
		t.Fatalf("warming run failed: %v", err)
	}
	afterFirst := site.count()
	if afterFirst == 0 {
		t.Fatal("first run fetched nothing, so the cache was never populated")
	}

	// Second run must hit the cache and not re-fetch.
	if err := runMultiViewExport(multiViewConfig(ld.URL, viewsPath, cachePath)); err != nil {
		t.Fatalf("second run failed: %v", err)
	}
	if afterSecond := site.count(); afterSecond != afterFirst {
		t.Errorf("second run re-discovered %d URL(s) (page fetches %d -> %d); "+
			"a shared-only view forced fresh discovery even though the cache was warm",
			afterSecond-afterFirst, afterFirst, afterSecond)
	}
}

// TestSharedOnlyViewDoesNotLeakUnsharedFromWarmCache is the safety counterpart
// and the reason the bypass can be removed at all.
//
// The discovery cache stores a feed URL and title keyed by bookmark URL and
// knows nothing about sharing. The gate that keeps unshared bookmarks out of a
// published view is View.Select, which consults the *freshly fetched* bookmark
// rather than the cache. If that ever stops holding, this fails: the unshared
// bookmark below has a warm cached discovery, and its feed title must not
// appear in the shared-only OPML.
func TestSharedOnlyViewDoesNotLeakUnsharedFromWarmCache(t *testing.T) {
	site := startCountingSite(t, map[string]string{
		"/shared-blog/":  "Shared Feed",
		"/private-blog/": "Private Feed",
	})
	ld := startFakeLinkding(t, []fakeBookmark{
		{
			ID: 1, URL: site.URL + "/shared-blog/", Title: "Shared",
			TagNames: []string{"feeds:subscriptions", "blogroll"}, Shared: true,
		},
		{
			ID: 2, URL: site.URL + "/private-blog/", Title: "Private",
			TagNames: []string{"feeds:subscriptions", "blogroll"}, Shared: false,
		},
	})

	dir := t.TempDir()
	viewsPath := filepath.Join(dir, "views.yaml")
	if err := os.WriteFile(viewsPath, []byte(sharedOnlyViewsYAML(dir)), 0o644); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(dir, "cache.gob")

	// An UNGATED warming run, so the unshared bookmark's discovery lands in the
	// cache. This is the scenario the bypass was written to defend against.
	ungated := sharedOnlyViewsYAML(dir)
	ungated = strings.Replace(ungated, "shared_only: true", "shared_only: false", 1)
	ungatedPath := filepath.Join(dir, "ungated.yaml")
	if err := os.WriteFile(ungatedPath, []byte(ungated), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runMultiViewExport(multiViewConfig(ld.URL, ungatedPath, cachePath)); err != nil {
		t.Fatalf("warming run failed: %v", err)
	}

	// Now the shared-only run, with the unshared bookmark's discovery cached.
	if err := runMultiViewExport(multiViewConfig(ld.URL, viewsPath, cachePath)); err != nil {
		t.Fatalf("shared-only run failed: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(dir, "blogroll.opml"))
	if err != nil {
		t.Fatalf("shared-only view was not written: %v", err)
	}
	out := string(content)
	if !strings.Contains(out, "Shared Feed") {
		t.Errorf("shared-only view is missing its shared feed:\n%s", out)
	}
	if strings.Contains(out, "Private Feed") {
		t.Errorf("shared-only view published an UNSHARED bookmark from a warm cache — "+
			"the sharing gate must read the fetched bookmark, not the cache:\n%s", out)
	}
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
