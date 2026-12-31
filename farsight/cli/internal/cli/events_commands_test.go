package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/fatline"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/fatline/tunnel"
	"github.com/sofmon/farcast/planck"
)

// The events of connect, reader grant and kernel deploy (the wizard's step
// W5, docs/design/install-wizard-design.md §5.8), each a whole run through
// the router of the command wired to its own tests' fakes.

// eventsAt is when these runs begin. connect's and kernel deploy's clock
// stands there; reader grant's moves by its waits.
var eventsAt = time.Date(2026, 12, 24, 21, 0, 0, 0, time.UTC)

// errEventCause is every injected failure, whose words no line may hold.
var errEventCause = errors.New("test: a cause in words, naming proj-secret")

// routeTo makes the router run cmd's commands in place of farcast's own of
// that name: a subcommand of the group named of, or a command where of is "".
func routeTo(t *testing.T, of string, cmd func() Command) {
	t.Helper()
	prev := routerRegistry
	routerRegistry = func() *Registry {
		reg, c := defaultRegistry(), cmd()
		in := reg
		if of != "" {
			g, _ := reg.Lookup(of)
			in = g.(*group).subs
		}
		if _, ok := in.byName[c.Name()]; !ok {
			t.Fatalf("farcast has no %s %s", of, c.Name())
		}
		in.byName[c.Name()] = c
		return reg
	}
	t.Cleanup(func() { routerRegistry = prev })
}

// handTicks takes the place of the beats' ticker. A call of what it returns
// is 15 seconds gone in the work under way: the beat has said its wait, or
// says it before it can be stopped, when the work goes on.
func handTicks(t *testing.T) (tick func()) {
	t.Helper()
	ticks, prev := make(chan time.Time), eventTicks
	eventTicks = func(every time.Duration) (<-chan time.Time, func()) {
		if every != 15*time.Second {
			t.Errorf("a beat each %s; want 15s", every)
		}
		return ticks, func() {}
	}
	t.Cleanup(func() { eventTicks = prev })
	return func() {
		select {
		case ticks <- time.Time{}:
		case <-time.After(20 * time.Second):
			t.Error("15 seconds of work, and no beat")
		}
	}
}

// slowCluster is a writer whose waits take one tick each.
type slowCluster struct {
	*fakeCluster
	tick func()
}

func (c slowCluster) RolloutStatus(ctx context.Context, namespace, name string, timeout time.Duration) error {
	c.tick()
	return c.fakeCluster.RolloutStatus(ctx, namespace, name, timeout)
}

func (c slowCluster) WaitExternalIP(ctx context.Context, namespace, name string, timeout time.Duration) (string, error) {
	c.tick()
	return c.fakeCluster.WaitExternalIP(ctx, namespace, name, timeout)
}

// slowBuilder is a builder whose pushes take one tick each, and which says
// what the real one does where it is given somewhere to say it.
type slowBuilder struct {
	*fakeBuilder
	tick func()
	say  func(string)
	// refuse, when set, is the component whose push fails.
	refuse string
}

func (b slowBuilder) PushEmbedded(ctx context.Context, opts image.EmbeddedOptions, user, pass string) (image.Pushed, error) {
	b.tick()
	if b.say != nil {
		b.say("pushing " + opts.Ref)
	}
	if b.refuse != "" && strings.Contains(opts.Ref, "system/"+b.refuse) {
		return image.Pushed{}, errEventCause
	}
	return b.fakeBuilder.PushEmbedded(ctx, opts, user, pass)
}

// eventsRig is one of the three commands as the router runs it, and its
// config directory.
type eventsRig struct {
	dir  config.Dir
	line []string
}

// plan is the rig's plan's digest. A plan is no work, so it says nothing.
func (r eventsRig) plan(t *testing.T) string {
	t.Helper()
	stdout, stderr, code := eventsRun(r.dir, noRead{t}, append(slices.Clone(r.line), "--plan")...)
	if code != 0 || stderr != "" {
		t.Fatalf("--plan: exit %d, said %q, printed %s", code, printable(stderr), printable(stdout))
	}
	return printedDocument(t, []byte(stdout)).Digest
}

// confirm plans the rig's command and does that plan, under --events or
// without it.
func (r eventsRig) confirm(t *testing.T, events bool) (stdout, stderr string, code int) {
	t.Helper()
	return r.run(t, events, "--confirm", r.plan(t))
}

