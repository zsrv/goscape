package playerdata

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/experience"
	"github.com/zsrv/goscape/pkg/skill"
)

// The histories of the test environment, for the players that anybody can
// agree for there (apiaccess.MadeUpPlayers). They are worked out from the
// clock, so they are the same in every deployment and go on as time does:
//
//   - The first plays all the time: every hour one skill, in turn.
//   - The second plays from 18:00 to 22:00 UTC: every day one skill, in turn.
//   - The third never plays.
//
// openapi.yaml tells of them, so they have to stay as they are.

// madeUp has them for the one profile.
type madeUp struct {
	profile string
	skills  []string
}

// madeUpSince is when they begin.
var madeUpSince = experience.Hour(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

const (
	playsFrom, playsTo = 18, 22 // of a day, the second player

	// What the first and the second had in every skill at the beginning, and
	// what they gain in an hour, in tenths.
	firstHad, firstGains   = 130_344_310, 20_005
	secondHad, secondGains = 1_013_330, 8_002
)

// hour is what a player gained in an hour of theirs, ok false for
// nothing.
func (m madeUp) hour(p apiaccess.Player, hour int64) (i experience.Interval, ok bool) {
	n, since := int64(len(m.skills)), hour-madeUpSince
	if since < 0 {
		return i, false
	}
	var turn, before, had, gains int64 // before is how often it was this skill's turn already
	switch p.ID {
	case apiaccess.MadeUpPlayers[0].ID:
		turn, before, had, gains = since%n, since/n, firstHad, firstGains
	case apiaccess.MadeUpPlayers[1].ID:
		day, of := since/24, since%24
		if of < playsFrom || of >= playsTo {
			return i, false
		}
		turn, before, had, gains = day%n, day/n*(playsTo-playsFrom)+of-playsFrom, secondHad, secondGains
	default:
		return i, false
	}
	total := min(had+gains*(before+1), skill.MaxXP)
	return experience.Interval{Place: experience.Place{Hour: hour, Skill: m.skills[turn]}, Gained: gains, Total: total, Level: skill.Level(int(total))}, true
}

func (m madeUp) read(_ context.Context, p apiaccess.Player, q experience.Query) (list []experience.Interval, more bool, err error) {
	if q.Profile != m.profile {
		return nil, false, nil
	}
	at := map[experience.Place]int{}
	for hour := max(q.From, madeUpSince); hour < q.To; hour++ {
		i, ok := m.hour(p, hour)
		if !ok || (q.Skill != "" && i.Skill != q.Skill) {
			continue
		}
		if q.Daily {
			i.Hour = hour / 24 * 24
			if n, ok := at[i.Place]; ok {
				list[n].Gained += i.Gained
				list[n].Total, list[n].Level = i.Total, i.Level
				continue
			}
			at[i.Place] = len(list)
		}
		list = append(list, i)
	}
	byPlace := func(a, b experience.Interval) int {
		return cmp.Or(cmp.Compare(a.Hour, b.Hour), cmp.Compare(a.Skill, b.Skill))
	}
	slices.SortFunc(list, byPlace)
	if q.After != nil {
		n, found := slices.BinarySearchFunc(list, experience.Interval{Place: *q.After}, byPlace)
		if found {
			n++
		}
		list = list[n:]
	}
	if len(list) > q.Limit {
		return list[:q.Limit], true, nil
	}
	return list, false, nil
}
