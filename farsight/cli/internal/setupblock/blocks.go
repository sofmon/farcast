package setupblock

import (
	"slices"
	"strings"
)

// SetupLineTag opens the setup line, the one line Setup's, InstancePart's and
// GoogleMadeKey's blocks print for the installer, and only once nothing in
// them was refused: the tag, then the project's ID, its number, the pool's
// ID, the reader's provider ID, the writer's provider ID (AbsentField on a
// reader-only setup), and the reader's, writer's and node's account IDs, nine
// fields separated by single spaces (DES:1196's eight values behind a
// neutral, versioned tag). On the routes with no pool (InstancePart and
// GoogleMadeKey) the pool and both providers are AbsentField, and the line
// carries the number and the accounts alone. M3b.6's parser reads it, and
// so does the Swift client's (FarSightCore's Setup/SetupLines.swift, since
// ADR 0024 M3b.12), held to the same vectors.
const SetupLineTag = "s1"

// AbsentField stands in the setup line for a value a setup does not have.
const AbsentField = "-"

// The blocks' questions, each answered y/N on the terminal for the project,
// but for SetupNewProject's own (newproject.go), which may take a number.
// None names the product or the instance.
const (
	setupQuestion            = "Create a workload identity pool, its providers, three service accounts and their roles in this project?"
	instanceQuestion         = "Create three service accounts and their roles in this project?"
	googleMadeKeyQuestion    = "Create three service accounts and their roles in this project, for a key you then make in the console?"
	addDeviceQuestion        = "Add the providers and bindings of this device?"
	addWriterQuestion        = "Add the writer provider and binding of this device?"
	renewQuestion            = "Replace the trust anchor of each provider of this device with its new one alone?"
	deviceRmQuestion         = "Remove these providers and every binding of their principals?"
	abandonQuestion          = "Remove what the unfinished setup created?"
	abandonDeviceAddQuestion = "Remove the providers and bindings the unfinished device addition created?"
	releaseQuestion          = "Remove the workload identity pool, its providers, the three service accounts and their roles?"
	releaseNoPoolQuestion    = "Remove the three service accounts and their roles?"
)

// The temporary files the creating blocks use: the API list, a trust store,
// the storage condition, and the counts' five.
var (
	countTemps = []string{"BINDS", "ACCTS", "ROLES", "PERMS", "NEEDED"}
	setupTemps = append([]string{"APIS", "TRUST", "COND"}, countTemps...)
	partTemps  = append([]string{"APIS", "COND"}, countTemps...)
	// teardownTemps: a policy, a list, the principals to remove, a
	// read's standard error, which no line prints, and the project's
	// accounts, which account_absent lists (accountAbsentFunc).
	teardownTemps = []string{"POLICY", "LIST", "MEMBERS", "ERR", "ACCTS"}
)

// accountOrder is the order a setup creates the accounts in (D7: the
// writer's, the reader's and the nodes').
var accountOrder = []account{writerAccount, readerAccount, nodeAccount}

// deleteOrder is the order a teardown deletes them in: the node account last
// (D4: after the cluster).
var deleteOrder = []account{readerAccount, writerAccount, nodeAccount}

// instanceHead is the part of InstancePart before the pool: the APIs, the
// number and the counts. Nothing is created before it ends. In a project the
// block just made it first waits, within retry's bound, until the project
// and its accounts read, so that a read which comes too early neither stops
// the block nor asks the counts' question.
func (s *script) instanceHead(inst Instance) {
	s.enableAPIs()
	if s.made {
		s.line(`retry project_active || :`)
		s.line(`retry accounts_read || :`)
	}
	s.number(inst)
	s.counts()
}

// instanceTail is the part of InstancePart after the providers: the three
// accounts, then every grant of the role table.
func (s *script) instanceTail(inst Instance) {
	for _, a := range accountOrder {
		s.createSA(a, inst)
	}
	for _, g := range roleTable {
		s.addGrant(inst, g)
	}
}

// Setup is install's block (D7), in the M3b plan's nine steps: it enables the
// APIs; reads the project's number; prints the two Workload Identity counts,
// and asks y/N if either is not 0 or was not read in full; creates the pool
// if it is absent (a DELETED pool stops it); one X509 provider per role of
// dev; the three accounts, with no display name; their grants; and each
// role's binding on its own account. Each grant's or binding's refusal marks
// it incomplete; only when nothing was refused does it print the setup line
// (SetupLineTag). Any other refusal stops it, naming the policy that refused
// when the message names one.
func Setup(inst Instance, dev Device) (Block, error) {
	return setup(inst, dev, false)
}

