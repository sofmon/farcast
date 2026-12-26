package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/fatline"
	"github.com/sofmon/farcast/fatline/identity"
)

// fakeWaitedReplicas is an instance's keyholder as storage.wait sees it: each
// replica's answer to one try. It hands out no other client than its own, and
// records every question.
type fakeWaitedReplicas struct {
	// state answers replica i in try n, from 1.
	state func(ctx context.Context, n, i int) (keyholder.State, error)
	// open, when set, may refuse try n's tunnel.
	open func(ctx context.Context, n int) error
	// unseal, when set, takes a push in try n; a wait makes none.
	unseal func(ctx context.Context, n, i int, bundle []byte, intent string) (keyholder.State, error)
	// vaults, when set, are the keyholder's own behind both.
	vaults *vaultReplicas

	tries, closed int
	asked         []string // "try/replica"
	unsealed      int
}

func (f *fakeWaitedReplicas) opener(ctx context.Context, _ *Env, _ string) (sealStateClient, func(), error) {
	f.tries++
	if f.open != nil {
		if err := f.open(ctx, f.tries); err != nil {
			return nil, nil, err
		}
	}
	return f, func() { f.closed++ }, nil
}

func (f *fakeWaitedReplicas) State(ctx context.Context, i int) (keyholder.State, error) {
	f.asked = append(f.asked, fmt.Sprintf("%d/%d", f.tries, i))
	return f.state(ctx, f.tries, i)
}

func (f *fakeWaitedReplicas) Unseal(ctx context.Context, i int, bundle []byte, intent string) (keyholder.State, error) {
	f.unsealed++
	if f.unseal != nil {
		return f.unseal(ctx, f.tries, i, bundle, intent)
	}
	return keyholder.State{}, errors.New("the wait unsealed")
}

// storageWaitRig is a record of a FarCast whose keyholder is deployed, this
// machine's identity for its tunnel, and a clock that a wait never sleeps on.
type storageWaitRig struct {
	dir   config.Dir
	meta  *config.InstanceMetadata
	env   *Env
	out   *bytes.Buffer // stdout
	errb  *bytes.Buffer // stderr
	clock *fakeSettleClock
}

const storageWaitName = "prod"

// newStorageWaitRig is a rig whose env writes the lines of --events if events is
// true, and text for a person if not.
func newStorageWaitRig(t *testing.T, events bool) *storageWaitRig {
	t.Helper()
	dir := config.Dir(t.TempDir())
	meta := connectedInstance(t, dir, storageWaitName)
	meta.Keyholder = &config.Keyholder{Deployed: true, Applied: true, Replicas: 2}
	r := &storageWaitRig{dir: dir, meta: meta, clock: &fakeSettleClock{t: vectorNow}}
	r.save(t)
	mode := output.ModeHuman
	if events {
		mode = output.ModeJSON
	}
	r.env, r.out, r.errb = testEnvBoth(dir, mode)
	if events {
		r.env.Events = newEventLog(r.errb, "install", func() time.Time { return r.clock.t })
	}
	clock := storageWaitClock
	storageWaitClock = r.clock.clock
	t.Cleanup(func() { storageWaitClock = clock })
	return r
}

func (r *storageWaitRig) save(t *testing.T) {
	t.Helper()
	if err := r.dir.SaveInstanceMetadata(storageWaitName, r.meta); err != nil {
		t.Fatal(err)
	}
}

func (r *storageWaitRig) wait(f *fakeWaitedReplicas) (storageAnswer, error) {
	return waitForStorage(context.Background(), r.env, storageWaitName, f.opener)
}

// sealedState is a replica of the rig's instance that answers, and holds no
// key.
func sealedState() keyholder.State {
	return keyholder.State{Instance: storageWaitName, Phase: "restart-sealed"}
}

var errNoReplica = errors.New("cannot reach the service")

