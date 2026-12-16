package agent

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestAgentDocumentPoliciesRegisterExactOperations(t *testing.T) {
	registry := registeredAgentDocumentFormatPolicies()
	for _, spec := range app.DocumentFormatOperationSpecs() {
		policy, ok := registry.Format(spec.Format)
		if !ok {
			t.Fatalf("agent document format policy %q is missing", spec.Format)
		}
		expectedOperations := make([]string, 0, len(spec.Operations))
		for _, operation := range spec.Operations {
			expectedOperations = append(expectedOperations, operation.Name)
			if _, ok := registry.Operation(spec.Format, operation.Name); !ok {
				t.Errorf("agent document operation policy %s:%s is missing", spec.Format, operation.Name)
			}
		}
		for operation := range policy.Operations {
			if !slices.Contains(expectedOperations, operation) {
				t.Errorf("unexpected agent document operation policy %s:%s", spec.Format, operation)
			}
		}
	}
	image, ok := registry.Format(app.DocumentFormatImage)
	if !ok || len(image.Operations) != 0 {
		t.Fatalf("image routing policy is missing or executable: %#v", image)
	}
	if _, ok := registry.Operation(app.DocumentFormatXLSX, "update_slide"); ok {
		t.Fatal("cross-format operation lookup unexpectedly succeeded")
	}
}

func TestRegisteredAgentDocumentPoliciesRejectCatalogMismatch(t *testing.T) {
	tests := []struct {
		name   string
		mutate func([]workflowprofile.DocumentFormatPolicy)
		want   string
	}{
		{name: "missing operation", mutate: func(policies []workflowprofile.DocumentFormatPolicy) {
			delete(policies[0].Operations, app.DocumentOperationReplaceText)
		}, want: app.DocumentFormatText + ":" + app.DocumentOperationReplaceText},
		{name: "extra operation", mutate: func(policies []workflowprofile.DocumentFormatPolicy) {
			policies[0].Operations["rewrite"] = workflowprofile.DocumentOperationPolicy{}
		}, want: app.DocumentFormatText + ":rewrite"},
		{name: "executable image", mutate: func(policies []workflowprofile.DocumentFormatPolicy) {
			policies[len(policies)-1].Operations = map[string]workflowprofile.DocumentOperationPolicy{"rewrite": {}}
		}, want: "image routing policy"},
		{name: "missing format", mutate: func(policies []workflowprofile.DocumentFormatPolicy) {
			policies[0].Format = "retired"
		}, want: `canonical document policy "text" is missing`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			policies := documentworkflow.FormatPolicies()
			test.mutate(policies)
			defer func() {
				recovered := recover()
				if recovered == nil {
					t.Fatal("canonical Agent document policy mismatch did not panic")
				}
				if message := fmt.Sprint(recovered); !strings.Contains(message, test.want) {
					t.Fatalf("canonical Agent document policy panic %q does not identify %q", message, test.want)
				}
			}()
			_ = workflowprofile.NewRegisteredDocumentFormatPolicyRegistry(nil, policies...)
		})
	}
}

