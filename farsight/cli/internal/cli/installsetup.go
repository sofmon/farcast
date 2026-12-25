package cli

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
)

// install's setup glue (ADR 0024 M3b.14): the draw of a pending install's
// IDs, the setup it shows (the Cloud Shell block, the console guide and the
// anchors), the teardown --abandon prints, and the check of the line, or the
// bare number, the human gives back. It is the one cli file beside
// release.go that imports setupblock. It imports devicekey too, and names no
// watched devicekey function (devicekey/custody_scan_test.go): it draws IDs
// (NewObjectID), opens a pending store by a stat (Open) or for a removal
// (OpenForRemovalIn), and reads anchors' certificates alone
// (CurrentCertificates; AnchorToRemove for an abandon), or for an abandon's
// plan the names of what a store holds (HeldToRemove). Rendering is pure:
// what it renders from pending.yaml and the store's certificates is the same
// bytes every time, so a re-show is the setup first shown (H4).

// errDrawRepeated is a draw that gave one ID twice, which the pending store
// refuses: two accounts or two providers sharing an ID. It names no ID.
var errDrawRepeated = errors.New("cli: the draw of a pending install's IDs gave one ID twice")

// drawInstall draws a pending install's IDs from rnd for route (ADR 0024
// D7): on the certificate route the pool, both roles' providers, the three
// accounts and the condition's title; on google_made_key (fallback 3) the
// three accounts and the title alone, as its setup makes no pool and no
// provider. A draw's error is returned as it is: devicekey's names no ID.
func drawInstall(rnd io.Reader, route config.Route) (config.PendingDraw, error) {
	type slot struct {
		kind devicekey.ObjectKind
		to   *string
	}
	var d config.PendingDraw
	var slots []slot
	if route == config.RouteCertificate {
		slots = append(slots, slot{devicekey.PoolID, &d.Pool}, slot{devicekey.ProviderID, &d.ReaderProvider}, slot{devicekey.ProviderID, &d.WriterProvider})
	}
	slots = append(slots,
		slot{devicekey.ServiceAccountID, &d.ReaderAccount}, slot{devicekey.ServiceAccountID, &d.WriterAccount},
		slot{devicekey.ServiceAccountID, &d.NodeAccount}, slot{devicekey.ConditionTitle, &d.ConditionTitle})
	for _, s := range slots {
		id, err := devicekey.NewObjectID(s.kind, rnd)
		if err != nil {
			return config.PendingDraw{}, err
		}
		*s.to = id
	}
	if d.ReaderProvider != "" && d.ReaderProvider == d.WriterProvider ||
		d.ReaderAccount == d.WriterAccount || d.ReaderAccount == d.NodeAccount || d.WriterAccount == d.NodeAccount {
		return config.PendingDraw{}, errDrawRepeated
	}
	return d, nil
}

// drawProject draws from rnd the ID of the project an install's setup makes
// (--new-project, 2026-12-24), once and before its entry is written, so every
// show of the setup and every paste of its block names the same project. Its
// length is no other drawn ID's, so it is never one of drawInstall's. A
// draw's error is returned as it is.
func drawProject(rnd io.Reader) (string, error) {
	return devicekey.NewObjectID(devicekey.ProjectID, rnd)
}

// setupInstance is p's coordinates as setupblock renders them: the project,
// the pool on the certificate route alone, the three accounts, the
// condition's title, and the prefix every bucket FarCast mints begins with
// (C28: Q13 stays open, and its farcast- mark is wired).
func setupInstance(p *config.Pending) setupblock.Instance {
	inst := setupblock.Instance{Project: p.Project, ReaderAccount: p.Draw.ReaderAccount, WriterAccount: p.Draw.WriterAccount,
		NodeAccount: p.Draw.NodeAccount, ConditionTitle: p.Draw.ConditionTitle, BucketPrefix: datasphere.BucketNamePrefix}
	if p.Route == config.RouteCertificate {
		inst.Pool = p.Draw.Pool
	}
	return inst
}

// setupRole is one of a pending install's roles as its setup and its
// teardown render it: the role, its role ID and its anchor's DER, all public.
type setupRole struct {
	role      devicekey.Role
	id        devicekey.RoleID
	anchorDER []byte
}

// rolesOfIdentities is the roles of the identities Enrol made, in their
// order (the reader first).
func rolesOfIdentities(ids []devicekey.Identity) []setupRole {
	out := make([]setupRole, 0, len(ids))
	for _, id := range ids {
		out = append(out, setupRole{role: id.Role(), id: id.ID(), anchorDER: id.AnchorDER()})
	}
	return out
}

