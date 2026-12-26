// Package parser provides the ./farcast manifest parser.
//
// It decodes and validates a ./farcast YAML manifest against the
// specification in manifest/README.md. Parse returns the parsed manifest
// and/or an error aggregating every validation failure discovered.
package parser

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/lexer"
	yamlparser "github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
)

// reservedAppPrefix begins the names FarCast gives its own containers and
// objects beside an application, such as the app's door in a published
// application's Pod, so no application may have such a name (ADR 0026
// decisions 5 and 11). A deployment may: its name is only a namespace's.
const reservedAppPrefix = "farcast-"

// Manifest is a parsed and validated ./farcast manifest.
type Manifest struct {
	Name string
	Apps []App
}

// App is one application entry in a manifest.
type App struct {
	Name          string
	Containerfile string
	Context       string     // empty when omitted
	External      []External // nil when omitted
	Calls         []Call     // nil when omitted
}

// External is one declared outbound endpoint for an app.
//
// The JSON tags are load-bearing: this type is serialised into the egress
// policy an operator can read in a ConfigMap (ADR 0013), and Go's default
// capitalised field names would make a document about their own manifest look
// like somebody else's format.
type External struct {
	Host   string `json:"host"`
	Reason string `json:"reason,omitempty"`
}

// Call is one application of the same manifest that an app calls (ADR 0022
// decision 1). It says which and why, and never a port, a protocol or an
// address. The JSON tags are there for External's reason.
type Call struct {
	App    string `json:"app"`
	Reason string `json:"reason,omitempty"`
}

// ErrInvalidManifest is the sentinel wrapper for every validation failure.
// Use errors.Is(err, parser.ErrInvalidManifest) to detect parser errors.
var ErrInvalidManifest = errors.New("invalid manifest")

// FieldError describes one validation failure at a specific path in the
// manifest document.
type FieldError struct {
	Path    string // dotted/indexed path, e.g. "apps[1].external[0].host"
	Message string
}

func (e *FieldError) Error() string {
	if e.Path == "" {
		return e.Message
	}
	return fmt.Sprintf("%s: %s", e.Path, e.Message)
}

func (e *FieldError) Is(target error) bool {
	return target == ErrInvalidManifest
}

// newFieldError is a small helper that keeps validation sites terse.
func newFieldError(path, format string, args ...any) *FieldError {
	return &FieldError{Path: path, Message: fmt.Sprintf(format, args...)}
}

// --- Raw decode targets ---------------------------------------------------
//
// Pointer fields let us distinguish "key absent" from "key present with a
// zero/null value" — the spec treats these differently for several rules
// (e.g. apps missing vs apps: [] vs apps: null).

type rawManifest struct {
	Name *string   `yaml:"name"`
	Apps *[]rawApp `yaml:"apps"`
}

type rawApp struct {
	Name          *string        `yaml:"name"`
	Containerfile *string        `yaml:"containerfile"`
	Context       *string        `yaml:"context"`
	External      *[]rawExternal `yaml:"external"`
	Calls         *[]rawCall     `yaml:"calls"`
}

type rawExternal struct {
	Host   *string `yaml:"host"`
	Reason *string `yaml:"reason"`
}

type rawCall struct {
	App    *string `yaml:"app"`
	Reason *string `yaml:"reason"`
}

// laterKeys are keys that calls between deployments will bring (ADR 0022
// decision 2, phase B). The parser does not know them, so they are refused like
// any unknown key. The sentence is added to that refusal and replaces no part
// of it, so an author learns that the key is early and not misspelt.
var laterKeys = []struct{ key, sentence string }{
	{"accepts", `"accepts" would let applications of another deployment call this one. ` + callsStayInside},
	{"deployment", `"deployment" in a call would name an application of another deployment. ` + callsStayInside},
}

const callsStayInside = "Calls between deployments are not built yet (ADR 0022): an application can call only applications of its own manifest"

// --- Public API -----------------------------------------------------------

