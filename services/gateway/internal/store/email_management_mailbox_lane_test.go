package store

import (
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestEmailManagementMailboxBrowserLaneExcludesLocalWork(t *testing.T) {
	emailManagementBackends(t, func(t *testing.T, repo EmailRepository) {
		f := emailFixture(t, repo)
		mail := f.admit("first", time.Now())
		_, err := repo.RequestEmailJob(t.Context(), EmailJobRequest{EmailCommand: f.command(), Kind: app.EmailJobParse, TargetID: mail.ID})
		f.must(err)
		f.requestDiscover()
		active := f.claim(app.EmailJobDiscover)
		other, err := repo.BindEmailMailbox(t.Context(), EmailBindCommand{EmailCommand: f.command(), Provider: app.EmailProviderOutlook, Address: "other@example.com", Enabled: true})
		f.must(err)
		_, err = repo.RequestEmailJob(t.Context(), EmailJobRequest{EmailCommand: f.command(), Kind: app.EmailJobDiscover, TargetID: other.ID, MailboxID: other.ID, BindingGeneration: other.BindingGeneration})
		f.must(err)
		otherJob := f.claim(app.EmailJobDiscover)
		if otherJob.MailboxID != other.ID {
			t.Fatal("another browser job overlapped the occupied mailbox")
		}
		// The live lease has a future due time and must survive a reopen.
		f.repo = restartEmailRepeatRepository(t, repo)
		if job, found, err := f.repo.ClaimEmailJob(t.Context(), EmailJobClaim{OwnerID: f.owner, Kinds: []string{app.EmailJobDiscover}}); err != nil || found {
			t.Fatalf("occupied mailbox yielded job %s: %v", job.ID, err)
		}
		if local := f.claim(app.EmailJobParse); local.TargetID != mail.ID {
			t.Fatal("local job waited for the browser lane")
		}
		f.finish(active)
	})
}

func TestEmailManagementRetiredJobKindsFailClosed(t *testing.T) {
	emailManagementBackends(t, func(t *testing.T, repo EmailRepository) {
		f := emailFixture(t, repo)
		mail := f.admit("retired", time.Now())
		for _, kind := range []string{"capture", "mark_read", "thread_sync", "source_recovery"} {
			if _, err := repo.RequestEmailJob(t.Context(), EmailJobRequest{EmailCommand: f.command(), Kind: kind, TargetID: mail.ID, MailboxID: f.box.ID, BindingGeneration: f.box.BindingGeneration}); StoreErrorCodeOf(err) != StoreErrorInvalid {
				t.Fatalf("%s requested: %v", kind, err)
			}
			if _, _, err := repo.ClaimEmailJob(t.Context(), EmailJobClaim{OwnerID: f.owner, Kinds: []string{kind}}); StoreErrorCodeOf(err) != StoreErrorInvalid {
				t.Fatalf("%s claimable: %v", kind, err)
			}
		}
		// A row of a retired kind left in storage is never claimed or finished.
		seed := func(e *emailEngine) (struct{}, error) {
			emailSaveJob(e, app.EmailJob{ID: "old-capture", OwnerID: f.owner, MailboxID: f.box.ID, BindingGeneration: f.box.BindingGeneration, Kind: "capture", TargetID: mail.ID, State: app.EmailJobRunning, LeaseToken: "old-lease", LeaseExpiresAt: e.now.Add(time.Minute), MaxAttempts: 5, NextAttemptAt: e.now, CreatedAt: e.now, UpdatedAt: e.now})
			return struct{}{}, e.err
		}
		var err error
		switch s := repo.(type) {
		case *MemoryStore:
			_, err = emailMemoryRun(s, t.Context(), OperationRequestEmailJob, f.owner, "seed-retired", nil, true, seed)
		case *PostgresStore:
			_, err = emailPostgresRun(s, t.Context(), OperationRequestEmailJob, f.owner, "seed-retired", nil, true, seed)
		}
		f.must(err)
		if _, err := repo.FinishEmailJob(t.Context(), EmailJobFinish{EmailJobLease: EmailJobLease{OwnerID: f.owner, JobID: "old-capture", LeaseToken: "old-lease"}}); StoreErrorCodeOf(err) != StoreErrorConflict {
			t.Fatalf("retired job finished: %v", err)
		}
		f.requestDiscover()
		if job := f.claim(app.EmailJobDiscover); job.Kind != app.EmailJobDiscover {
			t.Fatalf("retired lease blocked discovery: %+v", job)
		}
	})
}

func TestEmailManagementMailboxBrowserLaneExpiredLease(t *testing.T) {
	emailManagementBackends(t, func(t *testing.T, repo EmailRepository) {
		f := emailFixture(t, repo)
		_, err := repo.RequestEmailJob(t.Context(), EmailJobRequest{EmailCommand: f.command(), Kind: app.EmailJobDiscover, TargetID: f.box.ID, MailboxID: f.box.ID, BindingGeneration: f.box.BindingGeneration})
		f.must(err)
		old := f.claim(app.EmailJobDiscover)
		f.repo = restartEmailRepeatRepository(t, repo)
		recovered, found, err := f.repo.ClaimEmailJob(t.Context(), EmailJobClaim{OwnerID: f.owner, Kinds: []string{app.EmailJobDiscover}, Now: old.LeaseExpiresAt})
		f.must(err)
		if !found || recovered.ID != old.ID || recovered.LeaseToken == old.LeaseToken || recovered.Attempt != 2 {
			t.Fatalf("expired lease not recovered: %+v", recovered)
		}
		_, err = f.repo.FinishEmailJob(t.Context(), EmailJobFinish{EmailJobLease: f.lease(old)})
		if StoreErrorCodeOf(err) != StoreErrorConflict {
			t.Fatalf("old lease committed: %v", err)
		}
	})
}

func TestEmailManagementMailboxBrowserLaneConcurrentClaims(t *testing.T) {
	emailManagementBackends(t, func(t *testing.T, repo EmailRepository) {
		f := emailFixture(t, repo)
		boxes := []app.EmailMailbox{f.box}
		for _, provider := range []string{app.EmailProviderOutlook, app.EmailProviderQQMail} {
			box, err := repo.BindEmailMailbox(t.Context(), EmailBindCommand{EmailCommand: f.command(), Provider: provider, Address: "other@example.com", Enabled: true})
			f.must(err)
			boxes = append(boxes, box)
		}
		for _, box := range boxes {
			_, err := repo.RequestEmailJob(t.Context(), EmailJobRequest{EmailCommand: f.command(), Kind: app.EmailJobDiscover, TargetID: box.ID, MailboxID: box.ID, BindingGeneration: box.BindingGeneration})
			f.must(err)
		}
		// Independent PostgreSQL clients exercise the durable transaction lock;
		// Memory clients share the same synchronized Store instance.
		second := repo
		if _, ok := repo.(*PostgresStore); ok {
			second = restartEmailRepeatRepository(t, repo)
		}
		type result struct {
			job   app.EmailJob
			found bool
			err   error
		}
		results := make(chan result, 12)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < 12; i++ {
			client := repo
			if i%2 == 1 {
				client = second
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				job, found, err := client.ClaimEmailJob(t.Context(), EmailJobClaim{OwnerID: f.owner, Kinds: []string{app.EmailJobDiscover}})
				results <- result{job, found, err}
			}()
		}
		close(start)
		wg.Wait()
		close(results)
		seen := map[string]bool{}
		for result := range results {
			f.must(result.err)
			if result.found {
				if seen[result.job.MailboxID] {
					t.Fatal("concurrent claims overlapped one mailbox")
				}
				seen[result.job.MailboxID] = true
			}
		}
		if len(seen) != 3 {
			t.Fatalf("claimed %d mailbox lanes, want 3", len(seen))
		}
	})
}

func TestEmailManagementMailboxBrowserLaneBindingFence(t *testing.T) {
	emailManagementBackends(t, func(t *testing.T, repo EmailRepository) {
		f := emailFixture(t, repo)
		_, err := repo.RequestEmailJob(t.Context(), EmailJobRequest{EmailCommand: f.command(), Kind: app.EmailJobDiscover, TargetID: f.box.ID, MailboxID: f.box.ID, BindingGeneration: f.box.BindingGeneration})
		f.must(err)
		old := f.claim(app.EmailJobDiscover)
		rebound, err := repo.BindEmailMailbox(t.Context(), EmailBindCommand{EmailCommand: f.command(), Provider: f.box.Provider, Address: f.box.Address, Enabled: true, ExpectedVersion: f.box.Version})
		f.must(err)
		_, err = repo.FinishEmailJob(t.Context(), EmailJobFinish{EmailJobLease: f.lease(old)})
		if StoreErrorCodeOf(err) != StoreErrorConflict {
			t.Fatalf("old binding lease committed: %v", err)
		}
		_, err = repo.RequestEmailJob(t.Context(), EmailJobRequest{EmailCommand: f.command(), Kind: app.EmailJobDiscover, TargetID: f.box.ID, MailboxID: f.box.ID, BindingGeneration: rebound.BindingGeneration})
		f.must(err)
		_, found, err := repo.ClaimEmailJob(t.Context(), EmailJobClaim{OwnerID: f.owner, Kinds: []string{app.EmailJobDiscover}})
		f.must(err)
		if found {
			t.Fatal("binding replacement overlapped a still-live browser lease")
		}
		next, found, err := repo.ClaimEmailJob(t.Context(), EmailJobClaim{OwnerID: f.owner, Kinds: []string{app.EmailJobDiscover}, Now: old.LeaseExpiresAt})
		f.must(err)
		if !found || next.BindingGeneration != rebound.BindingGeneration {
			t.Fatal("new binding did not claim after prior lease expired")
		}
	})
}
