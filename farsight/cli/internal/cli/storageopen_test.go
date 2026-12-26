//go:build unix

package cli

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
)

// The opening of a new FarCast's storage (storageopen.go), against replicas
// that are datasphered's own vaults: what a replica takes, refuses and
// reports is the keyholder's own word.

// vaultReplicas are the replicas of name's keyholder.
type vaultReplicas struct {
	name string
	// pin is what a replica that starts reads as its key pin, and starts,
	// when set, what is done to it then.
	pin    func() string
	starts func(i int, v *dskeyholder.Vault)
	// asked and pushed, when set, run before replica i answers in try n; an
	// error of theirs is the call's.
	asked, pushed func(ctx context.Context, n, i int) error

	vaults map[int]*dskeyholder.Vault
	pushes []string // each push: "<replica> <intent>"
}

func (f *vaultReplicas) replica(i int) *dskeyholder.Vault {
	if f.vaults[i] == nil {
		f.restart(i)
	}
	return f.vaults[i]
}

// restart starts replica i, again where it was there: with no keys.
func (f *vaultReplicas) restart(i int) {
	if f.vaults == nil {
		f.vaults = map[int]*dskeyholder.Vault{}
	}
	f.vaults[i] = dskeyholder.NewWithPin(f.name, f.pin())
	if f.starts != nil {
		f.starts(i, f.vaults[i])
	}
}

func (f *vaultReplicas) state(ctx context.Context, n, i int) (keyholder.State, error) {
	if f.asked != nil {
		if err := f.asked(ctx, n, i); err != nil {
			return keyholder.State{}, err
		}
	}
	return f.says(i), nil
}

func (f *vaultReplicas) says(i int) keyholder.State {
	st := f.replica(i).State()
	return keyholder.State{Instance: f.name, Phase: string(st.Phase), Generation: st.Generation, HoldReason: st.HoldReason,
		Scopes: st.Scopes, Boot: st.Boot, Keys: st.Keys, Pin: &st.Pin}
}

func (f *vaultReplicas) unseal(ctx context.Context, n, i int, payload []byte, intent string) (keyholder.State, error) {
	f.pushes = append(f.pushes, strings.Join([]string{string(rune('0' + i)), intent}, " "))
	if f.pushed != nil {
		if err := f.pushed(ctx, n, i); err != nil {
			return keyholder.State{}, err
		}
	}
	b, err := datasphere.ParseBundle(payload)
	if err != nil {
		return keyholder.State{}, err
	}
	defer b.Zero()
	if err := f.replica(i).Unseal(b, dskeyholder.Intent(intent)); err != nil {
		code := ""
		for refusal, word := range map[error]string{
			dskeyholder.ErrOperatorHold: dskeyholder.CodeOperatorHold, dskeyholder.ErrAlreadyServing: dskeyholder.CodeAlreadyServing,
			dskeyholder.ErrNotServing: dskeyholder.CodeNotServing, dskeyholder.ErrBelowPin: dskeyholder.CodeBelowPin,
			dskeyholder.ErrPinUnreadable: dskeyholder.CodePinUnreadable, dskeyholder.ErrGenerationTooOld: dskeyholder.CodeGenerationOld,
			dskeyholder.ErrWouldDrop: dskeyholder.CodeWouldDrop,
		} {
			if errors.Is(err, refusal) {
				code = word
			}
		}
		return keyholder.State{}, &keyholder.Refusal{Ordinal: i, Code: code, Reason: err.Error(), Status: 409}
	}
	return f.says(i), nil
}

// openVault gives v keys, as an operator's unseal does.
func openVault(t *testing.T, v *dskeyholder.Vault, name string, keys datasphere.Keyring) {
	t.Helper()
	b, err := datasphere.NewBundle(name, v.State().Generation+1, keys.Scopes())
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unseal(b, dskeyholder.IntentOperator); err != nil {
		t.Fatal(err)
	}
}

// openRig is a run that has made all of prod and heard its replicas answer,
// and now opens its storage.
type openRig struct {
	*storageWaitRig
	run     *wholeRun
	tunnels *fakeWaitedReplicas
	fleet   *vaultReplicas
	keys    datasphere.Keyring
	// deploys is a cluster that must not be asked, until a test gives it a
	// StatefulSet.
	deploys *fakeCluster
}