// saidOfWait is a wait's lines as told says them, without the phase and the
// part, which every one of them carries.
func saidOfWait(t *testing.T, stderr string) []string {
	t.Helper()
	out := told(eventLines(t, stderr))
	for i, line := range out {
		said, ok := strings.CutPrefix(line, phaseStorageWait+" "+partDatasphered+" ")
		if !ok {
			t.Errorf("line %d is %q; want one of %q about %q", i, line, phaseStorageWait, partDatasphered)
		}
		out[i] = said
	}
	return out
}

// Two replicas that answer from the third try on: the wait tells both tries
// before it, asks each replica in each of them, and says at the end whether
// they hold keys. It opens a tunnel for each try and closes it, unseals
// nothing, and beside what the opener reads it reads neither a keyring nor the
// CA's key.
func TestStorageWaitSlowReplicas(t *testing.T) {
	for _, row := range []struct {
		name   string
		phases []string
		want   storageSeen
	}{
		{"sealed", []string{"restart-sealed", "operator-sealed"}, storageSealed},
		{"one unsealed", []string{"unsealed", "restart-sealed"}, storageUnsealed},
		{"the other unsealed", []string{"restart-sealed", "unsealed"}, storageUnsealed},
		{"unsealed", []string{"unsealed", "unsealed"}, storageUnsealed},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newStorageWaitRig(t, true)
			f := &fakeWaitedReplicas{state: func(_ context.Context, n, i int) (keyholder.State, error) {
				if n < 3 {
					return keyholder.State{}, errNoReplica
				}
				return keyholder.State{Instance: storageWaitName, Phase: row.phases[i]}, nil
			}}
			var mu sync.Mutex
			var opened []string
			stop := config.ObserveReads(func(p string) {
				mu.Lock()
				defer mu.Unlock()
				opened = append(opened, filepath.Base(p))
			})
			got, err := r.wait(f)
			stop()
			if err != nil || got != (storageAnswer{seen: row.want}) {
				t.Errorf("answer %+v, error %v; want seen %d and no cause", got, err, row.want)
			}
			if want := []string{"begin", "wait 1 10", "wait 2 10", "end"}; !slices.Equal(saidOfWait(t, r.errb.String()), want) {
				t.Errorf("lines\n%s\nwant %q", r.errb.String(), want)
			}
			for _, l := range eventLines(t, r.errb.String()) {
				if l.State == eventWait && !time.Time(*l.Until).Equal(vectorNow.Add(15*time.Minute)) {
					t.Errorf("until %v", time.Time(*l.Until))
				}
			}
			if want := settleSeconds(10, 10); !slices.Equal(r.clock.sleeps, want) {
				t.Errorf("slept %v; want %v", r.clock.sleeps, want)
			}
			if want := []string{"1/0", "1/1", "2/0", "2/1", "3/0", "3/1"}; !slices.Equal(f.asked, want) {
				t.Errorf("asked %v; want %v", f.asked, want)
			}
			if f.closed != 3 || f.unsealed != 0 {
				t.Errorf("%d tunnels of 3 closed, %d unseals", f.closed, f.unsealed)
			}
			slices.Sort(opened)
			if want := []string{"ca.crt", "client.crt", "client.key", "metadata.yaml"}; !slices.Equal(slices.Compact(opened), want) {
				t.Errorf("read %v; want %v alone", opened, want)
			}
			if r.out.Len() != 0 {
				t.Errorf("stdout %q", r.out.String())
			}
		})
	}
}

// At a terminal the bound is said once, whatever the number of tries, and not
// at all when the replicas answer at once.
func TestStorageWaitSaysItsBoundOnce(t *testing.T) {
	const said = "DataSphere's replicas do not all answer yet, most likely because their grant on the bucket is still spreading at Google. " +
		"That typically takes 2 minutes, and can take 7 minutes or longer; waiting up to 15 minutes.\n"
	for _, row := range []struct {
		from int
		want string
	}{{1, ""}, {2, said}, {5, said}} {
		r := newStorageWaitRig(t, false)
		got, err := r.wait(&fakeWaitedReplicas{state: func(_ context.Context, n, _ int) (keyholder.State, error) {
			if n < row.from {
				return keyholder.State{}, errNoReplica
			}
			return sealedState(), nil
		}})
		if err != nil || got.seen != storageSealed {
			t.Errorf("from try %d: answer %+v, error %v", row.from, got, err)
		}
		if r.errb.String() != row.want || r.out.Len() != 0 {
			t.Errorf("from try %d: stderr %q, stdout %q; want stderr %q", row.from, r.errb.String(), r.out.String(), row.want)
		}
	}
}

