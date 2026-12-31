//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/fatline/tunnel"
	"github.com/sofmon/farcast/planck"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
)

// A stop at each part of a confirmed install, up to the reader, and what
// comes after it. Each row stops the run of one plan, and stopRow.test holds
// the rest: what the stop says and leaves, that the next plan is of the
// missing parts alone, and that it makes the FarCast whole with one of
// everything.

// stopRow is one stop.
type stopRow struct {
	name string
	// stop happens between the plan and its confirm, and what it returns,
	// when that is something, after the stopped run: what a person, Google or
	// time puts right.
	stop func(t *testing.T, r *wholeRig, s *stopRun) (mend func())

	kind  string   // the envelope's, "" where the process is gone and says nothing
	at    string   // the part a stop names, "" where the cluster has words of its own
	up    string   // what it says is up and bills, with at
	says  []string // the cause's words
	never []string // what the message must not hold

	open   []string // the phases that began and did not end, the last of them the one that failed
	warns  []string // the warnings, by code
	left   stopLeft
	adopts bool // the next plan takes a cluster that is there
}

// stopLeft is what a stop leaves on this machine: the pending entry, the CA
// and what the record says is there.
type stopLeft struct {
	status              string // the record's, "" for no record
	entry, registry, ca bool
	fatline, carrier    bool
	// granted is the reader's grant in the cluster, and repository its read
	// of the registry at Google.
	granted, repository bool
}

var (
	stopVerified   = stopLeft{entry: true}
	stopHalfMoved  = stopLeft{status: config.InstanceProvisioning, entry: true}
	stopAsked      = stopLeft{status: config.InstanceProvisioning}
	stopFailed     = stopLeft{status: config.InstanceError}
	stopRegistered = stopLeft{status: config.InstanceProvisioning, registry: true}
	stopClusterUp  = stopLeft{status: config.InstanceRunning, registry: true}
	stopMinted     = stopLeft{status: config.InstanceRunning, registry: true, ca: true}
	stopDeployed   = stopLeft{status: config.InstanceRunning, registry: true, ca: true, fatline: true}
	stopAddressed  = stopLeft{status: config.InstanceRunning, registry: true, ca: true, fatline: true, carrier: true}
	stopGranted    = stopLeft{status: config.InstanceRunning, registry: true, ca: true, fatline: true, carrier: true, granted: true}
	stopReaderDone = stopLeft{status: config.InstanceRunning, registry: true, ca: true, fatline: true, carrier: true, granted: true, repository: true}
)

const (
	stopUpCluster = "The cluster is up and bills"
	stopUpFatLine = "The cluster and FatLine are up and bill"
	stopUpCarrier = "The cluster, the load balancer and FatLine are up and bill"
)

// stopLeftNow is what this machine holds.
func stopLeftNow(dir config.Dir) (left stopLeft) {
	_, err := dir.LoadPending("atlas")
	left.entry = err == nil
	_, err = dir.LoadInstanceCACert("atlas")
	left.ca = err == nil
	if meta, err := dir.LoadInstanceMetadata("atlas"); err == nil {
		left.status, left.registry = meta.Status, meta.Registry != nil
		left.fatline, left.carrier = meta.FatLineDeployed, meta.Carrier != nil
		left.granted = meta.Reader != nil && !meta.Reader.GrantedAt.IsZero()
		left.repository = meta.Reader != nil && meta.Reader.Repository != ""
	}
	return left
}

// missing is the parts that are missing with left.
func (left stopLeft) missing() []string {
	up := left.status == config.InstanceRunning || left.status == config.InstanceUnreachable
	has := []bool{up, left.carrier, left.fatline, left.granted && left.repository, false, false}
	var missing []string
	for i, part := range []string{floorCluster, floorCarrier, floorFatLine, partReader, floorTechnoCore, floorKeyholder} {
		if !has[i] {
			missing = append(missing, part)
		}
	}
	return missing
}

