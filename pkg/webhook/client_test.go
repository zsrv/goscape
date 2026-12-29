package webhook

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"
)

var loopback = prefixes("127.0.0.0/8", "::1/128")

// receiver is somebody's server, with a certificate that is trusted by the
// client that comes with it.
func receiver(t *testing.T, h http.HandlerFunc) (*httptest.Server, *Client) {
	t.Helper()
	s := httptest.NewUnstartedServer(h)
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.StartTLS()
	t.Cleanup(s.Close)
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	return s, NewClient(loopback, roots)
}

func failure(t *testing.T, err error) *Failure {
	t.Helper()
	f, ok := errors.AsType[*Failure](err)
	if !ok {
		t.Fatalf("not a failure: %v", err)
	}
	return f
}

func TestSend(t *testing.T) {
	var got *http.Request
	var body string
	s, c := receiver(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got, body = r, string(b)
		w.WriteHeader(http.StatusNoContent)
	})
	before := time.Now().Unix()
	if err := c.Send(t.Context(), Target{s.URL + "/hook?a=b", []string{standardSecret}}, "the-id", []byte(`{"events":[]}`)); err != nil {
		t.Fatal(err)
	}
	h := got.Header
	if got.Method != "POST" || got.RequestURI != "/hook?a=b" || body != `{"events":[]}` || h.Get("Content-Type") != "application/json" ||
		h.Get("User-Agent") != "goscape-webhooks" || h.Get("webhook-id") != "the-id" || h.Values("webhook-challenge") != nil {
		t.Errorf("%s %s %s: %v", got.Method, got.RequestURI, body, h)
	}
	at, err := strconv.ParseInt(h.Get("webhook-timestamp"), 10, 64)
	if err != nil || at < before || at > time.Now().Unix() {
		t.Errorf("sent at %q", h.Get("webhook-timestamp"))
	}
	if want, _ := Sign([]string{standardSecret}, "the-id", time.Unix(at, 0), []byte(body)); h.Get("webhook-signature") != want {
		t.Errorf("signature %q, want %q", h.Get("webhook-signature"), want)
	}
}

func TestSend_Answers(t *testing.T) {
	for _, tt := range []struct {
		status int
		retry  string
		want   string // "" for none
		gone   bool
		after  time.Duration
	}{
		{status: 200}, {status: 202}, {status: 204}, {status: 299},
		{status: 301, want: "a redirect (status 301)"},
		{status: 307, want: "a redirect (status 307)"},
		{status: 304, want: "a redirect"},
		{status: 400, want: "status 400"},
		{status: 404, want: "status 404"},
		{status: 410, want: "status 410", gone: true},
		{status: 429, retry: "120", want: "status 429", after: 2 * time.Minute},
		{status: 503, retry: "soon", want: "status 503"},
		{status: 503, retry: "-5", want: "status 503"},
		{status: 500, retry: "99999999999", want: "status 500"},
	} {
		t.Run(fmt.Sprint(tt.status, tt.retry), func(t *testing.T) {
			asked := 0
			s, c := receiver(t, func(w http.ResponseWriter, r *http.Request) {
				asked++
				w.Header().Set("Location", "/elsewhere")
				if tt.retry != "" {
					w.Header().Set("Retry-After", tt.retry)
				}
				w.WriteHeader(tt.status)
			})
			err := c.Send(t.Context(), Target{s.URL, []string{standardSecret}}, "x", nil)
			if asked != 1 {
				t.Errorf("asked %d times", asked)
			}
			if tt.want == "" {
				if err != nil {
					t.Error(err)
				}
				return
			}
			if f := failure(t, err); !strings.Contains(f.Text, tt.want) || f.Gone != tt.gone || (tt.after != 0 && f.RetryAfter != tt.after) || f.RetryAfter < 0 {
				t.Errorf("%+v", f)
			}
		})
	}
}

func TestRetryAfter_ATime(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	c := &Client{now: func() time.Time { return now }}
	for raw, want := range map[string]time.Duration{
		"Tue, 29 Dec 2026 12:01:30 GMT": 90 * time.Second,
		"Tue, 29 Dec 2026 11:00:00 GMT": 0,
		"":                              0,
	} {
		if got := c.retryAfter(raw); got != want {
			t.Errorf("%q: %v", raw, got)
		}
	}
}

