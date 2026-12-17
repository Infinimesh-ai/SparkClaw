package agent

import (
	"encoding/json"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
)

const imageRoutingCorpusPath = "../../../../eval/golden/image-question-routing.json"

type imageRoutingCase struct {
	ID                string `json:"id"`
	Language          string `json:"language"`
	Prompt            string `json:"prompt"`
	Attachment        string `json:"attachment"`
	ExpectedCandidate string `json:"expected_candidate"`
	// AcceptNoClearRoute also accepts no clear route: an image edit request
	// is served either by document.edit, whose preflight answers that images
	// are read-only, or by the no-route reply.
	AcceptNoClearRoute bool     `json:"accept_no_clear_route,omitempty"`
	Tags               []string `json:"tags"`
}

type imageRoutingCorpus struct {
	SchemaVersion string             `json:"schema_version"`
	Scope         string             `json:"scope"`
	Cases         []imageRoutingCase `json:"cases"`
}

func loadImageRoutingCorpus(t *testing.T) imageRoutingCorpus {
	t.Helper()
	raw, err := os.ReadFile(imageRoutingCorpusPath)
	if err != nil {
		t.Fatal(err)
	}
	var corpus imageRoutingCorpus
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	return corpus
}

// imageRoutingResources is the current-turn resource a Web or link upload of
// the case's attachment produces: an image part naming its workspace file.
func imageRoutingResources(sample imageRoutingCase) []app.MessagePart {
	if sample.Attachment == "" {
		return nil
	}
	contentType := "image/jpeg"
	if strings.HasSuffix(sample.Attachment, ".png") {
		contentType = "image/png"
	}
	return []app.MessagePart{{
		ID: "part_" + sample.ID, Kind: app.MessagePartImage, Disposition: app.MessageDispositionAttachment,
		Name: sample.Attachment, ContentType: contentType, Bytes: 51487,
		Resource: &app.ResourceRef{Kind: "workspace_file", Ref: path.Join("media", sample.Attachment)},
	}}
}

func TestImageRoutingCorpusCoverage(t *testing.T) {
	corpus := loadImageRoutingCorpus(t)
	if corpus.SchemaVersion != "image_question_routing_eval_v1" || strings.TrimSpace(corpus.Scope) == "" || len(corpus.Cases) < 24 {
		t.Fatalf("invalid or incomplete image routing corpus: %#v", corpus)
	}
	graph, err := defaultWorkflowProfileRegistry().SemanticGraph(capability.MustDefaultCatalog())
	if err != nil {
		t.Fatal(err)
	}
	seenIDs, seenPrompts := map[string]bool{}, map[string]bool{}
	counts := map[string]int{}
	for _, sample := range corpus.Cases {
		if sample.ID == "" || seenIDs[sample.ID] || strings.TrimSpace(sample.Prompt) == "" || seenPrompts[sample.Prompt] {
			t.Fatalf("empty or duplicate evaluation sample: %#v", sample)
		}
		seenIDs[sample.ID], seenPrompts[sample.Prompt] = true, true
		if sample.Language != "en" && sample.Language != "zh-CN" {
			t.Fatalf("unsupported sample language: %#v", sample)
		}
		if _, ok := graph.Candidate(sample.ExpectedCandidate); !ok {
			t.Fatalf("expected route is not registered: %#v", sample)
		}
		question := slices.Contains(sample.Tags, "image_question")
		edit := slices.Contains(sample.Tags, "image_edit")
		if edit {
			if question || slices.Contains(sample.Tags, "hard_negative") || sample.ExpectedCandidate != "document.edit#edit" || !sample.AcceptNoClearRoute || sample.Attachment == "" {
				t.Fatalf("image edit sample must attach an image and expect document.edit or no clear route: %#v", sample)
			}
			for _, tag := range sample.Tags {
				counts[sample.Language+":"+tag]++
			}
			continue
		}
		if sample.AcceptNoClearRoute {
			t.Fatalf("only image edit samples accept no clear route: %#v", sample)
		}
		if question == slices.Contains(sample.Tags, "hard_negative") || question != (sample.ExpectedCandidate == "document.read#read") {
			t.Fatalf("sample intent and tags disagree: %#v", sample)
		}
		if (question || slices.Contains(sample.Tags, "attachment_unrelated")) != (sample.Attachment != "") {
			t.Fatalf("only image questions and unrelated-with-attachment samples carry an image: %#v", sample)
		}
		for _, tag := range sample.Tags {
			counts[sample.Language+":"+tag]++
		}
	}
	for _, language := range []string{"zh-CN", "en"} {
		if counts[language+":image_question"] < 8 || counts[language+":hard_negative"] < 5 {
			t.Fatalf("insufficient positive/negative coverage in %s: %#v", language, counts)
		}
		for _, tag := range []string{"describe", "text", "detail", "screenshot", "image_knowledge", "attachment_unrelated", "image_edit"} {
			if counts[language+":"+tag] == 0 {
				t.Errorf("missing %s %s sample", language, tag)
			}
		}
	}
}

// The tree channel sees the attached image the way the router presents a
// current-turn upload: as a resource and as a current-resource document.
func TestImageRoutingCasesPresentTheImageToTree(t *testing.T) {
	for _, sample := range loadImageRoutingCorpus(t).Cases {
		resources := imageRoutingResources(sample)
		context := newTreeRoutingPromptContext(resources, agentContextSnapshot{}, documentworkflow.DocumentContextResolution{References: documentworkflow.DocumentReferencesFromMessageParts(resources)})
		if sample.Attachment == "" {
			if context.ResourcesFull != "" {
				t.Fatalf("%s: unexpected resources %s", sample.ID, context.ResourcesFull)
			}
			continue
		}
		if !strings.Contains(context.ResourcesFull, `"kind":"image"`) || !strings.Contains(context.ResourcesFull, sample.Attachment) {
			t.Fatalf("%s: image resource missing from Tree context: %s", sample.ID, context.ResourcesFull)
		}
	}
}
