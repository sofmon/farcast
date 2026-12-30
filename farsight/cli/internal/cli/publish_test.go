package cli

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
)

// addFlags are the flags of a first site that nothing stops.
var addFlags = []string{"--app", pubAppAt, "--budget", "10"}

func withFlagsOf(more ...string) []string { return append(slices.Clone(addFlags), more...) }

// Everything that would stop a publish later is refused before the block for the
// public address is shown, because the address costs money from the paste on.
// Nothing is written, in the cluster or on this machine, and the writer's
// credential is not used.
func TestPublishAddRefusesBeforeTheAddress(t *testing.T) {
	month := func(t *testing.T, r *publishRig, edit func(*kernel.Checkpoint)) { r.look(t, r.spent(t, 12), edit) }
	other := func(d *routes.Document) {
		d.Routes[0].Paths[0].Origin = strings.Repeat("7", len(d.Routes[0].Paths[0].Origin))
	}
	for _, c := range []struct {
		name  string
		flags []string // addFlags when nil
		edit  func(t *testing.T, r *publishRig)
		kind  string
		says  []string
	}{
		{name: "no TechnoCore", kind: kindKernelAbsent, says: []string{"has no TechnoCore", "'farcast kernel deploy atlas'"},
			edit: func(_ *testing.T, r *publishRig) { r.s.Remove("apps/v1", "Deployment", routes.Namespace, "technocore") }},
		{name: "TechnoCore has not looked yet", kind: kindNotCheckpointed, says: []string{"has not written down yet"},
			edit: func(_ *testing.T, r *publishRig) {
				r.s.Remove("v1", "ConfigMap", routes.Namespace, kernel.DefaultCheckpointName)
			}},
		{name: "a checkpoint that cannot be read", kind: kindDocumentUnreadable, says: []string{"TechnoCore's checkpoint cannot be used"},
			edit: func(_ *testing.T, r *publishRig) {
				r.configMap(kernel.DefaultCheckpointName, kernel.CheckpointKey(), "{")
			}},
		{name: "a TechnoCore from before public sites", kind: kindVersionSkew, says: []string{"from before public sites", "'farcast kernel deploy atlas'"},
			edit: func(t *testing.T, r *publishRig) { month(t, r, oldKernel) }},
		{name: "a TechnoCore that stopped looking", kind: kindNotCheckpointed, says: []string{"nobody guards instance \"atlas\"'s costs now"},
			edit: func(t *testing.T, r *publishRig) {
				month(t, r, func(cp *kernel.Checkpoint) {
					cp.Last = r.now.Add(-3 * time.Hour)
					cp.Observed.At = cp.Last
				})
			}},
		{name: "a limit that is not in USD", says: []string{"no cost limit in USD a month"},
			edit: func(_ *testing.T, r *publishRig) {
				r.kernel("serve", "--instance=atlas", "--cost-limit=100", "--cost-currency=EUR", "--cost-period=monthly", "--namespaces=shop")
			}},
		{name: "no route record", kind: kindNotFound, says: []string{"has no route record yet"},
			edit: func(_ *testing.T, r *publishRig) {
				r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
			}},
		{name: "almost at the limit", says: []string{"has already spent USD 135.00 of its limit of USD 150.00", "--cost-limit"},
			edit: func(t *testing.T, r *publishRig) { r.look(t, r.spent(t, 135), nil) }},

		{name: "an application that is not deployed", flags: []string{"--app", "shop/api", "--budget", "10"}, kind: kindNotFound,
			says: []string{"shop/api is not deployed", "'farcast run'"}},
		{name: "an application that is stopped", says: []string{"shop/web has no copy running"},
			edit: func(t *testing.T, r *publishRig) {
				r.app(shopWeb(t, func(d map[string]any) { d["spec"].(map[string]any)["replicas"] = 0 }))
			}},
		{name: "a container that farcast did not write", says: []string{"has a container that farcast does not know beside it"},
			edit: func(t *testing.T, r *publishRig) {
				r.app(shopWeb(t, func(d map[string]any) {
					d["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"] = append(containersOf(d), map[string]any{"name": "helper", "image": "x"})
				}))
			}},
		{name: "a namespace that TechnoCore does not watch", says: []string{"does not watch the namespace shop", "'farcast kernel meter atlas shop'"},
			edit: func(_ *testing.T, r *publishRig) {
				r.kernel("serve", "--instance=atlas", "--cost-limit=100", "--cost-currency=USD", "--cost-period=monthly", "--namespaces=farcast-system")
			}},
		{name: "a namespace with a public application of another repository", flags: []string{"--app", pubAppAt},
			says: []string{"the namespace shop already has a public application from another repository", "https://other.example"},
			edit: func(t *testing.T, r *publishRig) {
				r.open(t, "other.example")
				r.change(t, r.openRecord(t, "other.example"), other)
			}},

		{name: "a hostname that is open", flags: []string{"--app", pubAppAt}, says: []string{"site.example is open already, and leads to shop/web", "'farcast publish check atlas'"},
			edit: func(t *testing.T, r *publishRig) { r.open(t, pubHost) }},
		{name: "certificates that no browser accepts", flags: withFlagsOf("--authority", "google"), says: []string{"google-staging", "--account --authority google"},
			edit: func(t *testing.T, r *publishRig) {
				r.change(t, r.openRecord(t), func(d *routes.Document) {
					d.ACMEAccount = "https://dv.acme-v02.test-api.pki.goog/account/1234"
				})
			}},
		{name: "an account whose key is on another machine", kind: kindCredentialMissing, says: []string{"is not on this machine", "rekey atlas --account"},
			edit: func(t *testing.T, r *publishRig) { r.record(t, r.openRecord(t)) }},

		{name: "no budget", flags: []string{"--app", pubAppAt}, says: []string{"needs a budget", "--budget 10 is a good start"}},
		{name: "a second budget", flags: withFlagsOf("--mbps", "20"), says: []string{"has a public budget already: USD 10.00 a month and 10 megabits a second", "'farcast publish budget atlas"},
			edit: func(t *testing.T, r *publishRig) { r.open(t, "other.example") }},
		{name: "a public side that is closed", flags: []string{"--app", pubAppAt}, says: []string{"is closed (", "'farcast publish budget atlas"},
			edit: func(t *testing.T, r *publishRig) {
				r.open(t, "other.example")
				month(t, r, func(cp *kernel.Checkpoint) {
					cp.Public = &kernel.PublicLedger{Published: true, State: lease.Closed, Reason: kernel.StopReasonPublicBudget, Month: "2026-11", Day: "2026-11-16"}
				})
			}},
		{name: "an entrance without a copy", flags: []string{"--app", pubAppAt}, says: []string{"the visitors' entrance of instance \"atlas\" has no copy"},
			edit: func(t *testing.T, r *publishRig) {
				r.open(t, "other.example")
				r.entrance(0)
			}},
		{name: "a budget that the month has used", says: []string{"a budget of USD 10.00 would open nothing", "USD 10.40 of it is used or promised to visitors already", "--budget 10.41"},
			edit: func(t *testing.T, r *publishRig) {
				// Sites were open this month, and all are closed.
				closed, err := routes.Rescue(nil, routes.Known{Today: r.now, Revision: 3}).Marshal()
				if err != nil {
					t.Fatal(err)
				}
				r.record(t, string(closed))
				month(t, r, func(cp *kernel.Checkpoint) {
					cp.Public = &kernel.PublicLedger{Month: "2026-11", Day: "2026-11-16", MonthUSD: 10.4}
				})
			}},
		{name: "a budget that does not fit below the limit", flags: []string{"--app", pubAppAt, "--budget", "60"},
			says: []string{"90% of the limit of USD 150.00", "shop/web", "entrance", "public data", "--cost-limit", "take a budget of at most USD", "--budget "}},
		{name: "no budget fits", kind: "", says: []string{"no budget fits below this limit"},
			edit: func(t *testing.T, r *publishRig) {
				r.kernel(kernelArguments("40")...)
				r.keep(t, func(m *config.InstanceMetadata) { m.Kernel.Limit = 40 })
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPublishRig(t)
			if c.edit != nil {
				c.edit(t, r)
			}
			before := r.kept(t)
			flags := c.flags
			if flags == nil {
				flags = addFlags
			}
			got := r.run(t, output.ModeHuman, r.adder(t, flags...), []string{writeName, pubURL}, []string{pubLine + "\n"})
			if got.err == nil {
				t.Fatalf("not refused:\n%s%s", got.stdout, got.stderr)
			}
			for _, w := range c.says {
				if !strings.Contains(got.err.Error(), w) {
					t.Errorf("the refusal does not say %q: %v", w, got.err)
				}
			}
			if kind := kindOf(classified(got.err)); kind != cmpKind(c.kind) {
				t.Errorf("its kind is %q, want %q", kind, cmpKind(c.kind))
			}
			if got.stdout != "" || strings.Contains(got.stderr, "Cloud Shell") {
				t.Errorf("it printed before it refused:\n%s%s", got.stdout, got.stderr)
			}
			if after := r.kept(t); after.Public != nil || !after.UpdatedAt.Equal(before.UpdatedAt) {
				t.Errorf("it changed this machine's record: %+v", after.Public)
			}
			r.quiet(t)
		})
	}
}