func (r eventsRig) run(t *testing.T, events bool, flags ...string) (stdout, stderr string, code int) {
	t.Helper()
	args := append(slices.Clone(r.line), flags...)
	if events {
		return eventsRun(r.dir, noRead{t}, args...)
	}
	return routerRun(t, r.dir, append([]string{"-o", "json"}, args...)...)
}

// noTick is a fake's tick in a run without --events, which has no beat.
func noTick() {}

// connectEvents is a first connect: neither image is in the registry, and
// the carrier answers its third dial. edit changes the rig, or the command.
func connectEvents(t *testing.T, tick func(), edit func(r *deployRig, c *connectCommand), record ...rigEdit) eventsRig {
	t.Helper()
	setRouterNow(t, eventsAt)
	r := newConnectRig(t, record...)
	r.fb.resolveFn = notFoundForTags
	routeTo(t, "", func() Command {
		c := r.cmd().(*connectCommand)
		c.newBuilder = func(say func(string)) imageBuilder { return slowBuilder{fakeBuilder: r.fb, tick: tick, say: say} }
		open := c.newCluster
		c.newCluster = func(ref clusterRef) (clusterApplier, error) {
			if _, err := open(ref); err != nil {
				return nil, err
			}
			return slowCluster{fakeCluster: r.fc, tick: tick}, nil
		}
		dials := 0
		c.dial = func(context.Context, string, tunnel.ClientIdentity) (tunnelConn, error) {
			if dials++; dials < 3 {
				return nil, errEventCause
			}
			return &fakeConn{st: fatline.ConnStatus{Connected: true}}, nil
		}
		c.after = func(time.Duration) <-chan time.Time {
			gone := make(chan time.Time)
			close(gone)
			return gone
		}
		if edit != nil {
			edit(r, c)
		}
		return c
	})
	return eventsRig{dir: r.dir, line: []string{"connect", prodName}}
}

// grantEvents is a first reader grant, whose reader is refused the cluster
// twice and the registry once while IAM propagates. The router's clock is
// the command's.
func grantEvents(t *testing.T, edit func(r *m3b11cGrantRig), opts ...kubetest.Option) eventsRig {
	t.Helper()
	r := newM3b11cGrantRig(t, false, nil, opts...)
	r.clock.now = eventsAt
	prev := routerNow
	routerNow = r.clock.Now
	t.Cleanup(func() { routerNow = prev })
	for range 2 {
		r.s.Fail("GET", "/api/v1/namespaces", 403, kube.Status{})
	}
	r.fp.readable = []error{fmt.Errorf("%w: %w", errEventCause, planck.ErrRegistryRefused)}
	if edit != nil {
		edit(r)
	}
	routeTo(t, "reader", func() Command {
		c := *r.cmd
		return &c
	})
	return eventsRig{dir: r.dir, line: []string{"reader", "grant", grantName}}
}

// kernelEvents is a kernel deploy whose image is not in the registry.
func kernelEvents(t *testing.T, tick func(), edit func(r *kernelRig, c *kernelDeployCommand)) eventsRig {
	t.Helper()
	setRouterNow(t, eventsAt)
	r := newKernelRig(t, nil)
	routeTo(t, "kernel", func() Command {
		c := r.cmd(t)
		c.deployer.newBuilder = func(say func(string)) imageBuilder {
			return slowBuilder{fakeBuilder: r.fb, tick: tick, say: say}
		}
		c.deployer.newCluster = func(clusterRef) (clusterApplier, error) {
			return slowCluster{fakeCluster: r.fc, tick: tick}, nil
		}
		if edit != nil {
			edit(r, c)
		}
		return c
	})
	return eventsRig{dir: r.dir, line: []string{"kernel", "deploy", writeName}}
}

// told is lines in short: "<phase>[ <part>] <state>", with a wait's try and
// seconds where it has them, and "! <code>" for a warning.
func told(lines []eventLine) []string {
	var out []string
	for _, l := range lines {
		if l.Kind == "warning" {
			out = append(out, "! "+l.Code)
			continue
		}
		s := l.Phase
		if l.Part != "" {
			s += " " + l.Part
		}
		s += " " + l.State
		if l.Attempt != 0 || l.RetryInS != 0 {
			s += fmt.Sprintf(" %d %d", l.Attempt, l.RetryInS)
		}
		out = append(out, s)
	}
	return out
}

