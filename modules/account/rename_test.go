package account

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/charname"
	"github.com/zsrv/goscape/pkg/feed"
)

const day = 24 * time.Hour

// An owner renames a character, and what the portal has about it goes along.
func TestRename(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	p.cfg.Rename.ByOwner = true
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	p.now = func() time.Time { return now }
	mails := p.mailer.(*recordingMailer)
	if err := feed.Serving(ctx, s.db, now); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	add := func(account int64, name string) int64 {
		t.Helper()
		ch, err := s.CreateCharacter(ctx, account, name, 9)
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = strconv.FormatInt(ch.ID, 10)
		return ch.GameAccountID
	}
	zezima := add(id, "zezima")
	for _, name := range []string{"mod_ash", "banned", "muted", "playing"} {
		add(id, name)
	}
	other := seedVerifiedAccountWithCharacter(t, s, "other@example.com", "bob")
	theirs, err := s.CharactersByAccount(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, s.db.Rebind(q), args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE account SET staff_mod_level = 1 WHERE username = 'mod_ash'`)
	exec(`UPDATE account SET banned_until = ? WHERE username = 'banned'`, now.Add(time.Hour))
	exec(`UPDATE account SET muted_until = ? WHERE username = 'muted'`, now.Add(time.Hour))
	exec(`INSERT INTO account_login (account_id, profile, node_id, logged_in) SELECT id, 'main', 1, 1 FROM account WHERE username = 'playing'`)
	if err := s.AppendAudit(ctx, 0, "character.ban", "character:zezima", "in game, staff=mod1"); err != nil {
		t.Fatal(err)
	}

	post := func(character, name, password string) string {
		t.Helper()
		resp := postForm(t, client, srv.URL+"/settings/rename", url.Values{"csrf": {csrfToken(raw)}, "character": {character}, "name": {name}, "current": {password}})
		body := readBody(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s to %s: %d %s", character, name, resp.StatusCode, body)
		}
		return body
	}
	get := func(path string) string {
		t.Helper()
		resp, err := client.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		return readBody(t, resp)
	}
	names := func() string {
		t.Helper()
		chars, err := s.CharactersByAccount(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range chars {
			var game string
			if err := s.db.QueryRowContext(ctx, s.db.Rebind(`SELECT username FROM account WHERE id = ?`), c.GameAccountID).Scan(&game); err != nil || game != c.Username {
				t.Errorf("the portal says %q and the game %q, %v", c.Username, game, err)
			}
			out = append(out, c.Username)
		}
		return strings.Join(out, " ")
	}
	const before = "zezima mod_ash banned muted playing"

	body := get("/settings/password")
	for _, want := range []string{
		`<option value="` + ids["zezima"] + `">Zezima</option>`, "again after 28 days", "old one for 90 days",
		"<strong>Mod Ash</strong> cannot be renamed now: a staff character is renamed by an administrator.",
		"<strong>Banned</strong> cannot be renamed now: it keeps its name while it is banned or muted.",
		"<strong>Muted</strong> cannot be renamed now: it keeps its name while it is banned or muted.",
		"<strong>Playing</strong> cannot be renamed now: it is in the game: log out there first.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the settings page does not say %q", want)
		}
	}
	if !strings.Contains(get("/dashboard"), `href="/settings/password#rename"`) {
		t.Error("the dashboard does not lead there")
	}

	for _, c := range []struct{ character, name, password, want string }{
		{ids["zezima"], "bob", "hunter22!", "that name is already taken"},
		{ids["zezima"], "zezima", "hunter22!", "that is its name already"},
		{ids["zezima"], "not.a.name", "hunter22!", "may only contain letters"},
		{ids["zezima"], "", "hunter22!", "1-12 characters"},
		{ids["zezima"], "alice", "wrong", "wrong"},
		{ids["zezima"], "alice", "", "current password"},
		{ids["mod_ash"], "alice", "hunter22!", "renamed by an administrator"},
		{ids["banned"], "alice", "hunter22!", "while it is banned or muted"},
		{ids["muted"], "alice", "hunter22!", "while it is banned or muted"},
		{ids["playing"], "alice", "hunter22!", "log out there first"},
		{strconv.FormatInt(theirs[0].ID, 10), "alice", "hunter22!", "pick one of your characters"},
		{"", "alice", "hunter22!", "pick one of your characters"},
	} {
		body := post(c.character, c.name, c.password)
		_, body, _ = strings.Cut(body, `class="flash error"`)
		body, _, _ = strings.Cut(body, "</p>")
		if !strings.Contains(body, c.want) {
			t.Errorf("%s to %q: %q, want %q", c.character, c.name, body, c.want)
		}
	}
	if got := names(); got != before || mails.count() != 0 {
		t.Fatalf("after nothing but refusals: %s, %d mails", got, mails.count())
	}

	if err := s.SetDisplayName(ctx, id, atoi(t, ids["zezima"]), now); err != nil {
		t.Fatal(err)
	}
	if body := post(ids["zezima"], " Alice B ", "hunter22!"); !strings.Contains(body, "Zezima is called Alice B from now on. Log in to the game with that name.") {
		t.Errorf("renamed: %s", body)
	}
	if got := names(); got != "alice_b mod_ash banned muted playing" {
		t.Fatalf("after renaming: %s", got)
	}
	p.mailWG.Wait()
	if m := mails.last(t); mails.count() != 1 || m.To != "a@example.com" || !strings.Contains(m.Body, "Your character Zezima is called Alice B from now on. Log in to the game with that name.") || !strings.Contains(m.Body, "/forgot-password") {
		t.Errorf("mail: %+v", mails.all())
	}
	if d, err := s.DisplayName(ctx, id); err != nil || d.Username != "alice_b" {
		t.Errorf("the name the account goes by: %+v, %v", d, err)
	}
	if a := auditActions(t, s, "character.rename"); len(a) != 1 || !strings.HasPrefix(a[0].Details, "zezima to alice_b, ip=") || a[0].Target != accountTarget(id) {
		t.Errorf("audit: %+v", a)
	}
	if a, err := s.RecentAudit(ctx, 9, "character:alice_b"); err != nil || len(a) != 1 {
		t.Errorf("the ban that is on record: %+v, %v", a, err)
	}
	if page, err := feed.Read(ctx, s.db, now, 0, feed.Filter{}, 9); err != nil || len(page.Events) != 1 || page.Events[0].Type != feed.TypePlayerRenamed || *page.Events[0].Player.Name != "Alice B" {
		t.Errorf("the event feed: %+v, %v", page.Events, err)
	}
	if ch, _, err := s.CharacterWithAccount(ctx, "alice_b"); err != nil || ch.GameAccountID != zezima {
		t.Errorf("logging in with the new name: %+v, %v", ch, err)
	}
	if _, _, err := s.CharacterWithAccount(ctx, "zezima"); err != ErrNotFound {
		t.Errorf("logging in with the old name: %v", err)
	}

	// Nobody else can have the old name, and the owner has to wait.
	if _, err := s.CreateCharacter(ctx, other, "zezima", 9); err != ErrNameTaken {
		t.Errorf("a new character with the old name: %v", err)
	}
	wait := now.Add(28 * day).Format("2 January 2006")
	if body := post(ids["zezima"], "zezima", "hunter22!"); !strings.Contains(body, "cannot be renamed now: it was renamed lately, and can be again on "+wait) {
		t.Errorf("again at once: %s", body)
	}
	now = now.Add(28 * day)
	if body := post(ids["zezima"], "zezima", "hunter22!"); !strings.Contains(body, "Alice B is called Zezima from now on") {
		t.Errorf("back again: %s", body)
	}
}

// Unless the operator turns it on, an owner is not offered it, and the form
// that they would send changes nothing.
func TestRename_NotByOwnersByDefault(t *testing.T) {
	_, s, srv, client, id, raw := authedPortal(t)
	ch, err := s.CreateCharacter(t.Context(), id, "zezima", 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/settings/password", "/dashboard"} {
		resp, err := client.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		if body := strings.ToLower(readBody(t, resp)); resp.StatusCode != http.StatusOK || strings.Contains(body, "renam") {
			t.Errorf("%s speaks of it: %d %s", path, resp.StatusCode, body)
		}
	}
	resp := postForm(t, client, srv.URL+"/settings/rename", url.Values{"csrf": {csrfToken(raw)},
		"character": {strconv.FormatInt(ch.ID, 10)}, "name": {"alice"}, "current": {"hunter22!"}})
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("the form: %d", resp.StatusCode)
	}
	if chars, err := s.CharactersByAccount(t.Context(), id); err != nil || len(chars) != 1 || chars[0].Username != "zezima" {
		t.Errorf("afterwards: %+v, %v", chars, err)
	}
}

func atoi(t *testing.T, s string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// It takes the second factor of an account that has one, and a code is not
// used up by a name that is taken.
func TestRename_SecondFactor(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	p.cfg.Rename.ByOwner = true
	ch, err := s.CreateCharacter(t.Context(), id, "zezima", 5)
	if err != nil {
		t.Fatal(err)
	}
	seedVerifiedAccountWithCharacter(t, s, "other@example.com", "bob")
	enableMailStep(t, p, id)
	postForm(t, client, srv.URL+"/settings/code", url.Values{"csrf": {csrfToken(raw)}}).Body.Close()
	code := mailedCode(t, p)
	post := func(name, factor string) string {
		t.Helper()
		return readBody(t, postForm(t, client, srv.URL+"/settings/rename", url.Values{"csrf": {csrfToken(raw)},
			"character": {strconv.FormatInt(ch.ID, 10)}, "name": {name}, "current": {"hunter22!"}, "code": {factor}}))
	}
	if body := post("alice", ""); !strings.Contains(body, "that code is not right") {
		t.Errorf("without a code: %s", body)
	}
	if body := post("bob", code); !strings.Contains(body, "already taken") {
		t.Errorf("a name that is taken: %s", body)
	}
	if body := post("alice", code); !strings.Contains(body, "is called Alice from now on") {
		t.Errorf("with a code: %s", body)
	}
}

// An admin can where owners cannot, is not held to what holds for owners, and
// can take a name out of use.
func TestRename_ByAnAdmin(t *testing.T) {
	p, s, srv, client, raw := adminPortal(t)
	if p.cfg.Rename.ByOwner {
		t.Fatal("owners can rename by default")
	}
	ctx := t.Context()
	target := seedVerifiedAccountWithCharacter(t, s, "player@example.com", "rude")
	seedVerifiedAccountWithCharacter(t, s, "other@example.com", "bob")
	chars, err := s.CharactersByAccount(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(`UPDATE account SET staff_mod_level = 1, banned_until = ? WHERE username = 'rude'`), time.Now().Add(day).UTC()); err != nil {
		t.Fatal(err)
	}
	page := fmt.Sprintf("%s/admin/accounts/%d", srv.URL, target)
	post := func(name, block string) string {
		t.Helper()
		resp := postForm(t, client, page+"/rename", url.Values{"csrf": {csrfToken(raw)}, "character": {strconv.FormatInt(chars[0].ID, 10)}, "name": {name}, "block": {block}})
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("%q: %d", name, resp.StatusCode)
		}
		u, err := resp.Location()
		if err != nil {
			t.Fatal(err)
		}
		return u.Query().Get("msg")
	}
	for name, want := range map[string]string{"bob": "Not done: that name is already taken", "x.y": "Not done: character name may only contain", "rude": "Not done: that is its name already"} {
		if got := post(name, ""); !strings.HasPrefix(got, want) {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	if got := post("alice", "on"); got != "Done" {
		t.Fatal(got)
	}
	if got := post("carol", ""); got != "Done" { // at once
		t.Fatal(got)
	}
	p.mailWG.Wait()
	if m := p.mailer.(*recordingMailer).last(t); m.To != "player@example.com" || !strings.Contains(m.Body, "is called Carol from now on") || !strings.Contains(m.Body, "An administrator of this server did it") {
		t.Errorf("mail: %+v", m)
	}
	if a := auditActions(t, s, "character.rename"); len(a) != 2 || a[1].Details != "rude to alice, the old name blocked" || a[0].Details != "alice to carol" {
		t.Errorf("audit: %+v", a)
	}
	if got := post("rude", ""); !strings.Contains(got, "already taken") {
		t.Errorf("a blocked name: %q", got)
	}

	resp, err := client.Get(page)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Join(strings.Fields(readBody(t, resp)), " ")
	today := time.Now().UTC()
	for _, want := range []string{"alice until " + today.Format(time.DateOnly) + " (held until " + today.Add(90*day).Format(time.DateOnly) + ")", "rude until " + today.Format(time.DateOnly) + " (blocked)"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	// Somebody who complains knows the name it had.
	for _, q := range []string{"rude", "Alice", "carol"} {
		if found, err := s.SearchAccounts(ctx, q); err != nil || len(found) != 1 || found[0].ID != target {
			t.Errorf("search for %q: %+v, %v", q, found, err)
		}
	}
}

// Once an account is deleted, the names its characters had stay for as long
// as nobody else can have them, and no longer.
func TestFormerNamesAreForgotten(t *testing.T) {
	p, s, _, _, id, _ := authedPortal(t)
	ctx, now := t.Context(), time.Now().UTC()
	ch, err := s.CreateCharacter(ctx, id, "zezima", 5)
	if err != nil {
		t.Fatal(err)
	}
	rename := func(name string, until time.Time) {
		t.Helper()
		if _, err := s.RenameCharacter(ctx, renaming{AccountID: id, CharacterID: ch.ID, Name: name, HeldUntil: until}, now); err != nil {
			t.Fatal(err)
		}
	}
	rename("alice", now.Add(day))
	rename("carol", now.Add(3*day))
	rename("dave", time.Time{})
	left := func(at time.Time) string {
		t.Helper()
		if _, err := s.DeleteExpired(ctx, p.cfg, at); err != nil {
			t.Fatal(err)
		}
		former, err := s.FormerNames(ctx, ch.GameAccountID)
		if err != nil {
			t.Fatal(err)
		}
		var out string
		for _, f := range former {
			out += f.Name + " "
		}
		return out
	}
	if got := left(now.Add(2 * day)); got != "carol alice zezima " {
		t.Errorf("while there is an account: %q", got)
	}
	if err := s.RequestDeletion(ctx, id, now, now, true); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.DeleteAccount(ctx, id, now); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := left(now.Add(2 * day)); got != "carol alice " {
		t.Errorf("two days later: %q", got)
	}
	if got := left(now.Add(3 * day)); got != "carol " { // blocked for good
		t.Errorf("three days later: %q", got)
	}
	if _, err := s.CreateCharacter(ctx, seedVerifiedAccountWithCharacter(t, s, "other@example.com", "bob"), "carol", 5); err != ErrNameTaken {
		t.Errorf("a name that is blocked: %v", err)
	}
}

func TestRename_Races(t *testing.T) {
	_, s, _, _, id, _ := authedPortal(t)
	ctx, now := t.Context(), time.Now().UTC()
	ch, err := s.CreateCharacter(ctx, id, "zezima", 5)
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error)
	for _, name := range []string{"alice", "carol", "dave"} {
		go func() {
			_, err := s.RenameCharacter(ctx, renaming{AccountID: id, CharacterID: ch.ID, Name: name, Every: 28 * day, HeldUntil: now.Add(day)}, now)
			errs <- err
		}()
	}
	var done, wait int
	for range 3 {
		err := <-errs
		if _, ok := errors.AsType[errNotNow](err); ok {
			wait++
		} else if err == nil {
			done++
		} else {
			t.Error(err)
		}
	}
	if done != 1 || wait != 2 {
		t.Errorf("of three at once %d came through and %d were told to wait", done, wait)
	}
	if err := s.db.QueryRowContext(ctx, s.db.Rebind(`UPDATE account_login SET logged_in = 1 RETURNING 1`)).Scan(new(int)); err == nil {
		t.Error("nobody has been in the game yet")
	}
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(`INSERT INTO account_login (account_id, profile, node_id, logged_in) VALUES (?, 'main', 1, 1)`), ch.GameAccountID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameCharacter(ctx, renaming{AccountID: id, CharacterID: ch.ID, Name: "erin", HeldUntil: now.Add(day)}, now); !errors.Is(err, charname.ErrInGame) {
		t.Errorf("in the game, an admin: %v", err)
	}
}

func TestRenameConfig(t *testing.T) {
	for _, c := range []struct {
		every, hold time.Duration
		ok          bool
	}{{28 * day, 90 * day, true}, {0, day, false}, {day, day, true}, {time.Hour, day, false}, {-day, day, false}, {day, time.Hour, false}, {0, 0, false}} {
		if err := (RenameConfig{Every: c.every, Hold: c.hold}).validate(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
}
