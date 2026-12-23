package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.13, fix round 1, D-1 (the operator's decision of
// 2026-12-18, "Refuse at deleting"): a release that stopped after it
// saved the cloud_deleted mark leaves the record at deleting, its keys and
// keyring whole, and its finish removes the record with no cloud call. So
// every command that can create the instance's bucket or registry, or
// write into its bucket, refuses a record at deleting, marked or not, from
// the record alone, before anything is opened, read beyond the record or
// asked, in every mode: storage cp's upload, secret set, storage deploy,
// toolchain and kernel deploy (connect and redeploy refused it already, in
// their own words). openStorageWriter's mint and ensureRegistryAs refuse it
// again, for a later caller. A read of the bucket is not refused, so its
// data can still be copied out first. No failure message here quotes a
// path, an email, a key or a drawn ID.

// fix1Refusal is the refusal for atlas, written out.
const fix1Refusal = `instance "atlas" is being released, so farcast creates nothing for it in the cloud: ` +
	`run 'farcast release atlas' to finish the release`

// fix1Object is the one object a rig's bucket holds, and its bytes.
const (
	fix1Object = "app/q3.csv"
	fix1Bytes  = "quarterly\n"
)

// errFix1Reached is what each seam a refused command must not reach
// answers, once it has noted that it was reached.
var errFix1Reached = errors.New("test: a step a refused command must not reach was reached")

// fix1Cloud is dataCloud with the bucket's existence, and a count of the
// provider's opens (its factory's calls) and of its ensures: DeleteBucket
// empties and removes the bucket, EnsureBucket creates it again, as
// Google's would, and Validate of a removed bucket is
// datasphere.ErrBucketNotFound.
type fix1Cloud struct {
	*dataCloud

	mu      sync.Mutex
	opens   int
	ensures int
	gone    bool
}

// newFix1Cloud registers a fix1Cloud owned by owner under a name unique to
// the test, and returns it and that name.
func newFix1Cloud(owner string) (*fix1Cloud, string) {
	c := &fix1Cloud{dataCloud: newDataCloud(owner)}
	name := fmt.Sprintf("fix1-cloud-%d", dataCloudSeq.Add(1))
	datasphere.Register(name, func(datasphere.Config) (datasphere.Provider, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.opens++
		return c, nil
	})
	return c, name
}

func (c *fix1Cloud) EnsureBucket(ctx context.Context, spec datasphere.BucketSpec) (*datasphere.Bucket, error) {
	c.mu.Lock()
	c.ensures++
	c.gone = false
	c.mu.Unlock()
	return c.dataCloud.EnsureBucket(ctx, spec)
}

func (c *fix1Cloud) DeleteBucket(ctx context.Context, ref datasphere.BucketRef) error {
	if err := c.dataCloud.DeleteBucket(ctx, ref); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gone = true
	return nil
}

func (c *fix1Cloud) Validate(ctx context.Context, ref datasphere.BucketRef) error {
	c.mu.Lock()
	gone := c.gone
	c.mu.Unlock()
	if gone {
		return fmt.Errorf("%w: %s", datasphere.ErrBucketNotFound, ref.Name)
	}
	return c.dataCloud.Validate(ctx, ref)
}

// state is the provider's opens and ensures, whether the bucket is gone,
// and how many objects it holds.
func (c *fix1Cloud) state() (opens, ensures int, gone bool, objects int) {
	c.mu.Lock()
	opens, ensures, gone = c.opens, c.ensures, c.gone
	c.mu.Unlock()
	// dataCloud's own lock: fix1Cloud's mu shadows it.
	c.dataCloud.mu.Lock()
	defer c.dataCloud.mu.Unlock()
	return opens, ensures, gone, len(c.objects)
}

// reset forgets the opens and ensures counted so far.
func (c *fix1Cloud) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.opens, c.ensures = 0, 0
}

