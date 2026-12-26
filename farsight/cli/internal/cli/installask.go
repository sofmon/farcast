package cli

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// The question of the whole FarCast (docs/design/install-wizard-design.md
// §5.14): at a terminal, on the certificate route, install shows the plan that
// --plan prints, as a question in plain words, and one yes makes it all, by
// the run that --confirm <digest> makes. --yes answers another question: it
// makes the cluster and its image registry alone (finishCertificate), and
// reaches neither the reader's grant nor the opening of the storage.
//
// The yes is to the plan that was shown. It is made again after the answer,
// and one that says anything else is refused, and not asked about in the same
// run. A yes that was typed before the question was on the screen is none
// (prompter.consent). Before the yes nothing is written but the reader's renewed leaf: a
// hand-off that stopped is gone on with only after it, and the writer is not
// opened.
//
// This file imports no devicekey, as installplan.go does not.

// The question, on stderr.
const (
	msgAskPlanning = "Making the plan of the whole FarCast…"
	// msgAskWhole and msgAskRest take the instance, its project, provider and
	// region.
	msgAskWhole  = "About to make the whole FarCast %q, in project %s (%s), region %s:"
	msgAskRest   = "About to make the rest of the FarCast %q, in project %s (%s), region %s:"
	msgAskDoes   = "What it does:"
	msgAskBefore = "Before you answer:"
	msgAskCosts  = "What it costs:"
	msgAskPrompt = "Make all of this? [y/N, or d for every detail]"

	msgAskBucketGrant = "DataSphere may read and write the storage bucket."
	msgAskReader      = "The reader may look at %s, and changes nothing."
	msgAskBucket      = "A delete in the bucket is immediate and final."
	msgAskKeyring     = "The master storage keys are made on this machine and stay on it, in keys.yaml. " +
		"Without that file, or a copy of it, nobody can read again what is stored."
	msgAskKeyringHere = "The master storage keys stay on this machine, in keys.yaml."
	msgAskUnseal      = "To open the storage, %s go from this machine into the memory of the keyholder in the cluster, " +
		"which runs on the provider's machines."
	msgAskUnsealNone = " A new FarCast has no application yet, so none goes now: 'farcast run' sends each application's."
	// msgAskUnsealLate is msgAskUnsealNone where the cluster is up already.
	msgAskUnsealLate = " No application has working keys yet, so none goes now: 'farcast run' sends each application's. " +
		"An application that runs already needs 'farcast run' once more before it can use the storage."
	msgAskRelock = "A replica that restarts is locked again, until 'farcast storage unseal %s'."
	msgAskSource = "This farcast was built from source: it compiles FarCast's parts from %s with %s, " +
		"whatever that directory holds then, and sends them to your registry."
	msgAskTime = "It can take an hour, and in a bad case longer. Keep this terminal open and this machine awake. If it stops, 'farcast install --name %s' goes on."

	// msgAskLimit follows the limit's line, with what of the whole TechnoCore
	// does not count.
	msgAskLimit = ". TechnoCore stops applications, never these parts, when what it counts reaches the limit. " +
		"It does not count the cluster's %s a month, Google's fee where there is one, nor what depends on use, so the bill can be higher than the limit."
	msgAskUse      = "What depends on use comes on top: the images in the registry, what is stored, and traffic."
	msgAskBills    = "It bills from the moment the cluster is made, until 'farcast release %s' deletes it."
	msgAskBillsNow = "It bills already, and does until 'farcast release %s' deletes it."
)

