package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/farsight/cli/internal/allthing"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/fatline/tunnel"
)

// newAICommand builds the `farcast ai` group.
func newAICommand() Command {
	subs := NewRegistry()
	subs.Register(&aiDeployCommand{})
	subs.Register(&aiStatusCommand{})
	subs.Register(newAITaskCommand())
	subs.Register(&aiHoldCommand{})
	subs.Register(&aiReleaseCommand{})
	return &group{
		name:     "ai",
		synopsis: "AllThing, which answers with models the instance runs itself (deploy, status, task, hold, release)",
		subs:     subs,
		usage: `
Usage: farcast ai <deploy|status|task|hold|release> [flags] [arguments]

AllThing answers with open models that run on a rented GPU inside the
instance. A GPU is up only while there is work for it: tasks say how often they
need an answer and how late it may come, and AllThing groups the waiting work
into windows, one model at a time.

Subcommands:
  deploy <instance>              Put AllThing's gateway into the instance, with an
                                 identity and storage keys of its own. It starts
                                 no GPU and deploys no model
  status <instance>              Which model serves each depth, the next windows,
                                 the tasks and the month's cost, and what keeps
                                 a window from opening
  task add <instance> <name>     Add a prompt of your own on a schedule, once
                                 you have seen what it adds to the month
  task list <instance>           Every task, the applications' among them
  task show <instance> <task>    One of your tasks, with its newest answers
  task remove <instance> <task>  Remove one, with its waiting work and answers
  hold <instance>                Keep new windows from opening; an open one goes
                                 on until its work is done
  release <instance>             Let them open again, after a hold or after
                                 windows that failed

'task remove' asks first, or takes --yes. 'task add' asks for what these do not
give:
` + aiTaskAddFlags + `
All but 'deploy' speak to AllThing's gateway through the FatLine tunnel, in a
session of their own that FatLine relays and cannot read. They write nothing to
the cluster's API, so they take no --plan and no --confirm. 'deploy' takes both.`,
	}
}

// aiClient is what the commands need of AllThing's control listener.
type aiClient interface {
	State(ctx context.Context) (control.State, error)
	Quote(ctx context.Context, task control.Task) (control.Quote, error)
	AddTask(ctx context.Context, add control.AddTask) (control.Quote, error)
	RemoveTask(ctx context.Context, name string) error
	Tasks(ctx context.Context) (control.Tasks, error)
	Answers(ctx context.Context, name string) (control.Answers, error)
	Hold(ctx context.Context) error
	Release(ctx context.Context) error
}

// aiConnectTimeout bounds opening the tunnel. Each call over it has a limit of
// its own (internal/allthing).
const aiConnectTimeout = 30 * time.Second

// openAllThingDefault is what the commands open the gateway with. It is a
// package variable so that the package's tests refuse it: none reaches a real
// tunnel by leaving it unset.
var openAllThingDefault = openAllThing

// openAllThing opens an instance's gateway through the operator's tunnel.
func openAllThing(ctx context.Context, env *Env, name string) (aiClient, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, aiConnectTimeout)
	defer cancel()
	conn, mtls, err := instanceTunnel(ctx, env, name)
	if err != nil {
		return nil, nil, withKind(tunnelKind(err), fmt.Errorf("opening the tunnel of %q: %w", name, err))
	}
	client, err := allthing.New(allthing.Conn(conn), name, mtls.CACertPEM, mtls.ClientCertPEM, mtls.ClientKeyPEM)
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return client, func() { _ = conn.Close() }, nil
}

// deployedAI is the record of an instance that has AllThing and a tunnel to
// reach it by. It is refused from the record alone, so nothing is sent for an
// instance that could not answer.
func deployedAI(env *Env, name string) (*config.InstanceMetadata, error) {
	meta, err := env.ConfigDir.LoadInstanceMetadata(name)
	if err != nil {
		return nil, fmt.Errorf("load instance %q: %w", name, err)
	}
	if err := recordNamed(meta, name); err != nil {
		return nil, err
	}
	if meta.AI == nil || !meta.AI.Deployed {
		return nil, fmt.Errorf("instance %q has no AllThing; run 'farcast ai deploy %s'", name, name)
	}
	if meta.Carrier == nil || meta.Carrier.Endpoint == "" {
		return nil, withKind(kindNotConnected, fmt.Errorf("instance %q has no tunnel; run 'farcast connect %s' first", name, name))
	}
	return meta, nil
}

