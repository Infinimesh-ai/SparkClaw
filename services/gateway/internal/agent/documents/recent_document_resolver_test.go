package documents

import (
	"reflect"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func recentRecord(id, path, activity, activityID, runID, parentID string, at time.Time) app.DocumentRecord {
	return app.DocumentRecord{
		ID: id, GovernedPath: path, Name: path, LastActivity: activity, LastActivityID: activityID,
		SourceRunID: runID, ParentDocumentID: parentID, LastActivityAt: at,
	}
}

func recentRefs(references []DocumentContextReference) []string {
	refs := make([]string, 0, len(references))
	for _, reference := range references {
		refs = append(refs, reference.Ref)
	}
	return refs
}

// Records come newest first, as the store lists them.
func TestRecentDocumentRecordReferencesGroupsTheNewestActivity(t *testing.T) {
	now := time.Now().UTC()
	for name, test := range map[string]struct {
		records []app.DocumentRecord
		want    []string
	}{
		"one run read two files, one tool call each": {
			records: []app.DocumentRecord{
				recentRecord("doc_b", "bike-plan.txt", app.DocumentActivityRead, "tc_2", "run_read", "", now),
				recentRecord("doc_a", "apple-plan.txt", app.DocumentActivityRead, "tc_1", "run_read", "", now.Add(-time.Second)),
				recentRecord("doc_old", "old.txt", app.DocumentActivityRead, "tc_0", "run_before", "", now.Add(-time.Hour)),
			},
			want: []string{"bike-plan.txt", "apple-plan.txt"},
		},
		"a later run read one of the uploaded files": {
			records: []app.DocumentRecord{
				recentRecord("doc_a", "apple-plan.txt", app.DocumentActivityRead, "tc_1", "run_read", "", now),
				recentRecord("doc_b", "bike-plan.txt", app.DocumentActivityAttached, "msg_upload", "run_earlier", "", now.Add(-time.Minute)),
			},
			want: []string{"apple-plan.txt"},
		},
		"one message attached two files": {
			records: []app.DocumentRecord{
				recentRecord("doc_b", "bike-plan.txt", app.DocumentActivityAttached, "msg_upload", "", "", now),
				recentRecord("doc_a", "apple-plan.txt", app.DocumentActivityAttached, "msg_upload", "", "", now),
			},
			want: []string{"bike-plan.txt", "apple-plan.txt"},
		},
		// An attachment keeps the run of an older read; it belongs to its message.
		"a new upload after an older read of the same file": {
			records: []app.DocumentRecord{
				recentRecord("doc_a", "apple-plan.txt", app.DocumentActivityAttached, "msg_upload", "run_read", "", now),
				recentRecord("doc_b", "bike-plan.txt", app.DocumentActivityRead, "tc_2", "run_read", "", now.Add(-time.Minute)),
			},
			want: []string{"apple-plan.txt"},
		},
		"a run read a file and edited it into a new one": {
			records: []app.DocumentRecord{
				recentRecord("doc_out", "report-v2.docx", app.DocumentActivityEdited, "tc_2", "run_edit", "doc_in", now),
				recentRecord("doc_in", "report.docx", app.DocumentActivityRead, "tc_1", "run_edit", "", now.Add(-time.Second)),
			},
			want: []string{"report-v2.docx"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := recentRefs(RecentDocumentRecordReferences(test.records, "")); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("references=%v, want %v", got, test.want)
			}
		})
	}
}