// After the answer, on stderr but for the errors.
const (
	msgAskChecking = "Checking that nothing changed while the question waited…"
	msgAskChanged  = "something changed while the question about instance %q waited, so nothing was made: 'farcast install --name %s' shows the plan as it is now and asks again"
	msgAskEnded    = "instance %q's install stopped at the question (%w), and nothing was made: 'farcast install --name %s' asks it again"
	msgAskStopped  = "instance %q's install was stopped before it went on (%w): this run created nothing, and 'farcast install --name %s' asks again"

	// A no, by what there is: a verified setup, a hand-off that stopped, a
	// create that did not finish, and an instance that is up. Then what each
	// command that works there does.
	msgAskNoSetup = "Nothing was made. %q is verified and waits on this machine, and bills nothing:"
	// msgAskNoAdopt is msgAskNoSetup beside a cluster of its name.
	msgAskNoAdopt    = "Nothing was made. %q is verified and waits on this machine. The cluster of its name that is there stays as it is, and may bill:"
	msgAskNoHandOff  = "Nothing was made. %q is recorded, and its cluster was not asked for:"
	msgAskNoCreate   = "Nothing was made. %q stays as it was recorded, and its cluster may be there and bill:"
	msgAskNoRest     = "Nothing was made. What %q has stays, and bills:"
	msgAskAgainLine  = "    'farcast install --name %s' asks this again"
	msgAskAloneLine  = "    'farcast install --name %s --coordinates <line> --yes' makes the cluster and its image registry alone"
	msgAskAbandon    = "    'farcast install --name %s --abandon' removes it"
	msgAskRelease    = "    'farcast release %s' removes it, and prints the block that removes its setup"
	msgAskReleaseToo = "    'farcast release %s' removes it, deletes the cluster of its name that is there, and prints the block that removes its setup"
	msgAskReleaseAll = "    'farcast release %s' deletes what was created, and prints the block that removes its setup"
)

// askUnprinted are the notices of a plan of the whole that the question does
// not print, each with why. The question prints any other whole, so that a
// notice nobody thought of here is never kept from the person who answers.
var askUnprinted = []struct{ notice, why string }{
	{msgPlanNodes, "a detail of the cluster, left to d"},
	{msgRegistryToCreate, "a detail of the registry, left to d"},
	{msgRegistryUnread, "a detail of the registry, left to d"},
	{msgWholeLate, "names of what is not made yet, left to d"},
	{msgWholeNumber, "it is of the detail, whose placeholder it explains, and is left to d with it"},
	{msgWholeBucket, "said as " + msgAskBucket},
	{msgWholeKeyring, "said as " + msgAskKeyring},
	{msgWholeKeyLoss, "said as " + msgAskKeyring},
	{msgWholeUnseal, "said as " + msgAskUnseal},
	{msgWholeUnsealNone, "said as" + msgAskUnsealNone},
	{msgWholeUnsealLate, "said as" + msgAskUnsealLate},
	{msgWholeRelock, "said as " + msgAskRelock},
	{msgSourceBuildNotice, "said as " + msgAskSource},
	{msgWholeNotCounted, "said as " + msgAskUse},
	{msgPlanBilling, "said as " + msgAskBills},
	{msgWholeBills, "said as " + msgAskBillsNow},
	{msgWholeAdopted, "said as " + msgWholeAdopted},
}

// asksWhole reports whether an install on route is asked about the whole
// FarCast: at a terminal, on the certificate route, and without --yes.
func (c *installCommand) asksWhole(interactive bool, route config.Route) bool {
	return interactive && !c.assumeYes && route == config.RouteCertificate
}

// askWhole asks once about what the install c.name still lacks, and makes it
// after a yes to the plan as it then still is. A plan that is blocked is
// refused, before the question and after it.
func (c *installCommand) askWhole(ctx context.Context, env *Env, prompt *prompter) error {
	fprintln(env.Err, msgAskPlanning)
	for agreed := ""; ; {
		st, err := readNameState(env.ConfigDir, c.name)
		if err != nil {
			return err
		}
		w, err := wholeOf(env.ConfigDir, c.name, st)
		if err != nil {
			return err
		}
		parts := c.preparedParts(env)
		p, b, err := w.whole(ctx, env, parts)
		if err != nil {
			return err
		}
		if len(b.Blocked) > 0 {
			return refuseBlocked(b)
		}
		digest, err := boundDigest(b)
		if err != nil {
			return err
		}
		if digest == agreed {
			return w.confirmed(ctx, env, &wholeRun{env: env, c: parts, p: p, b: b, mode: consentAsk, consent: writerConsent(consentAsk, true)})
		}
		if agreed != "" {
			return askChanged(env.ConfigDir, c.name)
		}
		yes, err := p.ask(env, prompt, b)
		if err != nil {
			return fmt.Errorf(msgAskEnded, c.name, err, c.name)
		}
		if !yes {
			for _, line := range p.declined(b) {
				fprintln(env.Err, line)
			}
			return nil
		}
		agreed = digest
		fprintln(env.Err, msgAskChecking)
	}
}

