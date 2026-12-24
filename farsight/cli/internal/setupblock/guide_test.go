package setupblock

import (
	"bytes"
	"encoding/pem"
	"regexp"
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
	for name, g := range tb.guides() {
		if g.Block != newBlock(renderGuide(tb.inst.Project, g.Steps)) {
			t.Fatalf("%s's block is not rendered from its steps", name)
		}
		for i, st := range g.Steps {
			if st.Title == "" || st.Prose == "" {
				t.Errorf("%s: step %d has no title or no prose", name, i+1)
			}
			head := "\n" + strconv.Itoa(i+1) + ". " + st.Title + "\n" + st.Prose + "\n"
			if !strings.Contains(g.Block.Text, head) {
				t.Errorf("%s: step %d is not in the text as rendered", name, i+1)
			}
			for _, v := range st.Values {
				if v.Label == "" || v.Value == "" || strings.TrimSpace(v.Value) != v.Value || !strings.Contains(g.Block.Text, v.Label+":\n"+v.Value+"\n") {
					t.Errorf("%s: step %d's value %q is empty, has space around it, or is not in the text after its label", name, i+1, v.Label)
				}
			}
		}
		// A change to a step changes the text and the digest.
		steps := slices.Clone(g.Steps)
		steps[0].Values = []GuideValue{{Label: "Project ID", Value: "another-project"}}
		if newBlock(renderGuide(tb.inst.Project, steps)).SHA256 == g.Block.SHA256 {
			t.Errorf("%s's digest does not follow its steps", name)
		}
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
	for name, g := range tb.guides() {
		seen := map[string]bool{}
		var provider string
		for _, st := range g.Steps {
			for _, v := range st.Values {
				value := v.Value
				switch v.Label {
				case "Provider ID":
					provider = value
				case "Trust anchor":
					blk, rest := pem.Decode([]byte(value))
					if blk == nil || blk.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 || !bytes.Equal(blk.Bytes, anchors[provider]) {
						t.Errorf("%s's trust anchor for a provider is not that provider's anchor", name)
					}
					continue
				case "Principal":
					value = strings.Replace(value, ProjectNumberPlaceholder, number, 1)
				}
				if !want[value] {
					t.Errorf("%s's %q is not a value from its inputs: %q", name, v.Label, v.Value)
				}
				seen[value] = true
				if strings.Contains(value, "PRIVATE") {
					t.Errorf("%s holds a private key", name)
				}
			}
		}
		for v := range want {
			if !seen[v] {
				t.Errorf("%s does not give %q", name, v)
			}
		}
	}
}

// The guide says what its route does not do: it makes no Workload Identity
// check, which the block makes, and the block's no leaves the APIs enabled;
// and to copy only what the human's own installer shows. Every step that names
// another by its number names the one that notes the project's number, in the
// guide that makes the project too, where two steps come before it.
func TestConsoleGuideSaysWhatItDoesNot(t *testing.T) {
	tb := newTestBlocks(t)
	named := regexp.MustCompile(`\bsteps? ([0-9]+)`)
	for name, g := range tb.guides() {
		first := g.Steps[slices.IndexFunc(g.Steps, func(st GuideStep) bool { return st.Title == "Open the project" })].Prose
		for _, s := range []string{"no Workload Identity check", "leaves the APIs enabled", "Copy only what your own installer shows"} {
			if !strings.Contains(first, s) {
				t.Errorf("%s does not say %q where the project is opened", name, s)
			}
		}
		number := strconv.Itoa(1 + slices.IndexFunc(g.Steps, func(st GuideStep) bool { return st.Title == "Note the project number" }))
		mentions := 0
		for i, st := range g.Steps {
			for _, m := range named.FindAllStringSubmatch(st.Title+" "+st.Prose, -1) {
				mentions++
				if m[1] != number || strconv.Itoa(i+1) == number {
					t.Errorf("%s: step %d (%s) names step %s, and the project's number is noted in step %s", name, i+1, st.Title, m[1], number)
				}
			}
			if asks := strings.Contains(st.Prose, ProjectNumberPlaceholder) || strings.HasPrefix(st.Title, "Give the installer"); asks != strings.Contains(st.Prose, "step "+number) {
				t.Errorf("%s: step %d (%s) needs the project's number, or not, and names the step it is noted in, or not", name, i+1, st.Title)
			}
		}
		// The two bindings, and the last step.
		if mentions != 3 {
			t.Errorf("%s names a step by its number %d times, want 3", name, mentions)
		}
	}
}

// ConsoleGuideNewProject is ConsoleGuide after two steps of its own, whichever
// device it is for: make the project, whose name is its ID, as gcloud makes
// it, and link it to billing. From the third step on it is ConsoleGuide's
// text, to the byte, but for the number of the step that notes the project's
// number, and for "in the project" where the first of them says that the block
// has created nothing: this guide's block has made the project by then. The two
// steps give the human the ID to copy and nothing else, and
// say that it is set exactly and never changed afterwards.
func TestConsoleGuideNewProjectIsTheGuideAfterTwoSteps(t *testing.T) {
	tb := newTestBlocks(t)
	for name, dev := range map[string]Device{"a writer-capable device": tb.dev, "a reader-only device": tb.reader} {
		old, err := ConsoleGuide(tb.inst, dev)
		if err != nil {
			t.Fatal(err)
		}
		g, err := ConsoleGuideNewProject(tb.inst, dev)
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Steps) != len(old.Steps)+2 || g.Steps[0].Title != "Make the project" || g.Steps[1].Title != "Link it to billing" {
			t.Fatalf("%s: the guide has %d steps, the first %q, want ConsoleGuide's %d after the project's two", name, len(g.Steps), g.Steps[0].Title, len(old.Steps))
		}
		id := GuideValue{Label: "Project ID", Value: tb.inst.Project}
		if want := []GuideValue{{Label: "Project name", Value: tb.inst.Project}, id}; !slices.Equal(g.Steps[0].Values, want) {
			t.Errorf("%s: the project is made with %v, want its ID for its name too", name, g.Steps[0].Values)
		}
		if !slices.Equal(g.Steps[1].Values, []GuideValue{id}) {
			t.Errorf("%s: the billing step gives %v, want the project's ID alone", name, g.Steps[1].Values)
		}
		for _, s := range []string{"set the project ID below, exactly", "The project ID can never be changed afterwards"} {
			if !strings.Contains(g.Steps[0].Prose, s) {
				t.Errorf("%s: the first step does not say %q", name, s)
			}
		}
		was, is := "step "+strconv.Itoa(numberStep), "step "+strconv.Itoa(numberStep+2)
		renamed := 0
		for i, st := range old.Steps {
			prose := strings.ReplaceAll(st.Prose, was, is)
			if prose != st.Prose {
				renamed++
			}
			if i == 0 {
				prose = strings.Replace(prose, "before it creates anything,", "before it creates anything in the project,", 1)
				prose = strings.Replace(prose, "creates nothing, but", "creates nothing in the project, but", 1)
				if len(prose) != len(st.Prose)+2*len(" in the project") {
					t.Errorf("%s: ConsoleGuide's first step does not say twice what the block has created", name)
				}
			}
			if got := g.Steps[i+2]; got.Title != st.Title || got.Prose != prose || !slices.Equal(got.Values, st.Values) {
				t.Errorf("%s: step %d is not ConsoleGuide's step %d (%s)", name, i+3, i+1, st.Title)
			}
		}
		if want := len(dev.Roles) + 1; renamed != want {
			t.Errorf("%s: %d steps name the number's step, want %d", name, renamed, want)
		}
	}
}

