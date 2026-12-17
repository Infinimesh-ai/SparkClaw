package modelrouter

import (
	"testing"
	"time"
)

// vLLM's server closes an idle connection after 5 seconds.
func TestModelTransportDropsIdleConnectionsBeforeTheServer(t *testing.T) {
	if modelTransport.IdleConnTimeout <= 0 || modelTransport.IdleConnTimeout >= 5*time.Second {
		t.Fatalf("idle timeout = %s", modelTransport.IdleConnTimeout)
	}
}
