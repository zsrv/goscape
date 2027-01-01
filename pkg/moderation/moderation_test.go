package moderation_test

import (
	"bytes"
	"database/sql"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/gamedb/gamedbtest"
	"github.com/zsrv/goscape/pkg/moderation"
	"github.com/zsrv/goscape/pkg/telemetry"
)

type events struct{ auth []*eventspb.AuthEnvelope }

func (e *events) EmitAuth(env *eventspb.AuthEnvelope)         { e.auth = append(e.auth, env) }
func (*events) EmitWorld(*eventspb.WorldEnvelope)             {}
func (*events) EmitPlayerInput(*eventspb.PlayerInputEnvelope) {}
func (*events) EmitWealth(*eventspb.WealthEnvelope)           {}

// world is a database with a player, whose character is called alice, and a
// staff member, whose character is called mod.
type world struct {
	t                         *testing.T
	db                        *gamedb.DB
	log                       bytes.Buffer
	events                    events
	alice, mod                int64 // game accounts
	aliceAccount, staffMember int64 // portal accounts
}

func openDB(t *testing.T) *gamedb.DB {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	if dsn := os.Getenv("GOSCAPE_TEST_POSTGRES_DSN"); dsn != "" {
		return gamedbtest.OpenTestSchema(t, dsn, t.Name(), log)
	}
	var cfg gamedb.Config
	cfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	cfg.SQLite.DSN = fmt.Sprintf("file:%s?mode=memory&cache=shared", url.PathEscape(t.Name()))
	db, err := gamedb.Open(cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, db: openDB(t)}
	telemetry.Set(&w.events)
	t.Cleanup(telemetry.Reset)
	add := func(name, email string) (game, portal int64) {
		w.exec(`INSERT INTO account (username, password) VALUES (?, 'x')`, name)
		w.scan(&game, `SELECT id FROM account WHERE username = ?`, name)
		now := time.Now().UTC()
		w.exec(`INSERT INTO portal_account (email, password_hash, created_at, updated_at) VALUES (?, 'x', ?, ?)`, email, now, now)
		w.scan(&portal, `SELECT id FROM portal_account WHERE email = ?`, email)
		w.exec(`INSERT INTO portal_character (account_id, username, game_account_id, created_at) VALUES (?, ?, ?, ?)`, portal, name, game, now)
		return game, portal
	}
	w.alice, w.aliceAccount = add("alice", "alice@example.com")
	w.mod, w.staffMember = add("mod", "mod@example.com")
	return w
}

