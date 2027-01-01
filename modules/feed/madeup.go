package feed

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/zsrv/goscape/modules/hiscore"
	events "github.com/zsrv/goscape/pkg/feed"
)

// The test environment's events. There is one every five seconds, and which
// one it is follows from its number alone: nothing is stored, every
// deployment has the same ones, and software that is tried out can be stopped
// and go on, read what is a week old, and come too late for what is older.
// openapi.yaml tells what is worth knowing about them.

const (
	madeUpEvery   = 5 * time.Second
	madeUpProfile = "main"
	// Of so many events, one is a player reaching a level who is deleted half
	// as many events later, and renamed half way to that.
	leaverCycle   = 60
	leaverLevels  = leaverCycle/2 - 1
	leaverRenamed = leaverCycle*3/4 - 1
	leaverGoes    = leaverCycle - 1
)

// madeUpSince is when event number 0 would have been.
var madeUpSince = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

type madeUp struct {
	now func() time.Time
	// ups are the levels that the hiscores' made-up players have there. They
	// reach them again and again.
	ups []events.Event
}

func newMadeUp(now func() time.Time, revision uint32) *madeUp {
	m := &madeUp{now: now}
	for _, p := range hiscore.Testers(revision) {
		for _, s := range hiscore.SkillsOf(revision).All() {
			level, ok := p.Levels[s.Name]
			if !ok {
				continue
			}
			m.ups = append(m.ups, events.Event{Type: events.TypeLevelUp, Player: events.Player{ID: p.ID, Name: &p.Name},
				LevelUp: &events.LevelUp{Profile: madeUpProfile, Skill: s.Name, Level: level, PreviousLevel: level - 1, TotalLevel: p.Total}})
		}
	}
	return m
}

// event is the one with that number, as it is told when the feed has got to
// last: by the name the player has by then.
func (m *madeUp) event(n, last int64) events.Event {
	var e events.Event
	gone := n / leaverCycle
	leaver := events.Player{ID: leaverID(gone), Name: new(fmt.Sprintf("Leaver %03d", gone%1000))}
	if last >= gone*leaverCycle+leaverRenamed {
		leaver.Name = new(fmt.Sprintf("Renamed %03d", gone%1000))
	}
	switch n % leaverCycle {
	case leaverLevels:
		e = events.Event{Type: events.TypeLevelUp, Player: leaver,
			LevelUp: &events.LevelUp{Profile: madeUpProfile, Skill: "attack", Level: 20, PreviousLevel: 19, TotalLevel: 120}}
	case leaverRenamed:
		e = events.Event{Type: events.TypePlayerRenamed, Player: leaver}
	case leaverGoes:
		e = events.Event{Type: events.TypePlayerDeleted, Player: events.Player{ID: leaverID(gone)}}
	default:
		e = m.ups[m.up(n)]
	}
	e.Seq, e.ID, e.Time = n, strconv.FormatInt(n, 10), madeUpSince.Add(time.Duration(n)*madeUpEvery)
	return e
}

// up is which of ups the event with that number is. The step goes through all
// of them before one comes again, and one player's do not follow each other.
// Each round begins one further on than the last, or it would be the same ones
// that a leaver's events stand in for: with 20 skills there are 2280, which 60
// divides.
func (m *madeUp) up(n int64) int {
	size := int64(len(m.ups))
	return int((n*7919 + n/size) % size)
}

func leaverID(n int64) string { return fmt.Sprintf("00000000-0000-4000-9000-%012d", n) }

// wanted is whether the filter lets an event through, by its number, when the
// feed has got to last. A week of them is looked through for one request, so
// what can be found out once is.
func (m *madeUp) wanted(f events.Filter, last int64) func(n int64) bool {
	ups := make([]bool, len(m.ups))
	for i, e := range m.ups {
		ups[i] = f.Match(e)
	}
	return func(n int64) bool {
		switch n % leaverCycle {
		case leaverLevels:
			// What was told of a player goes with them, as in production.
			return n+leaverGoes-leaverLevels > last && f.Wants(events.TypeLevelUp, leaverID(n/leaverCycle))
		case leaverRenamed:
			return n+leaverGoes-leaverRenamed > last && f.Wants(events.TypePlayerRenamed, leaverID(n/leaverCycle))
		case leaverGoes:
			return f.Wants(events.TypePlayerDeleted, leaverID(n/leaverCycle))
		}
		return ups[m.up(n)]
	}
}

func (m *madeUp) last(context.Context) (int64, error) {
	return int64(m.now().Sub(madeUpSince) / madeUpEvery), nil
}

func (m *madeUp) read(ctx context.Context, after int64, f events.Filter, limit int) (events.Page, error) {
	last, _ := m.last(ctx)
	dropped := last - int64(events.Keep/madeUpEvery)
	switch {
	case after == events.FromStart:
		after = dropped
	case after < dropped:
		return events.Page{}, events.ErrGone
	case after > last:
		return events.Page{}, events.ErrAhead
	}
	p := events.Page{Next: last}
	// Most of what is asked for by a player's id is about nobody here.
	if len(f.Players) > 0 && !slices.ContainsFunc(f.Players, m.has) {
		return p, nil
	}
	wanted := m.wanted(f, last)
	for n := after + 1; n <= last; n++ {
		if !wanted(n) {
			continue
		}
		p.Events = append(p.Events, m.event(n, last))
		if len(p.Events) == limit {
			p.Next, p.More = n, n < last
			break
		}
	}
	return p, nil
}

// has is whether there is a made-up player with that id.
func (m *madeUp) has(id string) bool {
	return len(id) == len(leaverID(0)) && id[:14] == leaverID(0)[:14]
}
