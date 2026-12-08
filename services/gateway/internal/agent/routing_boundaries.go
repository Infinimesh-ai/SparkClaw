package agent

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

// routingBoundaryPair is one confusion pair of semantic candidates. ToB is
// shown on A and describes the requests that belong to B instead; ToA is shown
// on B and describes the requests that belong to A. Keeping both directions in
// one row makes this table the reviewable confusion matrix of the router:
// each workflow owns what it does, and this table owns how neighbours differ.
type routingBoundaryPair struct {
	A, B     string
	ToB, ToA string
}

var routingBoundaryPairs = []routingBoundaryPair{
	// Medicine.
	{A: "medicine.drug_info#answer", B: "medicine.box_query#advise",
		ToB: "Symptoms with a question about what to take or do, and questions that explicitly mention medicines in the owner's own box.",
		ToA: "Medicine facts and interactions, including drugs the owner is taking, when the request does not explicitly mention the owner's box."},
	{A: "medicine.drug_info#answer", B: "medicine.box_query#read",
		ToB: "What the owner has in the box, how much is left, expiry, or where it is kept.",
		ToA: "General facts about a named medicine, such as side effects, dosing, or price."},
	{A: "medicine.drug_info#answer", B: "browser.internet_search#search",
		ToB: "Medical news, public-health policy, and health questions that are not about a named medicine.",
		ToA: "Any question about a named medicine, medicine class, or common medical supply, including price, availability, recalls, and interactions, even when current sources are needed."},
	{A: "medicine.drug_info#answer", B: "conversation.answer#answer",
		ToB: "A plain report of having taken a medicine, with no question.",
		ToA: "Questions about a named medicine or medicine class, even stable ones or ones that refuse searching."},
	{A: "medicine.box_query#advise", B: "browser.internet_search#search",
		ToB: "Medical news, policy, or research that is not about treating the owner's current symptoms.",
		ToA: "Symptoms with a question about what medicine or care to use."},
	{A: "medicine.box_query#advise", B: "conversation.answer#answer",
		ToB: "How an illness works in general, without asking what to take.",
		ToA: "Symptoms with a question about what medicine or care to use."},
	{A: "medicine.box_query#advise", B: "schedule.manage#create",
		ToB: "Asking to be reminded to take a medicine later.",
		ToA: "Asking what to take for symptoms now."},
	{A: "medicine.box_query#read", B: "medicine.box_edit#create",
		ToB: "Recording medicines that were just bought or are not yet in the box.",
		ToA: "Asking whether a medicine is in the box, without adding it."},
	{A: "medicine.box_query#read", B: "medicine.box_edit#edit",
		ToB: "Instructions to change a quantity, expiry, location, or note.",
		ToA: "Asking how much is left or where it is, without changing it."},
	{A: "medicine.box_query#read", B: "medicine.box_edit#delete",
		ToB: "Removing a medicine record.",
		ToA: "Listing expired or stocked medicines without removing them."},
	{A: "medicine.box_edit#create", B: "medicine.box_edit#edit",
		ToB: "Changing fields of medicines already in the box.",
		ToA: "Adding medicines that are not yet recorded."},
	{A: "medicine.box_edit#edit", B: "medicine.box_edit#delete",
		ToB: "Removing a whole medicine record.",
		ToA: "Reducing a quantity while keeping the record."},
	{A: "medicine.box_edit#edit", B: "conversation.answer#answer",
		ToB: "Saying a medicine was taken without asking to deduct it.",
		ToA: "An explicit instruction to deduct or update medicine-box records."},

	// Public facts, weather and later actions.
	{A: "browser.weather#read", B: "browser.internet_search#search",
		ToB: "Weather alerts, news, history, air quality, and comparisons of several places.",
		ToA: "Current conditions or a short forecast for exactly one place."},
	{A: "browser.weather#read", B: "schedule.manage#create",
		ToB: "Checking the weather at a later time or on a schedule.",
		ToA: "Checking one place's weather now."},
	{A: "browser.internet_search#search", B: "schedule.manage#create",
		ToB: "Running a search at a later time or on a schedule.",
		ToA: "Searching public information now."},
	{A: "browser.internet_search#search", B: "conversation.answer#answer",
		ToB: "Greetings, settled concepts, creative writing, reasoning over supplied text, and requests that refuse searching, except about named medicines.",
		ToA: "Facts that may have changed since training (news, prices, officeholders, software versions and support), legal, labor, tax, or financial decisions, and explicit requests to search or cite sources."},
	{A: "browser.internet_search#search", B: "browser.page_read#read",
		ToB: "Reading or summarizing one given URL or named web page.",
		ToA: "Open-ended questions that need several sources, and collecting what an official site currently sells or charges."},
	{A: "browser.internet_search#search", B: "browser.automation#open",
		ToB: "Only opening or showing a website.",
		ToA: "Finding facts, prices, or news on the web."},
	{A: "browser.internet_search#search", B: "localmind.read#delegate_read",
		ToB: "Research explicitly handed to LocalMind.",
		ToA: "Web research that does not name LocalMind."},
	{A: "browser.internet_search#search", B: "dining.mcd_order#order",
		ToB: "Placing a new McDonald's order.",
		ToA: "Public facts about McDonald's, such as menus, prices, or offers, without ordering."},

	// Managed browser.
	{A: "browser.automation#open", B: "browser.interaction#interact",
		ToB: "Clicking, or entering a section inside a site such as an inbox, drafts, or details.",
		ToA: "Only opening or switching to one URL or site."},
	{A: "browser.automation#open", B: "browser.page_read#read",
		ToB: "Reading, summarizing, or extracting a page's content.",
		ToA: "Only opening or showing a page without reading it."},
	{A: "browser.automation#open", B: "browser.email#read",
		ToB: "Reading an email from the configured mailbox.",
		ToA: "Only opening the mailbox web page."},
	{A: "browser.interaction#interact", B: "browser.form_draft#draft",
		ToB: "Typing or selecting values in form fields.",
		ToA: "Clicking buttons, links, or tabs."},
	{A: "browser.email#read", B: "email.query#search",
		ToB: "Finding, listing or counting mail already synchronized to this device.",
		ToA: "Capturing one email from the current synchronization interval with its attachments."},
	{A: "browser.email#send", B: "email.query#search",
		ToB: "Looking up or counting mail that was already received or sent.",
		ToA: "Writing and sending a new email."},
	{A: "browser.email#read", B: "browser.email#send",
		ToB: "Writing and sending a new email.",
		ToA: "Reading or collecting a received email."},
	{A: "browser.page_read#read", B: "ai_chat.chatgpt#read",
		ToB: "Exporting an existing ChatGPT conversation from its link.",
		ToA: "Reading or summarizing a public web page."},
	{A: "browser.page_read#read", B: "ai_chat.claude#read",
		ToB: "Exporting an existing Claude conversation from its link.",
		ToA: "Reading or summarizing a public web page."},
	{A: "browser.page_read#read", B: "ai_chat.gemini#read",
		ToB: "Exporting an existing Gemini conversation from its link.",
		ToA: "Reading or summarizing a public web page."},
	{A: "browser.page_read#read", B: "ai_chat.grok#read",
		ToB: "Exporting an existing Grok conversation from its link.",
		ToA: "Reading or summarizing a public web page."},
	{A: "browser.page_read#read", B: "document.read#read",
		ToB: "Workspace files and attachments.",
		ToA: "Web pages identified by URL or site name."},

	// Governed documents.
	{A: "document.read#read", B: "document.edit#transform",
		ToB: "Producing new PDF files by extracting pages into a PDF, deleting, rotating, or splitting pages.",
		ToA: "Reading, summarizing, OCR, or reading the text of a page without producing a new file."},
	{A: "document.read#read", B: "document.edit#edit",
		ToB: "Changing the content of the document.",
		ToA: "Reading or summarizing without changing anything."},
	{A: "document.edit#edit", B: "document.edit#transform",
		ToB: "Page operations on a PDF.",
		ToA: "Changing text or content in text, Word, spreadsheet, or presentation files."},
	{A: "document.read#read", B: "conversation.answer#answer",
		ToB: "General questions about images or file formats with no attached or named file.",
		ToA: "Questions about an attached or named document, image, or screenshot."},
	{A: "document.edit#edit", B: "conversation.answer#answer",
		ToB: "Rewriting text supplied in the message itself, with no document.",
		ToA: "Changes to an attached or named document."},

	// Schedules.
	{A: "schedule.manage#create", B: "conversation.answer#answer",
		ToB: "Statements about the past or present, and plans or wishes with no specific future date or time.",
		ToA: "Requests to remind, notify, or act later, and statements of the owner's own plan or appointment at a specific future date or time."},
	{A: "schedule.manage#create", B: "schedule.manage#edit",
		ToB: "Changing the time or content of an existing task.",
		ToA: "Setting up a new reminder or task."},
	{A: "schedule.manage#read", B: "schedule.manage#edit",
		ToB: "Changing a listed task.",
		ToA: "Only listing or viewing tasks."},
	{A: "schedule.manage#read", B: "schedule.manage#delete",
		ToB: "Cancelling a task.",
		ToA: "Listing tasks without cancelling them."},
	{A: "schedule.manage#edit", B: "schedule.manage#delete",
		ToB: "Stopping a task entirely.",
		ToA: "Postponing or changing a task while keeping it."},
	{A: "schedule.manage#delete", B: "localmind.cancel#cancel_task",
		ToB: "Cancelling a LocalMind task.",
		ToA: "Cancelling a reminder or scheduled task."},
	{A: "schedule.manage#read", B: "localmind.query#query_task",
		ToB: "The status or result of a LocalMind task.",
		ToA: "Listing reminders or scheduled tasks."},

	// LocalMind.
	{A: "localmind.cancel#cancel_task", B: "localmind.query#query_task",
		ToB: "Checking a task's status or result.",
		ToA: "Stopping the task."},
	{A: "localmind.read#delegate_read", B: "localmind.write#delegate_write",
		ToB: "Creating, updating, renaming, converting, exporting, or deleting content.",
		ToA: "Reading, researching, comparing, or summarizing without changes."},
	{A: "localmind.read#delegate_read", B: "localmind.query#query_task",
		ToB: "Asking about an existing task's status or result.",
		ToA: "Handing LocalMind new reading or research work."},
	{A: "localmind.read#delegate_read", B: "conversation.answer#answer",
		ToB: "Questions not handed to LocalMind, including what LocalMind is.",
		ToA: "Work explicitly handed to LocalMind."},

	// Goals (目标): long-running goals followed every day.
	{A: "goal.manage#create", B: "schedule.manage#create",
		ToB: "A one-off or recurring reminder at a set time, with nothing to research or track.",
		ToA: "Setting up a long-running goal that SparkClaw follows, researches or reports on every day."},
	{A: "goal.manage#create", B: "browser.internet_search#search",
		ToB: "Asking for today's facts once, without asking to keep following them.",
		ToA: "Asking SparkClaw to keep tracking a topic every day as a goal."},
	{A: "goal.manage#view", B: "browser.internet_search#search",
		ToB: "Public facts asked without referring to one of the owner's goals.",
		ToA: "How one of the owner's existing goals is going or what its last check found."},
	{A: "goal.manage#view", B: "schedule.manage#read",
		ToB: "Listing reminders and scheduled tasks.",
		ToA: "Progress or findings of an existing goal."},
	{A: "goal.manage#edit", B: "schedule.manage#edit",
		ToB: "Changing the time or text of a reminder.",
		ToA: "Changing a goal's name, brief, daily check time or focus conditions."},
	{A: "goal.manage#view", B: "goal.manage#edit",
		ToB: "Changing a goal's settings.",
		ToA: "Reading a goal's progress without changing it."},
	{A: "goal.manage#update", B: "conversation.answer#answer",
		ToB: "Everyday remarks and statements that do not advance a plan goal.",
		ToA: "Reporting a measurable fact that advances one of the owner's plan goals, such as distance run, weight or money saved."},
	{A: "goal.manage#update", B: "medicine.box_edit#edit",
		ToB: "Taking or using up a medicine from the box.",
		ToA: "Reporting progress on a plan goal."},
	{A: "goal.manage#discuss", B: "conversation.answer#answer",
		ToB: "General questions that do not mention one of the owner's goals.",
		ToA: "Advice or discussion that explicitly refers to one of the owner's goals or its reports."},
	{A: "goal.manage#discuss", B: "goal.manage#view",
		ToB: "Only asking how the goal is going.",
		ToA: "Asking for analysis, advice or an adjustment discussion about a goal."},

	// Coding agents and dining.
	{A: "coding.agent_manage#read", B: "coding.agent_manage#interact",
		ToB: "Creating, starting, messaging, stopping, or cancelling coding-agent work.",
		ToA: "Listing or inspecting tasks, sessions, machines, or transcripts."},
	{A: "coding.agent_manage#read", B: "conversation.answer#answer",
		ToB: "SparkClaw's own chat history and general programming questions.",
		ToA: "The owner's coding-agent tasks, sessions, machines, or transcripts."},
	{A: "dining.mcd_order#order", B: "conversation.answer#answer",
		ToB: "Brand facts, calories, and nutrition.",
		ToA: "A new McDonald's order."},
}

