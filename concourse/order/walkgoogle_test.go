//go:build walk

// The free test of Google's certificate authority (ADR 0026, Phases, P3;
// docs/runbooks/adr-0026-free-certificate-test.md).
//
// Decisions 7 and 8 of the ADR rest on what Google's documentation says about a
// standing DNS record. Nobody had tried it. This program tries it at the
// authority's test side, with the code that the certificate renewer orders with,
// and says for every question what came out. It makes certificates that no
// browser accepts, and it costs nothing.
//
// It is built once and then run a step at a time, by the runbook:
//
//	FARCAST_WALK=1 FARCAST_WALK_CA_DIR=<directory> FARCAST_WALK_CA_STEP=<step> <this test binary> -test.run '^TestWalkGoogle$'
//
//	terms    print the link to the authority's agreement
//	open     open two accounts. FARCAST_WALK_CA_AGREED is the link that the
//	         operator said yes to
//	look     place one order for a name without records, to see what the authority
//	         offers. FARCAST_WALK_CA_HOSTNAME is the test hostname
//	records  write the DNS records that the operator sets into records.txt
//	dns      wait until DNS shows them, 30 minutes at the most, and then the 5
//	         minutes that the renewer waits too
//	orders   the orders and the revocations. FARCAST_WALK_CA_RECORDS=looked-up
//	         goes on where this machine's DNS server gives no answer, after the
//	         operator has looked the records up at another one
//	close    close the two accounts
//
// A line begins with OK for an answer that FarCast is built for, with NO for
// another one, with UNCLEAR where the question got no answer in this run, and
// with SEEN for what decides nothing.
//
// It prints counts, times, words of fixed lists and yes or no: never a hostname,
// an account, a secret or a text that the authority wrote. The whole answers go
// into raw.log in the directory, for finding out what went wrong, and nothing of
// that file is ever copied into a record.
package order_test

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/acme"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/order/ordertest"
	"github.com/sofmon/farcast/concourse/sitecert"
)

// The names beside and below the test hostname, and what each one is for.
const (
	// The first order comes before there is any record. A DNS server on the
	// authority's side may remember for hours that a name was not there, and take
	// that for everything below it. So this name stands beside the hostname, and
	// nothing asks for the hostname itself before its records are set.
	lookPrefix = "look-"

	noneLabel    = "none." // no records of its own
	refusedLabel = "one."  // TXT for the first account, CAA for the second one
	bothLabel    = "both." // both records for both accounts
	newLabel     = "next." // TXT as the newest draft of the standard wants it

	hostFile    = "hostname"
	recordsFile = "records.txt"
	shownFile   = "both.shown" // the second account has ordered for bothLabel
	usedFile    = "used.json"  // a one-time secret that has opened an account
	thirdName   = "third"      // an account that nobody should be able to open

	// settle is what the renewer gives the authority to see new records
	// (concourse/renewer).
	settle = 5 * time.Minute

	// lookedUp says that the operator saw the records at another DNS server.
	lookedUp = "looked-up"
)

var hostnameShape = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.){2,}[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

// lookup is what the test asks DNS. [dnsrecords.Resolver] is one.
type lookup interface {
	CAA(ctx context.Context, hostname string) (dnsrecords.Found, error)
	TXT(ctx context.Context, name string) ([]string, error)
}

// googleTest is one run of a step.
type googleTest struct {
	dir       string
	authority authority.Authority
	way       order.Way
	dns       lookup
	out       io.Writer

	// failed says that an answer was not the one that FarCast is built for, or
	// that there was none.
	failed bool
}

// say prints one line.
func (g *googleTest) say(format string, a ...any) { _, _ = fmt.Fprintf(g.out, format+"\n", a...) }

// want prints whether something is as FarCast needs it.
func (g *googleTest) want(ok bool, format string, a ...any) {
	if ok {
		g.say("OK       "+format, a...)
		return
	}
	g.failed = true
	g.say("NO       "+format, a...)
}

// unclear prints that a question got no answer in this run.
func (g *googleTest) unclear(format string, a ...any) {
	g.failed = true
	g.say("UNCLEAR  "+format, a...)
}

// seen prints an answer that is good to know and decides nothing.
func (g *googleTest) seen(format string, a ...any) { g.say("SEEN     "+format, a...) }

func (g *googleTest) read(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(g.dir, name))
}

func (g *googleTest) write(name string, data []byte) error {
	return os.WriteFile(filepath.Join(g.dir, name), data, 0o600)
}

func (g *googleTest) hostname() (string, error) {
	b, err := g.read(hostFile)
	if err != nil {
		return "", errors.New("the step look comes first: it takes the test hostname")
	}
	return string(b), nil
}

// ---- What the authority answered ----

// answered is one answer of the authority, without any text of its own.
type answered struct {
	what   string // directory, authorization, order, challenge, certificate or other
	at     string // its address, which is never printed
	status int
	state  string   // the status that the answer names
	kinds  []string // the error types in it, without what they all begin with
	after  string   // Retry-After
	offers []string // an authorization's ways of checking
	way    map[string]any
	meta   map[string]any
}

// watcher keeps what comes by, and writes it down whole into raw.log.
type watcher struct {
	next http.RoundTripper
	raw  io.Writer
	got  []answered
}

func (w *watcher) RoundTrip(req *http.Request) (*http.Response, error) {
	began := time.Now()
	resp, err := w.next.RoundTrip(req)
	if err != nil {
		w.got = append(w.got, answered{what: "nothing"})
		_, _ = fmt.Fprintf(w.raw, "%s %s %s: %v\n", began.Format(time.RFC3339), req.Method, req.URL, err)
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	_, _ = fmt.Fprintf(w.raw, "%s %s %s: %d in %d ms, retry after %q, location %q\n%s\n", began.Format(time.RFC3339), req.Method, req.URL,
		resp.StatusCode, time.Since(began).Milliseconds(), resp.Header.Get("Retry-After"), resp.Header.Get("Location"), body)
	a := understand(resp, body)
	a.at = req.URL.String()
	w.got = append(w.got, a)
	return resp, nil
}

func understand(resp *http.Response, body []byte) answered {
	a := answered{what: "other", status: resp.StatusCode, after: resp.Header.Get("Retry-After")}
	var v map[string]any
	if json.Unmarshal(body, &v) != nil {
		if bytes.Contains(body, []byte("BEGIN CERTIFICATE")) {
			a.what = "certificate"
		}
		return a
	}
	a.state, _ = v["status"].(string)
	a.kinds = kindsIn(v)
	switch {
	case v["newOrder"] != nil:
		a.what = "directory"
		a.meta, _ = v["meta"].(map[string]any)
	case v["challenges"] != nil:
		a.what = "authorization"
		ways, _ := v["challenges"].([]any)
		for _, each := range ways {
			way, _ := each.(map[string]any)
			kind, _ := way["type"].(string)
			a.offers = append(a.offers, kind)
			if kind == dnsrecords.Method {
				a.way = way
			}
		}
	case v["finalize"] != nil:
		a.what = "order"
	case v["url"] != nil && v["type"] != nil:
		a.what = "challenge"
	}
	return a
}

// kindsIn finds the error types anywhere in an answer. Only the names that the
// protocol has are taken, because the others are the authority's own words.
func kindsIn(v any) (kinds []string) {
	switch v := v.(type) {
	case map[string]any:
		if s, _ := v["type"].(string); strings.HasPrefix(s, "urn:ietf:params:acme:error:") {
			kind := strings.TrimPrefix(s, "urn:ietf:params:acme:error:")
			if !regexp.MustCompile(`^[A-Za-z]{1,40}$`).MatchString(kind) {
				kind = "unknown"
			}
			kinds = append(kinds, kind)
		}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			kinds = append(kinds, kindsIn(v[k])...)
		}
	case []any:
		for _, each := range v {
			kinds = append(kinds, kindsIn(each)...)
		}
	}
	return kinds
}

