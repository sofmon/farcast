package routes

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Public keys of pairs that were made for these tests. Their private halves were
// never written down.
const (
	keyWeb      = "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEnQDMbVsDvjzuKW1+YClYd6fCfTCBjmkK8xzUnzMQDywC3lvl55n4Ij8P7RExmF38uyf8w2I8dxdasgQH0TwMhg=="
	keyDocs     = "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEgHHO72bBEHKoH9OOjt01yJ6+g4zBnALAs22yjTomJRWpkgHdAQAXjgmnz91ihk+ah4zDVHx3mn1VzxDe4Mc9Jg=="
	keyEntrance = "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE7YYIc17t2m+IbjzUjavCQkmOPmJOEcbbAEOvG2aWhEsG9pvQZkcaRVRSfvrObQn1adn368xxUQCcjKxRqMqykA=="
	key384      = "MHYwEAYHKoZIzj0CAQYFK4EEACIDYgAEtR05J+jz3IegINcGW0v+Aaz89JCoLtDb1w0QXVa8Qam8oubvdAD4tqJwNwfNtsEg7xVaSO/55TryO6ZOBGJ0Nd1t0xg6OgtVGY4dK6OW3P+dKB4zJSlfOvSs3WObYKWR"
)

const (
	originSite = "7mk7zqcijpef5kzjpebywdxwqrxdenchn7zbalbxricu66w3a47a"
	originShop = "b3mgnl54hczymu2tv7jiwlsci7ykr62622ozwhb6hhwbfjzo4jkq"
	testImage  = "registry.example/farcast/concourse-door@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testACME   = "https://dv.acme-v02.api.pki.goog/account/1234"
	testIP     = "203.0.113.7"
	testIPName = "farcast-site-4k2m"
	testSince  = "2026-12-24"
)

func webPath() Path {
	return Path{Path: "/", Namespace: "site", Application: "web", Origin: originSite, DoorKey: keyWeb, Kind: KindPages}
}

func routeFor(hostname string, p Path) Route {
	return Route{Protocol: ProtocolHTTPS, Port: PortHTTPS, Hostname: hostname, OpenedIn: OpenedInPod, Paths: []Path{p}}
}

// testDocument is one application under two hostnames and a second application
// under a third, in the order that Marshal writes them.
func testDocument() *Document {
	shop := Path{Path: "/", Namespace: "shop", Application: "docs", Origin: originShop, DoorKey: keyDocs, Kind: KindPages}
	return &Document{
		Version:     Version,
		Revision:    7,
		Since:       testSince,
		Budget:      Budget{MonthlyUSDCents: 1000, Raised: 3},
		Speed:       Speed{TotalMbps: 10},
		DoorImage:   testImage,
		ACMEAccount: testACME,
		Address:     testIP,
		AddressName: testIPName,
		EntranceKey: keyEntrance,
		Rekey:       2,
		Replaced:    5,
		Routes: []Route{
			routeFor("docs.example.org", shop),
			routeFor("site.example", webPath()),
			routeFor("www.site.example", webPath()),
		},
		Former: []string{"blog.site.example", "old.example"},
	}
}

const goldenRecord = `{
  "version": 1,
  "revision": 7,
  "since": "2026-12-24",
  "budget": {
    "monthly_usd_cents": 1000,
    "raised": 3
  },
  "speed": {
    "total_mbps": 10
  },
  "door_image": "registry.example/farcast/concourse-door@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "acme_account": "https://dv.acme-v02.api.pki.goog/account/1234",
  "address": "203.0.113.7",
  "address_name": "farcast-site-4k2m",
  "entrance_key": "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE7YYIc17t2m+IbjzUjavCQkmOPmJOEcbbAEOvG2aWhEsG9pvQZkcaRVRSfvrObQn1adn368xxUQCcjKxRqMqykA==",
  "rekey": 2,
  "replaced": 5,
  "routes": [
    {
      "protocol": "https",
      "port": 443,
      "hostname": "site.example",
      "opened_in": "pod",
      "carried_paths": false,
      "paths": [
        {
          "path": "/",
          "namespace": "site",
          "application": "web",
          "origin": "7mk7zqcijpef5kzjpebywdxwqrxdenchn7zbalbxricu66w3a47a",
          "door_key": "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEnQDMbVsDvjzuKW1+YClYd6fCfTCBjmkK8xzUnzMQDywC3lvl55n4Ij8P7RExmF38uyf8w2I8dxdasgQH0TwMhg==",
          "kind": "pages",
          "waiting": false
        }
      ]
    }
  ],
  "former": [
    "blog.site.example",
    "old.example"
  ]
}
`

