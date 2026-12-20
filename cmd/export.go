package cmd

import (
	"fmt"
	"strings"
	"time"

	"linkding-to-opml/internal/cache"
	"linkding-to-opml/internal/config"
	"linkding-to-opml/internal/feeds"
	"linkding-to-opml/internal/feedspool"
	"linkding-to-opml/internal/linkding"
	"linkding-to-opml/internal/opml"
	"linkding-to-opml/internal/views"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var exportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export bookmarks from Linkding to OPML",
	Long: `Export fetches bookmarks from your Linkding instance, discovers RSS/Atom feeds 
from those URLs, and exports them as an OPML file that can be imported into feed readers.

The export process:
1. Fetches bookmarks from Linkding (optionally filtered by tags)
2. Discovers RSS/Atom feeds from bookmark URLs (with caching)
3. Generates an OPML file with discovered feeds

Examples:
  # Export all bookmarks to default feeds.opml
  linkding-to-opml export

  # Export bookmarks with specific tags
  linkding-to-opml export --tags "rss,tech"

  # Export to custom output file
  linkding-to-opml export --output my-feeds.opml

  # Use custom configuration file
  linkding-to-opml export --config /path/to/config.yaml

  # Export only bookmarks marked shared in Linkding
  linkding-to-opml export --shared-only

  # Export several scoped OPML files in one pass (one fetch, one discovery)
  linkding-to-opml export --views-file views.yaml`,
	RunE: runExport,
}

func init() {
	// Add export command to root
	rootCmd.AddCommand(exportCmd)

	// Export-specific flags
	exportCmd.Flags().StringSlice("tags", []string{}, "Comma-separated list of tags to filter bookmarks (empty = all bookmarks)")
	exportCmd.Flags().StringP("output", "o", "", "OPML output file path (default: feeds.opml)")
	exportCmd.Flags().String("cache", "", "Cache file path (default: ./linkding-to-opml.gob)")
	exportCmd.Flags().Int("max-age", 0, "Cache max-age in hours (default: 720)")
	exportCmd.Flags().String("linkding-token", "", "Linkding API token (required)")
	exportCmd.Flags().String("linkding-url", "", "Linkding server URL (required)")
	exportCmd.Flags().String("linkding-timeout", "", "Linkding API timeout (default: 30s)")
	exportCmd.Flags().IntP("concurrency", "c", 0, "Number of concurrent workers (default: 16)")
	exportCmd.Flags().Bool("save-failed-html", false, "Save HTML content of failed feed discoveries for debugging")
	exportCmd.Flags().String("debug-output-dir", "", "Directory to save debug output (default: ./debug)")
	exportCmd.Flags().Bool("shared-only", false, "Only export bookmarks marked shared in Linkding")
	exportCmd.Flags().String("views-file", "", "Multi-view config file: export one scoped OPML per view in a single pass")
	exportCmd.Flags().String("feedspool-metadata", "", "Optional feedspool freshness sidecar (feeds.json); adds sort hints to each outline. Absent or stale data is ignored.")

	// Bind flags to viper
	_ = viper.BindPFlag("tags", exportCmd.Flags().Lookup("tags"))
	_ = viper.BindPFlag("output", exportCmd.Flags().Lookup("output"))
	_ = viper.BindPFlag("cache.file_path", exportCmd.Flags().Lookup("cache"))
	_ = viper.BindPFlag("cache.max_age", exportCmd.Flags().Lookup("max-age"))
	_ = viper.BindPFlag("linkding.token", exportCmd.Flags().Lookup("linkding-token"))
	_ = viper.BindPFlag("linkding.url", exportCmd.Flags().Lookup("linkding-url"))
	_ = viper.BindPFlag("linkding.timeout", exportCmd.Flags().Lookup("linkding-timeout"))
	_ = viper.BindPFlag("concurrency", exportCmd.Flags().Lookup("concurrency"))
	_ = viper.BindPFlag("save_failed_html", exportCmd.Flags().Lookup("save-failed-html"))
	_ = viper.BindPFlag("debug_output_dir", exportCmd.Flags().Lookup("debug-output-dir"))
	_ = viper.BindPFlag("shared_only", exportCmd.Flags().Lookup("shared-only"))
	_ = viper.BindPFlag("views_file", exportCmd.Flags().Lookup("views-file"))
	_ = viper.BindPFlag("feedspool_metadata", exportCmd.Flags().Lookup("feedspool-metadata"))
}

