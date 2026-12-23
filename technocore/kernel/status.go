package kernel

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/pricing"
)

// Status is what the kernel tells the instance's own components about its
// money, on every tick. AllThing reads it before it opens a window: what
// cannot see the meter does not spend ([ADR 0012] decision 15).
//
// It is a document of its own and not a part of the checkpoint for two
// reasons. The checkpoint is written every five minutes, and a window is
// opened on what is true now. And its reader may read this one object and no
// other: the ledger names every application and what each has cost, which is
// nothing a model's gateway needs. Here only what was stopped has a name.
//
// Nothing here is new to the cloud provider. Every figure is arithmetic on its
// own bill and on the limit, which is an argument in the kernel's Deployment;
// the stops are writes it has already logged (see Checkpoint). What a write
// every tick adds is a timestamp every tick that the kernel is alive.
//
// [ADR 0012]: ../../docs/adr/0012-allthing-private-inference-first.md
type Status struct {
	Version int       `json:"version"`
	At      time.Time `json:"at"`
	// IntervalSeconds is how often the kernel writes this, so that a reader
	// can tell an old document from a slow kernel.
	IntervalSeconds int `json:"interval_seconds"`

	// Level is the assessment, in cost.Level's words. A reader that does not
	// know the word treats it as the limit reached.
	Level string `json:"level"`
	// Enforcing is false on a kernel told to stop nothing.
	Enforcing bool `json:"enforcing"`
	// Incomplete says a namespace could not be read, so Spent and the rates
	// may be too low.
	Incomplete bool `json:"incomplete"`

	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`

	LimitUSD float64 `json:"limit_usd"`
	SpentUSD float64 `json:"spent_usd"`
	// RateUSD is the modelled dollars per hour of all that runs now, and
	// WindowsUSD the part of it that AllThing's open windows burn.
	RateUSD    float64 `json:"rate_usd_per_hour"`
	WindowsUSD float64 `json:"windows_usd_per_hour"`
	// StandingUSD is what each hour to come will add to SpentUSD if nothing
	// but the windows changes: everything else that runs, corrected by the
	// bills as SpentUSD is, and the cluster's own fee (cost.Standing).
	StandingUSD float64 `json:"standing_usd_per_hour"`
	// WindowsSpentUSD is what windows have cost in this period. It is inside
	// SpentUSD.
	WindowsSpentUSD float64 `json:"windows_spent_usd"`
	// UncountedUSD is the cluster's fee for the hours of this period that are
	// gone, where SpentUSD does not hold it (cost.Uncounted).
	UncountedUSD float64 `json:"uncounted_usd"`

	// ProjectedOver warns and never acts, here as everywhere (ADR 0009
	// decision 9). It leaves windows out.
	ProjectedOver bool `json:"projected_over"`
	AtFloor       bool `json:"at_floor"`

	// Stopped is information. A record here does not keep a window from
	// opening (Stop).
	Stopped []Stop `json:"stopped"`
}

// StatusVersion is the shape of the document. A reader refuses one it does not
// know.
const StatusVersion = 1

// Where the document is kept.
const (
	DefaultStatusName = "technocore-status"
	statusKey         = "status.json"
)

// StatusKey is where the document lives inside its ConfigMap, exported so a
// reader cannot disagree with the writer about it.
func StatusKey() string { return statusKey }

// Status is the document for the tick rep came from, with whatever the kernel
// stopped on that tick already in it.
func (r *Reconciler) Status(rep Report, enforcing bool) Status {
	interval := r.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	start, end := r.Ledger.Period()
	s := Status{
		Version:         StatusVersion,
		At:              rep.At,
		IntervalSeconds: int(interval / time.Second),
		Level:           rep.Assessment.Level.String(),
		Enforcing:       enforcing,
		Incomplete:      !rep.Complete(),
		PeriodStart:     start,
		PeriodEnd:       end,
		LimitUSD:        r.Limit,
		SpentUSD:        rep.Assessment.Total,
		RateUSD:         rep.RateHourlyUSD,
		WindowsUSD:      rep.RateWindowsUSD,
		StandingUSD:     r.Ledger.Standing(rep.RateHourlyUSD-rep.RateWindowsUSD, pricing.ClusterHourlyUSD),
		WindowsSpentUSD: r.Ledger.Windows(),
		UncountedUSD:    r.Ledger.Uncounted(pricing.ClusterHourlyUSD, rep.At),
		ProjectedOver:   rep.Assessment.ProjectedOver,
		AtFloor:         r.Floor != nil,
		Stopped:         r.Stops,
	}
	if s.Stopped == nil {
		s.Stopped = []Stop{}
	}
	return s
}

// StatusStore writes the document.
type StatusStore interface {
	SaveStatus(ctx context.Context, s Status) error
}

// ConfigMapStatus keeps the document in a ConfigMap.
type ConfigMapStatus struct {
	Client interface {
		SaveConfigMap(ctx context.Context, namespace string, cm kube.ConfigMap) error
	}
}

// SaveStatus writes the document whole, without reading what was there. The
// kernel is its only writer and nothing in it is carried from one tick to the
// next, so there is nothing for a version check to protect.
func (s ConfigMapStatus) SaveStatus(ctx context.Context, st Status) error {
	blob, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("kernel: encode the status: %w", err)
	}
	cm := kube.ConfigMap{
		Metadata: kube.ObjectMeta{
			Name:      DefaultStatusName,
			Namespace: DefaultCheckpointNamespace,
			Labels: map[string]string{
				"app.kubernetes.io/name":       "technocore",
				"app.kubernetes.io/managed-by": "farcast",
			},
		},
		Data: map[string]string{statusKey: string(blob)},
	}
	if err := s.Client.SaveConfigMap(ctx, DefaultCheckpointNamespace, cm); err != nil {
		return fmt.Errorf("kernel: write the status: %w", err)
	}
	return nil
}