// eventWords are the phases, states, parts and codes these commands may say.
var eventWords = map[string][]string{
	"connect":       {phasePlanCheck, phaseMint, phaseRegistry, phasePush, phaseDeploy, phaseRolloutWait, phaseLBWait, phaseWarmUp},
	"reader grant":  {phasePlanCheck, phaseDeploy, phaseClusterRead, phaseReadOnly, phaseGrant, phaseProbe},
	"kernel deploy": {phasePlanCheck, phaseRegistry, phasePush, phaseDeploy, phaseRolloutWait},
	"release":       {phasePlanCheck, phaseHandOff, phaseClusterDelete, phaseRegistryDelete, phaseBucketDelete, phaseLocalErase},
}

// onlyEventWords holds a run's lines to the contract's own words, so none
// has room for a project, an account, a path or an error's text, and then
// looks for each of those in what was written.
func onlyEventWords(t *testing.T, command, stderr string) []eventLine {
	t.Helper()
	lines := eventLines(t, stderr)
	for _, l := range lines {
		event := l.Kind == "event" && slices.Contains(eventWords[command], l.Phase) &&
			slices.Contains([]string{eventBegin, eventWait, eventEnd}, l.State) &&
			slices.Contains([]string{"", partFatLine, partShrike, partTechnoCore}, l.Part) && l.Code == ""
		warning := l.Kind == "warning" && slices.Contains([]string{warnOther, warnNotRecorded, warnRolloutUnfinished}, l.Code) &&
			l.Phase+l.State+l.Part == ""
		if l.Command != command || (!event && !warning) || l.Instance+l.Role+l.Entry+l.Left != "" {
			t.Errorf("a line of %s says %+v", command, l)
		}
		if l.State != eventWait && (l.Attempt != 0 || l.RetryInS != 0 || l.Until != nil) {
			t.Errorf("a %s of %s says what only a wait does: %+v", l.State, l.Phase, l)
		}
	}
	quotesNoneOf(t, command+"'s stderr", stderr, []string{
		"proj-", strconv.FormatInt(fixtureProjectNumber, 10), "@", "serviceaccount", "docker.pkg.dev", "farcast-", "gs://",
		m3b11cBucket, "sha256", "203.0.113.1", "192.0.2.10", "127.0.0.1", "gke.goog", "8443", "test:", "refused", "Forbidden",
		prodName + `"`, writeName, "Warning", "IAM",
	})
	return lines
}

// What each command says of a run that ends well, as the app is given it.
func TestCommandEventsVectors(t *testing.T) {
	for _, row := range []struct {
		vector, command string
		rig             func(t *testing.T, tick func()) eventsRig
		want            []string
	}{
		{"connect", "connect", func(t *testing.T, tick func()) eventsRig { return connectEvents(t, tick, nil) }, []string{
			"plan.check begin", "plan.check end", "mint begin", "mint end", "registry begin", "registry end",
			"push fatline begin", "push fatline wait", "push fatline end", "push shrike begin", "push shrike wait", "push shrike end",
			"deploy fatline begin", "deploy fatline end",
			"rollout.wait fatline begin", "rollout.wait fatline wait", "rollout.wait fatline end",
			"lb.wait begin", "lb.wait wait", "lb.wait end",
			"warm_up begin", "warm_up wait 1 10", "warm_up wait 2 10", "warm_up end"}},
		{"reader_grant", "reader grant", func(t *testing.T, _ func()) eventsRig { return grantEvents(t, nil) }, []string{
			"plan.check begin", "plan.check end", "deploy begin", "deploy end",
			"cluster_read.wait begin", "cluster_read.wait wait 1 5", "cluster_read.wait wait 2 10", "cluster_read.wait end",
			"read_only.check begin", "read_only.check end", "grant begin", "grant end",
			"probe.wait begin", "probe.wait wait 1 5", "probe.wait end"}},
		{"kernel_deploy", "kernel deploy", func(t *testing.T, tick func()) eventsRig { return kernelEvents(t, tick, nil) }, []string{
			"plan.check begin", "plan.check end", "registry begin", "registry end",
			"push technocore begin", "push technocore wait", "push technocore end", "deploy technocore begin", "deploy technocore end",
			"rollout.wait technocore begin", "rollout.wait technocore wait", "rollout.wait technocore end"}},
	} {
		t.Run(row.vector, func(t *testing.T) {
			stdout, stderr, code := row.rig(t, handTicks(t)).confirm(t, true)
			if code != 0 {
				t.Fatalf("exit %d: %s\n%s", code, printable(stdout), printable(stderr))
			}
			if got := told(onlyEventWords(t, row.command, stderr)); !slices.Equal(got, row.want) {
				t.Errorf("said\n%q\nwant\n%q", got, row.want)
			}
			checkEventsVector(t, row.vector, stderr)

			// The same run without the flag prints the same document.
			plain, _, code := row.rig(t, noTick).confirm(t, false)
			if code != 0 || plain != stdout {
				t.Errorf("without --events: exit %d, stdout\n%s\nwith it\n%s", code, printable(plain), printable(stdout))
			}
		})
	}
}

