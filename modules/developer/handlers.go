package developer

import (
	"net/http"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/portallogin"
)

// The handlers behind member(): somebody is logged in, may use the portal,
// and a form is one of ours.

// teamWithApps is a team as the front page lists it.
type teamWithApps struct {
	team
	List []app
}

type homeData struct {
	Teams   []teamWithApps
	Endings []endingUsed
	Form    nameForm
	Admin   bool
	Waiting int // requests that administrators have to decide
}

// nameForm is a form with a name to type, with what was typed when it was no
// good.
type nameForm struct {
	Name, Problem string
}

func (s *site) handleHome(w http.ResponseWriter, r *http.Request) {
	sess := who(r)
	if sess == nil {
		s.render(w, r, http.StatusOK, "welcome.html", nil)
		return
	}
	if m := missing(sess); m.Any() {
		s.render(w, r, http.StatusOK, "missing.html", m)
		return
	}
	s.home(w, r, http.StatusOK, nameForm{})
}

func (s *site) home(w http.ResponseWriter, r *http.Request, status int, form nameForm) {
	ctx, me := r.Context(), who(r).AccountID
	if err := s.store.ensurePersonal(ctx, me); err != nil {
		s.problem(w, r, err)
		return
	}
	teams, err := s.store.teams(ctx, me)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	apps, err := s.store.apps(ctx, me)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	byTeam := map[string][]app{}
	for _, a := range apps {
		byTeam[a.TeamID] = append(byTeam[a.TeamID], a)
	}
	d := homeData{Form: form}
	if d.Endings, err = s.endingsUsed(ctx, me, apps); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Admin, err = s.store.isAdmin(ctx, me); err == nil && d.Admin {
		d.Waiting, err = s.store.waiting(ctx)
	}
	if err != nil {
		s.problem(w, r, err)
		return
	}
	for _, t := range teams {
		d.Teams = append(d.Teams, teamWithApps{t, byTeam[t.ID]})
	}
	s.render(w, r, status, "home.html", d)
}

func (s *site) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	name, problem := cleanName(r.PostForm.Get("name"))
	if problem != "" {
		s.home(w, r, http.StatusUnprocessableEntity, nameForm{name, problem})
		return
	}
	id, err := s.store.createTeam(r.Context(), who(r).AccountID, name)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/teams/"+id, "team-created")
}

type teamData struct {
	Team        team
	Apps        []app
	Members     []member
	Invitations []invitation // for leads alone
	AppLimit    int
	Rename      nameForm
	Delete      nameForm
}

func (s *site) handleTeam(w http.ResponseWriter, r *http.Request) {
	s.teamPage(w, r, http.StatusOK, nil)
}

// teamPage shows a team; edit changes what is on the page before it goes out.
func (s *site) teamPage(w http.ResponseWriter, r *http.Request, status int, edit func(*teamData)) {
	ctx, me := r.Context(), who(r).AccountID
	t, err := s.store.team(ctx, me, r.PathValue("team"))
	if err != nil {
		s.problem(w, r, err)
		return
	}
	d := teamData{Team: t, AppLimit: s.cfg.Limits.AppsPerTeam, Rename: nameForm{Name: t.Name}}
	if d.Apps, err = s.store.appsWhere(ctx, s.store.db, me, `t.public_id = ?`, t.ID); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Members, err = s.store.members(ctx, me, t); err != nil {
		s.problem(w, r, err)
		return
	}
	if t.Lead() && !t.Personal {
		if d.Invitations, err = s.store.invitations(ctx, t); err != nil {
			s.problem(w, r, err)
			return
		}
	}
	if edit != nil {
		edit(&d)
	}
	s.render(w, r, status, "team.html", d)
}

func (s *site) handleRenameTeam(w http.ResponseWriter, r *http.Request) {
	name, problem := cleanName(r.PostForm.Get("name"))
	if problem != "" {
		s.teamPage(w, r, http.StatusUnprocessableEntity, func(d *teamData) { d.Rename = nameForm{name, problem} })
		return
	}
	id := r.PathValue("team")
	if err := s.store.renameTeam(r.Context(), who(r).AccountID, id, name); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/teams/"+id, "team-renamed")
}

