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
	"uuid"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/webhook"
)

// Webhooks: a team has the event feed sent to an address of its app's. It is
// set up here, and everything that is sent, the check of the address included,
// is modules/feed's: this process makes no request of its own. What makes an
// address good is pkg/webhook's to say.

// webhooksPerClient is how many a client can have: what it takes to move from
// one address to another, and one to spare.
const webhooksPerClient = 3

// hook is a webhook, as its team sees it.
type hook struct {
	ID           string
	Environment  apiaccess.Environment
	URL          string
	Types        []string // of events, none for all
	State        apiaccess.WebhookState
	OffWhy       apiaccess.WebhookOffWhy
	OnSince      time.Time
	Problem      string    // what went wrong last, "" while nothing does
	FailingSince time.Time // of deliveries
	Due          time.Time // when there may be another request to it
	OldUntil     time.Time // how long the secret before this one is good
	Delivered    int
	LastAt       time.Time // when something was delivered last
	CreatedAt    time.Time
}

func (h hook) On() bool       { return h.State == apiaccess.WebhookOn }
func (h hook) Checking() bool { return h.State == apiaccess.WebhookChecking }
func (h hook) Off() bool      { return h.State == apiaccess.WebhookOff }

// hooksOf lists the webhooks of an app.
func (s *store) hooksOf(ctx context.Context, q querier, a app) ([]hook, error) {
	rows, err := q.QueryContext(ctx, s.db.Rebind(`SELECT w.public_id, c.environment, w.url, w.types, w.state, w.off_why, w.on_since, w.problem, w.failing_since,
			w.due_at, w.old_until, w.delivered, w.delivered_at, w.created_at
		FROM developer_webhook w JOIN developer_client c ON c.client_id = w.client_id WHERE c.app_id = ? ORDER BY w.id`), a.row)
	list, err := collect(rows, err, func(r *sql.Rows) (h hook, err error) {
		var types string
		var on, failing, old, last sql.NullTime
		err = r.Scan(&h.ID, &h.Environment, &h.URL, &types, &h.State, &h.OffWhy, &on, &h.Problem, &failing, &h.Due, &old, &h.Delivered, &last, &h.CreatedAt)
		h.Types, h.OnSince, h.FailingSince, h.OldUntil, h.LastAt = strings.Fields(types), on.Time, failing.Time, old.Time, last.Time
		return h, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: webhooks: %w", err)
	}
	return list, nil
}

func (s *store) hook(ctx context.Context, q querier, a app, id string) (hook, error) {
	list, err := s.hooksOf(ctx, q, a)
	if err != nil {
		return hook{}, err
	}
	i := slices.IndexFunc(list, func(h hook) bool { return h.ID == id })
	if i < 0 {
		return hook{}, errNotFound
	}
	return list[i], nil
}

// createHook sets up a webhook for the app in env. It is off: nothing is sent
// before somebody turns it on. Its secret is shown this once.
func (s *store) createHook(ctx context.Context, actor int64, appID string, env apiaccess.Environment, address string, types []string) (id, secret string, err error) {
	id, secret = uuid.New().String(), webhook.NewSecret()
	err = s.changeApp(ctx, actor, appID, roleMember, func(tx *sql.Tx, a app) error {
		clientID, err := s.clientIn(ctx, tx, a, env)
		if err != nil {
			return err
		}
		all, err := s.hooksOf(ctx, tx, a)
		if err != nil {
			return err
		}
		n := 0
		for _, h := range all {
			if h.Environment != env {
				continue
			}
			if n++; h.URL == address {
				return errHookThere
			}
		}
		if n >= webhooksPerClient {
			return errHooks
		}
		now := s.now().UTC()
		if _, err := s.exec(ctx, tx, "create webhook", `INSERT INTO developer_webhook (public_id, client_id, version, url, types, secret, state, off_why, due_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, clientID, apiaccess.FeedV1.Major, address, strings.Join(types, " "), secret, string(apiaccess.WebhookOff), string(apiaccess.OffNew), now, now); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "webhook_create", appTarget(appID), fmt.Sprintf("environment=%s webhook=%s url=%s", env, id, address))
	})
	if err != nil {
		return "", "", err
	}
	return id, secret, nil
}

// changeHook is changeApp for one of the app's webhooks. do says whether it
// did anything; then it is on record as action.
func (s *store) changeHook(ctx context.Context, actor int64, appID, id, action string, do func(tx *sql.Tx, a app, h hook) (int64, error)) error {
	return s.changeApp(ctx, actor, appID, roleMember, func(tx *sql.Tx, a app) error {
		h, err := s.hook(ctx, tx, a, id)
		if err != nil {
			return err
		}
		n, err := do(tx, a, h)
		if err != nil || n == 0 {
			return err
		}
		return s.audit(ctx, tx, actor, action, appTarget(appID), "webhook="+id)
	})
}

// mayHook is whether something may be sent to the app's webhooks in env: in
// production its access has to open the version of the feed that they get.
func (s *store) mayHook(ctx context.Context, q querier, a app, env apiaccess.Environment) (bool, error) {
	if env == apiaccess.Test {
		return true, nil
	}
	grants, err := s.grantsOf(ctx, q, a)
	if err != nil {
		return false, err
	}
	ending, err := apiaccess.EndingOf(ctx, s.db, q, apiaccess.FeedV1)
	if err != nil {
		return false, err
	}
	has, ok := grants[apiaccess.FeedRead]
	return ok && ending.Opens(has.Since), nil
}

// turnOnHook has the address checked, after which the webhook is on. There
// may have been a check a moment ago: then this one waits (hook.Due).
func (s *store) turnOnHook(ctx context.Context, actor int64, appID, id string) error {
	return s.changeHook(ctx, actor, appID, id, "webhook_on", func(tx *sql.Tx, a app, h hook) (int64, error) {
		if may, err := s.mayHook(ctx, tx, a, h.Environment); err != nil {
			return 0, err
		} else if !may {
			return 0, errHookAccess
		}
		if a.Paused() {
			return 0, errHookPaused
		}
		due := s.now().UTC()
		if soonest := due.Add(apiaccess.CheckAgainAfter); h.OffWhy == apiaccess.OffCheck && h.Due.After(due) && !h.Due.After(soonest) {
			due = h.Due.UTC()
		}
		return s.exec(ctx, tx, "turn webhook on", `UPDATE developer_webhook SET state = ?, problem = '', due_at = ? WHERE public_id = ? AND state = ?`,
			string(apiaccess.WebhookChecking), due, id, string(apiaccess.WebhookOff))
	})
}

func (s *store) turnOffHook(ctx context.Context, actor int64, appID, id string) error {
	return s.changeHook(ctx, actor, appID, id, "webhook_off", func(tx *sql.Tx, _ app, h hook) (int64, error) {
		return s.exec(ctx, tx, "turn webhook off", `UPDATE developer_webhook SET state = ?, off_why = ?, problem = '' WHERE public_id = ? AND state <> ?`,
			string(apiaccess.WebhookOff), string(apiaccess.OffTeam), id, string(apiaccess.WebhookOff))
	})
}

// renewHookSecret gives a webhook another secret, which is shown this once.
// The one before signs as well for a while.
func (s *store) renewHookSecret(ctx context.Context, actor int64, appID, id string) (secret string, h hook, err error) {
	secret = webhook.NewSecret()
	err = s.changeHook(ctx, actor, appID, id, "webhook_secret", func(tx *sql.Tx, _ app, was hook) (int64, error) {
		h = was
		return s.exec(ctx, tx, "renew webhook secret", `UPDATE developer_webhook SET old_secret = secret, old_until = ?, secret = ? WHERE public_id = ?`,
			s.now().UTC().Add(apiaccess.OldSecretFor), secret, id)
	})
	if err != nil {
		return "", h, err
	}
	return secret, h, nil
}

func (s *store) deleteHook(ctx context.Context, actor int64, appID, id string) error {
	return s.changeHook(ctx, actor, appID, id, "webhook_delete", func(tx *sql.Tx, _ app, _ hook) (int64, error) {
		return s.exec(ctx, tx, "delete webhook", `DELETE FROM developer_webhook WHERE public_id = ?`, id)
	})
}

// sends is whether webhooks can be had here: the feed is offered and has not
// come to its end, and there is a process that sends it.
func (s *site) sends(ctx context.Context) (bool, error) {
	all, err := s.offers(ctx)
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(all, func(o offered) bool { return o.Version == apiaccess.FeedV1 && !o.Over }) {
		return false, nil
	}
	return feed.Sends(ctx, s.store.db, s.store.now())
}

// hookForm is a webhook that somebody wants to set up.
type hookForm struct {
	Address, Problem string
	Types            []string
}

// Wants is whether the form has that type of event ticked.
func (f hookForm) Wants(t string) bool { return slices.Contains(f.Types, t) }

func readHookForm(v url.Values) hookForm {
	f := hookForm{Address: strings.TrimSpace(v.Get("address"))}
	f.Problem = webhook.CheckAddress(f.Address)
	for _, t := range feed.Types { // in this order, and nothing else
		if slices.Contains(v["type"], t) {
			f.Types = append(f.Types, t)
		}
	}
	return f
}

// clientHooks are the webhooks of an app in one environment.
type clientHooks struct {
	Environment apiaccess.Environment
	Hooks       []hook
	Access      bool // whether the app has access to the feed there
	Form        hookForm
}

// Full is whether there are as many as there can be.
func (c clientHooks) Full() bool { return len(c.Hooks) >= webhooksPerClient }

// hooksData is what an app's page has about webhooks.
type hooksData struct {
	Offered bool
	Clients []clientHooks
	Types   []string // of events
}

// Shown is whether there is anything to say.
func (d hooksData) Shown() bool {
	return d.Offered || slices.ContainsFunc(d.Clients, func(c clientHooks) bool { return len(c.Hooks) > 0 })
}

func (s *site) hooksData(ctx context.Context, a app) (d hooksData, err error) {
	if d.Offered, err = s.sends(ctx); err != nil {
		return d, err
	}
	all, err := s.store.hooksOf(ctx, s.store.db, a)
	if err != nil {
		return d, err
	}
	d.Types = feed.Types
	for _, env := range apiaccess.Environments {
		c := clientHooks{Environment: env}
		if c.Access, err = s.store.mayHook(ctx, s.store.db, a, env); err != nil {
			return d, err
		}
		for _, h := range all {
			if h.Environment == env {
				c.Hooks = append(c.Hooks, h)
			}
		}
		d.Clients = append(d.Clients, c)
	}
	return d, nil
}

// hookMade is the one page that shows a webhook's secret.
type hookMade struct {
	App     app
	Hook    hook
	Secret  string
	Renewed bool
}

func (s *site) handleCreateHook(w http.ResponseWriter, r *http.Request) {
	a, _, err := s.appAndTeam(r)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	if on, err := s.sends(r.Context()); err != nil || !on {
		if err == nil {
			err = errNoHooks
		}
		s.problem(w, r, err)
		return
	}
	env, form := apiaccess.Environment(r.PostForm.Get("environment")), readHookForm(r.PostForm)
	if form.Problem != "" {
		s.appPage(w, r, http.StatusUnprocessableEntity, func(d *appData) {
			for i := range d.Webhooks.Clients {
				if d.Webhooks.Clients[i].Environment == env {
					d.Webhooks.Clients[i].Form = form
				}
			}
		})
		return
	}
	id, secret, err := s.store.createHook(r.Context(), who(r).AccountID, a.ID, env, form.Address, form.Types)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "webhook_made.html", hookMade{App: a, Secret: secret, Hook: hook{ID: id, URL: form.Address, Environment: env}})
}

type hookData struct {
	App     app
	Team    team
	Hook    hook
	Offered bool
	Access  bool
	// Waiting is whether the check should have been made by now.
	Waiting bool
	// OldSecret is whether the secret before the present one still signs.
	OldSecret bool
	GiveUp    int // days
}

const (
	// checkSoon is how long a check may take before the page says that it
	// takes long, and stops looking whether it is done.
	checkSoon = time.Minute
	lookAgain = "3" // seconds
)

func (s *site) handleHook(w http.ResponseWriter, r *http.Request) {
	a, t, err := s.appAndTeam(r)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	d := hookData{App: a, Team: t, GiveUp: int(apiaccess.WebhookGivesUp.Hours() / 24)}
	if d.Hook, err = s.store.hook(r.Context(), s.store.db, a, r.PathValue("webhook")); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Offered, err = s.sends(r.Context()); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Access, err = s.store.mayHook(r.Context(), s.store.db, a, d.Hook.Environment); err != nil {
		s.problem(w, r, err)
		return
	}
	now := s.store.now()
	d.OldSecret = now.Before(d.Hook.OldUntil)
	if d.Hook.Checking() {
		if d.Waiting = now.Sub(d.Hook.Due) > checkSoon; !d.Waiting {
			w.Header().Set("Refresh", lookAgain)
		}
	}
	s.render(w, r, http.StatusOK, "webhook.html", d)
}

// hookPage is the address of a webhook's page.
func hookPage(r *http.Request) string {
	return "/apps/" + r.PathValue("app") + "/webhooks/" + r.PathValue("webhook")
}

func (s *site) handleTurnOnHook(w http.ResponseWriter, r *http.Request) {
	if err := s.store.turnOnHook(r.Context(), who(r).AccountID, r.PathValue("app"), r.PathValue("webhook")); err != nil {
		s.problem(w, r, err)
		return
	}
	http.Redirect(w, r, hookPage(r), http.StatusSeeOther)
}

func (s *site) handleTurnOffHook(w http.ResponseWriter, r *http.Request) {
	if err := s.store.turnOffHook(r.Context(), who(r).AccountID, r.PathValue("app"), r.PathValue("webhook")); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, hookPage(r), "webhook-off")
}

func (s *site) handleRenewHookSecret(w http.ResponseWriter, r *http.Request) {
	a, _, err := s.appAndTeam(r)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	secret, h, err := s.store.renewHookSecret(r.Context(), who(r).AccountID, a.ID, r.PathValue("webhook"))
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "webhook_made.html", hookMade{App: a, Secret: secret, Hook: h, Renewed: true})
}

func (s *site) handleDeleteHook(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("app")
	if err := s.store.deleteHook(r.Context(), who(r).AccountID, id, r.PathValue("webhook")); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/apps/"+id, "webhook-deleted")
}
