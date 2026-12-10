// Package goals is the goal Workflow domain: the goal.manage Profile with
// its routing semantics and node, the route-to-operation map, and the pure
// goal text rules (goal matching, category guess, confirm-prompt stripping,
// record keys, goal object files, the incomplete-output retry). agent keeps
// the Runtime-driven goal execution (goalExecution, Info sources, model
// calls, store updates) and registers the Profile with its structural
// gather declaration.
package goals