// setup is Setup, and with made SetupNewProject, whose head makes the
// project and asks the block's question.
func setup(inst Instance, dev Device, made bool) (Block, error) {
	if err := checkInstance(inst, needAll); err != nil {
		return Block{}, err
	}
	roles, err := checkDevice(dev, ruleReaderFirst)
	if err != nil {
		return Block{}, err
	}
	s := &script{made: made}
	if made {
		s.open(inst, tagSetup, "", append(slices.Clone(setupTemps), newProjectTemps...)...)
		s.newProject()
	} else {
		s.open(inst, tagSetup, setupQuestion, setupTemps...)
	}
	s.instanceHead(inst)
	s.createPool()
	for _, r := range roles {
		s.createX509(r)
	}
	s.instanceTail(inst)
	for _, r := range roles {
		s.bind(r)
	}
	s.complete("Setup", s.setupLine(inst, roles)...)
	return s.block()
}

// setupLine is the lines that print the setup line: with roles, the pool and
// the providers they name; with none (the routes with no pool), AbsentField
// for the pool and both providers.
func (s *script) setupLine(inst Instance, roles []role) []string {
	pool, reader, writer := `"$POOL"`, s.q(AbsentField), s.q(AbsentField)
	if len(roles) > 0 {
		reader = s.q(roles[0].provider)
	} else {
		pool = s.q(AbsentField)
	}
	for _, r := range roles {
		if r.writer {
			writer = s.q(r.provider)
		}
	}
	return []string{
		`echo 'Paste the next line back where the installer asks for it:'`,
		`printf '%s %s %s %s %s %s %s %s %s\n' ` + s.q(SetupLineTag) + ` "$PROJECT" "$NUMBER" ` + pool + ` ` +
			reader + ` ` + writer + ` ` + s.q(inst.ReaderAccount) + ` ` +
			s.q(inst.WriterAccount) + ` ` + s.q(inst.NodeAccount),
	}
}

// InstancePart is the part every route shares, as a block of its own: the
// APIs, the number, the counts, the three accounts and their grants, then,
// only when nothing was refused, the setup line with no pool and no provider
// (AbsentField), from which the installer reads the project's number. It
// creates no pool, no provider and no binding.
func InstancePart(inst Instance) (Block, error) {
	if err := checkInstance(inst, needInstance); err != nil {
		return Block{}, err
	}
	inst.Pool = "" // no pool on this part: it names none
	s := &script{}
	s.open(inst, tagSetup, instanceQuestion, partTemps...)
	s.instanceHead(inst)
	s.instanceTail(inst)
	s.complete("Setup", s.setupLine(inst, nil)...)
	return s.block()
}

// GoogleMadeKey is fallback 3's block (D7): InstancePart, its setup line
// included, then, once nothing was refused, the console steps that make the
// writer account's key and download it to the operator's computer. The
// block itself never makes a key, so no secret is written into Cloud Shell's
// home; the line gives the installer the project's number, which install
// takes from it for fallback 3 (ADR 0024 M3b.14) and holds to the project's
// with the key's one projects.get.
func GoogleMadeKey(inst Instance) (Block, error) {
	if err := checkInstance(inst, needInstance); err != nil {
		return Block{}, err
	}
	inst.Pool = "" // fallback 3 has no pool: the block names none
	s := &script{}
	s.open(inst, tagSetup, googleMadeKeyQuestion, partTemps...)
	s.instanceHead(inst)
	s.instanceTail(inst)
	s.complete("Setup", append(s.setupLine(inst, nil), s.echoSteps(keySteps(inst))...)...)
	return s.block()
}

// AddDevice is a further device's block (D4): its one or two providers, one
// per role, each holding its own anchor, and each role's binding on its own
// account. The pool must be there; it creates nothing else. It stops before
// it changes anything if it cannot read the project's number, if the list of
// enabled APIs is read and lacks the IAM API (iamEnabled), or if the pool is
// absent (not found, or DELETED) or cannot be read (requirePool).
func AddDevice(inst Instance, dev Device) (Block, error) {
	if err := checkInstance(inst, needDevice); err != nil {
		return Block{}, err
	}
	roles, err := checkDevice(dev, ruleReaderFirst)
	if err != nil {
		return Block{}, err
	}
	return addRoles(inst, roles, addDeviceQuestion)
}

// AddWriterRole adds the writer role to a reader-only device (D4): the
// writer's own provider, holding the writer anchor alone, and the writer
// ID's binding on the writer account. The reader's provider is not touched.
// It stops where AddDevice does.
func AddWriterRole(inst Instance, writer Anchor) (Block, error) {
	if err := checkInstance(inst, needProject|needPool|needWriter); err != nil {
		return Block{}, err
	}
	roles, err := checkDevice(Device{Roles: []Anchor{writer}}, ruleWriterOnly)
	if err != nil {
		return Block{}, err
	}
	return addRoles(inst, roles, addWriterQuestion)
}

