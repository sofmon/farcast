package renewer

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/order/ordertest"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/concourse/sitecert"
	"github.com/sofmon/farcast/concourse/sitecert/sitecerttest"
	"github.com/sofmon/farcast/planck/translate"
	"github.com/sofmon/farcast/technocore/kube"
)

const (
	site   = "site.example"
	second = "www.site.example"
	shop   = "shop.example"
)

// cluster is the two kinds of objects, with their versions.
type cluster struct {
	mu      *sync.Mutex
	secrets map[string]*kube.Secret
	status  *kube.ConfigMap
	next    int

	// fails is asked before each call and can refuse it.
	fails  func(verb, kind, name string) error
	takes  time.Duration // for each write, unless its caller gives up before
	writes []string
}

func (c *cluster) version() string { c.next++; return strconv.Itoa(c.next) }

// call is the beginning of each call. The caller unlocks.
func (c *cluster) call(verb, kind, name string) error {
	c.mu.Lock()
	if c.fails != nil {
		if err := c.fails(verb, kind, name); err != nil {
			return err
		}
	}
	if verb == "patch" {
		c.writes = append(c.writes, kind+" "+name)
	}
	return nil
}

// apiError has text from the server in it, which nobody may see.
func apiError(code int) error {
	return &kube.APIError{Status: kube.Status{Code: code, Message: ordertest.Marker}}
}

func (c *cluster) GetSecret(_ context.Context, namespace, name string) (*kube.Secret, error) {
	defer c.mu.Unlock()
	if err := c.call("get", "secret", name); err != nil {
		return nil, err
	}
	s := c.secrets[namespace+"/"+name]
	if s == nil {
		return nil, apiError(404)
	}
	return &kube.Secret{Metadata: s.Metadata, Data: maps.Clone(s.Data)}, nil
}

// wait is how long a write takes.
func (c *cluster) wait(ctx context.Context) error {
	c.mu.Lock()
	takes := c.takes
	c.mu.Unlock()
	select {
	case <-time.After(takes):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *cluster) PatchSecret(ctx context.Context, namespace, name, version string, change map[string][]byte) (string, error) {
	if err := c.wait(ctx); err != nil {
		return "", err
	}
	defer c.mu.Unlock()
	if err := c.call("patch", "secret", name); err != nil {
		return "", err
	}
	s := c.secrets[namespace+"/"+name]
	switch {
	case s == nil:
		return "", apiError(404)
	case s.Metadata.ResourceVersion != version:
		return "", apiError(409)
	}
	if s.Data == nil {
		s.Data = map[string][]byte{}
	}
	for key, value := range change {
		if value == nil {
			delete(s.Data, key)
		} else {
			s.Data[key] = bytes.Clone(value)
		}
	}
	s.Metadata.ResourceVersion = c.version()
	return s.Metadata.ResourceVersion, nil
}

func (c *cluster) GetConfigMap(_ context.Context, namespace, name string) (*kube.ConfigMap, error) {
	defer c.mu.Unlock()
	if err := c.call("get", "configmap", name); err != nil {
		return nil, err
	}
	if c.status == nil || namespace != routes.Namespace || name != routes.CertificatesConfigMap {
		return nil, apiError(404)
	}
	return &kube.ConfigMap{Metadata: c.status.Metadata, Data: maps.Clone(c.status.Data)}, nil
}

func (c *cluster) PatchConfigMap(ctx context.Context, _, name, version string, change map[string]string) (string, error) {
	if err := c.wait(ctx); err != nil {
		return "", err
	}
	defer c.mu.Unlock()
	if err := c.call("patch", "configmap", name); err != nil {
		return "", err
	}
	if c.status.Metadata.ResourceVersion != version {
		return "", apiError(409)
	}
	maps.Copy(c.status.Data, change)
	c.status.Metadata.ResourceVersion = c.version()
	return c.status.Metadata.ResourceVersion, nil
}

// zone is DNS.
type zone struct {
	mu      *sync.Mutex
	account map[string]string // by hostname
	silent  map[string]bool
	noCAA   bool
	noTXT   bool
	asked   int
}

func (z *zone) CAA(_ context.Context, hostname string) (dnsrecords.Found, error) {
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.silent[hostname] {
		return dnsrecords.Found{}, dnsrecords.ErrNoAnswer
	}
	z.asked++
	if z.account[hostname] == "" || z.noCAA {
		return dnsrecords.Found{}, nil
	}
	return dnsrecords.Found{At: hostname, Records: []dnsrecords.CAA{{Tag: "issue", Value: dnsrecords.Value("pki.goog", z.account[hostname])}}}, nil
}

func (z *zone) TXT(_ context.Context, name string) ([]string, error) {
	z.mu.Lock()
	defer z.mu.Unlock()
	hostname := strings.TrimPrefix(name, "_validation-persist.")
	if z.silent[hostname] {
		return nil, dnsrecords.ErrNoAnswer
	}
	if z.account[hostname] == "" || z.noTXT {
		return nil, nil
	}
	return []string{dnsrecords.Value("pki.goog", z.account[hostname])}, nil
}

type world struct {
	*testing.T

	// mu is held by the test while it changes something, and let go while time
	// passes.
	mu sync.Mutex

	google    authority.Authority
	authority *ordertest.Authority
	network   *ordertest.Network
	way       order.Way
	cluster   *cluster
	dns       *zone
	record    *routes.Document
	account   order.Account
	log       *notes
	renewer   *Renewer
	stop      context.CancelFunc
	ended     chan struct{} // closed when the process is gone
}

func (w *world) newAccount() order.Account {
	w.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		w.Fatal(err)
	}
	return order.Account{Address: w.authority.Account(&key.PublicKey), Key: key}
}

// in runs a test in a bubble where nothing takes any time. One hostname leads
// to the application web, its records are right, and the renewer is about to
// look for the first time.
func in(t *testing.T, f func(*world)) {
	t.Helper()
	at(t, authority.Google, f)
}

