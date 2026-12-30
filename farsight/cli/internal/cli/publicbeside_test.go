package cli

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/kernel"
)

// What the commands that change something say of the public side beside their
// own work, and what everything public adds to the floor they show.

// kernelDeploy is 'kernel deploy' on the rig's instance, as its reader reads it.
func (r *checkRig) kernelDeploy(t *testing.T, flags ...string) *kernelDeployCommand {
	t.Helper()
	c := withFlags(t, &kernelDeployCommand{}, flags...)
	c.deployer.openProvider = providerOf(r.cloud)
	c.deployer.newBuilder = func(func(string)) imageBuilder { return r.builder }
	c.deployer.findSource = func(string) (string, error) { return "/checkouts/farcast", nil }
	c.deployer.findToolchain = fakeToolchain
	c.deployer.now = func() time.Time { return r.now }
	asRelease(&c.deployer, nil)
	c.newPlanReader = func(ref clusterRef) (kernelDeployReader, error) { return loopbackReader(ref) }
	return c
}

func (r *checkRig) storageDeploy(t *testing.T, flags ...string) *storageDeployCommand {
	t.Helper()
	writeMaterial(t, r.dir)
	c := withFlags(t, &storageDeployCommand{}, flags...)
	c.deployer.openProvider = providerOf(r.cloud)
	c.deployer.newBuilder = func(func(string)) imageBuilder { return r.builder }
	c.deployer.now = func() time.Time { return r.now }
	asRelease(&c.deployer, nil)
	c.openBucketGrants = (&fakeBucketGrants{}).open
	c.newPlanReader = func(ref clusterRef) (keyholderDeployReader, error) { return loopbackReader(ref) }
	return c
}

// onlyRead fails the test when the cluster was written to, or read as its
// writer, since the request with that number.
func (r *checkRig) onlyRead(t *testing.T, mark int) {
	t.Helper()
	for _, q := range r.s.Requests()[mark:] {
		if q.As == "writer" || q.Method != "GET" && !strings.HasPrefix(q.Path, "/token") {
			t.Errorf("the cluster was asked %s %s as %q", q.Method, q.Path, q.As)
		}
	}
}

func (r *checkRig) deploys(t *testing.T, name string, flags ...string) Command {
	t.Helper()
	if name == "kernel deploy" {
		return r.kernelDeploy(t, flags...)
	}
	return r.storageDeploy(t, flags...)
}

// floorIn is the floor in a plan's cost fact, and what its notices are.
func floorIn(t *testing.T, b plan.Bound) (cents int64, notices []string) {
	t.Helper()
	facts := factsOf[plan.CostFact](b)
	if len(facts) != 1 {
		t.Fatalf("the plan has %d cost facts", len(facts))
	}
	return facts[0].FloorMonthCents, noticesOf(b)
}

