package agent

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

// A provided task that no granted capability serves is answered in words: the
// model uses the submitted context and says what it could not do. Only a
// request whose whole point is an effect still fails.

const (
	conversationAnswerCandidateID = string(app.CapabilityConversationAnswer) + "#answer"

	// reasonAnsweredInWords marks a route that fell back to words; the need
	// follows the colon.
	reasonAnsweredInWords = "answered_in_words"
	// ReasonExternalDeliveryUnsupported ends a provided task that asks to
	// send something to another recipient; its caller delivers results.
	ReasonExternalDeliveryUnsupported = "external_delivery_unsupported"
)

var errConversationCandidateMissing = errors.New("the conversation answer candidate is missing")

// unservedNeed is what an unserved request of a provided task needs, as the
// routing model reads it.
type unservedNeed string

const (
	needWords unservedNeed = "words"
	// needSchedule is answered in words too. It is a choice of its own so that
	// the model does not read a reminder as a change.
	needSchedule unservedNeed = "schedule"
	needChange   unservedNeed = "change"
	needSend     unservedNeed = "send"
)

// providedTaskRoutingRule completes the routing prompt of provided tasks.
const providedTaskRoutingRule = `
This request comes from a host system that keeps the owner's long-term memory and has already saved everything the owner said. When the owner tells a fact or plan to remember, note or record (记住, 记一下, 备忘), choose conversation.answer, which confirms it; do so also when the request suggests a document or a reminder only as a possible way to record it.
"Task context from the owner's memory" and the conversation background hold what the owner said before, including private facts. When they already contain the answer, choose conversation.answer; the rules about private evidence and about searching do not apply to it.
Asking the owner's own question about something they may have told you before is served by conversation.answer even when the context does not contain it.
A request to do something at a later time or repeatedly needs a scheduling candidate; when none is listed, return no_route.
Results cannot be sent to another person, account or app unless a listed candidate sends them; otherwise a request to do so is no_route. Writing the text of a message or email without sending it is conversation.answer.
Every no_route names in "needs" what the request needs: "schedule" for a reminder, alarm, appointment or anything to run later or repeatedly (提醒, 闹钟, 日程); "send" when its point is to send a message, email or file to someone else; "change" when its point is to create, modify, delete or operate a file, page, app, order or device now, so that words alone are worthless; "words" for everything else, including questions, lookups, reading and notes.`

// splitSkipRunes bounds the requests of a provided task that are split. The
// split copies the request word by word, which on a slow model takes longer
// than its timeout for a long text.
const splitSkipRunes = 300

// skipsRequestSplit reports a provided task whose request the routing decision
// reads whole: it names no delivery, or it is too long to be copied in time.
func skipsRequestSplit(run app.AgentRun, request string) bool {
	return providedTaskRun(run) && (!requestNamesDelivery(request) || utf8.RuneCountInString(request) > splitSkipRunes)
}

// wordsRoute is the conversation route a provided task falls back to.
func (r Runtime) wordsRoute(content string, need unservedNeed) (app.RouteDecision, error) {
	candidate, ok := r.semanticRouter.graph.Candidate(conversationAnswerCandidateID)
	if !ok {
		return app.RouteDecision{}, errConversationCandidateMissing
	}
	route := app.RouteDecision{
		SchemaVersion: app.RouteDecisionSchemaVersion, CatalogRevision: r.capabilities.Revision(),
		Status: app.RouteMatched, CapabilityPath: slices.Clone(candidate.CapabilityPath), Reason: reasonAnsweredInWords + ": " + string(need),
		Slots: app.RouteSlots{Operation: candidate.Route.Operation, FactScope: candidate.Route.FactScope},
	}
	if node, ok := r.capabilities.Node(candidate.Capability); ok && node.Route != nil && node.Route.RequireQuery {
		route.Slots.Query = content
	}
	return route, r.capabilities.ValidateDecision(route)
}