// pendingRoles is the roles a pending store holds, the reader first, read
// through CurrentCertificates, which opens no key: a role the store does
// not hold is left out, and any other error is returned as it is, for the
// caller's fixed words (pendingStoreWords).
func pendingRoles(store *devicekey.Store) ([]setupRole, error) {
	var out []setupRole
	for _, r := range []devicekey.Role{devicekey.Reader, devicekey.Writer} {
		c, err := store.CurrentCertificates(r)
		if errors.Is(err, devicekey.ErrNoRole) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, setupRole{role: r, id: c.ID(), anchorDER: c.AnchorDER()})
	}
	return out, nil
}

// removalRoles is the roles whose anchors an abandon can read from a store
// opened for a removal (H7), through AnchorToRemove, which reads whatever
// the mode and never a key: the reader first, then the writer only beside a
// reader (setupblock's reader-first rule: a device holds a writer only
// beside a reader). A role whose anchor does not read is left out, as is
// every role of no store. What is left out is kept in Google by the block,
// which the result says (msgAbandonPartial).
func removalRoles(store *devicekey.Store) []setupRole {
	if store == nil {
		return nil
	}
	var out []setupRole
	for _, r := range []devicekey.Role{devicekey.Reader, devicekey.Writer} {
		der, id, err := store.AnchorToRemove(r)
		if err != nil {
			continue
		}
		if r == devicekey.Writer && len(out) == 0 {
			continue
		}
		out = append(out, setupRole{role: r, id: id, anchorDER: der})
	}
	return out
}

// abandonErases is what an abandon erases from this machine, as its plan
// names it (plan.EraseFact): the keys of each role store holds anything of,
// whole or not; the staged Google-made key where keyFile says one is there;
// and the pending install, which is always there. store is nil where the
// entry holds no identity/. It opens no file. A store whose names cannot be
// listed is said to hold both roles' keys, since the erase tries it all.
func abandonErases(store *devicekey.Store, keyFile bool) []string {
	var items []string
	for _, r := range []struct {
		role devicekey.Role
		item string
	}{{devicekey.Reader, plan.EraseReaderKeys}, {devicekey.Writer, plan.EraseWriterKeys}} {
		if store == nil {
			break
		}
		if held, err := store.HeldToRemove(r.role); held || err != nil {
			items = append(items, r.item)
		}
	}
	if keyFile {
		items = append(items, plan.EraseGoogleMadeKey)
	}
	return append(items, plan.ErasePendingInstall)
}

// setupDevice is roles as setupblock's Device, each with the provider p
// drew for it.
func setupDevice(p *config.Pending, roles []setupRole) setupblock.Device {
	var dev setupblock.Device
	for _, r := range roles {
		provider := p.Draw.ReaderProvider
		if r.role == devicekey.Writer {
			provider = p.Draw.WriterProvider
		}
		dev.Roles = append(dev.Roles, setupblock.Anchor{Role: r.role, Provider: provider, RoleID: r.id, AnchorDER: r.anchorDER})
	}
	return dev
}

// openPendingStore opens name's pending store by a stat, devicekey.Open,
// which reads no file and refuses a store other accounts can reach
// (ErrUnsafeMode); present is false, with no error, when the entry holds no
// identity/. The directory is config's PendingIdentityDir, which refuses a
// widened or linked path on its way. Its errors are config's and
// devicekey's, which can name an absolute path: a caller words them
// (pendingStoreWords).
func openPendingStore(dir config.Dir, name string) (store *devicekey.Store, present bool, err error) {
	idDir, err := dir.PendingIdentityDir(name)
	if err != nil {
		return nil, false, err
	}
	return openStoreAt(idDir, devicekey.Open)
}

