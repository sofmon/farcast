//go:build unix

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/buildinfo"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
)

// The question of the whole FarCast (installask.go): how it reads, that it
// keeps no notice of its plan to itself, where it is asked and where not, and
// what comes after each answer.

// askGolden is the question, word for word, of a new instance and of one that
// lacks its keyholder and the reader's read of the bucket.
var askGolden = map[string]string{
	"first": `About to make the whole FarCast "atlas", in project proj-atlas (gke), region us-central1:

  The cluster, which everything else runs on: USD 37.00 a month
  The load balancer, the public address the instance is reached at: USD 18.25 a month
  FatLine, the private door at that address, which opens only to this instance's certificates, and its monitor Shrike: USD 11.09 a month, at most USD 19.82 a month
  The reader, an identity that looks and changes nothing: costs nothing
  TechnoCore, which watches the spending: USD 3.70 a month, at most USD 9.91 a month
  DataSphere's keyholder, which the storage is opened with: USD 7.39 a month, at most USD 19.82 a month
  Opening the storage, with keys from this machine: costs nothing

What it does:
  DataSphere may read and write the storage bucket. The reader may look at the cluster, the image registry and the bucket, and changes nothing.
  A delete in the bucket is immediate and final.
  The master storage keys are made on this machine and stay on it, in keys.yaml. Without that file, or a copy of it, nobody can read again what is stored.
  To open the storage, working keys go from this machine into the memory of the keyholder in the cluster, which runs on the provider's machines. A new FarCast has no application yet, so none goes now: 'farcast run' sends each application's.
  A replica that restarts is locked again, until 'farcast storage unseal atlas'.

It can take an hour, and in a bad case longer. Keep this terminal open and this machine awake. If it stops, 'farcast install --name atlas' goes on.

What it costs:
  The whole FarCast, with no application on it: USD 77.42 a month, at most USD 104.80 a month
  These are estimates from published prices, not a bill. If this billing account also runs another cluster, Google adds its fee, about USD 73 a month.
  What depends on use comes on top: the images in the registry, what is stored, and traffic.
  Your cost limit: USD 100.00/monthly. TechnoCore stops applications, never these parts, when what it counts reaches the limit. It does not count the cluster's USD 37.00 a month, Google's fee where there is one, nor what depends on use, so the bill can be higher than the limit.
  It bills from the moment the cluster is made, until 'farcast release atlas' deletes it.
`,
	"no_keyholder": `About to make the rest of the FarCast "atlas", in project proj-atlas (gke), region us-central1:

  The reader's read of the bucket: costs nothing
  DataSphere's keyholder, which the storage is opened with: USD 7.39 a month, at most USD 19.82 a month
  Opening the storage, with keys from this machine: costs nothing

What it does:
  DataSphere may read and write the storage bucket. The reader may look at the bucket, and changes nothing.
  The master storage keys stay on this machine, in keys.yaml.
  To open the storage, the working keys of shop/web go from this machine into the memory of the keyholder in the cluster, which runs on the provider's machines.
  A replica that restarts is locked again, until 'farcast storage unseal atlas'.

Before you answer:
  datasphered: replacing us-central1-docker.pkg.dev/proj-atlas/farcast-atlas/system/datasphered@sha256:4444444444444444444444444444444444444444444444444444444444444444 (its origin is not recorded on this machine).

It can take an hour, and in a bad case longer. Keep this terminal open and this machine awake. If it stops, 'farcast install --name atlas' goes on.

What it costs:
  These parts together: USD 7.39 a month, at most USD 19.82 a month
  The whole FarCast, with no application on it: USD 77.42 a month, at most USD 104.80 a month
  These are estimates from published prices, not a bill. If this billing account also runs another cluster, Google adds its fee, about USD 73 a month.
  What depends on use comes on top: the images in the registry, what is stored, and traffic.
  Your cost limit: USD 100.00/monthly. TechnoCore stops applications, never these parts, when what it counts reaches the limit. It does not count the cluster's USD 37.00 a month, Google's fee where there is one, nor what depends on use, so the bill can be higher than the limit.
  It bills already, and does until 'farcast release atlas' deletes it.
`,
	// A plan that deploys no keyholder says nothing of keys or of opening the
	// storage. The whole costs what it did, whatever of it is up.
	"reader_bucket": `About to make the rest of the FarCast "atlas", in project proj-atlas (gke), region us-central1:

  The reader's read of the bucket: costs nothing

What it does:
  The reader may look at the bucket, and changes nothing.

It can take an hour, and in a bad case longer. Keep this terminal open and this machine awake. If it stops, 'farcast install --name atlas' goes on.

What it costs:
  These parts together: USD 0.00 a month
  The whole FarCast, with no application on it: USD 77.42 a month, at most USD 104.80 a month
  These are estimates from published prices, not a bill. If this billing account also runs another cluster, Google adds its fee, about USD 73 a month.
  What depends on use comes on top: the images in the registry, what is stored, and traffic.
  Your cost limit: USD 100.00/monthly. TechnoCore stops applications, never these parts, when what it counts reaches the limit. It does not count the cluster's USD 37.00 a month, Google's fee where there is one, nor what depends on use, so the bill can be higher than the limit.
  It bills already, and does until 'farcast release atlas' deletes it.
`,
}

