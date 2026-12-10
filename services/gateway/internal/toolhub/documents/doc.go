// Package documents is the tool hub's document domain: files.read and the
// document.*, docx.*, pdf.*, office.*, pptx.*, xlsx.* and text.replace_text
// tools, their adapter scripts (scripts/) and the PPTX sealed-candidate flow.
//
// Service owns the document runtime the hub holds one value of: the live OCR
// provider, the OCR runtime (content cache, coalescing and metrics), the
// read/edit pipeline, the document index and the PPTX visual QA runner, and
// their lifecycle. An execution scope derives its own Service with ForScope:
// it borrows the provider, the index and the visual QA runner and never
// shares OCR content.
//
// What the package needs from the hub is a method on Host, which
// *toolhub.ToolHub implements. The package imports core and its own
// subpackage pptxvisual, never toolhub. The hub reaches the domain through
// Register, the Service value and the exported functions in api.go.
package documents
