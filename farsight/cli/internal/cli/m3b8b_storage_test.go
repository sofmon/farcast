package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
)

// m3b8bStorage is storage deploy on the storage rig with its two seams
// logged on log: the plan's reader and the writer, each with its consent.
func m3b8bStorage(t *testing.T, r *storageRig, log *m3b8bLog, flags ...string) *storageDeployCommand {
	t.Helper()
	c := r.cmd(t, flags...)
	newCluster, newReader := c.deployer.newCluster, c.newPlanReader
	c.deployer.newCluster = func(ref clusterRef) (clusterApplier, error) {
		log.opened(ref)
		return newCluster(ref)
	}
	c.newPlanReader = func(ref clusterRef) (keyholderDeployReader, error) {
		log.opened(ref)
		return newReader(ref)
	}
	return c
}

// ADR 0024 M3b.8, decision 5: storage deploy's plan, then its questions,
// then the writer: refused with no terminal before anything is opened; in a
// terminal read as the granted reader, asked, and the writer opened only
// after the yes, its pin compared with the plan's and written once as the
// plan decided, a pin moved meanwhile refused in an interactive run's words;
// with no reader route asked from a summary of the record before anything
// is opened, read as the writer after the yes, and --grant-bucket's question
// asked from the writer's plan; and under --yes refused before the writer
// opens where the record's writer may not make the plan's Google calls.
func TestM3b8bStorageDeployAsksBeforeTheWriter(t *testing.T) {
	t.Run("no terminal", func(t *testing.T) {
		r := newStorageRig(t, nil)
		log := &m3b8bLog{}
		env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
		err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName})
		f := keyholderCost(&config.InstanceMetadata{}, floorFull(&config.InstanceMetadata{}))
		if want := fmt.Sprintf(msgKeyholderCostYes, amount(f.Standing[0].MonthCents), f.Standing[0].Replicas); err == nil || err.Error() != want {
			t.Fatalf("storage deploy with no terminal = %v; want %q", err, want)
		}
		if got := log.Events(); len(got) != 0 || r.opened != 0 || len(r.ps.openedBy()) != 0 {
			t.Errorf("before refusing it reached %q, opened the provider %d times and the pin as %q", got, r.opened, r.ps.openedBy())
		}
	})
	for _, answer := range []string{"n", "y"} {
		t.Run("granted, answered "+answer, func(t *testing.T) {
			r := newStorageRig(t, nil)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, answer)
			if err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("storage deploy answered %s: %v\n%s", answer, err, errb)
			}
			want := []string{"reader", "asked"}
			if answer == "y" {
				want = append(want, m3b8bWriter)
			}
			if got := log.Events(); !slices.Equal(got, want) {
				t.Errorf("storage deploy answered %s reached %q; want %q", answer, got, want)
			}
			if answer == "n" {
				r.wroteNothing(t)
			} else if len(r.fc.applied) != 2 || !r.ps.exists {
				t.Errorf("storage deploy answered y applied %d streams, and wrote the pin %v", len(r.fc.applied), r.ps.exists)
			}
		})
	}
	t.Run("the pin moved before the yes", func(t *testing.T) {
		r := newStorageRig(t, nil)
		log := &m3b8bLog{}
		env, _, _ := m3b8bAsk(t, r.dir, log, "y")
		env.In.(*m3b8bAnswers).onAnswer = func(int) { r.ps.set(dskeyholder.Pin{}.Marshal()) }
		err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName})
		want := strings.TrimSuffix(msgPinChanged, msgPlanAgain) + msgAskAgain
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindPlanChanged {
			t.Fatalf("storage deploy whose pin moved before the yes = %v (kind %s); want %q", err, kindOf(classified(err)), want)
		}
		r.wroteNothing(t)
	})
	t.Run("a reader not verified", func(t *testing.T) {
		r := newStorageRig(t, func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} })
		log := &m3b8bLog{}
		env, _, _ := m3b8bAsk(t, r.dir, log, "y")
		err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName})
		want := fmt.Sprintf(msgAskNeedsReader, "storage deploy", writeName, "not granted", "run 'farcast reader grant atlas'", ", or run it with --yes")
		if err == nil || err.Error() != want {
			t.Fatalf("storage deploy with a reader not verified = %v; want %q", err, want)
		}
		if got := log.Events(); len(got) != 0 || r.opened != 0 {
			t.Errorf("before refusing it reached %q and opened the provider %d times", got, r.opened)
		}
	})
	for _, answer := range []string{"n", "y"} {
		t.Run("no reader route, answered "+answer, func(t *testing.T) {
			r := newStorageRig(t, nil)
			m3b8bNoReaderRoute(t, r.dir, writeName)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, answer)
			openedAtTheQuestion := -1
			env.In.(*m3b8bAnswers).onAnswer = func(int) { openedAtTheQuestion = r.opened + len(r.ps.openedBy()) }
			if err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("storage deploy answered %s: %v\n%s", answer, err, errb)
			}
			want := []string{"asked"}
			if answer == "y" {
				want = append(want, m3b8bWriter)
			}
			if got := log.Events(); !slices.Equal(got, want) {
				t.Errorf("storage deploy answered %s reached %q; want %q", answer, got, want)
			}
			if openedAtTheQuestion != 0 {
				t.Errorf("the provider or the pin was opened %d times before the question", openedAtTheQuestion)
			}
			if s := errb.String(); !strings.Contains(s, fmt.Sprintf(msgNoReaderRoute, writeName)) || !strings.Contains(s, "the writer: google_made_key") ||
				strings.Count(s, msgPublicNotLooked) != 1 || strings.Index(s, msgPublicNotLooked) > strings.Index(s, "[y/N]") {
				t.Errorf("the summary was not said before the question:\n%s", s)
			}
			if answer == "n" {
				r.wroteNothing(t)
			} else if len(r.fc.applied) != 2 || !r.ps.exists {
				t.Errorf("storage deploy answered y applied %d streams, and wrote the pin %v", len(r.fc.applied), r.ps.exists)
			}
		})
	}
	// Fix round 5 (W5-2, the storage half): the pin is as it was too, there
	// or not and its value.
	t.Run("no reader route, --grant-bucket declined after the writer's plan", func(t *testing.T) {
		r := newStorageRig(t, nil)
		m3b8bNoReaderRoute(t, r.dir, writeName)
		pinned, pin := r.ps.exists, r.ps.value
		log := &m3b8bLog{}
		env, _, errb := m3b8bAsk(t, r.dir, log, "y", "n")
		if err := m3b8bStorage(t, r, log, "--grant-bucket").Run(t.Context(), env, []string{writeName}); err != nil {
			t.Fatalf("storage deploy --grant-bucket, its grant declined: %v\n%s", err, errb)
		}
		if got := log.Events(); !slices.Equal(got, []string{"asked", m3b8bWriter, "asked"}) {
			t.Errorf("it reached %q; want the cost asked, then the writer, then the grant asked", got)
		}
		if !strings.Contains(errb.String(), "Grant roles/storage.objectAdmin") {
			t.Errorf("the grant's question was not asked:\n%s", errb)
		}
		r.wroteNothing(t)
		if r.ps.exists != pinned || r.ps.value != pin {
			t.Errorf("the pin was there %t before the run and %t after it, its value changed %t; want it as it was, the grant being declined",
				pinned, r.ps.exists, r.ps.value != pin)
		}
	})
	t.Run("--yes, a writer that may not call Google", func(t *testing.T) {
		r := newStorageRig(t, nil)
		m3b8bWriterOn(t, r.dir, writeName, config.RouteUploadedKey)
		log := &m3b8bLog{}
		env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
		err := m3b8bStorage(t, r, log, "--yes").Run(t.Context(), env, []string{writeName})
		if err == nil || err.Error() != fmt.Sprintf(msgGoogleUploadedKey, writeName) {
			t.Fatalf("storage deploy --yes on the uploaded-key writer route = %v; want googleAPIRefused's words", err)
		}
		if got := log.Events(); len(got) != 0 || r.opened != 0 {
			t.Errorf("before refusing it reached %q and opened the provider %d times", got, r.opened)
		}
	})
	// Fix round 1 (review C1): on the summary path the yes to the cost is no
	// consent to replacing another farcast version's image. The writer's
	// plan refuses it, version_skew, with nothing written; --embedded
	// replaces it.
	for _, embedded := range []bool{false, true} {
		t.Run(fmt.Sprintf("no reader route, another version's image, --embedded=%v", embedded), func(t *testing.T) {
			r := newStorageRig(t, m3b8t1fOtherVersion("datasphered"))
			m3b8bNoReaderRoute(t, r.dir, writeName)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "y")
			c := m3b8bStorage(t, r, log)
			c.deployer.embedded = embedded
			err := c.Run(t.Context(), env, []string{writeName})
			if got := log.Events(); !slices.Equal(got, []string{"asked", m3b8bWriter}) {
				t.Errorf("storage deploy reached %q; want the cost asked, then the writer", got)
			}
			if !embedded {
				if kindOf(err) != kindVersionSkew || !strings.Contains(err.Error(), "Pass --embedded to replace it.") {
					t.Fatalf("storage deploy on the summary path over another version's image = %v (kind %s); want version_skew\n%s", err, kindOf(err), errb)
				}
				r.wroteNothing(t)
				return
			}
			if err != nil {
				t.Fatalf("storage deploy --embedded on the summary path: %v\n%s", err, errb)
			}
			after, err := r.dir.LoadInstanceMetadata(writeName)
			if err != nil {
				t.Fatal(err)
			}
			if img := after.SystemImages["datasphered"]; len(r.fb.embedded) != 1 || img.Origin != config.OriginEmbedded || img.Farcast != testVersion || len(r.fc.applied) != 2 {
				t.Errorf("--embedded pushed %d, applied %d and recorded %+v; want the carried image deployed", len(r.fb.embedded), len(r.fc.applied), img)
			}
		})
	}
	// Fix round 1 (review F1, T-2): a source build's own question follows the
	// cost's on both paths, asked from the plan: on the summary path after
	// the writer opened and read it (remainingQuestions), and with a granted
	// reader from the reader's plan, before the writer (consented). A no to
	// it is refused, with nothing written.
	for _, summary := range []bool{true, false} {
		t.Run(m3b8t1fPaths(summary)+", a source build declined", func(t *testing.T) {
			r := newStorageRig(t, nil)
			want := []string{"reader", "asked", "asked"}
			if summary {
				m3b8bNoReaderRoute(t, r.dir, writeName)
				want = []string{"asked", m3b8bWriter, "asked"}
			}
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "y", "n")
			c := m3b8bStorage(t, r, log)
			m3b8t1fFromSource(&c.deployer)
			err := c.Run(t.Context(), env, []string{writeName})
			if err == nil || err.Error() != m3b8t1fSourceDeclined("datasphered") {
				t.Fatalf("storage deploy whose build was declined = %v; want %q\n%s", err, m3b8t1fSourceDeclined("datasphered"), errb)
			}
			if got := log.Events(); !slices.Equal(got, want) {
				t.Errorf("storage deploy reached %q; want %q", got, want)
			}
			said := errb.String()
			if cost, build := strings.Index(said, "Deploy it? [y/N]"), strings.Index(said, "Build and push it now? [y/N]"); cost < 0 || build < cost {
				t.Errorf("the cost and then the build were not asked:\n%s", said)
			}
			r.wroteNothing(t)
			if r.ps.exists {
				t.Error("it wrote the pin")
			}
		})
	}
	// Fix round 1 (review F3): with a granted reader the deploy writes as
	// --confirm does. Its pin is written once, at the version the plan read,
	// after one read as the writer (checkPlannedPin, then pinOnce); a pin
	// another writer moves between that read and the write is plan_changed,
	// in an interactive run's words, after what was written, and no
	// keyholder is deployed; a record the mint changed is plan_changed in
	// those words too, with nothing after the mint written.
	t.Run("granted, answered y: the plan's pin written once", func(t *testing.T) {
		r := newStorageRig(t, nil)
		r.ps.set(dskeyholder.Pin{}.Marshal())
		keys, err := keyringOf(&Env{ConfigDir: r.dir}, writeName)
		if err != nil {
			t.Fatal(err)
		}
		log := &m3b8bLog{}
		env, _, errb := m3b8bAsk(t, r.dir, log, "y")
		c := m3b8bStorage(t, r, log)
		open := c.newPinStore
		reads, writes := 0, []string{}
		c.newPinStore = func(ref clusterRef) (pinStore, error) {
			ps, err := open(ref)
			if err != nil {
				return nil, err
			}
			return m3b8t1fCountedPins{pinStore: ps, reads: &reads, writes: &writes}, nil
		}
		if err := c.Run(t.Context(), env, []string{writeName}); err != nil {
			t.Fatalf("storage deploy answered y: %v\n%s", err, errb)
		}
		if reads != 1 || !slices.Equal(writes, []string{"1"}) || !r.ps.pin(t).Equal(pinFor(keys)) {
			t.Errorf("the writer read the pin %d times and wrote it at %q, leaving %s; want one read, then one write at the plan's version 1 of this keyring's pin",
				reads, writes, r.ps.value)
		}
	})
	t.Run("granted, the pin moved after the writer read it", func(t *testing.T) {
		r := newStorageRig(t, nil)
		other := dskeyholder.Pin{}.Marshal()
		r.ps.onWrite = func() { r.ps.set(other) }
		log := &m3b8bLog{}
		env, _, errb := m3b8bAsk(t, r.dir, log, "y")
		err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName})
		head := strings.TrimSuffix(msgPinChanged, msgPlanAgain)
		if err == nil || kindOf(classified(err)) != kindPlanChanged || !strings.HasPrefix(err.Error(), head) ||
			!strings.HasSuffix(err.Error(), ", and nothing else was written; "+msgAskAgain) {
			t.Fatalf("storage deploy whose pin moved before its write = %v (kind %s); want plan_changed, %q…, what was written, then %q\n%s",
				err, kindOf(classified(err)), head, msgAskAgain, errb)
		}
		if r.ps.value != other {
			t.Errorf("the pin is %s; want the other writer's", r.ps.value)
		}
		r.accountOnly(t)
	})
	t.Run("granted, the record changed during the mint", func(t *testing.T) {
		r := newStorageRig(t, func(m *config.InstanceMetadata) { m.Storage = nil })
		r.mintsBucket(func(m *config.InstanceMetadata) { m.Keyholder.Replicas = 3 })
		log := &m3b8bLog{}
		env, _, errb := m3b8bAsk(t, r.dir, log, "y")
		err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName})
		want := fmt.Sprintf(msgStorageRecordChanged, writeName, "keyholder") + "; " + msgAskAgain
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindPlanChanged {
			t.Fatalf("storage deploy whose record the mint changed = %v (kind %s);\nwant %q\n%s", err, kindOf(classified(err)), want, errb)
		}
		if r.minted != 1 || len(r.fp.ensured)+len(r.fb.embedded)+len(r.fb.built)+len(r.fc.applied) != 0 || r.ps.exists {
			t.Errorf("minted %d times, then ensured %d, pushed %d, built %d, applied %d, and wrote the pin %v; want the mint alone",
				r.minted, len(r.fp.ensured), len(r.fb.embedded), len(r.fb.built), len(r.fc.applied), r.ps.exists)
		}
	})
	// Fix round 1 (P11): what changed after the plan is refused in the words
	// of who was shown the plan: plan_changed, to review it again, where the
	// reader's plan was shown; internal, the message alone, on the summary
	// path, whose plan the writer made after the yes and showed no one. Here
	// the keyholder's ServiceAccount, replaced after its apply (2b), and a
	// registry the ensure answers other than the plan's.
	for _, summary := range []bool{false, true} {
		t.Run(m3b8t1fPaths(summary)+", the ServiceAccount replaced after its apply", func(t *testing.T) {
			r := newStorageRig(t, nil)
			if summary {
				m3b8bNoReaderRoute(t, r.dir, writeName)
			}
			r.fc.onApply = func() {
				r.accounts[dsdeploy.DefaultName] = replacedKeyholderUID
				r.fc.onApply = nil
			}
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "y")
			err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName})
			want, kind := fmt.Sprintf(msgServiceAccountReplaced, tcdeploy.DefaultNamespace, dsdeploy.DefaultName, replacedKeyholderUID, fixtureKeyholderUID)+
				"the keyholder's ServiceAccount farcast-system/datasphered was applied, and nothing else was written", kindInternal
			if !summary {
				want, kind = want+"; "+msgAskAgain, kindPlanChanged
			}
			if err == nil || err.Error() != want || kindOf(classified(err)) != kind {
				t.Fatalf("storage deploy over a replaced account = %v (kind %s);\nwant %q, %s\n%s", err, kindOf(classified(err)), want, kind, errb)
			}
			r.accountOnly(t)
		})
		t.Run(m3b8t1fPaths(summary)+", the registry moved", func(t *testing.T) {
			r := newStorageRig(t, nil)
			if summary {
				m3b8bNoReaderRoute(t, r.dir, writeName)
			}
			meta, err := r.dir.LoadInstanceMetadata(writeName)
			if err != nil {
				t.Fatal(err)
			}
			planned := registryPrefix(meta)
			r.fp.registry = m3b8t1fMoved
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "y")
			err = m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName})
			want, kind := fmt.Sprintf(msgRegistryMoved, writeName, m3b8t1fMoved.Prefix, planned)+
				"; the keyholder's ServiceAccount farcast-system/datasphered was applied, and nothing else was written", kindInternal
			if !summary {
				want, kind = want+"; "+msgAskAgain, kindPlanChanged
			}
			if err == nil || err.Error() != want || kindOf(classified(err)) != kind {
				t.Fatalf("storage deploy over a moved registry = %v (kind %s);\nwant %q, %s\n%s", err, kindOf(classified(err)), want, kind, errb)
			}
			r.accountOnly(t)
		})
	}
	// Fix round 2 (TS-1), inverted by ADR 0024 M3b.9 (decision 4, ending
	// departure 7): on a record that names no registry an interactive run
	// ensures nothing before the question, on the granted path and the
	// summary path alike: its plan creates the registry after the yes, so
	// it ensures it once in all, the realize step's, and deploys.
	for _, summary := range []bool{false, true} {
		t.Run(m3b8t1fPaths(summary)+", no registry recorded", func(t *testing.T) {
			r := newStorageRig(t, nil)
			m3b8t1gNoRegistry(t, r.dir, writeName)
			want := []string{"reader", "asked", m3b8bWriter}
			if summary {
				m3b8bNoReaderRoute(t, r.dir, writeName)
				want = []string{"asked", m3b8bWriter}
			}
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "y")
			ensured := -1
			env.In.(*m3b8bAnswers).onAnswer = func(int) { ensured = len(r.fp.ensured) }
			if err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("storage deploy on a record with no registry: %s\n%s", printable(err.Error()), printable(errb.String()))
			}
			if got := log.Events(); !slices.Equal(got, want) {
				t.Errorf("storage deploy on a record with no registry reached %q; want %q", got, want)
			}
			if ensured != 0 || len(r.fp.ensured) != 1 || len(r.fc.applied) != 2 {
				t.Errorf("it ensured %d registries at the question and %d in all, and applied %d streams; want none, 1 (the realize step's), and a deploy",
					ensured, len(r.fp.ensured), len(r.fc.applied))
			}
		})
	}
	// Fix round 2 (Q5): with no reader route a writer whose key this
	// machine does not hold is refused before the summary and the question,
	// by a stat of credentials.yaml (writerReadyHere), in the writer's own
	// missing-file words, without "; nothing was sent": nothing is said,
	// asked, read or opened, the provider and the pin included.
	t.Run("no reader route, no installer key here", func(t *testing.T) {
		r := newStorageRig(t, nil)
		m3b8bNoReaderRoute(t, r.dir, writeName)
		m3b8t1gNoInstallerKey(t, r.dir, writeName)
		reads := observeConfigReads(t)
		log := &m3b8bLog{}
		env, _, errb := m3b8bAsk(t, r.dir, log, "y")
		err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName})
		if why := m3b8t1gKeyMissing(err, writeName); why != "" {
			t.Errorf("storage deploy with no installer key here = %s", why)
		}
		m3b8t1gRefusedFirst(t, "storage deploy", r.dir, writeName, log, errb.String(), reads())
		if r.opened != 0 || len(r.ps.openedBy()) != 0 {
			t.Errorf("before refusing it opened the provider %d times and the pin as %q", r.opened, r.ps.openedBy())
		}
		r.wroteNothing(t)
	})
	// Fix round 2 (Q2): with no reader route a first deploy's summary says
	// what plan says it mints from this machine's files, in plan's order:
	// the bucket it creates, the keyholder's leaf and, where this machine
	// holds no keys.yaml (a stat), the instance's keyring; with keys.yaml
	// here, no keyring. Each line is the one the reader's plan of the same
	// record renders.
	for _, here := range []bool{false, true} {
		t.Run(fmt.Sprintf("no reader route, a first deploy, keys.yaml here %v", here), func(t *testing.T) {
			r := newStorageRig(t, func(m *config.InstanceMetadata) { m.Storage = nil })
			if !here {
				if err := os.Remove(r.dir.InstanceKeyringPath(writeName)); err != nil {
					t.Fatal("the fixture's keys.yaml could not be removed")
				}
			}
			var planned []string
			for _, f := range decodedBound(t, r.plan(t)).Facts {
				switch f := f.(type) {
				case plan.CloudFact:
					if f.Action == plan.CloudCreateBucket {
						planned = append(planned, factLines(f, nil, "", writeName)...)
					}
				case plan.MintFact, plan.RestartFact:
					planned = append(planned, factLines(f, nil, "", writeName)...)
				}
			}
			keyring := "mint " + plan.MintKeyring + ": " + writeName
			if slices.Contains(planned, keyring) == here {
				t.Fatalf("guard: the reader's plan, keys.yaml here %v, mints %q", here, planned)
			}
			m3b8bNoReaderRoute(t, r.dir, writeName)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "n")
			if err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("storage deploy, a first deploy declined: %s\n%s", printable(err.Error()), printable(errb.String()))
			}
			said := errb.String()
			q := strings.Index(said, "Deploy it? [y/N]")
			if q < 0 {
				t.Fatalf("the cost was not asked:\n%s", printable(said))
			}
			var summary []string
			for _, line := range strings.Split(said[:q], "\n") {
				if strings.HasPrefix(line, "cloud ") || strings.HasPrefix(line, "mint ") || strings.HasPrefix(line, "restart ") {
					summary = append(summary, line)
				}
			}
			if !slices.Equal(summary, planned) {
				t.Errorf("the summary says, before its question,\n%q\nwant the plan's lines, in its order,\n%q", summary, planned)
			}
			if got := log.Events(); !slices.Equal(got, []string{"asked"}) {
				t.Errorf("it reached %q; want the question alone", got)
			}
		})
	}
}

