package account

import (
	"crypto/rand"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestGuessable(t *testing.T) {
	known := []string{"john.smith", "john", "smith", "Zez_ima", "goldmine"}
	for name, passwords := range map[string]string{
		"common words":         "password iloveyou sunshine princess football superman starwars computer michelle",
		"decorated":            "password1 Password1! PASSWORD123 123password !!welcome!! dragon99 Hunter22! jordan23 monkey_1 trustno1",
		"signs for letters":    "p@ssw0rd passw0rd P4$$w0rd! l3tme1n!! we1come1 $unshine sup3rman 1loveyou",
		"signs inside":         "let-me-in i.love.you pass_word1 rune-scape",
		"runs":                 "12345678 123456789012 87654321 qwertyuiop asdfghjk qwerty123 1qaz2wsx zaq12wsx 1q2w3e4r abcd1234 abc12345 1234qwer !@#$%^&* 123qwe!@# 147258369 1234-5678",
		"a run and decoration": "qwerty!1 asdf8371 abcdef00",
		"repeats":              "aaaaaaaa 11111111 abababab 12121212 aaaabbbb x7!qx7!q abbaabab 11221211 19871987 test1234test1234 dragondragon",
		"the game":             "runescape1 Zamorak666 varrock99 saradomin! partyhat1",
		"the address":          "johnsmith john.smith1 smith1987 John2024! sm1th!!99",
		"a character":          "zezima99 zez_ima12 Zez-ima!",
		"the site":             "goldmine G0ldm1ne! goldmine2026",
	} {
		for p := range strings.FieldsSeq(passwords) {
			if !guessable(p, known...) {
				t.Errorf("%s: %q passes", name, p)
			}
		}
	}
	for p := range strings.FieldsSeq(`
		Correct-Horse-9 lamp.otter.fence teaspoon-gravel moss7kettle vQ8#tzL2 xk29vmpq
		exactly-twenty-chs20 blue-tractor-soup 7x!Rk2_pQz dragon-teapot monkeywrench44
		johnsmithereens goldminerspick 83kd02mf passworthy-tale`) {
		if guessable(p, known...) {
			t.Errorf("%q is refused", p)
		}
	}
	// A word a guesser knows is only that: known for this account.
	if guessable("goldmine2026") {
		t.Error("the site's name is refused where it is not the site's name")
	}
	// Words of one or two letters are not compared: they are what is left
	// of good passwords too.
	if !guessable("bob73910", "bob") {
		t.Error("a short name with digits behind it passes")
	}
	if guessable("al-739201", "al", "a", "") {
		t.Error("a two-letter name refuses a password that holds it")
	}
	if guessable("") {
		t.Error("the empty password is for the length check")
	}
}

// Passwords nobody would guess are practically never refused: what a
// password manager makes up has to be accepted at the first try.
func TestGuessable_LeavesRandomPasswordsAlone(t *testing.T) {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_!."
	refused, buf := 0, make([]byte, 12)
	const n = 20000
	for range n {
		rand.Read(buf)
		for i, b := range buf {
			buf[i] = letters[int(b)%len(letters)]
		}
		if guessable(string(buf), "john.smith", "zezima") {
			refused++
		}
	}
	if refused > n/2000 {
		t.Errorf("%d of %d random passwords refused", refused, n)
	}
}

const guessableMsg = "one of the first somebody would try"

// Every form a password is chosen in refuses the ones a guesser would try,
// the words known of this very account included.
func TestGuessablePassword_Register(t *testing.T) {
	p, s := newTestPortal(t)
	srv, c := portalClient(t, p)
	for _, pw := range []string{"Password1!", "peterpan99", "Portal2026"} { // the address, the site
		resp := postForm(t, c, srv.URL+"/register", url.Values{"email": {"peter.pan@example.com"}, "password": {pw}, "password2": {pw}})
		if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, guessableMsg) {
			t.Errorf("%q: %d %q", pw, resp.StatusCode, body)
		}
	}
	if _, err := s.AccountByEmail(t.Context(), "peter.pan@example.com"); err == nil {
		t.Fatal("an account was made with a refused password")
	}
}

func TestGuessablePassword_Settings(t *testing.T) {
	_, s, srv, c, id, _ := authedPortal(t)
	if _, err := s.CreateCharacter(t.Context(), id, "cool_dude", 5); err != nil {
		t.Fatal(err)
	}
	change := func(pw string) *http.Response {
		return postForm(t, c, srv.URL+"/settings/password", url.Values{"current": {"hunter22!"}, "password": {pw}, "password2": {pw}})
	}
	for _, pw := range []string{"qwerty123", "CoolDude77"} { // a character of the account
		resp := change(pw)
		if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, guessableMsg) {
			t.Errorf("%q: %d %q", pw, resp.StatusCode, body)
		}
	}
	acct, _ := s.AccountByID(t.Context(), id)
	if ok, _ := VerifyPassword("hunter22!", acct.PasswordHash); !ok {
		t.Fatal("the password was replaced by a refused one")
	}
	// The one it had is itself a password that is refused now. It keeps
	// working until its owner changes it.
	resp := change("goodpass33!")
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("changing away from an old weak password: %d", resp.StatusCode)
	}
}

func TestGuessablePassword_Reset(t *testing.T) {
	p, s := newTestPortal(t)
	srv, c := portalClient(t, p)
	id := seedVerifiedAccountWithCharacter(t, s, "peter.pan@example.com", "cool_dude")
	raw, _ := NewRawToken()
	if err := s.CreateToken(t.Context(), id, TokenPurposeResetPassword, HashToken(raw), time.Hour); err != nil {
		t.Fatal(err)
	}
	reset := func(token, pw string) *http.Response {
		return postForm(t, c, srv.URL+"/reset-password", url.Values{"token": {token}, "password": {pw}, "password2": {pw}})
	}
	for _, pw := range []string{"letmein1!", "peterpan99", "CoolDude77"} {
		resp := reset(raw, pw)
		if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, guessableMsg) {
			t.Errorf("%q: %d %q", pw, resp.StatusCode, body)
		}
	}
	// A link that is nobody's says so, and says nothing about any account.
	resp := reset("not-a-token", "CoolDude77")
	if body := readBody(t, resp); !strings.Contains(body, "invalid or expired") {
		t.Errorf("unknown link: %q", body)
	}
	// The refusals have not used the link up.
	resp = reset(raw, "goodpass33!")
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("reset after refused passwords: %d", resp.StatusCode)
	}
}