// confirmed is whether the form names what it is about to delete.
func confirmed(r *http.Request, name string) (string, bool) {
	typed, _ := cleanName(r.PostForm.Get("confirm"))
	return typed, typed == name
}

func (s *site) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	me, id := who(r).AccountID, r.PathValue("team")
	t, err := s.store.team(r.Context(), me, id)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	if typed, ok := confirmed(r, t.Name); !ok {
		s.teamPage(w, r, http.StatusUnprocessableEntity, func(d *teamData) {
			d.Delete = nameForm{typed, "That is not the name of the team, so nothing was deleted."}
		})
		return
	}
	if err := s.store.deleteTeam(r.Context(), me, id); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/", "team-deleted")
}

// readRole is the role a form asks for; anything but a lead is a member.
func readRole(r *http.Request) role {
	if r.PostForm.Get("role") == string(roleLead) {
		return roleLead
	}
	return roleMember
}

func (s *site) handleSetRole(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("team")
	if err := s.store.setRole(r.Context(), who(r).AccountID, id, r.PathValue("member"), readRole(r)); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/teams/"+id, "role-changed")
}

func (s *site) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("team")
	left, err := s.store.removeMember(r.Context(), who(r).AccountID, id, r.PathValue("member"))
	if err != nil {
		s.problem(w, r, err)
		return
	}
	if left {
		s.done(w, r, "/", "team-left")
		return
	}
	s.done(w, r, "/teams/"+id, "member-removed")
}

// invitationMade is the one page that shows an invitation's link.
type invitationMade struct {
	Team team
	Link string
	Role role
	Days int
}

func (s *site) handleCreateInvitation(w http.ResponseWriter, r *http.Request) {
	me, id, as := who(r).AccountID, r.PathValue("team"), readRole(r)
	token, err := s.store.createInvitation(r.Context(), me, id, as)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	t, err := s.store.team(r.Context(), me, id)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "invitation_made.html", invitationMade{
		Team: t, Link: s.cfg.PublicURL + "/invitations/" + token, Role: as, Days: int(invitationTTL.Hours() / 24),
	})
}

func (s *site) handleRevokeInvitation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("team")
	if err := s.store.revokeInvitation(r.Context(), who(r).AccountID, id, r.PathValue("invitation")); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/teams/"+id, "invitation-deleted")
}

type invitationData struct {
	Offer offer
	Token string
	Me    *portallogin.Session
}

func (s *site) handleInvitation(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	o, err := s.store.openInvitation(r.Context(), s.store.db, token)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "invitation.html", invitationData{Offer: o, Token: token, Me: who(r)})
}

func (s *site) handleAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	id, err := s.store.acceptInvitation(r.Context(), who(r).AccountID, r.PathValue("token"))
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/teams/"+id, "team-joined")
}

// appFormData is the form about an app: a new one (App is nil) or one that
// is there.
type appFormData struct {
	Team    team
	App     *app
	Form    appForm
	Problem string
}

func (s *site) handleNewApp(w http.ResponseWriter, r *http.Request) {
	t, err := s.store.team(r.Context(), who(r).AccountID, r.PathValue("team"))
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "app_form.html", appFormData{Team: t})
}

func (s *site) handleCreateApp(w http.ResponseWriter, r *http.Request) {
	me, teamID := who(r).AccountID, r.PathValue("team")
	form, problem := readAppForm(r.PostForm)
	if problem != "" {
		t, err := s.store.team(r.Context(), me, teamID)
		if err != nil {
			s.problem(w, r, err)
			return
		}
		s.render(w, r, http.StatusUnprocessableEntity, "app_form.html", appFormData{Team: t, Form: form, Problem: problem})
		return
	}
	id, err := s.store.createApp(r.Context(), me, teamID, form)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/apps/"+id, "app-created")
}

