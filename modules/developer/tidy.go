package developer

import (
	"context"
	"database/sql"
	"log/slog"
	"time"
)

const tidyEvery = time.Hour

// tidy deletes invitations that have run out and usage from long ago, and
// looks after teams that lost people without anybody having decided it: a
// member who deletes their account is gone from every team at once (ON DELETE
// CASCADE), whether or not they were its lead. A team with nobody left goes.
// One without a lead gets the member who has been in it longest, so that
// somebody can run it.
func (s *store) tidy(ctx context.Context) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.exec(ctx, tx, "delete old invitations", `DELETE FROM developer_invitation WHERE expires_at <= ?`, s.now().UTC()); err != nil {
			return err
		}
		if _, err := s.exec(ctx, tx, "delete empty teams", `DELETE FROM developer_team WHERE NOT EXISTS
			(SELECT 1 FROM developer_member m WHERE m.team_id = developer_team.id)`); err != nil {
			return err
		}
		if _, err := s.exec(ctx, tx, "delete old usage", `DELETE FROM developer_usage WHERE day < ?`, s.now().UTC().Add(-keepUsage).Format(time.DateOnly)); err != nil {
			return err
		}
		_, err := s.exec(ctx, tx, "find a lead", `UPDATE developer_member SET role = 'lead' WHERE id IN
			(SELECT MIN(m.id) FROM developer_member m GROUP BY m.team_id
			 HAVING SUM(CASE WHEN m.role = 'lead' THEN 1 ELSE 0 END) = 0)`)
		return err
	})
}

// tidyUp tidies now and then every so often, until ctx ends. Several portals
// on one database may all do it.
func (s *store) tidyUp(ctx context.Context, log *slog.Logger, every time.Duration) {
	tick := time.Tick(every)
	for {
		if err := s.tidy(ctx); err != nil && ctx.Err() == nil {
			log.Warn("teams not tidied", slog.Any("err", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}