// unservedRoute decides how a provided task ends that no granted capability
// serves.
func (r Runtime) unservedRoute(content string, need unservedNeed) (app.RouteDecision, error) {
	switch need {
	case needSend:
		return r.terminalRouting(app.RouteBlocked, ReasonExternalDeliveryUnsupported).Route, nil
	case needChange:
		return r.terminalRouting(app.RouteBlocked, reasonCapabilityNotGranted).Route, nil
	case "":
		return r.wordsRoute(content, needWords)
	default:
		return r.wordsRoute(content, need)
	}
}

// routeNeedOf reads the need of a route that was matched but has no tool.
func routeNeedOf(route app.RouteDecision) unservedNeed {
	if routeTargetsCapability(route, app.CapabilityScheduleManage) {
		return needSchedule
	}
	switch route.Slots.Operation {
	case app.RouteOperationCreate, app.RouteOperationEdit, app.RouteOperationTransform, app.RouteOperationDelete,
		app.RouteOperationInteract, app.RouteOperationSend, app.RouteOperationPublish:
		return needChange
	default:
		return needWords
	}
}

func isConversationAnswerCandidate(candidate semanticrouting.Candidate) bool {
	return candidate.ID == conversationAnswerCandidateID
}

// providedTaskAnswerInstructions tell the answering model what the host
// already did and what this task cannot do.
func (r Runtime) providedTaskAnswerInstructions(run app.AgentRun) string {
	lines := []string{
		"The host system keeps the owner's long-term memory and has already saved what the owner said. When the owner asks to remember, note or record something, confirm in one or two sentences that it is noted, repeating the key facts in the owner's own words; add no computed date or other fact, and stop there. The note is kept for good: never say that it exists only in this conversation, that you cannot remember, or that a tool is missing. A document or reminder that the request names only as a possible way to record it needs no mention. Asking to be reminded or alerted is not a note: say that no reminder was set.",
		"\"Authorized task context\" and the conversation background are what the owner told you before. Answer from them when they cover the question. When they do not, say that you do not have that information; never guess it. Keep a relative date (下周五, tomorrow) as the owner said it and name the day they said it on; do not turn it into a calendar date, because it counts from that day and not from today.",
		"No tool ran and none can run now. Never claim or imply that you set a reminder, sent, searched, opened or changed anything. When the owner explicitly asks for something you cannot do here, say plainly that it was not done, then give whatever useful answer words can give, with at most one short suggestion. Do not list limits the owner did not touch.",
	}
	if today := workflowprofile.CurrentDateForTimezone(time.Now(), run.MessageContext.ClientTimezone); today != "" {
		lines = append(lines, "Today is "+today+".")
	}
	if r.semanticRouter != nil && r.semanticRouter.graph != nil {
		_, ungranted := r.withoutUngrantedCandidates(run, r.semanticRouter.graph.EligibleCandidates(run.MessageContext.Source.Kind))
		labels := []string{"Send messages, email or files to anyone"}
		for _, id := range ungranted {
			if candidate, ok := r.semanticRouter.graph.Candidate(id); ok && candidate.ClarifyLabel.EN != "" {
				labels = append(labels, candidate.ClarifyLabel.EN)
			}
		}
		lines = append(lines, "Not available in this task: "+strings.Join(labels, "; ")+".")
	}
	switch run.MessageContext.Route.Reason {
	case reasonAnsweredInWords + ": " + string(needSchedule):
		lines = append(lines, "Asking to be reminded or to have something done later is not a note: this request asks for that, no reminder or schedule was set, and nothing will notify the owner. Say so in the first sentence and never answer as if it were arranged. Only when the owner merely asks to note a fact or plan, confirm the note instead.")
	case reasonAnsweredInWords + ": " + string(needWords):
		lines = append(lines, "No available capability serves this request as asked. When it needs a lookup or an action, say in the first sentence what could not be done.")
	}
	return strings.Join(lines, "\n")
}