// One of two replicas stays silent: that is an answer and no error, with the
// last try's reason; no line names a try after until, and the phase does not
// end. Which of the two is silent makes no difference.
func TestStorageWaitOneSilent(t *testing.T) {
	for silent := range 2 {
		r := newStorageWaitRig(t, true)
		f := &fakeWaitedReplicas{state: func(_ context.Context, n, i int) (keyholder.State, error) {
			if i == silent {
				return keyholder.State{}, fmt.Errorf("try %d: %w", n, errNoReplica)
			}
			return sealedState(), nil
		}}
		got, err := r.wait(f)
		if err != nil || got.seen != storageNotSeen {
			t.Fatalf("answer %+v, error %v; want not seen and no error", got, err)
		}
		// Tries at 0, 10, … 890 s: one at 900 s would be past the bound.
		if want := fmt.Sprintf("try %d: %v", f.tries, errNoReplica); f.tries != 90 || got.cause == nil || got.cause.Error() != want {
			t.Errorf("%d tries, cause %v; want 90 and %q", f.tries, got.cause, want)
		}
		lines := eventLines(t, r.errb.String())
		if len(lines) != 90 || lines[0].State != eventBegin { // begin, and a wait after each try but the last
			t.Fatalf("%d lines, the first %+v", len(lines), lines[0])
		}
		for i, l := range lines[1:] {
			if l.State != eventWait || l.Until == nil {
				t.Fatalf("line %d: %+v", i+1, l)
			}
			until := time.Time(*l.Until)
			if l.Attempt != i+1 || l.RetryInS != 10 || !until.Equal(vectorNow.Add(15*time.Minute)) ||
				time.Time(l.At).Add(time.Duration(l.RetryInS)*time.Second).After(until) {
				t.Errorf("line %d: %+v", i+1, l)
			}
		}
	}
}