// A deploy's plan has the look beside it and not in it: a warning on stderr, and
// the public parts in the floor only while something is public.
func TestTheDeploysPlanBesideThePublicSide(t *testing.T) {
	for _, name := range []string{"kernel deploy", "storage deploy"} {
		t.Run(name, func(t *testing.T) {
			var never int64
			for _, c := range []struct {
				name    string
				rig     func(*testing.T) *checkRig
				warns   string // in the one warning
				public  bool   // in the floor
				unknown bool
			}{
				{"never published", neverRig, "", false, false},
				{"nothing is public now", closedRig, "", false, false},
				{"open", newCheckRig, "", true, false},
				{"open, and a redeploy did not end", func(t *testing.T) *checkRig {
					r := newCheckRig(t)
					r.sees(t, func(p *kernel.PublicObservation) { p.OldKeysSince = r.now.Add(-time.Hour) })
					return r
				}, "do not restart TechnoCore before that.", true, false},
				{"lost", damagedRig, "'farcast publish rm atlas --everything' closes everything public", false, true},
				{"not read", unreadRig, "'farcast reader grant atlas'", false, true},
				// The plan reads the record alone, and takes one that is gone for one
				// that was never used. The look beside it knows better.
				{"gone", func(t *testing.T) *checkRig {
					r := newCheckRig(t)
					r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
					return r
				}, "'farcast publish rm atlas --everything' closes everything public", false, false},
				{"gone, and nobody can read the checkpoint", func(t *testing.T) *checkRig {
					r := newCheckRig(t)
					r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
					r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
					r.configMap(kernel.DefaultCheckpointName, kernel.CheckpointKey(), "{")
					return r
				}, "the route record", false, false},
			} {
				r := c.rig(t)
				for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
					got := r.run(t, mode, r.deploys(t, name, "--plan"), []string{writeName}, nil)
					warned, rest := warningsIn(got.stderr)
					if name == "storage deploy" && c.name == "not read" {
						// Its plan has a rule about the record, so this is its error.
						if got.err == nil || !strings.Contains(got.err.Error(), c.warns) || len(warned) != 0 {
							t.Errorf("%s: %v, and it warns %q", c.name, got.err, warned)
						}
						continue
					}
					if gone := strings.HasPrefix(c.name, "gone"); gone != (rest == msgPublicNotInFloor+"\n") {
						t.Errorf("%s: beside the plan it says %q", c.name, rest)
					} else if gone {
						rest = ""
					}
					if c.warns == "" && len(warned) != 0 || c.warns != "" && (len(warned) != 1 || !strings.Contains(warned[0], c.warns)) {
						t.Errorf("%s: it warns %q", c.name, warned)
					}
					if name == "storage deploy" && c.name == "lost" {
						if mode == output.ModeJSON && len(decodedBound(t, printedDocument(t, []byte(got.stdout))).Blocked) != 1 {
							t.Errorf("%s: the plan is not blocked:\n%s", c.name, got.stdout)
						}
						continue
					}
					if got.err != nil || rest != "" || strings.Contains(got.stdout, "warning: ") {
						t.Fatalf("%s: %v\n%s\n%s", c.name, got.err, got.stdout, rest)
					}
					if mode == output.ModeHuman {
						continue
					}
					floor, notices := floorIn(t, decodedBound(t, printedDocument(t, []byte(got.stdout))))
					if c.name == "never published" {
						never = floor
					}
					want := never
					if c.public {
						want += cents(publicFloor().Total)
					}
					if d := floor - want; d < -1 || d > 1 {
						t.Errorf("%s: the floor is %d cents a month, want %d", c.name, floor, want)
					}
					if slices.Contains(notices, msgPublicNotInFloor) != c.unknown || slices.Contains(notices, msgPublicNotLooked) {
						t.Errorf("%s: the notices are %q", c.name, notices)
					}
				}
			}
		})
	}
}

// Somebody at a terminal reads the warning before the question. It is the
// command that would close such a site.
func TestADeployWarnsBeforeItsQuestion(t *testing.T) {
	for _, name := range []string{"kernel deploy", "storage deploy"} {
		r := newCheckRig(t)
		r.sees(t, func(p *kernel.PublicObservation) { p.OldKeysSince = r.now.Add(-time.Hour) })
		mark := len(r.s.Requests())
		got := r.run(t, output.ModeHuman, r.deploys(t, name), []string{writeName}, []string{"n\n"})
		warning, question := strings.Index(got.stderr, "warning: "), strings.LastIndex(got.stderr, "[y/N]")
		if got.err != nil || warning < 0 || question < warning || strings.Count(got.stderr, "warning: ") != 1 {
			t.Errorf("%s = %v:\n%s", name, got.err, got.stderr)
		}
		r.onlyRead(t, mark)
	}
}

// A command is not told to run itself. It still hears of a step that comes
// after it, and of itself with a flag that it was not given.
func TestNoDeployIsToldToRunItself(t *testing.T) {
	closed := func(t *testing.T, r *checkRig, reason string) {
		r.state, r.reason = "closed", reason
		r.sees(t, func(*kernel.PublicObservation) {})
	}
	for _, c := range []struct {
		name string
		site func(*testing.T, *checkRig)
		runs string
		want bool
	}{
		{"nobody guards it", func(t *testing.T, r *checkRig) {
			r.look(t, r.spent(t, 12), func(cp *kernel.Checkpoint) { cp.PublicVersion = 0; cp.Last = r.now })
		}, "kernel deploy", false},
		{"closed for the limit", func(t *testing.T, r *checkRig) { closed(t, r, kernel.StopReasonPublicLimit) }, "kernel deploy", true},
		{"no entrance", func(_ *testing.T, r *checkRig) {
			r.s.Remove("apps/v1", "Deployment", routes.Namespace, deploy.Entrance)
		}, "redeploy", false},
		{"closed by the separate meter", func(t *testing.T, r *checkRig) { closed(t, r, kernel.StopReasonPublicMeter) }, "redeploy", true},
	} {
		r := newCheckRig(t)
		c.site(t, r)
		k, lines := r.looked(t)
		names := func(lines []string) bool {
			return strings.Contains(strings.Join(lines, " "), "'farcast "+c.runs+" atlas")
		}
		if !names(lines) {
			t.Fatalf("%s: nothing names %s: %q", c.name, c.runs, lines)
		}
		k.running = "farcast " + c.runs + " atlas'"
		if said := k.said(); names(said) != c.want {
			t.Errorf("%s: %s hears %q", c.name, c.runs, said)
		}
		if c.runs == "kernel deploy" {
			got := r.run(t, output.ModeHuman, r.kernelDeploy(t, "--plan"), []string{writeName}, nil)
			if got.err != nil || names([]string{got.stderr}) != c.want {
				t.Errorf("%s: kernel deploy = %v\n%s", c.name, got.err, got.stderr)
			}
		}
	}
}

