//go:build unix

package cli

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
)

// ADR 0024 M3b.14, builder B (T-B2, T-B3): install's setup glue. The draw
// passes the pending store's checks on each route; the answer at install's
// prompt, a setup line or the console route's bare number, is held to the
// pending entry's draw and, once verified, its number (H6, C27); and the
// setup document is setupblock's own block, guide and anchors. Failures
// name fields and counts, never a drawn value.

// m3b14bProject is the fixtures' project.
const m3b14bProject = "proj-test1"

// m3b14bPending is a pending install of name on route at state, its IDs
// drawn by drawInstall, its number testProjectNumber past setup_shown.
func m3b14bPending(t *testing.T, name string, route config.Route, state config.PendingState) *config.Pending {
	t.Helper()
	draw, err := drawInstall(rand.Reader, route)
	if err != nil {
		stepFailed(t, "drawInstall", err)
	}
	p := &config.Pending{Kind: config.PendingInstall, Name: name, Provider: "gke", Project: m3b14bProject, Region: "us-central1",
		CostLimit: config.CostLimit{Amount: 50, Currency: "USD", Period: "monthly"},
		CreatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC), State: state, Draw: draw, Route: route}
	if state == config.PendingCoordinatesReceived || state == config.PendingVerified {
		p.ProjectNumber = testProjectNumber
	}
	return p
}

// m3b14bLine is the setup line p's block prints, with number.
func m3b14bLine(t *testing.T, p *config.Pending, number string) string {
	t.Helper()
	l := setupblock.SetupLine{Project: p.Project, Number: number, ReaderAccount: p.Draw.ReaderAccount,
		WriterAccount: p.Draw.WriterAccount, NodeAccount: p.Draw.NodeAccount}
	if p.Route == config.RouteCertificate {
		l.Pool, l.ReaderProvider, l.WriterProvider = p.Draw.Pool, p.Draw.ReaderProvider, p.Draw.WriterProvider
	}
	line, err := l.Line()
	if err != nil {
		stepFailed(t, "SetupLine.Line", err)
	}
	return line
}

