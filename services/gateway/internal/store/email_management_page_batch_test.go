package store

import (
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func emailPageBatchLease(t *testing.T, f *emailContractFixture) app.EmailJob {
	t.Helper()
	_, err := f.repo.RequestEmailJob(t.Context(), EmailJobRequest{EmailCommand: f.command(), Kind: app.EmailJobDiscover, TargetID: f.box.ID, MailboxID: f.box.ID, BindingGeneration: f.box.BindingGeneration, Rearm: true})
	f.must(err)
	return f.claim(app.EmailJobDiscover)
}
func emailPageBatchCapture(f *emailContractFixture, job app.EmailJob, m app.EmailMail, id, state, read string) EmailCaptureCommand {
	return EmailCaptureCommand{EmailCommand: f.command(), PageBatch: true, ReadState: read, MailboxID: f.box.ID, BindingGeneration: f.box.BindingGeneration, Lease: f.lease(job), Capture: app.EmailCaptureVersion{ID: id, MailID: m.ID, ManifestPath: "source/manifest.json", ManifestSHA256: strings.Repeat("a", 64), OriginalPath: "source/original.eml", OriginalSHA256: strings.Repeat("b", 64), State: state}}
}
func TestEmailManagementPageBatchDurabilityAndReadConfirmation(t *testing.T) {
	emailManagementBackends(t, func(t *testing.T, repo EmailRepository) {
		f := emailFixture(t, repo)
		job := emailPageBatchLease(t, f)
		discovery := EmailDiscoveryCommand{EmailCommand: f.command(), PageBatch: true, Lease: f.lease(job), MailboxID: f.box.ID, BindingGeneration: f.box.BindingGeneration, Trigger: "recent_inbound", Cursor: "next-page", Coverage: "partial", ObservedAt: time.Now(), Members: []EmailDiscoveryMember{
			{ProviderMessageID: "one", ProviderSelectionID: "one", Direction: "inbound", RemoteReadState: "unread"},
			{ProviderMessageID: "two", ProviderSelectionID: "two", Direction: "inbound", RemoteReadState: "unread"},
			{ProviderMessageID: "failed-download", ProviderSelectionID: "failed-download", Direction: "inbound", RemoteReadState: "unread"},
		}}
		admitted, err := repo.AdmitEmailDiscovery(t.Context(), discovery)
		f.must(err)
		complete, err := repo.PublishEmailCapture(t.Context(), emailPageBatchCapture(f, job, admitted.Mails[0], "complete", app.EmailCaptureComplete, "unknown"))
		f.must(err)
		partial, err := repo.PublishEmailCapture(t.Context(), emailPageBatchCapture(f, job, admitted.Mails[1], "partial", app.EmailCapturePartial, "unknown"))
		f.must(err)
		jobs, err := repo.ListEmailJobs(t.Context(), EmailQuery{OwnerID: f.owner})
		f.must(err)
		parses := 0
		for _, j := range jobs {
			if !emailKnownJob(j.Kind) {
				t.Fatalf("batch scheduled per-mail browser job: %s", j.Kind)
			}
			if j.Kind == app.EmailJobParse {
				parses++
			}
		}
		if parses != 2 {
			t.Fatalf("batch sources scheduled %d parse jobs", parses)
		}
		// Reopen after durable receipt publication but before page ack. The next
		// page replay can safely promote the read state without republishing source.
		f.repo = restartEmailRepeatRepository(t, repo)
		partialReplay := emailPageBatchCapture(f, job, partial, "partial", app.EmailCapturePartial, "unknown")
		replayedPartial, err := f.repo.PublishEmailCapture(t.Context(), partialReplay)
		f.must(err)
		if replayedPartial.InputVersion != partial.InputVersion {
			t.Fatal("partial page replay republished the source")
		}
		partialReplay.EmailCommand = f.command()
		partialReplay.Capture.OriginalSHA256 = strings.Repeat("e", 64)
		if _, err := f.repo.PublishEmailCapture(t.Context(), partialReplay); StoreErrorCodeOf(err) != StoreErrorConflict {
			t.Fatalf("partial source ID reused with different content: %v", err)
		}
		replay := emailPageBatchCapture(f, job, complete, "unused-replay", app.EmailCaptureComplete, "read")
		repeated, err := f.repo.PublishEmailCapture(t.Context(), replay)
		f.must(err)
		if repeated.CaptureID != complete.CaptureID || repeated.InputVersion != complete.InputVersion || repeated.RemoteReadState != "read" {
			t.Fatal("page replay replaced source or lost read confirmation")
		}
		replay.EmailCommand = f.command()
		replay.ReadState = "unknown"
		repeated, err = f.repo.PublishEmailCapture(t.Context(), replay)
		f.must(err)
		if repeated.RemoteReadState != "read" {
			t.Fatal("uncertain replay downgraded confirmed read")
		}
		ack := EmailDiscoveryCommand{EmailCommand: f.command(), PageBatch: true, Lease: f.lease(job), MailboxID: f.box.ID, BindingGeneration: f.box.BindingGeneration, Trigger: "recent_inbound", AcknowledgedPageID: "page_" + strings.Repeat("d", 64)}
		_, err = f.repo.AdmitEmailDiscovery(t.Context(), ack)
		f.must(err)
		f.repo = restartEmailRepeatRepository(t, f.repo)
		box, found, err := f.repo.GetEmailMailbox(t.Context(), f.owner, f.box.ID)
		f.must(err)
		if !found || box.PageAcks["recent_inbound"] != ack.AcknowledgedPageID || box.Cursor != discovery.Cursor || box.Coverage != discovery.Coverage || !box.LastCheckedAt.Equal(postgresTime(discovery.ObservedAt)) {
			t.Fatalf("ack lost durable page or changed discovery: %+v", box)
		}
		f.finish(job)
		next := emailPageBatchLease(t, f)
		upgraded, err := f.repo.PublishEmailCapture(t.Context(), emailPageBatchCapture(f, next, partial, "recovered", app.EmailCaptureComplete, "read"))
		f.must(err)
		if upgraded.CaptureID != "recovered" || upgraded.InputVersion != partial.InputVersion+1 || upgraded.RemoteReadState != "read" {
			t.Fatal("next page could not retry partial source")
		}
		jobs, err = f.repo.ListEmailJobs(t.Context(), EmailQuery{OwnerID: f.owner})
		f.must(err)
		for _, j := range jobs {
			if !emailKnownJob(j.Kind) {
				t.Fatal("page retry created single-mail browser fallback")
			}
		}
	})
}

func TestEmailManagementPageBatchLeaseAndInputFences(t *testing.T) {
	emailManagementBackends(t, func(t *testing.T, repo EmailRepository) {
		f := emailFixture(t, repo)
		job := emailPageBatchLease(t, f)
		admission := EmailDiscoveryCommand{EmailCommand: f.command(), PageBatch: true, Lease: f.lease(job), MailboxID: f.box.ID, BindingGeneration: f.box.BindingGeneration, Trigger: "recent_inbound", ObservedAt: time.Now(), Members: []EmailDiscoveryMember{{ProviderMessageID: "one", ProviderSelectionID: "one", Direction: "inbound"}}}
		admitted, err := repo.AdmitEmailDiscovery(t.Context(), admission)
		f.must(err)
		original := emailPageBatchCapture(f, job, admitted.Mails[0], "source", app.EmailCaptureComplete, "read")
		for _, scenario := range []string{"expired", "token", "generation", "owner", "mailbox", "missing_mail", "non_batch", "bad_read", "partial_read"} {
			t.Run(scenario, func(t *testing.T) {
				command := original
				command.EmailCommand = f.command()
				switch scenario {
				case "expired":
					command.Lease.Now = job.LeaseExpiresAt
				case "token":
					command.Lease.LeaseToken = "wrong"
				case "generation":
					command.BindingGeneration++
				case "owner":
					command.OwnerID = "someone-else"
				case "mailbox":
					command.MailboxID = "wrong"
				case "missing_mail":
					command.Capture.MailID = "missing"
				case "non_batch":
					command.PageBatch = false
					command.ReadState = ""
				case "bad_read":
					command.ReadState = "unread"
				case "partial_read":
					command.Capture.State = app.EmailCapturePartial
				}
				if _, err := repo.PublishEmailCapture(t.Context(), command); err == nil {
					t.Fatalf("%s receipt accepted", scenario)
				}
			})
		}
		ack := EmailDiscoveryCommand{EmailCommand: f.command(), PageBatch: true, Lease: f.lease(job), MailboxID: f.box.ID, BindingGeneration: f.box.BindingGeneration, Trigger: "recent_inbound", AcknowledgedPageID: "page_" + strings.Repeat("d", 64)}
		for _, scenario := range []string{"expired", "token", "trigger", "page_id", "members", "not_batch", "missing_lease"} {
			t.Run("ack_"+scenario, func(t *testing.T) {
				command := ack
				command.EmailCommand = f.command()
				switch scenario {
				case "expired":
					command.Lease.Now = job.LeaseExpiresAt
				case "token":
					command.Lease.LeaseToken = "wrong"
				case "trigger":
					command.Trigger = "unbounded-lane"
				case "page_id":
					command.AcknowledgedPageID = "page_bad"
				case "members":
					command.Members = admission.Members
				case "not_batch":
					command.PageBatch = false
				case "missing_lease":
					command.Lease = EmailJobLease{}
				}
				if _, err := repo.AdmitEmailDiscovery(t.Context(), command); err == nil {
					t.Fatalf("%s ack accepted", scenario)
				}
			})
		}
		_, err = repo.PublishEmailCapture(t.Context(), original)
		f.must(err)
	})
}
