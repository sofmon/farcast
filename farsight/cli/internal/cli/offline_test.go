package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// askedNames are the host names this package's tests asked a name server for.
// None may: every name farcast sends to is a provider's, so a test that looks
// one up is about to send that provider a request.
var askedNames struct {
	sync.Mutex
	names map[string]bool
}

// errTestsStayHere is what a lookup is refused with. As an OpError it ends
// the lookup: Go's resolver, with StrictErrors, does not go on to try the name
// under the domains of the network this machine is in.
var errTestsStayHere = &net.OpError{Op: "lookup", Err: errors.New("this package's tests look up no name outside this machine")}

// keepTestsHere has every lookup of a name that is not in this machine's own
// hosts file refused at once and noted, for reportAskedNames. A dial of a
// provider's endpoint starts with one, whatever client makes it. An address
// given as a number is not looked up and not seen here.
func keepTestsHere() {
	net.DefaultResolver = &net.Resolver{PreferGo: true, StrictErrors: true,
		Dial: func(context.Context, string, string) (net.Conn, error) { return askedServer{}, nil }}
}

// askedServer is the name server keepTestsHere's resolver asks: it notes the
// name in the one query it is sent, and answers nothing.
type askedServer struct{ net.Conn }

func (askedServer) Write(b []byte) (int, error) {
	name := "a name in a query that could not be read"
	var p dnsmessage.Parser
	if len(b) > 2 { // a query over a stream has its length before it
		if _, err := p.Start(b[2:]); err == nil {
			if q, err := p.Question(); err == nil {
				name = strings.TrimSuffix(q.Name.String(), ".")
			}
		}
	}
	askedNames.Lock()
	defer askedNames.Unlock()
	if askedNames.names == nil {
		askedNames.names = map[string]bool{}
	}
	askedNames.names[name] = true
	return 0, errTestsStayHere
}

func (askedServer) Read([]byte) (int, error)    { return 0, errTestsStayHere }
func (askedServer) SetDeadline(time.Time) error { return nil }
func (askedServer) Close() error                { return nil }

// swapAskedNames replaces what keepTestsHere's resolver noted, for a test of
// it, and returns what was there.
func swapAskedNames(names map[string]bool) map[string]bool {
	askedNames.Lock()
	defer askedNames.Unlock()
	saved := askedNames.names
	askedNames.names = names
	return saved
}

// reportAskedNames writes the names the tests asked for, and says whether
// there were any.
func reportAskedNames(w io.Writer) bool {
	askedNames.Lock()
	defer askedNames.Unlock()
	if len(askedNames.names) == 0 {
		return false
	}
	_, _ = fmt.Fprintf(w, "FAIL: a test tried to reach another machine, and was stopped before anything was sent: %s\n",
		strings.Join(slices.Sorted(maps.Keys(askedNames.names)), ", "))
	return true
}

// A stored key's own token source, whose endpoint is Google's, is stopped at
// the name, with nothing sent, and noted: the guard sees what it is there
// for.
func TestNoTestReachesAnotherMachine(t *testing.T) {
	saved := swapAskedNames(nil)
	defer swapAskedNames(saved)

	key, err := installKeyJSON()
	if err != nil {
		t.Fatal(err)
	}
	cred, err := kube.ParseServiceAccountJSON(key)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := kube.TokenSourceFor(cred, kube.ScopesRegistry)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := tokens.Token(t.Context()); !errors.Is(err, kube.ErrUnreachable) {
		t.Errorf("a stored key's mint = %v; want it stopped before it left this machine", err)
	}
	var said strings.Builder
	if !reportAskedNames(&said) || !strings.Contains(said.String(), "oauth2.googleapis.com") {
		t.Errorf("the report does not name where the mint was going: %q", said.String())
	}
	if code := finishTests(0, io.Discard); code != 1 {
		t.Errorf("the package ends with %d although a test tried to leave this machine", code)
	}
	if _, err := net.DefaultResolver.LookupHost(t.Context(), "localhost"); err != nil {
		t.Errorf("this machine's own name is refused too: %v", err)
	}
	if names := swapAskedNames(nil); len(names) != 1 {
		t.Errorf("%d names were noted; want the one", len(names))
	}
	var quiet strings.Builder
	if reportAskedNames(&quiet) || quiet.Len() != 0 {
		t.Errorf("with no name asked for, the report says %q", quiet.String())
	}
}
