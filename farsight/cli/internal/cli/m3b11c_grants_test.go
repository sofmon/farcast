package cli

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.11, builder C, test 2 (E3): the reader's Google grants are
// 'farcast reader grant's, and since the install wizard's W5b also those of
// install's run of a confirmed plan; --yes never covers either. No other
// command reaches the code that makes them (the scan below), on any route;
// under --yes the commands that ensure the registry, serve the
// bucket or write it, on a record whose verified reader is not granted
// the registry or the bucket, grant it nothing and leave its record as it
// was; and reader grant --yes is refused, a usage error, before anything
// is opened. No failure message here quotes a path, an email, a key or a
// drawn ID.

// m3b11cGrantCode is what makes or probes the reader's Google grants, by
// the function each may be referred to from, in readergrant.go where no file
// is named: the
// planck and storage calls, the probe's source, and the steps that hold
// them.
var m3b11cGrantCode = map[string][]string{
	"GrantRegistryRole":    {"grantReaderResource"},
	"EnsureMember":         {"grantReaderResource"},
	"RegistryReadable":     {"probeReaderResource"},
	"readerProbeSource":    {"probeReaderResource"},
	"grantReaderResource":  {"grantReaderResources"},
	"grantReaderResources": {"grantGoogleReads"},
	"probeReaderResource":  {"probeReaderResources"},
	"probeReaderResources": {"grantGoogleReads"},
	"grantGoogleReads":     {"Run", "installwholerun.go:readersGrant"},
}

// m3b11cReferences is every reference, outside its own declaration and an
// interface's naming of a method, to a name in names in the non-test Go
// files of dir, as "<file>:<function> <name>", the function being the
// declaration it sits in, by its name; each once.
func m3b11cReferences(t *testing.T, dir string, names func(string) bool) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal("the package's directory could not be read")
	}
	var refs []string
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s does not parse", e.Name())
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				var inspect func(n ast.Node) bool
				inspect = func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.Field:
						// A field's or an interface method's own name is a
						// declaration; only its type refers to anything.
						ast.Inspect(n.Type, inspect)
						return false
					case *ast.Ident:
						if names(n.Name) {
							refs = append(refs, e.Name()+":<package level> "+n.Name)
						}
					}
					return true
				}
				ast.Inspect(d, inspect)
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				id, ok := n.(*ast.Ident)
				if !ok || id == fn.Name || !names(id.Name) {
					return true
				}
				refs = append(refs, e.Name()+":"+fn.Name.Name+" "+id.Name)
				return true
			})
		}
	}
	slices.Sort(refs)
	return slices.Compact(refs)
}

