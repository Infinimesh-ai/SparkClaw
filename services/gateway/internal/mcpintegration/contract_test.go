package mcpintegration

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpclient"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

func contractTestTool(name string) mcpclient.DiscoveredTool {
	return mcpclient.DiscoveredTool{RemoteName: name, Tool: mcpclient.Tool{
		Name: name, Description: "documentation is ignored",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"id": map[string]any{"type": "string", "description": "ignored", "default": "x"},
		}},
		Annotations: map[string]any{"readOnlyHint": true},
	}}
}

func contractTestContract(names ...string) Contract {
	contract := Contract{}
	for _, name := range names {
		contract.Tools = append(contract.Tools, ToolContract{
			Name:        name,
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}},
			Annotations: map[string]any{"readOnlyHint": true},
		})
	}
	return contract
}

func violationRules(report ContractReport) []string {
	rules := []string{}
	for _, violation := range report.Violations {
		rules = append(rules, violation.Tool+":"+violation.Rule)
	}
	return rules
}

func TestValidateContractAcceptsExactToolsIgnoringDocumentation(t *testing.T) {
	report := ValidateContract(contractTestContract("a", "b"), []mcpclient.DiscoveredTool{contractTestTool("b"), contractTestTool("a")})
	if report.Refused() || len(report.Violations) != 0 || len(report.Accepted) != 2 || report.Accepted[0].RemoteName != "b" {
		t.Fatalf("exact contract was not accepted: %#v", report)
	}
}

func TestValidateContractDisablesUnknownTools(t *testing.T) {
	report := ValidateContract(contractTestContract("a"), []mcpclient.DiscoveredTool{contractTestTool("a"), contractTestTool("extra")})
	if report.Refused() || len(report.Accepted) != 1 || report.Accepted[0].RemoteName != "a" {
		t.Fatalf("unknown tool refused the server or reached registration: %#v", report)
	}
	if !slices.Equal(violationRules(report), []string{"extra:" + ViolationUnknownTool}) || !report.Violations[0].Disabled {
		t.Fatalf("unknown tool diagnostic: %#v", report.Violations)
	}
}

func TestValidateContractRefusesDriftMissingAndDuplicateTools(t *testing.T) {
	drifted := contractTestTool("a")
	drifted.Tool.InputSchema = map[string]any{"type": "object", "additionalProperties": true}
	drifted.Tool.OutputSchema = map[string]any{"type": "object"}
	drifted.Tool.Annotations = map[string]any{"readOnlyHint": false}
	report := ValidateContract(contractTestContract("a", "b", "c"), []mcpclient.DiscoveredTool{
		drifted, contractTestTool("b"), contractTestTool("b"),
	})
	want := []string{
		"a:" + ViolationInputSchema, "a:" + ViolationOutputSchema, "a:" + ViolationAnnotations,
		"b:" + ViolationDuplicateTool, "c:" + ViolationMissingTool,
	}
	if !report.Refused() || report.Accepted != nil || !slices.Equal(violationRules(report), want) {
		t.Fatalf("contract drift report=%v accepted=%d", violationRules(report), len(report.Accepted))
	}
}

type contractTestProfile struct {
	tools      []mcpclient.DiscoveredTool
	registered []string
}

func (*contractTestProfile) Source() string { return "mcp.contract-test" }
func (*contractTestProfile) Lifecycle() Lifecycle {
	return Lifecycle{Interval: time.Hour, ClearOnFailure: true, Unlisted: true}
}
func (*contractTestProfile) Describe() Status {
	return Status{Name: "contract-test", State: "configured"}
}
func (*contractTestProfile) Contract() Contract                                     { return contractTestContract("a") }
func (*contractTestProfile) Cleared()                                               {}
func (*contractTestProfile) Published(Discovery, []toolhub.DynamicToolRegistration) {}
func (p *contractTestProfile) Discover(context.Context) (Discovery, error) {
	return Discovery{Tools: p.tools}, nil
}
func (p *contractTestProfile) Registrations(discovery Discovery) ([]toolhub.DynamicToolRegistration, error) {
	p.registered = nil
	registrations := []toolhub.DynamicToolRegistration{}
	for _, tool := range discovery.Tools {
		p.registered = append(p.registered, tool.RemoteName)
		registrations = append(registrations, toolhub.DynamicToolRegistration{
			Definition: app.ToolDefinition{
				Name: "contract_test." + tool.RemoteName, Title: tool.RemoteName, Description: "contract test",
				InputSchema: map[string]any{"type": "object"}, Risk: app.RiskRead, Idempotent: true, TimeoutMS: 1000, Sandbox: "forbidden", Audit: "always",
			},
			RemoteName: tool.RemoteName,
			Execute: func(context.Context, map[string]any, string, string) (toolhub.Result, error) {
				return toolhub.Result{}, nil
			},
		})
	}
	return registrations, nil
}

func TestManagerValidatesProfileContractBeforeRegistration(t *testing.T) {
	cfg := config.Default()
	hub := toolhub.New(cfg, store.NewMemoryStore())
	defer hub.Close()
	manager := New(nil, hub, nil)
	profile := &contractTestProfile{tools: []mcpclient.DiscoveredTool{contractTestTool("a"), contractTestTool("unknown")}}
	if err := manager.AddProfile("contract-test", profile); err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.Sync(t.Context(), "contract-test"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(profile.registered, []string{"a"}) {
		t.Fatalf("profile registered tools outside its contract: %v", profile.registered)
	}
	status, _ := manager.Status("contract-test")
	if status.State != "connected" || status.ToolCount != 1 || len(status.ContractViolations) != 1 || !status.ContractViolations[0].Disabled {
		t.Fatalf("disabled tool status: %#v", status)
	}

	profile.tools = []mcpclient.DiscoveredTool{contractTestTool("unknown")}
	_, _, err := manager.Sync(t.Context(), "contract-test")
	var contractErr *ContractError
	if !errors.Is(err, ErrContractMismatch) || !errors.As(err, &contractErr) || len(contractErr.Violations) != 2 {
		t.Fatalf("missing contract tool was not refused: %v", err)
	}
	if _, ok := hub.Definition("contract_test.a"); ok {
		t.Fatal("refused server kept its previously published tools")
	}
	status, _ = manager.Status("contract-test")
	if status.State != "contract_invalid" || status.ErrorCode != "contract_mismatch" || status.ToolCount != 0 {
		t.Fatalf("refused server status: %#v", status)
	}
}
