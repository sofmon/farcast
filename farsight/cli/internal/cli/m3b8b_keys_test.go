package cli

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// m3b8bPin is storage key pin over keyPinFixture's store with its two seams
// logged on log: the plan's reader and the writer's pin, each with its
// consent; its replicas kh's.
func m3b8bPin(t *testing.T, log *m3b8bLog, kh sealStateClient, flags ...string) *keyPinCommand {
	t.Helper()
	c := keyPinPlanCmd(t, kh, flags...)
	c.newPlanReader = func(ref clusterRef) (pinPlanReader, error) {
		log.opened(ref)
		return testPinPlanReader(ref)
	}
	c.newPinStore = func(ref clusterRef) (pinStore, error) {
		log.opened(ref)
		return testDefaultPinStore(ref)
	}
	return c
}

// ADR 0024 M3b.8, decision 5: storage key pin asks before the writer opens.
// With no terminal it is refused before anything is opened; in a terminal
// the plan is read as the granted reader, then the question is asked, from
// the plan (a raise, or with --replace below the pin the lowering's
// question), and only a yes opens the writer, whose farcast-system must be
// the plan's and which writes the plan's pin once; with no reader route it
// asks from this keyring alone, and after the yes the writer reads the pin
// and raises it, or, with --replace below the pin, says so and asks then
// whether to lower it; --yes is the writer's consent, and asks nothing.
func TestM3b8bKeyPinAsksBeforeTheWriter(t *testing.T) {
	t.Run("no terminal", func(t *testing.T) {
		dir, _, ps := keyPinFixture(t)
		log := &m3b8bLog{}
		env, _, _ := testEnvBoth(dir, output.ModeJSON)
		err := m3b8bPin(t, log, nil).Run(t.Context(), env, []string{writeName})
		if err == nil || err.Error() != msgKeyPinYes || exitCodeOf(err) != 2 {
			t.Fatalf("storage key pin with no terminal = %v; want %q", err, msgKeyPinYes)
		}
		if got := log.Events(); len(got) != 0 || ps.exists {
			t.Errorf("before refusing it reached %q, and wrote the pin %v", got, ps.exists)
		}
	})
	for _, answer := range []string{"n", "y"} {
		t.Run("granted, answered "+answer, func(t *testing.T) {
			dir, keys, ps := keyPinFixture(t)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, dir, log, answer)
			if err := m3b8bPin(t, log, nil).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("storage key pin answered %s: %v\n%s", answer, err, errb)
			}
			want := []string{"reader", "asked"}
			if answer == "y" {
				want = append(want, m3b8bWriter)
			}
			if got := log.Events(); !slices.Equal(got, want) {
				t.Errorf("storage key pin answered %s reached %q; want %q", answer, got, want)
			}
			if !strings.Contains(errb.String(), fmt.Sprintf(msgKeyPinRaise, writeName)) {
				t.Errorf("the raise was not asked:\n%s", errb)
			}
			if written := ps.exists && ps.pin(t).Equal(pinFor(keys)); written != (answer == "y") {
				t.Errorf("storage key pin answered %s left the pin %q", answer, ps.value)
			}
		})
	}
	t.Run("another cluster after the yes", func(t *testing.T) {
		dir, _, ps := keyPinFixture(t)
		ps.uid = "u1"
		log := &m3b8bLog{}
		env, _, _ := m3b8bAsk(t, dir, log, "y")
		env.In.(*m3b8bAnswers).onAnswer = func(int) { ps.uid = "u2" }
		err := m3b8bPin(t, log, nil).Run(t.Context(), env, []string{writeName})
		want := fmt.Sprintf(msgOtherClusterHead, writeName, "u2", "u1") + "; " + msgAskAgain
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindPlanChanged || ps.exists {
			t.Fatalf("storage key pin whose writer reads another cluster = %v (kind %s), the pin written %v; want %q",
				err, kindOf(classified(err)), ps.exists, want)
		}
	})
	t.Run("below the pin, --replace declined", func(t *testing.T) {
		dir, keys, ps := keyPinFixture(t)
		rotated, _, err := keys.RotateScopeKEKs()
		if err != nil {
			t.Fatal(err)
		}
		ps.set(pinFor(rotated).Marshal())
		stored := ps.value
		log := &m3b8bLog{}
		env, _, errb := m3b8bAsk(t, dir, log, "n")
		if err := m3b8bPin(t, log, nil, "--replace").Run(t.Context(), env, []string{writeName}); err != nil {
			t.Fatalf("storage key pin --replace, declined: %v\n%s", err, errb)
		}
		if got := log.Events(); !slices.Equal(got, []string{"reader", "asked"}) || ps.value != stored {
			t.Errorf("a declined lowering reached %q and left the pin %s", got, ps.value)
		}
		if !strings.Contains(errb.String(), "Lower the key pin [y/N]") || !strings.Contains(errb.String(), msgKeyPinLowers) {
			t.Errorf("the lowering was not said and asked:\n%s", errb)
		}
	})
	t.Run("a reader not verified", func(t *testing.T) {
		dir, _, ps := keyPinFixture(t)
		if _, err := dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
			m.Reader.GrantedAt = time.Time{}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		log := &m3b8bLog{}
		env, _, _ := m3b8bAsk(t, dir, log, "y")
		err := m3b8bPin(t, log, nil).Run(t.Context(), env, []string{writeName})
		want := fmt.Sprintf(msgAskNeedsReader, "storage key pin", writeName, "not granted", "run 'farcast reader grant atlas'", ", or run it with --yes")
		if err == nil || err.Error() != want || ps.exists {
			t.Fatalf("storage key pin with a reader not verified = %v; want %q", err, want)
		}
		if got := log.Events(); len(got) != 0 {
			t.Errorf("before refusing it reached %q", got)
		}
	})
	for _, answer := range []string{"n", "y"} {
		t.Run("no reader route, answered "+answer, func(t *testing.T) {
			dir, keys, ps := keyPinFixture(t)
			m3b8bNoReaderRoute(t, dir, writeName)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, dir, log, answer)
			if err := m3b8bPin(t, log, nil).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("storage key pin answered %s: %v\n%s", answer, err, errb)
			}
			want := []string{"asked"}
			if answer == "y" {
				want = append(want, m3b8bWriter)
			}
			if got := log.Events(); !slices.Equal(got, want) {
				t.Errorf("storage key pin answered %s reached %q; want %q", answer, got, want)
			}
			if !strings.Contains(errb.String(), fmt.Sprintf(msgNoReaderRoute, writeName)) {
				t.Errorf("the summary was not said:\n%s", errb)
			}
			if written := ps.exists && ps.pin(t).Equal(pinFor(keys)); written != (answer == "y") {
				t.Errorf("storage key pin answered %s left the pin %q", answer, ps.value)
			}
		})
	}
	t.Run("--yes", func(t *testing.T) {
		dir, keys, ps := keyPinFixture(t)
		log := &m3b8bLog{}
		env, _, errb := testEnvBoth(dir, output.ModeJSON)
		if err := m3b8bPin(t, log, nil, "--yes").Run(t.Context(), env, []string{writeName}); err != nil {
			t.Fatalf("storage key pin --yes: %v\n%s", err, errb)
		}
		if got := log.Events(); !slices.Equal(got, []string{"writer:3"}) || !ps.pin(t).Equal(pinFor(keys)) {
			t.Errorf("storage key pin --yes reached %q and left the pin %q", got, ps.value)
		}
	})
	// Fix round 1 (review F2, T-3): with --replace, a pin that already
	// matches this keyring is handed to the replicas after the yes, and a
	// replica found enforcing a pin above it is lowered only after its own
	// question, asked after the writer opened: a no leaves that replica's
	// pin, and prints no result; a yes lowers it, and the result lists it.
	for _, answer := range []string{"n", "y"} {
		t.Run("granted, --replace, a replica above this keyring's pin, its lowering answered "+answer, func(t *testing.T) {
			dir, keys, ps := keyPinFixture(t)
			ps.set(pinFor(keys).Marshal())
			rotated, _, err := keys.RotateScopeKEKs()
			if err != nil {
				t.Fatal(err)
			}
			higher := pinFor(rotated)
			kh := &fakeStateKeyholder{phase: "unsealed"}
			kh.replica(1).pin = &higher
			log := &m3b8bLog{}
			env, out, errb := m3b8bAsk(t, dir, log, "y", answer)
			if err := m3b8bPin(t, log, kh, "--replace").Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("storage key pin --replace, the lowering answered %s: %v\n%s", answer, err, errb)
			}
			if got := log.Events(); !slices.Equal(got, []string{"reader", "asked", m3b8bWriter, "asked"}) {
				t.Errorf("it reached %q; want the hand-over asked, the writer, then the lowering asked", got)
			}
			said := errb.String()
			if found, q := strings.Index(said, "replica 1 enforce a pin other than this keyring's"), strings.Index(said, "Lower the key pin [y/N]"); !strings.Contains(said, fmt.Sprintf(msgKeyPinHand, writeName)) || found < 0 || q < found {
				t.Errorf("the hand-over, then the replica found, then the lowering, were not said and asked:\n%s", said)
			}
			if lowered := kh.replica(1).pin.Admits(heldKeys(keys)) == nil; lowered != (answer == "y") {
				t.Errorf("the lowering answered %s left replica 1 enforcing %s", answer, kh.replica(1).pin.Marshal())
			}
			if listed := strings.Contains(out.String(), "it no longer requires or retires replica 1"); listed != (answer == "y") {
				t.Errorf("the lowering answered %s printed:\n%s", answer, out)
			}
		})
	}
	// Fix round 1 (review F5, T-5): a pin another writer moved after the plan
	// read it, before the yes or between the writer's read and its write, is
	// plan_changed in an interactive run's words, with nothing written over
	// it.
	other := dskeyholder.Pin{Retired: []datasphere.KeyID{foreignID(t)}}.Marshal()
	for _, when := range []string{"before the yes", "after the writer read it"} {
		t.Run("granted, the pin moved "+when, func(t *testing.T) {
			dir, _, ps := keyPinFixture(t)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, dir, log, "y")
			if when == "before the yes" {
				env.In.(*m3b8bAnswers).onAnswer = func(int) { ps.set(other) }
			} else {
				ps.onWrite = func() { ps.set(other) }
			}
			err := m3b8bPin(t, log, nil).Run(t.Context(), env, []string{writeName})
			want := strings.TrimSuffix(msgPinChanged, msgPlanAgain) + msgAskAgain
			if err == nil || err.Error() != want || kindOf(classified(err)) != kindPlanChanged {
				t.Fatalf("storage key pin whose pin moved %s = %v (kind %s); want %q\n%s", when, err, kindOf(classified(err)), want, errb)
			}
			if got := log.Events(); !slices.Equal(got, []string{"reader", "asked", m3b8bWriter}) || ps.value != other {
				t.Errorf("it reached %q and left the pin %s; want the other writer's", got, ps.value)
			}
		})
	}
	// Fix round 2 (Q1): with no reader route the summary states no pin
	// fact, since the pin there was not read: in its place, from this
	// keyring alone and the same with and without --replace, the notice of
	// what the write after the yes does with whatever pin is there
	// (msgKeyPinSummary), then the hand-over's and --replace's; no "pin:"
	// line, no "lowers nothing" and no "repairs no unreadable pin". After the
	// yes the pin is written as it always was: one that cannot be read
	// replaced from this keyring with nothing more asked; one above this
	// keyring, under --replace, lowered only after its own question.
	for _, tc := range []struct {
		name    string
		replace bool
		above   bool
		answers []string
		events  []string
		result  string
	}{
		{"an unreadable pin there", false, false, []string{"y"}, []string{"asked", m3b8bWriter},
			fmt.Sprintf("rewrote the key pin of %q from this keyring; the one there could not be read", writeName)},
		{"an unreadable pin there, --replace", true, false, []string{"y"}, []string{"asked", m3b8bWriter},
			fmt.Sprintf("rewrote the key pin of %q from this keyring; the one there could not be read", writeName)},
		{"a pin above this keyring's, --replace", true, true, []string{"y", "y"}, []string{"asked", m3b8bWriter, "asked"},
			fmt.Sprintf("lowered the key pin of %q", writeName)},
	} {
		t.Run("no reader route, "+tc.name, func(t *testing.T) {
			dir, keys, ps := keyPinFixture(t)
			if tc.above {
				rotated, _, err := keys.RotateScopeKEKs()
				if err != nil {
					t.Fatal(err)
				}
				ps.set(pinFor(rotated).Marshal())
			} else {
				ps.set("this is not a key pin")
			}
			m3b8bNoReaderRoute(t, dir, writeName)
			var flags []string
			if tc.replace {
				flags = []string{"--replace"}
			}
			log := &m3b8bLog{}
			env, out, errb := m3b8bAsk(t, dir, log, tc.answers...)
			if err := m3b8bPin(t, log, nil, flags...).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("storage key pin, %s: %s\n%s", tc.name, printable(err.Error()), printable(errb.String()))
			}
			said := errb.String()
			q := strings.Index(said, fmt.Sprintf(msgKeyPinRaise, writeName))
			if q < 0 {
				t.Fatalf("the raise was not asked:\n%s", printable(said))
			}
			summary := said[:q]
			pin := pinFor(keys)
			required, retired := "none", ""
			if ids := keyIDStrings(pin.Require); len(ids) > 0 {
				required = strings.Join(ids, ", ")
			}
			if ids := keyIDStrings(pin.Retired); len(ids) > 0 {
				retired = fmt.Sprintf(msgKeyPinSummaryRetired, strings.Join(ids, ", "))
			}
			notices := []string{"notice: " + fmt.Sprintf(msgKeyPinSummary, required, retired), "notice: " + msgKeyPinHandOver}
			if tc.replace {
				notices = append(notices, "notice: "+msgKeyPinReplaceReplicas)
			}
			var said1 []string
			for _, line := range strings.Split(summary, "\n") {
				if strings.HasPrefix(line, "notice: ") {
					said1 = append(said1, line)
				}
				if strings.HasPrefix(line, "pin: ") || strings.Contains(line, "lowers nothing") || strings.Contains(line, "repairs no unreadable pin") {
					t.Errorf("the summary states a pin it did not read: %q", line)
				}
			}
			if !slices.Equal(said1, notices) {
				t.Errorf("the summary's notices are\n%q\nwant\n%q", said1, notices)
			}
			// Fix round 3 (K-R3-2): the clauses the notice exists for,
			// written out here and not taken from msgKeyPinSummary, so a
			// shorter notice that drops them fails: an unreadable pin there
			// is replaced with nothing more asked, and with --replace a
			// lowering waits for its own question.
			clauses := []string{"cannot be read is replaced from this keyring with nothing more asked"}
			if tc.replace {
				clauses = append(clauses, "waits for a question of its own")
			}
			for _, clause := range clauses {
				if !slices.ContainsFunc(said1, func(line string) bool { return strings.Contains(line, clause) }) {
					t.Errorf("no notice of the summary says %q:\n%q", clause, said1)
				}
			}
			if got := log.Events(); !slices.Equal(got, tc.events) {
				t.Errorf("storage key pin, %s, reached %q; want %q", tc.name, got, tc.events)
			}
			if tc.above && !strings.Contains(said[q:], "Lower the key pin [y/N]") {
				t.Errorf("the lowering was not asked after the raise:\n%s", printable(said))
			}
			if !ps.pin(t).Equal(pin) || !strings.Contains(out.String(), tc.result) {
				t.Errorf("storage key pin, %s, left the pin %s and printed %q; want this keyring's pin, and %q", tc.name, ps.value, out, tc.result)
			}
		})
	}
}

