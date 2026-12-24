package setupblock

import (
	"strconv"
	"strings"
)

// The console guide (D7's console alternative, Q7: beside the block) is a
// list of structured steps, which the FarSight install wizard is to show one
// at a time later; its Block is rendered from those steps, for the CLI. Like
// the blocks, the steps carry public material only: IDs, emails, role names,
// the mapping, the conditions, the anchors' certificates and the APIs.

// noNameProse is what the guide says of every object it creates (D3: no
// display name and no description). Whether each console form saves with its
// name field empty is [unverified]: M3a's P2 recorded the provider form's name
// with its ID derived from it, not whether it may be empty. Where a form will
// not, this route cannot make the object as D3 has it, and the human is sent
// to the block; the read-back refuses a provider that has a display name
// (devicekey's CheckNamedProvider).
const noNameProse = "Leave its name and its description empty: the setup sets neither. " +
	"If the form will not save with the name empty, stop here and use the Cloud Shell block instead."

// providerNoNameProse is what the provider steps add: why a name matters there.
const providerNoNameProse = "The installer's check refuses a provider that has a name or a description."

// GuideValue is one value a step has the human copy into a console field: a
// label naming the field, and the value exactly as it is to be pasted.
type GuideValue struct {
	Label string
	Value string
}

// GuideStep is one step of a console guide: its title, its prose, and the
// values it has the human copy, in order.
type GuideStep struct {
	Title  string
	Prose  string
	Values []GuideValue
}

// Guide is a console guide: its steps, and the text rendered from them with
// its digest.
type Guide struct {
	Steps []GuideStep
	Block Block
}

// ProjectNumberPlaceholder stands, in a principal the console guide shows,
// for the project's number, which the device does not know until the human
// gives it back. The guide says to replace it; a wizard that knows the
// number may replace it first.
const ProjectNumberPlaceholder = "PROJECT_NUMBER"

// numberStep is the console guide's step that has the human note the
// project's number, which later steps name. In ConsoleGuideNewProject it
// comes after the steps that make the project (newProjectSteps).
const numberStep = 3

// guidePrincipal is a role's principal with ProjectNumberPlaceholder for the
// number (devicekey.Principal's form).
func guidePrincipal(pool, idHex string) string {
	return "principal://iam.googleapis.com/projects/" + ProjectNumberPlaceholder +
		"/locations/global/workloadIdentityPools/" + pool + "/subject/" + idHex
}

// roleValue is a role as a value to copy: its ID, which binds, labelled with
// the title the role picker shows.
func roleValue(role, shownAs string) GuideValue {
	return GuideValue{Label: "Role (" + shownAs + ")", Value: role}
}

// ConsoleGuide is the console route beside Setup's block (D7): the same
// objects, made by hand in Google Cloud's console, in the block's order but
// for the grants, which it groups by account (the writer's project roles,
// the reader's, the node account's), with the writer's role on the node
// account after them, since the console grants per principal. It makes no
// Workload Identity count, and says so. Its principals name
// ProjectNumberPlaceholder; its last step has the human give the installer
// the project's number in place of the setup line.
func ConsoleGuide(inst Instance, dev Device) (Guide, error) {
	return consoleGuide(inst, dev, false)
}

// ConsoleGuideNewProject is ConsoleGuide for a project the human makes with
// the ID farcast drew, beside SetupNewProject's block: two steps first, that
// make the project and link it to billing, then ConsoleGuide's own.
func ConsoleGuideNewProject(inst Instance, dev Device) (Guide, error) {
	return consoleGuide(inst, dev, true)
}

// newProjectSteps make the project and link it to billing, in the words of
// Google's own pages (Resource Manager's of 2026-12-10, Workspace's guide to a
// new project, Billing's of 2026-12-17). No one has followed them in the
// console yet, and those pages name some fields differently, so each step says
// what must be true at its end. The project's name is its ID, as gcloud makes it.
func newProjectSteps(inst Instance) []GuideStep {
	return []GuideStep{
		{
			Title: "Make the project",
			Prose: "Sign in to Google Cloud's console with an account that may make projects and may use a billing account. " +
				"In IAM and admin, Create a project, type the project name below. The console then suggests a project ID: choose Edit beside it, " +
				"and set the project ID below, exactly. If the page asks for a billing account, choose the one that is to pay. " +
				"Leave every other field as the console sets it, and choose Create. " +
				"The project ID can never be changed afterwards: if the project was made with another one, this setup does not fit it.",
			Values: []GuideValue{{Label: "Project name", Value: inst.Project}, {Label: "Project ID", Value: inst.Project}},
		},
		{
			Title: "Link it to billing",
			Prose: "In Billing, My projects, find the project below; if the page asks for an organization, choose the project's. If its row names the billing account that is to pay, it is linked already. " +
				"If it says that billing is disabled, or names another account, open the row's Actions, choose Change billing, choose the billing account, then Set account. " +
				"Google may ask you to sign in again.",
			Values: []GuideValue{{Label: "Project ID", Value: inst.Project}},
		},
	}
}

