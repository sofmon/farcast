package pricing

import (
	"math"
	"testing"
	"time"
)

// ADR 0012 and ADR 0025 quote $0.81 an hour on demand and $0.47 on Spot for
// one L4, and $0.97 for the next machine up. Checked here by hand:
// 0.7068 + 0.067 + 4×0.003 + 16×0.00035 + 100×0.000137.
func TestOneL4CostsWhatTheADRsSay(t *testing.T) {
	small, known := AcceleratedPodHourlyUSD(ClassL4, 1, 3500, 12*1024, false)
	if !known {
		t.Fatal("a Pod that fits g2-standard-4 was not recognised")
	}
	closeTo(t, small, 0.8051, "one L4 on demand")
	spot, _ := AcceleratedPodHourlyUSD(ClassL4, 1, 3500, 12*1024, true)
	closeTo(t, spot, 0.4632, "one L4 on Spot")
	next, _ := AcceleratedPodHourlyUSD(ClassL4, 1, 7000, 26*1024, false)
	closeTo(t, next, 0.9695, "one L4 on g2-standard-8")
}

// Google's own example bills a Pod that asks for 11 vCPUs and 40 GB as a
// g2-standard-12.
func TestThePodInGooglesExampleIsBilledAsGoogleSays(t *testing.T) {
	m, known := MachineFor(ClassL4, 1, 11000, 40*1024)
	if !known || m.Name != "g2-standard-12" {
		t.Fatalf("machine = %q (known %v), want g2-standard-12", m.Name, known)
	}
}

// GKE keeps part of every machine for itself, so a Pod asking for all of one
// needs the next.
func TestAPodThatAsksForAWholeMachineNeedsTheNextOne(t *testing.T) {
	for _, c := range []struct {
		cpu, mem int
		want     string
	}{
		{4000, 1024, "g2-standard-8"},
		{1000, 16 * 1024, "g2-standard-8"},
		{3900, 13 * 1024, "g2-standard-4"},
	} {
		if m, _ := MachineFor(ClassL4, 1, c.cpu, c.mem); m.Name != c.want {
			t.Errorf("%dm/%dMi is billed as %s, want %s", c.cpu, c.mem, m.Name, c.want)
		}
	}
}

// The property the cost guard rests on: over every size a Pod can ask for, the
// machine it is priced as holds it, and none that holds it is cheaper. And
// asking for more is never cheaper.
func TestNoPodIsPricedBelowTheMachineThatFitsIt(t *testing.T) {
	for _, spot := range []bool{false, true} {
		for gpus := 0; gpus <= 9; gpus++ {
			var lastRow float64
			for cpu := 0; cpu <= 100_000; cpu += 700 {
				var last float64
				for mem := 0; mem <= 400*1024; mem += 5000 {
					m, known := MachineFor(ClassL4, gpus, cpu, mem)
					usd, _ := AcceleratedPodHourlyUSD(ClassL4, gpus, cpu, mem, spot)
					if usd <= 0 {
						t.Fatalf("%d GPUs, %dm/%dMi is priced at %v", gpus, cpu, mem, usd)
					}
					fits := false
					for _, other := range ladders[ClassL4] {
						if !other.fits(max(gpus, 1), cpu, mem) {
							continue
						}
						fits = true
						if !known || other.HourlyUSD(spot) < usd {
							t.Fatalf("%d GPUs, %dm/%dMi priced as %s (known %v); %s fits it", gpus, cpu, mem, m.Name, known, other.Name)
						}
					}
					if known && !m.fits(max(gpus, 1), cpu, mem) {
						t.Fatalf("%d GPUs, %dm/%dMi does not fit %s", gpus, cpu, mem, m.Name)
					}
					if known != fits {
						t.Fatalf("%d GPUs, %dm/%dMi: known %v, but fits something %v", gpus, cpu, mem, known, fits)
					}
					if usd < last {
						t.Fatalf("%d GPUs, %dm: asking for more memory (%dMi) is cheaper", gpus, cpu, mem)
					}
					last = usd
					if mem == 0 {
						if usd < lastRow {
							t.Fatalf("%d GPUs: asking for more CPU (%dm) is cheaper", gpus, cpu)
						}
						lastRow = usd
					}
				}
			}
		}
	}
}

// What the table does not know costs what the dearest machine in it costs, on
// demand whatever the Pod says about Spot.
func TestAnUnknownGPUIsPricedAsTheDearestKnownAndNeverAtZero(t *testing.T) {
	top := dearest()
	if top.Name != "g2-standard-96" {
		t.Fatalf("dearest = %s", top.Name)
	}
	for _, c := range []struct {
		class     string
		gpus, cpu int
	}{{"nvidia-h100-80gb", 1, 1000}, {"", 1, 1000}, {ClassL4, 9, 1000}, {ClassL4, 1, 1_000_000}} {
		usd, known := AcceleratedPodHourlyUSD(c.class, c.gpus, c.cpu, 1024, true)
		if known || usd != top.HourlyUSD(false) {
			t.Errorf("%+v = %v (known %v), want the dearest machine's on-demand price %v", c, usd, known, top.HourlyUSD(false))
		}
	}
}

func TestEachLadderRunsFromTheCheapestUp(t *testing.T) {
	for class, ladder := range ladders {
		for i, m := range ladder {
			if m.spotUSD >= m.onDemandUSD || m.spotUSD <= 0 {
				t.Errorf("%s %s: Spot %v against %v on demand", class, m.Name, m.spotUSD, m.onDemandUSD)
			}
			if i > 0 && (m.HourlyUSD(false) <= ladder[i-1].HourlyUSD(false) || m.HourlyUSD(true) <= ladder[i-1].HourlyUSD(true)) {
				t.Errorf("%s: %s is not dearer than %s", class, m.Name, ladder[i-1].Name)
			}
		}
	}
}

// ADR 0025's arithmetic: a window's start is charged as eight minutes, about
// $0.11 of an L4.
func TestAStartIsEightMinutes(t *testing.T) {
	usd, _ := AcceleratedPodHourlyUSD(ClassL4, 1, 3500, 12*1024, false)
	if StartCharge != 8*time.Minute || math.Abs(usd*StartCharge.Hours()-0.107) > 0.001 {
		t.Errorf("a start costs %.4f for %s", usd*StartCharge.Hours(), StartCharge)
	}
}

func TestTheClusterFeeIsADR0003s(t *testing.T) {
	closeTo(t, ClusterHourlyUSD*HoursPerMonth, 37, "the cluster for a month")
}