// appAndTeam finds the app the address names, and its team.
func (s *site) appAndTeam(r *http.Request) (a app, t team, err error) {
	me := who(r).AccountID
	if a, err = s.store.app(r.Context(), me, r.PathValue("app")); err != nil {
		return a, t, err
	}
	t, err = s.store.team(r.Context(), me, a.TeamID)
	return a, t, err
}

type appData struct {
	App     app
	Team    team
	Clients []client
	Players bool // whether there is an API that asks them
	Access  []access
	Delete  nameForm

	Webhooks hooksData
}

// access is how an app stands with one API.
type access struct {
	// API is the version of it that is there the longest.
	API offered
	// Versions are those that the app's access opens, or would.
	Versions []offered
	Has      *grant
	Last     *request // what the team asked for last, with the answer if there is one
	Form     accessForm
	// Players is how many characters the app sees something of in
	// production, by consent of whoever has them.
	Players int
}

func (s *site) handleApp(w http.ResponseWriter, r *http.Request) {
	s.appPage(w, r, http.StatusOK, nil)
}

// appPage shows an app; edit changes what is on the page before it goes out.
func (s *site) appPage(w http.ResponseWriter, r *http.Request, status int, edit func(*appData)) {
	a, t, err := s.appAndTeam(r)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	d := appData{App: a, Team: t, Players: s.asksPlayers()}
	if d.Clients, err = s.store.clients(r.Context(), a); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Access, err = s.accessOf(r.Context(), a); err != nil {
		s.problem(w, r, err)
		return
	}
	if d.Webhooks, err = s.hooksData(r.Context(), a); err != nil {
		s.problem(w, r, err)
		return
	}
	if edit != nil {
		edit(&d)
	}
	s.render(w, r, status, "app.html", d)
}

func (s *site) handleEditApp(w http.ResponseWriter, r *http.Request) {
	a, t, err := s.appAndTeam(r)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "app_form.html", appFormData{Team: t, App: &a, Form: appForm{a.Name, a.Description, a.Homepage}})
}

func (s *site) handleUpdateApp(w http.ResponseWriter, r *http.Request) {
	form, problem := readAppForm(r.PostForm)
	if problem != "" {
		a, t, err := s.appAndTeam(r)
		if err != nil {
			s.problem(w, r, err)
			return
		}
		s.render(w, r, http.StatusUnprocessableEntity, "app_form.html", appFormData{Team: t, App: &a, Form: form, Problem: problem})
		return
	}
	id := r.PathValue("app")
	if err := s.store.updateApp(r.Context(), who(r).AccountID, id, form); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/apps/"+id, "app-updated")
}

func (s *site) handleDeleteApp(w http.ResponseWriter, r *http.Request) {
	a, _, err := s.appAndTeam(r)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	if typed, ok := confirmed(r, a.Name); !ok {
		s.appPage(w, r, http.StatusUnprocessableEntity, func(d *appData) {
			d.Delete = nameForm{typed, "That is not the name of the app, so nothing was deleted."}
		})
		return
	}
	if err := s.store.deleteApp(r.Context(), who(r).AccountID, a.ID); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/teams/"+a.TeamID, "app-deleted")
}

// secretMade is the one page that shows a secret.
type secretMade struct {
	App         app
	Environment apiaccess.Environment
	ClientID    string
	Secret      string
}

func (s *site) handleCreateSecret(w http.ResponseWriter, r *http.Request) {
	a, _, err := s.appAndTeam(r)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	// The store knows no other environment than its own, and says so.
	env := apiaccess.Environment(r.PostForm.Get("environment"))
	clientID, raw, err := s.store.createSecret(r.Context(), who(r).AccountID, a.ID, env)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "secret_made.html", secretMade{App: a, Environment: env, ClientID: clientID, Secret: raw})
}

func (s *site) handleDeleteSecret(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("app")
	if err := s.store.deleteSecret(r.Context(), who(r).AccountID, id, r.PathValue("secret")); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/apps/"+id, "secret-deleted")
}
