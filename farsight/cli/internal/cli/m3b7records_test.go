package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.7: every record names its routes. The record writers name
// them (install, reader init, reader record); every command that loads a
// record refuses one that names none, which a farcast before M3b.7 wrote, and
// one whose identity config refuses; 'instances' lists such a record with
// its error; reader init and reader record refuse a reader on the
// certificate route; and the reader's state on that route is told by a stat
// of the identity store, never by opening a key.

// msgNoRoute is the refusal of a record that names no identity route, for
// the instance name.
func msgNoRoute(name string) string {
	return fmt.Sprintf("instance %q's record names no identity route; a farcast before M3b.7 wrote it, and that is not supported", name)
}

// rolesOf is id's roles as role=route pairs, sorted, for a comparison that
// does not depend on the order a merge wrote them in.
func rolesOf(id *config.Identity) []string {
	if id == nil {
		return nil
	}
	var out []string
	for _, r := range id.Roles {
		out = append(out, r.Role+"="+string(r.Route))
	}
	slices.Sort(out)
	return out
}

// install names its routes and its drawn identity in the record its
// hand-off saves before it provisions (ADR 0024 M3b.14, §3.6), and every
// later save keeps them, a failed create's included. On the certificate
// route both roles are on it, each with its provider and its anchor's
// NotAfter, with the project's number, the pool, the three accounts and the
// condition's title, EnrolledAt set, and the reader recorded under its
// account's email and not yet granted (C11). On fallback 3 the writer is on
// google_made_key and the reader on none (N14), with the number, the three
// accounts and the title (H8's five), and no pool, provider, anchor,
// EnrolledAt or reader. Each record passes config's check of an identity,
// and every command reads it (recordNamed).
func TestInstallNamesItsRoutes(t *testing.T) {
	check := func(t *testing.T, when string, route config.Route, e m3b14cEntry, meta *config.InstanceMetadata) {
		t.Helper()
		want := []string{"reader=certificate", "writer=certificate"}
		if route == config.RouteGoogleMadeKey {
			want = []string{"reader=none", "writer=google_made_key"}
		}
		if got := rolesOf(meta.Identity); !slices.Equal(got, want) {
			t.Errorf("%s: the record names %v; want %v", when, got, want)
		}
		if _, err := config.CheckedIdentity(meta); err != nil {
			t.Errorf("%s: config refuses the record's identity: %s", when, printable(err.Error()))
		}
		id := meta.Identity
		if id == nil {
			return
		}
		if id.ProjectNumber != testProjectNumber || id.ReaderAccount != e.p.Draw.ReaderAccount || id.WriterAccount != e.p.Draw.WriterAccount ||
			id.NodeAccount != e.p.Draw.NodeAccount || id.ConditionTitle != e.p.Draw.ConditionTitle || len(id.Known) != 0 {
			t.Errorf("%s: the record's number, accounts or title are not the pending install's", when)
		}
		switch route {
		case config.RouteCertificate:
			if id.Pool != e.p.Draw.Pool || id.EnrolledAt.IsZero() {
				t.Errorf("%s: the record's pool is not the drawn one, or it names no enrolment time", when)
			}
			for _, r := range id.Roles {
				provider := e.p.Draw.ReaderProvider
				if r.Role == config.RoleWriter {
					provider = e.p.Draw.WriterProvider
				}
				if r.Provider != provider || r.AnchorNotAfter.IsZero() {
					t.Errorf("%s: the %s role names another provider, or no anchor", when, r.Role)
				}
			}
			if meta.Reader == nil || meta.Reader.Email != e.readerEmail || !meta.Reader.GrantedAt.IsZero() {
				t.Errorf("%s: the reader is not recorded under its account's email, not granted", when)
			}
		default:
			if id.Pool != "" || !id.EnrolledAt.IsZero() || meta.Reader != nil {
				t.Errorf("%s: the fallback-3 record names a pool, an enrolment time or a reader", when)
			}
			for _, r := range id.Roles {
				if r.Provider != "" || !r.AnchorNotAfter.IsZero() {
					t.Errorf("%s: the %s role names a provider or an anchor", when, r.Role)
				}
			}
		}
	}
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		t.Run(string(route)+" an install that provisions", func(t *testing.T) {
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			useCertificateSeams(t, kubetest.NewFederation(t))
			f := &verifyAtCreate{fakeProvider: &fakeProvider{}, dir: dir, name: "prod"}
			prov := registerProvider(t, f)
			e := pendingAtVerified(t, dir, "prod", prov, route, nil)
			env, _, _ := installEnvAt(dir, output.ModeHuman, nil)
			cmd := &installCommand{name: "prod", coordinates: testProjectNumber, assumeYes: true}
			if err := cmd.Run(context.Background(), env, nil); err != nil {
				t.Fatalf("Run: %s", printable(err.Error()))
			}
			if f.err != nil || f.atCreate == nil {
				t.Fatalf("no record as the cluster was created: %s", printable(fmt.Sprint(f.err)))
			}
			check(t, "as the cluster was created", route, e, f.atCreate)
			meta, err := dir.LoadInstanceMetadata("prod")
			if err != nil {
				stepFailed(t, "dir.LoadInstanceMetadata", err)
			}
			check(t, "once installed", route, e, meta)
			// The record install leaves is one every command reads.
			if err := recordNamed(meta, "prod"); err != nil {
				t.Errorf("the installed record is refused (kind %s)", kindOf(classified(err)))
			}
		})
		t.Run(string(route)+" a failed create", func(t *testing.T) {
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			useCertificateSeams(t, kubetest.NewFederation(t))
			f := &fakeProvider{createErr: errors.New("quota exceeded")}
			prov := registerFake(t, f)
			e := pendingAtVerified(t, dir, "boom", prov, route, nil)
			env, _, _ := installEnvAt(dir, output.ModeHuman, nil)
			cmd := &installCommand{name: "boom", coordinates: testProjectNumber, assumeYes: true}
			if err := cmd.Run(context.Background(), env, nil); err == nil {
				t.Fatal("a failed create succeeded")
			}
			meta, err := dir.LoadInstanceMetadata("boom")
			if err != nil {
				stepFailed(t, "dir.LoadInstanceMetadata", err)
			}
			if meta.Status != config.InstanceError {
				t.Errorf("status %q; want error", meta.Status)
			}
			check(t, "after a failed create", route, e, meta)
		})
	}
}

// installedRoutes is a record of name in a Google-mode project with no
// reader: the writer on google_made_key, the reader on none, and
// identity's other roles as given, each the route alone. Since ADR 0024
// M3b.14 install records fallback 3's drawn IDs and number with these
// routes (TestInstallNamesItsRoutes), and config takes the routes alone
// too (H8), so a fixture of the routes stands for a record whose IDs the
// tests that use it do not read.
func installedRoutes(t *testing.T, name string, r testRoutes) (config.Dir, *config.InstanceMetadata) {
	t.Helper()
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance(name); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{
		Name: name, Provider: "gke", Project: "proj-test1", Region: "us-central1",
		Cluster: "farcast-" + name, Endpoint: "uid.us-central1.gke.goog", Status: config.InstanceRunning,
	}
	if r.Reader == "" {
		r.Reader = config.RouteNone
	}
	setTestRoutes(t, dir, meta, r)
	meta.Reader = nil
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	return dir, meta
}

// reader init names the reader's route uploaded_key, the fallback it makes,
// replacing the none install recorded, and keeps the writer's entry whole,
// a certificate-route writer's provider and anchor included; reader record
// names it again, so a record whose reader route was set back to none by
// hand reads as the uploaded key it holds. Each record passes config's check.
func TestReaderInitAndRecordNameTheUploadedKeyRoute(t *testing.T) {
	for _, writer := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		t.Run(string(writer), func(t *testing.T) {
			dir, installed := installedRoutes(t, "atlas", testRoutes{Writer: writer})
			writerEntry := func(m *config.InstanceMetadata) config.DeviceRole {
				for _, r := range m.Identity.Roles {
					if r.Role == config.RoleWriter {
						return r
					}
				}
				t.Fatal("the record names no writer")
				return config.DeviceRole{}
			}
			wantWriter := writerEntry(installed)
			load := func() *config.InstanceMetadata {
				t.Helper()
				m, err := dir.LoadInstanceMetadata("atlas")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				if _, err := config.CheckedIdentity(m); err != nil {
					t.Errorf("config refuses the record's identity: %s", printable(err.Error()))
				}
				return m
			}

			if _, errOut, code := farcastIn(t, dir, "reader", "init", "atlas"); code != 0 {
				t.Fatalf("reader init: exit %d: %s", code, printable(errOut))
			}
			meta := load()
			if route, ok := meta.Identity.RouteOf(config.RoleReader); !ok || route != config.RouteUploadedKey {
				t.Errorf("after reader init the reader's route is %q (%v); want uploaded_key", route, ok)
			}
			if got := writerEntry(meta); got.Route != wantWriter.Route || got.Provider != wantWriter.Provider || !got.AnchorNotAfter.Equal(wantWriter.AnchorNotAfter) {
				t.Errorf("reader init changed the writer's entry (route %q, provider kept %v, anchor kept %v)",
					got.Route, got.Provider == wantWriter.Provider, got.AnchorNotAfter.Equal(wantWriter.AnchorNotAfter))
			}
			if n := len(meta.Identity.Roles); n != 2 {
				t.Errorf("the record names %d roles; want the writer and the reader", n)
			}

			// The reader's route set back to none by hand: reader record
			// names it uploaded_key again.
			if _, err := dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error {
				m.Identity.SetRoute(config.RoleReader, config.RouteNone)
				return nil
			}); err != nil {
				stepFailed(t, "set the reader's route back to none", err)
			}
			if _, errOut, code := farcastIn(t, dir, "reader", "record", "atlas", "--key-id", readerTestKeyID); code != 0 {
				t.Fatalf("reader record: exit %d: %s", code, printable(errOut))
			}
			meta = load()
			if route, ok := meta.Identity.RouteOf(config.RoleReader); !ok || route != config.RouteUploadedKey {
				t.Errorf("after reader record the reader's route is %q (%v); want uploaded_key", route, ok)
			}
			if meta.Reader == nil || meta.Reader.KeyID != readerTestKeyID {
				t.Error("reader record did not record the key id")
			}
			if got := writerEntry(meta); got.Route != wantWriter.Route || got.Provider != wantWriter.Provider {
				t.Errorf("reader record changed the writer's entry (route %q)", got.Route)
			}
		})
	}
}

// setReaderUploadedKey, the upsert reader init and reader record make inside
// their update of the record: the reader's route becomes uploaded_key,
// replacing none or appending, every other role kept; a reader another
// command put on the certificate route, or on any route but none and
// uploaded_key, while they ran is refused, credential_missing on every
// route, and the record left as it was.
func TestSetReaderUploadedKey(t *testing.T) {
	for _, row := range []struct {
		name string
		id   *config.Identity
		want []string
	}{
		{"no identity", nil, []string{"reader=uploaded_key"}},
		{"as install leaves it", &config.Identity{Roles: []config.DeviceRole{
			{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey}, {Role: config.RoleReader, Route: config.RouteNone}}},
			[]string{"reader=uploaded_key", "writer=google_made_key"}},
		{"the writer alone", &config.Identity{Roles: []config.DeviceRole{{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey}}},
			[]string{"reader=uploaded_key", "writer=google_made_key"}},
		{"already uploaded", fallbackIdentity(), []string{"reader=uploaded_key", "writer=google_made_key"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			m := &config.InstanceMetadata{Name: "atlas", Identity: row.id}
			if err := setReaderUploadedKey(m); err != nil {
				t.Fatalf("refused: %s", printable(err.Error()))
			}
			if got := rolesOf(m.Identity); !slices.Equal(got, row.want) {
				t.Errorf("names %v; want %v", got, row.want)
			}
			if _, err := config.CheckedIdentity(m); err != nil {
				t.Errorf("config refuses the result: %s", printable(err.Error()))
			}
		})
	}
	m := &config.InstanceMetadata{Name: "atlas", Identity: &config.Identity{Roles: []config.DeviceRole{
		{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey}, {Role: config.RoleReader, Route: config.RouteCertificate}}}}
	err := setReaderUploadedKey(m)
	if err == nil || err.Error() != `instance "atlas"'s reader was put on the certificate route by another command while this one ran` {
		t.Errorf("a certificate-route reader: %q; want a refusal", printable(fmt.Sprint(err)))
	}
	// Every route it refuses is credential_missing, the certificate route's
	// as the others', and as uploadedKeyReaderRefused's refusal of the same
	// reader met before the write; wrapped as reader init and reader record
	// wrap it, it keeps that kind.
	if !errors.Is(err, errCredentialMissing) || kindOf(classified(err)) != kindCredentialMissing {
		t.Errorf("a certificate-route reader: kind %s; want credential_missing", kindOf(classified(err)))
	}
	if wrapped := fmt.Errorf("record instance %q's reader: %w", "atlas", err); kindOf(classified(wrapped)) != kindCredentialMissing {
		t.Errorf("a certificate-route reader, wrapped as reader init wraps it: kind %s; want credential_missing", kindOf(classified(wrapped)))
	}
	if got := rolesOf(m.Identity); !slices.Equal(got, []string{"reader=certificate", "writer=google_made_key"}) {
		t.Errorf("a refused upsert changed the routes to %v", got)
	}

	// A reader another command put on the public-key route, or on the
	// Google-made-key route, which config accepts for a reader, is no
	// uploaded-key reader: refused, credential_missing, naming the route in
	// words, and never moved onto uploaded_key.
	for _, row := range []struct {
		route config.Route
		want  string
	}{
		{config.RoutePublicKey, `instance "atlas"'s reader was put on the public-key route by another command while this one ran`},
		{config.RouteGoogleMadeKey, `instance "atlas"'s reader was put on the Google-made-key route by another command while this one ran`},
	} {
		t.Run("a reader on "+string(row.route), func(t *testing.T) {
			m := &config.InstanceMetadata{Name: "atlas", Identity: &config.Identity{Roles: []config.DeviceRole{
				{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey}, {Role: config.RoleReader, Route: row.route}}}}
			before := rolesOf(m.Identity)
			err := setReaderUploadedKey(m)
			if err == nil || err.Error() != row.want {
				t.Errorf("\n got %q\nwant %q", printable(fmt.Sprint(err)), row.want)
			}
			if !errors.Is(err, errCredentialMissing) || kindOf(classified(err)) != kindCredentialMissing {
				t.Errorf("kind %s; want credential_missing", kindOf(classified(err)))
			}
			if got := rolesOf(m.Identity); !slices.Equal(got, before) {
				t.Errorf("a refused upsert changed the routes to %v", got)
			}
		})
	}
}