// attachRoutingBoundaries copies the boundary table onto the registered
// variants and returns the pairs it skipped because a side is not registered.
// A registry may hold only some Workflows (a source-limited or test
// registry), so a pair applies only when both sides exist; the default
// registry must resolve every pair, which TestRoutingBoundaryPairsResolve
// enforces so a renamed or removed variant cannot leave a dead pair behind.
func attachRoutingBoundaries(registrations []semanticrouting.Registration, pairs []routingBoundaryPair) []routingBoundaryPair {
	type variantRef struct{ registration, variant int }
	refs := make(map[string]variantRef)
	for r := range registrations {
		for v := range registrations[r].Semantics.Variants {
			id := string(registrations[r].Capability) + "#" + registrations[r].Semantics.Variants[v].Key
			refs[id] = variantRef{registration: r, variant: v}
		}
	}
	add := func(ref variantRef, to, rule string) {
		variants := registrations[ref.registration].Semantics.Variants
		variants[ref.variant].Boundaries = append(variants[ref.variant].Boundaries, semanticrouting.Boundary{To: to, Rule: rule})
	}
	var skipped []routingBoundaryPair
	for _, pair := range pairs {
		a, aOK := refs[pair.A]
		b, bOK := refs[pair.B]
		if !aOK || !bOK {
			skipped = append(skipped, pair)
			continue
		}
		add(a, pair.B, pair.ToB)
		add(b, pair.A, pair.ToA)
	}
	return skipped
}