const goldenEmpty = `{
  "version": 1,
  "revision": 1,
  "since": "2026-12-24",
  "budget": {
    "monthly_usd_cents": 0,
    "raised": 0
  },
  "speed": {
    "total_mbps": 0
  },
  "door_image": "",
  "acme_account": "",
  "address": "",
  "address_name": "",
  "entrance_key": "",
  "rekey": 0,
  "replaced": 0,
  "routes": [],
  "former": []
}
`

// The spelling of the record is in ConfigMaps that an older farcast wrote, and
// other programs read them. A change here is a new version of the record.
func TestMarshalWritesTheRecordAsVersionOneSpellsIt(t *testing.T) {
	d := testDocument()
	d.Routes = d.Routes[1:2]
	for _, c := range []struct {
		name string
		doc  *Document
		want string
	}{
		{"one route", d, goldenRecord},
		{"no route", &Document{Version: Version, Revision: 1, Since: testSince}, goldenEmpty},
	} {
		got, err := c.doc.Marshal()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if string(got) != c.want {
			t.Errorf("%s is written as\n%s\nwant\n%s", c.name, got, c.want)
		}
		back, err := Parse(got)
		if err != nil {
			t.Fatalf("%s does not read back: %v", c.name, err)
		}
		if !reflect.DeepEqual(back, c.doc) {
			t.Errorf("%s reads back as %+v, want %+v", c.name, back, c.doc)
		}
	}
}

func TestTheOrderOfRoutesIsAlwaysTheSame(t *testing.T) {
	want, err := testDocument().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	d := testDocument()
	d.Routes[0], d.Routes[2] = d.Routes[2], d.Routes[0]
	d.Former[0], d.Former[1] = d.Former[1], d.Former[0]
	got, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("the same routes in another order are written differently:\n%s", got)
	}
	if d.Routes[0].Hostname != "www.site.example" || d.Former[0] != "old.example" {
		t.Error("Marshal changed the order in the caller's own document")
	}

	// A record in another order than Marshal's is still the same record.
	swapped := strings.Replace(string(want), `"docs.example.org"`, `"zoo.example.org"`, 1)
	swapped = strings.Replace(swapped, `"blog.site.example"`, `"zoo.example"`, 1)
	back, err := Parse([]byte(swapped))
	if err != nil {
		t.Fatal(err)
	}
	if back.Former[1] != "zoo.example" {
		t.Errorf("Parse keeps the order of the file: %q", back.Former)
	}
	if back.Routes[2].Hostname != "zoo.example.org" {
		t.Errorf("Parse keeps the order of the file: %+v", back.Routes)
	}
}

// refused changes a good document, and returns the error it then gives. Marshal
// must refuse it too, and Parse the same values as JSON.
func refused(t *testing.T, change func(*Document)) error {
	t.Helper()
	d := testDocument()
	if err := d.Validate(); err != nil {
		t.Fatalf("the document is refused before the change: %v", err)
	}
	change(d)
	err := d.Validate()
	if err == nil {
		t.Error("accepted")
		return nil
	}
	if out, merr := d.Marshal(); merr == nil || out != nil {
		t.Errorf("Validate refuses it (%v) and Marshal writes it:\n%s", err, out)
	}
	_, perr := Parse(rawOf(t, d))
	if perr == nil {
		t.Errorf("Validate refuses it (%v) and Parse reads it", err)
	} else if perr.Error() != err.Error() {
		t.Errorf("Parse says %q, and Validate %q", perr, err)
	}
	return err
}