// kinds are the error types of all answers, each one once.
func (w *watcher) kinds() []string {
	var out []string
	for _, a := range w.got {
		for _, k := range a.kinds {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

// said is the kinds in one text.
func (w *watcher) said() string { return cmp.Or(strings.Join(w.kinds(), " "), "no error") }

// where says in which answers there was an error or a "no", and which HTTP status
// each had.
func (w *watcher) where() string {
	var out []string
	for _, a := range w.got {
		if len(a.kinds) > 0 || a.state == acme.StatusInvalid {
			out = append(out, strings.TrimSpace(fmt.Sprintf("%s %d %s", a.what, a.status, map[bool]string{true: acme.StatusInvalid}[a.state == acme.StatusInvalid])))
		}
	}
	return cmp.Or(strings.Join(slices.Compact(out), ", "), fmt.Sprintf("none in %d answers", len(w.got)))
}

func (w *watcher) first(what string) *answered {
	for i := range w.got {
		if w.got[i].what == what {
			return &w.got[i]
		}
	}
	return nil
}

// unanswered says that a request got no answer that means anything: no way
// there, a limit, or no end in time.
func unanswered(err error) bool {
	return err != nil && slices.Contains([]certstatus.Problem{certstatus.NoWay, certstatus.TooMany, certstatus.TooSlow}, order.Problem(err))
}

// ---- Accounts ----

// accountNames are the two accounts. The second one is the somebody else of the
// CAA record, and the new account after a `farcast publish rekey --account`.
var accountNames = []string{"first", "second"}

func (g *googleTest) account(name string) (order.Account, error) {
	address, err := g.read(name + ".account")
	if err != nil {
		return order.Account{}, errors.New("the step open comes first")
	}
	key, err := g.read(name + ".key")
	if err != nil {
		return order.Account{}, err
	}
	return order.ParseAccount(address, key)
}

// client is the renewer's own client, watched.
func (g *googleTest) client(a order.Account) (*order.Client, *watcher, error) {
	raw, err := os.OpenFile(filepath.Join(g.dir, "raw.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, nil, err
	}
	w := &watcher{raw: raw}
	c := order.New(g.authority, a.Address, a.Key, g.way)
	c.Watch(func(next http.RoundTripper) http.RoundTripper { w.next = next; return w })
	return c, w, nil
}

// terms prints the agreement's link, which is public, and what the directory says.
func (g *googleTest) terms(ctx context.Context) error {
	c, w, err := g.client(order.Account{})
	if err != nil {
		return err
	}
	link, err := c.Terms(ctx)
	if err != nil {
		return err
	}
	g.say("the agreement: %s", link)
	d := w.first("directory")
	profiles, _ := d.meta["profiles"].(map[string]any)
	names, _ := d.meta["caaIdentities"].([]any)
	if len(names) == 0 {
		g.seen("the directory does not say which name the authority goes by in a CAA record")
	} else {
		g.want(slices.Contains(names, any(g.authority.Issuer)), "the directory has the name that FarCast writes into a CAA record, among %d", len(names))
	}
	g.seen("the directory: a one-time secret is needed: %v; %d profiles", d.meta["externalAccountRequired"], len(profiles))
	return nil
}

type oneTime struct {
	Name string
	Key  []byte
}

// key reads an account's key, or makes one. It is saved before it is used, as
// farcast does it.
func (g *googleTest) key(name string) (*ecdsa.PrivateKey, error) {
	file, err := g.read(name + ".key")
	if errors.Is(err, os.ErrNotExist) {
		key, err := order.NewAccountKey()
		if err != nil {
			return nil, err
		}
		if file, err = order.EncodeAccountKey(key); err != nil {
			return nil, err
		}
		if err := g.write(name+".key", file); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return order.ParseAccountKey(file)
}

func (g *googleTest) open(ctx context.Context, agreed string) error {
	var secrets []oneTime
	b, err := g.read("secrets.json")
	if err != nil {
		return errors.New("there are no one-time secrets here: the first block's line comes first")
	}
	if err := json.Unmarshal(b, &secrets); err != nil || len(secrets) != len(accountNames) {
		return errors.New("the file with the one-time secrets is damaged")
	}
	var addresses []string
	for i, name := range accountNames {
		key, err := g.key(name)
		if err != nil {
			return err
		}
		c, w, err := g.client(order.Account{Key: key})
		if err != nil {
			return err
		}
		began := time.Now()
		address, err := c.Open(ctx, agreed, secrets[i].Name, secrets[i].Key)
		if err != nil {
			if unanswered(err) {
				g.unclear("the %s account is not open: %s after %s, %s", name, word(err), since(began), w.said())
			} else {
				g.want(false, "the %s account is open: %s after %s, %s", name, word(err), since(began), w.said())
			}
			return err
		}
		g.want(true, "the %s account is open, after %s", name, since(began))
		if err := g.write(name+".account", []byte(address)); err != nil {
			return err
		}
		// Only a new account uses a secret up. An answer for a key that has one
		// already does not.
		if slices.ContainsFunc(w.got, func(a answered) bool { return a.status == http.StatusCreated }) {
			if b, err := json.Marshal(secrets[i]); err != nil {
				return err
			} else if err := g.write(usedFile, b); err != nil {
				return err
			}
		}
		g.want(len(address) <= 200, "its address has %d characters, and FarCast allows 200", len(address))
		addresses = append(addresses, address)

		// The answer may be lost. farcast then asks again with the same key.
		c, w, err = g.client(order.Account{Key: key})
		if err != nil {
			return err
		}
		again, err := c.Open(ctx, agreed, secrets[i].Name, secrets[i].Key)
		switch {
		case unanswered(err):
			g.unclear("whether the authority names the same account when it is asked again with the same key: %s, %s", word(err), w.said())
		case err != nil:
			g.want(false, "asked again with the same key, the authority names the same account: %s, %s", word(err), w.said())
		default:
			g.want(again == address, "asked again with the same key, the authority names the same account")
		}
	}
	g.want(addresses[0] != addresses[1], "the two accounts are two")

	// A secret that was used is worth nothing any more. ADR 0026 decision 8 says
	// so.
	var used oneTime
	b, err = g.read(usedFile)
	if err != nil || json.Unmarshal(b, &used) != nil {
		g.unclear("whether a used secret opens another account: this run has not seen one being used")
		return nil
	}
	if _, err := g.read(thirdName + ".account"); err == nil {
		g.want(false, "a used secret has opened another account in an earlier run")
		return nil
	}
	key, err := g.key(thirdName)
	if err != nil {
		return err
	}
	c, w, err := g.client(order.Account{Key: key})
	if err != nil {
		return err
	}
	stray, err := c.Open(ctx, agreed, used.Name, used.Key)
	switch {
	case err == nil:
		g.want(false, "a used secret opened another account. The step close closes it too")
		return g.write(thirdName+".account", []byte(stray))
	case len(w.kinds()) == 0, unanswered(err), order.Problem(err) == certstatus.Agreement:
		g.unclear("whether a used secret opens another account: %s, %s", word(err), w.said())
	default:
		g.want(true, "a used secret opens no other account: %s, %s", word(err), w.said())
	}
	return nil
}

func (g *googleTest) close(ctx context.Context) error {
	names := accountNames
	if _, err := g.read(thirdName + ".account"); err == nil {
		names = append(slices.Clone(names), thirdName)
	}
	for _, name := range names {
		if err := g.closeOne(ctx, name); err != nil {
			return err
		}
	}
	first, err1 := g.account(accountNames[0])
	host, err2 := g.hostname()
	if err1 != nil || err2 != nil {
		return nil // the run ended before there was anything to order
	}
	if _, err := g.read(accountNames[0] + ".closed"); err != nil {
		g.unclear("whether an account that was closed gets a certificate: the first one is not closed")
		return nil
	}
	for again := false; ; again = true {
		o, _, err := g.order(ctx, first, host)
		if err != nil {
			return err
		}
		// An order that the authority has begun to work on was taken, also when
		// there is no certificate in the end.
		taken := o.outcome() == came || o.watched.first("authorization") != nil
		switch {
		case taken && !again:
			// Not all of the authority's machines may know it yet.
			g.seen("the closed account's order was still taken. It is asked once more after %s", settle)
			if err := pause(ctx, settle); err != nil {
				return err
			}
			continue
		case taken:
			g.want(false, "an account that was closed may still place orders: %s", o.said())
		case order.Problem(o.err) == certstatus.Account:
			g.want(true, "an account that was closed gets no certificate, and FarCast sees why: %s", o.said())
		case o.outcome() == refused:
			g.want(false, "an account that was closed gets no certificate, but FarCast does not see why: %s", o.said())
		default:
			g.unclear("whether an account that was closed gets a certificate: %s", o.said())
		}
		return nil
	}
}

// closeOne closes an account. A closed one may do nothing more, not even close
// itself again, so a closing whose answer was lost shows at the next try.
func (g *googleTest) closeOne(ctx context.Context, name string) error {
	if _, err := g.read(name + ".closed"); err == nil {
		g.seen("the %s account was closed in an earlier run", name)
		return nil
	}
	a, err := g.account(name)
	if err != nil {
		g.want(false, "the %s account is closed: its address is not known here", name)
		return nil
	}
	c, w, err := g.client(a)
	if err != nil {
		return err
	}
	_, lost := g.read(name + ".closing")
	err = c.Close(ctx)
	inDoubt := lost == nil || slices.ContainsFunc(w.got, func(a answered) bool { return a.status >= 500 })
	switch {
	case err == nil:
		g.want(true, "the %s account is closed", name)
	case order.Problem(err) == certstatus.Account && inDoubt:
		g.seen("the %s account takes no request any more, so the closing that got no answer has worked", name)
	case unanswered(err):
		g.unclear("whether the %s account is closed: %s, %s. Run this step again", name, word(err), w.said())
		return g.write(name+".closing", nil)
	default:
		g.want(false, "the %s account is closed: %s, %s", name, word(err), w.said())
		return nil
	}
	return g.write(name+".closed", nil)
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// ---- Records ----

type record struct{ kind, name, value string }

// digest is the parameter that names an account in draft 04 of the standard,
// section 4.1: for one hostname, one key and one account address.
func digest(hostname string, a order.Account) (string, error) {
	thumb, err := acme.JWKThumbprint(&a.Key.PublicKey)
	if err != nil {
		return "", err
	}
	return digestOf(hostname, thumb, a.Address), nil
}

func digestOf(hostname, thumb, address string) string {
	sum := sha256.Sum256([]byte(string([]byte{byte(len(hostname))}) + hostname + thumb + address))
	return "sha-256/" + base64.RawURLEncoding.EncodeToString(sum[:])
}

// records are what the operator sets. The first two are the ones that farcast
// prints for a published site, letter for letter.
func (g *googleTest) records() ([]record, error) {
	host, err := g.hostname()
	if err != nil {
		return nil, err
	}
	first, err := g.account(accountNames[0])
	if err != nil {
		return nil, err
	}
	second, err := g.account(accountNames[1])
	if err != nil {
		return nil, err
	}
	is := g.authority.Issuer
	one, two := dnsrecords.Value(is, first.Address), dnsrecords.Value(is, second.Address)
	next, err := digest(newLabel+host, first)
	if err != nil {
		return nil, err
	}
	return []record{
		{"CAA", host, one},
		{"TXT", dnsrecords.TXTName(host), one},
		{"CAA", refusedLabel + host, two},
		{"TXT", dnsrecords.TXTName(refusedLabel + host), one},
		{"CAA", bothLabel + host, one},
		{"CAA", bothLabel + host, two},
		{"TXT", dnsrecords.TXTName(bothLabel + host), one},
		{"TXT", dnsrecords.TXTName(bothLabel + host), two},
		{"TXT", dnsrecords.TXTName(newLabel + host), is + "; accountdigest=" + next},
	}, nil
}

func (g *googleTest) writeRecords() error {
	records, err := g.records()
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("Set these records at the DNS provider, with the shortest lifetime it offers.\nA CAA record has the flag 0 and the tag issue.\n\n")
	for i, r := range records {
		fmt.Fprintf(&b, "%d.  %s\n    name   %s\n    value  %s\n\n", i+1, r.kind, r.name, r.value)
	}
	b.WriteString("The same, as text for a provider that reads a zone file:\n\n")
	for _, r := range records {
		tag := ""
		if r.kind == "CAA" {
			tag = "0 issue "
		}
		fmt.Fprintf(&b, "%s. 300 IN %s %s\"%s\"\n", r.name, r.kind, tag, r.value)
	}
	if err := g.write(recordsFile, []byte(b.String())); err != nil {
		return err
	}
	g.say("wrote %s: %d records", recordsFile, len(records))
	return nil
}

// shows says what of the records DNS does not show, for each kind and name, and
// where it gave no answer at all, which says nothing about the records.
func (g *googleTest) shows(ctx context.Context) (missing, silent []string, err error) {
	records, err := g.records()
	if err != nil {
		return nil, nil, err
	}
	want := map[record][]string{}
	for _, r := range records {
		at := record{kind: r.kind, name: r.name}
		want[at] = append(want[at], squeezed(r.value))
	}
	for at, values := range want {
		var got []string
		var none error
		if at.kind == "TXT" {
			got, none = g.dns.TXT(ctx, at.name)
			for i := range got {
				got[i] = squeezed(got[i])
			}
		} else {
			var found dnsrecords.Found
			found, none = g.dns.CAA(ctx, at.name)
			for _, r := range found.Records {
				if found.At == at.name && r.Tag == "issue" {
					got = append(got, squeezed(r.Value))
				}
			}
		}
		slices.Sort(got)
		slices.Sort(values)
		says := fmt.Sprintf("%s for %s", at.kind, g.label(at.name))
		switch {
		case none != nil:
			silent = append(silent, says)
		case !slices.Equal(got, values):
			missing = append(missing, says)
		}
	}
	slices.Sort(missing)
	slices.Sort(silent)
	return missing, silent, nil
}

// squeezed is a value without its spaces. Some providers change those.
func squeezed(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "\t", "") }

// label calls a name by what it is for.
func (g *googleTest) label(name string) string {
	name = strings.TrimPrefix(name, dnsrecords.TXTName(""))
	for _, l := range []struct{ label, says string }{
		{refusedLabel, "the name that must be refused"}, {bothLabel, "the name for both accounts"},
		{newLabel, "the name with the new form"},
	} {
		if strings.HasPrefix(name, l.label) {
			return l.says
		}
	}
	return "the test hostname"
}

func (g *googleTest) waitForDNS(ctx context.Context, longest time.Duration) error {
	began, last := time.Now(), "-"
	for {
		missing, silent, err := g.shows(ctx)
		if err != nil {
			return err
		}
		now := "nothing is missing"
		if len(missing) > 0 {
			now = "DNS does not show " + strings.Join(missing, "; ")
		}
		if len(silent) > 0 {
			now += ". This machine's DNS server gives no answer at all about " + strings.Join(silent, "; ")
		}
		if now != last {
			last = now
			g.say("after %s: %s", since(began), now)
		}
		if len(missing)+len(silent) == 0 {
			break
		}
		if time.Since(began) >= longest {
			if len(missing) > 0 {
				g.want(false, "DNS shows the records")
			} else {
				g.unclear("whether DNS shows the records")
			}
			return nil
		}
		if err := pause(ctx, 20*time.Second); err != nil {
			return err
		}
	}
	g.say("waiting %s more, as the renewer does, so that the authority sees them too", settle)
	if err := pause(ctx, settle); err != nil {
		return err
	}
	// What farcast, the renewer and the entrance would say of these records.
	host, err := g.hostname()
	if err != nil {
		return err
	}
	first, err := g.account(accountNames[0])
	if err != nil {
		return err
	}
	for _, c := range []struct {
		name string
		caa  dnsrecords.State
	}{{host, dnsrecords.Right}, {refusedLabel + host, dnsrecords.OtherAccount}, {newLabel + host, dnsrecords.Right}} {
		found, err := g.dns.CAA(ctx, c.name)
		if err != nil {
			g.unclear("what FarCast's own check says of the CAA record of %s: this machine's DNS server gave no answer", g.label(c.name))
			continue
		}
		state := dnsrecords.CheckCAA(found.Records, g.authority.Issuer, first.Address)
		g.want(state == c.caa, "FarCast's own check of the CAA record of %s says %s", g.label(c.name), state)
	}
	texts, err := g.dns.TXT(ctx, dnsrecords.TXTName(host))
	if err != nil {
		g.unclear("what FarCast's own check says of the TXT record: this machine's DNS server gave no answer")
		return nil
	}
	state, _ := dnsrecords.CheckTXT(texts, g.authority.Issuer, first.Address, time.Now())
	g.want(state == dnsrecords.Right, "FarCast's own check of the TXT record says %s", state)
	return nil
}

// ---- Orders ----

func siteKey() *ecdsa.PrivateKey {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		panic(err)
	}
	return key
}

func since(t time.Time) string { return time.Since(t).Round(100 * time.Millisecond).String() }

// word is what FarCast calls an error, from its closed list.
func word(err error) string {
	if err == nil {
		return "yes"
	}
	return "FarCast calls it " + string(order.Problem(err))
}

// got is one order and what came of it.
type got struct {
	leaf    []byte
	err     error
	watched *watcher
	took    string
	known   bool // nothing shows that the authority had yet to look at the hostname
}

func (g *googleTest) order(ctx context.Context, by order.Account, hostname string) (got, *x509.Certificate, error) {
	c, w, err := g.client(by)
	if err != nil {
		return got{}, nil, err
	}
	ctx, stop := context.WithTimeout(ctx, 10*time.Minute)
	defer stop()
	began, key := time.Now(), siteKey()
	chain, err := c.Order(ctx, hostname, key)
	out := got{err: err, watched: w, took: since(began)}
	a := w.first("authorization")
	out.known = a == nil || a.state != acme.StatusPending
	if err != nil {
		return out, nil, nil
	}
	out.leaf = chain[0]
	certificate, private, err := sitecert.Encode(chain, key)
	if err != nil {
		return out, nil, err
	}
	pair, err := sitecert.Parse(hostname, certificate, private)
	switch {
	case err != nil:
		g.want(false, "the app's door takes the certificate: %v", err) // sitecert has a closed list
	case !sitecert.Good(pair, time.Now()):
		g.want(false, "the app's door takes the certificate: it is not good now")
	default:
		g.want(true, "the app's door takes the certificate")
	}
	leaf, err := x509.ParseCertificate(chain[0])
	if err != nil {
		return out, nil, nil
	}
	// The renewer wants more than the door (obtain in concourse/renewer/look.go).
	inOrder, last := true, leaf
	for _, der := range chain[1:] {
		next, err := x509.ParseCertificate(der)
		if inOrder = err == nil && last.CheckSignatureFrom(next) == nil; !inOrder {
			break
		}
		last = next
	}
	g.want(inOrder, "the renewer takes its chain, in which each one has signed the one before")
	g.seen("a chain of %d certificates, %d bytes", len(chain), len(certificate))
	return out, leaf, nil
}

// outcome is what an order says about the question that it was placed for.
type outcome int

const (
	came    outcome = iota // there is a certificate
	refused                // the authority has looked, and said no
	nothing                // something else got in the way
)

// elsewhere are the problems that have nothing to do with a hostname's records.
var elsewhere = []certstatus.Problem{
	certstatus.NoWay, certstatus.TooMany, certstatus.TooSlow, certstatus.NoMethod, certstatus.Account, certstatus.Agreement,
}

func (o got) outcome() outcome {
	// An authority may say "invalid" and leave the reason out.
	said := len(o.watched.kinds()) > 0 || slices.ContainsFunc(o.watched.got, func(a answered) bool { return a.state == acme.StatusInvalid })
	switch {
	case o.err == nil:
		return came
	case !said || slices.Contains(elsewhere, order.Problem(o.err)):
		return nothing
	}
	return refused
}

// mustCome prints whether there is a certificate where there should be one.
func (g *googleTest) mustCome(o got) {
	switch o.outcome() {
	case came:
		g.want(true, "there is a certificate, after %s", o.took)
	case refused:
		if order.Problem(o.err) != certstatus.TheirDNS {
			g.want(false, "the authority refuses: %s", o.said())
			return
		}
		fallthrough
	default:
		g.unclear("no answer to this: %s", o.said())
	}
}

// mustRefuse prints whether there is none where there should be none. A refusal
// of a hostname is certstatus.Refused or TheirDNS. Any other one was for
// something else, the request for the certificate for example.
func (g *googleTest) mustRefuse(o got, besides ...certstatus.Problem) {
	switch out := o.outcome(); {
	case out == came:
		g.want(false, "the authority does not refuse. There is a certificate, after %s", o.took)
	case out == nothing, order.Problem(o.err) == certstatus.Other, slices.Contains(besides, order.Problem(o.err)):
		g.unclear("no answer to this: %s", o.said())
	default:
		g.want(true, "the authority refuses: %s", o.said())
	}
}

func (o got) said() string {
	return fmt.Sprintf("%s after %s, %s (%s)", word(o.err), o.took, o.watched.said(), o.watched.where())
}

// look places an order for a name that has no records, before anybody edits DNS.
func (g *googleTest) look(ctx context.Context, hostname string) error {
	if !hostnameShape.MatchString(hostname) || !hostnameShape.MatchString(lookPrefix+hostname) || len(hostname) > 200 {
		return errors.New("FARCAST_WALK_CA_HOSTNAME is not a name of three parts or more in small letters, like t1.example.org")
	}
	if had, err := g.read(hostFile); err == nil && string(had) != hostname {
		return errors.New("this run has another test hostname already")
	}
	if err := g.write(hostFile, []byte(hostname)); err != nil {
		return err
	}
	first, err := g.account(accountNames[0])
	if err != nil {
		return err
	}
	_, err1 := g.dns.CAA(ctx, lookPrefix+hostname)
	_, err2 := g.dns.TXT(ctx, dnsrecords.TXTName(lookPrefix+hostname))
	if err1 != nil || err2 != nil {
		g.unclear("this machine's DNS server answers about both kinds of record: CAA %v, TXT %v", err1 == nil, err2 == nil)
	} else {
		g.want(true, "this machine's DNS server answers about both kinds of record")
	}
	o, _, err := g.order(ctx, first, lookPrefix+hostname)
	if err != nil {
		return err
	}
	a := o.watched.first("authorization")
	if a == nil {
		g.unclear("what the authority offers. It did not take the order: %s", o.said())
		return nil
	}
	g.seen("ways to show that a name is one's own: %s", strings.Join(a.offers, ", "))
	g.want(a.way != nil, "the test side offers the standing record (%s)", dnsrecords.Method)
	if a.way == nil {
		return nil
	}
	names, old := a.way["issuer-domain-names"].([]any)
	if !old {
		names, _ = a.way["issuerDomainNames"].([]any)
	}
	g.seen("the offer has %s", strings.Join(slices.Sorted(maps.Keys(a.way)), ", "))
	g.want(slices.Contains(names, any(g.authority.Issuer)), "it names the authority as FarCast's records do, among %d names", len(names))
	g.seen("the form of the offer is that of the %s draft", map[bool]string{true: "older", false: "newer"}[old])
	g.say("The name has no records, so there should be no certificate")
	g.mustRefuse(o)
	return nil
}

func (g *googleTest) orders(ctx context.Context, given string) error {
	host, err := g.hostname()
	if err != nil {
		return err
	}
	first, err := g.account(accountNames[0])
	if err != nil {
		return err
	}
	second, err := g.account(accountNames[1])
	if err != nil {
		return err
	}
	// Without the CAA records every authority gives a certificate, and that would
	// read as a "no" to the question about them.
	missing, silent, err := g.shows(ctx)
	switch {
	case err != nil:
		return err
	case len(missing) > 0:
		return errors.New("DNS does not show all records now, so nothing was ordered. The step dns comes first")
	case len(silent) > 0 && given != lookedUp:
		return errors.New("this machine's DNS server gives no answer about some of the records, so nothing was ordered. Look them up at another one first")
	}

	g.say("1. Only the CAA record names another account. The authority should refuse")
	o, _, err := g.order(ctx, first, refusedLabel+host)
	if err != nil {
		return err
	}
	if o.outcome() == refused && order.Problem(o.err) == certstatus.Refused && !slices.Contains(o.watched.kinds(), "caa") {
		// The name has a TXT record of its own, and perhaps that one was not seen.
		g.unclear("the authority refuses, but does not name the CAA record as the reason: %s", o.said())
	} else {
		g.mustRefuse(o, certstatus.TheirDNS) // the records are there
	}

	g.say("2. Only the TXT record names another account. The authority should refuse")
	if o, _, err = g.order(ctx, second, refusedLabel+host); err != nil {
		return err
	}
	g.mustRefuse(o, certstatus.TheirDNS) // the record is there

	g.say("3. A name below one that has the right records. The authority should refuse")
	if o, _, err = g.order(ctx, first, noneLabel+host); err != nil {
		return err
	}
	g.mustRefuse(o)

	g.say("4. The two records that farcast prints. There should be a certificate")
	o, own, err := g.order(ctx, first, host)
	if err != nil {
		return err
	}
	g.mustCome(o)
	if o.watched.first("authorization") != nil {
		g.seen("the authority knew from before that the name is ours: %v", o.known)
	}
	if own != nil {
		g.describe(own)
	}
	leaf := o.leaf

	g.say("5. The same again, as at a renewal. There should be another one, and the authority should look at the record again")
	if err := g.forget(ctx, first, o.watched); err != nil {
		return err
	}
	if o, _, err = g.order(ctx, first, host); err != nil {
		return err
	}
	if o.outcome() == came && o.known {
		g.unclear("there is another one, but nothing shows that the authority looked at the record again. So this is no renewal yet")
	} else {
		g.mustCome(o)
	}

	g.say("6. The TXT record as the newest draft of the standard wants it. Nothing depends on it")
	if o, _, err = g.order(ctx, first, newLabel+host); err != nil {
		return err
	}
	g.seen("%s: %s", map[outcome]string{came: "the authority takes it", refused: "the authority refuses it", nothing: "no answer to this"}[o.outcome()], o.said())

	g.say("7. Two CAA and two TXT records side by side. Each account should get a certificate, and only then may the second one take back the first one's")
	if o, _, err = g.order(ctx, first, bothLabel+host); err != nil {
		return err
	}
	g.mustCome(o)
	if theirs := o.leaf; theirs != nil {
		answered := true
		if _, err := g.read(shownFile); err == nil {
			g.seen("not asked again, whether the second account may take it back before it has shown that the name is its own: it has shown it in an earlier run")
		} else if answered, err = g.revoke(ctx, second, theirs, mayNot, "before the second account has shown that the name is its own"); err != nil {
			return err
		}
		if !answered {
			g.unclear("the second account's half was not asked, because it would use up this question. Repeat the step")
		} else if err := g.takeOver(ctx, second, host, theirs); err != nil {
			return err
		}
	}

	if leaf != nil {
		g.say("8. An account takes its own certificate back, and asks for it a second time. FarCast should take both for done")
		answered, err := g.revoke(ctx, first, leaf, may, "the first time")
		if err != nil || !answered {
			return err
		}
		_, err = g.revoke(ctx, first, leaf, isDone, "the second time")
		return err
	}
	return nil
}

// takeOver has the second account show that the name is its own, and take the
// first one's certificate back.
func (g *googleTest) takeOver(ctx context.Context, second order.Account, host string, theirs []byte) error {
	o, _, err := g.order(ctx, second, bothLabel+host)
	if err != nil {
		return err
	}
	if o.watched.first("authorization") != nil {
		if err := g.write(shownFile, nil); err != nil {
			return err
		}
	}
	g.mustCome(o)
	if o.err != nil {
		return nil
	}
	_, err = g.revoke(ctx, second, theirs, may, "after it has shown that, as FarCast does it after rekey --account")
	return err
}

// forget asks the authority not to go by what it has seen for an order any more.
// Without that, the next order for the same name would show nothing about the
// record: an authority may remember for days that a name is an account's own.
func (g *googleTest) forget(ctx context.Context, by order.Account, of *watcher) error {
	a := of.first("authorization")
	if a == nil {
		return nil
	}
	c, w, err := g.client(by)
	if err != nil {
		return err
	}
	err = c.Forget(ctx, a.at)
	g.seen("asked to forget what it saw for part 4, the authority says: %s, %s", word(err), w.said())
	return nil
}

// What should come of a request to take a certificate back.
type taking int

const (
	mayNot taking = iota
	may
	isDone // it was taken back before
)

// revoke asks for a certificate to be taken back, and says whether there was an
// answer to that.
func (g *googleTest) revoke(ctx context.Context, by order.Account, certificate []byte, want taking, says string) (answer bool, err error) {
	c, w, err := g.client(by)
	if err != nil {
		return false, err
	}
	err = c.Revoke(ctx, certificate)
	answers := 0
	for _, a := range w.got {
		if a.what != "directory" {
			answers++
		}
	}
	answer = err == nil || len(w.kinds()) > 0 && !unanswered(err)
	switch {
	case !answer:
		g.unclear("%s: no answer to this, %s", says, w.said())
	case err == nil && want != isDone && slices.Contains(w.kinds(), "alreadyRevoked"):
		g.unclear("%s: somebody has taken it back before, %s", says, w.said())
	case err != nil && want == mayNot && (order.Problem(err) == certstatus.Account || !slices.Contains(w.kinds(), "unauthorized")):
		g.unclear("%s: refused, but perhaps for another reason, %s", says, w.said())
	default:
		g.want((err == nil) == (want != mayNot), "%s: %s, %s", says, map[bool]string{true: "taken back", false: "refused"}[err == nil], w.said())
	}
	g.seen("%d answers were needed", answers)
	return answer, nil
}

// signedTimes is the extension with the receipts of the public certificate logs
// (RFC 6962, section 3.3).
var signedTimes = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 4, 2}

// describe says what a certificate is like. Its number, its name and who signed it
// are left out.
func (g *googleTest) describe(c *x509.Certificate) {
	g.seen("it is good for %d hours, and began %s before now", int(c.NotAfter.Sub(c.NotBefore).Round(time.Hour).Hours()), since(c.NotBefore))
	g.seen("its key is %s, signed with %s", c.PublicKeyAlgorithm, c.SignatureAlgorithm)
	logs := 0
	for _, e := range c.Extensions {
		var list []byte
		if !e.Id.Equal(signedTimes) {
			continue
		}
		if _, err := asn1.Unmarshal(e.Value, &list); err != nil || len(list) < 2 {
			continue
		}
		for list = list[2:]; len(list) >= 2 && int(list[0])<<8+int(list[1]) <= len(list)-2; logs++ {
			list = list[2+int(list[0])<<8+int(list[1]):]
		}
	}
	g.seen("%d receipts of certificate logs are in it, %d addresses for asking whether it was taken back, %d lists of such ones", logs, len(c.OCSPServer), len(c.CRLDistributionPoints))
	g.want(len(c.SerialNumber.Text(16)) <= 64, "its number fits into the renewer's record")
}

// run does one step.
func (g *googleTest) run(ctx context.Context, step, given string) error {
	switch step {
	case "terms":
		return g.terms(ctx)
	case "open":
		return g.open(ctx, given)
	case "look":
		return g.look(ctx, given)
	case "records":
		return g.writeRecords()
	case "dns":
		return g.waitForDNS(ctx, 30*time.Minute)
	case "orders":
		return g.orders(ctx, given)
	case "close":
		return g.close(ctx)
	}
	return errors.New("FARCAST_WALK_CA_STEP is none of terms, open, look, records, dns, orders and close")
}

func TestWalkGoogle(t *testing.T) {
	if os.Getenv("FARCAST_WALK") != "1" {
		t.Skip("the free certificate test; see the runbook")
	}
	dir := os.Getenv("FARCAST_WALK_CA_DIR")
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 || !filepath.IsAbs(dir) {
		t.Fatal("FARCAST_WALK_CA_DIR is not a directory of its own with the mode 0700, or its path is not absolute")
	}
	// The test side alone. No variable changes that.
	side, err := authority.ByName(authority.GoogleStaging)
	if err != nil {
		t.Fatal(err)
	}
	dns, err := dnsrecords.System()
	if err != nil {
		t.Fatal(err)
	}
	g := &googleTest{dir: dir, authority: side, dns: dns, out: os.Stdout}
	step := os.Getenv("FARCAST_WALK_CA_STEP")
	given := os.Getenv(map[string]string{"open": "FARCAST_WALK_CA_AGREED", "look": "FARCAST_WALK_CA_HOSTNAME", "orders": "FARCAST_WALK_CA_RECORDS"}[step])
	if err := g.run(context.Background(), step, given); err != nil {
		t.Fatal(err)
	}
	if g.failed {
		t.Error("a line above begins with NO or UNCLEAR")
	}
}

// ---- Tried without Google ----

const testHostname = "t1.example.org"

// pretended is DNS with the records that the test asks for.
type pretended struct {
	g *googleTest

	// without and silent are kinds of record that it does not have, and about
	// which it gives no answer.
	without, silent string
}

func (p *pretended) CAA(_ context.Context, hostname string) (out dnsrecords.Found, err error) {
	if p.silent == "CAA" {
		return out, dnsrecords.ErrNoAnswer
	}
	records, err := p.g.records()
	for name := hostname; name != "" && len(out.Records) == 0 && p.without != "CAA"; _, name, _ = strings.Cut(name, ".") {
		for _, r := range records {
			if r.kind == "CAA" && r.name == name {
				out.At = name
				out.Records = append(out.Records, dnsrecords.CAA{Tag: "issue", Value: strings.Replace(r.value, "; ", ";", 1)})
			}
		}
	}
	return out, err
}

func (p *pretended) TXT(_ context.Context, name string) (out []string, err error) {
	records, err := p.g.records()
	for _, r := range records {
		if r.kind == "TXT" && r.name == name {
			out = append(out, r.value)
		}
	}
	return out, err
}

// theRecords decides as an authority should: the TXT record names the account,
// and so does the CAA record that counts, if there is any.
func theRecords(g *googleTest) func(hostname, account string) bool {
	return func(hostname, account string) bool {
		found, err1 := (&pretended{g: g, without: g.dns.(*pretended).without}).CAA(context.Background(), hostname)
		texts, err2 := g.dns.TXT(context.Background(), dnsrecords.TXTName(hostname))
		value := dnsrecords.Value(g.authority.Issuer, account)
		return err1 == nil && err2 == nil && slices.Contains(texts, value) &&
			(len(found.Records) == 0 || slices.ContainsFunc(found.Records, func(c dnsrecords.CAA) bool { return squeezed(c.Value) == squeezed(value) }))
	}
}

type tried struct {
	said    string
	failed  bool
	a       *ordertest.Authority
	secrets []string
	took    map[string]time.Duration // each step, in the pretended time
}

// line is the first line that begins with a word and goes on with a text.
func (r tried) line(word, text string) bool {
	return regexp.MustCompile(`(?m)^` + word + ` +` + regexp.QuoteMeta(text)).MatchString(r.said)
}

var allSteps = []string{"terms", "open", "look", "records", "dns", "orders", "close"}

// pretend runs steps against the authority for tests, after change has altered
// it.
func pretend(t *testing.T, steps []string, change func(*ordertest.Authority, *googleTest)) (r tried) {
	t.Helper()
	r.took = map[string]time.Duration{}
	synctest.Test(t, func(t *testing.T) {
		side, err := authority.ByName(authority.GoogleStaging)
		if err != nil {
			t.Fatal(err)
		}
		a := ordertest.New(side.Host)
		var out bytes.Buffer
		g := &googleTest{dir: t.TempDir(), authority: side, out: &out}
		g.way, _ = a.Serve(t)
		g.dns = &pretended{g: g}
		a.Allows, a.Why = theRecords(g), "caa"
		var stored []map[string]any
		for _, name := range []string{"k-one", "k-two"} {
			key := bytes.Repeat([]byte(name), 7)
			a.Secrets[name] = key
			stored = append(stored, map[string]any{"Name": name, "Key": key})
			r.secrets = append(r.secrets, name, string(key))
		}
		b, err := json.Marshal(stored)
		if err != nil {
			t.Fatal(err)
		}
		if err := g.write("secrets.json", b); err != nil {
			t.Fatal(err)
		}
		if change != nil {
			change(a, g)
		}
		for _, step := range steps {
			given := map[string]string{"open": "https://" + side.Host + "/terms", "look": testHostname}[step]
			step, more, _ := strings.Cut(step, " ")
			g.say("== %s", step)
			began := time.Now()
			if err := g.run(t.Context(), step, cmp.Or(more, given)); err != nil {
				g.want(false, "the step ended: %v", err)
			}
			r.took[step] = time.Since(began)
		}
		for _, name := range accountNames {
			if account, err := g.account(name); err == nil {
				r.secrets = append(r.secrets, account.Address)
			}
		}
		if text, err := g.read(recordsFile); slices.Contains(steps, "records") && (err != nil || strings.Count(string(text), testHostname) != 2*9) {
			t.Errorf("%s: %v\n%s", recordsFile, err, text)
		}
		r.said, r.failed, r.a = out.String(), g.failed, a
	})
	return r
}

func TestTheGoogleTestAgainstAGoodAuthority(t *testing.T) {
	r := pretend(t, allSteps, func(a *ordertest.Authority, _ *googleTest) { a.Steps = 2 })
	t.Log("\n" + r.said)
	if r.failed || strings.Contains(r.said, "\nNO") || strings.Contains(r.said, "\nUNCLEAR") {
		t.Error("a line begins with NO or UNCLEAR")
	}
	for _, bad := range append(r.secrets, testHostname, ordertest.Marker, "t1.", "example") {
		for line := range strings.Lines(r.said) {
			if strings.Contains(line, bad) && !strings.HasPrefix(line, "the agreement: ") {
				t.Errorf("it shows %q: %s", bad, line)
			}
		}
	}
	if left := r.a.StillOpen(); len(left) != 0 {
		t.Errorf("%d accounts are still open", len(left))
	}
	if r.took["dns"] < settle {
		t.Errorf("the step dns took %s, and the renewer waits %s", r.took["dns"], settle)
	}
	// The runbook's list for the operator has these numbers.
	issued := r.a.Issued()
	back := 0
	for _, c := range issued {
		if c.Revoked {
			back++
		}
	}
	if len(issued) != 4 || back != 2 {
		t.Errorf("%d certificates, %d taken back, want 4 and 2", len(issued), back)
	}
	if n := r.a.Orders(); n != 9 { // the order of the closed account is not taken
		t.Errorf("%d orders, want 9", n)
	}
}

// A DNS server may remember for hours that a name was not there. So nothing asks
// for the test hostname, or for a name below it, before it has its records.
func TestTheGoogleTestAsksForNoNameTooEarly(t *testing.T) {
	var asked []string
	pretend(t, allSteps[:3], func(a *ordertest.Authority, _ *googleTest) {
		a.Allows = func(hostname, _ string) bool { asked = append(asked, hostname); return false }
	})
	if len(asked) != 1 || asked[0] == testHostname || strings.HasSuffix(asked[0], "."+testHostname) {
		t.Errorf("before the records the authority looked at %q", asked)
	}
}

// The runbook allows to repeat steps.
func TestTheGoogleTestTwice(t *testing.T) {
	r := pretend(t, []string{"terms", "open", "open", "look", "look", "records", "dns", "orders", "orders", "close", "close"}, nil)
	if r.failed {
		t.Errorf("a repeat says no:\n%s", r.said)
	}
	if !r.line("SEEN", "not asked again") || !r.line("SEEN", "the first account was closed in an earlier run") {
		t.Errorf("it does not say what a repeat leaves out:\n%s", r.said)
	}
	if left := r.a.StillOpen(); len(left) != 0 {
		t.Errorf("%d accounts are still open", len(left))
	}
}

// Every way in which the authority may be another one than FarCast is built for
// has to show, and none may be taken for another one.
func TestTheGoogleTestAgainstOtherAuthorities(t *testing.T) {
	const upToOrders = 6
	for _, c := range []struct {
		name       string
		steps      []string
		change     func(*ordertest.Authority, *googleTest)
		word, says string
		notSays    string // a line with OK that would be wrong
		never      string // a text that would be wrong anywhere
	}{
		{"another name in the directory", allSteps[:1], func(a *ordertest.Authority, _ *googleTest) {
			a.Before = func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path == "/directory" {
					_, _ = io.WriteString(w, `{"newNonce":"https://x/","newAccount":"https://x/","newOrder":"https://x/","revokeCert":"https://x/","meta":{"termsOfService":"https://`+r.Host+`/terms","caaIdentities":["ca.example"]}}`)
				}
				return r.URL.Path == "/directory"
			}
		}, "NO", "the directory has the name", "", ""},
		{"no answer for a used secret", allSteps[:2], func(a *ordertest.Authority, _ *googleTest) {
			// The trips before are two for each account.
			a.Before = refuseFrom("/new-acct", 5, http.StatusServiceUnavailable, "serverInternal")
		}, "UNCLEAR", "whether a used secret opens another account", "a used secret opens no other account", ""},
		{"no standing record", allSteps[:3], func(a *ordertest.Authority, _ *googleTest) { a.Methods = []string{"dns-01"} }, "NO", "the test side offers the standing record", "", ""},
		{"no way there", allSteps[:3], func(a *ordertest.Authority, _ *googleTest) {
			a.Before = refuseFrom("/new-order", 1, http.StatusServiceUnavailable, "serverInternal")
		}, "UNCLEAR", "what the authority offers", "", ""},
		{"DNS here gives no answer", allSteps[:upToOrders], func(_ *ordertest.Authority, g *googleTest) { g.dns.(*pretended).silent = "CAA" },
			"UNCLEAR", "whether DNS shows the records", "", ""},
		{"and the orders do not begin", allSteps[:upToOrders], func(_ *ordertest.Authority, g *googleTest) { g.dns.(*pretended).silent = "CAA" },
			"NO", "the step ended: this machine's DNS server gives no answer", "there is a certificate", ""},
		{"but they do when somebody looked", append(slices.Clone(allSteps[:4]), "orders "+lookedUp), func(_ *ordertest.Authority, g *googleTest) { g.dns.(*pretended).silent = "CAA" },
			"OK", "there is a certificate", "", ""},
		{"the provider has no CAA records", allSteps[:upToOrders], func(_ *ordertest.Authority, g *googleTest) { g.dns.(*pretended).without = "CAA" },
			"NO", "the step ended: DNS does not show all records", "there is a certificate", ""},
		{"CAA does not count", allSteps[:upToOrders], func(a *ordertest.Authority, g *googleTest) {
			a.Allows = func(hostname, account string) bool {
				texts, _ := g.dns.TXT(context.Background(), dnsrecords.TXTName(hostname))
				return slices.Contains(texts, dnsrecords.Value("pki.goog", account))
			}
		}, "NO", "the authority does not refuse", "", ""},
		{"a refusal in other words", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) { a.Why = "unauthorized" },
			"UNCLEAR", "the authority refuses, but does not name the CAA record", "", ""},
		{"DNS trouble on its side", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) { a.Why = "dns" }, "UNCLEAR", "no answer to this: FarCast calls it authority_dns_failed", "", "does not name the CAA record"},
		{"DNS trouble for every name", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) {
			a.Allows, a.Why = func(string, string) bool { return false }, "dns"
		}, "UNCLEAR", "no answer to this: FarCast calls it authority_dns_failed", "there is a certificate", "\nNO       the authority refuses"},
		{"somebody else has taken it back", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) {
			a.Before = refuseFrom("/revoke", 1, http.StatusBadRequest, "alreadyRevoked")
		}, "UNCLEAR", "after it has shown that, as FarCast does it after rekey --account: somebody has taken it back before", "after it has shown", ""},
		{"nothing is allowed", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) {
			a.Allows = func(string, string) bool { return false }
		}, "NO", "the authority refuses", "there is a certificate", ""},
		{"the accounts are gone", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) {
			a.Before = refuseFrom("/new-order", 2, http.StatusUnauthorized, "unauthorized")
		}, "UNCLEAR", "no answer to this: FarCast calls it account_refused", "the authority refuses: ", ""},
		{"a chain with a stranger in it", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) { a.Tail = aStranger(t) }, "NO", "the renewer takes its chain", "", ""},
		{"it remembers", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) {
			a.Before = func(http.ResponseWriter, *http.Request) bool {
				a.Known = len(a.Issued()) > 0
				return false
			}
		}, "UNCLEAR", "there is another one, but nothing shows", "", ""},
		{"nobody else may take one back", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) {
			a.Before = refuseFrom("/revoke", 1, http.StatusForbidden, "unauthorized")
		}, "NO", "after it has shown that", "", ""},
		{"it is out of order when one is taken back", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) {
			a.Before = refuseFrom("/revoke", 1, http.StatusInternalServerError, "serverInternal")
		}, "UNCLEAR", "before the second account has shown", "before the second account has shown", "the second time: "},
		{"accounts that ended by themselves", allSteps[:7], func(a *ordertest.Authority, _ *googleTest) {
			a.Before = refuseFromPrefix("/acct/", 1, http.StatusUnauthorized, "unauthorized")
		}, "UNCLEAR", "whether an account that was closed gets a certificate: the first one is not closed", "an account that was closed gets", ""},
		{"no closing", allSteps, func(a *ordertest.Authority, _ *googleTest) {
			a.Before = refuseFromPrefix("/acct/", 1, http.StatusServiceUnavailable, "serverInternal")
		}, "UNCLEAR", "whether the first account is closed", "", ""},
		{"another reason not to take one back", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) {
			a.Before = refuseFrom("/revoke", 1, http.StatusNotFound, "malformed")
		}, "UNCLEAR", "before the second account has shown that the name is its own: refused, but perhaps", "before the second account has shown", ""},
		{"no request for a certificate is good", allSteps[:upToOrders], func(a *ordertest.Authority, _ *googleTest) {
			a.Allows, a.Before = nil, refuseFromPrefix("/finalize/", 1, http.StatusBadRequest, "badCSR")
		}, "UNCLEAR", "no answer to this: FarCast calls it other", "the authority refuses", ""},
		{"a secret that works twice", allSteps, func(a *ordertest.Authority, _ *googleTest) {
			one := a.Secrets["k-one"]
			two := a.Secrets["k-two"]
			a.Before = func(http.ResponseWriter, *http.Request) bool {
				a.Secrets["k-one"], a.Secrets["k-two"] = one, two
				return false
			}
		}, "NO", "a used secret opened another account", "", ""},
		{"a closing that is known late", allSteps, func(a *ordertest.Authority, _ *googleTest) {
			closed, orders := false, 0
			a.Before = func(w http.ResponseWriter, r *http.Request) bool {
				switch {
				case strings.HasPrefix(r.URL.Path, "/acct/"):
					closed = true
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"status":"deactivated"}`)
					return true
				case closed && r.URL.Path == "/new-order":
					if orders++; orders > 1 {
						w.Header().Set("Content-Type", "application/problem+json")
						w.WriteHeader(http.StatusUnauthorized)
						_, _ = io.WriteString(w, `{"type":"urn:ietf:params:acme:error:unauthorized","status":401}`)
						return true
					}
				}
				return false
			}
		}, "OK", "an account that was closed gets no certificate, and FarCast sees why", "", "\nNO "},
		{"an account that stays open", allSteps, func(a *ordertest.Authority, g *googleTest) {
			// The closing is answered, and nothing comes of it.
			a.Before = func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasPrefix(r.URL.Path, "/acct/") {
					return false
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"status":"deactivated"}`)
				return true
			}
		}, "NO", "an account that was closed may still place orders", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := pretend(t, c.steps, c.change)
			if !r.line(c.word, c.says) {
				t.Errorf("there is no line %s %q:\n%s", c.word, c.says, r.said)
			}
			// Of the last step alone.
			r.said = r.said[strings.LastIndex(r.said, "== "):]
			if c.notSays != "" && r.line("OK", c.notSays) {
				t.Errorf("it says OK to %q:\n%s", c.notSays, r.said)
			}
			if c.never != "" && strings.Contains(r.said, c.never) {
				t.Errorf("it says %q:\n%s", c.never, r.said)
			}
			if left := r.a.StillOpen(); c.name == "a secret that works twice" && len(left) != 0 {
				t.Errorf("%d accounts are still open", len(left))
			}
			if c.word != "OK" && !r.failed {
				t.Error("the step passes")
			}
		})
	}
}