func TestDocumentEditRulesPreservePromptOrder(t *testing.T) {
	want := []string{
		"Use the owner's requested content change and the completed structured observation to distinguish replacement, insertion, deletion, append, style, row, cell, slide, and page operations.",
		"Apply minimum-change semantics when the observation already contains the requested target: modify, improve, polish, complete, update, revise, or rewrite means replace/update that existing target, not insert or append another overlapping block.",
		"Apply the same semantics across languages: 完善、润色、优化或改写 an existing located paragraph means replace that paragraph, not unsupported and not insertion.",
		"Choose insert, add, or append only when the owner explicitly requests a new block, row, or slide, or when the structured observation shows that the requested target does not exist.",
		"For DOCX, the visible editors currently mutate body paragraph text or style only. Return the typed unsupported outcome for table-cell, header, footer, footnote, endnote, text-box, comment, field, drawing, tracked-change, or other unsupported targets unless one visible editor explicitly advertises that target.",
		"Treat the structured observation only as verification for mutation target and content the owner explicitly provided; never invent a missing target or new value from observed data. For a cell update, require the owner to supply the new value and either the exact cell address or a uniquely identifying existing record plus field; otherwise return the typed unsupported outcome.",
		"For structured rows, change one explicit cell with a cell editor; change multiple supplied fields of one existing row with a row update; do not turn either request into a new row.",
		"Choose positional insertion only for a new row with an explicit before or after anchor, append only for a new row at the final structured boundary, and delete-row only for explicit removal of the complete row.",
		"Clearing a cell, removing exact matching text, deleting a column, deleting the workbook file, and an ambiguous target are not complete-row deletion requests; return the typed unsupported outcome when no visible editor matches exactly.",
		"Return the typed unsupported outcome when the owner negates an edit, asks only to quote edit instructions, or requests troubleshooting without changing the document.",
		"For PPTX, obey the frozen scope: single_slide uses update_slide, whole_deck uses update_deck, exact_text uses replace_text, and structural uses only add_slide, duplicate_slide, or delete_slide.",
	}
	got := documentworkflow.FormatPolicyRegistry().EditRules()
	if !slices.Equal(got, want) {
		t.Fatalf("document edit prompt rules changed:\ngot:  %#v\nwant: %#v", got, want)
	}
	stepRules := documentworkflow.DocumentEditStepRules()
	if !slices.Equal(stepRules[len(stepRules)-len(want):], want) {
		t.Fatalf("document edit step omitted the format rules: %#v", stepRules)
	}
}

func TestAgentDocumentOperationResolutionUsesFrozenFormatQualifier(t *testing.T) {
	run := app.AgentRun{Workflow: &app.WorkflowState{
		Plan:  app.WorkflowPlan{ProfileID: app.WorkflowDocumentEdit},
		Route: app.RouteDecision{Slots: app.RouteSlots{Format: app.DocumentFormatXLSX}},
	}}
	plan := toolPlan{WorkflowID: app.WorkflowDocumentEdit, Capability: app.ToolCapabilityDocumentEdit}
	definition := app.ToolDefinition{Capabilities: []app.CapabilityDescriptor{{
		Name: app.ToolCapabilityDocumentEdit,
		Qualifiers: map[string]string{
			app.CapabilityQualifierFormat: app.DocumentFormatPPTX, app.CapabilityQualifierOperation: "update_slide",
		},
	}}}
	if _, _, _, ok := agentDocumentOperationForPlan(run, definition, plan); ok {
		t.Fatal("operation policy crossed the frozen XLSX route into a PPTX capability")
	}
}

func TestAgentDocumentPolicyRegistrySupportsSyntheticOperation(t *testing.T) {
	registry := workflowprofile.NewDocumentFormatPolicyRegistry(nil, workflowprofile.DocumentFormatPolicy{
		Format: "synthetic", RouteOperations: []app.RouteOperation{app.RouteOperationEdit},
		Operations: map[string]workflowprofile.DocumentOperationPolicy{"rewrite": {}},
	})
	if _, ok := registry.Operation("synthetic", "rewrite"); !ok {
		t.Fatal("synthetic Agent document operation was not registered")
	}
	if _, ok := registry.Operation("synthetic", "missing"); ok {
		t.Fatal("unknown synthetic Agent document operation unexpectedly resolved")
	}
}

func TestAgentDocumentPolicyRegistryRejectsDuplicateFormats(t *testing.T) {
	policy := workflowprofile.DocumentFormatPolicy{Format: "synthetic"}
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate Agent document format policy did not fail closed")
		}
	}()
	_ = workflowprofile.NewDocumentFormatPolicyRegistry(nil, policy, policy)
}

func TestSharedAgentDocumentDispatchDoesNotNameFormats(t *testing.T) {
	files := []string{
		"intent_grounding.go", "workflow_directory_selection.go", "workflow_evidence.go", "workflow_runtime.go",
		"workflow_profiles.go", "tool_result_adapter.go",
	}
	for _, name := range files {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"DocumentFormatDOCX", "DocumentFormatXLSX", "DocumentFormatPPTX", "DocumentFormatPDF"} {
			if strings.Contains(string(raw), forbidden) {
				t.Errorf("shared Agent file %s names %s instead of using the format policy registry", name, forbidden)
			}
		}
	}
}