// fix1Seed writes fix1Object into name's bucket as its writer, with the
// keyring this machine holds and no mint, as the instance's first write
// left it.
func fix1Seed(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	session, err := storage.Open(t.Context(), storage.Options{Dir: dir, Instance: name, Role: storage.RoleWriter, Tokens: standInTokens{}})
	if err != nil {
		stepFailed(t, "storage.Open", err)
	}
	store, err := session.StoreFor(fix1Object)
	if err != nil {
		stepFailed(t, "session.StoreFor", err)
	}
	if err := store.Write(t.Context(), fix1Object, []byte(fix1Bytes)); err != nil {
		stepFailed(t, "store.Write", err)
	}
}

// fix1Rig is googleRouteRecord's "atlas", its writer on the test's route
// and its reader on the certificate route, granted, this machine's
// identity store enrolled, its registry recorded, its keyring here and a
// credentials.yaml beside it; with its bucket created in a fix1Cloud
// holding fix1Object, connected, with a cost limit and apps/api's scope;
// then at status deleting, marked cloud_deleted or not, as a release that
// stopped leaves it. The identity store's seam is devicekey's, logged, over
// a federation fake; the storage token seam journals each resolution; and
// every seam of the commands a row sets notes that it was reached.
type fix1Rig struct {
	t      *testing.T
	dir    config.Dir
	cloud  *fix1Cloud
	log    *identityLog
	fed    *kubetest.Federation
	tokens *storageTokenJournal
	keys   *m3b9cKeyReads

	mu   sync.Mutex
	seen []string
}

// newFix1Rig records atlas with its writer on writer's route, at
// deleting, marked cloud_deleted when marked.
func newFix1Rig(t *testing.T, writer config.Route, marked bool) *fix1Rig {
	t.Helper()
	dir, _ := m3b9aRecord(t, writer)
	r := &fix1Rig{t: t, dir: dir, fed: kubetest.NewFederation(t)}
	r.log = useCertificateSeams(t, r.fed)
	m3b10cAddScope(t, dir, "atlas", "apps", "api")
	var provider string
	r.cloud, provider = newFix1Cloud("atlas")
	stamp := time.Now().UTC().Truncate(time.Second)
	r.edit(func(m *config.InstanceMetadata) {
		m.Storage.Provider, m.Storage.RecordedAt, m.Storage.CreatedAt = provider, stamp, stamp
		m.FatLineDeployed = true
		m.CostLimit = config.CostLimit{Amount: 50, Currency: costCurrency, Period: costPeriod}
	})
	fix1Seed(t, dir, "atlas")
	r.edit(func(m *config.InstanceMetadata) {
		m.Status, m.CloudDeleted = config.InstanceDeleting, marked
	})
	r.cloud.reset()
	r.tokens = recordStorageTokens(t)
	r.keys = countM3b9cKeyReads(t)
	return r
}

// edit changes atlas's record on disk.
func (r *fix1Rig) edit(f func(m *config.InstanceMetadata)) {
	r.t.Helper()
	if _, err := r.dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error {
		f(m)
		return nil
	}); err != nil {
		stepFailed(r.t, "dir.UpdateInstanceMetadata", err)
	}
}

// record is atlas's record as it loads now.
func (r *fix1Rig) record() *config.InstanceMetadata {
	r.t.Helper()
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		stepFailed(r.t, "dir.LoadInstanceMetadata", err)
	}
	return meta
}

// recordPath is atlas's metadata.yaml.
func (r *fix1Rig) recordPath() string {
	return filepath.Join(r.dir.InstancePath("atlas"), "metadata.yaml")
}

// note records that what was reached.
func (r *fix1Rig) note(what string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, what)
}

// reached is every seam noted, in order.
func (r *fix1Rig) reached() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.seen)
}

// opener is a provider seam that notes it was reached and opens nothing.
func (r *fix1Rig) opener() providerOpener {
	return func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
		r.note("planck")
		return nil, errFix1Reached
	}
}

// deployer sets d's seams that reach a cluster, a provider or a builder to
// ones that note they were reached and open nothing.
func (r *fix1Rig) deployer(d *fatlineDeployer) {
	d.openProvider = r.opener()
	d.newCluster = func(clusterRef) (clusterApplier, error) {
		r.note("cluster writer")
		return nil, errFix1Reached
	}
	d.newBuilder = func(func(string)) imageBuilder {
		r.note("builder")
		return refusingBuilder{}
	}
}

