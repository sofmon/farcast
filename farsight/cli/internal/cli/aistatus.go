package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sofmon/farcast/allthing/control"
)

type aiStatusCommand struct{}

func (*aiStatusCommand) Name() string { return "status" }
func (*aiStatusCommand) Synopsis() string {
	return "Show the models, the next windows, the tasks and the month's cost"
}

func (*aiStatusCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast ai status <instance>

What AllThing has and what it is about to do, as its gateway sees it now:
which model serves each depth, whether storage is open, the window that is open
and the next ones with whose work they serve, every task with its next slot,
and the month: the limit, what is spent, what windows have cost and what is
free. Everything that keeps a window from opening is named, with what clears
it.

A task that is behind has more waiting than its next slot will do: it asks for
more than its ceiling allows.

Times are in this machine's time zone, and a task's in its own.

It also warns when the gateway's certificates lapse in less than three weeks.
They last 90 days, and only 'farcast ai deploy' renews them.`)
}

func (*aiStatusCommand) SetFlags(*flag.FlagSet) {}

func (*aiStatusCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 1 {
		return usagef("ai status takes one instance argument")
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
	st, err := gw.State(ctx)
	if err != nil {
		return aiFailed(name, err)
	}
	return env.Printer.Print(aiStatusResult{Instance: name, State: st, currency: currencyOf(meta), zone: location(machineZone())})
}

// aiStatusResult is the gateway's state as it came.
type aiStatusResult struct {
	Instance string        `json:"instance"`
	State    control.State `json:"state"`

	currency string
	zone     *time.Location
}

// Human is the report for a terminal. Every word in it that is not farcast's
// is the gateway's, or an application's by way of it, and goes through
// terminalText.
func (r aiStatusResult) Human(w io.Writer) error {
	st := r.State
	fprintf(w, "AllThing in %q, at %s\n\n", r.Instance, aiTime(st.At, r.zone))

	rows := make([][]string, 0, len(st.Depths)+2)
	for _, d := range st.Depths {
		model := terminalText(d.Model)
		if model == "" {
			model = "-"
		}
		rows = append(rows, []string{terminalText(string(d.Depth)), model, depthText(d.State)})
	}
	if st.External {
		rows = append(rows, []string{"public", "enabled", "work that may leave the instance can go to a public model"})
	} else {
		rows = append(rows, []string{"public", "none", "no work goes to a public model"})
	}
	rows = append(rows, []string{"storage", terminalText(st.Storage), storageText(st.Storage)})
	aiTable(w, "  ", rows)

	r.writeHolds(w)
	r.writeWindows(w)
	switch {
	case !st.Loaded:
		fprintf(w, "\nThe gateway has not read its tasks since it started, so what is planned and what the\ntasks cost is not known. It reads them once storage can be read.\n")
	case len(st.Tasks) == 0:
		fprintf(w, "\nNo tasks. 'farcast ai task add %s <name>' adds one.\n", r.Instance)
	default:
		fprintf(w, "\nTasks:\n")
		writeTasks(w, st.Tasks)
	}
	r.writeMoney(w)
	return nil
}

func (r aiStatusResult) writeHolds(w io.Writer) {
	if len(r.State.Holds) == 0 {
		return
	}
	fprintf(w, "\nNo window opens now:\n")
	for _, h := range r.State.Holds {
		since := ""
		if !h.Since.IsZero() {
			since = " since " + aiTime(h.Since, r.zone)
		}
		fprintf(w, "  %s%s: %s\n", r.holdText(h.Reason), since, terminalText(h.Text))
		if h.MissingUSD > 0 {
			fprintf(w, "    %s %.2f is missing for the next one\n", r.currency, h.MissingUSD)
		}
		if clears := r.clears(h); clears != "" {
			fprintf(w, "    %s\n", clears)
		}
	}
}

func (r aiStatusResult) writeWindows(w io.Writer) {
	if o := r.State.Window; o != nil {
		fprintf(w, "\nOpen now: %s, %s, since %s and until %s at the latest, for about %s %.2f\n",
			terminalText(o.Model), phaseText(o.Phase), aiTime(o.Open, r.zone), aiTime(o.Until, r.zone), r.currency, o.USD)
		fprintf(w, "  for %s\n", listText(o.Tasks))
		if o.Late {
			fprintf(w, "  %s\n", lateText)
		}
	}
	if len(r.State.Next) == 0 {
		if r.State.Window == nil && r.State.Loaded {
			fprintf(w, "\nNo window is open and none is planned.\n")
		}
		return
	}
	fprintf(w, "\nNext windows:\n")
	for _, n := range r.State.Next {
		fprintf(w, "  %s  %s, for about %s %.2f\n", aiTime(n.Open, r.zone), terminalText(n.Model), r.currency, n.USD)
		fprintf(w, "    for %s\n", listText(n.Tasks))
		if n.Late {
			fprintf(w, "    %s\n", lateText)
		}
	}
}

const lateText = "some of this work starts later than its task allows"

func (r aiStatusResult) writeMoney(w io.Writer) {
	m, cur := r.State.Money, r.currency
	if !m.Metered {
		fprintf(w, "\nWhat the instance spends is not known, so no window opens: %s\n", terminalText(m.Why))
		fprintf(w, "'farcast costs %s' shows what the kernel last recorded, and 'farcast kernel deploy %s'\nputs this farcast's kernel in place, which enforces the limit.\n", r.Instance, r.Instance)
		return
	}
	fprintf(w, "\nThis month, until %s, as the kernel counted it at %s:\n", m.PeriodEnd.UTC().Format("2006-01-02"), aiTime(m.At, r.zone))
	fprintf(w, "  limit      %s %8.2f  the whole instance's; the kernel says %q\n", cur, m.LimitUSD, terminalText(m.Level))
	fprintf(w, "  spent      %s %8.2f  by everything in the instance\n", cur, m.SpentUSD)
	fprintf(w, "  windows    %s %8.2f  of that, what AllThing's windows have cost\n", cur, m.WindowsUSD)
	free := "what a window may still cost"
	if m.FreeUSD <= 0 {
		free = "the rest of the month is spoken for, so no window opens"
	}
	fprintf(w, "  free       %s %8.2f  %s\n", cur, m.FreeUSD, free)
	if r.State.Loaded {
		fprintf(w, "  tasks      %s %8.2f  what the tasks cost in a full month, each using all it may\n", cur, m.MonthUSD)
	}
}

// depthText is a depth's state in plain words. A word a later gateway sends is
// shown as it is.
func depthText(state string) string {
	switch state {
	case aiStateReady:
		return "up, and answers now"
	case aiStateStarting:
		return "starting"
	case aiStateAsleep:
		return "down until a window needs it"
	case aiStateHeld:
		return "held down, for the reason below"
	case aiStateAbsent:
		return "no model serves it, so work of this depth is refused"
	}
	return terminalText(state)
}

func storageText(state string) string {
	switch state {
	case control.StorageReady:
		return "tasks, waiting work and answers can be read and kept"
	case control.StorageSealed:
		return "nothing can be read or kept until it is unsealed"
	case control.StorageDamaged:
		return "it answers, but something AllThing keeps under system/allthing/ cannot be read"
	case control.StorageAway:
		return "the key holder, or the bucket behind it, does not answer AllThing"
	}
	return ""
}

func phaseText(phase string) string {
	if phase == "ready" {
		return "answering"
	}
	return terminalText(phase)
}

// holdText names who or what holds the windows. Why is the gateway's sentence,
// and what lets them open again is clears.
func (r aiStatusResult) holdText(reason string) string {
	switch reason {
	case aiHoldCost:
		if !r.State.Money.Metered {
			return "Held because the spending is not known"
		}
		return "Held by the cost limit"
	case aiHoldStorage:
		return "Held by storage"
	case aiHoldRuntime:
		return "Held by a failed model"
	case aiHoldOperator:
		return "Held by you"
	}
	return "Held (" + terminalText(reason) + ")"
}

// clears is what lets windows open again, or "" where the gateway's sentence
// says it already or there is no command for it.
func (r aiStatusResult) clears(h control.Hold) string {
	switch h.Reason {
	case aiHoldCost:
		if !r.State.Money.Metered {
			return "" // writeMoney says what helps
		}
		return fmt.Sprintf("it clears when there is room again: 'farcast costs %s' shows what spends, and the month starts over at its end", r.Instance)
	case aiHoldStorage:
		switch r.State.Storage {
		case control.StorageSealed:
			return fmt.Sprintf("'farcast storage unseal %s' opens storage", r.Instance)
		case control.StorageAway:
			return fmt.Sprintf("'farcast storage state %s' shows the key holder; if that is serving, the bucket or the key holder's grant on it is what fails", r.Instance)
		}
	case aiHoldRuntime, aiHoldOperator:
		if release := "'farcast ai release " + r.Instance + "'"; !strings.Contains(h.Text, release) {
			return release + " clears it"
		}
	}
	return ""
}

// writeTasks is the table of tasks, as status and 'task list' show it.
func writeTasks(w io.Writer, tasks []control.TaskState) {
	rows := [][]string{{"TASK", "DEPTH", "WHEN", "NEXT", "WAITING", "BEHIND", "LAST"}}
	for _, t := range tasks {
		loc := location(t.Task.Zone)
		last := aiTime(t.Last, loc)
		if t.LastFailed {
			last += ", without an answer"
		}
		rows = append(rows, []string{
			terminalText(taskLabel(t)), terminalText(string(t.Task.Depth)), everyText(t.Task),
			aiTime(t.Next, loc), fmt.Sprint(t.Waiting), fmt.Sprint(t.Behind), last,
		})
	}
	aiTable(w, "  ", rows)
}

// taskLabel is a task's name as its owner's: the operator's own go by their
// name alone, as the commands take them.
func taskLabel(t control.TaskState) string {
	if t.Owner == aiOperator {
		return t.Task.Name
	}
	return t.Owner + "/" + t.Task.Name
}

// everyText is a schedule in words, without its time zone and its slack. What
// it does not know it shows as it came.
func everyText(t control.Task) string {
	at := "from 00:00"
	if t.At != "" {
		at = "at " + terminalText(t.At)
	}
	switch t.Every {
	case "1h":
		return "every hour"
	case "day":
		return "every day " + at
	case "week":
		return "every Monday " + at
	case "month":
		return "on the 1st of every month " + at
	}
	if h, ok := strings.CutSuffix(t.Every, "h"); ok && t.At == "" {
		return "every " + terminalText(h) + " hours"
	}
	return strings.TrimSpace(terminalText(t.Every) + " " + terminalText(t.At))
}

// aiTable prints rows in columns as wide as their longest cell, but the last,
// which is left as it is.
func aiTable(w io.Writer, indent string, rows [][]string) {
	var widths []int
	for _, row := range rows {
		for i, cell := range row {
			if i == len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	for _, row := range rows {
		var line strings.Builder
		for i, cell := range row {
			line.WriteString(cell)
			if i < len(row)-1 {
				line.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell)+2))
			}
		}
		fprintln(w, indent+strings.TrimRight(line.String(), " "))
	}
}
