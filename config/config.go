// Package config loads the World Radar configuration: the embedded default,
// optionally replaced by a file named in WORLDRADAR_CONFIG, plus secrets and
// deployment settings from the environment.
package config

import (
	_ "embed"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed config.yaml
var defaultYAML []byte

type Source struct {
	ID    string `yaml:"id"`
	Name  string `yaml:"name"`
	Kind  string `yaml:"kind"` // rss, wscn, usgs, southbound
	URL   string `yaml:"url"`
	Hint  string `yaml:"hint"` // world, capital, tech, policy, disaster
	Limit int    `yaml:"limit"`
	// MinScore filters wscn flashes by the source's own importance score.
	MinScore int `yaml:"min_score"`
	// MinMag filters USGS earthquakes by magnitude.
	MinMag float64 `yaml:"min_mag"`
}

type Market struct {
	Symbol string `yaml:"symbol"`
	Name   string `yaml:"name"`
}

type Fetch struct {
	Interval       time.Duration `yaml:"interval"`
	MaxAge         time.Duration `yaml:"max_age"`
	PerSourceLimit int           `yaml:"per_source_limit"`
}

type Classify struct {
	Model           string        `yaml:"model"`
	Interval        time.Duration `yaml:"interval"`
	BatchSize       int           `yaml:"batch_size"`
	DailyTokenCap   int           `yaml:"daily_token_cap"`
	MaxBacklog      int           `yaml:"max_backlog"`
	OpenEventWindow time.Duration `yaml:"open_event_window"`
}

type Push struct {
	MinImportance         int           `yaml:"min_importance"`
	RelevantMinImportance int           `yaml:"relevant_min_importance"`
	RelevantMinRelevance  int           `yaml:"relevant_min_relevance"`
	DailyCap              int           `yaml:"daily_cap"`
	MinSpacing            time.Duration `yaml:"min_spacing"`
	QuietStart            string        `yaml:"quiet_start"`
	QuietEnd              string        `yaml:"quiet_end"`
	DigestAt              string        `yaml:"digest_at"`
	DigestSize            int           `yaml:"digest_size"`
	// StrictQuiet holds even importance-5 alerts until quiet hours end.
	StrictQuiet bool `yaml:"strict_quiet"`
	// DigestBy ranks the digest by "importance" (default) or by the reader's
	// "relevance".
	DigestBy string `yaml:"digest_by"`
}

// inherit fills unset fields from the defaults.
func (p Push) inherit(d Push) Push {
	if p.MinImportance == 0 {
		p.MinImportance = d.MinImportance
	}
	if p.RelevantMinImportance == 0 {
		p.RelevantMinImportance = d.RelevantMinImportance
	}
	if p.RelevantMinRelevance == 0 {
		p.RelevantMinRelevance = d.RelevantMinRelevance
	}
	if p.DailyCap == 0 {
		p.DailyCap = d.DailyCap
	}
	if p.MinSpacing == 0 {
		p.MinSpacing = d.MinSpacing
	}
	if p.QuietStart == "" {
		p.QuietStart = d.QuietStart
	}
	if p.QuietEnd == "" {
		p.QuietEnd = d.QuietEnd
	}
	if p.DigestAt == "" {
		p.DigestAt = d.DigestAt
	}
	if p.DigestSize == 0 {
		p.DigestSize = d.DigestSize
	}
	if p.DigestBy == "" {
		p.DigestBy = d.DigestBy
	}
	return p
}

// User is one reader: the model scores relevance for each user separately,
// and each user has their own push channel and rules.
type User struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// Profile tells the model who the reader is; Rubric says what relevance
	// 3, 2 and 1 mean for them.
	Profile string `yaml:"profile"`
	Rubric  string `yaml:"rubric"`
	// BarkEnv names the environment variable holding the user's Bark key.
	BarkEnv string `yaml:"bark_env"`
	Push    Push   `yaml:"push"`

	BarkKey string `yaml:"-"`
}