// reader init (with and without --rotate) and reader record refuse a reader
// on the certificate route, whose keys this machine's enrolment made, before
// anything is made or recorded: credential_missing, in their own words, and
// nothing changed in the instance's directory or its identity store.
func TestReaderInitAndRecordRefuseTheCertificateRoute(t *testing.T) {
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance("atlas"); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{
		Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1",
		Cluster: "farcast-atlas", Endpoint: "uid.us-central1.gke.goog", Status: config.InstanceRunning,
	}
	f := setTestRoutes(t, dir, meta, testRoutes{Reader: config.RouteCertificate, Granted: true})
	if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	const (
		initWords   = `instance "atlas"'s reader is on the certificate route; reader init makes an uploaded key, the fallback route; nothing was changed`
		recordWords = `instance "atlas"'s reader is on the certificate route; reader record records an uploaded key's id, the fallback route; nothing was changed`
	)
	for _, row := range []struct {
		args []string
		want string
	}{
		{[]string{"reader", "init", "atlas"}, initWords},
		{[]string{"reader", "init", "atlas", "--rotate"}, initWords},
		{[]string{"reader", "init", "atlas", "--days", "30"}, initWords},
		{[]string{"reader", "record", "atlas", "--key-id", readerTestKeyID}, recordWords},
	} {
		t.Run(strings.Join(row.args, " "), func(t *testing.T) {
			files := treeOf(t, dir.InstancePath("atlas"))
			out, errOut, code := farcastIn(t, dir, append([]string{"-o", "json"}, row.args...)...)
			var env struct {
				Error struct {
					Message string `json:"message"`
					Kind    string `json:"kind"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(out), &env); err != nil || code != 1 || errOut != "" {
				t.Fatalf("exit %d, stderr %q; not an envelope", code, printable(errOut))
			}
			if env.Error.Message != row.want || env.Error.Kind != kindCredentialMissing {
				t.Errorf("refused (kind %s)\n got %q\nwant %q", env.Error.Kind, printable(env.Error.Message), row.want)
			}
			// The instance's directory holds the identity store.
			sameTree(t, "a refused "+row.args[1], files, treeOf(t, dir.InstancePath("atlas")))
			if _, err := os.Stat(filepath.Join(f.Dir, "reader", "leaf.key")); err != nil {
				t.Error("the reader's keys are gone")
			}

			// The human form says the same, on stderr.
			out, errOut, code = farcastIn(t, dir, row.args...)
			if code != 1 || out != "" || errOut != "farcast: "+row.want+"\n" {
				t.Errorf("human: exit %d, stdout %q, stderr %q", code, printable(out), printable(errOut))
			}
		})
	}
}

// reader init (with and without --rotate) and reader record refuse a reader
// on the public-key route, or on the Google-made-key route, which config
// accepts for a reader, as they refuse the certificate route's: no
// uploaded-key reader, never moved onto that route. Each refusal is
// credential_missing, names the route in words and what the command does,
// for the uploaded-key route, and says nothing was written; it names no ID
// and no email. Nothing changes in the instance's directory, with or without
// a reader block and a key on this machine.
func TestReaderInitAndRecordRefuseAReaderOnAnotherRoute(t *testing.T) {
	for _, rt := range []struct {
		route config.Route
		words string
	}{
		{config.RoutePublicKey, "public-key"},
		{config.RouteGoogleMadeKey, "Google-made-key"},
	} {
		for _, block := range []bool{false, true} {
			label := string(rt.route) + ", no reader recorded"
			if block {
				label = string(rt.route) + ", a reader recorded with its key"
			}
			t.Run(label, func(t *testing.T) {
				dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
				if err := dir.CreateInstance("atlas"); err != nil {
					stepFailed(t, "dir.CreateInstance", err)
				}
				meta := &config.InstanceMetadata{
					Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1",
					Cluster: "farcast-atlas", Endpoint: "uid.us-central1.gke.goog", Status: config.InstanceRunning,
				}
				setTestRoutes(t, dir, meta, testRoutes{Reader: rt.route})
				if block {
					meta.Reader = &config.Reader{Email: readerEmail("atlas", meta.Project), KeyID: readerTestKeyID}
					if err := dir.SaveReaderKey("atlas", []byte("a stand-in key; the refusal never reads it"), []byte("a stand-in certificate")); err != nil {
						stepFailed(t, "dir.SaveReaderKey", err)
					}
				}
				if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
					stepFailed(t, "dir.SaveInstanceMetadata", err)
				}
				initWords := `instance "atlas"'s reader is on the ` + rt.words + ` route; reader init makes an uploaded key, for the uploaded-key route; nothing was written`
				recordWords := `instance "atlas"'s reader is on the ` + rt.words + ` route; reader record records an uploaded key's id, for the uploaded-key route; nothing was written`
				for _, row := range []struct {
					args []string
					want string
				}{
					{[]string{"reader", "init", "atlas"}, initWords},
					{[]string{"reader", "init", "atlas", "--rotate"}, initWords},
					{[]string{"reader", "init", "atlas", "--days", "30"}, initWords},
					{[]string{"reader", "record", "atlas", "--key-id", readerTestKeyID}, recordWords},
				} {
					t.Run(strings.ReplaceAll(strings.Join(row.args, " "), readerTestKeyID, "<key id>"), func(t *testing.T) {
						files := treeOf(t, dir.InstancePath("atlas"))
						out, errOut, code := farcastIn(t, dir, append([]string{"-o", "json"}, row.args...)...)
						var env struct {
							Error struct {
								Message string `json:"message"`
								Kind    string `json:"kind"`
							} `json:"error"`
						}
						if err := json.Unmarshal([]byte(out), &env); err != nil || code != 1 || errOut != "" {
							t.Errorf("exit %d, stderr %q; not a refusal's envelope", code, printable(errOut))
						} else if env.Error.Message != row.want || env.Error.Kind != kindCredentialMissing {
							t.Errorf("refused (kind %s)\n got %q\nwant %q", env.Error.Kind, printable(env.Error.Message), row.want)
						}
						sameTree(t, "a refused "+row.args[1], files, treeOf(t, dir.InstancePath("atlas")))
						m, err := dir.LoadInstanceMetadata("atlas")
						if err != nil {
							stepFailed(t, "dir.LoadInstanceMetadata", err)
						}
						if got := routeOf(m, config.RoleReader); got != rt.route {
							t.Errorf("the reader's route is now %q; want it kept", got)
						}

						// The human form says the same, on stderr.
						out, errOut, code = farcastIn(t, dir, row.args...)
						if code != 1 || out != "" || errOut != "farcast: "+row.want+"\n" {
							t.Errorf("human: exit %d, stdout of %d bytes, stderr %q", code, len(out), printable(errOut))
						}
						sameTree(t, "a refused "+row.args[1]+" (human)", files, treeOf(t, dir.InstancePath("atlas")))
					})
				}
			})
		}
	}
}

// m3b7Writer is a writer credentials.yaml registered with a server once,
// for many records.
func m3b7Writer(t *testing.T, s *kubetest.Server) string {
	t.Helper()
	writer := s.Credential("writer")
	key, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": writer.Email,
		"private_key_id": writer.PrivateKeyID, "private_key": string(writer.PrivateKeyPEM),
	})
	if err != nil {
		stepFailed(t, "json.Marshal", err)
	}
	return string(key)
}

// Every command that loads an instance's record refuses one that names no
// identity route, which a farcast before M3b.7 wrote, and one whose identity
// config refuses, before it uses the record: credential_missing, in words
// that name no command (no command would make the record one farcast
// reads), nothing sent and nothing written. Each record is otherwise one
// every command could read and write with: a loopback cluster's endpoint
// and CA, a granted reader and its key, and a writer key the cluster knows,
// so a command that missed the check would reach the cluster. Its provider is
// a registered fake that refuses every call, for which no storage provider is
// known, and release waits on a cluster delete for a moment only: a command
// that missed the check fails at once, and never builds a Google client.
func TestEveryCommandRefusesARecordItCannotReadTheRoutesOf(t *testing.T) {
	savedDelete := clusterDeleteTimeout
	clusterDeleteTimeout = 100 * time.Millisecond
	t.Cleanup(func() { clusterDeleteTimeout = savedDelete })
	missed := errors.New("test: a command missed the record's identity check and reached the provider")
	provider := registerFake(t, &fakeProvider{
		validateErr: missed, createErr: missed, statusErr: missed, deleteErr: missed, ensureErr: missed,
		regDeleteErr: missed, tokenErr: missed, projectNumberErr: missed, registryGrantErr: missed,
	})
	s := kubetest.New(t)
	email := readerName("atlas") + "@kubetest.invalid"
	keyPEM, certPEM, keyID := readerKey(t, s, "reader", email)
	writerKey := m3b7Writer(t, s)
	scratch := t.TempDir()
	value := filepath.Join(scratch, "value")
	if err := os.WriteFile(value, []byte("v"), 0o600); err != nil {
		stepFailed(t, "os.WriteFile", err)
	}
	digest := "x@sha256:" + strings.Repeat("a", 64)
	commands := [][]string{
		{"connect", "atlas", "--plan"}, {"connect", "atlas", "--yes"},
		{"redeploy", "atlas", "--plan"}, {"redeploy", "atlas", "--yes"},
		{"run", "atlas", "github.com/user/repo", "--plan"}, {"run", "atlas", "github.com/user/repo", "--yes"},
		{"ps", "atlas"}, {"logs", "atlas", "app"}, {"costs", "atlas"}, {"usage", "atlas"},
		{"build", "atlas", "--repo", "github.com/user/repo", "--app", "app", "--builder-image", digest, "--plan"},
		{"build", "atlas", "--repo", "github.com/user/repo", "--app", "app", "--builder-image", digest, "--yes"},
		{"toolchain", "atlas"},
		{"storage", "ls", "atlas"}, {"storage", "usage", "atlas"}, {"storage", "rm", "atlas:key", "-y"},
		{"storage", "cp", "atlas:key", "-"}, {"storage", "cp", value, "atlas:key"},
		{"storage", "deploy", "atlas", "--plan"}, {"storage", "deploy", "atlas", "--yes"},
		{"storage", "state", "atlas"}, {"storage", "seal", "atlas"}, {"storage", "unseal", "atlas"},
		{"storage", "key", "pin", "atlas", "--plan"}, {"storage", "key", "rotate", "atlas", "--plan"},
		{"storage", "key", "rotate", "atlas", "-y"}, {"storage", "key", "rekey", "atlas", "-y"},
		{"secret", "ls", "atlas", "default/app"}, {"secret", "rm", "atlas", "default/app", "NAME", "-y"},
		{"secret", "set", "atlas", "default/app", "NAME", "--from-file", value},
		{"keeper", "revoke", "atlas", "dev", "-y"},
		{"kernel", "deploy", "atlas", "--plan"}, {"kernel", "deploy", "atlas", "--yes"},
		{"kernel", "meter", "atlas"}, {"kernel", "meter", "atlas", "web", "--plan"},
		{"kernel", "confirm", "atlas", "--amount", "1", "--plan"},
		{"ai", "deploy", "atlas", "--plan"}, {"ai", "deploy", "atlas", "--yes"},
		{"ai", "status", "atlas"}, {"ai", "hold", "atlas"}, {"ai", "release", "atlas"},
		{"ai", "task", "list", "atlas"}, {"ai", "task", "show", "atlas", "t"}, {"ai", "task", "remove", "atlas", "t", "-y"},
		{"ai", "task", "add", "atlas", "t", "--depth", "casual", "--every", "day", "--time-zone", "UTC", "--prompt-file", value, "-y"},
		{"reader", "init", "atlas"}, {"reader", "init", "atlas", "--rotate"},
		{"reader", "record", "atlas", "--key-id", readerTestKeyID}, {"reader", "grant", "atlas", "--plan"},
		{"git-credential", "set", "atlas", "--name", "s", "--username", "u", "--token-file", value, "--plan"},
		{"git-credential", "rm", "atlas", "--name", "s", "--plan"},
		{"release", "atlas", "--yes"},
	}
	refusedIdentity := &config.Identity{Pool: "Not-A-Pool-0001", Roles: fallbackIdentity().Roles}
	_, refusal := config.CheckedIdentity(&config.InstanceMetadata{Identity: refusedIdentity})
	if refusal == nil || strings.Contains(refusal.Error(), "Not-A-Pool") {
		t.Fatalf("config's refusal of the pool is missing or quotes it (%v)", refusal != nil)
	}
	for _, variant := range []struct {
		name string
		id   *config.Identity
		want string
	}{
		{"no identity", nil, msgNoRoute("atlas")},
		{"no roles", &config.Identity{}, msgNoRoute("atlas")},
		{"an identity config refuses", refusedIdentity,
			fmt.Sprintf(`instance "atlas"'s record of its identity is refused (%s)`, refusal)},
	} {
		t.Run(variant.name, func(t *testing.T) {
			for _, args := range commands {
				// The value file's absolute path is named by what it is: a
				// subtest's name is printed when it fails.
				t.Run(strings.ReplaceAll(strings.Join(args, " "), value, "<value file>"), func(t *testing.T) {
					dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
					if err := dir.CreateInstance("atlas"); err != nil {
						stepFailed(t, "dir.CreateInstance", err)
					}
					var id *config.Identity
					if variant.id != nil {
						c := *variant.id
						c.Roles = slices.Clone(variant.id.Roles)
						id = &c
					}
					meta := &config.InstanceMetadata{
						Name: "atlas", Provider: provider, Project: "proj-test1", Region: "us-central1",
						Cluster: "farcast-atlas", Endpoint: s.Endpoint(), Status: config.InstanceRunning,
						CostLimit: config.CostLimit{Amount: 50, Currency: "USD", Period: "monthly"},
						Reader:    &config.Reader{Email: email, KeyID: keyID, GrantedAt: readerGrantedAt, Scope: readerScopeMetered},
						Kernel:    &config.Kernel{Deployed: true, Applied: true, Namespaces: []string{"farcast-system", "web"}},
						Identity:  id,
					}
					if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
						stepFailed(t, "dir.SaveInstanceMetadata", err)
					}
					if err := dir.SaveReaderKey("atlas", keyPEM, certPEM); err != nil {
						stepFailed(t, "dir.SaveReaderKey", err)
					}
					if err := os.WriteFile(filepath.Join(dir.InstancePath("atlas"), "cluster-ca.crt"), s.CAPEM(), 0o600); err != nil {
						stepFailed(t, "os.WriteFile", err)
					}
					if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: provider, ServiceAccountKey: writerKey}); err != nil {
						stepFailed(t, "dir.SaveInstanceCredentials", err)
					}
					// A keyring, so the storage commands that read it first
					// reach the record.
					mintKeyring(t, dir, "atlas")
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
					if env.Error.Message != variant.want || env.Error.Kind != kindCredentialMissing {
						t.Errorf("refused (kind %s)\n got %q\nwant %q", env.Error.Kind, printable(env.Error.Message), variant.want)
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
		})
	}
	// world carries the refusal in every section, as it carries a reader
	// that cannot read in its cluster sections: the tunnel's sections too, so
	// a record with no tunnel says the refusal, not that it is not connected,
	// and the seal is skipped with no keyholder. The cluster is never reached.
	for _, id := range []*config.Identity{nil, refusedIdentity} {
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		writeRecord(t, dir, &config.InstanceMetadata{Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1", Endpoint: s.Endpoint(), Status: config.InstanceRunning,
			Kernel: &config.Kernel{Deployed: true, Applied: true, Namespaces: []string{"farcast-system", "web"}}})
		if _, err := dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error { m.Identity = id; return nil }); err != nil {
			stepFailed(t, "dir.UpdateInstanceMetadata", err)
		}
		sent := len(s.Requests())
		out, _, code := farcastIn(t, dir, "-o", "json", "world", "atlas")
		var doc struct {
			Sections map[string]sectionStatus `json:"sections"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 {
			t.Fatalf("world: exit %d; not a document", code)
		}
		want := msgNoRoute("atlas")
		if id != nil {
			want = fmt.Sprintf(`instance "atlas"'s record of its identity is refused (%s)`, refusal)
		}
		worldRefusedEverywhere(t, doc.Sections, want, true)
		if n := len(s.Requests()) - sent; n != 0 {
			t.Errorf("world sent %d requests to the cluster", n)
		}
	}
}

// worldRefusedEverywhere checks that each of world's five sections carries
// the refusal want, credential_missing, or, for the seal when sealSkipped, is
// skipped and carries nothing.
func worldRefusedEverywhere(t *testing.T, sections map[string]sectionStatus, want string, sealSkipped bool) {
	t.Helper()
	worldRefusedAs(t, sections, want, want, sealSkipped)
}

// worldRefusedAs checks that each of world's cluster sections (spend, apps,
// policy) carries the refusal cluster and each of its tunnel sections
// (network, seal) the refusal tunnel, each credential_missing, or, for the
// seal when sealSkipped, is skipped and carries nothing; and that no
// section's message names 'kernel deploy', which refuses every record these
// tests refuse.
func worldRefusedAs(t *testing.T, sections map[string]sectionStatus, cluster, tunnel string, sealSkipped bool) {
	t.Helper()
	for _, name := range []string{"spend", "apps", "policy", "network", "seal"} {
		st, ok := sections[name]
		if !ok {
			t.Errorf("world has no %s section", name)
			continue
		}
		if st.Error != nil && strings.Contains(st.Error.Message, "kernel deploy") {
			t.Errorf("world's %s section names 'kernel deploy', which refuses this record", name)
		}
		want := cluster
		if name == "network" || name == "seal" {
			want = tunnel
		}
		if name == "seal" && sealSkipped {
			if st.Skipped == "" || st.Error != nil || st.Read {
				t.Errorf("world's seal section: skipped %v, an error %v, read %v; want it skipped alone", st.Skipped != "", st.Error != nil, st.Read)
			}
			continue
		}
		if p := st.Error; p == nil || p.Kind != kindCredentialMissing || p.Message != want || st.Read {
			var got string
			if p != nil {
				got = p.Kind + ": " + printable(p.Message)
			}
			t.Errorf("world's %s section = %q (read %v); want credential_missing, %q", name, got, st.Read, want)
		}
	}
}