func at(t *testing.T, name string, f func(*world)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		google, err := authority.ByName(name)
		if err != nil {
			t.Fatal(err)
		}
		w := &world{T: t, google: google, authority: ordertest.New(google.Host), log: &notes{}}
		w.way, w.network = w.authority.Serve(t)
		w.account = w.newAccount()
		w.mu.Lock()
		defer w.mu.Unlock()
		w.authority.Shared = &w.mu
		w.dns = &zone{mu: &w.mu, account: map[string]string{}, silent: map[string]bool{}}
		w.authority.Allows = func(hostname, account string) bool { return w.dns.account[hostname] == account }
		w.record = &routes.Document{Version: routes.Version, Revision: 1, ACMEAccount: w.account.Address}
		empty, err := (&certstatus.Document{Version: certstatus.Version}).Marshal()
		if err != nil {
			t.Fatal(err)
		}
		w.cluster = &cluster{mu: &w.mu, secrets: map[string]*kube.Secret{}}
		w.cluster.status = &kube.ConfigMap{Data: map[string]string{certstatus.Key: string(empty)}}
		w.cluster.status.Metadata.ResourceVersion = w.cluster.version()
		w.publish(site, "web")
		w.start()
		f(w)
		w.stop()
		w.after(2 * lastWords) // an order may be under way

		// Whatever happened, the log and the records are clean.
		said := w.log.String() + w.cluster.status.Data[certstatus.Key]
		if strings.Contains(said, ordertest.Marker) {
			t.Errorf("text from outside is in what the renewer writes:\n%s", said)
		}
		for _, h := range []string{site, "pki.goog", "PRIVATE"} {
			if strings.Contains(w.log.String(), h) {
				t.Errorf("the log says %q:\n%s", h, w.log)
			}
		}
	})
}

// publish opens a hostname that leads to an application.
func (w *world) publish(hostname, app string) {
	w.Helper()
	w.record.Revision++
	w.record.Routes = append(w.record.Routes, routes.Route{
		Protocol: "https", Port: 443, Hostname: hostname, OpenedIn: "app",
		Paths: []routes.Path{{Path: "/", Namespace: "farcast-shop", Application: app, Kind: "pages"}},
	})
	w.dns.account[hostname] = w.account.Address
	names, err := translate.NamesOfPublished(app)
	if err != nil {
		w.Fatal(err)
	}
	at := "farcast-shop/" + names.CertificateSecret
	if w.cluster.secrets[at] == nil {
		s := &kube.Secret{}
		s.Metadata.ResourceVersion = w.cluster.version()
		w.cluster.secrets[at] = s
	}
}

func (w *world) unpublish(hostname string) {
	w.record.Revision++
	w.record.Routes = slices.DeleteFunc(w.record.Routes, func(r routes.Route) bool { return r.Hostname == hostname })
}

func (w *world) rekey() { w.record.Rekey++; w.record.Revision++ }

// many publishes this many more hostnames, of seven applications.
func (w *world) many(n int) {
	for i := range n {
		w.publish("h"+strconv.Itoa(i)+".example", "app"+strconv.Itoa(i%7))
	}
}

func (w *world) secret(app string) *kube.Secret {
	return w.cluster.secrets["farcast-shop/farcast-certificate-"+app]
}

// notes is a log. A process that ends still writes while the next one begins.
type notes struct {
	mu  sync.Mutex
	raw bytes.Buffer
}

func (n *notes) Write(line []byte) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.raw.Write(line)
}

func (n *notes) String() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.raw.String()
}

func (n *notes) Len() int { return len(n.String()) }

// start is a new process.
func (w *world) start() {
	if w.stop != nil {
		w.stop()
		w.after(0)
	}
	w.renewer = &Renewer{
		Record: func() (*routes.Document, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.record == nil {
				return nil, errors.New(ordertest.Marker)
			}
			d := *w.record
			d.Routes = slices.Clone(w.record.Routes)
			return &d, nil
		},
		Account: func() (order.Account, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.account.Key == nil {
				return order.Account{}, errors.New(ordertest.Marker)
			}
			return w.account, nil
		},
		DNS: w.dns, Cluster: w.cluster, Roots: w.authority.Roots,
		Connect: func(a authority.Authority, account order.Account) Authority {
			if a.Name != w.google.Name {
				w.Errorf("it talks to %s", a.Name)
			}
			return order.New(a, account.Address, account.Key, w.way)
		},
		Log: slog.New(slog.NewTextHandler(w.log, nil)),
	}
	ctx, stop := context.WithCancel(w.Context())
	ended, renewer := make(chan struct{}), w.renewer
	w.stop, w.ended = stop, ended
	go func() { defer close(ended); renewer.Run(ctx) }()
}

// after lets time pass.
func (w *world) after(d time.Duration) {
	w.mu.Unlock()
	time.Sleep(d)
	synctest.Wait()
	w.mu.Lock()
}

func (w *world) status() *certstatus.Document {
	w.Helper()
	d, err := certstatus.Parse([]byte(w.cluster.status.Data[certstatus.Key]))
	if err != nil {
		w.Fatal(err)
	}
	return d
}

func (w *world) of(hostname string) certstatus.Hostname {
	w.Helper()
	h, ok := w.status().Of(hostname)
	if !ok {
		w.Fatalf("the status says nothing about %s", hostname)
	}
	return h
}

// is checks the state of a hostname.
func (w *world) is(hostname string, state certstatus.State, problem certstatus.Problem) certstatus.Hostname {
	w.Helper()
	h := w.of(hostname)
	if h.State != state || h.Problem != problem {
		w.Errorf("%s is %s %q, want %s %q", hostname, h.State, h.Problem, state, problem)
	}
	return h
}

// leaf is the certificate that a door would use now, or nil.
func (w *world) leaf(hostname, app string) *x509.Certificate {
	w.Helper()
	names := sitecert.FilesOf(hostname)
	data := w.secret(app).Data
	if data[names.Certificate] == nil && data[names.Key] == nil {
		return nil
	}
	pair, err := sitecert.Parse(hostname, data[names.Certificate], data[names.Key])
	if err != nil {
		w.Fatal(err)
	}
	if !sitecert.Good(pair, time.Now()) {
		return nil
	}
	return pair.Leaf
}

func (w *world) orders(want int) {
	w.Helper()
	if got := w.authority.Orders(); got != want {
		w.Errorf("there were %d orders, want %d", got, want)
	}
}

