// Package ratchet holds the architecture ratchets of the refactoring
// follow-up plan (docs/refactor-followup-plan.md, section 5.3). Its tests
// measure where code piles up in the agent and toolhub trees and fail when a
// number rises above the value checked in to testdata/ratchets.json.
package ratchet