// world on a connected record whose identity farcast refuses, which names no
// identity route or whose identity config refuses: nothing is dialled, the
// operator's dial identity under fatline/ is never read, and every section,
// the network's and the seal's among them, carries the refusal the cluster
// sections carry, credential_missing, its message scrubbed as theirs are;
// the seal is skipped where no keyholder is deployed. With no kernel
// recorded the spend section carries the refusal too, never that no kernel
// meters the instance: 'kernel deploy', which that would name, refuses the
// record. A record whose name field names another instance is refused in
// the tunnel sections in the identity's words for the name given, and in
// the cluster sections in the name's words, and nothing is dialled.
func TestWorldRefusesARecordItCannotReadTheRoutesOfInEverySection(t *testing.T) {
	refusedIdentity := &config.Identity{Pool: "Not-A-Pool-0001", Roles: fallbackIdentity().Roles}
	_, refusal := config.CheckedIdentity(&config.InstanceMetadata{Identity: refusedIdentity})
	if refusal == nil || strings.Contains(refusal.Error(), "Not-A-Pool") {
		t.Fatalf("config's refusal of the pool is missing or quotes it (%v)", refusal != nil)
	}
	refused := fmt.Sprintf(`instance "atlas"'s record of its identity is refused (%s)`, refusal)
	const otherName = `instance "atlas"'s record names the instance "other"; farcast renders nothing from it`
	for _, row := range []struct {
		name      string
		id        *config.Identity
		keyholder bool
		noKernel  bool
		// recorded is the record's name field, "" for the name given.
		recorded string
		// cluster is the cluster sections' refusal, "" for want.
		want, cluster string
	}{
		{name: "no identity, a keyholder deployed", keyholder: true, want: msgNoRoute("atlas")},
		{name: "no identity, no keyholder", want: msgNoRoute("atlas")},
		{name: "an identity config refuses, a keyholder deployed", id: refusedIdentity, keyholder: true, want: refused},
		{name: "an identity config refuses, no keyholder", id: refusedIdentity, want: refused},
		{name: "no identity, no kernel", keyholder: true, noKernel: true, want: msgNoRoute("atlas")},
		{name: "an identity config refuses, no kernel", id: refusedIdentity, keyholder: true, noKernel: true, want: refused},
		{name: "no identity, the record naming another instance, a keyholder deployed", keyholder: true, recorded: "other",
			want: msgNoRoute("atlas"), cluster: otherName},
		{name: "no identity, the record naming another instance, no keyholder", recorded: "other",
			want: msgNoRoute("atlas"), cluster: otherName},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newWorldFixture(t)
			meta, err := f.dir.LoadInstanceMetadata("atlas")
			if err != nil {
				stepFailed(t, "dir.LoadInstanceMetadata", err)
			}
			if meta.Carrier == nil || meta.Carrier.Endpoint == "" {
				t.Fatal("the fixture records no tunnel; the row tests nothing")
			}
			meta.Identity = nil
			if row.id != nil {
				c := *row.id
				c.Roles = slices.Clone(row.id.Roles)
				meta.Identity = &c
			}
			if !row.keyholder {
				meta.Keyholder = nil
			}
			if row.noKernel {
				meta.Kernel = nil
			}
			if row.recorded != "" {
				meta.Name = row.recorded
			}
			if err := f.dir.SaveInstanceMetadata("atlas", meta); err != nil {
				stepFailed(t, "dir.SaveInstanceMetadata", err)
			}
			cluster := row.want
			if row.cluster != "" {
				cluster = row.cluster
			}
			// The refusals name no value scrubMessage replaces, so their
			// scrubbed texts are the texts the sections must carry.
			for _, want := range []string{row.want, cluster} {
				if got := scrubMessage(want, meta); got != want {
					t.Fatalf("the refusal scrubs to %q", printable(got))
				}
			}
			reads := observeConfigReads(t)
			doc, _ := f.run(t)
			if f.connects != 0 {
				t.Errorf("world dialled the FatLine tunnel %d times for a record whose identity it refuses", f.connects)
			}
			fatline := filepath.Join(f.dir.InstancePath("atlas"), "fatline") + string(filepath.Separator)
			for _, p := range reads() {
				if strings.HasPrefix(p, fatline) {
					t.Errorf("world read the operator's dial identity (%s)", filepath.Base(p))
				}
			}
			sections := map[string]sectionStatus{
				"spend": doc.Sections.Spend, "apps": doc.Sections.Apps, "policy": doc.Sections.Policy,
				"network": doc.Sections.Network, "seal": doc.Sections.Seal,
			}
			worldRefusedAs(t, sections, cluster, row.want, !row.keyholder)
		})
	}
}

// worldNoKernel is world's spend section for instance name with no kernel
// recorded, as before M3b.7.
func worldNoKernel(name string) string {
	return fmt.Sprintf("instance %q has no kernel, so nothing is metering it; run 'farcast kernel deploy %s'", name, name)
}

// worldSectionIs checks that st is the refusal kind, message want, and was
// not read.
func worldSectionIs(t *testing.T, section string, st sectionStatus, kind, want string) {
	t.Helper()
	if p := st.Error; p == nil || p.Kind != kind || p.Message != want || st.Read {
		var got string
		if p != nil {
			got = p.Kind + ": " + printable(p.Message)
		}
		t.Errorf("world's %s section = %q (read %v); want %s, %q", section, got, st.Read, kind, want)
	}
}

// world on a record whose identity farcast reads, the writer on
// google_made_key, with no kernel and a reader the cluster sections refuse,
// credential_missing (not yet verified read-only, or not recorded): the
// spend section says no kernel meters the instance, in its words from
// before M3b.7, and never the reader's refusal, which only a record whose
// identity is refused carries there; apps and policy carry the reader's
// refusal, and nothing is sent to the cluster.
func TestWorldSaysNoKernelMetersARecordWhoseReaderIsRefused(t *testing.T) {
	for _, row := range []struct {
		name string
		edit func(*config.InstanceMetadata)
		want string
	}{
		{"the reader not verified", func(*config.InstanceMetadata) {},
			`instance "atlas"'s reader has not been verified read-only; run 'farcast reader grant atlas'`},
		{"no reader recorded", func(m *config.InstanceMetadata) { m.Reader = nil },
			`instance "atlas" has no reader identity; run 'farcast reader init atlas'`},
	} {
		t.Run(row.name, func(t *testing.T) {
			s := kubetest.New(t)
			dir, meta := readerInstance(t, s, readName, false)
			row.edit(meta)
			if meta.Kernel != nil || meta.Reader != nil && !meta.Reader.GrantedAt.IsZero() {
				t.Fatal("the fixture records a kernel or a granted reader; the row tests nothing")
			}
			if _, err := config.CheckedIdentity(meta); err != nil || !writerOpensHere(meta) {
				t.Fatal("the record's identity is refused, or its writer is not on google_made_key; the row tests nothing")
			}
			if err := dir.SaveInstanceMetadata(readName, meta); err != nil {
				stepFailed(t, "dir.SaveInstanceMetadata", err)
			}
			doc, errb := runWorldRead(t, dir)
			worldSectionIs(t, "spend", doc.sections["spend"], kindKernelAbsent, worldNoKernel(readName))
			for _, section := range []string{"apps", "policy"} {
				worldSectionIs(t, section, doc.sections[section], kindCredentialMissing, row.want)
			}
			if len(errb) != 0 {
				t.Errorf("world wrote to stderr: %s", printable(string(errb)))
			}
			if n := len(s.Requests()); n != 0 {
				t.Errorf("world sent %d requests for a reader it refuses", n)
			}
		})
	}
}

// world on a record held under atlas whose name field names another
// instance, "other", and whose identity farcast reads, with no kernel: the
// record is no refusal of the whole command. The cluster is never opened,
// and apps and policy carry the name's refusal, credential_missing; spend
// says no kernel meters the instance, in its words from before M3b.7, and
// never the name's refusal; and the tunnel sections read on their own: the
// tunnel is dialled once, the network is read, and the seal is read where a
// keyholder is deployed and skipped where none is.
func TestWorldReadsTheTunnelOfARecordNamingAnotherInstance(t *testing.T) {
	const otherName = `instance "atlas"'s record names the instance "other"; farcast renders nothing from it`
	for _, keyholder := range []bool{true, false} {
		label := "no keyholder"
		if keyholder {
			label = "a keyholder deployed"
		}
		t.Run(label, func(t *testing.T) {
			f := newWorldFixture(t)
			meta, err := f.dir.LoadInstanceMetadata("atlas")
			if err != nil {
				stepFailed(t, "dir.LoadInstanceMetadata", err)
			}
			if meta.Carrier == nil || meta.Carrier.Endpoint == "" {
				t.Fatal("the fixture records no tunnel; the row tests nothing")
			}
			meta.Name, meta.Identity, meta.Kernel = "other", fallbackIdentity(), nil
			if !keyholder {
				meta.Keyholder = nil
			}
			if _, err := config.CheckedIdentity(meta); err != nil {
				stepFailed(t, "config refuses the record's identity", err)
			}
			if err := f.dir.SaveInstanceMetadata("atlas", meta); err != nil {
				stepFailed(t, "dir.SaveInstanceMetadata", err)
			}
			doc, _ := f.run(t)
			if f.connects != 1 {
				t.Errorf("world dialled the FatLine tunnel %d times; want once, for both tunnel sections", f.connects)
			}
			if f.ref.Meta != nil {
				t.Error("world opened the cluster for a record that names another instance")
			}
			worldSectionIs(t, "spend", doc.Sections.Spend, kindKernelAbsent, worldNoKernel("atlas"))
			worldSectionIs(t, "apps", doc.Sections.Apps, kindCredentialMissing, otherName)
			worldSectionIs(t, "policy", doc.Sections.Policy, kindCredentialMissing, otherName)
			if st := doc.Sections.Network; st.Error != nil || !st.Read {
				t.Errorf("world's network section: an error %v, read %v; want it read", st.Error != nil, st.Read)
			}
			st := doc.Sections.Seal
			switch {
			case keyholder && (st.Error != nil || !st.Read || st.Skipped != ""):
				t.Errorf("world's seal section: an error %v, read %v, skipped %v; want it read", st.Error != nil, st.Read, st.Skipped != "")
			case !keyholder && (st.Error != nil || st.Read || st.Skipped == ""):
				t.Errorf("world's seal section: an error %v, read %v, skipped %v; want it skipped", st.Error != nil, st.Read, st.Skipped != "")
			}
			if keyholder && !slices.Equal(f.seal.asked, []int{0, 1}) {
				t.Errorf("world asked the keyholder's replicas %v; want [0 1]", f.seal.asked)
			}
		})
	}
}

// The commands that read every record on this machine treat one that names
// no identity route as they treat one that will not load: keeper enroll
// fails closed, naming it, and certifies nothing; keeper status's fleet
// leaves its rows out. A keeper enrol for an instance whose own record names
// no route is refused as every command refuses it.
func TestKeeperScansTreatARecordWithNoRouteAsUnreadable(t *testing.T) {
	t.Run("its own record", func(t *testing.T) {
		env, _, _, dir, passFile := keeperEnv(t, output.ModeHuman)
		req, fp := makeRequest(t, env)
		if _, err := dir.UpdateInstanceMetadata("prod", func(m *config.InstanceMetadata) error { m.Identity = nil; return nil }); err != nil {
			stepFailed(t, "dir.UpdateInstanceMetadata", err)
		}
		before := treeOf(t, dir.InstancePath("prod"))
		packet, err := enrollFrom(t, env, passFile, "phone", req, fp)
		if err == nil || err.Error() != msgNoRoute("prod") || kindOf(classified(err)) != kindCredentialMissing {
			t.Errorf("enroll = %q; want %q", printable(fmt.Sprint(err)), msgNoRoute("prod"))
		}
		if _, serr := os.Stat(packet); serr == nil {
			t.Error("a refused enrolment wrote a packet")
		}
		sameTree(t, "a refused enrolment", before, treeOf(t, dir.InstancePath("prod")))
	})

	t.Run("another instance's record", func(t *testing.T) {
		env, out, _, dir, passFile := keeperEnv(t, output.ModeHuman)
		req, fp := makeRequest(t, env)
		if err := dir.CreateInstance("old"); err != nil {
			stepFailed(t, "dir.CreateInstance", err)
		}
		if err := dir.SaveInstanceMetadata("old", &config.InstanceMetadata{Name: "old",
			Keepers: []config.Keeper{{Device: "bench", KeySHA256: []string{strings.Repeat("c", 64)}, Budget: 3, Window: 7 * 24 * time.Hour}}}); err != nil {
			stepFailed(t, "dir.SaveInstanceMetadata", err)
		}
		packet, err := enrollFrom(t, env, passFile, "phone", req, fp)
		want := "cannot check the key against old's records (" + msgNoRoute("old") + "); nothing was issued"
		if err == nil || err.Error() != want {
			t.Errorf("enroll = %q; want %q", printable(fmt.Sprint(err)), want)
		}
		if _, serr := os.Stat(packet); serr == nil {
			t.Error("a refused enrolment wrote a packet")
		}

		out.Reset()
		if err := (&keeperStatusCommand{}).Run(context.Background(), env, nil); err != nil {
			t.Fatalf("keeper status: %s", printable(err.Error()))
		}
		if got := out.String(); strings.Contains(got, "bench") || strings.Contains(got, "3 reseeds") {
			t.Errorf("keeper status lists the rows of a record that names no route:\n%s", printable(got))
		}

		// With the route named, the same record's rows count again: the
		// scan skipped it for its routes alone.
		if _, err := dir.UpdateInstanceMetadata("old", func(m *config.InstanceMetadata) error { m.Identity = fallbackIdentity(); return nil }); err != nil {
			stepFailed(t, "dir.UpdateInstanceMetadata", err)
		}
		out.Reset()
		if err := (&keeperStatusCommand{}).Run(context.Background(), env, nil); err != nil {
			t.Fatalf("keeper status: %s", printable(err.Error()))
		}
		if !strings.Contains(out.String(), "bench") {
			t.Errorf("keeper status leaves out a record that names its routes:\n%s", printable(out.String()))
		}
	})
}

