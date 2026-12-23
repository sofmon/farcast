package pricing

import "time"

// A Pod that asks for a GPU is not billed by its requests. Autopilot bills the
// whole machine that fits it, plus a premium on that machine's GPUs, vCPUs and
// memory, so its price is found by walking a ladder of machines and never by
// adding a GPU line to PodHourlyUSD ([ADR 0012] decision 17).
//
// Everything below is a dated model of published prices, like the rate card
// above it. Three things in it have not been seen on a bill: which machine
// Autopilot really picks (its rule is "the machine type that most closely
// fits", and unpublished beyond that), the size of the boot disk it gives the
// machine, and how long an empty machine keeps billing.
//
// [ADR 0012]: ../../docs/adr/0012-allthing-private-inference-first.md

// AcceleratorAsOf dates the machine prices below, which are us-central1's as
// the general-purpose rate card is. Spot prices move: Google may change one
// once a day.
const AcceleratorAsOf = "2026-12"

// The Autopilot premiums on a machine a GPU Pod is given, per hour, and the
// boot disk the machine is assumed to have: 100 GiB of balanced disk.
const (
	l4PremiumUSD       = 0.067
	gpuVCPUPremiumUSD  = 0.003
	gpuGiBPremiumUSD   = 0.00035
	l4SpotPremiumUSD   = 0.02
	gpuVCPUSpotPremium = 0.0011
	gpuGiBSpotPremium  = 0.00013

	bootDiskGiB          = 100
	balancedDiskGiBHours = 0.000136986
)

// ClassL4 is the one GPU class this table prices, as the cloud names it in the
// node selector that asks for it.
const ClassL4 = "nvidia-l4"

// Machine is one machine a GPU Pod can be billed as.
type Machine struct {
	Name string
	GPUs int
	VCPU int
	GiB  int

	// onDemandUSD and spotUSD are the machine alone, per hour, without the
	// premium and the disk.
	onDemandUSD, spotUSD float64
}

// ladders holds each class's machines from the cheapest up. A test holds them
// to that order, because MachineFor takes the first that fits.
//
// The Spot price of g2-standard-24 is not published beside the others; it is
// half of g2-standard-48's, as its on-demand price is.
var ladders = map[string][]Machine{
	ClassL4: {
		{Name: "g2-standard-4", GPUs: 1, VCPU: 4, GiB: 16, onDemandUSD: 0.706832276, spotUSD: 0.423016},
		{Name: "g2-standard-8", GPUs: 1, VCPU: 8, GiB: 32, onDemandUSD: 0.853624312, spotUSD: 0.510832},
		{Name: "g2-standard-12", GPUs: 1, VCPU: 12, GiB: 48, onDemandUSD: 1.000416348, spotUSD: 0.598648},
		{Name: "g2-standard-16", GPUs: 1, VCPU: 16, GiB: 64, onDemandUSD: 1.147208384, spotUSD: 0.686464},
		{Name: "g2-standard-32", GPUs: 1, VCPU: 32, GiB: 128, onDemandUSD: 1.734376528, spotUSD: 1.037728},
		{Name: "g2-standard-24", GPUs: 2, VCPU: 24, GiB: 96, onDemandUSD: 2.000832696, spotUSD: 1.197296},
		{Name: "g2-standard-48", GPUs: 4, VCPU: 48, GiB: 192, onDemandUSD: 4.001665392, spotUSD: 2.394592},
		{Name: "g2-standard-96", GPUs: 8, VCPU: 96, GiB: 384, onDemandUSD: 8.003330784, spotUSD: 4.789184},
	},
}

// HourlyUSD is the machine's whole price for an hour: the machine, Autopilot's
// premium on it, and its boot disk.
func (m Machine) HourlyUSD(spot bool) float64 {
	machine, gpu, vcpu, gib := m.onDemandUSD, l4PremiumUSD, gpuVCPUPremiumUSD, gpuGiBPremiumUSD
	if spot {
		machine, gpu, vcpu, gib = m.spotUSD, l4SpotPremiumUSD, gpuVCPUSpotPremium, gpuGiBSpotPremium
	}
	return machine +
		float64(m.GPUs)*gpu + float64(m.VCPU)*vcpu + float64(m.GiB)*gib +
		bootDiskGiB*balancedDiskGiBHours
}

