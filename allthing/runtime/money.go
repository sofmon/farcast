package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/pricing"
)

// KernelStatus reads the document TechnoCore publishes.
type KernelStatus struct {
	Client interface {
		GetConfigMap(ctx context.Context, namespace, name string) (*kube.ConfigMap, error)
	}
}

var errUnreadable = errors.New("runtime: the kernel's status cannot be read")

// Status implements Meter.
func (k KernelStatus) Status(ctx context.Context) (kernel.Status, error) {
	cm, err := k.Client.GetConfigMap(ctx, kernel.DefaultCheckpointNamespace, kernel.DefaultStatusName)
	if err != nil {
		return kernel.Status{}, err
	}
	var s kernel.Status
	if json.Unmarshal([]byte(cm.Data[kernel.StatusKey()]), &s) != nil {
		return kernel.Status{}, errUnreadable
	}
	return s, nil
}

const (
	// keepBack is the share of the limit no window may touch.
	keepBack = 0.05
	// remembered is how long a status is not read again for a question. Before
	// a window opens it always is.
	remembered = 10 * time.Second
)

// money is the kernel's status, and what it allows.
type money struct {
	kernel.Status
	read time.Time
	// blind says why nothing can be known, and then no figure counts.
	blind string
	// said is that the kernel spoke, and lately. It may be blind all the same,
	// because it does not see everything or may stop nothing.
	said bool
}

// reached reports that the limit is reached. What the kernel does not see, or
// may not stop, makes that worse and not less sure. A word this gateway does
// not know is read as it too: a kernel that has a new one has a reason.
func (m money) reached() bool {
	return m.said && (m.Level == cost.LevelReached.String() || !known(m.Level))
}

// free is what a window may still cost in this period.
func (m money) free(now time.Time) float64 {
	left := max(m.PeriodEnd.Sub(now).Hours(), 0)
	return m.LimitUSD*(1-keepBack) - m.SpentUSD - m.UncountedUSD - m.StandingUSD*left
}

// freeMonth is what the limit leaves for windows in a whole month, beside what
// else runs now. It is the longest month: tasks go on, and what fits into
// February only would be held back in March.
func (m money) freeMonth() float64 {
	if m.daily() {
		return m.freeDay() * pricing.HoursPerMonth / 24
	}
	return m.LimitUSD*(1-keepBack) - m.StandingUSD*31*24
}

// freeDay is the same for a day, under a daily limit.
func (m money) freeDay() float64 { return m.LimitUSD*(1-keepBack) - m.StandingUSD*24 }

// daily reports a limit so short that a month's average hides a dear day.
func (m money) daily() bool { return m.PeriodEnd.Sub(m.PeriodStart) < 48*time.Hour }

// judge reads a status as strictly as it can. What cannot see the meter does
// not spend, so everything that is not plainly good is blindness.
func judge(s kernel.Status, err error, now time.Time) money {
	m := money{Status: s, read: now}
	switch {
	case errors.Is(err, kube.ErrNotFound):
		m.blind = "the kernel has not said what the instance spends"
	case err != nil:
		m.blind = "what the kernel says about spending cannot be read"
	case s.Version != kernel.StatusVersion:
		m.blind = "the kernel and the gateway are of different releases"
	case s.IntervalSeconds <= 0 || now.Sub(s.At) > 4*time.Duration(s.IntervalSeconds)*time.Second:
		m.blind = "the kernel has stopped saying what the instance spends"
	case s.At.Sub(now) > time.Minute:
		m.blind = "the kernel's clock is ahead of the gateway's"
	default:
		m.said = true
	}
	switch {
	case !m.said:
	case s.Incomplete:
		m.blind = "the kernel cannot see everything that runs"
	case !s.Enforcing:
		m.blind = "the kernel was told to stop nothing, and a GPU needs its stop"
	case s.LimitUSD <= 0 || !s.PeriodEnd.After(s.PeriodStart) || !s.PeriodEnd.After(now):
		m.blind = "the kernel gives no cost limit"
	}
	return m
}

func known(level string) bool {
	for l := cost.LevelOK; l <= cost.LevelReached; l++ {
		if l.String() == level {
			return true
		}
	}
	return false
}

// meter reads the status, if the last reading is older than this. One caller
// reads at a time, and the others have what it read: applications ask, and
// the API server is not theirs to ask.
func (e *Engine) meter(ctx context.Context, older time.Duration) money {
	e.metering.Lock()
	defer e.metering.Unlock()
	e.mu.Lock()
	m := e.money
	e.mu.Unlock()
	if !m.read.IsZero() && time.Since(m.read) < older {
		return m
	}
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	s, err := e.Meter.Status(ctx)
	if errors.Is(err, context.Canceled) {
		return m
	}
	m = judge(s, err, time.Now())
	e.mu.Lock()
	defer e.mu.Unlock()
	if m.blind != e.money.blind {
		e.Log.Info("the meter", "blind", m.blind)
	}
	e.money = m
	return m
}

// afford says why a window may not be paid for, and by how much it misses.
func (m money) afford(w schedule.Window, now time.Time) (missing float64, why string) {
	most := max(w.USD, w.MostUSD)
	switch {
	case m.blind != "":
		return 0, m.blind
	case m.reached():
		return 0, "the cost limit is reached"
	case most > 0 && most > m.free(now):
		missing = most - m.free(now)
		return missing, fmt.Sprintf("the next window may cost $%.2f, which is $%.2f more than the limit leaves", most, missing)
	}
	return 0, ""
}