// ADR 0024 M3b.8 (fix round 5, W5, F-R5-3): storage deploy reads its
// record again once the bucket is minted (sameRecord, recordNamed), after
// the writer opened, read the cluster and created the bucket, so the
// record's own refusals of its identity say nothing of what was sent. In a
// terminal answered y on the granted path, a record whose identity the mint
// cleared is refused "instance %q's record names no identity route; a
// farcast before M3b.7 wrote it, and that is not supported"
// (msgNoIdentityRoute), and one whose identity the mint made one farcast
// refuses, naming the writer twice, "instance %q's record of its identity is
// refused (<config's words>)" (msgIdentityRefused), each credential_missing
// and neither with "nothing was sent": the reader read, the question was
// asked, the writer opened with the answer, the bucket was minted once, and
// nothing after it was ensured, pushed, built or applied, and no pin was
// written.
func TestM3b8bStorageDeploysIdentityRefusalAfterTheMintSaysNothingOfWhatWasSent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(m *config.InstanceMetadata)
		// want is the refusal, from config's refusal of the record the mint
		// left, if any.
		want func(refused error) string
	}{
		{"its identity cleared", func(m *config.InstanceMetadata) { m.Identity = nil }, func(error) string {
			return fmt.Sprintf("instance %q's record names no identity route; a farcast before M3b.7 wrote it, and that is not supported", writeName)
		}},
		{"its identity naming the writer twice", func(m *config.InstanceMetadata) {
			m.Identity.Roles = append(m.Identity.Roles, config.DeviceRole{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey})
		}, func(refused error) string {
			return fmt.Sprintf("instance %q's record of its identity is refused (%v)", writeName, refused)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newStorageRig(t, func(m *config.InstanceMetadata) { m.Storage = nil })
			r.mintsBucket(tc.change)
			log := &m3b8bLog{}
			env, _, _ := m3b8bAsk(t, r.dir, log, "y")
			err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName})
			_, refused := config.CheckedIdentity(m3b8dMeta(t, r.dir))
			if refused == nil {
				t.Fatalf("guard: the record the mint left, %s, is not refused", tc.name)
			}
			if want := tc.want(refused); err == nil || err.Error() != want || kindOf(classified(err)) != kindCredentialMissing {
				t.Errorf("storage deploy whose record the mint left with %s = %s;\nwant %q, credential_missing", tc.name, m3b8dSaid(r.dir, err), want)
			}
			if err != nil && strings.Contains(err.Error(), "nothing was sent") {
				t.Errorf("storage deploy's refusal of the record the mint left with %s says nothing was sent, after the bucket was minted", tc.name)
			}
			if got := log.Events(); !slices.Equal(got, []string{"reader", "asked", m3b8bWriter}) {
				t.Errorf("storage deploy reached %q; want the reader, the question, then the writer", got)
			}
			if r.minted != 1 || len(r.fp.ensured)+len(r.fb.embedded)+len(r.fb.built)+len(r.fc.applied) != 0 || r.ps.exists {
				t.Errorf("minted %d times, then ensured %d, pushed %d, built %d, applied %d, and wrote the pin %v; want the mint alone",
					r.minted, len(r.fp.ensured), len(r.fb.embedded), len(r.fb.built), len(r.fc.applied), r.ps.exists)
			}
		})
	}
}

