package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// The operator's rule of 2026-12-05 for the storage key rotate behaviours
// M3b.8's review rounds 8 to 11 found (design §20, "Older behaviours";
// §21): rotate's final pin, the one that retires the old keys, needs a
// replica using the new keys. After a hand-over that left them in use on
// none, this machine put back on its old keys or not, it is not written,
// and nothing of it is read.

// oldScopeKeys is each application scope's key a keyring writes under: the
// keys a rotation from it puts out of use.
func oldScopeKeys(k datasphere.Keyring) map[datasphere.KeyID]bool {
	old := map[datasphere.KeyID]bool{}
	for _, s := range k.Scopes() {
		old[s.Keyring().KEKs()[0].ID] = true
	}
	return old
}

// retiresAny names the first key of old that pin retires, or "".
func retiresAny(pin *dskeyholder.Pin, old map[datasphere.KeyID]bool) string {
	if pin == nil {
		return ""
	}
	for _, id := range pin.Retired {
		if old[id] {
			return id.String()
		}
	}
	return ""
}

// §20's first rotate bullet. Every replica refuses the push that would have
// it use the new keys, and one cannot then be asked what it holds, so this
// machine stays on the new keys
// (TestARotationIsNotUndoneOnAnAnswerItCouldNotConfirm) while every replica
// writes under the old ones. The final pin is not written, under --confirm
// or --yes: the pin stays the hold, which requires the new keys and retires
// none of the old, and so does every replica's. The pin line says why, in
// the words of the run's path — under --confirm A23-11's, the outcome being
// that this machine stays on keys no replica writes under, never "put back"
// — and names storage key pin for once the keys settle. The keyholder line
// says this machine stays on the new keys, and nowhere that they are unused
// here.
func TestRotateWritesNoFinalPinWhileNoReplicaUsesTheNewKeys(t *testing.T) {
	settle := pinRemedy(writeName) + " writes it once the keys settle"
	for _, tc := range []struct {
		name string
		pin  string
	}{
		{"--confirm", fmt.Sprintf(msgRotateUnplanned, outcomeStayed, settle)},
		{"--yes", fmt.Sprintf(msgRotateNotInUse, outcomeStayed, settle)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRotateRig(t, backdatedApps)
			before := liveKeyring(t, r.dir, writeName)
			flags := []string{"--yes"}
			if tc.name == "--confirm" {
				flags = []string{"--confirm", r.plan(t).Digest}
			}
			r.kh = &bothRefuseOneGoesQuiet{fakeStateKeyholder: r.fleet}
			stdout, stderr, err := r.run(t, flags...)
			var unfinished rotationUnfinished
			if !errors.As(err, &unfinished) || kindOf(classified(err)) != kindInternal || exitCodeOf(err) != 1 {
				t.Fatalf("rotate %s = %v (kind %s); want an unfinished rotation, internal\n%s", tc.name, err, kindOf(classified(err)), stderr)
			}
			res := rotated(t, stdout)
			if res.Active || scopeKEK(liveKeyring(t, r.dir, writeName)) == scopeKEK(before) {
				t.Fatalf("guard: the result is %+v; want the new keys in use on no replica, and this machine on them", res)
			}
			if res.Pin != tc.pin {
				t.Errorf("the pin line is %q;\nwant %q", res.Pin, tc.pin)
			}
			old := oldScopeKeys(before)
			if len(r.writes) != 1 {
				t.Errorf("wrote the pin %d times; want the hold alone", len(r.writes))
			}
			stored := r.ps.pin(t)
			if id := retiresAny(&stored, old); id != "" {
				t.Errorf("the pin %s retires %s, which every replica still writes under", stored.Marshal(), id)
			}
			for i := range 2 {
				if id := retiresAny(r.fleet.replica(i).pin, old); id != "" {
					t.Errorf("replica %d enforces a pin retiring %s, the key it writes under", i, id)
				}
			}
			if strings.Contains(res.Keyholder, "this machine included") || strings.Contains(res.Keyholder, "unused everywhere") ||
				!strings.Contains(res.Keyholder, "this machine's keyring stays on them: a replica that refused them did not say afterwards what it holds") {
				t.Errorf("the keyholder line is %q; want it to say this machine stays on the new keys, and nowhere that they are unused here", res.Keyholder)
			}
		})
	}
}