// facts is what a plan of the rest states with left, but its notices.
func (left stopLeft) facts(adopts bool) []string {
	// TechnoCore's part applies the namespace and the reader's binding in it too.
	want := []string{"cost", "identity_route", "cloud create_repository", "cloud set_pull_grant", "write Namespace farcast-system", "write RoleBinding " + readerRole}
	part := map[string]bool{}
	add := func(name string, words ...string) {
		part[name] = true
		want = append(want, words...)
	}
	if missing := left.missing(); missing[0] == floorCluster {
		found := map[bool]string{false: plan.CloudCreateCluster, true: plan.CloudAdoptCluster}[adopts]
		add("cluster", "setup", "region", "cloud "+found)
	}
	if !left.carrier {
		add("fatline", "image fatline", "image shrike", "cloud push_image", "cloud push_image")
		if !left.ca {
			add("fatline", "mint instance_ca", "mint fatline_leaf", "mint operator_leaf")
		}
	}
	if !left.granted {
		add("reader", "reader")
	}
	if !left.repository {
		want = append(want, "reader_grant repository", "cloud set_reader_repository_grant")
	}
	add("technocore", "image technocore", "cloud push_image", "kernel_settings")
	add("datasphered", "image datasphered", "cloud push_image", "cloud create_bucket", "mint keyholder_leaf", "mint keyring",
		"grant", "cloud set_bucket_grant", "pin", "reader_grant bucket", "cloud set_reader_bucket_grant", "unseal")
	for _, o := range wholeObjects {
		if write := "write " + o.kind + " " + o.name; part[o.part] && !slices.Contains(want, write) {
			want = append(want, write)
		}
	}
	return want
}

// stopFacts is b's facts in facts' words.
func stopFacts(b plan.Bound) []string {
	var got []string
	for _, f := range b.Facts {
		words := f.FactType()
		switch f := f.(type) {
		case plan.NoticeFact:
			continue
		case plan.CloudFact:
			words += " " + f.Action
		case plan.ImageFact:
			words += " " + f.Component
		case plan.MintFact:
			words += " " + f.What
		case plan.ReaderGrantFact:
			words += " " + f.Resource
		case plan.WriteFact:
			words += " " + f.Kind + " " + f.Name
		}
		got = append(got, words)
	}
	return got
}

// plansTheRest fails t unless b is a plan of what is missing with left, and
// of nothing else, at the floor's prices.
func (left stopLeft) plansTheRest(t *testing.T, b plan.Bound, adopts bool) {
	t.Helper()
	got, want := stopFacts(b), left.facts(adopts)
	for _, words := range slices.Compact(slices.Sorted(slices.Values(slices.Concat(got, want)))) {
		count := func(list []string) (n int) {
			for _, w := range list {
				n += btoi(w == words)
			}
			return n
		}
		if count(got) != count(want) {
			t.Errorf("the next plan states %q %d times; want %d", words, count(got), count(want))
		}
	}
	identity := map[bool]string{false: "none", true: "reader"}[left.granted]
	if len(b.Blocked) != 0 || b.ClusterIdentity != identity || (b.Target.SystemNamespaceUID != "") != left.granted {
		t.Errorf("the next plan read the cluster as %q, blocked by %+v; want %q", b.ClusterIdentity, b.Blocked, identity)
	}
	costs := factsOf[plan.CostFact](b)
	if len(costs) != 1 {
		t.Fatalf("the next plan has %d cost facts", len(costs))
	}
	got, want = nil, nil
	for _, line := range costs[0].Standing {
		got = append(got, line.Name)
	}
	floor, sum := floorFull(nil), 0.0
	for _, it := range floor.Items {
		if slices.Contains(left.missing(), it.Name) {
			want, sum = append(want, it.Name), sum+it.MonthlyUSD
		}
	}
	costAddsUp(t, "the next plan", costs[0])
	if !slices.Equal(got, want) || costs[0].StandingMonthCents != cents(sum) || costs[0].FloorMonthCents != cents(floor.Total) || len(costs[0].OneOff) != 0 {
		t.Errorf("the next plan costs %q, %d cents of %d; want %q, %d of %d",
			got, costs[0].StandingMonthCents, costs[0].FloorMonthCents, want, cents(sum), cents(floor.Total))
	}
}

// stopRun is one run of 'install --confirm --events' that something stops.
// It is the run's stderr, and does what is set on a line as that is said.
type stopRun struct {
	cut  func() // ends the run's context, as Ctrl-C does
	on   map[string]func()
	over chan struct{} // closed once the process is gone
	lock sync.Mutex
	said bytes.Buffer
}

// gone ends the process where it is called: what called it never goes on, so
// that nothing the run deferred is done, not even what a goroutine that ends
// (killed) would do.
func (s *stopRun) gone() {
	close(s.over)
	select {}
}

// ownGoLogger gives the next run a logger of its own in the place of Go's,
// until restore. A run that is gone holds the lock of its event lines for
// good. Go's logger, left pointing there, would hold every later test that
// logs, and it can be held already by then, so putting it back is no way out.
func ownGoLogger() (restore func()) {
	before := goLogger
	goLogger = log.New(io.Discard, "", 0)
	return func() { goLogger = before }
}