// A wait's until is when farcast gives up: the bound of the wait it is of.
func TestCommandEventsUntil(t *testing.T) {
	until := func(t *testing.T, stderr string) map[string]time.Duration {
		out := map[string]time.Duration{}
		for _, l := range eventLines(t, stderr) {
			if l.State != eventWait {
				continue
			}
			var d time.Duration
			if l.Until != nil {
				d = time.Time(*l.Until).Sub(eventsAt)
			}
			if was, ok := out[l.Phase]; ok && was != d {
				t.Errorf("%s ends at %s and at %s", l.Phase, was, d)
			}
			out[l.Phase] = d
		}
		return out
	}
	_, stderr, _ := connectEvents(t, handTicks(t), nil).confirm(t, true)
	want := map[string]time.Duration{phasePush: 0, phaseRolloutWait: fatlineRolloutTimeout, phaseLBWait: carrierAddressTimeout, phaseWarmUp: carrierWarmup}
	if got := until(t, stderr); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("connect's waits end after %v; want %v", got, want)
	}
	// The probes begin once the cluster's two waits, 15 seconds, are over.
	_, stderr, _ = grantEvents(t, nil).confirm(t, true)
	want = map[string]time.Duration{phaseClusterRead: readerPropagation, phaseProbe: 15*time.Second + readerPropagation}
	if got := until(t, stderr); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("reader grant's waits end after %v; want %v", got, want)
	}
}

