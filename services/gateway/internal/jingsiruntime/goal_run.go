package jingsiruntime

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

// One round of a goal JingSi keeps (InfiniCenter decision 0055, draft): the
// submit carries the goal document, the result what the round changed in it.

const (
	CapabilityGoalRun = "goal_run"

	// maxGoalRunBytes bounds the submit and the status response of an
	// execution that carries a goal document; every other message keeps the
	// contract's bound.
	maxGoalRunBytes = 1 << 20
	// goalRunHeadroom leaves room for the rest of the status response: its
	// envelope, summary and result card.
	goalRunHeadroom = 192 << 10

	maxGoalHistory  = 20
	maxGoalMailNeed = goal.MaxWatchItems
	maxGoalMails    = 5
	maxGoalRecords  = 50
	maxGoalEvidence = 24
)

// GoalRunInput is the goal one execution works on. SparkClaw reads it for
// this execution only and never touches its own goal tables.
type GoalRunInput struct {
	Operation  string `json:"operation"`
	Trigger    string `json:"trigger"`
	QuestionID string `json:"question_id,omitempty"`
	Answer     string `json:"answer,omitempty"`
	Review     string `json:"review,omitempty"`
	// Document is a goal.Doc. It stays raw here so a field a newer caller
	// adds is ignored rather than refused.
	Document json.RawMessage `json:"document"`
	// History is what the caller's archive holds about earlier rounds.
	History []GoalRound `json:"history,omitempty"`
	// Mail holds the mail found for each mail watch item. An item without an
	// entry could not be looked up.
	Mail []GoalItemMail `json:"mail,omitempty"`
}

type GoalRound struct {
	At      time.Time `json:"at"`
	Title   string    `json:"title,omitempty"`
	Summary string    `json:"summary"`
}

type GoalItemMail struct {
	ItemID string     `json:"item_id"`
	Mails  []GoalMail `json:"mails"`
}

type GoalMail struct {
	RecordID  string    `json:"record_id"`
	From      string    `json:"from"`
	Subject   string    `json:"subject"`
	ArrivedAt time.Time `json:"arrived_at"`
	Summary   string    `json:"summary,omitempty"`
	Body      string    `json:"body,omitempty"`
}

// GoalRunOutput is what a round changed. The caller applies a value only
// where its own still equals From.
type GoalRunOutput struct {
	// Fields are the changed fields of the goal itself; those inside flags are
	// named flags.<name>.
	Fields  map[string]GoalFieldChange `json:"fields"`
	Items   []GoalItemChange           `json:"items"`
	Digests []json.RawMessage          `json:"digests"`
	// Card is the setup questionnaire or confirmation, as the App shows it.
	Card json.RawMessage `json:"card,omitempty"`
	// Review asks for one review of the goal: auto or close.
	Review   string         `json:"review,omitempty"`
	Evidence []GoalEvidence `json:"evidence"`
}

type GoalFieldChange struct {
	From json.RawMessage `json:"from"`
	To   json.RawMessage `json:"to"`
}

// GoalItemChange is one part of the document. A new part has only To, a
// removed one only From; a changed one has both, with just the fields that
// changed.
type GoalItemChange struct {
	Kind string                     `json:"kind"`
	ID   string                     `json:"id"`
	From map[string]json.RawMessage `json:"from,omitempty"`
	To   map[string]json.RawMessage `json:"to,omitempty"`
}

// GoalEvidence is an excerpt of something the round fetched.
type GoalEvidence struct {
	ItemIDs   []string  `json:"item_ids"`
	Source    string    `json:"source"`
	Title     string    `json:"title,omitempty"`
	Ref       string    `json:"ref"`
	FetchedAt time.Time `json:"fetched_at"`
	Excerpt   string    `json:"excerpt,omitempty"`
}

// Doc decodes the goal document.
func (in *GoalRunInput) Doc() (goal.Doc, error) {
	var doc goal.Doc
	err := json.Unmarshal(in.Document, &doc)
	return doc, err
}

func validateGoalRun(value *GoalRunInput, capabilities []string) error {
	if value == nil {
		return nil
	}
	if !slices.Contains(capabilities, CapabilityGoalRun) {
		return errors.New("goal run needs its capability")
	}
	if !goal.ValidOperation(value.Operation) || value.Operation == goal.OperationView || !goal.ValidTrigger(value.Trigger) {
		return errors.New("goal operation is invalid")
	}
	if value.Operation == goal.OperationAnswer && (validateToken("question id", value.QuestionID, 256) != nil || value.Answer == "") ||
		!boundedText(value.Answer, 4000) {
		return errors.New("goal answer is invalid")
	}
	switch value.Review {
	case goal.ReviewAuto, goal.ReviewManual, goal.ReviewClose:
	case "":
		if value.Operation == goal.OperationReview {
			return errors.New("goal review is invalid")
		}
	default:
		return errors.New("goal review is invalid")
	}
	doc, err := value.Doc()
	if err != nil || validateToken("goal id", doc.Goal.ID, 256) != nil || !doc.Goal.Live() || len(doc.Records) > maxGoalRecords {
		return errors.New("goal document is invalid")
	}
	if len(value.History) > maxGoalHistory || len(value.Mail) > maxGoalMailNeed {
		return errors.New("goal run exceeds its item bounds")
	}
	for _, round := range value.History {
		if round.At.IsZero() || !boundedText(round.Title, maxCardTitleRunes) || !boundedText(round.Summary, maxCardSummaryRunes) {
			return errors.New("goal history is invalid")
		}
	}
	for _, item := range value.Mail {
		if validateToken("watch item id", item.ItemID, 256) != nil || len(item.Mails) > maxGoalMails {
			return errors.New("goal mail is invalid")
		}
		for _, mail := range item.Mails {
			if validateToken("mail record id", mail.RecordID, 256) != nil || mail.ArrivedAt.IsZero() {
				return errors.New("goal mail is invalid")
			}
		}
	}
	return nil
}

