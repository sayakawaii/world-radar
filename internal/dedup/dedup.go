// Package dedup detects near-duplicate headlines before they reach the
// classifier. Exact URL repeats are handled by the store's unique index; this
// catches the same story syndicated under a different URL.
package dedup

import (
	"strings"
	"sync"
	"unicode"
)

// Threshold is the token-set Jaccard similarity at which two titles count as
// the same story.
const Threshold = 0.6

type Filter struct {
	mu     sync.Mutex
	recent [][]string // token sets, oldest first
	max    int
}

func New(max int) *Filter { return &Filter{max: max} }

// Seed loads titles without checking them, e.g. after a restart.
func (f *Filter) Seed(titles []string) {
	for _, t := range titles {
		f.add(Tokens(t))
	}
}

// Check reports whether title duplicates a recent one, and remembers it if not.
func (f *Filter) Check(title string) bool {
	toks := Tokens(title)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(toks) >= 4 {
		for i := len(f.recent) - 1; i >= 0; i-- {
			if Jaccard(toks, f.recent[i]) >= Threshold {
				return true
			}
		}
	}
	f.recentAppend(toks)
	return false
}

func (f *Filter) add(toks []string) {
	f.mu.Lock()
	f.recentAppend(toks)
	f.mu.Unlock()
}

func (f *Filter) recentAppend(toks []string) {
	f.recent = append(f.recent, toks)
	if len(f.recent) > f.max {
		f.recent = f.recent[len(f.recent)-f.max:]
	}
}

// Tokens turns a headline into a sorted-free token set: lower-cased words for
// alphabetic scripts and character bigrams for CJK runs. A trailing
// " - Publisher" suffix (Google News style) is dropped.
func Tokens(title string) []string {
	if i := strings.LastIndex(title, " - "); i > len(title)/2 {
		title = title[:i]
	}
	set := map[string]struct{}{}
	var word []rune
	var cjk []rune
	flushWord := func() {
		if len(word) > 1 || (len(word) == 1 && unicode.IsDigit(word[0])) {
			set[string(word)] = struct{}{}
		}
		word = word[:0]
	}
	flushCJK := func() {
		if len(cjk) == 1 {
			set[string(cjk)] = struct{}{}
		}
		for i := 0; i+1 < len(cjk); i++ {
			set[string(cjk[i:i+2])] = struct{}{}
		}
		cjk = cjk[:0]
	}
	for _, r := range strings.ToLower(title) {
		switch {
		case isCJK(r):
			flushWord()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			word = append(word, r)
		default:
			flushWord()
			flushCJK()
		}
	}
	flushWord()
	flushCJK()
	out := make([]string, 0, len(set))
	for k := range set {
		if !stopwords[k] {
			out = append(out, k)
		}
	}
	return out
}

func Jaccard(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	set := make(map[string]struct{}, len(a))
	for _, x := range a {
		set[x] = struct{}{}
	}
	inter := 0
	for _, y := range b {
		if _, ok := set[y]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	return float64(inter) / float64(union)
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

var stopwords = map[string]bool{
	"the": true, "a": true, "an": true, "of": true, "to": true, "in": true, "on": true, "for": true,
	"and": true, "as": true, "at": true, "by": true, "is": true, "with": true, "from": true, "after": true,
	"its": true, "it": true, "be": true, "are": true, "says": true, "said": true,
}