// m3b8bRotate is storage key rotate on the rotate rig with its two seams
// logged on log.
func m3b8bRotate(t *testing.T, r *rotateRig, log *m3b8bLog, flags ...string) *keyRotateCommand {
	t.Helper()
	c := r.cmd(t, flags...)
	newPin, newReader := c.newPinStore, c.newPlanReader
	c.newPinStore = func(ref clusterRef) (pinStore, error) {
		log.opened(ref)
		return newPin(ref)
	}
	c.newPlanReader = func(ref clusterRef) (pinPlanReader, error) {
		log.opened(ref)
		return newReader(ref)
	}
	return c
}

// ADR 0024 M3b.8, decision 5: storage key rotate asks before the writer
// opens. With no terminal it warns and is refused before anything is
// opened; in a terminal with a keyholder its plan is read as the granted
// reader, then asked, and a yes opens the writer and rotates as --confirm
// does, both pins written; a reader the gate refuses is a pin not read
// (A23-45): said, asked, and after the yes the pin is read and written as
// the writer; with no reader route it asks from the record and keyring
// alone; --yes reads the pin as the writer, its consent, before anything.
func TestM3b8bKeyRotateAsksBeforeTheWriter(t *testing.T) {
	t.Run("no terminal", func(t *testing.T) {
		r := newRotateRig(t, backdatedApps)
		before := keyringBytes(t, r.dir, writeName)
		log := &m3b8bLog{}
		env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
		err := m3b8bRotate(t, r, log).Run(t.Context(), env, []string{writeName})
		if err == nil || err.Error() != msgRotateYes || !strings.Contains(errb.String(), rotationScopeWarning) {
			t.Fatalf("rotate with no terminal = %v, saying %q; want the warning, then %q", err, errb, msgRotateYes)
		}
		if got := log.Events(); len(got) != 0 || !bytes.Equal(before, keyringBytes(t, r.dir, writeName)) {
			t.Errorf("before refusing it reached %q, or changed keys.yaml", got)
		}
	})
	for _, answer := range []string{"n", "y"} {
		t.Run("granted, answered "+answer, func(t *testing.T) {
			r := newRotateRig(t, backdatedApps)
			before := keyringBytes(t, r.dir, writeName)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, answer)
			if err := m3b8bRotate(t, r, log).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("rotate answered %s: %v\n%s", answer, err, errb)
			}
			want := []string{"reader", "asked"}
			if answer == "y" {
				want = append(want, m3b8bWriter)
			}
			if got := log.Events(); !slices.Equal(got, want) {
				t.Errorf("rotate answered %s reached %q; want %q", answer, got, want)
			}
			rotated := !bytes.Equal(before, keyringBytes(t, r.dir, writeName))
			if rotated != (answer == "y") || (answer == "y" && len(r.writes) != 2) {
				t.Errorf("rotate answered %s rotated %v and wrote the pin %d times", answer, rotated, len(r.writes))
			}
		})
	}
	t.Run("another cluster after the yes", func(t *testing.T) {
		r := newRotateRig(t, backdatedApps)
		before := keyringBytes(t, r.dir, writeName)
		log := &m3b8bLog{}
		env, _, _ := m3b8bAsk(t, r.dir, log, "y")
		env.In.(*m3b8bAnswers).onAnswer = func(int) { r.writerUID = "u2" }
		err := m3b8bRotate(t, r, log).Run(t.Context(), env, []string{writeName})
		want := fmt.Sprintf(msgOtherClusterHead, writeName, "u2", "u1") + "; " + msgAskAgain
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindPlanChanged {
			t.Fatalf("rotate whose writer reads another cluster = %v; want %q", err, want)
		}
		if !bytes.Equal(before, keyringBytes(t, r.dir, writeName)) || len(r.writes) != 0 {
			t.Errorf("it changed keys.yaml, or wrote the pin %d times", len(r.writes))
		}
	})
	// A reader the gate refuses is a pin not read (A23-45): said before the
	// question, and since fix round 2 (Q3) by the reader's state and remedy
	// alone (msgRotateReaderState), never the gate's own refusal, which says
	// the command reads before it asks and offers --yes, neither true of a
	// rotation that goes on past the gate.
	for _, tc := range []struct {
		name, state string
		edit        func(m *config.InstanceMetadata)
	}{
		{"not verified", readerNotGranted, func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} }},
		{"not uploaded", readerNotUploaded, func(m *config.InstanceMetadata) { m.Reader.KeyID = "" }},
	} {
		t.Run("a reader "+tc.name+": the pin not read", func(t *testing.T) {
			r := newRotateRig(t, backdatedApps)
			meta, err := r.dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
				tc.edit(m)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			before := keyringBytes(t, r.dir, writeName)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "y")
			if err := m3b8bRotate(t, r, log).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("rotate with a reader %s: %v\n%s", tc.name, err, errb)
			}
			if got := log.Events(); !slices.Equal(got, []string{"asked", m3b8bWriter}) {
				t.Errorf("rotate with a reader %s reached %q; want the question, then the writer", tc.name, got)
			}
			said := errb.String()
			q := strings.Index(said, "Add new key-encryption keys [y/N]")
			if q < 0 {
				t.Fatalf("it did not ask:\n%s", printable(said))
			}
			var line string
			for _, l := range strings.Split(said[:q], "\n") {
				if strings.HasPrefix(l, "The key pin was not read before this question (") {
					line = l
				}
			}
			why := fmt.Sprintf(msgRotateReaderState, writeName, strings.ReplaceAll(tc.state, "_", " "), readerRemedy(tc.state, meta))
			if want := fmt.Sprintf(msgRotatePinUnread, output.ErrorText(why)); line != want {
				t.Errorf("before its question it said\n%q\nwant\n%q", printable(line), want)
			}
			if line == "" || strings.Contains(line, "before it asks") || strings.Contains(line, "--yes") {
				t.Errorf("its line of the pin not read is missing, says the rotation reads before it asks, or offers --yes: %q", printable(line))
			}
			if bytes.Equal(before, keyringBytes(t, r.dir, writeName)) || len(r.writes) != 2 {
				t.Errorf("it did not rotate, or wrote the pin %d times", len(r.writes))
			}
		})
	}
	t.Run("no reader route", func(t *testing.T) {
		r := newRotateRig(t, backdatedApps)
		m3b8bNoReaderRoute(t, r.dir, writeName)
		log := &m3b8bLog{}
		env, _, errb := m3b8bAsk(t, r.dir, log, "y")
		if err := m3b8bRotate(t, r, log).Run(t.Context(), env, []string{writeName}); err != nil {
			t.Fatalf("rotate with no reader route: %v\n%s", err, errb)
		}
		if got := log.Events(); !slices.Equal(got, []string{"asked", m3b8bWriter}) {
			t.Errorf("rotate with no reader route reached %q; want the question, then the writer", got)
		}
		if said := errb.String(); !strings.Contains(said, fmt.Sprintf(msgNoReaderRoute, writeName)) || !strings.Contains(said, "rotation: 3 new key(s)") {
			t.Errorf("the summary was not said:\n%s", said)
		}
	})
	t.Run("--yes", func(t *testing.T) {
		r := newRotateRig(t, backdatedApps)
		log := &m3b8bLog{}
		env, _, errb := testEnvBoth(r.dir, output.ModeJSON)
		if err := m3b8bRotate(t, r, log, "--yes").Run(t.Context(), env, []string{writeName}); err != nil {
			t.Fatalf("rotate --yes: %v\n%s", err, errb)
		}
		if got := log.Events(); !slices.Equal(got, []string{"writer:3"}) {
			t.Errorf("rotate --yes reached %q; want the writer, with --yes's consent, alone", got)
		}
	})
	// Fix round 1 (review F4): a granted reader that opens and cannot read
	// the pin or farcast-system's uid, or that does not open, is a pin not
	// read (A23-45), as a reader the gate refuses is: said before the
	// question; after the yes the writer opens with the answer, reads and
	// writes the pin, and the rotation goes on.
	for _, tc := range []struct {
		name string
		open func(rd pinPlanReader) (pinPlanReader, error)
	}{
		{"its pin unread", func(rd pinPlanReader) (pinPlanReader, error) {
			return m3b8t1fFailingReader{pinPlanReader: rd, readErr: errors.New("the API server could not be reached")}, nil
		}},
		{"its farcast-system unread", func(rd pinPlanReader) (pinPlanReader, error) {
			return m3b8t1fFailingReader{pinPlanReader: rd, uidErr: errors.New("the API server could not be reached")}, nil
		}},
		{"not opened", func(pinPlanReader) (pinPlanReader, error) {
			return nil, errors.New("the reader's credential could not be opened")
		}},
	} {
		t.Run("granted, a reader "+tc.name+": the pin not read", func(t *testing.T) {
			r := newRotateRig(t, backdatedApps)
			before := keyringBytes(t, r.dir, writeName)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "y")
			c := m3b8bRotate(t, r, log)
			open := c.newPlanReader
			c.newPlanReader = func(ref clusterRef) (pinPlanReader, error) {
				rd, err := open(ref)
				if err != nil {
					return nil, err
				}
				return tc.open(rd)
			}
			if err := c.Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("rotate with a reader %s: %v\n%s", tc.name, err, errb)
			}
			if got := log.Events(); !slices.Equal(got, []string{"reader", "asked", m3b8bWriter}) {
				t.Errorf("rotate with a reader %s reached %q; want the reader, the question, then the writer", tc.name, got)
			}
			said := errb.String()
			if i := strings.Index(said, "The key pin was not read before this question ("); i < 0 || i > strings.Index(said, "Add new key-encryption keys [y/N]") {
				t.Errorf("it did not say the pin was not read before its question:\n%s", said)
			}
			if bytes.Equal(before, keyringBytes(t, r.dir, writeName)) || len(r.writes) != 2 {
				t.Errorf("it did not rotate, or the writer wrote the pin %d times", len(r.writes))
			}
		})
	}
	// Fix round 1 (review F5, T-5): with a granted reader a change after the
	// plan is plan_changed in an interactive run's words: the pin moved
	// before the yes (nothing minted or written), the hold-stage pin moved
	// as it was written, and the keyholder's record changed while it ran
	// (no pin written).
	other := dskeyholder.Pin{Retired: []datasphere.KeyID{foreignID(t)}}.Marshal()
	moved := strings.TrimSuffix(msgPinChanged, msgPlanAgain) + msgAskAgain
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, r *rotateRig, env *Env)
		want   string
		writes int
	}{
		{"the pin moved before the yes", func(t *testing.T, r *rotateRig, env *Env) {
			env.In.(*m3b8bAnswers).onAnswer = func(int) { r.ps.set(other) }
		}, moved, 0},
		{"the hold pin moved as it was written", func(t *testing.T, r *rotateRig, env *Env) {
			r.beforeWrite = func(n int) {
				if n == 1 {
					r.ps.set(other)
				}
			}
		}, moved, 1},
		{"the keyholder's record changed while it ran", func(t *testing.T, r *rotateRig, env *Env) {
			env.In.(*m3b8bAnswers).onAnswer = func(int) {
				if _, err := r.dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
					m.Keyholder.Replicas = 3
					return nil
				}); err != nil {
					t.Error(err)
				}
			}
		}, fmt.Sprintf(msgRotateRecordChanged, writeName, "keyholder") + "; " + msgAskAgain, 0},
	} {
		t.Run("granted, "+tc.name, func(t *testing.T) {
			r := newRotateRig(t, backdatedApps)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "y")
			tc.change(t, r, env)
			err := m3b8bRotate(t, r, log).Run(t.Context(), env, []string{writeName})
			if err == nil || err.Error() != tc.want || kindOf(classified(err)) != kindPlanChanged {
				t.Fatalf("rotate, %s = %v (kind %s);\nwant %q\n%s", tc.name, err, kindOf(classified(err)), tc.want, errb)
			}
			if got := log.Events(); !slices.Equal(got, []string{"reader", "asked", m3b8bWriter}) || len(r.writes) != tc.writes {
				t.Errorf("it reached %q and wrote the pin %d times; want the writer after the question, and %d writes", got, len(r.writes), tc.writes)
			}
		})
	}
}