// A phase whose work failed has no end, nothing comes after it, and stdout's
// envelope is what it is without --events.
func TestCommandEventsAtAFailure(t *testing.T) {
	always := func(context.Context, string, tunnel.ClientIdentity) (tunnelConn, error) { return nil, errEventCause }
	connect := func(edit func(r *deployRig, c *connectCommand)) func(*testing.T, func()) eventsRig {
		return func(t *testing.T, tick func()) eventsRig { return connectEvents(t, tick, edit) }
	}
	grant := func(edit func(r *m3b11cGrantRig), opts ...kubetest.Option) func(*testing.T, func()) eventsRig {
		return func(t *testing.T, _ func()) eventsRig { return grantEvents(t, edit, opts...) }
	}
	kernel := func(edit func(r *kernelRig, c *kernelDeployCommand)) func(*testing.T, func()) eventsRig {
		return func(t *testing.T, tick func()) eventsRig { return kernelEvents(t, tick, edit) }
	}
	for _, row := range []struct {
		command, phase, part string
		rig                  func(t *testing.T, tick func()) eventsRig
	}{
		{"connect", phasePlanCheck, "", connect(nil)},
		{"connect", phaseMint, "", connect(func(r *deployRig, _ *connectCommand) {
			r.onWriter = func() {
				mat, err := identity.Mint(prodName)
				if err == nil {
					err = r.dir.SaveInstanceMTLS(prodName, toConfigMTLS(mat))
				}
				if err != nil {
					t.Error("the material did not appear")
				}
			}
		})},
		{"connect", phaseRegistry, "", connect(func(r *deployRig, _ *connectCommand) { r.fp.ensureErr = errEventCause })},
		{"connect", phasePush, partFatLine, connect(func(r *deployRig, _ *connectCommand) { r.fb.pushErr = errEventCause })},
		{"connect", phasePush, partShrike, connect(func(_ *deployRig, c *connectCommand) {
			open := c.newBuilder
			c.newBuilder = func(say func(string)) imageBuilder {
				b := open(say).(slowBuilder)
				b.refuse = "shrike"
				return b
			}
		})},
		{"connect", phaseDeploy, partFatLine, connect(func(r *deployRig, _ *connectCommand) { r.fc.applyErr = errEventCause })},
		{"connect", phaseRolloutWait, partFatLine, connect(func(r *deployRig, _ *connectCommand) { r.fc.rolloutErr = errEventCause })},
		{"connect", phaseLBWait, "", connect(func(r *deployRig, _ *connectCommand) { r.fc.ipErr = errEventCause })},
		{"connect", phaseWarmUp, "", connect(func(_ *deployRig, c *connectCommand) { c.dial, c.warmupWindow = always, time.Millisecond })},
		{"reader grant", phasePlanCheck, "", grant(nil)},
		{"reader grant", phaseDeploy, "", grant(func(r *m3b11cGrantRig) { r.applier.applyErr = errEventCause })},
		{"reader grant", phaseClusterRead, "", grant(func(r *m3b11cGrantRig) {
			for range 20 {
				r.s.Fail("GET", "/api/v1/namespaces", 403, kube.Status{})
			}
		})},
		{"reader grant", phaseReadOnly, "", grant(nil, kubetest.WithAccess(func(_ string, a kube.ResourceAttributes) bool { return a.Resource == "secrets" }))},
		{"reader grant", phaseGrant, "", grant(func(r *m3b11cGrantRig) { r.fp.roleGrantErr, r.bg.memberErr = errEventCause, errEventCause })},
		{"reader grant", phaseProbe, "", grant(func(r *m3b11cGrantRig) { r.fp.readable = append(r.fp.readable, errEventCause) })},
		{"kernel deploy", phasePlanCheck, "", kernel(nil)},
		{"kernel deploy", phaseRegistry, "", kernel(func(r *kernelRig, _ *kernelDeployCommand) { r.fp.ensureErr = errEventCause })},
		{"kernel deploy", phasePush, partTechnoCore, kernel(func(r *kernelRig, _ *kernelDeployCommand) { r.fb.pushErr = errEventCause })},
		{"kernel deploy", phaseDeploy, partTechnoCore, kernel(func(r *kernelRig, _ *kernelDeployCommand) { r.fc.applyErr = errEventCause })},
	} {
		t.Run(strings.TrimSpace(row.command+" "+row.phase+" "+row.part), func(t *testing.T) {
			run := func(events bool, tick func()) (string, string, int) {
				r := row.rig(t, tick)
				if row.phase == phasePlanCheck { // the plan is another than the one confirmed
					return r.run(t, events, "--confirm", sampleDigest)
				}
				return r.confirm(t, events)
			}
			stdout, stderr, code := run(true, handTicks(t))
			lines := onlyEventWords(t, row.command, stderr)
			begun := slices.IndexFunc(lines, func(l eventLine) bool {
				return l.Phase == row.phase && l.Part == row.part && l.State == eventBegin
			})
			if code != 1 || !strings.HasPrefix(stdout, `{"error":`) || begun < 0 {
				t.Fatalf("exit %d, printed %s, said\n%q", code, printable(stdout), told(lines))
			}
			for _, l := range lines[begun+1:] {
				if l.Phase != row.phase || l.State != eventWait {
					t.Errorf("after the phase that failed it said %+v", l)
				}
			}
			open := map[string]bool{}
			for _, l := range lines[:begun] {
				open[l.Phase+l.Part] = l.State != eventEnd
			}
			for phase, still := range open {
				if still {
					t.Errorf("%s did not fail and has no end", phase)
				}
			}
			// Two rigs' plans differ by what each drew, so a digest is not
			// compared.
			if plain, _, plainCode := run(false, noTick); plainCode != code || printable(plain) != printable(stdout) {
				t.Errorf("without --events: exit %d, stdout\n%s\nwith it\n%s", plainCode, printable(plain), printable(stdout))
			}
		})
	}
}

// failRecord makes the instance's record one that cannot be saved over
// (breakRecord). The function it returns puts it back, once.
func failRecord(t *testing.T, dir config.Dir, name string) (mend func()) {
	t.Helper()
	path := filepath.Join(dir.InstancePath(name), "metadata.yaml")
	was, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	breakRecord(t, dir, name)
	return func() {
		if was == nil {
			return
		}
		if err := os.WriteFile(path, was, 0o600); err != nil {
			t.Error(err)
		}
		was = nil
	}
}

