// Command shrike runs the Shrike security monitor as a sidecar: it loads the
// declared egress policy from a ./farcast manifest, listens on a local Unix
// socket for FatLine's egress-decision stream, folds each decision into a live
// security picture, and raises alerts on violations. It optionally serves that
// picture as JSON for the operator (and, later, the FarSight GUI).
//
// For phase 2.2 it is a thin harness. The two-container Pod that co-schedules
// Shrike beside FatLine and wires the socket is templated by Planck (4.2).
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/manifest/parser"
	"github.com/sofmon/farcast/shrike"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "shrike:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("shrike", flag.ContinueOnError)
	var (
		socket       = fs.String("socket", "", "Unix socket to receive FatLine's egress events on (required)")
		manifestPath = fs.String("manifest", "", "path to a ./farcast manifest whose external hosts form the declared policy")
		policyPath   = fs.String("policy", "", "path to the per-application egress policy FatLine enforces (ADR 0013); the deployed sidecar reads the same mounted document")
		statusListen = fs.String("status-listen", "", "address to serve the security picture (JSON) on, e.g. :9090 (optional)")
		window       = fs.Duration("alert-window", time.Minute, "rate-limit window for repeated alerts of the same violation class")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *socket == "" {
		return errors.New("--socket is required")
	}

	if *manifestPath != "" && *policyPath != "" {
		return errors.New("--manifest and --policy both name the declared contract; pass one")
	}

	var declared contract
	var policyRead []byte
	switch {
	case *manifestPath != "":
		m, err := parser.ParseFile(*manifestPath)
		if err != nil {
			return fmt.Errorf("parse manifest: %w", err)
		}
		declared.hosts = flattenExternal(m)
	case *policyPath != "":
		// The deployed sidecar reads the same mounted ConfigMap FatLine
		// enforces from, because in a cluster there is no manifest file: the
		// manifest was read inside the instance at 'farcast run' and what
		// survives is the policy document (ADR 0010 decision 6, ADR 0013).
		//
		// A missing file is not an error. A freshly connected instance has no
		// applications and therefore no policy, and the monitor's job — folding
		// FatLine's decisions and alerting on denials — does not depend on
		// knowing the contract. Without it the picture reports no declared
		// hosts, which is exactly true.
		//
		// Nor does an unreadable one stop the monitor. It shares its Pod with
		// FatLine, and a Pod with a container that keeps ending is taken out of
		// the tunnel's Service: the operator's way in would go with it.
		var err error
		if declared, policyRead, err = readContract(*policyPath); err != nil {
			slog.Error("shrike: the egress policy cannot be read; watching with nothing declared until it can", "err", err)
		}
	}

	mon := shrike.New(shrike.Config{
		Declared:    declared.hosts,
		Calls:       declared.calls,
		AlertWindow: *window,
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var statusSrv *http.Server
	if *statusListen != "" {
		statusSrv = &http.Server{Addr: *statusListen, Handler: mon.Handler()}
		go func() {
			if err := statusSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				fmt.Fprintln(os.Stderr, "shrike: status server:", err)
			}
		}()
	}

	// The policy is a mounted ConfigMap that arrives after this process starts
	// and changes while it runs — the sidecar is deployed by `farcast connect`,
	// long before any application exists to declare anything. Watching it is
	// what keeps the picture's contract true; FatLine has watched its copy of
	// the same document since ADR 0013 decision 5.
	if *policyPath != "" {
		go watchPolicy(ctx, *policyPath, policyRead, policyPollInterval, mon, nil)
	}

	fmt.Fprintf(os.Stderr, "shrike: monitoring (socket=%q, %d declared host(s), status=%q)\n",
		*socket, len(declared.hosts), *statusListen)

	err := shrike.Serve(ctx, *socket, mon)

	if statusSrv != nil {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = statusSrv.Shutdown(sctx)
		cancel()
	}
	return err
}

// policyPollInterval is how often the mounted policy is re-read. The kubelet
// propagates a ConfigMap change on its own schedule (tens of seconds), so
// polling faster buys nothing.
const policyPollInterval = 10 * time.Second

// contract is what the applications of an instance declare: the external hosts
// they reach and the applications they call.
//
// The hosts are flattened, deliberately: FatLine enforces per application and
// reports the application on every event, so Shrike's contract is only used to
// annotate the picture — "was this allowed host one somebody declared?" — and
// that question has the same answer whichever application asked.
type contract struct {
	apps  int
	hosts []parser.External
	calls []shrike.Call
}

// readContract reads the policy document at path. It also returns the bytes it
// read, once they were a policy, so that whoever watches the file goes on from
// exactly them. A file that is not there is an empty contract.
func readContract(path string) (contract, []byte, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return contract{}, nil, nil
	}
	if err != nil {
		return contract{}, nil, fmt.Errorf("read egress policy: %w", err)
	}
	doc, err := policy.Parse(raw)
	if err != nil {
		return contract{}, nil, fmt.Errorf("parse egress policy: %w", err)
	}
	c := contract{apps: len(doc.Apps)}
	for _, app := range doc.Apps {
		c.hosts = append(c.hosts, app.External...)
		for _, to := range app.Calls {
			c.calls = append(c.calls, shrike.Call{Namespace: app.Namespace, App: app.Name, CalleeNamespace: to.Namespace, CalleeApp: to.App})
		}
	}
	return c, raw, nil
}

// watchPolicy re-reads the declared contract when the mounted document is no
// longer last, the bytes the caller read.
//
// It mirrors FatLine's watcher deliberately, including its failure behaviour:
// an unreadable document is complained about and the previous contract kept,
// and `last` is not updated so a file that is still broken on the next tick is
// complained about again rather than falling silent — and its logging: both
// lines are timestamped slog records, so a reload can be timed against the
// FatLine replica's beside it. A nil logger is slog.Default().
func watchPolicy(ctx context.Context, path string, last []byte, every time.Duration, mon *shrike.Monitor, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		c, raw, err := readContract(path)
		if err != nil {
			log.Warn("shrike: refusing an unreadable egress policy, keeping the previous one", "err", err)
			continue
		}
		// No file is no news: a ConfigMap's files go and come back when it is
		// replaced.
		if raw == nil || bytes.Equal(raw, last) {
			continue
		}
		last = raw
		mon.ReloadDeclared(c.hosts, c.calls)
		log.Info("shrike: declared contract reloaded", "applications", c.apps, "hosts", len(c.hosts), "calls", len(c.calls))
	}
}

// flattenExternal collects every app's declared external hosts into one policy.
// Phase 2.2 is single-tenant; per-app scoping arrives in 4.4.
func flattenExternal(m *parser.Manifest) []parser.External {
	var out []parser.External
	for _, app := range m.Apps {
		out = append(out, app.External...)
	}
	return out
}
