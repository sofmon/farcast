package setupblock

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
)

// TestRoleTableIsThePlans pins the role table to the M3b plan's list: the
// writer's container.admin and artifactregistry.admin on the project, its
// storage.admin under the condition, and its serviceAccountUser on the node
// account alone; the reader's clusterViewer and pool viewer; the node
// account's defaultNodeServiceAccount. Each binding is workloadIdentityUser.
func TestRoleTableIsThePlans(t *testing.T) {
	type row struct {
		member      account
		role        string
		on          resource
		conditional bool
	}
	var got []row
	for _, g := range roleTable {
		got = append(got, row{g.member, g.role, g.on, g.conditional})
		if g.shownAs == "" {
			t.Errorf("%s has no title for the guide", g.role)
		}
	}
	want := []row{
		{writerAccount, "roles/container.admin", onProject, false},
		{writerAccount, "roles/artifactregistry.admin", onProject, false},
		{writerAccount, "roles/storage.admin", onProject, true},
		{writerAccount, "roles/iam.serviceAccountUser", onNodeAccount, false},
		{readerAccount, "roles/container.clusterViewer", onProject, false},
		{readerAccount, "roles/iam.workloadIdentityPoolViewer", onProject, false},
		{nodeAccount, "roles/container.defaultNodeServiceAccount", onProject, false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the role table is\n%v\nwant\n%v", got, want)
	}
	if bindingRole != "roles/iam.workloadIdentityUser" {
		t.Errorf("the binding role is %s", bindingRole)
	}
	if want := []string{"iam.googleapis.com", "iamcredentials.googleapis.com", "sts.googleapis.com", "cloudresourcemanager.googleapis.com",
		"container.googleapis.com", "artifactregistry.googleapis.com", "storage.googleapis.com"}; !slices.Equal(setupAPIs, want) {
		t.Errorf("the APIs are %v, want %v", setupAPIs, want)
	}
}

// grantLine is one add-iam-policy-binding line of a block, read back.
type grantLine struct {
	onProject bool   // projects add-iam-policy-binding; else on an account
	resource  string // "$PROJECT", or the account's variable
	member    string
	role      string
	cond      string // --condition=None's None, or the file's variable
}

// grantLines are every add-iam-policy-binding line of a block.
func grantLines(t *testing.T, p parsed) []grantLine {
	t.Helper()
	var out []grantLine
	for _, l := range p.lines {
		if !strings.Contains(l, "add-iam-policy-binding") {
			continue
		}
		w := mustWords(t, l)
		g := grantLine{onProject: strings.Contains(l, " projects add-iam-policy-binding "), resource: wordAfter(w, "add-iam-policy-binding")}
		g.member, _ = flag(w, "--member")
		g.role, _ = flag(w, "--role")
		if c, ok := flag(w, "--condition"); ok {
			g.cond = c
		} else if c, ok := flag(w, "--condition-from-file"); ok {
			g.cond = "file:" + c
		}
		out = append(out, g)
	}
	return out
}

// The writer allowlist (D4's "How it holds"): no block, no guide and no row
// of the role table names workloadIdentityPoolAdmin, serviceAccountAdmin,
// projectIamAdmin or serviceAccountTokenCreator; and, in every block that
// grants, iam.serviceAccountUser is never granted on the project, and is
// granted exactly once, on $NODE_SA, to $WRITER_SA; the writer holds
// exactly the plan's roles, storage.admin under the condition's file; and
// the console guide grants it in one step, on the node account, to the
// writer's email.
func TestWriterAllowlist(t *testing.T) {
	tb := newTestBlocks(t)
	never := []string{"workloadIdentityPoolAdmin", "serviceAccountAdmin", "projectIamAdmin", "serviceAccountTokenCreator"}
	texts := map[string]string{}
	for n, g := range tb.guides() {
		texts[n] = g.Block.Text
	}
	for n, b := range tb.blocks {
		texts[n] = b.Text
	}
	for _, g := range roleTable {
		texts["role table "+g.role] = g.role
	}
	for name, text := range texts {
		for _, r := range never {
			if strings.Contains(text, r) {
				t.Errorf("%s names %s", name, r)
			}
		}
	}
	writer := map[string]string{}
	for _, name := range []string{"setup", "setup-reader", "setup-new", "setup-new-reader", "part", "google-made-key"} {
		users := 0
		for _, g := range grantLines(t, parse(t, name, tb.blocks[name].Text)) {
			if g.role == "roles/iam.serviceAccountUser" {
				users++
				if g.onProject || g.resource != "$NODE_SA" || g.member != "serviceAccount:$WRITER_SA" || g.cond != "None" {
					t.Errorf("%s grants serviceAccountUser other than on the node account to the writer: %+v", name, g)
				}
			}
			if g.member == "serviceAccount:$WRITER_SA" {
				writer[g.role] = g.cond
			}
			if g.onProject && g.role == bindingRole {
				t.Errorf("%s grants %s on the project", name, bindingRole)
			}
		}
		if users != 1 {
			t.Errorf("%s grants serviceAccountUser %d times, want once", name, users)
		}
		want := map[string]string{"roles/container.admin": "None", "roles/artifactregistry.admin": "None",
			"roles/storage.admin": `file:$COND`, "roles/iam.serviceAccountUser": "None"}
		if !reflect.DeepEqual(writer, want) {
			t.Errorf("%s: the writer holds %v, want %v", name, writer, want)
		}
		clear(writer)
	}
	for _, g := range roleTable {
		if g.role == "roles/iam.serviceAccountUser" && (g.on != onNodeAccount || g.member != writerAccount) {
			t.Error("the role table grants serviceAccountUser other than on the node account to the writer")
		}
	}
	// Each guide grants serviceAccountUser in one step, on the node account,
	// to the writer, and in no other step to any principal.
	node, writerEmail := email(tb.inst.NodeAccount, tb.inst.Project), email(tb.inst.WriterAccount, tb.inst.Project)
	for name, guide := range tb.guides() {
		users := 0
		for _, st := range guide.Steps {
			if !slices.ContainsFunc(st.Values, func(v GuideValue) bool { return v.Value == "roles/iam.serviceAccountUser" }) {
				continue
			}
			users++
			var accounts, principals []string
			for _, v := range st.Values {
				switch v.Label {
				case "Account":
					accounts = append(accounts, v.Value)
				case "Principal":
					principals = append(principals, v.Value)
				}
			}
			if !slices.Equal(accounts, []string{node}) || !slices.Equal(principals, []string{writerEmail}) {
				t.Errorf("%s's step %q grants serviceAccountUser on %q to %q, want on the node account to the writer", name, st.Title, accounts, principals)
			}
		}
		if users != 1 {
			t.Errorf("%s grants serviceAccountUser in %d steps, want one", name, users)
		}
	}
}

// R12: a setup block never puts two anchors in one provider, nor two IDs in
// one condition. Two roles naming one provider, two roles naming one role ID,
// one role named twice, and an anchor whose CN is not its role ID are each
// refused before anything is rendered, by every renderer that takes a
// device; so are two providers or two role IDs alike in a revocation. And
// every condition the blocks and the guide render names one ID, the role's.
func TestTwoAnchorsInOneProviderOrTwoIDsInOneConditionAreRefused(t *testing.T) {
	inst := testInstance(t)
	r, w := testAnchor(t, devicekey.Reader), testAnchor(t, devicekey.Writer)
	sameProvider := w
	sameProvider.Provider = r.Provider
	sameID := w
	sameID.RoleID = r.RoleID
	sameID.AnchorDER = testCA(t, r.RoleID.Hex(), true)
	twice := testAnchor(t, devicekey.Reader)
	foreignCN := w
	foreignCN.AnchorDER = testCA(t, r.RoleID.Hex(), true)
	notCA := w
	notCA.AnchorDER = testCA(t, w.RoleID.Hex(), false)
	for name, dev := range map[string]Device{
		"two anchors in one provider": {Roles: []Anchor{r, sameProvider}},
		"two roles with one ID":       {Roles: []Anchor{r, sameID}},
		"the reader twice":            {Roles: []Anchor{r, twice}},
		"an anchor naming another ID": {Roles: []Anchor{r, foreignCN}},
		"an anchor that is no CA":     {Roles: []Anchor{r, notCA}},
		"three roles":                 {Roles: []Anchor{r, w, twice}},
		"no role":                     {},
	} {
		renderers := map[string]func() error{
			"Setup":                  func() error { _, err := Setup(inst, dev); return err },
			"SetupNewProject":        func() error { _, err := SetupNewProject(inst, dev); return err },
			"AddDevice":              func() error { _, err := AddDevice(inst, dev); return err },
			"Renew":                  func() error { _, err := Renew(inst, dev); return err },
			"AbandonDeviceAdd":       func() error { _, err := AbandonDeviceAdd(inst, dev); return err },
			"ConsoleGuide":           func() error { _, err := ConsoleGuide(inst, dev); return err },
			"ConsoleGuideNewProject": func() error { _, err := ConsoleGuideNewProject(inst, dev); return err },
		}
		if len(dev.Roles) > 0 {
			renderers["Abandon"] = func() error { _, err := Abandon(inst, dev); return err }
		}
		for rn, f := range renderers {
			if err := f(); !errors.Is(err, ErrInput) {
				t.Errorf("%s: %s gave %v, want it refused", name, rn, err)
			}
		}
	}
	if _, err := AddWriterRole(inst, foreignCN); !errors.Is(err, ErrInput) {
		t.Errorf("AddWriterRole took an anchor naming another ID: %v", err)
	}
	for name, ps := range map[string][]Provider{
		"one provider twice": {{ID: r.Provider, RoleID: r.RoleID}, {ID: r.Provider, RoleID: w.RoleID}},
		"one ID twice":       {{ID: r.Provider, RoleID: r.RoleID}, {ID: w.Provider, RoleID: r.RoleID}},
		"a zero role ID":     {{ID: r.Provider}},
		"none":               {},
	} {
		if _, err := DeviceRm(inst, ps); !errors.Is(err, ErrInput) {
			t.Errorf("DeviceRm with %s: %v, want it refused", name, err)
		}
	}
	if _, err := Release(inst, []string{r.Provider, r.Provider}); !errors.Is(err, ErrInput) {
		t.Errorf("Release with one provider twice: %v", err)
	}
	// Every condition rendered names one ID, its role's.
	tb := newTestBlocks(t)
	ids := roleIDsOf(tb.dev, tb.other, tb.reader)
	hexID := regexp.MustCompile(`[0-9a-f]{32}`)
	for _, name := range shellBlockNames {
		for _, l := range gcloudLines(parse(t, name, tb.blocks[name].Text)) {
			words := mustWords(t, l)
			cond, ok := flag(words, "--attribute-condition")
			if !ok {
				continue
			}
			if got := slices.Compact(hexID.FindAllString(cond, -1)); len(got) != 1 || got[0] != ids[wordAfter(words, "create-x509")] {
				t.Errorf("%s: a condition names %d IDs, want its role's one", name, len(got))
			}
		}
	}
	for name, g := range tb.guides() {
		for _, st := range g.Steps {
			for _, v := range st.Values {
				if v.Label != "Attribute condition" {
					continue
				}
				if _, err := devicekey.RoleIDFromCondition(v.Value); err != nil {
					t.Errorf("%s's condition is not D3's one-ID shape: %v", name, err)
				}
			}
		}
	}
}

// Every refusal of an input wraps ErrInput, names the field, and quotes
// nothing of the value: a hostile value in each field, an empty field a
// block needs, and two accounts sharing an ID.
func TestInputRefusalsNameTheFieldNotTheValue(t *testing.T) {
	good := testInstance(t)
	dev := testDevice(t)
	// Each is refused by every field's shape: a control byte, a slash and
	// .., uppercase, shell, too short and too long for any, and a space.
	hostile := []string{"Bad\x01Value", "a/b/../c-0123456789012345678901", "UPPERCASEVALUEUPPERCASEVALUEUP", "x'$(touch y)'", "zq", strings.Repeat("a", 41), "q w"}
	fields := []string{"Project", "Pool", "ReaderAccount", "WriterAccount", "NodeAccount", "ConditionTitle", "BucketPrefix"}
	for _, f := range fields {
		for _, v := range append(hostile, "") {
			inst := good
			reflect.ValueOf(&inst).Elem().FieldByName(f).SetString(v)
			_, setupErr := Setup(inst, dev)
			_, newErr := SetupNewProject(inst, dev)
			_, guideErr := ConsoleGuideNewProject(inst, dev)
			for name, err := range map[string]error{"Setup": setupErr, "SetupNewProject": newErr, "ConsoleGuideNewProject": guideErr} {
				if !errors.Is(err, ErrInput) {
					t.Errorf("%s took %s = a hostile value: %v", name, f, err)
					continue
				}
				if !strings.Contains(err.Error(), "Instance."+f) {
					t.Errorf("%s's refusal of %s does not name it: %v", name, f, err)
				}
				if v != "" && strings.Contains(err.Error(), v) {
					t.Errorf("%s's refusal of %s quotes the value", name, f)
				}
			}
		}
	}
	// Two accounts sharing an ID, each pair: refused by Setup and by
	// InstancePart, quoting neither ID.
	for name, share := range map[string]func(*Instance){
		"the reader and the writer": func(i *Instance) { i.WriterAccount = i.ReaderAccount },
		"the reader and the node":   func(i *Instance) { i.NodeAccount = i.ReaderAccount },
		"the writer and the node":   func(i *Instance) { i.NodeAccount = i.WriterAccount },
	} {
		shared := good
		share(&shared)
		_, setupErr := Setup(shared, dev)
		_, partErr := InstancePart(shared)
		for _, err := range []error{setupErr, partErr} {
			if !errors.Is(err, ErrInput) || strings.Contains(err.Error(), good.ReaderAccount) || strings.Contains(err.Error(), good.WriterAccount) {
				t.Errorf("%s sharing an ID: %v", name, err)
			}
		}
	}
	// The device's fields.
	bad := dev
	bad.Roles = slices.Clone(dev.Roles)
	bad.Roles[1].Provider = "Bad/Provider"
	if _, err := Setup(good, bad); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "Device.Roles[1].Provider") || strings.Contains(err.Error(), "Bad/Provider") {
		t.Errorf("a hostile provider: %v", err)
	}
	bad.Roles = slices.Clone(dev.Roles)
	bad.Roles[0].AnchorDER = []byte("not a certificate")
	if _, err := Setup(good, bad); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "Device.Roles[0].AnchorDER") {
		t.Errorf("an anchor that does not parse: %v", err)
	}
	bad.Roles = slices.Clone(dev.Roles)
	bad.Roles[0].Role = devicekey.Role(7)
	if _, err := Setup(good, bad); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "Device.Roles[0].Role") {
		t.Errorf("an unknown role: %v", err)
	}
	bad.Roles = slices.Clone(dev.Roles)
	bad.Roles[0].RoleID = devicekey.RoleID{}
	if _, err := Setup(good, bad); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "Device.Roles[0].RoleID") {
		t.Errorf("a zero role ID: %v", err)
	}
	// A writer alone is no install's device, and AddWriterRole takes no reader.
	if _, err := Setup(good, Device{Roles: dev.Roles[1:]}); !errors.Is(err, ErrInput) {
		t.Errorf("Setup took a writer-only device: %v", err)
	}
	if _, err := SetupNewProject(good, Device{Roles: dev.Roles[1:]}); !errors.Is(err, ErrInput) {
		t.Errorf("SetupNewProject took a writer-only device: %v", err)
	}
	if _, err := AddWriterRole(good, dev.Roles[0]); !errors.Is(err, ErrInput) {
		t.Errorf("AddWriterRole took a reader: %v", err)
	}
	// Each renderer needs its fields.
	noPool := good
	noPool.Pool = ""
	for name, f := range map[string]func() error{
		"Setup":                  func() error { _, err := Setup(noPool, dev); return err },
		"SetupNewProject":        func() error { _, err := SetupNewProject(noPool, dev); return err },
		"AddDevice":              func() error { _, err := AddDevice(noPool, dev); return err },
		"AddWriterRole":          func() error { _, err := AddWriterRole(noPool, dev.Roles[1]); return err },
		"Renew":                  func() error { _, err := Renew(noPool, dev); return err },
		"DeviceRm":               func() error { _, err := DeviceRm(noPool, providersOf(dev)); return err },
		"AbandonDeviceAdd":       func() error { _, err := AbandonDeviceAdd(noPool, dev); return err },
		"Abandon":                func() error { _, err := Abandon(noPool, dev); return err },
		"Release":                func() error { _, err := Release(noPool, providerIDs(dev)); return err },
		"ConsoleGuide":           func() error { _, err := ConsoleGuide(noPool, dev); return err },
		"ConsoleGuideNewProject": func() error { _, err := ConsoleGuideNewProject(noPool, dev); return err },
	} {
		if err := f(); !errors.Is(err, ErrInput) {
			t.Errorf("%s without a pool: %v", name, err)
		}
	}
	// The parts need every field but the pool, each on its own; an empty
	// bucket prefix would scope the writer's storage role to every bucket.
	for _, f := range []string{"Project", "ReaderAccount", "WriterAccount", "NodeAccount", "ConditionTitle", "BucketPrefix"} {
		empty := noPool
		reflect.ValueOf(&empty).Elem().FieldByName(f).SetString("")
		for name, render := range map[string]func(Instance) (Block, error){"InstancePart": InstancePart, "GoogleMadeKey": GoogleMadeKey} {
			if _, err := render(empty); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "Instance."+f+" is empty") {
				t.Errorf("%s with %s empty: %v", name, f, err)
			}
		}
	}
}

