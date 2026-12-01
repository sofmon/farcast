package setupblock

import (
	"bytes"
	"encoding/pem"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
)

// The guide's Block is rendered from its steps: its text is renderGuide's of
// them, each step numbered with its title, its prose and each value after
// its label; and its digest is its text's.
func TestConsoleGuideBlockIsItsSteps(t *testing.T) {
	tb := newTestBlocks(t)
	g := tb.guide
	if g.Block != newBlock(renderGuide(tb.inst.Project, g.Steps)) {
		t.Fatal("the guide's block is not rendered from its steps")
	}
	for i, st := range g.Steps {
		if st.Title == "" || st.Prose == "" {
			t.Errorf("step %d has no title or no prose", i+1)
		}
		head := "\n" + strconv.Itoa(i+1) + ". " + st.Title + "\n" + st.Prose + "\n"
		if !strings.Contains(g.Block.Text, head) {
			t.Errorf("step %d is not in the text as rendered", i+1)
		}
		for _, v := range st.Values {
			if v.Label == "" || v.Value == "" || strings.TrimSpace(v.Value) != v.Value || !strings.Contains(g.Block.Text, v.Label+":\n"+v.Value+"\n") {
				t.Errorf("step %d's value %q is empty, has space around it, or is not in the text after its label", i+1, v.Label)
			}
		}
	}
	// A change to a step changes the text and the digest.
	steps := slices.Clone(g.Steps)
	steps[0].Values = []GuideValue{{Label: "Project ID", Value: "another-project"}}
	if newBlock(renderGuide(tb.inst.Project, steps)).SHA256 == g.Block.SHA256 {
		t.Error("the guide's digest does not follow its steps")
	}
}

// The guide's values are public material from its inputs alone: the
// project, the APIs, the pool, each provider with its anchor's certificate
// (decoding to the anchor's DER), D3's mapping and each role's condition, the
// three accounts' IDs and emails, the roles of the role table, the storage
// condition's title and expression, and each role's principal, which, with
// the number put in, is devicekey's. Every one of them is there, and no
// other.
func TestConsoleGuideCarriesOnlyPublicValues(t *testing.T) {
	tb := newTestBlocks(t)
	inst := tb.inst
	google, expression, _ := strings.Cut(devicekey.AttributeMapping, "=")
	want := map[string]bool{
		inst.Project: true, inst.Pool: true, inst.ReaderAccount: true, inst.WriterAccount: true, inst.NodeAccount: true,
		inst.ConditionTitle: true, storageExpression(inst.BucketPrefix): true, google: true, expression: true, bindingRole: true,
	}
	for _, a := range []account{readerAccount, writerAccount, nodeAccount} {
		want[email(a.id(inst), inst.Project)] = true
	}
	for _, api := range setupAPIs {
		want[api] = true
	}
	for _, g := range roleTable {
		want[g.role] = true
	}
	const number = "123456789012"
	anchors := map[string][]byte{}
	for _, a := range tb.dev.Roles {
		want[a.Provider] = true
		want[devicekey.AttributeCondition(a.RoleID)] = true
		p, err := devicekey.Principal(number, inst.Pool, a.RoleID)
		if err != nil {
			t.Fatal(err)
		}
		want[p] = true
		anchors[a.Provider] = a.AnchorDER
	}
	seen := map[string]bool{}
	var provider string
	for _, st := range tb.guide.Steps {
		for _, v := range st.Values {
			value := v.Value
			switch v.Label {
			case "Provider ID":
				provider = value
			case "Trust anchor":
				blk, rest := pem.Decode([]byte(value))
				if blk == nil || blk.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 || !bytes.Equal(blk.Bytes, anchors[provider]) {
					t.Errorf("the guide's trust anchor for a provider is not that provider's anchor")
				}
				continue
			case "Principal":
				value = strings.Replace(value, ProjectNumberPlaceholder, number, 1)
			}
			if !want[value] {
				t.Errorf("the guide's %q is not a value from its inputs: %q", v.Label, v.Value)
			}
			seen[value] = true
			if strings.Contains(value, "PRIVATE") {
				t.Error("the guide holds a private key")
			}
		}
	}
	for v := range want {
		if !seen[v] {
			t.Errorf("the guide does not give %q", v)
		}
	}
}

// The guide says what its route does not do: it makes no Workload Identity
// check, which the block makes, and the block's no leaves the APIs enabled;
// and to copy only what the human's own installer shows.
func TestConsoleGuideSaysWhatItDoesNot(t *testing.T) {
	tb := newTestBlocks(t)
	first := tb.guide.Steps[0].Prose
	for _, s := range []string{"no Workload Identity check", "leaves the APIs enabled", "Copy only what your own installer shows"} {
		if !strings.Contains(first, s) {
			t.Errorf("the guide's first step does not say %q", s)
		}
	}
	if tb.guide.Steps[numberStep-1].Title != "Note the project number" {
		t.Errorf("step %d is %q, which the principals' prose names as the number's", numberStep, tb.guide.Steps[numberStep-1].Title)
	}
}

