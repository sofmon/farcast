//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// ADR 0024 M3b.13, builder C: R16 wired (T5), and where the block goes
// (T10). T5 runs the block release printed under sh against the fake
// gcloud, to each of its four endings; T10 runs release through the router
// and holds every ID the block names to stdout, inside the block. Failures
// name counts and fields, never a drawn value.

// m3b13cIAMOff is the release block's stop where the project's IAM API is
// not enabled, written out (setupblock's iamOff).
const m3b13cIAMOff = "API iam.googleapis.com: not enabled. Stopped before removing anything: this block reads Workload Identity objects " +
	"or service accounts through that API, so no paste of it would complete without it. If the setup never ran in this project, " +
	"or stopped before it created anything, nothing of it is here to remove; otherwise enable that API and paste this block again."

// m3b13cNumberStop is the block's stop where the project's number cannot
// be read, written out.
const m3b13cNumberStop = "project number: not read. Stopped before creating or removing anything."

// m3b13cLastLine is s's last line that is not empty.
func m3b13cLastLine(s string) string {
	ls := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return ls[len(ls)-1]
}

// m3b13cIDs is every ID meta's identity names, with each account's email,
// by what it is: what the block may name and nothing outside it may.
func m3b13cIDs(t *testing.T, meta *config.InstanceMetadata) map[string]string {
	t.Helper()
	id := meta.Identity
	out := map[string]string{"the pool": id.Pool, "the reader's provider": roleProvider(id, config.RoleReader),
		"the writer's provider": roleProvider(id, config.RoleWriter)}
	for what, a := range map[string]string{"the reader's account": id.ReaderAccount, "the writer's account": id.WriterAccount,
		"the nodes' account": id.NodeAccount} {
		email, err := config.ServiceAccountEmail(a, meta.Project)
		if err != nil {
			stepFailed(t, "config.ServiceAccountEmail", err)
		}
		out[what], out[what+"'s email"] = a, email
	}
	for what, v := range out {
		if v == "" {
			t.Fatalf("the fixture has no %s; the check tests nothing", what)
		}
	}
	return out
}