// Fix round 2 (K R2-4; ADR 0024 M3b.8): without a keyholder deployed,
// storage key rotate opens no writer, so a writer on a route this machine
// does not open (the uploaded-key route, and none) is not refused there: in
// a terminal answered y and under --yes it rotates keys.yaml, its new
// key-encryption keys saved in use, having opened nothing of the identity
// store, made no federation request, opened no reader, writer, pin or
// keyholder, and read no credentials.yaml.
func TestM3b8bKeyRotateWithoutAKeyholderOpensNoWriter(t *testing.T) {
	for _, route := range []config.Route{config.RouteUploadedKey, config.RouteNone} {
		for _, yes := range []bool{false, true} {
			mode := "in a terminal"
			if yes {
				mode = "--yes"
			}
			t.Run(string(route)+", "+mode, func(t *testing.T) {
				r := newRotateRig(t, backdatedApps)
				m3b8bWriterOn(t, r.dir, writeName, route)
				if _, err := r.dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
					m.Keyholder = nil
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				seams := m3b8t1gCountSeams(t)
				keyReads := countInstallerKeyReads(t)
				reads := observeConfigReads(t)
				before := liveKeyring(t, r.dir, writeName)
				log := &m3b8bLog{}
				env, _, errb := testEnvBoth(r.dir, output.ModeJSON)
				flags, events := []string{"--yes"}, []string(nil)
				if !yes {
					env, _, errb = m3b8bAsk(t, r.dir, log, "y")
					flags, events = nil, []string{"asked"}
				}
				if err := m3b8bRotate(t, r, log, flags...).Run(t.Context(), env, []string{writeName}); err != nil {
					t.Fatalf("rotate with no keyholder, the writer on %s, %s: %s\n%s", route, mode, m3b8t1gSaid(err), printable(errb.String()))
				}
				after := liveKeyring(t, r.dir, writeName)
				active, err := after.ActiveKEK()
				if err != nil {
					t.Fatal(err)
				}
				if got, want := m3b8t1gKEKs(after), m3b8t1gKEKs(before)+1+len(before.Scopes()); got != want ||
					slices.ContainsFunc(before.KEKs(), func(e datasphere.KeyEntry) bool { return e.ID == active.ID }) {
					t.Errorf("keys.yaml holds %d key-encryption keys; want %d, the new instance key in use", got, want)
				}
				if got := log.Events(); !slices.Equal(got, events) {
					t.Errorf("it reached %q; want %q", got, events)
				}
				if r.writers+r.keyholders != 0 || len(r.ps.openedBy()) != 0 {
					t.Errorf("it opened the writer %d times, the keyholder %d times and the pin as %q", r.writers, r.keyholders, r.ps.openedBy())
				}
				if opens, feds := seams.calls(); opens+feds != 0 {
					t.Errorf("it opened the identity store %d times and the federation %d times", opens, feds)
				}
				if keyReads.Count() != 0 || slices.Contains(reads(), installerKeyPath(r.dir, writeName)) {
					t.Errorf("it opened the installer's key %d times, or read credentials.yaml", keyReads.Count())
				}
			})
		}
	}
}

