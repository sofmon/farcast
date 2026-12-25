package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// install --check (2026-12-23): what it reads, what it answers, and that it
// does nothing else. The name's states are judged beside dispatch's, in
// TestInstallMakesNoKeyForARecordedOrPendingName, and the documents are
// vectors, in TestInstallCheckVectors.

// checkOf is 'install --check' of cmd against dir, decoded.
func checkOf(t *testing.T, dir config.Dir, cmd installCommand) installCheck {
	t.Helper()
	env, out, _ := installEnvAt(dir, output.ModeJSON, nil)
	cmd.check = true
	if cmd.provider == "" {
		cmd.provider = "gke"
	}
	if err := cmd.Run(t.Context(), env, nil); err != nil {
		t.Fatalf("install --check: %s", m3b9dSaid(err))
	}
	var doc installCheck
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		stepFailed(t, "json.Unmarshal", err)
	}
	return doc
}

// noAnswer fails the test when it is read.
type noAnswer struct{ t *testing.T }

func (r noAnswer) Read([]byte) (int, error) {
	r.t.Error("the check read its stdin")
	return 0, io.EOF
}

// The check reads this machine's records and entries and nothing else. On a
// machine that holds an instance with its keys, a pending install with its
// own, and a stored installer key, and with a terminal or none, in either
// form: no key is made, no identity store or credential opened, no call to
// Google built, no question asked and nothing written; and it exits 0 with
// every input refused.
func TestInstallCheckDoesNothingButRead(t *testing.T) {
	dir := vectorConfigDir(t)
	makeVectorPending(t, dir, vectorPending(config.PendingSetupShown), true)
	record := vectorMeta()
	record.Name = "beacon"
	writeRecord(t, dir, record)
	if err := saveInstallerKeyFile(dir, "beacon"); err != nil {
		stepFailed(t, "saveInstallerKeyFile", err)
	}
	fed := kubetest.NewFederation(t)
	log := useCertificateSeams(t, fed)
	federations := 0
	newFederation = func() (*kube.Federation, error) { // useCertificateSeams restores it
		federations++
		return nil, errors.New("test: the check asked for a federation")
	}
	made := countEnrols(t)
	before := treeOf(t, dir.Path())
	for _, args := range [][]string{
		nil,
		{"--name", "atlas", "--project", "proj-atlas", "--region", "us-central1", "--cost-limit", "100"},
		{"--name", "farcast-atlas", "--project", "Proj_Atlas", "--region", "us-central1-a", "--cost-limit", "NaN"},
		{"--name", "cirrus", "--new-project", "--region", "us-central1", "--cost-limit", "100"},
		{"--name", "", "--project", "", "--region", "", "--cost-limit", "0", "--provider", "gke"},
	} {
		for _, interactive := range []bool{false, true} {
			for _, mode := range []string{"human", "json"} {
				t.Run(fmt.Sprintf("%s %t %q", mode, interactive, args), func(t *testing.T) {
					setInteractive(t, interactive)
					reads := observeConfigReads(t)
					var out, errb bytes.Buffer
					argv := append([]string{"farcast", "--config", dir.Path(), "-o", mode, "install", "--check"}, args...)
					if code := run(t.Context(), argv, noAnswer{t}, &out, &errb); code != 0 || out.Len() == 0 {
						t.Errorf("exit %d, %d bytes on stdout; want the check, exit 0", code, out.Len())
					}
					for _, p := range reads() {
						if base := filepath.Base(p); base != "metadata.yaml" && base != "pending.yaml" && base != "config.yaml" {
							t.Errorf("the check read %s", base)
						}
					}
				})
			}
		}
	}
	if made() != 0 || len(log.Calls()) != 0 || federations != 0 || len(fed.Requests()) != 0 {
		t.Errorf("made %d keys, opened a store %d times, built %d federations, sent %d requests; want none",
			made(), len(log.Calls()), federations, len(fed.Requests()))
	}
	sameTree(t, "a check", before, treeOf(t, dir.Path()))

	t.Run("a machine with nothing", func(t *testing.T) {
		none := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		checkOf(t, none, installCommand{name: "atlas", project: "proj-atlas"})
		if _, err := os.Lstat(none.Path()); !os.IsNotExist(err) {
			t.Error("the check made the config directory")
		}
	})
}

