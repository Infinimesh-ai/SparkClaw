package browsercontrol

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/credential"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type deadlineController struct {
	*fakeControllerClient
	acquire func(context.Context, AcquireRequest, []byte) (SessionLease, error)
}

func (c *deadlineController) Acquire(ctx context.Context, input AcquireRequest, token []byte) (SessionLease, error) {
	return c.acquire(ctx, input, token)
}

func TestAcquisitionDeadlineIsIndependentOfSuccessfulSessionLifetime(t *testing.T) {
	base := &fakeControllerClient{result: validationResult(41, 1, 1)}
	controller := &deadlineController{fakeControllerClient: base}
	controller.acquire = func(ctx context.Context, input AcquireRequest, token []byte) (SessionLease, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("acquisition lost the tool deadline")
		}
		return base.Acquire(ctx, input, token)
	}
	vault := credential.New(store.NewMemoryStore(), credential.Options{Key: strings.Repeat("l", 32)})
	service := New(vault, controller, "default")
	service.Initialize(t.Context())
	if _, err := service.SaveToken(t.Context(), []byte("runtime-extension-token")); err != nil {
		t.Fatal(err)
	}
	acquireCtx, cancelAcquire := context.WithTimeout(t.Context(), time.Second)
	defer cancelAcquire()
	lifetime, cancelLifetime := context.WithCancel(t.Context())
	defer cancelLifetime()
	session, err := service.AcquireSessionWithLifetime(acquireCtx, lifetime, "task-lifetime", 0, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	cancelAcquire()
	if _, err := session.Execute(t.Context(), "tabs.list", map[string]any{}); err != nil {
		t.Fatalf("tool completion ended task lifetime: %v", err)
	}
	cancelLifetime()
	waitForControllerCalls(t, func() bool { return service.Status(t.Context()).SessionGeneration == 0 })
	controller.acquire = func(ctx context.Context, _ AcquireRequest, _ []byte) (SessionLease, error) {
		<-ctx.Done()
		return SessionLease{}, ctx.Err()
	}
	blocked, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := service.AcquireSessionWithLifetime(blocked, t.Context(), "task-blocked", 0, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked acquisition: %v", err)
	}
}

