package apns

import "testing"

// A send without a caller-supplied client must still be bounded.
func TestDefaultHTTPClientHasTimeout(t *testing.T) {
	if defaultHTTPClient.Timeout <= 0 {
		t.Fatal("default APNs client has no timeout")
	}
}
