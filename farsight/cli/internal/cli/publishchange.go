package cli

import (
	"context"
	"errors"
	"flag"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// publishChange is what 'farcast publish budget' and 'publish rekey' have in
// common. They change what all sites of an instance share. They read as the
// instance's reader, show the plan and ask, and read everything once more as the
// writer before they write.
type publishChange struct {
	assumeYes bool
	consent   consentFlags
	publishSeams
}

// publishSeams are where a publish command meets the outside. A test sets them.
type publishSeams struct {
	newReader   func(clusterRef) (publicReader, error)     // default: publishReaderDefault
	newWriter   func(clusterRef) (publicWriter, error)     // default: publishWriterDefault
	interactive func(*Env) bool                            // default: isInteractive
	now         func() time.Time                           // default: time.Now
	sleep       func(context.Context, time.Duration) error // default: sleepContext
}

func (c *publishSeams) ensureDefaults() {
	if c.newReader == nil {
		c.newReader = publishReaderDefault
	}
	if c.newWriter == nil {
		c.newWriter = publishWriterDefault
	}
	if c.interactive == nil {
		c.interactive = isInteractive
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.sleep == nil {
		c.sleep = sleepContext
	}
}

// flags registers the ones that both commands have. --yes is there to be
// refused.
func (c *publishChange) flags(fs *flag.FlagSet) {
	fs.BoolVar(&c.assumeYes, "yes", false, publishYesUsage)
	fs.BoolVar(&c.assumeYes, "y", false, publishYesUsage)
	c.consent.register(fs)
}

// changeOf is what one reading of the instance says about such a command.
type changeOf struct {
	// running is the command as a warning names it when it is the next step.
	running   string
	b         plan.Bound
	refused   []error  // why it cannot be done; the plan has them as its blocks
	seen      []string // what is said beside the plan
	questions []string
	do        func(ctx context.Context, cl publicWriter, mode consentMode) error
}

const (
	msgChangeTerminal = "publish %s needs a terminal to confirm" + consentSuffix
	msgChangeAborted  = "Aborted. Nothing was written."
)

// run is the whole command after its own arguments were read. prepare reads the
// instance as somebody and changes nothing. It is called once as the reader and,
// after the yes, once as the writer.
func (c *publishChange) run(ctx context.Context, env *Env, command, name string, mode consentMode, digest string,
	prepare func(ctx context.Context, rd publicReader, as kube.Identity, meta *config.InstanceMetadata) (changeOf, error)) (err error) {
	c.ensureDefaults()
	if mode == consentAsk && !c.interactive(env) {
		return usagef(msgChangeTerminal, command)
	}
	meta, err := loadRecord(env.ConfigDir, name)
	if err != nil {
		return err
	}
	if err := releasingRefused(name, meta); err != nil {
		return err
	}
	defer func() { err = writerRefused(err, meta) }()
	if !planAnswer(mode) {
		if err := writerReadyHere(env, meta); err != nil {
			return err
		}
	}
	if err := requirePublishReader(env.ConfigDir, meta, command); err != nil {
		return err
	}
	rd, err := c.newReader(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: env.Err})
	if err != nil {
		return err
	}
	shown, err := prepare(ctx, rd, kube.Reader, meta)
	if err != nil {
		return err
	}
	warnOfPublic(ctx, env.Err, rd, kube.Reader, meta, c.now(), shown.running)
	switch mode {
	case consentPlan:
		return printPlanSeen(env, shown.b, c.now(), shown.seen)
	case consentConfirm:
		if err := confirmPlan(shown.b, digest); err != nil {
			return err
		}
		printNotices(env.Err, shown.b)
	default:
		if len(shown.refused) > 0 {
			return shown.refused[0]
		}
		printFacts(env.Err, meta.Name, shown.b.Facts)
		for _, s := range shown.seen {
			fprintln(env.Err, terminalText(s))
		}
		if ok, err := asksAll(env, shown.questions); err != nil || !ok {
			return err
		}
	}

	cl, err := openConfirmed(ctx, env, meta, shown.b, mode, writerConsent(mode, true), c.newWriter)
	if err != nil {
		return err
	}
	if err := reloaded(env, meta); err != nil {
		return err
	}
	now, err := prepare(ctx, cl, kube.Writer, meta)
	if err != nil {
		return err
	}
	if err := samePlan(shown.b, now.b, mode); err != nil {
		return err
	}
	return now.do(ctx, cl, mode)
}

// asksAll asks the questions one after the other. A no ends the command.
func asksAll(env *Env, questions []string) (bool, error) {
	prompt := newPrompter(env.In, env.Err)
	for _, q := range questions {
		if ok, err := prompt.yesNo(q); err != nil || !ok {
			if err == nil {
				fprintln(env.Err, msgChangeAborted)
			}
			return false, err
		}
	}
	return true, nil
}

// reloaded reads this machine's record of the instance again, after the yes.
func reloaded(env *Env, meta *config.InstanceMetadata) error {
	onDisk, err := loadRecord(env.ConfigDir, meta.Name)
	if err != nil {
		return err
	}
	if err := releasingRefused(meta.Name, onDisk); err != nil {
		return err
	}
	*meta = *onDisk
	return nil
}

// samePlan refuses when the command would no longer do what the operator
// answered.
func samePlan(shown, now plan.Bound, mode consentMode) error {
	was, err1 := boundDigest(shown)
	is, err2 := boundDigest(now)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	if was == is {
		return nil
	}
	msg := msgAddMoved
	if len(now.Blocked) > 0 {
		msg += ": " + now.Blocked[0].Message
	}
	return changedAfterPlan(mode, msg)
}
