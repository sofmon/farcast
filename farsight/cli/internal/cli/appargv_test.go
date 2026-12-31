package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// testdata/app/argv.json is every command line the FarCast app runs, its
// flags fixed and its values left as placeholders to fill in (ADR 0021
// decision 9, amended 2026-12-25, and Verification 5; the install wizard's
// W10, docs/design/install-wizard-design.md §5.10). The app's tests decode a
// copy of it and hold its CLICommand to exactly these words; the tests here
// run each line with this CLI, so the two can only drift apart by failing one
// side's tests.
//
// The file is written by hand, not by a vector test: it is what the app
// sends, and the CLI is what must accept it.

// appLines are the names of argv.json's lines. The app runs nothing else.
var appLines = []string{
	"abandon_confirm", "abandon_plan",
	"install_check", "install_check_new_project", "install_check_project", "install_confirm", "install_plan",
	"install_setup_new_project", "install_setup_project", "install_show", "install_verify", "install_verify_again",
	"instances",
	"release_confirm", "release_confirm_delete_data", "release_plan", "release_plan_delete_data",
	"storage_key_export", "version", "world",
}

// appArgv reads argv.json.
func appArgv(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "app", "argv.json"))
	if err != nil {
		t.Fatal(err)
	}
	var argv map[string][]string
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&argv); err != nil {
		t.Fatalf("argv.json: %v", err)
	}
	if got := slices.Sorted(maps.Keys(argv)); !slices.Equal(got, appLines) {
		t.Fatalf("argv.json holds %q; the app runs exactly %q", got, appLines)
	}
	return argv
}

// filled is argv with each placeholder put in from values, which must name
// every one that argv has.
func filled(t *testing.T, argv []string, values map[string]string) []string {
	t.Helper()
	out := make([]string, 0, len(argv))
	for _, word := range argv {
		if strings.HasPrefix(word, "<") {
			value, ok := values[word]
			if !ok {
				t.Fatalf("no value for %s in %q", word, argv)
			}
			word = value
		}
		out = append(out, word)
	}
	return out
}

// appRig is one machine the app's lines are run on, and what it fills them
// in with.
type appRig struct {
	argv   map[string][]string
	values map[string]string
}

func newAppRig(t *testing.T, dir config.Dir, name string) appRig {
	t.Helper()
	return appRig{argv: appArgv(t), values: map[string]string{"<config>": dir.Path(), "<name>": name, "<instance>": name}}
}

// run runs the line key as the app does, with in on its stdin, and returns
// the one document it prints. It holds the line to what the app relies on:
// farcast takes it and does it, so exit 0; stdout is one JSON document and
// nothing else; stdin is read only where the line has a "-"; and stderr is
// empty, or under --events nothing but lines of JSON. Only the copy of the storage keys
// says two texts there, after the file is written.
func (r appRig) run(t *testing.T, key, in string) []byte {
	t.Helper()
	args := filled(t, r.argv[key], r.values)
	var stdin io.Reader = noRead{t}
	if slices.Contains(args, "-") {
		stdin = strings.NewReader(in)
	} else if in != "" {
		t.Fatalf("%s reads no stdin", key)
	}
	var out, errb bytes.Buffer
	if code := run(context.Background(), append([]string{"farcast"}, args...), stdin, &out, &errb); code != 0 {
		t.Fatalf("%s: exit %d:\n%s\n%s", key, code, printable(out.String()), printable(errb.String()))
	}
	dec := json.NewDecoder(bytes.NewReader(out.Bytes()))
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("%s printed no document (%v):\n%s", key, err, printable(out.String()))
	}
	if _, err := dec.Token(); err != io.EOF {
		t.Errorf("%s printed more than one document:\n%s", key, printable(out.String()))
	}
	switch said := errb.String(); {
	case slices.Contains(args, "--events"):
		// None is fine too: a setup that is verified has nothing left to
		// wait for, and an abandon has no phases.
		eventLines(t, said)
	case key == "storage_key_export":
		if !strings.HasPrefix(said, "The passphrase is the only thing protecting this file.\n") {
			t.Errorf("%s said %q", key, printable(said))
		}
	case said != "":
		t.Errorf("%s wrote to stderr:\n%s", key, printable(said))
	}
	return out.Bytes()
}

// plans runs the plan line key and keeps its digest for the confirm.
func (r appRig) plans(t *testing.T, key string) {
	t.Helper()
	doc := printedDocument(t, r.run(t, key, ""))
	if !strings.HasPrefix(doc.Digest, "sha256:") || len(doc.Digest) != 71 {
		t.Fatalf("%s: the digest is %q", key, doc.Digest)
	}
	r.values["<digest>"] = doc.Digest
}