// fix1Subject is one command that can create atlas's bucket or registry:
// its name, whether it has a plan (--plan and --confirm), how a row runs it
// on the rig in env, with tty as its terminal and flags as given, and its
// words on the router's command line, before atlas's operands.
type fix1Subject struct {
	name  string
	plans bool
	run   func(r *fix1Rig, env *Env, tty *m3b10cAnswers, flags []string) error
	argv  func(t *testing.T) []string
}

// fix1Subjects are the five commands the fix refuses at deleting.
var fix1Subjects = []fix1Subject{
	{
		name: "storage cp's upload",
		run: func(r *fix1Rig, env *Env, _ *m3b10cAnswers, flags []string) error {
			src := m3b10cLocal(r.t, "q4.csv", []byte(fix1Bytes))
			return withFlags(r.t, &storageCpCommand{}, flags...).Run(r.t.Context(), env, []string{src, "atlas:app/q4.csv"})
		},
		argv: func(t *testing.T) []string {
			return []string{"storage", "cp", m3b10cLocal(t, "q4.csv", []byte(fix1Bytes)), "atlas:app/q4.csv"}
		},
	},
	{
		name: "secret set",
		run: func(r *fix1Rig, env *Env, tty *m3b10cAnswers, flags []string) error {
			value := m3b10cLocal(r.t, "value", []byte("s3cret"))
			c := withFlags(r.t, &secretSetCommand{}, append([]string{"--from-file", value}, flags...)...)
			c.openTerminal = func() (io.ReadWriteCloser, error) {
				r.note("terminal")
				return tty, nil
			}
			return c.Run(r.t.Context(), env, []string{"atlas", "apps/api", "TOKEN"})
		},
		argv: func(t *testing.T) []string {
			return []string{"secret", "set", "--from-file", m3b10cLocal(t, "value", []byte("s3cret")), "atlas", "apps/api", "TOKEN"}
		},
	},
	{
		name:  "storage deploy",
		plans: true,
		run: func(r *fix1Rig, env *Env, _ *m3b10cAnswers, flags []string) error {
			c := withFlags(r.t, &storageDeployCommand{}, flags...)
			r.deployer(&c.deployer)
			c.ensureStorage = func(context.Context, *Env, string, roleConsent) error {
				r.note("storage mint")
				return errFix1Reached
			}
			c.newPinStore = func(clusterRef) (pinStore, error) {
				r.note("pin store")
				return nil, errFix1Reached
			}
			c.newPlanReader = func(clusterRef) (keyholderPlanReader, error) {
				r.note("plan reader")
				return nil, errFix1Reached
			}
			c.openBucketGrants = func(context.Context, *Env, *config.InstanceMetadata, roleSource) (bucketGrants, error) {
				r.note("bucket grants")
				return nil, errFix1Reached
			}
			return c.Run(r.t.Context(), env, []string{"atlas"})
		},
		argv: func(*testing.T) []string { return []string{"storage", "deploy", "atlas"} },
	},
	{
		name: "toolchain",
		run: func(r *fix1Rig, env *Env, _ *m3b10cAnswers, flags []string) error {
			c := withFlags(r.t, &toolchainCommand{}, append(slices.Clone(m3b9cImages), flags...)...)
			c.newBuilder = func(func(string)) mirroringBuilder {
				r.note("builder")
				return refusingBuilder{}
			}
			c.openProvider = r.opener()
			return c.Run(r.t.Context(), env, []string{"atlas"})
		},
		argv: func(*testing.T) []string {
			return append([]string{"toolchain"}, append(slices.Clone(m3b9cImages), "atlas")...)
		},
	},
	{
		name:  "kernel deploy",
		plans: true,
		run: func(r *fix1Rig, env *Env, _ *m3b10cAnswers, flags []string) error {
			c := withFlags(r.t, &kernelDeployCommand{}, flags...)
			r.deployer(&c.deployer)
			c.newPlanReader = func(clusterRef) (kernelPlanReader, error) {
				r.note("plan reader")
				return nil, errFix1Reached
			}
			return c.Run(r.t.Context(), env, []string{"atlas"})
		},
		argv: func(*testing.T) []string { return []string{"kernel", "deploy", "atlas"} },
	},
	{
		name:  "ai deploy",
		plans: true,
		run: func(r *fix1Rig, env *Env, _ *m3b10cAnswers, flags []string) error {
			c := withFlags(r.t, &aiDeployCommand{}, flags...)
			r.deployer(&c.deployer)
			c.newPlanReader = func(clusterRef) (pinPlanReader, error) {
				r.note("plan reader")
				return nil, errFix1Reached
			}
			c.newPinStore = func(clusterRef) (pinStore, error) {
				r.note("pin store")
				return nil, errFix1Reached
			}
			c.newKeyholder = func(context.Context, *Env, string) (sealStateClient, func(), error) {
				r.note("keyholder")
				return nil, nil, errFix1Reached
			}
			return c.Run(r.t.Context(), env, []string{"atlas"})
		},
		argv: func(*testing.T) []string { return []string{"ai", "deploy", "atlas"} },
	},
}

