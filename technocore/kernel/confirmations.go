package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kube"
)

// ConfirmationsVersion is the shape of the confirmations document.
const ConfirmationsVersion = 1

// Where the operator leaves confirmed figures for the kernel to pick up.
const (
	DefaultConfirmationsName = "technocore-confirmed"
	confirmationsKey         = "confirmations.json"
)

// Confirmations is the document the operator's machine writes and the kernel
// reads: the provider's own figures for windows that have closed.
//
// It is a separate object from the checkpoint, written by a different party,
// and the kernel is granted only `get` on it. That asymmetry is the point: the
// kernel cannot put a figure there that would loosen its own guard. Its right
// to `create` covers every name, so `farcast kernel deploy` makes this object
// before it gives the kernel that right ([EmptyConfigMap]). The clamp of
// [ADR 0009] decision 5 holds besides, for a figure whoever wrote it: none
// moves the estimate more than it allows.
//
// [ADR 0009]: ../../docs/adr/0009-technocore-kernel-and-cost-metering.md
type Confirmations struct {
	Version       int                 `json:"version"`
	Confirmations []cost.Confirmation `json:"confirmations"`
}

// ConfirmationSource supplies the provider's confirmed figures.
type ConfirmationSource interface {
	// Load returns every confirmation the operator has pushed. An absent
	// document is not an error: an instance whose operator has confirmed
	// nothing runs on `expected` alone, correctly and visibly.
	Load(ctx context.Context) ([]cost.Confirmation, error)
}

// ConfigMapConfirmations reads confirmations from a ConfigMap.
type ConfigMapConfirmations struct {
	Client    ConfigMapClient
	Namespace string
	Name      string
}

// NewConfigMapConfirmations returns a source using the default location.
func NewConfigMapConfirmations(c ConfigMapClient) *ConfigMapConfirmations {
	return &ConfigMapConfirmations{Client: c, Namespace: DefaultCheckpointNamespace, Name: DefaultConfirmationsName}
}

func (s *ConfigMapConfirmations) names() (string, string) {
	ns, name := s.Namespace, s.Name
	if ns == "" {
		ns = DefaultCheckpointNamespace
	}
	if name == "" {
		name = DefaultConfirmationsName
	}
	return ns, name
}

// Load reads the confirmations document.
func (s *ConfigMapConfirmations) Load(ctx context.Context) ([]cost.Confirmation, error) {
	ns, name := s.names()
	cm, err := s.Client.GetConfigMap(ctx, ns, name)
	if errors.Is(err, kube.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("kernel: read confirmations: %w", err)
	}
	raw, ok := cm.Data[confirmationsKey]
	if !ok || raw == "" {
		return nil, nil
	}
	var doc Confirmations
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, fmt.Errorf("%w: %w", errConfirmationsForm, err)
	}
	if doc.Version != ConfirmationsVersion {
		return nil, fmt.Errorf("%w %d (this build reads %d)",
			errConfirmationsVersion, doc.Version, ConfirmationsVersion)
	}
	return doc.Confirmations, nil
}

// Marshal renders a confirmations document for the operator side to write.
func Marshal(cs []cost.Confirmation) ([]byte, error) {
	return json.Marshal(Confirmations{Version: ConfirmationsVersion, Confirmations: cs})
}

// EmptyConfigMap is the document before the operator has entered a figure, as
// JSON. `farcast kernel deploy` creates it and never applies it, so it cannot
// replace figures that are there. From then on the document always has a version
// to be written at, and two machines that enter a first figure at the same
// moment cannot lose one.
func EmptyConfigMap() ([]byte, error) {
	blob, err := Marshal([]cost.Confirmation{})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{
			"name": DefaultConfirmationsName, "namespace": DefaultCheckpointNamespace,
			"labels": map[string]string{"app.kubernetes.io/name": "technocore", "app.kubernetes.io/managed-by": "farcast"},
		},
		"data": map[string]string{confirmationsKey: string(blob)},
	})
}

// RenderConfigMap produces the ConfigMap the operator's machine applies and
// the kernel reads.
//
// It lives beside Load deliberately. The writer is the operator's CLI and the
// reader is an in-cluster process, and the one failure mode that would survive
// every unit test on both sides is the two of them disagreeing about a name —
// the key, the object, the version field. Rendering and parsing from the same
// file makes that disagreement impossible to introduce in one place only.
func RenderConfigMap(namespace, name string, cs []cost.Confirmation) ([]byte, error) {
	if namespace == "" {
		namespace = DefaultCheckpointNamespace
	}
	if name == "" {
		name = DefaultConfirmationsName
	}
	blob, err := Marshal(cs)
	if err != nil {
		return nil, fmt.Errorf("kernel: encode confirmations: %w", err)
	}
	// A literal block scalar carries the JSON verbatim: it is a single line,
	// so no escaping is needed and no quoting dialect can mangle a scope name
	// that happens to contain an apostrophe.
	var b strings.Builder
	fmt.Fprintf(&b, "apiVersion: v1\nkind: ConfigMap\nmetadata:\n")
	fmt.Fprintf(&b, "  name: %s\n  namespace: %s\n", name, namespace)
	fmt.Fprintf(&b, "  labels:\n    app.kubernetes.io/name: technocore\n    app.kubernetes.io/managed-by: farcast\n")
	fmt.Fprintf(&b, "data:\n  %s: |\n    %s\n", confirmationsKey, blob)
	return []byte(b.String()), nil
}

