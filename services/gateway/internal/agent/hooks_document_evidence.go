package agent

// documentEvidenceExtension renders the parts of a structured document read
// result whose layout a document format owns. The core's tool-result
// adapter places them among its own evidence. The composition file
// domains_documents.go supplies documentEvidence.
type documentEvidenceExtension struct {
	// Paragraphs renders the paragraph evidence of a structured document.
	Paragraphs func(document map[string]any) string
	// Pages renders its page evidence.
	Pages func(document map[string]any) string
	// SlideOperationContext renders the slide operation context of a deck
	// from its structured blocks and layout shapes; empty when the
	// document is not a deck.
	SlideOperationContext func(blocks, layoutShapes []any) string
}
