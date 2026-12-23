package cli

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.9, fix round 1 (F1): the product's texts and the one check
// the round adds. Every text is pinned here word for word, as a literal,
// never built from the constant it pins. No failure message quotes a path,
// an email, a key or a drawn ID: what a command said is shown through
// printable.

// m3b9eAnswer is one registry a fake ensure answers for the instance name
// in region, and whether it is the registry the ensure asked for.
type m3b9eAnswer struct {
	name  string
	reg   *planck.Registry
	asked bool
}

// m3b9eAnswers are the registries an ensure of name's registry in region
// may answer: the one asked for, under the name planck's Google adapter
// gives it (farcast-<name>) or under the instance's name itself; and
// registries that are not it: in another location, under another name, and
// under each prefix a push cannot name.
func m3b9eAnswers(name, region string) []m3b9eAnswer {
	repo := "farcast-" + name
	host := region + "-docker.pkg.dev"
	at := func(n, loc, prefix string) *planck.Registry {
		return &planck.Registry{Ref: planck.RegistryRef{Name: n, Location: loc}, Prefix: prefix,
			Puller: "serviceAccount:1234-compute@developer.gserviceaccount.com"}
	}
	return []m3b9eAnswer{
		{"the registry asked for", at(repo, region, host+"/proj-1/"+repo), true},
		{"the registry asked for, under the instance's name", at(name, region, host+"/proj-1/"+name), true},
		{"another location", at(repo, "europe-west1", "europe-west1-docker.pkg.dev/proj-1/"+repo), false},
		{"no location", at(repo, "", host+"/proj-1/"+repo), false},
		{"another name", at("farcast-other", region, host+"/proj-1/farcast-other"), false},
		{"no prefix", at(repo, region, ""), false},
		{"a prefix ending in a slash", at(repo, region, host+"/proj-1/"+repo+"/"), false},
		{"a prefix with an empty path element", at(repo, region, host+"/proj-1//"+repo), false},
		{"a prefix with no registry host", at(repo, region, region+"/"+name), false},
		{"a prefix with a tag", at(repo, region, host+"/proj-1/"+repo+":latest"), false},
		{"a prefix with a space", at(repo, region, " "+host+"/proj-1/"+repo), false},
	}
}

