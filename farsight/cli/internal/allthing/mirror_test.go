//go:build go1.27

package allthing

import (
	"testing"

	"github.com/sofmon/farcast/allthing/gateway"
)

// The client states two things of the gateway's without importing its server
// into farcast.
func TestTheClientMirrorsTheGateway(t *testing.T) {
	if headerCode != gateway.HeaderCode {
		t.Errorf("the code's header is %q, the gateway's %q", headerCode, gateway.HeaderCode)
	}
	if MaxRequest != gateway.MaxRequestBytes {
		t.Errorf("the client sends up to %d bytes, the gateway reads %d", MaxRequest, gateway.MaxRequestBytes)
	}
}