// cmpKind is the kind of a refusal that names none.
func cmpKind(k string) string {
	if k == "" {
		return output.KindInternal
	}
	return k
}

// What the line itself says is refused before anything of the instance is read.
func TestPublishAddReadsItsLineFirst(t *testing.T) {
	dir := config.Dir(t.TempDir())
	for _, c := range []struct {
		args, flags []string
		says        string
	}{
		{nil, addFlags, "takes an instance and an address"},
		{[]string{writeName}, addFlags, "takes an instance and an address"},
		{[]string{writeName, pubURL, "more"}, addFlags, "takes an instance and an address"},
		{[]string{writeName, "http://site.example"}, addFlags, "https"},
		{[]string{writeName, "https://site.example/shop"}, addFlags, "path"},
		{[]string{writeName, "https://203.0.113.7"}, addFlags, ""},
		{[]string{writeName, pubURL}, []string{"--budget", "10"}, "needs --app <namespace>/<application>"},
		{[]string{writeName, pubURL}, []string{"--app", "web"}, "<namespace>/<application>"},
		{[]string{writeName, pubURL}, []string{"--app", "farcast-system/fatline"}, "parts of the system"},
		{[]string{writeName, pubURL}, []string{"--app", "kube-system/dns"}, "parts of the system"},
		{[]string{writeName, pubURL}, []string{"--app", "shop/Web"}, ""},
		{[]string{writeName, pubURL}, withFlagsOf("--authority", "other"), "--authority is one of"},
		{[]string{writeName, pubURL}, withFlagsOf("--yes"), "cannot be run with --yes"},
		{[]string{writeName, pubURL}, withFlagsOf("--plan", "--yes"), msgConsentExclusive},
		{[]string{writeName, pubURL}, withFlagsOf("--plan", "--setup-only"), "--plan and --confirm never do that part"},
		{[]string{writeName, pubURL}, withFlagsOf("--confirm", sampleDigest, "--address-line", pubLine), "--plan and --confirm never do that part"},
		{[]string{writeName, pubURL}, addFlags, "The rest needs one to confirm"},
	} {
		env, out, errb := testEnvBoth(dir, output.ModeHuman)
		reads := observeConfigReads(t)
		err := withFlags(t, &publishAddCommand{}, c.flags...).Run(t.Context(), env, c.args)
		var ue *usageError
		if !errors.As(err, &ue) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%q %q: %v; want a usage error with %q", c.args, c.flags, err, c.says)
		}
		if got := reads(); len(got) != 0 || out.Len()+errb.Len() != 0 {
			t.Errorf("%q %q: read %q and printed %s%s", c.args, c.flags, got, out, errb)
		}
	}
}