// The check's own refusals: a provider with no catalogue, in fixed words;
// and a machine whose records cannot be read safely, in the words the
// install itself refuses it in, record_unreadable for both.
func TestInstallCheckRefuses(t *testing.T) {
	setInteractive(t, false)
	t.Run("a provider with no catalogue", func(t *testing.T) {
		prov := registerFake(t, &fakeProvider{})
		env, out, _ := installEnvAt(vectorConfigDir(t), output.ModeJSON, nil)
		err := (&installCommand{check: true, provider: prov}).Run(t.Context(), env, nil)
		if want := fmt.Sprintf(msgNoCatalogue, prov); err == nil || err.Error() != want || kindOf(classified(err)) != kindInternal || out.Len() != 0 {
			t.Errorf("%s (kind %s); want %q", m3b9dSaid(err), kindOf(classified(err)), want)
		}
	})
	for _, row := range []struct {
		name string
		make func(t *testing.T, dir config.Dir)
		want string // the refusal's beginning
	}{
		{"an instance's record that is a link", func(t *testing.T, dir config.Dir) {
			if err := dir.CreateInstance("atlas"); err != nil {
				stepFailed(t, "dir.CreateInstance", err)
			}
			if err := os.Symlink(filepath.Join(t.TempDir(), "elsewhere"), filepath.Join(dir.InstancePath("atlas"), "metadata.yaml")); err != nil {
				stepFailed(t, "os.Symlink", err)
			}
		}, beforeVerb(t, fmt.Sprintf(msgInstallDirUnsafe, "atlas", "…"))},
		{"a pending directory anyone can write", func(t *testing.T, dir config.Dir) {
			emptyPendingEntry(t, dir, "atlas")
			if err := os.Chmod(dir.PendingDir(), 0o777); err != nil {
				stepFailed(t, "os.Chmod", err)
			}
		}, beforeVerb(t, fmt.Sprintf(msgInstallPendingUnsafe, "atlas", "…"))},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := vectorConfigDir(t)
			row.make(t, dir)
			var said []string
			for _, cmd := range []*installCommand{
				{name: "atlas", check: true},
				{name: "atlas", setupOnly: true, provider: "gke", project: "proj-atlas", costLimit: 100},
			} {
				env, out, _ := installEnvAt(dir, output.ModeJSON, nil)
				err := cmd.Run(t.Context(), env, nil)
				if err == nil || !strings.HasPrefix(err.Error(), row.want) || kindOf(classified(err)) != kindRecordUnreadable || out.Len() != 0 {
					t.Fatalf("%s (kind %s); want %q…, %s", m3b9dSaid(err), kindOf(classified(err)), row.want, kindRecordUnreadable)
				}
				said = append(said, err.Error())
			}
			if said[0] != said[1] {
				t.Errorf("the check refuses it with %q and the install with %q", said[0], said[1])
			}
		})
	}
}

// Whether a project is in use cannot be said of an instances/ or a pending/
// that cannot be listed: an error, never a "no".
func TestInstallCheckRefusesAListingItCannotMake(t *testing.T) {
	for name, make := range map[string]func(dir config.Dir) error{
		"a pending directory anyone can write": func(dir config.Dir) error {
			if err := os.Mkdir(dir.PendingDir(), 0o700); err != nil {
				return err
			}
			return os.Chmod(dir.PendingDir(), 0o777)
		},
		"a file in place of instances": func(dir config.Dir) error {
			return os.WriteFile(filepath.Dir(dir.InstancePath("atlas")), nil, 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := vectorConfigDir(t)
			if err := make(dir); err != nil {
				stepFailed(t, "prepare the directory", err)
			}
			env, out, _ := installEnvAt(dir, output.ModeJSON, nil)
			err := (&installCommand{check: true, provider: "gke", project: "proj-atlas"}).Run(t.Context(), env, nil)
			if err == nil || kindOf(classified(err)) != kindRecordUnreadable || out.Len() != 0 {
				t.Errorf("%s (kind %s), %d bytes on stdout; want %s and none", m3b9dSaid(err), kindOf(classified(err)), out.Len(), kindRecordUnreadable)
			}
		})
	}
}

