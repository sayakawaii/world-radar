package classify

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/sayakawaii/world-radar/internal/geo"
	"github.com/sayakawaii/world-radar/internal/model"
)

// Result is one classified item as returned by the model, after normalize.
type Result struct {
	I          int      `json:"i"`
	Skip       bool     `json:"skip"`
	Event      *flexInt `json:"event"`
	SameAs     *flexInt `json:"same_as"`
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Category   string   `json:"category"`
	Importance flexInt  `json:"importance"`
	// Rel is per-user relevance; Relevance is the single-reader form, read
	// as the primary user's when Rel is missing.
	Rel       map[string]flexInt `json:"rel"`
	Relevance flexInt            `json:"relevance"`
	Country   string             `json:"country"`
	City      string             `json:"city"`
	Lat       flexFloat          `json:"lat"`
	Lon       flexFloat          `json:"lon"`
	Impact    string             `json:"impact"`
	Mechanism string             `json:"mechanism"`
	Nature    string             `json:"nature"`
	Flow      *rawFlow           `json:"flow"`
}

type rawFlow struct {
	AmountUSD flexFloat `json:"amount_usd"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	Type      string    `json:"type"`
	Label     string    `json:"label"`
}

// flexInt and flexFloat accept numbers, numeric strings and null, because
// models are not always disciplined about JSON types.
type flexInt int

func (f *flexInt) UnmarshalJSON(b []byte) error {
	var v flexFloat
	if err := v.UnmarshalJSON(b); err != nil {
		return err
	}
	*f = flexInt(v)
	return nil
}

type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	var v float64
	if _, err := fmt.Sscan(s, &v); err != nil {
		*f = 0
		return nil
	}
	*f = flexFloat(v)
	return nil
}

// ParseResults extracts results from a model reply, tolerating code fences,
// a bare array, or prose around the JSON.
func ParseResults(content string, n int) ([]Result, error) {
	s := strings.TrimSpace(content)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)

	var wrapped struct {
		Results []Result `json:"results"`
	}
	var list []Result
	if err := json.Unmarshal([]byte(s), &wrapped); err == nil && wrapped.Results != nil {
		list = wrapped.Results
	} else if err := json.Unmarshal([]byte(s), &list); err != nil {
		start, end := strings.Index(s, "{"), strings.LastIndex(s, "}")
		if start < 0 || end <= start || json.Unmarshal([]byte(s[start:end+1]), &wrapped) != nil {
			return nil, fmt.Errorf("unparseable model output: %.200s", s)
		}
		list = wrapped.Results
	}
	out := make([]Result, 0, len(list))
	seen := map[int]bool{}
	for _, r := range list {
		if r.I < 0 || r.I >= n || seen[r.I] {
			continue
		}
		seen[r.I] = true
		if r.SameAs != nil && (int(*r.SameAs) < 0 || int(*r.SameAs) >= r.I) {
			r.SameAs = nil
		}
		normalize(&r)
		out = append(out, r)
	}
	return out, nil
}

var categories = setOf(model.Categories)
var flowTypes = setOf(model.FlowTypes)

func normalize(r *Result) {
	r.Title = clip(strings.TrimSpace(r.Title), 60)
	r.Summary = clip(strings.TrimSpace(r.Summary), 300)
	r.Impact = clip(strings.TrimSpace(r.Impact), 160)
	r.Mechanism = clip(strings.TrimSpace(r.Mechanism), 200)
	r.City = clip(strings.TrimSpace(r.City), 30)
	if r.Skip || r.Title == "" {
		r.Skip = true
		return
	}
	r.Category = strings.ToLower(strings.TrimSpace(r.Category))
	if !categories[r.Category] {
		r.Category = "other"
	}
	r.Importance = clampInt(r.Importance, 1, 5)
	r.Relevance = clampInt(r.Relevance, 0, 3)
	for k, v := range r.Rel {
		r.Rel[k] = clampInt(v, 0, 3)
	}
	if r.Nature != "opinion" {
		r.Nature = "fact"
	}
	r.Country = strings.ToUpper(strings.TrimSpace(r.Country))
	if len(r.Country) != 2 {
		r.Country = ""
	}
	if r.Flow != nil && !validFlow(r.Flow) {
		r.Flow = nil
	}
}

func validFlow(f *rawFlow) bool {
	f.From = strings.ToUpper(strings.TrimSpace(f.From))
	f.To = strings.ToUpper(strings.TrimSpace(f.To))
	f.Type = strings.ToLower(strings.TrimSpace(f.Type))
	f.Label = clip(strings.TrimSpace(f.Label), 40)
	if f.AmountUSD <= 0 || f.AmountUSD > 1e13 || f.From == f.To || !flowTypes[f.Type] {
		return false
	}
	_, okFrom := geo.Lookup(f.From)
	_, okTo := geo.Lookup(f.To)
	return okFrom && okTo
}

func clampInt(v flexInt, lo, hi int) flexInt {
	if int(v) < lo {
		return flexInt(lo)
	}
	if int(v) > hi {
		return flexInt(hi)
	}
	return v
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func setOf(xs []string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}
