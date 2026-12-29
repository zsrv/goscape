package webhook

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// From the tests of the standard's own library for Go, and from its text about
// endpoint verification.
const (
	standardSecret    = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
	standardChallenge = "0njH7N3kV5eXPB+/eh+eoA2Ahvz2JgNp0iC/BLOl6yM="
	standardAnswer    = "v1,2WoO4Z1kjgoudcvk4PX/8LDD6FNJDEUHMtYqZpNx/FA="
)

func TestSign_AsTheStandardHasIt(t *testing.T) {
	id, at, body := "msg_p5jXN8AQM9LWM0D4loKWxJek", time.Unix(1614265330, 0), []byte(`{"test": 2432232314}`)
	const want = "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="
	got, err := Sign([]string{standardSecret}, id, at, body)
	if err != nil || got != want {
		t.Errorf("got %q (%v), want %q", got, err, want)
	}
	other := NewSecret()
	alone, err := Sign([]string{other}, id, at, body)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Sign([]string{other, standardSecret}, id, at, body); err != nil || got != alone+" "+want {
		t.Errorf("with two secrets: got %q (%v), want %q", got, err, alone+" "+want)
	}
}

func TestAnswer_AsTheStandardHasIt(t *testing.T) {
	if got, err := Answer(standardSecret, standardChallenge); err != nil || got != standardAnswer {
		t.Errorf("got %q (%v), want %q", got, err, standardAnswer)
	}
}

func TestNewSecret(t *testing.T) {
	a, b := NewSecret(), NewSecret()
	raw, ok := strings.CutPrefix(a, "whsec_")
	k, err := base64.StdEncoding.DecodeString(raw)
	if !ok || err != nil || len(k) != 32 || a == b {
		t.Errorf("%q and %q: %d bytes (%v)", a, b, len(k), err)
	}
}

// What is no secret is an error that does not repeat it.
func TestSign_NoSecret(t *testing.T) {
	for _, bad := range []string{"", "whsec_", "whsec_?half-a-secret"} {
		for what, f := range map[string]func() (string, error){
			"sign":   func() (string, error) { return Sign([]string{bad}, "x", time.Now(), nil) },
			"answer": func() (string, error) { return Answer(bad, "x") },
		} {
			got, err := f()
			if err == nil || got != "" || strings.Contains(err.Error(), "half") {
				t.Errorf("%s with %q: %q, %v", what, bad, got, err)
			}
		}
	}
}
