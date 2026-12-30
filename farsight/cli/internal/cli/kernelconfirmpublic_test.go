package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// november is the ledger of planNow's month with $10 counted for an
// application on each of its first ten days, and what edit does to it.
func november(t *testing.T, edit func(l *cost.Ledger)) cost.Snapshot {
	t.Helper()
	l, err := cost.NewLedger(day("2026-11-01"), day("2026-12-01"))
	if err != nil {
		t.Fatal(err)
	}
	for d := range 10 {
		l.Accrue(day("2026-11-01").AddDate(0, 0, d).Add(12*time.Hour), "shop/web", 10, time.Hour)
	}
	if edit != nil {
		edit(l)
	}
	return l.Snapshot()
}

// checkpointOf is what this farcast's kernel stores over ledger, and what edit
// does to it.
func checkpointOf(t *testing.T, ledger cost.Snapshot, edit func(cp *kernel.Checkpoint)) string {
	t.Helper()
	cp := kernel.Checkpoint{Version: kernel.CheckpointVersion, Ledger: ledger, Last: planNow,
		Observed:      kernel.Observation{At: planNow, Level: "ok", Limit: 50},
		PublicVersion: kernel.PublicVersion}
	if edit != nil {
		edit(&cp)
	}
	raw, err := json.Marshal(cp)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// oldKernel is a checkpoint of a kernel from before ADR 0026.
func oldKernel(cp *kernel.Checkpoint) { cp.PublicVersion = 0 }

// booksCluster is a cluster whose kernel stored checkpoint, "" for none, and
// whose route record says since, "" for an instance that never published.
func booksCluster(t *testing.T, checkpoint, since string) *fakeCluster {
	t.Helper()
	fc := &fakeCluster{configMaps: map[string]map[string]string{}}
	if checkpoint != "" {
		fc.configMaps[kernel.DefaultCheckpointName] = map[string]string{kernel.CheckpointKey(): checkpoint}
	}
	if since != "" {
		// A record with no route left is what the last 'publish rm' leaves.
		fc.configMaps[routes.ConfigMapName] = map[string]string{routes.Key: strings.Replace(recordOf(t), "2026-12-24", since, 1)}
	}
	return fc
}

// entry is a recorded figure for the days from..to of November 2026.
func entry(from, to int, usd, public float64, entered time.Time) config.KernelConfirmation {
	return config.KernelConfirmation{Start: day("2026-11-01").AddDate(0, 0, from-1), End: day("2026-11-01").AddDate(0, 0, to-1),
		USD: usd, PublicUSD: public, AsOf: day("2026-11-12"), EnteredAt: entered}
}

func costEntry(k config.KernelConfirmation) cost.Confirmation { return toCostConfirmation(k) }

// confirmedDocument is the ConfigMap of the confirmed figures with ks in it, as
// kernel confirm writes it.
func confirmedDocument(t *testing.T, ks ...config.KernelConfirmation) map[string]string {
	t.Helper()
	raw, err := kernel.Marshal(toCostConfirmations(ks))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{kernel.ConfirmationsKey(): string(raw)}
}

// novemberDays are the flags for the days from..to of November 2026.
func novemberDays(from, to int) []string {
	return []string{"--from", fmt.Sprintf("2026-11-%02d", from), "--to", fmt.Sprintf("2026-11-%02d", to)}
}

// confirmRun is one run of kernel confirm at planNow against a record that
// holds recorded: its error, what it printed, and what the record holds after.
type confirmRun struct {
	err       error
	out, errb string
	fc        *fakeCluster
	kept      []config.KernelConfirmation
}

// answer is stdin of a terminal run, and "" is a run with no terminal. The
// cluster holds recorded in its document, as this machine's last push left it,
// unless the test gave it another one.
func confirmBooks(t *testing.T, fc *fakeCluster, recorded []config.KernelConfirmation, mode output.Mode, answer string, flags ...string) confirmRun {
	t.Helper()
	dir := config.Dir(t.TempDir())
	kernelInstance(t, dir, "p41")
	if _, err := dir.UpdateInstanceMetadata("p41", func(m *config.InstanceMetadata) error {
		m.Kernel.Confirmations = recorded
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, given := fc.configMaps[kernel.DefaultConfirmationsName]; !given && len(recorded) > 0 {
		fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, recorded...)
	}
	record := filepath.Join(dir.InstancePath("p41"), "metadata.yaml")
	before, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(flags, "--confirm") {
		// The digest of the same command's plan, made first.
		i := slices.Index(flags, "--confirm")
		env, out := testEnv(dir, output.ModeJSON)
		planned := append(slices.Clone(flags[:i]), "--plan")
		if err := confirmAt(t, &fakeCluster{}, planNow, planned...).Run(t.Context(), env, []string{"p41"}); err != nil {
			t.Fatalf("plan %q: %v", planned, err)
		}
		flags = append(slices.Clone(flags[:i]), "--confirm", printedDocument(t, out.Bytes()).Digest)
	}
	env, out, errb := testEnvBoth(dir, mode)
	if answer != "" {
		setInteractive(t, true)
		env.In = iotest.OneByteReader(strings.NewReader(answer))
	}
	r := confirmRun{fc: fc}
	r.err = confirmAt(t, fc, planNow, flags...).Run(t.Context(), env, []string{"p41"})
	r.out, r.errb = out.String(), errb.String()
	meta, err := dir.LoadInstanceMetadata("p41")
	if err != nil {
		t.Fatal(err)
	}
	r.kept = meta.Kernel.Confirmations
	if len(fc.applied) == 0 || r.err != nil {
		after, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		if string(before) != string(after) {
			t.Errorf("a run that applied nothing, or failed (%v), changed the record:\n%s", r.err, after)
		}
	}
	return r
}

// refused holds a run that must have written nothing, with this message.
func (r confirmRun) refused(t *testing.T, want string, exit int) {
	t.Helper()
	if r.err == nil || r.err.Error() != want || exitCodeOf(r.err) != exit {
		t.Errorf("kernel confirm = %v (exit %d)\nwant %q (exit %d)", r.err, exitCodeOf(r.err), want, exit)
	}
	if len(r.fc.applied) != 0 || r.out != "" {
		t.Errorf("a refused figure applied %d streams and printed %q", len(r.fc.applied), r.out)
	}
}

func (r confirmRun) pushed(t *testing.T) {
	t.Helper()
	if r.err != nil {
		t.Fatalf("kernel confirm = %v", r.err)
	}
	if len(r.fc.applied) != 1 {
		t.Fatalf("applied %d streams, want 1", len(r.fc.applied))
	}
}

// ADR 0026 decision 10: once an instance has published, a bill that reaches
// past the day of the first publishing is refused without its second amount, and
// zero is an answer. Such a bill can hold a flood, which a daily push would
// otherwise enter whole. That holds after the last address is closed too: the
// record stays.
func TestConfirmNeedsThePublicCostOncePublished(t *testing.T) {
	missing := fmt.Sprintf(msgPublicCostMissing, "p41", "2026-11-05", "USD 10.00")
	for _, row := range []struct {
		name  string
		flags []string
		want  string // "" is pushed
	}{
		{"the last billed day is the first day of publishing", novemberDays(4, 6), missing},
		{"the bill ends as that day begins", novemberDays(3, 5), ""},
		{"zero is an answer", append(novemberDays(4, 6), "--public-cost", "0"), ""},
		{"zero for days before it", append(novemberDays(3, 5), "--public-cost", "0"), ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "2026-11-05")
			r := confirmBooks(t, fc, nil, output.ModeHuman, "", append([]string{"-y", "--amount", "10"}, row.flags...)...)
			if row.want == "" {
				r.pushed(t)
				return
			}
			r.refused(t, row.want, 2)
		})
	}
	// A record nobody can read is not one that is absent.
	fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "2026-11-05")
	fc.configMaps[routes.ConfigMapName] = map[string]string{routes.Key: "{"}
	r := confirmBooks(t, fc, nil, output.ModeHuman, "", append([]string{"-y", "--amount", "10"}, novemberDays(3, 5)...)...)
	if r.err == nil || !strings.HasSuffix(r.err.Error(), "Nothing was written") || kindOf(classified(r.err)) != kindDocumentUnreadable || len(fc.applied) != 0 {
		t.Errorf("a route record that cannot be read = %v, applying %d streams", r.err, len(fc.applied))
	}
}

