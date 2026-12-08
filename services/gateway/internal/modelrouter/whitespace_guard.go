package modelrouter

import (
	"errors"
	"fmt"
)

// Whitespace runaway: under a strict JSON schema the decoder may only allow
// whitespace when the model wants to emit something the grammar forbids (a
// field it cannot write, a closing quote in the wrong place). The model then
// pads with spaces, tabs or newlines until max_tokens, which at the measured
// decode speed costs minutes and still ends in output that cannot be parsed.
// The guard stops such a call early; the router retries it once and otherwise
// reports it like any other incomplete output.
const (
	// No well-formed JSON value needs this much consecutive whitespace
	// between tokens; pretty-printed indentation stays far below it.
	maxStructuralWhitespaceRun = 256
	// Inside a string value whitespace can be content, so the bound is
	// looser, but a run this long is still padding rather than text.
	maxStringWhitespaceRun = 2048
)

// FinishWhitespaceRunaway is the IncompleteOutputError finish reason of a
// strict-schema call that ran away twice in a row (the router already retried).
const FinishWhitespaceRunaway = "whitespace_runaway"

// WhitespaceRunawayError reports a strict-schema completion that degenerated
// into whitespace. Prefix is what the model produced before it was stopped.
type WhitespaceRunawayError struct {
	Prefix string
}

func (e *WhitespaceRunawayError) Error() string {
	return fmt.Sprintf("model output degenerated into whitespace after %d bytes", len(e.Prefix))
}

// jsonWhitespaceGuard tracks the JSON lexical state of streamed content and
// the length of the current whitespace run.
type jsonWhitespaceGuard struct {
	inString bool
	escaped  bool
	run      int
}

// Feed consumes the next piece of content and reports whether the output has
// run away.
func (g *jsonWhitespaceGuard) Feed(text string) bool {
	for _, char := range text {
		if g.inString {
			switch {
			case g.escaped:
				g.escaped = false
				g.run = 0
			case char == '\\':
				g.escaped = true
				g.run = 0
			case char == '"':
				g.inString = false
				g.run = 0
			case char == ' ' || char == '\t' || char == '\n' || char == '\r':
				g.run++
				if g.run > maxStringWhitespaceRun {
					return true
				}
			default:
				g.run = 0
			}
			continue
		}
		switch char {
		case ' ', '\t', '\n', '\r':
			g.run++
			if g.run > maxStructuralWhitespaceRun {
				return true
			}
		case '"':
			g.inString = true
			g.run = 0
		default:
			g.run = 0
		}
	}
	return false
}

// retryWhitespaceRunaway runs a strict-schema completion and repeats it once
// when it ran away. A second runaway is reported as incomplete output, the
// same error the call would have ended with at max_tokens.
func retryWhitespaceRunaway(call func() (string, string, tokenUsage, error)) (string, string, tokenUsage, error) {
	content, finishReason, usage, err := call()
	var runaway *WhitespaceRunawayError
	if !errors.As(err, &runaway) {
		return content, finishReason, usage, err
	}
	content, finishReason, usage, err = call()
	if errors.As(err, &runaway) {
		return "", FinishWhitespaceRunaway, tokenUsage{}, &IncompleteOutputError{FinishReason: FinishWhitespaceRunaway}
	}
	return content, finishReason, usage, err
}