// Fix round 1 (review F5, T-5): withWritten puts what was written before
// the tail a plan_changed refusal ends with, --confirm's (msgPlanAgain) or
// an interactive run's (msgAskAgain), and at the end of any other refusal,
// keeping the refusal's kind and chain.
func TestM3b8bWithWrittenPutsTheClauseBeforeTheTail(t *testing.T) {
	const clause = "the bucket and the keyring were ensured, and nothing else was written"
	for _, tc := range []struct {
		name, msg, want string
	}{
		{"--confirm's tail", "the pin moved; " + msgPlanAgain, "the pin moved; " + clause + "; " + msgPlanAgain},
		{"an interactive run's tail", "the pin moved; " + msgAskAgain, "the pin moved; " + clause + "; " + msgAskAgain},
		{"no tail", "the pin moved", "the pin moved; " + clause},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := withKind(kindPlanChanged, errors.New(tc.msg))
			got := withWritten(err, clause)
			if got.Error() != tc.want || kindOf(classified(got)) != kindPlanChanged || !errors.Is(got, err) {
				t.Errorf("withWritten = %q (kind %s, its chain kept %v); want %q, plan_changed, the chain kept",
					got, kindOf(classified(got)), errors.Is(got, err), tc.want)
			}
		})
	}
}