// What farcast goes on past is a code in the text's place: connect's record
// that was not written after its deploy, and a kernel not yet ready.
func TestCommandEventsWarnings(t *testing.T) {
	t.Run("not_recorded", func(t *testing.T) {
		tick := handTicks(t)
		mend := func() {}
		r := connectEvents(t, func() { mend(); tick() }, func(r *deployRig, _ *connectCommand) {
			r.fc.onApply = func() { mend = failRecord(t, r.dir, prodName) }
		})
		stdout, stderr, code := r.confirm(t, true)
		got := told(onlyEventWords(t, "connect", stderr))
		at := slices.Index(got, "! "+warnNotRecorded)
		if code != 0 || at < 1 || got[at-1] != "deploy fatline end" || got[at+1] != "rollout.wait fatline begin" {
			t.Errorf("exit %d, printed %s, said\n%q", code, printable(stdout), got)
		}
	})
	t.Run("rollout_unfinished", func(t *testing.T) {
		late := func(r *kernelRig, _ *kernelDeployCommand) { r.fc.rolloutErr = errEventCause }
		stdout, stderr, code := kernelEvents(t, handTicks(t), late).confirm(t, true)
		got := told(onlyEventWords(t, "kernel deploy", stderr))
		want := []string{"rollout.wait technocore begin", "rollout.wait technocore wait", "! " + warnRolloutUnfinished}
		if code != 0 || len(got) < 3 || !slices.Equal(got[len(got)-3:], want) {
			t.Errorf("exit %d, said\n%q\nwant it to end with\n%q", code, got, want)
		}
		plain, words, code := kernelEvents(t, noTick, late).confirm(t, false)
		if code != 0 || plain != stdout || !strings.Contains(words, "Warning: the kernel did not report ready in time: ") {
			t.Errorf("without --events: exit %d, stderr %q, stdout\n%s\nwith it\n%s", code, printable(words), printable(plain), printable(stdout))
		}
	})
}

// A text that reaches stderr's place in these commands, the API server's
// warnings and that of a version tag which holds another image, is told of
// once, as "other", and never in its words.
func TestCommandEventsPassNoTextOn(t *testing.T) {
	served := func(ref clusterRef) {
		for range 2 {
			fprintf(ref.Warn, "Warning (cluster): test: the words of an API server\n")
		}
	}
	others := func(t *testing.T, command string, r eventsRig) {
		t.Helper()
		stdout, stderr, code := r.confirm(t, true)
		got := told(onlyEventWords(t, command, stderr))
		if n := len(got) - len(slices.DeleteFunc(slices.Clone(got), func(s string) bool { return s == "! "+warnOther })); code != 0 || n != 1 {
			t.Errorf("exit %d, printed %s, told %d times of a foreign text:\n%q", code, printable(stdout), n, got)
		}
	}
	t.Run("connect", func(t *testing.T) {
		others(t, "connect", connectEvents(t, handTicks(t), func(_ *deployRig, c *connectCommand) {
			open := c.newCluster
			c.newCluster = func(ref clusterRef) (clusterApplier, error) {
				served(ref)
				return open(ref)
			}
		}))
	})
	t.Run("connect, a foreign tag", func(t *testing.T) {
		// The plan may not read the registry, so the writer meets the tag.
		unread := recorded(func(m *config.InstanceMetadata) { m.Reader.Repository = "" })
		foreign := func(r *deployRig, _ *connectCommand) { r.fb.resolveFn = foreignForTags }
		others(t, "connect", connectEvents(t, handTicks(t), foreign, unread))
		if _, words, _ := connectEvents(t, noTick, foreign, unread).confirm(t, false); strings.Count(words, "it will not be deployed") != 2 {
			t.Errorf("without --events it warns of the two tags in words:\n%s", printable(words))
		}
	})
	t.Run("reader grant", func(t *testing.T) {
		others(t, "reader grant", grantEvents(t, func(r *m3b11cGrantRig) {
			open := r.cmd.newApplier
			r.cmd.newApplier = func(ref clusterRef) (clusterApplier, error) {
				served(ref)
				return open(ref)
			}
		}))
	})
	t.Run("kernel deploy", func(t *testing.T) {
		others(t, "kernel deploy", kernelEvents(t, handTicks(t), func(_ *kernelRig, c *kernelDeployCommand) {
			open := c.deployer.newCluster
			c.deployer.newCluster = func(ref clusterRef) (clusterApplier, error) {
				served(ref)
				return open(ref)
			}
		}))
	})
}

