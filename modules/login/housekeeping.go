package login

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/zsrv/goscape/pkg/experience"
	"github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/gamedb"
)

// housekeepingEvery is how often the login service tidies up.
const housekeepingEvery = time.Hour

// housekeeping is what the login service does by itself, when it starts and
// every so often: the saves of deleted characters go and they are announced
// (deleted.go), saves that were never finished go, and so does what is too old
// of the records of logins, the public event feed and the experience history.
type housekeeping struct {
	db        *gamedb.DB
	log       *slog.Logger
	saves     saveDir
	retention time.Duration

	notices deletionNotices
	// forgotten is up to when the saves of deleted characters are deleted.
	forgotten time.Time
}

func newHousekeeping(db *gamedb.DB, cfg Config, log *slog.Logger) *housekeeping {
	return &housekeeping{db: db, log: log, saves: saveDir(cfg.SavePath), retention: cfg.SessionRetention, notices: deletionNotices{}}
}

// run tidies up now and then every so often, until ctx ends.
func (k *housekeeping) run(ctx context.Context, every time.Duration) {
	tick := time.Tick(every)
	for {
		k.tidy(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}

func (k *housekeeping) tidy(ctx context.Context, now time.Time) {
	for _, chore := range []struct {
		wrong string // what the log says when it fails
		do    func(ctx context.Context, now time.Time) error
	}{
		{"deleted characters not announced", func(ctx context.Context, now time.Time) error { return k.notices.send(ctx, k.db, now) }},
		{"saves of deleted characters", k.forget},
		{"saves that were never finished", func(ctx context.Context, now time.Time) error {
			gone, err := k.saves.tidy(ctx, now)
			if gone > 0 {
				k.log.Info("deleted saves that were never finished", slog.Int("files", gone))
			}
			return err
		}},
		{"old sessions were not deleted", k.dropSessions},
		{"the event feed was not tidied", func(ctx context.Context, now time.Time) error { return feed.Tidy(ctx, k.db, now) }},
		{"the experience history was not tidied", func(ctx context.Context, now time.Time) error { return experience.Tidy(ctx, k.db, now) }},
	} {
		if err := chore.do(ctx, now); err != nil && ctx.Err() == nil {
			k.log.Warn(chore.wrong, slog.Any("err", err))
		}
	}
}

// forget deletes the saves of the characters that were deleted since the last
// time that it could. An hour more, because the clock that the time of a
// deletion is from may be another one.
func (k *housekeeping) forget(ctx context.Context, now time.Time) error {
	var since time.Time
	if !k.forgotten.IsZero() {
		since = k.forgotten.Add(-time.Hour)
	}
	gone, err := deleteSaves(ctx, k.db, k.saves, since)
	if gone > 0 {
		k.log.Info("deleted the saves of deleted characters", slog.Int("files", gone))
	}
	if err == nil {
		k.forgotten = now
	}
	return err
}

// dropSessions deletes the records of logins that are older than
// login.session_retention.
func (k *housekeeping) dropSessions(ctx context.Context, now time.Time) error {
	if k.retention == 0 {
		return nil
	}
	if _, err := k.db.ExecContext(ctx, k.db.Rebind(`DELETE FROM session WHERE login_time <= ?`), now.Add(-k.retention).UTC()); err != nil {
		return fmt.Errorf("sessions: %w", err)
	}
	return nil
}
