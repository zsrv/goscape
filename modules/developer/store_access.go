package developer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// What an app may use in production, and how it gets there. An API is given
// out at once or once an administrator has said yes (APIConfig.Approval); a
// higher limit than the usual one is always an administrator's to give. The
// test environment is open to every app and is not asked for.

// grant is an app's access to one permission.
type grant struct {
	PerMinute int
	Reviewed  bool // an administrator has set the limit
	Since     time.Time
}

type decision string

const (
	undecided decision = ""
	approved  decision = "approved"
	declined  decision = "declined"
)

// request is what a team has asked for, last.
type request struct {
	ID         string
	Permission string
	PerMinute  int
	Purpose    string
	CreatedBy  string
	CreatedAt  time.Time
	Decision   decision
	Answer     string // what the administrator wrote
	DecidedAt  time.Time
}

func (r request) Open() bool     { return r.Decision == undecided }
func (r request) Declined() bool { return r.Decision == declined }

func (s *store) grantsOf(ctx context.Context, q querier, a app) (map[string]grant, error) {
	type row struct {
		permission string
		grant
	}
	rows, err := q.QueryContext(ctx, s.db.Rebind(`SELECT permission, per_minute, reviewed, granted_at FROM developer_grant WHERE app_id = ?`), a.row)
	list, err := collect(rows, err, func(r *sql.Rows) (g row, err error) {
		var reviewed int
		err = r.Scan(&g.permission, &g.PerMinute, &reviewed, &g.Since)
		g.Reviewed = reviewed != 0
		return g, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: grants: %w", err)
	}
	out := map[string]grant{}
	for _, g := range list {
		out[g.permission] = g.grant
	}
	return out, nil
}

const requestColumns = `r.public_id, r.permission, r.per_minute, r.purpose, r.created_at, r.decision, r.answer, r.decided_at, n.username`

func scanRequest(rows *sql.Rows, more ...any) (r request, err error) {
	var name sql.NullString
	var decided sql.NullTime
	err = rows.Scan(append([]any{&r.ID, &r.Permission, &r.PerMinute, &r.Purpose, &r.CreatedAt, &r.Decision, &r.Answer, &decided, &name}, more...)...)
	r.CreatedBy, r.DecidedAt = shownName(name), decided.Time
	return r, err
}

func (s *store) requestsOf(ctx context.Context, q querier, a app) (map[string]request, error) {
	rows, err := q.QueryContext(ctx, s.db.Rebind(`SELECT `+requestColumns+` FROM developer_request r`+nameJoins("r.created_by")+` WHERE r.app_id = ?`), a.row)
	list, err := collect(rows, err, func(rows *sql.Rows) (request, error) { return scanRequest(rows) })
	if err != nil {
		return nil, fmt.Errorf("developer: requests: %w", err)
	}
	out := map[string]request{}
	for _, r := range list {
		out[r.Permission] = r
	}
	return out, nil
}

// ask gets an app access to an API, or a higher limit than it has. given is
// whether it has it now; otherwise an administrator has to decide.
func (s *store) ask(ctx context.Context, actor int64, appID string, to api, wish accessForm) (given bool, err error) {
	err = s.changeApp(ctx, actor, appID, roleMember, func(tx *sql.Tx, a app) error {
		grants, err := s.grantsOf(ctx, tx, a)
		if err != nil {
			return err
		}
		now := s.now().UTC()
		has, already := grants[to.Permission]
		if err := s.newOnes(ctx, tx, to.Permission, already); err != nil {
			return err
		}
		if !already && to.Automatic {
			given = true
			if err := s.give(ctx, tx, a, to.Permission, grant{PerMinute: to.PerMinute, Since: now}); err != nil {
				return err
			}
			return s.audit(ctx, tx, actor, "access_automatic", appTarget(appID), fmt.Sprintf("permission=%s per_minute=%d", to.Permission, to.PerMinute))
		}
		if wish.Purpose == "" {
			return &refusal{http.StatusUnprocessableEntity, "Say what your app does with it. An administrator decides by that."}
		}
		if !already {
			wish.PerMinute = to.PerMinute
		} else if wish.PerMinute <= has.PerMinute {
			return &refusal{http.StatusUnprocessableEntity, fmt.Sprintf("The app may make %d requests a minute already.", has.PerMinute)}
		}
		requests, err := s.requestsOf(ctx, tx, a)
		if err != nil {
			return err
		}
		if last, ok := requests[to.Permission]; ok {
			if last.Open() {
				return errAsked
			}
			if _, err := s.exec(ctx, tx, "drop answered request", `DELETE FROM developer_request WHERE public_id = ?`, last.ID); err != nil {
				return err
			}
		}
		id := uuid.New().String()
		if _, err := s.exec(ctx, tx, "create request", `INSERT INTO developer_request (public_id, app_id, permission, per_minute, purpose, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, id, a.row, to.Permission, wish.PerMinute, wish.Purpose, actor, now); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "access_request", appTarget(appID), fmt.Sprintf("request=%s permission=%s per_minute=%d", id, to.Permission, wish.PerMinute))
	})
	return given, err
}

// agreed is how many characters the app sees something of in production, by
// permission: those whose owner lets it.
func (s *store) agreed(ctx context.Context, a app) (map[string]int, error) {
	clientID, err := s.clientIn(ctx, s.db, a, apiaccess.Production)
	if err != nil {
		return nil, err
	}
	return apiaccess.Agreed(ctx, s.db, s.now(), clientID)
}

// liveAddresses are where the app's players come back to in production.
func (s *store) liveAddresses(ctx context.Context, a app) ([]address, error) {
	clientID, err := s.clientIn(ctx, s.db, a, apiaccess.Production)
	if err != nil {
		return nil, err
	}
	return s.addressesOf(ctx, s.db, clientID)
}

// give lets an app use a permission, or changes the limit it has there. Since
// when it has had it stays.
func (s *store) give(ctx context.Context, tx *sql.Tx, a app, permission string, g grant) error {
	reviewed := 0
	if g.Reviewed {
		reviewed = 1
	}
	_, err := s.exec(ctx, tx, "grant", `INSERT INTO developer_grant (app_id, permission, per_minute, reviewed, granted_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (app_id, permission) DO UPDATE SET per_minute = excluded.per_minute, reviewed = excluded.reviewed`,
		a.row, permission, g.PerMinute, reviewed, g.Since.UTC())
	return err
}

// withdraw takes back a request that nobody has answered yet.
func (s *store) withdraw(ctx context.Context, actor int64, appID, id string) error {
	return s.changeApp(ctx, actor, appID, roleMember, func(tx *sql.Tx, a app) error {
		n, err := s.exec(ctx, tx, "withdraw request", `DELETE FROM developer_request WHERE public_id = ? AND app_id = ? AND decision = ''`, id, a.row)
		if err != nil {
			return err
		}
		if n == 0 {
			return errAnswered
		}
		return s.audit(ctx, tx, actor, "access_withdraw", appTarget(appID), "request="+id)
	})
}

// dayUsage is what an app asked one API for on one day (UTC), in both
// environments.
type dayUsage struct {
	Day              string // 2026-12-28
	Permission       string
	Major            int    // the version of the API
	API              string // its name, on a page
	Production, Test count
}

// count is how many requests were let through, and how many were over the
// limit and turned away.
type count struct{ Requests, Refused int64 }

// usageDays is how far back the pages show usage, and keepUsage how long it
// is kept.
const (
	usageDays = 30
	keepUsage = 90 * 24 * time.Hour
)

// usage lists the days, the latest first, on which an app asked a version of
// an API for anything.
func (s *store) usage(ctx context.Context, a app) ([]dayUsage, error) {
	type row struct {
		day, permission string
		major           int
		env             apiaccess.Environment
		count
	}
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(`SELECT u.day, u.permission, u.version, c.environment, CAST(SUM(u.requests) AS BIGINT), CAST(SUM(u.refused) AS BIGINT)
		FROM developer_usage u JOIN developer_client c ON c.client_id = u.client_id
		WHERE c.app_id = ? AND u.day > ? GROUP BY u.day, u.permission, u.version, c.environment ORDER BY u.day DESC, u.permission, u.version`), a.row, s.daysAgo(usageDays))
	list, err := collect(rows, err, func(r *sql.Rows) (u row, err error) {
		err = r.Scan(&u.day, &u.permission, &u.major, &u.env, &u.Requests, &u.Refused)
		return u, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: usage: %w", err)
	}
	var out []dayUsage
	for _, u := range list {
		if n := len(out); n == 0 || out[n-1].Day != u.day || out[n-1].Permission != u.permission || out[n-1].Major != u.major {
			out = append(out, dayUsage{Day: u.day, Permission: u.permission, Major: u.major})
		}
		if d := &out[len(out)-1]; u.env == apiaccess.Test {
			d.Test = u.count
		} else {
			d.Production = u.count
		}
	}
	return out, nil
}

func (s *store) daysAgo(n int) string { return s.now().UTC().AddDate(0, 0, -n).Format(time.DateOnly) }

// The other half is the administrators'. They are the account portal's: the
// people in its admin group.

func (s *store) isAdmin(ctx context.Context, account int64) (bool, error) {
	n, err := s.count(ctx, s.db, "administrator", `SELECT COUNT(*) FROM portal_group_member gm JOIN portal_group g ON g.id = gm.group_id
		WHERE g.name = 'admin' AND gm.account_id = ?`, account)
	return n > 0, err
}

// anyApp finds an app, whosever it is.
func (s *store) anyApp(ctx context.Context, q querier, id string) (app, error) {
	apps, err := s.selectApps(ctx, q, ``, `a.public_id = ?`, id)
	if err != nil {
		return app{}, err
	}
	if len(apps) == 0 {
		return app{}, errNotFound
	}
	return apps[0], nil
}

// appRequest is a request as an administrator sees it.
type appRequest struct {
	request
	AppID, AppName, AppDescription, Homepage, Team string
	Personal                                       bool
	Has                                            int // the limit the app has now, 0 for no access
}

// waiting is how many requests administrators have to decide.
func (s *store) waiting(ctx context.Context) (int, error) {
	return s.count(ctx, s.db, "open requests", `SELECT COUNT(*) FROM developer_request WHERE decision = ''`)
}

// openRequests lists what administrators have to decide, the oldest first.
func (s *store) openRequests(ctx context.Context) ([]appRequest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+requestColumns+`, a.public_id, a.name, a.description, a.homepage, t.name, t.personal_account_id IS NOT NULL, COALESCE(g.per_minute, 0)
		FROM developer_request r JOIN developer_app a ON a.id = r.app_id JOIN developer_team t ON t.id = a.team_id
		LEFT JOIN developer_grant g ON g.app_id = r.app_id AND g.permission = r.permission`+nameJoins("r.created_by")+`
		WHERE r.decision = '' ORDER BY r.id`)
	list, err := collect(rows, err, func(rows *sql.Rows) (r appRequest, err error) {
		r.request, err = scanRequest(rows, &r.AppID, &r.AppName, &r.AppDescription, &r.Homepage, &r.Team, &r.Personal, &r.Has)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: open requests: %w", err)
	}
	return list, nil
}

// decide answers a request. With a yes the app has perMinute from then on.
func (s *store) decide(ctx context.Context, actor int64, id string, what decision, perMinute int, answer string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		// First, so that of two administrators one is too late.
		n, err := s.exec(ctx, tx, "decide", `UPDATE developer_request SET decision = ?, answer = ?, decided_at = ? WHERE public_id = ? AND decision = ''`,
			string(what), answer, s.now().UTC(), id)
		if err != nil {
			return err
		}
		if n == 0 {
			return errAnswered
		}
		var a app
		var permission string
		if err := tx.QueryRowContext(ctx, s.db.Rebind(`SELECT a.id, a.public_id, r.permission FROM developer_request r JOIN developer_app a ON a.id = r.app_id WHERE r.public_id = ?`), id).
			Scan(&a.row, &a.ID, &permission); err != nil {
			return fmt.Errorf("developer: decided request: %w", err)
		}
		details := fmt.Sprintf("request=%s permission=%s", id, permission)
		if what == approved {
			// It may have been asked for before the API was deprecated.
			has, err := s.count(ctx, tx, "access", `SELECT COUNT(*) FROM developer_grant WHERE app_id = ? AND permission = ?`, a.row, permission)
			if err != nil {
				return err
			}
			if err := s.newOnes(ctx, tx, permission, has > 0); err != nil {
				return err
			}
			details += fmt.Sprintf(" per_minute=%d", perMinute)
			if err := s.give(ctx, tx, a, permission, grant{PerMinute: perMinute, Reviewed: true, Since: s.now()}); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, actor, "access_"+string(what), appTarget(a.ID), details)
	})
}

// setLimit sets the limit of an app that has access.
func (s *store) setLimit(ctx context.Context, actor int64, appID, permission string, perMinute int) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		n, err := s.exec(ctx, tx, "set limit", `UPDATE developer_grant SET per_minute = ?, reviewed = 1
			WHERE permission = ? AND app_id = (SELECT id FROM developer_app WHERE public_id = ?)`, perMinute, permission, appID)
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		return s.audit(ctx, tx, actor, "access_limit", appTarget(appID), fmt.Sprintf("permission=%s per_minute=%d", permission, perMinute))
	})
}

// pause stops an app, in both environments, and says why; resume lets it go
// on. The app's access, credentials and limits stay as they are.
func (s *store) pause(ctx context.Context, actor int64, appID, reason string) error {
	return s.setPaused(ctx, actor, appID, "app_pause", s.now().UTC(), reason, "reason="+reason)
}

func (s *store) resume(ctx context.Context, actor int64, appID string) error {
	return s.setPaused(ctx, actor, appID, "app_resume", nil, "", "")
}

func (s *store) setPaused(ctx context.Context, actor int64, appID, action string, at any, reason, details string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		n, err := s.exec(ctx, tx, action, `UPDATE developer_app SET paused_at = ?, pause_reason = ? WHERE public_id = ?`, at, reason, appID)
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		return s.audit(ctx, tx, actor, action, appTarget(appID), details)
	})
}

// listedApp is an app in the administrators' list.
type listedApp struct {
	ID, Name, Team string
	Personal       bool
	CreatedBy      string
	Paused         bool
	Week           count // of the last seven days, in production
}

const listed = 100

// likeEscaper makes text mean itself in a LIKE with ESCAPE '\'.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// findApps lists the apps whose name has text in it, or whose id or client ID
// it is, those that asked for the most lately first; and no more than listed.
func (s *store) findApps(ctx context.Context, text string) ([]listedApp, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(`SELECT a.public_id, a.name, t.name, t.personal_account_id IS NOT NULL, n.username, a.paused_at IS NOT NULL,
			CAST(COALESCE(w.requests, 0) AS BIGINT) AS asked, CAST(COALESCE(w.refused, 0) AS BIGINT)
		FROM developer_app a JOIN developer_team t ON t.id = a.team_id`+nameJoins("a.created_by")+`
		LEFT JOIN (SELECT c.app_id, SUM(u.requests) AS requests, SUM(u.refused) AS refused FROM developer_usage u
			JOIN developer_client c ON c.client_id = u.client_id WHERE c.environment = 'production' AND u.day > ? GROUP BY c.app_id) w ON w.app_id = a.id
		WHERE LOWER(a.name) LIKE LOWER(CAST(? AS TEXT)) ESCAPE '\' OR a.public_id = ? OR EXISTS (SELECT 1 FROM developer_client c WHERE c.app_id = a.id AND c.client_id = ?)
		ORDER BY asked DESC, LOWER(a.name), a.id LIMIT ?`), s.daysAgo(7), "%"+likeEscaper.Replace(text)+"%", text, text, listed)
	list, err := collect(rows, err, func(r *sql.Rows) (a listedApp, err error) {
		var name sql.NullString
		err = r.Scan(&a.ID, &a.Name, &a.Team, &a.Personal, &name, &a.Paused, &a.Week.Requests, &a.Week.Refused)
		a.CreatedBy = shownName(name)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: find apps: %w", err)
	}
	return list, nil
}

// teamOf is an app's team with its people, for an administrator.
func (s *store) teamOf(ctx context.Context, a app) (t team, people []member, err error) {
	err = s.db.QueryRowContext(ctx, s.db.Rebind(`SELECT id, public_id, name, personal_account_id IS NOT NULL, created_at FROM developer_team WHERE public_id = ?`), a.TeamID).
		Scan(&t.row, &t.ID, &t.Name, &t.Personal, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, nil, errNotFound
	}
	if err != nil {
		return t, nil, fmt.Errorf("developer: team of an app: %w", err)
	}
	people, err = s.membersOf(ctx, s.db, 0, t)
	return t, people, err
}