// Each block's digest is the full lowercase hex SHA-256 of its text.
func TestDigestIsTheFullSHA256(t *testing.T) {
	tb := newTestBlocks(t)
	for name, g := range tb.guides() {
		tb.blocks[name] = g.Block
	}
	for name, b := range tb.blocks {
		sum := sha256.Sum256([]byte(b.Text))
		if b.SHA256 != hex.EncodeToString(sum[:]) {
			t.Errorf("%s's digest is not its text's SHA-256", name)
		}
	}
}

// The product text names the terminal as /dev/tty, and only in
// TerminalOut and TerminalIn: each question printed on one and its answer
// read on the other, on the next line, and what was typed during the wait
// dropped from the other (dropTyped). So a harness can replace the two in a
// copy, and the product keeps /dev/tty. No other device but /dev/null is
// named.
func TestProductTextNamesTheTerminal(t *testing.T) {
	if TerminalOut != ">/dev/tty" || TerminalIn != "</dev/tty" {
		t.Fatalf("the terminal is %q and %q, want /dev/tty", TerminalOut, TerminalIn)
	}
	tb := newTestBlocks(t)
	dev := regexp.MustCompile(`/dev/[a-z]+`)
	for _, name := range shellBlockNames {
		text := tb.blocks[name].Text
		outs, ins := strings.Count(text, TerminalOut), strings.Count(text, TerminalIn)
		if outs == 0 || outs != ins-1 || strings.Count(text, "      python3 -I -c '"+dropTyped+"' "+TerminalIn+" >/dev/null 2>&1 || :\n") != 1 || strings.Count(text, "/dev/tty") != outs+ins {
			t.Errorf("%s names /dev/tty %d times, in %d prompts and %d reads, one of them the wait's", name, strings.Count(text, "/dev/tty"), outs, ins)
		}
		for _, d := range dev.FindAllString(text, -1) {
			if d != "/dev/tty" && d != "/dev/null" {
				t.Errorf("%s names %s", name, d)
			}
		}
		lines := strings.Split(text, "\n")
		for i, l := range lines {
			if strings.Contains(l, TerminalOut) {
				if !strings.HasPrefix(strings.TrimSpace(l), "printf '") || i+1 >= len(lines) || strings.TrimSpace(lines[i+1]) != "read -r ANSWER "+TerminalIn {
					t.Errorf("%s: a prompt is not a printf followed by its read", name)
				}
			}
		}
	}
	for name, g := range tb.guides() {
		if strings.Contains(g.Block.Text, "/dev/") {
			t.Errorf("%s names a device", name)
		}
	}
}