func (w *world) revoked(want ...bool) {
	w.Helper()
	var got []bool
	for _, i := range w.authority.Issued() {
		got = append(got, i.Revoked)
	}
	if !slices.Equal(got, want) {
		w.Errorf("revoked are %v, want %v", got, want)
	}
}

// moment is a little after the renewer has looked. It looks at every full
// minute after its start, and places its first order at the end of settle.
const moment = time.Second

func TestTheFirstCertificate(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Lasts = 9 * time.Hour // and not 90 days, so that the test is quick
		w.after(moment)
		h := w.is(site, certstatus.Settling, "")
		if h.CAA != dnsrecords.Right || h.TXT != dnsrecords.Right || time.Until(h.Next.Time).Round(time.Minute) != settle {
			t.Errorf("it is %+v", h)
		}
		w.after(4 * time.Minute)
		w.orders(0) // the authority may still see the old records

		w.after(2 * time.Minute)
		w.orders(1)
		h = w.is(site, certstatus.Good, "")
		leaf := w.leaf(site, "web")
		if leaf == nil || h.Serial != leaf.SerialNumber.Text(16) || !h.Ends.Equal(leaf.NotAfter) || !h.Begins.Equal(leaf.NotBefore) || h.Orders != 1 {
			t.Errorf("the status is %+v", h)
		}
		if h.Renew.Sub(h.Begins.Time) != 6*time.Hour {
			t.Errorf("it renews after %v", h.Renew.Sub(h.Begins.Time))
		}

		// And then nothing, for two thirds of its life.
		w.after(6*time.Hour - 80*time.Minute)
		w.orders(1)
		if d := w.status(); time.Since(d.Looked.Time) > quiet+every || d.Revision != w.record.Revision || len(d.Orders) != 0 {
			t.Errorf("the status is %+v", d)
		}
		w.after(20 * time.Minute)
		w.orders(2)
		if next := w.leaf(site, "web"); next == nil || next.Equal(leaf) || next.PublicKey.(*ecdsa.PublicKey).Equal(leaf.PublicKey) {
			t.Error("the second certificate has the key of the first one, or is not there")
		}
		w.is(site, certstatus.Good, "")
		w.revoked(false, false) // an ordinary renewal revokes nothing
	})
}

// Everything that was needed for the first certificate is in the cluster. A new
// process goes on where the last one stopped, at every moment.
func TestStoppedAtAnyMoment(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Steps = 5
		for range 100 {
			w.start()
			w.after(7 * time.Second)
		}
		w.after(10 * time.Minute)
		if w.leaf(site, "web") == nil {
			t.Error("there is no certificate")
		}
		if w.authority.Orders() > 1 {
			t.Errorf("there were %d orders", w.authority.Orders())
		}
	})
}

func TestNoOrderWithoutTheRecords(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*world){
		"none":            func(w *world) { delete(w.dns.account, site) },
		"another account": func(w *world) { w.dns.account[site] = w.account.Address + "9" },
		"no answer":       func(w *world) { w.dns.silent[site] = true },
		"no CAA":          func(w *world) { w.dns.noCAA = true },
		"no TXT":          func(w *world) { w.dns.noTXT = true },
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				change(w)
				w.after(24 * time.Hour)
				w.orders(0)
				w.is(site, certstatus.WaitingForDNS, "")
				w.dns.account[site] = w.account.Address
				w.dns.silent[site], w.dns.noCAA, w.dns.noTXT = false, false, false
				w.after(settle + 2*every)
				w.orders(1)
				w.is(site, certstatus.Good, "")
			})
		})
	}
}

// The records go away while other hostnames are being served. The order is not
// placed although they were right when the look began.
func TestTheRecordsAreAskedAgain(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.publish(shop, "web")
		w.authority.Steps = 60 // the first order takes two minutes
		w.after(settle + moment)
		w.dns.account[shop] = ""
		w.after(10 * time.Minute)
		w.orders(1)
		w.is(site, certstatus.Good, "")
		w.is(shop, certstatus.WaitingForDNS, "")
	})
}

func TestARefusalIsTriedLessAndLess(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Allows = func(string, string) bool { return false }
		w.after(settle + moment)
		w.orders(1)
		h := w.is(site, certstatus.WaitingToRetry, certstatus.Refused)
		if h.Failures != 1 || time.Until(h.Next.Time).Round(every) != 10*time.Minute {
			t.Errorf("after the first failure: %+v", h)
		}
		for i, pause := range []time.Duration{10 * time.Minute, time.Hour, 3 * time.Hour, 8 * time.Hour} {
			w.after(pause - every)
			w.orders(i + 1)
			w.after(every)
			w.orders(i + 2)
		}
		// It goes on once a day.
		w.after(23 * time.Hour)
		w.orders(5)
		w.after(time.Hour)
		w.orders(6)
		w.is(site, certstatus.WaitingToRetry, certstatus.Refused)

		// Whoever changes the route record wants it to try now.
		w.record.Revision++
		w.after(2 * every)
		w.orders(7)

		// And so does whoever changes DNS.
		w.dns.account[site] = ""
		w.after(2 * every)
		w.is(site, certstatus.WaitingForDNS, certstatus.Refused)
		w.dns.account[site] = w.account.Address
		w.authority.Allows = nil
		w.after(settle + 2*every)
		w.orders(8)
		if h := w.is(site, certstatus.Good, ""); h.Failures != 0 {
			t.Errorf("the failures are still counted: %+v", h)
		}
	})
}

