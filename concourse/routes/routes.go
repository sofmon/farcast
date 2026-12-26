// Package routes is the instance's route record: which hostname leads to which
// application, and the budget and the speed that everything public shares
// ([ADR 0026] decision 2).
//
// It is one small JSON document in the ConfigMap farcast-system/farcast-routes.
// `farcast kernel deploy` makes it, empty, and `farcast publish` will be the only
// command that writes a route into it. `farcast run`, `farcast storage deploy`
// and TechnoCore read it, and the parts of Concourse will. They all go through
// this package, so no two of them can read one record differently. It imports
// nothing of FarCast from outside Concourse, so each of them can.
//
// Version 1 opens https on port 443, one application for each hostname, at the
// path /, and the kind pages. The record has a place for more from the start.
// What it does not open yet is refused as *[LaterError], never ignored.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package routes

import (
	"cmp"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/internal/strictjson"
)

// The record's place in the cluster, and the values its fields may hold.
const (
	// Version is the shape of the document. A reader that meets another one
	// refuses the whole document: part of a route record is a guess about what
	// is public.
	Version = 1

	// Namespace, ConfigMapName and Key are where the record lives. It is not
	// part of FatLine's egress policy, because an older FatLine refuses to
	// start on a version of that document it does not know (decision 2).
	Namespace     = "farcast-system"
	ConfigMapName = "farcast-routes"
	Key           = "routes.json"

	// CertificatesConfigMap is the certificate renewer's status record
	// (decision 8). Its content is decided with the renewer, in P3. The name is
	// here because the instance's reader gets the right to both at once.
	CertificatesConfigMap = "farcast-certificates"

	// OriginLabel is the label on an application's Pod that holds its [Origin]
	// (decision 3).
	OriginLabel = "farcast.sofmon.com/origin"

	ProtocolHTTPS = "https"
	PortHTTPS     = 443

	// The kinds are the sets of rules the app's door applies (decisions 5 and
	// 15). Version 1 opens KindPages alone.
	KindPages = "pages"
	KindForm  = "form"
	KindApp   = "app"

	// Where a hostname's traffic is opened (decisions 5 and 14). Version 1
	// opens it in the application's own Pod alone.
	OpenedInPod  = "pod"
	OpenedInHall = "hall"
)

// Limits. A program that was taken over and can write the record must not be
// able to hurt the programs that read it, by its size or by a number that
// overflows when they calculate with it.
const (
	// MaxRoutes and MaxBytes bound one record. MaxRoutes counts the open
	// hostnames and the ones that were open before, together, so that closing
	// one never needs more room than there is.
	MaxRoutes = 64
	MaxBytes  = 256 << 10

	// MaxMonthlyUSDCents is a million dollars a month.
	MaxMonthlyUSDCents = 100_000_000

	// MaxTotalMbps is above what one machine at Google can send, about 7 Gbps
	// (ADR 0026, *What the research found*, 1).
	MaxTotalMbps = 10_000

	// MaxApplicationName is the longest name of an application that can be
	// published. Three objects beside it have longer names made from it, and
	// Kubernetes allows 63 characters (decision 5).
	MaxApplicationName = 50

	// ReservedPrefix begins the names of FarCast's own parts beside an
	// application (decision 3). No application has such a name.
	ReservedPrefix = "farcast-"
)

