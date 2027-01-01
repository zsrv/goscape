// Package hiscore is the hiscores read API: a public, anonymous-safe
// JSON surface over the hiscore / hiscore_large central-database tables
// that modules/login populates on logout.
//
// This subsystem is a goscape extension. Engine-TS has no hiscore
// serving endpoint at any pinned revision, so it sits outside the TS
// fidelity ledger.
//
// Spec: docs/superpowers/specs/2026-08-19-hiscore-api-design.md
package hiscore

import (
	"slices"

	"github.com/zsrv/goscape/pkg/skill"
)

// SkillOverall is the path/name selector for the aggregate board
// (hiscore type 0, stored in hiscore_large).
const SkillOverall = "overall"

// Skill is one selectable board.
type Skill struct {
	// Type is the hiscore `type` column: 0 for overall, stat+1 otherwise.
	Type int `json:"type"`
	// Name is the canonical lowercase selector.
	Name string `json:"name"`
}

// Skills are the boards of one revision of the game.
type Skills struct {
	all    []Skill
	byName map[string]Skill
}

// SkillsOf returns the boards of a revision. What skills there are is
// pkg/skill's to say, for modules/login, which writes the boards, as well.
func SkillsOf(revision uint32) Skills {
	s := Skills{byName: map[string]Skill{SkillOverall: {Type: 0, Name: SkillOverall}}}
	for _, k := range skill.Of(revision) {
		board := Skill{Type: k.Stat + 1, Name: k.Name}
		s.all = append(s.all, board)
		s.byName[board.Name] = board
	}
	return s
}

// All returns the per-skill boards in the order of their types. It excludes
// overall, which is not a skill.
func (s Skills) All() []Skill { return slices.Clone(s.all) }

// ByName resolves a selector, accepting "overall" in addition to the names of
// skills. Matching is exact and case-sensitive; callers normalize request
// input before calling.
func (s Skills) ByName(name string) (Skill, bool) {
	board, ok := s.byName[name]
	return board, ok
}

// TableForType returns the table holding rows of the given type. The
// result is a compile-time constant string, never request-derived, and
// is the only way a table name reaches a query.
func TableForType(typ int) string {
	if typ == 0 {
		return "hiscore_large"
	}
	return "hiscore"
}
