package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// m3b8bGateRecord is a record whose writer and reader are on the routes
// given, with no reader recorded: the reader's state is none wherever the
// reader has a route. Only the routes are read here, never checked.
func m3b8bGateRecord(writer, reader config.Route) *config.InstanceMetadata {
	return &config.InstanceMetadata{Name: "atlas", Identity: &config.Identity{Roles: []config.DeviceRole{
		{Role: config.RoleWriter, Route: writer}, {Role: config.RoleReader, Route: reader},
	}}}
}

// ADR 0024 M3b.8, decision 5.1: the reader gate of every command whose plan
// reads the cluster refuses an interactive run whose reader is present and
// not verified, before anything is opened, in its own words, and lets an
// instance with no reader route through to the summary; --yes is never
// refused. Beside every gate's remedy, the clause names the other runs that
// get past it, only where they do: --yes where it reads as a writer that
// can make the command's reads (the cluster commands where this machine
// opens the writer, the others where googleAPIRefused does not refuse the
// record), and a terminal where, besides, the instance has no reader route
// and the refused run was not in one.
func TestM3b8bTheReaderGateSaysWhatGetsPast(t *testing.T) {
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance("atlas"); err != nil {
		t.Fatal(err)
	}
	initRemedy := "run 'farcast reader init atlas', the printed Cloud Shell script, 'farcast reader record' and 'farcast reader grant'"
	for _, row := range []struct {
		name    string
		meta    *config.InstanceMetadata
		command string
		m       consentMode
		want    string
	}{
		{"kernel deploy in a terminal, fallback 3", m3b8bGateRecord(config.RouteGoogleMadeKey, config.RouteUploadedKey), "kernel deploy", consentAsk,
			fmt.Sprintf(msgAskNeedsReader, "kernel deploy", "atlas", "none", initRemedy, ", or run it with --yes")},
		{"kernel deploy in a terminal, a writer that may not call Google", m3b8bGateRecord(config.RouteUploadedKey, config.RouteUploadedKey), "kernel deploy", consentAsk,
			fmt.Sprintf(msgAskNeedsReader, "kernel deploy", "atlas", "none",
				"run 'farcast reader init atlas', the printed Cloud Shell script and 'farcast reader record'; 'farcast reader grant atlas' verifies it from M3b.17, when the writer on the uploaded-key route opens", "")},
		{"storage key pin in a terminal, the certificate writer", m3b8bGateRecord(config.RouteCertificate, config.RouteUploadedKey), "storage key pin", consentAsk,
			fmt.Sprintf(msgAskNeedsReader, "storage key pin", "atlas", "none", initRemedy, ", or run it with --yes")},
		// Since ADR 0024 M3b.11 the certificate writer makes build's plan's
		// Google reads after consent, so --yes gets past (E6).
		{"build in a terminal, the certificate writer", m3b8bGateRecord(config.RouteCertificate, config.RouteUploadedKey), "build", consentAsk,
			fmt.Sprintf(msgAskNeedsReader, "build", "atlas", "none", initRemedy, ", or run it with --yes")},
		{"kernel deploy --plan, fallback 3", m3b8bGateRecord(config.RouteGoogleMadeKey, config.RouteUploadedKey), "kernel deploy", consentPlan,
			fmt.Sprintf(msgPlanNeedsReader, "kernel deploy", "--plan", "atlas", "none", initRemedy, ", or run it with --yes")},
		{"kernel deploy --confirm, no reader route", m3b8bGateRecord(config.RouteGoogleMadeKey, config.RouteNone), "kernel deploy", consentConfirm,
			fmt.Sprintf(msgPlanNeedsReader, "kernel deploy", "--confirm", "atlas", "none", initRemedy, ", or run it with --yes or in a terminal")},
		{"storage key rotate --plan, no reader route, a writer this machine does not open", m3b8bGateRecord(config.RouteUploadedKey, config.RouteNone), "storage key rotate", consentPlan,
			fmt.Sprintf(msgPlanNeedsReader, "storage key rotate", "--plan", "atlas", "none",
				"run 'farcast reader init atlas', the printed Cloud Shell script and 'farcast reader record'; 'farcast reader grant atlas' verifies it from M3b.17, when the writer on the uploaded-key route opens", "")},
		{"kernel deploy in a terminal, no reader route", m3b8bGateRecord(config.RouteGoogleMadeKey, config.RouteNone), "kernel deploy", consentAsk, ""},
		{"kernel deploy --yes", m3b8bGateRecord(config.RouteGoogleMadeKey, config.RouteUploadedKey), "kernel deploy", consentYes, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			err := requireGrantedReader(dir, row.meta, row.command, row.m)
			if row.want == "" {
				if err != nil {
					t.Fatalf("the gate refused %v; want it passed", err)
				}
				return
			}
			var r *refusal
			if err == nil || err.Error() != row.want || !errors.As(err, &r) || !errors.Is(err, errCredentialMissing) {
				t.Fatalf("the gate = %v\nwant %q, credential_missing", err, row.want)
			}
		})
	}
	t.Run("run", func(t *testing.T) {
		gmk := m3b8bGateRecord(config.RouteGoogleMadeKey, config.RouteUploadedKey)
		if err, want := runReaderGate(dir, gmk, consentAsk), fmt.Sprintf(msgRunNeedsReaderAsk, "atlas", "none", initRemedy, ", or run it with --yes"); err == nil || err.Error() != want {
			t.Errorf("run's gate in a terminal = %v\nwant %q", err, want)
		}
		none := m3b8bGateRecord(config.RouteGoogleMadeKey, config.RouteNone)
		if err, want := requireRunReader(dir, none), fmt.Sprintf(msgRunNeedsReader, "atlas", "none", initRemedy, ", or run it with --yes or in a terminal"); err == nil || err.Error() != want {
			t.Errorf("run's gate under --confirm, no reader route = %v\nwant %q", err, want)
		}
		uploaded := m3b8bGateRecord(config.RouteUploadedKey, config.RouteUploadedKey)
		if err := requireRunReader(dir, uploaded); err == nil || strings.Contains(err.Error(), "--yes") || strings.Contains(err.Error(), "terminal") {
			t.Errorf("run's gate under --confirm, a writer that may not call Google = %v; want no clause", err)
		}
	})
}