// Parse validates and decodes a ./farcast manifest from raw bytes.
// All validation errors are aggregated via errors.Join. On success, the
// returned error is nil. On failure, the returned *Manifest is nil.
func Parse(data []byte) (*Manifest, error) {
	// Strip a UTF-8 BOM if present. The spec says the file is UTF-8, and a
	// BOM is legal but most YAML parsers treat it as part of the first key.
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))

	// Empty document (rule 2): catch before handing to the YAML library so
	// the error message is precise and not a cryptic "EOF".
	if isBlank(data) {
		return nil, invalid(&FieldError{Message: "manifest is empty"})
	}

	raw, second, errs := read(data)
	if len(errs) > 0 {
		// The library gave no manifest, or one with holes in it: validate
		// would call fields missing that are there.
		return nil, invalid(append(second, errs...)...)
	}
	m, errs := validate(raw)
	if errs = append(second, errs...); len(errs) > 0 {
		return nil, invalid(errs...)
	}
	return m, nil
}

// invalid is the one shape of every refusal.
func invalid(errs ...error) error {
	return errors.Join(append([]error{ErrInvalidManifest}, errs...)...)
}

// ParseFile reads the file at path and parses it as a ./farcast manifest.
func ParseFile(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// isBlank reports whether data contains only whitespace, BOM, and YAML
// comments (lines starting with #). Such a document carries no keys and
// would otherwise surface as "name missing, apps missing" — the spec
// prefers a clearer "empty" error.
func isBlank(data []byte) bool {
	s := strings.TrimPrefix(string(data), "\uFEFF")
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		return false
	}
	return true
}

// --- What the YAML library reads, drops and trips over --------------------
//
// The operator is shown what the parser read. A document or a key that the
// library drops would leave the repository with one manifest and the operator
// with another, so it is refused and never skipped (ADR 0026 decision 1).

// read has the YAML library read data. errs says why there is no manifest to
// validate. second is the error for a second document: it takes nothing away
// from the first, whose own faults are listed beside it.
//
// The file is a repository's, so whatever makes the library panic is refused
// like any other manifest, and never a stack trace in front of the operator.
// One end cannot be caught here: a nesting so deep that the stack is used up
// (docs/backlog.md, B231).
func read(data []byte) (raw *rawManifest, second, errs []error) {
	defer func() {
		if recover() != nil {
			raw, second, errs = nil, nil, []error{newFieldError("",
				"yaml: farcast's YAML library failed on this file, so nothing of it was read. "+
					"An alias (\"*name\") or a tag (\"!name\") in an unusual place can cause that. "+
					"A manifest needs neither: write each value out where it belongs")}
		}
	}()

	if line, ok := secondDocument(data); ok {
		second = append(second, newFieldError("",
			"a second YAML document begins at line %d; a manifest is one document, and farcast reads no other. "+
				"Remove it, or move what it says into the first", line))
	}

	// goccy already includes line/col and a source snippet in its Error()
	// output, so a syntax error is told in its words, and alone.
	file, err := yamlparser.ParseBytes(data, 0)
	if err != nil {
		return nil, nil, []error{newFieldError("", "yaml: %v", err)}
	}
	var found visitor
	for _, doc := range file.Docs {
		ast.Walk(&found, doc)
	}
	if len(found.tags) > 0 { // before the library decodes: it would panic
		return nil, second, append(found.tags, found.keys...)
	}

	// Strict() rejects unknown keys at every level in a single pass —
	// covers rules 3 (top-level), 16 (per-app), 26 (per-external) and 39
	// (per-call). These too keep the library's own words, so found.keys comes after them.
	raw = &rawManifest{}
	if err := yaml.UnmarshalWithOptions(data, raw, yaml.Strict()); err != nil {
		errs := []error{newFieldError("", "yaml: %v", err)}
		for _, later := range laterKeys {
			if strings.Contains(err.Error(), fmt.Sprintf("unknown field %q", later.key)) {
				errs = append(errs, newFieldError("", "%s", later.sentence))
			}
		}
		return nil, nil, errs
	}
	return raw, second, found.keys
}

// secondDocument finds the line where data begins a second YAML document
// (rule 35). A document that holds only comments counts as none, so a "---"
// at the start or at the end of the file is no second document.
//
// It counts the library's tokens and not the documents its parser returns:
// after two "---" lines with nothing between them that parser drops the rest
// of the file, so whatever stood there would be neither read nor counted. A
// "---" inside a quoted string or a block of text is part of that token, and
// is no separator here either.
func secondDocument(data []byte) (line int, found bool) {
	var (
		content   bool // the first document has begun
		closed    bool // a separator came after it
		directive int  // the line of a %YAML or %TAG before it
	)
	for _, tk := range lexer.Tokenize(string(data)) {
		switch tk.Type {
		case token.CommentType:
			continue
		case token.DocumentHeaderType, token.DocumentEndType:
			closed = content
			continue
		case token.DirectiveType:
			if !content {
				directive = tk.Position.Line
			}
		}
		if !content && tk.Position.Line == directive {
			continue
		}
		if closed {
			return tk.Position.Line, true
		}
		content = true
	}
	return 0, false
}