type Config struct {
	Fetch    Fetch    `yaml:"fetch"`
	Classify Classify `yaml:"classify"`
	Market   struct {
		Interval time.Duration `yaml:"interval"`
	} `yaml:"market"`
	// Push holds the defaults for every user's push rules.
	Push      Push          `yaml:"push"`
	Users     []User        `yaml:"users"`
	Retention time.Duration `yaml:"retention"`
	Sources   []Source      `yaml:"sources"`
	Markets   []Market      `yaml:"markets"`

	// From the environment.
	Addr         string
	DataDir      string
	PublicURL    string
	DeepSeekKey  string
	DeepSeekURL  string
	BarkURL      string
	DisableFetch bool
}

// Load reads the configuration. Secrets come only from the environment.
func Load() (*Config, error) {
	raw := defaultYAML
	if p := os.Getenv("WORLDRADAR_CONFIG"); p != "" {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
		raw = b
	}
	var c Config
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	c.Addr = env("WORLDRADAR_ADDR", ":8090")
	c.DataDir = env("WORLDRADAR_DATA_DIR", "./data")
	c.PublicURL = strings.TrimRight(env("WORLDRADAR_PUBLIC_URL", "http://localhost:8090"), "/")
	c.DeepSeekKey = os.Getenv("DEEPSEEK_API_KEY")
	c.DeepSeekURL = env("DEEPSEEK_BASE_URL", "https://api.deepseek.com")
	c.BarkURL = env("BARK_URL", "https://api.day.app")
	c.DisableFetch, _ = strconv.ParseBool(os.Getenv("WORLDRADAR_DISABLE_FETCH"))
	if len(c.Users) == 0 {
		c.Users = []User{{ID: "me", Name: "我", BarkEnv: "BARK_KEY"}}
	}
	for i := range c.Users {
		u := &c.Users[i]
		u.Push = u.Push.inherit(c.Push)
		if u.BarkEnv != "" {
			u.BarkKey = os.Getenv(u.BarkEnv)
		}
	}
	return &c, c.validate()
}

// Primary is the first user; the legacy single-reader data belongs to them.
func (c *Config) Primary() User { return c.Users[0] }

func (c *Config) UserIDs() []string {
	ids := make([]string, len(c.Users))
	for i, u := range c.Users {
		ids[i] = u.ID
	}
	return ids
}

func (c *Config) validate() error {
	if c.Fetch.Interval < time.Minute {
		return fmt.Errorf("fetch.interval must be at least 1m")
	}
	if c.Classify.BatchSize <= 0 || c.Classify.BatchSize > 40 {
		return fmt.Errorf("classify.batch_size must be 1..40")
	}
	seen := map[string]bool{}
	for _, s := range c.Sources {
		if s.ID == "" || s.URL == "" {
			return fmt.Errorf("source %q needs id and url", s.Name)
		}
		if seen[s.ID] {
			return fmt.Errorf("duplicate source id %q", s.ID)
		}
		seen[s.ID] = true
	}
	users := map[string]bool{}
	for _, u := range c.Users {
		if !validUserID(u.ID) {
			return fmt.Errorf("user id %q must be 1-16 lowercase letters or digits", u.ID)
		}
		if users[u.ID] {
			return fmt.Errorf("duplicate user id %q", u.ID)
		}
		users[u.ID] = true
		for _, v := range []string{u.Push.QuietStart, u.Push.QuietEnd, u.Push.DigestAt} {
			if _, err := ParseClock(v); err != nil {
				return fmt.Errorf("user %s: %w", u.ID, err)
			}
		}
	}
	return nil
}

func validUserID(s string) bool {
	if len(s) == 0 || len(s) > 16 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// ParseClock parses "HH:MM" into minutes after midnight.
func ParseClock(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("bad clock time %q, want HH:MM", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// Beijing is the timezone used for days, quiet hours and the digest.
var Beijing = time.FixedZone("CST", 8*3600)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
