package portallogin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func ask(t *testing.T, reply, cookie string) (*Session, error) {
	t.Helper()
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Cookie"); r.URL.Path != "/api/v1/session" || got != "goscape_session=good" {
			t.Errorf("the portal was asked for %s with the cookies %q", r.URL.Path, got)
		}
		if reply == "" {
			http.Error(w, "x", http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, reply)
	}))
	defer portal.Close()
	c := New(Config{URL: "https://account.example.test", InternalURL: portal.URL})
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Cookie", cookie)
	return c.Session(r)
}

func TestSession(t *testing.T) {
	const reply = `{"authenticated":true,"csrfToken":"tok","account":{"id":7,"emailVerified":true,"displayName":"Zezima","twoFactor":true,"twoFactorMethod":"%s"},"characters":[{"name":"zezima"},{"name":"second_one"}]}`
	want := Session{AccountID: 7, EmailVerified: true, DisplayName: "Zezima", TwoFactorApp: true, Characters: []string{"zezima", "second_one"}, CSRF: "tok"}
	got, err := ask(t, fmt.Sprintf(reply, "App"), "a=b; goscape_session=good; c=d")
	if err != nil || got == nil || !reflect.DeepEqual(*got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
	// Only the app counts, and a method that came later does not.
	for _, method := range []string{"Mail", "None", "", "Pigeon"} {
		if got, err := ask(t, fmt.Sprintf(reply, method), "goscape_session=good"); err != nil || got == nil || got.TwoFactorApp {
			t.Errorf("%q: %+v, %v", method, got, err)
		}
	}
	// Nobody is not an error, and a portal that cannot say is one.
	if got, err := ask(t, `{"authenticated":false,"account":null}`, "goscape_session=good"); got != nil || err != nil {
		t.Errorf("nobody: %+v, %v", got, err)
	}
	if got, err := ask(t, "", "goscape_session=good"); got != nil || err == nil || strings.Contains(err.Error(), "good") {
		t.Errorf("a portal that fails: %+v, %v", got, err)
	}
	for _, c := range []*Client{nil, New(Config{URL: "http://127.0.0.1:1"})} {
		if got, err := c.Session(httptest.NewRequest(http.MethodGet, "/", nil)); got != nil || err != nil {
			t.Errorf("a visitor without the cookie: %+v, %v", got, err)
		}
	}
}