// ownRunLock notes the lock that the next run holds on its instance, until
// restore. The system frees what a process holds however it ends, but a run
// that is gone here is still this process. So ended does what the system does
// then: it frees the lock and leaves its file, which the next run finds.
func ownRunLock() (ended, restore func()) {
	before := lockRun
	var held []func()
	lockRun = func(d config.Dir, name string) (func(), error) {
		letGo, err := before(d, name)
		if err != nil {
			return nil, err
		}
		its := true
		held = append(held, func() {
			if its {
				letGo()
				_ = os.WriteFile(filepath.Join(d.Path(), "run-"+name+".lock"), nil, 0o600)
			}
		})
		return func() { its = false; letGo() }, nil
	}
	return func() {
		for _, free := range held {
			free()
		}
	}, func() { lockRun = before }
}

func (s *stopRun) Write(p []byte) (int, error) {
	select {
	case <-s.over: // what else the process was doing is gone with it
		select {}
	default:
	}
	s.lock.Lock()
	n, err := s.said.Write(p)
	var l eventLine
	var do func()
	if json.Unmarshal(p, &l) == nil {
		line := told([]eventLine{l})[0]
		do = s.on[line]
		delete(s.on, line)
	}
	s.lock.Unlock()
	hook(do)
	return n, err
}

func (s *stopRun) stderr() string {
	s.lock.Lock()
	defer s.lock.Unlock()
	return s.said.String()
}

// confirm is theRest confirmed with digest, one process, which stop may
// stop. ended is whether it came to an end of its own.
func (s *stopRun) confirm(t *testing.T, r *wholeRig, digest string, stop func(*testing.T, *wholeRig, *stopRun) func()) (stdout, stderr string, code int, ended bool) {
	t.Helper()
	ctx, cut := context.WithCancel(context.Background())
	defer cut()
	s.cut, s.on, s.over = cut, map[string]func(){}, make(chan struct{})
	mend := stop(t, r, s)
	defer hook(mend)
	forgetRoleCredentials()
	defer ownGoLogger()()
	gone, restore := ownRunLock()
	defer restore()
	var out bytes.Buffer
	end := make(chan int, 1)
	go func() {
		end <- run(ctx, append([]string{"farcast", "--config", r.dir.Path(), "-o", "json"}, append(slices.Clone(theRest), "--confirm", digest, "--events")...),
			strings.NewReader(""), &out, s)
	}()
	select {
	case code = <-end:
		return out.String(), s.stderr(), code, true
	case <-s.over:
		gone()
		return out.String(), s.stderr(), 0, false
	}
}

// stopPhase is l's phase with its part.
func stopPhase(l eventLine) string { return strings.TrimSpace(l.Phase + " " + l.Part) }

// stopOpen is the phases of lines that began and did not end.
func stopOpen(lines []eventLine) (open []string) {
	for _, l := range lines {
		phase := stopPhase(l)
		switch {
		case l.Kind == "warning":
		case l.State == eventBegin:
			open = append(open, phase)
		case l.State == eventEnd:
			open = slices.DeleteFunc(open, func(p string) bool { return p == phase })
		}
	}
	return open
}

// test plans, confirms, is stopped, and goes on.
func (row stopRow) test(t *testing.T) {
	r := newRunRig(t)
	_, digest := r.plan(t, theRest...)
	stdout, stderr, code, ended := new(stopRun).confirm(t, r, digest, row.stop)

	// The stop.
	lines := eventLines(t, stderr)
	if len(lines) == 0 {
		t.Fatalf("the run said nothing, and exited %d:\n%s", code, printable(stdout))
	}
	warns := slices.DeleteFunc(eventCodes(lines), func(code string) bool { return code == warnBelowFloor })
	open, last := stopOpen(lines), lines[len(lines)-1]
	if !slices.Equal(open, row.open) || !slices.Equal(warns, row.warns) {
		t.Errorf("the phases %q did not end, and the run warned of %q; want %q and %q", open, warns, row.open, row.warns)
	}
	if len(open) != 0 && (stopPhase(last) != open[len(open)-1] || last.State == eventEnd) {
		t.Errorf("the last line is %q, not the failed phase's", told(lines[len(lines)-1:]))
	}
	quotesNoneOf(t, "the stop", stdout+stderr, m3b14cValues(r.e))
	switch {
	case row.kind != "" && ended:
		row.words(t, stdout, code)
	case row.kind != "" || ended || stdout != "":
		t.Fatalf("the run ended by itself: %t, with %d:\n%s", ended, code, printable(stdout))
	}

	// What it leaves.
	if left := stopLeftNow(r.dir); left != row.left {
		t.Errorf("the stop leaves\n%+v; want\n%+v", left, row.left)
	}
	if row.left.status != "" {
		if missing := r.partsMissingNow(t); !slices.Equal(missing, row.left.missing()) {
			t.Errorf("instances says that %q are missing; want %q", missing, row.left.missing())
		}
	}

	// The next plan, which writes nothing (plan), and all of it done.
	b, digest := r.plan(t, theRest...)
	row.left.plansTheRest(t, b, row.adopts)
	stdout, stderr, code = r.farcast(t, append(slices.Clone(theRest), "--confirm", digest)...)
	if got := states(wholeResult(t, stdout, stderr, code)); !slices.Equal(got, []string{"cluster up", "carrier up", "fatline up", "reader up", "technocore up", "keyholder up"}) {
		t.Errorf("the result says %q", got)
	}
	wholeFarCast(t, r) // one cluster, one registry, one bucket, one CA, one keyring
	pins := 0
	for _, q := range r.server.Requests() {
		if q.Method == http.MethodPost && q.Path == path.Dir(objectPath("ConfigMap", tcdeploy.DefaultNamespace, "datasphered-pin")) &&
			bytes.Contains(q.Body, []byte(`"datasphered-pin"`)) {
			pins++
		}
	}
	if pins != 1 {
		t.Errorf("the key pin was created %d times", pins)
	}
	r.taken(t)
}

