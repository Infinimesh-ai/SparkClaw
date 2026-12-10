package store

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// credentialSecretsEqual is a test-only comparison helper; the credential
// vault keeps its own equality check next to its replay logic.
func credentialSecretsEqual(left, right app.CredentialSecret) bool {
	return left.Ref == right.Ref && left.Kind == right.Kind && left.Value == right.Value &&
		left.CreatedAt.Equal(right.CreatedAt) && left.UpdatedAt.Equal(right.UpdatedAt)
}
