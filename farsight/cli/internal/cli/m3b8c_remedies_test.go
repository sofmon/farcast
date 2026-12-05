package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.8, builder C (decision 10): the keyholder's and the keeper's
// remedies that name storage key pin, or storage key rotate as a step to
// run here, name commands that open the instance's writer; where this
// machine does not open it (writerOpensHere) each says when it does
// (writerStep), as the reader flow's remedies have since M3b.7. On the
// Google-made-key and the certificate routes they read as they did.

// m3b8cWriterRecord is a record named name whose writer is on route, its
// reader on the uploaded-key route, with the clause a remedy naming a step
// that opens the writer carries for it.
type m3b8cWriterRecord struct {
	route config.Route
	step  string
}

func m3b8cWriterRecords(name string) []m3b8cWriterRecord {
	return []m3b8cWriterRecord{
		{config.RouteGoogleMadeKey, ""},
		{config.RouteCertificate, ""},
		{config.RouteUploadedKey, " from M3b.17, when the writer on the uploaded-key route opens"},
		{config.RouteNone, "; it opens the instance's writer, and this machine's record names none; " + fmt.Sprintf(deviceAddWriterAt, name)},
	}
}

func (w m3b8cWriterRecord) identity() *config.Identity {
	return &config.Identity{Roles: []config.DeviceRole{{Role: config.RoleWriter, Route: w.route}, {Role: config.RoleReader, Route: config.RouteUploadedKey}}}
}

// ADR 0024 M3b.8 (decision 10): the pin's and the rotation's remedies, each
// keyed on the writer's route: the step that says when the writer opens
// stands after each command that opens it, and is nothing where this
// machine opens it, so the text is the one the instance's name alone gives
// with no step (behindRemedyAt, keyringBehindAt).
func TestM3b8cKeyholderRemediesSayWhenTheWriterOpens(t *testing.T) {
	for _, w := range m3b8cWriterRecords("prod") {
		t.Run(string(w.route), func(t *testing.T) {
			meta := &config.InstanceMetadata{Name: "prod", Identity: w.identity()}
			retired := &pinBehind{RetiredActive: []string{"k1"}}
			missing := &pinBehind{Missing: []string{"k2"}}

			r := behindRemedyFor(retired, meta)
			if !strings.Contains(r, "'farcast storage key rotate prod' here moves this keyring past it"+w.step+". With every replica sealed") ||
				!strings.HasSuffix(r, "and then unseal and rotate from here"+w.step) {
				t.Errorf("the retired key's remedy does not say when the writer opens (%q):\n%s", w.step, r)
			}
			if r := behindRemedyFor(missing, meta); !strings.HasSuffix(r, "'farcast storage key pin prod --replace' lowers it"+w.step) {
				t.Errorf("the missing keys' remedy does not say when the writer opens (%q):\n%s", w.step, r)
			}
			for _, kind := range []behindKind{behindKey, behindActive} {
				err := keyringBehindFor(0, kind, "x", meta)
				if !strings.Contains(err.Error(), "to move every replica onto a key newer than both"+w.step) {
					t.Errorf("the behind keyring's remedy (%v) does not say when the writer opens (%q):\n%v", kind, w.step, err)
				}
			}
			if err := belowPin(0, missing, meta); !strings.HasSuffix(err.Error(), behindRemedyFor(missing, meta)) {
				t.Errorf("belowPin's remedy is not the record's: %v", err)
			}
			if err := belowPinRefused(0, errors.New("refused"), meta); !strings.HasSuffix(err.Error(), "lowers it"+w.step) {
				t.Errorf("belowPinRefused's remedy is not the record's: %v", err)
			}
			if err := holdBelowPin(0, retired, meta, false); !strings.HasSuffix(err.Error(), behindRemedyFor(&pinBehind{RetiredActive: []string{"k1"}}, meta)) {
				t.Errorf("holdBelowPin's remedy is not the record's: %v", err)
			}
			if w.step == "" {
				if behindRemedyFor(retired, meta) != behindRemedyAt(retired, "prod", "") || behindRemedyFor(missing, meta) != behindRemedyAt(missing, "prod", "") ||
					keyringBehindFor(0, behindKey, "x", meta).Error() != keyringBehindAt(0, behindKey, "x", "prod", "").Error() {
					t.Error("where this machine opens the writer, the remedies are not the ones the instance's name alone gives")
				}
			}
		})
	}
}