// TestReleaseTeardownMeetsItsFourEndings is T5 (R16 wired; PLAN:808,
// :1053): the block a JSON --yes release of a certificate record printed,
// run under sh against the fake gcloud and answered y, in a project built
// in Go as the instance's setup leaves it (the IAM API enabled; the pool
// with both roles' providers; the three accounts; a principal of the pool
// bound on the writer's account; the writer's roles/container.admin on the
// project). Its four endings: complete, the pool and both providers
// DELETED and the three accounts and their grants gone, the project's
// Owner kept; not complete, every provider's delete refused, its line last
// and exit 1, the three accounts kept; the number's stop and the IAM API's
// stop, each its line last, exit 1, and the project unchanged. In each, one
// question is asked, the project is named only in it, on stderr, and the
// pool, the providers, the accounts and their emails in neither stream.
func TestReleaseTeardownMeetsItsFourEndings(t *testing.T) {
	setInteractive(t, false)
	r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
	meta := r.record()
	run := r.run(output.ModeJSON, "")
	if err := r.release(run, true, false); err != nil {
		t.Fatalf("release: %s", m3b9dSaid(err))
	}
	res, _ := m3b13bDecode(t, run.out.String())
	block, _ := res.Teardown["block"].(string)
	if block == "" || block != m3b13bWant(t, meta).Text {
		t.Fatalf("release printed no teardown block, or not the generator's (%d bytes)", len(block))
	}

	id := meta.Identity
	ids := m3b13cIDs(t, meta)
	readerEmail, writerEmail, nodeEmail := ids["the reader's account's email"], ids["the writer's account's email"], ids["the nodes' account's email"]
	world := gcloudtest.NewWorld(meta.Project, testProjectNumber)
	world.APIs = []string{"iam.googleapis.com"}
	for _, a := range []string{id.ReaderAccount, id.WriterAccount, id.NodeAccount} {
		if _, ok := world.CreateAccount(a); !ok {
			t.Fatal("an account exists already")
		}
	}
	provider := func(ident devicekey.Identity) gcloudtest.Provider {
		return gcloudtest.Provider{State: gcloudtest.Active, Mapping: devicekey.AttributeMapping,
			Condition: devicekey.AttributeCondition(ident.ID()), Anchors: [][]byte{ident.AnchorDER()}}
	}
	readerProvider, writerProvider := ids["the reader's provider"], ids["the writer's provider"]
	world.Pools = map[string]gcloudtest.Pool{id.Pool: {State: gcloudtest.Active, Providers: map[string]gcloudtest.Provider{
		readerProvider: provider(r.cf.Reader), writerProvider: provider(r.cf.Writer),
	}}}
	principal, err := devicekey.Principal(testProjectNumber, id.Pool, r.cf.Writer.ID())
	if err != nil {
		stepFailed(t, "devicekey.Principal", err)
	}
	if !world.Grant(writerEmail, "roles/iam.workloadIdentityUser", principal, nil) ||
		!world.Grant("", "roles/container.admin", "serviceAccount:"+writerEmail, nil) {
		t.Fatal("a grant of the setup's was not made")
	}
	emails := []string{readerEmail, writerEmail, nodeEmail}
	const owner = "user:owner@example.com"
	if !world.Holds("", "roles/owner", owner) {
		t.Fatal("the project has no Owner to keep")
	}
	refused := func(verb string) []gcloudtest.Refusal {
		return []gcloudtest.Refusal{{Verb: verb, Message: "PERMISSION_DENIED: the caller does not have permission"}}
	}
	iamOff := world.Clone()
	iamOff.APIs = nil

	for _, end := range []struct {
		name  string
		state gcloudtest.State
		check func(t *testing.T, res gcloudtest.Result, before, after gcloudtest.World)
	}{
		{"complete", gcloudtest.State{World: world.Clone(), IAMNeedsItsAPI: true},
			func(t *testing.T, res gcloudtest.Result, _, after gcloudtest.World) {
				if last := m3b13cLastLine(res.Stdout); res.Code != 0 || last != "Teardown complete." {
					t.Fatalf("exit %d, Teardown complete. last %t; want it last and exit 0", res.Code, last == "Teardown complete.")
				}
				if s := after.PoolState(id.Pool); s != gcloudtest.Deleted {
					t.Errorf("the pool is %s; want %s", s, gcloudtest.Deleted)
				}
				for what, p := range map[string]string{"the reader's": readerProvider, "the writer's": writerProvider} {
					if s := after.ProviderState(id.Pool, p); s != gcloudtest.Deleted {
						t.Errorf("%s provider is %s; want %s", what, s, gcloudtest.Deleted)
					}
				}
				for i, e := range emails {
					if _, ok := after.Accounts[e]; ok {
						t.Errorf("account %d of 3 is kept", i+1)
					}
					for _, b := range after.Policy {
						for _, m := range b.Members {
							if strings.Contains(m, e) {
								t.Errorf("the project's policy still names account %d of 3, in %s", i+1, b.Role)
							}
						}
					}
				}
				if !after.Holds("", "roles/owner", owner) {
					t.Error("the project's Owner was removed")
				}
			}},
		{"not complete", gcloudtest.State{World: world.Clone(), IAMNeedsItsAPI: true,
			Refusals: refused("iam workload-identity-pools providers delete")},
			func(t *testing.T, res gcloudtest.Result, _, after gcloudtest.World) {
				if last := m3b13cLastLine(res.Stdout); res.Code != 1 || !strings.HasPrefix(last, "Teardown not complete: ") {
					t.Fatalf("exit %d, Teardown not complete last %t; want it last and exit 1", res.Code, strings.HasPrefix(last, "Teardown not complete: "))
				}
				for i, e := range emails {
					if _, ok := after.Accounts[e]; !ok {
						t.Errorf("account %d of 3 was deleted by a teardown that did not complete", i+1)
					}
				}
			}},
		{"the number's stop", gcloudtest.State{World: world.Clone(), IAMNeedsItsAPI: true, Refusals: refused("projects describe")},
			func(t *testing.T, res gcloudtest.Result, before, after gcloudtest.World) {
				if last := m3b13cLastLine(res.Stdout); res.Code != 1 || last != m3b13cNumberStop {
					t.Fatalf("exit %d, the number's stop last %t; want it last and exit 1", res.Code, last == m3b13cNumberStop)
				}
				if after.Key() != before.Key() {
					t.Error("the number's stop changed the project")
				}
			}},
		{"the IAM API's stop", gcloudtest.State{World: iamOff.Clone(), IAMNeedsItsAPI: true},
			func(t *testing.T, res gcloudtest.Result, before, after gcloudtest.World) {
				if last := m3b13cLastLine(res.Stdout); res.Code != 1 || last != m3b13cIAMOff {
					t.Fatalf("exit %d, the IAM API's stop last %t; want it last and exit 1", res.Code, last == m3b13cIAMOff)
				}
				if after.Key() != before.Key() {
					t.Error("the IAM API's stop changed the project")
				}
			}},
	} {
		t.Run(end.name, func(t *testing.T) {
			t.Parallel()
			before := end.state.World.Clone()
			f := gcloudtest.New(t, end.state)
			res := f.Run(block, "y")
			if res.Prompts != 1 {
				t.Errorf("the block asked %d questions; want 1", res.Prompts)
			}
			end.check(t, res, before, f.State().World)
			question := "(project " + meta.Project + ")"
			if strings.Contains(res.Stdout, meta.Project) || strings.Count(res.Stderr, meta.Project) != 1 || !strings.Contains(res.Stderr, question) {
				t.Errorf("the project is named %d times on stdout and %d on stderr; want once, in the question, on stderr",
					strings.Count(res.Stdout, meta.Project), strings.Count(res.Stderr, meta.Project))
			}
			for what, v := range ids {
				if strings.Contains(res.Stdout, v) || strings.Contains(res.Stderr, v) {
					t.Errorf("the block's run printed %s", what)
				}
			}
		})
	}
}

