// Package goals is the goal Workflow domain: the goal.manage Profile with
// its routing semantics and node, the route-to-operation map, and the pure
// goal text rules (goal matching, category guess, confirm-prompt stripping,
// record keys, goal object files, the incomplete-output retry), and the
// goal execution (Execution, Info sources, model calls, store updates) that
// runs through the StageRuntime and the goal Backend. agent keeps the goal
// entry: action binding, the run and its reply.
package goals