// An ensure whose answer is not the registry it asked for is refused
// before that answer is recorded (ADR 0024 M3b.9 fix round 1, R-3): in
// another location or in none, under a name that is not the instance's, or
// under a prefix that is empty, ends in a slash, has an empty path element, names
// no registry host or does not read back as itself as an image path.
// Through connect --yes on a record that names no registry, whose plan
// rebases every image onto the answer, and through toolchain --yes on a
// record that names one: refused, kind internal, in words that name the
// location and the name asked for and nothing of the answer, with connect's
// own clause that nothing was pushed or deployed; the record's registry is
// as it was (none, or the recorded one), and nothing is pushed, built,
// mirrored or applied. The registry asked for, under farcast-<name> as
// planck's Google adapter names it or under the instance's name itself,
// passes the check: connect carries out its plan under either; toolchain
// mirrors into the one its record names and refuses the other as moved,
// in msgToolchainRegistryMoved's words.
func TestM3b9eAnEnsureAnsweringAnotherRegistryIsRefusedBeforeItIsRecorded(t *testing.T) {
	for _, a := range m3b9eAnswers(prodName, "us-central1") {
		t.Run("connect --yes, "+a.name, func(t *testing.T) {
			r := newConnectRig(t, m3b9bUnregistered)
			r.fp.registry = a.reg
			_, stderr, err := r.run(t, output.ModeJSON, "--yes")
			after := r.meta(t)
			if a.asked {
				if err != nil || registryPrefix(after) != a.reg.Prefix || len(r.fc.applied) == 0 {
					t.Errorf("connect --yes refused the registry it asked for, or did not deploy: %v\n%s", m3b9dSaid(err), printable(stderr))
				}
				return
			}
			const want = `the image registry the ensure answered for "prod" is not the one asked for (location "us-central1", name "prod"); ` +
				`nothing was recorded; nothing was pushed or deployed`
			switch {
			case err == nil:
				t.Fatal("connect --yes carried out its plan under a registry it did not ask for")
			case err.Error() != want || kindOf(classified(err)) != kindInternal:
				t.Errorf("connect --yes was refused (kind %s)\n got %q\nwant %q, %s", kindOf(classified(err)), printable(err.Error()), want, kindInternal)
			}
			if after.Registry != nil {
				t.Errorf("connect --yes recorded the registry %+v; want none recorded", *after.Registry)
			}
			if len(r.fp.ensured) != 1 || len(r.fb.embedded)+len(r.fb.built) != 0 || len(r.fc.applied) != 0 || after.FatLineDeployed {
				t.Errorf("connect --yes ensured %d times, pushed %d, built %d, applied %d, recorded FatLine deployed %t; want one ensure and nothing else",
					len(r.fp.ensured), len(r.fb.embedded), len(r.fb.built), len(r.fc.applied), after.FatLineDeployed)
			}
		})
	}
	for _, a := range m3b9eAnswers("atlas", "us-central1") {
		t.Run("toolchain --yes, "+a.name, func(t *testing.T) {
			dir, meta := m3b9cRecord(t, config.RouteGoogleMadeKey)
			fp := &fakeProvider{registry: a.reg}
			// The record names the drawn node account, and every answer
			// grants its pull to it (ADR 0024 M3b.14), so what an answer
			// that is refused gets wrong is its location, name or prefix.
			answersPullFor(fp, meta)
			m := &fakeMirror{}
			open := func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return fp, nil }
			env, _, _ := testEnvBoth(dir, output.ModeJSON)
			err := m3b9cToolchain(t, m, open, append(slices.Clone(m3b9cImages), "--yes")...).Run(t.Context(), env, []string{"atlas"})
			after, lerr := dir.LoadInstanceMetadata("atlas")
			if lerr != nil {
				t.Fatal("the record could not be loaded")
			}
			if a.asked {
				// The registry asked for passes the check: under the recorded
				// prefix it is mirrored into, and under another it is refused
				// as moved (msgToolchainRegistryMoved), never as one not
				// asked for.
				if a.reg.Prefix == meta.Registry.Prefix {
					if err != nil || len(m.mirrored) != 2 {
						t.Errorf("toolchain --yes with the registry it asked for mirrored %d images; want 2: %s", len(m.mirrored), m3b9dSaid(err))
					}
					return
				}
				moved := `instance "atlas"'s image registry is now ` + a.reg.Prefix + ", not the " + meta.Registry.Prefix +
					" its record named; the registry was ensured and recorded, and nothing was mirrored"
				switch {
				case err == nil:
					t.Fatal("toolchain --yes mirrored into a registry its record did not name")
				case err.Error() != moved || kindOf(classified(err)) != kindInternal:
					t.Errorf("toolchain --yes was refused (kind %s)\n got %q\nwant %q, %s", kindOf(classified(err)), printable(err.Error()), moved, kindInternal)
				}
				if len(m.mirrored) != 0 {
					t.Errorf("toolchain --yes mirrored %d images into a moved registry; want none", len(m.mirrored))
				}
				return
			}
			const want = `the image registry the ensure answered for "atlas" is not the one asked for (location "us-central1", name "atlas"); nothing was recorded`
			switch {
			case err == nil:
				t.Fatal("toolchain --yes mirrored into a registry it did not ask for")
			case err.Error() != want || kindOf(classified(err)) != kindInternal:
				t.Errorf("toolchain --yes was refused (kind %s)\n got %q\nwant %q, %s", kindOf(classified(err)), printable(err.Error()), want, kindInternal)
			}
			if !reflect.DeepEqual(after.Registry, meta.Registry) || after.Toolchain != nil {
				t.Errorf("toolchain --yes recorded the registry %+v and the toolchain %+v; want the recorded registry, and none", after.Registry, after.Toolchain)
			}
			if len(fp.ensured) != 1 || len(m.mirrored) != 0 {
				t.Errorf("toolchain --yes ensured %d times and mirrored %d images; want one ensure and nothing mirrored", len(fp.ensured), len(m.mirrored))
			}
		})
	}
}

// errM3b9eNoCheckout is the error a failing findSource gives, which the
// refusal wraps.
var errM3b9eNoCheckout = errors.New("no farcast checkout here")