// Fix round 1 (P12; ADR 0024 M3b.8, decision 10): where storage key pin's
// and storage key rotate's plans block a keyring behind the pin, and where
// a replica still enforces a pin above this keyring's once it is handed
// over, the remedy names steps that open the writer, keyed on its route: on
// the Google-made-key route today's text, each a step to run here; on the
// uploaded-key route, which this machine does not open, each step says when
// it opens.
func TestM3b8bBehindRemediesAreKeyedOnTheWritersRoute(t *testing.T) {
	for _, tc := range []struct {
		route config.Route
		step  string
	}{
		{config.RouteGoogleMadeKey, ""},
		{config.RouteUploadedKey, " from M3b.17, when the writer on the uploaded-key route opens"},
	} {
		t.Run(string(tc.route)+", storage key pin --plan", func(t *testing.T) {
			dir, keys, ps := keyPinFixture(t)
			m3b8bWriterOn(t, dir, writeName, tc.route)
			rotated, _, err := keys.RotateScopeKEKs()
			if err != nil {
				t.Fatal(err)
			}
			ps.set(pinFor(rotated).Marshal())
			behind := pinVerdict(pinFor(rotated), keys)
			want := fmt.Sprintf(msgKeyPinBehind, behind, behindRemedyAt(behind, writeName, tc.step))
			if b := decodedBound(t, runKeyPinPlan(t, dir, nil)); len(b.Blocked) != 1 || b.Blocked[0].Message != want {
				t.Errorf("the plan blocks %+v;\nwant %q", b.Blocked, want)
			}
		})
		t.Run(string(tc.route)+", storage key rotate --plan", func(t *testing.T) {
			r := newRotateRig(t, backdatedApps)
			m3b8bWriterOn(t, r.dir, writeName, tc.route)
			keys := liveKeyring(t, r.dir, writeName)
			ahead, _, err := keys.RotateScopeKEKs()
			if err != nil {
				t.Fatal(err)
			}
			r.ps.set(pinFor(ahead).Marshal())
			behind := pinVerdict(pinFor(ahead), keys)
			want := fmt.Sprintf("%v, so nothing was rotated: %v", behind,
				keyringBehindAt(0, behindKey, "is held to keys this machine's keyring lacks by the instance's key pin", writeName, tc.step))
			if b := decodedBound(t, r.plan(t)); len(b.Blocked) != 1 || b.Blocked[0].Message != want {
				t.Errorf("the plan blocks %+v;\nwant %q", b.Blocked, want)
			}
		})
		t.Run(string(tc.route)+", a replica above this keyring's pin", func(t *testing.T) {
			keys := appsKeyring(t, "web")
			rotated, _, err := keys.RotateScopeKEKs()
			if err != nil {
				t.Fatal(err)
			}
			higher := pinFor(rotated)
			kh := &fakeStateKeyholder{phase: "unsealed"}
			kh.replica(1).pin = &higher
			rows := raisePins(t.Context(), kh, 2, pinFor(keys), false, m3b8bGateRecord(tc.route, config.RouteUploadedKey), heldKeys(keys))
			want := fmt.Sprintf("still enforces a pin above this keyring's (%v) — 'farcast storage key pin %s --replace' lowers it, if the keys it requires are gone from every machine%s",
				kh.replica(1).pin.Admits(heldKeys(keys)), writeName, tc.step)
			if len(rows) != 2 || rows[1].Raised || rows[1].Note != want {
				t.Errorf("the hand-over says %+v;\nwant replica 1 not raised, %q", rows, want)
			}
		})
	}
}

