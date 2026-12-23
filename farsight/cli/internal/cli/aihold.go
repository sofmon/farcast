package cli

import (
	"context"
	"flag"
	"io"
	"strings"
	"time"
)

type aiHoldCommand struct{}

func (*aiHoldCommand) Name() string     { return "hold" }
func (*aiHoldCommand) Synopsis() string { return "Keep AllThing from opening a new window" }

func (*aiHoldCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast ai hold <instance>

Keep AllThing from opening a new window, so that no GPU starts, until
'farcast ai release'. Tasks go on collecting work, which waits.

A window that is open is not closed: it goes on until its work is done.

The hold is kept in storage, so it is refused while storage is sealed or away.
No window opens then either, but one may as soon as storage is back.

It asks nothing, because it destroys nothing and is undone by one command.`)
}

func (*aiHoldCommand) SetFlags(*flag.FlagSet) {}

func (*aiHoldCommand) Run(ctx context.Context, env *Env, args []string) error {
	return setAIHold(ctx, env, args, true)
}

type aiReleaseCommand struct{}

func (*aiReleaseCommand) Name() string     { return "release" }
func (*aiReleaseCommand) Synopsis() string { return "Let AllThing open windows again" }

func (*aiReleaseCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast ai release <instance>

Let AllThing open windows again: it clears what 'farcast ai hold' set, and the
hold AllThing sets itself when a model fails to run. The cost limit and sealed
storage are not cleared by it, and 'farcast ai status' names what is left. It
too is refused while storage is sealed or away.

It asks nothing. What a window may cost was settled when its tasks were added.`)
}

func (*aiReleaseCommand) SetFlags(*flag.FlagSet) {}

func (*aiReleaseCommand) Run(ctx context.Context, env *Env, args []string) error {
	return setAIHold(ctx, env, args, false)
}

func setAIHold(ctx context.Context, env *Env, args []string, held bool) error {
	if len(args) != 1 {
		if held {
			return usagef("ai hold takes one instance argument")
		}
		return usagef("ai release takes one instance argument")
	}
	name := args[0]
	meta, err := deployedAI(env, name)
	if err != nil {
		return err
	}
	warnAILeaf(env, name, meta, time.Now())
	gw, done, err := openAllThingDefault(ctx, env, name)
	if err != nil {
		return err
	}
	defer done()
	if held {
		err = gw.Hold(ctx)
	} else {
		err = gw.Release(ctx)
	}
	if err != nil {
		return aiFailed(name, err)
	}
	return env.Printer.Print(aiHoldResult{Instance: name, Held: held})
}

type aiHoldResult struct {
	Instance string `json:"instance"`
	Held     bool   `json:"held"`
}

func (r aiHoldResult) Human(w io.Writer) error {
	if r.Held {
		fprintf(w, "AllThing opens no new window in %q. One that is open goes on until its work is done.\n", r.Instance)
		fprintf(w, "'farcast ai release %s' lets them open again.\n", r.Instance)
		return nil
	}
	fprintf(w, "AllThing may open windows in %q again. 'farcast ai status %s' shows whether the cost limit or storage still holds them.\n", r.Instance, r.Instance)
	return nil
}