// D3: the guide sets no display name and no description, as the block sets
// none; the read-back refuses a provider that has a display name. Every step
// that creates the pool, a provider or the accounts says to leave both empty,
// and to use the block where a form will not save without a name; no step
// says to set a name. A project cannot be made in the console without one, so
// the guide that makes it gives its ID for its name
// (TestConsoleGuideNewProjectIsTheGuideAfterTwoSteps), and no name else.
func TestConsoleGuideSetsNoName(t *testing.T) {
	tb := newTestBlocks(t)
	for _, c := range []struct {
		render func(Instance, Device) (Guide, error)
		dev    Device
	}{{ConsoleGuide, tb.dev}, {ConsoleGuide, tb.reader}, {ConsoleGuideNewProject, tb.dev}, {ConsoleGuideNewProject, tb.reader}} {
		guide, err := c.render(tb.inst, c.dev)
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
		if want := 2 + len(c.dev.Roles); creating != want {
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
// and one binding. The guide that makes the project does that first.
func TestConsoleGuideFollowsTheRoleTable(t *testing.T) {
	tb := newTestBlocks(t)
	want := []string{
		"Open the project", "Enable the APIs", "Note the project number", "Create the pool",
		"Add the reader provider", "Add the writer provider", "Create the three service accounts",
		"Grant the writer account its project roles", "Grant the reader account its project roles", "Grant the node account its project roles",
		"Let the writer account act as the node account alone",
		"Bind the reader principal on the reader account", "Bind the writer principal on the writer account",
		"Give the installer the project number",
	}
	for name, before := range map[string][]string{"guide": nil, "guide-new": {"Make the project", "Link it to billing"}} {
		steps := tb.guides()[name].Steps
		var titles []string
		for _, st := range steps {
			titles = append(titles, st.Title)
		}
		if want := slices.Concat(before, want); !slices.Equal(titles, want) {
			t.Fatalf("%s's steps are\n%q\nwant\n%q", name, titles, want)
		}
		for _, st := range steps {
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
				t.Errorf("%s: %q grants its roles to %q, want the %s account alone", name, st.Title, principals, a.word())
			}
			conditional := false
			for _, g := range roleTable {
				if g.member == a && g.on == onProject {
					wantRoles = append(wantRoles, g.role)
					conditional = conditional || g.conditional
				}
			}
			if !slices.Equal(roles, wantRoles) {
				t.Errorf("%s: %q grants %v, want %v", name, st.Title, roles, wantRoles)
			}
			hasCond := slices.ContainsFunc(st.Values, func(v GuideValue) bool { return v.Label == "Condition expression" })
			if hasCond != conditional {
				t.Errorf("%s: %q: a condition %v, want %v", name, st.Title, hasCond, conditional)
			}
		}
		for i, a := range tb.dev.Roles {
			st := steps[len(before)+11+i]
			own := email(tb.inst.ReaderAccount, tb.inst.Project)
			if a.Role == devicekey.Writer {
				own = email(tb.inst.WriterAccount, tb.inst.Project)
			}
			if st.Values[0].Value != own || !strings.HasSuffix(st.Values[1].Value, "/subject/"+a.RoleID.Hex()) || st.Values[2].Value != bindingRole {
				t.Errorf("%s: %q does not bind the %s's principal on its own account", name, st.Title, a.Role)
			}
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
