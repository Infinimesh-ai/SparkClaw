package settings

import (
	"context"
	"errors"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/integrationconfig"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type fakeConnectors struct {
	status    app.ConnectorStatus
	statusErr error
	setErr    error
}

func (f *fakeConnectors) ListStatus(context.Context, string) ([]app.ConnectorStatus, error) {
	return []app.ConnectorStatus{f.status}, nil
}

func (f *fakeConnectors) Status(context.Context, string, string) (app.ConnectorStatus, error) {
	return f.status, f.statusErr
}

func (f *fakeConnectors) SetEnabled(_ context.Context, _, _, _ string, enabled bool, _ int64) (app.ConnectorStatus, error) {
	if f.setErr != nil {
		return app.ConnectorStatus{}, f.setErr
	}
	f.status.Enabled = enabled
	return f.status, nil
}

func TestInvalidInputCarriesOneCode(t *testing.T) {
	_, err := NormalizeOwner(app.OwnerProfile{}, " ", "", nil)
	var coded interface{ ErrorCode() string }
	if !IsInvalid(err) || !errors.As(err, &coded) || coded.ErrorCode() != "invalid_input" {
		t.Fatalf("NormalizeOwner error = %#v", err)
	}
}

func TestOwnerChangeChecksTheRevisionItWasMadeAgainst(t *testing.T) {
	service := New(store.NewMemoryStore(), nil, nil)
	p := Principal{OwnerID: "owner-1", ActorID: "owner-1"}
	current, found, err := service.Owner(context.Background(), p)
	if err != nil || found || current.DisplayName != "Owner" || !current.CreatedAt.IsZero() {
		t.Fatalf("new owner = %+v found=%v err=%v", current, found, err)
	}
	stale := "stale"
	if _, err := service.UpdateOwner(context.Background(), p, OwnerChange{DisplayName: "Ada", ExpectedRevision: &stale}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale revision error = %v", err)
	}
	empty := ""
	if _, err := service.UpdateOwner(context.Background(), p, OwnerChange{DisplayName: "Ada", ExpectedRevision: &empty}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("empty revision error = %v", err)
	}
	revision := Revision(current)
	updated, err := service.UpdateOwner(context.Background(), p, OwnerChange{DisplayName: " Ada ", ExpectedRevision: &revision})
	if err != nil || updated.DisplayName != "Ada" {
		t.Fatalf("update = %+v %v", updated, err)
	}
	// Without a revision (the host WebChat), the change is still checked.
	if _, err := service.UpdateOwner(context.Background(), p, OwnerChange{DisplayName: "", Email: "x"}); !IsInvalid(err) {
		t.Fatalf("invalid change error = %v", err)
	}
}