// instances lists a record that names no identity route, and one whose
// identity config refuses, by its error, credential_missing, as it lists an
// unreadable one, with no reader state; the others are listed as before. The
// error quotes the name the listing found the record under, never the
// record's own name field, which may name another instance.
func TestInstancesListsARecordWithoutRoutesByItsError(t *testing.T) {
	dir := vectorConfigDir(t)
	writeRecord(t, dir, &config.InstanceMetadata{Name: "good", Provider: "gke", Region: "us-central1", Status: config.InstanceRunning})
	for _, name := range []string{"noid", "refused"} {
		writeRecord(t, dir, &config.InstanceMetadata{Name: name, Provider: "gke", Region: "us-central1", Status: config.InstanceRunning})
	}
	// renamed's record, with no identity, names the instance "elsewhere".
	if err := dir.CreateInstance("renamed"); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	if err := dir.SaveInstanceMetadata("renamed", &config.InstanceMetadata{Name: "elsewhere", Provider: "gke", Region: "us-central1", Status: config.InstanceRunning}); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	if _, err := dir.UpdateInstanceMetadata("noid", func(m *config.InstanceMetadata) error { m.Identity = nil; return nil }); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
	if _, err := dir.UpdateInstanceMetadata("refused", func(m *config.InstanceMetadata) error {
		m.Identity.Roles = append(m.Identity.Roles, config.DeviceRole{Role: config.RoleReader, Route: config.RouteNone})
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
	m, err := dir.LoadInstanceMetadata("refused")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	_, refusal := config.CheckedIdentity(m)
	if refusal == nil {
		t.Fatal("config accepts a role named twice; the row tests nothing")
	}

	out, code := runRouter(t, "--config", dir.Path(), "-o", "json", "instances")
	if code != 0 {
		t.Fatalf("instances: exit %d", code)
	}
	var doc struct {
		Instances []struct {
			Name   string          `json:"name"`
			Status string          `json:"status"`
			Reader *string         `json:"reader"`
			Error  *sectionProblem `json:"error"`
		} `json:"instances"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		stepFailed(t, "json.Unmarshal", err)
	}
	want := map[string]string{
		"noid":    msgNoRoute("noid"),
		"refused": fmt.Sprintf(`instance "refused"'s record of its identity is refused (%s)`, refusal),
		"renamed": msgNoRoute("renamed"),
	}
	seen := 0
	for _, e := range doc.Instances {
		switch e.Name {
		case "good":
			seen++
			if e.Error != nil || e.Reader == nil || *e.Reader != readerNone || e.Status != config.InstanceRunning {
				t.Errorf("good: status %q, an error %v; want it listed, with no reader", e.Status, e.Error != nil)
			}
		case "elsewhere":
			t.Error("instances listed a record under its own name field, not the name it is held under")
		case "noid", "refused", "renamed":
			seen++
			if e.Error != nil && strings.Contains(e.Error.Message, "elsewhere") {
				t.Errorf("%s: the error quotes the record's own name field, not the name it is listed under", e.Name)
			}
			if e.Error == nil || e.Error.Kind != kindCredentialMissing || e.Error.Message != want[e.Name] || e.Status != "" ||
				e.Reader != nil && *e.Reader != "" {
				var got string
				if e.Error != nil {
					got = e.Error.Kind + ": " + printable(e.Error.Message)
				}
				t.Errorf("%s: status %q, error %q; want credential_missing, %q, and nothing else of the record", e.Name, e.Status, got, want[e.Name])
			}
		}
	}
	if seen != 4 {
		t.Errorf("instances listed %d of the four records", seen)
	}
}

// statInstance records name on the certificate route in dir, its store
// enrolled for the reader and, with writer, the writer, granted as given.
func statInstance(t *testing.T, dir config.Dir, name string, writer config.Route, granted bool) (*config.InstanceMetadata, *certificateFixture) {
	t.Helper()
	if err := dir.CreateInstance(name); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{Name: name, Provider: "gke", Project: "proj-test1", Region: "us-central1", Status: config.InstanceRunning}
	f := setTestRoutes(t, dir, meta, testRoutes{Writer: writer, Reader: config.RouteCertificate, Granted: granted})
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	return meta, f
}

// On the certificate route the reader's state is told by the identity
// store's open and the reader role's RoleState, which stat, and never by
// OpenForRead, which opens a key (ADR 0024 M3b.7): the reader role present
// is not_granted or granted by the record's grant; no reader recorded, no
// identity directory or no reader role is key_missing, a writer's keys held
// beside it or not; a store whose mode is unsafe, an identity directory
// others can reach, one this account cannot read, and a store whose
// reader's anchor renewal was interrupted are the entry's error,
// record_unreadable, in fixed words naming no path. A FIFO in the reader's
// leaf.key, which any open of it would block on, and a writer/ at mode 000
// change nothing: instances answers in bound, having asked the store for
// nothing but its open and the roles' state, for the state: the reader's,
// and since ADR 0024 M3b.12 the writer's where it is on the certificate
// route (heldRoles), a stat that holds a writer/ at mode 000 as present.
func TestInstancesToldTheCertificateReaderByAStat(t *testing.T) {
	dir := vectorConfigDir(t)
	fake := kubetest.NewFederation(t)
	log := useCertificateSeams(t, fake)
	_, granted := statInstance(t, dir, "granted", config.RouteCertificate, true)
	statInstance(t, dir, "notgranted", "", false)
	m, _ := statInstance(t, dir, "unrecorded", "", true)
	m.Reader = nil
	if err := dir.SaveInstanceMetadata("unrecorded", m); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	_, nodir := statInstance(t, dir, "nodir", "", true)
	// norole's writer is enrolled, so its store still holds a role once
	// reader/ is gone: only the reader's counts.
	_, norole := statInstance(t, dir, "norole", config.RouteCertificate, true)
	_, unsafe := statInstance(t, dir, "unsafe", "", true)
	_, unsafeDir := statInstance(t, dir, "unsafedir", "", true)
	_, unreadable := statInstance(t, dir, "unreadable", "", true)
	_, interrupted := statInstance(t, dir, "interrupted", "", true)
	t.Cleanup(func() { _ = os.Chmod(unreadable.Dir, 0o700) })
	for _, step := range []struct {
		name string
		do   func() error
	}{
		{"remove nodir's identity directory", func() error { return os.RemoveAll(nodir.Dir) }},
		{"remove norole's reader directory", func() error { return os.RemoveAll(filepath.Join(norole.Dir, "reader")) }},
		{"open unsafe's reader directory to others", func() error { return os.Chmod(filepath.Join(unsafe.Dir, "reader"), 0o755) }},
		{"open unsafedir's identity directory to others", func() error { return os.Chmod(unsafeDir.Dir, 0o755) }},
		{"close unreadable's identity directory", func() error { return os.Chmod(unreadable.Dir, 0o000) }},
		{"interrupt interrupted's anchor renewal", func() error {
			return os.Rename(filepath.Join(interrupted.Dir, "reader"), filepath.Join(interrupted.Dir, "reader.next"))
		}},
	} {
		if err := step.do(); err != nil {
			stepFailed(t, step.name, err)
		}
	}
	if norole.Writer.LeafDER() == nil {
		t.Fatal("norole holds no writer's keys; the row cannot show only the reader's role counts")
	}
	// A user who can read a mode-000 directory (root) cannot show the
	// permission row: it is left out, and the store opened again.
	unreadableRow := true
	if _, err := os.ReadDir(unreadable.Dir); err == nil {
		unreadableRow = false
		if err := os.Chmod(unreadable.Dir, 0o700); err != nil {
			stepFailed(t, "reopen unreadable's identity directory", err)
		}
		t.Log("running as a user who can read a mode-000 directory; the permission row is skipped")
	}
	// granted's reader leaf.key is a FIFO, and its writer/ is mode 000.
	key := filepath.Join(granted.Dir, "reader", "leaf.key")
	if err := os.Remove(key); err != nil {
		stepFailed(t, "os.Remove", err)
	}
	if err := syscall.Mkfifo(key, 0o600); err != nil {
		t.Skipf("no FIFO on this system: %s", printable(err.Error()))
	}
	writerDir := filepath.Join(granted.Dir, "writer")
	if err := os.Chmod(writerDir, 0o000); err != nil {
		stepFailed(t, "os.Chmod", err)
	}
	t.Cleanup(func() { _ = os.Chmod(writerDir, 0o700) })

	done := make(chan []byte, 1)
	go func() {
		var out, errb bytes.Buffer
		run(context.Background(), []string{"farcast", "--config", dir.Path(), "-o", "json", "instances"}, strings.NewReader(""), &out, &errb)
		done <- out.Bytes()
	}()
	var out []byte
	select {
	case out = <-done:
	case <-time.After(10 * time.Second):
		// A reader blocked on the FIFO: a writer's open releases it. One
		// blocked on anything else is reported as such, without waiting on it.
		if w, err := os.OpenFile(key, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = w.Close()
		}
		select {
		case <-done:
			t.Fatal("instances opened the reader's leaf.key: it blocked on a FIFO")
		case <-time.After(5 * time.Second):
			t.Fatal("instances is still blocked once the FIFO was released: it waits on something else")
		}
	}
	var doc struct {
		Instances []struct {
			Name   string          `json:"name"`
			Reader *string         `json:"reader"`
			Error  *sectionProblem `json:"error"`
		} `json:"instances"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal("instances printed no document")
	}
	states := map[string]string{
		"granted": readerGranted, "notgranted": readerNotGranted, "unrecorded": readerKeyMissing,
		"nodir": readerKeyMissing, "norole": readerKeyMissing,
	}
	errs := map[string]string{
		"unsafe":      `instance "unsafe"'s identity store on this machine is readable by other accounts on this machine, or is not a private directory or plain file of its own`,
		"unsafedir":   `instance "unsafedir"'s identity store on this machine is readable by other accounts on this machine, or is not a private directory or plain file of its own`,
		"unreadable":  `instance "unreadable"'s identity store on this machine could not be checked (permission denied)`,
		"interrupted": `instance "interrupted"'s identity store on this machine holds an anchor renewal whose commit was interrupted`,
	}
	if !unreadableRow {
		delete(errs, "unreadable")
		states["unreadable"] = readerGranted
	}
	for _, e := range doc.Instances {
		if want, ok := states[e.Name]; ok {
			if e.Error != nil || e.Reader == nil || *e.Reader != want {
				var got string
				if e.Reader != nil {
					got = *e.Reader
				}
				t.Errorf("%s: reader %q, an error %v; want %s", e.Name, got, e.Error != nil, want)
			}
			delete(states, e.Name)
			continue
		}
		if want, ok := errs[e.Name]; ok {
			if e.Error == nil || e.Error.Kind != kindRecordUnreadable || e.Error.Message != want {
				var got string
				if e.Error != nil {
					got = e.Error.Kind + ": " + printable(e.Error.Message)
				}
				t.Errorf("%s: error %q; want record_unreadable, %q", e.Name, got, want)
			}
			if e.Error != nil && holdsSecretShape(e.Error.Message, dir.Path()) {
				t.Errorf("%s: the error names a path or an ID", e.Name)
			}
			delete(errs, e.Name)
		}
	}
	if len(states)+len(errs) != 0 {
		t.Errorf("instances did not list %d of the records", len(states)+len(errs))
	}
	var writerStates int
	for _, c := range log.Calls() {
		switch {
		case c.Purpose != purposeState || (c.Op != "Open" && c.Op != "RoleState"):
			t.Errorf("instances asked the identity store for %+v; want only its open and the roles' state, for the state", c)
		case c.Role == kube.Writer && c.Op == "RoleState":
			writerStates++
		case c.Role != kube.Reader:
			t.Errorf("instances asked the identity store for %+v; want the writer's role state alone of the writer", c)
		}
	}
	// granted and norole hold the writer on the certificate route.
	if writerStates != 2 {
		t.Errorf("instances asked %d writer role states; want granted's and norole's", writerStates)
	}
	if len(log.Calls()) == 0 {
		t.Error("instances never asked the identity store")
	}
	if fi, err := os.Lstat(key); err != nil || fi.Mode()&os.ModeNamedPipe == 0 {
		t.Error("the FIFO is gone")
	}
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("instances sent %d requests", n)
	}
}

// The plans' gate (requireGrantedReader, and run's requireRunReader) tells a
// certificate-route reader's state by the same stat, and its remedy names no
// command that would itself refuse that route: not reader init, reader
// record or --rotate, which each refuse it, but this machine's enrolment,
// which records a reader the record does not hold whatever keys the store
// has. A store the gate cannot tell is refused in
// fixed words, credential_missing, as a read refuses it: a reader directory
// or an identity directory others can reach, an identity directory this
// account cannot read, the reader's anchor renewal interrupted. A granted
// reader passes, having opened no key and asked the store of the reader's
// role alone; the uploaded-key route's remedies, and the Google-made-key
// writer's, are as they were.
//
// The remedies follow the writer's route whatever the reader's: a writer on
// google_made_key or, from ADR 0024 M3b.8, on the certificate route opens on
// this machine, so only there is 'reader grant' a step to run; on the
// uploaded-key and public-key routes, on none and with no writer named, the
// remedy says when 'reader grant' verifies the reader. The clause beside it
// (ADR 0024 M3b.8, readerGateClause) offers --yes only with a writer this
// machine opens (yesGetsPast): on google_made_key, and, since ADR 0024
// M3b.11, whose plans' Google reads are the reader's before consent and the
// writer's after it, on the certificate route too; and it offers a run
// in a terminal beside it only where the reader's
// route is none, whose terminal run reads as the writer after its yes; each
// for a certificate-route reader not granted and for an uploaded-key or none
// reader in state none, not_uploaded or not_granted.
//
// A reader on the public-key route, or on another route openRole refuses
// but none, has no state the gate tells: each gate refuses it in openRole's
// words, whatever its record holds, granted included.
func TestThePlanGateKnowsTheCertificateRoute(t *testing.T) {
	dir := vectorConfigDir(t)
	fake := kubetest.NewFederation(t)
	log := useCertificateSeams(t, fake)
	granted, _ := statInstance(t, dir, "granted", "", true)
	notGranted, _ := statInstance(t, dir, "notgranted", "", false)
	notGrantedCert, _ := statInstance(t, dir, "ngcert", config.RouteCertificate, false)
	missing, f := statInstance(t, dir, "missing", "", true)
	if err := os.RemoveAll(filepath.Join(f.Dir, "reader")); err != nil {
		stepFailed(t, "os.RemoveAll", err)
	}
	unrecorded, held := statInstance(t, dir, "unrecorded", "", true)
	unrecorded.Reader = nil
	if roles, err := held.Store.Roles(); err != nil || !slices.Contains(roles, devicekey.Reader) {
		t.Fatalf("unrecorded's store does not hold the reader (%v); the row tests nothing", err != nil)
	}
	unsafe, uf := statInstance(t, dir, "unsafe", "", true)
	interrupted, inf := statInstance(t, dir, "interrupted", "", true)
	unsafeDir, udf := statInstance(t, dir, "unsafedir", "", true)
	unreadable, unf := statInstance(t, dir, "unreadable", "", true)
	t.Cleanup(func() { _ = os.Chmod(unf.Dir, 0o700) })
	if err := os.Chmod(filepath.Join(uf.Dir, "reader"), 0o755); err != nil {
		stepFailed(t, "open unsafe's reader directory to others", err)
	}
	if err := os.Rename(filepath.Join(inf.Dir, "reader"), filepath.Join(inf.Dir, "reader.next")); err != nil {
		stepFailed(t, "interrupt interrupted's anchor renewal", err)
	}
	if err := os.Chmod(udf.Dir, 0o755); err != nil {
		stepFailed(t, "open unsafedir's identity directory to others", err)
	}
	if err := os.Chmod(unf.Dir, 0o000); err != nil {
		stepFailed(t, "close unreadable's identity directory", err)
	}
	// A user who can read a mode-000 directory (root) cannot show the
	// permission rows: they are left out, and the directory opened again.
	unreadableRows := true
	if _, err := os.ReadDir(unf.Dir); err == nil {
		unreadableRows = false
		if err := os.Chmod(unf.Dir, 0o700); err != nil {
			stepFailed(t, "reopen unreadable's identity directory", err)
		}
		t.Log("running as a user who can read a mode-000 directory; the permission rows are skipped")
	}

	if err := requireGrantedReader(dir, granted, "kernel deploy", consentPlan); err != nil {
		t.Errorf("a granted certificate-route reader is refused (kind %s)", kindOf(classified(err)))
	}
	if err := requireRunReader(dir, granted); err != nil {
		t.Errorf("run's gate refuses a granted certificate-route reader (kind %s)", kindOf(classified(err)))
	}
	err := requireGrantedReader(dir, missing, "kernel deploy", consentConfirm)
	want := `'farcast kernel deploy --confirm' reads the cluster as instance "missing"'s reader, whose state is key missing; ` +
		`this machine holds no reader keys for it on the certificate route; 'farcast device add missing' makes them, from M3b.16, or run it with --yes`
	if err == nil || err.Error() != want || kindOf(classified(err)) != kindCredentialMissing {
		t.Errorf("a certificate-route reader with no keys:\n got %q\nwant %q", printable(fmt.Sprint(err)), want)
	}
	for _, refuses := range []string{"reader init", "reader record", "--rotate", "reader.key"} {
		if err != nil && strings.Contains(err.Error(), refuses) {
			t.Errorf("the remedy names %q, which refuses the certificate route", refuses)
		}
	}

	const (
		unsafeDirWords  = `instance "unsafedir"'s identity store on this machine is readable by other accounts on this machine, or is not a private directory or plain file of its own`
		unreadableWords = `instance "unreadable"'s identity store on this machine could not be checked (permission denied)`
	)
	for _, row := range []struct {
		name string
		gate func() error
		want string
	}{
		// An identity directory others can reach (config.ErrUnsafePath)
		// and one this account cannot read (fs.ErrPermission): the same
		// kind a read gives them.
		{"an identity directory others can reach", func() error {
			return requireGrantedReader(dir, unsafeDir, "kernel deploy", consentPlan)
		}, unsafeDirWords},
		{"run's gate, an identity directory others can reach", func() error {
			return requireRunReader(dir, unsafeDir)
		}, unsafeDirWords},
		{"an identity directory this account cannot read", func() error {
			return requireGrantedReader(dir, unreadable, "build", consentConfirm)
		}, unreadableWords},
		{"run's gate, an identity directory this account cannot read", func() error {
			return requireRunReader(dir, unreadable)
		}, unreadableWords},
		// No reader recorded, the store holding the reader: device add
		// records it; no keys are said to be missing.
		{"no reader recorded, the store holding it", func() error {
			return requireGrantedReader(dir, unrecorded, "kernel deploy", consentPlan)
		}, `'farcast kernel deploy --plan' reads the cluster as instance "unrecorded"'s reader, whose state is key missing; ` +
			`its reader on the certificate route is not recorded on this machine; 'farcast device add unrecorded' records it, from M3b.16, or run it with --yes`},
		// The writer on google_made_key: reader grant works, and so does
		// a run with --yes, whose writer reads the cluster itself (ADR
		// 0024 M3b.8); the reader's route is not none, so a terminal would
		// read as the reader too, and is not offered.
		{"not granted, the writer on google_made_key", func() error {
			return requireGrantedReader(dir, notGranted, "build", consentPlan)
		}, `'farcast build --plan' reads the cluster as instance "notgranted"'s reader, whose state is not granted; run 'farcast reader grant notgranted', or run it with --yes`},
		{"run's gate, not granted, the writer on google_made_key", func() error {
			return requireRunReader(dir, notGranted)
		}, `'farcast run --confirm' computes the deploy plan as instance "notgranted"'s reader, whose state is not granted; run 'farcast reader grant notgranted', or run it with --yes. Nothing was written.`},
		// The writer on the certificate route: from ADR 0024 M3b.8 this
		// machine opens it, so reader grant is a step to run; and since
		// M3b.11 its writer makes build's and run's plans' Google reads
		// after consent (googleWriterRefused passes it), so --yes is offered
		// too.
		{"not granted, the writer on the certificate route", func() error {
			return requireGrantedReader(dir, notGrantedCert, "build", consentConfirm)
		}, `'farcast build --confirm' reads the cluster as instance "ngcert"'s reader, whose state is not granted; run 'farcast reader grant ngcert', or run it with --yes`},
		{"run's gate, not granted, the writer on the certificate route", func() error {
			return requireRunReader(dir, notGrantedCert)
		}, `'farcast run --confirm' computes the deploy plan as instance "ngcert"'s reader, whose state is not granted; run 'farcast reader grant ngcert', or run it with --yes. Nothing was written.`},
		// A store the gate cannot tell: the same kind a read gives it.
		{"a reader directory others can reach", func() error {
			return requireGrantedReader(dir, unsafe, "storage deploy", consentPlan)
		}, `instance "unsafe"'s identity store on this machine is readable by other accounts on this machine, or is not a private directory or plain file of its own`},
		{"run's gate, a reader directory others can reach", func() error {
			return requireRunReader(dir, unsafe)
		}, `instance "unsafe"'s identity store on this machine is readable by other accounts on this machine, or is not a private directory or plain file of its own`},
		{"the reader's anchor renewal interrupted", func() error {
			return requireGrantedReader(dir, interrupted, "kernel deploy", consentConfirm)
		}, `instance "interrupted"'s identity store on this machine holds an anchor renewal whose commit was interrupted`},
	} {
		t.Run(row.name, func(t *testing.T) {
			if row.want == unreadableWords && !unreadableRows {
				t.Skip("this account can read a mode-000 directory")
			}
			err := row.gate()
			if err == nil || err.Error() != row.want {
				t.Errorf("\n got %q\nwant %q", printable(fmt.Sprint(err)), row.want)
			}
			if !errors.Is(err, errCredentialMissing) || kindOf(classified(err)) != kindCredentialMissing {
				t.Errorf("kind %s; want credential_missing", kindOf(classified(err)))
			}
			if err != nil && holdsSecretShape(err.Error(), dir.Path()) {
				t.Errorf("the refusal names a path, an email, a number or an ID: %q", printable(err.Error()))
			}
		})
	}

	// The remedies by the writer's route, for each reader the gate refuses.
	writers := []struct {
		label string
		route config.Route // "" names no writer at all
		// step is when 'reader grant' verifies the reader, where this
		// machine does not open the writer; "" where it does.
		step string
	}{
		{"the writer on google_made_key", config.RouteGoogleMadeKey, ""},
		{"the writer on the certificate route", config.RouteCertificate, ""},
		{"the writer on uploaded_key", config.RouteUploadedKey, " from M3b.17, when the writer on the uploaded-key route opens"},
		{"the writer on public_key", config.RoutePublicKey, " from M3b.18, when the writer on the public-key route opens"},
		{"the writer on none", config.RouteNone, "; it opens the instance's writer, and this machine's record names none; " + deviceAddWriterAt},
		{"no writer named", "", "; it opens the instance's writer, and this machine's record names none; " + deviceAddWriterAt},
	}
	readers := []struct {
		label string
		route config.Route
		state string
	}{
		{"a certificate-route reader not granted", config.RouteCertificate, readerNotGranted},
		{"an uploaded-key reader in state none", config.RouteUploadedKey, readerNone},
		{"an uploaded-key reader in state not_uploaded", config.RouteUploadedKey, readerNotUploaded},
		{"an uploaded-key reader in state not_granted", config.RouteUploadedKey, readerNotGranted},
		{"the reader on none in state none", config.RouteNone, readerNone},
	}
	for wi, w := range writers {
		for ri, r := range readers {
			name := fmt.Sprintf("q2w%dr%d", wi, ri)
			meta := gateRecord(t, dir, name, w.route, r.route, r.state)
			plan, run := gateRefusals(name, w.step == "", w.step == "", r.route == config.RouteNone,
				strings.ReplaceAll(w.step, "%s", name), r.state)
			for _, g := range []struct {
				name string
				gate func() error
				want string
			}{
				{"kernel deploy --plan", func() error { return requireGrantedReader(dir, meta, "kernel deploy", consentPlan) }, plan},
				{"run --confirm", func() error { return requireRunReader(dir, meta) }, run},
			} {
				t.Run(w.label+", "+r.label+", "+g.name, func(t *testing.T) {
					err := g.gate()
					if err == nil || err.Error() != g.want {
						t.Errorf("\n got %q\nwant %q", printable(fmt.Sprint(err)), g.want)
					}
					if !errors.Is(err, errCredentialMissing) || kindOf(classified(err)) != kindCredentialMissing {
						t.Errorf("kind %s; want credential_missing", kindOf(classified(err)))
					}
					if err != nil && holdsSecretShape(err.Error(), dir.Path()) {
						t.Errorf("the refusal names a path, an email, a number or an ID: %q", printable(err.Error()))
					}
					if w.step != "" && err != nil {
						// Each opens the writer, which this machine does not.
						for _, opens := range []string{"terminal", "--yes", "run 'farcast reader grant"} {
							if strings.Contains(err.Error(), opens) {
								t.Errorf("the remedy offers %q, which opens a writer this machine does not open", opens)
							}
						}
					}
				})
			}
		}
	}

	// A reader on the public-key route, or on any other route openRole
	// refuses but none (the Google-made-key route, the writer's, which
	// config accepts for a reader), is no uploaded-key reader, whatever its
	// record holds: no reader recorded, no key id, a key id not granted, or
	// granted. Each gate refuses it in openRole's own words,
	// credential_missing, whatever the writer's route, and names neither
	// 'reader grant' nor 'reader init', which each refuse it too, nor a run
	// in a terminal.
	for wi, w := range writers[:2] {
		for ri, r := range []struct {
			label string
			route config.Route
			// want is openRole's refusal, for the instance's name.
			want string
		}{
			{"a reader on the public-key route", config.RoutePublicKey, `instance %q's reader on the public-key route opens from M3b.18; nothing was sent`},
			{"a reader on the Google-made-key route", config.RouteGoogleMadeKey, `instance %q's reader on the google_made_key route is not one farcast opens; nothing was sent`},
		} {
			for si, state := range []string{readerNone, readerNotUploaded, readerNotGranted, readerGranted} {
				name := fmt.Sprintf("pdw%dr%ds%d", wi, ri, si)
				meta := gateRecord(t, dir, name, w.route, r.route, state)
				want := fmt.Sprintf(r.want, name)
				if routeOf(meta, config.RoleReader) != r.route {
					t.Fatalf("%s's reader is not on the route the row names; the row tests nothing", name)
				}
				for _, g := range []struct {
					name string
					gate func() error
				}{
					{"kernel deploy --plan", func() error { return requireGrantedReader(dir, meta, "kernel deploy", consentPlan) }},
					{"build --confirm", func() error { return requireGrantedReader(dir, meta, "build", consentConfirm) }},
					{"run --confirm", func() error { return requireRunReader(dir, meta) }},
				} {
					t.Run(w.label+", "+r.label+", its record in state "+state+", "+g.name, func(t *testing.T) {
						err := g.gate()
						if err == nil || err.Error() != want {
							t.Errorf("\n got %q\nwant %q", printable(fmt.Sprint(err)), want)
						}
						if !errors.Is(err, errCredentialMissing) || kindOf(classified(err)) != kindCredentialMissing {
							t.Errorf("kind %s; want credential_missing", kindOf(classified(err)))
						}
						for _, refuses := range []string{"reader grant", "reader init", "reader record", "terminal"} {
							if err != nil && strings.Contains(err.Error(), refuses) {
								t.Errorf("the refusal names %q, which refuses a reader on this route", refuses)
							}
						}
					})
				}
			}
		}
	}

	for _, c := range log.Calls() {
		if c.Op == "OpenForRead" || c.Role != kube.Reader || c.Purpose != purposeState {
			t.Errorf("the gate asked the identity store for %+v; want its open and the reader's role, for the state", c)
		}
	}

	// The uploaded-key route's key_missing remedy is unchanged.
	if got := readerRemedy(readerKeyMissing, &config.InstanceMetadata{Name: "atlas", Identity: fallbackIdentity()}); got != "copy reader.key from the machine that made it, or run 'farcast reader init atlas --rotate'" {
		t.Errorf("the uploaded-key route's remedy: %q", got)
	}
	cert := &config.InstanceMetadata{Name: "atlas", Identity: &config.Identity{Roles: []config.DeviceRole{{Role: config.RoleReader, Route: config.RouteCertificate}}}}
	if got := readerRemedy(readerKeyMissing, cert); got != "its reader on the certificate route is not recorded on this machine; 'farcast device add atlas' records it, from M3b.16" {
		t.Errorf("the certificate route's remedy: %q", got)
	}
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("the gate sent %d requests", n)
	}
}

