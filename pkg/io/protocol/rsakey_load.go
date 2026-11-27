package protocol

import (
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
)

// ParseRSAKeyPEM decodes a PEM-encoded RSA private key — PKCS#1
// ("RSA PRIVATE KEY") or PKCS#8 ("PRIVATE KEY") — into an RSAKey. It mirrors
// Engine-TS forge.pki.privateKeyFromPem(...) at World.ts:104.
//
// The key is read as plain ASN.1, not through crypto/x509: x509 stores the
// public exponent in an int and rejects anything that does not fit in 31
// bits ("integer too large"), while forge takes any integer — and the key
// Engine-TS itself ships as data/config/private.pem, the one the stock
// client is built against, has a 256-bit public exponent. Only the modulus
// and the two exponents are used (Packet.RSADec is a plain modular
// exponentiation), so the CRT fields are not checked.
func ParseRSAKeyPEM(pemBytes []byte) (*RSAKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("protocol: no PEM block found")
	}

	key, err := parsePKCS1(block.Bytes)
	if err != nil {
		// PKCS#8: PrivateKeyInfo wrapping a PKCS#1 key.
		var info struct {
			Version    int
			Algorithm  pkix.AlgorithmIdentifier
			PrivateKey []byte
		}
		rest, err8 := asn1.Unmarshal(block.Bytes, &info)
		if err8 != nil || len(rest) != 0 {
			return nil, fmt.Errorf("protocol: parse RSA private key: not PKCS#1 (%v) and not PKCS#8", err)
		}
		if !info.Algorithm.Algorithm.Equal(oidRSAEncryption) {
			return nil, errors.New("protocol: PEM is not an RSA private key")
		}
		key, err = parsePKCS1(info.PrivateKey)
		if err != nil {
			return nil, fmt.Errorf("protocol: parse RSA private key embedded in PKCS#8: %w", err)
		}
	}
	return key, nil
}

// oidRSAEncryption is rsaEncryption, 1.2.840.113549.1.1.1.
var oidRSAEncryption = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}

// parsePKCS1 reads an RFC 8017 RSAPrivateKey.
func parsePKCS1(der []byte) (*RSAKey, error) {
	var k struct {
		Version         int
		N, E, D         *big.Int
		P, Q            *big.Int
		Dp, Dq, Qinv    *big.Int
		AdditionalPrime asn1.RawValue `asn1:"optional"`
	}
	rest, err := asn1.Unmarshal(der, &k)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, errors.New("trailing data after RSA private key")
	}
	if k.N.Sign() <= 0 || k.E.Sign() <= 0 || k.D.Sign() <= 0 {
		return nil, errors.New("RSA private key has a non-positive modulus or exponent")
	}
	return &RSAKey{Modulus: k.N, PublicExponent: k.E, PrivateExponent: k.D}, nil
}

// LoadRSAKeyPEM reads path and parses it via ParseRSAKeyPEM.
func LoadRSAKeyPEM(path string) (*RSAKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("protocol: read RSA private key: %w", err)
	}
	return ParseRSAKeyPEM(b)
}