// ADR 0024 M3b.8 (decision 10), through the commands: keeper revoke's
// report, unseal's --below-pin warning, an unseal the pin refuses, and a
// replica check, on a record whose writer is on each route, say when the
// writer that storage key pin and storage key rotate open opens.
func TestM3b8cKeeperAndUnsealSayWhenTheWriterOpens(t *testing.T) {
	for _, w := range m3b8cWriterRecords("prod") {
		t.Run(string(w.route)+", keeper revoke", func(t *testing.T) {
			env, out, _, dir, passFile := keeperEnv(t, output.ModeHuman)
			_ = enroll(t, env, passFile, "study-desktop")
			m3b8cOnTheWriterRoute(t, dir, "prod", w)
			out.Reset()
			if err := (&keeperRevokeCommand{assumeYes: true}).Run(context.Background(), env, []string{"prod", "study-desktop"}); err != nil {
				t.Fatalf("keeper revoke: %v", err)
			}
			if want := "and 'farcast storage key pin prod' restores it" + w.step + ".\n"; !strings.Contains(out.String(), want) {
				t.Errorf("the revocation report does not say %q:\n%s", want, out)
			}
		})
	}
	for _, w := range m3b8cWriterRecords("p307") {
		t.Run(string(w.route)+", unseal below the pin", func(t *testing.T) {
			dir, _, env, sees := handOverInstance(t, "p307")
			k := scopedKeyring(t, dir, "p307", "demo", "alpha")
			m3b8cOnTheWriterRoute(t, dir, "p307", w)
			fleet := &fakeStateKeyholder{phase: "restart-sealed"}
			elsewhere, _, err := k.RotateScopeKEKs()
			if err != nil {
				t.Fatal(err)
			}
			p := pinFor(elsewhere)
			for i := range 2 {
				fleet.replica(i).pin = &p
			}
			err = (&storageUnsealCommand{newKeyholder: openerFor(fleet)}).Run(context.Background(), env, []string{"p307"})
			if err == nil || !strings.Contains(err.Error(), "'farcast storage key pin p307 --replace' lowers it"+w.step) {
				t.Errorf("unseal below the pin = %v; want its remedy to say when the writer opens (%q)", err, w.step)
			}
			if err := (&storageUnsealCommand{newKeyholder: openerFor(fleet), belowPin: true}).Run(context.Background(), env, []string{"p307"}); err != nil {
				t.Fatalf("unseal --below-pin: %v", err)
			}
			if want := "until 'farcast storage key pin p307 --replace' lowers the pin to this keyring" + w.step + ".\n"; !strings.Contains(sees.err.String(), want) {
				t.Errorf("unseal --below-pin did not say %q:\n%s", want, sees.err)
			}
		})
	}
	for _, w := range m3b8cWriterRecords("prod") {
		t.Run(string(w.route)+", a replica check", func(t *testing.T) {
			dir, _ := keyholderInstance(t, true)
			k := scopedKeyring(t, dir, "prod", "demo", "alpha")
			meta := &config.InstanceMetadata{Name: "prod", Identity: w.identity()}
			scope := k.Scopes()[0]
			theirs := []string{scope.Keyring().KEKs()[0].ID.String(), "k-unknown"}
			err := checkReplica(meta, k, 0, keyholder.State{Phase: "unsealed", Keys: map[string][]string{scope.Name: theirs},
				Pin: &dskeyholder.PinReport{Status: dskeyholder.PinAbsent}})
			if err == nil || !strings.Contains(err.Error(), "newer than both"+w.step) {
				t.Errorf("a replica holding a key this keyring lacks = %v; want its remedy to say when the writer opens (%q)", err, w.step)
			}
		})
	}
}

// m3b8cOnTheWriterRoute records name's writer on w's route and its reader on
// the uploaded-key route; on the certificate route, this machine's store
// enrolled for both (setTestRoutes), so the record is one CheckedIdentity
// accepts.
func m3b8cOnTheWriterRoute(t *testing.T, dir config.Dir, name string, w m3b8cWriterRecord) {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	switch w.route {
	case config.RouteCertificate:
		meta.Project = "proj-test1"
		setTestRoutes(t, dir, meta, testRoutes{Writer: config.RouteCertificate, Reader: config.RouteCertificate, Granted: true})
	default:
		meta.Identity = w.identity()
	}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
}

// m3b8t2fInvalidPin is a fleet whose every replica reports its key pin
// unreadable (dskeyholder.PinInvalid), as storage state reads it.
type m3b8t2fInvalidPin struct{ *fakeStateKeyholder }

func (f m3b8t2fInvalidPin) State(ctx context.Context, i int) (keyholder.State, error) {
	st, err := f.fakeStateKeyholder.State(ctx, i)
	st.Pin = &dskeyholder.PinReport{Status: dskeyholder.PinInvalid}
	return st, err
}

// ADR 0024 M3b.8 (decision 10; fix round 1, P7), through storage state,
// which opens no writer: its pin notes that name storage key pin, for a
// replica with no pin loaded, one whose pin is behind this machine's
// keyring and one whose pin is unreadable, say when the writer that
// command opens opens, on a record whose writer is on each route. On the
// Google-made-key and the certificate routes they read as they did.
func TestM3b8cStorageStatesPinNotesSayWhenTheWriterOpens(t *testing.T) {
	for _, w := range m3b8cWriterRecords("p308") {
		t.Run(string(w.route), func(t *testing.T) {
			dir, meta, env, out := handOverInstance(t, "p308")
			scopedKeyring(t, dir, "p308", "demo", "alpha")
			fleet := servingFleet(t, env, meta, dir)
			m3b8cOnTheWriterRoute(t, dir, "p308", w)
			fleet.replica(0).pin = nil                // none loaded
			fleet.replica(1).pin = &dskeyholder.Pin{} // behind this machine's keyring
			for _, c := range []struct {
				what   string
				client sealStateClient
				want   []string
			}{
				{"no pin loaded, and one behind", fleet, []string{
					"key pin: none loaded — a restarted replica checks no bundle against the instance's keys; 'farcast storage key pin p308' writes it" + w.step + "\n",
					"key pin: behind this machine's keyring; 'farcast storage key pin p308' raises it" + w.step + "\n",
				}},
				{"an unreadable pin", m3b8t2fInvalidPin{fleet}, []string{
					"key pin: unreadable, so it refuses every keeper; 'farcast storage key pin p308' repairs it" + w.step + "\n",
				}},
			} {
				out.out.Reset()
				if err := (&storageStateCommand{newKeyholder: openerFor(c.client)}).Run(context.Background(), env, []string{"p308"}); err != nil {
					t.Fatalf("storage state, %s: %s", c.what, m3b8dSaid(dir, err))
				}
				for _, want := range c.want {
					if !strings.Contains(out.out.String(), want) {
						t.Errorf("storage state, %s, does not say %q:\n%s", c.what, want, out.out)
					}
				}
			}
		})
	}
}
