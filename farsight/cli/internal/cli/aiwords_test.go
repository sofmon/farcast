//go:build go1.27

package cli

import (
	"testing"

	"github.com/sofmon/farcast/allthing/gateway"
	"github.com/sofmon/farcast/allthing/store"
)

// farcast mirrors the gateway's words rather than link its server.
func TestTheMirroredAIWordsAreTheGateways(t *testing.T) {
	for _, word := range []struct{ mine, theirs string }{
		{aiCodeSealed, gateway.CodeSealed}, {aiCodeUnsupported, gateway.CodeUnsupported}, {aiCodeUnavailable, gateway.CodeUnavailable},
		{aiStateReady, gateway.StateReady}, {aiStateStarting, gateway.StateStarting}, {aiStateAsleep, gateway.StateAsleep},
		{aiStateHeld, gateway.StateHeld}, {aiStateAbsent, gateway.StateAbsent},
		{aiHoldCost, gateway.HoldCost}, {aiHoldStorage, gateway.HoldStorage},
		{aiHoldRuntime, gateway.HoldRuntime}, {aiHoldOperator, gateway.HoldOperator},
		{aiOperator, store.Operator},
	} {
		if word.mine != word.theirs {
			t.Errorf("farcast has %q where the gateway has %q", word.mine, word.theirs)
		}
	}
}
