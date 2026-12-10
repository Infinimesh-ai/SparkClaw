// Package documents is the document Workflow domain: the document.read
// Profile (ReadProfile) with its scoped, retrieval and direct read stages,
// the document.edit Profile (EditProfile), the per-format routing semantics
// and grounding rules, the operation schemas the model sees, the read,
// retrieval and model-view evidence projections, the DOCX, XLSX, PPTX and
// PDF edit-evidence checks, document task selection and the recent-document
// resolution rules.
//
// agent keeps what calls the Runtime: the document format policy registry
// (its bind, validate and revalidate hooks and the DOCX decision evidence
// read the store and the tools), document records, the evidence selection
// model step, and the parts that build on the stage loop's own projection
// types. It registers ReadProfile as is and EditProfile wrapped with the
// registry's decision rules.
package documents