// An input given empty, or 0, is judged as given; one not given has no
// verdict.
func TestInstallCheckJudgesWhatIsGivenEmpty(t *testing.T) {
	dir := vectorConfigDir(t)
	flags := map[string]string{"name": "", "project": "", "region": "", "cost-limit": "0"}
	want := map[string]string{
		"name":       `{"verdict":"shape"}`,
		"project":    `{"verdict":"shape","in_use":false}`,
		"region":     `{"warnings":["not_in_catalogue","not_region_shaped"],"priced_elsewhere":false}`,
		"cost_limit": `{"verdict":"not_positive","below_floor":false}`,
	}
	for flag, value := range flags {
		out, code := runRouter(t, "--config", dir.Path(), "-o", "json", "install", "--check", "--"+flag, value)
		if code != 0 {
			t.Fatalf("--check --%s %q: exit %d", flag, value, code)
		}
		var doc struct {
			Check map[string]json.RawMessage `json:"check"`
		}
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatal(err)
		}
		key := strings.ReplaceAll(flag, "-", "_")
		if len(doc.Check) != 1 || string(doc.Check[key]) != want[key] {
			t.Errorf("--check --%s %q judged %s; want %s alone, %s", flag, value, doc.Check, key, want[key])
		}
	}
}

// beforeVerb is s up to the "…" its test put in place of what varies.
func beforeVerb(t *testing.T, s string) string {
	t.Helper()
	before, _, ok := strings.Cut(s, "…")
	if !ok || before == "" {
		t.Fatalf("%q holds nothing before its place", s)
	}
	return before
}

// A project is in use where another readable record or pending entry is in
// it: not the one named by --name, and not one that cannot be read, which
// 'farcast instances' lists. The verdict is never whose.
func TestInstallCheckSaysWhetherAProjectIsInUse(t *testing.T) {
	dir := vectorConfigDir(t)
	meta := vectorMeta()
	meta.Name, meta.Project = "beacon", "proj-recorded"
	writeRecord(t, dir, meta)
	p := vectorPending(config.PendingSetupShown)
	p.Name, p.Project = "comet", "proj-pending"
	makeVectorPending(t, dir, p, false)
	// A record and an entry that do not parse, each naming the project.
	broken := vectorMeta()
	broken.Name = "delta"
	writeRecord(t, dir, broken)
	if err := os.WriteFile(filepath.Join(dir.InstancePath("delta"), "metadata.yaml"), []byte("project: proj-broken\nname: [delta\n"), 0o600); err != nil {
		stepFailed(t, "os.WriteFile", err)
	}
	// And a record that is a FIFO, whose open would wait for a writer.
	fifo := vectorMeta()
	fifo.Name = "finch"
	writeRecord(t, dir, fifo)
	fifoInPlaceOf(t, filepath.Join(dir.InstancePath("finch"), "metadata.yaml"))
	emptyPendingEntry(t, dir, "ember")
	if err := os.WriteFile(filepath.Join(dir.PendingDir(), "ember", "pending.yaml"), []byte("project: proj-broken\nname: [ember\n"), 0o600); err != nil {
		stepFailed(t, "os.WriteFile", err)
	}
	// And a link among the entries, which stops no install under another
	// name, and so not this question either.
	if err := os.Symlink(dir.InstancePath("beacon"), filepath.Join(dir.PendingDir(), "flint")); err != nil {
		stepFailed(t, "os.Symlink", err)
	}
	for _, row := range []struct {
		project, name string
		want          projectVerdict
	}{
		{"proj-recorded", "", projectVerdict{Verdict: verdictOK, InUse: true}},
		{"proj-recorded", "atlas", projectVerdict{Verdict: verdictOK, InUse: true}},
		{"proj-recorded", "beacon", projectVerdict{Verdict: verdictOK}},
		{"proj-pending", "atlas", projectVerdict{Verdict: verdictOK, InUse: true}},
		{"proj-pending", "comet", projectVerdict{Verdict: verdictOK}},
		{"proj-broken", "atlas", projectVerdict{Verdict: verdictOK}},
		{"proj-other", "", projectVerdict{Verdict: verdictOK}},
		{"Proj-Recorded", "", projectVerdict{Verdict: verdictShape}},
	} {
		doc := checkOf(t, dir, installCommand{name: row.name, project: row.project})
		if doc.Check == nil || doc.Check.Project == nil || *doc.Check.Project != row.want {
			t.Errorf("%s for %q: %+v; want %+v", row.project, row.name, doc.Check, row.want)
		}
	}
	for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
		env, out, errb := installEnvAt(dir, mode, nil)
		if err := (&installCommand{check: true, provider: "gke", name: "atlas", project: "proj-recorded"}).Run(t.Context(), env, nil); err != nil {
			t.Fatalf("install --check: %s", m3b9dSaid(err))
		}
		quotesNoneOf(t, "the check", out.String()+errb.String(), append(vecCertSecrets(t), "proj-recorded", "proj-pending", "beacon", "comet", "delta", "ember", "finch", "flint", dir.Path()))
	}
}

