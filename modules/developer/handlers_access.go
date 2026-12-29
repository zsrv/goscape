package developer

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// The APIs, what apps may do there and how much they do, and the
// administrators' side of it.

// apiName is the name of the API that a permission is for; the permission,
// when the portal does not offer that API any more.
func (s *site) apiName(permission string) string {
	if i := slices.IndexFunc(s.apis, func(a api) bool { return a.Permission == permission }); i >= 0 {
		return s.apis[i].Name
	}
	return permission
}

func (s *site) usage(ctx context.Context, a app) ([]dayUsage, error) {
	days, err := s.store.usage(ctx, a)
	for i, d := range days {
		days[i].API = s.apiName(d.Permission)
		if n := slices.IndexFunc(s.apis, func(a api) bool { return a.Permission == d.Permission && a.Version.Major == d.Major }); n >= 0 {
			days[i].API = s.apis[n].Label
		}
	}
	return days, err
}

func (s *site) handleAPIs(w http.ResponseWriter, r *http.Request) {
	all, err := s.offers(r.Context())
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "apis.html", all)
}

type apiData struct {
	offered
	Sends bool // whether its webhooks can be had here
}

func (s *site) handleAPI(w http.ResponseWriter, r *http.Request) {
	a, err := s.offerNamed(r.Context(), r.PathValue("api"))
	if err != nil {
		s.problem(w, r, err)
		return
	}
	d := apiData{offered: a}
	if a.Retired() {
		s.render(w, r, http.StatusOK, "api_retired.html", d)
		return
	}
	if len(a.Doc.Webhooks) > 0 {
		if d.Sends, err = s.sends(r.Context()); err != nil {
			s.problem(w, r, err)
			return
		}
	}
	s.render(w, r, http.StatusOK, "api.html", d)
}

