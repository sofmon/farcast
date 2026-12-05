package cli

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// storage key rotate's Usage scopes A23-45's tolerance to the runs that
// have it (ADR 0024 M3b.8, review rounds 6 and 7):
//   - under --yes and in an interactive run whose pin no reader read before
//     its question, a pin that cannot be read or written does not stop the
//     rotation; with an application scope the run exits non-zero and
//     'farcast storage key pin' writes the pin afterwards, and with none no
//     pin moves;
//   - under --confirm, and after an interactive yes to a plan the reader
//     read, a writer that will not open, or that cannot read the cluster or,
//     with an application scope, the pin, refuses the rotation before
//     anything is minted; a hold pin it cannot write stops it with the new
//     keys held and not in use; once the new keys are in use, a final pin it
//     cannot read or write leaves them in use and the run exits non-zero.
//
// A pin another writer moved after the hold is plan_changed with the final
// pin not written once the new keys are in use (review round 9, R9-2). No
// sentence says the tolerance holds in every interactive run.
func TestM3b8fRotateUsageScopesThePinTolerance(t *testing.T) {
	flat := strings.Join(strings.Fields((&keyRotateCommand{}).Usage()), " ")
	for _, want := range []string{
		"Past those checks, under --yes, and in an interactive run whose pin no reader read before its question, a pin that cannot be read or written does not stop the rotation",
		"the rotation still happens and, with an application scope, this exits non-zero and 'farcast storage key pin' writes it afterwards; with none, no pin moves",
		"Under --confirm, and after an interactive yes to a plan the reader read, a writer that will not open, or that cannot read the cluster or, with an application scope, the pin, refuses the rotation before anything is minted",
		"a hold pin it cannot write stops the rotation with the new keys held and not in use",
		"once the new keys are in use, a final pin it cannot read or write leaves them in use, this exits non-zero, and 'farcast storage key pin' writes it afterwards",
		"one moved after it, once the new keys are in use, is plan_changed with the final pin not written",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("storage key rotate's usage does not say %q", want)
		}
	}
	if strings.Contains(flat, "in an interactive or --yes run, a pin") {
		t.Errorf("storage key rotate's usage still says the pin's tolerance holds in every interactive run")
	}
}

// With a keyholder deployed and the real writer, a credentials.yaml that
// is present and does not parse (a writer key present and unusable, which
// writerReadyHere's stat passes) is told by the path the run took (ADR 0024
// M3b.8, A23-45; review round 6):
//   - answered y to a plan the reader read: the writer's open refuses the
//     rotation, credential_missing, exit 1, before anything is minted and
//     before any keyholder is called;
//   - answered y with no reader route, and under --yes: the pin is not
//     reached, the rotation still happens, and the run exits non-zero
//     saying the pin was not written.
func TestM3b8fRotateToleratesAnUnusableWriterKeyOnlyWhereNoReaderReadThePin(t *testing.T) {
	for _, row := range []struct {
		name     string
		noReader bool
		flags    []string
		rotates  bool
	}{
		{"answered y, the reader read the plan", false, nil, false},
		{"answered y, no reader route", true, nil, true},
		{"--yes", false, []string{"--yes"}, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newRotateRig(t, backdatedApps)
			m3b8fUnusableWriterKey(t, r)
			if row.noReader {
				m3b8bNoReaderRoute(t, r.dir, writeName)
			}
			before := keyringBytes(t, r.dir, writeName)
			env, _, _ := m3b8bAsk(t, r.dir, &m3b8bLog{}, "y")
			err := r.cmd(t, row.flags...).Run(t.Context(), env, []string{writeName})
			rotated := !bytes.Equal(before, keyringBytes(t, r.dir, writeName))
			if err == nil || exitCodeOf(err) != 1 {
				t.Fatalf("rotate %s = %v, exit %d; want an error, exit 1", row.name, err, exitCodeOf(err))
			}
			if !row.rotates {
				if rotated || r.keyholders != 0 {
					t.Errorf("rotate %s rotated (%t) or called the keyholder %d times; want neither", row.name, rotated, r.keyholders)
				}
				if kindOf(classified(err)) != kindCredentialMissing || !strings.Contains(err.Error(), "the key pin could not be reached") {
					t.Errorf("rotate %s = %q, %s; want the pin not reached, credential_missing", row.name, err, kindOf(classified(err)))
				}
				return
			}
			if !rotated || r.keyholders == 0 {
				t.Errorf("rotate %s rotated %t and called the keyholder %d times; want the rotation to go on", row.name, rotated, r.keyholders)
			}
			if !strings.Contains(err.Error(), "the key pin was not written") {
				t.Errorf("rotate %s = %q; want it to say the key pin was not written", row.name, err)
			}
		})
	}
}