// Document is the whole record.
type Document struct {
	Version int `json:"version"`

	// Revision goes up at every write of the record, and the first one is 1. It
	// is 0 in the empty record of an instance that never published
	// ([Document.EverPublished]). The entrance and the hall answer TechnoCore with the revision they work with,
	// so `publish` can wait until a change has reached them (decision 14).
	Revision int64 `json:"revision"`

	// Since is the day of the first `publish add`, in UTC, as 2026-12-24, and ""
	// in the empty record. The
	// record outlives the last route, because the bill for a flood comes later:
	// from this day on `kernel confirm` asks for the part of a bill that is for
	// data strangers sent (decision 10).
	Since string `json:"since"`

	Budget Budget `json:"budget"`
	Speed  Speed  `json:"speed"`

	// DoorImage is the image of the app's door, repository@sha256:<64 hex>. It
	// is in the record so that `run` renders the same door from any machine.
	DoorImage string `json:"door_image"`

	// ACMEAccount is the address (URL) of this instance's account at the
	// certificate authority, exactly as the authority gave it. A hostname's CAA
	// record names the same account, and is compared with this.
	ACMEAccount string `json:"acme_account"`

	// Address is the public address (IPv4) that is reserved for the visitors'
	// entrance, and AddressName is its name at the cloud provider. Every
	// published hostname's `A` record leads to it. It costs money until a human
	// gives it back, so any machine must be able to find it.
	Address     string `json:"address"`
	AddressName string `json:"address_name"`

	// EntranceKey is the public key with which the entrance will tell a door how
	// often one internet address has sent a form (decision 15). [EncodeDoorKey]
	// writes it. Every door gets it with its rules, from whichever machine
	// publishes.
	EntranceKey string `json:"entrance_key"`

	// Rekey goes up at every `publish rekey`. The certificate renewer replaces
	// and revokes a certificate that was made under a lower number.
	Rekey int64 `json:"rekey"`

	// Replaced goes up at every `farcast redeploy`. The Pods of all public parts
	// carry it, so they are replaced even when nothing else in them changed. It
	// is here and not in the Pods alone, because `run` has to render the same
	// Pod as `publish`.
	Replaced int64 `json:"replaced"`

	Routes []Route `json:"routes"`

	// Former are the hostnames that were open once and are not now. Their `A`
	// records may still lead to Address. Whoever got it next would receive their
	// visitors, so it is not given back while one does.
	Former []string `json:"former"`
}

// EverPublished reports whether anything was ever public on this instance. The
// record alone does not say so: `farcast kernel deploy` puts an empty one there
// ([EmptyConfigMap]).
func (d *Document) EverPublished() bool { return d.Revision > 0 }

// empty is the record before the first `publish add`. It holds nothing at all,
// so that no value in it can be taken for something the operator chose.
func (d *Document) empty() bool {
	return d.Revision == 0 && d.Since == "" && d.Budget == Budget{} && d.Speed == Speed{} &&
		d.DoorImage == "" && d.ACMEAccount == "" && d.Address == "" && d.AddressName == "" && d.EntranceKey == "" &&
		d.Rekey == 0 && d.Replaced == 0 && len(d.Routes) == 0 && len(d.Former) == 0
}

// Budget is what the traffic of everything public may cost, together
// (decision 10).
type Budget struct {
	// MonthlyUSDCents is the amount for a whole calendar month, in US cents. The
	// instance's cost limit is in dollars.
	MonthlyUSDCents int64 `json:"monthly_usd_cents"`

	// Raised goes up at every `publish budget`, also when the amount stays the
	// same. The kernel reads the record and never writes it, so this is how it
	// learns that the operator asked for a closed site to be opened again.
	Raised int64 `json:"raised"`
}

// Speed is how fast the instance may send to visitors.
type Speed struct {
	// TotalMbps is megabits a second for all visitors of all sites together,
	// not for each of them (decision 10, choice 3).
	TotalMbps int `json:"total_mbps"`
}

// Route is one hostname and what it leads to. Protocol, port and hostname are
// its key.
type Route struct {
	Protocol string `json:"protocol"`
	Port     int    `json:"port"`
	Hostname string `json:"hostname"`
	OpenedIn string `json:"opened_in"`

	// CarriedPaths remembers that this hostname once led to more than one
	// application. A page of another application may still be open in a
	// visitor's browser, so a form or a login is refused there for good
	// (decisions 14 and 15).
	CarriedPaths bool `json:"carried_paths"`

	Paths []Path `json:"paths"`
}

// Path is one path of a hostname and the application it leads to.
type Path struct {
	Path        string `json:"path"`
	Namespace   string `json:"namespace"`
	Application string `json:"application"`

	// Origin is the [Origin] of the deployment the operator published.
	// Different code under the same name has another one, and gets no visitors
	// (decision 3).
	Origin string `json:"origin"`

	// DoorKey is the public key of this application's door, as [EncodeDoorKey]
	// writes it.
	DoorKey string `json:"door_key"`

	Kind string `json:"kind"`

	// Waiting is a path that is recorded and not open yet (decision 14).
	Waiting bool `json:"waiting"`

	// Form is there for the kind form alone.
	Form *Form `json:"form,omitempty"`
}

