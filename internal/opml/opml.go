package opml

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"linkding-to-opml/internal/feeds"

	"github.com/sirupsen/logrus"
)

// OPML represents the root OPML document structure
type OPML struct {
	XMLName xml.Name `xml:"opml"`
	Version string   `xml:"version,attr"`
	// Declared only when freshness annotations are present, so an OPML with no
	// feedspool data is byte-identical to one produced before the integration.
	XmlnsFeedspool string `xml:"xmlns:feedspool,attr,omitempty"`
	Head           Head   `xml:"head"`
	Body           Body   `xml:"body"`
}

// Head contains metadata about the OPML document
type Head struct {
	XMLName      xml.Name `xml:"head"`
	Title        string   `xml:"title"`
	DateCreated  string   `xml:"dateCreated,omitempty"`
	DateModified string   `xml:"dateModified,omitempty"`
	OwnerName    string   `xml:"ownerName,omitempty"`
	OwnerEmail   string   `xml:"ownerEmail,omitempty"`
	Docs         string   `xml:"docs,omitempty"`
}

// Body contains the outline elements
type Body struct {
	XMLName  xml.Name  `xml:"body"`
	Outlines []Outline `xml:"outline"`
}

// Outline represents a feed entry in the OPML
type Outline struct {
	XMLName  xml.Name  `xml:"outline"`
	Title    string    `xml:"title,attr"`
	Text     string    `xml:"text,attr"`
	XMLURL   string    `xml:"xmlUrl,attr"`
	HTMLURL  string    `xml:"htmlUrl,attr"`
	Type     string    `xml:"type,attr,omitempty"`
	Children []Outline `xml:"outline,omitempty"`

	// Freshness annotations, present only when a feedspool sidecar was merged.
	//
	// These are namespaced rather than plain attributes because they are
	// foreign to the OPML 2.0 spec, so a strict consumer can ignore them
	// wholesale. The element is otherwise a spec-clean OPML file that any feed
	// reader can import; the namespace is the marker that says "there is extra
	// data here for whoever wants it".
	//
	// This is baked into the document because the consumer is a static blog:
	// the published OPML is fetched live by a browser component that has no
	// access to feedspool's sidecar, so the freshness has to arrive with the
	// file. GenerateOPML therefore does not sort -- sorting by a field most
	// consumers cannot see would make the file's own order look arbitrary.
	LastPost   string `xml:"feedspool:lastPost,attr,omitempty"`
	LastFetch  string `xml:"feedspool:lastFetch,attr,omitempty"`
	ErrorCount *int   `xml:"feedspool:errorCount,attr,omitempty"`
}

// FeedFreshness is one feed's freshness, as merged from a feedspool sidecar.
// It is a plain value type so opml does not import the feedspool loader.
type FeedFreshness struct {
	LastPost   string
	LastFetch  string
	ErrorCount *int
}

// ApplyFreshness annotates outlines from a lookup keyed by feed URL and
// declares the namespace when it annotates anything.
//
// A feed absent from the lookup is left alone -- its freshness is simply
// unknown, and absent attributes express that without inventing a value. The
// function returns how many outlines it annotated, which is what decides
// whether the namespace is worth declaring.
func (o *OPML) ApplyFreshness(lookup func(feedURL string) (FeedFreshness, bool)) int {
	if o == nil || lookup == nil {
		return 0
	}
	annotated := 0
	var walk func(outlines []Outline)
	walk = func(outlines []Outline) {
		for i := range outlines {
			if outlines[i].XMLURL != "" {
				if f, ok := lookup(outlines[i].XMLURL); ok {
					outlines[i].LastPost = f.LastPost
					outlines[i].LastFetch = f.LastFetch
					outlines[i].ErrorCount = f.ErrorCount
					annotated++
				}
			}
			walk(outlines[i].Children)
		}
	}
	walk(o.Body.Outlines)

	if annotated > 0 {
		o.XmlnsFeedspool = "https://feedspool.lmorchard.com/xmlns/freshness"
	}
	return annotated
}