func runExport(cmd *cobra.Command, args []string) error {
	// Load configuration
	configFile := viper.GetString("config")
	cfg, err := config.LoadConfig(configFile)
	if err != nil {
		return fmt.Errorf("failed to load configuration: %w", err)
	}

	// Set up logging
	cfg.SetupLogging()

	// Validate configuration
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("configuration validation failed: %w", err)
	}

	logrus.Info("Starting linkding-to-opml export process")

	// A views file selects the multi-view path; without one the original
	// single-output behaviour is unchanged.
	if strings.TrimSpace(cfg.ViewsFile) != "" {
		return runMultiViewExport(cfg)
	}

	return runSingleViewExport(cfg)
}

// loadCache opens the persistent discovery cache described by the config.
func loadCache(cfg *config.Config) (*cache.Cache, error) {
	logrus.Debug("Initializing cache")
	c := cache.NewCache(cfg.Cache.FilePath)
	if err := c.LoadCache(); err != nil {
		return nil, fmt.Errorf("failed to load cache: %w", err)
	}
	return c, nil
}

// fetchBookmarks opens a Linkding client and fetches the bookmarks matching
// tags. An empty tag list fetches the whole collection.
func fetchBookmarks(cfg *config.Config, tags []string) ([]*linkding.Bookmark, error) {
	logrus.Debug("Creating Linkding API client")
	client, err := linkding.NewClient(cfg.Linkding.Token, cfg.Linkding.URL, cfg.Linkding.Timeout)
	if err != nil {
		return nil, fmt.Errorf("failed to create Linkding client: %w", err)
	}

	logrus.Info("Fetching bookmarks from Linkding API")
	bookmarks, err := client.FetchBookmarks(tags)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch bookmarks: %w", err)
	}
	return bookmarks, nil
}

// processingConfigFor builds the feed-discovery settings for a run. maxAge
// overrides the configured cache max-age; passing 0 forces fresh discovery.
func processingConfigFor(cfg *config.Config, maxAge int) feeds.ProcessingConfig {
	return feeds.ProcessingConfig{
		Concurrency: cfg.Concurrency,
		MaxAge:      maxAge,
		UserAgent:   cfg.HTTP.UserAgent,
		HTTPConfig: feeds.HTTPConfig{
			Timeout:      cfg.HTTP.Timeout,
			UserAgent:    cfg.HTTP.UserAgent,
			MaxRedirects: cfg.HTTP.MaxRedirects,
		},
		Verbose:        cfg.Verbose,
		SaveFailedHTML: cfg.SaveFailedHTML,
		DebugOutputDir: cfg.DebugOutputDir,
	}
}

// filterSharedBookmarks keeps only bookmarks marked shared in Linkding. This is
// the gate a published export relies on so private reading never reaches an
// OPML file that is served publicly.
func filterSharedBookmarks(bookmarks []*linkding.Bookmark) []*linkding.Bookmark {
	filtered := make([]*linkding.Bookmark, 0, len(bookmarks))
	for _, b := range bookmarks {
		if b != nil && b.Shared {
			filtered = append(filtered, b)
		}
	}
	return filtered
}

// loadFeedspoolFreshness reads the optional sidecar described by the config.
//
// It returns a nil lookup when the integration is off. When it is on but the
// sidecar cannot be read, parsed, or is an unsupported version, it warns and
// returns a nil lookup rather than an error: a sort hint is not worth failing
// a publish over, and the OPML is still complete and correct without it.
func loadFeedspoolFreshness(cfg *config.Config) func(string) (opml.FeedFreshness, bool) {
	path := strings.TrimSpace(cfg.FeedspoolMetadata)
	if path == "" {
		return nil
	}

	doc, err := feedspool.Load(path)
	if err != nil {
		logrus.WithError(err).Warn("Ignoring feedspool metadata; exporting without freshness hints")
		return nil
	}

	if age, ok := doc.Age(time.Now()); ok {
		logrus.WithFields(logrus.Fields{
			"path":         path,
			"feed_count":   doc.FeedCount,
			"generated_at": doc.GeneratedAt,
			"age":          age.Round(time.Minute).String(),
		}).Info("Loaded feedspool metadata")
	}

	return func(feedURL string) (opml.FeedFreshness, bool) {
		entry, ok := doc.Lookup(feedURL)
		if !ok {
			return opml.FeedFreshness{}, false
		}
		// errorCount is a pointer so that "zero errors" is written out as an
		// explicit 0 rather than omitted. Absent means never observed, which is
		// a different thing from healthy.
		errCount := entry.ErrorCount
		return opml.FeedFreshness{
			LastPost:   entry.LastPost,
			LastFetch:  entry.LastFetch,
			ErrorCount: &errCount,
		}, ok
	}
}

