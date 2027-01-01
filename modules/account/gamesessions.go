package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/zsrv/goscape/pkg/friendspb"
	"github.com/zsrv/goscape/pkg/grpcauth"
	util "github.com/zsrv/goscape/pkg/util/jstring"
)

// gameRelay is the calls of the friends service this module makes: the relays
// that tell a world to do something. friendspb's client is one.
type gameRelay interface {
	RelayKick(ctx context.Context, in *friendspb.RelayKickRequest, opts ...grpc.CallOption) (*friendspb.RelayResponse, error)
	RelayMute(ctx context.Context, in *friendspb.RelayMuteRequest, opts ...grpc.CallOption) (*friendspb.RelayResponse, error)
	RelayBroadcast(ctx context.Context, in *friendspb.RelayBroadcastRequest, opts ...grpc.CallOption) (*friendspb.RelayResponse, error)
	RelayShutdown(ctx context.Context, in *friendspb.RelayShutdownRequest, opts ...grpc.CallOption) (*friendspb.RelayResponse, error)
	ListWorlds(ctx context.Context, in *friendspb.ListWorldsRequest, opts ...grpc.CallOption) (*friendspb.ListWorldsResponse, error)
}

// gameLogin is one character of a portal account that is in the game.
type gameLogin struct {
	Username string
	Profile  string
	World    int32
}

// gameSessions ends an account's game sessions: it logs every character of
// the account that is in the game out of the world it is on.
//
// The portal's own sessions are rows it can delete. A character in the game
// is a connection some world holds, and the account service has no line to
// the worlds; the friends service has, and already relays a staff member's
// kick to the world a player is on. This asks it for the same thing.
//
// It is used where the account's password stops being the way in: when an
// admin disables the account, and when the password is replaced (changed by
// the owner, or reset by emailed link). endOnly is used for the staff
// characters of an account whose two-factor login goes off (endStaff in
// handlers_2fa.go). Until then a character that was
// already in the game stayed there — for as long as it liked, with the
// account disabled or the password it logged in with no longer valid.
//
// With no friends service configured (account.friends_server_addresses is
// empty, the default) it does nothing, and a nil *gameSessions is valid.
type gameSessions struct {
	store  *Store
	log    *slog.Logger
	relays []gameRelay
	conns  []*grpc.ClientConn

	// again is how long after the first sweep the second one runs. A login
	// that had passed the password check when the account was disabled
	// arrives in the world a moment later; the second sweep is for it.
	again   time.Duration
	wg      sync.WaitGroup
	closing chan struct{}
	once    sync.Once
}

// gameLogoutSecondSweep is long enough for a login in flight to land (the
// login service gives the account service five seconds to answer).
const gameLogoutSecondSweep = 8 * time.Second

func newGameSessions(cfg Config, store *Store, log *slog.Logger) (*gameSessions, error) {
	g := &gameSessions{store: store, log: log, again: gameLogoutSecondSweep, closing: make(chan struct{})}
	for _, addr := range cfg.FriendsServerAddresses {
		// grpc.NewClient does not connect: a friends service that is down
		// now is dialled when there is a kick to send.
		opts := append([]grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials())},
			grpcauth.DialOptions(cfg.InternalToken)...)
		conn, err := grpc.NewClient(addr, opts...)
		if err != nil {
			g.close()
			return nil, fmt.Errorf("account: friends service %q: %w", addr, err)
		}
		g.conns = append(g.conns, conn)
		g.relays = append(g.relays, friendspb.NewFriendsServiceClient(conn))
	}
	return g, nil
}

// validateFriendsAddresses checks account.friends_server_addresses.
func validateFriendsAddresses(addrs []string) error {
	for _, addr := range addrs {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return fmt.Errorf("account: friends_server_addresses: %q is not host:port: %w", addr, err)
		}
	}
	return nil
}