func TestConnectorChangeValidationAndErrors(t *testing.T) {
	enabled, version := true, int64(0)
	negative := int64(-1)
	for _, fixture := range []struct {
		name   string
		change ConnectorChange
		fake   fakeConnectors
		want   func(error) bool
	}{
		{"padded channel", ConnectorChange{Channel: " alpha", Enabled: &enabled, ExpectedVersion: &version}, fakeConnectors{}, IsInvalid},
		{"empty channel", ConnectorChange{Enabled: &enabled, ExpectedVersion: &version}, fakeConnectors{}, IsInvalid},
		{"no enabled", ConnectorChange{Channel: "alpha", ExpectedVersion: &version}, fakeConnectors{}, IsInvalid},
		{"negative version", ConnectorChange{Channel: "alpha", Enabled: &enabled, ExpectedVersion: &negative}, fakeConnectors{}, IsInvalid},
		{"unknown channel", ConnectorChange{Channel: "nope", Enabled: &enabled, ExpectedVersion: &version}, fakeConnectors{statusErr: errors.New("not registered")},
			func(err error) bool { return errors.Is(err, ErrConnectorNotFound) }},
		{"stale revision", ConnectorChange{Channel: "alpha", Enabled: &enabled, ExpectedVersion: &version, ExpectedRevision: "stale"}, fakeConnectors{},
			func(err error) bool { return errors.Is(err, ErrRevisionConflict) }},
		{"version conflict", ConnectorChange{Channel: "alpha", Enabled: &enabled, ExpectedVersion: &version}, fakeConnectors{setErr: store.ErrConnectorSettingConflict},
			func(err error) bool { return errors.Is(err, ErrRevisionConflict) }},
		{"store failure", ConnectorChange{Channel: "alpha", Enabled: &enabled, ExpectedVersion: &version}, fakeConnectors{setErr: errors.New("disk")},
			func(err error) bool { return errors.Is(err, ErrConnectorOutcomeUnknown) }},
		{"applied", ConnectorChange{Channel: "alpha", Enabled: &enabled, ExpectedVersion: &version}, fakeConnectors{},
			func(err error) bool { return err == nil }},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			fake := fixture.fake
			_, err := New(store.NewMemoryStore(), &fake, nil).SetConnector(context.Background(), Principal{OwnerID: "o", ActorID: "o"}, fixture.change)
			if !fixture.want(err) {
				t.Fatalf("error = %v", err)
			}
		})
	}
	if _, err := New(store.NewMemoryStore(), nil, nil).SetConnector(context.Background(), Principal{}, ConnectorChange{}); !errors.Is(err, ErrConnectorUnavailable) {
		t.Fatalf("no connectors error = %v", err)
	}
}

func TestCredentialChangesCheckTheIntegrationAndCredential(t *testing.T) {
	service := New(store.NewMemoryStore(), nil, nil)
	if _, err := service.CheckCredential(context.Background(), CredentialChange{IntegrationID: integrationconfig.InfoID}, "c"); !errors.Is(err, ErrIntegrationUnavailable) {
		t.Fatalf("no integrations error = %v", err)
	}
	service = New(store.NewMemoryStore(), nil, integrationsStub{})
	if _, err := service.CheckCredential(context.Background(), CredentialChange{IntegrationID: "other"}, "c"); !errors.Is(err, ErrIntegrationNotFound) {
		t.Fatalf("unknown integration error = %v", err)
	}
	if _, err := service.DeleteCredential(context.Background(), CredentialChange{IntegrationID: integrationconfig.LocalMindID}, ""); !IsInvalid(err) {
		t.Fatalf("blank credential error = %v", err)
	}
	if _, err := service.AddCredential(context.Background(), CredentialChange{IntegrationID: integrationconfig.InfoID}, func(any) error { return errors.New("bad") }); !IsInvalid(err) {
		t.Fatalf("undecodable credential error = %v", err)
	}
}

type integrationsStub struct{ Integrations }

func TestInputChecks(t *testing.T) {
	for _, fixture := range []struct {
		name  string
		err   error
		valid bool
	}{
		{"binding id", CheckBindingID("binding_1"), true},
		{"binding id with a path", CheckBindingID("a/b"), false},
		{"padded binding id", CheckBindingID(" a"), false},
		{"any status", CheckBindingStatus(""), true},
		{"active status", CheckBindingStatus(app.NotificationBindingActive), true},
		{"unknown status", CheckBindingStatus("sleeping"), false},
		{"weixin without credential", CheckBindingCredential("weixin", "", ""), true},
		{"weixin with credential", CheckBindingCredential("weixin", "secret", ""), false},
		{"telegram with token", CheckBindingCredential("telegram", "", "token"), true},
		{"record id", CheckRecordID("mcp_ticket-1"), true},
		{"record id with a dot", CheckRecordID("a.b"), false},
		{"default ticket", CheckTicketRequest("", 0), true},
		{"short ticket", CheckTicketRequest("", 59), false},
		{"long ticket", CheckTicketRequest("", 86401), false},
		{"domain with a newline", CheckTicketRequest("a\nb", 3600), false},
	} {
		if (fixture.err == nil) != fixture.valid || fixture.err != nil && !IsInvalid(fixture.err) {
			t.Errorf("%s: error = %v", fixture.name, fixture.err)
		}
	}
}