// What DNS shows is in the status also while there is nothing to do, so that a
// record that is gone is seen before the next renewal.
func TestDNSIsLookedAtInQuietTimes(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle + 2*every)
		before := w.dns.asked
		w.after(10 * time.Hour)
		if n := w.dns.asked - before; n < 55 || n > 65 {
			t.Errorf("in ten hours it asked %d times", n)
		}
		if n := slices.Sorted(slices.Values(w.cluster.writes)); slices.Index(n, "secret farcast-certificate-web") != len(n)-1 {
			t.Errorf("the Secret was not written once: %v", n)
		}
		w.dns.noCAA = true
		w.after(quiet + every)
		if h := w.is(site, certstatus.Good, ""); h.CAA != dnsrecords.Missing || h.TXT != dnsrecords.Right {
			t.Errorf("the status says %q and %q", h.CAA, h.TXT)
		}
		// Somebody has just published something else and looks at the result.
		w.dns.noCAA = false
		w.record.Revision++
		w.after(every)
		if h := w.of(site); h.CAA != dnsrecords.Right {
			t.Errorf("a minute after a change of the route record it says %q", h.CAA)
		}
		// The records were wrong until now, and something has to be ordered at
		// this moment. The authority may still see the old ones.
		w.dns.noCAA = true
		w.after(quiet + every)
		w.dns.noCAA = false
		w.record.Rekey++
		w.after(every)
		w.is(site, certstatus.Settling, "")
		w.after(settle + every)
		w.orders(2)

		// Silence is not an answer.
		w.dns.silent[site] = true
		w.after(2 * quiet)
		if h := w.of(site); h.CAA != dnsrecords.Right || h.TXT != dnsrecords.Right {
			t.Errorf("after no answer it says %q and %q", h.CAA, h.TXT)
		}
	})
}

// Silence is no news either: it does not end the pause after a failure.
func TestSilenceDoesNotShortenAPause(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Allows = func(string, string) bool { return false }
		w.after(settle + 10*time.Minute + moment)
		w.orders(2)
		w.dns.silent[site] = true
		w.after(3 * every)
		w.is(site, certstatus.WaitingForDNS, certstatus.Refused)
		w.dns.silent[site] = false
		w.after(50 * time.Minute)
		w.orders(2)
		w.after(10 * time.Minute)
		w.orders(3)
	})
}

func TestTheAuthorityWantsToBeLeftAlone(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != "/new-order" {
				return false
			}
			rw.Header().Set("Retry-After", "7200")
			rw.WriteHeader(http.StatusTooManyRequests)
			return true
		}
		w.after(settle + moment)
		if h := w.is(site, certstatus.WaitingToRetry, certstatus.TooMany); time.Until(h.Next.Time).Round(every) != 2*time.Hour {
			t.Errorf("it comes back in %v", time.Until(h.Next.Time))
		}
	})
}

func TestTheAuthorityIsThereAgain(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.network.Down.Store(true)
		w.after(24 * time.Hour)
		h := w.is(site, certstatus.WaitingToRetry, certstatus.NoWay)
		if h.Orders != 0 || h.Failures != 0 || strings.Count(w.log.String(), "cannot be asked for anything") != 1 {
			t.Errorf("a closed way out was counted, or said again and again: %+v\n%s", h, w.log)
		}
		w.network.Down.Store(false)
		w.after(2 * every)
		w.is(site, certstatus.Good, "")
		if n := strings.Count(w.log.String(), "this is over"); n != 1 {
			t.Errorf("the log says %d times that it is over:\n%s", n, w.log)
		}
		w.orders(1)
	})
}

func TestTooManyOrders(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Allows = func(string, string) bool { return false }
		w.after(settle + every + moment)
		// Somebody changes the record all the time.
		for range 60 {
			w.record.Revision++
			w.after(every)
		}
		w.orders(mostADay)
		w.is(site, certstatus.WaitingToRetry, certstatus.Refused)
		if h := w.of(site); h.Orders != mostADay || !h.Next.Equal(h.Next.Truncate(24*time.Hour)) {
			t.Errorf("it is %+v", h)
		}
		// The next day begins in UTC.
		w.after(time.Until(w.of(site).Next.Time) + every)
		w.orders(mostADay + 1)
	})
}

func TestManyHostnames(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.many(63)
		w.after(settle + 2*every)
		w.orders(64)
		// The second time there is no room for all of them. That is no reason to
		// take anything away.
		w.rekey()
		w.after(2 * every)
		w.orders(mostAnHour)
		if h := w.of(site); h.State != certstatus.Good && h.State != certstatus.WaitingForTurn {
			t.Errorf("it is %+v", h)
		}
		for range 13 {
			for _, h := range w.record.Routes {
				if w.leaf(h.Hostname, h.Paths[0].Application) == nil {
					t.Fatalf("%s has no certificate", h.Hostname)
				}
			}
			w.after(5 * every)
		}
		w.orders(128)
		for _, h := range w.status().Hostnames {
			w.is(h.Hostname, certstatus.Good, "")
		}
	})
}

// The one danger of a renewer that crashes, or whose own record is lost: it
// orders again and again until the authority blocks the account.
func TestALostRecordGivesNoNewOrders(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(*world){
		"damaged": func(w *world) { w.cluster.status.Data[certstatus.Key] = "{" },
		"gone":    func(w *world) { delete(w.cluster.status.Data, certstatus.Key) },
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				w.authority.Allows = func(string, string) bool { return false }
				// Not close to midnight in UTC, when a new day begins.
				w.after(time.Until(time.Now().UTC().Truncate(24 * time.Hour).Add(26 * time.Hour)))
				before := w.authority.Orders()
				lose(w)
				w.after(12 * time.Hour)
				if n := w.authority.Orders() - before; n != 1 {
					t.Errorf("there were %d orders on that day after the record was lost", n)
				}
			})
		})
	}
	t.Run("empty beside a certificate", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			w.orders(1)
			empty, _ := (&certstatus.Document{Version: certstatus.Version}).Marshal()
			w.cluster.status.Data[certstatus.Key] = string(empty)
			w.after(quiet + every)
			if h := w.is(site, certstatus.Good, ""); h.Orders != mostADay-1 {
				t.Errorf("today counts as %d orders", h.Orders)
			}
			w.orders(1)
		})
	})
}

func TestItEndsInTheMiddleOfAnOrder(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Steps = 1 << 30 // it never ends by itself
		w.after(settle + 2*every)
		w.is(site, certstatus.Ordering, "")
		w.orders(1)
		w.start() // it gets a minute, and the next one begins at once
		w.after(3 * moment)
		h := w.is(site, certstatus.WaitingToRetry, certstatus.TooSlow)
		if h.Failures != 1 || h.Orders != 1 {
			t.Errorf("it is %+v", h)
		}
		w.after(5 * time.Minute)
		w.orders(1)
	})
}