// Form is the one short form that visitors may send (decision 15).
type Form struct {
	// Addresses are the paths the form is sent to.
	Addresses []string `json:"addresses"`
	Open      bool     `json:"open"`

	// Daily is how many forms one visitor's internet address may send in a day.
	Daily int `json:"daily"`
}

// Published is one path that is open, or waiting to be, as the commands show
// it.
type Published struct {
	URL         string
	Protocol    string
	Hostname    string
	Path        string
	Namespace   string
	Application string
	Origin      string
	Kind        string
	Port        int
	Waiting     bool
}

// VersionError is a record in a version this program does not know. Nothing
// else in such a record was read.
type VersionError struct{ Found int }

func (e *VersionError) Error() string {
	return fmt.Sprintf("the route record is written in version %d, and this program knows version %d only. "+
		"Use the farcast that wrote it, or a newer one", e.Found, Version)
}

// LaterError is a value that the record has a place for and this version does
// not open. What names it, for example `the kind "form"`.
type LaterError struct {
	What string

	// Form says that What is a form. `storage deploy` refuses a record with a
	// form for a reason of its own (decision 15). A form is named before
	// anything else, so false means that the record holds none.
	Form bool
}

func (e *LaterError) Error() string {
	return e.What + " is for a later version of farcast. " +
		"This one opens https on port 443 only, with one application for each hostname, at the path /, and for public pages"
}

// Validate says whether d is a record that this version can write and act on.
//
// A record without a route may have the shared values empty, because `publish
// rm` of the last route leaves the record behind. What it does hold must still
// be right, and it always says its revision and since when. The empty record of
// an instance that never published holds nothing else either.
func (d *Document) Validate() error {
	if d.Version != Version {
		return &VersionError{Found: d.Version}
	}
	if len(d.Routes) > MaxRoutes {
		return invalid("it has %d routes, and at most %d are allowed", len(d.Routes), MaxRoutes)
	}
	// What is for later comes first. A route of the future can look wrong to
	// this version for more than one reason, a tcp route without a hostname for
	// example, and "later" is the reason that tells the operator what to do.
	if err := d.later(); err != nil {
		return err
	}
	if err := d.validShared(); err != nil {
		return err
	}

	type application struct{ namespace, name string }
	hostnames := map[string]bool{}
	applications := map[application]Path{}
	origins := map[string]string{}
	doors := map[string]application{}
	for _, r := range d.Routes {
		if err := r.valid(); err != nil {
			return err
		}
		if hostnames[r.Hostname] {
			return invalid("the hostname %s is in two routes, so it is not clear where its visitors go", show(r.Hostname))
		}
		hostnames[r.Hostname] = true

		for _, p := range r.Paths {
			if err := p.valid(); err != nil {
				return invalid("the route for %s: %w", show(r.Hostname), err)
			}
			// One application has one Pod, so it has one origin and one door
			// however many hostnames lead to it. Two answers would mean that one
			// of them belongs to something else.
			app := application{p.Namespace, p.Application}
			first, again := applications[app]
			switch {
			case !again:
				applications[app] = p
			case first.DoorKey != p.DoorKey:
				return invalid("the application %s/%s has two different door keys", p.Namespace, p.Application)
			}
			// A namespace belongs to one repository, and `run` refuses every
			// other one there. With two origins it would refuse both.
			if o, known := origins[p.Namespace]; known && o != p.Origin {
				return invalid("the namespace %s has two different origins, and it belongs to one repository", p.Namespace)
			}
			origins[p.Namespace] = p.Origin
			// The entrance and the hall know a door by its key.
			if other, known := doors[p.DoorKey]; known && other != app {
				return invalid("the applications %s/%s and %s/%s have the same door key", other.namespace, other.name, p.Namespace, p.Application)
			}
			doors[p.DoorKey] = app
		}
	}
	return d.validFormer(hostnames)
}