func consoleGuide(inst Instance, dev Device, made bool) (Guide, error) {
	if err := checkInstance(inst, needAll); err != nil {
		return Guide{}, err
	}
	roles, err := checkDevice(dev, ruleReaderFirst)
	if err != nil {
		return Guide{}, err
	}
	var steps []GuideStep
	if made {
		steps = newProjectSteps(inst)
	}
	n := strconv.Itoa(len(steps) + numberStep)
	// The block that makes the project has made it before it counts.
	inProject := ""
	if made {
		inProject = " in the project"
	}
	steps = append(steps, []GuideStep{
		{
			Title: "Open the project",
			Prose: "Sign in to Google Cloud's console as an Owner of the project below, and choose it in the project picker. " +
				"Everything in these steps is public material: none of it is a secret. Copy only what your own installer shows. " +
				"This route makes no Workload Identity check. The Cloud Shell block counts, before it creates anything" + inProject + ", the bindings that would let " +
				"a Kubernetes workload of this project change providers or IAM policies, and asks before it goes on if any is found; these steps do not. " +
				"The block enables the APIs before it counts, so a no at its question creates nothing" + inProject + ", but leaves the APIs enabled.",
			Values: []GuideValue{{Label: "Project ID", Value: inst.Project}},
		},
		{
			Title:  "Enable the APIs",
			Prose:  "In APIs and services, enable each API below that is not enabled yet.",
			Values: apiValues(),
		},
		{
			Title: "Note the project number",
			Prose: "The Project info card of the console's dashboard shows the project number. Keep it: the principals below name it, " +
				"and the installer asks for it at the end.",
		},
		{
			Title:  "Create the pool",
			Prose:  "In IAM and admin, Workload Identity Federation, create a pool. Set its pool ID to the value below. " + noNameProse,
			Values: []GuideValue{{Label: "Pool ID", Value: inst.Pool}},
		},
	}...)
	google, expression, _ := strings.Cut(attributeMapping, "=")
	for _, r := range roles {
		cond, err := r.condition()
		if err != nil {
			return Guide{}, err
		}
		steps = append(steps, GuideStep{
			Title: "Add the " + r.label() + " provider",
			Prose: "In the pool, add a provider of type X.509. Set its provider ID to the value below. " + noNameProse + " " + providerNoNameProse + " " +
				"Paste the trust anchor into Trust anchors, and leave Intermediate certificates empty. " +
				"On the next page, set the attribute mapping and the attribute condition exactly as below.",
			Values: []GuideValue{
				{Label: "Provider ID", Value: r.provider},
				{Label: "Trust anchor", Value: strings.TrimSuffix(r.anchorPEM(), "\n")},
				{Label: "Attribute mapping, Google attribute", Value: google},
				{Label: "Attribute mapping, its expression", Value: expression},
				{Label: "Attribute condition", Value: cond},
			},
		})
	}
	steps = append(steps, GuideStep{
		Title: "Create the three service accounts",
		Prose: "In IAM and admin, Service accounts, create one account for each ID below. Set the account ID. " +
			"For each, leave its name and its description empty: the setup sets neither. " +
			"If the form will not save with the name empty, stop here and use the Cloud Shell block instead. Grant nothing in this form.",
		Values: []GuideValue{
			{Label: "Writer account ID", Value: inst.WriterAccount},
			{Label: "Reader account ID", Value: inst.ReaderAccount},
			{Label: "Node account ID", Value: inst.NodeAccount},
		},
	})
	for _, a := range accountOrder {
		steps = append(steps, projectGrantStep(inst, a))
	}
	for _, g := range roleTable {
		if g.on != onNodeAccount {
			continue
		}
		steps = append(steps, GuideStep{
			Title: "Let the " + g.member.word() + " account act as the node account alone",
			Prose: "In IAM and admin, Service accounts, open the node account below, then its Principals with access. " +
				"Grant access to the principal below, with the role below and no condition. " +
				"Never grant this role on the project: there it would let the principal act as every account of the project.",
			Values: []GuideValue{
				{Label: "Account", Value: email(inst.NodeAccount, inst.Project)},
				{Label: "Principal", Value: email(g.member.id(inst), inst.Project)},
				roleValue(g.role, g.shownAs),
			},
		})
	}
	for _, r := range roles {
		a := accountOf(r)
		steps = append(steps, GuideStep{
			Title: "Bind the " + r.label() + " principal on the " + a.word() + " account",
			Prose: "In IAM and admin, Service accounts, open the account below, then its Principals with access. " +
				"Grant access to the principal below, with the role below and no condition. " +
				"In the principal, replace " + ProjectNumberPlaceholder + " with the project number from step " + n + ".",
			Values: []GuideValue{
				{Label: "Account", Value: email(a.id(inst), inst.Project)},
				{Label: "Principal", Value: guidePrincipal(inst.Pool, r.idHex)},
				roleValue(bindingRole, bindingRoleShownAs),
			},
		})
	}
	steps = append(steps, GuideStep{
		Title: "Give the installer the project number",
		Prose: "Paste the project number from step " + n + " where the installer asks for it. The installer then checks the setup: " +
			"it mints a token for each role, and reads each provider back.",
	})
	return Guide{Steps: steps, Block: newBlock(renderGuide(inst.Project, steps))}, nil
}