// TestTheAppsLinesAreFixed holds the words of argv.json, whatever farcast
// makes of them. A line that is there can only do what its words say, so a
// flag that must never be sent is refused here and not in the app.
func TestTheAppsLinesAreFixed(t *testing.T) {
	argv := appArgv(t)
	// The word before a placeholder, which makes it that flag's value, or
	// the instance, which nothing can turn into a flag.
	before := map[string]string{
		"<config>": "--config", "<name>": "--name", "<project>": "--project", "<region>": "--region", "<cost_limit>": "--cost-limit",
		"<digest>": "--confirm", "<path>": "--out", "<instance>": "--",
	}
	// Every flag a line may have. Not among them, on purpose: --yes, which
	// is the consent of nobody the app asked; --source and --google-made-key;
	// --project-number and what else only a terminal is for; and -v.
	flags := []string{
		"--config", "-o", "--events", "--check", "--setup-only", "--verify-only", "--abandon", "--plan", "--confirm", "--delete-data",
		"--provider", "--name", "--project", "--new-project", "--region", "--cost-limit", "--coordinates", "--out", "--passphrase-file", "--", "-",
	}
	for key, line := range argv {
		if len(line) < 5 || !slices.Equal(line[:4], []string{"--config", "<config>", "-o", "json"}) {
			t.Errorf("%s does not begin with the config directory and JSON: %q", key, line)
			continue
		}
		for i, word := range line[1:] {
			prev := line[i]
			if strings.HasPrefix(word, "-") && !slices.Contains(flags, word) {
				t.Errorf("%s has %s, which no line of the app may have", key, word)
			}
			if strings.ContainsAny(word, "<>") && (before[word] == "" || before[word] != prev) {
				t.Errorf("%s has %s after %s", key, word, prev)
			}
			if word == "<instance>" && i+2 != len(line) {
				t.Errorf("%s goes on after the instance", key)
			}
			if word == "-" && prev != "--coordinates" && prev != "--passphrase-file" {
				t.Errorf("%s reads stdin for %s", key, prev)
			}
		}
		// Progress is asked for where there is some, and only there: it is
		// also what keeps farcast going when the app is gone.
		confirms := slices.Contains(line, "--confirm")
		if want := confirms || slices.Contains(line, "--verify-only"); slices.Contains(line, "--events") != want {
			t.Errorf("%s: --events is %t; want %t", key, !want, want)
		}
		// What a plan is confirmed with is the plan's own line but for its
		// answer, so the two cannot be about different things. And nothing
		// is confirmed that has no plan.
		if confirms {
			twin := strings.Join(line, " ")
			twin = strings.Replace(twin, " --events", "", 1)
			twin = strings.Replace(twin, "--confirm <digest>", "--plan", 1)
			if of := strings.Replace(key, "confirm", "plan", 1); of == key || strings.Join(argv[of], " ") != twin {
				t.Errorf("%s has no plan of its own: %s is %q", key, of, argv[of])
			}
		}
		if slices.Contains(line, "--plan") && argv[strings.Replace(key, "plan", "confirm", 1)] == nil {
			t.Errorf("%s is confirmed by no line", key)
		}
	}
}

// The setup's lines as the wizard runs them: the inputs checked, the setup
// made, shown again, its line verified from stdin, and verified once more
// with what farcast kept of it. Only the federation is a fake: farcast's
// --verify-only opens no provider.
func TestTheAppsSetupLines(t *testing.T) {
	for _, project := range []string{"project", "new_project"} {
		t.Run(project, func(t *testing.T) {
			r := newVerifyRig(t)
			app := newAppRig(t, r.dir, "atlas")
			app.values["<project>"], app.values["<region>"], app.values["<cost_limit>"] = m3b14cProject, "us-central1", "110.50"

			app.run(t, "install_check", "")
			app.run(t, "install_check_"+project, "")
			made := app.run(t, "install_setup_"+project, "")
			entry := treeOf(t, r.dir.Path())
			if again := app.run(t, "install_show", ""); !bytes.Equal(again, made) {
				t.Errorf("the setup shown again is not the setup:\n%s\nit was\n%s", printable(string(again)), printable(string(made)))
			}
			sameTree(t, "the setup shown again", entry, treeOf(t, r.dir.Path()))

			p := m3b14cPasteFromStore(t, r.fed, r.dir, "atlas")
			if p.CostLimit.Amount != 110.5 || p.Region != "us-central1" || p.Provider != "gke" || (p.Project == m3b14cProject) != (project == "project") {
				t.Errorf("the entry holds %v in %s at %s", p.CostLimit, p.Region, p.Provider)
			}
			line := m3b14cLine(t, p, testProjectNumber)
			app.run(t, "install_verify", line+"\n")
			if p, err := r.dir.LoadPending("atlas"); err != nil || p.State != config.PendingVerified || p.ProjectNumber != testProjectNumber {
				t.Fatal("the line on stdin did not verify the entry")
			}
			app.run(t, "install_verify_again", "")
			if *r.opened != 0 {
				t.Errorf("a provider was opened %d times", *r.opened)
			}
		})
	}

	// The line without stdin is for a setup whose line farcast took and
	// whose verification did not end: it goes on with what was kept.
	t.Run("again, with the number kept", func(t *testing.T) {
		r := newVerifyRig(t)
		m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingCoordinatesReceived, r.fed)
		app := newAppRig(t, r.dir, "atlas")
		app.run(t, "install_verify_again", "")
		if p, err := r.dir.LoadPending("atlas"); err != nil || p.State != config.PendingVerified {
			t.Error("the entry was not verified")
		}
	})
}

