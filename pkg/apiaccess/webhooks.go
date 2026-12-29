package apiaccess

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// Webhooks: the event feed sent to an app rather than asked for. The team sets
// one up in the developer portal, modules/feed sends, and what goes to whom is
// decided here, by the same rules as for an app that asks: nothing is sent for
// an app that is stopped, in production nothing without access that opens the
// version of the feed that the webhook is of, and nothing once that is over.

// WebhookState is what is done with a webhook.
type WebhookState string

const (
	WebhookOff WebhookState = "off"
	// WebhookChecking is one that is to be turned on: its address has to pass
	// the check first (pkg/webhook).
	WebhookChecking WebhookState = "checking"
	WebhookOn       WebhookState = "on"
)

// WebhookOffWhy is why a webhook is off.
type WebhookOffWhy string

const (
	OffNew     WebhookOffWhy = "new"     // it has never been turned on
	OffTeam    WebhookOffWhy = "team"    // the team turned it off
	OffCheck   WebhookOffWhy = "check"   // the address did not pass the check
	OffFailing WebhookOffWhy = "failing" // deliveries failed for too long
	OffGone    WebhookOffWhy = "gone"    // the other side said to stop, with status 410
	OffDay     WebhookOffWhy = "day"     // it is for the test environment, and its day is over
)

const (
	// OldSecretFor is how long the secret before the present one still signs.
	OldSecretFor = 24 * time.Hour
	// TestWebhookFor is how long a webhook of the test environment stays on.
	// There is an event every few seconds there, for ever.
	TestWebhookFor = 24 * time.Hour
	// WebhookGivesUp is how long deliveries may fail before the webhook is
	// turned off. The feed keeps events for longer, so there is time to turn
	// it on again without missing any.
	WebhookGivesUp = 72 * time.Hour
	// CheckAgainAfter is the time between two checks of an address, which may
	// be somebody's who has not asked for them.
	CheckAgainAfter = 10 * time.Second
	// deliverEvery is the least time between two deliveries to one address.
	deliverEvery = time.Second
)

// Webhook is one that something may be sent to.
type Webhook struct {
	ID          string // developer_webhook.public_id
	Team        string // developer_team.public_id
	Environment Environment
	URL         string
	Types       []string // of the events that are wanted; none is all of them
	Secrets     []string // that sign, the newest first
	State       WebhookState
	OnSince     time.Time
	// SentTo is the last event it is done with.
	SentTo int64
	// BatchTo is the last event of the delivery that failed, 0 when none has.
	BatchTo      int64
	Tries        int // of that delivery
	FailingSince time.Time
	// Pause is how long to wait after a delivery before the next.
	Pause time.Duration
}

// Webhooks lists those that are on, or are to be checked, and that it is time
// for: the longest due one first.
func Webhooks(ctx context.Context, db *gamedb.DB, now time.Time) ([]Webhook, error) {
	now = now.UTC()
	rows, err := db.QueryContext(ctx, db.Rebind(`SELECT w.public_id, t.public_id, c.environment, w.url, w.types, w.secret, w.old_secret, w.old_until,
			w.state, w.on_since, w.sent_to, w.batch_to, w.tries, w.failing_since, g.per_minute
		FROM developer_webhook w JOIN developer_client c ON c.client_id = w.client_id JOIN developer_app a ON a.id = c.app_id
		JOIN developer_team t ON t.id = a.team_id LEFT JOIN developer_grant g ON g.app_id = a.id AND g.permission = ?
		WHERE w.state <> 'off' AND w.due_at <= ? AND NOT `+off+` AND (c.environment = 'test' OR g.per_minute IS NOT NULL)
			AND NOT EXISTS (SELECT 1 FROM api_ending e WHERE e.api = ? AND e.version = w.version
				AND (e.ends_at <= ? OR c.environment = 'production' AND `+late+`))
		ORDER BY w.due_at, w.id`), FeedRead, now, FeedV1.API, now)
	if err != nil {
		return nil, fmt.Errorf("apiaccess: webhooks: %w", err)
	}
	defer rows.Close()
	var out []Webhook
	for rows.Next() {
		var (
			w                          Webhook
			types, secret, old         string
			oldUntil, onSince, failing sql.NullTime
			sentTo, batchTo, perMinute sql.NullInt64
		)
		if err := rows.Scan(&w.ID, &w.Team, &w.Environment, &w.URL, &types, &secret, &old, &oldUntil,
			&w.State, &onSince, &sentTo, &batchTo, &w.Tries, &failing, &perMinute); err != nil {
			return nil, fmt.Errorf("apiaccess: webhooks: %w", err)
		}
		w.Types, w.Secrets = strings.Fields(types), []string{secret}
		if old != "" && now.Before(oldUntil.Time) {
			w.Secrets = append(w.Secrets, old)
		}
		w.OnSince, w.FailingSince, w.SentTo, w.BatchTo = onSince.Time, failing.Time, sentTo.Int64, batchTo.Int64
		w.Pause = deliverEvery
		if w.Environment == Production {
			w.Pause = max(w.Pause, time.Minute/time.Duration(perMinute.Int64))
		}
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("apiaccess: webhooks: %w", err)
	}
	return out, nil
}

