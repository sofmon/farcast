//go:build unix

package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// The events of a whole install's parts (the install wizard's W5b), each on
// one log, told the part the run is at.

// Every phase that a run of the whole FarCast says has its row in
// wholePhases, whose word is the part being made: a run that makes
// everything, and one that goes on with an instance that is up. Each part
// says who it is wherever another says the same phase. No row is of nothing.
func TestEveryPhaseOfAWholeInstallHasItsPart(t *testing.T) {
	said := map[eventAt]bool{}
	run := func(r *wholeRig, words ...string) {
		t.Helper()
		stdout, stderr, code := r.confirm(t, nil, "--events")
		if code != 0 {
			t.Fatalf("the run exited %d:\n%s", code, printable(stdout+stderr))
		}
		var got []string
		for _, l := range eventLines(t, stderr) {
			if l.Kind != "event" {
				continue
			}
			word, known := wholePartOf(l.Phase, l.Part)
			if !known {
				t.Errorf("a run says %s of %q, which has no row", l.Phase, l.Part)
				continue
			}
			said[eventAt{l.Phase, l.Part}] = true
			if len(got) == 0 || got[len(got)-1] != word {
				got = append(got, word)
			}
		}
		if !slices.Equal(got, words) {
			t.Errorf("the run is about %q, in that order; want %q", got, words)
		}
		wholeFarCast(t, r)
	}
	r := newRunRig(t)
	r.fp.createSays = createSays
	run(r, "", floorCluster, floorFatLine, floorCarrier, partReader, floorTechnoCore, floorKeyholder, partReader, floorKeyholder)

	r = newRunRig(t)
	for _, step := range wholeSteps[:5] {
		r.planAndConfirm(t, step.line...)
	}
	run(r, "", floorCluster, floorCarrier, partReader, floorKeyholder)
	for row := range wholePhases {
		if !said[row] {
			t.Errorf("no part says %s of %q; its row is of nothing", row.phase, row.part)
		}
	}
	if words := slices.Sorted(maps.Values(wholePhases)); !slices.Equal(slices.Compact(words), slices.Sorted(slices.Values(append([]string{""}, wholeParts...)))) {
		t.Errorf("the table knows the parts %q; want each of %q", words, wholeParts)
	}
	if _, known := wholePartOf(phaseRegistry, partReader); known {
		t.Error("a phase no part says is known")
	}
	// Where the word is not the line's own part.
	for at, want := range map[eventAt]string{
		{phasePush, partShrike}: floorFatLine, {phaseLBWait, partFatLine}: floorCarrier, {phaseWarmUp, partFatLine}: floorCarrier,
	} {
		if word, _ := wholePartOf(at.phase, at.part); word != want {
			t.Errorf("%s of %s is about %q; want %q", at.phase, at.part, word, want)
		}
	}
}

// A phase in events.go is one of a whole install, with its rows, or of
// another command: a new one is put on one side or the other.
func TestEveryPhaseIsOfAWholeInstallOrIsNot(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "events.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	other := []string{phaseVerifyTokens, phaseVerifyReadBack, // install --verify-only, or --coordinates before it asks
		phaseClusterDelete, phaseRegistryDelete, phaseBucketDelete, phaseLocalErase}
	whole := map[string]bool{}
	for row := range wholePhases {
		whole[row.phase] = true
	}
	found := 0
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || !strings.HasPrefix(spec.Names[0].Name, "phase") || len(spec.Values) != 1 {
			return true
		}
		value, ok := spec.Values[0].(*ast.BasicLit)
		if !ok {
			return true
		}
		phase, err := strconv.Unquote(value.Value)
		if err != nil {
			t.Fatal(err)
		}
		found++
		if whole[phase] == slices.Contains(other, phase) {
			t.Errorf("%s is said by a whole install: %t, and by no whole install: %t", phase, whole[phase], !whole[phase])
		}
		return true
	})
	if found != len(whole)+len(other) {
		t.Errorf("events.go has %d phases; want the %d of a whole install and the %d others", found, len(whole), len(other))
	}
}

// storageStep is storage deploy's step as a whole install calls it, on r:
// planned with the bucket's grant, handed a log, and deployed. broken is what
// goes wrong once it is planned.
func storageStep(t *testing.T, r *storageRig, w writerFunc, broken func(r *storageRig)) error {
	t.Helper()
	env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
	env.Events = newEventLog(w, "install", vectorClock)
	env.Err = env.Events
	c, meta, p := storagePlanned(t, r, env, "--grant-bucket")
	c.deployer.events = env.Events
	if broken != nil {
		broken(r)
	}
	_, err := c.deploy(t.Context(), env, meta, r.fc, r.ps, p, asConfirmed, true)
	return err
}

// storageDeploySays are the phases of a first storage deploy that ends well.
var storageDeploySays = []string{
	"mint datasphered begin", "mint datasphered end", "grant datasphered begin", "grant datasphered end",
	"registry datasphered begin", "registry datasphered end", "push datasphered begin", "push datasphered end",
	"deploy datasphered begin", "deploy datasphered end",
}

