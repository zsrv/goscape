// Package webhook is how goscape sends something to other people's software
// by itself: signed, over HTTPS, and only to the public internet.
//
// It follows Standard Webhooks (https://www.standardwebhooks.com), so that
// whoever receives can check a signature with a library they find. A request
// carries three headers: webhook-id, which is the same when the same delivery
// is tried again, webhook-timestamp, which is when it was sent, and
// webhook-signature.
//
// Nothing is delivered to an address before it has shown that it belongs to
// somebody who has the secret and wants this (Client.Check, the endpoint
// verification of the same standard). Without that, anybody could point
// goscape at somebody else's server.
//
// What is sent and when is the business of whoever uses this: modules/feed.
package webhook

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The headers of a request, and the one that answers a check.
const (
	HeaderID                = "webhook-id"
	HeaderTimestamp         = "webhook-timestamp"
	HeaderSignature         = "webhook-signature"
	HeaderChallenge         = "webhook-challenge"
	HeaderChallengeResponse = "webhook-challenge-response"
)

const (
	secretPrefix = "whsec_"
	secretBytes  = 32
	// scheme says how a signature was made: HMAC with SHA-256.
	scheme = "v1,"
	// challengeLabel keeps the answers to checks apart from signatures, so
	// that nobody can have an answer made that is a signature.
	challengeLabel = "wev-v1"
)

// NewSecret makes a secret, in the form in which it is shown and stored.
func NewSecret() string {
	b := make([]byte, secretBytes)
	rand.Read(b) // never fails
	return secretPrefix + base64.StdEncoding.EncodeToString(b)
}

// key is what a secret stands for.
func key(secret string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, secretPrefix))
	if err != nil || len(b) == 0 {
		// Without the error: it can quote the secret.
		return nil, fmt.Errorf("webhook: not a secret")
	}
	return b, nil
}

func mac(key []byte, message string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(message))
	return h.Sum(nil)
}

// Sign is the webhook-signature of a request: one signature for each secret.
func Sign(secrets []string, id string, at time.Time, body []byte) (string, error) {
	message := id + "." + strconv.FormatInt(at.Unix(), 10) + "." + string(body)
	var all []string
	for _, s := range secrets {
		k, err := key(s)
		if err != nil {
			return "", err
		}
		all = append(all, scheme+base64.StdEncoding.EncodeToString(mac(k, message)))
	}
	return strings.Join(all, " "), nil
}

// newChallenge is what a check asks to be answered. It is a new one each time.
func newChallenge() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// Answer is what somebody who has the secret answers a challenge with.
func Answer(secret, challenge string) (string, error) {
	k, err := key(secret)
	if err != nil {
		return "", err
	}
	return scheme + base64.StdEncoding.EncodeToString(mac(mac(k, challengeLabel), challenge)), nil
}