// annotateFreshness merges freshness into a generated document, logging how
// much of it actually resolved. A low ratio is the signal that the sidecar and
// the Linkding set have drifted apart, which is otherwise invisible: the export
// simply produces a document with fewer hints.
func annotateFreshness(doc *opml.OPML, lookup func(string) (opml.FeedFreshness, bool), label string) {
	if lookup == nil {
		return
	}
	annotated := doc.ApplyFreshness(lookup)
	total := len(doc.Body.Outlines)
	if annotated == 0 {
		logrus.WithField("view", label).
			Warn("No outline matched the feedspool metadata; nothing annotated")
		return
	}
	logrus.WithFields(logrus.Fields{
		"view":      label,
		"annotated": annotated,
		"outlines":  total,
	}).Info("Applied feedspool freshness hints")
}

// runSingleViewExport is the original export path: one OPML file from one tag
// selection. It keeps the configured cache behaviour untouched so a private
// export (feeds.opml) is unaffected by multi-view additions.
func runSingleViewExport(cfg *config.Config) error {
	c, err := loadCache(cfg)
	if err != nil {
		return err
	}

	bookmarks, err := fetchBookmarks(cfg, cfg.Tags)
	if err != nil {
		return err
	}

	if cfg.SharedOnly {
		bookmarks = filterSharedBookmarks(bookmarks)
		logrus.WithField("shared_count", len(bookmarks)).Info("Filtered to shared bookmarks")
	}

	if len(bookmarks) == 0 {
		logrus.Warn("No bookmarks found matching the specified criteria")
		if !cfg.Quiet {
			fmt.Println("No bookmarks found. Nothing to export.")
		}
		return nil
	}

	logrus.WithField("bookmark_count", len(bookmarks)).Info("Starting feed discovery")
	results, stats := feeds.ProcessBookmarks(bookmarks, c, processingConfigFor(cfg, cfg.Cache.MaxAge))

	if len(results) == 0 {
		logrus.Warn("No feeds discovered from bookmarks")
		if !cfg.Quiet {
			fmt.Println("No feeds were discovered from the bookmarks. No OPML file will be created.")
		}
		return nil
	}

	logrus.WithField("feed_count", len(results)).Info("Generating OPML document")
	opmlDoc := opml.GenerateOPML(results, "Feeds exported from Linkding")
	annotateFreshness(opmlDoc, loadFeedspoolFreshness(cfg), "feeds.opml")

	if err := opml.ValidateOPML(opmlDoc); err != nil {
		return fmt.Errorf("generated OPML is invalid: %w", err)
	}

	logrus.WithField("output_file", cfg.Output).Info("Writing OPML file")
	if err := opml.WriteOPML(opmlDoc, cfg.Output); err != nil {
		return fmt.Errorf("failed to write OPML file: %w", err)
	}

	if !cfg.Quiet {
		fmt.Println(stats.FormatProcessingSummary(false))
		fmt.Printf("OPML file written to: %s\n", cfg.Output)
	}

	logrus.Info("Export process completed successfully")
	return nil
}