// setStatus activates or disables an account. A disabled one loses its
// sessions, and its characters leave the game: it cannot log in, and one that
// was in already must not stay.
func setStatus(ctx context.Context, store *Store, games *gameSessions, log *slog.Logger, accountID int64, status string) error {
	if err := store.SetAccountStatus(ctx, accountID, status); err != nil {
		return err
	}
	if status != StatusDisabled {
		return nil
	}
	// The status is what counts and is written. The portal drops the session
	// of an account that is not active on its next request anyway, so that a
	// failure here must not make the change look as if it had not been made.
	if err := store.DeleteAccountSessions(ctx, accountID); err != nil {
		log.Warn("session sweep after disable failed", slog.Int64("account_id", accountID), slog.Any("err", err))
	}
	games.end(accountID, "account disabled")
	return nil
}

// end logs the account's characters out of the game, off the request path.
// reason is for the audit row ("account disabled", "password changed").
func (g *gameSessions) end(accountID int64, reason string) { g.endOnly(accountID, reason, nil) }

// endOnly is end for the characters named; nil is all of them.
func (g *gameSessions) endOnly(accountID int64, reason string, characters []string) {
	if g == nil || len(g.relays) == 0 {
		return
	}
	g.wg.Go(func() {
		first := g.sweep(accountID, reason, characters, nil)
		select {
		case <-time.After(g.again):
		case <-g.closing:
			return
		}
		g.sweep(accountID, reason, characters, first)
	})
}

// sweep kicks every character of the account that is in the game (of those in
// only, unless that is nil) and returns their names. Those not in already are
// written to the audit log.
func (g *gameSessions) sweep(accountID int64, reason string, only, already []string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	logins, err := g.store.LiveGameLogins(ctx, accountID)
	if err != nil {
		g.log.Warn("game logout: logins not read", slog.Int64("account", accountID), slog.Any("err", err))
		return already
	}
	var kicks sync.WaitGroup
	var names, fresh []string
	for _, l := range logins {
		if only != nil && !slices.Contains(only, l.Username) {
			continue
		}
		kicks.Go(func() {
			if err := g.kick(ctx, l); err != nil {
				g.log.Warn("game logout: a character is still in its world",
					slog.Int64("account", accountID), slog.String("character", l.Username),
					slog.String("profile", l.Profile), slog.Int("world", int(l.World)), slog.Any("err", err))
			}
		})
		names = append(names, l.Username)
		if !slices.Contains(already, l.Username) {
			fresh = append(fresh, l.Username)
		}
	}
	kicks.Wait()
	if len(fresh) > 0 {
		details := reason + "; characters=" + strings.Join(fresh, ",")
		if err := g.store.AppendAudit(ctx, 0, "account.game_logout", accountTarget(accountID), details); err != nil {
			g.log.Warn("audit failed", slog.Any("err", err))
		}
		g.log.Info("characters logged out of the game", slog.Int64("account", accountID),
			slog.String("reason", reason), slog.Any("characters", fresh))
	}
	return names
}

// kick has a login ended, by way of whichever friends service its world is
// connected to. The others know no such world, or, when they serve another
// profile with a world of that number, do not pass the kick on to it.
func (g *gameSessions) kick(ctx context.Context, l gameLogin) error {
	var errs []error
	for _, relay := range g.relays {
		err := relayKick(ctx, relay, l)
		if err == nil {
			return nil
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// kickRequest is the friends service's relay request for one login.
func kickRequest(l gameLogin) *friendspb.RelayKickRequest {
	return &friendspb.RelayKickRequest{TargetWorldId: l.World, Profile: l.Profile, Username37: util.ToBase37(l.Username)}
}

// close waits for sweeps under way (the ones waiting for their second pass
// give it up) and closes the connections. Call it before the database is
// closed.
func (g *gameSessions) close() {
	if g == nil {
		return
	}
	g.once.Do(func() { close(g.closing) })
	g.wg.Wait()
	for _, c := range g.conns {
		_ = c.Close()
	}
}