func TestWhatIsForLaterIsRefusedAsLater(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*Document)
		what   string
	}{
		{"http", func(d *Document) { d.Routes[1].Protocol = "http" }, `the protocol "http"`},
		{"tcp has no hostname", func(d *Document) {
			d.Routes[1].Protocol, d.Routes[1].Port, d.Routes[1].Hostname = "tcp", 5432, ""
		}, `the protocol "tcp"`},
		{"another port", func(d *Document) { d.Routes[1].Port = 8443 }, "the port 8443"},
		{"a path", func(d *Document) { d.Routes[1].Paths[0].Path = "/docs" }, `the path "/docs"`},
		{"more than one path", func(d *Document) {
			p := webPath()
			p.Path = "/docs"
			d.Routes[1].Paths = append(d.Routes[1].Paths, p)
		}, "a hostname with more than one path"},
		{"the hall", func(d *Document) { d.Routes[1].OpenedIn = OpenedInHall }, "a hostname that is opened in the hall"},
		{"carried paths", func(d *Document) { d.Routes[1].CarriedPaths = true }, "a hostname that has carried paths"},
		{"carried paths, and leads nowhere now", func(d *Document) {
			d.Routes[1].CarriedPaths, d.Routes[1].Paths = true, []Path{}
		}, "a hostname that has carried paths"},
		{"waiting", func(d *Document) { d.Routes[1].Paths[0].Waiting = true }, "a path that is waiting to be opened"},
		{"app", func(d *Document) { d.Routes[1].Paths[0].Kind = KindApp }, `the kind "app"`},
		{"form", func(d *Document) {
			d.Routes[1].Paths[0].Kind = KindForm
			d.Routes[1].Paths[0].Form = &Form{Addresses: []string{"/write"}, Open: true, Daily: 5}
		}, `the kind "form"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := refused(t, c.change)
			var later *LaterError
			if !errors.As(err, &later) {
				t.Fatalf("the error is %v, and not a LaterError", err)
			}
			if later.Form != (c.name == "form") {
				t.Errorf("Form is %v", later.Form)
			}
			if later.What != c.what {
				t.Errorf("What is %q, want %q", later.What, c.what)
			}
			if !strings.Contains(err.Error(), c.what+" is for a later version") {
				t.Errorf("the message does not say that it is for later: %v", err)
			}
		})
	}
}

// `storage deploy` refuses while the record holds a form, and names it (ADR 0026
// decision 15). So a form is named whatever else is in the record, and also
// where only the entry is there and the kind is another one.
func TestAFormIsNamedBeforeAnythingElse(t *testing.T) {
	form := &Form{Addresses: []string{"/write"}, Daily: 5}
	for name, change := range map[string]func(*Document){
		"behind other values that are for later": func(d *Document) {
			d.Routes[0].Port, d.Routes[0].Protocol = 5432, "tcp"
			d.Routes[1].CarriedPaths = true
			d.Routes[2].Paths[0].Kind = KindForm
		},
		"beside a value that is wrong": func(d *Document) {
			d.DoorImage = "concourse-door:latest"
			d.Routes[2].Paths[0].Kind = KindForm
		},
		"closed":               func(d *Document) { d.Routes[2].Paths[0].Kind, d.Routes[2].Paths[0].Form = KindForm, form },
		"under the kind pages": func(d *Document) { d.Routes[2].Paths[0].Form = form },
		"under the second path": func(d *Document) {
			p := webPath()
			p.Path, p.Kind = "/write", KindForm
			d.Routes[2].Paths = append(d.Routes[2].Paths, p)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var later *LaterError
			if err := refused(t, change); !errors.As(err, &later) || !strings.Contains(later.What, "form") || !later.Form {
				t.Errorf("the error is %v, and it does not name the form", err)
			}
		})
	}
}

func TestValidateRefuses(t *testing.T) {
	// Two hostnames lead to the application site/web, and one to shop/docs. So
	// a wrong value is put into docs, or the rule that an application's paths
	// agree would refuse it first.
	docs := func(change func(*Path)) func(*Document) {
		return func(d *Document) { change(&d.Routes[0].Paths[0]) }
	}
	web := func(change func(*Path)) func(*Document) {
		return func(d *Document) { change(&d.Routes[1].Paths[0]) }
	}
	image := func(repository string) func(*Document) {
		return func(d *Document) { d.DoorImage = repository + "@sha256:" + strings.Repeat("0", 64) }
	}
	for _, c := range []struct {
		name   string
		change func(*Document)
		want   string
	}{
		{"revision zero", func(d *Document) { d.Revision = 0 }, "revision is 0"},
		{"no first day", func(d *Document) { d.Since = "" }, "since when"},
		{"a first day with a time", func(d *Document) { d.Since = "2026-12-24T10:00:00Z" }, "since when"},
		{"a first day that no month has", func(d *Document) { d.Since = "2026-02-30" }, "since when"},

		{"no budget", func(d *Document) { d.Budget.MonthlyUSDCents = 0 }, "no monthly budget"},
		{"a cent too many", func(d *Document) { d.Budget.MonthlyUSDCents = 100_000_001 }, "between 0 and 100000000"},
		{"a megabit too many", func(d *Document) { d.Speed.TotalMbps = 10_001 }, "between 0 and 10000"},
		{"a budget below zero", func(d *Document) { d.Budget.MonthlyUSDCents = -1 }, "monthly budget of -1"},
		{"a budget that would overflow", func(d *Document) { d.Budget.MonthlyUSDCents = 1 << 62 }, "monthly budget"},
		{"raised below zero", func(d *Document) { d.Budget.Raised = -1 }, "below zero"},
		{"no speed", func(d *Document) { d.Speed.TotalMbps = 0 }, "no speed limit"},
		{"a speed below zero", func(d *Document) { d.Speed.TotalMbps = -1 }, "speed of -1"},
		{"a speed that would overflow", func(d *Document) { d.Speed.TotalMbps = 1 << 30 }, "speed of"},

		{"no door image", func(d *Document) { d.DoorImage = "" }, "image of the app's door"},
		{"a tag", func(d *Document) { d.DoorImage = "registry.example/concourse-door:latest" }, "digest"},
		{"a short digest", func(d *Document) { d.DoorImage = strings.TrimSuffix(testImage, "f") }, "digest"},
		{"a digest in capitals", func(d *Document) { d.DoorImage = strings.ReplaceAll(testImage, "abcdef", "ABCDEF") }, "digest"},
		{"two digests", func(d *Document) { d.DoorImage = testImage + "@sha256:" + strings.Repeat("0", 64) }, "digest"},
		{"no repository", func(d *Document) { d.DoorImage = "@sha256:" + strings.Repeat("0", 64) }, "repository"},
		{"only a slash for a repository", image("/"), "repository"},
		{"a registry without a name behind it", image("registry.example"), "repository"},
		{"two slashes together", image("registry.example//door"), "repository"},
		{"an address with https", image("https://registry.example/door"), "repository"},
		{"a tag beside the digest", image("registry.example/door:latest"), "a tag beside its digest"},
		{"a registry's port that is no number", image("registry.example:x/door"), "repository"},
		{"a name that begins with a dot", image("registry.example/.door"), "repository"},
		{"a repository that breaks out of a quoted string", func(d *Document) { d.DoorImage = `x"` + testImage }, "repository"},

		{"no account", func(d *Document) { d.ACMEAccount = "" }, "account at the certificate authority"},
		{"an account over http", func(d *Document) { d.ACMEAccount = "http://ca.example/acct/1" }, "https address"},
		{"an account that is only a name", func(d *Document) { d.ACMEAccount = "1234" }, "https address"},
		{"an authority without an account", func(d *Document) { d.ACMEAccount = "https://dv.acme-v02.api.pki.goog/" }, "https address"},
		{"an account with a password", func(d *Document) { d.ACMEAccount = "https://u:p@dv.acme-v02.api.pki.goog/acct/1" }, "https address"},
		{"an account that would end a CAA parameter", func(d *Document) { d.ACMEAccount = "https://dv.acme-v02.api.pki.goog/acct/1;policy=wildcard" }, "https address"},
		{"an account without a server", func(d *Document) { d.ACMEAccount = "https:///acct/1" }, "https address"},
		{"an account with a quote", func(d *Document) { d.ACMEAccount = `https://dv.acme-v02.api.pki.goog/acct/"1` }, "https address"},
		{"an account with a backslash", func(d *Document) { d.ACMEAccount = `https://dv.acme-v02.api.pki.goog/acct/\1` }, "https address"},
		{"an account with a space", func(d *Document) { d.ACMEAccount = "https://dv.acme-v02.api.pki.goog/acct/1 2" }, "https address"},
		{"an account with a fragment", func(d *Document) { d.ACMEAccount = "https://dv.acme-v02.api.pki.goog/acct/1#" }, "https address"},

		{"an account at another authority", func(d *Document) { d.ACMEAccount = "https://ca.example/acct/1" }, "not at a certificate authority"},
		{"an account at another port", func(d *Document) { d.ACMEAccount = "https://dv.acme-v02.api.pki.goog:444/acct/1" }, "not at a certificate authority"},

		{"no address", func(d *Document) { d.Address, d.AddressName = "", "" }, "public address that visitors come to"},
		{"an address without a name", func(d *Document) { d.AddressName = "" }, "only one of"},
		{"a name without an address", func(d *Document) { d.Address = "" }, "only one of"},
		{"an address of a private network", func(d *Document) { d.Address = "10.0.0.7" }, "public IPv4 address"},
		{"an address of the machine itself", func(d *Document) { d.Address = "127.0.0.1" }, "public IPv4 address"},
		{"an address of the newer kind", func(d *Document) { d.Address = "2001:db8::7" }, "public IPv4 address"},
		{"an address inside one of the newer kind", func(d *Document) { d.Address = "::ffff:203.0.113.7" }, "public IPv4 address"},
		{"an address with a zero in front", func(d *Document) { d.Address = "203.0.113.07" }, "public IPv4 address"},
		{"a hostname for an address", func(d *Document) { d.Address = "site.example" }, "public IPv4 address"},
		{"an address's name with a command in it", func(d *Document) { d.AddressName = "a$(id)" }, "name of an address"},
		{"an address's name that begins with a digit", func(d *Document) { d.AddressName = "4a" }, "name of an address"},
		{"an address's name with 64 characters", func(d *Document) { d.AddressName = strings.Repeat("a", 64) }, "name of an address"},

		{"no key of the entrance", func(d *Document) { d.EntranceKey = "" }, "public key of the visitors' entrance"},
		{"a P-384 key of the entrance", func(d *Document) { d.EntranceKey = key384 }, "public key of the visitors' entrance"},
		{"rekey below zero", func(d *Document) { d.Rekey = -1 }, "below zero"},
		{"replaced below zero", func(d *Document) { d.Replaced = -1 }, "below zero"},

		{"a former hostname that is open", func(d *Document) { d.Former[0] = "site.example" }, "is open, and also"},
		{"a former hostname twice", func(d *Document) { d.Former[0] = "old.example" }, "is twice"},
		{"a former hostname in capitals", func(d *Document) { d.Former[0] = "Blog.site.example" }, "lower case"},
		{"too many hostnames, open and former", func(d *Document) {
			for i := range MaxRoutes - 4 {
				d.Former = append(d.Former, fmt.Sprintf("n%d.example", i))
			}
		}, "65 hostnames are open or were open before"},

		{"no protocol", func(d *Document) { d.Routes[1].Protocol = "" }, "protocol"},
		{"no port", func(d *Document) { d.Routes[1].Port = 0 }, "port 0"},
		{"a port above 65535", func(d *Document) { d.Routes[1].Port = 65979 }, "port 65979"},
		{"no hostname", func(d *Document) { d.Routes[1].Hostname = "" }, "hostname is missing"},
		{"a hostname in capitals", func(d *Document) { d.Routes[1].Hostname = "Site.example" }, "lower case"},
		{"opened nowhere", func(d *Document) { d.Routes[1].OpenedIn = "" }, "opened in"},
		{"opened in the entrance", func(d *Document) { d.Routes[1].OpenedIn = "entrance" }, "opened in"},
		{"no path", func(d *Document) { d.Routes[1].Paths = []Path{} }, "no application"},
		{"one hostname twice", func(d *Document) { d.Routes[1].Hostname = "www.site.example" }, "in two routes"},
		{"too many routes", func(d *Document) {
			for i := range MaxRoutes {
				d.Routes = append(d.Routes, routeFor(fmt.Sprintf("n%d.example", i), webPath()))
			}
		}, "67 routes"},

		{"an empty path", docs(func(p *Path) { p.Path = "" }), "not a path"},
		{"a path without a slash", docs(func(p *Path) { p.Path = "docs" }), "not a path"},
		{"no namespace", docs(func(p *Path) { p.Namespace = "" }), "namespace"},
		{"a namespace that is no label", docs(func(p *Path) { p.Namespace = "a.b" }), "namespace"},
		{"FarCast's own namespace", docs(func(p *Path) { p.Namespace = "farcast-system" }), "parts of the system"},
		{"Kubernetes' own namespace", docs(func(p *Path) { p.Namespace = "kube-system" }), "parts of the system"},
		{"no application", docs(func(p *Path) { p.Application = "" }), "application"},
		{"an application that is no label", docs(func(p *Path) { p.Application = "-web" }), "application"},
		{"an application of FarCast's own", docs(func(p *Path) { p.Application = "farcast-door" }), "only FarCast's own parts"},
		{"an application with 51 characters", docs(func(p *Path) { p.Application = strings.Repeat("a", 51) }), "51 characters"},
		{"no origin", docs(func(p *Path) { p.Origin = "" }), "not one that farcast wrote"},
		{"an origin in hex", docs(func(p *Path) { p.Origin = strings.Repeat("0", 64) }), "not one that farcast wrote"},
		{"no kind", docs(func(p *Path) { p.Kind = "" }), "unknown kind"},
		{"an unknown kind", docs(func(p *Path) { p.Kind = "blog" }), "unknown kind"},
		{"no door key", docs(func(p *Path) { p.DoorKey = "" }), "key of its door is missing"},
		{"a P-384 door key", docs(func(p *Path) { p.DoorKey = key384 }), "P-256"},

		{"one application with two origins", web(func(p *Path) { p.Origin = originShop }), "namespace site has two different origins"},
		{"one namespace with two origins", docs(func(p *Path) { p.Namespace = "site" }), "namespace site has two different origins"},
		{"two applications with one door key", docs(func(p *Path) { p.DoorKey = keyWeb }), "have the same door key"},
		{"one application with two door keys", func(d *Document) { d.Routes[2].Paths[0].DoorKey = keyDocs }, "site/web has two different door keys"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := refused(t, c.change)
			if err == nil {
				return
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("the message is %q, and does not say %q", err, c.want)
			}
			var later *LaterError
			if errors.As(err, &later) {
				t.Errorf("a wrong value is called one for later: %v", err)
			}
		})
	}
}