// validFormer checks the hostnames that were open before. open are the ones that
// are open now.
func (d *Document) validFormer(open map[string]bool) error {
	if n := len(d.Routes) + len(d.Former); n > MaxRoutes {
		return invalid("%d hostnames are open or were open before, and at most %d are allowed", n, MaxRoutes)
	}
	seen := map[string]bool{}
	for _, h := range d.Former {
		if err := CheckHostname(h); err != nil {
			return invalid("%w", err)
		}
		switch {
		case open[h]:
			return invalid("the hostname %s is open, and also in the list of those that are not any more", show(h))
		case seen[h]:
			return invalid("the hostname %s is twice in the list of those that are not open any more", show(h))
		}
		seen[h] = true
	}
	return nil
}

// later returns the first value that this version does not open, or nil.
//
// A form comes before everything else, wherever it is: `storage deploy` refuses
// while the record holds one, and must be able to say so (decision 15).
func (d *Document) later() error {
	for _, r := range d.Routes {
		for _, p := range r.Paths {
			if p.Kind == KindForm || p.Form != nil {
				return inRoute(r, &LaterError{What: `the kind "form"`, Form: true})
			}
		}
	}
	for _, r := range d.Routes {
		switch {
		case r.Protocol != "" && r.Protocol != ProtocolHTTPS:
			return laterIn(r, "the protocol "+show(r.Protocol))
		case validPort(r.Port) && r.Port != PortHTTPS:
			return laterIn(r, "the port "+strconv.Itoa(r.Port))
		case r.OpenedIn == OpenedInHall:
			return laterIn(r, "a hostname that is opened in the hall")
		case r.CarriedPaths:
			return laterIn(r, "a hostname that has carried paths")
		case len(r.Paths) > 1:
			return laterIn(r, "a hostname with more than one path")
		}
		for _, p := range r.Paths {
			switch {
			case strings.HasPrefix(p.Path, "/") && p.Path != "/":
				return laterIn(r, "the path "+show(p.Path))
			case p.Kind == KindApp:
				return laterIn(r, `the kind "app"`)
			case p.Waiting:
				return laterIn(r, "a path that is waiting to be opened")
			}
		}
	}
	return nil
}

func laterIn(r Route, what string) error { return inRoute(r, &LaterError{What: what}) }

func inRoute(r Route, later *LaterError) error {
	return fmt.Errorf("the route record cannot be used here. In the route for %s, %w", show(r.Hostname), later)
}

// validShared checks what all routes share.
func (d *Document) validShared() error {
	if d.empty() {
		return nil
	}
	if d.Revision < 1 {
		return invalid("its revision is %d, and the first one that holds anything is 1", d.Revision)
	}
	if day, err := time.Parse(time.DateOnly, d.Since); err != nil || day.Format(time.DateOnly) != d.Since {
		return invalid("%s is not the day since when something was public. It is written like 2026-12-24", show(d.Since))
	}
	switch b := d.Budget; {
	case b.MonthlyUSDCents < 0 || b.MonthlyUSDCents > MaxMonthlyUSDCents:
		return invalid("the monthly budget of %d US cents is not between 0 and %d", b.MonthlyUSDCents, MaxMonthlyUSDCents)
	case b.Raised < 0:
		return invalid("the number that every change of the budget raises is below zero")
	case d.Speed.TotalMbps < 0 || d.Speed.TotalMbps > MaxTotalMbps:
		return invalid("the speed of %d megabits a second is not between 0 and %d", d.Speed.TotalMbps, MaxTotalMbps)
	}
	if d.DoorImage != "" {
		if err := CheckImage(d.DoorImage); err != nil {
			return invalid("the image of the app's door: %w", err)
		}
	}
	if d.ACMEAccount != "" {
		if err := validAccount(d.ACMEAccount); err != nil {
			return invalid("%w", err)
		}
	}
	if (d.Address == "") != (d.AddressName == "") {
		return invalid("it has only one of the public address and the address's name at the cloud provider")
	}
	if d.Address != "" {
		if err := CheckAddress(d.Address, d.AddressName); err != nil {
			return invalid("%w", err)
		}
	}
	if d.EntranceKey != "" {
		if _, err := ParseDoorKey(d.EntranceKey); err != nil {
			return invalid("the public key of the visitors' entrance is not one that farcast wrote")
		}
	}
	if d.Rekey < 0 || d.Replaced < 0 {
		return invalid("a number that only goes up is below zero")
	}
	if len(d.Routes) == 0 {
		return nil
	}
	switch {
	case d.Budget.MonthlyUSDCents == 0:
		return invalid("it has a route and no monthly budget. Nothing is public without one")
	case d.Speed.TotalMbps == 0:
		return invalid("it has a route and no speed limit. Nothing is public without one")
	case d.DoorImage == "":
		return invalid("it has a route and does not name the image of the app's door")
	case d.ACMEAccount == "":
		return invalid("it has a route and does not name the account at the certificate authority")
	case d.Address == "":
		return invalid("it has a route and does not name the public address that visitors come to")
	case d.EntranceKey == "":
		return invalid("it has a route and does not hold the public key of the visitors' entrance")
	}
	return nil
}