// ADR 0024 M3b.8, decision 10: the remedies that name storage key pin are
// keyed on the writer's route. Where this machine opens the writer it is a
// step to run; elsewhere the remedy says what it does and when (writerStep),
// in the pin's refusals of storage deploy and the rotation's pin lines.
func TestM3b8bPinRemediesFollowTheWritersRoute(t *testing.T) {
	cause := errors.New("the cause")
	for _, row := range []struct {
		writer config.Route
		does   string
	}{
		{config.RouteGoogleMadeKey, "'farcast storage key pin atlas' writes it"},
		{config.RouteCertificate, "'farcast storage key pin atlas' writes it"},
		{config.RouteUploadedKey, "'farcast storage key pin atlas' writes it from M3b.17, when the writer on the uploaded-key route opens"},
		{config.RouteNone, "'farcast storage key pin atlas' writes it; it opens the instance's writer, and this machine's record names none; " + deviceAddWriter("atlas")},
	} {
		meta := m3b8bGateRecord(row.writer, config.RouteNone)
		if got := pinStep(meta, "writes it"); got != row.does {
			t.Errorf("the %s writer: pinStep = %q\nwant %q", row.writer, got, row.does)
		}
		line := pinNotWrittenLine(cause, meta)
		if writerOpensHere(meta) {
			if !strings.HasSuffix(line, "Run 'farcast storage key pin atlas', then 'farcast storage key rekey atlas'") {
				t.Errorf("the %s writer's pin line is %q; want the pin named as a step to run", row.writer, line)
			}
		} else if strings.Contains(line, "Run 'farcast storage key pin") || !strings.Contains(line, row.does+"; then 'farcast storage key rekey atlas'") {
			t.Errorf("the %s writer's pin line is %q; want it to say when the pin is written", row.writer, line)
		}
		unwritten := fmt.Errorf(msgDeployPinUnwritten, cause, pinStep(meta, "re-arms it"))
		if want := "the key pin could not be written, so nothing was deployed: the cause. " + strings.Replace(row.does, "writes it", "re-arms it", 1); unwritten.Error() != want {
			t.Errorf("the %s writer's deploy refusal is %q\nwant %q", row.writer, unwritten, want)
		}
	}
}

