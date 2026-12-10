// Package documents is the tool hub's document domain.
//
// Service owns the document runtime the hub holds one value of: the live OCR
// provider, the OCR runtime (content cache, coalescing and metrics), the
// read/edit pipeline and the document index, and their lifecycle. An
// execution scope derives its own Service with ForScope: it borrows the
// provider and the index and never shares OCR content.
//
// What the service needs from the hub is a method on Host, which
// *toolhub.ToolHub implements. The package imports core, never toolhub.
package documents