// Allocatable is what Pods can use of the machine once GKE has kept its own
// share: 6 % of the first core, 1 % of the second, 0.5 % of the next two and
// 0.25 % of the rest; and of memory 25 % of the first 4 GiB, 20 % of the next
// 4, 10 % of the next 8, 6 % of the next 112 and 2 % of the rest, with 100 MiB
// more for eviction.
//
// A Pod that asks for all 4 vCPUs of a g2-standard-4 does not fit on one, and
// pricing it as though it did would be wrong in the direction that flatters.
func (m Machine) Allocatable() (cpuMilli, memMiB int) {
	cpu := float64(m.VCPU*1000) - banded(float64(m.VCPU), 1000,
		band{1, 0.06}, band{1, 0.01}, band{2, 0.005}, band{0, 0.0025})
	mem := float64(m.GiB*1024) - 100 - banded(float64(m.GiB), 1024,
		band{4, 0.25}, band{4, 0.20}, band{8, 0.10}, band{112, 0.06}, band{0, 0.02})
	return int(cpu), int(mem)
}

// band is one step of a reservation: a share of the next `of` units, or of
// everything left when `of` is 0.
type band struct{ of, share float64 }

func banded(left, unit float64, bands ...band) float64 {
	var kept float64
	for _, b := range bands {
		n := left
		if b.of > 0 {
			n = min(left, b.of)
		}
		kept += n * b.share * unit
		left -= n
	}
	return kept
}

func (m Machine) fits(gpus, cpuMilli, memMiB int) bool {
	cpu, mem := m.Allocatable()
	return gpus <= m.GPUs && cpuMilli <= cpu && memMiB <= mem
}

// MachineFor is the machine a GPU Pod is billed as: the cheapest of its class
// that has the GPUs, the CPU and the memory it asks for.
//
// The bool is false when the class is not in the table, or when nothing in the
// table is large enough. The machine is then the dearest one known. A meter
// that priced what it does not recognise at nothing would report the most
// expensive mistake an instance can make as free. It is still only the dearest
// this table knows, and other GPUs cost more, which is why the caller counts
// such Pods and says so.
func MachineFor(class string, gpus, cpuMilli, memMiB int) (Machine, bool) {
	for _, m := range ladders[class] {
		if m.fits(max(gpus, 1), cpuMilli, memMiB) {
			return m, true
		}
	}
	return dearest(), false
}

func dearest() Machine {
	var out Machine
	for _, ladder := range ladders {
		for _, m := range ladder {
			if m.HourlyUSD(false) > out.HourlyUSD(false) {
				out = m
			}
		}
	}
	return out
}

// AcceleratedPodHourlyUSD is a GPU Pod's cost for an hour on a machine of its
// own. The bool is MachineFor's: false means the price is the dearest known.
func AcceleratedPodHourlyUSD(class string, gpus, cpuMilli, memMiB int, spot bool) (float64, bool) {
	m, known := MachineFor(class, gpus, cpuMilli, memMiB)
	return m.HourlyUSD(spot && known), known
}

// StartCharge is the machine time charged once for each start of a GPU Pod,
// beside the time the Pod is seen on a machine. The machine bills while it
// boots, before the Pod is on it, and after the Pod has gone, until it is
// removed, and the meter sees neither.
//
// Eight minutes is an assumption, not a measurement, and is meant to count too
// much rather than too little. Phase 6.2 measures it.
const StartCharge = 8 * time.Minute

// ClusterMonthlyUSD is what an Autopilot cluster costs before FarCast runs
// anything on it: the managed workloads Google schedules and bills for.
//
// It is ADR 0003 §1's modelled figure, not a measured one. TechnoCore cannot
// observe it, so it is never metered. The kernel publishes how much of it is
// still to come in the period, so that nothing plans to spend that money.
const (
	ClusterMonthlyUSD = 37
	ClusterHourlyUSD  = float64(ClusterMonthlyUSD) / HoursPerMonth
)
