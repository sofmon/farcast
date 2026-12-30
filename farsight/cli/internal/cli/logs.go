package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// logReader is the slice of the cluster client following logs needs.
type logReader interface {
	publicLooker
	Logs(ctx context.Context, out io.Writer, namespace, target string, lines int, follow, previous, door bool) error
}

type logsCommand struct {
	namespace string
	lines     int
	follow    bool
	previous  bool
	// door reads the app's door instead of the application (ADR 0026
	// decision 5): two programs' lines in one stream read as one program's.
	door bool

	// newCluster opens the cluster as the instance's reader (ADR 0023 M2.4).
	// Its Warn is stderr, where the cluster's warnings and the --previous
	// note go, never among the application's bytes.
	newCluster func(clusterRef) (logReader, error)
	now        func() time.Time // time.Now when unset
}

func (*logsCommand) Name() string     { return "logs" }
func (*logsCommand) Synopsis() string { return "Stream an application's logs" }

func (*logsCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast logs <instance> <app> [--follow] [--tail <n>] [--previous]
                    [--door] [--namespace <name>]

Read an application's logs. The app is found by name across every namespace the
instance's kernel meters, so the namespace only has to be given when two
deployments share a name.

--previous reads the container that died rather than the one running now, which
is the one worth reading after a crash loop.

--door reads the app's door instead of the application: the small FarCast
container beside an application that is open to the internet, which takes its
visitors' connections and whose lines are otherwise left out.

When visitors cannot come in, or something else is wrong with what is public on
the instance, a warning on stderr says so before the log.

Logs are the application's own output. FarCast does not collect, forward or
store them. The cluster is configured not to send them to the provider's
logging, which a walk on 2026-11-24 found honoured (ADR 0019; an instance installed before it
is not configured so). They stay on the node that ran the container — about 50 MiB per container, gone when it is rotated or the Pod is
deleted — and this reads them on demand. The node and its disk are the
provider's, and the read passes through the provider-run Kubernetes API server,
so the provider is trusted not to look rather than unable to.`)
}

func (c *logsCommand) SetFlags(fs *flag.FlagSet) {
	fs.StringVar(&c.namespace, "namespace", "", "the namespace the app is in")
	fs.IntVar(&c.lines, "tail", 200, "how many lines of history to show")
	fs.BoolVar(&c.follow, "follow", false, "keep streaming until interrupted")
	fs.BoolVar(&c.follow, "f", false, "keep streaming until interrupted")
	fs.BoolVar(&c.previous, "previous", false, "read the previous container, after a crash")
	fs.BoolVar(&c.previous, "p", false, "read the previous container, after a crash")
	fs.BoolVar(&c.door, "door", false, "read the app's door instead of the application")
}

func (c *logsCommand) ensureDefaults() {
	if c.newCluster == nil {
		c.newCluster = func(r clusterRef) (logReader, error) {
			// A refusal returns a nil reader, never a nil *cluster.Client
			// inside a non-nil one.
			cl, err := openCluster(r)
			if err != nil {
				return nil, err
			}
			return cl, nil
		}
	}
	if c.now == nil {
		c.now = time.Now
	}
}

func (c *logsCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 2 {
		return usagef("logs takes an instance and an application, e.g. 'farcast logs prod api'")
	}
	name, app := args[0], args[1]
	c.ensureDefaults()

	meta, err := env.ConfigDir.LoadInstanceMetadata(name)
	if err != nil {
		return fmt.Errorf("load instance %q: %w", name, err)
	}
	if err := recordNamed(meta, name); err != nil {
		return err
	}
	cl, err := c.newCluster(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: env.Err})
	if err != nil {
		return err
	}

	// The kind matters as much as the namespace: the key holder is a
	// StatefulSet, and "deployment/datasphered" names nothing.
	found, err := findApp(ctx, cl, (&psCommand{all: true}).namespacesOf(meta), app, c.namespace)
	if err != nil {
		return readerRefused(err, meta)
	}
	namespace, kind := found.Namespace, found.Kind

	// Before the log: with --follow nobody sees what comes after it.
	warnOfPublic(ctx, env.Err, cl, kube.Reader, meta, c.now(), "")

	// Logs go to stdout unformatted, whatever --output says: they are the
	// application's bytes, and wrapping them in this CLI's envelope would make
	// them something else.
	err = cl.Logs(ctx, env.Out, namespace, strings.ToLower(kind)+"/"+app, c.lines, c.follow, c.previous, c.door)
	if errors.Is(err, cluster.ErrNoDoor) {
		return fmt.Errorf("%w; run the same command without --door to read the application's own logs", err)
	}
	return readerRefused(err, meta)
}

// findApp locates a workload by name across the namespaces an instance meters,
// and refuses to guess when two of them match.
//
// It returns the workload rather than its namespace because the caller needs
// the kind too: FarCast runs Deployments and StatefulSets, and a log target
// built from the wrong one names nothing.
func findApp(ctx context.Context, cl lister, namespaces []string, app, only string) (cluster.Workload, error) {
	if only != "" {
		namespaces = []string{only}
	}
	var found []cluster.Workload
	var unreadable namespaceErrors
	for _, ns := range namespaces {
		workloads, err := cl.Workloads(ctx, ns)
		if err != nil {
			unreadable = append(unreadable, fmt.Errorf("%s: %w", ns, err))
			continue
		}
		for _, w := range workloads {
			if w.Name == app {
				found = append(found, w)
			}
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		if len(unreadable) > 0 {
			return cluster.Workload{}, fmt.Errorf("no application %q in %s, and %s could not be read (%w)",
				app, strings.Join(namespaces, ", "),
				plural(len(unreadable), "namespace", "namespaces"), unreadable)
		}
		return cluster.Workload{}, fmt.Errorf("no application %q in %s", app, strings.Join(namespaces, ", "))
	default:
		var where []string
		for _, w := range found {
			where = append(where, w.Namespace)
		}
		return cluster.Workload{}, fmt.Errorf("%q exists in %s; name one with --namespace", app, strings.Join(where, " and "))
	}
}

// namespaceErrors is the failed reads of several namespaces, each "<ns>:
// <error>". Its text joins them with "; ", and errors.Is and errors.As see
// every one, so the envelope finds a cluster sentinel in any of them (ADR 0023
// M2.4, A18-11).
type namespaceErrors []error

func (e namespaceErrors) Error() string {
	texts := make([]string, len(e))
	for i, err := range e {
		texts[i] = err.Error()
	}
	return strings.Join(texts, "; ")
}

func (e namespaceErrors) Unwrap() []error { return e }
