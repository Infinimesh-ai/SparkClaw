package gateway

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

// goalVectorsPath is the vectors of the goals domain: a script of calls with
// the status and the shape of each answer. Another host of the domain (JingSi)
// runs the same script against the mock model and compares.
const goalVectorsPath = "../../../link/contract/testdata/goals-domain.json"

type goalVectors struct {
	Steps []goalVectorStep `json:"steps"`
}

// goalVectorStep is one call. A "$name" in the args is a value captured by an
// earlier step. Then says what follows the call before the next one: "round"
// is a round of the goal that the call started, "review" and "close" a queued
// review that runs.
type goalVectorStep struct {
	Name    string            `json:"name"`
	Method  string            `json:"method"`
	Args    map[string]any    `json:"args"`
	Capture map[string]string `json:"capture,omitempty"`
	Then    string            `json:"then,omitempty"`
	Status  int               `json:"status"`
	Shape   any               `json:"shape"`
}

func goalVectorScript() []goalVectorStep {
	id := map[string]any{"id": "$goal"}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{"id": "$goal"}
		for key, value := range extra {
			out[key] = value
		}
		return out
	}
	return []goalVectorStep{
		{Name: "templates", Method: "goals.templates", Args: map[string]any{"category": "finance", "language": "zh"}},
		{Name: "list of nothing", Method: "goals.list", Args: map[string]any{}},
		{Name: "create", Method: "goals.create", Args: map[string]any{"category": "finance", "category_chosen": true, "request": "每天看看白鹭指数"},
			Capture: map[string]string{"goal": "goal.id", "session": "session_id"}, Then: "round"},
		{Name: "answer the questions of the setup", Method: "goals.discuss", Args: with(map[string]any{"client_message_id": "vector-setup", "content": "关注范围：大盘\n多久跟进一次？：每天 18:00"}), Then: "round"},
		{Name: "get while setting up", Method: "goals.get", Args: id},
		{Name: "confirm", Method: "goals.confirm", Args: id, Then: "round"},
		{Name: "confirm twice", Method: "goals.confirm", Args: id},
		{Name: "get", Method: "goals.get", Args: id, Capture: map[string]string{"record": "goal.last_record.id"}},
		{Name: "list", Method: "goals.list", Args: map[string]any{}},
		{Name: "updates", Method: "goals.updates", Args: map[string]any{}},
		{Name: "records", Method: "goals.records", Args: with(map[string]any{"limit": 10})},
		{Name: "metrics", Method: "goals.metrics", Args: with(map[string]any{"limit": 30})},
		{Name: "read a record", Method: "goals.read", Args: with(map[string]any{"record_id": "$record"})},
		{Name: "patch", Method: "goals.patch", Args: with(map[string]any{"title": "白鹭指数", "daily_time": "08:30"})},
		{Name: "put a note", Method: "goals.notes.put", Args: with(map[string]any{"text": "只看收盘价"}), Capture: map[string]string{"note": "note.id"}},
		{Name: "delete a note", Method: "goals.notes.delete", Args: with(map[string]any{"note_id": "$note"})},
		{Name: "session", Method: "goals.session", Args: id},
		{Name: "discuss", Method: "goals.discuss", Args: with(map[string]any{"client_message_id": "vector-note", "content": "记住周四不看盘"}), Then: "round"},
		{Name: "run now", Method: "goals.run_now", Args: id, Then: "round"},
		{Name: "get after two checks", Method: "goals.get", Args: id},
		{Name: "review", Method: "goals.review", Args: id, Then: "review"},
		{Name: "digests", Method: "goals.digests", Args: id},
		{Name: "get after a review", Method: "goals.get", Args: id},
		{Name: "read everything", Method: "goals.read", Args: id},
		{Name: "pause", Method: "goals.pause", Args: id},
		{Name: "run a paused goal", Method: "goals.run_now", Args: id},
		{Name: "resume", Method: "goals.resume", Args: id},
		{Name: "export", Method: "goals.export", Args: id},
		{Name: "delete a record", Method: "goals.records.delete", Args: with(map[string]any{"record_id": "$record"})},
		{Name: "run before the end", Method: "goals.run_now", Args: id, Then: "round"},
		{Name: "complete", Method: "goals.complete", Args: id, Then: "close"},
		{Name: "get when done", Method: "goals.get", Args: id},
		{Name: "reopen", Method: "goals.reopen", Args: id},
		{Name: "a goal that is not there", Method: "goals.get", Args: map[string]any{"id": "goal_none"}},
		{Name: "a request without words", Method: "goals.create", Args: map[string]any{"category": "finance", "request": " "}},
		{Name: "delete", Method: "goals.delete", Args: with(map[string]any{"delete_sessions": true})},
		{Name: "get a deleted goal", Method: "goals.get", Args: id},
		{Name: "list after the delete", Method: "goals.list", Args: map[string]any{}},
	}
}

// goalShape is the shape of a JSON value: the names of an object's fields and
// the kinds of its values, with the elements of an array merged into one.
func goalShape(value any) any {
	switch typed := value.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		var element any
		for _, item := range typed {
			element = mergeGoalShapes(element, goalShape(item))
		}
		return map[string]any{"array": element}
	case map[string]any:
		fields := map[string]any{}
		for key, item := range typed {
			fields[key] = goalShape(item)
		}
		return map[string]any{"object": fields}
	}
	return "unknown"
}

