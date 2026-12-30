package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// Rows that have run out: mailed links, website sessions nobody came back
// to, requests nobody answered. Everything that reads them already treats
// them as gone, and some readers delete the one they run into, but a row
// nobody asks for again stayed for good — with an address, a browser or a
// character's name in it.
//
// For those, nothing here decides that something has run out: the conditions
// are the ones the readers use, so a row goes only once it can no longer
// matter. The audit log and the known networks have no end of their own; the
// operator gives them one (RetentionConfig). A network that is forgotten this
// way is one the account has not logged in from, which is what a visitor from
// it is by then: guesses from there count with everyone else's.

const housekeepingEvery = time.Hour

// DeleteExpired deletes what has run out by now and returns how many rows
// went from each table. A statement that fails does not keep the others from
// running.
func (s *Store) DeleteExpired(ctx context.Context, cfg Config, now time.Time) (map[string]int64, error) {
	now = now.UTC()
	type sweep struct {
		table, where string
		args         []any
	}
	sweeps := []sweep{
		{"portal_session", `expires_at <= ? OR created_at <= ?`, []any{now, now.Add(-cfg.Session.AbsoluteTTL)}},
		{"portal_token", `expires_at <= ?`, []any{now}}, // used ones too: a link is no good twice until then
		{"portal_mail_code", `expires_at <= ?`, []any{now}},
		// A used code is looked for as long as what it gave out can live.
		{"portal_oidc_code", `expires_at <= ?`, []any{now.Add(-oidcTokenTTL)}},
		{"portal_oidc_token", `expires_at <= ?`, []any{now}},
		{"developer_token", `expires_at <= ?`, []any{now}},
		// What such a code gave out may live for as long as the consent does;
		// a day is as long as one is still known when it turns up again.
		{"player_consent_code", `expires_at <= ?`, []any{now.Add(-24 * time.Hour)}},
		{"player_consent", `last_used_at <= ?`, []any{now.Add(-apiaccess.ConsentLapses)}},
		// The names a character had are kept with it. Once it is deleted
		// they are kept for as long as nobody else can have them.
		{"former_name", `held_until <= ? AND account_id IN (SELECT id FROM account WHERE deleted_at IS NOT NULL)`, []any{now}},
		{"portal_email_change", `expires_at <= ?`, []any{now}},
		{"portal_login_approval", `expires_at <= ?`, []any{now}},
		{"portal_login_throttle", `last_failure_at <= ? AND (locked_until IS NULL OR locked_until <= ?)`,
			[]any{now.Add(-cfg.LoginThrottle.ResetAfter), now}},
	}
	if ttl := cfg.GameLogin.TrustTTL; ttl > 0 { // 0: an approved place never lapses
		sweeps = append(sweeps, sweep{"portal_trusted_network", `last_used_at <= ?`, []any{now.Add(-ttl)}})
	}
	if keep := cfg.Retention.AuditLog; keep > 0 {
		sweeps = append(sweeps, sweep{"portal_audit_log", `created_at <= ?`, []any{now.Add(-keep)}})
	}
	if keep := cfg.Retention.KnownNetworks; keep > 0 {
		sweeps = append(sweeps, sweep{"portal_known_network", `last_seen_at <= ?`, []any{now.Add(-keep)}})
	}
	gone := map[string]int64{}
	var errs []error
	for _, sw := range sweeps {
		res, err := s.db.ExecContext(ctx, s.db.Rebind(`DELETE FROM `+sw.table+` WHERE `+sw.where), sw.args...)
		if err != nil {
			errs = append(errs, fmt.Errorf("account: delete expired from %s: %w", sw.table, err))
			continue
		}
		if n, _ := res.RowsAffected(); n > 0 {
			gone[sw.table] = n
		}
	}
	return gone, errors.Join(errs...)
}

// housekeeping deletes what has run out, and then does the rest it is given,
// now and then every so often, until ctx ends. Several account services on
// one database may all do it.
func housekeeping(ctx context.Context, store *Store, cfg Config, log *slog.Logger, every time.Duration, rest ...func(context.Context)) {
	tick := time.Tick(every)
	for {
		gone, err := store.DeleteExpired(ctx, cfg, time.Now())
		if err != nil && ctx.Err() == nil {
			log.Warn("expired rows not deleted", slog.Any("err", err))
		}
		if len(gone) > 0 {
			log.Debug("expired rows deleted", slog.Any("rows", gone))
		}
		for _, do := range rest {
			do(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}