// gateRecord records name in dir with its writer on writer ("" names no
// writer) and its reader on reader, in state: a certificate-route reader is
// enrolled in the identity store and recorded, not granted; any other is
// recorded as state says (none, not_uploaded, not_granted or granted), with
// a stand-in reader.key where state needs one, which the gate stats and
// never opens. config accepts the record.
func gateRecord(t *testing.T, dir config.Dir, name string, writer, reader config.Route, state string) *config.InstanceMetadata {
	t.Helper()
	if err := dir.CreateInstance(name); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{Name: name, Provider: "gke", Project: "proj-test1", Region: "us-central1", Status: config.InstanceRunning}
	setTestRoutes(t, dir, meta, testRoutes{Writer: writer, Reader: reader})
	if writer == "" {
		meta.Identity.Roles = slices.DeleteFunc(meta.Identity.Roles, func(r config.DeviceRole) bool { return r.Role == config.RoleWriter })
	}
	if reader != config.RouteCertificate {
		switch state {
		case readerNotUploaded:
			meta.Reader = &config.Reader{Email: readerEmail(name, meta.Project)}
		case readerNotGranted:
			meta.Reader = &config.Reader{Email: readerEmail(name, meta.Project), KeyID: readerTestKeyID}
		case readerGranted:
			meta.Reader = &config.Reader{Email: readerEmail(name, meta.Project), KeyID: readerTestKeyID, GrantedAt: readerGrantedAt, Scope: readerScopeMetered}
		}
		if meta.Reader != nil {
			if err := dir.SaveReaderKey(name, []byte("a stand-in key; the gate never opens it"), []byte("a stand-in certificate")); err != nil {
				stepFailed(t, "dir.SaveReaderKey", err)
			}
		}
	}
	if _, err := config.CheckedIdentity(meta); err != nil {
		stepFailed(t, "config refuses the record's identity", err)
	}
	want := writer
	if want == "" {
		want = config.RouteNone
	}
	if got := routeOf(meta, config.RoleWriter); got != want {
		t.Fatalf("the record's writer is on %q; want %q", got, want)
	}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	return meta
}

// gateRefusals are the plan gate's refusal, for 'kernel deploy --plan', and
// run's, for a reader of name in state, whose writer this machine opens
// (opens) or opens at step: only where it opens is 'reader grant' a step to
// run. --yes is offered (ADR 0024 M3b.8, readerGateClause) only where the
// writer makes these commands' Google calls (google), on the Google-made-key
// route and, since ADR 0024 M3b.11, on the certificate route; and a run in a
// terminal beside it only where the reader's route is none (summary), whose
// interactive run reads as the writer after its yes.
func gateRefusals(name string, opens, google, summary bool, step, state string) (plan, run string) {
	grant := fmt.Sprintf("run 'farcast reader grant %s'", name)
	if !opens {
		grant = fmt.Sprintf("'farcast reader grant %s' verifies it", name) + step
	}
	remedy := grant
	switch {
	case state == readerNone && opens:
		remedy = fmt.Sprintf("run 'farcast reader init %s', the printed Cloud Shell script, 'farcast reader record' and 'farcast reader grant'", name)
	case state == readerNone:
		remedy = fmt.Sprintf("run 'farcast reader init %s', the printed Cloud Shell script and 'farcast reader record'; ", name) + grant
	case state == readerNotUploaded && opens:
		remedy = fmt.Sprintf("run the printed Cloud Shell script, then 'farcast reader record %s --key-id <id>' and 'farcast reader grant %s'", name, name)
	case state == readerNotUploaded:
		remedy = fmt.Sprintf("run the printed Cloud Shell script, then 'farcast reader record %s --key-id <id>'; ", name) + grant
	}
	said := strings.ReplaceAll(state, "_", " ")
	plan = fmt.Sprintf("'farcast kernel deploy --plan' reads the cluster as instance %q's reader, whose state is %s; %s", name, said, remedy)
	run = fmt.Sprintf("'farcast run --confirm' computes the deploy plan as instance %q's reader, whose state is %s; %s", name, said, remedy)
	switch {
	case google && summary:
		plan += ", or run it with --yes or in a terminal"
		run += ", or run it with --yes or in a terminal"
	case google:
		plan += ", or run it with --yes"
		run += ", or run it with --yes"
	}
	return plan, run + ". Nothing was written."
}

// An anchor that has expired on this machine (the store enrolled 391 days
// ago; an anchor lasts 390) is credential_expired since ADR 0024 M3b.12,
// through the router as a command reports it, after the router's warning
// that it has ended, and in world's cluster sections, which stop asking the
// cluster on it, and its identity section, which carries the cluster open's
// refusal and opens nothing again; nothing is sent, and no leaf is renewed
// under it. The writer's expired anchor, opened after the command's
// consent, is the same kind.
func TestAnExpiredAnchorIsCredentialExpired(t *testing.T) {
	s, fake, dir, meta, f, log := certInstanceAt(t, "atlas", testRoutes{Now: time.Now().Add(-391 * 24 * time.Hour), Granted: true}, []string{"web"})
	seedReadCommands(t, s, dir, meta)
	store := treeOf(t, f.Dir)
	want := `instance "atlas"'s reader on the certificate route was not opened at the role's keys: the role's anchor on this machine has expired, and a human paste renews it; nothing was sent`

	out, errOut, code := farcastIn(t, dir, "-o", "json", "ps", "atlas")
	var env struct {
		Error struct {
			Message string `json:"message"`
			Kind    string `json:"kind"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || code != 1 {
		t.Fatalf("ps: exit %d, stderr %q; not an envelope", code, printable(errOut))
	}
	if env.Error.Kind != kindCredentialExpired || env.Error.Message != want {
		t.Errorf("ps refused (kind %s)\n got %q\nwant %q", env.Error.Kind, printable(env.Error.Message), want)
	}
	ended := "warning: instance \"atlas\"'s reader anchor on this machine ended on "
	if !strings.HasPrefix(errOut, ended) {
		t.Errorf("ps's stderr does not begin with the router's warning that the anchor ended: %q", printable(errOut))
	}

	before := len(log.Calls())
	out, _, code = farcastIn(t, dir, "-o", "json", "world", "atlas")
	var doc struct {
		Sections map[string]struct {
			Error *sectionProblem `json:"error"`
		} `json:"sections"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 {
		t.Fatalf("world: exit %d; not a document", code)
	}
	for _, section := range []string{"apps", "policy", "identity"} {
		if p := doc.Sections[section].Error; p == nil || p.Kind != kindCredentialExpired || p.Message != want {
			t.Errorf("world's %s section is not the expired anchor's credential_expired (an error %v)", section, p != nil)
		}
	}
	// The cluster open's alone: the identity section opened nothing again.
	if calls := log.Calls()[before:]; !slices.Equal(calls, r5Calls(purposeRead)) {
		t.Errorf("world: the identity store saw %+v; want the cluster open's alone", calls)
	}
	if n := len(fake.Requests()) + len(s.Requests()); n != 0 {
		t.Errorf("an expired anchor sent %d requests", n)
	}
	sameTree(t, "an expired anchor's open", store, treeOf(t, f.Dir))

	t.Run("the writer after consent", func(t *testing.T) {
		_, fake, dir, meta, f, _ := certInstanceAt(t, "atlas", testRoutes{Writer: config.RouteCertificate, Now: time.Now().Add(-391 * 24 * time.Hour), Granted: true}, nil)
		store := treeOf(t, f.Dir)
		_, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer, Consent: writerConsent(consentYes, true)}, purposeWrite)
		want := `instance "atlas"'s writer on the certificate route was not opened at the role's keys: the role's anchor on this machine has expired, and a human paste renews it`
		if err == nil || err.Error() != want || !errors.Is(err, errCredentialExpired) || kindOf(classified(err)) != kindCredentialExpired {
			t.Errorf("the writer's open = %v; want credential_expired, %q", err, want)
		}
		if n := len(fake.Requests()); n != 0 {
			t.Errorf("the writer's expired anchor sent %d requests", n)
		}
		sameTree(t, "the writer's expired anchor's open", store, treeOf(t, f.Dir))
	})
}

