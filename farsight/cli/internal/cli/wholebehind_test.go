//go:build unix

package cli

import (
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/planck"
)

// What the parts after the cluster find behind a planRig, whose tests are of
// an install's pending entry, its hand-off and its cluster: 'install --plan'
// is of the whole FarCast, and '--confirm' makes it.

// behind puts a wholeRig's machine, cluster and buckets behind r, whose
// provider stays its own: it keeps no list of the registry's readers, so
// nobody is refused an image. The cluster starts when one is first made or
// taken, for by then r has its roles.
func (r *planRig) behind(t *testing.T) {
	t.Helper()
	w := &wholeRig{
		planRig: r, t: t, carried: newFakeCarried(), dial: connectedDial(), refuse: map[string]error{},
		clock: time.Now().UTC().Truncate(time.Second), accounts: map[string]string{},
		held: held{clusters: map[planck.ClusterRef]string{}, registries: map[planck.RegistryRef]rigRegistry{}, images: map[string]string{}, buckets: map[string]map[string][]string{}, written: map[string]string{}},
	}
	w.seams(t)
	setFor(t, &routerNow, func() time.Time { return time.Time{} }) // as barePlanRig's
	setFor(t, &newBuilderDefault, func(func(string)) imageBuilder { return &fakeBuilder{resolveFn: notFoundForTags} })
	w.answers(t, "restart-sealed")
	r.disk = func(t *testing.T) {
		disk := newDataCloud("atlas")
		datasphere.Register(r.prov+"-storage", func(c datasphere.Config) (datasphere.Provider, error) {
			return rigStorage{dataCloud: disk, rig: w, src: c.Tokens}, nil
		})
		t.Cleanup(storage.AddProviderForTest(r.prov, r.prov+"-storage"))
	}
	r.disk(t)
	var started sync.Once
	r.fp.endpoint = func() string {
		started.Do(func() {
			if r.e.p == nil { // drawn by install itself
				r.e = recordedEntry(t, r.dir)
			}
			w.start(t)
		})
		if _, err := os.Stat(r.dir.InstancePath("atlas")); err != nil {
			return w.server.Endpoint() // released meanwhile
		}
		if err := r.dir.SaveClusterCA("atlas", w.server.CAPEM()); err != nil {
			t.Error("the cluster's CA could not be stored")
		}
		return w.server.Endpoint()
	}
}

// terminalRig is a machine at a terminal, with no pending install and with
// what the parts of a whole FarCast need behind it, whose setups settle at
// once. provider, when it is not nil, registers what stands for the
// provider's cluster API in the place of planRig's, around r.fp.
func terminalRig(t *testing.T, provider func(r *planRig) string) *planRig {
	t.Helper()
	r := barePlanRig(t)
	if provider != nil {
		r.prov = provider(r)
	}
	r.behind(t)
	setInteractive(t, true)
	endSettle(t)
	return r
}

// withParts gives c, for a test that runs it without the router, the
// commands of a FarCast's parts as the rig's machine has them.
func withParts(t *testing.T, c *installCommand) *installCommand {
	t.Helper()
	parts := installOf(t).wholeCommands()
	c.connect, c.readerGrant, c.kernel, c.storage = parts.connect, parts.reader, parts.kernel, parts.storage
	return c
}

// recordedEntry is the entry that atlas's record was handed off from, as far
// as the record keeps it.
func recordedEntry(t *testing.T, dir config.Dir) m3b14cEntry {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Error("the record could not be loaded")
		return m3b14cEntry{}
	}
	id := meta.Identity
	return entryOf(t, &config.Pending{Project: meta.Project, ProjectNumber: id.ProjectNumber,
		Draw: config.PendingDraw{Pool: id.Pool, ReaderAccount: id.ReaderAccount, WriterAccount: id.WriterAccount, NodeAccount: id.NodeAccount}})
}

// unplanned is what of e's values the plan of a whole FarCast may not name:
// all but the reader's account, which it grants to.
func unplanned(e m3b14cEntry) []string {
	return slices.DeleteFunc(m3b14cValues(e), func(v string) bool {
		return v == e.readerEmail || e.p != nil && v == e.p.Draw.ReaderAccount
	})
}

// installOf is install as the rig's machine has it, for a test that runs it
// without the router.
func installOf(t *testing.T) *installCommand {
	t.Helper()
	c, ok := routerRegistry().byName["install"].(*installCommand)
	if !ok {
		t.Fatal("the registry has no install")
	}
	return c
}