// ADR 0024 M3b.8 (fix round 3, U5): a first storage deploy (no bucket
// recorded) whose keys.yaml cannot be stat'ed for another reason than its
// absence, its instance's datasphere directory unsearchable, is refused in
// fixed words naming the instance and datasphere/keys.yaml relative to it,
// with the system's error alone, kind internal: never os.Stat's text, which
// quotes the absolute path and with it this machine's home directory. On the
// summary path in a terminal it is refused before its summary and its
// question, with nothing opened; under --plan, where the reader read the pin
// and farcast-system first, the same; neither writes anything.
func TestM3b8bStorageDeployKeyringStatQuotesNoPath(t *testing.T) {
	t.Run("no reader route, in a terminal", func(t *testing.T) {
		r := newStorageRig(t, func(m *config.InstanceMetadata) { m.Storage = nil })
		m3b8bNoReaderRoute(t, r.dir, writeName)
		m3b8t1hUnsearchable(t, r.dir, writeName)
		log := &m3b8bLog{}
		env, _, errb := m3b8bAsk(t, r.dir, log, "y")
		err := m3b8bStorage(t, r, log).Run(t.Context(), env, []string{writeName})
		m3b8t1hKeyringUnchecked(t, "storage deploy", r.dir, err, writeName)
		if got := log.Events(); len(got) != 0 || strings.Contains(errb.String(), "[y/N]") || r.opened != 0 {
			t.Errorf("before refusing it reached %q, opened the provider %d times, or asked", got, r.opened)
		}
		r.wroteNothing(t)
	})
	t.Run("--plan", func(t *testing.T) {
		r := newStorageRig(t, func(m *config.InstanceMetadata) { m.Storage = nil })
		m3b8t1hUnsearchable(t, r.dir, writeName)
		_, _, err := r.run(t, "--plan")
		m3b8t1hKeyringUnchecked(t, "storage deploy --plan", r.dir, err, writeName)
		if r.writers != 0 {
			t.Errorf("storage deploy --plan opened the writer %d times", r.writers)
		}
		r.wroteNothing(t)
	})
}