func newOpenRig(t *testing.T, events bool, apps ...string) *openRig {
	t.Helper()
	r := &openRig{storageWaitRig: newStorageWaitRig(t, events), deploys: &fakeCluster{}}
	r.keys = scopedKeyring(t, r.dir, storageWaitName, "shop", apps...)
	r.fleet = &vaultReplicas{name: storageWaitName, pin: func() string { return pinFor(r.keys).Marshal() }}
	r.tunnels = &fakeWaitedReplicas{state: r.fleet.state, unseal: r.fleet.unseal}
	setFor(t, &openKeyholderDefault, r.tunnels.opener)
	was := *r.meta
	c := newWholeCommands()
	c.storage.deployer.newCluster = func(clusterRef) (clusterApplier, error) { return r.deploys, nil }
	c.kernel.deployer.newCluster = func(clusterRef) (clusterApplier, error) { return &fakeCluster{}, nil }
	r.run = &wholeRun{env: r.env, c: c, mode: consentConfirm, consent: writerConsent(consentConfirm, true), region: was.Region, endpoint: was.Endpoint, keyholder: partSealed,
		p: preparedWhole{work: &installWork{name: storageWaitName, meta: &was}, opens: true, applications: keyringApplications(r.keys), storage: &preparedStorageDeploy{}}}
	return r
}

// open is the opening as the run does it.
func (r *openRig) open(ctx context.Context) error {
	return r.run.part(ctx, wholePart{r.run.opens(), partDatasphered, atStorageOpen, r.run.open})
}

