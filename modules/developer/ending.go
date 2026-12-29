package developer

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// How a version of an API comes to its end: an administrator deprecates it
// here and says which day it ends on, puts the day off when that is needed,
// and retires it when nobody misses it any more. The steps and what they mean
// are in pkg/apiaccess (ending.go); the APIs go by what is written here.

const (
	// endingProposed is how much time the form proposes.
	endingProposed = 90 * 24 * time.Hour
	// endingAtMost is how far ahead the end can be: a year typed wrong could
	// not be put right, because the day is never brought forward.
	endingAtMost = 2 * 365 * 24 * time.Hour
)

// offered is an API with how it stands today.
type offered struct {
	api
	Ending apiaccess.Ending
	Over   bool // it answers nothing any more
}

// Deprecated is whether it has an end, or had.
func (o offered) Deprecated() bool { return o.Ending.IsDeprecated() }

// Retired is whether that is for good.
func (o offered) Retired() bool { return o.Ending.IsRetired() }

// offers are the APIs that the portal has, those that are retired included.
func (s *site) offers(ctx context.Context) ([]offered, error) {
	endings, err := apiaccess.Endings(ctx, s.store.db)
	if err != nil {
		return nil, err
	}
	now := s.store.now()
	var out []offered
	for _, a := range s.apis {
		e := endings[a.Version]
		out = append(out, offered{a, e, e.IsOver(now)})
	}
	return out, nil
}

// offerNamed is the API the address or a form names.
func (s *site) offerNamed(ctx context.Context, id string) (offered, error) {
	all, err := s.offers(ctx)
	if err != nil {
		return offered{}, err
	}
	i := slices.IndexFunc(all, func(o offered) bool { return o.ID == id })
	if i < 0 {
		return offered{}, errNoPage
	}
	return all[i], nil
}

// endingUsed is an API that is ending and that apps of somebody's teams use.
type endingUsed struct {
	offered
	Apps []app
}

// endingsUsed lists what somebody has to do something about.
func (s *site) endingsUsed(ctx context.Context, account int64, apps []app) (out []endingUsed, err error) {
	all, err := s.offers(ctx)
	if err != nil {
		return nil, err
	}
	for _, o := range all {
		if !o.Deprecated() || o.Retired() {
			continue
		}
		ids, err := s.store.appsWith(ctx, account, o.Permission)
		if err != nil {
			return nil, err
		}
		used := endingUsed{offered: o}
		for _, a := range apps {
			if slices.Contains(ids, a.ID) {
				used.Apps = append(used.Apps, a)
			}
		}
		if len(used.Apps) > 0 {
			out = append(out, used)
		}
	}
	return out, nil
}

// appsWith are the ids of the apps of account's teams that have a permission.
func (s *store) appsWith(ctx context.Context, account int64, permission string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(`SELECT a.public_id FROM developer_app a JOIN developer_member m ON m.team_id = a.team_id
		JOIN developer_grant g ON g.app_id = a.id WHERE m.account_id = ? AND g.permission = ?`), account, permission)
	ids, err := collect(rows, err, func(r *sql.Rows) (id string, err error) { return id, r.Scan(&id) })
	if err != nil {
		return nil, fmt.Errorf("developer: apps with access: %w", err)
	}
	return ids, nil
}

func versionTarget(v apiaccess.Version) string { return "developer_api:" + v.String() }

var (
	errDeprecated = &refusal{http.StatusConflict, "Somebody has deprecated this version meanwhile, so nothing was done."}
	errNotEnding  = &refusal{http.StatusConflict, "The version is not deprecated, or it is retired already, so nothing was done."}
	errSooner     = &refusal{http.StatusConflict, "The end has been moved meanwhile, and it is never brought forward. Nothing was done."}
	errTooEarly   = &refusal{http.StatusConflict, "The version has to answer nothing for 7 days before it can be retired. Nothing was done."}
)