func TestAskReads(t *testing.T) {
	for name, want := range askGolden {
		t.Run(name, func(t *testing.T) {
			r, c := wholeAt(t, wholeStateNamed(t, name))
			p, b := mustWhole(t, r.dir, c)
			if got := strings.ReplaceAll(strings.Join(p.question(b), "\n"), r.prov, "gke"); got != want {
				t.Errorf("the question reads:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// wholeStateNamed is the one of wholeStates called name.
func wholeStateNamed(t *testing.T, name string) wholeState {
	t.Helper()
	i := slices.IndexFunc(wholeStates, func(s wholeState) bool { return s.name == name })
	if i < 0 {
		t.Fatalf("no state is called %s", name)
	}
	return wholeStates[i]
}

// fromSource makes the plan vectors' farcast one built from source, with a
// checkout and a Go.
func fromSource(_ *testing.T, _ *planRig, c *wholeCommands) {
	for _, d := range []*fatlineDeployer{&c.connect.fatlineDeployer, &c.kernel.deployer, &c.storage.deployer} {
		d.carried, d.findToolchain = &fakeCarried{none: true}, fakeToolchain
		d.findSource = func(string) (string, error) { return routerCheckout, nil }
	}
}

// Every notice of every plan of the whole is on the question whole, or is on
// askUnprinted, whose reason holds: where it says that the question says it in
// other words, those words are there. No row of the list is of nothing.
func TestAskKeepsNoNoticeBack(t *testing.T) {
	states := append(slices.Clone(wholeStates),
		wholeState{name: "from source", up: -1, seams: fromSource},
		wholeState{name: "a region with no prices of its own", up: 1, edit: func(m *config.InstanceMetadata) {
			m.Region, m.Endpoint = "europe-west1", strings.Replace(m.Endpoint, m.Region, "europe-west1", 1)
		}},
		wholeState{name: "a cost limit below the whole", up: 1, edit: func(m *config.InstanceMetadata) { m.CostLimit.Amount = 50 }})
	seen := map[string]bool{}
	check := func(t *testing.T, p preparedWhole, b plan.Bound) {
		t.Helper()
		question := strings.Join(p.question(b), "\n")
		for _, f := range b.Facts {
			n, ok := factValue(f).(plan.NoticeFact)
			if !ok {
				continue
			}
			var rows []string
			for _, u := range askUnprinted {
				if !noticeOf(n.Text, u.notice) {
					continue
				}
				seen[u.notice], rows = true, append(rows, u.why)
				if words, ok := strings.CutPrefix(u.why, "said as "); ok && !regexp.MustCompile(noticeVerbs.ReplaceAllString(regexp.QuoteMeta(strings.TrimSpace(words)), ".*")).MatchString(question) {
					t.Errorf("the question does not say %q, in the place of the notice %q", words, n.Text)
				}
			}
			switch printed := strings.Contains(question, "\n  "+n.Text+"\n"); {
			case len(rows) > 1:
				t.Errorf("the notice %q is on the list %d times", n.Text, len(rows))
			case len(rows) == 0 && !printed:
				t.Errorf("the question keeps back the notice %q", n.Text)
			}
		}
	}
	for _, s := range states {
		if s.blocked != "" {
			continue
		}
		t.Run(s.name, func(t *testing.T) {
			r, c := wholeAt(t, s)
			p, b := mustWhole(t, r.dir, c)
			check(t, p, b)
		})
	}
	t.Run("the rig, step by step", func(t *testing.T) {
		r := newWholeRig(t)
		for _, step := range wholeSteps[:len(wholeSteps)-1] {
			p, b := r.wholePlan(t)
			check(t, p, b)
			r.planAndConfirm(t, step.line...)
		}
	})
	for _, u := range askUnprinted {
		if !seen[u.notice] {
			t.Errorf("no plan here holds %q, which the list has a row for", u.notice)
		}
	}
}

// What is out of the ordinary is above the time and the costs: a build from
// source, once for all it builds, with its directory, a cost limit that
// changes, and a limit below the whole's cost, which is said beside it alone.
// The rest of an instance whose cluster was made alone has nothing of that.
func TestAskSaysWhatIsOutOfTheOrdinary(t *testing.T) {
	question := func(t *testing.T, s wholeState) string {
		r, c := wholeAt(t, s)
		p, b := mustWhole(t, r.dir, c)
		return strings.Join(p.question(b), "\n")
	}
	t.Run("from source", func(t *testing.T) {
		q := question(t, wholeState{up: -1, seams: fromSource})
		said := "\n" + msgAskBefore + "\n  This farcast was built from source: it compiles FarCast's parts from " + routerCheckout +
			" with go1.27.5, whatever that directory holds then, and sends them to your registry.\n\nIt can take"
		if strings.Count(q, said) != 1 || strings.Count(q, routerCheckout) != 1 {
			t.Errorf("the question does not say once that it compiles, and from where:\n%s", q)
		}
	})
	t.Run("a low limit", func(t *testing.T) {
		// What TechnoCore counts of the whole is USD 40.42 a month.
		for amount, low := range map[float64]string{
			50:    "USD 50.00/monthly, which is less than the whole costs",
			40.42: "USD 40.42/monthly, which is less than the whole costs",
			40.41: "USD 40.41/monthly, which is less than the whole costs, and so low that it can be reached before the month ends with no application running",
		} {
			q := question(t, wholeState{up: 1, edit: func(m *config.InstanceMetadata) { m.CostLimit.Amount = amount }})
			if strings.Count(q, "Your cost limit: "+low+". TechnoCore stops applications, never these parts, when what it counts reaches the limit. ") != 1 || strings.Contains(q, floorWarning) {
				t.Errorf("the question does not say the low limit once:\n%s", q)
			}
		}
	})
	t.Run("an instance that may have applications already", func(t *testing.T) {
		if q := question(t, wholeStateNamed(t, "no_fatline")); strings.Count(q, msgAskUnsealLate) != 1 || strings.Contains(q, "A new FarCast") {
			t.Errorf("the question does not say what an application that runs already needs:\n%s", q)
		}
	})
	t.Run("the rest of a cluster that --yes made", func(t *testing.T) {
		if q := question(t, wholeStateNamed(t, "no_fatline")); strings.Contains(q, msgAskBefore) {
			t.Errorf("the question calls something out of the ordinary:\n%s", q)
		}
	})
	t.Run("another cost limit", func(t *testing.T) {
		f := plan.CostLimitFact{Type: plan.TypeCostLimit, Currency: "USD", Period: "monthly", Kernel: plan.KernelLimitRead, OldAmount: "50.00", NewAmount: "90.00", RecordedAmount: "90.00"}
		if got := askBefore(plan.Bound{Facts: []plan.Fact{f}}); !slices.Equal(got, costLimitLines(f)) || got[0] != "cost limit: from USD 50.00/monthly to USD 90.00/monthly" {
			t.Errorf("a changed cost limit is said as %q", got)
		}
	})
}

// atPrompt is install at a terminal, with answers for its questions.
func (r *planRig) atPrompt(t *testing.T, answers string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	forgetRoleCredentials()
	setInteractive(t, true)
	defer setInteractive(t, false)
	return routerInstall(t, r.dir, strings.NewReader(answers), append([]string{"install", "--name", "atlas"}, args...)...)
}

// At a terminal a yes makes the whole FarCast from a verified setup, with one
// of everything and the storage open, and the rest of one whose cluster was
// made alone. What is asked is the question of the plan that --plan prints,
// under one line that says a plan is made; and the yes is asked for once.
func TestAskMakesTheWhole(t *testing.T) {
	for _, from := range []string{"a verified setup", "a cluster alone"} {
		t.Run(from, func(t *testing.T) {
			r := newRunRig(t)
			if from == "a cluster alone" {
				r.clusterAlone(t)
			}
			p, b := r.wholePlan(t)
			want := msgAskPlanning + "\n\n" + strings.Join(p.question(b), "\n") + "\n" + msgAskPrompt + ": " + msgAskChecking + "\n"
			stdout, stderr, code := r.atPrompt(t, "Yes\n")
			if code != 0 || !strings.HasPrefix(stderr, want) || strings.Count(stderr, msgAskPrompt) != 1 {
				t.Fatalf("exited %d:\n%s\nwant it to begin:\n%s", code, printable(stderr), want)
			}
			if !strings.Contains(stdout, "DataSphere's keyholder: up\n") || !strings.Contains(stdout, fmt.Sprintf(msgResultRun+"\n", "atlas")) {
				t.Errorf("the result does not say that the storage is open:\n%s", printable(stdout))
			}
			r.taken(t)
			wholeFarCast(t, r)
		})
	}
}

// askState is a state in which install asks its question at a terminal.
type askState struct {
	name string
	make func(t *testing.T, r *planRig)
	// lines are the flags beside the name that lead to the question.
	lines [][]string
	// head and ways are what a no says.
	head string
	ways []string
}

var askStates = func() []askState {
	plain, line := []string(nil), []string{"--coordinates", testProjectNumber}
	both := [][]string{plain, line}
	stopped := func(at string) func(*testing.T, *planRig) {
		return func(t *testing.T, r *planRig) { r.stop(t, at) }
	}
	unfinished := func(status string) func(*testing.T, *planRig) {
		return func(t *testing.T, r *planRig) { r.unfinished(t, status) }
	}
	ofSetup := []string{msgAskAgainLine, msgAskAloneLine, msgAskAbandon}
	ofHandOff := []string{msgAskAgainLine, msgAskAloneLine, msgAskRelease}
	ofCreate := []string{msgAskAgainLine, msgAskAloneLine, msgAskReleaseAll}
	return []askState{
		{"a verified setup", func(*testing.T, *planRig) {}, both, msgAskNoSetup, ofSetup},
		{"a verified setup beside a cluster of its name", func(_ *testing.T, r *planRig) {
			r.fp.finding = planck.ClusterFinding{State: planck.ClusterAdoptable}
		}, both, msgAskNoAdopt, ofSetup},
		{"a hand-off that stopped with its keys in the entry", stopped("recorded"), both, msgAskNoHandOff, ofHandOff},
		{"a hand-off that stopped with its keys moved", stopped("moved"), both, msgAskNoHandOff, ofHandOff},
		{"a hand-off that stopped at its last step", stopped("unrecorded"), both, msgAskNoHandOff, ofHandOff},
		{"a hand-off that stopped beside a cluster of its name", func(t *testing.T, r *planRig) {
			r.stop(t, "moved")
			r.fp.finding = planck.ClusterFinding{State: planck.ClusterAdoptable}
		}, both, msgAskNoHandOff, []string{msgAskAgainLine, msgAskAloneLine, msgAskReleaseToo}},
		{"a create that failed", unfinished(config.InstanceError), both, msgAskNoCreate, ofCreate},
		{"a create that did not end", unfinished(config.InstanceProvisioning), both, msgAskNoCreate, ofCreate},
		{"a cluster alone", func(t *testing.T, r *planRig) {
			if _, stderr, code := routerInstall(t, r.dir, nil, "install", "--name", "atlas", "--coordinates", testProjectNumber, "--yes"); code != 0 {
				t.Fatalf("the cluster was not made:\n%s", printable(stderr))
			}
		}, [][]string{plain}, msgAskNoRest, []string{msgAskAgainLine, msgAskReleaseAll}},
	}
}()

// at is a machine whose install is at s.
func (s askState) at(t *testing.T) *planRig {
	t.Helper()
	r := newPlanRig(t)
	s.make(t, r)
	forgetRoleCredentials()
	r.lookAway()
	r.fp.created, r.fp.ensured = nil, nil
	return r
}

// In every such state, by its name alone and with its line, install asks once,
// after it has written nothing, opened nothing of the writer's and made
// nothing. So it leaves things after a no, with exit 0, and says what waits,
// whether it bills, and what each command does that works there.
func TestAskAnsweredNo(t *testing.T) {
	for _, s := range askStates {
		for _, line := range s.lines {
			for _, answer := range []string{"n", "", "yes please"} {
				if answer != "n" && (s.name != "a verified setup" || line != nil) {
					continue
				}
				t.Run(fmt.Sprintf("%s, %d flags, %q", s.name, len(line)/2, answer), func(t *testing.T) {
					r := s.at(t)
					before, written := treeOf(t, r.dir.Path()), treeOfNames(t, r.dir)
					stdout, stderr, code := r.atPrompt(t, answer+"\n", line...)
					if code != 0 || stdout != "" || strings.Count(stderr, msgAskPrompt) != 1 {
						t.Fatalf("a no exited %d, with %d bytes on stdout, after %d questions:\n%s", code, len(stdout), strings.Count(stderr, msgAskPrompt), printable(stderr))
					}
					want := []string{msgAskPrompt + ": ", fmt.Sprintf(s.head, "atlas")}
					for _, way := range s.ways {
						want = append(want, fmt.Sprintf(way, "atlas"))
					}
					if !strings.HasSuffix(stderr, strings.Join(want, "\n")+"\n") {
						t.Errorf("stderr does not end:\n%s\nit is:\n%s", strings.Join(want, "\n"), printable(stderr))
					}
					sameTree(t, "a no", before, treeOf(t, r.dir.Path()))
					if !slices.Equal(treeOfNames(t, r.dir), written) {
						t.Error("a no wrote a file again")
					}
					r.writerIdle(t, "a no")
					quotesNoneOf(t, "the question and a no", stderr, m3b14cValues(r.e))
				})
			}
		}
	}
	// Only where a cluster was asked for, or one was seen, may one be there and
	// bill.
	for _, s := range askStates {
		if asked := strings.HasPrefix(s.name, "a create") || s.name == "a cluster alone"; strings.Contains(s.head, "bill:") != (s.head == msgAskNoCreate || s.head == msgAskNoAdopt) ||
			(s.head == msgAskNoCreate || s.head == msgAskNoRest) != asked {
			t.Errorf("%s: %q", s.name, s.head)
		}
	}
}

// lineNamed is the line of a command a text names: its quotes and "farcast"
// gone, and the setup's line given.
func lineNamed(named string) []string {
	line := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(named, "'farcast "), "'"))
	for i, word := range line {
		if word == "<line>" {
			line[i] = testProjectNumber
		}
	}
	return line
}

// works runs the command that a text named at r, at a terminal that answers
// it, and fails t unless it did what it is named for.
func (r *planRig) works(t *testing.T, named string) {
	t.Helper()
	line := lineNamed(named)
	answers := "y\n"
	if line[0] == "release" {
		answers = "atlas\n"
	}
	forgetRoleCredentials()
	setInteractive(t, true)
	defer setInteractive(t, false)
	stdout, stderr, code := routerInstall(t, r.dir, strings.NewReader(answers), line...)
	if code != 0 {
		t.Fatalf("%s exited %d:\n%s", named, code, printable(stdout+stderr))
	}
	switch meta, err := r.dir.LoadInstanceMetadata("atlas"); {
	case line[0] == "release":
		if exists, _ := r.dir.InstanceExists("atlas"); exists || r.fp.deleteCalls != 1 {
			t.Errorf("%s left the instance %t, and asked %d times for its cluster's delete", named, exists, r.fp.deleteCalls)
		}
		pendingGone(t, r.dir, "atlas")
	case slices.Contains(line, "--abandon"):
		pendingGone(t, r.dir, "atlas")
	case slices.Contains(line, "--setup-only") || slices.Contains(line, "--plan") || slices.Contains(line, "--verify-only"):
	case err != nil:
		t.Errorf("%s left no record", named)
	case slices.Contains(line, "--yes"):
		if got := missingParts(meta); !slices.Equal(got, wholeParts[1:]) || !meta.Reader.GrantedAt.IsZero() {
			t.Errorf("%s left %q missing; want all but the cluster, and no reader granted", named, got)
		}
	default:
		if got := missingParts(meta); len(got) != 0 {
			t.Errorf("%s left %q missing", named, got)
		}
	}
}

// Each command that a no names works in the state that names it, and does
// what it is named for: the question again, whose yes makes the whole; the
// cluster alone, which reaches neither the reader's grant nor the opening;
// and the way to give up.
func TestAskNamesWhatWorks(t *testing.T) {
	for _, s := range askStates {
		for _, way := range s.ways {
			named := lateCommands.FindString(fmt.Sprintf(way, "atlas"))
			t.Run(s.name+", "+named, func(t *testing.T) { s.at(t).works(t, named) })
		}
	}
}

// Without a terminal, and for a flag that a state does not take, install
// refuses, makes nothing, and names commands that work at a terminal, in that
// state: the plain one first wherever the question would be asked.
func TestInstallRefusalsNameWhatWorks(t *testing.T) {
	const plain = "'farcast install --name atlas'"
	for _, s := range askStates {
		for _, refused := range [][]string{{"--setup-only"}, {"--verify-only"}, {"--coordinates", testProjectNumber, "--yes"}, nil} {
			r := s.at(t)
			before := treeOf(t, r.dir.Path())
			_, stderr, code := routerInstall(t, r.dir, nil, append([]string{"install", "--name", "atlas"}, refused...)...)
			if code == 0 { // the state takes that flag
				continue
			}
			t.Run(s.name+", "+strings.Join(append([]string{"with"}, refused[:min(len(refused), 1)]...), " "), func(t *testing.T) {
				sameTree(t, "a refusal", before, treeOf(t, r.dir.Path()))
				r.writerIdle(t, "a refusal")
				message, _, _ := strings.Cut(stderr, "\n")
				names := lateCommands.FindAllString(message, -1)
				if refused == nil { // no terminal, whatever the state
					return
				}
				if len(names) == 0 || names[0] != plain {
					t.Fatalf("the refusal names %q; want %s first:\n%s", names, plain, message)
				}
				for _, named := range names {
					s.at(t).works(t, named)
				}
			})
		}
	}
}

// Under --yes, in JSON, with --events and with no terminal nothing is asked:
// --yes and its line are TestInstallYesMakesTheClusterAlone's, and the others
// are refused as they were, with nothing made. The route of a Google-made key
// keeps its own question (m3b14c_googlemadekey_test.go).
func TestAskOnlyAtATerminal(t *testing.T) {
	for _, row := range []struct {
		name string
		tty  bool
		args []string
		want string
	}{
		{"no terminal", false, nil, msgInstallNeedsTerminal},
		{"no terminal, with the line", false, []string{"--coordinates", testProjectNumber}, msgProvisionNeedsYes},
		{"in JSON at a terminal", true, []string{"-o", "json"}, msgInstallNeedsTerminal},
		{"in JSON at a terminal, with the line", true, []string{"-o", "json", "--coordinates", testProjectNumber}, msgProvisionNeedsYes},
		{"with events at a terminal, with the line", true, []string{"-o", "json", "--events", "--coordinates", testProjectNumber}, msgProvisionNeedsYes},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newPlanRig(t)
			// A terminal's session is one in human output (terminalSession).
			setFor(t, &isInteractive, func(env *Env) bool { return row.tty && env.Printer.Mode == output.ModeHuman })
			before := treeOf(t, r.dir.Path())
			line := []string{"install", "--name", "atlas"}
			if len(row.args) > 1 && row.args[0] == "-o" {
				line, row.args = append(row.args[:2:2], line...), row.args[2:]
			}
			stdout, stderr, code := routerInstall(t, r.dir, strings.NewReader("y\n"), append(line, row.args...)...)
			if code != 2 || !strings.Contains(stdout+stderr, row.want) && !strings.Contains(stdout, strings.ReplaceAll(row.want, "<", `\u003c`)) || strings.Contains(stderr, msgAskPrompt) {
				t.Errorf("exited %d:\n%s\nwant %q", code, printable(stdout+stderr), row.want)
			}
			sameTree(t, "a refusal", before, treeOf(t, r.dir.Path()))
			r.writerIdle(t, "a refusal")
		})
	}
}

// d shows every detail as --plan prints it, but for the digest and the
// command that confirms it, and asks the whole question again.
func TestAskShowsEveryDetail(t *testing.T) {
	r := newRunRig(t)
	p, b := r.wholePlan(t)
	_, digest := r.plan(t, theRest...)
	question := strings.Join(p.question(b), "\n")
	for _, answer := range []string{"d", "Details"} {
		stdout, stderr, code := r.atPrompt(t, answer+"\nn\n")
		if code != 0 || stdout != "" || strings.Count(stderr, question) != 2 {
			t.Fatalf("exited %d after %d questions:\n%s", code, strings.Count(stderr, question), printable(stderr))
		}
		_, after, _ := strings.Cut(stderr, question)
		between, _, _ := strings.Cut(after, question)
		if want := "\n" + msgAskPrompt + ": \n" + strings.Join(wholeDetail(b), "\n") + "\n\n"; between != want {
			t.Errorf("between the questions stands:\n%s\nwant:\n%s", printable(between), printable(want))
		}
		if strings.Contains(stderr, digest) {
			t.Error("the detail holds the digest that --confirm takes")
		}
		if n := len(wholeDetail(b)); n < 30 {
			t.Errorf("the detail is %d lines", n)
		}
	}
}

// A plan that says anything else once the question is answered is refused:
// what was agreed to is not made, and neither is what the plan has become,
// also where a second yes was typed before anybody could read that. The
// command that the refusal names asks about the plan as it is now. One that is
// blocked by then is refused as it is without a question.
func TestAskLooksAgain(t *testing.T) {
	for _, row := range []struct {
		name  string
		moves func(t *testing.T, r *planRig)
		// kind is the refusal's, and says what the next question holds and the
		// first did not.
		kind, says string
	}{
		{"the cost limit", func(t *testing.T, r *planRig) {
			r.edit(t, func(p *config.Pending) { p.CostLimit.Amount = 90 })
		}, kindPlanChanged, "Your cost limit: USD 90.00/monthly"},
		{"a cluster of its name", func(_ *testing.T, r *planRig) {
			r.fp.finding = planck.ClusterFinding{State: planck.ClusterAdoptable}
		}, kindPlanChanged, "The cluster, one that is there already: "},
		{"a cluster it cannot take", func(_ *testing.T, r *planRig) {
			r.fp.finding = planck.ClusterFinding{State: planck.ClusterOther, Why: "it is in an error state"}
		}, kindClusterFailed, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := terminalRig(t, nil)
			r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
			var left map[string]string
			answers := newM3b10cAnswers("y\ny\n")
			answers.at = func() {
				row.moves(t, r)
				left = treeOf(t, r.dir.Path())
			}
			install := func(stdin io.Reader) (string, error) {
				env, _, errb := installEnvAt(r.dir, output.ModeHuman, stdin)
				err := withParts(t, &installCommand{name: "atlas"}).Run(t.Context(), env, nil)
				return errb.String(), err
			}
			said, err := install(answers)
			if err == nil || kindOf(classified(err)) != row.kind || (err.Error() == fmt.Sprintf(msgAskChanged, "atlas", "atlas")) != (row.kind == kindPlanChanged) {
				t.Errorf("install = %s, %s; want %s", m3b9dSaid(err), kindOf(classified(err)), row.kind)
			}
			if strings.Count(said, msgAskPrompt) != 1 || !strings.HasSuffix(said, msgAskChecking+"\n") {
				t.Errorf("the run asks again, or goes on:\n%s", printable(said))
			}
			sameTree(t, "a plan that moved", left, treeOf(t, r.dir.Path()))
			r.writerIdle(t, "a plan that moved")
			if r.fp.created != nil {
				t.Error("a cluster was made")
			}
			if row.says == "" {
				return
			}
			if again, err := install(strings.NewReader("n\n")); err != nil || strings.Contains(said, row.says) || !strings.Contains(again, row.says) {
				t.Errorf("install = %s, and does not ask of the plan as it is now:\n%s", m3b9dSaid(err), printable(again))
			}
		})
	}
}

// Between the yes and the first write the run looks once more: where this
// machine's files changed by then, or the run was stopped, nothing is made
// and nothing goes, and the refusal names the command that asks again.
func TestAskLooksOnceMoreBeforeItGoes(t *testing.T) {
	for _, row := range []struct {
		name  string
		moves func(t *testing.T, r *planRig, stop func())
		want  error
	}{
		{"the files changed", func(t *testing.T, r *planRig, _ func()) {
			r.edit(t, func(p *config.Pending) { p.CostLimit.Amount = 90 })
		}, withKind(kindPlanChanged, fmt.Errorf(msgAskChanged, "atlas", "atlas"))},
		{"the install was abandoned", func(t *testing.T, r *planRig, _ func()) {
			if err := r.dir.RemovePending("atlas"); err != nil {
				stepFailed(t, "dir.RemovePending", err)
			}
		}, withKind(kindNotFound, fmt.Errorf(msgNoPendingInstall, "atlas", "atlas"))},
		{"the run was stopped", func(_ *testing.T, _ *planRig, stop func()) { stop() },
			fmt.Errorf(msgAskStopped, "atlas", context.Canceled, "atlas")},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := terminalRig(t, nil)
			r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			var left map[string]string
			setFor(t, &installAfterCompare, func() {
				row.moves(t, r, stop)
				left = treeOf(t, r.dir.Path())
			})
			env, _, _ := installEnvAt(r.dir, output.ModeHuman, strings.NewReader("y\n"))
			err := withParts(t, &installCommand{name: "atlas"}).Run(ctx, env, nil)
			if left == nil {
				t.Fatalf("install = %s, before its last look", m3b9dSaid(err))
			}
			if err == nil || err.Error() != row.want.Error() || kindOf(classified(err)) != kindOf(classified(row.want)) {
				t.Errorf("install = %s; want %s", m3b9dSaid(err), row.want)
			}
			sameTree(t, "a run that looked once more", left, treeOf(t, r.dir.Path()))
			r.writerIdle(t, "a run that looked once more")
			if r.fp.created != nil {
				t.Error("a cluster was made")
			}
		})
	}
}

