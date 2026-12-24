package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// What install says of the region and the limit it was given (2026-12-23),
// and the kinds of its refusals that no other test reaches.

// A limit that is no amount is refused where it is given: at the flag, with
// nothing drawn, made or written, whether a terminal is there or not; and at
// the prompt, which asks again.
func TestInstallRefusesALimitThatIsNoAmount(t *testing.T) {
	const required = `--cost-limit is required and must be > 0 (no default, no "unlimited")`
	for _, row := range []struct {
		value       string
		interactive bool
		want        string
	}{
		{"NaN", false, msgCostLimitNotFinite},
		{"nan", true, msgCostLimitNotFinite},
		{"Inf", false, msgCostLimitNotFinite},
		{"+Inf", true, msgCostLimitNotFinite},
		{"infinity", false, msgCostLimitNotFinite},
		{"-Inf", true, msgCostLimitNotFinite},
		{"-Inf", false, required},
		{"0", false, required},
		{"-5", false, required},
		{"1e999", false, `invalid value "1e999" for flag -cost-limit: value out of range`},
		{"fifty", false, `invalid value "fifty" for flag -cost-limit: parse error`},
		{"", false, `invalid value "" for flag -cost-limit: parse error`},
	} {
		t.Run(fmt.Sprintf("%q at a terminal %t", row.value, row.interactive), func(t *testing.T) {
			setInteractive(t, row.interactive)
			made := countEnrols(t)
			dir := vectorConfigDir(t)
			before := treeOf(t, dir.Path())
			var out, errb bytes.Buffer
			code := run(t.Context(), []string{"farcast", "--config", dir.Path(), "install", "--name", "atlas", "--setup-only",
				"--project", "proj-atlas", "--region", "us-central1", "--cost-limit", row.value}, strings.NewReader(""), &out, &errb)
			if code != 2 || !strings.Contains(errb.String(), row.want) || out.Len() != 0 || made() != 0 {
				t.Errorf("exit %d, stderr %q, %d bytes on stdout, %d keys; want %q, exit 2, and nothing made",
					code, printable(errb.String()), out.Len(), made(), row.want)
			}
			sameTree(t, "a refused install", before, treeOf(t, dir.Path()))
		})
	}
	t.Run("at the prompt", func(t *testing.T) {
		var asked bytes.Buffer
		answers := []string{"NaN", "Inf", "+Inf", "-Inf", "1e999", "0", "-5", "", "fifty", " 50 "}
		cmd := &installCommand{provider: "gke", project: "proj-atlas", region: "us-central1"}
		if err := cmd.resolveInputs(true, newPrompter(strings.NewReader(strings.Join(answers, "\n")+"\n"), &asked)); err != nil {
			t.Fatal(err)
		}
		if again := strings.Count(asked.String(), "Please enter a positive number.\n"); cmd.costLimit != 50 || again != len(answers)-1 {
			t.Errorf("took %v after asking again %d times; want 50 after %d", cmd.costLimit, again, len(answers)-1)
		}
	})
}

// providerWithRegions registers fp, and with it a catalogue of three: its
// default, another, and one that is not open to everyone.
func providerWithRegions(t *testing.T, fp planck.Provider) string {
	t.Helper()
	name := registerProvider(t, fp)
	planck.RegisterRegions(name, planck.Regions{AsOf: "2026-12-23", Default: "us-central1", Services: []string{planck.ServiceCluster},
		Regions: []planck.Region{
			{ID: "europe-west4", Place: "A", Country: "B", Continent: planck.Europe, Access: planck.AccessOpen},
			{ID: "me-central2", Place: "C", Country: "D", Continent: planck.MiddleEast, Access: planck.AccessInvoicedBillingOnly},
			{ID: "us-central1", Place: "E", Country: "F", Continent: planck.NorthAmerica, Access: planck.AccessOpen},
		}})
	return name
}