func TestRuntimeSessionOpensVaultCredentialForBoundedAcquireAndTracksGenerations(t *testing.T) {
	vault := credential.New(store.NewMemoryStore(), credential.Options{Key: strings.Repeat("r", 32)})
	controller := &fakeControllerClient{result: validationResult(41, 1, 1)}
	service := New(vault, controller, "default")
	service.Initialize(t.Context())
	saved, err := service.SaveToken(t.Context(), []byte("runtime-extension-token"))
	if err != nil {
		t.Fatal(err)
	}

	runtime, err := service.AcquireSession(t.Context(), "task-runtime", 250*time.Millisecond, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if controller.lastAcquire.ProfileID != "default" || controller.lastAcquire.TaskID != "task-runtime" ||
		controller.lastAcquire.CredentialGeneration != saved.CredentialGeneration || controller.lastAcquire.WaitTimeoutMS != 250 ||
		controller.lastAcquire.SessionTTLMS != 60_000 {
		t.Fatalf("acquire request = %#v", controller.lastAcquire)
	}
	output, err := runtime.Execute(t.Context(), "tabs.list", map[string]any{})
	if err != nil || output["operation"] != "tabs.list" {
		t.Fatalf("execute output=%#v err=%v", output, err)
	}
	if runtime.Lease().PageGeneration != 2 || service.Status(t.Context()).PageGeneration != 2 {
		t.Fatalf("runtime generation was not advanced: lease=%#v status=%#v", runtime.Lease(), service.Status(t.Context()))
	}
	if err := runtime.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if controller.releaseCalls != 1 || service.Status(t.Context()).SessionGeneration != 0 {
		t.Fatalf("release calls=%d status=%#v", controller.releaseCalls, service.Status(t.Context()))
	}
}

func TestRuntimeSessionReleasesOnCancellationAndCredentialReplacement(t *testing.T) {
	vault := credential.New(store.NewMemoryStore(), credential.Options{Key: strings.Repeat("s", 32)})
	controller := &fakeControllerClient{result: validationResult(41, 1, 1)}
	service := New(vault, controller, "default")
	service.Initialize(t.Context())
	first, err := service.SaveToken(t.Context(), []byte("runtime-extension-token"))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	if _, err := service.AcquireSession(ctx, "task-cancel", 0, time.Minute); err != nil {
		t.Fatal(err)
	}
	cancel()
	waitForControllerCalls(t, func() bool { return service.Status(t.Context()).SessionGeneration == 0 })

	if _, err := service.AcquireSession(t.Context(), "task-rotate", 0, time.Minute); err != nil {
		t.Fatal(err)
	}
	controller.result = validationResult(42, 3, 1)
	status, err := service.SaveToken(t.Context(), []byte("replacement-extension-token"))
	if err != nil {
		t.Fatal(err)
	}
	if controller.releaseCalls != 2 || status.CredentialGeneration == first.CredentialGeneration || status.ControllerGeneration != 42 {
		t.Fatalf("replacement status=%#v release calls=%d", status, controller.releaseCalls)
	}
}

func TestRuntimeSessionRejectsCredentialReplacedByAnotherService(t *testing.T) {
	repository := store.NewMemoryStore()
	key := strings.Repeat("v", 32)
	controller := &fakeControllerClient{result: validationResult(41, 1, 1)}
	service := New(credential.New(repository, credential.Options{Key: key}), controller, "default")
	service.Initialize(t.Context())
	first, err := service.SaveToken(t.Context(), []byte("runtime-extension-token"))
	if err != nil {
		t.Fatal(err)
	}

	replacementController := &fakeControllerClient{result: validationResult(42, 2, 1)}
	replacementService := New(credential.New(repository, credential.Options{Key: key}), replacementController, "default")
	replacementService.Initialize(t.Context())
	if replacementService.Status(t.Context()).CredentialGeneration != first.CredentialGeneration {
		t.Fatalf("credential generation changed across restart: old=%d new=%d", first.CredentialGeneration, replacementService.Status(t.Context()).CredentialGeneration)
	}
	second, err := replacementService.SaveToken(t.Context(), []byte("replacement-extension-token"))
	if err != nil {
		t.Fatal(err)
	}
	if second.CredentialGeneration == first.CredentialGeneration {
		t.Fatalf("credential generation did not change after replacement: %d", second.CredentialGeneration)
	}

	if _, err := service.AcquireSession(t.Context(), "task-stale", 0, time.Minute); ErrorCode(err) != CodeCredentialStale {
		t.Fatalf("stale runtime acquire error=%v code=%q", err, ErrorCode(err))
	}
	if controller.acquireCalls != 0 {
		t.Fatalf("stale runtime acquire reached controller %d times", controller.acquireCalls)
	}
}

func TestRuntimeSessionRejectsASecondTaskWithoutInterruptingTheActiveTask(t *testing.T) {
	vault := credential.New(store.NewMemoryStore(), credential.Options{Key: strings.Repeat("t", 32)})
	controller := &fakeControllerClient{result: validationResult(41, 1, 1)}
	service := New(vault, controller, "default")
	service.Initialize(t.Context())
	if _, err := service.SaveToken(t.Context(), []byte("runtime-extension-token")); err != nil {
		t.Fatal(err)
	}
	runtime, err := service.AcquireSession(t.Context(), "task-active", 0, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AcquireSession(t.Context(), "task-conflict", 0, time.Minute); ErrorCode(err) != CodeBusy || !ErrorRetryable(err) {
		t.Fatalf("conflicting acquire error = %v", err)
	}
	if controller.releaseCalls != 0 {
		t.Fatalf("active task was interrupted: release calls=%d", controller.releaseCalls)
	}
	if _, err := runtime.Execute(t.Context(), "tabs.list", map[string]any{}); err != nil {
		t.Fatalf("active task stopped after conflict: %v", err)
	}
	if err := runtime.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeSessionReleaseFailsFastBehindAnInFlightOperation(t *testing.T) {
	vault := credential.New(store.NewMemoryStore(), credential.Options{Key: strings.Repeat("u", 32)})
	controller := &fakeControllerClient{
		result: validationResult(41, 1, 1), executeGate: make(chan struct{}),
		executeStarted: make(chan struct{}, 1), releaseDone: make(chan struct{}, 1),
	}
	service := New(vault, controller, "default")
	service.closeTimeout = 50 * time.Millisecond
	service.Initialize(t.Context())
	if _, err := service.SaveToken(t.Context(), []byte("runtime-extension-token")); err != nil {
		t.Fatal(err)
	}
	runtime, err := service.AcquireSession(t.Context(), "task-slow", 0, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	executed := make(chan error, 1)
	go func() {
		_, err := runtime.Execute(t.Context(), "page.read", map[string]any{})
		executed <- err
	}()
	<-controller.executeStarted

	started := time.Now()
	err = service.Close()
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("Close waited %s behind an in-flight Execute", elapsed)
	}
	if ErrorCode(err) != CodeBusy || !ErrorRetryable(err) {
		t.Fatalf("Close behind an in-flight Execute returned %v (code=%q)", err, ErrorCode(err))
	}
	if controller.releaseCalls != 0 {
		t.Fatalf("release reached the controller while Execute held the session: %d", controller.releaseCalls)
	}
	if _, err := runtime.Execute(t.Context(), "tabs.list", map[string]any{}); ErrorCode(err) != CodeSessionStale {
		t.Fatalf("a released session admitted a new operation: %v", err)
	}

	close(controller.executeGate)
	if err := <-executed; err != nil {
		t.Fatalf("in-flight Execute failed after deferred release: %v", err)
	}
	<-controller.releaseDone
	waitForControllerCalls(t, func() bool { return service.Status(t.Context()).SessionGeneration == 0 })
	if err := runtime.Release(t.Context()); err != nil {
		t.Fatalf("second release must be a no-op: %v", err)
	}
	if controller.releaseCalls != 1 {
		t.Fatalf("controller released %d times", controller.releaseCalls)
	}
}

func TestServiceCloseDoesNotWaitBehindABlockedAcquire(t *testing.T) {
	vault := credential.New(store.NewMemoryStore(), credential.Options{Key: strings.Repeat("w", 32)})
	controller := &fakeControllerClient{result: validationResult(41, 1, 1)}
	service := New(vault, controller, "default")
	service.closeTimeout = 50 * time.Millisecond
	service.Initialize(t.Context())
	if _, err := service.SaveToken(t.Context(), []byte("runtime-extension-token")); err != nil {
		t.Fatal(err)
	}
	release, lockErr := service.acquireOperations(t.Context(), true)
	if lockErr != nil {
		t.Fatal(lockErr)
	}
	defer release()

	started := time.Now()
	err := service.Close()
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("Close waited %s behind the operation lock", elapsed)
	}
	if ErrorCode(err) != CodeBusy {
		t.Fatalf("Close behind the operation lock returned %v", err)
	}
}

func waitForControllerCalls(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for controller call")
		}
		time.Sleep(time.Millisecond)
	}
}

