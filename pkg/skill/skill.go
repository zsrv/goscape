// Package skill says which skills there are in each revision of the game, and
// what level an amount of experience is.
//
// The services go by it: what they keep and show of a character (the
// hiscores, the experience history) is the same for every revision but for the
// skills that there were. It does not import the game, so that one version of
// the services fits all of them. cmd/goscape/app has a test that holds it to
// the game's own table (pkg/objtype).
//
// Experience is in tenths of a point everywhere, as the game stores it.
package skill

import (
	"math"
	"slices"
)

// Slots is how many places a save has for skills. Not every one is a skill.
const Slots = 21

// MaxXP is where the game stops counting.
const MaxXP = 2_000_000_000

// maxLevel is the highest level of a skill.
const maxLevel = 99

// Revisions are the revisions of the game that there are, by the number that
// a client says when it connects. 245 is the game of 245.2.
var Revisions = []uint32{225, 244, 245, 254, 274, 289, 291}

// Skill is one that a character can train.
type Skill struct {
	// Stat is its place in a save, from 0.
	Stat int
	// Name is in lower case.
	Name string
}

// slayerSince is the first revision with the slayer skill.
const slayerSince = 291

var skills = []Skill{
	{0, "attack"}, {1, "defence"}, {2, "strength"}, {3, "hitpoints"}, {4, "ranged"},
	{5, "prayer"}, {6, "magic"}, {7, "cooking"}, {8, "woodcutting"}, {9, "fletching"},
	{10, "fishing"}, {11, "firemaking"}, {12, "crafting"}, {13, "smithing"}, {14, "mining"},
	{15, "herblore"}, {16, "agility"}, {17, "thieving"}, {18, "slayer"}, {20, "runecraft"},
}

// Of returns the skills of a revision, in the order of their places.
func Of(revision uint32) []Skill {
	return slices.DeleteFunc(slices.Clone(skills), func(s Skill) bool {
		return s.Name == "slayer" && revision < slayerSince
	})
}

// needed is the experience that each level takes, from level 2. The formula is
// Engine-TS's (Player.ts, levelExperience).
var needed = func() (xp [maxLevel - 1]int) {
	sum := 0
	for i := range xp {
		level := float64(i + 1)
		sum += int(level + math.Pow(2, level/7)*300)
		xp[i] = sum / 4 * 10
	}
	return xp
}()

// Level is the level that an amount of experience is.
func Level(xp int) int {
	i, found := slices.BinarySearch(needed[:], xp)
	if found {
		i++
	}
	return i + 1
}

// XP is the least experience that a level takes. Nothing for level 1 and
// below, and what level 99 takes for anything above.
func XP(level int) int {
	if level <= 1 {
		return 0
	}
	return needed[min(level, maxLevel)-2]
}