// What no waiting changes is an error at the first try, with the kind the
// caller's document gets. It names no command, but for an identity that a
// redeploy repairs.
func TestStorageWaitReturnsAtOnce(t *testing.T) {
	refused := &net.OpError{Op: "remote error", Err: errors.New("tls: unknown certificate authority")}
	answers := func(_ context.Context, _, _ int) (keyholder.State, error) { return sealedState(), nil }
	removeIdentity := func(t *testing.T, r *storageWaitRig) {
		mat, err := r.dir.LoadInstanceMTLS(storageWaitName)
		if err != nil {
			t.Fatal(err)
		}
		mat.ClientKeyPEM = []byte("not a key")
		if err := r.dir.SaveInstanceMTLS(storageWaitName, mat); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct {
		name  string
		setup func(*testing.T, *storageWaitRig)
		fake  fakeWaitedReplicas
		kind  string
		want  string
		tries int
	}{
		{"no carrier", func(_ *testing.T, r *storageWaitRig) { r.meta.Carrier = nil }, fakeWaitedReplicas{state: answers},
			kindNotConnected, `instance "prod"'s record names no address, so DataSphere's replicas cannot be reached`, 0},
		{"no address", func(_ *testing.T, r *storageWaitRig) { r.meta.Carrier.Endpoint = "" }, fakeWaitedReplicas{state: answers},
			kindNotConnected, `instance "prod"'s record names no address, so DataSphere's replicas cannot be reached`, 0},
		{"no keyholder", func(_ *testing.T, r *storageWaitRig) { r.meta.Keyholder = nil }, fakeWaitedReplicas{state: answers},
			kindInternal, `instance "prod"'s record names no keyholder, so no replica of DataSphere can answer`, 0},
		{"a keyholder not deployed", func(_ *testing.T, r *storageWaitRig) { r.meta.Keyholder.Deployed = false }, fakeWaitedReplicas{state: answers},
			kindInternal, `instance "prod"'s record names no keyholder, so no replica of DataSphere can answer`, 0},
		{"no usable identity", removeIdentity, fakeWaitedReplicas{state: answers},
			kindRecordUnreadable, `this machine's identity for the tunnel of "prod" cannot be used: `, 0},
		{"refused by FatLine", nil, fakeWaitedReplicas{state: answers, open: func(context.Context, int) error {
			return &tunnelDown{name: storageWaitName, err: fmt.Errorf("fatline: connect: %w", refused)}
		}}, kindTunnelUnreachable, "this machine's certificate was refused on the way to DataSphere's replicas: fatline: connect: remote error: tls: unknown certificate authority", 1},
		{"refused by a replica", nil, fakeWaitedReplicas{state: func(_ context.Context, _, i int) (keyholder.State, error) {
			if i == 1 {
				return keyholder.State{}, fmt.Errorf("reading from replica 1: %w", refused)
			}
			return keyholder.State{}, errNoReplica
		}}, kindTunnelUnreachable, "this machine's certificate was refused on the way to DataSphere's replicas: reading from replica 1: remote error: tls: unknown certificate authority", 1},
		{"another instance's replica", nil, fakeWaitedReplicas{state: func(_ context.Context, _, i int) (keyholder.State, error) {
			if i == 1 {
				return keyholder.State{Instance: "staging", Phase: "restart-sealed"}, nil
			}
			return keyholder.State{}, errNoReplica
		}}, kindTunnelUnreachable, `DataSphere's replica 1 answers for another instance than "prod"`, 1},
		{"a replica that names none", nil, fakeWaitedReplicas{state: func(context.Context, int, int) (keyholder.State, error) {
			return keyholder.State{Phase: "unsealed"}, nil
		}}, kindTunnelUnreachable, `DataSphere's replica 0 answers for another instance than "prod"`, 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newStorageWaitRig(t, true)
			if row.setup != nil {
				row.setup(t, r)
				r.save(t)
			}
			got, err := r.wait(&row.fake)
			if err == nil || !strings.HasPrefix(err.Error(), row.want) || kindOf(err) != row.kind {
				t.Fatalf("error %v, kind %q; want %q and %q", err, kindOf(err), row.want, row.kind)
			}
			if got != (storageAnswer{}) {
				t.Errorf("answer %+v beside an error", got)
			}
			if strings.Contains(err.Error(), "'farcast") != (row.name == "no usable identity") {
				t.Errorf("the command in the error: %v", err)
			}
			if row.fake.tries != row.tries || row.fake.closed > row.fake.tries || len(r.clock.sleeps) != 0 {
				t.Errorf("%d tries, slept %v; want %d and no sleep", row.fake.tries, r.clock.sleeps, row.tries)
			}
			if got := saidOfWait(t, r.errb.String()); !slices.Equal(got, []string{eventBegin}) {
				t.Errorf("lines %q; want a begin alone", got)
			}
		})
	}

	// A record under which a release began meanwhile, or that is gone.
	for _, row := range []struct {
		name   string
		change func(*testing.T, *storageWaitRig)
	}{
		{"releasing", func(t *testing.T, r *storageWaitRig) { r.meta.Status = config.InstanceDeleting; r.save(t) }},
		{"gone", func(t *testing.T, r *storageWaitRig) {
			if err := r.dir.RemoveInstance(storageWaitName); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newStorageWaitRig(t, true)
			f := &fakeWaitedReplicas{state: func(context.Context, int, int) (keyholder.State, error) { return keyholder.State{}, errNoReplica }}
			r.clock.fail = func(n int) error {
				if n == 2 {
					row.change(t, r)
				}
				return nil
			}
			if got, err := r.wait(f); err == nil || f.tries != 2 || got != (storageAnswer{}) {
				t.Errorf("after %d tries: answer %+v, error %v; want an error at the third", f.tries, got, err)
			}
		})
	}
}