// valid checks a route's own values. Its paths are checked by [Path.valid].
// What is only for later was refused before.
func (r Route) valid() error {
	if err := CheckHostname(r.Hostname); err != nil {
		return invalid("%w", err)
	}
	switch {
	case r.Protocol != ProtocolHTTPS:
		return invalid("the route for %s has the protocol %s, and it must be %q", show(r.Hostname), show(r.Protocol), ProtocolHTTPS)
	case r.Port != PortHTTPS:
		return invalid("the route for %s has the port %d, and it must be %d", show(r.Hostname), r.Port, PortHTTPS)
	case r.OpenedIn != OpenedInPod:
		return invalid("the route for %s is opened in %s, and it must be %q", show(r.Hostname), show(r.OpenedIn), OpenedInPod)
	case len(r.Paths) == 0:
		return invalid("the route for %s leads to no application", show(r.Hostname))
	}
	return nil
}

func (p Path) valid() error {
	switch {
	case p.Path != "/":
		return fmt.Errorf("%s is not a path. A path begins with /", show(p.Path))
	case !validLabel(p.Namespace):
		return fmt.Errorf("%s is not the name of a namespace", show(p.Namespace))
	case p.Namespace == Namespace || strings.HasPrefix(p.Namespace, "kube-"):
		// FarCast's own parts and Kubernetes' own are never public, whoever
		// wrote the record.
		return fmt.Errorf("the namespace %s holds parts of the system, and nothing in it can be public", show(p.Namespace))
	case !validLabel(p.Application):
		return fmt.Errorf("%s is not the name of an application", show(p.Application))
	case strings.HasPrefix(p.Application, ReservedPrefix):
		return fmt.Errorf("the application name %s begins with %q, which only FarCast's own parts have", show(p.Application), ReservedPrefix)
	case len(p.Application) > MaxApplicationName:
		return fmt.Errorf("the application name %s has %d characters. One with more than %d cannot be public", show(p.Application), len(p.Application), MaxApplicationName)
	case !ValidOrigin(p.Origin):
		return fmt.Errorf("the origin %s of the application %s/%s is not one that farcast wrote", show(p.Origin), p.Namespace, p.Application)
	case p.Kind != KindPages:
		return fmt.Errorf("the application %s/%s has the unknown kind %s", p.Namespace, p.Application, show(p.Kind))
	}
	if _, err := ParseDoorKey(p.DoorKey); err != nil {
		return fmt.Errorf("the application %s/%s: %w", p.Namespace, p.Application, err)
	}
	return nil
}

// Marshal writes the record. It refuses one that [Parse] would refuse, so
// nothing can store a record that closes every site.
//
// Hostnames are in order, so a record that did not change has the same bytes.
func (d *Document) Marshal() ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	out := *d
	// Never null, which Parse refuses.
	out.Routes = append([]Route{}, d.Routes...)
	for i := range out.Routes {
		out.Routes[i].Paths = slices.Clone(out.Routes[i].Paths)
	}
	sortRoutes(out.Routes)
	out.Former = append([]string{}, d.Former...)
	slices.Sort(out.Former)

	return strictjson.Encode(out, form)
}

func sortRoutes(rs []Route) {
	slices.SortFunc(rs, func(a, b Route) int {
		return cmp.Or(cmp.Compare(a.Hostname, b.Hostname), cmp.Compare(a.Protocol, b.Protocol), cmp.Compare(a.Port, b.Port))
	})
	for _, r := range rs {
		slices.SortFunc(r.Paths, func(a, b Path) int { return cmp.Compare(a.Path, b.Path) })
	}
}