// A run tells of the work it has: a reconnect dials alone, whichever way it
// is answered, and once; --yes makes no plan again; a resume that has its
// material mints none; and an image already in the registry is not pushed.
func TestCommandEventsTellOfTheWorkThereIs(t *testing.T) {
	again := func(t *testing.T, dir config.Dir, meta *config.InstanceMetadata) { reconnected(t, dir, meta) }
	answers := func(_ *deployRig, c *connectCommand) { c.dial = connectedDial() }
	for _, answer := range []string{"--confirm", "--yes", "", "--status"} {
		r := connectEvents(t, noTick, answers, again)
		flags := []string{answer}
		switch answer {
		case "--confirm":
			flags = append(flags, r.plan(t))
		case "":
			flags = nil
		}
		stdout, stderr, code := r.run(t, true, flags...)
		if got := told(onlyEventWords(t, "connect", stderr)); code != 0 || !slices.Equal(got, []string{"warm_up begin", "warm_up end"}) {
			t.Errorf("a reconnect %q: exit %d, printed %s, said %q", answer, code, printable(stdout), got)
		}
	}
	// A carrier that has been up is not waited for.
	if _, stderr, code := connectEvents(t, noTick, nil, again).run(t, true); code != 1 ||
		!slices.Equal(told(onlyEventWords(t, "connect", stderr)), []string{"warm_up begin"}) {
		t.Errorf("a reconnect not answered: exit %d, said\n%s", code, printable(stderr))
	}

	_, stderr, code := connectEvents(t, handTicks(t), answers).run(t, true, "--yes")
	if got := told(onlyEventWords(t, "connect", stderr)); code != 0 || got[0] != "mint begin" {
		t.Errorf("connect --yes: exit %d, said\n%q", code, got)
	}

	has := func(t *testing.T, dir config.Dir, meta *config.InstanceMetadata) {
		withMaterial(t, dir, meta)
		meta.FatLineDeployed = true
	}
	_, stderr, code = connectEvents(t, handTicks(t), func(r *deployRig, c *connectCommand) {
		r.fb.resolveFn = tagOrDigest // both tags hold what this farcast carries
		answers(r, c)
	}, has).confirm(t, true)
	want := []string{"plan.check begin", "plan.check end", "registry begin", "registry end", "deploy fatline begin", "deploy fatline end",
		"rollout.wait fatline begin", "rollout.wait fatline wait", "rollout.wait fatline end", "lb.wait begin", "lb.wait wait", "lb.wait end",
		"warm_up begin", "warm_up end"}
	if got := told(onlyEventWords(t, "connect", stderr)); code != 0 || !slices.Equal(got, want) {
		t.Errorf("a resume: exit %d, said\n%q\nwant\n%q", code, got, want)
	}
}

// redeploy shares connect's steps and has no phases of its own, so it says
// none of them.
func TestRedeployHasNoPhases(t *testing.T) {
	setRouterNow(t, eventsAt)
	r := newRedeployRig(t)
	r.fb.resolveFn = notFoundForTags
	routeTo(t, "", r.cmd)
	stdout, stderr, code := eventsRig{dir: r.dir, line: []string{"redeploy", prodName}}.confirm(t, true)
	if code != 0 || stderr != "" || len(r.fb.embedded) != 2 {
		t.Errorf("exit %d after %d pushes, printed %s, said %q", code, len(r.fb.embedded), printable(stdout), printable(stderr))
	}
}

// Without --events the texts these events stand for are as they were, with
// -v and in words: one line for a carrier that warms up, one for IAM.
func TestCommandTextsWithoutEvents(t *testing.T) {
	const line = "The load balancer has its address but is not forwarding yet; waiting up to 2m0s.\n"
	r := connectEvents(t, noTick, nil)
	if _, words, code := routerRun(t, r.dir, "-v", "connect", prodName, "--yes"); code != 0 || strings.Count(words, line) != 1 {
		t.Errorf("connect: exit %d:\n%s", code, printable(words))
	}
	const iam = "IAM changes typically take 2 minutes, and can take 7 minutes or longer; checking again until "
	g := grantEvents(t, nil)
	if _, words, code := g.confirm(t, false); code != 0 || words != iam+"21:08:00\n"+iam+"21:08:15\n" {
		t.Errorf("reader grant: exit %d:\n%s", code, printable(words))
	}
}

