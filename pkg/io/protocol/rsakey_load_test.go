package protocol

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"math/big"
	"testing"
)

func TestParseRSAKeyPEM_PKCS1RoundTrip(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(priv),
	})
	got, err := ParseRSAKeyPEM(pemBytes)
	if err != nil {
		t.Fatalf("ParseRSAKeyPEM: %v", err)
	}
	if got.Modulus.Cmp(priv.N) != 0 {
		t.Error("modulus mismatch")
	}
	if got.PrivateExponent.Cmp(priv.D) != 0 {
		t.Error("private exponent mismatch")
	}
	if got.PublicExponent.Int64() != int64(priv.E) {
		t.Errorf("public exponent: got %d want %d", got.PublicExponent.Int64(), priv.E)
	}
}

func TestParseRSAKeyPEM_PKCS8RoundTrip(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	got, err := ParseRSAKeyPEM(pemBytes)
	if err != nil {
		t.Fatalf("ParseRSAKeyPEM: %v", err)
	}
	if got.Modulus.Cmp(priv.N) != 0 || got.PrivateExponent.Cmp(priv.D) != 0 {
		t.Error("PKCS8 key material mismatch")
	}
}

func TestParseRSAKeyPEM_Errors(t *testing.T) {
	if _, err := ParseRSAKeyPEM([]byte("not a pem")); err == nil {
		t.Error("expected error for non-PEM input")
	}
	priv, _ := rsa.GenerateKey(rand.Reader, 1024)
	pubDER, _ := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	if _, err := ParseRSAKeyPEM(pubPEM); err == nil {
		t.Error("expected error for public-key PEM (not a private key)")
	}
}

func TestDefaultRSAKey_GlobalsAlias(t *testing.T) {
	if Modulus != DefaultRSAKey.Modulus ||
		PublicExponent != DefaultRSAKey.PublicExponent ||
		PrivateExponent != DefaultRSAKey.PrivateExponent {
		t.Error("legacy package globals must alias DefaultRSAKey fields")
	}
}

// The key Engine-TS ships as data/config/private.pem (the one the stock
// client's LOGIN_RSAN / LOGIN_RSAE are built from) has a 256-bit public
// exponent. forge loads it (World.ts:103 @9aadcec4); crypto/x509 does not —
// "integer too large" — so `world.rsa_private_key_path` pointed at the
// reference's own key file made goscape refuse to start.
//
// DefaultRSAKey IS that key (its numbers are what `openssl rsa -text` prints
// for the reference file — run), so the test wraps them in the same PKCS#8
// envelope the file uses. The CRT members are placeholders: nothing reads
// them. Loading the real file was verified by booting goscape with
// world.rsa_private_key_path set to it and logging a client in.
func TestParseRSAKeyPEM_LargePublicExponent(t *testing.T) {
	one := big.NewInt(1)
	pkcs1, err := asn1.Marshal(struct {
		Version      int
		N, E, D      *big.Int
		P, Q         *big.Int
		Dp, Dq, Qinv *big.Int
	}{0, DefaultRSAKey.Modulus, DefaultRSAKey.PublicExponent, DefaultRSAKey.PrivateExponent, one, one, one, one, one})
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := asn1.Marshal(struct {
		Version    int
		Algorithm  pkix.AlgorithmIdentifier
		PrivateKey []byte
	}{0, pkix.AlgorithmIdentifier{Algorithm: oidRSAEncryption, Parameters: asn1.NullRawValue}, pkcs1})
	if err != nil {
		t.Fatal(err)
	}

	for name, block := range map[string]*pem.Block{
		"PKCS#8": {Type: "PRIVATE KEY", Bytes: pkcs8},
		"PKCS#1": {Type: "RSA PRIVATE KEY", Bytes: pkcs1},
	} {
		got, err := ParseRSAKeyPEM(pem.EncodeToMemory(block))
		if err != nil {
			t.Fatalf("%s: ParseRSAKeyPEM: %v", name, err)
		}
		if got.Modulus.Cmp(DefaultRSAKey.Modulus) != 0 ||
			got.PublicExponent.Cmp(DefaultRSAKey.PublicExponent) != 0 ||
			got.PrivateExponent.Cmp(DefaultRSAKey.PrivateExponent) != 0 {
			t.Errorf("%s: key material differs from DefaultRSAKey", name)
		}
		if got.PublicExponent.BitLen() != 256 {
			t.Errorf("%s: public exponent is %d bits, want 256", name, got.PublicExponent.BitLen())
		}
	}
}