// newOnes refuses what an API that is ending does not give any more: access
// for an app that has none, and once it is over, anything.
func (s *store) newOnes(ctx context.Context, q querier, v apiaccess.Version, has bool) error {
	e, err := apiaccess.EndingOf(ctx, s.db, q, v)
	switch {
	case err != nil:
		return err
	case e.IsOver(s.now()):
		return &refusal{http.StatusConflict, fmt.Sprintf("The API ended on %s. %s", day(e.Ends), e.Instead)}
	case e.IsDeprecated() && !has:
		return &refusal{http.StatusConflict, fmt.Sprintf("The API ends on %s, so no more apps get access to it. %s", day(e.Ends), e.Instead)}
	}
	return nil
}

// deprecate announces the end of a version. Apps that have asked for access
// and not got it yet are told that there is none any more; those that have it
// and want a higher limit go on waiting for an answer.
func (s *store) deprecate(ctx context.Context, actor int64, v apiaccess.Version, ends time.Time, instead, page string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		now := s.now().UTC()
		n, err := s.exec(ctx, tx, "deprecate", `INSERT INTO api_ending (api, version, deprecated_at, ends_at, instead, page) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (api, version) DO NOTHING`, v.API, v.Major, now, ends.UTC(), instead, page)
		if err != nil {
			return err
		}
		if n == 0 {
			return errDeprecated
		}
		answer := fmt.Sprintf("The API ends on %s, so no more apps get access to it. %s", day(ends), instead)
		if n, err = s.exec(ctx, tx, "decline requests", `UPDATE developer_request SET decision = ?, answer = ?, decided_at = ? WHERE permission = ? AND decision = ''
			AND NOT EXISTS (SELECT 1 FROM developer_grant g WHERE g.app_id = developer_request.app_id AND g.permission = developer_request.permission)`,
			string(declined), answer, now, v.Permission); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "api_deprecate", versionTarget(v), fmt.Sprintf("ends=%s declined=%d", isoDay(ends), n))
	})
}

// moveEnding puts the end off, or leaves it and changes what is said about it.
func (s *store) moveEnding(ctx context.Context, actor int64, v apiaccess.Version, ends time.Time, instead string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		n, err := s.exec(ctx, tx, "move the end", `UPDATE api_ending SET ends_at = ?, instead = ? WHERE api = ? AND version = ? AND retired_at IS NULL AND ends_at <= ?`,
			ends.UTC(), instead, v.API, v.Major, ends.UTC())
		if err != nil {
			return err
		}
		if n == 0 {
			return s.whyNot(ctx, tx, v, errSooner)
		}
		return s.audit(ctx, tx, actor, "api_ending", versionTarget(v), "ends="+isoDay(ends))
	})
}

// retire makes the end of a version final, and deletes what only it was good
// for: the access of apps and what they asked for, the consent of players, and
// webhooks with their secrets.
func (s *store) retire(ctx context.Context, actor int64, v apiaccess.Version) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		now := s.now().UTC()
		n, err := s.exec(ctx, tx, "retire", `UPDATE api_ending SET retired_at = ? WHERE api = ? AND version = ? AND retired_at IS NULL AND ends_at <= ?`,
			now, v.API, v.Major, now.Add(-apiaccess.QuietFor))
		if err != nil {
			return err
		}
		if n == 0 {
			return s.whyNot(ctx, tx, v, errTooEarly)
		}
		type deletion struct{ what, query string }
		gone := []deletion{
			{"access", `DELETE FROM developer_grant WHERE permission = ?`},
			{"requests", `DELETE FROM developer_request WHERE permission = ?`},
		}
		if apiaccess.Personal(v.Permission) {
			gone = append(gone, deletion{"consents", `DELETE FROM player_consent WHERE scope = ?`})
		}
		var args []string
		for _, d := range gone {
			if n, err = s.exec(ctx, tx, "retire, "+d.what, d.query, v.Permission); err != nil {
				return err
			}
			args = append(args, fmt.Sprintf("%s=%d", d.what, n))
		}
		if v == apiaccess.FeedV1 {
			if n, err = s.exec(ctx, tx, "retire, webhooks", `DELETE FROM developer_webhook`); err != nil {
				return err
			}
			args = append(args, fmt.Sprintf("webhooks=%d", n))
		}
		if _, err = s.exec(ctx, tx, "retire, warnings", `DELETE FROM api_ending_told WHERE api = ? AND version = ?`, v.API, v.Major); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "api_retire", versionTarget(v), "deleted: "+strings.Join(args, " "))
	})
}