// A region is never refused: it is warned of, in one order, and says when
// the costs are another region's.
func TestInstallCheckJudgesARegion(t *testing.T) {
	cat, ok := planck.RegionsOf("gke")
	if !ok {
		t.Fatal("gke has no catalogue")
	}
	// The region the check says an install takes is the one it takes.
	if cat.Default != defaultRegion {
		t.Errorf("the catalogue's default is %s, and an install's %s", cat.Default, defaultRegion)
	}
	for _, row := range []struct {
		region string
		want   regionVerdict
	}{
		{"us-central1", regionVerdict{Warnings: []string{}}},
		{"europe-west4", regionVerdict{Warnings: []string{}, PricedElsewhere: true}},
		{"me-central2", regionVerdict{Warnings: []string{regionRestricted}, Access: planck.AccessInvoicedBillingOnly, PricedElsewhere: true}},
		{"europe-west99", regionVerdict{Warnings: []string{regionNotInCatalogue}, PricedElsewhere: true}},
		{"us-central1-a", regionVerdict{Warnings: []string{regionNotInCatalogue, regionNotShaped}, PricedElsewhere: true}},
		{"US-CENTRAL1", regionVerdict{Warnings: []string{regionNotInCatalogue, regionNotShaped}, PricedElsewhere: true}},
		{"", regionVerdict{Warnings: []string{regionNotInCatalogue, regionNotShaped}}},
	} {
		got := judgeRegion(cat, row.region)
		if got.Warnings == nil || !slices.Equal(got.Warnings, row.want.Warnings) || got.Access != row.want.Access || got.PricedElsewhere != row.want.PricedElsewhere {
			t.Errorf("%q: %+v; want %+v", row.region, got, row.want)
		}
	}
	for _, r := range cat.Regions {
		if v := judgeRegion(cat, r.ID); (len(v.Warnings) == 0) != (r.Access == planck.AccessOpen) {
			t.Errorf("%s, which the catalogue lists, is warned of: %v", r.ID, v.Warnings)
		}
	}
}