// The first lines the wizard runs on a Mac that never had farcast: with a
// --config that names a directory which is not there they answer as they do
// with an empty one, and none of them makes it. The app then neither makes the
// directory nor asks the operator to (docs/design/install-wizard-design.md
// §5.10).
func TestTheAppsFirstLinesMakeNoDirectory(t *testing.T) {
	r := newVerifyRig(t)
	empty := newAppRig(t, r.dir, "atlas")
	parent := t.TempDir()
	missing := newAppRig(t, config.Dir(filepath.Join(parent, "farcast")), "atlas")
	for _, key := range []string{"version", "instances", "install_check"} {
		want, got := empty.run(t, key, ""), missing.run(t, key, "")
		if key == "install_check" {
			// The name it offers is drawn anew each time.
			want, got = withoutName(t, want), withoutName(t, got)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s with no directory answers\n%s\nand with an empty one\n%s", key, printable(string(got)), printable(string(want)))
		}
		if left, err := os.ReadDir(parent); err != nil || len(left) != 0 {
			t.Fatalf("%s left %v beside the directory it was given (%v)", key, left, err)
		}
	}
	var listing map[string]any
	if err := json.Unmarshal(missing.run(t, "instances", ""), &listing); err != nil {
		t.Fatal(err)
	}
	for _, list := range []string{"instances", "pending"} {
		if held, ok := listing[list].([]any); !ok || len(held) != 0 {
			t.Errorf("%s is %v; want an empty list", list, listing[list])
		}
	}
}

// withoutName is an install check's document without the name it suggests.
func withoutName(t *testing.T, raw []byte) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if name, ok := doc["suggested_name"].(string); !ok || name == "" {
		t.Fatalf("the check suggests no name:\n%s", printable(string(raw)))
	}
	delete(doc, "suggested_name")
	rest, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return rest
}

// A verified setup's plan and its confirm, which installs, and the plan and
// the confirm that give it up instead.
func TestTheAppsInstallAndAbandonLines(t *testing.T) {
	t.Run("install", func(t *testing.T) {
		r := newPlanRig(t)
		app := newAppRig(t, r.dir, "atlas")
		app.plans(t, "install_plan")
		app.run(t, "install_confirm", "")
		r.installed(t)
	})
	t.Run("abandon", func(t *testing.T) {
		r := newPlanRig(t)
		app := newAppRig(t, r.dir, "atlas")
		app.plans(t, "abandon_plan")
		app.run(t, "abandon_confirm", "")
		pendingGone(t, r.dir, "atlas")
		if r.fp.created != nil {
			t.Error("a cluster was made")
		}
	})
}

// A release's plan and its confirm, with the bucket empty and with data in
// it that goes too.
func TestTheAppsReleaseLines(t *testing.T) {
	for suffix, sizes := range map[string][]int{"": nil, "_delete_data": {64, 3}} {
		t.Run("release"+suffix, func(t *testing.T) {
			setRouterNow(t, eventsAt)
			r := newReleaseRig(t, sizes...)
			routeTo(t, "", func() Command { return &releaseCommand{openProvider: r.opener(), now: routerNow} })
			app := newAppRig(t, r.dir, "atlas")
			app.plans(t, "release_plan"+suffix)
			if r.journal.String() == "" {
				t.Fatal("the plan did not look in the bucket")
			}
			app.run(t, "release_confirm"+suffix, "")
			if exists, err := r.dir.InstanceExists("atlas"); err != nil || exists {
				t.Errorf("the record is still there: %t, %v", exists, err)
			}
		})
	}
}