// Where no reader may read, the question comes first and says that nobody
// looked. The writer looks after the yes, before the first write.
func TestADeployThatAsksFirstLooksAfterTheYes(t *testing.T) {
	for _, answer := range []string{"y\n", "n\n"} {
		r := newLimitRig(t)
		r.cmd.deployer.assumeYes = false
		r.fc.configMaps[routes.ConfigMapName] = map[string]string{routes.Key: `{"version":1,"revision":-4}`}
		env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
		setInteractive(t, true)
		env.In = types(answer)
		r.fc.onApply = func() {
			if !strings.Contains(errb.String(), "warning: ") {
				t.Error("it wrote before it warned")
			}
		}
		if err := r.cmd.Run(t.Context(), env, []string{"p41"}); err != nil {
			t.Fatalf("%q: %v\n%s", answer, err, errb)
		}
		said := errb.String()
		notice, question, warning := strings.Index(said, msgPublicNotLooked), strings.Index(said, "[y/N]"), strings.Index(said, "warning: ")
		if notice < 0 || question < notice || answer == "y\n" && warning < question || answer == "n\n" && warning >= 0 {
			t.Errorf("%q: the notice is at %d, the question at %d and the warning at %d:\n%s", answer, notice, question, warning, said)
		}
		if wrote := len(r.fc.applied) > 0; wrote != (answer == "y\n") {
			t.Errorf("%q: it applied %d streams", answer, len(r.fc.applied))
		}
	}
	// The limit is above the floor that was asked about, and below the one with
	// the public parts. That is said after the yes.
	r := newLimitRig(t)
	limit := math.Ceil(floorFull(&config.InstanceMetadata{}).Total) + 1
	r.record(t, func(meta *config.InstanceMetadata) { meta.CostLimit.Amount = limit })
	r.fc.kernelArgs = limitArgs(fmt.Sprint(limit))
	r.fc.configMaps[routes.ConfigMapName] = map[string]string{routes.Key: recordOf(t, publicRoute(pubHost, "shop", "web", shopOrigin(t)))}
	_, said, err := r.run(t, output.ModeHuman, "y\n")
	if at := strings.Index(said, "The cost limit is below what"); err != nil || at < strings.Index(said, "[y/N]") || strings.Count(said, "the certificate renewer, one replica") != 1 {
		t.Errorf("limit %.2f = %v:\n%s", limit, err, said)
	}
	// A limit that was below the floor in the question is not said once more.
	r = newLimitRig(t)
	limit = 10
	r.record(t, func(meta *config.InstanceMetadata) { meta.CostLimit.Amount = limit })
	r.fc.kernelArgs = limitArgs(fmt.Sprint(limit))
	if _, said, err := r.run(t, output.ModeHuman, "y\n"); err != nil || strings.Count(said, "The cost limit is below what") != 1 {
		t.Errorf("limit %.2f = %v:\n%s", limit, err, said)
	}
	// Nobody can answer, and the floor of the refusal has no public part.
	r = newLimitRig(t)
	if _, said, err := r.run(t, output.ModeHuman, ""); err == nil || strings.Count(said, msgPublicNotLooked) != 1 {
		t.Errorf("with no terminal: %v\n%s", err, said)
	}
	// Under --yes the writer looks too, and nobody is asked.
	r = newLimitRig(t)
	r.cmd.deployer.assumeYes = true
	r.fc.configMaps[routes.ConfigMapName] = map[string]string{routes.Key: `{"version":1,"revision":-4}`}
	if _, stderr, err := r.run(t, output.ModeJSON, ""); err != nil || strings.Count(stderr, "warning: ") != 1 || strings.Contains(stderr, msgPublicNotLooked) {
		t.Errorf("--yes = %v:\n%s", err, stderr)
	}
}