func TestInstallCheckJudgesALimit(t *testing.T) {
	floor := floorFull(&config.InstanceMetadata{})
	for _, row := range []struct {
		amount float64
		want   limitVerdict
	}{
		{math.NaN(), limitVerdict{Verdict: verdictNotFinite}},
		{math.Inf(1), limitVerdict{Verdict: verdictNotFinite}},
		{math.Inf(-1), limitVerdict{Verdict: verdictNotFinite}},
		{0, limitVerdict{Verdict: verdictNotPositive}},
		{-5, limitVerdict{Verdict: verdictNotPositive}},
		{1, limitVerdict{Verdict: verdictOK, BelowFloor: true}},
		{floor.Total - 0.01, limitVerdict{Verdict: verdictOK, BelowFloor: true}},
		{floor.Total, limitVerdict{Verdict: verdictOK}},
		{1000, limitVerdict{Verdict: verdictOK}},
	} {
		if got := judgeLimit(row.amount, floor); got != row.want {
			t.Errorf("%v: %+v; want %+v", row.amount, got, row.want)
		}
		// The warning an install prints is the same comparison.
		if row.want.Verdict == verdictOK {
			if warned := warnIfBelowFloor(io.Discard, config.CostLimit{Amount: row.amount, Currency: costCurrency, Period: costPeriod}, floor, "x"); warned != row.want.BelowFloor {
				t.Errorf("%v: the install warns %t; want %t", row.amount, warned, row.want.BelowFloor)
			}
		}
	}
}

// The three limits offered: the first is the least multiple of USD 50 with
// USD 20 to spare over the floor, the others twice and four times it.
func TestCostChoices(t *testing.T) {
	for total, want := range map[int64]int64{
		0: 5000, 2999: 5000, 3000: 5000, 3001: 10000, 7742: 10000, 8000: 10000, 8001: 15000, 12999: 15000, 13000: 15000, 13001: 20000,
	} {
		if got := costChoices(total); !slices.Equal(got, []int64{want, 2 * want, 4 * want}) {
			t.Errorf("over a floor of %d cents: %v; want %d, twice and four times it", total, got, want)
		}
	}
	doc := checkOf(t, vectorConfigDir(t), installCommand{})
	if !slices.Equal(doc.CostChoices, costChoices(doc.Floor.TotalCents)) {
		t.Errorf("the check offers %v over %d cents", doc.CostChoices, doc.Floor.TotalCents)
	}
	var lines, metered int64
	for _, l := range doc.Floor.Lines {
		lines += l.MonthCents
		if l.Metered {
			metered += l.MonthCents
		}
	}
	// Each line is rounded on its own, so their sum may be a cent a line off.
	near := func(a, b int64) bool { return a-b <= int64(len(doc.Floor.Lines)) && b-a <= int64(len(doc.Floor.Lines)) }
	if !near(lines, doc.Floor.TotalCents) || !near(metered, doc.Floor.MeteredCents) || doc.Floor.MeteredCents >= doc.Floor.TotalCents {
		t.Errorf("the floor's lines come to %d cents, %d of them metered; the document says %d and %d",
			lines, metered, doc.Floor.TotalCents, doc.Floor.MeteredCents)
	}
}

// The words a name is drawn from: at least 60 in each list, each once and
// plain letters, and every pair a name an instance can have.
func TestSuggestedNamesWords(t *testing.T) {
	word := regexp.MustCompile(`^[a-z]{3,10}$`)
	seen := map[string]bool{}
	for _, list := range [][]string{nameFirst, nameSecond} {
		if len(list) < 60 || len(list) > 256 {
			t.Errorf("a list holds %d words; want 60 to 256", len(list))
		}
		for _, w := range list {
			if seen[w] || !word.MatchString(w) {
				t.Errorf("%q is there twice, or is not a plain word", w)
			}
			seen[w] = true
		}
	}
	for _, first := range nameFirst {
		for _, second := range nameSecond {
			if err := validateInstanceName(first + "-" + second); err != nil {
				t.Fatalf("%s-%s: %v", first, second, err)
			}
		}
	}
	// Pairs an earlier list could draw: a brand, places and a slang phrase.
	for _, pair := range []string{"silent-hill", "happy-valley", "golden-valley", "clear-lake", "golden-arch", "happy-trail", "merry-berry", "fair-oak", "grand-harbor"} {
		first, second, _ := strings.Cut(pair, "-")
		if slices.Contains(nameFirst, first) && slices.Contains(nameSecond, second) {
			t.Errorf("the lists can draw %s", pair)
		}
	}
}