// Each block, and the script inside it, parses as sh (sh -n), and as dash and
// as bash in its POSIX mode where they are here: Cloud Shell's sh is the
// second (the install walk of 2026-12-21), and a Mac's or a Debian's may be
// either.
func TestBlocksParseAsShell(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skipf("no /bin/sh here: %v", err)
	}
	shells := [][]string{{"/bin/sh", "-n"}}
	for _, sh := range [][]string{{"dash", "-n"}, {"bash", "--posix", "-n"}} {
		if path, err := exec.LookPath(sh[0]); err == nil {
			shells = append(shells, append([]string{path}, sh[1:]...))
		}
	}
	tb := newTestBlocks(t)
	dir := t.TempDir()
	for _, name := range shellBlockNames {
		text := tb.blocks[name].Text
		lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
		body := strings.Join(lines[1:len(lines)-1], "\n") + "\n"
		for part, s := range map[string]string{"block": text, "script": body} {
			path := filepath.Join(dir, name+"-"+part+".sh")
			if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, sh := range shells {
				if out, err := exec.CommandContext(t.Context(), sh[0], append(slices.Clone(sh[1:]), path)...).CombinedOutput(); err != nil {
					t.Errorf("%s on %s's %s: %v\n%s", strings.Join(sh, " "), name, part, err, out)
				}
			}
		}
	}
}

