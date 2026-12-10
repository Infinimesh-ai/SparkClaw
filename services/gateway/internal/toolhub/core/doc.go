// Package core is the domain-neutral contract of the tool hub.
//
// Seam: a domain package (toolhub/weather, ...) imports core, never the
// toolhub package, and exports an explicit, init-free
// Register(core.Registrar). Register declares each of the domain's tools: its
// definition (schema) and its registration (executor, availability,
// capability and directory metadata, operator controls). The toolhub package
// assembles the hub: it calls every domain's Register in one place
// (toolhub/domains.go), merges the declared tools into its static registry
// exactly like the tools it still holds itself, and runs their executors
// against a Host, which *toolhub.ToolHub implements.
//
// core imports no domain package, and a domain package imports no other
// domain package. A domain may keep subpackages of its own
// (toolhub/documents/pptxvisual) under the same rule. What a domain needs
// from the hub is a method on Host.
package core
