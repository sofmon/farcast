package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// The operator's rule of 2026-12-05 for the storage key pin --replace
// behaviour M3b.8's review rounds 8 to 11 found (design §20, "Older
// behaviours"; §21): --replace lowers only a replica whose pin the written
// one does not contain. One below it is raised, asked nothing, and is not
// reported lowered.

// §20's second --replace bullet. storage key pin --replace counts only a
// replica whose pin the written one does not contain: one that requires or
// retires a key the written pin does not. A replica below the written pin is
// raised to it with no question, is reported enforcing it, and is not listed
// as lowered: interactively, under --yes and under --confirm. Beside a
// replica above it, only that one is named, asked about and lowered.
func TestKeyPinReplaceRaisesAReplicaBelowWithoutAsking(t *testing.T) {
	below := dskeyholder.Pin{}
	t.Run("interactive", func(t *testing.T) {
		dir, keys, ps := keyPinFixture(t)
		ps.set(pinFor(keys).Marshal())
		kh := &fakeStateKeyholder{phase: "unsealed"}
		for i := range 2 {
			kh.replica(i).keys = heldKeys(keys)
		}
		kh.replica(1).pin = &below
		log := &m3b8bLog{}
		env, out, errb := m3b8bAsk(t, dir, log, "y")
		if err := m3b8bPin(t, log, kh, "--replace").Run(t.Context(), env, []string{writeName}); err != nil {
			t.Fatalf("storage key pin --replace, a replica below: %v\n%s", err, errb)
		}
		if got := log.Events(); !slices.Equal(got, []string{"reader", "asked", m3b8bWriter}) {
			t.Errorf("it reached %q; want the hand-over asked, then the writer, and nothing more asked", got)
		}
		if strings.Contains(errb.String(), "Lower the key pin") || strings.Contains(errb.String(), "enforce a pin other than") {
			t.Errorf("a replica below the pin was named or asked about:\n%s", errb)
		}
		if p := kh.replica(1).pin; p == nil || !p.Equal(pinFor(keys)) {
			t.Errorf("replica 1 enforces %v; want this keyring's pin, raised to", p)
		}
		if strings.Contains(out.String(), "lowered") || !strings.Contains(out.String(), "replica 1  enforcing it") {
			t.Errorf("the result reports a lowering, or not replica 1 enforcing the pin:\n%s", out)
		}
	})
	t.Run("--yes", func(t *testing.T) {
		dir, keys, ps := keyPinFixture(t)
		ps.set(pinFor(keys).Marshal())
		kh := &fakeStateKeyholder{phase: "unsealed"}
		kh.replica(0).pin = &below
		env, out, errb := testEnvBoth(dir, output.ModeJSON)
		if err := keyPinPlanCmd(t, kh, "--replace", "--yes").Run(t.Context(), env, []string{writeName}); err != nil {
			t.Fatalf("storage key pin --replace --yes: %v\n%s", err, errb)
		}
		if strings.Contains(out.String(), `"lowered"`) || strings.Contains(errb.String(), "enforce a pin other than") {
			t.Errorf("a replica below the pin was reported lowered:\n%s\n%s", out, errb)
		}
		if p := kh.replica(0).pin; p == nil || !p.Equal(pinFor(keys)) {
			t.Errorf("replica 0 enforces %v; want this keyring's pin", p)
		}
	})
	t.Run("--confirm, one replica below and one above", func(t *testing.T) {
		dir, keys, ps := keyPinFixture(t)
		ps.set(pinFor(keys).Marshal())
		kh := &fakeStateKeyholder{phase: "unsealed"}
		above := pinFor(keys).Union(dskeyholder.Pin{Require: []datasphere.KeyID{foreignID(t)}})
		kh.replica(0).pin, kh.replica(1).pin = &below, &above
		doc := runKeyPinPlan(t, dir, kh, "--replace")
		stdout, stderr, err := runKeyPinConfirm(t, dir, kh, doc, "--replace")
		if err != nil {
			t.Fatalf("--replace --confirm: %v\n%s", err, stderr)
		}
		if !strings.Contains(stderr, "\nreplica 1 enforce a pin other than this keyring's") && !strings.HasPrefix(stderr, "replica 1 enforce a pin other than this keyring's") {
			t.Errorf("the replica above was not named alone:\n%s", stderr)
		}
		var res keyPinResult
		if err := json.Unmarshal([]byte(stdout), &res); err != nil {
			t.Fatalf("the result does not decode (%v):\n%s", err, stdout)
		}
		if !slices.Equal(res.Lowered, []string{"replica 1"}) {
			t.Errorf("the result lowers %q; want replica 1 alone", res.Lowered)
		}
		for i := range 2 {
			if p := kh.replica(i).pin; p == nil || !p.Equal(pinFor(keys)) {
				t.Errorf("replica %d enforces %v; want this keyring's pin", i, p)
			}
		}
	})
}

// §20's second --replace bullet, the words: the plan's notice and the
// summary say --replace lowers a replica whose pin the written one does not
// contain, not any other pin, and storage key pin's help says so too.
func TestKeyPinReplaceSaysWhichReplicasItLowers(t *testing.T) {
	for name, text := range map[string]string{
		"msgKeyPinReplaceReplicas": msgKeyPinReplaceReplicas,
		"msgKeyPinSummary":         msgKeyPinSummary,
		"Usage":                    (&keyPinCommand{}).Usage(),
	} {
		if strings.Contains(text, "a pin other than this one") || strings.Contains(text, "enforcing another pin") ||
			strings.Contains(text, "found enforcing another") || !strings.Contains(text, "does not contain") {
			t.Errorf("%s does not say --replace lowers only a replica whose pin the written one does not contain:\n%s", name, text)
		}
	}
}