func TestPublishBudgetIsWhatWasWritten(t *testing.T) {
	for in, want := range map[string]int64{"10": 1000, "12.5": 1250, "12.50": 1250, "0.01": 1, " 7 ": 700, "010": 1000,
		"": 0, "0": 0, "0.00": 0, "-1": 0, "+1": 0, "1e3": 0, "10.": 0, ".5": 0, "10.123": 0, "10,5": 0, "0x10": 0, "NaN": 0,
		"99999999999": 0, "99999999999999999999999": 0} {
		if got, err := publishBudget(in); got != want || (err == nil) != (want > 0) {
			t.Errorf("%q: %d, %v; want %d", in, got, err, want)
		}
	}
	for in, want := range map[string]int{"10": 10, "1": 1, "0": 0, "-5": 0, "10.5": 0, "": 0, "1000000": 0} {
		if got, err := publishSpeed(in); got != want || (err == nil) != (want > 0) {
			t.Errorf("speed %q: %d, %v; want %d", in, got, err, want)
		}
	}
}

// An instance whose reader is not granted is refused in every mode, also with a
// terminal, and the refusal does not offer --yes.
func TestPublishNeedsAGrantedReader(t *testing.T) {
	for _, more := range [][]string{nil, {"--setup-only"}, {"--plan"}} {
		r := newPublishRig(t)
		r.keep(t, func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} })
		got := r.run(t, output.ModeHuman, r.adder(t, withFlagsOf(more...)...), []string{writeName, pubURL}, []string{pubLine + "\n"})
		if got.err == nil || kindOf(classified(got.err)) != kindCredentialMissing || !strings.Contains(got.err.Error(), "--yes does not get past this") || !strings.Contains(got.err.Error(), "'farcast reader grant atlas'") {
			t.Errorf("%q: %v", more, got.err)
		}
		if n := len(r.s.Requests()); n != 0 || got.stdout != "" {
			t.Errorf("%q: sent %d requests and printed %q", more, n, got.stdout)
		}
	}
}