// fix1Consent is how a row answers: in a terminal whose answer is yes (no
// flag), or with flags and no terminal.
type fix1Consent struct {
	name     string
	terminal bool
	flags    []string
}

// fix1Consents are a terminal that would consent and --yes, and, for a
// command with a plan, --plan and --confirm.
func fix1Consents(plans bool) []fix1Consent {
	out := []fix1Consent{{name: "a terminal answering yes", terminal: true}, {name: "--yes", flags: []string{"--yes"}}}
	if plans {
		out = append(out, fix1Consent{name: "--plan", flags: []string{"--plan"}}, fix1Consent{name: "--confirm", flags: []string{"--confirm", zeroDigest}})
	}
	return out
}

// fix1MarkName names a row's record.
func fix1MarkName(marked bool) string {
	if marked {
		return "marked cloud_deleted"
	}
	return "not marked"
}

// refusedAlone fails t unless err is the refusal, kind internal, exit 1,
// and nothing else happened: nothing printed, no question asked or terminal
// written, no seam reached, the identity store not opened, no storage
// source resolved, the installer's key not opened, nothing sent to the
// federation, the storage provider not opened and nothing ensured, nothing
// read beyond the record, and the configuration directory, the record and
// the instance's directory among it, unchanged byte for byte.
func (r *fix1Rig) refusedAlone(t *testing.T, err error, out, errOut string, tty *m3b10cAnswers, reads []string, before map[string]string) {
	t.Helper()
	switch {
	case err == nil:
		t.Error("the command was not refused")
	case err.Error() != fix1Refusal:
		t.Errorf("the command was refused in other words\n got %q\nwant %q", printable(err.Error()), fix1Refusal)
	case kindOf(classified(err)) != kindInternal || exitCodeOf(err) != 1:
		t.Errorf("the refusal is kind %s, exit %d; want %s, exit 1", kindOf(classified(err)), exitCodeOf(err), kindInternal)
	}
	if out != "" || errOut != "" {
		t.Errorf("it printed %d bytes on stdout and %d on stderr; want none", len(out), len(errOut))
	}
	if n, shown := tty.bytesRead(), tty.shown(); n != 0 || shown != "" {
		t.Errorf("a question was asked: %d bytes of its answer read, %d bytes shown on the terminal", n, len(shown))
	}
	if seen := r.reached(); len(seen) != 0 {
		t.Errorf("it reached %q; want nothing", seen)
	}
	if calls := r.log.Calls(); len(calls) != 0 {
		t.Errorf("the identity store saw %+v; want nothing, not even a state's stat", calls)
	}
	if got := r.tokens.Resolutions(); len(got) != 0 {
		t.Errorf("it resolved %d storage sources: %v", len(got), got)
	}
	if got := r.keys.got(); len(got) != 0 {
		t.Errorf("the installer's key was opened %d times", len(got))
	}
	if reqs := r.fed.Requests(); len(reqs) != 0 {
		t.Errorf("the federation was sent %d requests", len(reqs))
	}
	if opens, ensures, gone, objects := r.cloud.state(); opens != 0 || ensures != 0 || gone || objects != 1 {
		t.Errorf("the storage provider was opened %d times and ensured %d, gone %t, holding %d objects; want none, none, there, one",
			opens, ensures, gone, objects)
	}
	for _, p := range reads {
		if p != r.recordPath() {
			rel, _ := filepath.Rel(r.dir.Path(), p)
			t.Errorf("it read %s, beyond the record", rel)
		}
	}
	sameTree(t, "the refused run", before, treeOf(t, r.dir.Path()))
}