// m3b14bDrawValues is every value p drew, what no refusal may quote.
func m3b14bDrawValues(p *config.Pending) []string {
	var out []string
	for _, v := range []string{p.Draw.Pool, p.Draw.ReaderProvider, p.Draw.WriterProvider, p.Draw.ReaderAccount,
		p.Draw.WriterAccount, p.Draw.NodeAccount, p.Draw.ConditionTitle} {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// T-B2: each route's draw passes the pending store's checks (CreatePending
// writes it), every ID its own; fallback 3 draws no pool and no provider,
// and the certificate route all three; a random source that fails, or
// that gives one ID twice, is refused, quoting no ID.
func TestDrawInstallShapes(t *testing.T) {
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		t.Run(string(route), func(t *testing.T) {
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			p := m3b14bPending(t, "atlas", route, config.PendingKeysMade)
			if err := dir.CreatePending("atlas", p); err != nil {
				stepFailed(t, "the pending store refuses the draw", err)
			}
			d := p.Draw
			pooled := d.Pool != "" && d.ReaderProvider != "" && d.WriterProvider != ""
			none := d.Pool == "" && d.ReaderProvider == "" && d.WriterProvider == ""
			if route == config.RouteCertificate && !pooled || route == config.RouteGoogleMadeKey && !none {
				t.Errorf("the %s draw names a pool and providers %t, none %t", route, pooled, none)
			}
			if d.ReaderAccount == "" || d.WriterAccount == "" || d.NodeAccount == "" || d.ConditionTitle == "" {
				t.Error("the draw lacks an account or the title")
			}
			seen := map[string]bool{}
			for _, v := range m3b14bDrawValues(p) {
				if seen[v] {
					t.Error("the draw names one ID twice")
				}
				seen[v] = true
			}
		})
	}
	t.Run("a random source that fails", func(t *testing.T) {
		if _, err := drawInstall(io.LimitReader(rand.Reader, 40), config.RouteCertificate); err == nil {
			t.Error("a draw from a source that ran dry went through")
		}
	})
	// A source that gives the pool and both providers the same bytes, and
	// each account and the title bytes of their own: the providers are one
	// ID, the accounts are not.
	t.Run("one provider twice", func(t *testing.T) {
		var b []byte
		for _, run := range []struct {
			n int
			v byte
		}{{32, 0}, {32, 0}, {32, 0}, {30, 1}, {30, 2}, {30, 3}, {30, 4}} {
			b = append(b, bytes.Repeat([]byte{run.v}, run.n)...)
		}
		if _, err := drawInstall(bytes.NewReader(b), config.RouteCertificate); !errors.Is(err, errDrawRepeated) {
			t.Errorf("a draw that gives both roles one provider = %v; want errDrawRepeated", err)
		}
	})
	t.Run("one ID twice", func(t *testing.T) {
		zeros := bytes.NewReader(make([]byte, 4096))
		_, err := drawInstall(zeros, config.RouteGoogleMadeKey)
		if !errors.Is(err, errDrawRepeated) {
			t.Errorf("a draw that repeats an ID = %v; want errDrawRepeated", err)
		}
		if err != nil && strings.Contains(err.Error(), strings.Repeat("a", 30)) {
			t.Error("the refusal quotes the ID")
		}
	})
}

// T-B2: checkAnswer takes the setup line p's block prints, giving its
// number, and refuses each field changed in turn with that field and
// "mismatch", quoting nothing; on the certificate route it takes a bare
// number of 1 to 20 digits, "0" among them, and refuses 21; it trims the
// answer's surrounding white space; once verified it takes only the
// verified number, line or bare; fallback 3's want names no pool, so a
// line that names one is refused; and before verified fallback 3 refuses a
// bare number (errBareNumberNeedsLine), which at verified it takes.
func TestCheckAnswer(t *testing.T) {
	cert := m3b14bPending(t, "atlas", config.RouteCertificate, config.PendingSetupShown)
	fb3 := m3b14bPending(t, "atlas", config.RouteGoogleMadeKey, config.PendingSetupShown)
	certVerified, fb3Verified := *cert, *fb3
	certVerified.State, certVerified.ProjectNumber = config.PendingVerified, testProjectNumber
	fb3Verified.State, fb3Verified.ProjectNumber = config.PendingVerified, testProjectNumber
	other := m3b14bPending(t, "bravo", config.RouteCertificate, config.PendingSetupShown)
	const another = "987654321098"
	// A fallback-3 entry whose draw names a pool, which none farcast draws
	// does: its block's line names none all the same.
	fb3Pooled := *fb3
	fb3Pooled.Draw.Pool = cert.Draw.Pool

	quiet := func(t *testing.T, err error, answer string, ps ...*config.Pending) {
		t.Helper()
		if err == nil {
			return
		}
		for _, p := range ps {
			for _, v := range append(m3b14bDrawValues(p), testProjectNumber, another) {
				if strings.Contains(err.Error(), v) {
					t.Error("the refusal quotes a value of the answer or the draw")
				}
			}
		}
		if len(answer) > 12 && strings.Contains(err.Error(), answer) {
			t.Error("the refusal quotes the answer")
		}
	}
	for _, row := range []struct {
		name   string
		p      *config.Pending
		answer string
		number string // "" for a refusal
		err    error  // the refusal, where it is not a line's
		field  string // the line's refused field, where it is
	}{
		{"the certificate line", cert, m3b14bLine(t, cert, testProjectNumber), testProjectNumber, nil, ""},
		{"the line with white space around it", cert, "  \t" + m3b14bLine(t, cert, testProjectNumber) + "\r\n", testProjectNumber, nil, ""},
		{"a bare number", cert, testProjectNumber, testProjectNumber, nil, ""},
		{"a bare number with white space around it", cert, " " + testProjectNumber + "\n", testProjectNumber, nil, ""},
		{"a bare number of one digit", cert, "7", "7", nil, ""},
		{"a bare zero", cert, "0", "0", nil, ""},
		{"a bare number of 20 digits", cert, strings.Repeat("9", 20), strings.Repeat("9", 20), nil, ""},
		{"a bare number of 21 digits", cert, strings.Repeat("9", 21), "", nil, setupblock.FieldTag},
		{"another install's line", cert, m3b14bLine(t, other, testProjectNumber), "", nil, setupblock.FieldPool},
		{"the verified line", &certVerified, m3b14bLine(t, &certVerified, testProjectNumber), testProjectNumber, nil, ""},
		{"the verified bare number", &certVerified, testProjectNumber, testProjectNumber, nil, ""},
		{"another number than the verified one", &certVerified, m3b14bLine(t, &certVerified, another), "", errNumberNotVerified, ""},
		{"another bare number than the verified one", &certVerified, another, "", errNumberNotVerified, ""},
		{"the fallback 3 line", fb3, m3b14bLine(t, fb3, testProjectNumber), testProjectNumber, nil, ""},
		{"a fallback 3 bare number before verified", fb3, testProjectNumber, "", errBareNumberNeedsLine, ""},
		{"a line naming a pool on fallback 3", fb3, m3b14bLine(t, cert, testProjectNumber), "", nil, setupblock.FieldPool},
		{"the fallback 3 line of a draw naming a pool", &fb3Pooled, m3b14bLine(t, fb3, testProjectNumber), testProjectNumber, nil, ""},
		{"the fallback 3 verified bare number", &fb3Verified, testProjectNumber, testProjectNumber, nil, ""},
		{"another fallback 3 bare number at verified", &fb3Verified, another, "", errNumberNotVerified, ""},
		{"the fallback 3 verified line", &fb3Verified, m3b14bLine(t, &fb3Verified, testProjectNumber), testProjectNumber, nil, ""},
		{"an empty answer", cert, "  ", "", nil, setupblock.FieldLine},
	} {
		t.Run(row.name, func(t *testing.T) {
			got, err := checkAnswer(row.answer, wantOfPending(row.p))
			if row.number != "" {
				if err != nil || got != row.number {
					t.Fatalf("checkAnswer = %s; want the number it gives", printable(errString(err)))
				}
				return
			}
			quiet(t, err, strings.TrimSpace(row.answer), row.p, cert, other)
			switch {
			case err == nil:
				t.Fatal("checkAnswer took the answer")
			case row.err != nil && !errors.Is(err, row.err):
				t.Errorf("checkAnswer refused in other words: %s", printable(err.Error()))
			case row.field != "":
				var le *setupblock.LineError
				if !errors.As(err, &le) || le.Field != row.field {
					t.Errorf("checkAnswer refused other than the line's %s: %s", row.field, printable(err.Error()))
				}
			}
		})
	}
	// Each field of the line changed in turn is refused, by that field and
	// as a mismatch.
	want := setupblock.SetupLine{Project: cert.Project, Number: testProjectNumber, Pool: cert.Draw.Pool,
		ReaderProvider: cert.Draw.ReaderProvider, WriterProvider: cert.Draw.WriterProvider,
		ReaderAccount: cert.Draw.ReaderAccount, WriterAccount: cert.Draw.WriterAccount, NodeAccount: cert.Draw.NodeAccount}
	for field, change := range map[string]func(l *setupblock.SetupLine){
		setupblock.FieldProject:        func(l *setupblock.SetupLine) { l.Project = "proj-test2" },
		setupblock.FieldPool:           func(l *setupblock.SetupLine) { l.Pool = other.Draw.Pool },
		setupblock.FieldReaderProvider: func(l *setupblock.SetupLine) { l.ReaderProvider = other.Draw.ReaderProvider },
		setupblock.FieldWriterProvider: func(l *setupblock.SetupLine) { l.WriterProvider = other.Draw.WriterProvider },
		setupblock.FieldReaderAccount:  func(l *setupblock.SetupLine) { l.ReaderAccount = other.Draw.ReaderAccount },
		setupblock.FieldWriterAccount:  func(l *setupblock.SetupLine) { l.WriterAccount = other.Draw.WriterAccount },
		setupblock.FieldNodeAccount:    func(l *setupblock.SetupLine) { l.NodeAccount = other.Draw.NodeAccount },
	} {
		t.Run("the line's "+field+" changed", func(t *testing.T) {
			l := want
			change(&l)
			line, err := l.Line()
			if err != nil {
				stepFailed(t, "SetupLine.Line", err)
			}
			_, err = checkAnswer(line, wantOfPending(cert))
			var le *setupblock.LineError
			if !errors.As(err, &le) || le.Field != field || le.Reason != setupblock.ReasonMismatch {
				t.Fatalf("checkAnswer = %s; want %s refused as a mismatch", printable(errString(err)), field)
			}
			quiet(t, err, line, cert, other)
		})
	}
}

// T-B2: wantOfRecord, a hand-off's record's want, holds the record's
// identity: the line of the entry it was handed off from checks, the bare
// number is taken, and only the recorded number. On fallback 3's record the
// line names no pool.
func TestWantOfRecord(t *testing.T) {
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		t.Run(string(route), func(t *testing.T) {
			p := m3b14bPending(t, "atlas", route, config.PendingVerified)
			id := &config.Identity{ProjectNumber: p.ProjectNumber, Pool: p.Draw.Pool, ReaderAccount: p.Draw.ReaderAccount,
				WriterAccount: p.Draw.WriterAccount, NodeAccount: p.Draw.NodeAccount, ConditionTitle: p.Draw.ConditionTitle,
				Roles: []config.DeviceRole{{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey}, {Role: config.RoleReader, Route: config.RouteNone}}}
			if route == config.RouteCertificate {
				end := time.Date(2027, 12, 18, 0, 0, 0, 0, time.UTC)
				id.Roles = []config.DeviceRole{
					{Role: config.RoleWriter, Route: config.RouteCertificate, Provider: p.Draw.WriterProvider, AnchorNotAfter: end},
					{Role: config.RoleReader, Route: config.RouteCertificate, Provider: p.Draw.ReaderProvider, AnchorNotAfter: end}}
			}
			meta := &config.InstanceMetadata{Name: "atlas", Project: p.Project, Identity: id}
			if _, err := config.CheckedIdentity(meta); err != nil {
				stepFailed(t, "the record is refused", err)
			}
			w := wantOfRecord(meta, id)
			for _, answer := range []string{m3b14bLine(t, p, testProjectNumber), testProjectNumber} {
				if n, err := checkAnswer(answer, w); err != nil || n != testProjectNumber {
					t.Errorf("checkAnswer against the record = %s", printable(errString(err)))
				}
			}
			if _, err := checkAnswer("987654321098", w); !errors.Is(err, errNumberNotVerified) {
				t.Errorf("another number against the record = %s; want errNumberNotVerified", printable(errString(err)))
			}
		})
	}
}

