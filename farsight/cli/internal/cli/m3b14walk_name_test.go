package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// The install walk of 2026-12-21 (J1): an instance whose name began with
// farcast- installed and could not be released. planck names the
// instance's image registry farcast- and the name, but keeps a name that
// already begins with farcast- whole and labels the registry with it, and
// release reads the instance back from the registry by trimming farcast-,
// so its ownership check expected a shorter name than the label and refused
// the delete, after the cluster was gone, stranding the registry and the
// bucket. install now refuses such a name in both rules (validateInstanceName
// and config.ValidateInstanceName, held to agree by
// TestConfigInstanceRuleIsInstallsRule), and every command that loads a
// record refuses one so named (checkRecordIdentity).

// walkReservedName is a name that passes every clause of install's rule but
// the reserved prefix.
const walkReservedName = "farcast-atlas"

// walkNameRefusal is install's refusal of name, a usage error.
func walkNameRefusal(name string) string {
	return fmt.Sprintf(`instance name %q must not begin with "farcast-": FarCast puts that prefix on the instance's cluster and image registry names itself`, name)
}

// validateInstanceName refuses a name that begins with farcast-, quoting it
// and saying why; farcast as a whole, run on with no hyphen, or later than a
// name's start it takes. Each refused name passes every other clause.
func TestValidateInstanceNameRefusesTheReservedPrefix(t *testing.T) {
	for _, name := range []string{"farcast-a", walkReservedName, "farcast-prod-1", "farcast-" + strings.Repeat("a", maxInstanceName-len("farcast-"))} {
		if err := validateInstanceName(name); err == nil || err.Error() != walkNameRefusal(name) {
			t.Errorf("validateInstanceName(%q) = %v; want %q", name, err, walkNameRefusal(name))
		}
		if !reservedName(name) {
			t.Errorf("reservedName(%q) is false", name)
		}
	}
	for _, name := range []string{"atlas", "farcast", "farcastatlas", "farcast1", "my-farcast-atlas"} {
		if err := validateInstanceName(name); err != nil || reservedName(name) {
			t.Errorf("validateInstanceName(%q) = %v, reservedName %v; want it taken", name, err, reservedName(name))
		}
	}
}