// whyNot is the refusal for a version that did not change: late when it is
// ending, and otherwise that it is not.
func (s *store) whyNot(ctx context.Context, tx *sql.Tx, v apiaccess.Version, late error) error {
	e, err := apiaccess.EndingOf(ctx, s.db, tx, v)
	if err != nil {
		return err
	}
	if !e.IsDeprecated() || e.IsRetired() {
		return errNotEnding
	}
	return late
}

// usingApp is an app that has access to an API, and what it asked it for in
// production in the last seven days.
type usingApp struct {
	ID, Name, Team string
	Personal       bool
	CreatedBy      string
	Paused         bool
	Week           count
}

// using lists the apps with access to an API, those that ask for the most
// first.
func (s *store) using(ctx context.Context, permission string) ([]usingApp, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(`SELECT a.public_id, a.name, t.name, t.personal_account_id IS NOT NULL, n.username, a.paused_at IS NOT NULL,
			CAST(COALESCE(w.requests, 0) AS BIGINT), CAST(COALESCE(w.refused, 0) AS BIGINT)
		FROM developer_grant g JOIN developer_app a ON a.id = g.app_id JOIN developer_team t ON t.id = a.team_id`+nameJoins("a.created_by")+`
		LEFT JOIN (SELECT c.app_id, SUM(u.requests) AS requests, SUM(u.refused) AS refused FROM developer_usage u
			JOIN developer_client c ON c.client_id = u.client_id WHERE c.environment = 'production' AND u.permission = ? AND u.day > ? GROUP BY c.app_id) w ON w.app_id = a.id
		WHERE g.permission = ? ORDER BY COALESCE(w.requests, 0) + COALESCE(w.refused, 0) DESC, LOWER(a.name), a.id`), permission, s.daysAgo(7), permission)
	list, err := collect(rows, err, func(r *sql.Rows) (a usingApp, err error) {
		var name sql.NullString
		err = r.Scan(&a.ID, &a.Name, &a.Team, &a.Personal, &name, &a.Paused, &a.Week.Requests, &a.Week.Refused)
		a.CreatedBy = shownName(name)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: apps that use an API: %w", err)
	}
	return list, nil
}

// endingForm is what an administrator says about the end of a version.
type endingForm struct {
	Ends    string // 2027-03-29, as a date field has it
	Instead string
	Confirm string
	Problem string

	ends time.Time
}

// readEndingForm reads the day, which has to be from first to last, and what
// to use instead.
func readEndingForm(v url.Values, first, last time.Time) (f endingForm) {
	f.Ends, f.Confirm = strings.TrimSpace(v.Get("ends")), strings.Join(strings.Fields(v.Get("confirm")), " ")
	f.Instead, f.Problem = cleanText(v.Get("instead"), "What to use instead", maxAnswer)
	f.Instead = strings.Join(strings.Fields(f.Instead), " ") // it is part of sentences elsewhere
	var err error
	f.ends, err = time.Parse(time.DateOnly, f.Ends)
	switch {
	case f.Problem != "":
	case err != nil || f.ends.Before(first) || f.ends.After(last):
		f.Problem = fmt.Sprintf("The end is a day from %s to %s.", day(first), day(last))
	case f.Instead == "":
		f.Problem = "Say what to use instead. If there is nothing, say that and why."
	}
	return f
}

// firstEnd is the first day that leaves everybody the time they were promised,
// and lastEnd the last one that can be picked.
func (s *site) firstEnd() time.Time {
	first := s.store.now().UTC().Add(apiaccess.EndingNotice)
	return first.Add(24*time.Hour - 1).Truncate(24 * time.Hour)
}

func (s *site) lastEnd() time.Time {
	return s.store.now().UTC().Add(endingAtMost).Truncate(24 * time.Hour)
}