// The Controller ends a session at expires_at by itself. A holder that never
// calls again must not keep the profile busy afterwards.
func TestRuntimeSessionPastControllerExpiryNoLongerBlocksTheProfile(t *testing.T) {
	vault := credential.New(store.NewMemoryStore(), credential.Options{Key: strings.Repeat("t", 32)})
	controller := &fakeControllerClient{result: validationResult(41, 1, 1)}
	service := New(vault, controller, "default")
	service.Initialize(t.Context())
	if _, err := service.SaveToken(t.Context(), []byte("runtime-extension-token")); err != nil {
		t.Fatal(err)
	}
	controller.lease = SessionLease{SchemaVersion: 1, State: "acquired", ProfileID: "default", Lane: "mcp",
		SessionID: "session-expired", CredentialGeneration: 1, ControllerGeneration: 50, SessionGeneration: 2, PageGeneration: 1,
		ExpiresAt: time.Now().UTC().Add(-leaseExpiryGrace - time.Second)}
	held, err := service.AcquireSession(t.Context(), "task-idle", 0, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	controller.lease = SessionLease{}
	next, err := service.AcquireSession(t.Context(), "task-next", 0, time.Minute)
	if err != nil {
		t.Fatalf("acquire after the held lease expired: %v", err)
	}
	if controller.releaseCalls != 0 {
		t.Fatalf("expired lease was released at the Controller again: %d", controller.releaseCalls)
	}
	if _, err := held.Execute(t.Context(), "tabs.list", map[string]any{}); ErrorCode(err) != CodeSessionStale {
		t.Fatalf("expired holder execute error = %v", err)
	}
	if err := held.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.AcquireSession(t.Context(), "task-conflict", 0, time.Minute); ErrorCode(err) != CodeBusy {
		t.Fatalf("live lease no longer blocks: %v", err)
	}
	if err := next.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
}
