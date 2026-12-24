package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// Fallback 3 (ADR 0024 M3b.14, builder C: T-C5 to T-C7): a key Google made
// for the drawn writer account, chosen at a terminal alone and never under
// --yes, read only after its question, held to the drawn writer's email,
// and used before the cost question for two reads alone, the project's
// number and its clusters, as the writer.

// testProjectNumberInt is testProjectNumber, as planck's GrantReader
// answers it.
func testProjectNumberInt(t *testing.T) int64 {
	t.Helper()
	n, err := strconv.ParseInt(testProjectNumber, 10, 64)
	if err != nil {
		t.Fatal("testProjectNumber is not a number")
	}
	return n
}

// countingProvider is a fakeProvider that counts each open's Validate
// calls and keeps each open's config.
type countingProvider struct {
	*fakeProvider
	mu        sync.Mutex
	validates int
	configs   []planck.Config
}

func (p *countingProvider) Validate(ctx context.Context) error {
	p.mu.Lock()
	p.validates++
	p.mu.Unlock()
	return p.fakeProvider.Validate(ctx)
}

// registerCounting registers p, keeping each config it is opened with.
func registerCounting(t *testing.T, p *countingProvider) string {
	t.Helper()
	name := fmt.Sprintf("fake-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), providerSeq.Add(1))
	planck.Register(name, func(c planck.Config) (planck.Provider, error) {
		p.mu.Lock()
		p.configs = append(p.configs, c)
		p.mu.Unlock()
		return p, nil
	})
	return name
}

// m3b14cKeyFile writes key to a file of the test's and returns its path.
func m3b14cKeyFile(t *testing.T, key []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(path, key, 0o600); err != nil {
		t.Fatal("the key file could not be written")
	}
	return path
}

// T-C5, TestGoogleMadeKeyNeverUnderYes (PLAN:870; S10a, Q24):
// --google-made-key under --yes, with --output json, with no terminal and
// with --setup-only is a usage error before anything is read or written,
// on a fresh install and on a resume before verified alike: the config
// directory is as it was, and the key file, a FIFO an open would block on,
// is never opened. At verified, the key staged, --coordinates --yes goes
// on with no question, and the writer's key is read only after the
// consent.
func TestGoogleMadeKeyNeverUnderYes(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(keyFile, nil, 0o600); err != nil {
		t.Fatal("the key file could not be written")
	}
	fifoInPlaceOf(t, keyFile)
	for _, row := range []struct {
		name        string
		resume      bool
		mode        output.Mode
		interactive bool
		yes, setup  bool
		want        string
	}{
		{name: "fresh under yes", interactive: true, yes: true, want: msgGoogleMadeKeyNeverYes},
		{name: "fresh in json", mode: output.ModeJSON, want: msgGoogleMadeKeyNeedsTerminal},
		{name: "fresh with no terminal", want: msgGoogleMadeKeyNeedsTerminal},
		{name: "fresh with setup-only", interactive: true, setup: true, want: fmt.Sprintf(msgFlagsConflict, "setup-only", "google-made-key")},
		{name: "a resume under yes", resume: true, interactive: true, yes: true, want: msgGoogleMadeKeyNeverYes},
		{name: "a resume in json", resume: true, mode: output.ModeJSON, want: msgGoogleMadeKeyNeedsTerminal},
		{name: "a resume with no terminal", resume: true, want: msgGoogleMadeKeyNeedsTerminal},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.interactive)
			made := countEnrols(t)
			fp := &countingProvider{fakeProvider: &fakeProvider{}}
			prov := registerCounting(t, fp)
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			if err := dir.Ensure(); err != nil {
				stepFailed(t, "dir.Ensure", err)
			}
			cmd := &installCommand{name: "atlas", googleMadeKey: keyFile, assumeYes: row.yes, setupOnly: row.setup}
			if row.resume {
				e := m3b14cPending(t, dir, "atlas", prov, config.RouteGoogleMadeKey, config.PendingSetupShown, nil)
				cmd.coordinates = m3b14cLine(t, e.p, testProjectNumber)
			} else {
				cmd.provider, cmd.project, cmd.costLimit = prov, m3b14cProject, 50
			}
			before := treeOf(t, dir.Path())
			env, out, errb := installEnvAt(dir, row.mode, nil)
			done := make(chan error, 1)
			go func() { done <- cmd.Run(t.Context(), env, nil) }()
			var err error
			select {
			case err = <-done:
			case <-time.After(10 * time.Second):
				releaseFIFO(keyFile)
				t.Fatal("install opened the key file: it blocked on a FIFO")
			}
			if _, ok := errors.AsType[*usageError](err); !ok || err.Error() != row.want || exitCodeOf(err) != 2 {
				t.Errorf("%s (exit %d); want the usage error %q", m3b9dSaid(err), exitCodeOf(err), row.want)
			}
			if out.Len() != 0 || errb.Len() != 0 || made() != 0 || len(fp.configs) != 0 {
				t.Errorf("printed %d and %d bytes, made %d keys, opened planck %d times; want nothing", out.Len(), errb.Len(), made(), len(fp.configs))
			}
			sameTree(t, "a refused install", before, treeOf(t, dir.Path()))
		})
	}
	t.Run("at verified under yes", func(t *testing.T) {
		setInteractive(t, false)
		fp := &countingProvider{fakeProvider: &fakeProvider{}}
		prov := registerCounting(t, fp)
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		pendingAtVerified(t, dir, "atlas", prov, config.RouteGoogleMadeKey, nil)
		var reads int
		prev := installerKeyRead
		installerKeyRead = func(clusterRef) { reads++ }
		t.Cleanup(func() { installerKeyRead = prev })
		env, _, errb := installEnvAt(dir, output.ModeJSON, nil)
		cmd := &installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}
		if err := cmd.Run(t.Context(), env, nil); err != nil {
			t.Fatalf("the resume at verified: %s", m3b9dSaid(err))
		}
		if strings.Contains(errb.String(), "[y/N]") || fp.validates != 0 || slices.Contains(fp.grantCalls, "ProjectNumber") {
			t.Error("a question was asked, or the writer's reads ran again, at verified")
		}
		if reads != 1 || fp.created == nil {
			t.Errorf("the writer's key was read %d times and a cluster created %t; want once, after the consent, and one", reads, fp.created != nil)
		}
	})
}