// What is typed to agree to something, or to confirm a delete, is asked for by
// consent, which drops what was typed before. A line is asked for only where
// it authorises nothing by itself: the inputs of an install, the pieces of its
// setup's line, the fingerprint that is compared, and the line that holds a
// public address, after which 'publish add' still asks.
func TestOnlyPlainAnswersAreReadAsLines(t *testing.T) {
	want := []string{
		`install.go: p.line("Instance name")`,
		`install.go: p.line("GCP project ID")`,
		`install.go: prompt.line(label)`,
		`keeper.go: newPrompter(env.In, env.Err).line(fmt.Sprintf(`,
		`publishaddress.go: prompt.line(msgAddressPrompt)`,
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	call := regexp.MustCompile(`(?:newPrompter\([^)]*\)|\bp|\bprompt|\bprompter)\.line\(.*`)
	var got []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range call.FindAllString(string(src), -1) {
			got = append(got, file+": "+c)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("lines are asked for at\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// ctrlC is a terminal at which Ctrl-C is pressed: it stops the run, and then
// gives what was typed before that, or nothing, ever, as a terminal does.
type ctrlC struct {
	stop  context.CancelFunc
	typed io.Reader
	end   chan struct{}
}

func (c ctrlC) Read(p []byte) (int, error) {
	c.stop()
	if c.typed != nil {
		return c.typed.Read(p)
	}
	<-c.end
	return 0, io.EOF
}

// Ctrl-C at a question of install's ends the run there: at the question of
// the whole, at the one for the setup's line and at the abandon's. A yes that
// was typed as the run was stopped is not acted on. Nothing is made and
// nothing goes.
func TestInstallStopsAtItsQuestions(t *testing.T) {
	for _, row := range []struct {
		name  string
		cmd   installCommand
		typed string
		state config.PendingState
		says  string
	}{
		{"the whole", installCommand{name: "atlas"}, "", config.PendingVerified, "'farcast install --name atlas' asks it again"},
		{"the whole, with a yes typed", installCommand{name: "atlas"}, "y\n", config.PendingVerified, "'farcast install --name atlas' asks "},
		{"the abandon", installCommand{name: "atlas", abandon: true}, "", config.PendingVerified, ""},
		{"the abandon, with a yes typed", installCommand{name: "atlas", abandon: true}, "y\n", config.PendingVerified, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := terminalRig(t, nil)
			r.e = m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, row.state, r.fed)
			before := treeOf(t, r.dir.Path())
			ctx, stop := context.WithCancel(t.Context())
			end := make(chan struct{})
			defer close(end)
			in := ctrlC{stop: stop, end: end}
			if row.typed != "" {
				in.typed = strings.NewReader(row.typed)
			}
			env, out, _ := installEnvAt(r.dir, output.ModeHuman, in)
			done := make(chan error, 1)
			go func() { done <- withParts(t, &row.cmd).Run(ctx, env, nil) }()
			var err error
			select {
			case err = <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("Ctrl-C left install waiting for an answer")
			}
			if !errors.Is(err, context.Canceled) || exitCodeOf(err) == 0 || !strings.Contains(err.Error(), row.says) {
				t.Errorf("install = %s, exit %d; want it stopped, saying %q", m3b9dSaid(err), exitCodeOf(err), row.says)
			}
			sameTree(t, "a run that was stopped", before, treeOf(t, r.dir.Path()))
			r.writerIdle(t, "a run that was stopped")
			if r.fp.created != nil || out.Len() != 0 {
				t.Error("something was made, or printed on stdout")
			}
		})
	}
	t.Run("the setup's line", func(t *testing.T) {
		r := terminalRig(t, nil)
		ctx, stop := context.WithCancel(t.Context())
		end := make(chan struct{})
		defer close(end)
		env, _, _ := installEnvAt(r.dir, output.ModeHuman, ctrlC{stop: stop, end: end})
		done := make(chan error, 1)
		go func() {
			done <- withParts(t, &installCommand{name: "atlas", provider: r.prov, project: m3b14cProject, region: "us-central1", costLimit: 50}).Run(ctx, env, nil)
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Error("install went on")
			}
		case <-time.After(20 * time.Second):
			t.Fatal("Ctrl-C left install waiting for the line")
		}
		if p, err := r.dir.LoadPending("atlas"); err != nil || p.State != config.PendingSetupShown || r.fp.created != nil {
			t.Error("the setup that was shown does not wait")
		}
	})
}

// endsAtTheAnswer is a run that is stopped as an answer comes: its context
// says that only when it is asked, so nothing gives the read up before.
type endsAtTheAnswer struct {
	context.Context
	typed string
	over  bool
}

func (*endsAtTheAnswer) Done() <-chan struct{} { return nil }

func (c *endsAtTheAnswer) Err() error {
	if c.over {
		return context.Canceled
	}
	return nil
}

func (c *endsAtTheAnswer) Read(p []byte) (int, error) {
	c.over = true
	return copy(p, c.typed), nil
}

// A yes that comes with the end of the run is dropped at the prompt itself:
// --abandon does not look at its run's context again before it erases keys.
func TestPromptDropsAnAnswerThatComesWithTheEnd(t *testing.T) {
	c := &endsAtTheAnswer{Context: t.Context(), typed: "y\n"}
	if yes, err := newPrompter(c, io.Discard).until(c).yesNo("Abandon it?"); yes || !errors.Is(err, context.Canceled) {
		t.Errorf("the answer is %t, %v; want it dropped, and the end of the run", yes, err)
	}
}

// A yes at a terminal waits for the cluster as --confirm does, no longer than
// its bound, and ends in its kind with the same ways on.
func TestAskStopsWaitingForTheCluster(t *testing.T) {
	r := terminalRig(t, nil)
	r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
	boundCreate(t, 50*time.Millisecond)
	r.fp.createWaits = func() {}
	env, _, _ := installEnvAt(r.dir, output.ModeHuman, strings.NewReader("y\n"))
	err := withParts(t, &installCommand{name: "atlas"}).Run(t.Context(), env, nil)
	if err == nil || kindOf(classified(err)) != kindCreateUnfinished || !strings.Contains(err.Error(), "was not ready 50ms after") ||
		!slices.Equal(lateCommands.FindAllString(err.Error(), -1), []string{"'farcast install --name atlas'", "'farcast release atlas'"}) {
		t.Errorf("install = %s, %s", m3b9dSaid(err), kindOf(classified(err)))
	}
	if got := context.Cause(r.fp.createCtx); !errors.Is(got, errCreateWait) {
		t.Errorf("the create ended by %v; want its bound", got)
	}
}

// A farcast that could not make the parts is told so before its install makes
// a key: one whose carried components are no clean release's, and one built
// from source with no checkout or no Go. The words name no --source, which
// install does not take. --setup-only, which may be gone on with by another
// farcast or under --yes, is not refused.
func TestInstallRefusesAFarcastThatCannotMakeTheParts(t *testing.T) {
	for _, row := range []struct {
		name string
		edit func(d *fatlineDeployer)
		want string
	}{
		{"no clean release", func(d *fatlineDeployer) {
			d.build = func() buildinfo.Info { return buildinfo.Info{Version: "v1.2.3+dirty", Commit: "none", Date: "unknown"} }
		}, "this farcast is version v1.2.3+dirty, which is not a release ("},
		{"no checkout", func(d *fatlineDeployer) {
			d.carried = &fakeCarried{none: true}
			d.findSource = func(string) (string, error) { return "", os.ErrNotExist }
		}, msgInstallNoSource},
		{"no Go", func(d *fatlineDeployer) {
			d.carried = &fakeCarried{none: true}
			d.findSource, d.findToolchain = func(string) (string, error) { return routerCheckout, nil }, noToolchain
		}, fmt.Sprintf(msgInstallNoGo, " ("+image.ErrNoGo.Error()+")")},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := terminalRig(t, nil)
			made := countEnrols(t)
			install := func(setupOnly bool) error {
				cmd := withParts(t, &installCommand{name: "atlas", provider: r.prov, project: m3b14cProject, region: "us-central1", costLimit: 50, setupOnly: setupOnly})
				row.edit(&cmd.connect.fatlineDeployer)
				env, _, errb := installEnvAt(r.dir, output.ModeHuman, readsNothing{t})
				err := cmd.Run(t.Context(), env, nil)
				if !setupOnly && errb.Len() != 0 {
					t.Errorf("it said more than its refusal:\n%s", printable(errb.String()))
				}
				return err
			}
			err := install(false)
			if err == nil || !strings.HasPrefix(err.Error(), row.want) || !strings.Contains(err.Error(), "this run made nothing") || strings.Contains(err.Error(), "--source") {
				t.Errorf("install = %s; want %q", m3b9dSaid(err), row.want)
			}
			if exists, _ := r.dir.PendingExists("atlas"); exists || made() != 0 {
				t.Errorf("a pending install was begun %t, and %d keys made", exists, made())
			}
			if err := install(true); err != nil || made() != 1 {
				t.Errorf("--setup-only = %s, after %d keys; want the setup shown", m3b9dSaid(err), made())
			}
		})
	}
	// Later the plan refuses it, before the question.
	t.Run("a verified setup", func(t *testing.T) {
		r := terminalRig(t, nil)
		r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
		for want, edit := range map[string]func(d *fatlineDeployer){
			msgInstallNoSource: func(d *fatlineDeployer) { d.findSource = func(string) (string, error) { return "", os.ErrNotExist } },
			msgInstallNoGo[:strings.Index(msgInstallNoGo, "%s")]: func(d *fatlineDeployer) {
				d.findSource, d.findToolchain = func(string) (string, error) { return routerCheckout, nil }, noToolchain
			},
		} {
			cmd := withParts(t, &installCommand{name: "atlas"})
			for _, d := range []*fatlineDeployer{&cmd.connect.fatlineDeployer, &cmd.kernel.deployer, &cmd.storage.deployer} {
				d.carried = &fakeCarried{none: true}
				edit(d)
			}
			env, _, errb := installEnvAt(r.dir, output.ModeHuman, readsNothing{t})
			if err := cmd.Run(t.Context(), env, nil); err == nil || !strings.HasPrefix(err.Error(), want) || errb.String() != msgAskPlanning+"\n" {
				t.Errorf("install = %s, after %d bytes; want %q", m3b9dSaid(err), errb.Len(), want)
			}
		}
	})
}