// addRoles creates each role's provider, then binds each.
func addRoles(inst Instance, roles []role, question string) (Block, error) {
	s := &script{}
	s.open(inst, tagStep, question, "TRUST", "ERR")
	s.number(inst)
	s.iamEnabled(iamOffChange)
	s.requirePool()
	for _, r := range roles {
		s.createX509(r)
	}
	for _, r := range roles {
		s.bind(r)
	}
	s.complete("Device addition")
	return s.block()
}

// Renew replaces each provider's trust store with the device's new anchor
// for that role alone, one anchor per provider (D4). The anchors keep their
// role IDs, so the principals, conditions and bindings do not change. It
// stops before it changes anything if the list of enabled APIs is read and
// lacks the IAM API (iamEnabled); where that list cannot be read, each
// provider's line answers for itself.
func Renew(inst Instance, dev Device) (Block, error) {
	if err := checkInstance(inst, needProject|needPool); err != nil {
		return Block{}, err
	}
	roles, err := checkDevice(dev, ruleAny)
	if err != nil {
		return Block{}, err
	}
	s := &script{}
	s.open(inst, tagStep, renewQuestion, "TRUST")
	s.iamEnabled(iamOffChange)
	for _, r := range roles {
		s.updateTrust(r)
	}
	s.complete("Renewal")
	return s.block()
}

// DeviceRm revokes providers (D4): it removes every binding of their
// principals on the reader's and the writer's accounts, whatever the role,
// which stops new account tokens once IAM applies it; then deletes the
// providers, which stops new exchanges. Each line skips what is absent (not
// found, or DELETED), and keeps what it could not read, which marks the
// revocation incomplete: it says complete only when every binding and
// provider was removed or read as absent. Like every teardown, it first reads
// the project's number and its enabled APIs, and stops before it reads or
// removes anything if it cannot read the number, or if the list is read and
// lacks the IAM API (iamEnabled, with iamOffDevice's line).
func DeviceRm(inst Instance, providers []Provider) (Block, error) {
	if err := checkInstance(inst, needDevice); err != nil {
		return Block{}, err
	}
	roles, err := checkProviders(providers)
	if err != nil {
		return Block{}, err
	}
	return removeRoles(inst, roles, deviceRmQuestion, false)
}

// AbandonDeviceAdd is an unfinished device addition's teardown (the M3b
// plan's §11, gap 7): this device's providers and their principals'
// bindings, and nothing of the instance's. Its lines read as DeviceRm's do.
func AbandonDeviceAdd(inst Instance, dev Device) (Block, error) {
	if err := checkInstance(inst, needDevice); err != nil {
		return Block{}, err
	}
	roles, err := checkDevice(dev, ruleAny)
	if err != nil {
		return Block{}, err
	}
	return removeRoles(inst, roles, abandonDeviceAddQuestion, true)
}

// removeRoles removes the roles' principals' bindings on the reader's and
// the writer's accounts, then deletes their providers, each labelled by its
// role when this device made it (labelled), or else as a provider.
func removeRoles(inst Instance, roles []role, question string, labelled bool) (Block, error) {
	s := &script{}
	s.open(inst, tagStep, question, teardownTemps...)
	s.number(inst)
	s.iamEnabled(iamOffDevice)
	s.accountReads()
	s.membersFile(roles)
	s.unbind(readerAccount, membersFilter)
	s.unbind(writerAccount, membersFilter)
	s.poolPresent()
	for _, r := range roles {
		label := "provider"
		if labelled {
			label = r.label() + " provider"
		}
		s.deleteProvider(label, r.provider, unreadKept)
	}
	s.complete("Teardown")
	return s.block()
}