// countedProvider registers f under a name of its own, and counts each
// time the provider is opened.
func countedProvider(t *testing.T, f *fakeProvider) (string, *atomic.Int64) {
	t.Helper()
	var opened atomic.Int64
	name := fmt.Sprintf("fake-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), providerSeq.Add(1))
	planck.Register(name, func(planck.Config) (planck.Provider, error) { opened.Add(1); return f, nil })
	return name, &opened
}

// release reaches Google as the writer only for a record that names this
// machine's writer on google_made_key or, since ADR 0024 M3b.10, on the
// certificate route (TestM3b10bReleaseOnTheCertificateRouteWithNoBucketIsTheFederatedWriter):
// with the writer on none, on the public-key or the uploaded-key route, or
// no writer named, it refuses in googleAPIRefused's words
// (googleWriterRefused), credential_missing, exit 1, before credentials.yaml
// is read, before any storage source is resolved and before its provider
// seam opens anything, under --yes and (F2, fix round 8) with neither a
// terminal nor --yes, each under -o json and in human output; nothing is
// deleted, and the tree is as it was.
func TestReleaseRefusesEveryWriterRouteButTheGoogleMadeKey(t *testing.T) {
	for _, row := range []struct {
		name   string
		writer config.Route // "" names no writer
		want   string
	}{
		{"the writer on none", config.RouteNone,
			`instance "atlas"'s record names no writer on this machine ('farcast device add atlas --role writer' adds it, from M3b.16), so its Google API calls are not made with the installer's key; the installer's key was not read`},
		{"the writer on public_key", config.RoutePublicKey,
			`instance "atlas"'s Google API calls on the public-key route are not made before M3b.18; the installer's key was not read`},
		{"the writer on uploaded_key", config.RouteUploadedKey,
			`instance "atlas"'s Google API calls on the uploaded-key route are not made before M3b.17; the installer's key was not read`},
		{"no writer named", "",
			`instance "atlas"'s record names no writer on this machine ('farcast device add atlas --role writer' adds it, from M3b.16), so its Google API calls are not made with the installer's key; the installer's key was not read`},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := &fakeProvider{}
			prov := registerFake(t, f)
			// The router's release opens planck through its provider seam,
			// openProviderDefault (ADR 0024 M3b.10): counted here.
			var opened atomic.Int64
			prev := openProviderDefault
			openProviderDefault = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
				opened.Add(1)
				return f, nil
			}
			t.Cleanup(func() { openProviderDefault = prev })
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			if err := dir.CreateInstance("atlas"); err != nil {
				stepFailed(t, "dir.CreateInstance", err)
			}
			meta := &config.InstanceMetadata{Name: "atlas", Provider: prov, Project: "proj-test1", Region: "us-central1",
				Cluster: "farcast-atlas", Endpoint: "uid.us-central1.gke.goog", Status: config.InstanceRunning,
				Registry: &config.Registry{Prefix: "us-central1-docker.pkg.dev/proj-test1/farcast-atlas", Repository: "farcast-atlas", Location: "us-central1"}}
			setTestRoutes(t, dir, meta, testRoutes{Writer: row.writer})
			if row.writer == "" {
				meta.Identity.Roles = slices.DeleteFunc(meta.Identity.Roles, func(r config.DeviceRole) bool { return r.Role == config.RoleWriter })
			}
			if _, err := config.CheckedIdentity(meta); err != nil {
				stepFailed(t, "config refuses the record's identity", err)
			}
			if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
				stepFailed(t, "dir.SaveInstanceMetadata", err)
			}
			if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: prov, ServiceAccountKey: standInKey}); err != nil {
				stepFailed(t, "dir.SaveInstanceCredentials", err)
			}
			setInteractive(t, false)
			journal := recordStorageTokens(t)
			before := treeOf(t, dir.Path())
			reads := observeConfigReads(t)

			for _, flags := range [][]string{{"--yes"}, nil} {
				how := "--yes"
				if flags == nil {
					how = "neither a terminal nor --yes"
				}
				out, _, code := farcastIn(t, dir, append([]string{"-o", "json", "release", "atlas"}, flags...)...)
				var env struct {
					Error *struct {
						Message string `json:"message"`
						Kind    string `json:"kind"`
					} `json:"error"`
				}
				// Not fatal: what release went on to do is checked below.
				if err := json.Unmarshal([]byte(out), &env); err != nil || env.Error == nil || code != 1 {
					t.Errorf("release with %s: exit %d, stdout %q; want a refusal's envelope", how, code, printable(out))
				} else if env.Error.Message != row.want || env.Error.Kind != kindCredentialMissing {
					t.Errorf("release with %s refused (kind %s)\n got %q\nwant %q", how, env.Error.Kind, printable(env.Error.Message), row.want)
				}
				// The human form says the same, on stderr.
				out, errOut, code := farcastIn(t, dir, append([]string{"release", "atlas"}, flags...)...)
				if code != 1 || out != "" || errOut != "farcast: "+row.want+"\n" {
					t.Errorf("human, with %s: exit %d, stdout %q, stderr %q", how, code, printable(out), printable(errOut))
				}
			}
			if slices.Contains(reads(), filepath.Join(dir.InstancePath("atlas"), "credentials.yaml")) {
				t.Error("release read credentials.yaml")
			}
			if got := journal.Resolutions(); len(got) != 0 {
				t.Errorf("release resolved %v; want nothing", got)
			}
			if n := opened.Load(); n != 0 {
				t.Errorf("release's provider seam opened %d providers", n)
			}
			if f.deleteCalls != 0 || len(f.regDeleted) != 0 {
				t.Errorf("release deleted the cluster %d times and %d registries", f.deleteCalls, len(f.regDeleted))
			}
			sameTree(t, "a refused release", before, treeOf(t, dir.Path()))
		})
	}
}

// release on a record whose reader is on the certificate route and whose
// writer is on google_made_key goes ahead (ADR 0024 M3b.13), and prints
// the teardown block of what the instance's setup made in Google, in the
// human result after its state line and in the JSON result's teardown,
// with a sha256 that is its bytes' SHA-256, in place of any reader's line
// or field: never M2's two Cloud Shell lines. It does so of a record that
// holds no reader block as well: the route, not the block, says where the
// reader is. The identity store is erased, and the record removed. Outside
// the block nothing names the drawn IDs, the reader's email, "@", or M2's
// commands; nowhere, the block included, do the project's number, the
// condition's title or the reader's role ID appear.
func TestReleasePrintsACertificateReadersTeardown(t *testing.T) {
	for _, row := range []struct {
		name    string
		mode    output.Mode
		noBlock bool
	}{
		{"human", output.ModeHuman, false},
		{"json", output.ModeJSON, false},
		{"human no reader block", output.ModeHuman, true},
		{"json no reader block", output.ModeJSON, true},
	} {
		mode := row.mode
		t.Run(row.name, func(t *testing.T) {
			f := &fakeProvider{}
			prov := registerFake(t, f)
			openRegisteredProviders(t)
			env, out, errb, dir := newInstallEnv(t, mode)
			if err := dir.CreateInstance("atlas"); err != nil {
				stepFailed(t, "dir.CreateInstance", err)
			}
			meta := &config.InstanceMetadata{Name: "atlas", Provider: prov, Project: "proj-test1", Region: "us-central1",
				Cluster: "farcast-atlas", Endpoint: "uid.us-central1.gke.goog", Status: config.InstanceRunning,
				Registry: &config.Registry{Prefix: "us-central1-docker.pkg.dev/proj-test1/farcast-atlas", Repository: "farcast-atlas", Location: "us-central1"}}
			cf := setTestRoutes(t, dir, meta, testRoutes{Reader: config.RouteCertificate, Granted: true})
			if routeOf(meta, config.RoleWriter) != config.RouteGoogleMadeKey {
				t.Fatal("the record's writer is not on google_made_key; release would not reach the reader")
			}
			if row.noBlock {
				meta.Reader = nil
				if _, err := config.CheckedIdentity(meta); err != nil {
					stepFailed(t, "config refuses a record with no reader block", err)
				}
			}
			if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
				stepFailed(t, "dir.SaveInstanceMetadata", err)
			}
			if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: prov, ServiceAccountKey: standInKey}); err != nil {
				stepFailed(t, "dir.SaveInstanceCredentials", err)
			}
			// The erase opens the identity store through the seam (C8).
			log := useCertificateSeams(t, kubetest.NewFederation(t))
			if err := (&releaseCommand{assumeYes: true}).Run(context.Background(), env, []string{"atlas"}); err != nil {
				t.Fatalf("release: %s", printable(err.Error()))
			}
			if f.deleteCalls != 1 {
				t.Errorf("release deleted the cluster %d times; want once", f.deleteCalls)
			}
			var block, sum string
			if mode == output.ModeJSON {
				var res struct {
					Reader   *releaseReader `json:"reader"`
					Teardown *struct {
						Block  string `json:"block"`
						SHA256 string `json:"sha256"`
					} `json:"teardown"`
				}
				if err := json.Unmarshal(out.Bytes(), &res); err != nil {
					t.Fatal("release printed no JSON result")
				}
				if res.Reader != nil {
					t.Error("the result has a reader field")
				}
				if res.Teardown != nil {
					block, sum = res.Teardown.Block, res.Teardown.SHA256
				}
			} else {
				var ok bool
				if sum, block, ok = m3b13bHumanTeardown(out.String()); !ok {
					block, sum = "", ""
				}
				if strings.Contains(out.String(), "  reader:") {
					t.Error("the human result has a reader's line")
				}
			}
			if block == "" || sum != m3b13bSum(block) {
				t.Fatalf("release printed no teardown block, or its sha256 is not its bytes' (a block of %d bytes)", len(block))
			}
			if n := len(m3b13bLogOps(log, "Erase")); n != 1 {
				t.Errorf("the identity store was erased %d times; want once", n)
			}
			if exists, _ := dir.InstanceExists("atlas"); exists {
				t.Error("the released instance's directory is still there")
			}
			all := out.String() + errb.String()
			outside := strings.Replace(all, block, "", 1)
			if mode == output.ModeJSON {
				var keys map[string]json.RawMessage
				if err := json.Unmarshal(out.Bytes(), &keys); err != nil {
					t.Fatal("release's JSON result is not an object")
				}
				delete(keys, "teardown")
				rest, err := json.Marshal(keys)
				if err != nil {
					t.Fatal("the result could not be encoded again")
				}
				outside = string(rest) + errb.String()
			}
			id := meta.Identity
			for what, v := range map[string]string{
				"the reader's email": cf.ReaderEmail, "the reader's account": id.ReaderAccount, "the writer's account": id.WriterAccount,
				"the nodes' account": id.NodeAccount, "the pool": id.Pool, "the condition's title": id.ConditionTitle,
				"the project's number": id.ProjectNumber, "the reader's provider": roleProvider(id, config.RoleReader),
				"the reader's role ID": cf.Reader.ID().Hex(),
			} {
				if v == "" {
					t.Fatalf("the fixture has no %s; the check tests nothing", what)
				}
				if strings.Contains(strings.ToLower(outside), strings.ToLower(v)) {
					t.Errorf("release printed %s outside the block", what)
				}
			}
			for what, v := range map[string]string{
				"the condition's title": id.ConditionTitle, "the project's number": id.ProjectNumber, "the reader's role ID": cf.Reader.ID().Hex(),
			} {
				if strings.Contains(strings.ToLower(all), strings.ToLower(v)) {
					t.Errorf("release printed %s", what)
				}
			}
			for _, m2 := range []string{"remove-iam-policy-binding", "service-accounts delete", "@"} {
				if strings.Contains(outside, m2) {
					t.Errorf("release printed %q outside the block", m2)
				}
			}
		})
	}
}

// reader grant on a record whose reader and writer are on the certificate
// route plans without a cluster, and its --confirm opens the reader for its
// verification, then, after the comparison, the writer with --confirm's
// consent (ADR 0024 M3b.8), which applies the reader's RBAC as the
// federated writer; the reader then verifies the grant, and it is recorded.
// The writer's leaf is exchanged at the writer's audience and impersonates
// the writer's account, and credentials.yaml is never read.
func TestReaderGrantOnTheCertificateRouteAppliesAsTheFederatedWriter(t *testing.T) {
	s, fake, dir, _, f, log := certInstanceAt(t, "atlas", testRoutes{Writer: config.RouteCertificate}, nil)
	keys := countInstallerKeyReads(t)
	out, errOut, code := farcastIn(t, dir, "-o", "json", "reader", "grant", "atlas", "--plan")
	if code != 0 {
		t.Fatalf("reader grant --plan: exit %d: %s", code, printable(errOut))
	}
	digest := printedDocument(t, []byte(out)).Digest
	if n := len(s.Requests()) + len(fake.Requests()); n != 0 {
		t.Errorf("reader grant --plan sent %d requests", n)
	}
	noWriterOpened(t, "reader grant --plan", log)

	_, errOut, code = farcastIn(t, dir, "-o", "json", "reader", "grant", "atlas", "--confirm", digest)
	if code != 0 {
		t.Fatalf("reader grant --confirm: exit %d: %s", code, printable(errOut))
	}
	meta, err := dir.LoadInstanceMetadata("atlas")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	if meta.Reader == nil || meta.Reader.GrantedAt.IsZero() {
		t.Error("the grant the federated writer applied was not recorded")
	}
	// The reader for its verification, then the writer, with --confirm's
	// consent, and nothing else.
	want := []identityCall{
		{Op: "Open", Role: kube.Reader, Purpose: purposeVerify}, {Op: "OpenForRead", Role: kube.Reader, Purpose: purposeVerify},
		{Op: "Open", Role: kube.Writer, Purpose: purposeWrite}, {Op: "OpenForWrite", Role: kube.Writer, Purpose: purposeWrite, Consent: devicekey.ConsentConfirmed},
	}
	if calls := log.Calls(); !slices.Equal(calls, want) {
		t.Errorf("reader grant made the identity store see %+v; want %+v", calls, want)
	}
	var applies, readers int
	for _, r := range s.Requests() {
		switch r.As {
		case fedWriterLabel:
			if r.Method == http.MethodPatch {
				applies++
			}
		case "reader":
			readers++
		default:
			t.Errorf("the cluster saw a request as %q; want the federated writer's and the reader's alone", r.As)
		}
	}
	if applies == 0 || readers == 0 {
		t.Errorf("the federated writer applied %d documents and the reader made %d requests; want both", applies, readers)
	}
	writerExchanges := 0
	for _, r := range fake.Requests() {
		if r.Server == "sts" && r.Form.Get("audience") == f.WriterAudience {
			writerExchanges++
		}
	}
	if writerExchanges != 1 {
		t.Errorf("the writer's leaf was exchanged %d times at its audience; want once", writerExchanges)
	}
	if n := keys.Count(); n != 0 {
		t.Errorf("the installer's key was reached %d times on the certificate route", n)
	}
}

