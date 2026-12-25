package pricing

// What a GiB costs that a published application sends to its visitors, at list
// prices for Region on Google's Standard network tier. The ADR's *Cost* and
// *Sources* have the working and the pages ([ADR 0026]).
//
// The sum is high on purpose, because it is what a public budget is spent in
// and what closes a site (decision 10). Google gives 200 GiB a month away
// before it charges for sending, and that is not counted. A crossing between
// zones is charged only when the entrance and the application run in different
// ones, and one is always counted.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
const (
	SendingUSDPerGiB      = 0.085 // from the region to the internet
	BalancerUSDPerGiB     = 0.008 // what the load balancer handles on the way out
	ZoneCrossingUSDPerGiB = 0.010 // from the application's zone to the entrance's

	TrafficUSDPerGiB = SendingUSDPerGiB + BalancerUSDPerGiB + ZoneCrossingUSDPerGiB

	// TrafficAsOf dates the prices above. They were read half a year after the
	// rate card, so AsOf would date them wrongly.
	TrafficAsOf = "2026-12"
)

// bytesPerGiB is 2^30, the unit Google bills in. A GB of 10^9 bytes would
// count every byte 7% too dear.
const bytesPerGiB = 1 << 30

// TrafficUSD is what sending this many bytes to visitors costs.
//
// The bytes are what the wire carried: whoever counts them adds the headers it
// cannot see before it asks.
func TrafficUSD(bytes uint64) float64 {
	return float64(bytes) / bytesPerGiB * TrafficUSDPerGiB
}
