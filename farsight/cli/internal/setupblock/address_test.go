package setupblock

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// testKey is testAddress's in the pretend project.
const testKey = "europe-west4/x0address1"

// installedWorld is the project of an instance that never published.
func installedWorld(t *testing.T, tb *testBlocks) gcloudtest.World {
	t.Helper()
	return expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
}

// holding is w with testAddress in this state.
func holding(w gcloudtest.World, a gcloudtest.Address) gcloudtest.World {
	w = w.Clone()
	w.APIs = append(w.APIs, addressAPIs...)
	w.Addresses, w.NextAddress = map[string]gcloudtest.Address{testKey: a}, 1
	return w
}

// reserved is testAddress as the first block leaves it.
var reserved = gcloudtest.Address{Address: testAddress.Address, Tier: "STANDARD", Type: "EXTERNAL", Status: gcloudtest.Reserved}

// calls are the verbs f was asked, in order.
func calls(f *gcloudtest.Fake) (verbs []string) {
	for _, c := range f.State().Log {
		verbs = append(verbs, c.Verb)
	}
	return verbs
}

// The first block, from every state that a run of it can leave behind, ends at
// the same project and prints the same line.
func TestReserveAddress(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	block := tb.blocks["reserve-address"].Text
	before := installedWorld(t, tb)
	want := holding(before, reserved)
	want.Grant("", certificateGrant.role, "serviceAccount:"+email(tb.inst.WriterAccount, tb.inst.Project), nil)

	first, worlds := chain(t, deletedModes[0], before, block, "y")
	if len(worlds) < 4 {
		t.Fatalf("the block changed the project %d times", len(worlds)-1)
	}
	for i, w := range worlds {
		f := gcloudtest.New(t, deletedModes[0].state(w))
		res := f.Run(block, "y")
		if res.Code != 0 || !strings.HasSuffix(res.Stdout, "\nReservation complete.\nPaste the next line back where you were asked for it:\na1 203.0.113.1 x0address1\n") {
			t.Fatalf("from step %d (exit %d):\n%s%s", i, res.Code, res.Stdout, res.Stderr)
		}
		sameWorld(t, "after the block", f.State().World, want)
		if got, err := CheckAddressLine(lastLine(res.Stdout), testAddress.Name); err != nil || got != (AddressLine{testAddress.Name, testAddress.Address}) {
			t.Errorf("its line gives %+v, %v", got, err)
		}
	}
	if !strings.Contains(first.Stdout, "address: reserved\n") {
		t.Errorf("the first run says\n%s", first.Stdout)
	}
	f := gcloudtest.New(t, deletedModes[0].state(before))
	if res := f.Run(block, "n"); res.Code != 1 || len(f.State().Log) != 0 {
		t.Errorf("after a no: exit %d, %d calls", res.Code, len(f.State().Log))
	}
}