// A run whose events nobody reads any more goes on and records what it made:
// the app went away while the apply was under way, after which FatLine's load
// balancer bills (outliveReader). It is a process of its own, since what
// would end it is a signal of the write to stderr's file.
func TestEventsOutliveTheirReader(t *testing.T) {
	const child = "FARCAST_TEST_EVENTS_CHILD"
	if os.Getenv(child) != "" {
		asked := bufio.NewReader(os.Stdin)
		r := connectEvents(t, noTick, func(r *deployRig, _ *connectCommand) {
			r.fc.onApply = func() {
				fmt.Println("applied")
				_, _ = asked.ReadString('\n')
			}
		})
		digest := r.plan(t)
		args := append([]string{"farcast", "--config", r.dir.Path(), "-o", "json", "--events"}, append(slices.Clone(r.line), "--confirm", digest)...)
		code := run(context.Background(), args, noRead{t}, io.Discard, os.Stderr)
		meta, err := r.dir.LoadInstanceMetadata(prodName)
		if err != nil {
			t.Fatal("the record could not be read")
		}
		fmt.Printf("ended %d recorded %t\n", code, meta.FatLineDeployed && meta.Carrier != nil)
		return
	}
	c := exec.Command(os.Args[0], "-test.run=^TestEventsOutliveTheirReader$")
	c.Env = append(os.Environ(), child+"=1")
	stdin, inErr := c.StdinPipe()
	stdout, outErr := c.StdoutPipe()
	pr, pw, err := os.Pipe()
	if err := errors.Join(inErr, outErr, err); err != nil {
		t.Fatal(err)
	}
	c.Stderr = pw
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()
	var got string
	for lines := bufio.NewScanner(stdout); lines.Scan(); {
		switch line := lines.Text(); {
		case line == "applied":
			_ = pr.Close()
			_, _ = io.WriteString(stdin, "\n")
		case strings.HasPrefix(line, "ended "):
			got = line
		}
	}
	if err := c.Wait(); err != nil || got != "ended 0 recorded true" {
		t.Errorf("a run whose reader went away: %v, %q", err, got)
	}
}

// Between what bills, or opens the gate to it, and its record no line is
// written: a full pipe would hold the run there.
func TestNoEventBeforeTheRecord(t *testing.T) {
	recordedAt := func(t *testing.T, r eventsRig, name, begin string, holds func(*config.InstanceMetadata) bool) {
		t.Helper()
		digest := r.plan(t)
		seen := false
		w := writerFunc(func(p []byte) (int, error) {
			if l := eventLines(t, string(p)); seen {
				meta, err := r.dir.LoadInstanceMetadata(name)
				if err != nil || !holds(meta) {
					t.Errorf("%q was said before the record held the apply", told(l))
				}
				seen = false
			} else if slices.Equal(told(l), []string{begin}) {
				seen = true
			}
			return len(p), nil
		})
		args := append([]string{"farcast", "--config", r.dir.Path(), "-o", "json", "--events"}, append(slices.Clone(r.line), "--confirm", digest)...)
		if code := run(context.Background(), args, noRead{t}, io.Discard, w); code != 0 || seen {
			t.Errorf("exit %d, the deploy's end said: %t", code, !seen)
		}
	}
	t.Run("connect", func(t *testing.T) {
		recordedAt(t, connectEvents(t, handTicks(t), nil), prodName, "deploy fatline begin",
			func(m *config.InstanceMetadata) bool { return m.FatLineDeployed })
	})
	t.Run("kernel deploy", func(t *testing.T) {
		recordedAt(t, kernelEvents(t, handTicks(t), nil), writeName, "deploy technocore begin",
			func(m *config.InstanceMetadata) bool { return m.Kernel != nil && m.Kernel.Applied })
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// brokenBuilder is a builder with a bug, which it shows once beats is closed.
type brokenBuilder struct {
	*fakeBuilder
	beats <-chan struct{}
}

func (b brokenBuilder) PushEmbedded(context.Context, image.EmbeddedOptions, string, string) (image.Pushed, error) {
	<-b.beats
	panic("test: a bug in the push")
}

// A panic ends no phase: the push it came in is left begun. Here it leaves
// the push's beat too, which a real one takes with the process: it is waited
// for until it has its ticker, so that a later test may put another in its
// place.
func TestAPanicEndsNoPhase(t *testing.T) {
	beats, prev := make(chan struct{}), eventTicks
	eventTicks = func(time.Duration) (<-chan time.Time, func()) {
		close(beats)
		return nil, func() {}
	}
	t.Cleanup(func() { eventTicks = prev })
	r := connectEvents(t, noTick, func(r *deployRig, c *connectCommand) {
		c.newBuilder = func(func(string)) imageBuilder { return brokenBuilder{r.fb, beats} }
	})
	args := append([]string{"farcast", "--config", r.dir.Path(), "-o", "json", "--events"}, append(slices.Clone(r.line), "--confirm", r.plan(t))...)
	var errb bytes.Buffer
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the push did not panic")
			}
		}()
		run(context.Background(), args, noRead{t}, io.Discard, &errb)
	}()
	if got := told(eventLines(t, errb.String())); got[len(got)-1] != "push fatline begin" {
		t.Errorf("said %q", got)
	}
}