// kernel confirm looks after its yes, and before it asks about a bill that is
// too high or lowers another one.
func TestKernelConfirmWarnsOfThePublicSide(t *testing.T) {
	open := func(t *testing.T) *fakeCluster {
		fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
		fc.configMaps[routes.ConfigMapName] = map[string]string{routes.Key: strings.Replace(recordOf(t, publicRoute(pubHost, "shop", "web", shopOrigin(t))), "2026-12-24", "2026-11-02", 1)}
		return fc
	}
	days := novemberDays(5, 6)
	r := confirmBooks(t, open(t), nil, output.ModeJSON, "", append([]string{"-y", "--amount", "12", "--public-cost", "0"}, days...)...)
	r.pushed(t)
	warned, rest := warningsIn(r.errb)
	if len(warned) == 0 || strings.Contains(r.out, "warning: ") || strings.Contains(rest, pubHost) {
		t.Errorf("it warns %q, and says %q:\n%s", warned, rest, r.out)
	}
	r = confirmBooks(t, open(t), []config.KernelConfirmation{entry(5, 6, 20, 0, planNow.Add(-time.Hour))}, output.ModeHuman, "y\ny\n", append([]string{"--amount", "10", "--public-cost", "0"}, days...)...)
	first, last := strings.Index(r.errb, "[y/N]"), strings.LastIndex(r.errb, "[y/N]")
	if at := strings.Index(r.errb, "warning: "); r.err != nil || first < 0 || at < first || last < at {
		t.Errorf("%v: the questions are at %d and %d, and the warning at %d:\n%s", r.err, first, last, at, r.errb)
	}
}

// The commands of 'publish' warn as all others do. None is told to run itself.
func TestPublishWarnsBesideItsOwnWork(t *testing.T) {
	const reopens, account = "'farcast publish budget atlas <USD a month>' opens it again.", "'farcast publish rekey atlas --account' makes a new account."
	closed := func(t *testing.T) *checkRig {
		r := newCheckRig(t)
		r.state, r.reason = "closed", kernel.StopReasonPublicBudget
		r.entrance(0)
		r.partsLook(t)
		return r
	}
	noAccount := func(t *testing.T) *checkRig {
		r := newCheckRig(t)
		r.status(t, func(_ *certstatus.Document, h *certstatus.Hostname) {
			*h = certstatus.Hostname{Hostname: h.Hostname, State: certstatus.WaitingToRetry, Problem: certstatus.Account, Failed: certstatus.Account, Failures: 3, Next: certstatus.At(r.now.Add(time.Hour)),
				Namespace: h.Namespace, Application: h.Application, CAA: h.CAA, TXT: h.TXT, Right: h.Right}
		})
		return r
	}
	budget := func(flags ...string) func(*testing.T, *checkRig) (Command, []string) {
		return func(t *testing.T, r *checkRig) (Command, []string) {
			return r.budget(t, flags...), []string{writeName, "20"}
		}
	}
	rekey := func(flags ...string) func(*testing.T, *checkRig) (Command, []string) {
		return func(t *testing.T, r *checkRig) (Command, []string) {
			return r.rekeyer(t, flags...), []string{writeName}
		}
	}
	rm := func(args []string, flags ...string) func(*testing.T, *checkRig) (Command, []string) {
		return func(t *testing.T, r *checkRig) (Command, []string) {
			return r.remover(t, flags...), append([]string{writeName}, args...)
		}
	}
	for _, c := range []struct {
		name string
		rig  func(*testing.T) *checkRig
		cmd  func(*testing.T, *checkRig) (Command, []string)
		want string // in the one warning, "" for none
	}{
		{"budget, open", newCheckRig, budget("--plan"), ""},
		{"budget, closed by the budget", closed, budget("--plan"), ""},
		{"rekey, closed by the budget", closed, rekey("--plan"), reopens},
		{"rm, closed by the budget", closed, rm([]string{pubHost}, "--plan"), reopens},
		{"rekey, the account is refused", noAccount, rekey("--plan"), account},
		{"rekey --account, the account is refused", noAccount, rekey("--account", "--plan"), ""},
		{"budget, the account is refused", noAccount, budget("--plan"), account},
		{"rm --everything, a damaged record", damagedRig, rm(nil, "--everything", "--plan"), ""},
		{"add, a site that is open", newCheckRig, func(t *testing.T, r *checkRig) (Command, []string) {
			return r.adder(t, "--app", pubAppAt, "--plan"), []string{writeName, "https://blog.example"}
		}, ""},
		{"add, closed by the budget", closed, func(t *testing.T, r *checkRig) (Command, []string) {
			return r.adder(t, "--app", pubAppAt, "--plan"), []string{writeName, "https://blog.example"}
		}, reopens},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := c.rig(t)
			mark := len(r.s.Requests())
			cmd, args := c.cmd(t, r)
			got := r.run(t, output.ModeJSON, cmd, args, nil)
			warned, _ := warningsIn(got.stderr)
			if c.want == "" && len(warned) != 0 || c.want != "" && (len(warned) != 1 || !strings.Contains(warned[0], c.want)) {
				t.Errorf("it warns %q; want %q (%v)", warned, c.want, got.err)
			}
			if strings.Contains(got.stdout, "warning: ") {
				t.Errorf("a warning is in the plan:\n%s", got.stdout)
			}
			r.onlyRead(t, mark)
		})
	}
}

