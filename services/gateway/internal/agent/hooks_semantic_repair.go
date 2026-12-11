package agent

// semanticRepairInstructions word the repair request for a model-generated
// action that failed deterministic validation, from its error codes; the
// first that answers wins, else the generic instruction applies. The
// composition files (domains*.go) register them.
var semanticRepairInstructions []func(codes []string) (string, bool)