// m3b14bEnrolled is a pending certificate install of name at state, CreatePending
// written and its keys enrolled in its pending store; it returns the entry
// and the identities, the reader's first.
func m3b14bEnrolled(t *testing.T, dir config.Dir, name string, state config.PendingState) (*config.Pending, []devicekey.Identity) {
	t.Helper()
	p := m3b14bPending(t, name, config.RouteCertificate, state)
	if err := dir.CreatePending(name, p); err != nil {
		stepFailed(t, "dir.CreatePending", err)
	}
	idDir, err := dir.PendingIdentityDir(name)
	if err != nil {
		stepFailed(t, "dir.PendingIdentityDir", err)
	}
	_, ids, err := devicekey.Enrol(rand.Reader, idDir, []devicekey.Role{devicekey.Reader, devicekey.Writer}, time.Now())
	if err != nil {
		stepFailed(t, "devicekey.Enrol", err)
	}
	return p, ids
}

// m3b14bDevice is ids as setupblock's Device, each with the provider p drew.
func m3b14bDevice(p *config.Pending, ids []devicekey.Identity) setupblock.Device {
	var dev setupblock.Device
	for _, id := range ids {
		provider := p.Draw.ReaderProvider
		if id.Role() == devicekey.Writer {
			provider = p.Draw.WriterProvider
		}
		dev.Roles = append(dev.Roles, setupblock.Anchor{Role: id.Role(), Provider: provider, RoleID: id.ID(), AnchorDER: id.AnchorDER()})
	}
	return dev
}