// A stop is no reason to lose a certificate that the authority is making.
func TestAnOrderIsFinishedAfterAStop(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Steps = 10
		w.after(settle + 5*moment)
		w.is(site, certstatus.Ordering, "")
		w.stop()
		w.after(lastWords)
		w.is(site, certstatus.Good, "")
		if w.leaf(site, "web") == nil {
			t.Error("the certificate is lost")
		}
	})
	// Nor one that arrives in the last moment of that minute. Its write has time
	// of its own.
	var lasts time.Duration
	begin := func(w *world) {
		w.authority.Steps = 60
		w.cluster.takes = lastWrite / 3
		for w.authority.Orders() == 0 {
			w.after(100 * time.Millisecond)
		}
	}
	in(t, func(w *world) {
		begin(w)
		began := time.Now()
		for w.leaf(site, "web") == nil {
			w.after(100 * time.Millisecond)
		}
		lasts = time.Since(began) - w.cluster.takes
		if lasts <= lastWords {
			t.Fatalf("the order takes %v, so the next test shows nothing", lasts)
		}
	})
	in(t, func(w *world) {
		begin(w)
		w.after(lasts - lastWords + 3*time.Second)
		w.stop()
		w.after(lastWords + lastWrite)
		if w.leaf(site, "web") == nil {
			t.Error("the certificate that came just before the end is lost")
		}
		w.is(site, certstatus.Good, "")
	})
	// A cluster that does not answer cannot hold up the end.
	in(t, func(w *world) {
		begin(w)
		w.cluster.takes = time.Hour
		w.stop()
		w.after(lastWords + lastWrite)
		select {
		case <-w.ended:
		default:
			t.Error("the renewer goes on after its last moment")
		}
	})
	// Nothing new is begun after the stop, also when it comes while the renewer
	// still waits for the authority's directory.
	for _, path := range []string{"/new-order", "/revoke"} {
		in(t, func(w *world) {
			if path == "/revoke" {
				w.after(settle + 2*every)
				w.rekey()
				w.after(2 * every)
			}
			var asked, stopped bool
			w.authority.Before = func(_ http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path == path && stopped {
					t.Errorf("a request to %s after the stop", path)
				}
				if r.URL.Path == "/directory" {
					asked = true
					w.mu.Unlock()
					time.Sleep(28 * time.Second)
					w.mu.Lock()
				}
				return false
			}
			for !asked {
				w.after(100 * time.Millisecond)
			}
			w.after(time.Second)
			stopped = true
			w.stop()
			w.after(2 * lastWords)
			if path == "/new-order" {
				w.is(site, certstatus.WaitingForTurn, "")
			}
		})
	}
	// And after an order that was under way comes no other.
	in(t, func(w *world) {
		w.publish(shop, "shop")
		w.authority.Steps = 10
		w.after(settle + 5*moment)
		w.stop()
		w.after(2 * lastWords)
		w.orders(1)
	})
}

func TestTheClusterRefuses(t *testing.T) {
	t.Parallel()
	refuse := func(verb, kind string, code int) func(string, string, string) error {
		return func(v, k, _ string) error {
			if v == verb && k == kind {
				return apiError(code)
			}
			return nil
		}
	}
	t.Run("the renewer's record", func(t *testing.T) {
		for _, verb := range []string{"get", "patch"} {
			for _, code := range []int{403, 404, 409, 500} {
				in(t, func(w *world) {
					w.cluster.fails = refuse(verb, "configmap", code)
					w.after(3 * time.Hour)
					w.orders(0) // what cannot be written down is not done
					if n := strings.Count(w.log.String(), "\n"); n > 3 {
						t.Errorf("the log has %d lines:\n%s", n, w.log)
					}
					w.cluster.fails = nil
					w.after(settle + 3*every)
					w.is(site, certstatus.Good, "")
				})
			}
		}
	})
	t.Run("the renewer's record, just before the order", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle - 2*moment)
			w.is(site, certstatus.Settling, "")
			w.cluster.fails = refuse("patch", "configmap", 500)
			w.after(3 * time.Hour)
			w.orders(0)
		})
	})
	t.Run("the Secret cannot be read", func(t *testing.T) {
		for _, code := range []int{403, 404, 500} {
			in(t, func(w *world) {
				w.publish(shop, "shop")
				w.cluster.fails = func(v, k, name string) error {
					if k == "secret" && strings.HasSuffix(name, "-web") {
						return apiError(code)
					}
					return nil
				}
				w.after(3 * time.Hour)
				w.is(site, certstatus.WaitingToRetry, certstatus.NoWrite)
				w.is(shop, certstatus.Good, "") // one does not hold up another
				w.orders(1)
				if strings.Contains(w.log.String(), "there is more to revoke") {
					t.Errorf("a Secret that cannot be read is no full list:\n%s", w.log)
				}
				if n := strings.Count(w.log.String(), "cannot be read"); n != 1 {
					t.Errorf("the log says it %d times:\n%s", n, w.log)
				}
				w.cluster.fails = nil
				w.after(settle + 3*every)
				w.is(site, certstatus.Good, "")
			})
		}
	})
	t.Run("the certificate cannot be written", func(t *testing.T) {
		in(t, func(w *world) {
			w.cluster.fails = refuse("patch", "secret", 500)
			w.after(3 * time.Hour)
			w.is(site, certstatus.WaitingToRetry, certstatus.NoWrite)
			w.orders(1)
			w.cluster.fails = nil
			w.after(2 * every)
			w.is(site, certstatus.Good, "")
			w.orders(1) // the same one, and not another
		})
		// It is forgotten after that, and never put in the place of a later one.
		in(t, func(w *world) {
			w.authority.Lasts = 9 * time.Hour
			w.cluster.fails = refuse("patch", "secret", 500)
			w.after(settle + 2*every)
			w.cluster.fails = nil
			w.after(7 * time.Hour)
			w.orders(2)
			if n := w.leaf(site, "web").SerialNumber; n.Cmp(w.authority.Issued()[1].Serial) != 0 {
				t.Error("the first certificate came back")
			}
		})
		// Something has changed until it can be written.
		for name, change := range map[string]func(*world){
			"a rekey": func(w *world) { w.record.Rekey++ },
			"another account": func(w *world) {
				w.account = w.newAccount()
				w.record.ACMEAccount, w.dns.account[site] = w.account.Address, w.account.Address
			},
			"another application": func(w *world) { w.unpublish(site); w.publish(site, "other") },
			"its end":             func(w *world) { w.after(10 * time.Hour) },
		} {
			in(t, func(w *world) {
				w.authority.Lasts = 9 * time.Hour
				w.cluster.fails = refuse("patch", "secret", 500)
				w.after(settle + 2*every)
				w.orders(1)
				change(w)
				w.record.Revision++
				w.cluster.fails = nil
				w.after(settle + 3*every)
				w.is(site, certstatus.Good, "")
				w.orders(2)
				if n := len(w.secret("web").Data); name == "another application" && n != 0 {
					t.Errorf("%s: the first application has %d files", name, n)
				}
			})
		}
	})
	t.Run("somebody else writes the Secret", func(t *testing.T) {
		in(t, func(w *world) {
			n := 0
			w.cluster.fails = func(v, k, name string) error {
				if n++; v == "patch" && k == "secret" && n%2 == 0 {
					w.secret("web").Metadata.ResourceVersion = w.cluster.version()
				}
				return nil
			}
			w.after(settle + 5*every)
			w.is(site, certstatus.Good, "")
			w.orders(1)
		})
	})
}

