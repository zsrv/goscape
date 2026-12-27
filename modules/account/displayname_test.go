package account

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The name an account goes by is one of its characters' and nobody else's.
func TestDisplayName(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	ctx := t.Context()
	pick := func(v string) string {
		t.Helper()
		resp := postForm(t, client, srv.URL+"/settings/name", url.Values{"csrf": {csrfToken(raw)}, "name": {v}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("picking %q: %d", v, resp.StatusCode)
		}
		return readBody(t, resp)
	}
	settings := func() string {
		t.Helper()
		resp, err := client.Get(srv.URL + "/settings/password")
		if err != nil {
			t.Fatal(err)
		}
		return readBody(t, resp)
	}
	apiName := func() string {
		t.Helper()
		_, out, _ := getSession(t, client, srv.URL, nil)
		return out.Account.DisplayName
	}

	if body := settings(); !strings.Contains(body, "You have no characters yet") || strings.Contains(body, `action="/settings/name"`) {
		t.Fatalf("without characters: %q", body)
	}
	var ids []int64
	for _, name := range []string{"mod_ash", "zezima"} {
		ch, err := s.CreateCharacter(ctx, id, name, 5)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, ch.ID)
	}
	other := seedVerifiedAccountWithCharacter(t, s, "other@example.com", "bob")
	theirs, err := s.CharactersByAccount(ctx, other)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.DisplayName(ctx, id); err != ErrNotFound {
		t.Fatalf("a name nobody picked: %v", err)
	}
	if got := apiName(); got != "" {
		t.Fatalf("the session call names %q before anything was picked", got)
	}
	opt := func(i int, name, selected string) string {
		return `<option value="` + strconv.FormatInt(ids[i], 10) + `"` + selected + `>` + name + `</option>`
	}
	if body := settings(); !strings.Contains(body, "You have not picked one yet") || !strings.Contains(body, opt(0, "Mod Ash", " selected")) || !strings.Contains(body, opt(1, "Zezima", "")) {
		t.Fatalf("the list: %q", body)
	}

	pick(strconv.FormatInt(ids[1], 10))
	if got := apiName(); got != "Zezima" {
		t.Errorf("after picking: %q", got)
	}
	if body := settings(); !strings.Contains(body, opt(1, "Zezima", " selected")) || strings.Contains(body, opt(0, "Mod Ash", " selected")) {
		t.Errorf("the list after picking: %q", body)
	}
	pick(strconv.FormatInt(ids[1], 10)) // the same again changes nothing
	if a := auditActions(t, s, "account.display_name"); len(a) != 1 {
		t.Errorf("audit: %+v", a)
	}

	// Somebody else's character, one there is not, and no number at all.
	for _, v := range []string{strconv.FormatInt(theirs[0].ID, 10), "999999", "", "zezima"} {
		if body := pick(v); !strings.Contains(body, "pick one of your characters") {
			t.Errorf("name=%q: %q", v, body)
		}
		if got := apiName(); got != "Zezima" {
			t.Errorf("name=%q changed the name to %q", v, got)
		}
	}
	if err := s.SetDisplayName(ctx, id, theirs[0].ID, time.Now()); err != ErrNotFound {
		t.Errorf("somebody else's character: %v", err)
	}
	pick(strconv.FormatInt(ids[0], 10))
	if got := apiName(); got != "Mod Ash" {
		t.Errorf("after picking again: %q", got)
	}
	_ = p
}