// Under --yes a closing comes first and the look after it, as the writer, which
// is open already. After a look that somebody has seen there is no second one.
func TestPublishRmLooksWhenItHasClosed(t *testing.T) {
	silent := func(t *testing.T) *checkRig {
		r := newCheckRig(t)
		r.change(t, r.value(t, routes.ConfigMapName, routes.Key), func(d *routes.Document) {
			second := d.Routes[0]
			second.Hostname = "two.example"
			d.Routes = append(d.Routes, second)
		})
		r.partsLook(t)
		r.now = r.now.Add(time.Hour) // nobody guards it now
		r.status(t, nil)
		r.mark = len(r.s.Requests())
		return r
	}
	r := silent(t)
	got := r.run(t, output.ModeHuman, r.remover(t, "--yes"), []string{writeName, "two.example"}, nil)
	warned, _ := warningsIn(got.stderr)
	if got.err != nil || len(warned) != 1 || !strings.Contains(warned[0], "nobody guards it now") {
		t.Fatalf("rm --yes = %v, warning %q\n%s", got.err, warned, got.stderr)
	}
	wrote, looked := -1, -1
	for i, q := range r.s.Requests()[r.mark:] {
		switch {
		case q.As == "reader":
			t.Errorf("it read %s as the reader", q.Path)
		case strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) && q.Method != "GET":
			wrote = i
		case strings.HasSuffix(q.Path, "/configmaps/"+routes.CertificatesConfigMap) && q.Method == "GET":
			looked = i
		}
	}
	if wrote < 0 || looked < wrote {
		t.Errorf("it wrote the record at %d and looked at %d", wrote, looked)
	}

	r = silent(t)
	got = r.run(t, output.ModeHuman, r.remover(t), []string{writeName, "two.example"}, []string{"y\n"})
	if warned, _ := warningsIn(got.stderr); got.err != nil || len(warned) != 1 || strings.Index(got.stderr, "warning: ") > strings.Index(got.stderr, "[y/N]") {
		t.Errorf("rm at a terminal = %v, warning %q\n%s", got.err, warned, got.stderr)
	}
}