// ADR 0024 M3b.8, decision 9: the Usage of each command whose plan reads
// the cluster says what an interactive run does (its plan read as the
// reader before the question, or a summary of the record where there is no
// reader route, the writer only after the yes, --yes the writer's consent),
// and names the writer by its route, never as "the installer service
// account"; --yes's help says it is the writer's consent.
func TestM3b8bUsageSaysWhenTheWriterOpens(t *testing.T) {
	for _, c := range []Command{&kernelDeployCommand{}, &storageDeployCommand{}, &buildCommand{}, &runCommand{}, &keyPinCommand{}, &keyRotateCommand{}} {
		usage := strings.Join(strings.Fields(c.Usage()), " ")
		for _, want := range []string{
			"on the certificate route, this machine's writer certificate",
			"the installer's key in credentials.yaml",
			"no reader route",
			"--yes is the writer's consent",
		} {
			if !strings.Contains(usage, want) {
				t.Errorf("%s's usage does not say %q:\n%s", c.Name(), want, usage)
			}
		}
		if strings.Contains(usage, "installer service account") {
			t.Errorf("%s's usage names the installer service account:\n%s", c.Name(), usage)
		}
		fs := commandFlags(c)
		if f := fs.Lookup("yes"); f == nil || !strings.HasPrefix(f.Usage, "the writer's consent") {
			t.Errorf("%s's --yes help does not say it is the writer's consent", c.Name())
		}
	}
	if !strings.Contains(strings.Join(strings.Fields((&keyPinCommand{}).Usage()), " "), "it answers the raise's question and the ones --replace asks") {
		t.Error("storage key pin's usage does not say --yes covers the raise's question and --replace's")
	}
	// Review round 7: storage key pin's Usage names the hand-over question
	// an interactive run asks when the pin already matches this keyring
	// (msgKeyPinHand), and no longer says --yes never covers --replace's
	// lowering, which the same text says --yes answers.
	if pin := strings.Join(strings.Fields((&keyPinCommand{}).Usage()), " "); !strings.Contains(pin, "when the pin there already matches this keyring, whether to hand it to the keyholder replicas") ||
		strings.Contains(pin, "--yes never covers that") {
		t.Error("storage key pin's usage does not name the hand-over question, or still says --yes never covers --replace's lowering")
	}
	// Review round 8 (K8-4): after a yes to the hand-over question nothing is
	// written, so the Usage says the pin is written only if the plan decided
	// one, and --confirm writes it only if its plan writes one.
	if pin := strings.Join(strings.Fields((&keyPinCommand{}).Usage()), " "); !strings.Contains(pin, "writes the pin the plan decided, if it decided one, once, as --confirm does, and hands it to the replicas") ||
		!strings.Contains(pin, "writes the pin once, if its plan writes one, at the version the plan read") {
		t.Error("storage key pin's usage says a pin is written after the yes, or under --confirm, whether or not the plan decided one")
	}
	// Review rounds 9 to 11 (R9-1, R10-1, F1): on an instance with no reader
	// route the writer reads the pin after the yes and raises it, or, with
	// --replace below the pin, asks then whether to lower it; on either route
	// a lowered pin's one question lowers the replicas with it; with
	// --replace and a keyring not behind the pin, a replica found enforcing
	// another pin is replaced only after a question of its own, asked after
	// the writer opens, and a no hands the pin to none.
	pinUsage := strings.Join(strings.Fields((&keyPinCommand{}).Usage()), " ")
	for _, want := range []string{
		"On an instance with no reader route it asks from this keyring alone; after the yes the writer reads the pin and raises it, or, with --replace below the pin, says so and asks then whether to lower it.",
		"On either route, when the pin itself is lowered, that one question lowers the replicas with it;",
		"with --replace and a keyring not behind the pin, a replica found enforcing a pin the one written does not contain (one that requires or retires a key it does not) is replaced only after a question of its own, asked after the writer opens, and a no there hands the pin to none and prints no result; a replica below the pin written is raised to it, with no question.",
	} {
		if !strings.Contains(pinUsage, want) {
			t.Errorf("storage key pin's usage does not say %q", want)
		}
	}
	if strings.Contains(pinUsage, "asked after the write,") || strings.Contains(pinUsage, "the writer reads and raises the pin after the yes") {
		t.Error("storage key pin's usage keeps a sentence review rounds 10 and 11 found false")
	}
	// Fix round 2 (Q11): what kernel deploy and storage deploy read before
	// they ask with a reader route and after the yes on an instance with
	// none; and an interactive run prints its usual lines, the gate's and
	// the plan's, and asks. Since ADR 0024 M3b.9 the registry a record does
	// not name is created only after consent, in every run, where M3b.8 said
	// a --yes run ensured it first and an interactive one before it asked.
	for _, c := range []struct {
		name string
		cmd  Command
	}{{"kernel deploy", &kernelDeployCommand{}}, {"storage deploy", &storageDeployCommand{}}, {"ai deploy", &aiDeployCommand{}}} {
		usage := strings.Join(strings.Fields(c.cmd.Usage()), " ")
		for _, want := range []string{
			"before it asks anything with a reader route, and after the yes on an instance with none (install's record)",
			"On an instance that records no registry, its plan names one to be created: nothing is looked up, the image is pushed or built, and the registry is created only once the deploy is confirmed, in every run",
			"prints its usual lines and asks",
		} {
			if !strings.Contains(usage, want) {
				t.Errorf("%s's usage does not say %q:\n%s", c.name, want, usage)
			}
		}
	}
}