// GenerateOPML creates an OPML document from feed discovery results
func GenerateOPML(results []*feeds.FeedDiscoveryResult, title string) *OPML {
	logrus.WithFields(logrus.Fields{
		"feed_count": len(results),
		"title":      title,
	}).Debug("Generating OPML document")

	now := time.Now().Format(time.RFC1123)

	opml := &OPML{
		Version: "2.0",
		Head: Head{
			Title:        title,
			DateCreated:  now,
			DateModified: now,
			OwnerName:    "linkding-to-opml",
			Docs:         "http://www.opml.org/spec2",
		},
		Body: Body{
			Outlines: make([]Outline, 0, len(results)),
		},
	}

	// Several bookmarks on one site commonly resolve to that site's single
	// feed. Emitting an outline per bookmark would subscribe a reader to the
	// same feed repeatedly, so keep only the first result for each feed URL.
	seenFeedURLs := make(map[string]bool, len(results))
	duplicates := 0

	// Convert feed discovery results to OPML outlines
	for _, result := range results {
		if result.IsSuccessful() {
			if seenFeedURLs[result.FeedURL] {
				duplicates++
				logrus.WithFields(logrus.Fields{
					"feed_url": result.FeedURL,
					"html_url": result.URL,
				}).Debug("Skipped duplicate feed in OPML")
				continue
			}
			seenFeedURLs[result.FeedURL] = true

			outline := Outline{
				Title:   result.FeedTitle,
				Text:    result.FeedTitle,
				XMLURL:  result.FeedURL,
				HTMLURL: result.URL,
				Type:    "rss", // Default to RSS type for feed readers
			}

			opml.Body.Outlines = append(opml.Body.Outlines, outline)

			logrus.WithFields(logrus.Fields{
				"feed_title": result.FeedTitle,
				"feed_url":   result.FeedURL,
				"html_url":   result.URL,
			}).Debug("Added feed to OPML")
		}
	}

	logrus.WithFields(logrus.Fields{
		"outline_count":     len(opml.Body.Outlines),
		"duplicates_merged": duplicates,
	}).Info("Generated OPML document")

	return opml
}