// m3b13cStreams is what a release, and its rerun, printed through the
// router: each run's stdout and stderr, in order.
type m3b13cStreams struct {
	outs, errs []string
}

// m3b13cThroughRouter runs release of atlas through the router against r's
// directory, -v, in mode, with --delete-data, and --yes when yes; stdin is
// the terminal's answer, and stdout is out. planck opens through r's
// opener (openProviderDefault, for the rest of the test).
func m3b13cThroughRouter(t *testing.T, r *m3b13bRig, s *m3b13cStreams, mode output.Mode, out *m3b13bOut, yes bool) int {
	t.Helper()
	prev := openProviderDefault
	openProviderDefault = r.opener()
	t.Cleanup(func() { openProviderDefault = prev })
	setInteractive(t, !yes)
	args := []string{"farcast", "--config", r.dir.Path(), "-v"}
	if mode == output.ModeJSON {
		args = append(args, "-o", "json")
	}
	args = append(args, "release", "atlas", "--delete-data")
	if yes {
		args = append(args, "--yes")
	}
	var errb bytes.Buffer
	code := run(context.Background(), args, strings.NewReader("atlas\n"), out, &errb)
	s.outs, s.errs = append(s.outs, out.String()), append(s.errs, errb.String())
	return code
}

// m3b13cOutside is s's every stream with the block taken out of the
// stdout it was printed on: in human output its text, after the result's
// teardown line; under -o json the result's teardown field, and its project
// field, which names the project since the install wizard's W7. It also gives
// how many times the block was printed.
func m3b13cOutside(t *testing.T, mode output.Mode, s *m3b13cStreams, block string) (outside string, printed int) {
	t.Helper()
	var b strings.Builder
	for _, out := range s.outs {
		if mode == output.ModeHuman {
			printed += strings.Count(out, block)
			b.WriteString(strings.Replace(out, block, "", 1))
			continue
		}
		if out == "" {
			continue
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal("stdout holds something other than one JSON document")
		}
		if raw, ok := doc["teardown"]; ok {
			var td struct {
				Block string `json:"block"`
			}
			if json.Unmarshal(raw, &td) == nil && td.Block == block {
				printed++
			}
			delete(doc, "teardown")
		}
		delete(doc, "project")
		rest, err := json.Marshal(doc)
		if err != nil {
			t.Fatal("a JSON document could not be encoded again")
		}
		b.Write(rest)
	}
	for _, e := range s.errs {
		b.WriteString(e)
	}
	return b.String(), printed
}

