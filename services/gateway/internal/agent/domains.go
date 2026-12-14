// Composition of the agent core with its domain packages.
//
// The domain subpackages of agent (browser, documents, goals, mcd, medicine,
// weather, ...) join the core through workflowprofile interfaces and the
// core's extension points. The files named domains*.go are the composition
// layer: they are the only non-test files at the top level of agent that
// import a domain subpackage.
package agent

import (
	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	goalworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/goals"
	mailworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mail"
	mcdworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mcd"
	medicineworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/medicine"
	scheduleworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/schedule"
	weatherworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/weather"
)

func defaultWorkflowProfileRegistry() workflowProfileRegistry {
	return newWorkflowProfileRegistry(
		mcdworkflow.OrderProfile{},
		goalworkflow.Profile{},
		aiChatProfile{provider: "chatgpt"},
		aiChatProfile{provider: "claude"},
		aiChatProfile{provider: "gemini"},
		aiChatProfile{provider: "grok"},
		medicineworkflow.BoxQueryProfile{},
		medicineworkflow.BoxEditProfile{},
		medicineworkflow.DrugInfoProfile{},
		conversationAnswerProfile{},
		browserInternetSearchProfile{},
		weatherworkflow.Profile{},
		browserworkflow.BrowserAutomationProfile{},
		browserworkflow.BrowserPageReadProfile{},
		// browser.interaction r5 routes new requests; r4 stays registered
		// so its paused runs resume on the revision they started with.
		browserworkflow.BrowserInteractionLoopProfile{},
		browserworkflow.BrowserInteractionProfile{},
		mailworkflow.BrowserProfile{},
		documentworkflow.ReadProfile{},
		documentworkflow.EditProfile{},
		localMindReadProfile{},
		localMindWriteProfile{},
		localMindQueryProfile{},
		localMindCancelProfile{},
		scheduleworkflow.ManageProfile{},
		codingAgentManageProfile{},
		mailworkflow.QueryProfile{},
	)
}