// WriteOPML writes an OPML document to a file.
//
// The document is staged in a temporary file in the destination directory and
// then renamed into place. A published OPML is fetched live by a web component,
// so a failed or partial write must never truncate a file that is currently
// being served: a reader sees either the previous document or the complete new
// one, never a half-written one.
func WriteOPML(opml *OPML, filePath string) error {
	logrus.WithField("file_path", filePath).Info("Writing OPML file")

	// Create directory if it doesn't exist
	dir := filepath.Dir(filePath)
	if dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", dir, err)
		}
	}

	// Stage alongside the destination so the final rename is atomic (same
	// filesystem) and the hidden temp file is never itself served.
	tmp, err := os.CreateTemp(dir, ".opml-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temporary OPML file: %w", err)
	}
	tmpPath := tmp.Name()

	// os.CreateTemp always creates the file 0600, ignoring the umask. That is
	// right for a private file, but this document is renamed into place and may
	// then be served by a web server running as a different user — a published
	// OPML is fetched live by the blogroll web component. At 0600 the server
	// gets EACCES and answers 403, which is exactly how this shipped and broke.
	// Widen to 0644 before the rename so the destination keeps a readable mode.
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return fmt.Errorf("failed to set OPML file mode: %w", err)
	}

	// On any failure path before the rename, remove the temp file so a crash
	// cannot leave stray partial documents behind. After a successful rename
	// tmpPath no longer exists and Remove is a harmless no-op.
	committed := false
	defer func() {
		_ = tmp.Close() // no-op once already closed below
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	// Write XML declaration
	if _, err := tmp.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`); err != nil {
		return fmt.Errorf("failed to write XML declaration: %w", err)
	}
	if _, err := tmp.WriteString("\n"); err != nil {
		return fmt.Errorf("failed to write newline: %w", err)
	}

	// Create XML encoder with indentation
	encoder := xml.NewEncoder(tmp)
	encoder.Indent("", "  ")

	// Encode OPML structure
	if err := encoder.Encode(opml); err != nil {
		return fmt.Errorf("failed to encode OPML: %w", err)
	}

	// Flush encoder
	if err := encoder.Flush(); err != nil {
		return fmt.Errorf("failed to flush XML encoder: %w", err)
	}

	// Close before renaming so every byte has reached the filesystem.
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close temporary OPML file: %w", err)
	}

	// Atomic replace of the destination.
	if err := os.Rename(tmpPath, filePath); err != nil {
		return fmt.Errorf("failed to replace OPML file: %w", err)
	}
	committed = true

	logrus.WithFields(logrus.Fields{
		"file_path":     filePath,
		"outline_count": len(opml.Body.Outlines),
	}).Info("Successfully wrote OPML file")

	return nil
}

// ValidateOPML performs basic validation on an OPML document
func ValidateOPML(opml *OPML) error {
	if opml == nil {
		return fmt.Errorf("OPML document is nil")
	}

	if opml.Version != "2.0" {
		return fmt.Errorf("unsupported OPML version: %s", opml.Version)
	}

	if opml.Head.Title == "" {
		return fmt.Errorf("OPML head title is required")
	}

	if len(opml.Body.Outlines) == 0 {
		logrus.Warn("OPML document has no outlines (no feeds)")
	}

	// Validate outlines
	for i, outline := range opml.Body.Outlines {
		if outline.XMLURL == "" {
			return fmt.Errorf("outline %d is missing xmlUrl attribute", i)
		}

		if outline.HTMLURL == "" {
			return fmt.Errorf("outline %d is missing htmlUrl attribute", i)
		}

		if outline.Title == "" && outline.Text == "" {
			logrus.WithField("outline_index", i).Warn("Outline has no title or text")
		}
	}

	logrus.WithField("outline_count", len(opml.Body.Outlines)).Debug("OPML validation passed")

	return nil
}

// GetStats returns statistics about the OPML document
func (o *OPML) GetStats() map[string]interface{} {
	return map[string]interface{}{
		"version":       o.Version,
		"title":         o.Head.Title,
		"outline_count": len(o.Body.Outlines),
		"date_created":  o.Head.DateCreated,
	}
}

// FeedEntry represents a feed entry extracted from OPML for importing
type FeedEntry struct {
	XMLURL      string
	HTMLURL     string
	Title       string
	Description string
}

// ReadFile reads and parses an OPML file
func ReadFile(filePath string) (*OPML, error) {
	logrus.WithField("file_path", filePath).Debug("Reading OPML file")

	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open OPML file: %w", err)
	}
	defer file.Close()

	var opml OPML
	decoder := xml.NewDecoder(file)
	if err := decoder.Decode(&opml); err != nil {
		return nil, fmt.Errorf("failed to parse OPML file: %w", err)
	}

	logrus.WithFields(logrus.Fields{
		"version":       opml.Version,
		"title":         opml.Head.Title,
		"outline_count": len(opml.Body.Outlines),
	}).Info("Successfully parsed OPML file")

	return &opml, nil
}

// GetAllFeeds recursively extracts all feed entries from the OPML, flattening the hierarchy
func (o *OPML) GetAllFeeds() []FeedEntry {
	var feeds []FeedEntry

	for _, outline := range o.Body.Outlines {
		feeds = append(feeds, extractFeedsFromOutline(outline)...)
	}

	logrus.WithField("feed_count", len(feeds)).Debug("Extracted all feeds from OPML")
	return feeds
}

// extractFeedsFromOutline recursively extracts feeds from an outline and its children
func extractFeedsFromOutline(outline Outline) []FeedEntry {
	var feeds []FeedEntry

	// If this outline has an xmlUrl, it's a feed entry
	if outline.XMLURL != "" {
		title := outline.Title
		if title == "" {
			title = outline.Text
		}

		feed := FeedEntry{
			XMLURL:      outline.XMLURL,
			HTMLURL:     outline.HTMLURL,
			Title:       title,
			Description: outline.Text,
		}

		feeds = append(feeds, feed)

		logrus.WithFields(logrus.Fields{
			"title":    feed.Title,
			"xml_url":  feed.XMLURL,
			"html_url": feed.HTMLURL,
		}).Debug("Extracted feed entry from outline")
	}

	// Recursively process children
	for _, child := range outline.Children {
		feeds = append(feeds, extractFeedsFromOutline(child)...)
	}

	return feeds
}
