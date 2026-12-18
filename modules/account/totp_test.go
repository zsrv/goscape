package account

import (
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestHOTP_RFC6238Vectors: the SHA-1 test vectors of RFC 6238 appendix B
// (the RFC prints 8 digits; these are their last 6).
func TestHOTP_RFC6238Vectors(t *testing.T) {
	key := []byte("12345678901234567890")
	for _, tc := range []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	} {
		if got := hotp(key, uint64(totpStep(time.Unix(tc.unix, 0)))); got != tc.want {
			t.Errorf("T=%d: got %s, want %s", tc.unix, got, tc.want)
		}
	}
}

func TestVerifyTOTP(t *testing.T) {
	secret := totpBase32.EncodeToString([]byte("12345678901234567890"))
	now := time.Unix(1111111111, 0)
	cur := totpStep(now)
	key := []byte("12345678901234567890")
	code := func(step int64) string { return hotp(key, uint64(step)) }

	for _, tc := range []struct {
		name     string
		code     string
		lastStep int64
		wantStep int64
		wantOK   bool
	}{
		{"the current step", code(cur), 0, cur, true},
		{"one step behind (a slow clock)", code(cur - 1), 0, cur - 1, true},
		{"one step ahead (a fast clock)", code(cur + 1), 0, cur + 1, true},
		{"two steps behind", code(cur - 2), 0, 0, false},
		{"two steps ahead", code(cur + 2), 0, 0, false},
		{"a code that was used already", code(cur), cur, 0, false},
		{"a code older than the last one used", code(cur - 1), cur, 0, false},
		{"the next code after one was used", code(cur + 1), cur, cur + 1, true},
		{"too short", code(cur)[:5], 0, 0, false},
		{"too long", code(cur) + "0", 0, 0, false},
		{"empty", "", 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step, ok := verifyTOTP(secret, tc.code, now, tc.lastStep)
			if ok != tc.wantOK || step != tc.wantStep {
				t.Errorf("got (%d, %v), want (%d, %v)", step, ok, tc.wantStep, tc.wantOK)
			}
		})
	}
	if _, ok := verifyTOTP("not base32!", code(cur), now, 0); ok {
		t.Error("a secret that is not base32 verified a code")
	}
	// Authenticator apps and people give secrets in either case.
	if _, ok := verifyTOTP(strings.ToLower(secret), code(cur), now, 0); !ok {
		t.Error("a lower-case secret did not verify")
	}
}

func TestNewTOTPSecret(t *testing.T) {
	a, b := newTOTPSecret(), newTOTPSecret()
	if a == b {
		t.Fatal("two secrets are the same")
	}
	raw, err := totpBase32.DecodeString(a)
	if err != nil || len(raw) != totpSecretBytes {
		t.Fatalf("secret %q: %d bytes, err %v", a, len(raw), err)
	}
	if got := groupSecret("ABCDEFGHIJ"); got != "ABCD EFGH IJ" {
		t.Errorf("groupSecret: %q", got)
	}
}

func TestOtpauthURL(t *testing.T) {
	u, err := url.Parse(otpauthURL("goscape", "a+b@example.com", "JBSWY3DPEHPK3PXP"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/goscape:a+b@example.com" {
		t.Errorf("url: scheme %q host %q path %q", u.Scheme, u.Host, u.Path)
	}
	q := u.Query()
	for k, want := range map[string]string{
		"secret": "JBSWY3DPEHPK3PXP", "issuer": "goscape", "algorithm": "SHA1", "digits": "6", "period": "30",
	} {
		if q.Get(k) != want {
			t.Errorf("%s = %q, want %q", k, q.Get(k), want)
		}
	}
}

var recoveryCodeRE = regexp.MustCompile(`[a-z2-7]{5}-[a-z2-7]{5}`)

func TestRecoveryCodes(t *testing.T) {
	codes, hashes := newRecoveryCodes()
	if len(codes) != recoveryCodeCount || len(hashes) != recoveryCodeCount {
		t.Fatalf("%d codes, %d hashes", len(codes), len(hashes))
	}
	seen := map[string]bool{}
	for i, c := range codes {
		if recoveryCodeRE.FindString(c) != c {
			t.Errorf("code %q is not in the form xxxxx-xxxxx", c)
		}
		if seen[c] {
			t.Errorf("code %q twice", c)
		}
		seen[c] = true
		// Read the way a person types it.
		for _, typed := range []string{c, strings.ToUpper(c), strings.ReplaceAll(c, "-", ""), " " + c[:5] + " " + c[6:] + " "} {
			if hashRecoveryCode(typed) != hashes[i] {
				t.Errorf("%q does not hash like %q", typed, c)
			}
		}
		if strings.Contains(hashes[i], strings.ReplaceAll(c, "-", "")) {
			t.Error("the stored form holds the code")
		}
	}
}

func TestSecretBox(t *testing.T) {
	const secret = "JBSWY3DPEHPK3PXP"
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	plain, err := newSecretBox("")
	if err != nil {
		t.Fatal(err)
	}
	if got := plain.seal(7, secret); got != secret {
		t.Errorf("with no key the secret is stored as it is, got %q", got)
	}

	box, err := newSecretBox(key)
	if err != nil {
		t.Fatal(err)
	}
	sealed := box.seal(7, secret)
	if !strings.HasPrefix(sealed, sealedPrefix) || strings.Contains(sealed, secret) {
		t.Fatalf("sealed form: %q", sealed)
	}
	if box.seal(7, secret) == sealed {
		t.Error("sealing twice gave the same bytes (the nonce is not random)")
	}
	if got, err := box.open(7, sealed); err != nil || got != secret {
		t.Errorf("open: %q, %v", got, err)
	}
	if _, err := box.open(8, sealed); err == nil {
		t.Error("a secret sealed for one account opened for another")
	}
	// A row from before the key was configured stays readable.
	if got, err := box.open(7, secret); err != nil || got != secret {
		t.Errorf("a plain row with a key configured: %q, %v", got, err)
	}
	// The key was taken away again.
	if _, err := plain.open(7, sealed); !errors.Is(err, errSecretSealed) {
		t.Errorf("a sealed row with no key: %v, want errSecretSealed", err)
	}
	other, _ := newSecretBox(base64.StdEncoding.EncodeToString([]byte("ffffffffffffffffffffffffffffffff")))
	if _, err := other.open(7, sealed); err == nil {
		t.Error("a sealed secret opened with another key")
	}

	for _, bad := range []string{"not base64!", base64.StdEncoding.EncodeToString([]byte("too short"))} {
		if _, err := newSecretBox(bad); err == nil {
			t.Errorf("key %q was accepted", bad)
		}
	}
}

func TestConfig_TwoFactorEncryptionKey(t *testing.T) {
	cfg := defaultConfig(t)
	cfg.Enable = true
	cfg.PublicURL = "http://portal.test"
	cfg.TwoFactor.EncryptionKey = "c2hvcnQ="
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted an encryption key that is not 32 bytes")
	}
	cfg.TwoFactor.EncryptionKey = base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}
