package fetch

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// feedEntry is the common shape of an RSS item or Atom entry.
type feedEntry struct {
	Title     string
	Link      string
	Summary   string
	Published time.Time
}

type rssDoc struct {
	XMLName xml.Name
	// RSS 2.0
	Channel struct {
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
	// RSS 1.0 (RDF) puts items at the top level.
	Items []rssItem `xml:"item"`
	// Atom
	Entries []atomEntry `xml:"entry"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	GUID        string `xml:"guid"`
	Description string `xml:"description"`
	PubDate     string `xml:"pubDate"`
	Date        string `xml:"http://purl.org/dc/elements/1.1/ date"`
}

type atomEntry struct {
	Title string `xml:"title"`
	Links []struct {
		Href string `xml:"href,attr"`
		Rel  string `xml:"rel,attr"`
	} `xml:"link"`
	Summary   string `xml:"summary"`
	Content   string `xml:"content"`
	Published string `xml:"published"`
	Updated   string `xml:"updated"`
}

// parseFeed parses RSS 2.0, RSS 1.0 and Atom documents.
func parseFeed(body []byte) ([]feedEntry, error) {
	dec := xml.NewDecoder(bytes.NewReader(body))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	// Feeds that declare a legacy charset are rare among the configured
	// sources; reading them as-is beats rejecting the whole document.
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var doc rssDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse feed: %w", err)
	}
	var out []feedEntry
	items := append(doc.Channel.Items, doc.Items...)
	for _, it := range items {
		link := strings.TrimSpace(it.Link)
		if link == "" && strings.HasPrefix(strings.TrimSpace(it.GUID), "http") {
			link = strings.TrimSpace(it.GUID)
		}
		date := it.PubDate
		if date == "" {
			date = it.Date
		}
		out = append(out, feedEntry{
			Title:     cleanText(it.Title, 300),
			Link:      link,
			Summary:   cleanText(it.Description, 400),
			Published: parseDate(date),
		})
	}
	for _, e := range doc.Entries {
		link := ""
		for _, l := range e.Links {
			if l.Rel == "" || l.Rel == "alternate" {
				link = l.Href
				break
			}
		}
		if link == "" && len(e.Links) > 0 {
			link = e.Links[0].Href
		}
		sum := e.Summary
		if sum == "" {
			sum = e.Content
		}
		date := e.Published
		if date == "" {
			date = e.Updated
		}
		out = append(out, feedEntry{
			Title:     cleanText(e.Title, 300),
			Link:      strings.TrimSpace(link),
			Summary:   cleanText(sum, 400),
			Published: parseDate(date),
		})
	}
	return out, nil
}

var dateLayouts = []string{
	time.RFC1123Z, time.RFC1123, time.RFC3339, time.RFC3339Nano,
	"Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "Mon, 02 Jan 2006 15:04:05 Z",
	"2 Jan 2006 15:04:05 -0700", "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02",
	"Mon, 2 Jan 2006 15:04 -0700", "Mon, 02 Jan 2006 15:04:05 GMT",
}

// parseDate returns the zero time when nothing matches; callers treat that
// as "now".
func parseDate(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

var (
	tagRe   = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe = regexp.MustCompile(`\s+`)
)

// cleanText strips markup and entities, collapses whitespace and truncates to
// max runes.
func cleanText(s string, max int) string {
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = tagRe.ReplaceAllString(s, " ") // entity-encoded markup
	s = strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
	if utf8.RuneCountInString(s) > max {
		r := []rune(s)
		s = string(r[:max]) + "…"
	}
	return s
}