// m3b13cWithoutStorageLines is s without the lines and the field that name
// the bucket since before M3b.13: the human result's and the question's
// "  storage:" lines, and the JSON result's "bucket".
func m3b13cWithoutStorageLines(s, bucket string) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "  storage:") {
			continue
		}
		keep = append(keep, l)
	}
	return strings.ReplaceAll(strings.Join(keep, "\n"), `"bucket":"`+bucket+`"`, "")
}

// TestReleaseTeardownGoesToStdoutAlone is T10: release of a certificate
// record with a bucket, through the router with -v, in human and JSON
// output: retyped (human) or under --yes, and after each of T7's failures
// on this machine (the mark's save, the erase, the other files' removal,
// the result's write) and its rerun, retyped in human output and under
// --yes in JSON, and with the record's removal failing after the result.
// The block is printed once, the generator's; the project, the pool, both
// providers and the three accounts and their emails appear only inside it,
// but for the project in the JSON result's own field;
// stderr names none of them, the question, the finish's summary, the
// failures' texts and msgReleaseRecordLeft included, and holds no line of
// the block; and nowhere, the block included, do the project's number, the
// condition's title, either role's ID or the configuration directory's
// path appear, nor the bucket but in the lines that named it before M3b.13.
func TestReleaseTeardownGoesToStdoutAlone(t *testing.T) {
	type fault struct {
		root bool // the row takes a directory's write bit away
		// set makes the first run fail, and returns what lets the rerun
		// pass; out is the first run's stdout.
		set func(t *testing.T, r *m3b13bRig, out *m3b13bOut) func()
		// said is what the first run says of its failure; "" where it
		// succeeds.
		said string
		code int
	}
	inst := func(r *m3b13bRig) string { return r.dir.InstancePath("atlas") }
	faults := map[string]fault{
		"retyped or yes": {set: func(*testing.T, *m3b13bRig, *m3b13bOut) func() { return nil }},
		"a the mark is not saved": {root: true, said: m3b13bNotRecorded, code: 1, set: func(t *testing.T, r *m3b13bRig, _ *m3b13bOut) func() {
			r.deleting = func() { m3b13bChmod(t, inst(r), 0o500) }
			return func() {
				r.deleting = nil
				m3b13bChmod(t, inst(r), 0o700)
			}
		}},
		"b the erase is refused": {said: m3b13bKeysNotErased, code: 1, set: func(t *testing.T, r *m3b13bRig, _ *m3b13bOut) func() {
			r.mu.Lock()
			r.eraseErr = &fs.PathError{Op: "unlinkat", Path: filepath.Join(inst(r), "identity", "writer"), Err: fs.ErrPermission}
			r.mu.Unlock()
			return func() {
				r.mu.Lock()
				r.eraseErr = nil
				r.mu.Unlock()
			}
		}},
		"c the other files are not all removed": {root: true, said: m3b13bStateNotRemoved, code: 1, set: func(t *testing.T, r *m3b13bRig, _ *m3b13bOut) func() {
			sub := filepath.Join(inst(r), "sub")
			if err := os.Mkdir(sub, 0o700); err != nil || os.WriteFile(filepath.Join(sub, "f"), []byte("x"), 0o600) != nil {
				t.Fatal("the subdirectory could not be made")
			}
			m3b13bChmod(t, sub, 0o500)
			return func() { m3b13bChmod(t, sub, 0o700) }
		}},
		"d the result's write fails": {said: m3b13bNotPrinted, code: 1, set: func(_ *testing.T, _ *m3b13bRig, out *m3b13bOut) func() {
			out.err = io.ErrClosedPipe
			return func() {}
		}},
		"e the record's removal fails": {root: true, said: m3b13bRecordLeft, set: func(t *testing.T, r *m3b13bRig, out *m3b13bOut) func() {
			instances := filepath.Dir(inst(r))
			t.Cleanup(func() { _ = os.Chmod(instances, 0o700) })
			out.at = func() { _ = os.Chmod(instances, 0o500) }
			return nil
		}},
	}
	for _, m := range m3b13bModes {
		for _, name := range []string{"retyped or yes", "a the mark is not saved", "b the erase is refused",
			"c the other files are not all removed", "d the result's write fails", "e the record's removal fails"} {
			f := faults[name]
			t.Run(m.name+" "+name, func(t *testing.T) {
				if f.root {
					m3b13bNotRoot(t)
				}
				r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
				store := giveStorage(t, r.dir, "atlas", 10, 20)
				meta := r.record()
				want := m3b13bWant(t, meta)
				human := m.mode == output.ModeHuman
				s := &m3b13cStreams{}
				out := &m3b13bOut{}
				clear := f.set(t, r, out)
				code := m3b13cThroughRouter(t, r, s, m.mode, out, !human)
				if code != f.code {
					t.Fatalf("release exited %d; want %d", code, f.code)
				}
				if f.said != "" {
					first := s.errs[0]
					if !human {
						var env m3b13cEnvelope
						if json.Unmarshal([]byte(s.outs[0]), &env) == nil && env.Error != nil {
							first = env.Error.Message
						}
					}
					if name != "d the result's write fails" || human {
						if !strings.Contains(first, strings.TrimSuffix(f.said, "\n")) {
							t.Errorf("the first run did not say its failure in its words:\n%s", printable(first))
						}
					}
				}
				if clear != nil {
					clear()
					code := m3b13cThroughRouter(t, r, s, m.mode, &m3b13bOut{}, !human)
					if code != 0 {
						t.Fatalf("the rerun exited %d: %s", code, printable(s.outs[1]+s.errs[1]))
					}
				}
				if store.deletes < 1 {
					t.Error("the bucket was not deleted")
				}
				if exists, _ := r.dir.InstanceExists("atlas"); exists && name != "e the record's removal fails" {
					t.Error("the instance's directory is still there")
				}

				outside, printed := m3b13cOutside(t, m.mode, s, want.Text)
				if printed != 1 {
					t.Errorf("the generator's block was printed %d times; want once", printed)
				}
				errs := strings.Join(s.errs, "")
				if strings.Contains(errs, "PROJECT=") || strings.Contains(errs, "<<'") {
					t.Error("stderr holds a line of the block")
				}
				// In human output every run asked, so its question, and a
				// rerun's finish summary, are among what is checked.
				if human && !strings.Contains(s.errs[0], "  teardown:    "+fmt.Sprintf(msgTeardownGatePool, "atlas")+"\n") {
					t.Error("the first run's question did not hold the teardown's gate line")
				}
				if finish := `An earlier release of "atlas" deleted its cloud resources`; human && len(s.errs) > 1 &&
					name != "a the mark is not saved" && !strings.Contains(s.errs[1], finish) {
					t.Error("the rerun's question did not hold the finish's summary")
				}
				ids := m3b13cIDs(t, meta)
				ids["the project"] = meta.Project
				for what, v := range ids {
					if strings.Contains(outside, v) {
						t.Errorf("release named %s outside the block", what)
					}
				}
				all := strings.Join(s.outs, "") + errs
				bucket := meta.Storage.Bucket
				realPath, err := filepath.EvalSymlinks(r.dir.Path())
				if err != nil {
					stepFailed(t, "filepath.EvalSymlinks", err)
				}
				for what, v := range map[string]string{
					"the project's number": meta.Identity.ProjectNumber, "the condition's title": meta.Identity.ConditionTitle,
					"the reader's role ID": r.cf.Reader.ID().Hex(), "the writer's role ID": r.cf.Writer.ID().Hex(),
					"the configuration directory's path": r.dir.Path(), "the configuration directory's real path": realPath,
					"the bucket": bucket,
				} {
					text := all
					if what == "the bucket" {
						text = m3b13cWithoutStorageLines(all, bucket)
					}
					if strings.Contains(strings.ToLower(text), strings.ToLower(v)) {
						t.Errorf("release printed %s", what)
					}
				}
			})
		}
	}
}
