// Package apiaccess is what decides whether software may use one of goscape's
// APIs. It is in one place because three programs need the same answer: the
// developer portal, where people register software and get access for it
// (modules/developer); the account portal, which gives that software its
// tokens (modules/account, Issue); and the APIs, which check them (Gate).
//
// A piece of software is an app. It has a client ID and secrets for each of
// two environments, and exchanges a secret for a token that is good for an
// hour. What it may do is a permission: in the test environment, where the
// data is made up, every app has them all; in production it has those it was
// given (developer_grant), each with a limit of its own.
//
// A token says who asks and never what they may do: that is looked up again
// every few seconds. So an app that is paused, or loses its access, is out at
// once, whatever tokens it holds.
//
// Most permissions are about the operator's data, which is public anyway.
// Some are about what is private to a player (Personal). Those take two people
// to say yes: the operator, whose grant and limit is as for the others, and
// the player, who is asked by the account portal, for one character at a time
// (consent.go). Neither stands for the other: a token that an app gets for
// itself never opens anything of a player's, whatever it was granted.
package apiaccess

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"
)

// Environment is where an app's credentials are good: against made-up data,
// or against the game's.
type Environment string

const (
	Test       Environment = "test"
	Production Environment = "production"
)

// Environments lists them in the order they are shown in.
var Environments = []Environment{Test, Production}

// Title is the environment as a heading.
func (e Environment) Title() string {
	if e == Production {
		return "Production"
	}
	return "Test"
}

// The permissions, which are also the OAuth scopes of the tokens. The name
// says the API and what it lets one do there.
const (
	// HiscoresRead is the hiscores API, all of it.
	HiscoresRead = "hiscores:read"
	// FeedRead is the event feed, all of it.
	FeedRead = "feed:read"
	// ExperienceRead is the history of a player's experience, which also
	// tells when they were playing. It is the player's own.
	ExperienceRead = "experience:read"
)

var (
	permissions = []string{ExperienceRead, FeedRead, HiscoresRead}
	personal    = []string{ExperienceRead}
)

// Permissions lists them all.
func Permissions() []string { return slices.Clone(permissions) }

// Known is whether there is such a permission.
func Known(permission string) bool { return slices.Contains(permissions, permission) }

// Personal is whether a permission is about what is a player's own, so that it
// takes their consent as well.
func Personal(permission string) bool { return slices.Contains(personal, permission) }

// split divides permissions into those an app has for itself and those it can
// ask players for.
func split(all []string) (own, players []string) {
	for _, p := range all {
		if Personal(p) {
			players = append(players, p)
		} else {
			own = append(own, p)
		}
	}
	return own, players
}

const (
	// TokenTTL is how long a token is good for.
	TokenTTL = time.Hour
	// TestPerMinute is every app's limit in the test environment, for each
	// permission.
	TestPerMinute = 60
	// MaxPerMinute is the highest limit an app can be given.
	MaxPerMinute = 100_000
)

// Hash is how a secret, a token or an invitation is stored. All of them are
// long and random, so a fast hash is enough.
func Hash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// off is whether an app is stopped: an administrator paused it, or none of
// the people who look after it has an account that is in use. The second is
// what disabling an account does to the apps that were that person's alone.
// The query it is part of has developer_app as a.
const off = `(a.paused_at IS NOT NULL OR NOT EXISTS (SELECT 1 FROM developer_member m
	JOIN portal_account p ON p.id = m.account_id WHERE m.team_id = a.team_id AND p.status = 'active'))`