// What the first block says when something is refused. It prints the line only
// when everything it promises is there.
func TestReserveAddressRefused(t *testing.T) {
	t.Parallel()
	const (
		read, create, bind = "compute addresses describe", "compute addresses create", "projects add-iam-policy-binding"
		notYet             = "address: not read yet. It is reserved and costs money. Paste this block again in a minute.\n"
		notOurs            = "address: one with this name is there, and it is not a public address of the Standard tier."
	)
	with := func(change func(*gcloudtest.Address)) *gcloudtest.Address {
		a := reserved
		change(&a)
		return &a
	}
	for _, c := range []struct {
		name     string
		there    *gcloudtest.Address
		refusals []gcloudtest.Refusal
		says     string
		never    string // a verb that is not called
		complete bool
	}{
		{"a service is refused", nil, []gcloudtest.Refusal{{Verb: "services enable", Arg: "publicca", Message: "no"}}, "Stopped before creating anything.\n", create, false},
		{"the read fails", nil, []gcloudtest.Refusal{{Verb: read, Message: "no"}}, "address: not read. Stopped: no address was reserved.\n", create, false},
		{"another thing is not found", nil, []gcloudtest.Refusal{{Verb: read, Message: "The resource 'projects/probe-project-1' was not found"}}, "address: not read. Stopped: no address was reserved.\n", create, false},
		{"the read fails once", nil, []gcloudtest.Refusal{{Verb: read, Times: 1, Message: "no"}}, "address: reserved\n", "", true},
		{"no Standard tier here", nil, []gcloudtest.Refusal{{Verb: create, Message: "STANDARD network tier is not supported in this region"}}, "address: the message names the network tier.", "", false},
		{"a limit", nil, []gcloudtest.Refusal{{Verb: create, Message: "Quota limit 'STATIC_ADDRESSES' has been exceeded"}}, "address: refused; the message names no policy; the message names a limit\n", "", false},
		{"made, and reported as failed", nil, []gcloudtest.Refusal{{Verb: create, Message: "timed out", Applied: true}}, "address: reserved\n", "", true},
		{"it has no number yet", with(func(a *gcloudtest.Address) { a.Address, a.Status = "", gcloudtest.Reserving }), nil, notYet, create, false},
		{"the dearer tier", with(func(a *gcloudtest.Address) { a.Tier = "PREMIUM" }), nil, notOurs, create, false},
		{"an internal one", with(func(a *gcloudtest.Address) { a.Type = "INTERNAL" }), nil, notOurs, create, false},
		{"in use already", with(func(a *gcloudtest.Address) { a.Status = gcloudtest.InUse }), nil, "address: exists\n", create, true},
		{"the right is refused", nil, []gcloudtest.Refusal{{Verb: bind, Message: "no"}}, "writer grant roles/publicca.externalAccountKeyCreator: refused; the message names no policy\nStopped: no address was reserved.\n", create, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tb := newTestBlocks(t)
			w := installedWorld(t, tb)
			if c.there != nil {
				w = holding(w, *c.there)
			}
			st := deletedModes[0].state(w)
			st.Refusals = c.refusals
			f := gcloudtest.New(t, st)
			res := f.Run(tb.blocks["reserve-address"].Text, "y")
			if !strings.Contains(res.Stdout, c.says) || (res.Code == 0) != c.complete || strings.Contains(res.Stdout, "\n"+AddressLineTag+" ") != c.complete {
				t.Errorf("exit %d:\n%s%s", res.Code, res.Stdout, res.Stderr)
			}
			// It stops at the first reason, and does not go on to another.
			if c.says != notYet && strings.Contains(res.Stdout, notYet) {
				t.Errorf("it went on after it had stopped:\n%s", res.Stdout)
			}
			if c.never != "" && slices.Contains(calls(f), c.never) {
				t.Errorf("it called %q", c.never)
			}
			if c.there != nil || c.complete {
				return
			}
			// Pasted again when nothing is refused any more, it is complete.
			f.Update(func(st *gcloudtest.State) { st.Refusals = nil })
			if res = f.Run(tb.blocks["reserve-address"].Text, "y"); res.Code != 0 || lastLine(res.Stdout) != "a1 203.0.113.1 x0address1" {
				t.Errorf("the second paste: exit %d\n%s", res.Code, res.Stdout)
			}
		})
	}
}

