package setupblock

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
)

// This file is the package's one importer of devicekey (custody_scan_test.go
// lists it): the inputs' role and ID types, and the trust store, condition
// and mapping each provider is rendered with. It opens no key.

// Instance is an instance's non-secret coordinates, as its record keeps them
// (config.Identity): each value is printed into an Owner's shell, so each is
// checked against the one alphabet it may be rendered in before anything is
// rendered. It holds no instance name: no block names the instance (D3).
type Instance struct {
	// Project is the project's ID.
	Project string
	// Pool is the workload identity pool's ID, drawn per instance.
	Pool string
	// ReaderAccount, WriterAccount and NodeAccount are the IDs of the
	// instance's three service accounts, drawn per instance, never their
	// emails.
	ReaderAccount string
	WriterAccount string
	NodeAccount   string
	// ConditionTitle is the title of the writer's storage condition, drawn
	// per instance (D5, D7).
	ConditionTitle string
	// BucketPrefix is what every bucket name the instance mints begins with;
	// the writer's storage condition names it. FarCast passes
	// datasphere.BucketNamePrefix.
	BucketPrefix string
	// CertificateGrant says that ReserveAddress's block was shown for this
	// instance, so the writer may hold certificateGrant. Release and Abandon
	// take it back then.
	CertificateGrant bool
}

// Anchor is one of a device's roles: its provider's ID, its role ID, and its
// anchor certificate's DER, the one trust anchor its provider holds.
type Anchor struct {
	Role      devicekey.Role
	Provider  string
	RoleID    devicekey.RoleID
	AnchorDER []byte
}

// Device is a device's roles, one Anchor each: a reader alone, or a reader
// and a writer (D2). AddWriterRole takes a writer alone, and Renew either.
type Device struct {
	Roles []Anchor
}

// Provider is a provider a teardown removes, by its ID, with the role ID its
// principal ends in (D3): for a provider this machine did not make, the ID
// read from its condition through ParseProvider (M3b.15).
type Provider struct {
	ID     string
	RoleID devicekey.RoleID
}

// ErrInput is every refusal of an input. The error that wraps it names the
// field and the shape it must have, and never the value.
var ErrInput = errors.New("setupblock: an input is not one a block is rendered from")

// refuse is ErrInput, with what is wrong.
func refuse(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInput}, a...)...)
}

// The shapes, config's (config/identity.go) and Google's. Go's $ matches only
// at the end of the text, so no trailing newline passes.
var (
	projectShape = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
	longIDShape  = regexp.MustCompile(`^[a-z][a-z0-9]{31}$`)
	shortIDShape = regexp.MustCompile(`^[a-z][a-z0-9]{29}$`)
	// prefixShape is a bucket name prefix: 4 to 40 of a-z, 0-9 and -, a
	// letter first. Never empty: an empty prefix would put every bucket in
	// the project under the writer's storage role.
	prefixShape = regexp.MustCompile(`^[a-z][a-z0-9-]{3,39}$`)
)

// The shapes, as a refusal names them.
const (
	shapeProject = "6 to 30 of a-z, 0-9 and -, starting with a letter and not ending with -"
	shapeLongID  = "32 of a-z and 0-9, starting with a letter"
	shapeShortID = "30 of a-z and 0-9, starting with a letter"
	shapePrefix  = "4 to 40 of a-z, 0-9 and -, starting with a letter"
)

// field is one of Instance's fields a renderer needs.
type field uint

const (
	needProject field = 1 << iota
	needPool
	needReader
	needWriter
	needNode
	needTitle
	needPrefix
)

// The field sets the renderers need.
const (
	needAccounts = needReader | needWriter | needNode
	needInstance = needProject | needAccounts | needTitle | needPrefix
	needAll      = needInstance | needPool
	needDevice   = needProject | needPool | needReader | needWriter
)

// checkInstance refuses a present value outside its shape, a needed value
// that is absent, and two accounts sharing an ID.
func checkInstance(inst Instance, need field) error {
	for _, f := range []struct {
		name, value string
		shape       *regexp.Regexp
		what        string
		bit         field
	}{
		{"Instance.Project", inst.Project, projectShape, shapeProject, needProject},
		{"Instance.Pool", inst.Pool, longIDShape, shapeLongID, needPool},
		{"Instance.ReaderAccount", inst.ReaderAccount, shortIDShape, shapeShortID, needReader},
		{"Instance.WriterAccount", inst.WriterAccount, shortIDShape, shapeShortID, needWriter},
		{"Instance.NodeAccount", inst.NodeAccount, shortIDShape, shapeShortID, needNode},
		{"Instance.ConditionTitle", inst.ConditionTitle, shortIDShape, shapeShortID, needTitle},
		{"Instance.BucketPrefix", inst.BucketPrefix, prefixShape, shapePrefix, needPrefix},
	} {
		switch {
		case f.value == "" && need&f.bit != 0:
			return refuse("%s is empty, and this block needs it", f.name)
		case f.value != "" && !f.shape.MatchString(f.value):
			return refuse("%s is not %s", f.name, f.what)
		}
	}
	r, w, n := inst.ReaderAccount, inst.WriterAccount, inst.NodeAccount
	switch {
	case r != "" && (r == w || r == n):
		return refuse("Instance.ReaderAccount names another account's ID too")
	case w != "" && w == n:
		return refuse("Instance.WriterAccount names the node account's ID too")
	}
	return nil
}

// email is an account's email in the project; id and project are checked.
func email(id, project string) string {
	return id + "@" + project + ".iam.gserviceaccount.com"
}

// The device rules a renderer takes.
type deviceRule int

