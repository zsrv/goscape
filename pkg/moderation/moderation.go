// Package moderation bans and mutes characters and leaves the record of it: a
// row in the audit log that the portal's admin pages show, and an event.
//
// It is in one place because two programs do it. The login service is told by
// a world what staff did in the game, and what the game did by itself. The
// account service does it for staff who are not in the game (StaffService).
// A ban is the same thing either way.
//
// What a character that is in the game notices is not decided here: the ban or
// mute is on the account row, which is read when somebody logs in. Whoever
// gives one while the character is playing has to tell the world as well.
package moderation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/telemetry"
)

// Kind is what is done to a character.
type Kind int

const (
	Ban Kind = iota
	Mute
)

// Order is a ban or a mute, or the end of one.
type Order struct {
	Kind Kind
	// Character is the name that the character has now (charname.Find).
	Character string
	// Until is when it ends. A time that is not in the future ends one that
	// there is, which is how staff take one back in the game too.
	Until time.Time

	// Staff is the name of whoever gave it.
	Staff string
	// InGame says that it was given in the game. Staff is a character then,
	// whose owner did it. Otherwise By is the portal account of whoever did, 0
	// when it is not known, and Staff is never taken for a character: somebody
	// else could have one of that name.
	InGame bool
	By     int64
	// World, Revision and Profile are of the world that it was given in, for
	// the event. Nothing when it was not given in the game.
	World    int32
	Revision uint32
	Profile  string
	// Reason is what staff wrote about it, on one line. It is for the audit
	// log only and never for the event.
	Reason string
}

// Lifts reports whether the order ends a ban or a mute.
func (o Order) Lifts(now time.Time) bool { return !o.Until.After(now) }

// Action names the order in the audit log.
func (o Order) Action(now time.Time) string {
	switch lifts := o.Lifts(now); {
	case o.Kind == Ban && lifts:
		return "character.unban"
	case o.Kind == Ban:
		return "character.ban"
	case lifts:
		return "character.unmute"
	default:
		return "character.mute"
	}
}

// details is what the audit log says about the order.
func (o Order) details() string {
	where := "by the staff portal"
	if o.InGame {
		where = "in game"
	}
	return WithReason(fmt.Sprintf("%s, staff=%s until=%s", where, o.Staff, o.Until.UTC().Format(time.RFC3339)), o.Reason)
}

// reasonMark is where the reason begins in the details of an audit row about a
// character. It is the last thing in them.
const reasonMark = " reason="

// WithReason adds what staff wrote to the details of an audit row.
func WithReason(details, reason string) string {
	if reason == "" {
		return details
	}
	return details + reasonMark + reason
}

// WithoutReason takes it out again. What staff wrote can be about the person,
// so it goes when the person's account is deleted.
func WithoutReason(details string) string {
	details, _, _ = strings.Cut(details, reasonMark)
	return details
}

// Apply carries the order out and records it. It reports false when no
// character has the name; nothing is done or recorded then.
//
// The error is about the ban or mute alone. A record that could not be made is
// logged and nothing else: what staff did must not be lost, or be reported as
// not done, because of its paper trail.
func Apply(ctx context.Context, db *gamedb.DB, log *slog.Logger, o Order) (found bool, err error) {
	column := "banned_until"
	if o.Kind == Mute {
		column = "muted_until"
	}
	res, err := db.ExecContext(ctx, db.Rebind(`UPDATE account SET `+column+` = ? WHERE username = ?`), o.Until.UTC(), o.Character)
	if err != nil {
		return false, fmt.Errorf("moderation: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("moderation: %w", err)
	}
	now := time.Now()
	log = log.With(slog.String("action", o.Action(now)), slog.String("staff", o.Staff), slog.String("username", o.Character))
	if n == 0 {
		log.Warn("moderation action named an unknown account")
		return false, nil
	}
	w, err := look(ctx, db, o)
	if err != nil {
		log.Error("moderation action not recorded", slog.Any("err", err))
		return true, nil
	}
	// The event first and on its own: it must not depend on the audit row,
	// whose table belongs to the portal.
	emit(o, w, now)
	if _, err := db.ExecContext(ctx, db.Rebind(
		`INSERT INTO portal_audit_log (actor_account_id, action, target, details, created_at)
		 VALUES (?, ?, ?, ?, ?)`),
		sql.NullInt64{Int64: w.actor, Valid: w.actor != 0}, o.Action(now), Target(o.Character), o.details(), now.UTC()); err != nil {
		log.Error("moderation audit row not written", slog.Time("until", o.Until.UTC()), slog.Any("err", err))
		return true, nil
	}
	log.Info("moderation action", slog.Time("until", o.Until.UTC()))
	return true, nil
}

// Target is what the audit log calls a character.
func Target(username string) string { return "character:" + username }

// who are the accounts behind the names of an order; 0 where there is none.
type who struct {
	character int64 // the game account
	owner     int64 // the portal account that owns it
	staff     int64 // the game account of the staff member's character
	actor     int64 // the portal account of the staff member
}

func look(ctx context.Context, db *gamedb.DB, o Order) (who, error) {
	w := who{actor: o.By}
	const owner = `COALESCE((SELECT account_id FROM portal_character WHERE username = ?), 0)`
	if err := db.QueryRowContext(ctx, db.Rebind(`SELECT id, `+owner+` FROM account WHERE username = ?`),
		o.Character, o.Character).Scan(&w.character, &w.owner); err != nil {
		return who{}, fmt.Errorf("moderation: %w", err)
	}
	if !o.InGame {
		return w, nil
	}
	// The game bans by itself too, and the name is then nobody's.
	err := db.QueryRowContext(ctx, db.Rebind(`SELECT id, `+owner+` FROM account WHERE username = ?`),
		o.Staff, o.Staff).Scan(&w.staff, &w.actor)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return who{}, fmt.Errorf("moderation: %w", err)
	}
	return w, nil
}

// emit publishes the order. A ban or mute is on the character everywhere; what
// the envelope says of a world is where it was given.
func emit(o Order, w who, now time.Time) {
	kind := eventspb.RestrictionEvent_KIND_MUTE
	if o.Kind == Ban {
		kind = eventspb.RestrictionEvent_KIND_BAN
	}
	telemetry.Get().EmitAuth(&eventspb.AuthEnvelope{
		SchemaVersion:   1,
		EventId:         uuid.New().String(),
		Ts:              timestamppb.New(now),
		AccountId:       w.character,
		PortalAccountId: w.owner,
		WorldId:         o.World,
		Revision:        o.Revision,
		Profile:         o.Profile,
		Payload: &eventspb.AuthEnvelope_Restriction{
			Restriction: &eventspb.RestrictionEvent{
				Kind:           kind,
				Lifted:         o.Lifts(now),
				UntilUnixMs:    o.Until.UnixMilli(),
				StaffAccountId: w.staff,
			},
		},
	})
}
