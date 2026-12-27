package cli

import (
	"bytes"
	"errors"
	"flag"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/kernel"
)

// The commands of `farcast publish` need an instance with a public side, which
// the fixture of writeCommands and planCommands does not have. So they have
// their own table here, and the tests below hold them to what the tests over
// those two tables hold every other command to.

// publishPlan is one plan of a publish command.
type publishPlan struct {
	name, shape string
	args, flags []string
	rig         func(t *testing.T) *publishRig
	cmd         func(t *testing.T, r *publishRig, flags ...string) Command
}

func (p publishPlan) String() string { return p.name + "/" + p.shape }

func publishPlans() []publishPlan {
	add := func(t *testing.T, r *publishRig, flags ...string) Command { return r.adder(t, flags...) }
	rm := func(t *testing.T, r *publishRig, flags ...string) Command { return r.remover(t, flags...) }
	budget := func(t *testing.T, r *publishRig, flags ...string) Command { return r.budget(t, flags...) }
	rekey := func(t *testing.T, r *publishRig, flags ...string) Command { return r.rekeyer(t, flags...) }
	one := func(t *testing.T) *publishRig { return opened(t) }
	two := func(t *testing.T) *publishRig {
		r := newPublishRig(t)
		r.site(t, webAt(t, pubHost, "web"), webAt(t, otherHost, "api"))
		return r
	}
	damaged := func(t *testing.T) *publishRig {
		r := two(t)
		r.configMap(routes.ConfigMapName, routes.Key, strings.Replace(r.value(t, routes.ConfigMapName, routes.Key), `"rekey"`, `"more": 1, "rekey"`, 1))
		return r
	}
	other := []string{writeName, "https://" + otherHost}
	return []publishPlan{
		{"publish add", "the first site", addArgs, addFlags, func(t *testing.T) *publishRig { return newPublishRig(t).reserved(t) }, add},
		{"publish add", "a second hostname", other, []string{"--app", pubAppAt}, one, add},
		{"publish rm", "one of two", rmArgs, nil, two, rm},
		{"publish rm", "the last one", rmArgs, nil, one, rm},
		{"publish rm", "everything", []string{writeName}, []string{"--everything"}, two, rm},
		{"publish rm", "everything, with a damaged record", []string{writeName}, []string{"--everything"}, damaged, rm},
		{"publish budget", "an open site", []string{writeName, "20"}, []string{"--mbps", "50"}, one, budget},
		{"publish budget", "a closed site", []string{writeName, "20"}, nil, func(t *testing.T) *publishRig {
			return closedSite(t, kernel.StopReasonPublicBudget, false)
		}, budget},
		{"publish rekey", "the certificates", []string{writeName}, nil, one, rekey},
		{"publish rekey", "the account", []string{writeName}, []string{"--account"}, one, rekey},
	}
}

// publishWriters are the names of those commands. It fails the test for one that
// is not what the table says: a command of farcast's router with plans that
// writes to a cluster, and that no other table holds.
func publishWriters(t *testing.T) []string {
	t.Helper()
	planned, writers := consentCommands(t), productionWriters(t)
	var names []string
	for _, p := range publishPlans() {
		if slices.Contains(names, p.name) {
			continue
		}
		names = append(names, p.name)
		if real, ok := planned[p.name]; !ok || reflect.TypeOf(real) != reflect.TypeOf(p.cmd(t, &publishRig{})) {
			t.Errorf("publishPlans' %s is a %T in farcast's router", p.name, real)
		}
		if writers[p.name] == "" {
			t.Errorf("publishPlans' %s writes to no cluster", p.name)
		}
		if slices.ContainsFunc(writeCommands(), func(wc writeCommand) bool { return wc.name == p.name }) {
			t.Errorf("%s is in writeCommands too", p.name)
		}
	}
	return names
}

// publishDataFlags are the flags that no plan binds: --plan and --confirm refuse
// them.
var publishDataFlags = map[string][]string{"publish add": {"address-line", "setup-only"}}

// Every plan is the same each time, in either form and at a terminal, where
// nothing is asked. It binds every flag that changes what the command does,
// shows every value that it binds, and ends with the line that confirms it. It
// reads as the instance's reader, and writes nothing, here or there.
func TestPublishPlansKeepEveryPlansRules(t *testing.T) {
	for _, p := range publishPlans() {
		t.Run(p.String(), func(t *testing.T) {
			r := p.rig(t)
			before, asked := treeOf(t, r.dir.Path()), len(r.s.Requests())
			show := func(mode output.Mode, lines []string) string {
				t.Helper()
				got := r.run(t, mode, p.cmd(t, r, append(slices.Clone(p.flags), "--plan")...), p.args, lines)
				if got.err != nil || got.stderr != "" {
					t.Fatalf("%v\n%s", got.err, got.stderr)
				}
				return got.stdout
			}
			doc := printedDocument(t, []byte(show(output.ModeJSON, nil)))
			b := decodedBound(t, doc)
			if again := printedDocument(t, []byte(show(output.ModeJSON, []string{}))); !bytes.Equal(again.Bound, doc.Bound) || again.Digest != doc.Digest || plan.DigestOf(doc.Bound) != doc.Digest {
				t.Error("planned again at a terminal, it is another plan")
			}
			if b.Command != p.name || b.Instance != writeName || b.ClusterIdentity != "reader" || len(b.Blocked) > 0 {
				t.Errorf("the plan is %+v", b)
			}

			c := p.cmd(t, r, p.flags...)
			want := slices.DeleteFunc(behaviourFlags(c), func(f string) bool { return slices.Contains(publishDataFlags[p.name], f) })
			var got []string
			for _, o := range b.Options {
				got = append(got, o.Flag)
			}
			if slices.Sort(got); !slices.Equal(got, want) {
				t.Errorf("it binds the options %q; the command's flags are %q", got, want)
			}
			for i, f := range p.flags {
				if name, ok := strings.CutPrefix(f, "--"); ok && !slices.ContainsFunc(b.Options, func(o plan.Option) bool {
					return o.Flag == name && (o.Value == "true" || i+1 < len(p.flags) && strings.HasPrefix(o.Value, p.flags[i+1]))
				}) {
					t.Errorf("it does not bind the value of %s: %v", f, b.Options)
				}
			}

			text := show(output.ModeHuman, []string{})
			if digestLine(t, text) != doc.Digest {
				t.Error("the text has another digest")
			}
			if words := shellWords(t, confirmLineOf(text)); len(words) == 0 || words[len(words)-1] != doc.Digest {
				t.Error("the text does not end with the line that confirms it")
			}
			for i, f := range b.Facts {
				for _, want := range renderedValues(reflect.ValueOf(f), "") {
					if !strings.Contains(text, want) {
						t.Errorf("fact %d (%s) binds a value that the text does not show: %s", i, f.FactType(), want)
					}
				}
			}
			for _, q := range r.s.Requests()[asked:] {
				if q.As != "reader" || isWrite(q) {
					t.Errorf("a plan sent %s %s as %q", q.Method, q.Path, q.As)
				}
			}
			sameTree(t, p.String()+" --plan", before, treeOf(t, r.dir.Path()))
		})
	}
}