func TestTheRouteRecord(t *testing.T) {
	t.Parallel()
	t.Run("cannot be read", func(t *testing.T) {
		in(t, func(w *world) {
			record := w.record
			w.record = nil
			w.after(time.Hour)
			w.orders(0)
			if len(w.cluster.writes) != 0 {
				t.Errorf("it wrote %v", w.cluster.writes)
			}
			w.record = record
			w.after(settle + 2*every)
			w.is(site, certstatus.Good, "")
		})
	})
	t.Run("is empty", func(t *testing.T) {
		in(t, func(w *world) {
			w.record = &routes.Document{Version: routes.Version}
			w.after(time.Hour)
			w.orders(0)
			if d := w.status(); len(d.Hostnames) != 0 || time.Since(d.Looked.Time) > quiet+every {
				t.Errorf("the status is %+v", d)
			}
		})
	})
	t.Run("names an account whose key is not there", func(t *testing.T) {
		for _, instead := range []func(*world) order.Account{
			func(*world) order.Account { return order.Account{} },
			func(w *world) order.Account { return w.newAccount() },
		} {
			in(t, func(w *world) {
				key := w.account
				w.account = instead(w)
				w.after(time.Hour)
				w.orders(0)
				w.is(site, certstatus.WaitingToRetry, certstatus.NoKey)
				w.account = key
				w.after(2 * every)
				w.is(site, certstatus.Good, "")
			})
		}
	})
	t.Run("closes the hostname during the order", func(t *testing.T) {
		in(t, func(w *world) {
			w.authority.Steps = 10
			w.after(settle + 5*moment)
			w.is(site, certstatus.Ordering, "")
			w.unpublish(site)
			w.after(5 * every)
			if len(w.secret("web").Data) != 0 {
				t.Error("a closed hostname got a certificate")
			}
			w.is(site, certstatus.WasClosed, "")
			if d := w.status(); len(d.Applications) != 0 {
				t.Errorf("the status is %+v", d)
			}
			w.after(24 * time.Hour)
			if d := w.status(); len(d.Hostnames) != 0 {
				t.Errorf("a day later the status is %+v", d)
			}
		})
	})
}

// What comes back must work in a door and in a browser. One that does not is
// never written over one that does.
func TestAnUnusableCertificate(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*x509.Certificate){
		"another hostname":  func(c *x509.Certificate) { c.DNSNames = []string{"evil.example"} },
		"a second hostname": func(c *x509.Certificate) { c.DNSNames = append(c.DNSNames, "evil.example") },
		"over already":      func(c *x509.Certificate) { c.NotAfter = time.Now().Add(-time.Minute) },
		"not yet":           func(c *x509.Certificate) { c.NotBefore = time.Now().Add(time.Hour) },
		"not for a website": func(c *x509.Certificate) { c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth} },
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				w.authority.Lasts = 9 * time.Hour
				w.after(settle + 2*every)
				first := w.leaf(site, "web")
				w.authority.Change = change
				w.after(7 * time.Hour)
				w.is(site, certstatus.WaitingToRetry, certstatus.BadCertificate)
				if now := w.leaf(site, "web"); now == nil || !now.Equal(first) {
					t.Error("the certificate that was still good is gone")
				}
			})
		})
	}
	t.Run("something behind the chain", func(t *testing.T) {
		in(t, func(w *world) {
			certificate, _ := sitecerttest.New(t).Issue(t, site, time.Now(), time.Now().Add(time.Hour))
			w.authority.Tail = certificate
			w.after(settle + 2*every)
			w.is(site, certstatus.WaitingToRetry, certstatus.BadCertificate)
		})
	})
	// Browsers accept nothing from the test side. So its certificates are used
	// although nobody knows their root, and everything else is still checked.
	t.Run("the test side", func(t *testing.T) {
		at(t, authority.GoogleStaging, func(w *world) {
			w.renewer.Roots = x509.NewCertPool()
			w.after(settle + 2*every)
			w.is(site, certstatus.Good, "")
		})
		at(t, authority.GoogleStaging, func(w *world) {
			w.authority.Change = func(c *x509.Certificate) { c.NotAfter = time.Now().Add(-time.Minute) }
			w.after(settle + 2*every)
			w.is(site, certstatus.WaitingToRetry, certstatus.BadCertificate)
		})
	})
	t.Run("a root that no browser knows", func(t *testing.T) {
		in(t, func(w *world) {
			w.renewer.Roots = x509.NewCertPool()
			w.after(settle + 2*every)
			w.is(site, certstatus.WaitingToRetry, certstatus.BadCertificate)
			if len(w.secret("web").Data) != 0 {
				t.Error("it was written")
			}
		})
	})
}