// The largest values, so that a limit cannot move without a test that says so.
func TestValidateAcceptsTheLargestValues(t *testing.T) {
	d := testDocument()
	d.Budget.MonthlyUSDCents, d.Speed.TotalMbps = 100_000_000, 10_000
	d.DoorImage = "registry.example:5000/a/b_c/door@sha256:" + strings.Repeat("0", 64)
	d.Routes[0].Paths[0].Application = strings.Repeat("a", 50)
	d.Former = nil
	for i := len(d.Routes); i < 64; i++ {
		d.Routes = append(d.Routes, routeFor(fmt.Sprintf("n%d.example", i), webPath()))
	}
	if err := d.Validate(); err != nil {
		t.Errorf("64 routes and the largest budget, speed and name: %v", err)
	}
	d.Routes = append(d.Routes, routeFor("one-more.example", webPath()))
	if err := d.Validate(); err == nil {
		t.Error("65 routes are accepted")
	}
}

func many(n int) (hostnames []string) {
	for i := range n {
		hostnames = append(hostnames, fmt.Sprintf("n%d.example", i))
	}
	return hostnames
}

// `publish rm` of the last route leaves the record. What is still in it has to
// be right all the same.
func TestARecordWithoutARoute(t *testing.T) {
	for name, d := range map[string]*Document{
		"with nothing in it": {Version: Version, Revision: 1, Since: testSince},
		"as rm leaves it": {Version: Version, Revision: 9, Since: testSince, Budget: Budget{1000, 4}, Speed: Speed{10}, DoorImage: testImage, ACMEAccount: testACME,
			Address: testIP, AddressName: testIPName, EntranceKey: keyEntrance, Rekey: 1, Replaced: 2, Former: []string{"site.example"}},
		"after the first of the two writes of the first publish": {Version: Version, Revision: 1, Since: testSince, Address: testIP, AddressName: testIPName},
		"after everything was open":                              {Version: Version, Revision: 900, Since: testSince, Former: many(MaxRoutes)},
	} {
		if err := d.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if !d.EverPublished() {
			t.Errorf("%s: it does not say that something was public", name)
		}
	}
	for name, d := range map[string]*Document{
		"a wrong image":     {Version: Version, Revision: 1, Since: testSince, DoorImage: "concourse-door:latest"},
		"a wrong account":   {Version: Version, Revision: 1, Since: testSince, ACMEAccount: "1234"},
		"one name too many": {Version: Version, Revision: 1, Since: testSince, Former: many(MaxRoutes + 1)},
		"a wrong address":   {Version: Version, Revision: 1, Since: testSince, Address: "10.0.0.7", AddressName: testIPName},
		"a wrong key":       {Version: Version, Revision: 1, Since: testSince, EntranceKey: "x"},
		"a wrong budget":    {Version: Version, Revision: 1, Since: testSince, Budget: Budget{MonthlyUSDCents: -5}},
		"no revision":       {Version: Version, Since: testSince},
		"no first day":      {Version: Version, Revision: 1},
	} {
		if err := d.Validate(); err == nil {
			t.Errorf("%s is accepted because there is no route", name)
		}
	}
}

