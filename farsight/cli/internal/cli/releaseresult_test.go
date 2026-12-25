package cli

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/keeper"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// The tests of release's result document, and of what a finish says (the
// install wizard's W7, and the backlog entries it closes).

// releaseResultKeys is the result's members and their JSON, by name.
func releaseResultKeys(t *testing.T, out string) map[string]string {
	t.Helper()
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal("release printed no JSON result")
	}
	keys := map[string]string{}
	for k, v := range doc {
		keys[k] = string(v)
	}
	return keys
}

// TestReleaseResultNamesItsKeepersAndRegistry (backlog B2): 'release -o json
// --yes' of an instance with a recorded registry, whose keeper is this
// machine and two others, compared whole but for the provider's log dates.
func TestReleaseResultNamesItsKeepersAndRegistry(t *testing.T) {
	useVectorInstallStamp(t)
	env, out, dir, _ := keeperRelease(t)
	env.Printer.Mode = output.ModeJSON
	if _, err := dir.UpdateInstanceMetadata("prod", func(m *config.InstanceMetadata) error {
		m.Registry = &config.Registry{Prefix: "us-central1-docker.pkg.dev/" + m.Project + "/farcast-prod", Repository: "farcast-prod", Location: "us-central1"}
		m.Keepers = append(m.Keepers, config.Keeper{Device: "phone", Revoked: true}, config.Keeper{Device: "laptop"})
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	out.Reset()
	if err := withFlags(t, &releaseCommand{}, "--yes").Run(t.Context(), env, []string{"prod"}); err != nil {
		t.Fatalf("release: %s", printable(err.Error()))
	}
	got := releaseResultKeys(t, out.String())
	if got["cloud_logs"] == "" {
		t.Error("the result says nothing of the provider's logs")
	}
	delete(got, "cloud_logs")
	str := func(s string) string { return string(mustJSON(t, s)) }
	kdir := dir.KeeperDir("prod")
	want := map[string]string{
		"schema": "2", "kind": `"release_result"`, "farcast": `{"version":"v0.0.0-vector","commit":"0e54eb1"}`,
		"name": `"prod"`, "provider": str(meta.Provider), "project": str(meta.Project), "project_origin": `"given"`,
		"cluster": str(meta.Cluster), "registry": `"farcast-prod"`, "bucket": `"farcast-prod-0badc0de"`,
		"keeper":            `{"dir":` + str(kdir) + `,"action":"wiped","ledger":` + str(filepath.Join(kdir, "ledger.jsonl")) + `}`,
		"keepers_elsewhere": `["phone (revoked)","laptop"]`, "status": `"released"`,
	}
	if !maps.Equal(got, want) {
		t.Errorf("the result is\n %q\nwant\n %q", got, want)
	}
}

// TestReleaseFinishSaysItsKeeperWasWiped (backlog B53): a release that wiped
// this machine's keeper and then stopped on this machine never printed its
// result, so the run that finishes it says the wipe, and leaves this machine
// out of the devices that still hold the bundle, whether the instance's CA
// is still here or not.
func TestReleaseFinishSaysItsKeeperWasWiped(t *testing.T) {
	addPhone := func(t *testing.T, dir config.Dir) {
		if _, err := dir.UpdateInstanceMetadata("prod", func(m *config.InstanceMetadata) error {
			m.Keepers = append(m.Keepers, config.Keeper{Device: "phone"})
			return nil
		}); err != nil {
			stepFailed(t, "dir.UpdateInstanceMetadata", err)
		}
	}
	wipe := func(t *testing.T, dir config.Dir) {
		store, err := keeper.OpenStore(dir.KeeperDir("prod"))
		if err != nil {
			stepFailed(t, "keeper.OpenStore", err)
		}
		if err := store.Wipe("instance released", time.Now()); err != nil {
			stepFailed(t, "store.Wipe", err)
		}
	}
	mark := func(t *testing.T, dir config.Dir) {
		if _, err := dir.UpdateInstanceMetadata("prod", func(m *config.InstanceMetadata) error {
			m.Status, m.CloudDeleted = config.InstanceDeleting, true
			return nil
		}); err != nil {
			stepFailed(t, "dir.UpdateInstanceMetadata", err)
		}
	}
	for name, tc := range map[string]struct {
		root  bool
		set   func(t *testing.T, env *Env, dir config.Dir)
		wiped bool
	}{
		"stopped once the CA was removed": {true, func(t *testing.T, env *Env, dir config.Dir) {
			sub := filepath.Join(dir.InstancePath("prod"), "sub")
			if err := os.Mkdir(sub, 0o700); err != nil || os.WriteFile(filepath.Join(sub, "f"), []byte("x"), 0o600) != nil {
				t.Fatal("the subdirectory could not be made")
			}
			m3b13bChmod(t, sub, 0o500)
			if err := withFlags(t, &releaseCommand{}, "--yes").Run(t.Context(), env, []string{"prod"}); err == nil {
				t.Fatal("the first run did not stop")
			}
			m3b13bChmod(t, sub, 0o700)
			if _, err := dir.LoadInstanceCACert("prod"); err == nil {
				t.Fatal("the first run left the CA, which this row needs gone")
			}
		}, true},
		"stopped before the CA was removed": {false, func(t *testing.T, _ *Env, dir config.Dir) {
			wipe(t, dir)
			mark(t, dir)
		}, true},
		"a keeper that was not wiped": {false, func(t *testing.T, _ *Env, dir config.Dir) { mark(t, dir) }, false},
	} {
		for _, m := range m3b13bModes {
			t.Run(name+" "+m.name, func(t *testing.T) {
				if tc.root {
					m3b13bNotRoot(t)
				}
				env, out, dir, _ := keeperRelease(t)
				addPhone(t, dir)
				tc.set(t, env, dir)
				out.Reset()
				env.Printer.Mode = m.mode
				if err := withFlags(t, &releaseCommand{}, "--yes").Run(t.Context(), env, []string{"prod"}); err != nil {
					t.Fatalf("the finish: %s", printable(err.Error()))
				}
				if m.mode == output.ModeHuman {
					line := "phone still holds this instance's bundle"
					if !tc.wiped {
						line = "study-desktop, phone still hold this instance's bundle"
					}
					if text := out.String(); !strings.Contains(text, line) || strings.Contains(text, "ledger kept") != tc.wiped {
						t.Errorf("the finish says of the keepers\n%s\nwant %q, and the wipe said: %t", printable(text), line, tc.wiped)
					}
					return
				}
				keys := releaseResultKeys(t, out.String())
				elsewhere := `["phone"]`
				if !tc.wiped {
					elsewhere = `["study-desktop","phone"]`
				}
				if keys["keepers_elsewhere"] != elsewhere || strings.Contains(keys["keeper"], `"action":"wiped"`) != tc.wiped {
					t.Errorf("the finish has the keeper %q and elsewhere %q; want %s, and the wipe said: %t",
						printable(keys["keeper"]), keys["keepers_elsewhere"], elsewhere, tc.wiped)
				}
			})
		}
	}
}

// TestReleaseFinishRefusesARecordInItsOwnWords (backlog B52): a marked record
// the block cannot be rendered from is refused as every such record is, but
// not told that its cluster may still be billing: an earlier run deleted it.
func TestReleaseFinishRefusesARecordInItsOwnWords(t *testing.T) {
	setInteractive(t, false)
	for _, answer := range []string{"--yes", "--plan"} {
		r := newReleaseRig(t)
		r.edit(func(m *config.InstanceMetadata) {
			m.Status, m.CloudDeleted, m.Project = config.InstanceDeleting, true, "Proj_Atlas"
		})
		before := treeOf(t, r.dir.Path())
		run, err := r.do(output.ModeHuman, answer)
		if err == nil || kindOf(classified(err)) != kindCredentialMissing {
			t.Fatalf("release %s = %v; want kind credential_missing", answer, err)
		}
		if text := err.Error(); !strings.HasPrefix(text, `instance "atlas"'s record does not hold its teardown in a shape release can print (`) ||
			!strings.HasSuffix(text, `); an earlier release deleted its cloud resources, and this one erased nothing: restore that field as farcast wrote it, `+
				`then re-run 'farcast release atlas'`) || strings.Contains(text, "billing") || strings.Contains(text, "Proj_Atlas") {
			t.Errorf("release %s refused in other words: %q", answer, printable(text))
		}
		m3b13bNothingOut(t, "a refused finish", run)
		sameTree(t, "a refused finish", before, treeOf(t, r.dir.Path()))
		if got := r.steps(0); !slices.Equal(got, nil) {
			t.Errorf("a refused finish made %q", got)
		}
	}
}