// m3b14bInstance is p's coordinates as the generators take them.
func m3b14bInstance(p *config.Pending) setupblock.Instance {
	return setupblock.Instance{Project: p.Project, Pool: p.Draw.Pool, ReaderAccount: p.Draw.ReaderAccount,
		WriterAccount: p.Draw.WriterAccount, NodeAccount: p.Draw.NodeAccount, ConditionTitle: p.Draw.ConditionTitle,
		BucketPrefix: datasphere.BucketNamePrefix}
}

// T-B3: the setup document is the generators': on the certificate route
// setupblock's Setup and ConsoleGuide for the draw and the enrolled
// anchors, its block, digest, guide text and steps theirs, each anchor's
// PEM decoding to its role's anchor, the reader's first, and the same from
// the pending store's certificates (pendingRoles, which opens no key) as
// from Enrol's identities; on fallback 3 GoogleMadeKey's block, with no
// guide and no anchor. In human form the header names the instance, the
// project and the digest, then the block and the guide each begin at
// column 0, then the anchors, and --setup-only adds its next step; the
// JSON form holds the same. A setup the generators refuse is
// errSetupUnrendered, quoting none of their words.
func TestSetupDocumentIsTheRenderers(t *testing.T) {
	t.Run("the certificate route", func(t *testing.T) {
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		p, ids := m3b14bEnrolled(t, dir, "atlas", config.PendingKeysMade)
		inst, dev := m3b14bInstance(p), m3b14bDevice(p, ids)
		block, err := setupblock.Setup(inst, dev)
		if err != nil {
			stepFailed(t, "setupblock.Setup", err)
		}
		guide, err := setupblock.ConsoleGuide(inst, dev)
		if err != nil {
			stepFailed(t, "setupblock.ConsoleGuide", err)
		}
		doc, err := renderSetup(p, rolesOfIdentities(ids))
		if err != nil {
			stepFailed(t, "renderSetup", err)
		}
		store, present, err := openPendingStore(dir, "atlas")
		if err != nil || !present {
			t.Fatalf("openPendingStore = %t, %s", present, printable(errString(err)))
		}
		roles, err := pendingRoles(store)
		if err != nil {
			stepFailed(t, "pendingRoles", err)
		}
		again, err := renderSetup(p, roles)
		if err != nil {
			stepFailed(t, "renderSetup from the store", err)
		}
		if doc.Block != block.Text || doc.SHA256 != block.SHA256 || again.Block != block.Text || again.SHA256 != block.SHA256 {
			t.Error("the document's block is not setupblock.Setup's, from Enrol's identities and from the store alike")
		}
		if doc.Guide == nil || doc.Guide.Text != guide.Block.Text || doc.Guide.SHA256 != guide.Block.SHA256 || len(doc.Guide.Steps) != len(guide.Steps) {
			t.Fatal("the document's guide is not setupblock.ConsoleGuide's")
		}
		for i, st := range guide.Steps {
			got := doc.Guide.Steps[i]
			if got.Title != st.Title || got.Prose != st.Prose || len(got.Values) != len(st.Values) {
				t.Fatalf("the guide's step %d is not the generator's", i+1)
			}
			for j, v := range st.Values {
				if got.Values[j].Label != v.Label || got.Values[j].Value != v.Value {
					t.Errorf("the guide's step %d value %d is not the generator's", i+1, j+1)
				}
			}
		}
		if len(doc.Anchors) != 2 || doc.Anchors[0].Role != "reader" || doc.Anchors[1].Role != "writer" {
			t.Fatalf("the document holds %d anchors, not the reader's then the writer's", len(doc.Anchors))
		}
		for i, a := range doc.Anchors {
			b, rest := pem.Decode([]byte(a.PEM))
			if b == nil || b.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 || !bytes.Equal(b.Bytes, ids[i].AnchorDER()) {
				t.Errorf("the %s anchor's PEM does not decode to its anchor", a.Role)
			}
		}

		var human bytes.Buffer
		if err := doc.Human(&human); err != nil {
			stepFailed(t, "Human", err)
		}
		text := human.String()
		header := `Set up instance "atlas" in project ` + p.Project + ": paste the block below into Cloud Shell as a project Owner (sha256 " + block.SHA256 + "), "
		wantText := header + "or make the same setup by hand with the console steps after it. Then give this install the line the block prints, " +
			"or the project number the console steps end with.\n\n" + block.Text + "\n" + guide.Block.Text + "\n" + msgSetupAnchors + "\n" +
			"reader:\n" + doc.Anchors[0].PEM + "writer:\n" + doc.Anchors[1].PEM
		if text != wantText {
			t.Error("the human document is not the header, the block, the guide and the anchors, in that order, each at column 0")
		}
		if !strings.Contains(text, "\n"+block.Text) || !strings.Contains(text, "\n"+guide.Block.Text) {
			t.Error("the block or the guide does not begin at column 0")
		}
		doc.setupOnly = true
		human.Reset()
		if err := doc.Human(&human); err != nil || human.String() != wantText+"Then: farcast install --name atlas --coordinates '<the line>'\n" {
			t.Error("--setup-only's human document does not end with its next step")
		}

		raw, err := json.Marshal(doc)
		if err != nil {
			stepFailed(t, "json.Marshal", err)
		}
		var back struct {
			Schema        int         `json:"schema"`
			Kind          string      `json:"kind"`
			FarCast       *buildStamp `json:"farcast"`
			Provider      string      `json:"provider"`
			Project       string      `json:"project"`
			ProjectOrigin string      `json:"project_origin"`
			Region        string      `json:"region"`
			CostLimit     *struct {
				Cents            int64
				Currency, Period string
			} `json:"cost_limit"`
			Route  string `json:"route"`
			State  string `json:"state"`
			Expect *struct {
				Line       map[string]string `json:"line"`
				BareNumber bool              `json:"bare_number"`
			} `json:"expect"`
			Name    string `json:"name"`
			Anchors []struct {
				Role, PEM string
			} `json:"anchors"`
			Block, SHA256 string
			Guide         *struct {
				Text, SHA256 string
				Steps        []struct {
					Title, Prose string
					Values       []struct{ Label, Value string }
				}
			} `json:"guide"`
		}
		if err := json.Unmarshal(raw, &back); err != nil {
			stepFailed(t, "json.Unmarshal", err)
		}
		if back.Name != "atlas" || back.Block != block.Text || back.SHA256 != block.SHA256 || back.Guide == nil ||
			back.Guide.Text != guide.Block.Text || len(back.Guide.Steps) != len(guide.Steps) || len(back.Anchors) != 2 ||
			back.Anchors[0].PEM != doc.Anchors[0].PEM {
			t.Error("the JSON document is not the human one's block, guide and anchors")
		}
		if back.Schema != 2 || back.Kind != "install_setup" || back.FarCast == nil || *back.FarCast != currentStamp() {
			t.Error("the JSON document does not begin with schema 2, its kind and this farcast")
		}
		if back.Provider != p.Provider || back.Project != p.Project || back.ProjectOrigin != "given" || back.Region != p.Region ||
			back.CostLimit == nil || back.CostLimit.Cents != cents(p.CostLimit.Amount) || back.CostLimit.Currency != p.CostLimit.Currency ||
			back.CostLimit.Period != p.CostLimit.Period || back.Route != "certificate" {
			t.Error("the JSON document does not say what the install was begun with")
		}
		// The entry was at keys_made, and is at setup_shown once this is out.
		if back.State != "setup_shown" {
			t.Errorf("the JSON document's state is %q; want setup_shown", back.State)
		}
		if back.Expect == nil || !back.Expect.BareNumber || !maps.Equal(back.Expect.Line, map[string]string{
			"project": p.Project, "number": "", "pool": p.Draw.Pool, "reader_provider": p.Draw.ReaderProvider, "writer_provider": p.Draw.WriterProvider,
			"reader_account": p.Draw.ReaderAccount, "writer_account": p.Draw.WriterAccount, "node_account": p.Draw.NodeAccount}) {
			t.Error("the JSON document does not say what the answer is held to, the number left out")
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(raw, &keys); err != nil {
			stepFailed(t, "json.Unmarshal", err)
		}
		for _, k := range []string{"schema", "kind", "farcast", "name", "provider", "project", "project_origin", "region", "cost_limit",
			"route", "state", "expect", "anchors", "block", "sha256", "guide"} {
			if _, ok := keys[k]; !ok {
				t.Errorf("the JSON document has no %s", k)
			}
		}
		if len(keys) != 16 {
			t.Errorf("the JSON document has %d fields; want 16", len(keys))
		}
	})
	t.Run("fallback 3", func(t *testing.T) {
		p := m3b14bPending(t, "atlas", config.RouteGoogleMadeKey, config.PendingKeysMade)
		block, err := setupblock.GoogleMadeKey(m3b14bInstance(p))
		if err != nil {
			stepFailed(t, "setupblock.GoogleMadeKey", err)
		}
		doc, err := renderSetup(p, nil)
		if err != nil {
			stepFailed(t, "renderSetup", err)
		}
		if doc.Block != block.Text || doc.SHA256 != block.SHA256 || doc.Guide != nil || len(doc.Anchors) != 0 {
			t.Error("fallback 3's document is not GoogleMadeKey's block alone")
		}
		var human bytes.Buffer
		doc.setupOnly = true
		if err := doc.Human(&human); err != nil {
			stepFailed(t, "Human", err)
		}
		wantText := `Set up instance "atlas" in project ` + p.Project + ": paste the block below into Cloud Shell as a project Owner (sha256 " +
			block.SHA256 + "). It prints a line to give this install, then the console steps that make the writer account's key.\n\n" +
			block.Text + "Then: farcast install --name atlas --coordinates '<the line>' --google-made-key <file>\n"
		if human.String() != wantText {
			t.Error("fallback 3's human document is not its header, its block and its next step")
		}
		raw, err := json.Marshal(doc)
		if err != nil {
			stepFailed(t, "json.Marshal", err)
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(raw, &keys); err != nil {
			stepFailed(t, "json.Unmarshal", err)
		}
		if _, ok := keys["guide"]; ok || string(keys["anchors"]) != "[]" {
			t.Errorf("fallback 3's JSON names a guide %t, anchors %s; want no guide and no anchor", ok, keys["anchors"])
		}
		// Its line names no pool and no provider, and a number alone is not
		// taken for it. Once the line came back the entry holds the number,
		// which the document leaves to the line all the same.
		p.State, p.ProjectNumber = config.PendingCoordinatesReceived, testProjectNumber
		again, err := renderSetup(p, nil)
		if err != nil {
			stepFailed(t, "renderSetup", err)
		}
		want := setupExpect{Line: setupExpectLine{Project: p.Project, ReaderAccount: p.Draw.ReaderAccount,
			WriterAccount: p.Draw.WriterAccount, NodeAccount: p.Draw.NodeAccount}}
		if doc.Route != config.RouteGoogleMadeKey || doc.Expect != want || again.Expect != want {
			t.Error("fallback 3's document does not say what its line is held to, or says the number")
		}
		if doc.State != config.PendingSetupShown || again.State != config.PendingCoordinatesReceived {
			t.Errorf("the documents' states are %s and %s; want the entry's once each is shown", doc.State, again.State)
		}
	})
	t.Run("refused", func(t *testing.T) {
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		p, ids := m3b14bEnrolled(t, dir, "atlas", config.PendingKeysMade)
		roles := rolesOfIdentities(ids)
		fb3 := m3b14bPending(t, "atlas", config.RouteGoogleMadeKey, config.PendingKeysMade)
		bad := *p
		bad.Project = "Not_A_Project"
		other := *p
		other.Route = config.RouteUploadedKey
		marked := *fb3
		marked.ProjectOrigin = config.ProjectFromSetup
		want := "instance \"atlas\"'s setup could not be rendered from its pending install; nothing was shown or sent: " +
			"'farcast install --name atlas --abandon' removes it"
		for _, row := range []struct {
			name  string
			p     *config.Pending
			roles []setupRole
		}{
			{"the reader alone", p, roles[:1]},
			{"the writer first", p, []setupRole{roles[1], roles[0]}},
			{"no role", p, nil},
			{"a project out of shape", &bad, roles},
			{"roles on fallback 3", fb3, roles},
			{"another route", &other, roles},
			{"a project its setup makes on fallback 3, whose setup makes none", &marked, nil},
		} {
			_, err := renderSetup(row.p, row.roles)
			if err == nil || err.Error() != want {
				t.Errorf("%s: renderSetup = %s; want errSetupUnrendered", row.name, printable(errString(err)))
			}
		}
	})
}

// openPendingStore and openPendingStoreToRemove: no identity/ is no store and
// no error; a store other accounts can reach is refused by the first
// (devicekey's ErrUnsafeMode, or config's ErrUnsafePath on its path) and
// opened by the second; a link in place of identity/ is refused by both.
// pendingStoreWords says each refusal in fixed words, naming no path.
func TestOpenPendingStore(t *testing.T) {
	// openPendingStoreToRemove takes the root on the entry the abandon opens
	// (M3b.14's first fix round); this opens it as the abandon does.
	openPendingStoreToRemove := func(dir config.Dir, name string) (*devicekey.Store, bool, error) {
		entry, err := dir.OpenPendingEntryToRemove(name)
		if err != nil {
			return nil, false, err
		}
		t.Cleanup(func() { _ = entry.Close() })
		return openPendingStoreToRemove(dir, name, entry)
	}
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreatePending("atlas", m3b14bPending(t, "atlas", config.RouteGoogleMadeKey, config.PendingKeysMade)); err != nil {
		stepFailed(t, "dir.CreatePending", err)
	}
	for _, open := range []func(config.Dir, string) (*devicekey.Store, bool, error){openPendingStore, openPendingStoreToRemove} {
		if s, present, err := open(dir, "atlas"); s != nil || present || err != nil {
			t.Errorf("an entry with no identity/ opened as a store %t, %s", present, printable(errString(err)))
		}
	}
	_, _ = m3b14bEnrolled(t, dir, "bravo", config.PendingKeysMade)
	idDir := filepath.Join(dir.PendingDir(), "bravo", "identity")
	m3b13bChmod(t, idDir, 0o755)
	_, _, err := openPendingStore(dir, "bravo")
	if !errors.Is(err, config.ErrUnsafePath) && !errors.Is(err, devicekey.ErrUnsafeMode) {
		t.Errorf("openPendingStore of a widened store = %s; want it refused", printable(errString(err)))
	}
	words := pendingStoreWords("bravo", err)
	if !strings.HasPrefix(words, "other accounts on this machine can reach it") || !strings.Contains(words, "pending/bravo/") ||
		strings.Contains(words, dir.Path()) {
		t.Errorf("the widened store's words are not pendingStoreWords' own: %q", printable(words))
	}
	if s, present, err := openPendingStoreToRemove(dir, "bravo"); s == nil || !present || err != nil {
		t.Errorf("openPendingStoreToRemove of a widened store = %t, %s", present, printable(errString(err)))
	}
	m3b13bChmod(t, idDir, 0o700)
	// A widened role directory, which config does not look at, is
	// devicekey's refusal on the way in, and no refusal on the way out.
	role := filepath.Join(idDir, "writer")
	m3b13bChmod(t, role, 0o755)
	if _, _, err := openPendingStore(dir, "bravo"); !errors.Is(err, devicekey.ErrUnsafeMode) {
		t.Errorf("openPendingStore of a widened role = %s; want ErrUnsafeMode", printable(errString(err)))
	} else if words := pendingStoreWords("bravo", err); !strings.HasPrefix(words, "other accounts on this machine can reach it") {
		t.Errorf("the widened role's words are not pendingStoreWords' own: %q", printable(words))
	}
	if s, present, err := openPendingStoreToRemove(dir, "bravo"); s == nil || !present || err != nil {
		t.Errorf("openPendingStoreToRemove of a widened role = %t, %s", present, printable(errString(err)))
	}
	m3b13bChmod(t, role, 0o700)
	moved := filepath.Join(t.TempDir(), "identity")
	if err := os.Rename(idDir, moved); err != nil || os.Symlink(moved, idDir) != nil {
		t.Fatal("the link could not be made")
	}
	for _, open := range []func(config.Dir, string) (*devicekey.Store, bool, error){openPendingStore, openPendingStoreToRemove} {
		if _, _, err := open(dir, "bravo"); !errors.Is(err, config.ErrUnsafePath) {
			t.Errorf("a link in place of identity/ = %s; want ErrUnsafePath", printable(errString(err)))
		}
	}
	for _, row := range []struct {
		err  error
		want string
	}{
		{devicekey.ErrAnchorExpired, "its anchor has ended"},
		{devicekey.ErrStoreExists, "the key directory already holds keys"},
		{&fs.PathError{Op: "open", Path: dir.Path(), Err: fs.ErrPermission}, "permission denied"},
		{errors.New("anything else at " + dir.Path()), "the file system refused it"},
	} {
		if got := pendingStoreWords("bravo", row.err); got != row.want {
			t.Errorf("pendingStoreWords = %q; want %q", printable(got), row.want)
		}
	}
}