// words holds the envelope of a stop to row.
func (row stopRow) words(t *testing.T, stdout string, code int) {
	t.Helper()
	kind, message := envelopeOf(t, stdout)
	if code != 1 {
		t.Errorf("exited %d", code)
	}
	if kind != row.kind {
		t.Errorf("the stop is %s; want %s:\n%s", kind, row.kind, message)
	}
	says := slices.Clone(row.says)
	if row.at != "" {
		says = append(says, row.up+". What this run had begun may bill too. ")
		if !strings.HasPrefix(message, `instance "atlas"'s install stopped at `+row.at+": ") {
			t.Errorf("the stop does not say that it was at %s:\n%s", row.at, message)
		}
	}
	for _, want := range says {
		if strings.Count(message, want) != 1 {
			t.Errorf("the stop says %d times %q:\n%s", strings.Count(message, want), want, message)
		}
	}
	for _, not := range append(row.never, msgPlanAgain) {
		if strings.Contains(message, not) {
			t.Errorf("the stop says %q:\n%s", not, message)
		}
	}
	commands := []string{"'farcast install --name atlas'"}
	if !row.left.entry { // nothing was created yet: the way on alone
		commands = append(commands, "'farcast release atlas'")
	}
	rest := message
	for _, command := range commands {
		if strings.Count(message, command) != 1 {
			t.Errorf("the stop does not name %s once:\n%s", command, message)
		}
		rest = strings.ReplaceAll(rest, command, "")
	}
	if strings.Contains(rest, "'farcast ") {
		t.Errorf("the stop names another command:\n%s", message)
	}
}