// holding is a keyring of the rig's instance with this many of its first
// applications, and the rig's own keys of them.
func (r *openRig) holding(t *testing.T, n int) datasphere.Keyring {
	t.Helper()
	k, err := datasphere.NewKeyring()
	for _, s := range r.keys.Scopes()[:n] {
		if err == nil {
			k, err = k.AddScope(s)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// How each opening ends: what is pushed and to whom, in how many tries, what
// the result says of the keyholder, and the one warning, which is a code
// alone under --events and gives a person the reason.
func TestStorageOpening(t *testing.T) {
	const all = 30 // the tries that 5 minutes hold
	both := []string{"0 restart-reseed", "1 restart-reseed"}
	starts := func(i int, do func(*testing.T, *openRig, *dskeyholder.Vault)) func(*testing.T, *openRig) {
		return func(t *testing.T, r *openRig) {
			r.fleet.starts = func(n int, v *dskeyholder.Vault) {
				if n == i {
					do(t, r, v)
				}
			}
		}
	}
	redeployed := func(settled func(n int) (bool, error)) func(*testing.T, *openRig) {
		return func(_ *testing.T, r *openRig) {
			r.run.p.storage.keyholderDeployed = true
			n := 0
			r.deploys.settled = func() (bool, error) { n++; return settled(n) }
		}
	}
	for _, row := range []struct {
		name   string
		apps   []string
		given  func(*testing.T, *openRig)
		tries  int
		pushes []string
		state  string
		code   string
		says   string
	}{
		{name: "a new instance", tries: 1, pushes: both, state: partUp},
		{name: "two applications' keys", apps: []string{"web", "board"}, tries: 1, pushes: both, state: partUp},
		{name: "sealed on purpose", apps: []string{"web"}, given: starts(1, func(_ *testing.T, _ *openRig, v *dskeyholder.Vault) { v.Seal(true, "the machines move") }),
			tries: 1, state: partSealed, code: warnStorageNotOpened,
			says: `Warning: somebody sealed the storage of "prod" on purpose (replica 1: the machines move), so this install left it sealed.`},
		{name: "sealed on purpose between the look and the push", given: func(_ *testing.T, r *openRig) {
			r.fleet.pushed = func(_ context.Context, _, i int) error {
				if i == 1 {
					r.fleet.replica(1).Seal(true, "")
				}
				return nil
			}
		}, tries: 1, pushes: both, state: partStarting, code: warnStorageNotOpened,
			says: `Warning: somebody sealed the storage of "prod" on purpose (replica 1), so this install left it sealed.`},
		{name: "sealed on purpose after the push", given: func(_ *testing.T, r *openRig) {
			looks := 0
			r.fleet.asked = func(_ context.Context, _, i int) error {
				if looks += i; i == 1 && looks == 2 {
					r.fleet.replica(1).Seal(true, "")
				}
				return nil
			}
		}, tries: 1, pushes: both, state: partStarting, code: warnStorageNotOpened,
			says: `Warning: somebody sealed the storage of "prod" on purpose (replica 1), so this install left it sealed.`},
		{name: "a replica that serves the same keys", apps: []string{"web"},
			given: starts(0, func(t *testing.T, r *openRig, v *dskeyholder.Vault) { openVault(t, v, storageWaitName, r.keys) }),
			tries: 1, pushes: both[1:], state: partUp},
		{name: "a replica that serves fewer applications", apps: []string{"web", "board"},
			given: func(t *testing.T, r *openRig) {
				old := r.holding(t, 1)
				r.fleet.pin = func() string { return pinFor(old).Marshal() }
				starts(0, func(t *testing.T, _ *openRig, v *dskeyholder.Vault) { openVault(t, v, storageWaitName, old) })(t, r)
			},
			tries: 1, pushes: both[1:], state: partStarting, code: warnStorageNotOpened,
			says: `Warning: the storage of "prod" is open on 1 of 2 replicas: ` + msgFreshServing},
		{name: "a replica that serves older keys", apps: []string{"web"},
			given: func(t *testing.T, r *openRig) {
				old := r.keys
				var err error
				if r.keys, _, err = old.RotateScopeKEKs(); err != nil {
					t.Fatal(err)
				}
				saveKeyring(t, r.dir, storageWaitName, r.keys)
				r.fleet.pin = func() string { return pinFor(old).Marshal() }
				starts(0, func(t *testing.T, _ *openRig, v *dskeyholder.Vault) { openVault(t, v, storageWaitName, old) })(t, r)
			},
			tries: 1, state: partStarting, code: warnStorageNotOpened,
			says: `Warning: the storage of "prod" is not open: ` + msgFreshServing},
		{name: "no key pin", given: func(_ *testing.T, r *openRig) { r.fleet.pin = func() string { return "" } },
			tries: 1, state: partSealed, code: warnStorageNotOpened,
			says: `Warning: the storage of "prod" is not open: replica 0 enforces no key pin that it can read, so no key was sent`},
		{name: "a key pin that a replica cannot read", given: func(_ *testing.T, r *openRig) {
			good, n := r.fleet.pin, 0
			r.fleet.pin = func() string {
				if n++; n == 2 {
					return "{"
				}
				return good()
			}
		}, tries: 1, state: partSealed, code: warnStorageNotOpened, says: "replica 1 enforces no key pin that it can read"},
		{name: "a keyring behind the key pin", apps: []string{"web"}, given: func(_ *testing.T, r *openRig) {
			r.fleet.pin = func() string { return `{"version":1,"require":["0123456789abcdef"],"retired":[]}` }
		}, tries: 1, state: partSealed, code: warnStorageNotOpened, says: "replica 0 enforces the instance's key pin, and "},
		{name: "a key pin that moves between the look and the push", apps: []string{"web"}, given: func(_ *testing.T, r *openRig) {
			r.fleet.pushed = func(_ context.Context, _, i int) error {
				return &keyholder.Refusal{Ordinal: i, Code: dskeyholder.CodeBelowPin, Reason: "below", Status: 409}
			}
		}, tries: 1, pushes: both[:1], state: partSealed, code: warnStorageNotOpened,
			says: `Warning: the storage of "prod" is not open: replica 0 enforces the instance's key pin, and this keyring is below it (replica 0 refused: below).`},
		{name: "replicas that fall silent after the wait saw them open", given: func(_ *testing.T, r *openRig) {
			r.run.keyholder = partUp
			r.fleet.asked = func(context.Context, int, int) error { return errNoReplica }
		}, tries: all, state: partStarting, code: warnStorageNotOpened,
			says: `Warning: the storage of "prod" is not open: not every replica was open within 5 minutes: ` + errNoReplica.Error()},
		{name: "another application than the plan's", apps: []string{"web"}, given: func(t *testing.T, r *openRig) {
			scopedKeyring(t, config.Dir(t.TempDir()), "other", "shop") // nothing of this machine's
			r.run.p.applications = []string{"shop/board"}
		}, state: partSealed, code: warnStorageNotOpened, says: `Warning: the storage of "prod" is not open: ` + msgOpenScopesMoved},
		{name: "a replica that restarts between", apps: []string{"web"}, given: func(_ *testing.T, r *openRig) {
			r.fleet.pushed = func(_ context.Context, n, i int) error {
				if n == 1 && i == 1 {
					r.fleet.restart(0)
				}
				return nil
			}
		}, tries: 2, pushes: append(slices.Clone(both), both[0]), state: partUp},
		{name: "a replica that is silent at first", given: func(_ *testing.T, r *openRig) {
			r.fleet.asked = func(_ context.Context, n, i int) error {
				if n < 3 && i == 1 {
					return errNoReplica
				}
				return nil
			}
		}, tries: 3, pushes: both, state: partUp},
		{name: "a tunnel that is down at first", given: func(_ *testing.T, r *openRig) {
			r.tunnels.open = func(_ context.Context, n int) error {
				if n == 1 {
					return errNoReplica
				}
				return nil
			}
		}, tries: 2, pushes: both, state: partUp},
		{name: "a replica that stays silent", given: func(_ *testing.T, r *openRig) {
			r.fleet.asked = func(_ context.Context, _, i int) error {
				if i == 1 {
					return errNoReplica
				}
				return nil
			}
		}, tries: all, state: partSealed, code: warnStorageNotOpened,
			says: `Warning: the storage of "prod" is not open: not every replica was open within 5 minutes: ` + errNoReplica.Error()},
		{name: "a replica that no push reaches", given: func(_ *testing.T, r *openRig) {
			r.fleet.pushed = func(_ context.Context, _, i int) error {
				if i == 1 {
					return errNoReplica
				}
				return nil
			}
		}, tries: all, pushes: append([]string{both[0]}, slices.Repeat(both[1:], all)...), state: partStarting, code: warnStorageNotOpened,
			says: `Warning: the storage of "prod" is open on 1 of 2 replicas: not every replica was open within 5 minutes: ` + errNoReplica.Error()},
		{name: "a replica that refuses the push", given: func(_ *testing.T, r *openRig) {
			r.fleet.pushed = func(_ context.Context, _, i int) error {
				if i == 1 {
					return &keyholder.Refusal{Ordinal: 1, Code: "permission", Reason: "not \x1b[2Jthis one", Status: 403}
				}
				return nil
			}
		}, tries: 1, pushes: both, state: partStarting, code: warnStorageNotOpened,
			says: `Warning: the storage of "prod" is open on 1 of 2 replicas: replica 1 refused: "not \x1b[2Jthis one"`},

		{name: "a redeploy that settles", given: redeployed(func(n int) (bool, error) { return n == 3, nil }), tries: 3, pushes: both, state: partUp},
		{name: "a redeploy that does not settle", given: redeployed(func(int) (bool, error) { return false, nil }), tries: all, pushes: both,
			state: partStarting, code: warnStorageNotOpened,
			says: `Warning: the storage of "prod" is open on 2 of 2 replicas: not every replica was open within 5 minutes: ` + msgOpenReplacing},
		{name: "a redeploy that cannot be looked at", given: redeployed(func(int) (bool, error) { return false, errEventCause }), tries: 1, pushes: both,
			state: partUp, code: warnRolloutUnfinished, says: "comes back sealed: " + errEventCause.Error()},
		{name: "a redeploy that replaces a replica that serves", apps: []string{"web", "board"}, given: func(t *testing.T, r *openRig) {
			redeployed(func(int) (bool, error) { return true, nil })(t, r)
			old, first := r.holding(t, 1), true
			r.fleet.pin = func() string { return pinFor(old).Marshal() }
			starts(0, func(t *testing.T, _ *openRig, v *dskeyholder.Vault) {
				if first {
					openVault(t, v, storageWaitName, old)
				}
				first = false
			})(t, r)
			r.clock.fail = func(int) error { r.fleet.restart(0); return nil }
		}, tries: 2, pushes: []string{both[1], both[0]}, state: partUp},
	} {
		for _, events := range []bool{true, false} {
			t.Run(row.name+map[bool]string{true: ", for the app", false: ", for a person"}[events], func(t *testing.T) {
				r := newOpenRig(t, events, row.apps...)
				if row.given != nil {
					row.given(t, r)
				}
				if err := r.open(t.Context()); err != nil {
					t.Fatalf("the opening stopped: %v", err)
				}
				if r.run.keyholder != row.state || r.tunnels.tries != row.tries || r.tunnels.closed+btoi(row.name == "a tunnel that is down at first") != row.tries {
					t.Errorf("the keyholder is %s after %d tries, %d of them closed; want %s after %d", r.run.keyholder, r.tunnels.tries, r.tunnels.closed, row.state, row.tries)
				}
				if !slices.Equal(r.fleet.pushes, row.pushes) {
					t.Errorf("pushed %q; want %q", r.fleet.pushes, row.pushes)
				}
				if row.state == partUp {
					for i := range 2 {
						if st := r.fleet.says(i); st.Sealed() || !sameKeys(st.Keys, heldKeys(r.keys)) {
							t.Errorf("replica %d is %s, and holds this machine's keys: %t", i, st.Phase, sameKeys(st.Keys, heldKeys(r.keys)))
						}
					}
				}
				said := r.errb.String()
				if !events {
					if n := strings.Count(said, "Warning: "); n != btoi(row.says != "") || !strings.Contains(said, row.says) {
						t.Errorf("a person reads\n%swant one warning that says %q", printable(said), row.says)
					}
					if n := strings.Count(said, "not all open yet; trying again for up to 5 minutes"); n != btoi(row.tries > 1) {
						t.Errorf("a person reads %d times that it is tried again", n)
					}
					return
				}
				want := []string{"storage.unseal datasphered begin"}
				if row.state == partUp {
					want = append(want, "storage.unseal datasphered end")
				}
				if row.code != "" {
					want = append(want, "! "+row.code)
				}
				if got := told(eventLines(t, said)); !slices.Equal(got, want) {
					t.Errorf("the app reads %q; want %q", got, want)
				}
				secrets := []string{"shop", "web", "board", "machines", "replica", "keyring", "sealed", errNoReplica.Error(), errEventCause.Error()}
				for _, ids := range heldKeys(r.keys) {
					secrets = append(secrets, ids...)
				}
				quotesNoneOf(t, "a line of --events", said, secrets)
			})
		}
	}
}

// While a push is under way the app hears that the opening is, and when
// farcast gives it up.
func TestStorageOpeningBeats(t *testing.T) {
	tick := handTicks(t)
	r := newOpenRig(t, true)
	r.fleet.pushed = func(_ context.Context, _, i int) error {
		if i == 1 {
			tick()
		}
		return nil
	}
	if err := r.open(t.Context()); err != nil {
		t.Fatal(err)
	}
	lines := eventLines(t, r.errb.String())
	if got := told(lines); !slices.Equal(got, []string{"storage.unseal datasphered begin", "storage.unseal datasphered wait", "storage.unseal datasphered end"}) {
		t.Fatalf("said %q", got)
	}
	if until := lines[1].Until; until == nil || time.Time(*until).Sub(time.Time(lines[0].At)) != 5*time.Minute {
		t.Errorf("the wait ends at %v", until)
	}
}

// Each push stands in this machine's ledger as what it was, a re-seed, and the
// generation the replicas took in the record.
func TestStorageOpeningIsWrittenDown(t *testing.T) {
	r := newOpenRig(t, false, "web")
	if err := r.open(t.Context()); err != nil {
		t.Fatal(err)
	}
	entries, err := keyholder.ReadLedger(r.dir.InstanceUnsealLedgerPath(storageWaitName))
	if err != nil || len(entries) != 2 {
		t.Fatalf("the ledger holds %d entries, %v; want 2", len(entries), err)
	}
	for i, e := range entries {
		if e.Ordinal != i || e.Intent != "restart-reseed" || e.Result != "ok" || e.Generation != 1 || e.Boot != r.fleet.says(i).Boot {
			t.Errorf("entry %d is %+v", i, e)
		}
	}
	if meta := loadedRecord(t, r.dir, storageWaitName); meta.Keyholder.Generation != 1 {
		t.Errorf("the record's generation is %d; want 1", meta.Keyholder.Generation)
	}
}

// A generation that the record could not take is a warning, and the storage
// is open.
func TestStorageOpeningNotRecorded(t *testing.T) {
	m3b13bNotRoot(t)
	for _, events := range []bool{true, false} {
		r := newOpenRig(t, events)
		at := r.dir.InstancePath(storageWaitName)
		r.fleet.pushed = func(context.Context, int, int) error { return os.Chmod(at, 0o500) }
		err := r.open(t.Context())
		if cerr := os.Chmod(at, 0o700); cerr != nil {
			t.Fatal(cerr)
		}
		if err != nil || r.run.keyholder != partUp {
			t.Errorf("the opening ended %s, %v", r.run.keyholder, err)
		}
		if said := r.errb.String(); events && !slices.Contains(told(eventLines(t, said)), "! "+warnNotRecorded) || !events && !strings.Contains(said, "Warning: the keyholder took generation 1 but recording it failed") {
			t.Errorf("said\n%s", printable(said))
		}
	}
}

// ^C, a certificate that is refused, and a record that a release marked stop
// the run, whoever meets them: nothing more is tried, and the phase has no
// end.
func TestStorageOpeningStops(t *testing.T) {
	refused := &net.OpError{Op: "remote error", Err: errors.New("tls: unknown certificate authority")}
	for _, row := range []struct {
		name  string
		given func(t *testing.T, r *openRig, cancel func())
		says  string
		tries int
	}{
		{"^C at a push", func(_ *testing.T, r *openRig, cancel func()) {
			r.fleet.pushed = func(ctx context.Context, _, _ int) error { cancel(); return ctx.Err() }
		}, "stopped opening the storage: context canceled", 1},
		{"^C between two tries", func(_ *testing.T, r *openRig, cancel func()) {
			r.fleet.asked = func(context.Context, int, int) error { return errNoReplica }
			r.clock.fail = func(int) error { cancel(); return context.Canceled }
		}, "stopped opening the storage: context canceled", 1},
		{"the certificate, at the tunnel", func(_ *testing.T, r *openRig, _ func()) {
			r.tunnels.open = func(context.Context, int) error { return refused }
		}, "this machine's certificate was refused", 1},
		{"the certificate, at a replica", func(_ *testing.T, r *openRig, _ func()) {
			r.fleet.asked = func(_ context.Context, _, i int) error {
				if i == 1 {
					return refused
				}
				return nil
			}
		}, "this machine's certificate was refused", 1},
		{"a release", func(t *testing.T, r *openRig, _ func()) {
			r.fleet.asked = func(context.Context, int, int) error {
				r.meta.Status = config.InstanceDeleting
				r.save(t)
				return errNoReplica
			}
		}, "was released while this run was making its parts", 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newOpenRig(t, true)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			row.given(t, r, cancel)
			err := r.open(ctx)
			if err == nil || !strings.Contains(err.Error(), row.says) || r.tunnels.tries != row.tries || r.out.Len() != 0 {
				t.Errorf("the opening ended with %v after %d tries", err, r.tunnels.tries)
			}
			if got := told(eventLines(t, r.errb.String())); !slices.Equal(got, []string{"storage.unseal datasphered begin"}) {
				t.Errorf("said %q", got)
			}
		})
	}
}

// Only a plan that deploys the keyholder opens the storage: not --yes, none
// of the four commands, and no plan of another part, which leaves the
// opening to the operator.
func TestOnlyAPlanOfTheKeyholderOpens(t *testing.T) {
	r := newWholeRig(t)
	f := r.answers(t, "restart-sealed")
	r.clusterAlone(t)
	for _, step := range wholeSteps[1:5] {
		r.planAndConfirm(t, step.line...)
		if f.unsealed != 0 {
			t.Fatalf("%v opened the storage", step.line)
		}
	}
	stdout, stderr, code := r.confirm(t, nil)
	if got := wholeResult(t, stdout, stderr, code); f.unsealed != 0 || states(got)[5] != "keyholder sealed" {
		t.Errorf("a plan of the reader's read of the bucket pushed %d times, and says %q", f.unsealed, states(got))
	}
}