// reader grant with no terminal and neither --plan nor --confirm, on a
// record whose writer this machine does not open (every route but
// google_made_key and, from ADR 0024 M3b.8, the certificate route, and no
// writer named), offers neither a terminal nor
// --plan and --confirm, which each open the writer and are refused there:
// it says what reader grant does for the reader and when (writerStep),
// credential_missing, whatever the reader's route. With the writer on
// google_made_key it is the usage error it was, where this machine holds
// the installer's key (since ADR 0024 M3b.8, fix round 3, U3, a missing
// credentials.yaml is refused first, in the writer's own words). Nothing is
// sent and nothing written; the identity store is never asked for a key.
func TestReaderGrantWithoutATerminalSaysWhenTheWriterOpens(t *testing.T) {
	dir := vectorConfigDir(t)
	fake := kubetest.NewFederation(t)
	log := useCertificateSeams(t, fake)
	for i, row := range []struct {
		label          string
		writer, reader config.Route // a writer "" names none
		step           string
	}{
		{"the writer on uploaded_key", config.RouteUploadedKey, config.RouteUploadedKey,
			" from M3b.17, when the writer on the uploaded-key route opens"},
		{"the writer on public_key", config.RoutePublicKey, config.RouteUploadedKey,
			" from M3b.18, when the writer on the public-key route opens"},
		{"the writer on none", config.RouteNone, config.RouteUploadedKey,
			"; it opens the instance's writer, and this machine's record names none; " + deviceAddWriterAt},
		{"no writer named", "", config.RouteUploadedKey,
			"; it opens the instance's writer, and this machine's record names none; " + deviceAddWriterAt},
	} {
		t.Run(row.label, func(t *testing.T) {
			name := fmt.Sprintf("pcw%d", i)
			gateRecord(t, dir, name, row.writer, row.reader, readerNotGranted)
			// The endpoint install records: since fix round 5 (W4) reader
			// grant with no terminal checks it, with the record and
			// cluster-ca.crt, as writerReadyHere's first step, before the
			// writer's route.
			if _, err := dir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
				m.Endpoint = "uid.us-central1.gke.goog"
				return nil
			}); err != nil {
				stepFailed(t, "dir.UpdateInstanceMetadata", err)
			}
			want := fmt.Sprintf("'farcast reader grant %s' verifies the reader", name) + strings.ReplaceAll(row.step, "%s", name)
			before := treeOf(t, dir.Path())
			out, errOut, code := farcastIn(t, dir, "-o", "json", "reader", "grant", name)
			var env struct {
				Error struct {
					Message string `json:"message"`
					Kind    string `json:"kind"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(out), &env); err != nil || code != 1 || errOut != "" {
				t.Errorf("exit %d, stderr %q; not a refusal's envelope", code, printable(errOut))
			} else if env.Error.Message != want || env.Error.Kind != kindCredentialMissing {
				t.Errorf("refused (kind %s)\n got %q\nwant %q", env.Error.Kind, printable(env.Error.Message), want)
			}
			for _, opens := range []string{"terminal", "--confirm", "--plan"} {
				if strings.Contains(env.Error.Message, opens) {
					t.Errorf("the refusal offers %q, which opens a writer this machine does not open", opens)
				}
			}
			// The human form says the same, on stderr.
			out, errOut, code = farcastIn(t, dir, "reader", "grant", name)
			if code != 1 || out != "" || errOut != "farcast: "+want+"\n" {
				t.Errorf("human: exit %d, stdout of %d bytes, stderr %q", code, len(out), printable(errOut))
			}
			sameTree(t, "a refused reader grant", before, treeOf(t, dir.Path()))
		})
	}

	// The writer on google_made_key, and from ADR 0024 M3b.8 on the
	// certificate route, opens on this machine: the usage error it was.
	for _, row := range []struct {
		name           string
		writer, reader config.Route
	}{
		{"pcgmk", config.RouteGoogleMadeKey, config.RouteUploadedKey},
		{"pccu", config.RouteCertificate, config.RouteUploadedKey},
		{"pccc", config.RouteCertificate, config.RouteCertificate},
	} {
		t.Run("the writer on "+string(row.writer)+", the reader on "+string(row.reader), func(t *testing.T) {
			gateRecord(t, dir, row.name, row.writer, row.reader, readerNotGranted)
			// The endpoint install records, which the writer's open checks
			// and, since fix round 4 (V3), writerReadyHere before the usage
			// refusal.
			if _, err := dir.UpdateInstanceMetadata(row.name, func(m *config.InstanceMetadata) error {
				m.Endpoint = "uid.us-central1.gke.goog"
				return nil
			}); err != nil {
				stepFailed(t, "dir.UpdateInstanceMetadata", err)
			}
			if row.writer == config.RouteGoogleMadeKey {
				// This machine holds the writer's key (writerReadyHere's stat).
				if err := dir.SaveInstanceCredentials(row.name, &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
					stepFailed(t, "dir.SaveInstanceCredentials", err)
				}
			}
			before := treeOf(t, dir.Path())
			out, errOut, code := farcastIn(t, dir, "reader", "grant", row.name)
			if code != 2 || out != "" || !strings.Contains(errOut, "farcast reader: reader grant needs a terminal to confirm, or --plan and then --confirm <digest>\n") {
				t.Errorf("exit %d, stdout of %d bytes, stderr %q; want the usage error naming a terminal and the plan", code, len(out), printable(errOut))
			}
			sameTree(t, "a refused reader grant", before, treeOf(t, dir.Path()))
		})
	}

	for _, c := range log.Calls() {
		if c.Op == "OpenForRead" {
			t.Errorf("reader grant asked the identity store for %+v; want no key opened", c)
		}
	}
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("reader grant sent %d requests", n)
	}
}

// Each command that loads a record, on one held under renamed whose name
// field names another instance, "elsewhere": a record that names no identity
// route, and one whose identity config refuses (its reader on the
// certificate route, its identity's pool removed). release, under --yes and
// (F2, fix round 8) with neither a terminal nor --yes, storage ls,
// toolchain, storage state, seal and unseal, keeper revoke and keeper enroll
// (given its request, its packet's path and a passphrase) refuse it in the
// identity's words for the name the operator gave, credential_missing, never
// quoting the record's own name field; release's rows read no
// credentials.yaml, resolve no storage source and open no provider. reader
// init, reader record and reader grant --plan check the name first
// (recordNamed), so they refuse either record in recordNamed's words, which
// name the instance given and what the record names, before any refusal of
// its identity, which would name the recorded instance as the one refused.
// Nothing is changed, and keeper enroll writes no packet.
func TestReleaseAndStorageQuoteTheNameGivenForARecordItRefuses(t *testing.T) {
	const misnamed = `instance "renamed"'s record names the instance "elsewhere"; farcast renders nothing from it`
	// keeper enroll's files, outside the config directory: the request is
	// never written, since enroll reads it only after the record's checks.
	aside := t.TempDir()
	passphrase, request, packet := filepath.Join(aside, "passphrase"), filepath.Join(aside, "request"), filepath.Join(aside, "packet")
	if err := os.WriteFile(passphrase, []byte("a passphrase for the test\n"), 0o600); err != nil {
		stepFailed(t, "os.WriteFile", err)
	}
	for _, rec := range []struct {
		label string
		// record saves renamed's record in dir, which holds the instance's
		// directory, and returns the identity's refusal for the name given.
		record func(t *testing.T, dir config.Dir) string
	}{
		{"a record that names no identity route", func(t *testing.T, dir config.Dir) string {
			if err := dir.SaveInstanceMetadata("renamed", &config.InstanceMetadata{Name: "elsewhere", Provider: "gke", Project: "proj-test1", Region: "us-central1",
				Cluster: "farcast-renamed", Endpoint: "uid.us-central1.gke.goog", Status: config.InstanceRunning}); err != nil {
				stepFailed(t, "dir.SaveInstanceMetadata", err)
			}
			return msgNoRoute("renamed")
		}},
		{"a record whose identity config refuses", func(t *testing.T, dir config.Dir) string {
			meta := &config.InstanceMetadata{Name: "renamed", Provider: "gke", Project: "proj-test1", Region: "us-central1",
				Cluster: "farcast-renamed", Endpoint: "uid.us-central1.gke.goog", Status: config.InstanceRunning}
			setTestRoutes(t, dir, meta, testRoutes{Reader: config.RouteCertificate, Granted: true})
			meta.Identity.Pool = ""
			meta.Name = "elsewhere"
			_, refusal := config.CheckedIdentity(meta)
			if refusal == nil {
				t.Fatal("config accepts the certificate route with no pool; the record tests nothing")
			}
			if err := dir.SaveInstanceMetadata("renamed", meta); err != nil {
				stepFailed(t, "dir.SaveInstanceMetadata", err)
			}
			return fmt.Sprintf(`instance "renamed"'s record of its identity is refused (%s)`, refusal)
		}},
	} {
		t.Run(rec.label, func(t *testing.T) {
			dir := vectorConfigDir(t)
			if err := dir.CreateInstance("renamed"); err != nil {
				stepFailed(t, "dir.CreateInstance", err)
			}
			identity := rec.record(t, dir)
			m, err := dir.LoadInstanceMetadata("renamed")
			if err != nil {
				stepFailed(t, "dir.LoadInstanceMetadata", err)
			}
			if m.Name != "elsewhere" || checkRecordIdentity("renamed", m) == nil {
				t.Fatal("the record does not name the other instance, or its identity is accepted; the test shows nothing")
			}
			for _, row := range []struct {
				label string
				args  []string
				// reader is a reader command, which checks the record's
				// name first.
				reader bool
				// noTerminal runs it with setInteractive(false): release's
				// mode with neither a terminal nor --yes.
				noTerminal bool
			}{
				{"release", []string{"release", "renamed", "--yes"}, false, false},
				{"release; neither a terminal nor --yes", []string{"release", "renamed"}, false, true},
				{"storage ls", []string{"storage", "ls", "renamed:"}, false, false},
				{"toolchain", []string{"toolchain", "renamed"}, false, false},
				{"storage state", []string{"storage", "state", "renamed"}, false, false},
				{"storage seal", []string{"storage", "seal", "renamed"}, false, false},
				{"storage unseal", []string{"storage", "unseal", "renamed"}, false, false},
				{"keeper revoke", []string{"keeper", "revoke", "renamed", "dev", "--yes"}, false, false},
				{"keeper enroll", []string{"keeper", "enroll", "renamed", "dev", "--request", request, "--out", packet, "--passphrase-file", passphrase}, false, false},
				{"reader init", []string{"reader", "init", "renamed"}, true, false},
				{"reader record", []string{"reader", "record", "renamed", "--key-id", readerTestKeyID}, true, false},
				{"reader grant --plan", []string{"reader", "grant", "renamed", "--plan"}, true, false},
			} {
				want := identity
				if row.reader {
					want = misnamed
				}
				t.Run(row.label, func(t *testing.T) {
					if row.noTerminal {
						setInteractive(t, false)
					}
					// release's rows (F2, fix round 8) also count its provider
					// seam's opens, journal storage's token resolutions and
					// observe the config package's reads.
					var opened atomic.Int64
					var journal *storageTokenJournal
					var reads func() []string
					if row.args[0] == "release" {
						prev := openProviderDefault
						openProviderDefault = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
							opened.Add(1)
							return nil, errors.New("test: release opened its provider")
						}
						t.Cleanup(func() { openProviderDefault = prev })
						journal = recordStorageTokens(t)
						reads = observeConfigReads(t)
					}
					before := treeOf(t, dir.Path())
					out, errOut, code := farcastIn(t, dir, append([]string{"-o", "json"}, row.args...)...)
					msg, _, kind, ok := errorEnvelopeOf(t, []byte(out))
					if !ok || code != 1 || errOut != "" {
						t.Errorf("exit %d, stderr %q; not a refusal's envelope", code, printable(errOut))
					} else if msg != want || kind != kindCredentialMissing {
						t.Errorf("refused (kind %s)\n got %q\nwant %q", kind, printable(msg), want)
					}
					// The human form says the same, on stderr.
					hout, herr, hcode := farcastIn(t, dir, row.args...)
					if hcode != 1 || hout != "" || herr != "farcast: "+want+"\n" {
						t.Errorf("human: exit %d, stdout of %d bytes, stderr %q", hcode, len(hout), printable(herr))
					}
					switch said := msg + herr; {
					case row.reader && strings.Contains(said, `instance "elsewhere"'s`):
						t.Error("the refusal names the record's own name field as the instance it refuses, not the name given")
					case !row.reader && strings.Contains(said, "elsewhere"):
						t.Error("the refusal quotes the record's own name field, not the name given")
					}
					sameTree(t, "a refused "+row.label, before, treeOf(t, dir.Path()))
					if _, err := os.Lstat(packet); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("a refused %s left a packet, or it could not be told (%v)", row.label, err != nil)
					}
					if journal == nil {
						return
					}
					for _, p := range reads() {
						if filepath.Base(p) == "credentials.yaml" {
							t.Errorf("a refused %s read %s", row.label, printable(p))
						}
					}
					if got := journal.Resolutions(); len(got) != 0 {
						t.Errorf("a refused %s resolved %v; want nothing", row.label, got)
					}
					if n := opened.Load(); n != 0 {
						t.Errorf("a refused %s opened its provider %d times; want 0", row.label, n)
					}
				})
			}
		})
	}
}

// A writer's anchor renewal interrupted on this machine (identity/writer/
// gone, writer.next/ staged) is the writer's alone (ADR 0024 M3b.7): on the
// certificate route the reader's state is told by the reader role alone
// (RoleState), as openRole's OpenForRead judges it. With the writer's
// renewal interrupted, a granted reader passes both plan gates, is listed
// granted by instances, opens for a plan's reads, and ps reads as it; one
// not granted is not_granted, in the gates' own words. The store's Roles,
// which looks at both roles, reports that renewal, so the rows show the
// gate does not judge by it. The reader's own renewal interrupted is
// refused in fixed words, credential_missing, by each gate and by openRole
// (and so by ps), and is the instances entry's error, record_unreadable,
// with nothing sent. The identity store is asked of the reader alone, but
// for instances' stat of the writer's role (heldRoles, ADR 0024 M3b.12),
// which holds an interrupted renewal as held and refuses nothing for it,
// and the writer's staged directory is left as it was.
func TestAWritersInterruptedRenewalBlocksNoReader(t *testing.T) {
	// interrupt stages role's directory as a commit that never finished.
	interrupt := func(t *testing.T, f *certificateFixture, role string) {
		t.Helper()
		if err := os.Rename(filepath.Join(f.Dir, role), filepath.Join(f.Dir, role+".next")); err != nil {
			stepFailed(t, "interrupt the "+role+"'s anchor renewal", err)
		}
		if _, err := f.Store.Roles(); !errors.Is(err, devicekey.ErrRenewalInterrupted) {
			t.Fatalf("the store's Roles does not report the %s's renewal interrupted; the row tests nothing", role)
		}
	}
	// listed is atlas's entry in 'farcast instances -o json'.
	listed := func(t *testing.T, dir config.Dir) (reader string, problem *sectionProblem) {
		t.Helper()
		out, errOut, code := farcastIn(t, dir, "-o", "json", "instances")
		var doc struct {
			Instances []struct {
				Name   string          `json:"name"`
				Reader string          `json:"reader"`
				Error  *sectionProblem `json:"error"`
			} `json:"instances"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 {
			t.Fatalf("instances: exit %d, stderr %q; no document", code, printable(errOut))
		}
		for _, e := range doc.Instances {
			if e.Name == "atlas" {
				return e.Reader, e.Error
			}
		}
		t.Fatal("instances did not list atlas")
		return "", nil
	}
	// readerOnly fails t unless every call through the identity seam was
	// for the reader's role, but a stat of the writer's role for a state
	// (instances' heldRoles), and there was one.
	readerOnly := func(t *testing.T, log *identityLog) {
		t.Helper()
		calls := log.Calls()
		for _, c := range calls {
			if c.Role != kube.Reader && (c.Op != "RoleState" || c.Purpose != purposeState) {
				t.Errorf("the identity store was asked %+v; want the reader's role alone, and the writer's state", c)
			}
		}
		if len(calls) == 0 {
			t.Error("the identity store was never asked")
		}
	}

	t.Run("the writer's renewal interrupted, the reader granted", func(t *testing.T) {
		_, _, dir, meta, f, log := certificateReaderInstance(t, "atlas", config.RouteCertificate, true, nil)
		interrupt(t, f, "writer")
		if state, err := readerStateOf(dir, "atlas", meta); err != nil || state != readerGranted {
			t.Errorf("the reader's state is %q (refused %v); want granted", state, err != nil)
		}
		for _, g := range []struct {
			name string
			gate func() error
		}{
			{"kernel deploy --plan", func() error { return requireGrantedReader(dir, meta, "kernel deploy", consentPlan) }},
			{"build --confirm", func() error { return requireGrantedReader(dir, meta, "build", consentConfirm) }},
			{"run --confirm", func() error { return requireRunReader(dir, meta) }},
		} {
			if err := g.gate(); err != nil {
				t.Errorf("%s's gate refuses a granted reader (kind %s): %q", g.name, kindOf(classified(err)), printable(err.Error()))
			}
		}
		if reader, problem := listed(t, dir); problem != nil || reader != readerGranted {
			t.Errorf("instances lists the reader %q (an error %v); want granted", reader, problem != nil)
		}
		if _, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader}, purposePlan); err != nil {
			t.Errorf("openRole refuses the reader: %q", printable(err.Error()))
		}
		if _, errOut, code := farcastIn(t, dir, "ps", "atlas"); code != 0 {
			t.Errorf("ps: exit %d, stderr %q; want it to read as the reader", code, printable(errOut))
		}
		if fi, err := os.Stat(filepath.Join(f.Dir, "writer.next")); err != nil || !fi.IsDir() {
			t.Error("the writer's staged directory is gone")
		}
		if _, err := os.Lstat(filepath.Join(f.Dir, "writer")); !errors.Is(err, os.ErrNotExist) {
			t.Error("the writer's directory is back, or could not be told")
		}
		readerOnly(t, log)
	})

	t.Run("the writer's renewal interrupted, the reader not granted", func(t *testing.T) {
		s, fake, dir, meta, f, log := certificateReaderInstance(t, "atlas", config.RouteCertificate, false, nil)
		interrupt(t, f, "writer")
		if state, err := readerStateOf(dir, "atlas", meta); err != nil || state != readerNotGranted {
			t.Errorf("the reader's state is %q (refused %v); want not_granted", state, err != nil)
		}
		// The writer on the certificate route opens on this machine from
		// ADR 0024 M3b.8 (writerOpensHere), so the remedy is a step to run;
		// and since M3b.11 it makes these commands' plans' Google reads after
		// consent, so --yes is offered for them, as the route alone decides.
		planWant, runWant := gateRefusals("atlas", true, true, false, "", readerNotGranted)
		for _, g := range []struct {
			name string
			gate func() error
			want string
		}{
			{"kernel deploy --plan", func() error { return requireGrantedReader(dir, meta, "kernel deploy", consentPlan) }, planWant},
			{"run --confirm", func() error { return requireRunReader(dir, meta) }, runWant},
		} {
			err := g.gate()
			if err == nil || err.Error() != g.want {
				t.Errorf("%s:\n got %q\nwant %q", g.name, printable(fmt.Sprint(err)), g.want)
			}
			if !errors.Is(err, errCredentialMissing) || kindOf(classified(err)) != kindCredentialMissing {
				t.Errorf("%s: kind %s; want credential_missing", g.name, kindOf(classified(err)))
			}
		}
		if reader, problem := listed(t, dir); problem != nil || reader != readerNotGranted {
			t.Errorf("instances lists the reader %q (an error %v); want not_granted", reader, problem != nil)
		}
		if n := len(s.Requests()) + len(fake.Requests()); n != 0 {
			t.Errorf("the gates and instances sent %d requests", n)
		}
		readerOnly(t, log)
	})

	t.Run("the reader's renewal interrupted", func(t *testing.T) {
		s, fake, dir, meta, f, log := certificateReaderInstance(t, "atlas", config.RouteCertificate, true, nil)
		interrupt(t, f, "reader")
		const (
			stated = `instance "atlas"'s identity store on this machine holds an anchor renewal whose commit was interrupted`
			opened = `instance "atlas"'s reader on the certificate route was not opened at the role's keys: an anchor renewal's commit was interrupted; nothing was sent`
		)
		state, err := readerStateOf(dir, "atlas", meta)
		_, oerr := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader}, purposePlan)
		for _, g := range []struct {
			name string
			err  error
			want string
		}{
			{"the reader's state", err, stated},
			{"kernel deploy --plan", requireGrantedReader(dir, meta, "kernel deploy", consentPlan), stated},
			{"build --confirm", requireGrantedReader(dir, meta, "build", consentConfirm), stated},
			{"run --confirm", requireRunReader(dir, meta), stated},
			{"openRole", oerr, opened},
		} {
			if g.err == nil || g.err.Error() != g.want {
				t.Errorf("%s:\n got %q\nwant %q", g.name, printable(fmt.Sprint(g.err)), g.want)
			}
			if !errors.Is(g.err, errCredentialMissing) || kindOf(classified(g.err)) != kindCredentialMissing {
				t.Errorf("%s: kind %s; want credential_missing", g.name, kindOf(classified(g.err)))
			}
		}
		if state != "" {
			t.Errorf("a refused state is %q; want none", state)
		}
		if reader, problem := listed(t, dir); problem == nil || problem.Kind != kindRecordUnreadable || problem.Message != stated || reader != "" {
			var got string
			if problem != nil {
				got = problem.Kind + ": " + printable(problem.Message)
			}
			t.Errorf("instances lists the reader %q, error %q; want record_unreadable, %q", reader, got, stated)
		}
		out, errOut, code := farcastIn(t, dir, "-o", "json", "ps", "atlas")
		if msg, _, kind, ok := errorEnvelopeOf(t, []byte(out)); !ok || code != 1 || msg != opened || kind != kindCredentialMissing {
			t.Errorf("ps: exit %d, kind %s, stderr %q\n got %q\nwant %q", code, kind, printable(errOut), printable(msg), opened)
		}
		if n := len(s.Requests()) + len(fake.Requests()); n != 0 {
			t.Errorf("a reader whose renewal was interrupted sent %d requests", n)
		}
		readerOnly(t, log)
	})
}