func TestTwoHostnamesOfOneApplication(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle + 2*every)
		first := maps.Clone(w.secret("web").Data)
		w.publish(second, "web")
		w.after(settle + 2*every)
		data := w.secret("web").Data
		if len(data) != 6 || w.leaf(second, "web") == nil {
			t.Errorf("the Secret has %v", slices.Sorted(maps.Keys(data)))
		}
		for key, value := range first {
			if !bytes.Equal(data[key], value) {
				t.Errorf("%s changed", key)
			}
		}

		// The second one is closed again.
		data["somebody.else"] = []byte("x")
		data[strings.Repeat("ab", 16)+".key"] = []byte("of nobody")
		w.unpublish(second)
		w.after(2 * every)
		names := sitecert.FilesOf(second)
		data = w.secret("web").Data
		if data[names.Certificate] != nil || data[names.Key] != nil || data[strings.Repeat("ab", 16)+".key"] != nil {
			t.Errorf("a key of a closed hostname is still there: %v", slices.Sorted(maps.Keys(data)))
		}
		if data["somebody.else"] == nil || w.leaf(site, "web") == nil {
			t.Error("something was taken away that is none of the renewer's business")
		}
		if h := w.of(second); h.State != certstatus.WasClosed || h.Orders != 1 || h.Serial != "" {
			t.Errorf("the status says of the closed hostname: %+v", h)
		}
		// Its certificate is remembered until it ends, and a rekey revokes it.
		w.record.Rekey++
		w.record.Revision++
		w.after(3 * every)
		w.revoked(false, true, false)
		if w.secret("web").Data[names.Note] != nil {
			t.Error("the note is still there although nothing is in it any more")
		}
		w.after(changeOver)
		w.revoked(true, true, false)
	})
}

func TestTheEarlierOnesAreForgottenWhenTheyEnd(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.authority.Lasts = 9 * time.Hour
		w.publish(second, "web")
		w.after(settle + 2*every)
		w.unpublish(second)
		w.after(2 * every)
		note := sitecert.FilesOf(second).Note
		if w.secret("web").Data[note] == nil {
			t.Fatal("the closed hostname's certificate is forgotten")
		}
		w.after(9 * time.Hour)
		if w.secret("web").Data[note] != nil {
			t.Error("it is still there after its end")
		}
		// And the open one has the last certificate in its list, and no more.
		n, ok := readNote(w.secret("web").Data[sitecert.FilesOf(site).Note])
		if !ok || len(n.Earlier) > 1 {
			t.Errorf("the note is %+v", n)
		}
	})
}

func TestRekey(t *testing.T) {
	t.Parallel()
	t.Run("the new one first", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			first := w.leaf(site, "web")
			w.rekey()
			w.after(every + moment)
			if now := w.leaf(site, "web"); now == nil || now.Equal(first) {
				t.Error("there is no new certificate after a minute")
			}
			if h := w.is(site, certstatus.Good, ""); h.ToRevoke != 1 {
				t.Errorf("%d are to be revoked", h.ToRevoke)
			}
			w.after(changeOver - 2*every)
			w.revoked(false, false)
			w.after(3 * every)
			w.revoked(true, false)
			if h := w.is(site, certstatus.Good, ""); h.ToRevoke != 0 {
				t.Errorf("%d are to be revoked", h.ToRevoke)
			}
			w.after(24 * time.Hour)
			w.orders(2)
		})
	})
	t.Run("several certificates from before", func(t *testing.T) {
		in(t, func(w *world) {
			w.authority.Lasts = 30 * time.Hour
			w.after(20 * time.Hour) // one ordinary renewal
			w.orders(2)
			w.rekey()
			w.after(changeOver + 3*every)
			w.revoked(true, true, false)
		})
	})
	t.Run("no new one", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			w.authority.Allows = func(string, string) bool { return false }
			w.rekey()
			w.after(giveUp - 2*every)
			if w.leaf(site, "web") == nil {
				t.Error("the site is closed too early")
			}
			if h := w.of(site); h.ToRevoke != 1 {
				t.Errorf("%d are to be revoked", h.ToRevoke)
			}
			w.revoked(false)
			w.after(4 * every)
			if data := w.secret("web").Data; w.leaf(site, "web") != nil || data[sitecert.FilesOf(site).Key] != nil {
				t.Error("the key that has leaked is still used an hour later")
			}
			w.revoked(true)
			w.is(site, certstatus.WaitingToRetry, certstatus.Refused)
			w.authority.Allows = nil
			w.after(24 * time.Hour)
			w.is(site, certstatus.Good, "")
		})
	})
	t.Run("stopped at any moment", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			w.rekey()
			for range 120 {
				w.start()
				w.after(11 * time.Second)
			}
			w.revoked(true, false)
			w.orders(2)
		})
	})
	t.Run("the authority does not want to revoke", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			asked := 0
			w.refuseRevocations(&asked)
			w.rekey()
			w.after(changeOver + time.Hour)
			if h := w.of(site); h.ToRevoke != 1 || h.Rekey != 0 || asked != 3 {
				t.Errorf("%+v, and it was asked %d times in an hour", h, asked) // after 0, 10 and 30 minutes
			}
			w.after(2 * 24 * time.Hour)
			if asked < 8 || asked > 10 {
				t.Errorf("in two days it was asked %d times", asked)
			}
			w.authority.Before = nil
			w.after(18 * time.Hour)
			w.revoked(true, false)
			if h := w.of(site); h.ToRevoke != 0 || h.Rekey != 1 {
				t.Errorf("it is %+v", h)
			}
		})
		// An ordinary renewal comes before the authority changes its mind. The
		// certificate that it replaces is nobody's secret.
		in(t, func(w *world) {
			w.authority.Lasts = 30 * time.Hour
			w.after(settle + 2*every)
			asked := 0
			w.refuseRevocations(&asked)
			w.rekey()
			w.after(20*time.Hour + 30*time.Minute)
			w.orders(3)
			if h := w.of(site); h.ToRevoke != 1 {
				t.Errorf("%d are to be revoked", h.ToRevoke)
			}
			w.authority.Before = nil
			w.after(2 * time.Hour)
			w.revoked(true, false, false)
		})
	})
	t.Run("nobody knows who obtained it", func(t *testing.T) {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			delete(w.secret("web").Data, sitecert.FilesOf(site).Note)
			w.after(settle + 2*every)
			w.orders(2)
			w.rekey()
			w.after(changeOver + 2*every)
			w.revoked(true, true, false)
		})
	})
	t.Run("written twice", func(t *testing.T) {
		// The certificate is revoked, and then the write into the Secret fails.
		in(t, func(w *world) {
			w.after(settle + 2*every)
			w.rekey()
			w.after(2 * every)
			w.cluster.fails = func(v, k, _ string) error {
				if v == "patch" && k == "secret" {
					return apiError(500)
				}
				return nil
			}
			w.after(changeOver)
			w.revoked(true, false)
			w.cluster.fails = nil
			w.after(2 * every)
			if h := w.is(site, certstatus.Good, ""); h.ToRevoke != 0 {
				t.Errorf("%d are to be revoked", h.ToRevoke)
			}
		})
	})
}