// The second block gives back the instance's own address and nothing else, and
// only when no name leads there.
func TestReturnAddress(t *testing.T) {
	t.Parallel()
	const (
		del      = "compute addresses delete"
		complete = "\nReturn of the address complete.\n"
	)
	with := func(change func(*gcloudtest.Address)) *gcloudtest.Address {
		a := reserved
		change(&a)
		return &a
	}
	for _, c := range []struct {
		name     string
		there    *gcloudtest.Address
		names    map[string][]string
		refusals []gcloudtest.Refusal
		says     string
		kept     bool
	}{
		{"nothing leads there", &reserved, nil, nil, "names: none leads to this address\naddress: given back" + complete, false},
		{"it is gone already", nil, nil, nil, "address: absent" + complete, false},
		{"the names lead elsewhere", &reserved, map[string][]string{"example.org": {"203.0.113.10", "3.203.0.113"}, "other.example": {testAddress.Address}}, nil, "address: given back" + complete, false},
		{"a name still leads there", &reserved, map[string][]string{"www.example.org": {"198.51.100.7", testAddress.Address}}, nil, "www.example.org: still leads to this address\nStopped: the address is kept.", true},
		{"both do", &reserved, map[string][]string{"www.example.org": {testAddress.Address}, "example.org": {testAddress.Address}}, nil, "example.org: still leads to this address\nwww.example.org: still leads to this address\nStopped", true},
		{"a name cannot be looked up", &reserved, map[string][]string{"www.example.org": {gcloudtest.Unseen}}, nil, "www.example.org: could not be looked up\nStopped: the address is kept, because", true},
		{"one leads there and one cannot be looked up", &reserved, map[string][]string{"www.example.org": {gcloudtest.Unseen}, "example.org": {testAddress.Address}}, nil, "example.org: still leads to this address\nwww.example.org: could not be looked up\nStopped: the address is kept. Take", true},
		{"the dearer tier", with(func(a *gcloudtest.Address) { a.Tier = "PREMIUM" }), nil, nil, "it is not a public address of the Standard tier. It is kept", true},
		{"another number", with(func(a *gcloudtest.Address) { a.Address = "203.0.113.9" }), nil, nil, "its number is another. It is kept", true},
		{"in use", with(func(a *gcloudtest.Address) { a.Status = gcloudtest.InUse }), nil, nil, "address: still in use; kept.", true},
		{"the read fails", &reserved, nil, []gcloudtest.Refusal{{Verb: "compute addresses describe", Message: "no"}}, "address: not read; kept\nReturn of the address not complete", true},
		{"the delete is refused", &reserved, nil, []gcloudtest.Refusal{{Verb: del, Message: "Constraint constraints/compute.x violated"}}, "address: refused by policy: compute.x\nReturn of the address not complete", true},
		{"it worked and said it did not", &reserved, nil, []gcloudtest.Refusal{{Verb: del, Message: "timed out", Applied: true}}, "address: given back" + complete, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tb := newTestBlocks(t)
			w := holding(installedWorld(t, tb), reserved)
			if delete(w.Addresses, testKey); c.there != nil {
				w.Addresses[testKey] = *c.there
			}
			other := reserved
			other.Address = "203.0.113.77"
			w.Addresses["europe-west4/bystander"] = other
			st := deletedModes[0].state(w)
			st.Refusals = c.refusals
			f := gcloudtest.New(t, st)
			f.SetNames(c.names)
			res := f.Run(tb.blocks["return-address"].Text, "y")
			if !strings.Contains(res.Stdout, c.says) || (res.Code == 0) != strings.HasSuffix(c.says, complete) {
				t.Errorf("exit %d:\n%s%s", res.Code, res.Stdout, res.Stderr)
			}
			want := w.Clone()
			if !c.kept {
				delete(want.Addresses, testKey)
			}
			sameWorld(t, "after the block", f.State().World, want)
			if c.kept && c.refusals == nil && slices.Contains(calls(f), del) {
				t.Error("it tried to delete an address that it must keep")
			}
		})
	}
}

// The names are not always known, and neither is the number: `release` may not
// be able to read the record, and an address whose line never came back costs
// money too.
func TestReturnAddressWithLessKnown(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for _, c := range []struct {
		name  string
		a     PublicAddress
		known bool
		asks  bool // that nobody looked at the names
	}{
		{"nothing was ever open", testAddress, true, false},
		{"the names are not known", testAddress, false, true},
		{"the number is not known", unreserved(testAddress), true, false},
	} {
		b, err := ReturnAddress(tb.inst, c.a, nil, c.known)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		f := gcloudtest.New(t, deletedModes[0].state(holding(installedWorld(t, tb), reserved)))
		res := f.Run(b.Text, "y")
		complete(t, c.name, res, "Return of the address")
		if _, there := f.State().World.Addresses[testKey]; there {
			t.Errorf("%s: the address is still there", c.name)
		}
		if strings.Contains(res.Stdout, "names:") || strings.Contains(b.Text, "this block looks at none of them") != c.asks {
			t.Errorf("%s:\n%s", c.name, res.Stdout)
		}
	}
	if _, err := ReturnAddress(tb.inst, testAddress, testNames, false); !errors.Is(err, ErrInput) {
		t.Errorf("names that are given and not known: %v", err)
	}
	if _, err := ReturnAddress(tb.inst, unreserved(testAddress), testNames, true); !errors.Is(err, ErrInput) {
		t.Errorf("names that lead to an unknown number: %v", err)
	}
}