// A fresh install says what is wrong with its region on stderr once, after
// the floor's warning and before a key or a pending entry is made, at a
// terminal and with --setup-only; says nothing of a region the catalogue
// opens to everyone, or by a provider with no catalogue; and, since a
// pending install keeps its region, nothing on a re-show or a resume.
func TestInstallWarnsOfTheRegionBeforeAnyKey(t *testing.T) {
	const after = "Warning: region "
	// atFirstKey is stderr as it was when the first key was made, and
	// whether the entry was there before the warning.
	watch := func(t *testing.T, errb interface{ String() string }) *string {
		t.Helper()
		var seen string
		prev := enrolDevice
		enrolDevice = func(rnd io.Reader, dir string, roles []devicekey.Role, now time.Time) (*devicekey.Store, []devicekey.Identity, error) {
			seen = errb.String()
			return prev(rnd, dir, roles, now)
		}
		t.Cleanup(func() { enrolDevice = prev })
		return &seen
	}
	kept := fmt.Sprintf(msgRegionKept, "atlas") + "\n"
	for _, row := range []struct {
		region string
		want   []string
	}{
		{"us-central1", nil},
		{"europe-west4", nil},
		{"me-central2", []string{"Warning: region me-central2 is open only to customers on invoiced billing"}},
		{"europe-west99", []string{"Warning: region europe-west99 is not in this farcast's list"}},
		{"us-central1-a", []string{"Warning: region us-central1-a is not in this farcast's list", "Warning: region us-central1-a does not have the shape"}},
	} {
		t.Run("setup-only "+row.region, func(t *testing.T) {
			setInteractive(t, false)
			dir := vectorConfigDir(t)
			prov := providerWithRegions(t, &fakeProvider{})
			env, _, _ := installEnvAt(dir, output.ModeJSON, nil)
			// No entry is there when the warning is written.
			errb := &onWrite{what: after, then: func() { pendingGone(t, dir, "atlas") }}
			env.Err = errb
			seen := watch(t, errb)
			cmd := &installCommand{name: "atlas", setupOnly: true, provider: prov, project: m3b14cProject, region: row.region, costLimit: 1}
			if err := cmd.Run(t.Context(), env, nil); err != nil {
				t.Fatalf("install: %s", m3b9dSaid(err))
			}
			said := errb.String()
			if n := strings.Count(said, after); n != len(row.want) || strings.Count(*seen, after) != n {
				t.Errorf("%d region warnings, %d of them before the keys; want %d, all before", n, strings.Count(*seen, after), len(row.want))
			}
			at := strings.Index(said, floorWarning)
			for _, w := range row.want {
				i := strings.Index(said, w)
				if i <= at || at < 0 {
					t.Errorf("%q is missing, or came before the one said before it", w)
				}
				at = i
			}
			if strings.Contains(said, kept) != (len(row.want) != 0) {
				t.Error("the warning does not say how to begin again with another region, or it is said with no warning")
			}

			env, _, reshown := installEnvAt(dir, output.ModeJSON, nil)
			if err := (&installCommand{name: "atlas", setupOnly: true}).Run(t.Context(), env, nil); err != nil {
				t.Fatalf("the re-show: %s", m3b9dSaid(err))
			}
			if strings.Contains(reshown.String(), after) {
				t.Error("a re-show warns of the region it keeps")
			}
		})
	}
	t.Run("at a terminal", func(t *testing.T) {
		setInteractive(t, true)
		endSettle(t)
		dir := vectorConfigDir(t)
		useCertificateSeams(t, kubetest.NewFederation(t))
		prov := providerWithRegions(t, &fakeProvider{})
		run := m3b14cAtTerminal(t, dir, &installCommand{name: "atlas", provider: prov, project: m3b14cProject, region: "me-central2", costLimit: 1})
		run.waitStderr(t, msgLinePrompt+": ")
		_ = run.in.Close()
		_ = run.end(t)
		// The setup comes once the keys are made, and is on stdout; the
		// prompt for its line is what stderr says next.
		said := run.err.String()
		if i, floor := strings.Index(said, after), strings.Index(said, floorWarning); floor < 0 || i < floor || i > strings.Index(said, msgLinePrompt) || strings.Count(said, after) != 1 {
			t.Errorf("the region is not warned of once, after the floor and before the line is asked for:\n%s", printable(said))
		}
	})
	t.Run("a provider with no catalogue", func(t *testing.T) {
		setInteractive(t, false)
		env, _, errb := installEnvAt(vectorConfigDir(t), output.ModeJSON, nil)
		cmd := &installCommand{name: "atlas", setupOnly: true, provider: registerFake(t, &fakeProvider{}), project: m3b14cProject, region: "nowhere-1", costLimit: 100}
		if err := cmd.Run(t.Context(), env, nil); err != nil {
			t.Fatalf("install: %s", m3b9dSaid(err))
		}
		if strings.Contains(errb.String(), after) {
			t.Error("a provider with no catalogue has a region warned of")
		}
	})
	t.Run("a resume", func(t *testing.T) {
		setInteractive(t, false)
		dir := vectorConfigDir(t)
		fed := kubetest.NewFederation(t)
		useCertificateSeams(t, fed)
		prov := providerWithRegions(t, &fakeProvider{})
		e := pendingAtVerified(t, dir, "atlas", prov, config.RouteCertificate, fed)
		e.p.Region = "me-central2"
		if err := dir.SavePending("atlas", e.p); err != nil {
			stepFailed(t, "dir.SavePending", err)
		}
		env, _, errb := installEnvAt(dir, output.ModeJSON, nil)
		if err := (&installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}).Run(t.Context(), env, nil); err != nil {
			t.Fatalf("install: %s", m3b9dSaid(err))
		}
		if strings.Contains(errb.String(), after) {
			t.Error("a resume warns of the region it keeps")
		}
	})
}