// Each command that can create the bucket or the registry is refused on a
// record at deleting, marked cloud_deleted and not, in human and JSON, in a
// terminal whose answer is yes, under --yes, and, where it has one, under
// --plan and --confirm, with the writer on the certificate route: in the
// fix's words alone, before anything is opened, read beyond the record or
// asked (refusedAlone).
func TestM3b13Fix1RefusesARecordAtDeleting(t *testing.T) {
	for _, s := range fix1Subjects {
		for _, marked := range []bool{true, false} {
			for _, m := range m3b13bModes {
				for _, consent := range fix1Consents(s.plans) {
					t.Run(fmt.Sprintf("%s %s %s %s", s.name, fix1MarkName(marked), m.name, consent.name), func(t *testing.T) {
						r := newFix1Rig(t, config.RouteCertificate, marked)
						setInteractive(t, consent.terminal)
						tty := newM3b10cAnswers("y\n")
						env, out, errb := testEnvBoth(r.dir, m.mode)
						if consent.terminal {
							env.In = tty
						}
						before := treeOf(t, r.dir.Path())
						reads := observeConfigReads(t)
						err := s.run(r, env, tty, consent.flags)
						r.refusedAlone(t, err, out.String(), errb.String(), tty, reads(), before)
					})
				}
			}
		}
	}
}

// The same, under --yes in human mode, with the writer on the
// Google-made-key route, whose credentials.yaml is neither opened nor
// read.
func TestM3b13Fix1RefusesARecordAtDeletingOnTheGoogleMadeKeyRoute(t *testing.T) {
	for _, s := range fix1Subjects {
		for _, marked := range []bool{true, false} {
			t.Run(s.name+" "+fix1MarkName(marked), func(t *testing.T) {
				r := newFix1Rig(t, config.RouteGoogleMadeKey, marked)
				setInteractive(t, false)
				tty := newM3b10cAnswers("y\n")
				env, out, errb := testEnvBoth(r.dir, output.ModeHuman)
				before := treeOf(t, r.dir.Path())
				reads := observeConfigReads(t)
				err := s.run(r, env, tty, []string{"--yes"})
				r.refusedAlone(t, err, out.String(), errb.String(), tty, reads(), before)
			})
		}
	}
}