// The end of the caller's context ends the wait at once, in a try and in the
// pause after one, as an error that says so and that errors.Is finds.
func TestStorageWaitCancelled(t *testing.T) {
	for _, where := range []string{"in a question", "in the dial", "in the pause"} {
		t.Run(where, func(t *testing.T) {
			r := newStorageWaitRig(t, true)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := &fakeWaitedReplicas{state: func(ctx context.Context, _, _ int) (keyholder.State, error) {
				if where == "in a question" {
					cancel()
					<-ctx.Done()
				}
				return keyholder.State{}, errNoReplica
			}}
			if where == "in the dial" {
				f.open = func(ctx context.Context, _ int) error {
					cancel()
					<-ctx.Done()
					return ctx.Err()
				}
			}
			r.clock.fail = func(int) error {
				cancel()
				return ctx.Err()
			}
			got, err := waitForStorage(ctx, r.env, storageWaitName, f.opener)
			if !errors.Is(err, context.Canceled) || got != (storageAnswer{}) || f.tries != 1 {
				t.Errorf("after %d tries: answer %+v, error %v", f.tries, got, err)
			}
			if want := "stopped waiting for DataSphere's replicas to answer: context canceled"; err == nil || err.Error() != want {
				t.Errorf("error %v; want %q", err, want)
			}
			lines := []string{"begin"} // no next try is told of once there will be none
			if where == "in the pause" {
				lines = append(lines, "wait 1 10")
			}
			if got := saidOfWait(t, r.errb.String()); !slices.Equal(got, lines) {
				t.Errorf("lines %q; want %q", got, lines)
			}
		})
	}
}

// Only the far side's alert about a certificate is a refusal of this
// machine's: not another alert, not this machine's own of the far side's, and
// no words of another error.
func TestCertificateRefused(t *testing.T) {
	alert := func(op, text string) error {
		return fmt.Errorf("asking: %w", &net.OpError{Op: op, Err: errors.New("tls: " + text)})
	}
	for _, row := range []struct {
		err  error
		want bool
	}{
		{alert("remote error", "bad certificate"), true},
		{alert("remote error", "unknown certificate authority"), true},
		{alert("remote error", "expired certificate"), true},
		{alert("remote error", "certificate required"), true},
		{alert("remote error", "handshake failure"), false},
		{alert("local error", "bad certificate"), false},
		{&net.OpError{Op: "read", Err: errors.New("connection reset")}, false},
		{errors.New("remote error: tls: bad certificate"), false},
		{context.DeadlineExceeded, false},
		{nil, false},
	} {
		if got := certificateRefused(row.err); got != row.want {
			t.Errorf("%v: %t; want %t", row.err, got, row.want)
		}
	}
}

// The replicas are the ones the record names at each try: another farcast
// may deploy another number while this one waits. A record that names no
// number has the deploy's own.
func TestStorageWaitFollowsTheRecord(t *testing.T) {
	r := newStorageWaitRig(t, true)
	f := &fakeWaitedReplicas{state: func(_ context.Context, n, i int) (keyholder.State, error) {
		if n < 4 && i == 0 {
			return keyholder.State{}, errNoReplica
		}
		return sealedState(), nil
	}}
	r.clock.fail = func(n int) error {
		r.meta.Keyholder.Replicas = []int{3, 1, 0}[n-1]
		r.save(t)
		return nil
	}
	got, err := r.wait(f)
	if err != nil || got.seen != storageSealed {
		t.Errorf("answer %+v, error %v", got, err)
	}
	want := []string{"1/0", "1/1", "2/0", "2/1", "2/2", "3/0"}
	for i := range replicaCount(r.meta) {
		want = append(want, fmt.Sprintf("4/%d", i))
	}
	if !slices.Equal(f.asked, want) || replicaCount(r.meta) < 2 {
		t.Errorf("asked %v; want %v", f.asked, want)
	}
}