// A closing or a revocation whose answer is lost shows at the next try, and a
// repeat asks again what got no answer.
func TestTheGoogleTestAfterALostAnswer(t *testing.T) {
	r := pretend(t, append(slices.Clone(allSteps[:6]), "orders", "close", "close"), func(a *ordertest.Authority, _ *googleTest) {
		lostClosing := false
		revocation := refuseFrom("/revoke", 1, http.StatusInternalServerError, "serverInternal")
		again := false
		a.Before = func(w http.ResponseWriter, r *http.Request) bool {
			switch {
			case r.URL.Path == "/new-order" && a.OrdersFor(testHostname) >= 2 && a.OrdersFor(refusedLabel+testHostname) >= 3:
				again = true // the second run of the orders
			case r.URL.Path == "/revoke" && !again:
				return revocation(w, r)
			case strings.HasPrefix(r.URL.Path, "/acct/") && !lostClosing:
				// It is done, and the line breaks.
				lostClosing = true
				a.Before = nil
				a.ServeHTTP(httptest.NewRecorder(), r)
				panic(http.ErrAbortHandler)
			}
			return false
		}
	})
	for _, want := range [][2]string{
		{"UNCLEAR", "before the second account has shown that the name is its own: no answer to this"},
		{"UNCLEAR", "the second account's half was not asked"},
		{"OK", "before the second account has shown that the name is its own: refused, unauthorized"},
		{"OK", "after it has shown that, as FarCast does it after rekey --account: taken back"},
		{"OK", "an account that was closed gets no certificate"},
	} {
		if !r.line(want[0], want[1]) {
			t.Errorf("there is no line %s %q", want[0], want[1])
		}
	}
	if left := r.a.StillOpen(); len(left) != 0 || !regexp.MustCompile(`(?m)^SEEN +the first account (takes no request any more|was closed)`).MatchString(r.said) {
		t.Errorf("%d accounts are still open", len(left))
	}
	if t.Failed() {
		t.Log("\n" + r.said)
	}
}