func mergeGoalShapes(a, b any) any {
	if a == nil || a == "null" {
		return b
	}
	if b == nil || b == "null" {
		return a
	}
	left, leftObject := a.(map[string]any)
	right, rightObject := b.(map[string]any)
	if !leftObject || !rightObject {
		if a == b {
			return a
		}
		return "mixed"
	}
	if fields, ok := left["object"].(map[string]any); ok {
		other, ok := right["object"].(map[string]any)
		if !ok {
			return "mixed"
		}
		merged := map[string]any{}
		for key, shape := range fields {
			merged[key] = shape
		}
		for key, shape := range other {
			merged[key] = mergeGoalShapes(merged[key], shape)
		}
		return map[string]any{"object": merged}
	}
	if _, ok := right["array"]; !ok {
		return "mixed"
	}
	return map[string]any{"array": mergeGoalShapes(left["array"], right["array"])}
}

// goalVectorValue follows a dotted path into a decoded body.
func goalVectorValue(body any, path string) (string, bool) {
	for _, name := range strings.Split(path, ".") {
		object, ok := body.(map[string]any)
		if !ok {
			return "", false
		}
		body = object[name]
	}
	text, ok := body.(string)
	return text, ok && text != ""
}

// TestLinkGoalsDomainVectors runs the script of the vectors against this
// gateway and its mock model. The file is rewritten when
// SPARKCLAW_WRITE_GOAL_VECTORS is 1; otherwise the answers must have the
// shapes it records.
func TestLinkGoalsDomainVectors(t *testing.T) {
	r := newGoalTestRig(t)
	r.b.server.cfg.Workspaces.DefaultRoot = t.TempDir()
	steps := goalVectorScript()
	values := map[string]string{}
	for index := range steps {
		step := &steps[index]
		args := map[string]any{}
		for key, value := range step.Args {
			if name, ok := value.(string); ok && strings.HasPrefix(name, "$") {
				captured, known := values[name[1:]]
				if !known {
					t.Fatalf("%s: %s was not captured", step.Name, name)
				}
				value = captured
			}
			args[key] = value
		}
		var body any
		step.Status = r.call(t, step.Method, args, &body)
		step.Shape = goalShape(body)
		for name, path := range step.Capture {
			value, ok := goalVectorValue(body, path)
			if !ok {
				t.Fatalf("%s: no %s in %v", step.Name, path, body)
			}
			values[name] = value
		}
		switch step.Then {
		case "round":
			r.idle(t, values["session"])
		case "review", "close":
			kind := goal.ReviewManual
			if step.Then == "close" {
				kind = goal.ReviewClose
			}
			// The script must not name a review that the goal does not wait for.
			if doc, _, _ := r.repo.GetGoal(r.ctx, app.DefaultOwnerID, values["goal"], 1); !doc.Goal.Flags.ReviewQueued || doc.Goal.Flags.Closing != (kind == goal.ReviewClose) {
				t.Fatalf("%s: no %s review is queued: %+v", step.Name, step.Then, doc.Goal.Flags)
			}
			if err := r.b.server.RunScheduledGoalReview(r.ctx, app.DefaultOwnerID, values["goal"], kind); err != nil {
				t.Fatalf("%s: %v", step.Name, err)
			}
			r.idle(t, values["session"])
		}
	}
	// One step a line, so a change of the domain shows as the steps it changes.
	about, _ := json.Marshal("The goals domain of domain.call: each step is a call, the status of its answer and the shape of the body. " +
		"Written by TestLinkGoalsDomainVectors of the gateway with its mock model; do not edit by hand.")
	var out bytes.Buffer
	out.WriteString("{\"version\":1,\"about\":" + string(about) + ",\"steps\":[\n")
	for index, step := range steps {
		var line bytes.Buffer
		encoder := json.NewEncoder(&line)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(step); err != nil {
			t.Fatal(err)
		}
		out.Write(bytes.TrimRight(line.Bytes(), "\n"))
		if index < len(steps)-1 {
			out.WriteByte(',')
		}
		out.WriteByte('\n')
	}
	out.WriteString("]}\n")
	if os.Getenv("SPARKCLAW_WRITE_GOAL_VECTORS") == "1" {
		if err := os.WriteFile(goalVectorsPath, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	recorded, err := os.ReadFile(goalVectorsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(recorded, out.Bytes()) {
		var old goalVectors
		if err = json.Unmarshal(recorded, &old); err != nil {
			t.Fatal(err)
		}
		for index, step := range steps {
			if index >= len(old.Steps) {
				t.Errorf("step %q is not in the vectors", step.Name)
				continue
			}
			was, _ := json.Marshal(old.Steps[index])
			now, _ := json.Marshal(step)
			if !bytes.Equal(was, now) {
				t.Errorf("step %q changed:\n was %s\n now %s", step.Name, was, now)
			}
		}
		t.Fatal("the goals domain no longer answers as its vectors say; rewrite them with SPARKCLAW_WRITE_GOAL_VECTORS=1 and tell the other hosts of the domain")
	}
}
