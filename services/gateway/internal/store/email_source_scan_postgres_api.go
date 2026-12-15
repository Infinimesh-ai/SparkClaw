package store

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func (s *PostgresStore) ScanEmailCaptures(ctx context.Context, c EmailCaptureScan) ([]app.EmailCaptureVersion, error) {
	return emailPostgresRun(s, ctx, OperationScanEmailCaptures, c.OwnerID, "", nil, false, func(e *emailEngine) ([]app.EmailCaptureVersion, error) { return emailScanCaptures(e, c) })
}