// brokenDraws fails after its bytes.
type brokenDraws struct{ r io.Reader }

func (b brokenDraws) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err != nil {
		return n, errors.New("test: no more randomness")
	}
	return n, nil
}

// A name is drawn a byte a word, a byte that would favour the first words
// drawn again; a name that is not free is drawn again, 64 times and no more;
// and one that cannot be drawn is no name rather than a failure.
func TestSuggestName(t *testing.T) {
	t.Run("no word is likelier than another", func(t *testing.T) {
		words := make([]string, 60)
		for i := range words {
			words[i] = strconv.Itoa(i)
		}
		counts := map[string]int{}
		for b := range 256 {
			// The byte alone, then 7 for where it is drawn again.
			r := bytes.NewReader([]byte{byte(b), 7})
			got, err := drawWord(r, words)
			if err != nil {
				t.Fatal(err)
			}
			if again := r.Len() == 0; again != (b >= 240) {
				t.Errorf("byte %d drawn again: %t", b, again)
			}
			if b < 240 {
				counts[got]++
			}
		}
		for _, w := range words {
			if counts[w] != 4 {
				t.Errorf("word %s is given by %d bytes; want 4", w, counts[w])
			}
		}
	})
	all := func(string) bool { return true }
	if got, want := suggestName(bytes.NewReader([]byte{0, 1}), all), nameFirst[0]+"-"+nameSecond[1]; got != want {
		t.Errorf("drawn %q; want %q", got, want)
	}
	if got, want := suggestName(bytes.NewReader([]byte{0, 0, 2, 3}), func(n string) bool { return n != nameFirst[0]+"-"+nameSecond[0] }),
		nameFirst[2]+"-"+nameSecond[3]; got != want {
		t.Errorf("drawn past a name that is taken: %q; want %q", got, want)
	}
	draws := 0
	if got := suggestName(vectorDraws(3), func(string) bool { draws++; return false }); got != "" || draws != 64 {
		t.Errorf("with no name free: %q after %d draws; want none after 64", got, draws)
	}
	for n := range 2 {
		if got := suggestName(brokenDraws{bytes.NewReader(make([]byte, n))}, all); got != "" {
			t.Errorf("with %d bytes of randomness: %q; want none", n, got)
		}
	}

	// In the document: the name of an instance here is not offered, and
	// where none can be drawn the field is absent and the check goes on.
	dir := vectorConfigDir(t)
	meta := vectorMeta()
	meta.Name = nameFirst[0] + "-" + nameSecond[0]
	writeRecord(t, dir, meta)
	emptyPendingEntry(t, dir, nameFirst[1]+"-"+nameSecond[1])
	if got := checkOf(t, dir, installCommand{nameRand: bytes.NewReader([]byte{0, 0, 1, 1, 2, 2})}).SuggestedName; got != nameFirst[2]+"-"+nameSecond[2] {
		t.Errorf("offered %q beside an instance and an entry of the two names drawn before it", got)
	}
	env, out, _ := installEnvAt(dir, output.ModeJSON, nil)
	if err := (&installCommand{check: true, provider: "gke", nameRand: brokenDraws{bytes.NewReader(nil)}}).Run(t.Context(), env, nil); err != nil {
		t.Fatalf("install --check: %s", m3b9dSaid(err))
	}
	if strings.Contains(out.String(), "suggested_name") {
		t.Error("the document has a suggested_name with none drawn")
	}
	if got := checkOf(t, dir, installCommand{}).SuggestedName; validateInstanceName(got) != nil {
		t.Errorf("offered %q with this machine's own randomness", got)
	}
}