// Setup does the plan's nine steps in order: the APIs; the number; the
// counts, whose question comes before any create; the pool; the providers;
// the three accounts; their grants; the bindings; and the setup line after
// the incomplete check. InstancePart's every gcloud line is Setup's too, in
// the same order, and GoogleMadeKey's are InstancePart's.
func TestSetupFollowsTheNineSteps(t *testing.T) {
	tb := newTestBlocks(t)
	p := parse(t, "setup", tb.blocks["setup"].Text)
	steps := []string{
		"gcloud services enable ",
		"gcloud projects describe ",
		"gcloud projects get-iam-policy ",
		"gcloud iam roles describe ",
		countsQuestion,
		"gcloud iam workload-identity-pools create ",
		" create-x509 ",
		"gcloud iam service-accounts create ",
		"gcloud projects add-iam-policy-binding ",
		"--role='" + bindingRole + "'",
		`if [ "$INCOMPLETE" = yes ]; then`,
		"printf '%s %s %s %s %s %s %s %s %s\\n' ",
	}
	// The head's wait for the account reads the project too (authorizedFunc).
	head := index(p.lines, 0, "if ! authorized; then")
	if head < 0 {
		t.Fatal("setup does not wait for the account")
	}
	prev := head
	for _, s := range steps {
		i := index(p.lines, head, s)
		if i < 0 || i <= prev {
			t.Errorf("setup: the step %q is at line %d, after line %d", s, i, prev)
		}
		prev = i
	}
	// The counts' question and gate come before the first create, and a no
	// stops the block.
	ask := index(p.lines, 0, countsQuestion)
	gate := index(p.lines, ask, `[ "$ANSWER" = y ] || { echo '`+countsStop+`' >&2; exit 1; }`)
	if gate != ask+2 || gate > index(p.lines, 0, " create") {
		t.Errorf("setup: the counts' no does not stop the block before any create (ask %d, gate %d)", ask, gate)
	}
	setupLines := gcloudLines(p)
	part := gcloudLines(parse(t, "part", tb.blocks["part"].Text))
	if !isSubsequence(part, setupLines) {
		t.Error("InstancePart's gcloud lines are not Setup's, in order")
	}
	if gmk := gcloudLines(parse(t, "google-made-key", tb.blocks["google-made-key"].Text)); !slices.Equal(gmk, part) {
		t.Error("GoogleMadeKey's gcloud lines are not InstancePart's")
	}
	for _, name := range []string{"part", "google-made-key"} {
		if strings.Contains(tb.blocks[name].Text, "workload-identity-pools") || strings.Contains(tb.blocks[name].Text, "\nPOOL=") {
			t.Errorf("%s names a pool", name)
		}
	}
}

