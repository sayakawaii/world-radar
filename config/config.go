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
}

type Config struct {
	Fetch    Fetch    `yaml:"fetch"`
	Classify Classify `yaml:"classify"`
	Market   struct {
		Interval time.Duration `yaml:"interval"`
	} `yaml:"market"`
	Push      Push          `yaml:"push"`
	Retention time.Duration `yaml:"retention"`
	Sources   []Source      `yaml:"sources"`
	Markets   []Market      `yaml:"markets"`

	// From the environment.
	Addr         string
	DataDir      string
	PublicURL    string
	DeepSeekKey  string
	DeepSeekURL  string
	BarkKey      string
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
	c.BarkKey = os.Getenv("BARK_KEY")
	c.BarkURL = env("BARK_URL", "https://api.day.app")
	c.DisableFetch, _ = strconv.ParseBool(os.Getenv("WORLDRADAR_DISABLE_FETCH"))
	return &c, c.validate()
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
	for _, v := range []string{c.Push.QuietStart, c.Push.QuietEnd, c.Push.DigestAt} {
		if _, err := ParseClock(v); err != nil {
			return err
		}
	}
	return nil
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
