package account

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/zsrv/goscape/pkg/friendspb"
	"github.com/zsrv/goscape/pkg/moderation"
	util "github.com/zsrv/goscape/pkg/util/jstring"
)

// What staff have worlds do (staff_service.go), by way of the friends services.
//
// gameSessions.end asks every friends service, whoever the world is connected
// to. Here somebody waits for an answer, so the worlds are looked up first.

// worldsTimeout is how long the friends services have to answer.
const worldsTimeout = 5 * time.Second

// errNotHeard is what came of an event that no world took.
var errNotHeard = errors.New("the world is not connected, or does not take events")

// heard is what came of a relay: nil when the event went out to the world.
func heard(resp *friendspb.RelayResponse, err error) error {
	if err == nil && !resp.GetSent() {
		return errNotHeard
	}
	return err
}

// worldKey is a world of a profile.
type worldKey struct {
	Profile string
	World   int32
}

func (k worldKey) compare(o worldKey) int {
	return cmp.Or(cmp.Compare(k.Profile, o.Profile), cmp.Compare(k.World, o.World))
}

// connectedWorld is a world that can be told things, and by whom.
type connectedWorld struct {
	worldKey
	relay gameRelay
}

func (w connectedWorld) broadcast(ctx context.Context, message string) error {
	ctx, cancel := context.WithTimeout(ctx, worldsTimeout)
	defer cancel()
	return heard(w.relay.RelayBroadcast(ctx, &friendspb.RelayBroadcastRequest{TargetWorldId: w.World, Profile: w.Profile, Message: message}))
}

// tick is how long a world's tick is, which is what its countdown is in.
const tick = 600 * time.Millisecond

func (w connectedWorld) shutdown(ctx context.Context, in time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, worldsTimeout)
	defer cancel()
	return heard(w.relay.RelayShutdown(ctx, &friendspb.RelayShutdownRequest{TargetWorldId: w.World, Profile: w.Profile, DurationTicks: int32((in + tick - 1) / tick)}))
}

// reachesWorlds reports whether there is a friends service to ask.
func (g *gameSessions) reachesWorlds() bool { return g != nil && len(g.relays) > 0 }

// worlds lists the worlds that are connected. It fails when a friends service
// does not answer, and still returns those that the others know.
func (g *gameSessions) worlds(ctx context.Context) ([]connectedWorld, error) {
	ctx, cancel := context.WithTimeout(ctx, worldsTimeout)
	defer cancel()
	var out []connectedWorld
	var failed []error
	for _, relay := range g.relays {
		resp, err := relay.ListWorlds(ctx, &friendspb.ListWorldsRequest{})
		if err != nil {
			failed = append(failed, err)
			continue
		}
		for _, w := range resp.Worlds {
			k := worldKey{w.Profile, w.WorldId}
			// One friends service can be listed under two addresses.
			if !slices.ContainsFunc(out, func(o connectedWorld) bool { return o.worldKey == k }) {
				out = append(out, connectedWorld{k, relay})
			}
		}
	}
	slices.SortFunc(out, func(a, b connectedWorld) int { return a.compare(b.worldKey) })
	return out, errors.Join(failed...)
}

// tell does something about a character on each of the worlds it is on, and
// returns those that were told.
func (g *gameSessions) tell(ctx context.Context, logins []gameLogin, do func(context.Context, gameRelay, gameLogin) error) ([]gameLogin, error) {
	if !g.reachesWorlds() || len(logins) == 0 {
		return nil, nil
	}
	worlds, err := g.worlds(ctx)
	failed := []error{err}
	ctx, cancel := context.WithTimeout(ctx, worldsTimeout)
	defer cancel()
	var told []gameLogin
	for _, l := range logins {
		i := slices.IndexFunc(worlds, func(w connectedWorld) bool { return w.worldKey == worldKey{l.Profile, l.World} })
		if i < 0 {
			continue
		}
		if err := do(ctx, worlds[i].relay, l); err != nil {
			failed = append(failed, fmt.Errorf("world %d of %s: %w", l.World, l.Profile, err))
			continue
		}
		told = append(told, l)
	}
	return told, errors.Join(failed...)
}

func relayKick(ctx context.Context, relay gameRelay, l gameLogin) error {
	return heard(relay.RelayKick(ctx, kickRequest(l)))
}

// restriction has the worlds do what a character's row says about a ban or a
// mute: whoever is banned leaves, and whoever is in the game is muted until
// then, or no longer. It goes by the row each time and not by what was asked
// for, because the second pass comes some seconds later: staff may have taken
// the ban or mute back by then.
func (g *gameSessions) restriction(ctx context.Context, gameID int64, kind moderation.Kind) ([]gameLogin, error) {
	if !g.reachesWorlds() {
		return nil, nil
	}
	c, err := g.store.StaffCharacter(ctx, gameID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if kind == moderation.Ban {
		if !c.Banned.Valid || !c.Banned.Time.After(now) {
			return nil, nil
		}
		return g.tell(ctx, c.Online, relayKick)
	}
	var until int64 // 0: not muted
	if c.Muted.Valid && c.Muted.Time.After(now) {
		until = c.Muted.Time.UnixMilli()
	}
	return g.tell(ctx, c.Online, func(ctx context.Context, relay gameRelay, l gameLogin) error {
		return heard(relay.RelayMute(ctx, &friendspb.RelayMuteRequest{TargetWorldId: l.World, Profile: l.Profile, Username37: util.ToBase37(l.Username), MutedUntilMs: until}))
	})
}

// restrict is restriction now, and again when a login that was under way has
// arrived in its world.
func (g *gameSessions) restrict(ctx context.Context, character staffCharacter, kind moderation.Kind) []gameLogin {
	told, err := g.restriction(ctx, character.GameID, kind)
	if err != nil {
		g.log.Warn("restriction not passed on to every world", slog.String("character", character.Name), slog.Any("err", err))
	}
	if !g.reachesWorlds() {
		return told
	}
	g.wg.Go(func() {
		select {
		case <-time.After(g.again):
		case <-g.closing:
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*worldsTimeout)
		defer cancel()
		if _, err := g.restriction(ctx, character.GameID, kind); err != nil {
			g.log.Warn("restriction not passed on to every world", slog.String("character", character.Name), slog.Any("err", err))
		}
	})
	return told
}