// openPendingStoreToRemove is openPendingStore for an abandon (H7): config's
// PendingIdentityDirToRemove, then devicekey's OpenForRemovalIn on entry,
// the root on name's pending entry the abandon opened
// (config's OpenPendingEntryToRemove). Each refuses a symbolic link or a
// non-directory on the way and accepts any mode, and neither reads a file.
// The store it gives is identity/ in entry: its anchors' reads and its
// erase act on the directory the abandon's checks saw, never on whatever a
// later link at pending/<name> points to. present is false, with no error,
// when the entry holds no identity/. entry must stay open while the store
// is used.
func openPendingStoreToRemove(dir config.Dir, name string, entry *os.Root) (store *devicekey.Store, present bool, err error) {
	idDir, err := dir.PendingIdentityDirToRemove(name)
	if err != nil {
		return nil, false, err
	}
	// config names the store's directory; its last element is the store's
	// name in the entry.
	s, err := devicekey.OpenForRemovalIn(entry, filepath.Base(idDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return s, true, nil
}

// openStoreAt opens the store at idDir with open, after an Lstat: none
// there, or gone before the open, is no store and no error.
func openStoreAt(idDir string, open func(string) (*devicekey.Store, error)) (*devicekey.Store, bool, error) {
	if _, err := os.Lstat(idDir); errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	s, err := open(idDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return s, true, nil
}

// The setup document's texts (ADR 0024 M3b.14). The header names the
// instance, the project and the block's SHA-256, and no other ID; every ID is
// in the block, the guide and the anchors, which go to stdout alone.
//
// msgSetupHeaderNew is msgSetupHeader where the setup makes the project
// (2026-12-24). It holds for a setup shown again too, whose project an earlier
// paste or the console steps may have made: the block then keeps it.
const (
	msgSetupHeader = "Set up instance %q in project %s: paste the block below into Cloud Shell as a project Owner (sha256 %s), " +
		"or make the same setup by hand with the console steps after it. Then give this install the line the block prints, " +
		"or the project number the console steps end with."
	msgSetupHeaderNew = "Set up instance %q in project %s, which this setup makes: paste the block below into Cloud Shell as an account " +
		"that may make projects and use a billing account (sha256 %s), or make the same setup by hand with the console steps after it. " +
		"The block makes the project and links it to billing where that is not done yet. Its first question takes y, or, where it lists " +
		"several billing accounts, the number of one; any other answer changes nothing. Then give this install the line the block prints, " +
		"or the project number the console steps end with."
	msgSetupHeaderKey = "Set up instance %q in project %s: paste the block below into Cloud Shell as a project Owner (sha256 %s). " +
		"It prints a line to give this install, then the console steps that make the writer account's key."
	msgSetupAnchors = "Trust anchors (public certificates, which the block and the steps carry too):"
	// msgSetupThen is the human form's last line after a --setup-only show
	// (§3.2 F9), and msgSetupThenKey fallback 3's.
	msgSetupThen    = "Then: farcast install --name %s --coordinates '<the line>'"
	msgSetupThenKey = "Then: farcast install --name %s --coordinates '<the line>' --google-made-key <file>"
	// errSetupUnrendered is a setup a renderer refused, in fixed words: the
	// instance and its abandon, never setupblock's words.
	errSetupUnrendered = "instance %q's setup could not be rendered from its pending install; nothing was shown or sent: " +
		"'farcast install --name %s --abandon' removes it"
)

// installSetup is the setup document install prints (§2.4): the instance,
// each anchor's certificate (the reader's first), the Cloud Shell block
// with its SHA-256, and on the certificate route the console guide, as
// text with its SHA-256 and as steps. On fallback 3 the guide is omitted
// and the anchors are empty: its block prints the key's console steps after
// its line. It goes to stdout alone (§2.10).
//
// Since 2026-12-23 its JSON form also says what the install was begun with,
// the state the entry is at once the document is printed, and what the
// answer is held to (Expect), so the FarSight app can go on with a pending
// install from this document alone. The human form is as it was.
type installSetup struct {
	installDocument
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Project  string `json:"project"`
	// ProjectOrigin is where the project came from: projectGiven, or
	// projectFromSetup for one this setup makes, which may not be there yet.
	ProjectOrigin string         `json:"project_origin"`
	Region        string         `json:"region"`
	CostLimit     costLimitEntry `json:"cost_limit"`
	Route         config.Route   `json:"route"`
	// State is the pending entry's once this document is out: show records
	// setup_shown right after it is printed.
	State   config.PendingState `json:"state"`
	Expect  setupExpect         `json:"expect"`
	Anchors []setupAnchor       `json:"anchors"`
	Block   string              `json:"block"`
	SHA256  string              `json:"sha256"`
	Guide   *setupGuide         `json:"guide,omitempty"`
	// setupOnly adds the line that says what to run next (§3.2 F9), which a
	// run that waits at its prompt does not print.
	setupOnly bool
}

// The setup's project_origin: a project the operator named, and one the
// setup makes under an ID farcast drew.
const (
	projectGiven     = "given"
	projectFromSetup = "setup"
)

// projectOriginOf is p's project_origin.
func projectOriginOf(p *config.Pending) string {
	if p.ProjectOrigin == config.ProjectFromSetup {
		return projectFromSetup
	}
	return projectGiven
}

// setupExpect is what the answer to a setup is held to (wantOfPending): the
// line's values, and whether the project's bare number is taken in its
// place. A reader tells a wrong paste from a right one before it hands
// either to farcast, which holds the answer to the same values itself.
type setupExpect struct {
	Line       setupExpectLine `json:"line"`
	BareNumber bool            `json:"bare_number"`
}

// setupExpectLine is the setup line's fields by setupblock's keys, "" for
// one this setup's line does not have. Number is always "": it is what the
// line brings back, and an entry that holds it already does not say it.
type setupExpectLine struct {
	Project        string `json:"project"`
	Number         string `json:"number"`
	Pool           string `json:"pool"`
	ReaderProvider string `json:"reader_provider"`
	WriterProvider string `json:"writer_provider"`
	ReaderAccount  string `json:"reader_account"`
	WriterAccount  string `json:"writer_account"`
	NodeAccount    string `json:"node_account"`
}

// expectOfPending is p's setupExpect.
func expectOfPending(p *config.Pending) setupExpect {
	w := wantOfPending(p)
	return setupExpect{BareNumber: w.bareNumber, Line: setupExpectLine{
		Project: w.line.Project, Pool: w.line.Pool,
		ReaderProvider: w.line.ReaderProvider, WriterProvider: w.line.WriterProvider,
		ReaderAccount: w.line.ReaderAccount, WriterAccount: w.line.WriterAccount, NodeAccount: w.line.NodeAccount,
	}}
}

// stateOnceShown is the state p is at once its setup is printed (show).
func stateOnceShown(p *config.Pending) config.PendingState {
	if p.State == config.PendingKeysMade {
		return config.PendingSetupShown
	}
	return p.State
}

// setupAnchor is one role's anchor certificate, as PEM.
type setupAnchor struct {
	Role string `json:"role"`
	PEM  string `json:"pem"`
}

// setupGuide is the console guide, as its text and digest and as steps.
type setupGuide struct {
	Text   string           `json:"text"`
	SHA256 string           `json:"sha256"`
	Steps  []setupGuideStep `json:"steps"`
}

// setupGuideStep is one of the guide's steps.
type setupGuideStep struct {
	Title  string            `json:"title"`
	Prose  string            `json:"prose"`
	Values []setupGuideValue `json:"values"`
}

// setupGuideValue is one value a step has the human copy.
type setupGuideValue struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Human writes the document into a buffer, then to w at once, and returns
// that write's error: a setup that did not reach w was not shown. The
// block and the guide start at column 0, as they are: an indent would leave
// the block's here-document unterminated.
func (s installSetup) Human(w io.Writer) error {
	b := &strings.Builder{}
	header := msgSetupHeader
	switch {
	case s.Route != config.RouteCertificate:
		header = msgSetupHeaderKey
	case s.ProjectOrigin == projectFromSetup:
		header = msgSetupHeaderNew
	}
	fprintf(b, header+"\n", s.Name, s.Project, s.SHA256)
	fprintln(b)
	b.WriteString(s.Block)
	if s.Guide != nil {
		fprintln(b)
		b.WriteString(s.Guide.Text)
		fprintln(b)
		fprintln(b, msgSetupAnchors)
		for _, a := range s.Anchors {
			fprintf(b, "%s:\n", a.Role)
			b.WriteString(a.PEM)
		}
	}
	if s.setupOnly {
		then := msgSetupThen
		if s.Route != config.RouteCertificate {
			then = msgSetupThenKey
		}
		fprintf(b, then+"\n", s.Name)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// renderSetup is p's setup document from its roles (§2.4): on the
// certificate route setupblock's Setup and ConsoleGuide, or for a project the
// setup makes SetupNewProject and ConsoleGuideNewProject, for the reader's
// and the writer's anchors, each with the provider p drew for it; on
// google_made_key setupblock's GoogleMadeKey, with no role, whose project is
// always there. Any other route, a certificate route without both roles, and
// a renderer's refusal are errSetupUnrendered, which quotes none of
// setupblock's words. It is pure.
func renderSetup(p *config.Pending, roles []setupRole) (installSetup, error) {
	unrendered := fmt.Errorf(errSetupUnrendered, p.Name, p.Name)
	doc := installSetup{
		installDocument: installDocumentOf(installSetupKind),
		Name:            p.Name, Provider: p.Provider, Project: p.Project, ProjectOrigin: projectOriginOf(p), Region: p.Region,
		CostLimit: costLimitEntry{Cents: cents(p.CostLimit.Amount), Currency: p.CostLimit.Currency, Period: p.CostLimit.Period},
		Route:     p.Route, State: stateOnceShown(p), Expect: expectOfPending(p), Anchors: []setupAnchor{},
	}
	inst := setupInstance(p)
	switch p.Route {
	case config.RouteCertificate:
		if len(roles) != 2 || roles[0].role != devicekey.Reader || roles[1].role != devicekey.Writer {
			return installSetup{}, unrendered
		}
		dev := setupDevice(p, roles)
		renderBlock, renderGuide := setupblock.Setup, setupblock.ConsoleGuide
		if p.ProjectOrigin == config.ProjectFromSetup {
			renderBlock, renderGuide = setupblock.SetupNewProject, setupblock.ConsoleGuideNewProject
		}
		block, err := renderBlock(inst, dev)
		if err != nil {
			return installSetup{}, unrendered
		}
		guide, err := renderGuide(inst, dev)
		if err != nil {
			return installSetup{}, unrendered
		}
		doc.Block, doc.SHA256 = block.Text, block.SHA256
		doc.Guide = &setupGuide{Text: guide.Block.Text, SHA256: guide.Block.SHA256, Steps: []setupGuideStep{}}
		for _, st := range guide.Steps {
			step := setupGuideStep{Title: st.Title, Prose: st.Prose, Values: []setupGuideValue{}}
			for _, v := range st.Values {
				step.Values = append(step.Values, setupGuideValue{Label: v.Label, Value: v.Value})
			}
			doc.Guide.Steps = append(doc.Guide.Steps, step)
		}
		for _, r := range roles {
			doc.Anchors = append(doc.Anchors, setupAnchor{Role: r.role.String(),
				PEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: r.anchorDER}))})
		}
	case config.RouteGoogleMadeKey:
		if len(roles) != 0 || p.ProjectOrigin != "" {
			return installSetup{}, unrendered
		}
		block, err := setupblock.GoogleMadeKey(inst)
		if err != nil {
			return installSetup{}, unrendered
		}
		doc.Block, doc.SHA256 = block.Text, block.SHA256
	default:
		return installSetup{}, unrendered
	}
	return doc, nil
}

// renderAbandon is the teardown of p's setup, as --abandon prints it (ADR
// 0024 D7, M3b.14): setupblock's Abandon of p's project and three accounts,
// with the pool and the roles whose anchors read on the certificate route
// (removalRoles), each with the provider p drew for it. With no role there
// it removes the grants and the three accounts and keeps the pool and its
// providers; on every other route the block names no pool. A project the
// setup made is named as any other, and stays: the block is the same, and the
// result says so (ownProject). A refusal is msgAbandonUnrendered, in fixed
// words.
func renderAbandon(p *config.Pending, roles []setupRole) (*releaseTeardown, error) {
	inst := setupblock.Instance{Project: p.Project, ReaderAccount: p.Draw.ReaderAccount,
		WriterAccount: p.Draw.WriterAccount, NodeAccount: p.Draw.NodeAccount}
	var dev setupblock.Device
	if p.Route == config.RouteCertificate {
		inst.Pool = p.Draw.Pool
		dev = setupDevice(p, roles)
	}
	b, err := setupblock.Abandon(inst, dev)
	if err != nil {
		return nil, fmt.Errorf(msgAbandonUnrendered, p.Name)
	}
	return &releaseTeardown{Block: b.Text, SHA256: b.SHA256, pool: inst.Pool != "", ownProject: p.ProjectOrigin == config.ProjectFromSetup}, nil
}

// setupWant is what an answer at install's prompt, or in --coordinates, is
// checked against: the setup line's values but the number, which the line
// gives (setupblock.CheckSetupLine); the number a verified entry or a
// record holds, which an answer must give again; and whether the bare
// number is taken (H6, C27).
type setupWant struct {
	line       setupblock.SetupLine
	number     string
	bareNumber bool
	// noBare is why a bare number is not taken, errBareNumberNeedsLine where
	// it is nil.
	noBare error
}

// lineOnly is w with no bare number taken, at any state: --verify-only's
// (docs/design/install-wizard-design.md §5.5).
func (w setupWant) lineOnly() setupWant {
	w.bareNumber, w.noBare = false, errBareNumberVerifyOnly
	return w
}

// wantOfPending is p's setupWant: the project, the pool and both providers
// on the certificate route (none on google_made_key, whose line names no
// pool, DES:1912), and the three accounts; the number p holds once
// verified; and the bare number taken on the certificate route, the console
// guide's, at every state, and on google_made_key only once verified, where
// it must equal the verified number: before then the line is the only
// evidence that fallback 3's block completed (C27).
func wantOfPending(p *config.Pending) setupWant {
	w := setupWant{line: setupblock.SetupLine{Project: p.Project, ReaderAccount: p.Draw.ReaderAccount,
		WriterAccount: p.Draw.WriterAccount, NodeAccount: p.Draw.NodeAccount}}
	if p.Route == config.RouteCertificate {
		w.line.Pool, w.line.ReaderProvider, w.line.WriterProvider = p.Draw.Pool, p.Draw.ReaderProvider, p.Draw.WriterProvider
		w.bareNumber = true
	}
	if p.State == config.PendingVerified {
		w.number, w.bareNumber = p.ProjectNumber, true
	}
	return w
}

// wantOfRecord is the setupWant of a record whose install's hand-off did
// not finish (§3.4): the line's values from the record's identity, its
// providers from its roles, and the number it holds, which the answer must
// give again, a bare number included.
func wantOfRecord(meta *config.InstanceMetadata, id *config.Identity) setupWant {
	return setupWant{
		line: setupblock.SetupLine{Project: meta.Project, Pool: id.Pool,
			ReaderProvider: roleProvider(id, config.RoleReader), WriterProvider: roleProvider(id, config.RoleWriter),
			ReaderAccount: id.ReaderAccount, WriterAccount: id.WriterAccount, NodeAccount: id.NodeAccount},
		number:     id.ProjectNumber,
		bareNumber: true,
	}
}

// The answer's refusals beyond setupblock's (H6, C27), in fixed words that
// quote nothing of the answer.
var (
	errBareNumberNeedsLine = errors.New("a project number alone is taken on the console route; this setup's block prints a line once it completed, so paste that line")
	errNumberNotVerified   = errors.New("the answer gives another project number than the one this setup was verified with; paste the line this setup's block printed")
	// errBareNumberVerifyOnly is --verify-only's: it never takes the number
	// alone, which would verify a setup nobody saw complete.
	errBareNumberVerifyOnly = errors.New("--verify-only takes the line this setup's block printed, not a project number alone, which --coordinates takes without --verify-only")
	// errAnswerTooLong is stdin's answer past maxStdinAnswer.
	errAnswerTooLong = errors.New("stdin holds far more than a setup line; give it the line alone")
	// errLineManyPieces is a line the terminal broke into more pieces than
	// the prompt joins (B151).
	errLineManyPieces = errors.New("the line is still not whole after four lines of it; copy it from a wider window, or give the whole copy to --coordinates")
)

// lineRefusedError is a refusal of the operator's line, or of the number
// alone: its text as it is, the kind line_refused, and in setupblock's own
// words which field was refused and why, for a JSON envelope. None of the
// three quotes the answer.
type lineRefusedError struct {
	err     error
	refusal output.LineRefusal
}

func (e *lineRefusedError) Error() string                   { return e.err.Error() }
func (e *lineRefusedError) Unwrap() error                   { return e.err }
func (e *lineRefusedError) ErrorKind() string               { return kindLineRefused }
func (e *lineRefusedError) LineRefusal() output.LineRefusal { return e.refusal }

// lineRefused is err, the refusal an operator reads, as line_refused for
// cause: checkAnswer's. A bare number where a whole line is needed is a
// line without its fields; a number that is not the verified one, or not
// the project's own, is another value than the one expected; more on stdin
// than a line could be is not one line. Any other cause is no refusal of the
// line but of the values it was to be held to, farcast's own (setupblock's
// ErrInput), so err is returned as it is: a second paste would not answer
// it.
func lineRefused(err, cause error) error {
	field, reason := "", ""
	var le *setupblock.LineError
	switch {
	case errors.As(cause, &le):
		field, reason = le.Field, le.Reason
	case errors.Is(cause, errBareNumberNeedsLine), errors.Is(cause, errBareNumberVerifyOnly):
		field, reason = setupblock.FieldFields, setupblock.ReasonCount
	case errors.Is(cause, errAnswerTooLong):
		field, reason = setupblock.FieldLine, setupblock.ReasonShape
	case errors.Is(cause, errNumberNotVerified):
		field, reason = setupblock.FieldNumber, setupblock.ReasonMismatch
	default:
		return err
	}
	return &lineRefusedError{err: err, refusal: output.LineRefusal{Line: setupblock.LineSetup, Field: field, Reason: reason}}
}

// answerRefused is msgAnswerRefused for --coordinates' answer, cause being
// checkAnswer's.
func answerRefused(name string, cause error) error {
	return lineRefused(fmt.Errorf(msgAnswerRefused, name, cause), cause)
}

// stdinAnswer is the --coordinates that reads its answer from stdin, so the
// line never sits in an argv.
const stdinAnswer = "-"

// maxStdinAnswer is the most of stdin that is read for an answer: a setup
// line is under 300 bytes, and a copy of one broken into pieces and
// indented is far under this.
const maxStdinAnswer = 4 << 10

// checkCoordinates is --coordinates' answer held to w (checkWholeAnswer):
// the flag's own value, or all of stdin, read here and not before, so a run
// refused earlier reads nothing. A run stopped while it reads takes no
// answer, whatever stdin held by then. A refusal is answerRefused's. Nothing
// returned quotes the answer.
func (c *installCommand) checkCoordinates(ctx context.Context, env *Env, w setupWant) (number string, err error) {
	answer := c.coordinates
	if c.readsStdin() {
		read, err := readUnlessStopped(ctx, io.LimitReader(env.In, maxStdinAnswer+1))
		if ctx.Err() != nil {
			return "", fmt.Errorf(msgStdinStopped, c.name, ctx.Err())
		}
		if err != nil {
			return "", fmt.Errorf(msgStdinUnread, c.name)
		}
		if len(read) > maxStdinAnswer {
			return "", answerRefused(c.name, errAnswerTooLong)
		}
		answer = string(read)
	}
	if number, err = checkWholeAnswer(answer, w); err != nil {
		return "", answerRefused(c.name, err)
	}
	return number, nil
}

// readUnlessStopped is io.ReadAll of in, given up when ctx is done, as an
// interrupt makes it: a pipe whose writer never closes it would otherwise
// keep the run waiting. The read goes on in its goroutine, and its answer is
// dropped.
func readUnlessStopped(ctx context.Context, in io.Reader) ([]byte, error) {
	type answer struct {
		raw []byte
		err error
	}
	got := make(chan answer, 1)
	go func() {
		raw, err := io.ReadAll(in)
		got <- answer{raw: raw, err: err}
	}()
	select {
	case r := <-got:
		return r.raw, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// checkWholeAnswer is checkAnswer of an answer that arrived whole, the
// flag's or all of stdin: one it refuses that begins with the setup line's
// tag is joined as the prompt joins its pieces, with no bound on how many,
// since none is waited for. A line and anything else, before it or after, is
// refused.
func checkWholeAnswer(answer string, w setupWant) (number string, err error) {
	number, err = checkAnswer(answer, w)
	if b := brokenLineOf(w); err != nil && b.starts(answer) {
		number, err = b.whole(answer, w)
	}
	return number, err
}

// regionShaped reports whether region has the shape of a region's name:
// setupblock's rule, asked here because this file is the one that imports
// it for install.
func regionShaped(region string) bool { return setupblock.IsRegionName(region) }

// checkAnswer checks answer, the human's line or bare number, against w
// and returns the project's number it gives. Surrounding white space is
// trimmed. An answer of 1 to 20 digits alone (config.CheckProjectNumber) is
// the bare number, taken only where w takes one (errBareNumberNeedsLine);
// anything else is a setup line, which setupblock.CheckSetupLine holds to
// w's values field by field, its *LineError returned wrapped as it is, in
// its fixed words. Where w holds a number, the answer must give that one
// (errNumberNotVerified). Nothing returned quotes the answer.
func checkAnswer(answer string, w setupWant) (number string, err error) {
	a := strings.TrimSpace(answer)
	if config.CheckProjectNumber(a) == nil {
		if !w.bareNumber {
			if w.noBare != nil {
				return "", w.noBare
			}
			return "", errBareNumberNeedsLine
		}
		number = a
	} else {
		got, err := setupblock.CheckSetupLine(a, w.line)
		if err != nil {
			return "", fmt.Errorf("%w", err)
		}
		number = got.Number
	}
	if w.number != "" && number != w.number {
		return "", errNumberNotVerified
	}
	return number, nil
}

// maxLinePieces is how many lines askLine reads as one setup line: the one
// it was given and up to three more a terminal broke it into.
const maxLinePieces = 4

// maxNumberDigits is the longest project number a setup line gives, as
// setupblock's number shape and config.CheckProjectNumber take it.
const maxNumberDigits = 20

// brokenLine is the setup line a pending install takes, as askLine joins one
// a terminal broke (the install walk of 2026-12-21): setupWant's line as
// setupblock renders it, AbsentField for a field it does not have, split at
// its single spaces. fields[0] is the tag and fields[2] the number's place,
// the one field not known before the line comes back. The zero value joins
// nothing: a want setupblock does not render is one checkAnswer refuses
// every line against anyway.
type brokenLine struct {
	fields []string
}

// brokenLineOf is w's brokenLine. The line is rendered with a placeholder
// number, which line replaces. The field after the number is the pool's ID,
// which begins with a letter, or AbsentField, never a digit, so where the
// number ends in a text with no white space is never in doubt; a rendering
// that broke that would join nothing.
func brokenLineOf(w setupWant) brokenLine {
	l := w.line
	l.Number = "0"
	s, err := l.Line()
	if err != nil {
		return brokenLine{}
	}
	f := strings.Split(s, " ")
	if len(f) != 9 || f[0] != setupblock.SetupLineTag || f[1] == "" || f[3] == "" || isDigit(f[3][0]) {
		return brokenLine{}
	}
	return brokenLine{fields: f}
}

// starts reports whether answer begins with the setup line's tag as a
// word: after any leading white space, the tag, then white space or nothing
// more (a break right after the tag).
func (b brokenLine) starts(answer string) bool {
	if b.fields == nil {
		return false
	}
	rest, ok := strings.CutPrefix(strings.TrimLeftFunc(answer, unicode.IsSpace), b.fields[0])
	if !ok {
		return false
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || unicode.IsSpace(r)
}

// text is the text of pieces after the tag with every white space removed:
// the first piece's leading white space and its tag dropped (starts held
// them there), then every piece's text but its white space.
func (b brokenLine) text(pieces []string) string {
	first := strings.TrimPrefix(strings.TrimLeftFunc(pieces[0], unicode.IsSpace), b.fields[0])
	noSpace := func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}
	var sb strings.Builder
	sb.WriteString(strings.Map(noSpace, first))
	for _, p := range pieces[1:] {
		sb.WriteString(strings.Map(noSpace, p))
	}
	return sb.String()
}

// lineState is where a joined text stands against the lines an install
// takes.
type lineState int

const (
	lineBroken lineState = iota // no line the install takes begins with it
	linePrefix                  // a proper prefix of one
	lineWhole                   // a whole one
)

// match is where text, a line after its tag with no white space, stands:
// the project's ID, then 1 to maxNumberDigits digits, then every field after
// the number as fields holds it, a whole such line, whose number it returns,
// a proper prefix of one, or neither.
func (b brokenLine) match(text string) (lineState, string) {
	project, tail := b.fields[1], strings.Join(b.fields[3:], "")
	if len(text) <= len(project) {
		if strings.HasPrefix(project, text) {
			return linePrefix, ""
		}
		return lineBroken, ""
	}
	rest, ok := strings.CutPrefix(text, project)
	if !ok {
		return lineBroken, ""
	}
	n := 0
	for n < len(rest) && isDigit(rest[n]) {
		n++
	}
	switch {
	case n > maxNumberDigits:
		return lineBroken, ""
	case n == len(rest):
		// The number, which the line may go on with.
		return linePrefix, ""
	case n == 0:
		return lineBroken, ""
	case rest[n:] == tail:
		return lineWhole, rest[:n]
	case strings.HasPrefix(tail, rest[n:]):
		return linePrefix, ""
	}
	return lineBroken, ""
}

// line is the canonical setup line, its fields separated by single spaces,
// with number in the number's place.
func (b brokenLine) line(number string) string {
	f := slices.Clone(b.fields)
	f[2] = number
	return strings.Join(f, " ")
}

// join reads on from first, an answer starts holds and checkAnswer refused,
// as askLine says: through the prompter's reads, which ask nothing, while
// the text of the lines read is a proper prefix of a line the install takes,
// up to maxLinePieces lines in all. Once it is a whole one, the canonical
// line is checked as an answer is (checkAnswer), so its number is returned
// or refused as a pasted line's would be. At the bound a text that is still
// a proper prefix is errLineManyPieces: the rest of the line is what the
// prompt reads next, and refuses, unless a piece of it is digits alone, which
// is a bare project number (B222). Once a line read makes it neither, the
// lines read are checked as one, each without its surrounding white space
// and joined by single spaces, and checkAnswer refuses them in its own words:
// their text is no whole line, and so no line checkAnswer takes. No line
// after that one is read. closed is the input closing before either.
func (b brokenLine) join(prompt *prompter, first string, w setupWant) (number string, closed bool, err error) {
	pieces := []string{first}
	for {
		state, n := b.match(b.text(pieces))
		switch {
		case state == lineWhole:
			number, err = checkAnswer(b.line(n), w)
			return number, false, err
		case state == linePrefix && len(pieces) == maxLinePieces:
			return "", false, errLineManyPieces
		case state == lineBroken:
			var read []string
			for _, p := range pieces {
				if p = strings.TrimSpace(p); p != "" {
					read = append(read, p)
				}
			}
			number, err = checkAnswer(strings.Join(read, " "), w)
			return number, false, err
		}
		next, rerr := prompt.read()
		if rerr != nil {
			return "", true, nil
		}
		pieces = append(pieces, next)
	}
}

// whole is answer, a text starts holds and checkAnswer refused, as one setup
// line a terminal broke anywhere: its text after the tag, every white space
// removed, must be exactly a line the install takes, which is then rebuilt
// and checked as join does. Any other is refused in checkAnswer's words for
// its words joined by single spaces. A break only adds white space, so a line
// of this install's has more words than fields, or is whole once its words are
// joined: one of as many words or fewer is not joined, since that could move a
// digit from one field to the next and make another project's line this one's.
func (b brokenLine) whole(answer string, w setupWant) (number string, err error) {
	words := strings.Fields(answer)
	if state, n := b.match(b.text([]string{answer})); state == lineWhole && len(words) > len(b.fields) {
		return checkAnswer(b.line(n), w)
	}
	return checkAnswer(strings.Join(words, " "), w)
}

// pendingStoreWords is a pending store's refusal in fixed words, for
// instance name: config's and devicekey's own words can name an absolute
// path (the store's), so none is quoted.
func pendingStoreWords(name string, err error) string {
	switch {
	case errors.Is(err, devicekey.ErrUnsafeMode), errors.Is(err, config.ErrUnsafePath):
		return "other accounts on this machine can reach it, or it is a symbolic link or not a plain file or directory: make pending/" + name +
			"/ private (chmod -R go-rwx) and run it again, or 'farcast install --name " + name + " --abandon' removes it"
	case errors.Is(err, devicekey.ErrAnchorExpired):
		return "its anchor has ended"
	case errors.Is(err, devicekey.ErrStoreExists):
		return "the key directory already holds keys"
	}
	return localWords(err)
}
