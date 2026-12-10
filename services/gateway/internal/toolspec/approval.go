package toolspec

import "strings"

// Approval is the owner-facing wording of an approval for one tool.
type Approval struct {
	// Summary is the approval summary template. A {name} placeholder is
	// replaced by the text of argument name; {name:trim} trims it and
	// {name:int} formats it as an integer. Empty means the tool has no
	// dedicated summary.
	Summary string
	// Action is the short action phrase chat channels show when an approval
	// carries no dedicated summary. Empty means the channel's generic phrase.
	Action string
	// Composer names a summary the Agent Runtime composes from run state or
	// structured arguments; it takes precedence over Summary.
	Composer ApprovalComposer
}

// ApprovalComposer names an Agent Runtime approval summary composer.
type ApprovalComposer string

const (
	ComposerNone           ApprovalComposer = ""
	ComposerEmailSend      ApprovalComposer = "email_send"
	ComposerPPTXDeckSlides ApprovalComposer = "pptx_deck_slides"
	ComposerMedicineBatch  ApprovalComposer = "medicine_batch"
	ComposerReminderCancel ApprovalComposer = "reminder_cancel"
	ComposerMCDPayment     ApprovalComposer = "mcd_payment"
)

// ArgumentFormat is how a summary placeholder formats its argument.
type ArgumentFormat string

const (
	FormatText ArgumentFormat = ""
	FormatTrim ArgumentFormat = "trim"
	FormatInt  ArgumentFormat = "int"
)

// RenderSummary fills the Summary template in one pass; text an argument
// contributes is never scanned for further placeholders.
func (a Approval) RenderSummary(argument func(name string, format ArgumentFormat) string) string {
	template := a.Summary
	var out strings.Builder
	for {
		start := strings.IndexByte(template, '{')
		if start < 0 {
			out.WriteString(template)
			return out.String()
		}
		end := strings.IndexByte(template[start:], '}')
		if end < 0 {
			out.WriteString(template)
			return out.String()
		}
		out.WriteString(template[:start])
		name, format, _ := strings.Cut(template[start+1:start+end], ":")
		out.WriteString(argument(name, ArgumentFormat(format)))
		template = template[start+end+1:]
	}
}