// A replica that hangs is ended with its try, and the tries go on. The one
// that the bound ends says nothing of the replica, so the reason is the one
// before it.
func TestStorageWaitHangingReplica(t *testing.T) {
	try, bound := storageTryBound, storageWaitBound
	t.Cleanup(func() { storageTryBound, storageWaitBound = try, bound })

	r := newStorageWaitRig(t, true)
	storageTryBound = 20 * time.Millisecond
	hang := func(ctx context.Context, n, _ int) (keyholder.State, error) {
		if n < 3 {
			<-ctx.Done()
			return keyholder.State{}, ctx.Err()
		}
		return sealedState(), nil
	}
	f := &fakeWaitedReplicas{state: hang}
	if got, err := r.wait(f); err != nil || got.seen != storageSealed || f.tries != 3 {
		t.Errorf("after %d tries: answer %+v, error %v", f.tries, got, err)
	}

	// The real clock, and a second try that only the whole wait's bound ends.
	r = newStorageWaitRig(t, true)
	storageWaitClock = wallSettleClock
	pause := storageWaitPause
	t.Cleanup(func() { storageWaitPause = pause })
	storageWaitPause, storageTryBound, storageWaitBound = time.Millisecond, time.Minute, 300*time.Millisecond
	f = &fakeWaitedReplicas{state: func(ctx context.Context, n, i int) (keyholder.State, error) {
		if n == 1 {
			return keyholder.State{}, errNoReplica
		}
		<-ctx.Done()
		return keyholder.State{}, ctx.Err()
	}}
	got, err := r.wait(f)
	if err != nil || got.seen != storageNotSeen || !errors.Is(got.cause, errNoReplica) || f.tries != 2 {
		t.Errorf("after %d tries: answer %+v, error %v; want not seen, for the first try's reason", f.tries, got, err)
	}
}

// Through the opener the storage commands use, a real FatLine and two real
// replicas: they listen only from the third try on, as replicas do that wait
// for their grant, and then answer sealed. Its first reason carries no advice
// of the storage commands.
func TestStorageWaitThroughFatLine(t *testing.T) {
	r := newStorageWaitRig(t, true)
	mat, err := r.dir.LoadInstanceMTLS(storageWaitName)
	if err != nil {
		t.Fatal(err)
	}
	ports := twoPorts(t)
	r.serveTunnel(t, mat, mat.CACertPEM, ports)
	r.clock.fail = func(n int) error {
		if n == 2 {
			for _, addr := range ports {
				serveReplica(t, mat, mat.CACertPEM, addr)
			}
		}
		return nil
	}
	got, err := waitForStorage(t.Context(), r.env, storageWaitName, openKeyholder)
	if err != nil || got != (storageAnswer{seen: storageSealed}) {
		t.Fatalf("answer %+v, error %v", got, err)
	}
	if want := []string{"begin", "wait 1 10", "wait 2 10", "end"}; !slices.Equal(saidOfWait(t, r.errb.String()), want) {
		t.Errorf("lines\n%s\nwant %q", r.errb.String(), want)
	}
}