// stopRows are the stops that a refusal, a silence, a wait's end or the
// person makes.
var stopRows = []stopRow{
	{name: "the hand-off, before its record",
		stop: func(t *testing.T, r *wholeRig, _ *stopRun) func() {
			instances := filepath.Dir(r.dir.InstancePath("atlas"))
			if err := os.Mkdir(instances, 0o700); err != nil {
				t.Fatal("the directory of the instances could not be made")
			}
			return stopWrites(t, instances)
		},
		kind: kindInternal, says: []string{"hand-off to its record stopped", "nothing was created"},
		open: []string{"hand_off"}, left: stopVerified},
	{name: "the hand-off, before its keys",
		stop: func(t *testing.T, r *wholeRig, _ *stopRun) func() {
			return stopWrites(t, filepath.Join(r.dir.PendingDir(), "atlas"))
		},
		kind: kindInternal, says: []string{"hand-off to its record stopped", "nothing was created"},
		open: []string{"hand_off"}, left: stopHalfMoved},
	{name: "a create refused",
		stop: func(_ *testing.T, r *wholeRig, _ *stopRun) func() { return stopSet(&r.fp.createErr, errEventCause) },
		kind: kindInternal, says: []string{"provisioning failed: ", errEventCause.Error(), "its cluster may be there all the same, and bill"},
		open: []string{"cluster.create"}, left: stopFailed},
	{name: "a create past its bound, whose cluster comes up later",
		stop: func(_ *testing.T, r *wholeRig, _ *stopRun) func() {
			bound, waits := stopSet(&confirmCreateWait, 50*time.Millisecond), stopSet(&r.fp.createWaits, func() {})
			return func() {
				bound()
				waits()
				r.lock.Lock()
				defer r.lock.Unlock()
				r.clusters[planck.ClusterRef{Name: "farcast-atlas", Location: "us-central1"}] = r.e.nodeEmail
			}
		},
		kind: kindCreateUnfinished, says: []string{"was not ready 50ms after", "recorded as provisioning"},
		open: []string{"cluster.create"}, left: stopAsked, adopts: true},
	{name: "a create that the person stops",
		stop: func(_ *testing.T, r *wholeRig, s *stopRun) func() { return stopSet(&r.fp.createWaits, s.cut) },
		kind: kindInternal, says: []string{"provisioning failed: context canceled", "its cluster may be there all the same, and bill"},
		open: []string{"cluster.create"}, left: stopFailed},
	{name: "killed in the create, before Google made the cluster",
		stop: func(_ *testing.T, r *wholeRig, s *stopRun) func() { return stopSet(&r.hooks.atCreate, s.gone) },
		open: []string{"cluster.create"}, left: stopAsked},
	{name: "killed in the create, after Google made the cluster",
		stop: func(_ *testing.T, r *wholeRig, s *stopRun) func() { return stopSet(&r.hooks.atCreated, s.gone) },
		open: []string{"cluster.create"}, left: stopAsked, adopts: true},
	{name: "a cluster that does not answer",
		stop: func(_ *testing.T, r *wholeRig, _ *stopRun) func() { return stopSet(&r.fp.statusErr, errEventCause) },
		kind: kindClusterUnreachable, says: []string{"its control plane is not reachable (recorded 'unreachable'", "its cluster bills"},
		open: []string{"health"}, left: stopLeft{status: config.InstanceUnreachable, registry: true}},
	{name: "the registry, at the cluster's step and at FatLine's",
		stop: func(_ *testing.T, r *wholeRig, _ *stopRun) func() { return stopSet(&r.fp.ensureErr, errEventCause) },
		kind: kindInternal, at: atFatLine, up: stopUpCluster, says: []string{errEventCause.Error(), "nothing was pushed or deployed"},
		open: []string{"registry", "registry fatline"}, warns: []string{warnRegistryNot},
		left: stopLeft{status: config.InstanceRunning, ca: true}},
	{name: "the push of FatLine", stop: stopRefuses("push fatline"),
		kind: kindInternal, at: atFatLine, up: stopUpCluster, says: []string{errEventCause.Error()},
		open: []string{"push fatline"}, left: stopMinted},
	{name: "the push of Shrike", stop: stopRefuses("push shrike"),
		kind: kindInternal, at: atFatLine, up: stopUpCluster, says: []string{errEventCause.Error()},
		open: []string{"push shrike"}, left: stopMinted},
	{name: "FatLine's apply, at its last document", stop: stopFails("Service", "fatline", http.StatusInternalServerError),
		kind: kindClusterRejected, at: atFatLine, up: stopUpCluster, says: []string{"5 of 6 documents were applied"},
		open: []string{"deploy fatline"}, left: stopMinted},
	{name: "FatLine's Pods, late",
		stop: func(t *testing.T, r *wholeRig, _ *stopRun) func() {
			setFor(t, &fatlineRolloutTimeout, time.Nanosecond)
			return stopScript(r, "Deployment", stopPods(""))
		},
		kind: kindTimeout, at: atFatLine, up: stopUpFatLine, says: []string{"FatLine rollout: "},
		open: []string{"rollout.wait fatline"}, left: stopDeployed},
	{name: "FatLine's Pods, given up by the cluster",
		stop: func(_ *testing.T, r *wholeRig, _ *stopRun) func() {
			return stopScript(r, "Deployment", stopPods("ProgressDeadlineExceeded"))
		},
		kind: kindRolloutStalled, at: atFatLine, up: stopUpFatLine, says: []string{"FatLine rollout: "},
		open: []string{"rollout.wait fatline"}, left: stopDeployed},
	{name: "no address",
		stop: func(t *testing.T, r *wholeRig, _ *stopRun) func() {
			setFor(t, &carrierAddressTimeout, time.Nanosecond)
			return stopScript(r, "Service", map[string]any{"metadata": map[string]any{"name": "fatline"}})
		},
		kind: kindTimeout, at: atFatLine, up: stopUpFatLine, says: []string{"had no external IP"},
		open: []string{"lb.wait fatline"}, left: stopDeployed},
	{name: "a silent tunnel",
		stop: func(t *testing.T, r *wholeRig, _ *stopRun) func() {
			r.impatient(t)
			r.silentFor(1 << 20)
			return func() { r.silentFor(0) }
		},
		kind: kindTunnelUnreachable, at: atFatLine, up: stopUpCarrier, says: []string{"rig: the tunnel does not answer yet"},
		open: []string{"warm_up fatline"}, left: stopAddressed},
	{name: "the reader's RBAC", stop: stopFails("RoleBinding", readerRole, http.StatusForbidden),
		kind: kindForbidden, at: atReader, up: stopUpCarrier, says: []string{"reader RBAC", "writer service account", "nothing was recorded"},
		open: []string{"deploy reader"}, left: stopAddressed},
	{name: "a reader that reads nothing",
		stop: func(_ *testing.T, r *wholeRig, s *stopRun) func() {
			s.on["deploy reader end"] = func() { // its bindings give another account the roles, until they are applied again
				r.lock.Lock()
				defer r.lock.Unlock()
				for _, b := range readerBindings {
					r.written[b.path()] = strings.ReplaceAll(r.written[b.path()], r.e.readerEmail, r.e.writerEmail)
				}
			}
			return nil
		},
		kind: kindForbidden, at: atReader, up: stopUpCarrier, says: []string{"nothing was recorded"}, never: []string{"writer service account"},
		open: []string{"cluster_read.wait reader"}, left: stopAddressed},
	{name: "a reader that may write", stop: stopReaderWrites,
		kind: kindInternal, at: atReader, up: stopUpCarrier, says: []string{"nothing was recorded"}, never: []string{"writer service account"},
		open: []string{"read_only.check reader"}, left: stopAddressed},
	{name: "the reader's grant on the registry",
		stop: func(_ *testing.T, r *wholeRig, _ *stopRun) func() { return stopSet(&r.fp.roleGrantErr, errEventCause) },
		kind: kindInternal, at: atReader, up: stopUpCarrier, says: []string{errEventCause.Error(), "is verified and its RBAC applied"},
		open: []string{"grant reader"}, left: stopGranted},
	{name: "the reader's read of the registry",
		stop: func(_ *testing.T, r *wholeRig, _ *stopRun) func() {
			return stopSet(&r.fp.readable, slices.Repeat([]error{fmt.Errorf("test: %w", planck.ErrRegistryRefused)}, 100))
		},
		kind: kindInternal, at: atReader, up: stopUpCarrier, says: []string{"was granted", "still cannot read it after 8m0s"},
		open: []string{"probe.wait reader"}, left: stopGranted},
}