// A second amount above zero has to be answered by a person, needs a public
// address to be about, and is no more than the bill.
func TestConfirmChecksThePublicCost(t *testing.T) {
	days := append([]string{"--amount", "10"}, novemberDays(5, 6)...)
	for _, row := range []struct {
		name, value string
		want        string
	}{
		{"above zero with --yes", "0.01", msgPublicCostNeverYes},
		{"above the bill", "10.01", fmt.Sprintf(msgPublicCostAboveBill, "USD 10.01", "USD 10.00")},
		{"negative", "-1", fmt.Sprintf(msgPublicCostNegative, -1.0)},
		{"no number", "NaN", "--public-cost must be a finite number, got NaN"},
	} {
		t.Run(row.name, func(t *testing.T) {
			fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "2026-11-05")
			confirmBooks(t, fc, nil, output.ModeHuman, "", append(slices.Clone(days), "-y", "--public-cost", row.value)...).refused(t, row.want, 2)
			if len(fc.mapReads) != 0 {
				t.Errorf("the flags alone refuse this, and it read %q", fc.mapReads)
			}
		})
	}
	never := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
	confirmBooks(t, never, nil, output.ModeHuman, "y\n", append(slices.Clone(days), "--public-cost", "4")...).
		refused(t, fmt.Sprintf(msgPublicCostNoAddress, "p41"), 2)
	early := booksCluster(t, checkpointOf(t, november(t, nil), nil), "2026-11-06")
	confirmBooks(t, early, nil, output.ModeHuman, "y\n", append(slices.Clone(days), "--public-cost", "4")...).
		refused(t, fmt.Sprintf(msgPublicCostTooEarly, "p41", "2026-11-06", "2026-11-05..2026-11-06"), 2)
}