// decideBuild's refusal of a source build with no checkout to build from
// (ADR 0024 M3b.9 fix round 1, R-4, T-6), word for word, through redeploy
// --plan of a source-built farcast whose findSource fails: on a record that
// names a registry, the image is not in that registry's repository yet; on
// one that names none, the image is in no registry yet, the instance's
// being created after the yes, and the checkout's absence is a clause of
// its own.
func TestM3b9eTheNoCheckoutRefusalSaysWhereTheImageIs(t *testing.T) {
	const tail = " and there is no farcast checkout to build it from (run the command from a farcast checkout, or pass --source <dir>; " +
		"a release farcast needs no checkout: it carries its components): no farcast checkout here"
	for _, row := range []struct {
		name  string
		edits []rigEdit
		want  string
	}{
		{"a record that names a registry", nil,
			"fatline's image is not in the instance's registry us-central1-docker.pkg.dev/proj-1/farcast-prod/system/fatline yet" + tail},
		{"a record that names none", []rigEdit{m3b9bUnregistered},
			"fatline's image is in no registry yet (the instance's registry is created after the yes)," + tail},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newRedeployRig(t, row.edits...)
			r.configure = func(d *fatlineDeployer) {
				asSourceBuild(d, "dev")
				d.findSource = func(string) (string, error) { return "", errM3b9eNoCheckout }
			}
			_, _, err := r.run(t, output.ModeJSON, "--plan")
			switch {
			case err == nil:
				t.Fatal("redeploy --plan of a source build with no checkout was not refused")
			case err.Error() != row.want || !errors.Is(err, errM3b9eNoCheckout):
				t.Errorf("redeploy --plan was refused\n got %q\nwant %q", printable(err.Error()), row.want)
			}
		})
	}
}

// The Usage and help F1 changed (ADR 0024 M3b.9 fix round 1, T-4, T-5,
// T-8), word for word: kernel deploy's and storage deploy's plan names the
// registry to be created and creates nothing; connect's --plan help says
// what a reconnect's plan states; and toolchain's Usage says which registry
// it mirrors into, what its report needs, and that JSON output never asks.
// The words each replaced are gone.
func TestM3b9eTheUsageSaysWhatThePlanNamesAndWhatToolchainMirrorsInto(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for _, row := range []struct {
		name string
		cmd  Command
		says []string
		gone []string
	}{
		{"kernel deploy", &kernelDeployCommand{}, []string{
			"On an instance that records no registry, its plan names one to be created: nothing is looked up, the image is pushed or built, " +
				"and the registry is created only once the deploy is confirmed, in every run, before anything is pushed.",
		}, []string{"its plan creates one"}},
		{"ai deploy", &aiDeployCommand{}, []string{
			"On an instance that records no registry, its plan names one to be created: nothing is looked up, the image is pushed or built, " +
				"and the registry is created only once the deploy is confirmed, in every run, before anything is pushed.",
		}, []string{"its plan creates one"}},
		{"storage deploy", &storageDeployCommand{}, []string{
			"On an instance that records no registry, its plan names one to be created: nothing is looked up, the image is pushed or built, " +
				"and the registry is created only once the deploy is confirmed, in every run, after the bucket, the keyring, " +
				"the keyholder's ServiceAccount and any bucket grant, before anything is pushed.",
		}, []string{"its plan creates one"}},
		{"connect", &connectCommand{}, []string{
			"A reconnect's plan reads neither; it states the writer's route and, on a record that names no registry, that it names none.",
		}, []string{"states only what the record lacks"}},
		{"toolchain", &toolchainCommand{}, []string{
			"With no --builder or --fetcher, report what is recorded: it reads this machine's record alone, writes nothing and asks nothing.",
			"With --output json it never asks, so mirroring needs --yes.",
			"toolchain mirrors only into the registry the record names, which install created (or a deploy, after a failed install ensure); " +
				"for a record that names none it creates none, and is refused.",
		}, []string{"With no flags", "the registry a deploy created"}},
	} {
		usage := flat(row.cmd.Usage())
		for _, want := range row.says {
			if !strings.Contains(usage, want) {
				t.Errorf("%s's Usage does not say %q", row.name, want)
			}
		}
		for _, gone := range row.gone {
			if strings.Contains(usage, gone) {
				t.Errorf("%s's Usage still says %q", row.name, gone)
			}
		}
	}
}