// run looks once, in the plan of its deploy: before the question, and never in
// what it prints for a machine.
func TestRunWarnsOnceBeforeItDeploys(t *testing.T) {
	for _, mode := range publicModes() {
		t.Run(mode.name, func(t *testing.T) {
			f := newFakeRun(twoAppManifest)
			publish(f, webIsPublic(t))
			stderr, err := mode.run(t, f)
			if err != nil {
				t.Fatalf("%v\n%s", err, stderr)
			}
			warned, _ := warningsIn(stderr)
			seen := map[string]bool{}
			for _, w := range warned {
				if seen[w] {
					t.Errorf("it warns twice: %q", w)
				}
				seen[w] = true
			}
			if len(warned) == 0 || !strings.HasPrefix(warned[0], "the ") {
				t.Errorf("nothing serves visitors there, and it warns %q", warned)
			}
			if asked := strings.LastIndex(stderr, "[y/N]"); asked >= 0 && asked < strings.LastIndex(stderr, "warning: ") {
				t.Errorf("it warns after its last question:\n%s", stderr)
			}
			if f.endless {
				t.Error("what it reads beside the record has no limit in time")
			}
		})
	}
	// Another repository's site refuses the run, and what is wrong with it is
	// said all the same.
	f := newFakeRun(twoAppManifest)
	publish(f, recordOf(t, publicRoute(pubHost, "my-platform", "web", originOf(t, stageName, "my-platform", "https://github.com/example/another", ""))))
	stderr, err := publicModes()[0].run(t, f)
	if warned, _ := warningsIn(stderr); err == nil || len(warned) == 0 {
		t.Errorf("a run beside another repository's site = %v, warning %q", err, warned)
	}
	r := newStageRig(t, nil)
	if _, stderr, err := r.run(output.ModeJSON, "--confirm", r.fetchPlan().Digest); err != nil || strings.Contains(stderr, "warning: ") {
		t.Errorf("an instance that never published: %v\n%s", err, stderr)
	}
}

// A record that is empty beside TechnoCore's book of the public side is lost.
// Taken for "nothing is public", it would have the run take the doors away.
func TestRunRefusesALostRouteRecord(t *testing.T) {
	const checkpointAt = "farcast-system/" + kernel.DefaultCheckpointName + "/"
	book := func(t *testing.T) string {
		return checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) {
			cp.Public = &kernel.PublicLedger{Published: true, Revision: 4, State: "open", Month: "2026-11", Day: "2026-11-12"}
		})
	}
	for _, mode := range publicModes() {
		t.Run(mode.name, func(t *testing.T) {
			f := newFakeRun(twoAppManifest)
			publish(f, "")
			if f.configMaps == nil {
				f.configMaps = map[string]string{}
			}
			f.configMaps[checkpointAt+kernel.CheckpointKey()] = book(t)
			stderr, err := mode.run(t, f)
			if err == nil || kindOf(classified(err)) != kindDocumentUnreadable || !strings.Contains(err.Error(), "'farcast publish rm ") || !strings.Contains(err.Error(), msgNothingDeployed) {
				t.Fatalf("run = %v (%s)\n%s", err, kindOf(classified(err)), stderr)
			}
			if builtAnything(t, f) || len(appliedAfterTheBuilds(t, f)) != 0 {
				t.Errorf("the refused run applied %v", appliedKinds(t, f))
			}
		})
	}
}

// Nobody could see whether an empty record is right. A run that would take a
// door out stops there. One that takes none out goes on, and warns.
func TestRunWithADoorBesideARecordNobodyCanBelieve(t *testing.T) {
	unread := func(f *fakeRunCluster, doors ...string) {
		publish(f, "")
		f.cmErrs = map[string]cmFailure{"farcast-system/" + kernel.DefaultCheckpointName + "/" + kernel.CheckpointKey(): {err: errors.New("the API server is unavailable")}}
		runningApps(f, doors...)
	}
	for _, mode := range publicModes() {
		t.Run(mode.name, func(t *testing.T) {
			f := newFakeRun(twoAppManifest)
			unread(f, "web")
			stderr, err := mode.run(t, f)
			if err == nil || !strings.Contains(err.Error(), "web has the app's door, and the route record says that nothing was ever public. ") || !strings.Contains(err.Error(), "the API server is unavailable") {
				t.Fatalf("run = %v\n%s", err, stderr)
			}
			if builtAnything(t, f) || len(appliedAfterTheBuilds(t, f)) != 0 {
				t.Errorf("the refused run applied %v", appliedKinds(t, f))
			}
			goesOn := func(f *fakeRunCluster) string {
				t.Helper()
				stderr, err := mode.run(t, f)
				if mode.name == "--yes" && err != nil && strings.Contains(err.Error(), "ledger unreadable") {
					err = nil // --yes has a rule of its own for a ledger that nobody can read
				}
				if err != nil {
					t.Errorf("run = %v\n%s", err, stderr)
				}
				return stderr
			}
			f = newFakeRun(twoAppManifest)
			unread(f)
			if warned, _ := warningsIn(goesOn(f)); len(warned) != 1 || !strings.Contains(warned[0], "so nobody knows whether that is so") {
				t.Errorf("without a door it warns %q", warned)
			}
			// A record that was used says itself that nothing is public now.
			f = newFakeRun(twoAppManifest)
			unread(f, "web")
			publish(f, recordOf(t))
			goesOn(f)
		})
	}
}