// grantRouteRecord is gateRecord's record of name in dir, on the loopback
// cluster s: its endpoint and CA recorded, the installer's key the cluster
// knows saved beside it, and a recorded reader's email the one farcast
// derives for a loopback instance, so that reader grant's plan has all it
// renders from but a reader on a route it opens.
func grantRouteRecord(t *testing.T, dir config.Dir, s *kubetest.Server, name string, writer, reader config.Route, state string) {
	t.Helper()
	gateRecord(t, dir, name, writer, reader, state)
	if err := os.WriteFile(filepath.Join(dir.InstancePath(name), "cluster-ca.crt"), s.CAPEM(), 0o600); err != nil {
		stepFailed(t, "os.WriteFile", err)
	}
	saveWriterKey(t, dir, name, s)
	if _, err := dir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
		m.Cluster, m.Endpoint = "farcast-"+name, s.Endpoint()
		if m.Reader != nil {
			m.Reader.Email = readerName(name) + "@kubetest.invalid"
		}
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
}

// reader grant on a record whose reader is on a route openRole refuses but
// none, the public-key route or the Google-made-key route (the writer's,
// which config accepts for a reader), refuses that reader in openRole's own
// words, credential_missing, whatever the writer's route (google_made_key,
// which opens on this machine, the certificate route, none) and whatever
// the record holds of the reader: none recorded, one with no key id, one
// with a key id, one granted. It is the plan's block: --plan prints a
// blocked plan with no fact, --confirm of that plan's digest refuses with
// the block, and a run with no terminal and one in a terminal refuse with
// it, before the reader or the writer is opened or anything is asked. None
// names 'reader init' or 'reader record', which each refuse such a reader,
// nor says that 'reader grant' verifies it. Nothing is written, nothing is
// sent to the cluster or the federation, and the identity store is never
// asked.
func TestReaderGrantRefusesAReaderOnARouteOpenRoleRefuses(t *testing.T) {
	dir := vectorConfigDir(t)
	fake := kubetest.NewFederation(t)
	log := useCertificateSeams(t, fake)
	s := kubetest.New(t)
	for wi, w := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate, config.RouteNone} {
		for ri, r := range []struct {
			route config.Route
			// want is openRole's refusal, for the instance's name.
			want string
		}{
			{config.RoutePublicKey, `instance %q's reader on the public-key route opens from M3b.18; nothing was sent`},
			{config.RouteGoogleMadeKey, `instance %q's reader on the google_made_key route is not one farcast opens; nothing was sent`},
		} {
			for si, state := range []string{readerNone, readerNotUploaded, readerNotGranted, readerGranted} {
				name := fmt.Sprintf("sbw%dr%ds%d", wi, ri, si)
				grantRouteRecord(t, dir, s, name, w, r.route, state)
				want := fmt.Sprintf(r.want, name)
				t.Run(fmt.Sprintf("the writer on %s, a reader on %s in state %s", w, r.route, state), func(t *testing.T) {
					before := treeOf(t, dir.Path())
					var said strings.Builder

					// --plan: a blocked plan, in JSON and in the rendering.
					out, errOut, code := farcastIn(t, dir, "-o", "json", "reader", "grant", name, "--plan")
					if code != 0 {
						t.Fatalf("reader grant --plan: exit %d, stderr %q", code, printable(errOut))
					}
					doc := printedDocument(t, []byte(out))
					if b := decodedBound(t, doc); !slices.Equal(b.Blocked, []plan.Block{{Kind: kindCredentialMissing, Message: want}}) || len(b.Facts) != 0 {
						t.Errorf("the plan blocks %s with %d facts; want %q, credential_missing, and no fact", printable(fmt.Sprint(b.Blocked)), len(b.Facts), want)
					}
					said.WriteString(out + errOut)
					out, errOut, code = farcastIn(t, dir, "reader", "grant", name, "--plan")
					if code != 0 || !strings.Contains(out, want) {
						t.Errorf("reader grant --plan, human: exit %d; the rendering does not say %q", code, want)
					}
					said.WriteString(out + errOut)

					// --confirm of that plan's digest, and no terminal: the
					// block, as the refusal.
					for _, mode := range []struct {
						name string
						args []string
					}{
						{"--confirm", []string{"--confirm", doc.Digest}},
						{"no terminal", nil},
					} {
						args := append([]string{"reader", "grant", name}, mode.args...)
						out, errOut, code := farcastIn(t, dir, append([]string{"-o", "json"}, args...)...)
						msg, _, kind, ok := errorEnvelopeOf(t, []byte(out))
						if !ok || code != 1 || errOut != "" {
							t.Errorf("%s: exit %d, stderr %q; not a refusal's envelope", mode.name, code, printable(errOut))
						} else if msg != want || kind != kindCredentialMissing {
							t.Errorf("%s: refused (kind %s)\n got %q\nwant %q", mode.name, kind, printable(msg), want)
						}
						said.WriteString(out + errOut)
						// The human form says the same, on stderr.
						out, errOut, code = farcastIn(t, dir, args...)
						if code != 1 || out != "" || errOut != "farcast: "+want+"\n" {
							t.Errorf("%s, human: exit %d, stdout of %d bytes, stderr %q", mode.name, code, len(out), printable(errOut))
						}
						said.WriteString(out + errOut)
					}

					// A terminal that would answer yes: the block, before the
					// reader or the writer is opened and before it asks.
					opened := 0
					cmd := &readerGrantCommand{
						interactive: func(*Env) bool { return true },
						newReader: func(clusterRef) (readerVerifier, error) {
							opened++
							return nil, errors.New("test: reader grant opened the reader")
						},
						newApplier: func(clusterRef) (clusterApplier, error) {
							opened++
							return nil, errors.New("test: reader grant opened the writer")
						},
					}
					env, tout, terr := testEnvBoth(dir, output.ModeHuman)
					env.In = strings.NewReader("y\n")
					err := cmd.Run(context.Background(), env, []string{name})
					if err == nil || err.Error() != want || !errors.Is(err, errCredentialMissing) || kindOf(classified(err)) != kindCredentialMissing {
						t.Errorf("a terminal: refused (kind %s)\n got %q\nwant %q", kindOf(classified(err)), printable(fmt.Sprint(err)), want)
					}
					if opened != 0 {
						t.Errorf("a terminal: reader grant opened the reader or the writer %d times", opened)
					}
					if tout.Len()+terr.Len() != 0 {
						t.Errorf("a terminal: reader grant printed %d bytes and asked %q", tout.Len(), printable(terr.String()))
					}
					fmt.Fprint(&said, err)

					for _, never := range []string{"reader init", "reader record", "verifies the reader"} {
						if strings.Contains(said.String(), never) {
							t.Errorf("reader grant names %q, which a reader on this route never reaches", never)
						}
					}
					sameTree(t, "a refused reader grant", before, treeOf(t, dir.Path()))
				})
			}
		}
	}
	if n := len(s.Requests()) + len(fake.Requests()); n != 0 {
		t.Errorf("reader grant sent %d requests", n)
	}
	if calls := log.Calls(); len(calls) != 0 {
		t.Errorf("reader grant asked the identity store %+v; want nothing", calls)
	}
}

// reader grant on a record whose reader is on the certificate route, with
// the writer on google_made_key, which opens on this machine, names the
// reader in every refusal of its verification as "the reader account the
// record names", never by the account's email (ADR 0024 M3b.7: no error
// quotes an email of the certificate route): a reader that is not read-only
// (msgReaderNotReadOnly), one verified before that no longer is, whose
// verification is withdrawn (msgReaderWithdrawn), a read that fails, a
// review that fails, and a 403 that outlasts IAM's propagation. Nothing it
// prints on the way names the email either, and nothing is recorded but
// the withdrawal. The plan's reader fact keeps the email, by decision: the
// RBAC binding the operator consents to names that account, and the plan's
// digest covers it.
//
// The 403 here carries a Status message of its own: the API server's own
// words, which kube keeps, are not reader grant's, and a real RBAC 403
// names the user it refused.
func TestReaderGrantNamesNoCertificateReaderEmailInItsRefusals(t *testing.T) {
	const (
		named     = "the reader account the record names"
		roleCheck = "check the role the Cloud Shell script granted (roles/container.clusterViewer only)"
	)
	allows := func(attrs kube.ResourceAttributes) []kubetest.Option {
		return []kubetest.Option{kubetest.WithAccess(func(id string, a kube.ResourceAttributes) bool { return id == "reader" && a == attrs })}
	}
	for _, row := range []struct {
		name    string
		granted bool
		opts    []kubetest.Option
		fail    func(s *kubetest.Server)
		// clock runs --confirm with a fake clock, for a 403 that outlasts
		// the propagation's 8 minutes.
		clock bool
		// The refusal is prefix, then kube's error, then suffix; with no
		// suffix it is prefix alone.
		prefix, suffix string
	}{
		{name: "a reader that is not read-only",
			opts:   allows(kube.ResourceAttributes{Namespace: "farcast-system", Verb: "create", Group: "apps", Resource: "deployments"}),
			prefix: named + " may create deployments in farcast-system; it is not read-only, so nothing was recorded; " + roleCheck},
		{name: "a verified reader that is no longer read-only", granted: true,
			opts: allows(kube.ResourceAttributes{Namespace: "farcast-system", Verb: "get", Resource: "secrets"}),
			prefix: named + " may get secrets in farcast-system; it is not read-only, so its earlier verification was withdrawn and reads refuse until a clean grant; " +
				roleCheck},
		{name: "a read that fails",
			fail: func(s *kubetest.Server) {
				s.Fail(http.MethodGet, "/api/v1/namespaces", http.StatusInternalServerError, kube.Status{})
			},
			prefix: `read instance "atlas"'s cluster as ` + named + ": ", suffix: "; nothing was recorded"},
		{name: "a review that fails",
			fail: func(s *kubetest.Server) {
				s.Fail(http.MethodPost, selfReviewPath, http.StatusInternalServerError, kube.Status{})
			},
			prefix: "ask, as " + named + ", whether it may create deployments in farcast-system: ", suffix: "; nothing was recorded"},
		{name: "a 403 that outlasts the propagation", clock: true,
			fail: func(s *kubetest.Server) {
				// One per attempt: at 0, 5, 15, 35 and 75 seconds, then
				// every minute, and the last at 8 minutes.
				var st kube.Status
				st.Message = "the test's own refusal"
				for range 12 {
					s.Fail(http.MethodGet, "/api/v1/namespaces", http.StatusForbidden, st)
				}
			},
			prefix: named + ` still cannot read instance "atlas"'s cluster after 8m0s: `,
			suffix: "; its RBAC is applied and nothing was recorded. Check that the Cloud Shell script granted it roles/container.clusterViewer, " +
				"then run 'farcast reader grant atlas' again"},
		// ADR 0024 M3b.12 (F8): the same 403 in the API server's own words,
		// as kubetest writes them for the account it authenticated, the
		// reader's email among them: kube withholds it, so the refusal
		// carries the cluster's words, the account withheld between them
		// (and the checks below find no email in what it printed).
		{name: "a 403 in the cluster's own words that outlasts the propagation", clock: true,
			fail: func(s *kubetest.Server) {
				for range 12 {
					s.Fail(http.MethodGet, "/api/v1/namespaces", http.StatusForbidden, kube.Status{})
				}
			},
			prefix: named + ` still cannot read instance "atlas"'s cluster after 8m0s: kube: GET /api/v1/namespaces: 403 Forbidden: ` +
				`namespaces is forbidden: User "`,
			suffix: `" cannot list resource "namespaces" in API group "" at the cluster scope; its RBAC is applied and nothing was recorded. ` +
				"Check that the Cloud Shell script granted it roles/container.clusterViewer, then run 'farcast reader grant atlas' again"},
	} {
		t.Run(row.name, func(t *testing.T) {
			s, _, dir, _, f, _ := certificateReaderInstance(t, "atlas", config.RouteGoogleMadeKey, row.granted, []string{"farcast-system"}, row.opts...)
			if f.ReaderEmail == "" {
				t.Fatal("the fixture's reader has no email; the test shows nothing")
			}
			out, errOut, code := farcastIn(t, dir, "-o", "json", "reader", "grant", "atlas", "--plan")
			if code != 0 {
				t.Fatalf("reader grant --plan: exit %d, stderr %q", code, printable(errOut))
			}
			doc := printedDocument(t, []byte(out))
			b := decodedBound(t, doc)
			if len(b.Blocked) != 0 || len(b.Facts) == 0 {
				t.Fatalf("the plan blocks %s with %d facts; want it unblocked", printable(fmt.Sprint(b.Blocked)), len(b.Facts))
			}
			if fact, ok := b.Facts[0].(plan.ReaderFact); !ok || fact.Email != f.ReaderEmail {
				t.Errorf("the plan's first fact is not the reader fact naming the account by its email (a reader fact %v)", ok)
			}
			if row.fail != nil {
				row.fail(s)
			}

			var msg, said string
			if row.clock {
				clock := &grantClock{now: grantStart}
				cmd := &readerGrantCommand{consent: consentFlags{confirm: doc.Digest, confirmGiven: true}, now: clock.Now, sleep: clock.Sleep}
				env, cout, cerr := testEnvBoth(dir, output.ModeHuman)
				err := cmd.Run(context.Background(), env, []string{"atlas"})
				if err == nil {
					t.Fatal("reader grant --confirm succeeded; want a refusal")
				}
				msg, said = err.Error(), err.Error()+cout.String()+cerr.String()
				if got := clock.Now().Sub(grantStart); got != readerPropagation {
					t.Errorf("gave up after %s; want %s", got, readerPropagation)
				}
			} else {
				out, errOut, code := farcastIn(t, dir, "-o", "json", "reader", "grant", "atlas", "--confirm", doc.Digest)
				m, _, _, ok := errorEnvelopeOf(t, []byte(out))
				if !ok || code != 1 {
					t.Fatalf("reader grant --confirm: exit %d, stderr %q; not a refusal's envelope", code, printable(errOut))
				}
				msg, said = m, out+errOut
			}
			worded := msg == row.prefix
			if row.suffix != "" {
				worded = strings.HasPrefix(msg, row.prefix) && strings.HasSuffix(msg, row.suffix) && len(msg) > len(row.prefix)+len(row.suffix)
			}
			if !worded {
				t.Errorf("\n got %q\nwant %q, then kube's error, then %q", printable(msg), row.prefix, row.suffix)
			}
			if strings.Contains(strings.ToLower(said), strings.ToLower(f.ReaderEmail)) {
				t.Error("reader grant's refusal, or what it printed on the way, names the reader's email")
			}
			// kube's error names the API path it was refused at, which is
			// no file's path; anything else of that shape is.
			if holdsSecretShape(strings.NewReplacer("/api/v1/namespaces", "<api>", selfReviewPath, "<api>").Replace(msg), f.ReaderEmail) {
				t.Errorf("the refusal names a path, an email, a number or an ID: %q", printable(msg))
			}
			meta, err := dir.LoadInstanceMetadata("atlas")
			if err != nil {
				stepFailed(t, "dir.LoadInstanceMetadata", err)
			}
			if meta.Reader == nil || !meta.Reader.GrantedAt.IsZero() || meta.Reader.Scope != "" {
				t.Error("a refused grant left the reader recorded as verified")
			}
		})
	}
}