// The first site: the block is shown, the line that it prints is asked for, and
// what this machine knows is saved at each step.
func TestPublishAddReservesTheAddressFirst(t *testing.T) {
	r := newPublishRig(t)
	bad := "a1 " + pubNumber + " " + pubName[:12]
	got := r.run(t, output.ModeHuman, r.adder(t, addFlags...), []string{writeName, pubURL}, []string{bad + "\n", pubLine + "\n", "n\n"})
	if got.err != nil {
		t.Fatal(got.err)
	}
	for _, w := range []string{"Reserve the public address of instance \"atlas\" in project proj-test1", "$0.24 a day", pubName, pubWriter} {
		if !strings.Contains(got.stdout, w) {
			t.Errorf("the block's text lacks %q:\n%s", w, got.stdout)
		}
	}
	if strings.Contains(got.stdout, "Then: farcast") {
		t.Error("it says how to go on, and it goes on by itself")
	}
	if !strings.Contains(got.stderr, "Refused: ") || strings.Count(got.stderr, msgAddressPrompt) < 2 || !strings.Contains(got.stderr, "saved the public address "+pubNumber) {
		t.Errorf("the questions:\n%s", got.stderr)
	}
	known, ok := r.kept(t).Public.Of(pubName)
	if !ok || !known.Line || known.Address != pubNumber {
		t.Errorf("this machine keeps %+v", known)
	}
	r.quiet(t)

	// The next run has the line, so it shows no block and asks for none.
	got = r.run(t, output.ModeHuman, r.adder(t, addFlags...), []string{writeName, pubURL}, []string{"n\n"})
	if got.err != nil || got.stdout != "" || strings.Contains(got.stderr, msgAddressPrompt) {
		t.Errorf("the next run: %v\n%s%s", got.err, got.stdout, got.stderr)
	}
}