// askChanged refuses the install name, which is not what its yes was given to
// any more. One that a run by its name alone does not go on with, as one that
// was released meanwhile, is refused as before a question.
func askChanged(dir config.Dir, name string) error {
	st, err := readNameState(dir, name)
	if err == nil {
		_, err = wholeOf(dir, name, st)
	}
	if err != nil {
		return err
	}
	return withKind(kindPlanChanged, fmt.Errorf(msgAskChanged, name, name))
}

// ask asks the question of the plan b, which p prepared, until it is answered
// with a yes or with anything else, which is a no. d shows every detail as
// --plan does, and asks again.
func (p preparedWhole) ask(env *Env, prompt *prompter, b plan.Bound) (bool, error) {
	for {
		for _, line := range append([]string{""}, p.question(b)...) {
			fprintln(env.Err, line)
		}
		answer, err := prompt.consent(msgAskPrompt)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "y", "yes":
			return true, nil
		case "d", "details":
			for _, line := range append([]string{""}, wholeDetail(b)...) {
				fprintln(env.Err, line)
			}
		default:
			return false, nil
		}
	}
}

// question is the plan b, which p prepared, as the question says it: its parts
// as --plan's head has them, what they do, what is out of the ordinary, how
// long they take, and, right above the prompt, what they cost.
func (p preparedWhole) question(b plan.Bound) []string {
	name, first := p.work.name, msgAskRest
	if slices.Contains(p.missing, floorCluster) {
		first = msgAskWhole
	}
	lines := []string{fmt.Sprintf(first, name, terminalText(b.Target.Project), terminalText(b.Target.Provider), terminalText(b.Target.Region))}
	section := func(heading string, said []string) {
		if len(said) == 0 {
			return
		}
		lines = append(lines, "")
		if heading != "" {
			lines = append(lines, heading)
		}
		for _, l := range said {
			lines = append(lines, "  "+l)
		}
	}
	section("", wholePartLines(b))
	section(msgAskDoes, askDoes(name, b))
	section(msgAskBefore, askBefore(b))
	lines = append(lines, "", fmt.Sprintf(msgAskTime, name))
	section(msgAskCosts, askCosts(name, b))
	return append(lines, "")
}

// askDoes is what the plan b does that its parts' lines do not say: who may
// read and change what, and what becomes of the storage and its keys.
func askDoes(name string, b plan.Bound) []string {
	var said, looks []string
	grants, bucket, keyring := false, false, false
	var opens *plan.UnsealFact
	for _, f := range b.Facts {
		switch f := factValue(f).(type) {
		case plan.GrantFact:
			grants = grants || f.Name == plan.GrantBucket && f.Apply && f.State != plan.GrantPresent
		case plan.ReaderFact:
			looks = append(looks, "the cluster")
		case plan.ReaderGrantFact:
			looks = append(looks, map[string]string{plan.ReaderGrantRepository: "the image registry", plan.ReaderGrantBucket: "the bucket"}[f.Resource])
		case plan.CloudFact:
			bucket = bucket || f.Action == plan.CloudCreateBucket
		case plan.MintFact:
			keyring = keyring || f.What == plan.MintKeyring
		case plan.UnsealFact:
			opens = &f
		}
	}
	var access []string
	if grants {
		access = append(access, msgAskBucketGrant)
	}
	if len(looks) > 0 {
		access = append(access, fmt.Sprintf(msgAskReader, andWords(looks)))
	}
	if len(access) > 0 {
		said = append(said, strings.Join(access, " "))
	}
	if bucket {
		said = append(said, msgAskBucket)
	}
	switch {
	case keyring:
		said = append(said, msgAskKeyring)
	case opens != nil:
		said = append(said, msgAskKeyringHere)
	}
	if opens != nil {
		keys, none := "working keys", msgAskUnsealNone
		switch {
		case len(opens.Applications) > 0:
			keys, none = "the working keys of "+terminalText(andWords(opens.Applications)), ""
		case clusterAction(b.Facts) == "":
			none = msgAskUnsealLate
		}
		said = append(said, fmt.Sprintf(msgAskUnseal, keys)+none, fmt.Sprintf(msgAskRelock, name))
	}
	return said
}

