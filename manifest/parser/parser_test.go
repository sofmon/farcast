package parser

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// --- Failure cases: one per validation rule in manifest/README.md ---------

type failureCase struct {
	name    string
	yaml    string
	wantAll []string // all substrings must appear in the joined error
}

func TestParse_ValidationRules(t *testing.T) {
	cases := []failureCase{
		// Rule 1 — malformed YAML.
		{
			name:    "Rule01_MalformedYAML",
			yaml:    "name: my-app\napps: [ - broken",
			wantAll: []string{"yaml:"},
		},
		// Rule 2 — empty document.
		{
			name:    "Rule02_EmptyDocument",
			yaml:    "\n   \n# just a comment\n",
			wantAll: []string{"empty"},
		},
		// Rule 3 — unknown top-level key.
		{
			name: "Rule03_UnknownTopLevelKey",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
extra: nope
`,
			wantAll: []string{"extra"},
		},
		// Rule 4 — name missing.
		{
			name: "Rule04_NameMissing",
			yaml: `apps:
  - name: server
    containerfile: ./Containerfile
`,
			wantAll: []string{"name", "required"},
		},
		// Rule 5 — name not a string.
		{
			name: "Rule05_NameNotString",
			yaml: `name: 42
apps:
  - name: server
    containerfile: ./Containerfile
`,
			wantAll: []string{"name"},
		},
		// Rule 6 — name empty.
		{
			name: "Rule06_NameEmpty",
			yaml: `name: ""
apps:
  - name: server
    containerfile: ./Containerfile
`,
			wantAll: []string{"name", "empty"},
		},
		// Rule 7 — name contains invalid chars.
		{
			name: "Rule07_NameInvalidChars",
			yaml: `name: My_App
apps:
  - name: server
    containerfile: ./Containerfile
`,
			wantAll: []string{"name"},
		},
		// Rule 8 — name does not start with a letter.
		{
			name: "Rule08_NameStartsWithDigit",
			yaml: `name: 1service
apps:
  - name: server
    containerfile: ./Containerfile
`,
			wantAll: []string{"name", "lowercase letter"},
		},
		// Rule 9 — name ends with hyphen.
		{
			name: "Rule09_NameTrailingHyphen",
			yaml: `name: my-app-
apps:
  - name: server
    containerfile: ./Containerfile
`,
			wantAll: []string{"name", "hyphen"},
		},
		// Rule 10 — name longer than 63 chars.
		{
			name: "Rule10_NameTooLong",
			yaml: "name: " + strings.Repeat("a", 64) + `
apps:
  - name: server
    containerfile: ./Containerfile
`,
			wantAll: []string{"name", "63"},
		},
		// Rule 11 — apps missing.
		{
			name:    "Rule11_AppsMissing",
			yaml:    `name: my-app`,
			wantAll: []string{"apps", "required"},
		},
		// Rule 12 — apps not a list.
		{
			name: "Rule12_AppsNotList",
			yaml: `name: my-app
apps: "server"
`,
			wantAll: []string{"apps"},
		},
		{
			name:    "Rule12_AppsTagged",
			yaml:    "name: my-app\napps: !x yes\n",
			wantAll: []string{"line 2", `"apps"`, `"!x"`, "list"},
		},
		// Rule 13 — apps empty list.
		{
			name: "Rule13_AppsEmptyList",
			yaml: `name: my-app
apps: []
`,
			wantAll: []string{"apps", "at least one"},
		},
		// Rule 14 — duplicate app names.
		{
			name: "Rule14_DuplicateAppName",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./a/Containerfile
  - name: server
    containerfile: ./b/Containerfile
`,
			wantAll: []string{"duplicate app name", `"server"`},
		},
		// Rule 15 — app entry not a mapping.
		{
			name: "Rule15_AppNotMapping",
			yaml: `name: my-app
apps:
  - "just a string"
`,
			wantAll: []string{"apps"},
		},
		// Rule 16 — unknown per-app key.
		{
			name: "Rule16_UnknownAppKey",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    ports: [8080]
`,
			wantAll: []string{"ports"},
		},
		// Rule 17 — app name invalid (missing).
		{
			name: "Rule17_AppNameMissing",
			yaml: `name: my-app
apps:
  - containerfile: ./Containerfile
`,
			wantAll: []string{"apps[0].name", "required"},
		},
		// Rule 18 — containerfile missing.
		{
			name: "Rule18_ContainerfileMissing",
			yaml: `name: my-app
apps:
  - name: server
`,
			wantAll: []string{"apps[0].containerfile", "required"},
		},
		// Rule 19 — containerfile absolute path.
		{
			name: "Rule19_ContainerfileAbsolute",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: /etc/Containerfile
`,
			wantAll: []string{"apps[0].containerfile", "relative"},
		},
		// Rule 20 — containerfile contains "..".
		{
			name: "Rule20_ContainerfileDotDot",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./services/../Containerfile
`,
			wantAll: []string{"apps[0].containerfile", ".."},
		},
		// Rule 21 — context empty.
		{
			name: "Rule21_ContextEmpty",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    context: ""
`,
			wantAll: []string{"apps[0].context", "empty"},
		},
		// Rule 22 — context absolute.
		{
			name: "Rule22_ContextAbsolute",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    context: /opt/build
`,
			wantAll: []string{"apps[0].context", "relative"},
		},
		// Rule 23 — context contains "..".
		{
			name: "Rule23_ContextDotDot",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    context: ../shared
`,
			wantAll: []string{"apps[0].context", ".."},
		},
		// Rule 24 — external not a list.
		{
			name: "Rule24_ExternalNotList",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external: "api.stripe.com"
`,
			wantAll: []string{"external"},
		},
		{
			name:    "Rule24_ExternalTagged",
			yaml:    oneApp + "    external: !x {ingress: true}\n",
			wantAll: []string{"line 5", `"external"`, `"!x"`, "list"},
		},
		// Rule 25 — external entry not a mapping.
		{
			name: "Rule25_ExternalEntryNotMapping",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - "api.stripe.com"
`,
			wantAll: []string{"external"},
		},
		// Rule 26 — unknown per-external key.
		{
			name: "Rule26_UnknownExternalKey",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: api.stripe.com
        reason: Payments
        port: 443
`,
			wantAll: []string{"port"},
		},
		// Rule 27 — host missing.
		{
			name: "Rule27_HostMissing",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - reason: Payments
`,
			wantAll: []string{"external[0].host", "required"},
		},
		// Rule 28 — host not a valid DNS hostname.
		{
			name: "Rule28_HostInvalid",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: "https://api.stripe.com"
        reason: Payments
`,
			wantAll: []string{"external[0].host", "scheme"},
		},
		// Rule 29 — reason empty.
		{
			name: "Rule29_ReasonEmpty",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: api.stripe.com
        reason: ""
`,
			wantAll: []string{"external[0].reason", "empty"},
		},
		// Rule 30 — duplicate host within a single app.
		{
			name: "Rule30_DuplicateExternalHostWithinApp",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: api.stripe.com
        reason: Payments
      - host: api.stripe.com
        reason: Payouts
`,
			wantAll: []string{"duplicate host", "api.stripe.com"},
		},
		// Rule 31 — containerfile holds a character that does not print, a
		// double quote or a backslash. The first is the stream injection:
		// the newline would end the build Job's argument and add a document.
		{
			name: "Rule31_ContainerfileAddsADocument",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: "Containerfile\n---\napiVersion: rbac.authorization.k8s.io/v1\nkind: RoleBinding"
`,
			wantAll: []string{"apps[0].containerfile", "print", "U+000A"},
		},
		{
			name: "Rule31_ContainerfileNextLine",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: "Containerfile\N"
`,
			wantAll: []string{"apps[0].containerfile", "print", "U+0085"},
		},
		{
			name: "Rule31_ContainerfileQuote",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: 'Contai"nerfile'
`,
			wantAll: []string{"apps[0].containerfile", `"\""`},
		},
		{
			name: "Rule31_ContainerfileBackslash",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: 'services\api/Containerfile'
`,
			wantAll: []string{"apps[0].containerfile", `"\\"`},
		},
		// Rule 32 — context, the same.
		{
			name: "Rule32_ContextLineSeparator",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    context: "services\L"
`,
			wantAll: []string{"apps[0].context", "print", "U+2028"},
		},
		{
			name: "Rule32_ContextQuote",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    context: 'serv"ices'
`,
			wantAll: []string{"apps[0].context", `"\""`},
		},
		// Rule 33 — reason holds a character that does not print.
		{
			name: "Rule33_ReasonByteOrderMark",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: api.stripe.com
        reason: "payments\uFEFF"
`,
			wantAll: []string{"external[0].reason", "print", "U+FEFF"},
		},
		{
			name: "Rule33_ReasonEscape",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: api.stripe.com
        reason: "payments\e[2K"
`,
			wantAll: []string{"external[0].reason", "print", "U+001B"},
		},
		// Rule 34 — an app name that belongs to FarCast's own parts.
		{
			name: "Rule34_AppNameReserved",
			yaml: `name: my-app
apps:
  - name: farcast-door
    containerfile: ./Containerfile
`,
			wantAll: []string{"apps[0].name", `"farcast-"`, `"farcast-door"`},
		},
		// Rule 35 — a second YAML document. TestParse_SecondDocument has the
		// other shapes.
		{
			name: "Rule35_SecondDocument",
			yaml: `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
---
name: other-app
`,
			wantAll: []string{"second YAML document", "line 6"},
		},
		// Rule 36 — a key that is not text, here where it would hide another.
		{
			name: "Rule36_KeyNotText",
			yaml: `name: my-app
<<: {1: x, ingress: y}
apps:
  - name: server
    containerfile: ./Containerfile
`,
			wantAll: []string{"line 2", `unknown field "1"`, "text"},
		},
		// Rule 37 — a name that YAML does not read as text.
		// TestParse_NamesThatAreNotText has every such word.
		{
			name: "Rule37_NamesNotText",
			yaml: `name: "null"
apps:
  - name: on
    containerfile: ./Containerfile
`,
			wantAll: []string{`name: must not be "null"`, `apps[0].name: must not be "on"`, "true, false or nothing"},
		},
		// Rule 38 — calls not a list. TestParse_TagInPlaceOfAList has the tags.
		{
			name:    "Rule38_CallsNotList",
			yaml:    twoApps + "    calls: api\n",
			wantAll: []string{"yaml:"},
		},
		// Rule 39 — a call that is no mapping, or has an unknown key.
		{
			name:    "Rule39_CallNotMapping",
			yaml:    twoApps + "    calls:\n      - api\n",
			wantAll: []string{"yaml:"},
		},
		{
			name:    "Rule39_CallUnknownKey",
			yaml:    twoApps + "    calls:\n      - app: api\n        reason: Reads orders\n        path: /orders\n",
			wantAll: []string{`unknown field "path"`},
		},
		// Rule 40 — app missing or empty.
		{
			name:    "Rule40_CallAppMissing",
			yaml:    twoApps + "    calls:\n      - reason: Reads orders\n",
			wantAll: []string{"apps[1].calls[0].app", "required"},
		},
		{
			name:    "Rule40_CallAppEmpty",
			yaml:    twoApps + "    calls:\n      - app: \"\"\n        reason: Reads orders\n",
			wantAll: []string{"apps[1].calls[0].app", "empty"},
		},
		// Rule 41 — an application the manifest does not declare.
		{
			name:    "Rule41_CallUndeclaredApp",
			yaml:    twoApps + "    calls:\n      - app: billing\n        reason: Reads orders\n",
			wantAll: []string{"apps[1].calls[0].app", `declares no application "billing"`, "applications of its own manifest"},
		},
		// The refusal quotes what it names, and nothing in it reaches a terminal.
		{
			name:    "Rule41_CallUnprintableApp",
			yaml:    twoApps + "    calls:\n      - app: \"api\\e[2K\"\n        reason: Reads orders\n",
			wantAll: []string{"apps[1].calls[0].app", `"api\x1b[2K"`},
		},
		// Rule 42 — an application that calls itself.
		{
			name:    "Rule42_CallItself",
			yaml:    twoApps + "    calls:\n      - app: web\n        reason: Reads orders\n",
			wantAll: []string{"apps[1].calls[0].app", `the application itself ("web")`},
		},
		// Rule 43 — the same application twice.
		{
			name:    "Rule43_DuplicateCall",
			yaml:    twoApps + "    calls:\n      - app: api\n        reason: Reads orders\n      - app: api\n        reason: Writes orders\n",
			wantAll: []string{"apps[1].calls[1].app", `duplicate call to "api"`, "apps[1].calls[0]"},
		},
		// Rule 44 — reason missing, empty, or not printing.
		{
			name:    "Rule44_CallReasonMissing",
			yaml:    twoApps + "    calls:\n      - app: api\n",
			wantAll: []string{"apps[1].calls[0].reason", "required"},
		},
		{
			name:    "Rule44_CallReasonEmpty",
			yaml:    twoApps + "    calls:\n      - app: api\n        reason: \"\"\n",
			wantAll: []string{"apps[1].calls[0].reason", "empty"},
		},
		{
			name:    "Rule44_CallReasonEscape",
			yaml:    twoApps + "    calls:\n      - app: api\n        reason: \"orders\\e[2K\"\n",
			wantAll: []string{"apps[1].calls[0].reason", "print", "U+001B"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error, got nil manifest=%+v", m)
			}
			if m != nil {
				t.Fatalf("expected nil manifest on error, got %+v", m)
			}
			if !errors.Is(err, ErrInvalidManifest) {
				t.Fatalf("expected errors.Is(err, ErrInvalidManifest) to be true, got err=%v", err)
			}
			msg := err.Error()
			for _, want := range tc.wantAll {
				if !strings.Contains(msg, want) {
					t.Errorf("error message %q does not contain %q", msg, want)
				}
			}
		})
	}
}

// --- Aggregation: one manifest trips several rules at once ----------------

func TestParse_AggregatesMultipleErrors(t *testing.T) {
	y := `name: Bad_Name
apps:
  - name: server
    containerfile: /abs/Containerfile
    external:
      - host: "https://evil.example.com"
        reason: ""
`
	_, err := Parse([]byte(y))
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	wants := []string{
		"name",                       // top-level bad name
		"apps[0].containerfile",      // absolute path
		"apps[0].external[0].host",   // scheme
		"apps[0].external[0].reason", // empty
	}
	for _, w := range wants {
		if !strings.Contains(msg, w) {
			t.Errorf("aggregated error missing %q; full message:\n%s", w, msg)
		}
	}
}

// --- Happy-path: minimal manifest -----------------------------------------

func TestParse_MinimalSingleApp(t *testing.T) {
	y := `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
`
	m, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m.Name != "my-app" {
		t.Errorf("name = %q, want my-app", m.Name)
	}
	if len(m.Apps) != 1 {
		t.Fatalf("apps len = %d, want 1", len(m.Apps))
	}
	if m.Apps[0].Name != "server" {
		t.Errorf("apps[0].name = %q, want server", m.Apps[0].Name)
	}
	if m.Apps[0].Containerfile != "./Containerfile" {
		t.Errorf("apps[0].containerfile = %q, want ./Containerfile", m.Apps[0].Containerfile)
	}
	if m.Apps[0].Context != "" {
		t.Errorf("apps[0].context = %q, want empty", m.Apps[0].Context)
	}
	if m.Apps[0].External != nil {
		t.Errorf("apps[0].external = %v, want nil", m.Apps[0].External)
	}
}

func TestParse_SingleAppWithExternal(t *testing.T) {
	y := `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: api.stripe.com
        reason: Payment processing
      - host: smtp.mailgun.org
        reason: Transactional email delivery
`
	m, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(m.Apps[0].External) != 2 {
		t.Fatalf("external len = %d, want 2", len(m.Apps[0].External))
	}
	if m.Apps[0].External[0].Host != "api.stripe.com" {
		t.Errorf("external[0].host = %q", m.Apps[0].External[0].Host)
	}
}

func TestParse_Monorepo(t *testing.T) {
	y := `name: my-platform
apps:
  - name: api
    containerfile: ./services/api/Containerfile
    context: .
    external:
      - host: api.stripe.com
        reason: Payment processing
  - name: worker
    containerfile: ./services/worker/Containerfile
    context: .
  - name: web
    containerfile: ./services/web/Containerfile
`
	m, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(m.Apps) != 3 {
		t.Fatalf("apps len = %d, want 3", len(m.Apps))
	}
	if m.Apps[0].Context != "." {
		t.Errorf("apps[0].context = %q, want .", m.Apps[0].Context)
	}
	if m.Apps[2].Context != "" {
		t.Errorf("apps[2].context = %q, want empty", m.Apps[2].Context)
	}
}

// Same host in two different apps is allowed — each app has its own
// independent allowlist.
func TestParse_SameHostAcrossDifferentApps(t *testing.T) {
	y := `name: my-platform
apps:
  - name: api
    containerfile: ./a/Containerfile
    external:
      - host: api.stripe.com
        reason: Payments from api
  - name: worker
    containerfile: ./b/Containerfile
    external:
      - host: api.stripe.com
        reason: Payments from worker
`
	if _, err := Parse([]byte(y)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// Empty external list is permitted — it is equivalent to omitting external.
func TestParse_EmptyExternalList(t *testing.T) {
	y := `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external: []
`
	m, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(m.Apps[0].External) != 0 {
		t.Errorf("external len = %d, want 0", len(m.Apps[0].External))
	}
}

// --- Tags and aliases in the place of a list ------------------------------

// The YAML library panics when it finds a tag where the manifest has a list.
// The tag is found before the library decodes, and refused with its line,
// however the key and the tag are written and whatever the tag stands on.
func TestParse_TagInPlaceOfAList(t *testing.T) {
	app := "[{name: server, containerfile: ./Containerfile}]"
	cases := []struct {
		name, yaml, key string
		line            int
	}{
		{"nothing", "name: my-app\napps: !x\n", "apps", 2},
		{"text", "name: my-app\napps: !!str yes\n", "apps", 2},
		{"a mapping", "name: my-app\napps: !!map {ingress: true}\n", "apps", 2},
		{"the list itself", "name: my-app\napps: !!seq " + app + "\n", "apps", 2},
		{"an anchored list", "name: my-app\napps: !x &a " + app + "\n", "apps", 2},
		{"behind an anchor", "name: my-app\napps: &a !x yes\n", "apps", 2},
		{"after a quoted key", "name: my-app\n\"apps\": !x yes\n", "apps", 2},
		{"after an explicit key", "name: my-app\n? apps\n: !x yes\n", "apps", 3},
		{"after a key in a block", "name: my-app\n? >-\n  apps\n: !x yes\n", "apps", 4},
		{"after an anchored key", "name: my-app\n&k apps: !x yes\n", "apps", 2},
		{"merged", "<<: {apps: !x yes}\nname: my-app\n", "apps", 1},
		{"external, nothing", oneApp + "    external: !x\n", "external", 5},
		{"external, a set", oneApp + "    external: !!set {ingress: true}\n", "external", 5},
		{"external, null", oneApp + "    external: !!null x\n", "external", 5},
		{"external, merged", oneApp + "    <<: {external: !x ingress}\n", "external", 5},
		{"calls, nothing", oneApp + "    calls: !x\n", "calls", 5},
		{"calls, a list", oneApp + "    calls: !!seq [{app: api, reason: Reads orders}]\n", "calls", 5},
		{"calls, merged", oneApp + "    <<: {calls: !x ingress}\n", "calls", 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := Parse([]byte(tc.yaml))
			if err == nil || m != nil {
				t.Fatalf("accepted: %+v", m)
			}
			if !errors.Is(err, ErrInvalidManifest) {
				t.Errorf("errors.Is(err, ErrInvalidManifest) is false for %v", err)
			}
			if want := fmt.Sprintf("line %d: %q has the YAML tag ", tc.line, tc.key); !strings.Contains(err.Error(), want) {
				t.Errorf("got %q, want it to say %q", err, want)
			}
		})
	}

	// Beside a second document both are named, and neither hides the other.
	_, err := Parse([]byte("name: my-app\napps: !x yes\n---\ningress: true\n"))
	if err == nil || !strings.Contains(err.Error(), "a second YAML document begins at line 4") || !strings.Contains(err.Error(), "YAML tag") {
		t.Errorf("got %v, want the second document and the tag", err)
	}
}

// Through an alias the tag is not seen beforehand, and the library does panic.
// That, and any other panic of it, is a refusal like the rest. If a later
// version of the library reads these files, this test needs another one that
// makes it panic.
func TestParse_LibraryPanicIsARefusal(t *testing.T) {
	for _, doc := range []string{
		"name: &t !x yes\napps: *t\n",
		"name: &t !x server\napps:\n  - name: *t\n    containerfile: ./Containerfile\n    external: *t\n",
	} {
		m, err := Parse([]byte(doc))
		if err == nil || m != nil {
			t.Fatalf("accepted: %+v", m)
		}
		if !errors.Is(err, ErrInvalidManifest) {
			t.Errorf("errors.Is(err, ErrInvalidManifest) is false for %v", err)
		}
		if !strings.Contains(err.Error(), "YAML library failed on this file") {
			t.Errorf("got %q, want the failure in plain words", err)
		}
		for _, trace := range []string{"runtime error", "nil pointer", "goroutine"} {
			if strings.Contains(err.Error(), trace) {
				t.Errorf("%q shows the operator Go's own words, %q", err, trace)
			}
		}
	}
}

// --- Rules 34 to 37 -------------------------------------------------------

// Only the applications' names are reserved: farcast-one is a deployment in
// ADR 0026's own examples. "farcast" and a name that merely contains the
// prefix are nobody's.
func TestParse_ReservedPrefixIsForAppsAlone(t *testing.T) {
	doc := func(deployment, app string) []byte {
		return []byte("name: " + deployment + "\napps:\n  - name: " + app + "\n    containerfile: ./Containerfile\n")
	}
	for _, ok := range [][2]string{{"farcast-one", "web"}, {"farcast-door", "web"}, {"my-app", "farcast"}, {"my-app", "farcaster"}, {"my-app", "my-farcast-door"}} {
		if _, err := Parse(doc(ok[0], ok[1])); err != nil {
			t.Errorf("deployment %s, app %s: %v", ok[0], ok[1], err)
		}
	}
	for _, app := range []string{"farcast-door", "farcast-x", "farcast-certificate-web"} {
		if _, err := Parse(doc("farcast-one", app)); err == nil || !strings.Contains(err.Error(), "apps[0].name: must not begin with") {
			t.Errorf("app %s: got %v, want the reserved prefix refused", app, err)
		}
	}
}

// The API server's YAML reader takes these words for true, false or nothing,
// so neither a deployment nor an application may be called so, quoted or not.
// A name that only contains one is a name.
func TestParse_NamesThatAreNotText(t *testing.T) {
	doc := func(deployment, app string) []byte {
		return []byte("name: " + deployment + "\napps:\n  - name: " + app + "\n    containerfile: ./Containerfile\n")
	}
	for _, word := range []string{"true", "false", "null", "yes", "no", "on", "off", "y", "n"} {
		want := fmt.Sprintf("name: must not be %q", word)
		written := []string{`"` + word + `"`}
		if word != "null" { // unquoted it is no name at all, and "is required"
			written = append(written, word)
		}
		for _, name := range written {
			if _, err := Parse(doc(name, "web")); err == nil || !strings.Contains(err.Error(), "\n"+want) {
				t.Errorf("deployment %s: got %v, want %q", name, err, want)
			}
			if _, err := Parse(doc("my-app", name)); err == nil || !strings.Contains(err.Error(), "\napps[0]."+want) {
				t.Errorf("app %s: got %v, want %q", name, err, want)
			}
		}
		if _, err := Parse(doc("my-"+word, word+"-1")); err != nil {
			t.Errorf("my-%s and %s-1: %v", word, word, err)
		}
	}
	for _, name := range []string{"online", "note", "nil", "none", "t", "x", "inf", "nan"} {
		if _, err := Parse(doc(name, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

const oneApp = "name: my-app\napps:\n  - name: server\n    containerfile: ./Containerfile\n"

// twoApps ends inside its second application, web, which may go on to call the
// first, api.
const twoApps = "name: shop\napps:\n  - name: api\n    containerfile: ./api/Containerfile\n  - name: web\n    containerfile: ./web/Containerfile\n"

// A second document is refused whatever it holds, and at the line where it
// begins. The YAML library reads the first and says nothing about the rest,
// and after an empty document it does not even return the rest.
func TestParse_SecondDocument(t *testing.T) {
	cases := []struct {
		name, yaml string
		line       int
	}{
		{"another app", oneApp + "---\nname: other\napps:\n  - name: other\n    containerfile: ./Containerfile\n", 6},
		{"the same again", oneApp + "---\n" + oneApp, 6},
		{"ingress", oneApp + "---\ningress: [{host: site.example}]\n", 6},
		{"text", oneApp + "---\nplease publish me\n", 6},
		{"text on the separator's line", oneApp + "--- please publish me\n", 5},
		{"a block of text", oneApp + "--- |\n  please publish me\n", 5},
		{"a mapping on the separator's line", oneApp + "--- {ingress: true}\n", 5},
		{"null", oneApp + "---\nnull\n", 6},
		{"a tag alone", oneApp + "---\n!!str\n", 6},
		{"after the first one's end", oneApp + "...\ningress: true\n", 6},
		{"after an end and a separator", oneApp + "...\n---\ningress: true\n", 7},
		{"after an empty document", oneApp + "---\n---\ningress: true\n", 7},
		{"after a document of comments", oneApp + "---\n# nothing here\n---\ningress: true\n", 8},
		{"after many empty documents", oneApp + "---\n---\n...\n---\n---\ningress: true\n", 10},
		{"after comments", oneApp + "---\n# nothing here\n\ningress: true\n", 8},
		{"with a version of its own", oneApp + "...\n%YAML 1.2\n---\ningress: true\n", 6},
		{"in a file that begins with a separator", "---\n" + oneApp + "---\ningress: true\n", 7},
		{"in a file that begins with a version", "%YAML 1.2\n---\n" + oneApp + "---\ningress: true\n", 8},
		{"with CRLF line ends", strings.ReplaceAll(oneApp+"---\ningress: true\n", "\n", "\r\n"), 6},
		{"with CR line ends", strings.ReplaceAll(oneApp+"---\ningress: true\n", "\n", "\r"), 6},
		{"after a separator that cuts a reason", oneApp + "    external:\n      - host: site.example\n        reason: one\n---\ntwo\n", 9},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := Parse([]byte(tc.yaml))
			if err == nil || m != nil {
				t.Fatalf("accepted: %+v", m)
			}
			if !errors.Is(err, ErrInvalidManifest) {
				t.Errorf("errors.Is(err, ErrInvalidManifest) is false for %v", err)
			}
			if want := fmt.Sprintf("a second YAML document begins at line %d;", tc.line); !strings.Contains(err.Error(), want) {
				t.Errorf("got %q, want it to say %q", err, want)
			}
		})
	}
}

// A second document beside other faults is one more line of the same refusal.
func TestParse_SecondDocumentIsAggregated(t *testing.T) {
	_, err := Parse([]byte(strings.Replace(oneApp, "server", "farcast-door", 1) + "---\ningress: true\n"))
	if err == nil {
		t.Fatal("accepted")
	}
	for _, want := range []string{"a second YAML document", "apps[0].name: must not begin with"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q is missing from %q", want, err)
		}
	}
}

// What only looks like a second document is not one: a separator or an end
// with nothing after it but comments and blank lines, and three hyphens
// inside a string.
func TestParse_OneDocument(t *testing.T) {
	external := oneApp + "    external:\n      - host: site.example\n        reason: "
	cases := []struct{ name, yaml, reason string }{
		{"a separator first", "---\n" + oneApp, ""},
		{"a comment and a separator first", "# our manifest\n---\n" + oneApp, ""},
		{"a version first", "%YAML 1.2\n---\n" + oneApp, ""},
		{"a separator last", oneApp + "---\n", ""},
		{"a separator last, without a line end", oneApp + "---", ""},
		{"a separator last, with CRLF line ends", strings.ReplaceAll(oneApp+"---\n", "\n", "\r\n"), ""},
		{"an end last", oneApp + "...\n", ""},
		{"an end and a separator last", oneApp + "...\n---\n", ""},
		{"separators all around", "---\n" + oneApp + "---\n---\n...\n", ""},
		{"comments after a separator", oneApp + "---\n# ingress: true\n\n   \n# the end\n", ""},
		{"a comment on the separator's line", oneApp + "--- # the end\n", ""},
		{"hyphens in a comment", oneApp + "# ---\n# ingress: true\n", ""},
		{"hyphens in a folded block", external + ">-\n          one\n          ---\n          ingress\n", "one --- ingress"},
		{"hyphens in a double-quoted string", external + "\"one\n          ---\n          ingress\"\n", "one --- ingress"},
		{"hyphens in a single-quoted string", external + "'one\n          ---\n          ingress'\n", "one --- ingress"},
		{"hyphens and dots in one line", external + "\"--- one ... two ---\"\n", "--- one ... two ---"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := Parse([]byte(tc.yaml))
			if err != nil {
				t.Fatal(err)
			}
			if m.Name != "my-app" || len(m.Apps) != 1 {
				t.Errorf("got %+v", m)
			}
			if tc.reason != "" && m.Apps[0].External[0].Reason != tc.reason {
				t.Errorf("reason = %q, want %q", m.Apps[0].External[0].Reason, tc.reason)
			}
		})
	}
}

// publishKeys are the keys with which a repository might ask to be opened to
// the internet. Only the operator does that, with a command, so none of them
// is a key of the manifest, now or later (ADR 0026 decision 1). "host" is one
// of external's own keys, and is refused everywhere else.
var publishKeys = []string{
	"ingress", "routes", "route", "hostname", "hostnames", "port", "ports", "public",
	"publish", "expose", "domain", "tls", "certificate", "origin", "listen",
}

// Every key above is refused as an unknown one, at each of the four levels
// where the manifest has keys, however it gets there: written out, with an
// anchor, through an alias, or merged in. A later change that teaches the
// parser one of them fails here first.
func TestParse_NoKeyAsksToBePublished(t *testing.T) {
	// Each level is a manifest with room for one more LINE. BEFORE is a value
	// that comes before it, value unless the line needs an anchor there.
	levels := []struct{ name, manifest, value, extraKey string }{
		{"top level", "name: BEFORE\nLINE\napps:\n  - name: server\n    containerfile: ./Containerfile\n", "my-app", "host"},
		{"application", "name: my-app\napps:\n  - name: BEFORE\n    LINE\n    containerfile: ./Containerfile\n", "server", "host"},
		{"external entry", oneApp + "    external:\n      - host: site.example\n        reason: BEFORE\n        LINE\n", "for the site", ""},
		{"call", twoApps + "    calls:\n      - app: api\n        reason: BEFORE\n        LINE\n", "for the site", "host"},
	}
	ways := []struct {
		name, line string
		anchor     string // the value before the line, for the line's alias
		hidden     bool   // the refusal names the key that hides it, not the key itself
	}{
		{name: "written out", line: "KEY: VALUE"},
		{name: "quoted", line: `"KEY": VALUE`},
		{name: "as an explicit key", line: "? KEY\nINDENT: VALUE"},
		{name: "anchored key", line: "&k KEY: VALUE"},
		{name: "anchored value", line: "KEY: &v VALUE"},
		{name: "alias as the key", line: "*k : VALUE", anchor: "&k KEY"},
		{name: "merged", line: "<<: {KEY: VALUE}"},
		{name: "merged from an anchor", line: "<<: &m {KEY: VALUE}"},
		{name: "merged twice over", line: "<<: {<<: {KEY: VALUE}}"},
		{name: "merged behind a number", line: "<<: {1: x, KEY: VALUE}", hidden: true},
		{name: "merged before a number", line: "<<: {KEY: VALUE, 1: x}", hidden: true},
		{name: "merged behind true", line: "<<: {true: x, KEY: VALUE}", hidden: true},
		{name: "merged behind null", line: "<<: {~: x, KEY: VALUE}", hidden: true},
		{name: "merged behind a tagged key", line: "<<: {!!null no: x, KEY: VALUE}", hidden: true},
		{name: "merged behind an alias of a number", line: "<<: {*k : x, KEY: VALUE}", anchor: "&k 1", hidden: true},
		{name: "merged behind an explicit number", line: "<<: {? 1 : x, KEY: VALUE}", hidden: true},
		{name: "merged behind an anchored number", line: "<<: {&k 1: x, KEY: VALUE}", hidden: true},
		{name: "merged twice over behind a number", line: "<<: {<<: {1: x, KEY: VALUE}}", hidden: true},
	}
	values := []string{"site.example", "[{host: site.example}]", "null"}

	build := func(manifest, line, before, key, value string) string {
		at := strings.Index(manifest, "LINE")
		indent := manifest[strings.LastIndex(manifest[:at], "\n")+1 : at]
		fill := strings.NewReplacer("KEY", key, "VALUE", value, "INDENT", indent)
		return strings.NewReplacer("LINE", fill.Replace(line), "BEFORE", fill.Replace(before)).Replace(manifest)
	}
	for _, level := range levels {
		t.Run(level.name, func(t *testing.T) {
			// The manifest itself is good, and so is a merge of nothing: what
			// is refused below is refused for its key.
			without := build(level.manifest, "<<: {}", level.value, "", "")
			if _, err := Parse([]byte(without)); err != nil {
				t.Fatalf("the manifest without the key is refused: %v\n%s", err, without)
			}
			keys := publishKeys
			if level.extraKey != "" {
				keys = append(slices.Clone(keys), level.extraKey)
			}
			for _, way := range ways {
				for _, key := range keys {
					for _, value := range values {
						before := level.value
						if way.anchor != "" {
							before = way.anchor
						}
						doc := build(level.manifest, way.line, before, key, value)
						m, err := Parse([]byte(doc))
						if err == nil {
							t.Fatalf("%s: accepted as %+v:\n%s", way.name, m, doc)
						}
						if !errors.Is(err, ErrInvalidManifest) {
							t.Errorf("%s: errors.Is(err, ErrInvalidManifest) is false for %v", way.name, err)
						}
						want := fmt.Sprintf("unknown field %q", key)
						if way.hidden {
							want = "unknown field "
						}
						if !strings.Contains(err.Error(), want) {
							t.Fatalf("%s: got %q, want %q in it:\n%s", way.name, err, want, doc)
						}
					}
				}
			}
		})
	}
}

// Beside a key that is not text, the library returns the whole mapping as
// empty. The refusal names that key, and does not go on to call fields missing
// that are there. A second document takes nothing away, and is named too.
func TestParse_KeyNotTextIsNotAMissingField(t *testing.T) {
	for name, doc := range map[string]string{
		"top level":      strings.Replace(oneApp, "apps:", "443: open\napps:", 1),
		"application":    oneApp + "    443: open\n",
		"external entry": oneApp + "    external:\n      - host: site.example\n        443: open\n        reason: for the site\n",
	} {
		_, err := Parse([]byte(doc + "---\ningress: true\n"))
		if err == nil {
			t.Fatalf("%s: accepted", name)
		}
		for _, want := range []string{`unknown field "443"`, "a second YAML document"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %q is missing from %q", name, want, err)
			}
		}
		if strings.Contains(err.Error(), "required") {
			t.Errorf("%s: %q calls a field missing that is there", name, err)
		}
	}
}

// --- Edge cases -----------------------------------------------------------

func TestParse_NameBoundaryLengths(t *testing.T) {
	// 63 chars: valid.
	n63 := "a" + strings.Repeat("b", 62)
	if len(n63) != 63 {
		t.Fatal("precondition")
	}
	y := "name: " + n63 + "\napps:\n  - name: server\n    containerfile: ./Containerfile\n"
	if _, err := Parse([]byte(y)); err != nil {
		t.Errorf("63-char name should be valid, got %v", err)
	}

	// 64 chars: invalid.
	n64 := n63 + "c"
	y = "name: " + n64 + "\napps:\n  - name: server\n    containerfile: ./Containerfile\n"
	if _, err := Parse([]byte(y)); err == nil {
		t.Error("64-char name should be invalid")
	}
}

func TestParse_SingleCharacterName(t *testing.T) {
	y := `name: a
apps:
  - name: b
    containerfile: ./Containerfile
`
	if _, err := Parse([]byte(y)); err != nil {
		t.Errorf("single-character names should be valid, got %v", err)
	}
}

func TestParse_BOMAndCRLF(t *testing.T) {
	// UTF-8 BOM + CRLF line endings.
	y := "\uFEFFname: my-app\r\napps:\r\n  - name: server\r\n    containerfile: ./Containerfile\r\n"
	if _, err := Parse([]byte(y)); err != nil {
		t.Errorf("BOM + CRLF should parse, got %v", err)
	}
}

// Rules 31–33 refuse what does not print, not what is unusual: a space, a
// hash, a colon, a single quote or a letter outside ASCII is kept as written,
// and a reason may quote and escape as it likes.
func TestParse_PrintableTextIsKept(t *testing.T) {
	y := `name: my-app
apps:
  - name: server
    containerfile: "сервис/a b #c: 'd'/Containerfile"
    context: "сервис/a b #c: 'd'"
    external:
      - host: api.stripe.com
        reason: "say \"pay\" \\ now — 支付"
`
	m, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	a := m.Apps[0]
	if a.Containerfile != "сервис/a b #c: 'd'/Containerfile" || a.Context != "сервис/a b #c: 'd'" {
		t.Errorf("paths not kept: %q, %q", a.Containerfile, a.Context)
	}
	if got := a.External[0].Reason; got != `say "pay" \ now — 支付` {
		t.Errorf("reason not kept: %q", got)
	}
}

func TestParse_UnicodeReason(t *testing.T) {
	y := `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: api.stripe.com
        reason: "支付处理 — payments"
`
	m, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(m.Apps[0].External[0].Reason, "支付") {
		t.Errorf("reason not preserved: %q", m.Apps[0].External[0].Reason)
	}
}

func TestParse_HostIsIPAddress(t *testing.T) {
	y := `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: 127.0.0.1
        reason: Local
`
	_, err := Parse([]byte(y))
	if err == nil || !strings.Contains(err.Error(), "IP") {
		t.Errorf("expected IP-rejection error, got %v", err)
	}
}

// Rule 45: a name that leads inside a network is no external host, and the
// refusal says what to write instead. The check is on whole labels at the end.
func TestParse_HostInsideANetwork(t *testing.T) {
	parse := func(host string) error {
		_, err := Parse([]byte(oneApp + "    external:\n      - host: " + host + "\n        reason: Orders\n"))
		return err
	}
	for _, host := range []string{
		"localhost", "datasphered", "api",
		"api.shop.svc.cluster.local", "API.Shop.svc.Cluster.LOCAL", "printer.local",
		"metadata.google.internal", "api.shop.app.farcast", "prod.fatline.farcast",
	} {
		err := parse(host)
		if err == nil {
			t.Errorf("%s: accepted", host)
			continue
		}
		for _, want := range []string{"apps[0].external[0].host", host, "hosts on the internet", "declare it in calls"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %q does not say %q", host, err, want)
			}
		}
	}
	for _, host := range []string{"farcast.one", "local.example", "notlocal.net", "internal.example.com", "mylocal.dev", "printer.notlocal"} {
		if err := parse(host); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
}

// --- Calls between applications (ADR 0022) --------------------------------

// Two applications may call each other, if both say so. What an author wrote is
// what comes out, in order.
func TestParse_CallsBothWays(t *testing.T) {
	m, err := Parse([]byte(`name: shop
apps:
  - name: web
    containerfile: ./web/Containerfile
    calls:
      - app: api
        reason: Renders pages from the order API
      - app: farcast
        reason: "says \"hello\" — 你好"
  - name: api
    containerfile: ./api/Containerfile
    calls:
      - app: web
        reason: Tells the site that an order changed
  - name: farcast
    containerfile: ./farcast/Containerfile
    calls: []
  - name: idle
    containerfile: ./idle/Containerfile
`))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]Call{
		{{App: "api", Reason: "Renders pages from the order API"}, {App: "farcast", Reason: `says "hello" — 你好`}},
		{{App: "web", Reason: "Tells the site that an order changed"}},
		{},
		nil,
	}
	for i, app := range m.Apps {
		if !reflect.DeepEqual(app.Calls, want[i]) {
			t.Errorf("%s calls %#v, want %#v", app.Name, app.Calls, want[i])
		}
	}
}

// An application whose own entry is faulty is still declared: the fault is
// named once, and a call to that application is not called a second one.
func TestParse_ACallToAFaultyAppIsNotASecondFault(t *testing.T) {
	_, err := Parse([]byte(strings.Replace(twoApps, "./api/Containerfile", "/api/Containerfile", 1) +
		"    calls:\n      - app: api\n        reason: Reads orders\n"))
	if err == nil || !strings.Contains(err.Error(), "apps[0].containerfile") || strings.Contains(err.Error(), "calls") {
		t.Errorf("got %v, want the containerfile alone", err)
	}
}

// What calls between deployments will need is an unknown key like any other,
// wherever it stands, and the refusal adds that it is early and not misspelt.
func TestParse_CallsBetweenDeploymentsComeLater(t *testing.T) {
	call := twoApps + "    calls:\n      - app: api\n        reason: Reads orders\n"
	for name, tc := range map[string]struct{ doc, key string }{
		"deployment in a call":  {call + "        deployment: other-shop\n", "deployment"},
		"deployment, merged":    {call + "        <<: {deployment: other-shop}\n", "deployment"},
		"accepts":               {twoApps + "    accepts:\n      - app: web\n        reason: Reads orders\n", "accepts"},
		"accepts, for the file": {twoApps + "accepts: []\n", "accepts"},
	} {
		_, err := Parse([]byte(tc.doc))
		if err == nil || !errors.Is(err, ErrInvalidManifest) {
			t.Errorf("%s: got %v, want a refusal", name, err)
			continue
		}
		for _, want := range []string{fmt.Sprintf("unknown field %q", tc.key), "not built yet (ADR 0022)"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %q does not say %q", name, err, want)
			}
		}
	}
	// Any other unknown key gets no such sentence.
	if _, err := Parse([]byte(call + "        port: 443\n")); err == nil || strings.Contains(err.Error(), "ADR 0022") {
		t.Errorf("port: got %v", err)
	}
}

func TestParse_HostWildcardRejected(t *testing.T) {
	y := `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: "*.stripe.com"
        reason: Any stripe subdomain
`
	_, err := Parse([]byte(y))
	if err == nil || !strings.Contains(err.Error(), "wildcard") {
		t.Errorf("expected wildcard rejection, got %v", err)
	}
}

func TestParse_HostWithPortRejected(t *testing.T) {
	y := `name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: api.stripe.com:443
        reason: Payments
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Error("host with port should be rejected")
	}
}

// --- Example-manifest round-trip ------------------------------------------

func TestParseFile_Examples(t *testing.T) {
	cases := []struct {
		path     string
		wantName string
		wantApps int
	}{
		{"../examples/single-app/farcast", "my-app", 1},
		{"../examples/single-app-with-external/farcast", "my-app", 1},
		{"../examples/monorepo/farcast", "my-platform", 3},
		{"../examples/website/farcast", "website", 1},
	}
	for _, tc := range cases {
		t.Run(filepath.Base(filepath.Dir(tc.path)), func(t *testing.T) {
			m, err := ParseFile(tc.path)
			if err != nil {
				t.Fatalf("ParseFile(%s) failed: %v", tc.path, err)
			}
			if m.Name != tc.wantName {
				t.Errorf("name = %q, want %q", m.Name, tc.wantName)
			}
			if len(m.Apps) != tc.wantApps {
				t.Errorf("apps len = %d, want %d", len(m.Apps), tc.wantApps)
			}
		})
	}
}

func TestParseFile_NotFound(t *testing.T) {
	_, err := ParseFile("../examples/does-not-exist/farcast")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}