// apiValues is setupAPIs as values to copy.
func apiValues() []GuideValue {
	var out []GuideValue
	for _, api := range setupAPIs {
		out = append(out, GuideValue{Label: "API", Value: api})
	}
	return out
}

// projectGrantStep is the step that grants account a its project roles from
// the role table, the storage condition with the writer's storage role.
func projectGrantStep(inst Instance, a account) GuideStep {
	st := GuideStep{
		Title: "Grant the " + a.word() + " account its project roles",
		Prose: "In IAM and admin, IAM, grant access to the principal below, with each role below. " +
			"The role picker finds a role by its ID, and its title is beside it here.",
		Values: []GuideValue{{Label: "Principal", Value: email(a.id(inst), inst.Project)}},
	}
	var conditional *grant
	for _, g := range roleTable {
		if g.member != a || g.on != onProject {
			continue
		}
		st.Values = append(st.Values, roleValue(g.role, g.shownAs))
		if g.conditional {
			conditional = &g
		}
	}
	if conditional == nil {
		st.Prose += " Add no condition."
		return st
	}
	st.Prose += " Add no condition to any role but " + conditional.shownAs + ". Add " + conditional.shownAs +
		" with a condition: the title below, no description, and the expression below in the condition editor."
	st.Values = append(st.Values,
		GuideValue{Label: "Condition title", Value: inst.ConditionTitle},
		GuideValue{Label: "Condition expression", Value: storageExpression(inst.BucketPrefix)},
	)
	return st
}

// renderGuide is the guide's text: a heading line, then each step numbered,
// its prose, and each value on the line after its label.
func renderGuide(project string, steps []GuideStep) string {
	var b strings.Builder
	b.WriteString("Console steps for project " + project + ": the setup of the Cloud Shell block, made by hand.\n")
	for i, st := range steps {
		b.WriteString("\n" + strconv.Itoa(i+1) + ". " + st.Title + "\n")
		b.WriteString(st.Prose + "\n")
		for _, v := range st.Values {
			b.WriteString(v.Label + ":\n" + v.Value + "\n")
		}
	}
	return b.String()
}

// keySteps are fallback 3's console steps (GoogleMadeKey): the writer
// account's key, made in the console and downloaded to the operator's
// computer, never in Cloud Shell.
func keySteps(inst Instance) []GuideStep {
	return []GuideStep{
		{
			Title:  "Open the writer account",
			Prose:  "In the console, not in Cloud Shell: IAM and admin, then Service accounts, then the account below.",
			Values: []GuideValue{{Label: "Account", Value: email(inst.WriterAccount, inst.Project)}},
		},
		{
			Title: "Make its key",
			Prose: "Keys, then Add key, then Create new key, of type JSON, then Create. The browser downloads the key file to this computer.",
		},
		{
			Title: "Give the key to the installer",
			Prose: "Give that file to the installer. Google made this key: it does not expire, and it acts as the writer account until it is deleted.",
		},
	}
}

// echoSteps is the lines that print steps from a block: each step's number
// and title, its prose, and each value on the line after its label. Every
// value is quoted; titles, prose and labels are the package's own text.
func (s *script) echoSteps(steps []GuideStep) []string {
	out := []string{`echo 'Next, in the console:'`}
	for i, st := range steps {
		out = append(out,
			`echo '`+s.fixed(strconv.Itoa(i+1)+". "+st.Title)+`'`,
			`echo '`+s.fixed(st.Prose)+`'`)
		for _, v := range st.Values {
			out = append(out, `echo '`+s.fixed(v.Label)+`:'`, `echo `+s.q(v.Value))
		}
	}
	return out
}