// What follows is written down after something was sent, which takes a while.
// Meanwhile the team may have turned the webhook off or deleted it, and
// another process may have taken over: nothing here turns one on that is no
// longer being checked, or moves one from another place than w was at.

// WebhookChecked notes how the check of an address went: problem is what was
// wrong, "" when it passed. One that has never been on begins after the event
// with the number last, and any other goes on where it was.
func WebhookChecked(ctx context.Context, db *gamedb.DB, w Webhook, now time.Time, last int64, problem string) error {
	now = now.UTC()
	if problem != "" {
		return updateWebhook(ctx, db, `UPDATE developer_webhook SET state = 'off', off_why = ?, problem = ?, due_at = ? WHERE public_id = ? AND state = 'checking'`,
			string(OffCheck), problem, now.Add(CheckAgainAfter), w.ID)
	}
	return updateWebhook(ctx, db, `UPDATE developer_webhook SET state = 'on', off_why = '', on_since = ?, sent_to = COALESCE(sent_to, ?),
			problem = '', tries = 0, failing_since = NULL, due_at = ? WHERE public_id = ? AND state = 'checking'`, now, last, now, w.ID)
}

// WebhookDelivered notes that everything up to the event with the number to
// has arrived.
func WebhookDelivered(ctx context.Context, db *gamedb.DB, w Webhook, now time.Time, to int64) error {
	now = now.UTC()
	return updateWebhook(ctx, db, `UPDATE developer_webhook SET sent_to = ?, batch_to = NULL, tries = 0, problem = '', failing_since = NULL,
			due_at = ?, delivered = delivered + 1, delivered_at = ? WHERE public_id = ? AND sent_to = ?`, to, now.Add(w.Pause), now, w.ID, w.SentTo)
}

// WebhookPassed notes that there was nothing for it up to that event.
func WebhookPassed(ctx context.Context, db *gamedb.DB, w Webhook, to int64) error {
	return updateWebhook(ctx, db, `UPDATE developer_webhook SET sent_to = ?, batch_to = NULL WHERE public_id = ? AND sent_to = ?`, to, w.ID, w.SentTo)
}

// WebhookFailed notes that the delivery of the events after from, up to the
// one with the number to, did not succeed, and when it is tried again.
func WebhookFailed(ctx context.Context, db *gamedb.DB, w Webhook, now time.Time, from, to int64, problem string, again time.Time) error {
	return updateWebhook(ctx, db, `UPDATE developer_webhook SET sent_to = ?, batch_to = ?, tries = tries + 1, problem = ?, failing_since = COALESCE(failing_since, ?), due_at = ?
		WHERE public_id = ? AND sent_to = ?`, from, to, problem, now.UTC(), again.UTC(), w.ID, w.SentTo)
}

// WebhookCutOff notes that the delivery of those events was begun, and that
// nobody knows whether it arrived because this end stopped. The next one is
// the same delivery.
func WebhookCutOff(ctx context.Context, db *gamedb.DB, w Webhook, from, to int64) error {
	return updateWebhook(ctx, db, `UPDATE developer_webhook SET sent_to = ?, batch_to = ? WHERE public_id = ? AND sent_to = ?`, from, to, w.ID, w.SentTo)
}

// WebhookOver turns one off that is on.
func WebhookOver(ctx context.Context, db *gamedb.DB, w Webhook, why WebhookOffWhy) error {
	return updateWebhook(ctx, db, `UPDATE developer_webhook SET state = 'off', off_why = ? WHERE public_id = ? AND state = 'on'`, string(why), w.ID)
}

func updateWebhook(ctx context.Context, db *gamedb.DB, query string, args ...any) error {
	if _, err := db.ExecContext(ctx, db.Rebind(query), args...); err != nil {
		return fmt.Errorf("apiaccess: update webhook: %w", err)
	}
	return nil
}
