package opml

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"

	"linkding-to-opml/internal/feeds"
)

func resultsFor(urls ...string) []*feeds.FeedDiscoveryResult {
	out := make([]*feeds.FeedDiscoveryResult, 0, len(urls))
	for _, u := range urls {
		out = append(out, &feeds.FeedDiscoveryResult{
			URL:       u,
			FeedURL:   u,
			FeedTitle: strings.TrimPrefix(u, "https://"),
		})
	}
	return out
}

func render(t *testing.T, doc *OPML) string {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(doc); err != nil {
		t.Fatalf("encode: %v", err)
	}
	if err := enc.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	return buf.String()
}

func intPtr(v int) *int { return &v }

func TestApplyFreshnessAnnotatesMatchingOutlines(t *testing.T) {
	doc := GenerateOPML(resultsFor("https://a.example/feed", "https://b.example/feed"), "t")

	annotated := doc.ApplyFreshness(func(feedURL string) (FeedFreshness, bool) {
		if feedURL != "https://a.example/feed" {
			return FeedFreshness{}, false
		}
		return FeedFreshness{
			LastPost:   "2026-12-20T03:00:00Z",
			LastFetch:  "2026-12-20T04:01:00Z",
			ErrorCount: intPtr(0),
		}, true
	})

	if annotated != 1 {
		t.Errorf("annotated = %d, want 1", annotated)
	}
	out := render(t, doc)
	if !strings.Contains(out, `feedspool:lastPost="2026-12-20T03:00:00Z"`) {
		t.Errorf("rendered OPML is missing the lastPost attribute:\n%s", out)
	}
	// The namespace must be declared for the prefixed attributes to parse.
	if !strings.Contains(out, `xmlns:feedspool=`) {
		t.Errorf("rendered OPML declares annotated attributes but no namespace:\n%s", out)
	}
}

func TestApplyFreshnessLeavesUnmatchedOutlinesAlone(t *testing.T) {
	doc := GenerateOPML(resultsFor("https://a.example/feed", "https://unknown.example/feed"), "t")

	doc.ApplyFreshness(func(feedURL string) (FeedFreshness, bool) {
		if feedURL == "https://unknown.example/feed" {
			return FeedFreshness{}, false
		}
		return FeedFreshness{LastPost: "2026-12-20T03:00:00Z", ErrorCount: intPtr(0)}, true
	})

	out := render(t, doc)
	if n := strings.Count(out, "feedspool:lastPost="); n != 1 {
		t.Errorf("lastPost appears %d times, want 1 (an unknown feed keeps no hint)", n)
	}
}

// The disabled case matters most: with no feedspool data the document must be
// exactly what this tool produced before the integration existed.
func TestApplyFreshnessWithNoMatchesProducesNoNamespace(t *testing.T) {
	before := GenerateOPML(resultsFor("https://a.example/feed"), "t")
	baseline := render(t, before)

	after := GenerateOPML(resultsFor("https://a.example/feed"), "t")
	if annotated := after.ApplyFreshness(func(string) (FeedFreshness, bool) { return FeedFreshness{}, false }); annotated != 0 {
		t.Errorf("annotated = %d, want 0", annotated)
	}

	if got := render(t, after); got != baseline {
		t.Errorf("document changed with zero matches\n--- baseline ---\n%s\n--- after ---\n%s", baseline, got)
	}
	if strings.Contains(baseline, "feedspool:") {
		t.Error("baseline unexpectedly carries feedspool annotations")
	}
}

func TestApplyFreshnessNilLookupIsANoOp(t *testing.T) {
	baseline := render(t, GenerateOPML(resultsFor("https://a.example/feed"), "t"))

	doc := GenerateOPML(resultsFor("https://a.example/feed"), "t")
	if annotated := doc.ApplyFreshness(nil); annotated != 0 {
		t.Errorf("annotated = %d, want 0 for a nil lookup", annotated)
	}

	if got := render(t, doc); got != baseline {
		t.Errorf("nil lookup changed the document:\n%s", got)
	}
}

func TestApplyFreshnessWritesExplicitZeroErrors(t *testing.T) {
	// Zero errors is a fact worth stating; absent means never observed. A
	// pointer plus omitempty keeps those two apart.
	doc := GenerateOPML(resultsFor("https://a.example/feed"), "t")
	doc.ApplyFreshness(func(string) (FeedFreshness, bool) {
		return FeedFreshness{ErrorCount: intPtr(0)}, true
	})

	if out := render(t, doc); !strings.Contains(out, `feedspool:errorCount="0"`) {
		t.Errorf("expected an explicit zero errorCount:\n%s", out)
	}
}

func TestApplyFreshnessNilDocumentIsSafe(t *testing.T) {
	var doc *OPML
	if annotated := doc.ApplyFreshness(func(string) (FeedFreshness, bool) { return FeedFreshness{}, true }); annotated != 0 {
		t.Errorf("annotated = %d, want 0 for a nil document", annotated)
	}
}