func TestReaderGrantsNeverUnderYes(t *testing.T) {
	t.Run("only reader grant, and install's run of a confirmed plan, reach the code that grants the reader", func(t *testing.T) {
		got := m3b11cReferences(t, ".", func(name string) bool { _, ok := m3b11cGrantCode[name]; return ok })
		var want []string
		for name, callers := range m3b11cGrantCode {
			for _, caller := range callers {
				if !strings.Contains(caller, ":") {
					caller = "readergrant.go:" + caller
				}
				want = append(want, caller+" "+name)
			}
		}
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("the code that grants the reader is referred to at\n  %q\nwant\n  %q", got, want)
		}
		// The adapter's member grant is reached through storage's Grants
		// alone.
		got = m3b11cReferences(t, filepath.Join("..", "storage"), func(name string) bool { return name == "EnsureMemberGrant" })
		if want := []string{"storage.go:EnsureMember EnsureMemberGrant"}; !slices.Equal(got, want) {
			t.Errorf("storage refers to EnsureMemberGrant at %q; want %q", got, want)
		}
		if got := m3b11cReferences(t, ".", func(name string) bool { return name == "EnsureMemberGrant" }); len(got) != 0 {
			t.Errorf("the cli refers to EnsureMemberGrant at %q; want nowhere", got)
		}
	})

	// The run of the whole refuses every consent but --confirm's
	// (TestTheWholeIsNeverMadeUnderYes), and install --yes never reaches it.
	t.Run("install --yes grants the reader nothing", func(t *testing.T) {
		r := newRunRig(t)
		r.clusterAlone(t)
		h := r.holdings()
		if len(h.clusters) != 1 || h.readable(r.readerIs())+len(h.buckets) != 0 || slices.Contains(r.fp.grantCalls, "GrantRegistryRole") || len(r.server.Requests()) != 0 {
			t.Errorf("install --yes granted something, or asked the cluster for it:\n%s", r.made())
		}
	})

	t.Run("reader grant --yes is refused before anything opens", func(t *testing.T) {
		for _, route := range []config.Route{config.RouteUploadedKey, config.RouteCertificate} {
			t.Run(string(route), func(t *testing.T) {
				var dir config.Dir
				if route == config.RouteCertificate {
					_, _, dir, _, _, _ = certificateReaderInstance(t, grantName, config.RouteCertificate, false, []string{"farcast-system"})
				} else {
					_, dir, _ = func() (*kubetest.Server, config.Dir, *config.InstanceMetadata) {
						s := kubetest.New(t)
						d, m := readerInstance(t, s, grantName, false)
						return s, d, m
					}()
				}
				m3b10cRecordEdit(t, dir, grantName, func(m *config.InstanceMetadata) {
					m.Registry = &config.Registry{Prefix: m3b11cPrefix, Repository: "farcast-" + grantName, Location: "us-central1"}
					m.Storage = &config.Storage{Bucket: m3b11cBucket, Location: "us-central1", Provider: "gcs", CreatedAt: bucketMadeAt}
				})
				tokens := m3b11TokensFor(t, nil)
				opened := 0
				c := withFlags(t, &readerGrantCommand{}, "--yes")
				c.newApplier = func(clusterRef) (clusterApplier, error) {
					opened++
					return nil, errors.New("test: the writer was opened")
				}
				c.newReader = func(clusterRef) (readerVerifier, error) {
					opened++
					return nil, errors.New("test: the reader was opened")
				}
				c.openProvider = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
					opened++
					return nil, errors.New("test: planck was opened")
				}
				c.openBucketGrants = func(context.Context, *Env, *config.InstanceMetadata, roleSource) (bucketGrants, error) {
					opened++
					return nil, errors.New("test: the bucket's IAM was opened")
				}
				c.interactive = func(*Env) bool { return true }
				before := treeOf(t, dir.Path())
				env, out, errb := testEnvBoth(dir, output.ModeHuman)
				env.In = strings.NewReader("y\n")
				err := c.Run(t.Context(), env, []string{grantName})
				if want := fmt.Sprintf(msgReaderGrantYes, grantName); err == nil || err.Error() != want || exitCodeOf(err) != 2 {
					t.Errorf("reader grant --yes = %s (exit %d); want the usage refusal %q", m3b9dSaid(err), exitCodeOf(err), want)
				}
				if opened != 0 || len(tokens.Resolutions()) != 0 || out.Len()+errb.Len() != 0 {
					t.Errorf("reader grant --yes opened %d seams, resolved %d storage tokens and printed %d bytes; want none",
						opened, len(tokens.Resolutions()), out.Len()+errb.Len())
				}
				sameTree(t, "reader grant --yes", before, treeOf(t, dir.Path()))
			})
		}
	})

	t.Run("--yes runs grant the reader nothing", func(t *testing.T) {
		for _, row := range m3b11cYesRuns() {
			t.Run(row.name, func(t *testing.T) {
				run := row.rig(t)
				before := m3b11cReaderFields(t, run.dir, run.name)
				if before.verified == "" {
					t.Fatal("the fixture's reader is not verified; the row shows nothing")
				}
				if before.repository != "" || before.bucket != "" {
					t.Fatal("the fixture's reader is granted the registry or the bucket; the row shows nothing")
				}
				record, err := run.dir.LoadInstanceMetadata(run.name)
				if err != nil {
					t.Fatal("the instance's record did not load")
				}
				nodeEmail := nodeAccountEmail(record)
				stdout, stderr, err := run.run(t)
				if err != nil {
					t.Fatalf("%s --yes = %s\n%s", row.name, m3b9dSaid(err), printable(stderr))
				}
				if run.gone {
					// release removed the record, and every Google call it
					// made is in its providers.
				} else if after := m3b11cReaderFields(t, run.dir, run.name); after != before {
					t.Errorf("%s --yes changed the reader's record from %+v to %+v", row.name, before, after)
				}
				for _, fp := range run.providers() {
					if len(fp.roleGrants)+len(fp.readableRefs) != 0 {
						t.Errorf("%s --yes granted the reader %d registry reads and probed %d", row.name, len(fp.roleGrants), len(fp.readableRefs))
					}
					// The pull grant names the node account the record
					// names, the drawn one on a certificate record, and
					// never the reader (ADR 0024 M3b.14).
					for _, spec := range fp.ensured {
						if spec.NodeServiceAccount != nodeEmail {
							t.Errorf("%s --yes ensured the registry binding another account than its record's node account (named: %t)",
								row.name, spec.NodeServiceAccount != "")
						}
						if record.Reader != nil && record.Reader.Email != "" && spec.NodeServiceAccount == record.Reader.Email {
							t.Errorf("%s --yes ensured the registry binding the reader", row.name)
						}
					}
				}
				if run.bg != nil && run.bg.memberSets != 0 {
					t.Errorf("%s --yes granted the reader the bucket %d times", row.name, run.bg.memberSets)
				}
				if run.tokens != nil {
					for _, id := range run.tokens.Identities() {
						if id != kube.Writer {
							t.Errorf("%s --yes opened storage as %s; want the writer alone", row.name, id)
						}
					}
				}
				for line := range strings.Lines(stdout + stderr) {
					if strings.Contains(line, "is not yet granted gs://") && strings.Contains(line, "@") {
						t.Errorf("%s --yes named an email in the reader's bucket notice", row.name)
					}
				}
				if row.notes {
					meta, err := run.dir.LoadInstanceMetadata(run.name)
					if err != nil || meta.Storage == nil {
						t.Fatal("the instance's record did not load, or names no bucket")
					}
					note := fmt.Sprintf(msgReaderBucketGrantDue, run.name, meta.Storage.Bucket, "run 'farcast reader grant "+run.name+"'")
					if !strings.Contains(stderr, note) {
						t.Errorf("%s --yes did not say the reader is not yet granted the bucket:\n%s", row.name, printable(stderr))
					}
				}
			})
		}
	})
}