// The question names both amounts and what will not count, and what a yes
// pushes is what the kernel's own ledger reads.
func TestConfirmPushesTheTwoAmounts(t *testing.T) {
	flags := append([]string{"--amount", "30", "--public-cost", "19"}, novemberDays(5, 6)...)
	for _, path := range []string{"a terminal", "--confirm"} {
		t.Run(path, func(t *testing.T) {
			fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "2026-11-02")
			answer, run := "y\n", flags
			if path == "--confirm" {
				answer, run = "", append(slices.Clone(flags), "--confirm")
			}
			r := confirmBooks(t, fc, nil, output.ModeJSON, answer, run...)
			r.pushed(t)
			said := "USD 19.00 of the USD 30.00 is for data that strangers sent to the public address. " +
				"It counts in the total and never toward stopping an application. The other USD 11.00 counts toward both, except public traffic above the month's budget.\n"
			if path == "a terminal" && !strings.Contains(r.errb, said+`Record USD 30.00 as instance "p41"'s confirmed spending for 2026-11-05..2026-11-06? [y/N]: `) {
				t.Errorf("the question does not say what will not count:\n%s", r.errb)
			}
			want := entry(5, 6, 30, 19, planNow)
			want.AsOf = day("2026-11-16")
			if len(r.kept) != 1 || r.kept[0] != want {
				t.Errorf("recorded %+v; want %+v", r.kept, want)
			}
			for _, part := range []string{`"public_usd":19`, `"entered_at":"2026-11-16T10:00:00Z"`} {
				if !strings.Contains(string(fc.applied[0]), part) {
					t.Errorf("the ConfigMap does not hold %s:\n%s", part, fc.applied[0])
				}
			}
			var res confirmResult
			if err := json.Unmarshal([]byte(r.out), &res); err != nil {
				t.Fatal(err)
			}
			// Ten days of $10, one of them billed at 11 beside the 19.
			if res.PublicCost == nil || *res.PublicCost != 19 || res.Replaces != nil || res.Applications == nil ||
				cents(res.Applications.Before) != 10000 || cents(res.Applications.After) < 10100 {
				t.Errorf("the result is %s", r.out)
			}
		})
	}
	// The plan says it too, and binds the flag.
	b := planBooks(t, nil, flags...)
	if f, ok := b.Facts[1].(plan.PublicCostFact); !ok || f != (plan.PublicCostFact{Type: plan.TypePublicCost, PublicCents: 1900, RestCents: 1100}) {
		t.Errorf("the plan's second fact is %+v", b.Facts[1])
	}
}