// The program itself, in a real Python whose socket module answers as this test
// says. No name is asked for.
func TestTheProgramThatLooksNamesUp(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 here")
	}
	for answer, want := range map[string]struct {
		out  string
		code int
	}{
		"return [(2, 1, 6, '', ('203.0.113.1', 0)), (2, 1, 6, '', ('198.51.100.7', 0))]":  {"203.0.113.1\n198.51.100.7\n", 0},
		"raise socket.gaierror(socket.EAI_NONAME, 'no such name')":                        {"", 0},
		"raise socket.gaierror(getattr(socket, 'EAI_NODATA', socket.EAI_NONAME), 'none')": {"", 0},
		"raise socket.gaierror(socket.EAI_AGAIN, 'try again')":                            {"", 3},
		"raise socket.gaierror(socket.EAI_FAIL, 'failed')":                                {"", 3},
		"raise OSError('something else')":                                                 {"", 1},
	} {
		// "lookup" stands for the name that the block gives as the first argument.
		program := "import socket\ndef answer(name, port, family, kind):\n    assert (name, port, family, kind) == ('lookup.example.', None, socket.AF_INET, socket.SOCK_STREAM)\n    " + answer + "\nsocket.getaddrinfo = answer\n" + lookupName
		cmd := exec.Command(python, "-I", "-c", program, "lookup.example")
		out, err := cmd.Output()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		if code := cmd.ProcessState.ExitCode(); string(out) != want.out || code != want.code {
			t.Errorf("%s: exit %d, %q", answer, code, out)
		}
	}
}

// Whoever shows the first block tells Release's and Abandon's about it, and
// they take the right back. They never name it otherwise.
func TestTeardownsTakeTheCertificateRight(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for name, render := range map[string]func(Instance) (Block, error){
		"release": func(i Instance) (Block, error) {
			return Release(i, append(providerIDs(tb.dev), providerIDs(tb.other)...))
		},
		"abandon": func(i Instance) (Block, error) { return Abandon(i, tb.dev) },
	} {
		inst := tb.inst
		plain, err := render(inst)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(plain.Text, "publicca") {
			t.Errorf("%s names the certificate service for an instance that never had it", name)
		}
		inst.CertificateGrant = true
		b, err := render(inst)
		if err != nil {
			t.Fatal(err)
		}
		member := "serviceAccount:" + email(inst.WriterAccount, inst.Project)
		w := holding(installedWorld(t, tb), reserved)
		for _, had := range []bool{false, true} {
			if had {
				w.Grant("", certificateGrant.role, member, nil)
			}
			f := gcloudtest.New(t, deletedModes[0].state(w))
			complete(t, name, f.Run(b.Text, "y"), "Teardown")
			after := f.State().World
			for _, binding := range after.Policy {
				if binding.Role == certificateGrant.role {
					t.Errorf("%s leaves %v", name, binding)
				}
			}
			if _, there := after.Addresses[testKey]; !there {
				t.Errorf("%s gave the address back", name)
			}
		}
	}
}

// What a block cannot be rendered from is refused, by the field's name and
// never with its value.
func TestAddressBlocksRefuseTheirInput(t *testing.T) {
	inst := testInstance(t)
	const secret = "Zz!value"
	for field, change := range map[string]func(*Instance, *PublicAddress){
		"Instance.Project":       func(i *Instance, _ *PublicAddress) { i.Project = secret },
		"PublicAddress.Name":     func(_ *Instance, a *PublicAddress) { a.Name = secret },
		"PublicAddress.Region":   func(_ *Instance, a *PublicAddress) { a.Region = secret },
		"PublicAddress.Address":  func(_ *Instance, a *PublicAddress) { a.Address = secret },
		"Instance.WriterAccount": func(i *Instance, _ *PublicAddress) { i.WriterAccount = secret },
	} {
		for name, render := range map[string]func(Instance, PublicAddress) error{
			"reserve": func(i Instance, a PublicAddress) error {
				if field != "PublicAddress.Address" {
					a = unreserved(a)
				}
				_, err := ReserveAddress(i, a)
				return err
			},
			"return": func(i Instance, a PublicAddress) error { _, err := ReturnAddress(i, a, testNames, true); return err },
		} {
			i, a := inst, testAddress
			change(&i, &a)
			err := render(i, a)
			if !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), field) || strings.Contains(err.Error(), secret) {
				t.Errorf("%s with a wrong %s: %v", name, field, err)
			}
		}
	}
	noWriter := inst
	noWriter.WriterAccount = ""
	if _, err := ReserveAddress(noWriter, unreserved(testAddress)); !errors.Is(err, ErrInput) {
		t.Errorf("reserve without a writer: %v", err)
	}
	if _, err := ReturnAddress(noWriter, testAddress, nil, true); err != nil {
		t.Errorf("return needs no writer: %v", err)
	}
	long := strings.Repeat("a", 64)
	for _, n := range []string{"", "a", "A", "-a.example", "a..example", "example.org.", "Example.org", "a b.example", long + ".example",
		strings.Repeat("a.", 126) + "ab", "$(id).example", "exam_ple.org"} {
		if _, err := ReturnAddress(inst, testAddress, []string{"example.org", n}, true); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "names[1]") || (n != "" && len(n) > 1 && strings.Contains(err.Error(), n)) {
			t.Errorf("the hostname %q: %v", n, err)
		}
	}
	for _, n := range []string{"", "1a", "A", "a-", "a_b", long} {
		if _, err := ReserveAddress(inst, PublicAddress{Name: n, Region: "europe-west4"}); !errors.Is(err, ErrInput) {
			t.Errorf("the name %q was accepted", n)
		}
	}
	for _, n := range []string{"a", "a-b", long[:63]} {
		if _, err := ReserveAddress(inst, PublicAddress{Name: n, Region: "europe-west4"}); err != nil {
			t.Errorf("the name %q: %v", n, err)
		}
	}
}

