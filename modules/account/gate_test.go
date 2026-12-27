package account

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestDisposable(t *testing.T) {
	c := DisposableEmailConfig{Extra: []string{"trash.example"}, Allow: []string{"0-mail.com", "good.trash.example"}}
	for email, want := range map[string]bool{
		"x@gmail.com":                     false,
		"x@example.com":                   false,
		"x@mailinator.com":                true,
		"X@Mailinator.COM ":               true,
		"x@deep.below.mailinator.com":     true,
		"x@only-ends-like-mailinator.com": false,
		"x@trash.example":                 true,
		"x@a.trash.example":               true,
		"x@good.trash.example":            false,
		"x@0-mail.com":                    false, // on the built-in list, taken off it here
		"nonsense":                        false,
		"x@com":                           false,
	} {
		if got := c.disposable(email); got != want {
			t.Errorf("disposable(%q) = %v, want %v", email, got, want)
		}
	}
	if n := len(disposableDomains()); n < 10000 {
		t.Errorf("the built-in list has %d entries", n)
	}
	for d := range disposableDomains() {
		if (DisposableEmailConfig{Extra: []string{d}}).validate() != nil || !strings.Contains(d, ".") {
			t.Errorf("built-in entry %q is not a bare domain", d)
		}
	}
}

func TestMailboxOf(t *testing.T) {
	for email, want := range map[string]string{
		"bob@example.com":     "bob@example.com",
		"Bob+two@Example.com": "bob@example.com",
		"b.o.b@example.com":   "b.o.b@example.com", // dots count everywhere but at Gmail
		"b.o.b+x+y@gmail.com": "bob@gmail.com",
		"bob@googlemail.com":  "bob@gmail.com",
		"+tag@example.com":    "+tag@example.com",
		"...@gmail.com":       "...@gmail.com",
	} {
		if got := mailboxOf(email); got != want {
			t.Errorf("mailboxOf(%q) = %q, want %q", email, got, want)
		}
	}
}

// A verified address is enough to create characters: no Discord, no admin.
// One mailbox vouches for one account, a throwaway one for none.
func TestCreationGate_Email(t *testing.T) {
	p, s := newTestPortal(t)
	ctx := t.Context()
	p.cfg.Providers.Discord = DiscordConfig{ClientID: "x", ClientSecret: "y"}
	p.disc = newDiscordClient(p.cfg.Providers.Discord)
	srv, client := portalClient(t, p)
	u, _ := url.Parse(srv.URL)
	as := func(email string, verified bool) (int64, *http.Cookie) {
		t.Helper()
		id, cookie := loginTestAccount(t, p, s, email)
		if verified {
			if err := s.SetEmailVerified(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
		client.Jar.SetCookies(u, []*http.Cookie{cookie})
		return id, cookie
	}
	create := func(c *http.Cookie, name string) (int, string) {
		t.Helper()
		resp := postForm(t, client, srv.URL+"/characters/new", url.Values{"name": {name}, "csrf": {csrfToken(c.Value)}})
		return resp.StatusCode, readBody(t, resp)
	}
	refused := func(email string, verified bool, name string, says ...string) {
		t.Helper()
		id, c := as(email, verified)
		code, body := create(c, name)
		resp, err := client.Get(srv.URL + "/dashboard")
		if err != nil {
			t.Fatal(err)
		}
		dash := readBody(t, resp)
		for _, want := range says {
			if code != http.StatusOK || !strings.Contains(body, want) || !strings.Contains(dash, want) {
				t.Errorf("%s: %d, want both pages to say %q\nform: %s\ndashboard: %s", email, code, want, body, dash)
			}
		}
		if strings.Contains(dash, `href="/characters/new"`) {
			t.Errorf("%s: the dashboard offers a character", email)
		}
		if chars, _ := s.CharactersByAccount(ctx, id); len(chars) != 0 {
			t.Errorf("%s: got %+v", email, chars)
		}
	}

	refused("new@example.com", false, "newone", "verify your email address")

	bob, c := as("bob@example.com", true)
	for _, name := range []string{"bob", "bob_two"} {
		if code, body := create(c, name); code != http.StatusFound {
			t.Fatalf("%s: %d %s", name, code, body)
		}
	}
	refused("bob+more@example.com", true, "bob_three", "already belongs to another account", "link a Discord account", "ask an admin")
	refused("x@mailinator.com", true, "tempy", "throwaway", "change it under Settings", "link a Discord account")

	// Discord vouches where the address does not.
	id, c := as("y@mailinator.com", true)
	if err := s.LinkIdentity(ctx, id, "discord", "D1", "why"); err != nil {
		t.Fatal(err)
	}
	if code, body := create(c, "linked"); code != http.StatusFound {
		t.Errorf("with a linked Discord account: %d %s", code, body)
	}
	if owner, err := s.MailboxOwner(ctx, "y@mailinator.com"); owner != 0 || err != nil {
		t.Errorf("a mailbox that was not asked to vouch: %d %v", owner, err)
	}

	// A mailbox stays used after the address was changed.
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(`UPDATE portal_account SET email = 'bob@elsewhere.example' WHERE id = ?`), bob); err != nil {
		t.Fatal(err)
	}
	refused("bob@example.com", true, "bob_four", "already belongs to another account")

	// Two accounts of one mailbox at once: one of them gets it.
	if ok, err := s.ClaimMailbox(ctx, id, "bob@example.com", time.Now()); ok || err != nil {
		t.Errorf("claiming a claimed mailbox: %v %v", ok, err)
	}
	if ok, err := s.ClaimMailbox(ctx, bob, "bob@example.com", time.Now()); !ok || err != nil {
		t.Errorf("claiming one's own again: %v %v", ok, err)
	}

	// Without the provider the address vouches for nobody.
	p.cfg.Gate.Providers = nil
	refused("carl@example.com", true, "carl", "not eligible", "ask an admin")
}