// The rule before the new keys are ever put in use. A replica that does not
// answer is never pushed, so it misses the hold, and the hand-over stops
// there. An interactive or --yes rotation then writes no pin at all, as
// --confirm writes none (TestRotateConfirmPutBackWritesNoUnplannedPin): a
// pin from this keyring would require the new keys, which that replica does
// not hold. The pin line says the new keys are in use on no replica, the
// replicas never having taken the held keys.
func TestRotateYesWritesNoPinAfterAHoldAReplicaMissed(t *testing.T) {
	r := newRotateRig(t, backdatedApps)
	r.kh = &flakyKeyholder{fakeStateKeyholder: r.fleet, silent: map[int]bool{1: true}}
	stdout, stderr, err := r.run(t, "--yes")
	var unfinished rotationUnfinished
	if !errors.As(err, &unfinished) || kindOf(classified(err)) != kindInternal || exitCodeOf(err) != 1 {
		t.Fatalf("rotate --yes with a replica silent = %v (kind %s); want an unfinished rotation, internal\n%s", err, kindOf(classified(err)), stderr)
	}
	res := rotated(t, stdout)
	if res.Active {
		t.Fatalf("guard: the result is %+v; want the new keys in use on no replica", res)
	}
	if len(r.writes) != 0 || r.ps.exists {
		t.Errorf("wrote the pin %d times, and it is %q; want none written", len(r.writes), r.ps.value)
	}
	if want := fmt.Sprintf(msgRotateNotInUse, outcomeNeverHeld, pinRemedy(writeName)+" writes it once the keys settle"); res.Pin != want {
		t.Errorf("the pin line is %q;\nwant %q", res.Pin, want)
	}
}

// touchesOnRaise is a fleet on which, as it is first handed a pin live —
// the hold — another command writes keys.yaml (touch).
type touchesOnRaise struct {
	*fakeStateKeyholder
	touch func()
}

func (f *touchesOnRaise) RaisePin(ctx context.Context, i int, pin string, replace bool) (keyholder.State, error) {
	if f.touch != nil {
		f.touch()
		f.touch = nil
	}
	return f.fakeStateKeyholder.RaisePin(ctx, i, pin, replace)
}

// Every replica takes the new keys to hold and the hold is written, but
// another command writes keys.yaml as the hold is handed over live, so this
// machine cannot save its keyring with the new keys in use, and they are
// never put in use (heldUnrecorded). That is not a replica's refusal, nor
// keys the replicas never took: the pin line, under --confirm and --yes,
// names it as it is, and no final pin is written.
func TestRotateNamesAKeyringItCouldNotRecordAsSuch(t *testing.T) {
	settle := pinRemedy(writeName) + " writes it once the keys settle"
	for _, tc := range []struct {
		name string
		pin  string
	}{
		{"--confirm", fmt.Sprintf(msgRotateUnplanned, outcomeUnrecorded, settle)},
		{"--yes", fmt.Sprintf(msgRotateNotInUse, outcomeUnrecorded, settle)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRotateRig(t, backdatedApps)
			flags := []string{"--yes"}
			if tc.name == "--confirm" {
				flags = []string{"--confirm", r.plan(t).Digest}
			}
			path := r.dir.InstanceKeyringPath(writeName)
			r.kh = &touchesOnRaise{fakeStateKeyholder: r.fleet, touch: func() {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
					t.Fatal(err)
				}
			}}
			stdout, stderr, err := r.run(t, flags...)
			var unfinished rotationUnfinished
			if !errors.As(err, &unfinished) || kindOf(classified(err)) != kindInternal || exitCodeOf(err) != 1 {
				t.Fatalf("rotate %s = %v (kind %s); want an unfinished rotation, internal\n%s", tc.name, err, kindOf(classified(err)), stderr)
			}
			res := rotated(t, stdout)
			if res.Active || !strings.Contains(res.Keyholder, "this machine could not save its keyring with them in use") {
				t.Fatalf("guard: the result is %+v; want the keys held, this machine unable to record them in use", res)
			}
			if res.Pin != tc.pin {
				t.Errorf("the pin line is %q;\nwant %q", res.Pin, tc.pin)
			}
			if len(r.writes) != 1 {
				t.Errorf("wrote the pin %d times; want the hold alone", len(r.writes))
			}
		})
	}
}

// putsBackAndMoves is a fleet that refuses the push that would have both
// replicas use the new keys, after taking them to hold, and that, as it is
// first handed a pin live — the hold — has another writer move the
// instance's pin (move).
type putsBackAndMoves struct {
	*flakyKeyholder
	move func()
}

func (m *putsBackAndMoves) RaisePin(ctx context.Context, i int, pin string, replace bool) (keyholder.State, error) {
	if m.move != nil {
		m.move()
		m.move = nil
	}
	return m.flakyKeyholder.RaisePin(ctx, i, pin, replace)
}