// run's floor has the public parts while something is public, in the plan and
// in the question.
func TestRunsFloorHasThePublicParts(t *testing.T) {
	var apps int64 // what the run's own applications cost, which its floor has too
	floor := func(record string) int64 {
		r := newStageRig(t, nil)
		publish(r.f, record)
		b := decodedBound(t, r.deployPlan())
		apps = factsOf[plan.CostFact](b)[0].StandingMonthCents
		c, _ := floorIn(t, b)
		return c
	}
	never, nothing, open := floor(""), floor(recordOf(t)), floor(recordOf(t, publicRoute(pubHost, "blog", "pages", shopOrigin(t))))
	if d := open - never - cents(publicFloor().Total); nothing != never || d < -1 || d > 1 {
		t.Errorf("the floor is %d cents, %d beside a record without a route, and %d beside an open site", never, nothing, open)
	}
	// It is the floor of what the instance has today, as it always was.
	meta, err := newStageRig(t, nil).dir.LoadInstanceMetadata(stageName)
	if err != nil {
		t.Fatal(err)
	}
	today, whole := cents(floorNow(meta).Total)+apps, cents(floorFull(meta).Total)+apps
	if d := never - today; d < -1 || d > 1 || today == whole {
		t.Errorf("the floor is %d cents, want %d, and a whole instance has %d", never, today, whole)
	}
	// The question shows the same floor.
	asked := func(record string) float64 {
		f := newFakeRun(twoAppManifest)
		publish(f, record)
		stderr, err := publicModes()[2].run(t, f)
		_, after, there := strings.Cut(stderr, "\n  instance   ~USD ")
		usd, unread := strconv.ParseFloat(strings.SplitN(after, "/mo", 2)[0], 64)
		if err != nil || !there || unread != nil {
			t.Fatalf("%v, %v:\n%s", err, unread, stderr)
		}
		return usd
	}
	if d := cents(asked(recordOf(t, publicRoute(pubHost, "blog", "pages", shopOrigin(t))))) - cents(asked("")) - cents(publicFloor().Total); d < -1 || d > 1 {
		t.Errorf("the question's floor is %d cents off with an open site", d)
	}
}

// The floor that kernel deploy names before its question and in its result is
// the one of its plan.
func TestKernelDeploySaysOneFloor(t *testing.T) {
	want := floorFull(&config.InstanceMetadata{}).with(publicFloor())
	limit := math.Round(want.Total) - 1 // above the floor without the public parts
	for _, answer := range []string{"", "n\n"} {
		r := newLimitRig(t)
		r.grantReader(t)
		r.record(t, func(meta *config.InstanceMetadata) { meta.CostLimit.Amount = limit })
		r.fc.kernelArgs = limitArgs(fmt.Sprint(limit))
		r.fc.configMaps[routes.ConfigMapName] = map[string]string{routes.Key: recordOf(t, publicRoute(pubHost, "shop", "web", shopOrigin(t)))}
		r.cmd.deployer.assumeYes = answer == ""
		stdout, stderr, err := r.run(t, output.ModeJSON, answer)
		if err != nil {
			t.Fatalf("%q: %v\n%s", answer, err, stderr)
		}
		if strings.Count(stderr, "the certificate renewer, one replica") != 1 {
			t.Errorf("%q: the floor it warns of has no public parts:\n%s", answer, stderr)
		}
		if answer != "" {
			continue
		}
		if got := printedAs[kernelDeployResult](t, stdout).Floor; got < want.Total-0.01 || got > want.Total+0.01 {
			t.Errorf("the result has a floor of %.2f, want %.2f", got, want.Total)
		}
	}
}

