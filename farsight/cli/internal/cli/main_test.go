package cli

import (
	"os"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

func TestMain(m *testing.M) {
	// A block a test runs under the fake gcloud (m3b6paste_test.go) starts
	// this binary as gcloud: it answers that one invocation and exits,
	// before anything else here runs.
	gcloudtest.IfInvoked()
	// TestCertFileVariablesCannotAddARoot's children (harden_test.go) run
	// before anything else but that check, which reads one variable alone, so
	// their first load of the system roots is theirs.
	if mode := os.Getenv(certChildEnv); mode != "" {
		os.Exit(certChildMain(mode))
	}
	// A pretended terminal says by itself that it is one. Tests that run beside
	// each other must not change isInteractive, which they share.
	isInteractive = func(env *Env) bool {
		_, pretended := env.In.(*atTerminal)
		return pretended || terminalSession(env)
	}
	// No test reaches another machine (offline_test.go), and every stream a
	// fake cluster was asked to apply must pass the in-process client's
	// checks (manifests_test.go).
	keepTestsHere()
	os.Exit(finishTests(m.Run(), os.Stderr))
}
