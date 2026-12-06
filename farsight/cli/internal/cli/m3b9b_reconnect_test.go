package cli

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// ADR 0024 M3b.9, decision 5 (the operator's decision of 2026-12-05,
// departing from ADR 0007 decision 1): a reconnect makes no Google write
// in any mode. It neither ensures the registry nor reads a key; its plan
// binds no registry call. On a record that names no registry it says so,
// from the record alone, as a notice its plan binds, and names the deploys
// that create it.

// m3b9bReconnectNotice is the notice a reconnect of prod says when its
// record names no registry, word for word (msgReconnectNoRegistry with
// registryRemedy's remedy for a connected instance), written out here
// rather than built from the constants, so a change of its words fails
// (ADR 0024 M3b.9 fix round 1, T-10).
func m3b9bReconnectNotice() string {
	return `Instance "prod"'s record names no image registry, and a reconnect creates none: ` +
		`run 'farcast redeploy prod', 'farcast kernel deploy prod' or 'farcast storage deploy prod', which creates it after its consent.`
}

// A reconnect, in every mode (--plan, --confirm of its plan, --yes, a
// terminal, and no answer at all), on a record that names a registry and on
// one that names none, on an instance whose key is a stand-in and on one
// installed with Application Default Credentials, and whatever the
// registry's ensure would answer: the provider never opens, nothing is
// ensured, prod's credentials.yaml is never read, no "Warning:" or
// "Continuing:" line is printed, no writer opens, and the status is read
// (dialled once) and printed, `"connected":true` in JSON and `connected to
// "prod"` in a terminal's human output (but under --plan, which only
// prints the plan and dials nothing). Its plan binds the writer's route
// and, on a record that names no registry, the notice that says so
// (msgReconnectNoRegistry), which every other mode prints, in its words.
func TestM3b9bAReconnectMakesNoGoogleCall(t *testing.T) {
	for _, registry := range []bool{true, false} {
		for _, adc := range []bool{false, true} {
			for _, answer := range []string{"--plan", "--confirm", "--yes", "a terminal", "no answer"} {
				what := fmt.Sprintf("a registry recorded %t, ADC %t, %s", registry, adc, answer)
				t.Run(what, func(t *testing.T) {
					edits := []rigEdit{reconnected}
					if !registry {
						edits = append(edits, m3b9bUnregistered)
					}
					if adc {
						edits = append(edits, installedWithADC)
					}
					r := newConnectRig(t, edits...)
					r.fp.ensureErr = errors.New("test: a reconnect ensured the registry")
					opened := countProviderOpens(r)
					var flags []string
					mode := output.ModeJSON
					switch answer {
					case "--plan":
						flags = []string{"--plan"}
					case "--confirm":
						flags = []string{"--confirm", r.plan(t).Digest}
					case "--yes":
						flags = []string{"--yes"}
					case "a terminal":
						setInteractive(t, true)
						mode = output.ModeHuman
						r.in = func(*testing.T) io.Reader { return strings.NewReader("") }
					}
					reads := observeConfigReads(t)
					stdout, stderr, err := r.run(t, mode, flags...)
					if err != nil {
						t.Fatalf("a reconnect, %s: %s\n%s", what, printable(err.Error()), printable(stderr))
					}
					if *opened+len(r.fp.ensured)+r.writers != 0 || readsCredentials(r.dir, prodName, reads()) {
						t.Errorf("a reconnect, %s, opened the provider %d times, ensured %d, opened the writer %d times, or read credentials.yaml",
							what, *opened, len(r.fp.ensured), r.writers)
					}
					for _, line := range []string{"Warning:", "Continuing:"} {
						if strings.Contains(stderr, line) {
							t.Errorf("a reconnect, %s, said %q:\n%s", what, line, printable(stderr))
						}
					}
					notice := m3b9bReconnectNotice()
					if answer == "--plan" {
						want := []plan.Fact{fallbackRouteFact}
						if !registry {
							want = append(want, plan.NoticeFact{Type: plan.TypeNotice, Text: notice})
						}
						if b := decodedBound(t, printedDocument(t, []byte(stdout))); !reflect.DeepEqual(b.Facts, want) {
							t.Errorf("a reconnect's plan binds %#v; want %#v", b.Facts, want)
						}
						if r.dials != 0 || strings.Contains(stdout, `"connected":`) {
							t.Errorf("a reconnect, %s, dialled %d times or printed a status; want the plan alone", what, r.dials)
						}
						return
					}
					// The status, read through the tunnel and printed as the
					// mode prints it: JSON's field, or a terminal's line.
					status := `"connected":true`
					if mode == output.ModeHuman {
						status = `connected to "prod"`
					}
					if r.dials != 1 || !strings.Contains(stdout, status) {
						t.Errorf("a reconnect, %s, dialled %d times and printed the status %t; want it read once and printed (%s)",
							what, r.dials, strings.Contains(stdout, status), status)
					}
					if said := strings.Contains(stderr, notice); said == registry {
						t.Errorf("a reconnect, %s, said the notice %t; want it said only on a record that names no registry:\n%s", what, said, printable(stderr))
					}
				})
			}
		}
	}
}

// Decision 5: the reconnect's notice is bound into its plan, so a registry
// recorded between --plan and --confirm changes it: --confirm refuses it
// plan_changed, having dialled nothing.
func TestM3b9bAReconnectsPlanBindsTheRecordsRegistry(t *testing.T) {
	r := newConnectRig(t, reconnected, m3b9bUnregistered)
	digest := r.plan(t).Digest
	if _, err := r.dir.UpdateInstanceMetadata(prodName, func(m *config.InstanceMetadata) error {
		recordRegistry(m, m3b9bMade)
		return nil
	}); err != nil {
		t.Fatal(m3b9dSaid(err))
	}
	_, _, err := r.run(t, output.ModeJSON, "--confirm", digest)
	if kindOf(classified(err)) != kindPlanChanged || r.dials != 0 {
		t.Errorf("a reconnect's --confirm after a registry was recorded = %v, dialled %d times; want plan_changed, nothing dialled", m3b9dSaid(err), r.dials)
	}
}