// install refuses a name that begins with farcast- as its first step, a
// usage error, exit 2, in validateInstanceName's words: given by --name at a
// terminal, at the name's prompt, with --setup-only, with --coordinates and
// with --abandon, in human output and in JSON. Nothing is printed but the
// name's prompt, no key is made, planck is never opened, the configuration
// directory is never written, and a pending entry and an instance planted
// under the name, as an earlier farcast could have made them, are never
// read or changed.
func TestInstallRefusesANameBeginningWithFarcast(t *testing.T) {
	type run struct {
		label       string
		interactive bool
		cmd         func(prov string) *installCommand
		stdin       string
		prompt      string
	}
	base := func(prov string) *installCommand {
		return &installCommand{name: walkReservedName, provider: prov, project: m3b14cProject, region: "us-central1", costLimit: 50}
	}
	runs := []run{
		{"--name at a terminal", true, base, "", ""},
		{"the name's prompt", true, func(prov string) *installCommand {
			c := base(prov)
			c.name = ""
			return c
		}, walkReservedName + "\n", "Instance name: "},
		{"--setup-only", false, func(prov string) *installCommand { c := base(prov); c.setupOnly = true; return c }, "", ""},
		// A resume and an abandon take the pending install's values, and
		// no flag of its own.
		{"--coordinates", false, func(string) *installCommand {
			return &installCommand{name: walkReservedName, coordinates: testProjectNumber}
		}, "", ""},
		{"--abandon", false, func(string) *installCommand {
			return &installCommand{name: walkReservedName, abandon: true, assumeYes: true}
		}, "", ""},
	}
	for mode, modeName := range map[output.Mode]string{output.ModeHuman: "human", output.ModeJSON: "json"} {
		for _, r := range runs {
			if mode == output.ModeJSON && r.stdin != "" {
				continue
			}
			t.Run(modeName+", "+r.label, func(t *testing.T) {
				setInteractive(t, r.interactive)
				made := countEnrols(t)
				prov, opened := countedProvider(t, &fakeProvider{})
				env, out, errb, dir := newInstallEnv(t, mode)
				env.In = strings.NewReader(r.stdin)
				// The planted entry and instance, so a step that ran
				// before the name's check would meet them.
				for _, p := range []string{filepath.Join(dir.Path(), "pending", walkReservedName, "identity"), filepath.Join(dir.Path(), "instances", walkReservedName)} {
					if err := os.MkdirAll(p, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				for _, f := range []string{filepath.Join(dir.Path(), "pending", walkReservedName, "pending.yaml"), filepath.Join(dir.Path(), "instances", walkReservedName, "metadata.yaml")} {
					if err := os.WriteFile(f, []byte("name: "+walkReservedName+"\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				before := treeOf(t, dir.Path())
				reads := observeConfigReads(t)
				err := r.cmd(prov).Run(t.Context(), env, nil)
				if _, ok := errors.AsType[*usageError](err); !ok || err.Error() != walkNameRefusal(walkReservedName) || exitCodeOf(err) != 2 {
					t.Errorf("%s (exit %d); want the usage error %q", m3b9dSaid(err), exitCodeOf(err), walkNameRefusal(walkReservedName))
				}
				if out.Len() != 0 || errb.String() != r.prompt {
					t.Errorf("install printed %d bytes and, on stderr, %q; want only %q", out.Len(), printable(errb.String()), r.prompt)
				}
				if n := opened.Load(); n != 0 || made() != 0 {
					t.Errorf("planck was opened %d times, and %d keys made", n, made())
				}
				if got := reads(); len(got) != 0 {
					t.Errorf("install read %d files of the configuration directory", len(got))
				}
				sameTree(t, "a refused install", before, treeOf(t, dir.Path()))
			})
		}
	}
}

// walkReservedRecord saves a record under walkReservedName in a fresh
// configuration directory, as an earlier farcast would have written it: a
// loopback cluster's endpoint and CA, a granted reader and its key, a writer
// key the cluster knows, a keyring, and a valid identity on the fallback
// routes, so only its name is wrong. Its provider is a registered fake that
// refuses every call, so a command that missed the check fails at once.
func walkReservedRecord(t *testing.T, s *kubetest.Server, provider string) config.Dir {
	t.Helper()
	name := walkReservedName
	email := readerName(name) + "@kubetest.invalid"
	keyPEM, certPEM, keyID := readerKey(t, s, "reader", email)
	writerKey := m3b7Writer(t, s)
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance(name); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{
		Name: name, Provider: provider, Project: "proj-test1", Region: "us-central1",
		Cluster: clusterPrefix + name, Endpoint: s.Endpoint(), Status: config.InstanceRunning,
		CostLimit: config.CostLimit{Amount: 50, Currency: "USD", Period: "monthly"},
		Reader:    &config.Reader{Email: email, KeyID: keyID, GrantedAt: readerGrantedAt, Scope: readerScopeMetered},
		Kernel:    &config.Kernel{Deployed: true, Applied: true, Namespaces: []string{"farcast-system", "web"}},
		Identity:  fallbackIdentity(),
	}
	if _, err := config.CheckedIdentity(meta); err != nil {
		t.Fatal("config refuses the record's identity; the record tests more than its name")
	}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	if err := dir.SaveReaderKey(name, keyPEM, certPEM); err != nil {
		stepFailed(t, "dir.SaveReaderKey", err)
	}
	if err := os.WriteFile(filepath.Join(dir.InstancePath(name), "cluster-ca.crt"), s.CAPEM(), 0o600); err != nil {
		stepFailed(t, "os.WriteFile", err)
	}
	if err := dir.SaveInstanceCredentials(name, &config.InstanceCredentials{Provider: provider, ServiceAccountKey: writerKey}); err != nil {
		stepFailed(t, "dir.SaveInstanceCredentials", err)
	}
	mintKeyring(t, dir, name)
	return dir
}

// walkRecordRefusal is checkRecordIdentity's refusal of a record under
// walkReservedName.
func walkRecordRefusal() string {
	return fmt.Sprintf(`instance %q's name begins with "farcast-", which FarCast puts on the instance's cluster and image registry names itself: `+
		`install refuses such a name, and its registry could not be released; farcast renders nothing from its record`, walkReservedName)
}

// Every command that loads an instance's record refuses one under a name
// that begins with farcast-, which no farcast writes now and none an older
// one wrote is supported: credential_missing, in words that name no
// command, nothing sent to the cluster, nothing written, and the provider,
// which refuses every call, never reached. release is among them, under
// --yes, so it deletes no cluster whose registry it could not then delete.
// world carries the refusal in every section, and instances lists the
// record by it.
func TestEveryCommandRefusesARecordUnderTheReservedPrefix(t *testing.T) {
	savedDelete := clusterDeleteTimeout
	clusterDeleteTimeout = 100 * time.Millisecond
	t.Cleanup(func() { clusterDeleteTimeout = savedDelete })
	missed := errors.New("test: a command missed the record's name check and reached the provider")
	provider := registerFake(t, &fakeProvider{
		validateErr: missed, createErr: missed, statusErr: missed, deleteErr: missed, ensureErr: missed,
		regDeleteErr: missed, tokenErr: missed, projectNumberErr: missed, registryGrantErr: missed,
	})
	s := kubetest.New(t)
	scratch := t.TempDir()
	value := filepath.Join(scratch, "value")
	if err := os.WriteFile(value, []byte("v"), 0o600); err != nil {
		stepFailed(t, "os.WriteFile", err)
	}
	n := walkReservedName
	digest := "x@sha256:" + strings.Repeat("a", 64)
	commands := [][]string{
		{"connect", n, "--plan"}, {"connect", n, "--yes"},
		{"redeploy", n, "--plan"}, {"redeploy", n, "--yes"},
		{"run", n, "github.com/user/repo", "--plan"}, {"run", n, "github.com/user/repo", "--yes"},
		{"ps", n}, {"logs", n, "app"}, {"costs", n}, {"usage", n},
		{"build", n, "--repo", "github.com/user/repo", "--app", "app", "--builder-image", digest, "--plan"},
		{"build", n, "--repo", "github.com/user/repo", "--app", "app", "--builder-image", digest, "--yes"},
		{"toolchain", n},
		{"storage", "ls", n}, {"storage", "usage", n}, {"storage", "rm", n + ":key", "-y"},
		{"storage", "cp", n + ":key", "-"}, {"storage", "cp", value, n + ":key"},
		{"storage", "deploy", n, "--plan"}, {"storage", "deploy", n, "--yes"},
		{"storage", "state", n}, {"storage", "seal", n}, {"storage", "unseal", n},
		{"storage", "key", "pin", n, "--plan"}, {"storage", "key", "rotate", n, "--plan"},
		{"storage", "key", "rotate", n, "-y"}, {"storage", "key", "rekey", n, "-y"},
		{"secret", "ls", n, "default/app"}, {"secret", "rm", n, "default/app", "NAME", "-y"},
		{"secret", "set", n, "default/app", "NAME", "--from-file", value},
		{"keeper", "revoke", n, "dev", "-y"},
		{"kernel", "deploy", n, "--plan"}, {"kernel", "deploy", n, "--yes"},
		{"kernel", "meter", n}, {"kernel", "meter", n, "web", "--plan"},
		{"kernel", "confirm", n, "--amount", "1", "--plan"},
		{"ai", "deploy", n, "--plan"}, {"ai", "deploy", n, "--yes"},
		{"ai", "status", n}, {"ai", "hold", n}, {"ai", "release", n},
		{"ai", "task", "list", n}, {"ai", "task", "show", n, "t"}, {"ai", "task", "remove", n, "t", "-y"},
		{"ai", "task", "add", n, "t", "--depth", "casual", "--every", "day", "--time-zone", "UTC", "--prompt-file", value, "-y"},
		{"reader", "init", n}, {"reader", "init", n, "--rotate"},
		{"reader", "record", n, "--key-id", readerTestKeyID}, {"reader", "grant", n, "--plan"},
		{"git-credential", "set", n, "--name", "s", "--username", "u", "--token-file", value, "--plan"},
		{"git-credential", "rm", n, "--name", "s", "--plan"},
		{"release", n, "--yes"},
	}
	for _, args := range commands {
		t.Run(strings.ReplaceAll(strings.Join(args, " "), value, "<value file>"), func(t *testing.T) {
			dir := walkReservedRecord(t, s, provider)
			before, sent := treeOf(t, dir.Path()), len(s.Requests())
			out, errOut, code := farcastIn(t, dir, append([]string{"-o", "json"}, args...)...)
			var env struct {
				Error *struct {
					Message string `json:"message"`
					Kind    string `json:"kind"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(out), &env); err != nil || env.Error == nil || code != 1 {
				t.Fatalf("exit %d, stdout %q, stderr %q; want a refusal's envelope", code, printable(out), printable(errOut))
			}
			if env.Error.Message != walkRecordRefusal() || env.Error.Kind != kindCredentialMissing {
				t.Errorf("refused (kind %s)\n got %q\nwant %q", env.Error.Kind, printable(env.Error.Message), walkRecordRefusal())
			}
			if strings.Contains(env.Error.Message, "'farcast") {
				t.Error("the refusal names a command")
			}
			if n := len(s.Requests()) - sent; n != 0 {
				t.Errorf("the command sent %d requests to the cluster", n)
			}
			sameTree(t, "a refused command", before, treeOf(t, dir.Path()))
		})
	}

	t.Run("world", func(t *testing.T) {
		dir := walkReservedRecord(t, s, provider)
		sent := len(s.Requests())
		out, _, code := farcastIn(t, dir, "-o", "json", "world", n)
		var doc struct {
			Sections map[string]sectionStatus `json:"sections"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 {
			t.Fatalf("world: exit %d; not a document", code)
		}
		worldRefusedEverywhere(t, doc.Sections, walkRecordRefusal(), true)
		if k := len(s.Requests()) - sent; k != 0 {
			t.Errorf("world sent %d requests to the cluster", k)
		}
	})
	t.Run("instances", func(t *testing.T) {
		dir := walkReservedRecord(t, s, provider)
		writeRecord(t, dir, &config.InstanceMetadata{Name: "good", Provider: "gke", Region: "us-central1", Status: config.InstanceRunning})
		out, code := runRouter(t, "--config", dir.Path(), "-o", "json", "instances")
		if code != 0 {
			t.Fatalf("instances: exit %d", code)
		}
		var doc struct {
			Instances []struct {
				Name   string          `json:"name"`
				Error  *sectionProblem `json:"error"`
				Status string          `json:"status"`
			} `json:"instances"`
		}
		if err := json.Unmarshal(out, &doc); err != nil {
			stepFailed(t, "json.Unmarshal", err)
		}
		seen := map[string]*sectionProblem{}
		for _, e := range doc.Instances {
			seen[e.Name] = e.Error
		}
		if p, ok := seen[n]; !ok || p == nil || p.Kind != kindCredentialMissing || p.Message != walkRecordRefusal() {
			t.Errorf("instances lists %s as %+v; want credential_missing, the record's refusal", n, p)
		}
		if p, ok := seen["good"]; !ok || p != nil {
			t.Errorf("instances lists good as %+v; want it read", p)
		}
	})
}

// release refuses a record under the reserved prefix on the certificate
// route too, before anything of it is opened: the identity store is never
// asked, no request reaches the federation, its provider seam opens
// nothing, no storage source is resolved, and nothing is written; in a
// terminal, under --yes, and with neither. The record's keys were made
// under another name and moved, as an earlier farcast's install would have
// left them under this one.
func TestReleaseRefusesACertificateRecordUnderTheReservedPrefix(t *testing.T) {
	for _, row := range []struct {
		label       string
		yes         bool
		interactive bool
		stdin       string
	}{
		{"--yes", true, false, ""},
		{"in a terminal", false, true, walkReservedName + "\n"},
		{"neither", false, false, ""},
	} {
		t.Run(row.label, func(t *testing.T) {
			setInteractive(t, row.interactive)
			fed := kubetest.NewFederation(t)
			log := useCertificateSeams(t, fed)
			dir := vectorConfigDir(t)
			if err := dir.CreateInstance("atlas"); err != nil {
				stepFailed(t, "dir.CreateInstance", err)
			}
			meta := &config.InstanceMetadata{Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1",
				Cluster: clusterPrefix + walkReservedName, Endpoint: "uid.us-central1.gke.goog", Status: config.InstanceRunning}
			setTestRoutes(t, dir, meta, testRoutes{Writer: config.RouteCertificate, Reader: config.RouteCertificate, Fed: fed, Granted: true})
			if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
				stepFailed(t, "dir.SaveInstanceMetadata", err)
			}
			if err := os.Rename(dir.InstancePath("atlas"), dir.InstancePath(walkReservedName)); err != nil {
				t.Fatal(err)
			}
			if _, err := dir.UpdateInstanceMetadata(walkReservedName, func(m *config.InstanceMetadata) error { m.Name = walkReservedName; return nil }); err != nil {
				stepFailed(t, "dir.UpdateInstanceMetadata", err)
			}
			var opened atomic.Int64
			prev := openProviderDefault
			openProviderDefault = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
				opened.Add(1)
				return nil, errors.New("test: release opened its provider")
			}
			t.Cleanup(func() { openProviderDefault = prev })
			journal := recordStorageTokens(t)
			before, calls, sent := treeOf(t, dir.Path()), len(log.Calls()), len(fed.Requests())
			env, out, errb := installEnvAt(dir, output.ModeHuman, strings.NewReader(row.stdin))
			err := (&releaseCommand{assumeYes: row.yes}).Run(t.Context(), env, []string{walkReservedName})
			if err == nil || err.Error() != walkRecordRefusal() || kindOf(classified(err)) != kindCredentialMissing {
				t.Errorf("%s (kind %s); want %q", m3b9dSaid(err), kindOf(classified(err)), walkRecordRefusal())
			}
			if out.Len() != 0 || errb.Len() != 0 {
				t.Errorf("release printed %d bytes and %d on stderr before refusing", out.Len(), errb.Len())
			}
			if k := len(log.Calls()) - calls; k != 0 {
				t.Errorf("the identity store was asked %d times", k)
			}
			if k := len(fed.Requests()) - sent; k != 0 {
				t.Errorf("%d requests reached the federation", k)
			}
			if k := opened.Load(); k != 0 {
				t.Errorf("release opened its provider %d times", k)
			}
			if got := journal.Resolutions(); len(got) != 0 {
				t.Errorf("release resolved %d storage sources", len(got))
			}
			sameTree(t, "a refused release", before, treeOf(t, dir.Path()))
		})
	}
}