// With a keyholder deployed and a keyring that holds only the instance's
// own key space (no application scope), no pin moves: under --yes, and
// answered y with no reader route, a writer key present and unusable does
// not stop the rotation, and the run exits 0 and says nothing of a pin
// (review round 7, R7-2; the Usage's "with none, no pin moves").
func TestM3b8fRotateWithNoApplicationScopeMovesNoPin(t *testing.T) {
	for _, row := range []struct {
		name     string
		noReader bool
		flags    []string
	}{
		{"--yes", false, []string{"--yes"}},
		{"answered y, no reader route", true, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newRotateRig(t, m3b8fInstanceKeyOnly)
			m3b8fUnusableWriterKey(t, r)
			if row.noReader {
				m3b8bNoReaderRoute(t, r.dir, writeName)
			}
			before := keyringBytes(t, r.dir, writeName)
			env, out, errb := m3b8bAsk(t, r.dir, &m3b8bLog{}, "y")
			err := r.cmd(t, row.flags...).Run(t.Context(), env, []string{writeName})
			if err != nil {
				t.Fatalf("rotate %s with no application scope = %v; want success", row.name, err)
			}
			if bytes.Equal(before, keyringBytes(t, r.dir, writeName)) {
				t.Errorf("rotate %s with no application scope did not rotate", row.name)
			}
			if said := out.String() + errb.String(); strings.Contains(said, "key pin") || len(r.writes) != 0 {
				t.Errorf("rotate %s with no application scope wrote %d pins or spoke of a key pin", row.name, len(r.writes))
			}
		})
	}
}

// Under --confirm, and after an interactive yes to a plan the reader read,
// once the new keys are in use a final pin the writer cannot write (any
// failure but another writer's move) or cannot read leaves them in use: the
// rotation is done, the run exits non-zero with the failure's own words, and
// the result names 'farcast storage key pin' (review rounds 7 and 8, R7-1
// and K8-3; the Usage's "once the new keys are in use, a final pin it cannot
// read or write …").
func TestM3b8fRotateAFinalPinNotWrittenLeavesTheKeysInUse(t *testing.T) {
	for _, row := range []struct {
		name, how, fails string
	}{
		{"answered y, the final write failing", "ask", "write"},
		{"answered y, the final read failing", "ask", "read"},
		{"--confirm, the final write failing", "confirm", "write"},
		{"--confirm, the final read failing", "confirm", "read"},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newRotateRig(t, backdatedApps)
			var digest string
			if row.how == "confirm" {
				digest = r.plan(t).Digest
			}
			r.beforeWrite = func(n int) {
				r.ps.mu.Lock()
				defer r.ps.mu.Unlock()
				switch {
				case row.fails == "write" && n == 2:
					r.ps.failWrite = errors.New("the final write fails")
				case row.fails == "read" && n == 1:
					r.ps.failRead = errors.New("the final read fails")
				}
			}
			before := keyringBytes(t, r.dir, writeName)
			var env *Env
			var out *bytes.Buffer
			var err error
			if row.how == "confirm" {
				env, out, _ = testEnvBoth(r.dir, output.ModeHuman)
				err = r.cmd(t, "--confirm", digest).Run(t.Context(), env, []string{writeName})
			} else {
				env, out, _ = m3b8bAsk(t, r.dir, &m3b8bLog{}, "y")
				err = r.cmd(t).Run(t.Context(), env, []string{writeName})
			}
			if err == nil || exitCodeOf(err) == 0 || !strings.Contains(err.Error(), row.fails+" the key pin") {
				t.Fatalf("rotate %s = %v, exit %d; want a non-zero exit saying it could not %s the key pin", row.name, err, exitCodeOf(err), row.fails)
			}
			if bytes.Equal(before, keyringBytes(t, r.dir, writeName)) {
				t.Errorf("rotate %s did not rotate", row.name)
			}
			said := out.String()
			if !strings.Contains(said, "hold the new keys and write under them") || !strings.Contains(said, "farcast storage key pin") {
				t.Errorf("rotate %s does not say the keys are in use and name storage key pin:\n%s", row.name, said)
			}
		})
	}
}

// m3b8fUnusableWriterKey gives the rig the real writer and a
// credentials.yaml that is present and does not parse.
func m3b8fUnusableWriterKey(t *testing.T, r *rotateRig) {
	t.Helper()
	r.realWriter = true
	realPinOpener(t)
	if err := os.WriteFile(installerKeyPath(r.dir, writeName), []byte("not: [yaml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// m3b8fInstanceKeyOnly is a keyring of the instance's own key space alone,
// minted in 2020.
func m3b8fInstanceKeyOnly(t *testing.T) datasphere.Keyring {
	t.Helper()
	return backdated(t, appsKeyring(t), "2020-01-01T00:00:00Z")
}