// boundedGoalRun keeps the round's changes inside the response bound. The
// evidence goes first; changes that still do not fit are refused whole,
// because half of them would leave the document inconsistent.
func boundedGoalRun(value *GoalRunOutput) (*GoalRunOutput, bool) {
	if value == nil {
		return nil, true
	}
	out := *value
	if out.Fields == nil {
		out.Fields = map[string]GoalFieldChange{}
	}
	if out.Items == nil {
		out.Items = []GoalItemChange{}
	}
	if out.Digests == nil {
		out.Digests = []json.RawMessage{}
	}
	if out.Evidence == nil {
		out.Evidence = []GoalEvidence{}
	}
	out.Evidence = out.Evidence[:min(len(out.Evidence), maxGoalEvidence)]
	fits := func() bool {
		raw, err := json.Marshal(out)
		return err == nil && len(raw) <= maxGoalRunBytes-goalRunHeadroom
	}
	if fits() {
		return &out, true
	}
	out.Evidence = []GoalEvidence{}
	return &out, fits()
}

// DiffGoal lists what separates two states of one goal document. What belongs
// to the running system (ids, workspace, conversations, runs, revisions) is
// not the round's to change and is left out.
func DiffGoal(before, after goal.Doc) (*GoalRunOutput, error) {
	out := &GoalRunOutput{Fields: map[string]GoalFieldChange{}}
	from, err := fieldsOf(before.Goal)
	if err != nil {
		return nil, err
	}
	to, err := fieldsOf(after.Goal)
	if err != nil {
		return nil, err
	}
	for _, side := range []map[string]json.RawMessage{from, to} {
		var flags map[string]json.RawMessage
		if err := json.Unmarshal(side["flags"], &flags); err != nil {
			return nil, err
		}
		delete(side, "flags")
		for name, value := range flags {
			side["flags."+name] = value
		}
		for _, name := range []string{"id", "owner_id", "workspace", "created_device_id", "device_id", "reminder_id", "current_session_id", "revision", "created_at", "updated_at"} {
			delete(side, name)
		}
	}
	changedFrom, changedTo := changedFields(from, to)
	for name := range changedTo {
		out.Fields[name] = GoalFieldChange{From: changedFrom[name], To: changedTo[name]}
	}
	for _, part := range []func() error{
		func() error {
			return diffItems(out, "watch_item", before.WatchItems, after.WatchItems, func(v goal.WatchItem) string { return v.ID })
		},
		func() error {
			return diffItems(out, "question", before.Questions, after.Questions, func(v goal.Question) string { return v.ID })
		},
		func() error {
			return diffItems(out, "note", before.Notes, after.Notes, func(v goal.Note) string { return v.ID })
		},
		func() error {
			return diffItems(out, "object", before.Objects, after.Objects, func(v goal.Object) string { return v.ID })
		},
		func() error {
			return diffItems(out, "record", before.Records, after.Records, func(v goal.Record) string { return v.ID })
		},
	} {
		if err := part(); err != nil {
			return nil, err
		}
	}
	known := map[string]bool{}
	for _, digest := range before.Digests {
		known[digest.ID] = true
	}
	for index := len(after.Digests) - 1; index >= 0; index-- { // oldest first
		if known[after.Digests[index].ID] {
			continue
		}
		raw, err := json.Marshal(after.Digests[index])
		if err != nil {
			return nil, err
		}
		out.Digests = append(out.Digests, raw)
	}
	return out, nil
}

func diffItems[T any](out *GoalRunOutput, kind string, before, after []T, id func(T) string) error {
	known := map[string]map[string]json.RawMessage{}
	for _, value := range before {
		fields, err := fieldsOf(value)
		if err != nil {
			return err
		}
		known[id(value)] = fields
	}
	kept := map[string]bool{}
	for index := range after {
		value := after[index]
		if kind == "record" { // The document lists them newest first.
			value = after[len(after)-1-index]
		}
		fields, err := fieldsOf(value)
		if err != nil {
			return err
		}
		delete(fields, "session_id")
		delete(fields, "run_id")
		change := GoalItemChange{Kind: kind, ID: id(value), To: fields}
		kept[change.ID] = true
		if previous, found := known[change.ID]; found {
			delete(previous, "session_id")
			delete(previous, "run_id")
			if change.From, change.To = changedFields(previous, fields); len(change.To) == 0 {
				continue
			}
		}
		out.Items = append(out.Items, change)
	}
	for _, value := range before {
		if !kept[id(value)] {
			out.Items = append(out.Items, GoalItemChange{Kind: kind, ID: id(value), From: known[id(value)]})
		}
	}
	return nil
}

func fieldsOf(value any) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	err = json.Unmarshal(raw, &fields)
	return fields, err
}

func changedFields(before, after map[string]json.RawMessage) (map[string]json.RawMessage, map[string]json.RawMessage) {
	null := json.RawMessage("null")
	from, to := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	for name, value := range after {
		if previous, found := before[name]; !found && !emptyJSON(value) {
			from[name], to[name] = null, value
		} else if found && !bytes.Equal(previous, value) && !(emptyJSON(previous) && emptyJSON(value)) {
			from[name], to[name] = previous, value
		}
	}
	for name, value := range before {
		if _, found := after[name]; !found && !emptyJSON(value) {
			from[name], to[name] = value, null
		}
	}
	return from, to
}

// emptyJSON treats the ways a document spells "nothing here" as one.
func emptyJSON(value json.RawMessage) bool {
	switch string(value) {
	case "null", "[]", "{}", `""`:
		return true
	}
	return false
}