// The block may have been pasted when the run ends, so it is noted before it is
// shown, and the next run shows the same one.
func TestTheAddressBlockIsNotedBeforeItIsShown(t *testing.T) {
	r := newPublishRig(t)
	first := r.run(t, output.ModeHuman, r.adder(t, addFlags...), []string{writeName, pubURL}, []string{})
	if first.err == nil || !strings.Contains(first.err.Error(), "no line was given. The address may be reserved now") {
		t.Fatalf("without a line: %v", first.err)
	}
	if known, ok := r.kept(t).Public.Of(pubName); !ok || known.Line {
		t.Errorf("this machine keeps %+v", known)
	}
	second := r.run(t, output.ModeHuman, r.adder(t, addFlags...), []string{writeName, pubURL}, []string{})
	if second.stdout != first.stdout || second.stdout == "" {
		t.Errorf("the second block is another one:\n%s\n%s", first.stdout, second.stdout)
	}

	// A block that did not reach the reader is noted all the same.
	r = newPublishRig(t)
	env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
	env.Out, env.Printer = failingWriter{}, &output.Printer{Mode: output.ModeHuman, Out: failingWriter{}, Err: io.Discard}
	if err := r.adder(t, withFlagsOf("--setup-only")...).Run(t.Context(), env, []string{writeName, pubURL}); err == nil {
		t.Error("a block that was not written is not an error")
	}
	if _, ok := r.kept(t).Public.Of(pubName); !ok {
		t.Error("it was not noted")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("no reader") }

// A script does the first half in two runs, without a terminal.
func TestPublishAddSetupOnly(t *testing.T) {
	for _, mode := range []output.Mode{output.ModeJSON, output.ModeHuman} {
		r := newPublishRig(t)
		args := []string{writeName, pubURL}
		got := r.run(t, mode, r.adder(t, withFlagsOf("--setup-only")...), args, nil)
		if got.err != nil || got.stderr != "" {
			t.Fatalf("%v\n%s", got.err, got.stderr)
		}
		want, err := setupblock.ReserveAddress(setupblock.Instance{Project: "proj-test1", WriterAccount: pubWriter}, setupblock.PublicAddress{Name: pubName, Region: "us-central1"})
		if err != nil {
			t.Fatal(err)
		}
		if mode == output.ModeJSON {
			if d := printedAs[addressSetup](t, got.stdout); d.Block != want.Text || d.SHA256 != want.SHA256 || d.AddressName != pubName || d.Address != "" || d.Instance != writeName {
				t.Errorf("the document is %+v", d)
			}
		} else if !strings.Contains(got.stdout, "\n\n"+want.Text) || !strings.Contains(got.stdout, "farcast publish add atlas https://site.example --app shop/web … --setup-only --address-line") {
			t.Errorf("the text is\n%s", got.stdout)
		}

		// The line comes from stdin, with the end of line that a pipe leaves.
		c := r.adder(t, withFlagsOf("--setup-only", "--address-line", "-")...)
		env, out, errb := testEnvBoth(r.dir, mode)
		env.In = strings.NewReader(pubLine + "\n")
		if err := c.Run(t.Context(), env, args); err != nil {
			t.Fatal(err)
		}
		if mode == output.ModeJSON {
			if d := printedAs[addressSetup](t, out.String()); d.Address != pubNumber || d.Block != "" {
				t.Errorf("the document is %+v", d)
			}
		} else if !strings.Contains(out.String(), "saved the public address "+pubNumber) {
			t.Errorf("the text is %s", out)
		}
		if known, _ := r.kept(t).Public.Of(pubName); !known.Line || errb.Len() != 0 {
			t.Errorf("this machine keeps %+v, and it said %s", known, errb)
		}
		r.quiet(t)
	}
}

func TestAnAddressLineThatIsRefused(t *testing.T) {
	r := newPublishRig(t)
	args := []string{writeName, pubURL}
	give := func(line string) answered {
		return r.run(t, output.ModeJSON, r.adder(t, withFlagsOf("--setup-only", "--address-line", line)...), args, nil)
	}
	if got := give(pubLine); got.err == nil || !strings.Contains(got.err.Error(), "has not shown a block") {
		t.Errorf("before any block: %v", got.err)
	}
	if got := r.run(t, output.ModeJSON, r.adder(t, withFlagsOf("--setup-only")...), args, nil); got.err != nil {
		t.Fatal(got.err)
	}
	for _, c := range []struct{ line, field, reason string }{
		{"a1 203.0.113.7 qqqqqqqqqqqqqqqq", setupblock.FieldAddressName, setupblock.ReasonMismatch},
		{"a1 10.0.0.1 " + pubName, setupblock.FieldAddress, setupblock.ReasonShape},
	} {
		got := give(c.line)
		var refused *lineRefusedError
		if !errors.As(got.err, &refused) || refused.refusal.Field != c.field || refused.refusal.Reason != c.reason || !strings.HasSuffix(got.err.Error(), "Nothing was saved") {
			t.Errorf("%q: %v", c.line, got.err)
		}
	}
	if known, _ := r.kept(t).Public.Of(pubName); known.Line {
		t.Error("a refused line was saved")
	}

	// A public instance keeps its address.
	r.open(t, "other.example")
	r.record(t, r.openRecord(t, "other.example"))
	c := r.adder(t, "--app", pubAppAt, "--setup-only")
	if got := r.run(t, output.ModeHuman, c, args, nil); got.err == nil || !strings.Contains(got.err.Error(), "has a public site already") {
		t.Errorf("on an instance with a site: %v", got.err)
	}
}

// A release that began while the operator was in Cloud Shell stops the run, and
// nothing brings the instance's record back to life.
func TestAReleaseDuringThePasteStopsThePublish(t *testing.T) {
	r := newPublishRig(t)
	c := r.adder(t, addFlags...)
	env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
	setInteractive(t, true)
	env.In = readerFunc(func(p []byte) (int, error) {
		r.keep(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
		return copy(p, pubLine+"\n"), nil
	})
	if err := c.Run(t.Context(), env, []string{writeName, pubURL}); !errors.Is(err, errReleasing) {
		t.Errorf("%v; want the refusal of an instance that is being released", err)
	}
	if known, _ := r.kept(t).Public.Of(pubName); known.Line {
		t.Error("the line was saved")
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// A stop during the question ends the run and says what may cost money now.
func TestAStopDuringThePasteSaysWhatCosts(t *testing.T) {
	r := newPublishRig(t)
	ctx, stop := context.WithCancel(t.Context())
	env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
	setInteractive(t, true)
	env.In = readerFunc(func([]byte) (int, error) {
		stop()
		<-ctx.Done()
		select {} // a terminal's read does not end with the context
	})
	err := r.adder(t, addFlags...).Run(ctx, env, []string{writeName, pubURL})
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "The address may be reserved now") {
		t.Errorf("%v", err)
	}
}

// The name of the address comes from the record when it has one, and then from
// the last block that this machine showed.
func TestWhichAddressAFirstSiteUses(t *testing.T) {
	at := func(names ...string) *config.Public {
		p := new(config.Public)
		for i, n := range names {
			p.Show(n, planNow.Add(time.Duration(i)*time.Minute))
		}
		return p
	}
	for _, c := range []struct {
		record      string
		public      *config.Public
		name, other string
	}{
		{"", nil, "", ""},
		{"", at("one4aaaa"), "one4aaaa", ""},
		{"", at("one4aaaa", "two4aaaa"), "two4aaaa", ""},
		{"rec4aaaa", nil, "rec4aaaa", ""},
		{"rec4aaaa", at("rec4aaaa"), "rec4aaaa", ""},
		{"rec4aaaa", at("rec4aaaa", "two4aaaa"), "rec4aaaa", "two4aaaa"},
	} {
		if name, other := addressName(&routes.Document{AddressName: c.record}, c.public); name != c.name || other != c.other {
			t.Errorf("%q and %+v: %q, %q; want %q, %q", c.record, c.public, name, other, c.name, c.other)
		}
	}
}

func TestDrawAddressName(t *testing.T) {
	shape := regexp.MustCompile(`^[a-z][a-z0-9]{15}$`)
	seen := map[string]bool{}
	src := rand.NewChaCha8([32]byte{1})
	for range 200 {
		name, err := drawAddressName(src)
		if err != nil || !shape.MatchString(name) {
			t.Fatalf("%q, %v", name, err)
		}
		if _, err := setupblock.ReserveAddress(setupblock.Instance{Project: "proj-test1", WriterAccount: pubWriter}, setupblock.PublicAddress{Name: name, Region: "us-central1"}); err != nil {
			t.Fatalf("the block does not take %q: %v", name, err)
		}
		seen[name] = true
	}
	if len(seen) != 200 {
		t.Errorf("only %d different names", len(seen))
	}
	// A byte outside the last whole round is thrown away: 252 of 256 for the 36
	// characters, 234 for the 26 letters.
	if name, _ := drawAddressName(io.MultiReader(strings.NewReader("\xea\xff\x00\xfc\xff"), &counting{next: 1})); name != "abcdefghijklmnop" {
		t.Errorf("drew %q", name)
	}
	if _, err := drawAddressName(strings.NewReader("abc")); err == nil {
		t.Error("a source that ends is no error")
	}
}

// What the sum counts is every application, also one that is not metered yet by
// this machine's record, and the application itself once.
func TestTheSumOfAFirstSite(t *testing.T) {
	r := newPublishRig(t)
	r.app(deployment("shop", "api", 2, nil, nil, map[string]any{"name": "api", "image": "x", "resources": requestsFor("500m", "512Mi")}))
	c := r.adder(t, "--app", pubAppAt, "--budget", "10")
	c.ensureDefaults()
	env, _, _ := testEnvBoth(r.dir, output.ModeHuman)
	meta := r.kept(t)
	rd, err := c.newReader(clusterRef{Dir: r.dir, Meta: meta})
	if err != nil {
		t.Fatal(err)
	}
	req, err := c.request([]string{writeName, pubURL})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.prepare(t.Context(), env, rd, kube.Reader, meta, req)
	if err != nil || len(p.refused) != 0 {
		t.Fatal(err, p.refused)
	}
	var lines []string
	for _, it := range p.decision.sum.standing.Items {
		lines = append(lines, it.Name)
	}
	if n := slices.Index(lines, "shop/web"); n < 0 || slices.Contains(lines[n+1:], "shop/web") || !slices.Contains(lines, "shop/api") {
		t.Errorf("the sum's lines are %q", lines)
	}
	if !p.decision.first || !p.decision.workload.firstOfApp || p.decision.mbps != defaultMbps || p.decision.authority.Name != defaultAuthority || p.side.uid != planSystemUID {
		t.Errorf("decided %+v", p.decision)
	}
	if cost.LevelOK.ClosesPublic() {
		t.Error("the test's own level closes a site")
	}
}