// What can go wrong before there is an answer, in words that say nothing of
// the network here.
func TestSend_NoAnswer(t *testing.T) {
	ok := func(http.ResponseWriter, *http.Request) {}
	s, trusting := receiver(t, ok)
	plain := httptest.NewServer(http.HandlerFunc(ok))
	t.Cleanup(plain.Close)
	broken, brokenClient := receiver(t, func(w http.ResponseWriter, _ *http.Request) { panic(http.ErrAbortHandler) })
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "https://" + l.Addr().String()
	l.Close()
	slow, slowClient := receiver(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	slowClient.http.Timeout = 100 * time.Millisecond

	for name, tt := range map[string]struct {
		client *Client
		url    string
		want   string
	}{
		"inside":           {NewClient(nil, nil), s.URL, "does not lead to an address on the public internet"},
		"inside, by name":  {NewClient(nil, nil), strings.Replace(s.URL, "127.0.0.1", "localhost", 1), "does not lead to an address on the public internet"},
		"inside, elsewise": {NewClient([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}, nil), s.URL, "does not lead to an address on the public internet"},
		"not trusted":      {NewClient(loopback, x509.NewCertPool()), s.URL, "certificate"},
		"another's":        {trusting, strings.Replace(s.URL, "127.0.0.1", "localhost", 1), "certificate"},
		"no TLS":           {trusting, strings.Replace(plain.URL, "http:", "https:", 1), "does not speak HTTPS"},
		"breaks off":       {brokenClient, broken.URL, "could not be made, or broke off"},
		"nobody there":     {trusting, closed, "could not be made, or broke off"},
		"too slow":         {slowClient, slow.URL, "did not answer in time"},
	} {
		t.Run(name, func(t *testing.T) {
			f := failure(t, tt.client.Send(t.Context(), Target{tt.url, []string{standardSecret}}, "x", nil))
			if !strings.Contains(f.Text, tt.want) || strings.Contains(f.Text, "127.0") || f.Gone || f.RetryAfter != 0 {
				t.Errorf("%+v", f)
			}
			if f.cause == nil || !strings.Contains(f.Error(), f.cause.Error()) {
				t.Errorf("the log does not learn why: %v", f)
			}
		})
	}
}

func TestWords_Names(t *testing.T) {
	inside := words(&net.OpError{Op: "dial", Err: errNotPublic})
	if nowhere := words(&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "db.internal", Server: "10.0.0.53:53", IsNotFound: true}}); nowhere != inside {
		t.Errorf("%q tells a name inside from one that is not there: %q", inside, nowhere)
	}
	if got := words(&net.DNSError{Err: "server misbehaving", Name: "x", Server: "10.0.0.53:53", IsTemporary: true}); got != "Its name could not be looked up." {
		t.Error(got)
	}
}

// When whoever sends is stopped, that is nobody's failure.
func TestSend_Stopped(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	s, c := receiver(t, func(_ http.ResponseWriter, r *http.Request) {
		stop()
		<-r.Context().Done()
	})
	err := c.Send(ctx, Target{s.URL, []string{standardSecret}}, "x", nil)
	if _, failed := errors.AsType[*Failure](err); failed || !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

// An answer that does not end holds nobody up for longer than a request takes,
// and a long one is not read.
func TestSend_LongAnswer(t *testing.T) {
	s, c := receiver(t, func(w http.ResponseWriter, r *http.Request) {
		for r.Context().Err() == nil {
			if _, err := w.Write(make([]byte, 32<<10)); err != nil {
				return
			}
		}
	})
	c.http.Timeout = 2 * time.Second
	began := time.Now()
	if err := c.Send(t.Context(), Target{s.URL, []string{standardSecret}}, "x", nil); err != nil || time.Since(began) > time.Second {
		t.Errorf("after %v: %v", time.Since(began), err)
	}
}

// What a proxy connects to is out of sight here, and a request that takes for
// ever takes somebody else's place.
func TestNewClient(t *testing.T) {
	c := NewClient(nil, nil)
	if c.http.Timeout != Within || c.http.Transport.(*http.Transport).Proxy != nil {
		t.Errorf("%+v", c.http)
	}
}

func TestCheck(t *testing.T) {
	old, stranger := NewSecret(), NewSecret()
	answerWith := func(secret string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			a, _ := Answer(secret, r.Header.Get("webhook-challenge"))
			w.Header().Set("webhook-challenge-response", a)
		}
	}
	var challenges []string
	for name, tt := range map[string]struct {
		h    http.HandlerFunc
		want string
	}{
		"the secret":     {answerWith(standardSecret), ""},
		"the old secret": {answerWith(old), ""},
		"another secret": {answerWith(stranger), "does not fit the secret"},
		"no answer":      {func(http.ResponseWriter, *http.Request) {}, "without the header webhook-challenge-response"},
		"sent back": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("webhook-challenge-response", r.Header.Get("webhook-challenge"))
		}, "does not fit the secret"},
		"the signature": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("webhook-challenge-response", r.Header.Get("webhook-signature"))
		}, "does not fit the secret"},
		"right, and an error": {func(w http.ResponseWriter, r *http.Request) {
			answerWith(standardSecret)(w, r)
			w.WriteHeader(http.StatusInternalServerError)
		}, "status 500"},
	} {
		t.Run(name, func(t *testing.T) {
			s, c := receiver(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("webhook-id") != "x" || r.Header.Get("webhook-signature") == "" {
					t.Error("the check is not signed")
				}
				challenges = append(challenges, r.Header.Get("webhook-challenge"))
				tt.h(w, r)
			})
			err := c.Check(t.Context(), Target{s.URL, []string{standardSecret, old}}, "x", []byte(`{}`))
			if tt.want == "" {
				if err != nil {
					t.Error(err)
				}
				return
			}
			if f := failure(t, err); !strings.Contains(f.Text, tt.want) {
				t.Error(f)
			}
		})
	}
	for i, c := range challenges {
		if len(c) != 44 || strings.Contains(strings.Join(challenges[:i], " "), c) {
			t.Errorf("challenges %q", challenges)
		}
	}
}