// Abandon is an unfinished install's teardown (D7): it reads the project's
// number itself, since the line never came back; removes the device's
// principals' bindings, then every grant of the role table; deletes the
// device's providers, then the pool only if its providers were listed and no
// other is in it that is neither DELETED nor one this paste has just deleted
// or found gone; then the three accounts, but
// only when nothing above was incomplete. Each line skips what is absent (not
// found, or DELETED) and keeps what it could not read, which marks the block
// incomplete; so do a policy that cannot be read and a listing that fails.
// A setup on a route with no pool gives an Instance with no Pool and a Device
// with no roles. It reads the number even then: a project that cannot be
// described stops it before anything is read or removed; and so does a list
// of enabled APIs that is read and lacks the IAM API, as where the setup
// never ran (iamEnabled).
func Abandon(inst Instance, dev Device) (Block, error) {
	if err := checkInstance(inst, needProject|needAccounts); err != nil {
		return Block{}, err
	}
	var roles []role
	switch {
	case len(dev.Roles) > 0 && inst.Pool == "":
		return Block{}, refuse("Device.Roles names providers, and Instance.Pool is empty")
	case len(dev.Roles) > 0:
		var err error
		if roles, err = checkDevice(dev, ruleReaderFirst); err != nil {
			return Block{}, err
		}
	}
	s := &script{}
	s.open(inst, tagStep, abandonQuestion, teardownTemps...)
	s.number(inst)
	s.iamEnabled(iamOff)
	s.accountReads()
	if len(roles) > 0 {
		s.membersFile(roles)
		s.unbind(readerAccount, membersFilter)
		s.unbind(writerAccount, membersFilter)
	}
	s.removeGrants(inst)
	if inst.Pool != "" {
		s.poolPresent()
		for _, r := range roles {
			s.deleteProvider(r.label()+" provider", r.provider, unreadKept)
		}
		s.listProviders()
		s.line(`if [ "$LISTED" = yes ] && [ ! -s "$LIST" ]; then`)
		s.indent("  ", s.deletePool)
		s.line(`elif [ "$LISTED" = yes ]; then`)
		s.line(`  echo 'pool: kept; it still holds a provider'`)
		s.line(`elif [ "$POOL_PRESENT" = yes ]; then`)
		s.line(`  echo 'pool: kept; its providers could not be listed'`)
		s.line(`else`)
		s.line(`  echo 'pool: not read; kept'`)
		s.line(`fi`)
	}
	s.deleteAccounts()
	s.complete("Teardown")
	return s.block()
}

// Release is release's teardown (D4), aware of the routes: with a pool, it
// removes every binding of the pool's principals on the three accounts, then
// every grant of the role table; deletes the providers the record names,
// then every provider still listed in the pool but those it has just deleted
// or found gone, then the pool; then
// the three accounts, the node account last, after the cluster, but only
// when nothing above was incomplete. Without a pool (a route with none), it
// removes the grants and the accounts alone; an account's keys go with it.
// Each line skips what is absent (not found, or DELETED) and keeps what it
// could not read, which marks the block incomplete; so do a policy that
// cannot be read and a listing of the pool's providers that fails, after
// which the block still asks to delete a pool it found, and the providers
// the record does not name go when it is deleted [inf]. A provider the record
// names that cannot be read by its ID says "not read" alone: the listing may
// still delete it. It reads the number and the enabled APIs on every route,
// as Abandon does, so a project that cannot be described, or whose list of
// enabled APIs is read and lacks the IAM API, stops it before anything is
// read or removed.
func Release(inst Instance, providers []string) (Block, error) {
	if err := checkInstance(inst, needProject|needAccounts); err != nil {
		return Block{}, err
	}
	if inst.Pool == "" && len(providers) > 0 {
		return Block{}, refuse("providers are named, and Instance.Pool is empty")
	}
	seen := map[string]bool{}
	for i, p := range providers {
		switch {
		case !longIDShape.MatchString(p):
			return Block{}, refuse("providers[%d] is not %s", i, shapeLongID)
		case seen[p]:
			return Block{}, refuse("the providers list names one provider twice")
		}
		seen[p] = true
	}
	question := releaseQuestion
	if inst.Pool == "" {
		question = releaseNoPoolQuestion
	}
	s := &script{}
	s.open(inst, tagStep, question, teardownTemps...)
	s.number(inst)
	s.iamEnabled(iamOff)
	s.accountReads()
	if inst.Pool != "" {
		for _, a := range deleteOrder {
			s.unbind(a, poolFilter)
		}
	}
	s.removeGrants(inst)
	if inst.Pool != "" {
		s.poolPresent()
		for _, p := range providers {
			s.deleteProvider("provider", p, unreadOnly)
		}
		s.listProviders()
		s.line(`if [ "$POOL_PRESENT" = yes ] && [ "$LISTED" = no ]; then`)
		s.line(`  echo 'providers: not listed; any the record does not name go when the pool is deleted'`)
		s.line(`fi`)
		s.deleteListed("provider")
		s.deletePool()
	}
	s.deleteAccounts()
	s.complete("Teardown")
	return s.block()
}

// removeGrants reads the project's policy, then removes every grant of the
// role table it holds, and certificateGrant where inst says so.
func (s *script) removeGrants(inst Instance) {
	s.readProjectPolicy()
	for _, g := range roleTable {
		s.removeGrant(g)
	}
	if inst.CertificateGrant {
		s.removeGrant(certificateGrant)
	}
}

// indent runs f, its lines indented by prefix. f writes whole lines and no
// here-document, whose body an indent would change.
func (s *script) indent(prefix string, f func()) {
	start := s.b.Len()
	f()
	text := s.b.String()
	s.b.Reset()
	s.b.WriteString(text[:start])
	for _, l := range strings.SplitAfter(text[start:], "\n") {
		if l != "" {
			s.b.WriteString(prefix + l)
		}
	}
}