// An instance that never published has an empty record from its kernel's first
// deploy on. Only a record that holds nothing at all is that one: with any
// value in it, somebody wrote it, and then it says its revision and since when.
func TestTheEmptyRecord(t *testing.T) {
	const golden = `{
  "version": 1,
  "revision": 0,
  "since": "",
  "budget": {
    "monthly_usd_cents": 0,
    "raised": 0
  },
  "speed": {
    "total_mbps": 0
  },
  "door_image": "",
  "acme_account": "",
  "address": "",
  "address_name": "",
  "entrance_key": "",
  "rekey": 0,
  "replaced": 0,
  "routes": [],
  "former": []
}
`
	raw, err := (&Document{Version: Version}).Marshal()
	if err != nil || string(raw) != golden {
		t.Fatalf("it is written as\n%s\n(%v), want\n%s", raw, err, golden)
	}
	d, err := Parse(raw)
	if err != nil || d.EverPublished() || len(d.Routes) != 0 {
		t.Fatalf("it reads back as %+v, %v", d, err)
	}
	for name, change := range map[string]func(*Document){
		"a first day":       func(d *Document) { d.Since = testSince },
		"a budget":          func(d *Document) { d.Budget.MonthlyUSDCents = 1000 },
		"a raise":           func(d *Document) { d.Budget.Raised = 1 },
		"a speed":           func(d *Document) { d.Speed.TotalMbps = 10 },
		"an image":          func(d *Document) { d.DoorImage = testImage },
		"an account":        func(d *Document) { d.ACMEAccount = testACME },
		"an address":        func(d *Document) { d.Address, d.AddressName = testIP, testIPName },
		"an entrance's key": func(d *Document) { d.EntranceKey = keyEntrance },
		"a rekey":           func(d *Document) { d.Rekey = 1 },
		"a redeploy":        func(d *Document) { d.Replaced = 1 },
		"a former hostname": func(d *Document) { d.Former = []string{"site.example"} },
		"a route":           func(d *Document) { d.Routes = testDocument().Routes },
		"no revision":       func(d *Document) { d.Revision = -1 },
	} {
		d := &Document{Version: Version}
		change(d)
		if err := d.Validate(); err == nil || !strings.Contains(err.Error(), "its revision is ") {
			t.Errorf("with %s it is taken for the empty record: %v", name, err)
		}
	}
}