// m3b11cProbeStorage puts instance name's bucket, when its record in dir
// names one, on a fake storage provider for the rest of the test, the
// storage token seam a stand-in: reader grant's probe of the bucket (ADR
// 0024 M3b.11, E9), in a test that drives it to its end, reads the fake,
// never the GCS adapter.
func m3b11cProbeStorage(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil || meta.Storage == nil || meta.Storage.Bucket == "" {
		return
	}
	m3b11CloudFor(t, dir, name, newDataCloud(name), nil)
	m3b11TokensFor(t, nil)
}

// m3b11cFields is what the reader's record shows: its email, whether it is
// verified ("verified" or ""), and the registry and the bucket recorded as
// granted it.
type m3b11cFields struct {
	email, verified, repository, bucket string
}

func m3b11cReaderFields(t *testing.T, dir config.Dir, name string) m3b11cFields {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil || meta.Reader == nil {
		t.Fatal("the instance's record did not load, or names no reader")
	}
	f := m3b11cFields{email: meta.Reader.Email, repository: meta.Reader.Repository, bucket: meta.Reader.Bucket}
	if !meta.Reader.GrantedAt.IsZero() {
		f.verified = "verified"
	}
	return f
}

// m3b11cUngranted is a rigEdit, and a record edit, that leaves the
// verified reader granted neither the registry nor the bucket.
func m3b11cUngranted(m *config.InstanceMetadata) {
	if m.Reader != nil {
		m.Reader.Repository, m.Reader.Bucket = "", ""
	}
}

// m3b11cYesRun is one command's --yes run on its fixture: the record's
// directory and name, the run, the planck providers it may have used, the
// bucket's IAM it may have opened, the storage token journal, and whether
// the run removes the record.
type m3b11cYesRun struct {
	dir       config.Dir
	name      string
	run       func(t *testing.T) (stdout, stderr string, err error)
	providers func() []*fakeProvider
	bg        *fakeBucketGrants
	tokens    *m3b11TokenJournal
	gone      bool
}

// m3b11cYesRows are the commands that ensure the registry, serve the bucket
// or write it, each under --yes on a record whose verified reader is
// granted neither; notes: the run says the reader is not yet granted the
// bucket.
type m3b11cYesRow struct {
	name  string
	rig   func(t *testing.T) *m3b11cYesRun
	notes bool
}