// Every stop that a refusal, a silence, a wait's end or the person makes.
func TestStopAtEachPart(t *testing.T) {
	for _, row := range stopRows {
		t.Run(row.name, row.test)
	}
}

// stopSet sets *p to v, and returns what sets it back.
func stopSet[T any](p *T, v T) (mend func()) {
	was := *p
	*p = v
	return func() { *p = was }
}

// stopWrites lets nothing be written in a directory of this machine's.
func stopWrites(t *testing.T, dir string) (mend func()) {
	m3b13bNotRoot(t)
	m3b13bChmod(t, dir, 0o500)
	return func() { m3b13bChmod(t, dir, 0o700) }
}

// stopRefuses refuses one of the rig's calls (wholeRig.refuse).
func stopRefuses(call string) func(*testing.T, *wholeRig, *stopRun) func() {
	return func(_ *testing.T, r *wholeRig, _ *stopRun) func() {
		r.refuse[call] = errEventCause
		return func() { clear(r.refuse) }
	}
}

// stopFails refuses one apply of an object, once.
func stopFails(kind, name string, code int) func(*testing.T, *wholeRig, *stopRun) func() {
	return func(_ *testing.T, r *wholeRig, _ *stopRun) func() {
		r.server.Fail(http.MethodPatch, objectPath(kind, tcdeploy.DefaultNamespace, name), code, kube.Status{})
		return nil
	}
}

// stopScript has the cluster show FatLine's object of kind as obj.
func stopScript(r *wholeRig, kind string, obj map[string]any) (mend func()) {
	at := objectPath(kind, tcdeploy.DefaultNamespace, "fatline")
	r.server.Script(at, obj)
	return func() { r.server.Script(at) }
}

// stopPods is FatLine's Deployment with no Pod up, and with why its rollout
// makes no progress, when reason is one.
func stopPods(reason string) map[string]any {
	status := map[string]any{"observedGeneration": 1}
	if reason != "" {
		status["conditions"] = []any{map[string]any{"type": "Progressing", "status": "False", "reason": reason}}
	}
	return map[string]any{"metadata": map[string]any{"name": "fatline", "generation": 1}, "spec": map[string]any{"replicas": 2}, "status": status}
}

