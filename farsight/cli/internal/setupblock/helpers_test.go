package setupblock

// The tests' fixtures and the block parser, ported from the M3a probe's
// offline tests (walkm3ablocks_test.go: m3aParse, m3aSplitWords and their
// helpers). The probe file stays as it was walked.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
)

// testPrefix is the bucket prefix the tests render; FarCast's is
// datasphere.BucketNamePrefix, which the cli test holds equal to it.
const testPrefix = "farcast-"

// testDraw is a drawn ID of kind.
func testDraw(t *testing.T, kind devicekey.ObjectKind) string {
	t.Helper()
	id, err := devicekey.NewObjectID(kind, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// testInstance is an instance with every field drawn as install draws it.
func testInstance(t *testing.T) Instance {
	t.Helper()
	return Instance{
		Project:        "probe-project-1",
		Pool:           testDraw(t, devicekey.PoolID),
		ReaderAccount:  testDraw(t, devicekey.ServiceAccountID),
		WriterAccount:  testDraw(t, devicekey.ServiceAccountID),
		NodeAccount:    testDraw(t, devicekey.ServiceAccountID),
		ConditionTitle: testDraw(t, devicekey.ConditionTitle),
		BucketPrefix:   testPrefix,
	}
}

// testCA is a self-signed P-256 certificate with that CN, D2's anchor
// template when anchor, a leaf's shape when not. Its key is generated and
// dropped.
func testCA(t *testing.T, cn string, anchor bool) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		BasicConstraintsValid: true, IsCA: anchor, MaxPathLenZero: anchor,
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	if anchor {
		tmpl.KeyUsage = x509.KeyUsageCertSign
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

// testAnchor is one role of a device: a drawn provider, a drawn role ID,
// and an anchor made from devicekey's own template for it.
func testAnchor(t *testing.T, r devicekey.Role) Anchor {
	t.Helper()
	id, err := devicekey.NewRoleID(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := devicekey.NewSerial(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := devicekey.AnchorTemplate(id, serial, devicekey.NotBefore(time.Now()), &key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return Anchor{Role: r, Provider: testDraw(t, devicekey.ProviderID), RoleID: id, AnchorDER: der}
}

// testDevice is a writer-capable device: a reader and a writer.
func testDevice(t *testing.T) Device {
	t.Helper()
	return Device{Roles: []Anchor{testAnchor(t, devicekey.Reader), testAnchor(t, devicekey.Writer)}}
}

// testBlocks are every shell block, by name, from one instance and one
// device, and the anchors the renewal and the second device carry.
type testBlocks struct {
	inst    Instance
	dev     Device // the installing device, writer-capable
	other   Device // a further device: a reader and a writer
	renewed Device // dev's roles with new anchors under the same IDs
	reader  Device // a reader-only device
	blocks  map[string]Block
	guide   Guide
	// guideNew is ConsoleGuideNewProject's, for the same instance and device.
	guideNew Guide
}

// guides are the console guides by name, as renderAll names them.
func (tb *testBlocks) guides() map[string]Guide {
	return map[string]Guide{"guide": tb.guide, "guide-new": tb.guideNew}
}

// renewedOf is dev with a new anchor per role, under the same role ID and
// provider, as devicekey's anchor renewal makes it.
func renewedOf(t *testing.T, dev Device) Device {
	t.Helper()
	var out Device
	for _, a := range dev.Roles {
		b := a
		b.AnchorDER = testCA(t, a.RoleID.Hex(), true)
		out.Roles = append(out.Roles, b)
	}
	return out
}

// providersOf is dev's providers, as a revocation names them.
func providersOf(dev Device) []Provider {
	var out []Provider
	for _, a := range dev.Roles {
		out = append(out, Provider{ID: a.Provider, RoleID: a.RoleID})
	}
	return out
}

// providerIDs is dev's provider IDs.
func providerIDs(dev Device) []string {
	var out []string
	for _, a := range dev.Roles {
		out = append(out, a.Provider)
	}
	return out
}

// newProjectBlockNames are the blocks that make their project
// (SetupNewProject), of a writer-capable device and of a reader-only one.
// They ask after they read, so their first question is not their first
// lines, as every other block's is (asksFirst's rule).
var newProjectBlockNames = []string{"setup-new", "setup-new-reader"}

// shellBlockNames are every shell block renderAll renders.
var shellBlockNames = []string{
	"setup", "setup-reader", "setup-new", "setup-new-reader", "part", "google-made-key", "add-device", "add-device-reader", "add-writer",
	"renew", "device-rm", "abandon", "abandon-no-pool", "abandon-device-add", "release", "release-no-pool",
	"reserve-address", "return-address",
}

// testAddress is a public address, and testNames are hostnames that led to it.
var (
	testAddress = PublicAddress{Name: "x0address1", Region: "europe-west4", Address: "203.0.113.1"}
	testNames   = []string{"www.example.org", "example.org"}
)

// unreserved is a without its number, as it is before the first block ran.
func unreserved(a PublicAddress) PublicAddress {
	a.Address = ""
	return a
}

// renderAll renders every block and every console guide from tb's inputs.
// setup-new and guide-new are rendered from the instance setup and guide are:
// a project the setup makes is an ID in the same field.
func renderAll(inst Instance, dev, other, renewed, reader Device) (map[string]Block, map[string]Guide, error) {
	noPool := inst
	noPool.Pool = ""
	out := map[string]Block{}
	var err error
	add := func(name string, f func() (Block, error)) {
		if err != nil {
			return
		}
		var b Block
		if b, err = f(); err != nil {
			err = errors.Join(errors.New(name), err)
			return
		}
		out[name] = b
	}
	add("setup", func() (Block, error) { return Setup(inst, dev) })
	add("setup-reader", func() (Block, error) { return Setup(inst, reader) })
	add("setup-new", func() (Block, error) { return SetupNewProject(inst, dev) })
	add("setup-new-reader", func() (Block, error) { return SetupNewProject(inst, reader) })
	add("part", func() (Block, error) { return InstancePart(inst) })
	add("google-made-key", func() (Block, error) { return GoogleMadeKey(noPool) })
	add("add-device", func() (Block, error) { return AddDevice(inst, other) })
	add("add-device-reader", func() (Block, error) { return AddDevice(inst, reader) })
	add("add-writer", func() (Block, error) { return AddWriterRole(inst, other.Roles[1]) })
	add("renew", func() (Block, error) { return Renew(inst, renewed) })
	add("device-rm", func() (Block, error) { return DeviceRm(inst, providersOf(other)) })
	add("abandon", func() (Block, error) { return Abandon(inst, dev) })
	add("abandon-no-pool", func() (Block, error) { return Abandon(noPool, Device{}) })
	add("abandon-device-add", func() (Block, error) { return AbandonDeviceAdd(inst, other) })
	add("release", func() (Block, error) { return Release(inst, append(providerIDs(dev), providerIDs(other)...)) })
	add("release-no-pool", func() (Block, error) { return Release(noPool, nil) })
	add("reserve-address", func() (Block, error) { return ReserveAddress(inst, unreserved(testAddress)) })
	add("return-address", func() (Block, error) { return ReturnAddress(inst, testAddress, testNames, true) })
	if err != nil {
		return nil, nil, err
	}
	g, err := ConsoleGuide(inst, dev)
	if err != nil {
		return nil, nil, errors.Join(errors.New("guide"), err)
	}
	gn, err := ConsoleGuideNewProject(inst, dev)
	if err != nil {
		return nil, nil, errors.Join(errors.New("guide-new"), err)
	}
	return out, map[string]Guide{"guide": g, "guide-new": gn}, nil
}

// newTestBlocks renders every block from fresh inputs.
func newTestBlocks(t *testing.T) *testBlocks {
	t.Helper()
	tb := &testBlocks{inst: testInstance(t), dev: testDevice(t), other: testDevice(t)}
	tb.renewed = renewedOf(t, tb.dev)
	tb.reader = Device{Roles: []Anchor{testAnchor(t, devicekey.Reader)}}
	blocks, guides, err := renderAll(tb.inst, tb.dev, tb.other, tb.renewed, tb.reader)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	tb.blocks, tb.guide, tb.guideNew = blocks, guides["guide"], guides["guide-new"]
	if len(tb.blocks) != len(shellBlockNames) {
		t.Fatalf("%d blocks rendered, want %d", len(tb.blocks), len(shellBlockNames))
	}
	return tb
}

// ---- The parser (M3a's) ----

// hereDocBody is one inner here-document of a block.
type hereDocBody struct {
	tag, body string
	line      int // the index in lines of the line that opened it
}

// parsed is a block's script: its tag, its logical lines (continuations
// joined, inner here-document bodies left out), and its inner documents.
type parsed struct {
	tag   string
	lines []string
	docs  []hereDocBody
}

var (
	outerDoc = regexp.MustCompile(`^sh -s <<'([A-Z_]+)'$`)
	innerDoc = regexp.MustCompile(`<<'([A-Z_]+)'`)
)

// parse reads a block as the shell would: the outer here-document is the
// script, and each inner one ends at its own tag.
func parse(t *testing.T, name, text string) parsed {
	t.Helper()
	raw := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	m := outerDoc.FindStringSubmatch(raw[0])
	if m == nil || raw[len(raw)-1] != m[1] {
		t.Fatalf("%s: not one sh -s here-document", name)
	}
	p := parsed{tag: m[1]}
	raw = raw[1 : len(raw)-1]
	for i := 0; i < len(raw); i++ {
		l := raw[i]
		for strings.HasSuffix(l, `\`) && i+1 < len(raw) {
			i++
			l = strings.TrimSuffix(l, `\`) + " " + strings.TrimLeft(raw[i], " ")
		}
		p.lines = append(p.lines, l)
		if m := innerDoc.FindStringSubmatch(l); m != nil {
			var body []string
			for i++; i < len(raw) && raw[i] != m[1]; i++ {
				body = append(body, raw[i])
			}
			if i == len(raw) {
				t.Fatalf("%s: the here-document %s does not end", name, m[1])
			}
			p.docs = append(p.docs, hereDocBody{tag: m[1], body: strings.Join(body, "\n") + "\n", line: len(p.lines) - 1})
		}
	}
	return p
}

// splitWords splits one shell line by POSIX rules, as far as the blocks
// need: unquoted text, single quotes, a backslash outside quotes, and double
// quotes with their four escapes ($, `, ", \), leaving $VAR and $(…) as they
// are.
func splitWords(line string) ([]string, error) {
	var words []string
	var cur strings.Builder
	in := false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; c {
		case ' ', '\t':
			if in {
				words = append(words, cur.String())
				cur.Reset()
				in = false
			}
		case '\'':
			j := strings.IndexByte(line[i+1:], '\'')
			if j < 0 {
				return nil, errors.New("an unterminated single quote")
			}
			cur.WriteString(line[i+1 : i+1+j])
			i += j + 1
			in = true
		case '\\':
			if i+1 >= len(line) {
				return nil, errors.New("a trailing backslash")
			}
			i++
			cur.WriteByte(line[i])
			in = true
		case '"':
			for i++; i < len(line) && line[i] != '"'; i++ {
				if line[i] == '\\' && i+1 < len(line) && strings.IndexByte("$`\"\\", line[i+1]) >= 0 {
					i++
				}
				cur.WriteByte(line[i])
			}
			if i >= len(line) {
				return nil, errors.New("an unterminated double quote")
			}
			in = true
		default:
			cur.WriteByte(c)
			in = true
		}
	}
	if in {
		words = append(words, cur.String())
	}
	return words, nil
}

// gcloudLines are a parsed block's lines that run gcloud.
func gcloudLines(p parsed) []string {
	var out []string
	for _, l := range p.lines {
		// notAuthorized tells the human a command to type; it is no call.
		if strings.Contains(l, "gcloud ") && strings.TrimSpace(l) != "echo '"+notAuthorized+"'" {
			out = append(out, l)
		}
	}
	return out
}

// mustWords is splitWords, failing the test on an error.
func mustWords(t *testing.T, line string) []string {
	t.Helper()
	w, err := splitWords(line)
	if err != nil {
		t.Fatalf("a line does not split: %v", err)
	}
	return w
}

// wordAfter is the word after the one equal to w, or "".
func wordAfter(words []string, w string) string {
	for i := 0; i+1 < len(words); i++ {
		if words[i] == w {
			return words[i+1]
		}
	}
	return ""
}

// flag is the value of a --name=value word.
func flag(words []string, name string) (string, bool) {
	for _, w := range words {
		if v, ok := strings.CutPrefix(w, name+"="); ok {
			return v, true
		}
	}
	return "", false
}

// enclosing are the if and while lines that enclose lines[i], by
// indentation.
func enclosing(lines []string, i int) []string {
	indent := func(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }
	var out []string
	level := indent(lines[i])
	for j := i - 1; j >= 0 && level > 0; j-- {
		tl := strings.TrimSpace(lines[j])
		if d := indent(lines[j]); d < level && (strings.HasPrefix(tl, "if ") || strings.HasPrefix(tl, "elif ") || strings.HasPrefix(tl, "while ")) {
			out = append(out, lines[j])
			level = d
		}
	}
	return out
}

// index is the first line at or after from that holds sub, or -1.
func index(lines []string, from int, sub string) int {
	for i := from; i < len(lines); i++ {
		if strings.Contains(lines[i], sub) {
			return i
		}
	}
	return -1
}

// lastIndex is the last line that holds sub, or -1.
func lastIndex(lines []string, sub string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], sub) {
			return i
		}
	}
	return -1
}

// mustQuote is quote, failing the test on an error.
func mustQuote(t *testing.T, s string) string {
	t.Helper()
	q, err := quote(s)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

// sortedKeys is m's keys, sorted.
func sortedKeys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