func m3b11cYesRuns() []m3b11cYesRow {
	deploy := func(rig func(t *testing.T, edits ...rigEdit) *deployRig, edits ...rigEdit) func(t *testing.T) *m3b11cYesRun {
		return func(t *testing.T) *m3b11cYesRun {
			r := rig(t, append(slices.Clone(edits), recorded(m3b11cUngranted))...)
			r.fb.resolveFn = notFoundForTags
			return &m3b11cYesRun{dir: r.dir, name: prodName, providers: func() []*fakeProvider { return []*fakeProvider{r.fp} },
				run: func(t *testing.T) (string, string, error) { return r.run(t, output.ModeJSON, "--yes") }}
		}
	}
	storageDeploy := func(first bool) func(t *testing.T) *m3b11cYesRun {
		return func(t *testing.T) *m3b11cYesRun {
			r := newStorageRig(t, func(m *config.InstanceMetadata) {
				m3b11cUngranted(m)
				if first {
					m.Storage = nil
				}
			})
			if first {
				delete(r.accounts, dsdeploy.DefaultName)
				r.mintsBucket(nil)
			}
			return &m3b11cYesRun{dir: r.dir, name: writeName, bg: r.bg, providers: func() []*fakeProvider { return []*fakeProvider{r.fp} },
				run: func(t *testing.T) (string, string, error) { return r.run(t, "--yes") }}
		}
	}
	data := func(prepare func(t *testing.T, env *Env, dir config.Dir), run func(t *testing.T, env *Env) error) func(t *testing.T) *m3b11cYesRun {
		return func(t *testing.T) *m3b11cYesRun {
			env, out, errb, dir, f := newDataEnv(t, output.ModeJSON)
			fixtureKeyringHere(t, dir, "prod")
			if prepare != nil {
				prepare(t, env, dir)
			}
			grantReaderOn(t, dir, "prod")
			m3b11CloudFor(t, dir, "prod", f, nil)
			tokens := m3b11TokensFor(t, nil)
			controllingTerminalFor(t, nil, errNoControllingTerminal)
			env.In = strings.NewReader("")
			return &m3b11cYesRun{dir: dir, name: "prod", tokens: tokens, providers: func() []*fakeProvider { return nil },
				run: func(t *testing.T) (string, string, error) {
					err := run(t, env)
					return out.String(), errb.String(), err
				}}
		}
	}
	return []m3b11cYesRow{
		{"connect a first deploy", deploy(newConnectRig), false},
		{"connect a resume", deploy(newConnectRig, resumed, withMaterial), false},
		{"redeploy", deploy(newRedeployRig), false},
		{"kernel deploy", func(t *testing.T) *m3b11cYesRun {
			r := newKernelRig(t, m3b11cUngranted)
			return &m3b11cYesRun{dir: r.dir, name: writeName, providers: func() []*fakeProvider { return []*fakeProvider{r.fp} },
				run: func(t *testing.T) (string, string, error) { return r.run(t, "--yes") }}
		}, false},
		{"storage deploy over a recorded bucket", storageDeploy(false), true},
		{"storage deploy a first deploy", storageDeploy(true), true},
		{"build", func(t *testing.T) *m3b11cYesRun {
			dir := config.Dir(t.TempDir())
			meteringInstance(t, dir, "p42")
			grantedReader(t, dir, "p42")
			m3b10cRecordEdit(t, dir, "p42", m3b11cUngranted)
			fp := &fakeProvider{}
			fj := &fakeJobs{result: succeeded("sha256:" + strings.Repeat("c", 64)), accounts: fixtureAccounts()}
			c := withFlags(t, &buildCommand{}, "--repo", "https://github.com/example/repo.git", "--app", "api", "--builder-image", builderDigest, "--yes")
			c.newCluster = func(clusterRef) (jobWaiter, error) { return fj, nil }
			c.newPlanReader = func(clusterRef) (buildPlanReader, error) {
				return nil, errors.New("test: build --yes opened the plan's reader")
			}
			c.newBuilder = func(func(string)) imageBuilder { return &fakeBuilder{} }
			c.openProvider = providerOf(fp)
			return &m3b11cYesRun{dir: dir, name: "p42", providers: func() []*fakeProvider { return []*fakeProvider{fp} },
				run: func(t *testing.T) (string, string, error) {
					env, out, errb := testEnvBoth(dir, output.ModeJSON)
					err := c.Run(t.Context(), env, []string{"p42"})
					return out.String(), errb.String(), err
				}}
		}, false},
		{"run", func(t *testing.T) *m3b11cYesRun {
			r := newStageRig(t, func(m *config.InstanceMetadata) { metering(m); m3b11cUngranted(m) })
			r.fp = &fakeProvider{}
			return &m3b11cYesRun{dir: r.dir, name: stageName, providers: func() []*fakeProvider { return []*fakeProvider{r.fp} },
				run: func(t *testing.T) (string, string, error) {
					env, out, errb := testEnvBoth(r.dir, output.ModeHuman)
					err := r.cmd("--yes").Run(t.Context(), env, stageArgs)
					return out.String(), errb.String(), err
				}}
		}, false},
		{"toolchain", func(t *testing.T) *m3b11cYesRun {
			dir, _ := m3b9cRecord(t, config.RouteGoogleMadeKey)
			grantReaderOn(t, dir, "atlas")
			fp := &fakeProvider{}
			c := m3b9cToolchain(t, &m3b9cMirror{fakeMirror: &fakeMirror{}}, providerOf(fp), append(slices.Clone(m3b9cImages), "--yes")...)
			return &m3b11cYesRun{dir: dir, name: "atlas", providers: func() []*fakeProvider { return []*fakeProvider{fp} },
				run: func(t *testing.T) (string, string, error) {
					env, out, errb := testEnvBoth(dir, output.ModeJSON)
					err := c.Run(t.Context(), env, []string{"atlas"})
					return out.String(), errb.String(), err
				}}
		}, false},
		{"storage cp's upload", data(nil, func(t *testing.T, env *Env) error {
			return withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), env, []string{m3b10cLocal(t, "q3.csv", []byte("q3")), "prod:app/q3.csv"})
		}), false},
		{"secret set", data(func(t *testing.T, env *Env, _ config.Dir) { mintAppScopes(t, env, "apps", "api") }, func(t *testing.T, env *Env) error {
			return withFlags(t, &secretSetCommand{}, "--yes", "--from-file", m3b10cLocal(t, "value", []byte("s3cret"))).
				Run(t.Context(), env, []string{"prod", "apps/api", "TOKEN"})
		}), false},
		{"storage rm", data(func(t *testing.T, env *Env, _ config.Dir) {
			seedData(t, dataSession(t, env), map[string][]byte{"a/1": []byte("1")})
		}, func(t *testing.T, env *Env) error {
			return (&storageRmCommand{assumeYes: true}).Run(t.Context(), env, []string{"prod:a/1"})
		}), false},
		{"secret rm", data(func(t *testing.T, env *Env, _ config.Dir) {
			mintAppScopes(t, env, "apps", "api")
			if err := spaceFor(t, dataSession(t, env), m3b10dSecretKey).Write(t.Context(), m3b10dSecretKey, []byte("hunter2")); err != nil {
				stepFailed(t, "store.Write", err)
			}
		}, func(t *testing.T, env *Env) error {
			return (&secretRmCommand{assumeYes: true}).Run(t.Context(), env, []string{"prod", "apps/api", "TOKEN"})
		}), false},
		{"storage key rekey", func(t *testing.T) *m3b11cYesRun {
			env, out, dir, f, _ := rekeyInstance(t)
			kh := &fakeStateKeyholder{phase: "unsealed"}
			mustRotate(t, env, "prod", kh)
			out.Reset()
			grantReaderOn(t, dir, "prod")
			m3b11CloudFor(t, dir, "prod", f, nil)
			tokens := m3b11TokensFor(t, nil)
			return &m3b11cYesRun{dir: dir, name: "prod", tokens: tokens, providers: func() []*fakeProvider { return nil },
				run: func(t *testing.T) (string, string, error) {
					err := (&keyRekeyCommand{assumeYes: true, newKeyholder: openerFor(kh)}).Run(t.Context(), env, []string{"prod"})
					return out.String(), "", err
				}}
		}, false},
		{"release", func(t *testing.T) *m3b11cYesRun {
			r := newM3b11aReleaseRig(t, config.RouteGoogleMadeKey, "")
			grantReaderOn(t, r.dir, "prod")
			fp := &fakeProvider{}
			return &m3b11cYesRun{dir: r.dir, name: "prod", tokens: r.tokens, gone: true, providers: func() []*fakeProvider { return []*fakeProvider{fp} },
				run: func(t *testing.T) (string, string, error) {
					c := withFlags(t, &releaseCommand{}, "--yes", "--delete-data")
					c.openProvider = releaseOpener(journalingProvider{fakeProvider: fp, journal: r.journal}, r.journal, r.answers.bytesRead)
					err := c.Run(t.Context(), r.env, []string{"prod"})
					return r.out.String(), r.err.String(), err
				}}
		}, false},
	}
}