// stopReaderWrites starts the rig's cluster again, before anything is in it,
// as one that lets the reader make a Deployment the first time it is asked.
func stopReaderWrites(t *testing.T, r *wholeRig, _ *stopRun) func() {
	rbac, err := renderReaderRBAC(r.e.readerEmail, nil)
	if err != nil {
		t.Fatal("the reader's RBAC did not render")
	}
	var asked atomic.Bool
	r.server = kubetest.New(t, kubetest.WithFederation(r.fed), kubetest.WithSettledWorkloads(), kubetest.WithRBAC(r.e.readerEmail, rbac),
		kubetest.WithFederatedIdentity(string(kube.Reader), r.e.readerEmail), kubetest.WithFederatedIdentity(fedWriterLabel, r.e.writerEmail),
		kubetest.WithHandler(r.onRequest), kubetest.WithAccess(func(id string, a kube.ResourceAttributes) bool {
			return a.Verb == "create" && a.Resource == "deployments" && !asked.Swap(true)
		}))
	ep, err := kube.ParseEndpoint(r.server.Endpoint(), "", r.server.CAPEM())
	if err != nil {
		t.Fatal(err)
	}
	if r.peek, err = kube.New(kube.Config{Endpoint: ep, Credential: r.server.Credential("rig"), Identity: kube.Writer}); err != nil {
		t.Fatal(err)
	}
	return nil
}

// stopGone are the lines of a run from its hand-off to the end of its
// reader's part, and what a process gone as it says each leaves behind.
var stopGone = []struct {
	line   string
	left   stopLeft
	adopts bool
}{
	{"hand_off begin", stopVerified, false},
	{"hand_off end", stopAsked, false},
	{"writer.open begin", stopAsked, false},
	{"writer.open end", stopAsked, false},
	{"cluster.create begin", stopAsked, false},
	{"cluster.create end", stopAsked, true},
	{"registry begin", stopAsked, true},
	{"registry end", stopRegistered, true},
	{"health begin", stopRegistered, true},
	{"health end", stopRegistered, true},
	{"mint fatline begin", stopClusterUp, false},
	{"mint fatline end", stopMinted, false},
	{"registry fatline begin", stopMinted, false},
	{"registry fatline end", stopMinted, false},
	{"push fatline begin", stopMinted, false},
	{"push fatline end", stopMinted, false},
	{"push shrike begin", stopMinted, false},
	{"push shrike end", stopMinted, false},
	{"deploy fatline begin", stopMinted, false},
	{"deploy fatline end", stopDeployed, false},
	{"rollout.wait fatline begin", stopDeployed, false},
	{"rollout.wait fatline end", stopDeployed, false},
	{"lb.wait fatline begin", stopDeployed, false},
	{"lb.wait fatline end", stopDeployed, false},
	{"warm_up fatline begin", stopAddressed, false},
	{"warm_up fatline end", stopAddressed, false},
	{"deploy reader begin", stopAddressed, false},
	{"deploy reader end", stopAddressed, false},
	{"cluster_read.wait reader begin", stopAddressed, false},
	{"cluster_read.wait reader end", stopAddressed, false},
	{"read_only.check reader begin", stopAddressed, false},
	{"read_only.check reader end", stopAddressed, false},
	{"grant reader begin", stopGranted, false},
	{"grant reader end", stopGranted, false},
	{"probe.wait reader begin", stopGranted, false},
	{"probe.wait reader end", stopGranted, false},
	{"registry technocore begin", stopReaderDone, false},
}

// A run whose process is gone, before, in and after each phase, leaves a
// record level with what is there or behind it, and the next plan goes on
// from there.
func TestStopWhereTheProcessIsGone(t *testing.T) {
	var lines []string
	for _, row := range stopGone {
		lines = append(lines, row.line)
		t.Run(row.line, func(t *testing.T) {
			var open []string
			if phase, begun := strings.CutSuffix(row.line, " begin"); begun {
				open = []string{phase}
			}
			stopRow{left: row.left, adopts: row.adopts, open: open, stop: func(_ *testing.T, _ *wholeRig, s *stopRun) func() {
				s.on[row.line] = s.gone
				return nil
			}}.test(t)
		})
	}
	waits := func(line string) bool { return strings.HasPrefix(line, phaseClusterWait+" ") }
	whole := slices.Concat(slices.DeleteFunc(slices.Clone(createdEvents), waits), partsEvents)
	if !slices.Equal(lines, whole[:len(lines)]) {
		t.Errorf("a run says\n%q\nand its process is gone at\n%q", whole[:len(lines)], lines)
	}
	if _, held := log.Writer().(*eventLog); held {
		t.Error("Go's logger is left with a run that is gone, and holds whoever logs next")
	}
}