// aiFailed is a call's failure with what the operator does about it.
func aiFailed(name string, err error) error {
	var advice string
	var version *allthing.VersionError
	var refused *allthing.Refusal
	switch {
	case err == nil:
		return nil
	case errors.Is(err, tunnel.ErrUnknownRoute):
		return withKind(kindVersionSkew, fmt.Errorf("the FatLine of %q was deployed by a farcast that did not know AllThing, and has no route to it; run 'farcast redeploy %s'", name, name))
	case errors.Is(err, tunnel.ErrServiceUnreachable):
		return withKind(kindTunnelUnreachable, fmt.Errorf("AllThing's gateway is not running in %q; 'farcast ps %s --all' shows whether it runs, and 'farcast ai deploy %s' deploys it again", name, name, name))
	case errors.Is(err, allthing.ErrNotTheGateway):
		advice = fmt.Sprintf("its certificates last 90 days, and 'farcast ai deploy %s' renews them", name)
	case errors.Is(err, allthing.ErrCertificateRefused):
		advice = fmt.Sprintf("the gateway trusts the instance CA it was deployed with, and 'farcast ai deploy %s' gives it the one on this machine", name)
	case errors.As(err, &version):
		advice = "use a farcast at least as new as the gateway"
		if version.GatewayOlder() {
			advice = fmt.Sprintf("'farcast ai deploy %s' deploys this farcast's", name)
		}
		return withKind(kindVersionSkew, fmt.Errorf("%w; %s", err, advice))
	case errors.As(err, &refused):
		if advice = refusalAdvice(name, refused.Code); advice == "" {
			return err
		}
	case errors.Is(err, allthing.ErrUnanswered):
		return withKind(tunnelKind(err), fmt.Errorf("%w; 'farcast ai status %s' shows how it stands", err, name))
	default:
		return withKind(tunnelKind(err), err)
	}
	return fmt.Errorf("%w; %s", err, advice)
}

// refusalAdvice is what clears a refusal, by its code, or "" where the
// gateway's own words are all there is to say.
func refusalAdvice(name, code string) string {
	switch code {
	case aiCodeSealed:
		return fmt.Sprintf("'farcast storage unseal %s' opens storage", name)
	case aiCodeUnavailable:
		return fmt.Sprintf("'farcast ai status %s' shows how it stands", name)
	case aiCodeUnsupported:
		return fmt.Sprintf("the gateway may be older than this farcast; 'farcast ai deploy %s' deploys this one's", name)
	case control.CodeNotFound:
		return fmt.Sprintf("'farcast ai task list %s' shows what there is", name)
	case control.CodeDearer:
		return "nothing was added; run the command again to see the new price"
	case control.CodeUnmetered:
		return fmt.Sprintf("nothing can be said to fit until the kernel meters the instance; 'farcast costs %s' says what it knows", name)
	}
	return ""
}

// The gateway's words farcast acts on or explains, beside allthing/control's.
// They are the gateway's own constants, which farcast mirrors rather than link
// its server; a test holds the two to each other.
const (
	aiCodeSealed      = "sealed"
	aiCodeUnsupported = "unsupported"
	aiCodeUnavailable = "unavailable"

	aiStateReady    = "ready"
	aiStateStarting = "starting"
	aiStateAsleep   = "asleep"
	aiStateHeld     = "held"
	aiStateAbsent   = "absent"

	aiHoldCost     = "cost"
	aiHoldStorage  = "storage"
	aiHoldRuntime  = "runtime"
	aiHoldOperator = "operator"

	// aiOperator is the owner of the operator's own tasks. An application's
	// is app/<namespace>/<name>.
	aiOperator = "operator"
)

// aiLeafWarning is how long before the gateway's certificates lapse the
// commands begin to say so.
const aiLeafWarning = 21 * 24 * time.Hour

// warnAILeaf says that the gateway's certificates lapse soon, or have. Nothing
// renews them by itself, and once they have lapsed nobody reaches the gateway.
func warnAILeaf(env *Env, name string, meta *config.InstanceMetadata, now time.Time) {
	expires := meta.AI.LeafExpires
	if expires.IsZero() || expires.Sub(now) >= aiLeafWarning {
		return
	}
	what := "lapse on"
	if !expires.After(now) {
		what = "lapsed on"
	}
	fprintf(env.Err, "warning: the certificates of AllThing's gateway %s %s; 'farcast ai deploy %s' renews them\n",
		what, expires.UTC().Format("2006-01-02"), name)
}

// machineZone is this machine's time zone by its IANA name, as the system
// itself finds it: TZ, or else what /etc/localtime points to. It is "" when
// neither names one, and never "Local", which would mean something else on the
// machine it is sent to.
func machineZone() string {
	return zoneOf(os.Getenv("TZ"), func() (string, error) { return os.Readlink("/etc/localtime") })
}

func zoneOf(tz string, localtime func() (string, error)) string {
	name := strings.TrimPrefix(tz, ":")
	if name == "" {
		target, err := localtime()
		if err != nil {
			return ""
		}
		name = target
	}
	// Both may be a path into the zone database, wherever that is kept.
	if _, after, ok := strings.Cut(name, "zoneinfo/"); ok {
		name = after
	}
	if name == "" || name == "Local" {
		return ""
	}
	if _, err := time.LoadLocation(name); err != nil {
		return ""
	}
	return name
}

// location is the zone of a name, UTC for one this machine does not know. What
// is printed in it names the zone (aiTime), so that never passes unseen.
func location(zone string) *time.Location {
	if zone == "" || zone == "Local" {
		return time.UTC
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// aiTime is a moment as the report prints it, with its zone.
func aiTime(t time.Time, loc *time.Location) string {
	if t.IsZero() {
		return "-"
	}
	return t.In(loc).Format("2006-01-02 15:04 MST")
}