// entryTime is the time of an entry in kernel confirm's document.
var entryTime = regexp.MustCompile(`,"entered_at":"[^"]+"`)

// withoutTheEntryTime is kernel confirm's document as its plan binds it: the
// time of the one entry it adds is the time it is applied.
func withoutTheEntryTime(t *testing.T, doc []byte) []byte {
	t.Helper()
	if n := len(entryTime.FindAll(doc, -1)); n != 1 {
		t.Fatalf("the document holds the time of %d entries; want the new one's alone:\n%s", n, doc)
	}
	return entryTime.ReplaceAll(doc, nil)
}

// planBooks is kernel confirm's plan at planNow over a record that holds
// recorded.
func planBooks(t *testing.T, recorded []config.KernelConfirmation, flags ...string) plan.Bound {
	t.Helper()
	dir := config.Dir(t.TempDir())
	kernelInstance(t, dir, "p41")
	if _, err := dir.UpdateInstanceMetadata("p41", func(m *config.InstanceMetadata) error {
		m.Kernel.Confirmations = recorded
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	env, out := testEnv(dir, output.ModeJSON)
	if err := confirmAt(t, &fakeCluster{}, planNow, append(slices.Clone(flags), "--plan")...).Run(t.Context(), env, []string{"p41"}); err != nil {
		t.Fatal(err)
	}
	return decodedBound(t, printedDocument(t, out.Bytes()))
}

// ADR 0026 decision 10: --yes refuses a bill of more than twice what TechnoCore
// counted for the same days, public traffic counted with the rest, on an
// instance that has published. A script that always says zero would otherwise
// enter a flood whole. What of that traffic was taken off the bill is said.
func TestConfirmYesRefusesABillOverTwiceTheCount(t *testing.T) {
	counted := november(t, func(l *cost.Ledger) { l.AccrueTraffic(day("2026-11-05").Add(time.Hour), 1.25, 0.75) })
	days := append([]string{"--public-cost", "0"}, novemberDays(5, 6)...)
	run := func(since, amount, answer string, extra ...string) confirmRun {
		return confirmBooks(t, booksCluster(t, checkpointOf(t, counted, nil), since), nil, output.ModeHuman, answer,
			append(append([]string{"--amount", amount}, days...), extra...)...)
	}
	twice := run("2026-11-02", "24", "", "-y") // exactly twice the 12
	twice.pushed(t)
	if said := "TechnoCore counted public traffic in those days itself, and takes USD 2.00 of it off this bill"; !strings.Contains(twice.out, said) {
		t.Errorf("the result does not say %q:\n%s", said, twice.out)
	}
	run("2026-11-02", "24.01", "", "-y").refused(t, fmt.Sprintf(msgConfirmTwiceYes, "USD 24.01", "2026-11-05..2026-11-06", "USD 12.00"), 2)
	run("2026-11-02", "24.01", "y\n").pushed(t)
	run("", "24.01", "", "-y").pushed(t) // never published: as before
}

// A kernel from before ADR 0026 would count a flood toward stopping every
// application, and skips a second figure for the same days without a word. It is
// refused by name wherever that matters, and nowhere else.
func TestConfirmRefusesAKernelThatCannotUseTheFigure(t *testing.T) {
	old := func() string { return checkpointOf(t, november(t, nil), oldKernel) }
	days := append([]string{"-y", "--amount", "10"}, novemberDays(5, 6)...)
	r := confirmBooks(t, booksCluster(t, old(), "2026-11-02"), nil, output.ModeHuman, "", append(slices.Clone(days), "--public-cost", "0")...)
	r.refused(t, fmt.Sprintf(msgConfirmOldKernel, "p41", "p41"), 1)
	if kindOf(classified(r.err)) != kindVersionSkew {
		t.Errorf("an old kernel is refused as %s", kindOf(classified(r.err)))
	}
	held := []config.KernelConfirmation{entry(5, 6, 9, 0, time.Time{})}
	confirmBooks(t, booksCluster(t, old(), ""), held, output.ModeHuman, "", days...).refused(t, fmt.Sprintf(msgCorrectOldKernel, "p41", "p41"), 1)
	confirmBooks(t, booksCluster(t, old(), ""), nil, output.ModeHuman, "", days...).pushed(t)

	// A checkpoint whose ledger this farcast cannot read is no checkpoint of
	// another month: the refusal says what is wrong with it.
	broken := checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) { cp.Version = 99 })
	r = confirmBooks(t, booksCluster(t, broken, "2026-11-02"), nil, output.ModeHuman, "", append(slices.Clone(days), "--public-cost", "0")...)
	if _, _, unread := decodeCheckpoint(broken); unread == nil || r.err == nil || r.err.Error() != fmt.Errorf(msgConfirmUnread, unread).Error() || len(r.fc.applied) != 0 {
		t.Errorf("a ledger that cannot be read = %v, after %d applies", r.err, len(r.fc.applied))
	}

	// With no checkpoint nobody can tell, which matters in the same places.
	confirmBooks(t, booksCluster(t, "", "2026-11-02"), nil, output.ModeHuman, "", append(slices.Clone(days), "--public-cost", "0")...).
		refused(t, fmt.Sprintf(msgConfirmNoCheckpoint, "p41"), 1)
	confirmBooks(t, booksCluster(t, "", ""), nil, output.ModeHuman, "", days...).pushed(t)

	// A kernel that has not looked since the month began holds another month's.
	stale, err := cost.NewLedger(day("2026-10-01"), day("2026-11-01"))
	if err != nil {
		t.Fatal(err)
	}
	confirmBooks(t, booksCluster(t, checkpointOf(t, stale.Snapshot(), nil), "2026-11-02"), nil, output.ModeHuman, "y\n",
		append(slices.Clone(days[1:]), "--public-cost", "0")...).refused(t, fmt.Sprintf(msgConfirmOtherPeriod, "p41", "p41"), 1)
}

