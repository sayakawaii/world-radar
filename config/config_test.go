package config

import (
	"testing"
	"time"
)

func TestDefaultConfigUsers(t *testing.T) {
	t.Setenv("BARK_KEY", "k1")
	t.Setenv("BARK_KEY_STACYY", "k2")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Primary().ID != "ming" || c.Primary().BarkKey != "k1" {
		t.Fatalf("primary user: %+v", c.Primary())
	}
	var her *User
	for i := range c.Users {
		if c.Users[i].ID == "stacyy" {
			her = &c.Users[i]
		}
	}
	if her == nil || her.BarkKey != "k2" {
		t.Fatal("stacyy missing or without her key")
	}
	p := her.Push
	if p.DailyCap != 4 || !p.StrictQuiet || p.QuietEnd != "10:00" || p.DigestBy != "relevance" {
		t.Fatalf("her overrides: %+v", p)
	}
	if p.MinImportance != 5 || p.DigestSize != 5 {
		t.Fatalf("unset fields inherit the defaults: %+v", p)
	}
	if c.Primary().Push.MinSpacing != 20*time.Minute {
		t.Fatalf("primary keeps the defaults: %+v", c.Primary().Push)
	}
}
