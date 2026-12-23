package gateway

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
)

// jingSiOwnerProfiles gives the default owner's profile to JingSi.
type jingSiOwnerProfiles struct{ server *Server }

var _ jingsiruntime.OwnerProfiles = jingSiOwnerProfiles{}

func (p jingSiOwnerProfiles) OwnerProfile(ctx context.Context) (app.OwnerProfile, bool, error) {
	return p.server.store.GetOwnerProfileByID(ctx, app.DefaultOwnerID)
}

func jingSiOwnerName(value jingsiruntime.ContextPackage) string {
	if value.Owner == nil {
		return ""
	}
	return value.Owner.DisplayName
}