// The copy of the storage keys, its passphrase on stdin, whole and never
// said again.
func TestTheAppsStorageKeyExportLine(t *testing.T) {
	const passphrase = "correct-horse-battery-staple"
	_, _, _, dir, _ := newDataEnv(t, output.ModeJSON)
	fixtureKeyringHere(t, dir, "prod")
	app := newAppRig(t, dir, "prod")
	path := filepath.Join(t.TempDir(), "keys of prod")
	app.values["<path>"] = path
	printed := app.run(t, "storage_key_export", passphrase)
	quotesNoneOf(t, "the export", string(printed), []string{passphrase})
	armored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := datasphere.ImportKeyring(armored, passphrase); err != nil {
		t.Errorf("the copy does not open with the passphrase: %v", err)
	}
}

func TestTheAppsArgvIsTheCLIs(t *testing.T) {
	argv := appArgv(t)
	dir := vectorConfigDir(t)
	values := func(instance string) map[string]string {
		return map[string]string{"<config>": dir.Path(), "<instance>": instance}
	}
	// No cluster endpoint and no reader recorded: installedInstance records
	// the endpoint install records (since ADR 0024 M3b.8, fix round 4), so
	// it is cleared here.
	meta := installedInstance(t, dir, "atlas")
	meta.Endpoint = ""
	if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
		t.Fatal(err)
	}

	runApp := func(t *testing.T, args []string) ([]byte, int) {
		t.Helper()
		var out, errb bytes.Buffer
		code := run(context.Background(), append([]string{"farcast"}, args...), nil, &out, &errb)
		if errb.Len() != 0 {
			t.Errorf("farcast %v wrote to stderr:\n%s", args, errb.Bytes())
		}
		return out.Bytes(), code
	}
	envelope := func(t *testing.T, out []byte) (kind string, code int) {
		t.Helper()
		var env struct {
			Error *struct {
				Message string `json:"message"`
				Code    int    `json:"code"`
				Kind    string `json:"kind"`
			} `json:"error"`
		}
		if err := json.Unmarshal(out, &env); err != nil || env.Error == nil {
			t.Fatalf("not an error envelope (%v):\n%s", err, out)
		}
		return env.Error.Kind, env.Error.Code
	}

	t.Run("version", func(t *testing.T) {
		out, code := runApp(t, filled(t, argv["version"], values("")))
		if code != 0 {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		var v struct {
			Version string `json:"version"`
			Commit  string `json:"commit"`
		}
		if err := json.Unmarshal(out, &v); err != nil {
			t.Fatalf("%v:\n%s", err, out)
		}
		if v.Version == "" || v.Commit == "" {
			t.Fatalf("version printed no version or no commit:\n%s", out)
		}
	})

	t.Run("instances", func(t *testing.T) {
		out, code := runApp(t, filled(t, argv["instances"], values("")))
		if code != 0 {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		var doc struct {
			Schema    int `json:"schema"`
			Instances []struct {
				Name string `json:"name"`
			} `json:"instances"`
		}
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatalf("%v:\n%s", err, out)
		}
		if doc.Schema != worldSchema || len(doc.Instances) != 1 || doc.Instances[0].Name != "atlas" {
			t.Fatalf("instances printed schema %d and %+v, not schema %d and atlas:\n%s", doc.Schema, doc.Instances, worldSchema, out)
		}
	})

	t.Run("world, the cluster refused before anything is sent", func(t *testing.T) {
		// The cluster's refusal is the sections', not the command's (ADR
		// 0023 M2.4): a document, exit 0, with each section's kind.
		out, code := runApp(t, filled(t, argv["world"], values("atlas")))
		if code != 0 {
			t.Fatalf("exit %d, want 0:\n%s", code, out)
		}
		var doc struct {
			Schema   int           `json:"schema"`
			Sections worldSections `json:"sections"`
		}
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatalf("%v:\n%s", err, out)
		}
		if doc.Schema != worldSchema {
			t.Errorf("world printed schema %d, not %d", doc.Schema, worldSchema)
		}
		wantSections(t, doc.Sections, map[string]string{
			"apps": kindEndpointRefused, "policy": kindEndpointRefused, "spend": kindKernelAbsent,
			"network": kindNotConnected, "seal": "skipped",
		})
	})

	t.Run("world, -- ends the flags", func(t *testing.T) {
		// An instance named like a flag is a name, so it is not found,
		// rather than parsed as -o and leaving world with no argument.
		out, code := runApp(t, filled(t, argv["world"], values("-o")))
		if code != 1 {
			t.Fatalf("exit %d, want 1:\n%s", code, out)
		}
		if kind, _ := envelope(t, out); kind != kindNotFound {
			t.Fatalf("kind %q, want %q", kind, kindNotFound)
		}
	})
}