// Entering the same days again replaces the entry, with the time it was
// entered. One that lowers what counts toward stopping applications is asked
// about with both figures, which come from the ledger's own arithmetic, and
// --yes never covers it. One that raises it is an ordinary push.
func TestConfirmTheSameDaysAgainReplacesTheEntry(t *testing.T) {
	earlier := planNow.Add(-24 * time.Hour)
	first, other := entry(5, 6, 20, 0, earlier), entry(1, 3, 21, 0, earlier)
	recorded := []config.KernelConfirmation{other, first}
	ledger := func() cost.Snapshot {
		return november(t, func(l *cost.Ledger) {
			for _, k := range recorded {
				if _, err := l.Confirm(costEntry(k)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	cluster := func() *fakeCluster { return booksCluster(t, checkpointOf(t, ledger(), nil), "2026-11-02") }
	lower := append([]string{"--amount", "20", "--public-cost", "15"}, novemberDays(5, 6)...)

	// What the kernel itself will make of it.
	l, err := cost.Restore(ledger())
	if err != nil {
		t.Fatal(err)
	}
	before := l.Accrued().TotalForApps
	if _, err := l.Confirm(costEntry(entry(5, 6, 20, 15, planNow))); err != nil {
		t.Fatal(err)
	}
	after := l.Accrued().TotalForApps
	if before-after <= 15 {
		t.Fatalf("the ledger lowers the applications' figure from %v to %v; this test wants more than the 15 entered", before, after)
	}
	from, to := money("USD", cents(before)), money("USD", cents(after))
	replaces := "This replaces the USD 20.00 that this machine's record holds for 2026-11-05..2026-11-06, entered at 2026-11-15T10:00:00Z."

	r := confirmBooks(t, cluster(), recorded, output.ModeHuman, "y\ny\n", lower...)
	r.pushed(t)
	question := fmt.Sprintf(msgLoweringQuestion, fmt.Sprintf(textLowers, fmt.Sprintf(textLowersNow, from, to)))
	if !strings.Contains(r.errb, replaces) || !strings.Contains(r.errb, question) {
		t.Errorf("a correction does not say %q and ask %q:\n%s", replaces, question, r.errb)
	}
	if len(r.kept) != 2 || r.kept[0] != other || r.kept[1].PublicUSD != 15 || !r.kept[1].EnteredAt.Equal(planNow) {
		t.Errorf("recorded %+v; want the other window as it was and this one replaced", r.kept)
	}
	if want := fmt.Sprintf("By TechnoCore's last look, what counts toward stopping applications goes from %s to %s.", from, to); !strings.Contains(r.out, want) {
		t.Errorf("the result does not say %q:\n%s", want, r.out)
	}

	r = confirmBooks(t, cluster(), recorded, output.ModeHuman, "y\nn\n", lower...)
	if r.err != nil || len(r.fc.applied) != 0 || !strings.HasSuffix(r.errb, "Aborted. Nothing was written.\n") {
		t.Errorf("a declined correction = %v, applying %d streams:\n%s", r.err, len(r.fc.applied), r.errb)
	}
	confirmBooks(t, cluster(), recorded, output.ModeHuman, "", append(slices.Clone(lower), "--confirm")...).pushed(t)

	// Lowered by the bill itself: no second amount above zero, and still not
	// --yes's to decide.
	smaller := append([]string{"-y", "--amount", "10", "--public-cost", "0"}, novemberDays(5, 6)...)
	r = confirmBooks(t, cluster(), recorded, output.ModeHuman, "", smaller...)
	if r.err == nil || !strings.HasPrefix(r.err.Error(), "--yes does not cover this correction. This correction lowers what counts toward stopping applications from "+from+" to ") ||
		exitCodeOf(r.err) != 2 || len(r.fc.applied) != 0 {
		t.Errorf("--yes with a correction that lowers the figure = %v, applying %d streams", r.err, len(r.fc.applied))
	}
	confirmBooks(t, cluster(), recorded, output.ModeHuman, "", append([]string{"-y", "--amount", "20", "--public-cost", "0"}, novemberDays(5, 6)...)...).pushed(t)

	// Days that overlap others without being the same are refused as before.
	r = confirmBooks(t, cluster(), recorded, output.ModeHuman, "", append([]string{"-y", "--amount", "5", "--public-cost", "0"}, novemberDays(5, 7)...)...)
	if r.err == nil || !strings.Contains(r.err.Error(), "confirmations must not overlap. To correct that one, enter exactly its days again") {
		t.Errorf("days that overlap an entry = %v", r.err)
	}

	// The plan names the entry it replaces.
	b := planBooks(t, recorded, lower...)
	want := plan.CorrectionFact{Type: plan.TypeCorrection, From: "2026-11-05", To: "2026-11-06", OldAmountCents: 2000, OldEnteredAt: "2026-11-15T10:00:00Z"}
	if f, ok := b.Facts[2].(plan.CorrectionFact); !ok || f != want {
		t.Errorf("the plan's third fact is %+v; want %+v", b.Facts[2], want)
	}
}

// An entry that another machine made is in the kernel's books and in no plan:
// a terminal is told what is replaced, and a plan that could not say so is not
// the consent to lower the figure.
func TestConfirmCorrectsAnotherMachinesEntry(t *testing.T) {
	theirs := entry(5, 6, 20, 0, planNow.Add(-time.Hour))
	cluster := func(k config.KernelConfirmation) *fakeCluster {
		return booksCluster(t, checkpointOf(t, november(t, func(l *cost.Ledger) {
			if _, err := l.Confirm(costEntry(k)); err != nil {
				t.Fatal(err)
			}
		}), nil), "2026-11-02")
	}
	lower := append([]string{"--amount", "20", "--public-cost", "15"}, novemberDays(5, 6)...)
	r := confirmBooks(t, cluster(theirs), nil, output.ModeJSON, "y\ny\n", lower...)
	r.pushed(t)
	if want := "This replaces the USD 20.00 recorded for 2026-11-05..2026-11-06, entered at 2026-11-16T09:00:00Z.\nThis correction lowers"; !strings.Contains(r.errb, want) {
		t.Errorf("another machine's entry is not named before the question:\n%s", r.errb)
	}
	if !strings.Contains(r.out, `"replaces"`) {
		t.Errorf("the result does not name it:\n%s", r.out)
	}
	r = confirmBooks(t, cluster(theirs), nil, output.ModeHuman, "", append(slices.Clone(lower), "--confirm")...)
	if r.err == nil || !strings.HasPrefix(r.err.Error(), `instance "p41" holds USD 20.00 for 2026-11-05..2026-11-06, and the plan, which reads this machine's record alone, could not say that this figure replaces it.`) || len(r.fc.applied) != 0 {
		t.Errorf("--confirm over another machine's entry = %v, applying %d streams", r.err, len(r.fc.applied))
	}

	// Days that overlap theirs without being the same would be skipped.
	r = confirmBooks(t, cluster(entry(5, 7, 20, 0, planNow.Add(-time.Hour))), nil, output.ModeHuman, "y\n", lower...)
	r.refused(t, fmt.Sprintf(msgConfirmOverlaps, "p41", "USD 20.00", "2026-11-05..2026-11-07", "2026-11-05..2026-11-06"), 1)
}

// The newer entry wins, by the clock of the machine it was entered on. One that
// the kernel holds and that is not older is corrected by an entry dated a second
// after it, which the kernel takes: its clock was at that time already.
func TestConfirmIsNewerThanTheKernelsEntry(t *testing.T) {
	for _, ahead := range []time.Duration{0, time.Minute, confirmClockSlack} {
		held := entry(5, 6, 10, 0, planNow.Add(ahead))
		ledger := november(t, func(l *cost.Ledger) {
			if _, err := l.Confirm(costEntry(held)); err != nil {
				t.Fatal(err)
			}
		})
		for _, recorded := range [][]config.KernelConfirmation{nil, {held}} {
			for amount, at := range map[string]time.Time{"10": held.EnteredAt, "10.5": held.EnteredAt.Add(time.Second)} {
				fc := booksCluster(t, checkpointOf(t, ledger, nil), "2026-11-02")
				fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, held)
				r := confirmBooks(t, fc, recorded, output.ModeHuman, "y\n", append([]string{"--amount", amount, "--public-cost", "0"}, novemberDays(5, 6)...)...)
				r.pushed(t)
				got := taken(t, ledger, figuresIn(t, fc.applied[0])).Snapshot().Confirmations
				if want, _ := strconv.ParseFloat(amount, 64); len(got) != 1 || got[0].USD != want || !got[0].EnteredAt.Equal(at) {
					t.Errorf("%s ahead: the kernel holds %+v; want %s, entered at %s", ahead, got, amount, at)
				}
			}
		}
	}
}

// On an instance that never published a first entry says and does what it always
// did, and names its time. The three reads behind that are made as the writer, after the consent.
func TestConfirmOnAnInstanceThatNeverPublishedIsAsItWas(t *testing.T) {
	flags := append([]string{"-y", "--amount", "12.5"}, novemberDays(5, 6)...)
	fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
	r := confirmBooks(t, fc, nil, output.ModeJSON, "", flags...)
	r.pushed(t)
	want := `{"instance":"p41","confirmed":true,"from":"2026-11-05T00:00:00Z","to":"2026-11-06T00:00:00Z","amount":12.5,"currency":"USD","windows":1,"entered_at":"2026-11-16T10:00:00Z"}`
	var got, exp any
	if json.Unmarshal([]byte(r.out), &got) != nil || json.Unmarshal([]byte(want), &exp) != nil || fmt.Sprint(got) != fmt.Sprint(exp) {
		t.Errorf("the result is %s\nwant %s", r.out, want)
	}
	// The last two are the look beside it, which has nothing to say.
	if want := []string{routes.ConfigMapName, kernel.DefaultCheckpointName, kernel.DefaultConfirmationsName, routes.ConfigMapName, kernel.DefaultCheckpointName}; !slices.Equal(fc.mapReads, want) || r.errb != "" {
		t.Errorf("it read %q and said %q; want %q", fc.mapReads, r.errb, want)
	}
	if b := planBooks(t, nil, flags[1:]...); len(b.Facts) != 3 {
		t.Errorf("the plan holds %d facts; want the confirmation, the write and the route: %+v", len(b.Facts), b.Facts)
	}

	// No read may fail quietly: what it would have said is not known.
	for _, name := range []string{routes.ConfigMapName, kernel.DefaultCheckpointName, kernel.DefaultConfirmationsName} {
		fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
		fc.configMapErrs = map[string]error{name: fmt.Errorf("configmaps %q: %w", name, tkube.ErrForbidden)}
		r := confirmBooks(t, fc, nil, output.ModeHuman, "", flags...)
		if !errors.Is(r.err, tkube.ErrForbidden) || !strings.Contains(r.err.Error(), "Nothing was written") || len(fc.applied) != 0 {
			t.Errorf("a refused read of %s = %v, applying %d streams", name, r.err, len(fc.applied))
		}
	}
	// A no reads nothing.
	fc = booksCluster(t, "", "")
	if r := confirmBooks(t, fc, nil, output.ModeHuman, "n\n", flags[1:]...); r.err != nil || len(fc.mapReads) != 0 || len(fc.applied) != 0 {
		t.Errorf("a declined push = %v, after reading %q", r.err, fc.mapReads)
	}
}

// publicConfirmRefusalsNameThePlan are TestNonInteractiveRefusalsNameThePlan's
// rows for the three figures that --yes does not cover (ADR 0026 decision 10),
// each of which a plan's digest confirms.
func publicConfirmRefusalsNameThePlan(t *testing.T) {
	books := func() *fakeCluster { return booksCluster(t, checkpointOf(t, november(t, nil), nil), "2026-11-02") }
	held := []config.KernelConfirmation{entry(5, 6, 20, 0, planNow.Add(-time.Hour))}
	for _, row := range []struct {
		name     string
		recorded []config.KernelConfirmation
		flags    []string
		has      string
	}{
		{"a public part and no terminal", nil, []string{"--amount", "20", "--public-cost", "15"}, "a --public-cost above 0 does not count"},
		{"a public part with --yes", nil, []string{"-y", "--amount", "20", "--public-cost", "15"}, "a --public-cost above 0 does not count"},
		{"over twice the count", nil, []string{"-y", "--amount", "21", "--public-cost", "0"}, "is more than twice the USD 10.00 that TechnoCore counted"},
		{"a lowering correction", held, []string{"-y", "--amount", "10", "--public-cost", "0"}, "This correction lowers what counts"},
	} {
		flags := append(slices.Clone(row.flags), novemberDays(5, 6)...)
		r := confirmBooks(t, books(), row.recorded, output.ModeHuman, "", flags...)
		if r.err == nil || !strings.Contains(r.err.Error(), row.has) || !strings.HasSuffix(r.err.Error(), consentSuffix) || exitCodeOf(r.err) != 2 || len(r.fc.applied) != 0 {
			t.Errorf("%s = %v (exit %d), applying %d streams", row.name, r.err, exitCodeOf(r.err), len(r.fc.applied))
		}
		planned := slices.DeleteFunc(flags, func(f string) bool { return f == "-y" })
		confirmBooks(t, books(), row.recorded, output.ModeHuman, "", append(planned, "--confirm")...).pushed(t)
	}
}