const (
	// ruleReaderFirst: a reader, and a writer or not (Setup, AddDevice,
	// Abandon and ConsoleGuide).
	ruleReaderFirst deviceRule = iota + 1
	// ruleWriterOnly: a writer alone (AddWriterRole).
	ruleWriterOnly
	// ruleAny: one or two roles, each at most once (Renew and
	// AbandonDeviceAdd: an unfinished AddWriterRole is abandoned with its
	// writer alone).
	ruleAny
)

// role is one of the device's roles, checked and ready to render.
type role struct {
	writer    bool
	provider  string
	idHex     string
	anchorDER []byte
}

// label is the role's word in a block's lines.
func (r role) label() string {
	if r.writer {
		return "writer"
	}
	return "reader"
}

// checkDevice checks dev under rule and returns its roles, the reader first:
// a role is reader or writer and named once; each provider is a provider
// ID's shape and named once (two anchors in one provider would be one trust
// store holding two, R12); each role ID is non-zero and its own (one ID in
// two conditions); and each anchor is a CA certificate whose CN is its role
// ID, as D2's anchor is (an anchor naming another ID would map its leaves to
// another principal).
func checkDevice(dev Device, rule deviceRule) ([]role, error) {
	if len(dev.Roles) == 0 || len(dev.Roles) > 2 {
		return nil, refuse("Device.Roles holds %d roles; a device has one or two", len(dev.Roles))
	}
	var out []role
	providers := map[string]bool{}
	ids := map[string]bool{}
	for i, a := range dev.Roles {
		f := fmt.Sprintf("Device.Roles[%d]", i)
		if a.Role != devicekey.Reader && a.Role != devicekey.Writer {
			return nil, refuse("%s.Role is neither the reader nor the writer", f)
		}
		r := role{writer: a.Role == devicekey.Writer, provider: a.Provider}
		if !longIDShape.MatchString(a.Provider) {
			return nil, refuse("%s.Provider is not %s", f, shapeLongID)
		}
		if a.RoleID.IsZero() {
			return nil, refuse("%s.RoleID is the zero role ID", f)
		}
		r.idHex = a.RoleID.Hex()
		if err := checkAnchor(a.AnchorDER, r.idHex); err != nil {
			return nil, refuse("%s.AnchorDER %s", f, err.Error())
		}
		r.anchorDER = slices.Clone(a.AnchorDER)
		for _, o := range out {
			if o.writer == r.writer {
				return nil, refuse("Device.Roles names the %s role twice", r.label())
			}
		}
		if providers[r.provider] {
			return nil, refuse("Device.Roles names one provider for two roles; each role has its own provider, holding its one anchor")
		}
		if ids[r.idHex] {
			return nil, refuse("Device.Roles names one role ID for two roles; each role has its own")
		}
		providers[r.provider], ids[r.idHex] = true, true
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b role) int {
		switch {
		case a.writer == b.writer:
			return 0
		case !a.writer:
			return -1
		}
		return 1
	})
	switch rule {
	case ruleReaderFirst:
		if out[0].writer {
			return nil, refuse("Device.Roles names no reader; a device holds the reader role first")
		}
	case ruleWriterOnly:
		if len(out) != 1 || !out[0].writer {
			return nil, refuse("Device.Roles must name the writer role alone")
		}
	}
	return out, nil
}

// checkAnchor refuses DER that is not a CA certificate whose subject's CN is
// idHex. Its words follow the field's name, and quote nothing.
func checkAnchor(der []byte, idHex string) error {
	c, err := x509.ParseCertificate(der)
	switch {
	case err != nil:
		return errors.New("is not a certificate")
	case !c.BasicConstraintsValid || !c.IsCA:
		return errors.New("is not a CA certificate")
	case c.Subject.CommonName != idHex:
		return errors.New("names another CN than its role ID")
	}
	return nil
}

// checkProviders checks a teardown's providers: each a provider ID's shape
// and named once, each with a non-zero role ID of its own.
func checkProviders(ps []Provider) ([]role, error) {
	if len(ps) == 0 {
		return nil, refuse("the providers list is empty")
	}
	var out []role
	seen, ids := map[string]bool{}, map[string]bool{}
	for i, p := range ps {
		f := fmt.Sprintf("providers[%d]", i)
		switch {
		case !longIDShape.MatchString(p.ID):
			return nil, refuse("%s.ID is not %s", f, shapeLongID)
		case p.RoleID.IsZero():
			return nil, refuse("%s.RoleID is the zero role ID", f)
		case seen[p.ID]:
			return nil, refuse("the providers list names one provider twice")
		case ids[p.RoleID.Hex()]:
			return nil, refuse("the providers list names one role ID for two providers")
		}
		seen[p.ID], ids[p.RoleID.Hex()] = true, true
		out = append(out, role{provider: p.ID, idHex: p.RoleID.Hex()})
	}
	return out, nil
}

// condition is D3's condition for the role: its one role ID, as both the
// issuer's and the subject's CN.
func (r role) condition() (string, error) {
	id, err := devicekey.ParseRoleID(r.idHex)
	if err != nil {
		return "", refuse("a role ID does not parse")
	}
	c := devicekey.AttributeCondition(id)
	if c == "" {
		return "", errors.New("setupblock: devicekey gave no condition")
	}
	return c, nil
}

// trustStore is the role's trust store document, its anchor alone (R13).
func (r role) trustStore() ([]byte, error) {
	return devicekey.TrustStoreYAML(r.anchorDER)
}

// anchorPEM is the role's anchor as one PEM block, for the console's Trust
// anchors field.
func (r role) anchorPEM() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: r.anchorDER}))
}

// attributeMapping is D3's mapping: the issuer's CN is google.subject.
const attributeMapping = devicekey.AttributeMapping