// The line that is pasted back. A refusal names the field, and never the value.
func TestCheckAddressLine(t *testing.T) {
	const name = "x0address1"
	for _, line := range []string{"a1 203.0.113.1 x0address1", "a1 203.0.113.1 x0address1\n"} {
		if got, err := CheckAddressLine(line, name); err != nil || got != (AddressLine{name, "203.0.113.1"}) {
			t.Errorf("%q: %+v, %v", line, got, err)
		}
	}
	for _, c := range []struct{ line, field, reason string }{
		{"", FieldLine, ReasonAbsent},
		{"a1 203.0.113.1 x0address1\r", FieldLine, ReasonShape},
		{"a1  x0address1", FieldFields, ReasonShape},
		{" a1 203.0.113.1 x0address1", FieldFields, ReasonShape},
		{"a2 203.0.113.1 x0address1", FieldTag, ReasonShape},
		{SetupLineTag + " 203.0.113.1 x0address1", FieldTag, ReasonOtherLine},
		{"a1 203.0.113.1", FieldFields, ReasonCount},
		// A line that was copied without its end.
		{"a1 203.0.113", FieldFields, ReasonCount},
		{"a1 203.0.113.1 x0address", FieldAddressName, ReasonMismatch},
		{"a1 203.0.113.1 x0address1 more", FieldFields, ReasonCount},
		{"a1 203.0.113.1 -", FieldAddressName, ReasonAbsent},
		{"a1 203.0.113.1 X0address1", FieldAddressName, ReasonShape},
		{"a1 203.0.113.1 y0address1", FieldAddressName, ReasonMismatch},
		{"a1 - x0address1", FieldAddress, ReasonAbsent},
		{"a1 203.0.113.01 x0address1", FieldAddress, ReasonShape},
		{"a1 10.0.0.1 x0address1", FieldAddress, ReasonShape},
		{"a1 127.0.0.1 x0address1", FieldAddress, ReasonShape},
		{"a1 0.0.0.0 x0address1", FieldAddress, ReasonShape},
		{"a1 224.0.0.1 x0address1", FieldAddress, ReasonShape},
		{"a1 2001:db8::1 x0address1", FieldAddress, ReasonShape},
		{"a1 ::ffff:203.0.113.1 x0address1", FieldAddress, ReasonShape},
	} {
		got, err := CheckAddressLine(c.line, name)
		var le *LineError
		if !errors.As(err, &le) || le.Line != LineAddress || le.Field != c.field || le.Reason != c.reason || got != (AddressLine{}) {
			t.Errorf("%q: %+v, %v", c.line, got, err)
			continue
		}
		for _, w := range []string{"203.0", "10.0.0.1", "0address1"} {
			if strings.Contains(err.Error(), w) {
				t.Errorf("%q: the refusal repeats it: %v", c.line, err)
			}
		}
	}
	if _, err := CheckAddressLine("a1 203.0.113.1 x0address1", "Zz!"); !errors.Is(err, ErrInput) || strings.Contains(err.Error(), "Zz!") {
		t.Errorf("a name that is none: %v", err)
	}
	// The other lines tell this one apart too.
	if _, err := ParseSetupLine("a1 203.0.113.1 x0address1"); err == nil || !strings.Contains(err.Error(), "another kind") {
		t.Errorf("as a setup line: %v", err)
	}
}