// An install that is gone on with keeps the values it was begun with, so one
// that is given is refused, before the plan.
func TestAskKeepsTheValues(t *testing.T) {
	r := newPlanRig(t)
	for _, flag := range [][]string{{"--project", m3b14cProject}, {"--region", "us-central1"}, {"--provider", r.prov}, {"--cost-limit", "50"}, {"--new-project"}} {
		_, stderr, code := r.atPrompt(t, "y\n", flag...)
		if want := fmt.Sprintf(msgInstallKeepsValues, strings.TrimPrefix(flag[0], "--"), "atlas", "atlas"); code != 2 || !strings.Contains(stderr, want) || strings.Contains(stderr, msgAskPlanning) {
			t.Errorf("%s: exit %d:\n%s\nwant %q", flag[0], code, printable(stderr), want)
		}
	}
	if r.fp.created != nil {
		t.Error("a cluster was made")
	}
}

// A release gives up an install whose hand-off stopped, which it finishes on
// this machine once it is agreed to: by the retyped name and under --yes, in
// every place the hand-off can have stopped. A no leaves it as it was. No plan
// of a release shows that, so --plan and --confirm refuse it.
func TestReleaseFinishesAStoppedHandOff(t *testing.T) {
	for _, s := range askStates {
		if !strings.HasPrefix(s.name, "a hand-off") {
			continue
		}
		t.Run(s.name+", --yes", func(t *testing.T) {
			r := s.at(t)
			if stdout, stderr, code := routerInstall(t, r.dir, nil, "release", "atlas", "--yes"); code != 0 || !strings.Contains(stdout, r.e.p.Draw.Pool) {
				t.Fatalf("release exited %d, or printed no block for the setup:\n%s", code, printable(stderr))
			}
			if exists, _ := r.dir.InstanceExists("atlas"); exists {
				t.Error("the instance is still recorded")
			}
			pendingGone(t, r.dir, "atlas")
		})
		t.Run(s.name+", unchanged", func(t *testing.T) {
			r := s.at(t)
			before := treeOf(t, r.dir.Path())
			setInteractive(t, true)
			if _, stderr, code := routerInstall(t, r.dir, strings.NewReader("no\n"), "release", "atlas"); code != 0 || !strings.Contains(stderr, "Aborted.") {
				t.Errorf("release answered with another name exited %d:\n%s", code, printable(stderr))
			}
			setInteractive(t, false)
			for _, flags := range [][]string{{"--plan"}, {"--confirm", "sha256:" + strings.Repeat("0", 64)}} {
				stdout, _, code := routerInstall(t, r.dir, nil, append([]string{"-o", "json", "release", "atlas"}, flags...)...)
				if kind, message := envelopeOf(t, stdout); code != 1 || kind != kindInstallState || message != fmt.Sprintf(msgHandOffPlanned, "atlas", "atlas") {
					t.Errorf("release %s exited %d, %s: %s", flags[0], code, kind, message)
				}
			}
			sameTree(t, "a release that was not agreed to", before, treeOf(t, r.dir.Path()))
			r.writerIdle(t, "a release that was not agreed to")
			if r.fp.deleteCalls != 0 {
				t.Error("a cluster's delete was asked for")
			}
		})
	}
}

// A hand-off that release cannot finish on this machine is left as it is, and
// nothing is deleted: with keys both in the entry and in the instance, neither
// is moved over the other, and the refusal says so.
func TestReleaseStopsWhereTheHandOffCannotFinish(t *testing.T) {
	r := newPlanRig(t)
	r.stop(t, "recorded")
	if err := os.Mkdir(filepath.Join(r.dir.InstancePath("atlas"), "identity"), 0o700); err != nil {
		t.Fatal("the instance's identity/ could not be made")
	}
	before := treeOf(t, r.dir.Path())
	stdout, stderr, code := routerInstall(t, r.dir, nil, "release", "atlas", "--yes")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "instances/atlas/identity is there already, and the entry's keys are not moved over it") {
		t.Errorf("release exited %d, with %d bytes on stdout:\n%s", code, len(stdout), printable(stderr))
	}
	sameTree(t, "a release that could not finish the hand-off", before, treeOf(t, r.dir.Path()))
	r.writerIdle(t, "a release that could not finish the hand-off")
	if r.fp.deleteCalls != 0 {
		t.Error("a cluster's delete was asked for")
	}
}