// ADR 0024 M3b.8 (fix round 5, F-R5-1, with fix round 4's V3): with a
// keyholder deployed, storage key rotate on a record with no reader route,
// its writer the installer's key opened for real (openPinStore), refuses a
// cluster-ca.crt that cannot be read (mode 000) before anything is opened,
// in a terminal answered y and under --yes alike: endpoint_refused, exit 1,
// not a usage error, in the words the writer's open gives (writerReadyHere,
// clusterEndpoint). Nothing is asked or minted (keys.yaml is byte for byte
// as it was), no keyholder is called, no pin is opened, the installer's key
// is never opened as the writer and credentials.yaml is never read, and
// nothing is printed. A23-45's tolerance, by which a rotation goes on past
// a pin it cannot reach, does not cover what writerReadyHere refuses; the
// Usage says so (TestM3b8bUsageNamesTheWritersFirstRefusals).
func TestM3b8bKeyRotateRefusesAnUnreadableClusterCABeforeAnything(t *testing.T) {
	for _, yes := range []bool{false, true} {
		how, flags := "in a terminal answered y", []string(nil)
		if yes {
			how, flags = "--yes", []string{"--yes"}
		}
		t.Run(how, func(t *testing.T) {
			r := newRotateRig(t, backdatedApps)
			r.realWriter = true
			realPinOpener(t)
			m3b8bNoReaderRoute(t, r.dir, writeName)
			before := keyringBytes(t, r.dir, writeName)
			keyReads := countInstallerKeyReads(t)
			reads := observeConfigReads(t)
			_, sysErr := m3b8t1iUnreadableCA(t, r.dir)
			log := &m3b8bLog{}
			env, out, errb := m3b8bAsk(t, r.dir, log, "y")
			err := r.cmd(t, flags...).Run(t.Context(), env, []string{writeName})
			want := m3b8t2hCARefused(sysErr)
			if err == nil || err.Error() != want || kindOf(classified(err)) != kindEndpointRefused || !errors.Is(err, kube.ErrEndpointRefused) {
				t.Fatalf("rotate %s with cluster-ca.crt unreadable = %s; want %q, endpoint_refused", how, m3b8dSaid(r.dir, err), want)
			}
			if _, usage := errors.AsType[*usageError](err); usage || exitCodeOf(err) != 1 {
				t.Errorf("rotate %s: exit %d, a usage error %t; want exit 1, not a usage error", how, exitCodeOf(err), usage)
			}
			if got := log.Events(); len(got) != 0 || strings.Contains(errb.String(), "[y/N]") {
				t.Errorf("rotate %s reached %q, or asked, before refusing; want nothing", how, got)
			}
			if !bytes.Equal(before, keyringBytes(t, r.dir, writeName)) {
				t.Errorf("rotate %s changed keys.yaml before refusing", how)
			}
			if r.keyholders != 0 || len(r.ps.openedBy()) != 0 {
				t.Errorf("rotate %s called the keyholder %d times and opened the pin as %q; want neither", how, r.keyholders, r.ps.openedBy())
			}
			if keyReads.Count() != 0 || slices.Contains(reads(), installerKeyPath(r.dir, writeName)) {
				t.Errorf("rotate %s opened the installer's key %d times, or read credentials.yaml", how, keyReads.Count())
			}
			if out.Len() != 0 {
				t.Errorf("rotate %s printed %d bytes to stdout; want nothing", how, out.Len())
			}
		})
	}
}