// visitor looks at every key of the file, and collects two faults.
type visitor struct {
	// keys has every mapping key that is not text (rule 36). No key of a
	// manifest is anything else, so such a key is an unknown one. The library
	// does not say so: it gives up on the mapping that holds the key and
	// returns it as empty. Merged with "<<", that mapping would then disappear
	// with everything else in it, such as an ingress (ADR 0026 decision 1).
	keys []error

	// tags has every YAML tag in the place of a list (rules 12, 24 and 38). The
	// library takes the tag itself for the list, and panics when it asks how
	// long that list is.
	tags []error
}

func (v *visitor) Visit(n ast.Node) ast.Visitor {
	kv, ok := n.(*ast.MappingValueNode)
	if !ok {
		return v
	}
	key, ok := textKey(kv.Key)
	if !ok {
		v.keys = append(v.keys, newFieldError("",
			"line %d: unknown field %q: a key in a manifest is written as text", kv.Key.GetToken().Position.Line, kv.Key.String()))
	}
	if key == "apps" || key == "external" || key == "calls" {
		value := kv.Value
		if anchor, ok := value.(*ast.AnchorNode); ok {
			value = anchor.Value
		}
		if tag, ok := value.(*ast.TagNode); ok {
			v.tags = append(v.tags, newFieldError("",
				"line %d: %q has the YAML tag %q where its list begins; write the list without a tag", tag.Start.Position.Line, key, tag.Start.Value))
		}
	}
	return v
}

// textKey returns a key that is written as text, plain, quoted or as a block,
// or is the merge key. An alias or a tag is refused with the numbers and the
// rest: what it stands for is not what the operator reads there.
func textKey(n ast.Node) (text string, ok bool) {
	switch k := n.(type) {
	case *ast.StringNode:
		return k.Value, true
	case *ast.LiteralNode:
		return k.Value.Value, true
	case *ast.MergeKeyNode:
		return "<<", true
	case *ast.MappingKeyNode: // "? name"
		return textKey(k.Value)
	case *ast.AnchorNode: // "&a name"
		return textKey(k.Value)
	}
	return "", false
}

// --- Validation -----------------------------------------------------------

func validate(raw *rawManifest) (*Manifest, []error) {
	var errs []error
	m := &Manifest{}

	// Top-level name (rules 4–10 and 37).
	if raw.Name == nil {
		errs = append(errs, newFieldError("name", "is required"))
	} else {
		if err := validateName(*raw.Name, "name"); err != nil {
			errs = append(errs, err)
		} else {
			m.Name = *raw.Name
		}
	}

	// Top-level apps (rules 11–14).
	if raw.Apps == nil {
		errs = append(errs, newFieldError("apps", "is required"))
		return nil, errs
	}
	if len(*raw.Apps) == 0 {
		errs = append(errs, newFieldError("apps", "must contain at least one app"))
		return nil, errs
	}

	// Every name the manifest gives an application, a faulty one too: its own
	// fault is listed, and a call to it is not a second one.
	declared := make(map[string]bool, len(*raw.Apps))
	for _, rawApp := range *raw.Apps {
		if rawApp.Name != nil {
			declared[*rawApp.Name] = true
		}
	}

	seenAppNames := make(map[string]int, len(*raw.Apps))
	m.Apps = make([]App, 0, len(*raw.Apps))
	for i, rawApp := range *raw.Apps {
		path := fmt.Sprintf("apps[%d]", i)
		app, appErrs := validateApp(&rawApp, path, declared)
		errs = append(errs, appErrs...)

		// Duplicate app-name detection (rule 14). Only meaningful if the
		// name itself validated.
		if rawApp.Name != nil && *rawApp.Name != "" {
			if prev, ok := seenAppNames[*rawApp.Name]; ok {
				errs = append(errs, newFieldError(
					fmt.Sprintf("%s.name", path),
					"duplicate app name %q (first defined at apps[%d])",
					*rawApp.Name, prev,
				))
			} else {
				seenAppNames[*rawApp.Name] = i
			}
		}
		if app != nil {
			m.Apps = append(m.Apps, *app)
		}
	}

	if len(errs) > 0 {
		return nil, errs
	}
	return m, nil
}