// isSubsequence reports whether a's lines appear in b in order.
func isSubsequence(a, b []string) bool {
	j := 0
	for _, l := range b {
		if j < len(a) && a[j] == l {
			j++
		}
	}
	return j == len(a)
}

// The counts read the project's policy and each account's, describe each
// role with its permission list, and tell a member of the pool in each of
// its three forms; each permission the counts turn on is D4's, and acting
// as an account is any of five ways: its token, actAs, a key made for it,
// or a JWT or blob signed as it.
func TestCountsReadWhatD4Counts(t *testing.T) {
	tb := newTestBlocks(t)
	for _, name := range []string{"setup", "setup-reader", "setup-new", "setup-new-reader", "part", "google-made-key"} {
		text := tb.blocks[name].Text
		for _, s := range []string{
			`gcloud projects get-iam-policy "$PROJECT" --flatten='bindings[].members' --format='value(bindings.role,bindings.members)'`,
			`gcloud iam service-accounts list --project="$PROJECT" --format='value(email)'`,
			`gcloud iam service-accounts get-iam-policy "$A" --project="$PROJECT" --flatten='bindings[].members'`,
			`gcloud iam roles describe "$@" --flatten=includedPermissions --format='value(includedPermissions)'`,
			`WIPOOL="$PROJECT.svc.id.goog"`,
			`index(m, "principal://") == 1`, `index(m, "principalSet://") == 1`, `index(m, "serviceAccount:" ENVIRON["WIPOOL"] "[") == 1`,
			`projects/*/roles/*)`, `organizations/*/roles/*)`,
		} {
			if !strings.Contains(text, s) {
				t.Errorf("%s's counts lack %q", name, s)
			}
		}
		for _, perm := range append(slices.Clone(rightsPermissions), actPermissions...) {
			if !strings.Contains(text, " -e "+perm) {
				t.Errorf("%s's counts do not look for %s", name, perm)
			}
		}
	}
	if !slices.Equal(rightsPermissions, []string{"iam.workloadIdentityPoolProviders.create", "iam.workloadIdentityPoolProviders.update",
		"resourcemanager.projects.setIamPolicy", "iam.serviceAccounts.setIamPolicy"}) ||
		!slices.Equal(actPermissions, []string{"iam.serviceAccounts.getAccessToken", "iam.serviceAccounts.actAs",
			"iam.serviceAccountKeys.create", "iam.serviceAccounts.signJwt", "iam.serviceAccounts.signBlob"}) {
		t.Error("the counted permissions are not D4's")
	}
}

// Abandon reads the number itself, deletes the device's providers, and
// deletes the pool only when its listing names no provider that is not
// DELETED; it deletes all three accounts, and creates nothing. Without a
// pool it names none.
func TestAbandonDeletesThePoolOnlyWhenEmpty(t *testing.T) {
	tb := newTestBlocks(t)
	p := parse(t, "abandon", tb.blocks["abandon"].Text)
	if index(p.lines, 0, `NUMBER="$(gcloud projects describe `) < 0 {
		t.Error("abandon does not read the number")
	}
	del := index(p.lines, 0, "gcloud iam workload-identity-pools delete ")
	if del < 0 {
		t.Fatal("abandon deletes no pool")
	}
	if encl := enclosing(p.lines, del); len(encl) < 2 || encl[len(encl)-1] != `if [ "$LISTED" = yes ] && [ ! -s "$LIST" ]; then` {
		t.Errorf("abandon deletes the pool other than when its listing is empty: %v", encl)
	}
	if !strings.Contains(tb.blocks["abandon"].Text, `awk -F '\t' '$1 != "" && $2 != "DELETED" && index(" " ENVIRON["GONE"] " ", " " $1 " ") == 0 { print $1 }'`) {
		t.Error("abandon counts a DELETED provider as one the pool holds")
	}
	for _, a := range tb.dev.Roles {
		if !strings.Contains(tb.blocks["abandon"].Text, "providers delete "+mustQuote(t, a.Provider)+" ") {
			t.Errorf("abandon does not delete the %s's provider", a.Role)
		}
	}
	for _, v := range []string{`"$READER_SA"`, `"$WRITER_SA"`, `"$NODE_SA"`} {
		if !strings.Contains(tb.blocks["abandon"].Text, "service-accounts delete "+v+" ") {
			t.Errorf("abandon does not delete %s", v)
		}
	}
	np := tb.blocks["abandon-no-pool"].Text
	if strings.Contains(np, "workload-identity-pools") || strings.Contains(np, "\nPOOL=") || strings.Contains(np, "PRINCIPAL") {
		t.Error("abandon without a pool names one")
	}
	inst := tb.inst
	inst.Pool = ""
	if _, err := Abandon(inst, tb.dev); !errors.Is(err, ErrInput) {
		t.Errorf("Abandon took a device's providers without a pool: %v", err)
	}
}