// What a limit below the bill comes to: applications that cannot save it, a
// public side that closes on its own, applications that reach it themselves, and
// a limit that TechnoCore never sees crossed.
func TestWarnIfBelowFloorSaysThatThePublicSideCloses(t *testing.T) {
	const (
		over   = "before a single application ran"
		closes = "TechnoCore closes everything public when the spending reaches 90% of the limit"
		alone  = "with no application running at all"
		these  = "with these applications running"
		later  = "What runs on would still reach the limit. TechnoCore then stops every application too."
		reach  = "With these applications running, TechnoCore would reach the limit"
		unseen = "cannot observe"
	)
	private := floorFull(&config.InstanceMetadata{})
	open := private.with(publicFloor())
	// The renewer runs on when the site is closed, so it is part of what stays.
	stays := private.Metered + publicFloor().Items[1].MonthlyUSD
	if public, apps := open.stops(); apps != 0 || open.Metered-public < stays-1e-9 || open.Metered-public > stays+1e-9 || len(private.Items) != len(open.Items)-2 {
		t.Fatalf("%.2f and %.2f may be stopped of %.2f, and %.2f stays", public, apps, open.Metered, stays)
	}
	apps := withApplications(open, 2, 1)
	for _, c := range []struct {
		name  string
		floor instanceFloor
		limit float64
		want  []string
	}{
		{"what stays is above it", open, stays - 1, []string{over}},
		{"what runs on reaches it too", open, stays + 0.5, []string{closes, alone, later}},
		{"the site alone closes", open, open.Metered + 0.5, []string{closes, alone}},
		{"above what is counted", open, open.Metered/publicShare + 0.1, []string{unseen}},
		{"private, below what is counted", private, private.Metered - 1, []string{over}},
		{"private, above it", private, private.Metered + 0.1, []string{unseen}},
		{"applications: what stays is above it", apps, stays - 1, []string{over}},
		{"applications: the site closes without them", apps, open.Metered/publicShare - 0.1, []string{closes, alone, later}},
		{"applications: they close the site", apps, open.Metered/publicShare + 0.1, []string{closes, these, later}},
		{"applications: they close the site, and nothing more", apps, apps.Metered + 1, []string{closes, these}},
		{"private applications reach it", withApplications(private, 2, 0), private.Metered + 1, []string{reach}},
	} {
		var buf bytes.Buffer
		if !warnIfBelowFloor(&buf, config.CostLimit{Amount: c.limit, Currency: "USD", Period: "monthly"}, c.floor, "x") {
			t.Fatalf("%s: USD %.2f is below USD %.2f, and nothing was said", c.name, c.limit, c.floor.Total)
		}
		flat := strings.Join(strings.Fields(buf.String()), " ")
		for _, says := range []string{over, closes, alone, these, later, reach, unseen} {
			if strings.Contains(flat, says) != slices.Contains(c.want, says) {
				t.Errorf("%s: USD %.2f of %.2f: want %q and no other:\n%s", c.name, c.limit, c.floor.Total, c.want, buf.String())
				break
			}
		}
	}
}

// with leaves the floor that it adds to as it was.
func TestFloorWithDoesNotChangeTheOther(t *testing.T) {
	f := instanceFloor{Items: make([]floorItem, 0, 8)}
	f.add("one", 1, "")
	a, b := f.with(instanceFloor{Items: []floorItem{{Name: "a", MonthlyUSD: 2}}}), f.with(instanceFloor{Items: []floorItem{{Name: "b", MonthlyUSD: 3, Unmetered: true}}})
	if len(f.Items) != 1 || a.Items[1].Name != "a" || b.Items[1].Name != "b" || a.Total != 3 || a.Metered != 3 || b.Total != 4 || b.Metered != 1 {
		t.Errorf("%+v\n%+v\n%+v", f, a, b)
	}
}

// The help of every command that warns says so.
func TestTheHelpSaysWhoWarns(t *testing.T) {
	for _, c := range []Command{&psCommand{}, &usageCommand{}, &runCommand{}, &redeployCommand{}, &kernelDeployCommand{}, &kernelConfirmCommand{}, &storageDeployCommand{},
		&publishAddCommand{}, &publishBudgetCommand{}, &publishRekeyCommand{}, &publishRmCommand{}} {
		if !strings.Contains(c.Usage(), warnsOfPublic) {
			t.Errorf("the help of %q does not say that it warns", c.Name())
		}
	}
	for c, says := range map[Command]string{&logsCommand{}: "a warning on stderr says so before the log", &costsCommand{}: "it warns when visitors cannot"} {
		if !strings.Contains(c.Usage(), says) {
			t.Errorf("the help of %q does not say that it warns", c.Name())
		}
	}
}