func (w *world) exec(q string, args ...any) {
	w.t.Helper()
	if _, err := w.db.ExecContext(w.t.Context(), w.db.Rebind(q), args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) scan(dest any, q string, args ...any) {
	w.t.Helper()
	if err := w.db.QueryRowContext(w.t.Context(), w.db.Rebind(q), args...).Scan(dest); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) apply(o moderation.Order) (found bool) {
	w.t.Helper()
	found, err := moderation.Apply(w.t.Context(), w.db, slog.New(slog.NewTextHandler(&w.log, nil)), o)
	if err != nil {
		w.t.Fatal(err)
	}
	return found
}

// lastAudit is the newest row of the audit log.
func (w *world) lastAudit() (actor int64, action, target, details string) {
	w.t.Helper()
	var by sql.NullInt64
	if err := w.db.QueryRowContext(w.t.Context(), `SELECT actor_account_id, action, target, details FROM portal_audit_log ORDER BY id DESC LIMIT 1`).
		Scan(&by, &action, &target, &details); err != nil {
		w.t.Fatal(err)
	}
	return by.Int64, action, target, details
}

func TestApply(t *testing.T) {
	w := newWorld(t)
	later := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	past := time.Unix(0, 0).UTC()
	stamp := later.Format(time.RFC3339)
	for _, tt := range []struct {
		name            string
		order           moderation.Order
		column          string
		actor           int64
		action, details string
		kind            eventspb.RestrictionEvent_Kind
		staff           int64
	}{
		{"a ban in the game", moderation.Order{Kind: moderation.Ban, Until: later, Staff: "mod", InGame: true, World: 3, Revision: 254, Profile: "beta"}, "banned_until",
			w.staffMember, "character.ban", "in game, staff=mod until=" + stamp, eventspb.RestrictionEvent_KIND_BAN, w.mod},
		{"by the game itself", moderation.Order{Kind: moderation.Ban, Until: later, Staff: "automated", InGame: true}, "banned_until",
			0, "character.ban", "in game, staff=automated until=" + stamp, eventspb.RestrictionEvent_KIND_BAN, 0},
		{"a mute from the portal", moderation.Order{Kind: moderation.Mute, Until: later, Staff: "Robin", By: w.staffMember, Reason: "spam, again"}, "muted_until",
			w.staffMember, "character.mute", "by the staff portal, staff=Robin until=" + stamp + " reason=spam, again", eventspb.RestrictionEvent_KIND_MUTE, 0},
		// The name of a staff member of the portal is not a character's, even
		// if there is one that is called the same.
		{"a namesake", moderation.Order{Kind: moderation.Mute, Until: later, Staff: "alice"}, "muted_until",
			0, "character.mute", "by the staff portal, staff=alice until=" + stamp, eventspb.RestrictionEvent_KIND_MUTE, 0},
		{"the end of a ban", moderation.Order{Kind: moderation.Ban, Until: past, Staff: "Robin", By: w.staffMember}, "banned_until",
			w.staffMember, "character.unban", "by the staff portal, staff=Robin until=1970-01-01T00:00:00Z", eventspb.RestrictionEvent_KIND_BAN, 0},
		{"the end of a mute", moderation.Order{Kind: moderation.Mute, Until: past, Staff: "mod", InGame: true}, "muted_until",
			w.staffMember, "character.unmute", "in game, staff=mod until=1970-01-01T00:00:00Z", eventspb.RestrictionEvent_KIND_MUTE, w.mod},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w.t = t
			w.events.auth = nil
			tt.order.Character = "alice"
			if !w.apply(tt.order) {
				t.Fatal("the character was not found")
			}
			var until sql.NullTime
			w.scan(&until, `SELECT `+tt.column+` FROM account WHERE id = ?`, w.alice)
			if !until.Valid || !until.Time.Equal(tt.order.Until) {
				t.Errorf("%s = %v, want %v", tt.column, until, tt.order.Until)
			}
			if actor, action, target, details := w.lastAudit(); actor != tt.actor || action != tt.action || target != "character:alice" || details != tt.details {
				t.Errorf("audit row: actor %d, %s, %s, %q; want actor %d, %s, character:alice, %q", actor, action, target, details, tt.actor, tt.action, tt.details)
			} else if want := strings.TrimSuffix(details, " reason="+tt.order.Reason); moderation.WithoutReason(details) != want {
				t.Errorf("WithoutReason = %q, want %q", moderation.WithoutReason(details), want)
			}
			if len(w.events.auth) != 1 {
				t.Fatalf("%d events, want 1", len(w.events.auth))
			}
			env := w.events.auth[0]
			ev := env.GetRestriction()
			if env.AccountId != w.alice || env.PortalAccountId != w.aliceAccount ||
				env.WorldId != tt.order.World || env.Revision != tt.order.Revision || env.Profile != tt.order.Profile ||
				ev.GetKind() != tt.kind || ev.GetStaffAccountId() != tt.staff || ev.GetLifted() != tt.order.Until.Equal(past) || ev.GetUntilUnixMs() != tt.order.Until.UnixMilli() {
				t.Errorf("event = %v", env)
			}
			if strings.Contains(env.String(), "spam") || strings.Contains(w.log.String(), "spam") {
				t.Error("the reason is for the audit log alone")
			}
		})
	}
	w.t = t
	var bannedNobody int
	w.scan(&bannedNobody, `SELECT COUNT(*) FROM account WHERE username = 'mod' AND (banned_until IS NOT NULL OR muted_until IS NOT NULL)`)
	if bannedNobody != 0 {
		t.Error("another character was banned or muted too")
	}
}

func TestApply_Nobody(t *testing.T) {
	w := newWorld(t)
	if w.apply(moderation.Order{Character: "nobody", Until: time.Now().Add(time.Hour), Staff: "mod", InGame: true}) {
		t.Error("a character that there is not was found")
	}
	var rows int
	w.scan(&rows, `SELECT COUNT(*) FROM portal_audit_log`)
	if rows != 0 || len(w.events.auth) != 0 {
		t.Errorf("%d audit rows and %d events about nobody", rows, len(w.events.auth))
	}
	if !strings.Contains(w.log.String(), "unknown account") {
		t.Errorf("log = %s", w.log.String())
	}
}

func TestOrder_Action(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		kind  moderation.Kind
		until time.Time
		want  string
	}{
		{moderation.Ban, now.Add(time.Second), "character.ban"},
		{moderation.Ban, now, "character.unban"},
		{moderation.Ban, now.Add(-time.Hour), "character.unban"},
		{moderation.Mute, now.Add(time.Second), "character.mute"},
		{moderation.Mute, now, "character.unmute"},
		{moderation.Mute, time.Time{}, "character.unmute"},
	} {
		if got := (moderation.Order{Kind: tt.kind, Until: tt.until}).Action(now); got != tt.want {
			t.Errorf("kind %d until %v: %q, want %q", tt.kind, tt.until, got, tt.want)
		}
	}
}
