package pricing

import (
	"math"
	"testing"
)

// The figures ADR 0026 *Cost* gives the operator, by hand.
func TestTrafficIsPricedAsADR0026Says(t *testing.T) {
	if TrafficUSDPerGiB != 0.103 {
		t.Errorf("a GiB costs $%v, want $0.103: 0.085 to send it, 0.008 for the load balancer, 0.010 between zones", TrafficUSDPerGiB)
	}
	near := func(got, want, by float64, what string) {
		t.Helper()
		if math.Abs(got-want) > by {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}
	near(TrafficUSD(1<<30), 0.103, 1e-12, "one GiB")
	near(TrafficUSD(97<<30), 10, 0.01, "97 GiB, which the ADR calls $10")
	near(TrafficUSD(300_000), 0.0000287775, 1e-9, "a first visit of 300 KB")
	near(TrafficUSD(1), 9.5926e-11, 1e-14, "one byte is not free")
	if TrafficUSD(0) != 0 {
		t.Errorf("no traffic costs %v", TrafficUSD(0))
	}
}

// A count from a component that strangers write to can be any number. The
// price of the largest one is still a number, or the ledger could not add it.
func TestTheLargestCountStillHasAPrice(t *testing.T) {
	got := TrafficUSD(math.MaxUint64)
	if math.IsInf(got, 0) || math.IsNaN(got) || got <= TrafficUSD(math.MaxUint64/2) {
		t.Errorf("the largest count costs %v", got)
	}
}