// handleDocument serves an API's own description, for programs.
func (s *site) handleDocument(w http.ResponseWriter, r *http.Request) {
	a, err := s.offerNamed(r.Context(), r.PathValue("api"))
	if err == nil && a.Retired() {
		err = &refusal{http.StatusGone, fmt.Sprintf("Version %d of this API is retired. %s", a.Version.Major, a.Ending.Instead)}
	}
	if err != nil {
		s.problem(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/yaml; charset=utf-8")
	h.Set("Cache-Control", "public, max-age=300")
	if _, err := w.Write(a.Ending.Document(a.Raw)); err != nil {
		s.log.Debug("write", slog.String("page", "openapi.yaml"), slog.Any("err", err))
	}
}

// accessOf says how an app stands with every API there is. The versions of
// one are one: they have the same access.
func (s *site) accessOf(ctx context.Context, a app) ([]access, error) {
	grants, err := s.store.grantsOf(ctx, s.store.db, a)
	if err != nil {
		return nil, err
	}
	requests, err := s.store.requestsOf(ctx, s.store.db, a)
	if err != nil {
		return nil, err
	}
	agreed, err := s.store.agreed(ctx, a)
	if err != nil {
		return nil, err
	}
	all, err := s.offers(ctx)
	if err != nil {
		return nil, err
	}
	var out []access
	for _, x := range all {
		if x.Retired() {
			continue
		}
		i := slices.IndexFunc(out, func(o access) bool { return o.API.Permission == x.Permission })
		if i < 0 {
			i = len(out)
			one := access{API: x, Players: agreed[x.Permission]}
			if g, ok := grants[x.Permission]; ok {
				one.Has = &g
			}
			if q, ok := requests[x.Permission]; ok {
				one.Last = &q
			}
			out = append(out, one)
		}
		one := &out[i]
		if one.Has == nil || x.Ending.Opens(one.Has.Since) {
			one.Versions = append(one.Versions, x)
		}
		if longer(x, one.API) {
			one.API = x
		}
	}
	for i, one := range out {
		if one.Has == nil { // there is nothing to move, so one is enough
			out[i].Versions = []offered{one.API}
		}
		slices.SortFunc(one.Versions, func(a, b offered) int { return cmp.Compare(b.Version.Major, a.Version.Major) })
	}
	return out, nil
}

// longer is whether a version is there for longer than another. Of two that
// nobody is ending it is the newer one.
func longer(a, b offered) bool {
	if a.Deprecated() && b.Deprecated() {
		return a.Ending.Ends.After(b.Ending.Ends)
	}
	if a.Deprecated() || b.Deprecated() {
		return b.Deprecated()
	}
	return a.Version.Major > b.Version.Major
}

func (s *site) handleAsk(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("app")
	// First whether the app is theirs, whatever else is wrong.
	if _, _, err := s.appAndTeam(r); err != nil {
		s.problem(w, r, err)
		return
	}
	to, err := s.offerNamed(r.Context(), r.PostForm.Get("api"))
	if err != nil {
		s.problem(w, r, err)
		return
	}
	form, given := readAccessForm(r.PostForm), false
	if form.Problem == "" {
		given, err = s.store.ask(r.Context(), who(r).AccountID, id, to.api, form)
		if ref := asRefusal(err); ref != nil && ref.status == http.StatusUnprocessableEntity {
			form.Problem = ref.text
		}
	}
	switch {
	case form.Problem != "":
		s.appPage(w, r, http.StatusUnprocessableEntity, func(d *appData) {
			for i := range d.Access {
				if d.Access[i].API.Permission == to.Permission {
					d.Access[i].Form = form
				}
			}
		})
	case err != nil:
		s.problem(w, r, err)
	case given:
		s.done(w, r, "/apps/"+id, "access-given")
	default:
		s.done(w, r, "/apps/"+id, "access-asked")
	}
}

func (s *site) handleWithdraw(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("app")
	if err := s.store.withdraw(r.Context(), who(r).AccountID, id, r.PathValue("request")); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/apps/"+id, "access-withdrawn")
}

type usageData struct {
	App  app
	Team team
	Days []dayUsage
	Span int
}

func (s *site) handleUsage(w http.ResponseWriter, r *http.Request) {
	a, t, err := s.appAndTeam(r)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	days, err := s.usage(r.Context(), a)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "usage.html", usageData{App: a, Team: t, Days: days, Span: usageDays})
}

// decideForm is an administrator's answer to a request.
type decideForm struct {
	PerMinute       int
	Answer, Problem string
}

type openRequest struct {
	appRequest
	API     string // its name
	Private bool   // it takes a player's consent too
	Form    decideForm
}

type adminData struct {
	Open  []openRequest
	APIs  []offered
	Apps  []listedApp
	Query string
	Most  int // how many apps are listed at most
}

func (s *site) handleAdmin(w http.ResponseWriter, r *http.Request) {
	s.adminPage(w, r, http.StatusOK, nil)
}

func (s *site) adminPage(w http.ResponseWriter, r *http.Request, status int, edit func(*openRequest)) {
	open, err := s.store.openRequests(r.Context())
	if err != nil {
		s.problem(w, r, err)
		return
	}
	d := adminData{Query: strings.TrimSpace(r.URL.Query().Get("q")), Most: listed}
	for _, q := range open {
		o := openRequest{appRequest: q, API: s.apiName(q.Permission), Private: apiaccess.Personal(q.Permission), Form: decideForm{PerMinute: q.PerMinute}}
		if edit != nil {
			edit(&o)
		}
		d.Open = append(d.Open, o)
	}
	if d.APIs, err = s.offers(r.Context()); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Apps, err = s.store.findApps(r.Context(), d.Query); err != nil {
		s.problem(w, r, err)
		return
	}
	s.render(w, r, status, "admin.html", d)
}

func (s *site) handleDecide(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("request")
	what, notice := declined, "request-declined"
	var form decideForm
	form.PerMinute, form.Problem = readPerMinute(r.PostForm.Get("per_minute"))
	if r.PostForm.Get("decision") == string(approved) {
		what, notice = approved, "request-approved"
	} else {
		form.Problem = "" // the limit is of no matter
	}
	answer, bad := cleanText(r.PostForm.Get("answer"), "The answer", maxAnswer)
	form.Answer = answer
	switch {
	case form.Problem != "":
	case bad != "":
		form.Problem = bad
	case what == declined && answer == "":
		form.Problem = "Tell the team why. They see it on the app's page."
	}
	if form.Problem != "" {
		s.adminPage(w, r, http.StatusUnprocessableEntity, func(o *openRequest) {
			if o.ID == id {
				o.Form = form
			}
		})
		return
	}
	if err := s.store.decide(r.Context(), who(r).AccountID, id, what, form.PerMinute, answer); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/admin", notice)
}

type adminAppData struct {
	App     app
	Team    team
	People  []member
	Access  []access
	Back    []address // where players come back to, in production
	Hooks   []hook
	Days    []dayUsage
	Span    int
	Problem string // of the form that was sent
}

func (s *site) handleAdminApp(w http.ResponseWriter, r *http.Request) {
	s.adminAppPage(w, r, http.StatusOK, "")
}

func (s *site) adminAppPage(w http.ResponseWriter, r *http.Request, status int, problem string) {
	ctx := r.Context()
	d := adminAppData{Span: usageDays, Problem: problem}
	var err error
	if d.App, err = s.store.anyApp(ctx, s.store.db, r.PathValue("app")); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Team, d.People, err = s.store.teamOf(ctx, d.App); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Access, err = s.accessOf(ctx, d.App); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Back, err = s.store.liveAddresses(ctx, d.App); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Hooks, err = s.store.hooksOf(ctx, s.store.db, d.App); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Days, err = s.usage(ctx, d.App); err != nil {
		s.problem(w, r, err)
		return
	}
	s.render(w, r, status, "admin_app.html", d)
}

func (s *site) handleSetLimit(w http.ResponseWriter, r *http.Request) {
	n, problem := readPerMinute(r.PostForm.Get("per_minute"))
	if problem != "" {
		s.adminAppPage(w, r, http.StatusUnprocessableEntity, problem)
		return
	}
	id := r.PathValue("app")
	if err := s.store.setLimit(r.Context(), who(r).AccountID, id, r.PostForm.Get("permission"), n); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/admin/apps/"+id, "limit-set")
}

func (s *site) handlePause(w http.ResponseWriter, r *http.Request) {
	reason, problem := cleanText(r.PostForm.Get("reason"), "The reason", maxAnswer)
	if problem == "" && reason == "" {
		problem = "Tell the team why. They see it on the app's page."
	}
	if problem != "" {
		s.adminAppPage(w, r, http.StatusUnprocessableEntity, problem)
		return
	}
	id := r.PathValue("app")
	if err := s.store.pause(r.Context(), who(r).AccountID, id, reason); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/admin/apps/"+id, "app-paused")
}

func (s *site) handleResume(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("app")
	if err := s.store.resume(r.Context(), who(r).AccountID, id); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/admin/apps/"+id, "app-resumed")
}
