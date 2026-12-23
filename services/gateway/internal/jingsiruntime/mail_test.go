package jingsiruntime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

type mailControl struct {
	registration MailRegistration
	operation    string
	ids          []string
	err          error
}

func (m *mailControl) ApplyMailRegistration(_ context.Context, value MailRegistration) (MailRegistrationResult, error) {
	m.registration = value
	return MailRegistrationResult{Applied: true, Version: value.Version}, m.err
}
func (m *mailControl) MailStatus(context.Context) (MailStatus, error) {
	return MailStatus{RegistrationVersion: 7, Registrations: []RegistrationState{}, Mailboxes: []any{}}, m.err
}
func (m *mailControl) SyncMail(context.Context, string) (any, error) {
	return map[string]any{"scheduled": true}, m.err
}
func (m *mailControl) MailWarnings(context.Context, string, string, int) (any, error) {
	return map[string]any{"items": []any{}}, m.err
}
func (m *mailControl) DeleteMails(_ context.Context, operation string, ids []string) (MailRemoval, error) {
	m.operation, m.ids = operation, ids
	return MailRemoval{DeletedMails: len(ids)}, m.err
}
func (m *mailControl) CleanupMails(_ context.Context, operation string, ids []string) (MailCleanup, error) {
	m.operation, m.ids = operation, ids
	return MailCleanup{Purged: len(ids)}, m.err
}

func TestMailActions(t *testing.T) {
	f := startFixture(t, t.TempDir(), &stepExecutor{})
	ask := func(path, kind string, payload any) runtimeResponse {
		return callRuntime(t, f.url+path, map[string]any{
			"protocol": Protocol, "kind": kind + ".request", "request_id": "request_mail", "authorization": authorization(), "payload": payload,
		}, "")
	}
	f.expectProblem(ask("/v1/mail:status", "mail.status", map[string]any{}), http.StatusNotFound, "not_found")
	control := &mailControl{}
	f.provider.BindMail(control)

	response := ask("/v1/mail-registration:apply", "mail_registration.apply", map[string]any{"version": 5, "mailboxes": []any{map[string]any{"provider": "gmail", "directory": "spaces/s/mail", "enabled": true}}})
	if response.StatusCode != http.StatusOK || nestedValue(t, response.Body, "payload", "version") != float64(5) || len(control.registration.Mailboxes) != 1 || !control.registration.Mailboxes[0].Enabled {
		t.Fatalf("apply = %d %s; got %+v", response.StatusCode, response.Raw, control.registration)
	}
	for path, kind := range map[string]string{"/v1/mail:status": "mail.status", "/v1/mail:sync": "mail.sync", "/v1/mail:warnings": "mail.warnings"} {
		if response = ask(path, kind, map[string]any{}); response.StatusCode != http.StatusOK || nestedString(t, response.Body, "kind") != kind+".result" {
			t.Fatalf("%s = %d %s", path, response.StatusCode, response.Raw)
		}
	}
	for path, kind := range map[string]string{"/v1/mail:delete": "mail.delete", "/v1/mail:cleanup": "mail.cleanup"} {
		if response = ask(path, kind, map[string]any{"operation_id": "op", "mail_ids": []string{"a", "b"}}); response.StatusCode != http.StatusOK || control.operation != "op" || len(control.ids) != 2 {
			t.Fatalf("%s = %d %s", path, response.StatusCode, response.Raw)
		}
		for _, bad := range []map[string]any{{"operation_id": "op"}, {"mail_ids": []string{"a"}}, {"operation_id": "op", "mail_ids": []string{"a b"}}} {
			f.expectProblem(ask(path, kind, bad), http.StatusBadRequest, "invalid_request")
		}
		f.expectProblem(ask(path, "mail.status", map[string]any{}), http.StatusBadRequest, "invalid_request")
	}
	for err, code := range map[error]string{ErrMailConflict: "mail_conflict", ErrMailPaused: "mail_receiving_paused", ErrMailUnqualified: "mail_incremental_unqualified"} {
		control.err = err
		f.expectProblem(ask("/v1/mail:sync", "mail.sync", map[string]any{}), http.StatusConflict, code)
	}
	control.err = errors.New("owner@example.com is broken")
	response = ask("/v1/mail:sync", "mail.sync", map[string]any{})
	f.expectProblem(response, http.StatusServiceUnavailable, "runtime_unavailable")
	if strings.Contains(response.Raw, "example.com") {
		t.Fatal("the problem quotes the error")
	}
}
