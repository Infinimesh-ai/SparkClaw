package toolspec

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestSpecsAreCompleteAndUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, spec := range All() {
		if seen[spec.Name] {
			t.Errorf("tool %q is declared twice", spec.Name)
		}
		seen[spec.Name] = true
		switch spec.Risk {
		case app.RiskRead, app.RiskDraft, app.RiskReversible, app.RiskDangerous:
		default:
			t.Errorf("tool %q has unknown risk %q", spec.Name, spec.Risk)
		}
		if spec.ResultCategory == "" {
			t.Errorf("tool %q has no result category", spec.Name)
		}
		if spec.RequiresApproval && spec.Approval.Summary == "" && spec.Approval.Composer == ComposerNone {
			t.Errorf("tool %q requires approval but declares no approval wording", spec.Name)
		}
		if spec.Approval.Summary != "" && spec.Approval.Composer != ComposerNone {
			t.Errorf("tool %q declares both a summary template and a composer", spec.Name)
		}
	}
	if len(Names()) != len(seen) {
		t.Fatalf("Names() = %d, want %d", len(Names()), len(seen))
	}
}

func TestLookupReturnsACopy(t *testing.T) {
	spec, ok := Lookup(BrowserClick)
	if !ok || len(spec.OperatorControls) != 2 {
		t.Fatalf("browser.click spec = %#v", spec)
	}
	spec.OperatorControls[0] = app.OperatorControlShellCommands
	again, _ := Lookup(BrowserClick)
	if again.OperatorControls[0] != app.OperatorControlWebAccess {
		t.Fatal("Lookup exposed the shared operator controls")
	}
	if _, ok := Lookup("code.apply_patch"); ok {
		t.Fatal("retired tool resolved")
	}
}

func TestRenderSummaryFillsPlaceholdersInOnePass(t *testing.T) {
	args := map[string]string{"path": " /w/a.pptx ", "operation": "{path}", "slide_index": "3"}
	render := func(template string) string {
		return Approval{Summary: template}.RenderSummary(func(name string, format ArgumentFormat) string {
			value := args[name]
			switch format {
			case FormatTrim:
				return strings.TrimSpace(value)
			case FormatInt:
				return fmt.Sprint(len(value))
			}
			return value
		})
	}
	for template, want := range map[string]string{
		"对 PDF 文档执行 {operation} 操作：{path}":            "对 PDF 文档执行 {path} 操作： /w/a.pptx ",
		"复制演示文稿第 {slide_index:int} 页：{path:trim}":     "复制演示文稿第 1 页：/w/a.pptx",
		"Write sensitive memory after owner approval": "Write sensitive memory after owner approval",
		"unterminated {path": "unterminated {path",
		"{missing}":          "",
	} {
		if got := render(template); got != want {
			t.Errorf("render(%q) = %q, want %q", template, got, want)
		}
	}
}

func TestApprovalActionsBelongToApprovalTools(t *testing.T) {
	withAction := []string{}
	for _, spec := range All() {
		if spec.Approval.Action != "" {
			withAction = append(withAction, spec.Name)
		}
	}
	slices.Sort(withAction)
	want := []string{DOCXDeleteParagraph, DOCXInsertParagraph, DOCXReplaceParagraph, DOCXSetTextStyle, FileDelete, MemoryWriteSensitive, OfficeReplaceText, ShellExecSandboxed}
	slices.Sort(want)
	if !slices.Equal(withAction, want) {
		t.Fatalf("tools with a channel action phrase = %v, want %v", withAction, want)
	}
}
