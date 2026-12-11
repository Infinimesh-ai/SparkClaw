package workflowprofile

// GroundedTarget is one target a domain grounds in the owner's text for
// intent routing: its kind (an app.TargetKind or a route target kind), its
// reference and the facts the route carries for it.
type GroundedTarget struct {
	Kind  string
	Ref   string
	Facts map[string]string
}