// A replica that takes the question over a real FatLine and never answers it
// holds up no try longer than the try's bound, and no wait once its context is
// cancelled: nothing on the way ends such a stream but this machine.
func TestStorageWaitSilentAfterItsHandshake(t *testing.T) {
	for _, row := range []struct {
		name       string
		try, bound time.Duration
		cancel     bool
	}{
		{name: "the try's bound", try: 300 * time.Millisecond, bound: 2 * time.Second},
		{name: "the whole wait's bound", try: time.Minute, bound: time.Second},
		{name: "a cancelled context", try: time.Minute, bound: time.Minute, cancel: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			try, bound, pause := storageTryBound, storageWaitBound, storageWaitPause
			t.Cleanup(func() { storageTryBound, storageWaitBound, storageWaitPause = try, bound, pause })
			r := newStorageWaitRig(t, true)
			storageWaitClock = wallSettleClock
			storageTryBound, storageWaitBound, storageWaitPause = row.try, row.bound, 50*time.Millisecond
			mat, err := r.dir.LoadInstanceMTLS(storageWaitName)
			if err != nil {
				t.Fatal(err)
			}
			ports := twoPorts(t)
			r.serveTunnel(t, mat, mat.CACertPEM, ports)
			asked := make(chan struct{}, 100)
			serveSilentReplica(t, mat, ports[0], asked)
			serveReplica(t, mat, mat.CACertPEM, ports[1])

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			type end struct {
				answer storageAnswer
				err    error
			}
			ended := make(chan end, 1)
			go func() {
				answer, err := waitForStorage(ctx, r.env, storageWaitName, openKeyholder)
				ended <- end{answer, err}
			}()
			select {
			case <-asked:
			case <-time.After(30 * time.Second):
				t.Fatal("the replica was never asked")
			}
			if row.cancel {
				cancel()
			}
			select {
			case got := <-ended:
				if row.cancel {
					if !errors.Is(got.err, context.Canceled) {
						t.Errorf("answer %+v, error %v; want the cancel", got.answer, got.err)
					}
					return
				}
				if got.err != nil || got.answer.seen != storageNotSeen || !errors.Is(got.answer.cause, context.DeadlineExceeded) {
					t.Errorf("answer %+v, error %v; want not seen, for a replica that took too long", got.answer, got.err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("the wait still hangs on a replica that says nothing")
			}
		})
	}
}

// A certificate that FatLine, or a replica behind it, refuses ends the wait,
// and one that this machine refuses does not: that one is a stranger's.
func TestStorageWaitRealCertificates(t *testing.T) {
	other, err := identity.Mint(storageWaitName)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		name  string
		serve func(*testing.T, *storageWaitRig, config.MTLSMaterial, []string)
		final bool
	}{
		{"FatLine refuses this machine's", func(t *testing.T, r *storageWaitRig, mat config.MTLSMaterial, ports []string) {
			r.serveTunnel(t, mat, other.CACertPEM, ports)
		}, true},
		{"a replica refuses this machine's", func(t *testing.T, r *storageWaitRig, mat config.MTLSMaterial, ports []string) {
			r.serveTunnel(t, mat, mat.CACertPEM, ports)
			serveReplica(t, mat, mat.CACertPEM, ports[0])
			serveReplica(t, mat, other.CACertPEM, ports[1])
		}, true},
		{"this machine refuses FatLine's", func(t *testing.T, r *storageWaitRig, mat config.MTLSMaterial, ports []string) {
			r.serveTunnel(t, toConfigMTLS(other), mat.CACertPEM, ports)
		}, false},
		{"this machine refuses a replica's", func(t *testing.T, r *storageWaitRig, mat config.MTLSMaterial, ports []string) {
			r.serveTunnel(t, mat, mat.CACertPEM, ports)
			serveReplica(t, mat, mat.CACertPEM, ports[0])
			serveReplica(t, toConfigMTLS(other), mat.CACertPEM, ports[1])
		}, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			bound := storageWaitBound
			t.Cleanup(func() { storageWaitBound = bound })
			storageWaitBound = 55 * time.Second // six tries of the fake clock, and more than they take
			r := newStorageWaitRig(t, true)
			mat, err := r.dir.LoadInstanceMTLS(storageWaitName)
			if err != nil {
				t.Fatal(err)
			}
			row.serve(t, r, mat, twoPorts(t))
			got, err := waitForStorage(t.Context(), r.env, storageWaitName, openKeyholder)
			if row.final {
				const want = "this machine's certificate was refused on the way to DataSphere's replicas: "
				if err == nil || !strings.HasPrefix(err.Error(), want) || kindOf(err) != kindTunnelUnreachable || strings.Contains(err.Error(), "'farcast") {
					t.Fatalf("answer %+v, error %v, kind %q; want %q", got, err, kindOf(err), want)
				}
				return
			}
			if err != nil || got.seen != storageNotSeen || got.cause == nil || len(r.clock.sleeps) != 5 {
				t.Fatalf("answer %+v, error %v, slept %v; want not seen after six tries", got, err, r.clock.sleeps)
			}
			if strings.Contains(got.cause.Error(), "'farcast") {
				t.Errorf("the cause names a command: %v", got.cause)
			}
		})
	}
}