// ConfirmationsKey is the ConfigMap data key the document lives under. It is
// exported because the operator-side command writes the same object the kernel
// reads, and two spellings of one key is a bug that only shows up in
// production.
func ConfirmationsKey() string { return confirmationsKey }

// Why a confirmations document is no use to this kernel.
var (
	errConfirmationsForm    = errors.New("kernel: decode confirmations")
	errConfirmationsVersion = errors.New("kernel: unknown confirmations version")
)

// What Report.ConfirmationsErr says. The texts are fixed and never repeat the
// document: it comes from outside, and this ends in a checkpoint and in a log.
const (
	confirmationsUnread   = "TechnoCore could not read the provider's figures (farcast-system/technocore-confirmed), so it keeps its own. It tries again at its next look"
	confirmationsDamaged  = "the provider's figures (farcast-system/technocore-confirmed) are not written the way `farcast kernel confirm` writes them, so TechnoCore keeps its own. Entering them again writes them anew"
	confirmationsVersion  = "the provider's figures (farcast-system/technocore-confirmed) were written by another version of farcast, so TechnoCore keeps its own. `farcast kernel deploy` from that farcast brings the kernel up to it"
	confirmationsUnusable = "TechnoCore cannot use at least one of the provider's figures (farcast-system/technocore-confirmed), and keeps its own for those days. `farcast kernel confirm` for the same days replaces it"
	confirmationsLeftOut  = "TechnoCore's own checkpoint held a figure of the provider's that it cannot use. It left that figure out, and keeps its own for those days. `farcast kernel confirm` for the same days enters it again"
)

// applyConfirmations feeds any new confirmations into the ledger.
//
// Already-applied windows come back as ErrWindowOverlaps and windows belonging
// to another period as ErrWindowOutsidePeriod; both are expected every tick
// once the operator has pushed anything at all, so neither is reported.
// Anything else is the operator's data being wrong, and the report says so.
//
// None of it stops the tick (ADR 0026 decision 10). A document the kernel cannot
// use would otherwise switch off the metering, and with it everything the cost
// limit is for. The kernel keeps its own figure and uses what it can.
//
// A figure that Restore had to leave out is reported in the same place, at the
// first look and until a document comes that is all usable. The total may have
// fallen without it.
func (r *Reconciler) applyConfirmations(ctx context.Context, rep *Report) {
	if r.leftOut {
		rep.ConfirmationsErr = confirmationsLeftOut
	}
	if r.Confirmations == nil {
		return
	}
	cs, err := r.Confirmations.Load(ctx)
	switch {
	case errors.Is(err, errConfirmationsForm):
		rep.ConfirmationsErr = confirmationsDamaged
	case errors.Is(err, errConfirmationsVersion):
		rep.ConfirmationsErr = confirmationsVersion
	case err != nil:
		rep.ConfirmationsErr = confirmationsUnread
	}
	if err != nil {
		return
	}
	usable := len(cs) > 0
	for _, c := range cs {
		if c.EnteredAt.After(rep.At) {
			// The newer entry for the same days wins. This one would win against
			// every correction until its time has come.
			rep.ConfirmationsErr, usable = confirmationsUnusable, false
			continue
		}
		d, err := r.Ledger.Confirm(c)
		switch {
		case errors.Is(err, cost.ErrWindowOverlaps), errors.Is(err, cost.ErrWindowOutsidePeriod):
			continue
		case err != nil:
			rep.ConfirmationsErr, usable = confirmationsUnusable, false
			continue
		}
		rep.ConfirmationsApplied++
		if d != nil {
			rep.ConfirmationsRefused++
		}
	}
	if usable {
		r.leftOut = false
	}
}

// refusedConfirmation reports whether err says that a ledger does not take one
// of its confirmations.
func refusedConfirmation(err error) bool {
	return slices.ContainsFunc([]error{
		cost.ErrWindowOutsidePeriod, cost.ErrWindowEmpty, cost.ErrWindowOverlaps,
		cost.ErrAmountNegative, cost.ErrPublicNegative, cost.ErrPublicAboveBill,
	}, func(refused error) bool { return errors.Is(err, refused) })
}

// restoreLedger rebuilds the ledger of a checkpoint, and says whether it had to
// leave one of the provider's figures out.
//
// A stored confirmation that the ledger refuses is left out, and the kernel's
// own figure stands for those days. Failing instead would leave the instance
// with no kernel at all, which is the one state in which nothing stops
// (ADR 0026 decision 10). It loosens nothing: cost.Restore replays every
// confirmation through the ledger's own rules so that a damaged or tampered one
// cannot correct the model, and here it cannot either. The operator's own
// document is read again at every look.
func restoreLedger(s cost.Snapshot) (ledger *cost.Ledger, leftOut bool, err error) {
	ledger, err = cost.Restore(s)
	if !refusedConfirmation(err) {
		return ledger, false, err
	}
	stored := s.Confirmations
	s.Confirmations = nil
	if ledger, err = cost.Restore(s); err != nil {
		return nil, false, err
	}
	for _, c := range stored {
		_, _ = ledger.Confirm(c) // a refused one changes nothing
	}
	return ledger, true, nil
}