type adminAPIData struct {
	offered
	Using []usingApp
	Form  endingForm
	// Problem is what was wrong with the form to retire it.
	Problem     string
	First, Last time.Time // the days that can be picked
	RetireFrom  time.Time // zero while it is not over
	CanRetire   bool
}

func (s *site) handleAdminAPI(w http.ResponseWriter, r *http.Request) {
	s.adminAPIPage(w, r, http.StatusOK, nil)
}

func (s *site) adminAPIPage(w http.ResponseWriter, r *http.Request, status int, edit func(*adminAPIData)) {
	o, err := s.offerNamed(r.Context(), r.PathValue("api"))
	if err != nil {
		s.problem(w, r, err)
		return
	}
	now := s.store.now()
	d := adminAPIData{offered: o, First: s.firstEnd(), Last: s.lastEnd(), Form: endingForm{Ends: isoDay(now.Add(endingProposed))}}
	if o.Deprecated() {
		d.First = o.Ending.Ends
		d.Form = endingForm{Ends: isoDay(o.Ending.Ends), Instead: o.Ending.Instead}
	}
	if o.Over {
		d.RetireFrom = o.Ending.Ends.Add(apiaccess.QuietFor)
		d.CanRetire = !now.Before(d.RetireFrom)
	}
	if d.Using, err = s.store.using(r.Context(), o.Permission); err != nil {
		s.problem(w, r, err)
		return
	}
	if edit != nil {
		edit(&d)
	}
	s.render(w, r, status, "admin_api.html", d)
}

func (s *site) handleDeprecate(w http.ResponseWriter, r *http.Request) {
	o, err := s.offerNamed(r.Context(), r.PathValue("api"))
	if err == nil && o.Deprecated() {
		err = errDeprecated
	}
	if err != nil {
		s.problem(w, r, err)
		return
	}
	form := readEndingForm(r.PostForm, s.firstEnd(), s.lastEnd())
	if form.Problem == "" && form.Confirm != o.Version.String() {
		form.Problem = fmt.Sprintf("Type %s to confirm. Nothing was done.", o.Version)
	}
	if form.Problem != "" {
		s.adminAPIPage(w, r, http.StatusUnprocessableEntity, func(d *adminAPIData) { d.Form = form })
		return
	}
	if err := s.store.deprecate(r.Context(), who(r).AccountID, o.Version, form.ends, form.Instead, s.cfg.PublicURL+"/apis/"+o.ID); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/admin/apis/"+o.ID, "api-deprecated")
}

func (s *site) handleMoveEnding(w http.ResponseWriter, r *http.Request) {
	o, err := s.offerNamed(r.Context(), r.PathValue("api"))
	if err == nil && (!o.Deprecated() || o.Retired()) {
		err = errNotEnding
	}
	if err != nil {
		s.problem(w, r, err)
		return
	}
	form := readEndingForm(r.PostForm, o.Ending.Ends, s.lastEnd())
	// A day that has passed would say that it answered nothing while it did.
	if form.Problem == "" && !form.ends.Equal(o.Ending.Ends) && !form.ends.After(s.store.now()) {
		form.Problem = "Pick a day that is still to come, or leave the day as it is."
	}
	if form.Problem != "" {
		s.adminAPIPage(w, r, http.StatusUnprocessableEntity, func(d *adminAPIData) { d.Form = form })
		return
	}
	if err := s.store.moveEnding(r.Context(), who(r).AccountID, o.Version, form.ends, form.Instead); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/admin/apis/"+o.ID, "ending-changed")
}

func (s *site) handleRetire(w http.ResponseWriter, r *http.Request) {
	o, err := s.offerNamed(r.Context(), r.PathValue("api"))
	if err != nil {
		s.problem(w, r, err)
		return
	}
	if typed := strings.Join(strings.Fields(r.PostForm.Get("confirm")), " "); typed != o.Version.String() {
		s.adminAPIPage(w, r, http.StatusUnprocessableEntity, func(d *adminAPIData) {
			d.Problem = fmt.Sprintf("Type %s to confirm. Nothing was done.", o.Version)
		})
		return
	}
	if err := s.store.retire(r.Context(), who(r).AccountID, o.Version); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/admin/apis/"+o.ID, "api-retired")
}