// Every command does the writes that its plan names, in that order.
func TestPublishCommandsWriteWhatTheirPlansSay(t *testing.T) {
	for _, p := range publishPlans() {
		t.Run(p.String(), func(t *testing.T) {
			r := p.rig(t)
			shown := r.run(t, output.ModeJSON, p.cmd(t, r, append(slices.Clone(p.flags), "--plan")...), p.args, nil)
			doc := printedDocument(t, []byte(shown.stdout))
			got := r.run(t, output.ModeJSON, p.cmd(t, r, append(slices.Clone(p.flags), "--confirm", doc.Digest)...), p.args, nil)
			if got.err != nil {
				t.Fatalf("%v\n%s", got.err, got.stderr)
			}
			// Whether an object is there already is not always known before the
			// writer looks, so only the paths are compared.
			paths := func(writes []string) (out []string) {
				for _, w := range writes {
					_, path, _ := strings.Cut(w, " ")
					out = append(out, path)
				}
				return out
			}
			want, sent := paths(plannedWrites(t, decodedBound(t, doc).Facts)), paths(r.written())
			if !slices.Equal(want, sent) {
				t.Errorf("the plan names\n%s\nand the command sent\n%s", strings.Join(want, "\n"), strings.Join(sent, "\n"))
			}
		})
	}
}

// One line gives one answer, a digest is a digest, and nothing is read before
// that is clear. --yes is refused, but by rm. With no terminal and no answer the
// refusal names the plan.
func TestPublishCommandsTakeOneAnswer(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range publishPlans() {
		if seen[p.name] {
			continue
		}
		seen[p.name] = true
		t.Run(p.name, func(t *testing.T) {
			r := newPublishRig(t)
			refused := func(says string, flags ...string) {
				t.Helper()
				asked := len(r.s.Requests())
				got := r.run(t, output.ModeJSON, p.cmd(t, r, append(slices.Clone(p.flags), flags...)...), p.args, nil)
				var usage *usageError
				if !errors.As(got.err, &usage) || !strings.Contains(got.err.Error(), says) || got.stdout != "" || len(r.s.Requests()) != asked {
					t.Errorf("%q ended with %v, and it printed %q", flags, got.err, got.stdout)
				}
			}
			for _, yes := range []string{"--yes", "-y"} {
				for _, answers := range severalAnswers(yes) {
					refused(msgConsentExclusive, answers...)
				}
			}
			for _, digest := range []string{"", "sha256:", strings.ToUpper(sampleDigest), sampleDigest[:len(sampleDigest)-1]} {
				refused(msgConsentMalformed, "--confirm", digest)
			}
			refused(consentSuffix)
			if p.name != "publish rm" {
				refused("cannot be run with --yes", "--yes")
			}
			fs := flag.NewFlagSet(p.name, flag.ContinueOnError)
			c := p.cmd(t, r)
			c.SetFlags(fs)
			line, _, _ := strings.Cut(c.Usage(), "\n\n")
			if !strings.Contains(line, "[--plan | --confirm <digest>]") {
				t.Errorf("the usage line does not show --plan and --confirm:\n%s", line)
			}
			if strings.Contains(line, "--yes") != (p.name == "publish rm") {
				t.Errorf("the usage line is wrong about --yes:\n%s", line)
			}
		})
	}
}

// A plan that was made for one instance, or before something changed, confirms
// nothing.
func TestPublishConfirmsOnlyItsOwnPlan(t *testing.T) {
	for _, p := range publishPlans() {
		t.Run(p.String(), func(t *testing.T) {
			r := p.rig(t)
			got := r.run(t, output.ModeJSON, p.cmd(t, r, append(slices.Clone(p.flags), "--confirm", sampleDigest)...), p.args, nil)
			if kindOf(classified(got.err)) != kindPlanChanged || len(r.written()) > 0 || slices.ContainsFunc(r.s.Requests()[r.mark:], func(q kubetest.Request) bool { return q.As == "writer" }) {
				t.Errorf("another plan's digest ended with %v, and it wrote %v", got.err, r.written())
			}
		})
	}
}