// runMultiViewExport produces one scoped OPML file per configured view from a
// single fetch and a single discovery pass. Selecting each view is then a pure
// filter over the already-discovered results, so N views cost about one
// discovery pass rather than N.
func runMultiViewExport(cfg *config.Config) error {
	vf, err := views.LoadViewsFile(cfg.ViewsFile)
	if err != nil {
		return err
	}

	c, err := loadCache(cfg)
	if err != nil {
		return err
	}

	// Fetch the bookmarks each view needs, then discover feeds once for all of
	// them.
	//
	// A view's `tags` are its own intersection, and Linkding ANDs a multi-token
	// tag query. So one query over the union of every view's tags would return
	// only the bookmarks carrying *all* of them — for two views with different
	// tag sets, usually none. Each distinct tag-set therefore gets its own
	// paged fetch, and the results are merged. This is N cheap read-only API
	// walks, not N discovery passes.
	var bookmarks []*linkding.Bookmark

	if vf.RequiresAllBookmarks() {
		// A view with no tags needs the whole collection, which subsumes every
		// other view's tag-set.
		logrus.Info("A view has no tag filter; fetching the whole bookmark collection")
		all, err := fetchBookmarks(cfg, nil)
		if err != nil {
			return err
		}
		bookmarks = all
	} else {
		tagSets := vf.TagSets()
		logrus.WithField("tag_set_count", len(tagSets)).Info("Fetching bookmarks per view tag-set")

		seenURLs := make(map[string]bool)
		for _, tags := range tagSets {
			found, err := fetchBookmarks(cfg, tags)
			if err != nil {
				return err
			}
			for _, b := range found {
				if b == nil || seenURLs[b.URL] {
					continue
				}
				seenURLs[b.URL] = true
				bookmarks = append(bookmarks, b)
			}
		}
	}

	if len(bookmarks) == 0 {
		logrus.Warn("No bookmarks found matching the specified criteria")
		if !cfg.Quiet {
			fmt.Println("No bookmarks found. Nothing to export.")
		}
		return nil
	}

	// The whole run honours the ordinary cache age, even when a view is
	// shared-only. What keeps an unshared bookmark out of a published view is
	// View.Select, which tests the *freshly fetched* bookmark's shared flag --
	// the cache stores only a feed URL and title keyed by bookmark URL and never
	// decides membership. A cached discovery for an unshared bookmark is
	// therefore unreachable from a shared-only view: the bookmark is fetched
	// again whether the discovery was cached or not, and fails the gate. This is
	// also exactly how the single-view --shared-only path already behaves
	// (filterSharedBookmarks, cache untouched), so both paths agree.
	//
	// Forcing maxAge=0 here (as an earlier version did whenever any view was
	// shared-only) re-discovered every URL on every run for no safety gain, and
	// defeated the point of exporting several views in one pass.
	maxAge := cfg.Cache.MaxAge

	logrus.WithField("bookmark_count", len(bookmarks)).Info("Starting feed discovery")
	results, stats := feeds.ProcessBookmarks(bookmarks, c, processingConfigFor(cfg, maxAge))

	index := views.NewBookmarkIndex(bookmarks)

	// Loaded once and reused across views: the sidecar is a whole-spool
	// superset, so every view resolves against the same lookup.
	freshness := loadFeedspoolFreshness(cfg)

	for i := range vf.Views {
		view := &vf.Views[i]

		selected := view.Select(results, index)
		if len(selected) == 0 {
			// Fail closed: writing an empty OPML over a previously good one
			// would silently blank a served file, so a view that selects
			// nothing aborts the whole export.
			return fmt.Errorf("view %q (%s) selected no feeds; refusing to write an empty OPML", view.Title, view.Output)
		}

		doc := opml.GenerateOPML(selected, view.Title)
		annotateFreshness(doc, freshness, view.Output)
		if err := opml.ValidateOPML(doc); err != nil {
			return fmt.Errorf("view %q produced an invalid OPML: %w", view.Title, err)
		}

		logrus.WithFields(logrus.Fields{
			"view":          view.Title,
			"output_file":   view.Output,
			"outline_count": len(doc.Body.Outlines),
			"shared_only":   view.SharedOnly,
		}).Info("Writing OPML file")

		if err := opml.WriteOPML(doc, view.Output); err != nil {
			return fmt.Errorf("failed to write view %q (%s): %w", view.Title, view.Output, err)
		}

		if !cfg.Quiet {
			fmt.Printf("Wrote %s (%d feeds)\n", view.Output, len(doc.Body.Outlines))
		}
	}

	if !cfg.Quiet {
		fmt.Println(stats.FormatProcessingSummary(false))
		fmt.Printf("Wrote %d OPML view(s)\n", len(vf.Views))
	}

	logrus.Info("Export process completed successfully")
	return nil
}