// validateApp validates one entry of apps. declared is every application name in
// the manifest.
func validateApp(raw *rawApp, path string, declared map[string]bool) (*App, []error) {
	var errs []error
	app := &App{}

	// name (rules 17, 34 and 37).
	if raw.Name == nil {
		errs = append(errs, newFieldError(path+".name", "is required"))
	} else if err := validateName(*raw.Name, path+".name"); err != nil {
		errs = append(errs, err)
	} else if strings.HasPrefix(*raw.Name, reservedAppPrefix) {
		errs = append(errs, newFieldError(path+".name",
			"must not begin with %q (got %q): FarCast gives such names to its own parts beside an application", reservedAppPrefix, *raw.Name))
	} else {
		app.Name = *raw.Name
	}

	// containerfile (rules 18–20, 31).
	if raw.Containerfile == nil {
		errs = append(errs, newFieldError(path+".containerfile", "is required"))
	} else if err := validateRelPath(*raw.Containerfile, path+".containerfile"); err != nil {
		errs = append(errs, err)
	} else {
		app.Containerfile = *raw.Containerfile
	}

	// context (rules 21–23, 32). Optional.
	if raw.Context != nil {
		if err := validateRelPath(*raw.Context, path+".context"); err != nil {
			errs = append(errs, err)
		} else {
			app.Context = *raw.Context
		}
	}

	// external (rules 24–30). Optional.
	if raw.External != nil {
		seenHosts := make(map[string]int, len(*raw.External))
		app.External = make([]External, 0, len(*raw.External))
		for i, rawExt := range *raw.External {
			extPath := fmt.Sprintf("%s.external[%d]", path, i)
			ext, extErrs := validateExternal(&rawExt, extPath)
			errs = append(errs, extErrs...)

			if rawExt.Host != nil && *rawExt.Host != "" {
				if prev, ok := seenHosts[*rawExt.Host]; ok {
					errs = append(errs, newFieldError(
						extPath+".host",
						"duplicate host %q within this app (first defined at %s.external[%d])",
						*rawExt.Host, path, prev,
					))
				} else {
					seenHosts[*rawExt.Host] = i
				}
			}
			if ext != nil {
				app.External = append(app.External, *ext)
			}
		}
	}

	// calls (rules 38–44). Optional.
	if raw.Calls != nil {
		seenCalls := make(map[string]int, len(*raw.Calls))
		app.Calls = make([]Call, 0, len(*raw.Calls))
		for i, rawCall := range *raw.Calls {
			callPath := fmt.Sprintf("%s.calls[%d]", path, i)
			call, callErrs := validateCall(&rawCall, callPath, raw.Name, declared)
			errs = append(errs, callErrs...)

			if rawCall.App != nil && *rawCall.App != "" {
				if prev, ok := seenCalls[*rawCall.App]; ok {
					errs = append(errs, newFieldError(
						callPath+".app",
						"duplicate call to %q within this app (first declared at %s.calls[%d])",
						*rawCall.App, path, prev,
					))
				} else {
					seenCalls[*rawCall.App] = i
				}
			}
			if call != nil {
				app.Calls = append(app.Calls, *call)
			}
		}
	}

	if len(errs) > 0 {
		return nil, errs
	}
	return app, nil
}

// validateCall validates one entry of calls. caller is the name of the
// application it stands in, nil when that is missing.
func validateCall(raw *rawCall, path string, caller *string, declared map[string]bool) (*Call, []error) {
	var errs []error
	call := &Call{}

	// app (rules 40–42).
	switch {
	case raw.App == nil:
		errs = append(errs, newFieldError(path+".app", "is required"))
	case *raw.App == "":
		errs = append(errs, newFieldError(path+".app", "must not be empty"))
	case caller != nil && *raw.App == *caller:
		errs = append(errs, newFieldError(path+".app", "names the application itself (%q), and an application needs no permission to reach itself", *raw.App))
	case !declared[*raw.App]:
		errs = append(errs, newFieldError(path+".app", "this manifest declares no application %q. %s", *raw.App, callsStayInside))
	default:
		call.App = *raw.App
	}

	// reason (rule 44).
	reason, err := validateReason(raw.Reason, path+".reason")
	if err != nil {
		errs = append(errs, err)
	}
	call.Reason = reason

	if len(errs) > 0 {
		return nil, errs
	}
	return call, nil
}