// twoPorts are two free addresses of this machine that differ in their last
// digit, which is the replica's number, as FatLine's route needs them. They
// are below the ports a system hands out, so nothing takes one before its
// replica listens there.
func twoPorts(t *testing.T) []string {
	t.Helper()
	for range 200 {
		port := 20000 + 10*rand.IntN(2000)
		addrs := []string{fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf("127.0.0.1:%d", port+1)}
		if !slices.ContainsFunc(addrs, func(addr string) bool {
			l, err := net.Listen("tcp", addr)
			if err == nil {
				err = l.Close()
			}
			return err != nil
		}) {
			return addrs
		}
	}
	t.Fatal("no two free ports beside each other")
	return nil
}

// serveTunnel runs a real FatLine for the rig's instance with mat's server
// leaf, whose tunnel admits the clients of clientCA and leads to replicas, and
// records its address.
func (r *storageWaitRig) serveTunnel(t *testing.T, mat config.MTLSMaterial, clientCA []byte, replicas []string) {
	t.Helper()
	cert, err := tls.X509KeyPair(mat.ServerCertPEM, mat.ServerKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := dskeyholder.LoadCAPool(clientCA)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	srv, err := fatline.New(fatline.Config{
		TunnelListen: addr, Instance: storageWaitName, ServerCert: cert, ClientCA: pool, Endpoint: addr,
		StreamRoutes: []fatline.StreamRoute{{
			Name: keyholder.StreamRoute, Ordinals: len(replicas),
			Addr: strings.TrimSuffix(replicas[0], "0") + "{ordinal}",
		}},
		Logger: r.env.Log,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("FatLine: %v", err)
		}
	})
	for range 200 {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			_ = c.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.meta.Carrier.Endpoint = addr
	r.save(t)
}

// serveSilentReplica takes connections at addr as serveReplica's replica does,
// and tells asked of each request instead of answering it.
func serveSilentReplica(t *testing.T, mat config.MTLSMaterial, addr string, asked chan<- struct{}) {
	t.Helper()
	certPEM, keyPEM, err := identity.IssueKeyholderServer(mat.CACertPEM, mat.CAKeyPEM, storageWaitName)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := dskeyholder.LoadTLS(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := dskeyholder.LoadCAPool(mat.CACertPEM)
	if err != nil {
		t.Fatal(err)
	}
	l, err := tls.Listen("tcp", addr, dskeyholder.ControlTLS(cert, pool, dskeyholder.AllowPusher(storageWaitName)))
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	hs := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		asked <- struct{}{}
		<-release
	})}
	go func() { _ = hs.Serve(l) }()
	t.Cleanup(func() {
		close(release)
		_ = hs.Close()
	})
}

// serveReplica runs a real keyholder's control surface at addr, with a leaf
// of mat's CA, admitting the clients of clientCA.
func serveReplica(t *testing.T, mat config.MTLSMaterial, clientCA []byte, addr string) {
	t.Helper()
	certPEM, keyPEM, err := identity.IssueKeyholderServer(mat.CACertPEM, mat.CAKeyPEM, storageWaitName)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := dskeyholder.LoadTLS(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := dskeyholder.LoadCAPool(clientCA)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := dskeyholder.NewServer(dskeyholder.Config{
		Instance: storageWaitName,
		Vault:    dskeyholder.New(storageWaitName),
		Stores: func(datasphere.Scope) (*datasphere.Store, error) {
			return nil, errors.New("no provider in this test")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	l, err := tls.Listen("tcp", addr, dskeyholder.ControlTLS(cert, pool, dskeyholder.AllowPusher(storageWaitName)))
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv.ControlHandler()}
	go func() { _ = hs.Serve(l) }()
	t.Cleanup(func() { _ = hs.Close() })
}