// The human form: every region under its continent, the restricted one
// marked and explained, the default and the day; the floor; three amounts,
// none called a default; a name; and a line for each input given, whose text
// can do nothing to a terminal.
func TestInstallCheckHuman(t *testing.T) {
	dir := vectorConfigDir(t)
	said := func(t *testing.T, cmd installCommand) string {
		t.Helper()
		env, out, errb := installEnvAt(dir, output.ModeHuman, nil)
		cmd.check, cmd.provider, cmd.nameRand = true, "gke", bytes.NewReader([]byte{0, 0})
		if err := cmd.Run(t.Context(), env, nil); err != nil {
			t.Fatalf("install --check: %s", m3b9dSaid(err))
		}
		if errb.Len() != 0 {
			t.Errorf("said on stderr:\n%s", printable(errb.String()))
		}
		return out.String()
	}
	cat, _ := planck.RegionsOf("gke")
	alone := said(t, installCommand{})
	at := 0
	for _, c := range planck.Continents() {
		heading := "\n" + continentNames[c] + "\n"
		i := strings.Index(alone, heading)
		if continentNames[c] == "" || i < at {
			t.Errorf("%s has no heading of its own, or is out of its order", c)
			continue
		}
		at = i
		list, _, _ := strings.Cut(alone[i+len(heading):], "\n\n")
		for _, r := range cat.Regions {
			mark := " "
			if r.Access != planck.AccessOpen {
				mark = "*"
			}
			line := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(mark+" "+r.ID) + ` +` + regexp.QuoteMeta(r.Place+", "+r.Country) + `$`)
			if line.MatchString(list) != (r.Continent == c) {
				t.Errorf("%s under %s: %t", r.ID, c, r.Continent != c)
			}
		}
	}
	for _, want := range []string{"checked " + cat.AsOf, "still works from a terminal", "\n* open only to customers on invoiced billing",
		"An install given no region takes " + cat.Default + ".\n", "  USD 100\n  USD 200\n  USD 400\n", "none is a default",
		"\nA name free on this machine: " + nameFirst[0] + "-" + nameSecond[0] + "\n"} {
		if !strings.Contains(alone, want) {
			t.Errorf("the check lacks %q:\n%s", want, alone)
		}
	}
	var floor bytes.Buffer
	floorFull(&config.InstanceMetadata{}).print(&floor, costCurrency)
	if !strings.Contains(alone, floor.String()) {
		t.Error("the check does not print the floor as an install does")
	}
	if strings.Contains(alone, "What you gave") {
		t.Error("the check judges inputs that were not given")
	}

	given := said(t, installCommand{name: "atlas", project: "proj-atlas", region: "me-central2", costLimit: 30})
	for _, want := range []string{
		"\nWhat you gave:\n  name:        atlas is free on this machine\n",
		"\n  project:     has the shape of a project's ID, and no other instance or pending install farcast could read on this machine is in it\n",
		"\n  region:      me-central2 is open only to customers on invoiced billing",
		"\n               the costs above are at us-central1 prices, not its own\n",
		"\n  cost limit:  USD 30.00 a month is below the total above",
	} {
		if !strings.Contains(given, want) {
			t.Errorf("the check lacks %q:\n%s", want, given)
		}
	}
	hostile := "a\x1b[2J\nb"
	if got := said(t, installCommand{name: hostile, project: hostile, region: hostile, costLimit: math.Inf(1)}); strings.ContainsAny(got, "\x1b") ||
		strings.Contains(got, "\nb") {
		t.Error("the check prints an input's control characters")
	}
}

// Each state of a name has words of its own in the human form.
func TestInstallCheckSaysEveryState(t *testing.T) {
	seen := map[string]installState{}
	for _, st := range []installState{stateFree, statePending, stateRecorded, stateHandOffUnfinished, stateNoPendingYaml, statePendingUnreadable, stateDeviceAdd} {
		said := nameVerdict{Verdict: verdictOK, State: st}.words("atlas")
		if other, twice := seen[said]; twice || !strings.HasPrefix(said, "atlas ") {
			t.Errorf("%s is said as %s is: %q", st, other, said)
		}
		seen[said] = st
	}
	said := nameVerdict{Verdict: verdictOK, State: stateRecorded, unfinished: true}.words("atlas")
	if _, twice := seen[said]; twice || !strings.Contains(said, "whose create did not finish, which 'farcast install --name atlas --coordinates <line>' finishes") {
		t.Errorf("an instance whose create did not finish is said as %q", said)
	}
}