// Through the router, under --yes on a marked record, each refusal is the
// fix's words: in human mode on stderr, "farcast: " and the words, with
// nothing on stdout; in JSON one envelope on stdout, its message the words,
// its kind internal, its code 1, with nothing on stderr; exit 1 in both,
// with nothing resolved, opened or changed.
func TestM3b13Fix1RefusesThroughTheRouter(t *testing.T) {
	for _, s := range fix1Subjects {
		for _, m := range m3b13bModes {
			t.Run(s.name+" "+m.name, func(t *testing.T) {
				r := newFix1Rig(t, config.RouteCertificate, true)
				args := append(s.argv(t), "--yes")
				if m.mode == output.ModeJSON {
					args = append([]string{"-o", "json"}, args...)
				}
				before := treeOf(t, r.dir.Path())
				out, errOut, code := farcastIn(t, r.dir, args...)
				if code != 1 {
					t.Errorf("exit %d; want 1", code)
				}
				if m.mode == output.ModeHuman {
					if out != "" || errOut != "farcast: "+fix1Refusal+"\n" {
						t.Errorf("stdout of %d bytes, stderr %q; want nothing and the refusal", len(out), printable(errOut))
					}
				} else {
					var env struct {
						Error struct {
							Message string `json:"message"`
							Code    int    `json:"code"`
							Kind    string `json:"kind"`
						} `json:"error"`
					}
					if err := json.Unmarshal([]byte(out), &env); err != nil || errOut != "" {
						t.Fatalf("stdout is not one envelope, or stderr holds %d bytes", len(errOut))
					}
					if env.Error.Message != fix1Refusal || env.Error.Kind != kindInternal || env.Error.Code != 1 {
						t.Errorf("the envelope is %q, kind %s, code %d; want the refusal, internal, 1",
							printable(env.Error.Message), env.Error.Kind, env.Error.Code)
					}
				}
				if calls := r.log.Calls(); len(calls) != 0 {
					t.Errorf("the identity store saw %+v; want nothing", calls)
				}
				if got := r.tokens.Resolutions(); len(got) != 0 {
					t.Errorf("it resolved %d storage sources", len(got))
				}
				if opens, ensures, _, _ := r.cloud.state(); opens+ensures != 0 {
					t.Errorf("the storage provider was opened %d times and ensured %d", opens, ensures)
				}
				sameTree(t, "the refused run", before, treeOf(t, r.dir.Path()))
			})
		}
	}
}

// A read of the bucket is not refused at deleting, marked or not, so its
// data can still be copied out before the release is finished: storage
// cp's download and storage ls run as before, in human and JSON, as the
// instance's reader, with no question, nothing ensured and the record
// unchanged.
func TestM3b13Fix1ReadsStillRunAtDeleting(t *testing.T) {
	for _, marked := range []bool{true, false} {
		for _, m := range m3b13bModes {
			t.Run("storage cp's download "+fix1MarkName(marked)+" "+m.name, func(t *testing.T) {
				r := newFix1Rig(t, config.RouteCertificate, marked)
				setInteractive(t, false)
				env, _, _ := testEnvBoth(r.dir, m.mode)
				record, _ := os.ReadFile(r.recordPath())
				target := filepath.Join(t.TempDir(), "q3.csv")
				if err := withFlags(t, &storageCpCommand{}).Run(t.Context(), env, []string{"atlas:" + fix1Object, target}); err != nil {
					t.Fatalf("the download was refused: %s", printable(err.Error()))
				}
				if got, _ := os.ReadFile(target); string(got) != fix1Bytes {
					t.Errorf("the download wrote %d bytes; want the object's %d", len(got), len(fix1Bytes))
				}
				r.readAsTheReader(t, record)
			})
			t.Run("storage ls "+fix1MarkName(marked)+" "+m.name, func(t *testing.T) {
				r := newFix1Rig(t, config.RouteCertificate, marked)
				setInteractive(t, false)
				env, out, _ := testEnvBoth(r.dir, m.mode)
				record, _ := os.ReadFile(r.recordPath())
				if err := withFlags(t, &storageLsCommand{}).Run(t.Context(), env, []string{"atlas:"}); err != nil {
					t.Fatalf("storage ls was refused: %s", printable(err.Error()))
				}
				if !strings.Contains(out.String(), fix1Object) {
					t.Errorf("storage ls did not list the object (%d bytes on stdout)", out.Len())
				}
				r.readAsTheReader(t, record)
			})
		}
	}
}

// readAsTheReader fails t unless the run resolved one storage source, the
// reader's read, opened the provider once, ensured nothing, opened no
// role's keys for a write, left the object in place, and left the record
// as record.
func (r *fix1Rig) readAsTheReader(t *testing.T, record []byte) {
	t.Helper()
	if got := r.tokens.Resolutions(); len(got) != 1 || got[0].Kind != sourceStorageRead {
		t.Errorf("it resolved %v; want the reader's read alone", got)
	}
	if opens, ensures, gone, objects := r.cloud.state(); opens != 1 || ensures != 0 || gone || objects != 1 {
		t.Errorf("the storage provider was opened %d times and ensured %d, gone %t, holding %d objects; want once, none, there, one",
			opens, ensures, gone, objects)
	}
	for _, c := range r.log.Calls() {
		if c.Op == "OpenForWrite" {
			t.Errorf("it opened a role's keys for a write: %+v", c)
		}
	}
	if after, _ := os.ReadFile(r.recordPath()); string(after) != string(record) {
		t.Error("the record changed")
	}
}