func (w *world) refuseRevocations(asked *int) {
	w.authority.Before = refusing("/revoke", asked)
}

// `publish rekey --account` makes a new account, and the operator changes DNS.
func TestANewAccount(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle + 2*every)
		w.account = w.newAccount()
		w.record.ACMEAccount = w.account.Address
		w.record.Rekey++
		w.record.Revision++
		w.after(20 * time.Minute)
		w.orders(1)
		w.is(site, certstatus.WaitingForDNS, "")
		if w.leaf(site, "web") == nil {
			t.Error("the certificate of the old account is gone already")
		}
		w.dns.account[site] = w.account.Address
		w.after(every)
		w.is(site, certstatus.Settling, "")
		w.after(settle + every)
		w.orders(2)
		w.is(site, certstatus.Good, "")
		w.after(changeOver + 2*every)
		w.revoked(true, false) // by the new account, which has shown that it may
	})
	// The operator was so quick that the renewer has never seen a wrong record.
	// The authority may still see the old one.
	in(t, func(w *world) {
		w.after(settle + 2*every)
		w.account = w.newAccount()
		w.record.ACMEAccount, w.dns.account[site] = w.account.Address, w.account.Address
		w.record.Revision++
		w.after(settle - every)
		w.orders(1)
		w.after(3 * every)
		w.orders(2)
	})
}

// From the test side to the real one: the old certificate has a good date and
// no browser accepts it.
func TestFromTheTestSide(t *testing.T) {
	t.Parallel()
	in(t, func(w *world) {
		w.after(settle + 2*every)
		names := sitecert.FilesOf(site)
		data := w.secret("web").Data
		n, _ := readNote(data[names.Note])
		n.Account = "https://dv.acme-v02.test-api.pki.goog/acct/1"
		data[names.Note], _ = n.write()
		asked := 0
		w.refuseRevocations(&asked)
		w.record.Rekey++
		w.record.Revision++
		w.after(changeOver + 10*every)
		w.orders(2)
		w.is(site, certstatus.Good, "")
		if n, _ := readNote(w.secret("web").Data[names.Note]); asked != 0 || len(n.Earlier) != 0 || n.Account != w.account.Address {
			t.Errorf("the real side was asked %d times about a certificate that it does not know: %+v", asked, n)
		}
	})
}

// Somebody has damaged what is in the Secret.
func TestADamagedSecret(t *testing.T) {
	t.Parallel()
	names := sitecert.FilesOf(site)
	for name, damage := range map[string]func(map[string][]byte){
		"the key":         func(d map[string][]byte) { d[names.Key] = []byte("x") },
		"the certificate": func(d map[string][]byte) { d[names.Certificate] = d[names.Certificate][:200] },
		"the note":        func(d map[string][]byte) { d[names.Note] = []byte("{}") },
		"no note":         func(d map[string][]byte) { delete(d, names.Note) },
		"another's note": func(d map[string][]byte) {
			d[names.Note] = bytes.ReplaceAll(d[names.Note], []byte(site), []byte(shop))
		},
		"not good before tomorrow": func(d map[string][]byte) {
			d[names.Certificate], d[names.Key] = sitecerttest.New(t).Issue(t, site, time.Now().Add(24*time.Hour), time.Now().Add(1000*time.Hour))
		},
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				w.after(settle + 2*every)
				damage(w.secret("web").Data)
				w.after(settle + 2*every)
				w.orders(2)
				w.is(site, certstatus.Good, "")
				if w.leaf(site, "web") == nil {
					t.Error("there is no good pair")
				}
			})
		})
	}
}

// A closed hostname leaves no key behind, whatever has happened to the rest.
func TestADamagedPairOfAClosedHostname(t *testing.T) {
	t.Parallel()
	names := sitecert.FilesOf(site)
	for _, damaged := range []string{names.Certificate, names.Key, names.Note} {
		in(t, func(w *world) {
			w.after(settle + 2*every)
			w.secret("web").Data[damaged] = []byte("x")
			w.unpublish(site)
			w.publish(second, "web")
			w.after(2 * every)
			data := w.secret("web").Data
			if data[names.Certificate] != nil || data[names.Key] != nil {
				t.Errorf("after damage to %s: %v", damaged, slices.Sorted(maps.Keys(data)))
			}
		})
	}
}

func TestTheListHasAnEnd(t *testing.T) {
	t.Parallel()
	n := note{Hostname: site}
	c := &x509.Certificate{Raw: bytes.Repeat([]byte{1}, 3000)}
	for i := range int64(200) {
		n.add(c, "https://dv.acme-v02.api.pki.goog/acct/1", i)
	}
	raw, err := n.write()
	if back, ok := readNote(raw); err != nil || !ok || len(back.Earlier) != mostEarlier || back.Earlier[mostEarlier-1].Rekey != 199 {
		t.Errorf("%d bytes, %v", len(raw), err)
	}
	// One from before the last rekey still has to be revoked. It is not the one
	// that goes.
	n = note{Hostname: site}
	n.add(c, "a", 0)
	n.add(c, "b", 0)
	for i := range mostEarlier + 5 {
		if forgotten := n.add(c, strconv.Itoa(i), 1); forgotten != (i >= mostEarlier-2) {
			t.Errorf("%d: forgotten %v", i, forgotten)
		}
	}
	if l := n.Earlier; len(l) != mostEarlier || l[0].Account != "a" || l[1].Account != "b" || l[2].Account != "7" || l[mostEarlier-1].Account != "24" {
		t.Errorf("it has %+v", l)
	}
}

func TestTheNamesAreTheRenderers(t *testing.T) {
	t.Parallel()
	names, err := translate.NamesOfPublished("web")
	if err != nil || names.CertificateSecret != SecretPrefix+"web" {
		t.Errorf("the Secret is %q, %v", names.CertificateSecret, err)
	}
}