// storage deploy's step says its phases, each of its own part, in the log it
// is handed. One that failed has no end, nothing is said after it, and a
// phase with nothing to do is not said.
func TestStorageDeploysStepSaysItsPhases(t *testing.T) {
	noBucket := func(m *config.InstanceMetadata) { m.Storage, m.Keyholder = nil, nil }
	fails := errEventCause
	for _, row := range []struct {
		name   string
		record func(*config.InstanceMetadata)
		broken func(r *storageRig)
		want   []string
	}{
		{"the first", noBucket, nil, storageDeploySays},
		{"a bucket that is there", nil, nil, storageDeploySays[2:]},
		{"no look at the pin", noBucket, func(r *storageRig) { r.ps.failRead = fails }, storageDeploySays[:1]},
		{"no look at the pin, with a bucket", nil, func(r *storageRig) { r.ps.failRead = fails }, storageDeploySays[2:3]},
		{"no bucket", noBucket, func(r *storageRig) { r.mint = func(config.Dir) error { return fails } }, storageDeploySays[:1]},
		{"no account", noBucket, func(r *storageRig) { r.fc.applyErr = fails }, storageDeploySays[:3]},
		{"no policy", noBucket, func(r *storageRig) { r.bg.ensureErr = fails }, storageDeploySays[:3]},
		{"no registry", noBucket, func(r *storageRig) { r.fp.ensureErr = fails }, storageDeploySays[:5]},
		{"no image", noBucket, func(r *storageRig) { r.fb.pushErr = fails }, storageDeploySays[:7]},
		{"no pin", noBucket, func(r *storageRig) { r.ps.failWrite = fails }, storageDeploySays[:9]},
		{"no workload", noBucket, func(r *storageRig) {
			r.fc.onApply = func() {
				if len(r.fc.applied) == 2 { // the account's was the first
					r.fc.applyErr = fails
				}
			}
		}, storageDeploySays[:9]},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newStorageRig(t, row.record)
			r.mintsBucket(nil)
			var stderr strings.Builder
			err := storageStep(t, r, func(p []byte) (int, error) { return stderr.Write(p) }, row.broken)
			if (err == nil) != (row.broken == nil) {
				t.Errorf("the step ended with %v", err)
			}
			if got := told(eventLines(t, stderr.String())); !slices.Equal(got, row.want) {
				t.Errorf("said\n%q\nwant\n%q", got, row.want)
			}
		})
	}
}

// Its two phases that make what is recorded end once the record holds it, as
// connect's and kernel deploy's do (TestNoEventBeforeTheRecord).
func TestStorageDeploysPhasesEndOnceRecorded(t *testing.T) {
	r := newStorageRig(t, func(m *config.InstanceMetadata) { m.Storage, m.Keyholder = nil, nil })
	r.mintsBucket(nil)
	seen := 0
	err := storageStep(t, r, func(p []byte) (int, error) {
		meta := loadedRecord(t, r.dir, writeName)
		var holds bool
		switch line := told(eventLines(t, string(p)))[0]; line {
		case "mint datasphered end":
			holds = meta.Storage != nil && !meta.Storage.CreatedAt.IsZero()
		case "deploy datasphered end":
			holds = meta.Keyholder != nil && meta.Keyholder.Applied
		default:
			return len(p), nil
		}
		if seen++; !holds {
			t.Errorf("%s was said before it was recorded", p)
		}
		return len(p), nil
	}, nil)
	if err != nil || seen != 2 {
		t.Errorf("the step = %v, and said %d of the two ends", err, seen)
	}
}

// 'farcast storage deploy' itself says no event line, its registry's and its
// push's among them.
func TestStorageDeployItselfHasNoPhases(t *testing.T) {
	setRouterNow(t, eventsAt)
	r := newStorageRig(t, nil)
	routeTo(t, "storage", func() Command { return r.cmd(t) })
	stdout, stderr, code := eventsRig{dir: r.dir, line: []string{"storage", "deploy", writeName, "--grant-bucket"}}.confirm(t, true)
	if code != 0 || len(r.fb.embedded) != 1 {
		t.Fatalf("exit %d after %d pushes, printed %s", code, len(r.fb.embedded), printable(stdout))
	}
	for _, l := range eventLines(t, stderr) {
		if l.Kind != "warning" || l.Code != warnOther || l.Part != "" {
			t.Errorf("it said %+v", l)
		}
	}
}

// A whole install has the reader's read of the registry proved, and once
// there is a bucket its read of that: each probe's tries are counted from 1.
func TestEachProbeOfAWholeInstallCountsAnew(t *testing.T) {
	r := newM3b11cGrantRig(t, true, nil)
	env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
	var stderr strings.Builder
	env.Events = newEventLog(&stderr, "install", r.clock.Now)
	env.Err = env.Events
	env.Events.atPart(partReader)
	r.cmd.prepare(env)
	r.fp.readable = []error{planck.ErrRegistryRefused, planck.ErrRegistryRefused}
	r.cloud.denyReader = "Validate"
	r.onSleep = func(n int) {
		if n == 4 { // the registry's two waits, and two of the bucket's
			r.cloud.denyReader = ""
		}
	}
	meta := loadedRecord(t, r.dir, grantName)
	for _, res := range []readerResource{resourceRepository, resourceBucket} {
		var err error
		if meta, err = r.cmd.grantGoogleReads(t.Context(), env, meta, meta.Reader.Email, writerConsent(asConfirmed, true), []readerResource{res}); err != nil {
			t.Fatal(err)
		}
	}
	once := []string{"grant reader begin", "grant reader end", "probe.wait reader begin", "probe.wait reader wait 1 5", "probe.wait reader wait 2 10", "probe.wait reader end"}
	if got := told(eventLines(t, stderr.String())); !slices.Equal(got, slices.Concat(once, once)) {
		t.Errorf("said\n%q\nwant twice\n%q", got, once)
	}
}