// The backstops: openStorageWriter with a mint and ensureRegistryAs refuse
// a record at deleting, marked or not, in the fix's words, before anything
// is opened; openStorageWriter with no mint, release's bucket delete's
// open, is not refused, and ensureRegistryAs of the same record at running,
// in memory and on disk, opens its provider.
func TestM3b13Fix1BackstopsRefuseAtDeleting(t *testing.T) {
	for _, marked := range []bool{true, false} {
		t.Run(fix1MarkName(marked), func(t *testing.T) {
			r := newFix1Rig(t, config.RouteCertificate, marked)
			env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
			meta := r.record()
			before := treeOf(t, r.dir.Path())

			_, err := openStorageWriter(t.Context(), env, meta, writerConsent(consentYes, true), storage.Options{Mint: true})
			if err == nil || err.Error() != fix1Refusal {
				t.Errorf("openStorageWriter's mint was not refused in the fix's words (refused %t)", err != nil)
			}
			src, err := writerSource(r.dir, meta, writerConsent(consentYes, true))
			if err != nil {
				stepFailed(t, "writerSource", err)
			}
			_, err = ensureRegistryAs(t.Context(), env, "atlas", meta, src, r.opener())
			if err == nil || err.Error() != fix1Refusal {
				t.Errorf("ensureRegistryAs was not refused in the fix's words (refused %t)", err != nil)
			}
			if seen, got, calls := r.reached(), r.tokens.Resolutions(), r.log.Calls(); len(seen)+len(got)+len(calls) != 0 {
				t.Errorf("the backstops reached %q, resolved %d storage sources and opened the identity store %d times; want nothing",
					seen, len(got), len(calls))
			}
			if opens, ensures, _, _ := r.cloud.state(); opens+ensures != 0 {
				t.Errorf("the storage provider was opened %d times and ensured %d", opens, ensures)
			}
			sameTree(t, "the backstops", before, treeOf(t, r.dir.Path()))

			session, err := openStorageWriter(t.Context(), env, meta, writerConsent(consentYes, true), storage.Options{WithoutKeyring: true})
			if err != nil {
				t.Fatalf("openStorageWriter with no mint was refused: %s", printable(err.Error()))
			}
			if session.Bucket != meta.Storage.Bucket {
				t.Error("openStorageWriter with no mint opened another bucket")
			}
			if got := r.tokens.Resolutions(); len(got) != 1 || got[0].Kind != sourceWriter {
				t.Errorf("openStorageWriter with no mint resolved %v; want the writer's alone", got)
			}
			if opens, ensures, _, _ := r.cloud.state(); opens != 1 || ensures != 0 {
				t.Errorf("openStorageWriter with no mint opened the provider %d times and ensured %d; want once and none", opens, ensures)
			}
			running := *meta
			running.Status = config.InstanceRunning
			running.CloudDeleted = false
			// The record on disk at running too: since fix round 2
			// ensureRegistryAs checks the record on disk as well as the one
			// it is handed.
			r.edit(func(m *config.InstanceMetadata) { m.Status, m.CloudDeleted = config.InstanceRunning, false })
			if _, err := ensureRegistryAs(t.Context(), env, "atlas", &running, src, r.opener()); !errors.Is(err, errFix1Reached) {
				t.Errorf("ensureRegistryAs at running did not open its provider (refused %t)", err != nil)
			}
			if seen := r.reached(); !slices.Equal(seen, []string{"planck"}) {
				t.Errorf("ensureRegistryAs at running reached %q; want the provider once", seen)
			}
		})
	}
}