// AbandonDeviceAdd and DeviceRm touch the devices' providers and their
// principals' bindings alone (the plan's §11, gap 7): no grant, no account,
// no pool; the bindings are removed on both the reader's and the writer's
// accounts, whatever the role, before any provider is deleted; and the
// principals are exactly the providers' role IDs'.
func TestDeviceTeardownsTouchOnlyTheDevice(t *testing.T) {
	tb := newTestBlocks(t)
	for _, name := range []string{"abandon-device-add", "device-rm"} {
		text := tb.blocks[name].Text
		p := parse(t, name, text)
		for _, s := range []string{"workload-identity-pools delete ", "service-accounts delete ", "projects remove-iam-policy-binding", "projects get-iam-policy"} {
			if strings.Contains(text, s) {
				t.Errorf("%s holds %q", name, s)
			}
		}
		var members []string
		for _, a := range tb.other.Roles {
			members = append(members, `printf '%s\n' "$PRINCIPAL/"`+mustQuote(t, a.RoleID.Hex())+` >>"$MEMBERS"`)
		}
		var got []string
		for _, l := range p.lines {
			if strings.Contains(l, `>>"$MEMBERS"`) {
				got = append(got, l)
			}
		}
		if !slices.Equal(got, members) {
			t.Errorf("%s removes the principals %v, want the providers' role IDs'", name, got)
		}
		unbinds := map[string]bool{}
		firstDelete := index(p.lines, 0, "providers delete ")
		for i, l := range p.lines {
			if strings.Contains(l, "service-accounts remove-iam-policy-binding") {
				unbinds[wordAfter(mustWords(t, l), "remove-iam-policy-binding")] = true
				if i > firstDelete || !strings.Contains(l, `--member="$M" --role="$R" --all `) {
					t.Errorf("%s: a binding removal after a provider's deletion, or not whatever its role: %.100s", name, l)
				}
			}
		}
		if !reflect.DeepEqual(unbinds, map[string]bool{"$READER_SA": true, "$WRITER_SA": true}) {
			t.Errorf("%s removes bindings on %v, want the reader's and the writer's accounts", name, unbinds)
		}
		if n := strings.Count(text, "providers delete "); n != len(tb.other.Roles) {
			t.Errorf("%s deletes %d providers, want the device's %d", name, n, len(tb.other.Roles))
		}
	}
}

// Release is aware of the routes: with a pool, it removes every binding of
// the pool's principals on the three accounts, deletes the named providers
// and every other listed one, then the pool; without one it names no pool;
// and it deletes the node account last. A provider named without a pool is
// refused.
func TestReleaseIsRouteAware(t *testing.T) {
	tb := newTestBlocks(t)
	text := tb.blocks["release"].Text
	for _, a := range append(slices.Clone(tb.dev.Roles), tb.other.Roles...) {
		if !strings.Contains(text, "providers delete "+mustQuote(t, a.Provider)+" ") {
			t.Error("release does not delete a named provider")
		}
	}
	for _, s := range []string{"providers list ", `providers delete "$P" `, "workload-identity-pools delete ", poolFilter} {
		if !strings.Contains(text, s) {
			t.Errorf("release lacks %q", s)
		}
	}
	if n := strings.Count(text, poolFilter); n != 3 {
		t.Errorf("release removes the pool's principals from %d accounts, want 3", n)
	}
	np := tb.blocks["release-no-pool"].Text
	if strings.Contains(np, "workload-identity-pools") || strings.Contains(np, "\nPOOL=") || strings.Contains(np, "PRINCIPAL") {
		t.Error("release without a pool names one")
	}
	for _, name := range []string{"release", "release-no-pool"} {
		p := parse(t, name, tb.blocks[name].Text)
		if last := lastIndex(p.lines, "service-accounts delete "); last < 0 || !strings.Contains(p.lines[last], `"$NODE_SA"`) {
			t.Errorf("%s does not delete the node account last", name)
		}
	}
	inst := tb.inst
	inst.Pool = ""
	if _, err := Release(inst, []string{tb.dev.Roles[0].Provider}); !errors.Is(err, ErrInput) {
		t.Errorf("Release took providers without a pool: %v", err)
	}
}

// GoogleMadeKey never makes a key: no gcloud line of it names keys. Its
// console steps come after its done line, name the writer account, and say
// that Google made the key and that it does not expire.
func TestGoogleMadeKeyMakesNoKey(t *testing.T) {
	tb := newTestBlocks(t)
	p := parse(t, "google-made-key", tb.blocks["google-made-key"].Text)
	for _, l := range gcloudLines(p) {
		if strings.Contains(l, " keys ") || strings.Contains(l, "keys create") {
			t.Errorf("google-made-key makes or names a key: %.100s", l)
		}
	}
	done := slices.Index(p.lines, "echo 'Setup complete.'")
	account := slices.Index(p.lines, "echo "+mustQuote(t, email(tb.inst.WriterAccount, tb.inst.Project)))
	if done < 0 || account < done {
		t.Error("google-made-key does not name the writer account in steps after its done line")
	}
	tail := strings.Join(p.lines[done:], "\n")
	for _, s := range []string{"Create new key", "Google made this key", "does not expire", "not in Cloud Shell"} {
		if !strings.Contains(tail, s) {
			t.Errorf("google-made-key's steps do not say %q", s)
		}
	}
	// Given an instance that records a pool, fallback 3's block still names
	// none: it has no pool.
	b, err := GoogleMadeKey(tb.inst)
	if err != nil {
		t.Fatal(err)
	}
	if b != tb.blocks["google-made-key"] || strings.Contains(b.Text, "\nPOOL=") || strings.Contains(b.Text, tb.inst.Pool) {
		t.Error("google-made-key names a pool it was given")
	}
}