// stopCuts are the ends of the same phases, and how a run stops whose person
// stops it there: at the phase after it, which the cut context ends, or
// before it.
var stopCuts = []stopRow{
	{name: "hand_off end", kind: kindClusterUnreachable, open: []string{"cluster.create"}, left: stopFailed, says: []string{"provisioning failed: "}},
	{name: "writer.open end", kind: kindClusterUnreachable, open: []string{"cluster.create"}, left: stopFailed, says: []string{"provisioning failed: "}},
	{name: "cluster.create end", kind: kindClusterUnreachable, open: []string{"registry", "health"}, warns: []string{warnRegistryNot},
		left: stopLeft{status: config.InstanceUnreachable}, says: []string{"its control plane is not reachable"}},
	{name: "registry end", kind: kindClusterUnreachable, open: []string{"health"},
		left: stopLeft{status: config.InstanceUnreachable, registry: true}, says: []string{"its control plane is not reachable"}},
	{name: "health end", kind: kindInternal, at: atFatLine, up: stopUpCluster, left: stopClusterUp},
	{name: "mint fatline end", kind: kindClusterUnreachable, at: atFatLine, up: stopUpCluster, open: []string{"registry fatline"}, left: stopMinted},
	{name: "registry fatline end", kind: kindInternal, at: atFatLine, up: stopUpCluster, open: []string{"push fatline"}, left: stopMinted},
	{name: "push fatline end", kind: kindInternal, at: atFatLine, up: stopUpCluster, open: []string{"push shrike"}, left: stopMinted},
	{name: "push shrike end", kind: kindInternal, at: atFatLine, up: stopUpCluster, open: []string{"deploy fatline"}, left: stopMinted},
	{name: "deploy fatline end", kind: kindInternal, at: atFatLine, up: stopUpFatLine, open: []string{"rollout.wait fatline"}, left: stopDeployed},
	{name: "rollout.wait fatline end", kind: kindInternal, at: atFatLine, up: stopUpFatLine, open: []string{"lb.wait fatline"}, left: stopDeployed},
	{name: "lb.wait fatline end", kind: kindInternal, at: atFatLine, up: stopUpCarrier, left: stopAddressed},
	{name: "warm_up fatline end", kind: kindInternal, at: atReader, up: stopUpCarrier, left: stopAddressed},
	{name: "deploy reader end", kind: kindClusterUnreachable, at: atReader, up: stopUpCarrier, open: []string{"cluster_read.wait reader"}, left: stopAddressed},
	{name: "cluster_read.wait reader end", kind: kindInternal, at: atReader, up: stopUpCarrier, open: []string{"read_only.check reader"}, left: stopAddressed},
	{name: "read_only.check reader end", kind: kindClusterUnreachable, at: atReader, up: stopUpCarrier, open: []string{"grant reader"}, left: stopGranted},
	{name: "grant reader end", kind: kindClusterUnreachable, at: atReader, up: stopUpCarrier, open: []string{"probe.wait reader"}, left: stopGranted},
	{name: "probe.wait reader end", kind: kindInternal, at: atTechnoCore, up: stopUpCarrier, left: stopReaderDone},
}

// A run that its person stops, with Ctrl-C, between two phases says so as any
// other stop does, and the next plan goes on.
func TestStopWhereTheRunIsCut(t *testing.T) {
	for _, row := range stopCuts {
		if row.at != "" {
			row.says = append(row.says, context.Canceled.Error())
		}
		row.stop = func(_ *testing.T, r *wholeRig, s *stopRun) func() {
			// The rig's fakes do not look at their context, as what they
			// stand for does.
			dial := r.dial
			r.dial = func(ctx context.Context, endpoint string, id tunnel.ClientIdentity) (tunnelConn, error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return dial(ctx, endpoint, id)
			}
			s.on[row.name] = func() {
				s.cut()
				r.fp.ensureErr, r.fp.statusErr = context.Canceled, context.Canceled
				r.refuse["push fatline"], r.refuse["push shrike"] = context.Canceled, context.Canceled
			}
			return func() {
				r.fp.ensureErr, r.fp.statusErr = nil, nil
				clear(r.refuse)
			}
		}
		t.Run(row.name, row.test)
	}
}

// A process gone in the middle of the mint has deployed nothing on what it
// saved, all of it but the CA's certificate, so the next plan mints again.
func TestStopInTheMint(t *testing.T) {
	r := newRunRig(t)
	_, digest := r.plan(t, theRest...)
	new(stopRun).confirm(t, r, digest, func(_ *testing.T, _ *wholeRig, s *stopRun) func() {
		s.on["mint fatline end"] = s.gone
		return nil
	})
	for _, name := range []string{"ca.crt", "server.key"} {
		if err := os.Remove(filepath.Join(r.dir.InstancePath("atlas"), "fatline", name)); err != nil {
			t.Fatal("the material is not what the mint saves")
		}
	}
	stdout, stderr, code := r.confirm(t, nil)
	wholeResult(t, stdout, stderr, code)
	wholeFarCast(t, r)
}