func TestValidateRefusesAnotherVersion(t *testing.T) {
	d := testDocument()
	d.Version = 2
	var version *VersionError
	if _, err := d.Marshal(); !errors.As(err, &version) || version.Found != 2 {
		t.Errorf("the error is %v, want a VersionError for version 2", err)
	}
}

func TestIn(t *testing.T) {
	d := testDocument()
	d.Routes[1], d.Routes[2] = d.Routes[2], d.Routes[1]
	want := []Published{
		{
			URL: "https://site.example", Protocol: "https", Hostname: "site.example", Path: "/",
			Namespace: "site", Application: "web", Origin: originSite, Kind: "pages", Port: 443,
		},
		{
			URL: "https://www.site.example", Protocol: "https", Hostname: "www.site.example", Path: "/",
			Namespace: "site", Application: "web", Origin: originSite, Kind: "pages", Port: 443,
		},
	}
	if got := d.In("site"); !reflect.DeepEqual(got, want) {
		t.Errorf("In(site) is\n%+v\nwant\n%+v", got, want)
	}
	for _, ns := range []string{"", "sit", "sites", "web"} {
		if got := d.In(ns); len(got) != 0 {
			t.Errorf("In(%q) is %+v, want nothing", ns, got)
		}
	}

	// The shape of P6: every path of one hostname, sorted, and which one waits.
	a, b := webPath(), webPath()
	a.Path, a.Waiting = "/docs", true
	r := routeFor("site.example", a)
	r.Paths = append(r.Paths, b)
	got := (&Document{Version: Version, Routes: []Route{r}}).In("site")
	if len(got) != 2 || got[0].URL != "https://site.example" || got[0].Waiting ||
		got[1].URL != "https://site.example/docs" || !got[1].Waiting {
		t.Errorf("In(site) of a hostname with two paths is %+v", got)
	}
}

// A message goes to a terminal, and the record may come from something hostile.
func TestMessagesDoNotCarryWhatCouldChangeATerminal(t *testing.T) {
	d := testDocument()
	d.Routes[1].Hostname = "\x1b[2J" + strings.Repeat("a", 5000)
	err := d.Validate()
	if err == nil {
		t.Fatal("accepted")
	}
	if msg := err.Error(); strings.ContainsRune(msg, 0x1b) || len(msg) > 400 {
		t.Errorf("the message holds the value as it is: %q", msg)
	}
}