// The cost question says whose prices its figures are, under the region, and
// only where they are another region's.
func TestCostQuestionSaysWhosePrices(t *testing.T) {
	for region, want := range map[string]string{
		"us-central1":  "  region:      us-central1\n  cluster:     farcast-atlas\n",
		"europe-west4": "  region:      europe-west4\n  prices:      " + regionCaveat("europe-west4") + "\n  cluster:     farcast-atlas\n",
	} {
		var said bytes.Buffer
		(&installCommand{}).printSummary(&said, installSummary{name: "atlas", provider: "gke", project: "proj-atlas", region: region,
			cluster: "farcast-atlas", costLimit: 100, route: config.RouteCertificate})
		if !strings.Contains(said.String(), want) || strings.Contains(said.String(), "prices:") != (region != "us-central1") {
			t.Errorf("in %s the question says:\n%s\nwant in it:\n%s", region, said.String(), want)
		}
		if strings.Contains(strings.TrimSuffix(regionCaveat(region), "\n"), "\n") {
			t.Error("the caveat is more than one line")
		}
	}
}

// The kinds of install's refusals of a pending install, each as its
// message was before it had one; and of a line, which field and why.
func TestInstallRefusalsNameTheirKind(t *testing.T) {
	closed := func(t *testing.T, dir config.Dir) {
		t.Helper()
		idDir, err := dir.PendingIdentityDir("atlas")
		if err != nil {
			stepFailed(t, "dir.PendingIdentityDir", err)
		}
		store, err := devicekey.Open(idDir)
		if err != nil {
			stepFailed(t, "devicekey.Open", err)
		}
		for _, r := range []devicekey.Role{devicekey.Reader, devicekey.Writer} {
			if err := store.EnrolmentVerified(r); err != nil {
				stepFailed(t, "store.EnrolmentVerified", err)
			}
		}
	}
	line := func(field, reason string) *output.LineRefusal {
		return &output.LineRefusal{Line: "setup", Field: field, Reason: reason}
	}
	for _, row := range []struct {
		name  string
		route config.Route // "" for no entry
		state config.PendingState
		edit  func(t *testing.T, dir config.Dir)
		// answer is --coordinates; "" for the setup shown again.
		answer string
		want   string
		kind   string
		line   *output.LineRefusal
	}{
		{name: "no pending install", answer: testProjectNumber, want: fmt.Sprintf(msgNoPendingInstall, "atlas", "atlas"), kind: kindNotFound},
		{name: "a setup never shown", route: config.RouteCertificate, state: config.PendingKeysMade, edit: func(t *testing.T, dir config.Dir) {
			if err := os.RemoveAll(filepath.Join(dir.PendingDir(), "atlas", "identity")); err != nil {
				stepFailed(t, "os.RemoveAll", err)
			}
		}, answer: testProjectNumber, want: fmt.Sprintf(msgNeverShown, "atlas", "atlas"), kind: kindInstallState},
		{name: "a setup never shown, shown again", route: config.RouteCertificate, state: config.PendingKeysMade, edit: func(t *testing.T, dir config.Dir) {
			if err := os.RemoveAll(filepath.Join(dir.PendingDir(), "atlas", "identity", "writer")); err != nil {
				stepFailed(t, "os.RemoveAll", err)
			}
		}, want: fmt.Sprintf(msgNeverShown, "atlas", "atlas"), kind: kindInstallState},
		{name: "an enrolment closed before it verified", route: config.RouteCertificate, state: config.PendingSetupShown, edit: closed,
			answer: testProjectNumber, want: fmt.Sprintf(msgEnrolmentClosed, "atlas", "atlas"), kind: kindInstallState},
		{name: "another number than the one verified", route: config.RouteCertificate, state: config.PendingVerified, answer: "111111111111",
			want: fmt.Sprintf(msgAnswerRefused, "atlas", errNumberNotVerified), kind: kindLineRefused, line: line("number", "mismatch")},
		{name: "no line at all", route: config.RouteCertificate, state: config.PendingSetupShown, answer: "not a line",
			want: beforeVerb(t, fmt.Sprintf(msgAnswerRefused, "atlas", errors.New("…"))), kind: kindLineRefused, line: line("tag", "shape")},
		{name: "an empty line", route: config.RouteCertificate, state: config.PendingSetupShown, answer: " ",
			want: beforeVerb(t, fmt.Sprintf(msgAnswerRefused, "atlas", errors.New("…"))), kind: kindLineRefused, line: line("line", "absent")},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, false)
			endSettle(t)
			dir := vectorConfigDir(t)
			fed := kubetest.NewFederation(t)
			useCertificateSeams(t, fed)
			prov := registerFake(t, &fakeProvider{})
			if row.route != "" {
				m3b14cPending(t, dir, "atlas", prov, row.route, row.state, fed)
			}
			if row.edit != nil {
				row.edit(t, dir)
			}
			env, out, errb := installEnvAt(dir, output.ModeJSON, nil)
			cmd := &installCommand{name: "atlas", setupOnly: row.answer == "", coordinates: row.answer, assumeYes: row.answer != ""}
			err := cmd.Run(t.Context(), env, nil)
			if err == nil || !strings.HasPrefix(err.Error(), row.want) || exitCodeOf(err) != 1 || out.Len() != 0 {
				t.Fatalf("%s (exit %d); want %q, exit 1\n%s", m3b9dSaid(err), exitCodeOf(err), row.want, printable(errb.String()))
			}
			if k := kindOf(classified(err)); k != row.kind {
				t.Errorf("its kind is %s; want %s", k, row.kind)
			}
			refused, ok := errors.AsType[output.LineRefused](err)
			if ok != (row.line != nil) || ok && refused.LineRefusal() != *row.line {
				t.Errorf("it says a line's part was refused: %t; want %+v", ok, row.line)
			}
			if n := len(fed.Requests()); n != 0 {
				t.Errorf("%d requests were sent; want none", n)
			}
		})
	}
	t.Run("a number alone on fallback 3", func(t *testing.T) {
		setInteractive(t, true)
		dir := vectorConfigDir(t)
		e := m3b14cPending(t, dir, "atlas", registerFake(t, &fakeProvider{}), config.RouteGoogleMadeKey, config.PendingSetupShown, nil)
		env, _, _ := installEnvAt(dir, output.ModeHuman, nil)
		err := (&installCommand{name: "atlas", coordinates: testProjectNumber,
			googleMadeKey: m3b14cKeyFile(t, serviceAccountKeyJSON(t, e.writerEmail))}).Run(t.Context(), env, nil)
		refused, ok := errors.AsType[output.LineRefused](err)
		if want := fmt.Sprintf(msgAnswerRefused, "atlas", errBareNumberNeedsLine); err == nil || err.Error() != want || kindOf(classified(err)) != kindLineRefused {
			t.Fatalf("%s (kind %s); want %q, %s", m3b9dSaid(err), kindOf(classified(err)), want, kindLineRefused)
		}
		if !ok || refused.LineRefusal() != *line("fields", "count") {
			t.Error("the refusal does not say that a whole line is needed")
		}
	})
	t.Run("a route install does not resume", func(t *testing.T) {
		p := vectorPending(config.PendingSetupShown)
		p.Route = config.RouteUploadedKey
		want := fmt.Sprintf(msgPendingRouteNotResumed, "atlas", p.Route, "atlas")
		env, _, _ := installEnvAt(vectorConfigDir(t), output.ModeJSON, nil)
		_, handOff := handOffMeta(p, nil, vectorNow)
		for _, err := range []error{handOff, (&installCommand{name: "atlas"}).resume(t.Context(), env, false, nil, p)} {
			if err == nil || err.Error() != want || kindOf(classified(err)) != kindInstallState {
				t.Errorf("%s (kind %s); want %q, %s", m3b9dSaid(err), kindOf(classified(err)), want, kindInstallState)
			}
		}
	})
	// A verification's failure keeps its cause's kind: only a provider read
	// back that is not this machine's is setup_mismatch, and an error that
	// refuses no line of the operator's is not a refused line.
	if err := errors.New("internal"); lineRefused(err, errors.New("setupblock: the values a line is held to are out of shape")) != err {
		t.Error("a refusal of farcast's own values reads as a refused line")
	}
}
