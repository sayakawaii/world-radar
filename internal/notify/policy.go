// Package notify decides which events deserve a phone notification and
// sends them through a Notifier, under a daily cap, a minimum spacing and
// quiet hours.
package notify

import (
	"sort"
	"time"

	"github.com/sayakawaii/world-radar/config"
	"github.com/sayakawaii/world-radar/internal/model"
)

// Policy holds the push rules with clock times resolved to minutes.
type Policy struct {
	cfg        config.Push
	quietStart int
	quietEnd   int
	digestAt   int
}

func NewPolicy(cfg config.Push) Policy {
	qs, _ := config.ParseClock(cfg.QuietStart)
	qe, _ := config.ParseClock(cfg.QuietEnd)
	da, _ := config.ParseClock(cfg.DigestAt)
	return Policy{cfg: cfg, quietStart: qs, quietEnd: qe, digestAt: da}
}

// Qualifies reports whether an event is worth an alert at all, and has not
// already been pushed at this importance.
func (p Policy) Qualifies(e *model.Event) bool {
	if e.Importance <= e.PushedLevel {
		return false
	}
	return e.Importance >= p.cfg.MinImportance ||
		(e.Importance >= p.cfg.RelevantMinImportance && e.Relevance >= p.cfg.RelevantMinRelevance)
}

// Quiet reports whether t falls in quiet hours (Beijing time). The window may
// wrap midnight.
func (p Policy) Quiet(t time.Time) bool {
	bj := t.In(config.Beijing)
	m := bj.Hour()*60 + bj.Minute()
	if p.quietStart <= p.quietEnd {
		return m >= p.quietStart && m < p.quietEnd
	}
	return m >= p.quietStart || m < p.quietEnd
}

// DigestDue reports whether the daily digest should go out now, given the
// Beijing day it was last sent.
func (p Policy) DigestDue(t time.Time, lastDay string) bool {
	bj := t.In(config.Beijing)
	day := bj.Format("2006-01-02")
	return day != lastDay && bj.Hour()*60+bj.Minute() >= p.digestAt
}

// Decide picks which pending events to send now. pushTimes are today's
// (Beijing day) alert times in ascending order. It returns the events to send
// in one notification and the events to keep waiting; expired events are
// dropped.
func (p Policy) Decide(now time.Time, pending []model.Event, pushTimes []int64) (send, keep []model.Event) {
	const maxAge = 12 * time.Hour
	var live []model.Event
	for _, e := range pending {
		if now.Sub(time.Unix(e.LastUpdated, 0)) <= maxAge {
			live = append(live, e)
		}
	}
	if len(live) == 0 {
		return nil, nil
	}
	if len(pushTimes) >= p.cfg.DailyCap {
		return nil, live
	}
	quiet := p.Quiet(now)
	spaced := len(pushTimes) == 0 || now.Sub(time.Unix(pushTimes[len(pushTimes)-1], 0)) >= p.cfg.MinSpacing
	for _, e := range live {
		top := e.Importance >= 5
		// Top events skip the spacing rule; nothing but top events breaks
		// the quiet hours, and with StrictQuiet nothing does.
		if (quiet && (!top || p.cfg.StrictQuiet)) || (!spaced && !top) {
			keep = append(keep, e)
			continue
		}
		send = append(send, e)
	}
	if len(send) == 0 {
		return nil, keep
	}
	sort.SliceStable(send, func(i, j int) bool {
		if send[i].Importance != send[j].Importance {
			return send[i].Importance > send[j].Importance
		}
		return send[i].Relevance > send[j].Relevance
	})
	return send, keep
}