// T-C6, TestGoogleMadeKeyMustNameTheDrawnWriter (PLAN:871; S10a, gap 8):
// keys of any account but the drawn writer's are refused after the
// question, a usage error, in fixed words: another account of the project,
// the drawn writer's ID in another project, the drawn reader's and node
// accounts, and the project's default compute account. No email is in
// either stream or the error, the project's number is never read, and the
// entry stays at coordinates_received with no key staged.
func TestGoogleMadeKeyMustNameTheDrawnWriter(t *testing.T) {
	setInteractive(t, true)
	fp := &countingProvider{fakeProvider: &fakeProvider{}}
	prov := registerCounting(t, fp)
	writer := func(e m3b14cEntry) string { return e.writerEmail }
	for _, row := range []struct {
		name  string
		email func(e m3b14cEntry) string
		file  func(t *testing.T) string // the file --google-made-key names, nil for the email's key's
		want  string
		code  int
	}{
		{"another account of the project", func(e m3b14cEntry) string {
			return "stranger0000000000000000000001@" + m3b14cProject + ".iam.gserviceaccount.com"
		}, nil, msgGoogleMadeKeyNotTheWriter, 2},
		{"the drawn writer in another project", func(e m3b14cEntry) string {
			return e.p.Draw.WriterAccount + "@other-project1.iam.gserviceaccount.com"
		}, nil, msgGoogleMadeKeyNotTheWriter, 2},
		{"the drawn reader", func(e m3b14cEntry) string { return e.readerEmail }, nil, msgGoogleMadeKeyNotTheWriter, 2},
		{"the drawn node account", func(e m3b14cEntry) string { return e.nodeEmail }, nil, msgGoogleMadeKeyNotTheWriter, 2},
		{"the default compute account", func(m3b14cEntry) string { return "482615930274-compute@developer.gserviceaccount.com" }, nil,
			fmt.Sprintf(msgGoogleMadeKeyUnusable, "kube: the token source has no usable service account; nothing was sent"), 2},
		// The file's own refusals, before any account is compared.
		{"an empty file", writer, func(t *testing.T) string { return m3b14cKeyFile(t, []byte(" \n\t\n")) }, msgGoogleMadeKeyEmpty, 2},
		{"no key", writer, func(t *testing.T) string { return m3b14cKeyFile(t, []byte(`{"type":"authorized_user"}`)) },
			fmt.Sprintf(msgGoogleMadeKeyUnusable, "the stored service-account key is not a service-account key farcast uses (type)"), 2},
		{"a directory", writer, func(t *testing.T) string { return t.TempDir() },
			fmt.Sprintf(msgGoogleMadeKeyUnreadable, "is a directory", "atlas"), 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			e := m3b14cPending(t, dir, "atlas", prov, config.RouteGoogleMadeKey, config.PendingCoordinatesReceived, nil)
			email := row.email(e)
			env, out, errb := installEnvAt(dir, output.ModeHuman, strings.NewReader("y\n"))
			cmd := &installCommand{name: "atlas", coordinates: m3b14cLine(t, e.p, testProjectNumber),
				googleMadeKey: m3b14cKeyFile(t, serviceAccountKeyJSON(t, email))}
			if row.file != nil {
				cmd.googleMadeKey = row.file(t)
			}
			err := cmd.Run(t.Context(), env, nil)
			if _, ok := errors.AsType[*usageError](err); ok != (row.code == 2) || err == nil || err.Error() != row.want || exitCodeOf(err) != row.code {
				t.Errorf("%s (exit %d); want %q, exit %d", m3b9dSaid(err), exitCodeOf(err), row.want, row.code)
			}
			if err != nil {
				quotesNoneOf(t, "the streams and the error", out.String()+errb.String()+err.Error(), append(m3b14cValues(e), email, "@"))
			}
			if slices.Contains(fp.grantCalls, "ProjectNumber") {
				t.Error("the project's number was read")
			}
			p, lerr := dir.LoadPending("atlas")
			if lerr != nil || p.State != config.PendingCoordinatesReceived {
				t.Error("the entry did not stay at coordinates_received")
			}
			if staged, _ := dir.PendingCredentialsExist("atlas"); staged {
				t.Error("a key was staged")
			}
		})
	}
}

