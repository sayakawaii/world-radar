// Package model holds the types shared by the pipeline, the store and the API.
package model

// Item is one raw article or flash from a source.
type Item struct {
	ID          int64  `json:"id"`
	SourceID    string `json:"source_id"`
	SourceName  string `json:"source_name"`
	Hint        string `json:"-"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	Summary     string `json:"-"`
	PublishedAt int64  `json:"published_at"` // unix seconds
	FetchedAt   int64  `json:"-"`
	EventID     int64  `json:"-"`

	// Set by fetchers that know the location already (earthquakes) or carry a
	// structured flow (southbound connect); these bypass parts of the LLM step.
	Lat, Lon *float64 `json:"-"`
	Flow     *Flow    `json:"-"`
}

// Event is a deduplicated story: one or more items about the same thing.
type Event struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	Summary    string `json:"summary"`
	Category   string `json:"category"`
	Importance int    `json:"importance"`
	// Relevance is the primary user's score, kept for older clients; Rel has
	// every user's.
	Relevance    int            `json:"relevance"`
	Rel          map[string]int `json:"rel,omitempty"`
	Country      string         `json:"country"`
	City         string         `json:"city"`
	Lat          float64        `json:"lat"`
	Lon          float64        `json:"lon"`
	HasGeo       bool           `json:"has_geo"`
	MarketImpact string         `json:"market_impact"`
	Mechanism    string         `json:"mechanism"`
	Nature       string         `json:"nature"` // fact, opinion
	FirstSeen    int64          `json:"first_seen"`
	LastUpdated  int64          `json:"last_updated"`
	ItemCount    int            `json:"item_count"`
	// Pushed is the importance each user was last alerted at. PushedLevel is
	// the same for one user, set on per-user copies for the push policy.
	Pushed      map[string]int `json:"-"`
	PushedLevel int            `json:"-"`

	Flow    *Flow    `json:"flow,omitempty"`
	Items   []Item   `json:"items,omitempty"`
	Sources []string `json:"sources,omitempty"`
}

// ForUser returns a copy with Relevance and PushedLevel set to the user's.
func (e Event) ForUser(id string) Event {
	e.Relevance = e.Rel[id]
	e.PushedLevel = e.Pushed[id]
	return e
}

// Flow is a capital movement with an amount and both ends.
type Flow struct {
	ID          int64   `json:"id"`
	EventID     int64   `json:"event_id"`
	AmountUSD   float64 `json:"amount_usd"`
	FromCountry string  `json:"from"`
	ToCountry   string  `json:"to"`
	FlowType    string  `json:"type"`
	Label       string  `json:"label"`
	CreatedAt   int64   `json:"created_at"`

	FromLat float64 `json:"from_lat"`
	FromLon float64 `json:"from_lon"`
	ToLat   float64 `json:"to_lat"`
	ToLon   float64 `json:"to_lon"`
	Title   string  `json:"title,omitempty"`
}

type Quote struct {
	Symbol    string  `json:"symbol"`
	Name      string  `json:"name"`
	Price     float64 `json:"price"`
	ChangePct float64 `json:"change_pct"`
	UpdatedAt int64   `json:"updated_at"`
}

type SourceHealth struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	OK        bool   `json:"ok"`
	LastOK    int64  `json:"last_ok"`
	LastError string `json:"last_error"`
	LastCount int    `json:"last_count"`
	CheckedAt int64  `json:"checked_at"`
}

// Categories, in display order.
var Categories = []string{"conflict", "macro", "markets", "energy", "tech", "policy", "disaster", "other"}

// FlowTypes accepted from the classifier.
var FlowTypes = []string{"investment", "southbound", "fund_flow", "financing", "aid"}