// In is every path that leads into a namespace, by hostname and then by path.
func (d *Document) In(namespace string) []Published {
	var out []Published
	for _, r := range d.Routes {
		for _, p := range r.Paths {
			if p.Namespace != namespace {
				continue
			}
			out = append(out, Published{
				URL:         Target{Protocol: r.Protocol, Port: r.Port, Hostname: r.Hostname, Path: p.Path}.URL(),
				Protocol:    r.Protocol,
				Hostname:    r.Hostname,
				Path:        p.Path,
				Namespace:   p.Namespace,
				Application: p.Application,
				Origin:      p.Origin,
				Kind:        p.Kind,
				Port:        r.Port,
				Waiting:     p.Waiting,
			})
		}
	}
	slices.SortFunc(out, func(a, b Published) int {
		return cmp.Or(cmp.Compare(a.Hostname, b.Hostname), cmp.Compare(a.Path, b.Path),
			cmp.Compare(a.Protocol, b.Protocol), cmp.Compare(a.Port, b.Port))
	})
	return out
}

// CheckImage accepts repository@sha256:<64 hex> alone. Under a tag, whoever can
// push to the registry would choose what stands in front of an application.
func CheckImage(s string) error {
	repository, digest, ok := strings.Cut(s, "@sha256:")
	if !ok || len(digest) != 64 || !only(digest, "0123456789abcdef") {
		return fmt.Errorf("%s does not end in @sha256: and the 64 characters of a digest", show(s))
	}
	if !validRepository(repository) {
		return fmt.Errorf("%s does not name a repository, or has a tag beside its digest", show(s))
	}
	return nil
}

// validRepository reports whether s is a registry, with its port if it has one,
// and at least one name behind it. There is no tag: one image has one spelling.
func validRepository(s string) bool {
	parts := strings.Split(s, "/")
	host, port, hasPort := strings.Cut(parts[0], ":")
	if n, err := strconv.Atoi(port); hasPort && (err != nil || !validPort(n) || strconv.Itoa(n) != port) {
		return false
	}
	parts[0] = host
	for _, p := range parts {
		if p == "" || !only(p, "abcdefghijklmnopqrstuvwxyz0123456789.-_") ||
			strings.ContainsAny(p[:1]+p[len(p)-1:], ".-_") {
			return false
		}
	}
	return len(parts) > 1
}

// validAccount checks the address of the account at the certificate authority.
// It is kept as the authority gave it, because it is compared byte for byte
// with the one in a CAA record. The characters refused here cannot stand in
// that record.
//
// It must be at an authority that this version knows. The renewer sends its
// requests where the account is.
func validAccount(s string) error {
	u, err := url.Parse(s)
	switch {
	case err != nil, u.Scheme != "https", u.Hostname() == "", u.User != nil, strings.Contains(s, "#"),
		strings.Trim(u.Path, "/") == "", !printable(s), strings.ContainsAny(s, `";\`):
		return fmt.Errorf("the account at the certificate authority, %s, is not the https address of an account", show(s))
	}
	_, err = authority.ByAccount(s)
	return err
}

// CheckAddress checks the public address and its name. Both go into the text
// that the operator pastes into Cloud Shell, and the name has the form that
// Google gives such names.
func CheckAddress(address, name string) error {
	if ip, err := netip.ParseAddr(address); err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return fmt.Errorf("%s is not a public IPv4 address", show(address))
	}
	if !validLabel(name) || name[0] < 'a' {
		return fmt.Errorf("%s is not the name of an address at the cloud provider", show(name))
	}
	return nil
}

func validPort(n int) bool { return n >= 1 && n <= 65535 }

// validLabel reports whether s is a DNS label, which the names of namespaces
// and applications are.
func validLabel(s string) bool {
	return len(s) >= 1 && len(s) <= 63 && only(s, "abcdefghijklmnopqrstuvwxyz0123456789-") &&
		s[0] != '-' && s[len(s)-1] != '-'
}

// only reports whether every character of s is among the allowed ones: Trim
// stops at the first that is not, from both ends.
func only(s, allowed string) bool { return strings.Trim(s, allowed) == "" }

// printable reports whether s is printable ASCII without a space.
func printable(s string) bool {
	for i := range len(s) {
		if s[i] <= 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}