// Renew replaces each provider's trust store, one anchor per provider, and
// creates, deletes and binds nothing.
func TestRenewReplacesEachTrustStore(t *testing.T) {
	tb := newTestBlocks(t)
	text := tb.blocks["renew"].Text
	if n := strings.Count(text, " update-x509 "); n != len(tb.renewed.Roles) {
		t.Errorf("renew updates %d providers, want %d", n, len(tb.renewed.Roles))
	}
	for _, s := range []string{" create", " delete ", "-iam-policy-binding"} {
		if strings.Contains(text, s) {
			t.Errorf("renew holds %q", s)
		}
	}
	for _, a := range tb.renewed.Roles {
		if !strings.Contains(text, "update-x509 "+mustQuote(t, a.Provider)+" ") {
			t.Errorf("renew does not update the %s's provider", a.Role)
		}
	}
}

// Every block ends with its complete check: a refusal anywhere marks it
// incomplete, and its end says so and exits 1.
func TestEveryBlockEndsWithItsCompleteCheck(t *testing.T) {
	tb := newTestBlocks(t)
	whats := map[string]string{"setup": "Setup", "setup-reader": "Setup", "setup-new": "Setup", "setup-new-reader": "Setup",
		"part": "Setup", "google-made-key": "Setup",
		"add-device": "Device addition", "add-device-reader": "Device addition", "add-writer": "Device addition", "renew": "Renewal",
		"reserve-address": "Reservation", "return-address": "Return of the address"}
	for _, name := range shellBlockNames {
		p := parse(t, name, tb.blocks[name].Text)
		what, ok := whats[name]
		if !ok {
			what = "Teardown"
		}
		extra := len(p.lines) - 1 - slices.Index(p.lines, "echo '"+what+" complete.'")
		if extra < 0 || extra > len(p.lines) {
			t.Errorf("%s has no done line", name)
			continue
		}
		checkCompletes(t, name, p, what, extra)
	}
}

// A device's roles render reader first, whatever order they are given in, so
// one device always gives one block, and the setup line's reader and writer
// providers sit in their places.
func TestDeviceOrderDoesNotMatter(t *testing.T) {
	inst, dev := testInstance(t), testDevice(t)
	flipped := Device{Roles: []Anchor{dev.Roles[1], dev.Roles[0]}}
	for name, f := range map[string]func(Device) (Block, error){
		"Setup":            func(d Device) (Block, error) { return Setup(inst, d) },
		"SetupNewProject":  func(d Device) (Block, error) { return SetupNewProject(inst, d) },
		"AddDevice":        func(d Device) (Block, error) { return AddDevice(inst, d) },
		"Renew":            func(d Device) (Block, error) { return Renew(inst, d) },
		"AbandonDeviceAdd": func(d Device) (Block, error) { return AbandonDeviceAdd(inst, d) },
		"Abandon":          func(d Device) (Block, error) { return Abandon(inst, d) },
	} {
		a, err := f(dev)
		if err != nil {
			t.Fatal(err)
		}
		b, err := f(flipped)
		if err != nil {
			t.Fatal(err)
		}
		if a != b {
			t.Errorf("%s renders a device's roles in the order given", name)
		}
	}
	for name, f := range map[string]func(Instance, Device) (Guide, error){"ConsoleGuide": ConsoleGuide, "ConsoleGuideNewProject": ConsoleGuideNewProject} {
		ga, err := f(inst, dev)
		if err != nil {
			t.Fatal(err)
		}
		gb, err := f(inst, flipped)
		if err != nil || ga.Block != gb.Block {
			t.Errorf("%s renders a device's roles in the order given: %v", name, err)
		}
	}
	b, err := Setup(inst, flipped)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.Text, " "+mustQuote(t, dev.Roles[0].Provider)+" "+mustQuote(t, dev.Roles[1].Provider)+" ") {
		t.Error("the setup line does not give the reader's provider, then the writer's")
	}
}

// Setup stops at a DELETED pool, before creating anything, and so does a
// device's addition; a teardown reads a DELETED pool, or one not found, as
// absent, and one it cannot read as unread, which marks it incomplete.
func TestADeletedPoolStopsTheBlocksThatAddToIt(t *testing.T) {
	tb := newTestBlocks(t)
	for _, name := range []string{"setup", "setup-new", "add-device", "add-writer"} {
		p := parse(t, name, tb.blocks[name].Text)
		i := index(p.lines, 0, "gcloud iam workload-identity-pools describe ")
		if i < 0 || i > index(p.lines, 0, " create-x509 ") {
			t.Errorf("%s does not describe the pool before its providers", name)
			continue
		}
		rest := strings.Join(p.lines[i:i+4], "\n")
		if !strings.Contains(rest, `grep -qxF -e DELETED "$OUT"`) || !strings.Contains(rest, "exit 1") {
			t.Errorf("%s does not stop at a DELETED pool", name)
		}
	}
	read := `if gcloud iam workload-identity-pools describe "$POOL" --location=global --project="$PROJECT" --format='value(state)' --quiet </dev/null >"$OUT" 2>"$ERR"; then` + "\n" +
		`  if grep -qxF -e DELETED "$OUT"; then` + "\n    POOL_PRESENT=no\n  else\n    POOL_PRESENT=yes\n  fi\n" +
		`elif grep -qE -e '^ERROR: \(gcloud\.[a-z0-9.-]+\) NOT_FOUND: ' "$ERR"; then` + "\n  POOL_PRESENT=no\nelse\n  POOL_PRESENT=unread\n  INCOMPLETE=yes\nfi\n"
	for _, name := range []string{"abandon", "release", "device-rm", "abandon-device-add"} {
		if strings.Count(tb.blocks[name].Text, read) != 1 {
			t.Errorf("%s does not read the pool as found, absent (DELETED or not found) or unread", name)
		}
	}
}