// An authority that forgets when it is asked to has to look at the record a
// second time, and only that shows a renewal.
func TestTheGoogleTestHasTheAuthorityForget(t *testing.T) {
	forgotten := false
	r := pretend(t, allSteps, func(a *ordertest.Authority, _ *googleTest) {
		a.Before = func(w http.ResponseWriter, r *http.Request) bool {
			a.Known = len(a.Issued()) == 1 && !forgotten
			if !strings.HasPrefix(r.URL.Path, "/authz/") {
				return false
			}
			raw, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var body struct{ Payload string }
			_ = json.Unmarshal(raw, &body)
			if payload, _ := base64.RawURLEncoding.DecodeString(body.Payload); !bytes.Contains(payload, []byte(`"deactivated"`)) {
				return false
			}
			forgotten = true
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"deactivated"}`)
			return true
		}
	})
	if r.failed || !forgotten || !r.line("SEEN", "asked to forget what it saw for part 4, the authority says: yes") {
		t.Errorf("asked to forget: %v\n%s", forgotten, r.said)
	}
}

// An authority may refuse and give no reason, or go on looking for longer than
// an order may take.
func TestWhatAnOrderSays(t *testing.T) {
	refusal, slow, nowhere := &order.Error{Problem: certstatus.Refused}, &order.Error{Problem: certstatus.TooSlow}, &order.Error{Problem: certstatus.NoWay}
	invalid := &watcher{got: []answered{{what: "authorization", status: 200, state: "invalid"}}}
	named := &watcher{got: []answered{{what: "challenge", status: 200, kinds: []string{"caa"}}}}
	for _, c := range []struct {
		o    got
		want outcome
	}{
		{got{watched: named}, came},
		{got{err: refusal, watched: invalid}, refused},
		{got{err: refusal, watched: named}, refused},
		{got{err: refusal, watched: &watcher{}}, nothing},
		{got{err: slow, watched: &watcher{}}, nothing},
		{got{err: nowhere, watched: named}, nothing},
	} {
		if out := c.o.outcome(); out != c.want {
			t.Errorf("%s: %d, want %d", c.o.said(), out, c.want)
		}
	}
	if s := invalid.where(); s != "authorization 200 invalid" {
		t.Errorf("where: %s", s)
	}
}

// refuseFrom refuses every request to a path from the one with this number on.
func refuseFrom(path string, from, status int, kind string) func(http.ResponseWriter, *http.Request) bool {
	return refuseFromPrefix(path, from, status, kind)
}

func refuseFromPrefix(prefix string, from, status int, kind string) func(http.ResponseWriter, *http.Request) bool {
	n := 0
	return func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, prefix) {
			return false
		}
		if n++; n < from {
			return false
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.Header().Set("Replay-Nonce", "unused")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"type":"urn:ietf:params:acme:error:%s","status":%d}`, kind, status)
		return true
	}
}

// aStranger is a certificate that has signed nothing.
func aStranger(t *testing.T) []byte {
	key := siteKey()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "a stranger"}, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// The example of draft-ietf-acme-dns-persist-04, section 13.2.
func TestTheDigestOfTheNewestDraft(t *testing.T) {
	const want = "sha-256/5SQm7n6tPh2-PlLbCKGnViTXX5z19SCN4cPGQHSk-kw"
	if got := digestOf("example.com", "NzbLsXh8uDCcd-6MNwXF4W_7noWXFZAfHkxZsRGC9Xs", "https://ca.example/acct/123"); got != want {
		t.Errorf("%s, want %s", got, want)
	}
}
