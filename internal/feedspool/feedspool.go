// Package feedspool reads the optional freshness sidecar produced by
// feedspool's `export --format json`.
//
// The integration is deliberately one-way and optional. linkding-to-opml works
// without it: when no sidecar is configured, the export is byte-identical to
// what it produced before this package existed. When one is configured but
// missing, stale, or malformed, the caller warns and continues without
// freshness rather than failing the export -- a sort hint is not worth
// refusing to publish a good OPML over.
package feedspool

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// SupportedFormatVersion is the sidecar schema this package understands. A
// document declaring any other version is refused rather than guessed at,
// because a future producer may change a field's meaning rather than add one.
const SupportedFormatVersion = 1

// Entry is one feed's freshness, as the producer recorded it.
//
// The timestamps are RFC3339 strings rather than time.Time on purpose: an empty
// string means "never recorded", which is different from the zero instant, and
// keeping them as strings preserves that distinction without a pointer or a
// validity flag.
type Entry struct {
	Title      string `json:"title"`
	LastPost   string `json:"lastPost"`
	LastFetch  string `json:"lastFetch"`
	ErrorCount int    `json:"errorCount"`
}

// Document is a parsed sidecar.
type Document struct {
	FormatVersion int              `json:"formatVersion"`
	GeneratedAt   string           `json:"generatedAt"`
	FeedCount     int              `json:"feedCount"`
	Feeds         map[string]Entry `json:"feeds"`
}

// Load reads and validates a sidecar.
//
// Every failure is a plain error; the caller decides whether to warn and
// continue. Load does not degrade quietly on its own, so a misconfigured path
// is visible in the log rather than looking like "feedspool simply had no
// data".
func Load(path string) (*Document, error) {
	payload, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read feedspool metadata %s: %w", path, err)
	}

	var doc Document
	if err := json.Unmarshal(payload, &doc); err != nil {
		return nil, fmt.Errorf("parse feedspool metadata %s: %w", path, err)
	}

	if doc.FormatVersion != SupportedFormatVersion {
		return nil, fmt.Errorf(
			"feedspool metadata %s is format version %d, this build understands %d",
			path, doc.FormatVersion, SupportedFormatVersion)
	}
	if len(doc.Feeds) == 0 {
		return nil, fmt.Errorf("feedspool metadata %s contains no feeds", path)
	}

	return &doc, nil
}

// Lookup returns the freshness recorded for a feed URL.
//
// The key is the feed's xmlUrl, which is what both sides agree on: the producer
// keys by the URL it polls, and an OPML outline carries the same URL in xmlUrl.
// Matching is exact; a trailing-slash or scheme difference is a miss, and the
// caller sees that as "no freshness", which is safe.
func (d *Document) Lookup(feedURL string) (Entry, bool) {
	if d == nil || feedURL == "" {
		return Entry{}, false
	}
	entry, ok := d.Feeds[feedURL]
	return entry, ok
}

// Age reports how long ago the sidecar was generated.
//
// A stale sidecar still sorts plausibly -- it is a hint, not a measurement --
// so nothing enforces a maximum age. This is reported instead, so an operator
// can see that the producer stopped running rather than inferring it from an
// odd-looking order.
func (d *Document) Age(now time.Time) (time.Duration, bool) {
	if d == nil || d.GeneratedAt == "" {
		return 0, false
	}
	generated, err := time.Parse(time.RFC3339, d.GeneratedAt)
	if err != nil {
		return 0, false
	}
	return now.Sub(generated), true
}