// T-C7, TestGoogleMadeKeyFromThePaste: a fresh fallback-3 install at a
// terminal prints GoogleMadeKey's block, which runs under the fake gcloud
// and prints the line; the line, the question's yes and the key file, a
// key of the drawn writer's, then read the project's number once and its
// clusters once as that key, through a token source; the key is staged and
// the entry verified, then the cost question, and the cluster is created
// with the node account. The record holds the fallback-3 identity, and the
// instance's credentials.yaml holds the key file's bytes; the result says
// to delete the downloaded file; and the key's open as the writer comes
// only after both questions. A wrong number is msgNumberNotProjects, and a
// Validate the key's writer is refused msgWriterNotValidated, each with
// nothing staged and the entry at coordinates_received.
func TestGoogleMadeKeyFromThePaste(t *testing.T) {
	t.Run("from the paste", func(t *testing.T) {
		setInteractive(t, true)
		fp := &countingProvider{fakeProvider: &fakeProvider{projectNumber: testProjectNumberInt(t)}}
		prov := registerCounting(t, fp)
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		keyFile := filepath.Join(t.TempDir(), "key.json")
		run := m3b14cAtTerminal(t, dir, &installCommand{name: "atlas", provider: prov, project: m3b14cProject, region: "us-central1",
			costLimit: 50, googleMadeKey: keyFile})
		run.waitStderr(t, msgLinePromptKey+": ")
		// Set before the line is given: the key is read, at the earliest,
		// after the question that follows it.
		var askedAtRead []string
		prev := installerKeyRead
		installerKeyRead = func(clusterRef) { askedAtRead = append(askedAtRead, run.err.String()) }
		t.Cleanup(func() { installerKeyRead = prev })
		p, block := m3b14cWantSetup(t, dir, "atlas")
		if !strings.Contains(run.out.String(), "\n\n"+block.Text) {
			t.Fatal("stdout does not hold GoogleMadeKey's block at column 0")
		}
		_, line := m3b14cPastedLine(t, block.Text, p)
		writerEmail, _ := config.ServiceAccountEmail(p.Draw.WriterAccount, p.Project)
		nodeEmail, _ := config.ServiceAccountEmail(p.Draw.NodeAccount, p.Project)
		key := serviceAccountKeyJSON(t, writerEmail)
		if err := os.WriteFile(keyFile, key, 0o600); err != nil {
			t.Fatal("the key file could not be written")
		}
		run.answer(t, line)
		run.waitStderr(t, msgGoogleMadeKeyQuestion+" [y/N]: ")
		run.answer(t, "y")
		run.waitStderr(t, "Proceed with installation? [y/N]: ")
		run.answer(t, "y")
		if err := run.end(t); err != nil {
			t.Fatalf("install: %s", m3b9dSaid(err))
		}
		if n := strings.Count(strings.Join(fp.grantCalls, " "), "ProjectNumber"); n != 1 || fp.validates != 1 {
			t.Errorf("the project's number was read %d times and its clusters %d; want once each", n, fp.validates)
		}
		if len(fp.configs) == 0 || fp.configs[0].Tokens == nil || len(fp.configs[0].Credentials) != 0 {
			t.Error("the key's reads were not made through a token source")
		}
		if fp.created == nil || fp.created.NodeServiceAccount != nodeEmail {
			t.Error("the cluster was not created with the instance's node account")
		}
		meta, err := dir.LoadInstanceMetadata("atlas")
		if err != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", err)
		}
		if got := rolesOf(meta.Identity); !slices.Equal(got, []string{"reader=none", "writer=google_made_key"}) ||
			meta.Identity.ProjectNumber != testProjectNumber || meta.Identity.WriterAccount != p.Draw.WriterAccount {
			t.Error("the record does not hold the fallback-3 identity")
		}
		creds, err := dir.LoadInstanceCredentials("atlas")
		if err != nil || creds.ServiceAccountKey != string(key) {
			t.Error("the instance's credentials.yaml does not hold the key file's bytes")
		}
		if !strings.Contains(run.out.String(), msgResultKeyFile+"\n") {
			t.Error("the result does not say to delete the downloaded key file")
		}
		pendingGone(t, dir, "atlas")
		if len(askedAtRead) != 1 || !strings.Contains(askedAtRead[0], msgGoogleMadeKeyQuestion) ||
			!strings.Contains(askedAtRead[0], "Proceed with installation?") {
			t.Errorf("the writer's key was opened %d times, or before both questions", len(askedAtRead))
		}
	})
	for _, row := range []struct {
		name string
		fp   func(t *testing.T) *fakeProvider
		want func() string
		kind string
	}{
		{"a wrong number", func(*testing.T) *fakeProvider { return &fakeProvider{projectNumber: 99} },
			func() string { return fmt.Sprintf(msgNumberNotProjects, "atlas", m3b14cProject, "atlas", "atlas") }, kindLineRefused},
		{"Validate refused", func(t *testing.T) *fakeProvider {
			return &fakeProvider{projectNumber: testProjectNumberInt(t), validateErr: errors.New("permission denied")}
		}, func() string {
			return fmt.Errorf(msgWriterNotValidated, "atlas", errors.New("permission denied"), "atlas", "atlas").Error()
		}, kindInternal},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, true)
			fp := &countingProvider{fakeProvider: row.fp(t)}
			prov := registerCounting(t, fp)
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			e := m3b14cPending(t, dir, "atlas", prov, config.RouteGoogleMadeKey, config.PendingSetupShown, nil)
			env, _, _ := installEnvAt(dir, output.ModeHuman, strings.NewReader("y\n"))
			cmd := &installCommand{name: "atlas", coordinates: m3b14cLine(t, e.p, testProjectNumber),
				googleMadeKey: m3b14cKeyFile(t, serviceAccountKeyJSON(t, e.writerEmail))}
			err := cmd.Run(t.Context(), env, nil)
			if err == nil || err.Error() != row.want() {
				t.Errorf("%s; want %q", m3b9dSaid(err), row.want())
			}
			if k := kindOf(classified(err)); k != row.kind {
				t.Errorf("its kind is %s; want %s", k, row.kind)
			}
			if r, ok := errors.AsType[output.LineRefused](err); ok != (row.kind == kindLineRefused) ||
				ok && r.LineRefusal() != (output.LineRefusal{Line: "setup", Field: "number", Reason: "mismatch"}) {
				t.Error("the refusal does not say that the number is what was refused, or says a line was")
			}
			if staged, _ := dir.PendingCredentialsExist("atlas"); staged {
				t.Error("a key was staged")
			}
			if p, lerr := dir.LoadPending("atlas"); lerr != nil || p.State != config.PendingCoordinatesReceived {
				t.Error("the entry is not at coordinates_received")
			}
			if fp.created != nil {
				t.Error("a cluster was created")
			}
		})
	}
}
