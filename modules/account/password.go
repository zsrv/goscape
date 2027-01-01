package account

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

// SentinelGamePassword is stored in the game `account.password` column
// for rows created by portal character creation. It is not a valid
// bcrypt hash, so if a deployment is ever flipped back to
// login.auth_mode=local, bcrypt comparison always fails — portal
// characters cannot be logged into through the legacy path.
const SentinelGamePassword = "!portal-managed!"

const (
	saltLen = 16
	keyLen  = 32
)

// HashPassword derives an argon2id hash and encodes it as a PHC string:
// $argon2id$v=19$m=<KiB>,t=<time>,p=<lanes>$<b64salt>$<b64key>.
func HashPassword(password string, p Argon2Config) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("account: salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, uint32(p.Time), uint32(p.MemoryKiB), uint8(p.Parallelism), keyLen)
	b64 := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.MemoryKiB, p.Time, p.Parallelism, b64(salt), b64(key)), nil
}

// noPasswordSalt marks the hash of an account that has no password.
var noPasswordSalt = base64.RawStdEncoding.EncodeToString(make([]byte, saltLen))

// noPassword is a hash that no password matches, and that takes as long to
// find out as with any other.
func noPassword(p Argon2Config) string {
	key := make([]byte, keyLen)
	_, _ = rand.Read(key)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.MemoryKiB, p.Time, p.Parallelism, noPasswordSalt, base64.RawStdEncoding.EncodeToString(key))
}

func hasNoPassword(phc string) bool {
	return strings.Contains(phc, "$"+noPasswordSalt+"$")
}

// VerifyPassword re-derives the key with the parameters embedded in the
// PHC string and compares in constant time. A well-formed PHC string
// that doesn't match returns (false, nil); a malformed string returns
// (false, error).
func VerifyPassword(password, phc string) (bool, error) {
	parts := strings.Split(phc, "$")
	// ["", "argon2id", "v=19", "m=..,t=..,p=..", salt, key]
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, fmt.Errorf("account: malformed password hash")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, fmt.Errorf("account: unsupported argon2 version %q", parts[2])
	}
	var m, t, p int
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, fmt.Errorf("account: malformed argon2 params %q", parts[3])
	}
	if m < 1 || t < 1 || p < 1 {
		return false, fmt.Errorf("account: invalid argon2 params %q", parts[3])
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("account: malformed salt: %w", err)
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, fmt.Errorf("account: malformed key: %w", err)
	}
	got := argon2.IDKey([]byte(password), salt, uint32(t), uint32(m), uint8(p), uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// hashing bounds how many passwords are hashed at once. Each takes
// argon2.memory_kib of memory while it lasts, and anybody can ask for one by
// trying to log in: without a bound, some hundred requests at once would be
// the end of the process.
type hashing struct {
	params Argon2Config
	slots  chan struct{}
}

func newHashing(params Argon2Config) *hashing {
	return &hashing{params: params, slots: make(chan struct{}, max(1, params.MaxConcurrent))}
}

// errHashingBusy is what becomes of a password that there was no room for.
var errHashingBusy = errors.New("account: too many passwords are being checked at once")

// How long there may be no room before a password is turned away. A game login
// waits longer than a visitor of the website, and so gets its turn however many
// of those there are; the login service gives it 3 seconds in all.
const (
	webPatience  = 2 * time.Second
	gamePatience = 2500 * time.Millisecond
)

// enter waits for room to hash one password. leave gives the room up, and may
// be called more than once.
func (h *hashing) enter(ctx context.Context, patience time.Duration) (leave func(), err error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	select {
	case h.slots <- struct{}{}:
		return sync.OnceFunc(func() { <-h.slots }), nil
	case <-ctx.Done():
		return nil, errHashingBusy
	}
}

// hash is HashPassword once there is room for it.
func (h *hashing) hash(ctx context.Context, password string) (string, error) {
	leave, err := h.enter(ctx, webPatience)
	if err != nil {
		return "", err
	}
	defer leave()
	return HashPassword(password, h.params)
}

// notHashed answers a request whose password could not be hashed or looked at.
func (p *portal) notHashed(w http.ResponseWriter, err error) {
	if errors.Is(err, errHashingBusy) {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "too many people are logging in at this moment — try again in a few seconds", http.StatusServiceUnavailable)
		return
	}
	p.log.Error("password not hashed", slog.Any("err", err))
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// ValidPortalPassword enforces the portal password policy. The account
// password is also typed into the Java client's login screen, which
// caps passwords at 20 characters and cannot enter spaces or
// non-ASCII — hence the unusual upper bound.
//
// known are words somebody guessing at this account would try: its address,
// its characters' names. See guessable.
func ValidPortalPassword(password string, known ...string) error {
	if len(password) < 8 || len(password) > 20 {
		return fmt.Errorf("password must be 8-20 characters (the game client caps passwords at 20)")
	}
	for _, r := range password {
		if r <= ' ' || r > '~' {
			return fmt.Errorf("password may only contain printable ASCII characters (no spaces) so it can be typed in the game client")
		}
	}
	if guessable(password, known...) {
		return errGuessablePassword
	}
	return nil
}

// errGuessablePassword is shown to the person choosing the password.
var errGuessablePassword = errors.New("that password is one of the first somebody would try: choose something less common, such as two or three short words that have nothing to do with each other")

// validPassword is ValidPortalPassword for the account that logs in with
// email and owns characters; the site's own name counts as known too.
func (p *portal) validPassword(password, email string, characters []Character) error {
	local, _, _ := strings.Cut(email, "@")
	known := append([]string{local}, strings.FieldsFunc(local, func(r rune) bool { return strings.ContainsRune("._-+", r) })...)
	for _, c := range characters {
		known = append(known, c.Username)
	}
	if u, err := url.Parse(p.cfg.PublicURL); err == nil {
		// account.example.com: "account" and "example", not "com".
		if labels := strings.Split(u.Hostname(), "."); len(labels) > 1 {
			known = append(known, labels[:len(labels)-1]...)
		}
	}
	return ValidPortalPassword(password, known...)
}
