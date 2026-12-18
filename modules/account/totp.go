package account

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Two-factor login is TOTP (RFC 6238) with the parameters every
// authenticator app takes for granted: HMAC-SHA-1, 6 digits, 30-second
// steps. It is written against the standard library; the module adds no
// dependency for it.
const (
	totpDigits      = 6
	totpPeriod      = 30 // seconds a step
	totpSkew        = 1  // steps accepted either side of the current one
	totpSecretBytes = 20 // RFC 4226 recommends 160 bits

	recoveryCodeCount = 10
	recoveryCodeChars = 10 // base32 characters: 50 bits a code
)

var totpBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// newTOTPSecret returns a fresh secret in the base32 form an
// authenticator app takes.
func newTOTPSecret() string {
	b := make([]byte, totpSecretBytes)
	_, _ = rand.Read(b) // never fails (Go 1.24+: it aborts the program instead)
	return totpBase32.EncodeToString(b)
}

// hotp is RFC 4226: the code for one counter value.
func hotp(key []byte, counter uint64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, v%1_000_000)
}

// totpStep is the step a moment falls into.
func totpStep(t time.Time) int64 { return t.Unix() / totpPeriod }

// verifyTOTP reports the step code is valid for: the current one or one
// either side of it (clock drift), and later than lastStep. The lastStep
// rule is the replay protection: a code is good for its whole step, so
// without it a code that was watched could be used again within the
// minute.
func verifyTOTP(secret, code string, now time.Time, lastStep int64) (int64, bool) {
	key, err := totpBase32.DecodeString(strings.ToUpper(secret))
	if err != nil || len(code) != totpDigits {
		return 0, false
	}
	var (
		matched int64
		ok      bool
	)
	cur := totpStep(now)
	for step := cur - totpSkew; step <= cur+totpSkew; step++ {
		if step <= lastStep || step < 0 {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(hotp(key, uint64(step))), []byte(code)) == 1 {
			matched, ok = step, true
		}
	}
	return matched, ok
}

// otpauthURL is the link an authenticator app opens to add the account.
func otpauthURL(issuer, email, secret string) string {
	q := url.Values{
		"secret":    {secret},
		"issuer":    {issuer},
		"algorithm": {"SHA1"},
		"digits":    {strconv.Itoa(totpDigits)},
		"period":    {strconv.Itoa(totpPeriod)},
	}
	return "otpauth://totp/" + url.PathEscape(issuer+":"+email) + "?" + q.Encode()
}

// groupSecret spaces a secret in fours, for typing it into an app.
func groupSecret(secret string) string {
	var b strings.Builder
	for i, r := range secret {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// newRecoveryCodes returns the codes to show their owner once, and the
// hashes to store.
func newRecoveryCodes() (codes, hashes []string) {
	for range recoveryCodeCount {
		raw := strings.ToLower(rand.Text()[:recoveryCodeChars])
		codes = append(codes, raw[:recoveryCodeChars/2]+"-"+raw[recoveryCodeChars/2:])
		hashes = append(hashes, hashRecoveryCode(raw))
	}
	return codes, hashes
}

// hashRecoveryCode is the storage form of a recovery code. The code is
// read the way a person types it: any case, with or without the dash or
// spaces. A code has 50 random bits, so a plain hash is enough (there is
// nothing for a password hash to slow down).
func hashRecoveryCode(code string) string {
	code = strings.ToLower(code)
	code = strings.NewReplacer("-", "", " ", "").Replace(code)
	return HashToken("recovery|" + code)
}

// secretBox encrypts authenticator secrets at rest when a key is
// configured (account.two_factor.encryption_key), so that a copy of the
// database alone does not hand out the second factor. With no key it
// stores them as they are.
type secretBox struct {
	aead cipher.AEAD // nil = no key
}

const sealedPrefix = "enc:v1:"

var errSecretSealed = errors.New("account: an authenticator secret is encrypted and account.two_factor.encryption_key is not set")

func newSecretBox(keyB64 string) (*secretBox, error) {
	if keyB64 == "" {
		return &secretBox{}, nil
	}
	key, err := base64.StdEncoding.DecodeString(keyB64)
	if err != nil || len(key) != 32 {
		return nil, errors.New("account: two_factor.encryption_key must be 32 bytes, base64-encoded (for example: openssl rand -base64 32)")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("account: two_factor.encryption_key: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("account: two_factor.encryption_key: %w", err)
	}
	return &secretBox{aead: aead}, nil
}

// boxAAD binds a sealed secret to its account: a row copied onto another
// account does not open.
func boxAAD(accountID int64) []byte {
	return []byte("portal_totp:" + strconv.FormatInt(accountID, 10))
}

func (b *secretBox) seal(accountID int64, secret string) string {
	if b.aead == nil {
		return secret
	}
	sealed := b.aead.Seal(nil, nil, []byte(secret), boxAAD(accountID))
	return sealedPrefix + base64.StdEncoding.EncodeToString(sealed)
}

// open reads a stored secret. A row written before a key was configured
// is plain and is read as it is, so turning encryption on does not lock
// anybody out; taking the key away does (errSecretSealed).
func (b *secretBox) open(accountID int64, stored string) (string, error) {
	rest, sealed := strings.CutPrefix(stored, sealedPrefix)
	if !sealed {
		return stored, nil
	}
	if b.aead == nil {
		return "", errSecretSealed
	}
	raw, err := base64.StdEncoding.DecodeString(rest)
	if err != nil {
		return "", fmt.Errorf("account: authenticator secret: %w", err)
	}
	plain, err := b.aead.Open(nil, nil, raw, boxAAD(accountID))
	if err != nil {
		return "", fmt.Errorf("account: authenticator secret does not open with the configured key: %w", err)
	}
	return string(plain), nil
}