func validateExternal(raw *rawExternal, path string) (*External, []error) {
	var errs []error
	ext := &External{}

	// host (rules 27, 28 and 45).
	if raw.Host == nil {
		errs = append(errs, newFieldError(path+".host", "is required"))
	} else if err := validateHostname(*raw.Host, path+".host"); err != nil {
		errs = append(errs, err)
	} else if err := onTheInternet(*raw.Host, path+".host"); err != nil {
		errs = append(errs, err)
	} else {
		ext.Host = *raw.Host
	}

	// reason (rules 29, 33).
	reason, err := validateReason(raw.Reason, path+".reason")
	if err != nil {
		errs = append(errs, err)
	}
	ext.Reason = reason

	if len(errs) > 0 {
		return nil, errs
	}
	return ext, nil
}

// validateReason returns the reason of an external host or of a call: text that
// is there, is not empty, and prints (rules 29, 33 and 44).
//
// It is shown to the operator as written, and it is carried in the egress
// policy's JSON, which leaves U+0085 and U+FEFF unescaped (fatline/policy), so
// the policy stream would be refused at apply time, after the builds had billed.
func validateReason(raw *string, path string) (string, error) {
	if raw == nil {
		return "", newFieldError(path, "is required")
	}
	if *raw == "" {
		return "", newFieldError(path, "must not be empty")
	}
	if err := printableText(*raw, path); err != nil {
		return "", err
	}
	return *raw, nil
}

// --- Scalar validators ----------------------------------------------------

// validateName enforces the regex /^[a-z][a-z0-9-]{0,61}[a-z0-9]$/
// with the single-character edge case (one lowercase letter is allowed),
// and refuses the names that YAML does not read as text.
// Used for both the top-level deployment name and each app name.
func validateName(s, path string) error {
	if s == "" {
		return newFieldError(path, "must not be empty")
	}
	if len(s) > 63 {
		return newFieldError(path, "must be at most 63 characters (got %d)", len(s))
	}
	first := s[0]
	if first < 'a' || first > 'z' {
		return newFieldError(path, "must start with a lowercase letter (a-z)")
	}
	// Rule 37. planck writes names without quotes, and the API server's YAML
	// reader takes these words, unquoted, for true, false or nothing. It would
	// refuse such a document after run had applied the ones before it.
	switch s {
	case "true", "false", "null", "yes", "no", "on", "off", "y", "n":
		return newFieldError(path, "must not be %q: the cluster reads that word as true, false or nothing and not as a name, "+
			"so it would refuse what farcast sends it. Choose another name, such as %q", s, "my-"+s)
	}
	if len(s) == 1 {
		return nil
	}
	last := s[len(s)-1]
	if last == '-' {
		return newFieldError(path, "must not end with a hyphen")
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '-':
		default:
			return newFieldError(path, "must contain only lowercase letters, digits, and hyphens (invalid character %q at index %d)", string(c), i)
		}
	}
	return nil
}