// §20's second rotate bullet. Under --confirm, a hand-over that put this
// machine back on its old keys ends in A23-11's put-back line, whatever the
// pin does after the hold: the final pin is not read. A pin that can no
// longer be read is not pinNotWrittenLine's "NOT written", and one another
// writer moved after the hold is not plan_changed: the keys are held and in
// use on no replica, the rotation is unfinished, internal, and nothing is
// written over the other writer's pin.
func TestRotateConfirmAfterAPutBackReadsNoFinalPin(t *testing.T) {
	want := fmt.Sprintf(msgRotateUnplanned, outcomePutBack, pinRemedy(writeName)+" writes it once the keys settle")
	putBack := func(base *fakeStateKeyholder) *flakyKeyholder {
		return &flakyKeyholder{fakeStateKeyholder: base, refuseNth: map[int]int{0: 2, 1: 2}}
	}
	for _, name := range []string{"the pin unreadable after the hold", "the pin moved after the hold"} {
		t.Run(name, func(t *testing.T) {
			r := newRotateRig(t, twoKeyApps)
			before := liveKeyring(t, r.dir, writeName)
			doc := r.plan(t)
			var other string
			if name == "the pin unreadable after the hold" {
				r.kh = putBack(r.fleet)
				r.beforeWrite = func(n int) {
					if n == 1 {
						r.ps.failRead = errors.New("the credentials have expired")
					}
				}
			} else {
				r.kh = &putsBackAndMoves{flakyKeyholder: putBack(r.fleet), move: func() {
					// The other writer's pin retires a key no keyring here
					// holds, so it leaves the put-back alone.
					other = r.ps.pin(t).Union(dskeyholder.Pin{Retired: []datasphere.KeyID{foreignID(t)}}).Marshal()
					r.ps.set(other)
				}}
			}
			stdout, stderr, err := r.run(t, "--confirm", doc.Digest)
			var unfinished rotationUnfinished
			if !errors.As(err, &unfinished) || kindOf(classified(err)) != kindInternal || exitCodeOf(err) != 1 {
				t.Fatalf("--confirm, %s = %v (kind %s); want an unfinished rotation, internal\n%s", name, err, kindOf(classified(err)), stderr)
			}
			if scopeKEK(liveKeyring(t, r.dir, writeName)) != scopeKEK(before) {
				t.Fatal("guard: this machine was not put back on its old keys")
			}
			if res := rotated(t, stdout); res.Active || res.Pin != want {
				t.Errorf("the result is active %v, its pin line %q;\nwant not active, %q", res.Active, res.Pin, want)
			}
			if len(r.writes) != 1 {
				t.Errorf("wrote the pin %d times; want the hold alone", len(r.writes))
			}
			r.ps.failRead = nil
			if other != "" && r.ps.value != other {
				t.Errorf("the pin is %s; want the other writer's, %s", r.ps.value, other)
			}
		})
	}
}

// §20's first rotate bullet, the keyring not put back: a hand-over that left
// the new keys in use on no replica, where putting this machine back was
// refused (another command wrote keys.yaml), says this machine writes under
// the new keys, and nowhere that they are unused here; and, as the keys are
// in use on no replica, writes no final pin.
func TestRotateNotPutBackSaysThisMachineWritesUnderTheNewKeys(t *testing.T) {
	dir, meta, env, sees, before := backdatedInstance(t, "p801", "alpha")
	base := servingFleet(t, env, meta, dir)
	env.Printer = &output.Printer{Mode: output.ModeJSON, Out: sees.out, Err: sees.err}
	path := dir.InstanceKeyringPath("p801")
	fleet := &pushesThen{flakyKeyholder: &flakyKeyholder{fakeStateKeyholder: base, refuseNth: map[int]int{0: 2, 1: 2}}, at: 3, then: func() {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}}
	rotateWith(t, env, "p801", fleet)
	var res keyRotateResult
	if err := json.Unmarshal(sees.out.Bytes(), &res); err != nil {
		t.Fatalf("the result does not decode (%v):\n%s", err, sees.out)
	}
	if res.Active || !strings.Contains(res.Keyholder, "This machine's keyring could NOT be put back (") {
		t.Fatalf("guard: the result is %+v; want the keys in use on no replica, and this machine not put back", res)
	}
	if strings.Contains(res.Keyholder, "this machine included") || strings.Contains(res.Keyholder, "unused everywhere") {
		t.Errorf("the keyholder line is %q; want nowhere that the new keys are unused here", res.Keyholder)
	}
	if want := fmt.Sprintf(msgRotateNotInUse, outcomeStayed, pinRemedy("p801")+" writes it once the keys settle"); res.Pin != want {
		t.Errorf("the pin line is %q;\nwant %q", res.Pin, want)
	}
	stored := pinStoreOf(dir, "p801").pin(t)
	if id := retiresAny(&stored, oldScopeKeys(before)); id != "" {
		t.Errorf("the pin retires %s, which every replica still writes under", id)
	}
}

// §20's rotate bullets, the words: rotate's help says the final pin needs a
// replica using the new keys, in every run, and no longer that a rotation
// the replicas did not take as planned leaves the new keys held, as if this
// machine could not be on them.
func TestRotateUsageSaysTheFinalPinNeedsAReplicaOnTheNewKeys(t *testing.T) {
	flat := strings.Join(strings.Fields((&keyRotateCommand{}).Usage()), " ")
	for _, want := range []string{
		"retires the old ones once the new ones are in use on some replica.",
		"A rotation whose new keys no replica uses retires nothing, in every run: the pin moves no further than the one that holds them.",
		"A rotation the replicas did not take as planned writes no further pin, reading none, and exits non-zero, as an interactive one does: " +
			"the new keys stay held, and in use on this machine only where it could not go back to the old ones, which the result says.",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("storage key rotate's usage does not say %q", want)
		}
	}
	if strings.Contains(flat, "leaves the new keys held, writes no further pin") {
		t.Error("storage key rotate's usage still says a rotation the replicas did not take as planned leaves the new keys held")
	}
}