// askBefore is what is out of the ordinary in the plan b: each notice that is
// not one of askUnprinted, a cost limit that TechnoCore has and that changes,
// and a build from source.
func askBefore(b plan.Bound) []string {
	var said []string
	sources := map[string]bool{}
	for _, f := range b.Facts {
		switch f := factValue(f).(type) {
		case plan.NoticeFact:
			if !slices.ContainsFunc(askUnprinted, func(u struct{ notice, why string }) bool { return noticeOf(f.Text, u.notice) }) {
				said = append(said, terminalText(f.Text))
			}
		case plan.CostLimitFact:
			said = append(said, costLimitLines(f)...)
		case plan.ImageFact:
			if s := f.Source; s != nil && !sources[s.Dir] {
				sources[s.Dir] = true
				said = append(said, fmt.Sprintf(msgAskSource, terminalText(s.Dir), terminalText(s.GoVersion)))
			}
		}
	}
	return said
}

// noticeVerbs are the verbs of a notice's format.
var noticeVerbs = regexp.MustCompile(`%[sq]`)

// noticeOf reports whether text is the notice format, whatever its verbs held.
func noticeOf(text, format string) bool {
	return regexp.MustCompile("(?s)^" + noticeVerbs.ReplaceAllString(regexp.QuoteMeta(format), ".*") + "$").MatchString(text)
}

// askCosts is what the plan b costs, --plan's lines first; what comes on top;
// the limit, and what of all this it does not count; and from when it bills.
func askCosts(name string, b plan.Bound) []string {
	floor := floorFull(nil)
	limit := wholeLimitLine(b) + fmt.Sprintf(msgAskLimit, money(costOf(b).Currency, cents(floor.Total-floor.Metered)))
	bills := msgAskBillsNow
	switch clusterAction(b.Facts) {
	case plan.CloudCreateCluster:
		bills = msgAskBills
	case plan.CloudAdoptCluster:
		bills = msgWholeAdopted
	}
	return append(wholeCostLines(b), msgAskUse, limit, fmt.Sprintf(bills, name))
}

// declined is what is said after a no to the plan b, which p prepared:
// nothing was written, and the commands that go on, or give up, from there.
func (p preparedWhole) declined(b plan.Bound) []string {
	w := p.work
	name := w.name
	head, ways := msgAskNoSetup, []string{msgAskAgainLine, msgAskAloneLine, msgAskAbandon}
	switch {
	case w.st.state() == stateRecorded:
		head, ways = msgAskNoRest, []string{msgAskAgainLine, msgAskReleaseAll}
	case w.asked:
		head, ways = msgAskNoCreate, []string{msgAskAgainLine, msgAskAloneLine, msgAskReleaseAll}
	case w.recorded:
		head, ways = msgAskNoHandOff, []string{msgAskAgainLine, msgAskAloneLine, msgAskRelease}
		if clusterAction(b.Facts) == plan.CloudAdoptCluster {
			ways[2] = msgAskReleaseToo
		}
	case clusterAction(b.Facts) == plan.CloudAdoptCluster:
		head = msgAskNoAdopt
	}
	lines := []string{"", fmt.Sprintf(head, name)}
	for _, way := range ways {
		lines = append(lines, fmt.Sprintf(way, name))
	}
	return lines
}