// D3: the guide sets no display name and no description, as the block sets
// none; the read-back refuses a provider that has a display name. Every step
// that creates the pool, a provider or the accounts says to leave both empty,
// and to use the block where a form will not save without a name; no step
// says to set a name.
func TestConsoleGuideSetsNoName(t *testing.T) {
	tb := newTestBlocks(t)
	for _, dev := range []Device{tb.dev, tb.reader} {
		guide, err := ConsoleGuide(tb.inst, dev)
		if err != nil {
			t.Fatal(err)
		}
		creating := 0
		for i, st := range guide.Steps {
			prose := strings.ToLower(st.Prose)
			for _, bad := range []string{"name to", "set the name", "set its name", "its name to the same"} {
				if strings.Contains(prose, bad) {
					t.Errorf("step %d (%s) says %q: the guide sets a name", i+1, st.Title, bad)
				}
			}
			if !strings.HasPrefix(st.Title, "Create the pool") && !strings.HasPrefix(st.Title, "Add the ") &&
				!strings.HasPrefix(st.Title, "Create the three service accounts") {
				continue
			}
			creating++
			for _, want := range []string{"name and its description empty", "If the form will not save with the name empty, stop here and use the Cloud Shell block instead."} {
				if !strings.Contains(st.Prose, want) {
					t.Errorf("step %d (%s) does not say %q", i+1, st.Title, want)
				}
			}
			if strings.HasPrefix(st.Title, "Add the ") && !strings.Contains(st.Prose, providerNoNameProse) {
				t.Errorf("step %d (%s) does not say the check refuses a provider's name", i+1, st.Title)
			}
		}
		if want := 2 + len(dev.Roles); creating != want {
			t.Errorf("%d steps create the pool, a provider or the accounts, want %d", creating, want)
		}
	}
}

// The guide follows the block's order, but for the grants, and the role
// table: the APIs, the number, the pool, a provider per role, the accounts,
// each account's project roles as the table gives them, granted to that
// account alone (the storage condition with the writer's), the writer's
// serviceAccountUser on the node account alone, a binding per role on its
// own account, and the number back. A reader-only device has one provider
// and one binding.
func TestConsoleGuideFollowsTheRoleTable(t *testing.T) {
	tb := newTestBlocks(t)
	var titles []string
	for _, st := range tb.guide.Steps {
		titles = append(titles, st.Title)
	}
	want := []string{
		"Open the project", "Enable the APIs", "Note the project number", "Create the pool",
		"Add the reader provider", "Add the writer provider", "Create the three service accounts",
		"Grant the writer account its project roles", "Grant the reader account its project roles", "Grant the node account its project roles",
		"Let the writer account act as the node account alone",
		"Bind the reader principal on the reader account", "Bind the writer principal on the writer account",
		"Give the installer the project number",
	}
	if !slices.Equal(titles, want) {
		t.Errorf("the guide's steps are\n%q\nwant\n%q", titles, want)
	}
	for _, st := range tb.guide.Steps {
		var a account
		switch st.Title {
		case "Grant the writer account its project roles":
			a = writerAccount
		case "Grant the reader account its project roles":
			a = readerAccount
		case "Grant the node account its project roles":
			a = nodeAccount
		default:
			continue
		}
		var roles, wantRoles, principals []string
		for _, v := range st.Values {
			switch {
			case strings.HasPrefix(v.Label, "Role ("):
				roles = append(roles, v.Value)
			case v.Label == "Principal":
				principals = append(principals, v.Value)
			}
		}
		// The roles go to the step's own account, and to no other.
		if want := email(a.id(tb.inst), tb.inst.Project); len(st.Values) == 0 || st.Values[0] != (GuideValue{Label: "Principal", Value: want}) ||
			!slices.Equal(principals, []string{want}) {
			t.Errorf("%q grants its roles to %q, want the %s account alone", st.Title, principals, a.word())
		}
		conditional := false
		for _, g := range roleTable {
			if g.member == a && g.on == onProject {
				wantRoles = append(wantRoles, g.role)
				conditional = conditional || g.conditional
			}
		}
		if !slices.Equal(roles, wantRoles) {
			t.Errorf("%q grants %v, want %v", st.Title, roles, wantRoles)
		}
		hasCond := slices.ContainsFunc(st.Values, func(v GuideValue) bool { return v.Label == "Condition expression" })
		if hasCond != conditional {
			t.Errorf("%q: a condition %v, want %v", st.Title, hasCond, conditional)
		}
	}
	for i, a := range tb.dev.Roles {
		st := tb.guide.Steps[11+i]
		own := email(tb.inst.ReaderAccount, tb.inst.Project)
		if a.Role == devicekey.Writer {
			own = email(tb.inst.WriterAccount, tb.inst.Project)
		}
		if st.Values[0].Value != own || !strings.HasSuffix(st.Values[1].Value, "/subject/"+a.RoleID.Hex()) || st.Values[2].Value != bindingRole {
			t.Errorf("%q does not bind the %s's principal on its own account", st.Title, a.Role)
		}
	}
	g, err := ConsoleGuide(tb.inst, tb.reader)
	if err != nil {
		t.Fatal(err)
	}
	providers, binds := 0, 0
	for _, st := range g.Steps {
		if strings.HasPrefix(st.Title, "Add the ") {
			providers++
		}
		if strings.HasPrefix(st.Title, "Bind the ") {
			binds++
		}
	}
	if providers != 1 || binds != 1 {
		t.Errorf("a reader-only device's guide adds %d providers and %d bindings, want 1 and 1", providers, binds)
	}
}