// validateRelPath enforces that a path is non-empty, relative (no leading
// slash), contains no ".." segments, and holds only characters that print and
// neither a double quote nor a backslash. We deliberately do not use
// filepath.Clean — it silently collapses ".." against earlier segments,
// which would hide escape attempts like "./a/../../b".
func validateRelPath(s, path string) error {
	if s == "" {
		return newFieldError(path, "must not be empty")
	}
	if strings.HasPrefix(s, "/") {
		return newFieldError(path, "must be a relative path (got absolute %q)", s)
	}
	// Reject backslash-prefixed paths too — YAML is cross-platform, but
	// manifest paths use POSIX separators.
	if strings.HasPrefix(s, `\`) {
		return newFieldError(path, "must be a relative path (got absolute %q)", s)
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return newFieldError(path, "must not contain %q segment", "..")
		}
	}
	// Rules 31 and 32. The path becomes one of the build Job's arguments,
	// written inside a double-quoted YAML scalar (planck/build). A character
	// that does not print could end that scalar's line, to the API server's
	// reader, and add documents of its own to the stream the operator's
	// credential applies; a double quote or a backslash would end or escape
	// the scalar. None of them belongs in a repository path, so the
	// manifest is refused here, before anything is built.
	if err := printableText(s, path); err != nil {
		return err
	}
	if i := strings.IndexAny(s, "\"\\"); i >= 0 {
		return newFieldError(path, "must not contain %q, which a repository path does not need (at byte %d)", s[i:i+1], i)
	}
	return nil
}

// printableText refuses text that is not UTF-8, or that holds a character
// unicode.IsPrint refuses: every C0 and C1 control (a newline, a tab, a
// carriage return, U+0085 NEXT LINE), the line and paragraph separators, and
// the format characters (the byte order mark, the bidi overrides). It is the
// rule farcast's own terminal output applies to somebody else's text
// (farsight/cli/internal/output.Printable), applied here at the source.
//
// The message names the character by its code point and never quotes the
// value, so the refusal itself prints safely.
func printableText(s, path string) error {
	if !utf8.ValidString(s) {
		return newFieldError(path, "must be UTF-8")
	}
	for i, r := range s {
		if !unicode.IsPrint(r) {
			return newFieldError(path, "must hold only characters that print (got %U at byte %d)", r, i)
		}
	}
	return nil
}

// validateHostname enforces: non-empty; total length ≤ 253; each
// dot-separated label 1–63 chars, alphanumeric with internal hyphens;
// no scheme, port, path, wildcards, or IP literals.
func validateHostname(s, path string) error {
	if s == "" {
		return newFieldError(path, "must not be empty")
	}
	if strings.Contains(s, "://") {
		return newFieldError(path, "must not include a URL scheme")
	}
	if strings.ContainsAny(s, ":/") {
		return newFieldError(path, "must not include a port or path")
	}
	if strings.Contains(s, "*") {
		return newFieldError(path, "wildcards are not allowed")
	}
	if strings.Contains(s, " ") {
		return newFieldError(path, "must not contain whitespace")
	}
	if ip := net.ParseIP(s); ip != nil {
		return newFieldError(path, "IP addresses are not allowed")
	}
	if len(s) > 253 {
		return newFieldError(path, "must be at most 253 characters (got %d)", len(s))
	}
	if strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") {
		return newFieldError(path, "must not start or end with a dot")
	}
	for _, label := range strings.Split(s, ".") {
		if err := validateHostnameLabel(label, path); err != nil {
			return err
		}
	}
	return nil
}

// insideSuffixes end names that lead inside a network and never to a host on the
// internet: a cluster's own names and home networks (.local), Google's names
// inside a project (.internal), and the names FarCast gives its own parts and
// applications (.farcast).
var insideSuffixes = []string{".local", ".internal", ".farcast"}

// onTheInternet refuses a host that cannot be one on the internet by its name
// alone (rule 45): one label, or a name under insideSuffixes. It tells an author
// early. What a name really leads to, FatLine checks at every connection
// (ADR 0022 decision 6), because a public name can point anywhere.
func onTheInternet(s, path string) error {
	const instead = "external is for hosts on the internet. To reach another application of this manifest, declare it in calls"
	if !strings.Contains(s, ".") {
		return newFieldError(path, "%q is one word without a dot, which is no name on the internet; %s", s, instead)
	}
	for _, suffix := range insideSuffixes {
		if strings.HasSuffix(strings.ToLower(s), suffix) {
			return newFieldError(path, "%q ends in %q, which is a name inside a network; %s", s, suffix, instead)
		}
	}
	return nil
}

func validateHostnameLabel(label, path string) error {
	if len(label) == 0 {
		return newFieldError(path, "contains an empty DNS label")
	}
	if len(label) > 63 {
		return newFieldError(path, "DNS label %q is longer than 63 characters", label)
	}
	if label[0] == '-' || label[len(label)-1] == '-' {
		return newFieldError(path, "DNS label %q must not start or end with a hyphen", label)
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '-':
		default:
			return newFieldError(path, "DNS label %q contains invalid character %q", label, string(c))
		}
	}
	return nil
}