// ADR 0024 M3b.8 (fix round 5, W2: K-R5-4, F-R5-6, F-R5-1): the help names
// what writerReadyHere refuses first since fix round 4 (V3), before the
// installer key's stat. askUsage, which build's, kernel deploy's and storage
// deploy's Usage carry whole, says that in a terminal the command first
// refuses a writer this machine could not open, naming the recorded
// endpoint, the record and cluster-ca.crt, in that order, before the stat of
// credentials.yaml, and all of it before the reader is opened or anything
// is asked; it still prints its usual lines and asks. storage key rotate's
// Usage names, in the sentence of what a run with a keyholder deployed
// refuses before anything is opened, an endpoint the rule refuses and a
// cluster-ca.crt that cannot be read beside the writer's route and key.
func TestM3b8bUsageNamesTheWritersFirstRefusals(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	ask := flat(askUsage)
	endpoint, ca, key := strings.Index(ask, "the recorded endpoint"), strings.Index(ask, "cluster-ca.crt"), strings.Index(ask, "a stat of credentials.yaml")
	if endpoint < 0 || ca < endpoint || key < ca {
		t.Errorf("askUsage does not name the recorded endpoint, then cluster-ca.crt, then the stat of credentials.yaml:\n%s", ask)
	}
	for _, want := range []string{
		"it first refuses a writer this machine could not open",
		"before the reader is opened or anything is asked",
		"prints its usual lines and asks",
	} {
		if !strings.Contains(ask, want) {
			t.Errorf("askUsage does not say %q:\n%s", want, ask)
		}
	}
	for _, c := range []Command{&buildCommand{}, &kernelDeployCommand{}, &storageDeployCommand{}} {
		if !strings.Contains(flat(c.Usage()), ask) {
			t.Errorf("%s's usage does not carry askUsage whole", c.Name())
		}
	}
	rotate := flat((&keyRotateCommand{}).Usage())
	var refused string
	for s := range strings.SplitSeq(rotate, ". ") {
		if strings.HasPrefix(s, "With a keyholder deployed") && strings.Contains(s, "refused before anything is opened") {
			refused = s
		}
	}
	for _, want := range []string{
		"in every run but --plan and --confirm",
		"an endpoint the rule refuses",
		"a cluster-ca.crt that cannot be read",
		"a writer route this machine does not open",
		"a writer key this machine does not hold",
	} {
		if !strings.Contains(refused, want) {
			t.Errorf("storage key rotate's usage does not name %q among what is refused before anything is opened; that sentence is %q", want, refused)
		}
	}
}