// A fixed text a block prints inside single quotes, a question, a label or
// a step's prose, cannot hold a quote, a printf directive, a backslash or a
// control byte: the block is refused, not rendered wrong. Every fixed text
// the package has passes.
func TestFixedTextsAreChecked(t *testing.T) {
	for _, bad := range []string{"it's", "100%", `a\b`, "a\nb", "a\tb", "a\x7fb"} {
		s := &script{tag: tagStep}
		s.line("echo '", s.fixed(bad), "'")
		if _, err := s.block(); err == nil {
			t.Errorf("a fixed text holding %q was printed", bad)
		}
	}
	for _, q := range []string{setupQuestion, instanceQuestion, googleMadeKeyQuestion, addDeviceQuestion, addWriterQuestion, renewQuestion,
		deviceRmQuestion, abandonQuestion, abandonDeviceAddQuestion, releaseQuestion, releaseNoPoolQuestion, countsQuestion, countsStop, stopLine,
		iamOff, iamOffChange, iamOffDevice, newProjectQuestion, newProjectPickQuestion, linkQuestion, linkPickQuestion, nothingChanged, countsStopMade} {
		s := &script{tag: tagStep}
		s.fixed(q)
		if s.err != nil || strings.Contains(strings.ToLower(q), "farcast") {
			t.Errorf("the fixed text %q does not pass, or names the product", q)
		}
	}
}

// Each block that reads the IAM API's enablement stops on the line that
// says what that block does: Abandon and Release on iamOff, which names what
// they read through that API and not the project's policy, which they read
// through another, and which speaks of the setup, the only thing before them;
// DeviceRm and AbandonDeviceAdd on iamOffDevice, which runs only after a
// setup and so speaks of the addition instead; and the blocks that add to or
// renew the pool's providers, which remove nothing, on iamOffChange, which
// says nothing was changed and never speaks of removing.
func TestIAMStopLinesSayWhatTheBlocksDo(t *testing.T) {
	tb := newTestBlocks(t)
	stops := []struct {
		line   string
		blocks []string
	}{
		{iamOff, []string{"abandon", "abandon-no-pool", "release", "release-no-pool"}},
		{iamOffDevice, []string{"device-rm", "abandon-device-add"}},
		{iamOffChange, []string{"add-device", "add-device-reader", "add-writer", "renew"}},
	}
	for _, stop := range stops {
		for _, name := range stop.blocks {
			text := tb.blocks[name].Text
			for _, other := range stops {
				if got := strings.Contains(text, "echo '"+other.line+"'"); got != (other.line == stop.line) {
					t.Errorf("%s: prints %q: %v", name, other.line, got)
				}
			}
			if stop.line == iamOffChange && (strings.Contains(text, " delete ") || strings.Contains(text, "remove-iam-policy-binding")) {
				t.Errorf("%s removes something", name)
			}
		}
	}
	if !strings.Contains(iamOff, "Workload Identity objects or service accounts") || strings.Contains(strings.ToLower(iamOff), "everything") ||
		!strings.Contains(iamOff, "If the setup never ran") {
		t.Error("iamOff does not name what Abandon and Release read through the IAM API, or says everything, or does not speak of the setup")
	}
	if !strings.Contains(iamOffDevice, "service accounts and Workload Identity objects") || strings.Contains(iamOffDevice, "setup") ||
		!strings.Contains(iamOffDevice, "If the addition of this device stopped") {
		t.Error("iamOffDevice does not name what it reads, or speaks of the setup, or not of the addition")
	}
	if !strings.Contains(iamOffChange, "nothing was changed") || strings.Contains(strings.ToLower(iamOffChange), "remov") {
		t.Error("iamOffChange does not say nothing was changed, or speaks of removing")
	}
}

// InstancePart and GoogleMadeKey print the setup line after their done line,
// once, with AbsentField for the pool and both providers and the accounts as
// Setup's: the routes with no pool still give the installer the project's
// number. The part ends on it; GoogleMadeKey's console steps follow it.
func TestThePartsPrintTheSetupLineWithNoPool(t *testing.T) {
	tb := newTestBlocks(t)
	absent := mustQuote(t, AbsentField)
	want := `printf '%s %s %s %s %s %s %s %s %s\n' ` + mustQuote(t, SetupLineTag) + ` "$PROJECT" "$NUMBER" ` +
		strings.Join([]string{absent, absent, absent, mustQuote(t, tb.inst.ReaderAccount),
			mustQuote(t, tb.inst.WriterAccount), mustQuote(t, tb.inst.NodeAccount)}, " ")
	for _, name := range []string{"part", "google-made-key"} {
		p := parse(t, name, tb.blocks[name].Text)
		done := slices.Index(p.lines, "echo 'Setup complete.'")
		at := slices.Index(p.lines, want)
		if done < 0 || at != done+2 || strings.Count(tb.blocks[name].Text, want) != 1 || strings.Contains(tb.blocks[name].Text, `"$POOL"`) {
			t.Errorf("%s does not print the setup line with no pool once, right after its done line", name)
		}
		if name == "part" && p.lines[len(p.lines)-1] != want {
			t.Errorf("the part does not end on the setup line")
		}
	}
}