// D-1 replayed: a release deletes the cluster, the registry and the
// bucket, saves the cloud_deleted mark and stops at the erase, leaving
// this machine's keys and keyring whole; storage cp --yes of an upload and
// toolchain --yes are then refused, so neither the bucket nor the registry
// is created again; and the release run again finishes, with nothing left
// in the fakes: the cluster and the registry deleted once, the bucket gone
// and empty, nothing ensured since, and no record.
func TestM3b13Fix1ReplaysD1(t *testing.T) {
	setInteractive(t, false)
	r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
	cloud, provider := newFix1Cloud("atlas")
	stamp := time.Now().UTC().Truncate(time.Second)
	r.edit(func(m *config.InstanceMetadata) {
		m.Storage = &config.Storage{Bucket: "farcast-atlas-0d47ab1e", Location: "us-central1", Provider: provider, RecordedAt: stamp, CreatedAt: stamp}
	})
	mintKeyring(t, r.dir, "atlas")
	fix1Seed(t, r.dir, "atlas")
	tokens := recordStorageTokens(t)

	// 1. The release stops after the mark, at the erase.
	r.mu.Lock()
	r.eraseErr = &fs.PathError{Op: "unlinkat", Path: filepath.Join(r.dir.InstancePath("atlas"), "identity", "writer"), Err: fs.ErrPermission}
	r.mu.Unlock()
	if err := r.release(r.run(output.ModeHuman, ""), true, true); err == nil {
		t.Fatal("the first release finished; want it stopped at the erase")
	}
	if !r.marked() {
		t.Fatal("the record does not load at deleting, marked cloud_deleted")
	}
	if held, err := r.dir.InstanceKeyringExists("atlas"); err != nil || !held {
		t.Fatal("the keyring is not here after the stopped release")
	}
	if _, ensures, gone, objects := cloud.state(); ensures != 0 || !gone || objects != 0 {
		t.Fatalf("after the first release the bucket was ensured %d times, gone %t, holding %d objects; want none, gone, none", ensures, gone, objects)
	}
	resolved := len(tokens.Resolutions())

	// 2. An upload is refused; the bucket is not created again.
	up := r.run(output.ModeHuman, "")
	src := m3b10cLocal(t, "backup.tar", []byte("nightly backup\n"))
	err := withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), up.env, []string{src, "atlas:app/backup.tar"})
	if err == nil || err.Error() != fix1Refusal {
		t.Errorf("storage cp --yes on the marked record was not refused in the fix's words (refused %t)", err != nil)
	}
	if got := len(tokens.Resolutions()); got != resolved {
		t.Errorf("the upload resolved %d storage sources", got-resolved)
	}

	// 3. toolchain is refused; the registry is not created again.
	tc := r.run(output.ModeHuman, "")
	c := withFlags(t, &toolchainCommand{}, append(slices.Clone(m3b9cImages), "--yes")...)
	c.newBuilder = func(func(string)) mirroringBuilder { return &fakeMirror{} }
	c.openProvider = r.opener()
	err = c.Run(t.Context(), tc.env, []string{"atlas"})
	if err == nil || err.Error() != fix1Refusal {
		t.Errorf("toolchain --yes on the marked record was not refused in the fix's words (refused %t)", err != nil)
	}

	// 4. The finish.
	r.mu.Lock()
	r.eraseErr = nil
	r.mu.Unlock()
	if err := r.release(r.run(output.ModeHuman, ""), true, false); err != nil {
		t.Fatalf("the finish: %s", printable(err.Error()))
	}
	if exists, _ := r.dir.InstanceExists("atlas"); exists {
		t.Error("the instance's directory is still there after the finish")
	}
	if _, ensures, gone, objects := cloud.state(); ensures != 0 || !gone || objects != 0 {
		t.Errorf("after the finish the bucket was ensured %d times, gone %t, holding %d objects; want none, gone, none: "+
			"a bucket created again after the mark is left billing with no record", ensures, gone, objects)
	}
	if len(r.fp.ensured) != 0 || len(r.fp.regDeleted) != 1 || r.fp.deleteCalls != 1 {
		t.Errorf("the registry was ensured %d times and deleted %d, the cluster deleted %d; want none, once, once: "+
			"a registry created again after the mark is left billing with no record", len(r.fp.ensured), len(r.fp.regDeleted), r.fp.deleteCalls)
	}
}
