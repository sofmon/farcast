package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/farsight/cli/internal/allthing"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// newAITaskCommand builds the `farcast ai task` group.
func newAITaskCommand() Command {
	subs := NewRegistry()
	subs.Register(&aiTaskAddCommand{})
	subs.Register(&aiTaskListCommand{})
	subs.Register(&aiTaskShowCommand{})
	subs.Register(&aiTaskRemoveCommand{})
	return &group{
		name:     "task",
		synopsis: "Your own prompts on a schedule (add, list, show, remove)",
		subs:     subs,
		usage: `
Usage: farcast ai task <add|list|show|remove> <instance> [<task>] [flags]

A task is a prompt that is asked again and again: a morning brief, a weekly
review. It rests in the instance's encrypted storage with its answers.

Subcommands:
  add     Add a task, once you have seen what it adds to the month
  list    Every task, the applications' among them
  show    One of your tasks, with its prompt and its newest answers
  remove  Remove one of your tasks, with its waiting work and its answers

An application's tasks come from its manifest and go with it.`,
	}
}

// aiTaskAddFlags is in the group's usage as well: `farcast help` prints a
// group's text for all of its subcommands.
const aiTaskAddFlags = `
  --depth      casual   sorting, tagging, picking out fields, short summaries
               focused  drafting, longer summaries, questions with several steps
               deep     long reasoning over a lot of material
  --every      1h, 2h, 3h, 4h, 6h, 8h, 12h, day, week (its Monday) or month
               (its 1st). Hours are counted from midnight.
  --at         the time of day, for day, week and month
  --within     how late it may start, such as 30m or 3h. More time lets it share
               a window with other work, which costs less. By default an hour
               with --at, and otherwise half the period, 12 hours at most.
  --time-zone  the zone the schedule is read in, by its IANA name. By default
               this machine's own. The task keeps it if you move.
  --ceiling    the most minutes the model may work on it each time (default 5)
  --prompt-file
               read the prompt from this file, or from stdin with -
  --yes        ask nothing and accept the price the gateway names, within the
               cost limit. It needs --depth, --every and --prompt-file.
`

// The texts of the task commands that a test, or more than one place, needs.
const (
	msgAITaskAddYes    = "'farcast ai task add' needs a terminal to ask in, or --yes with --depth, --every and --prompt-file"
	msgAITaskRemoveYes = "'farcast ai task remove' needs a terminal to confirm, or --yes"
	msgAIAlways        = "a model that is always on is not in this version: a task has a rhythm, from 1h to month, and the GPU is let go after each run"
	msgAITaskName      = "a task's name is lowercase letters, digits and dashes, 63 at most, and neither begins nor ends with a dash"
)

// aiTaskName is a DNS label, which the gateway holds a task's name to as well:
// it is a part of a storage key and of a route.
var aiTaskName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// aiTaskOperands reads <instance> <task>. No refusal repeats what was given: a
// prompt typed where a name goes would be in it.
func aiTaskOperands(command string, args []string) (instance, task string, err error) {
	if len(args) != 2 {
		return "", "", usagef("ai task %s takes an instance and a task's name", command)
	}
	if !aiTaskName.MatchString(args[1]) {
		return "", "", usagef(msgAITaskName)
	}
	return args[0], args[1], nil
}

// ------------------------------------------------------------------ add

type aiTaskAddCommand struct {
	depth      string
	every      string
	at         string
	within     string
	zone       string
	ceiling    int
	promptFile string
	assumeYes  bool
}

func (*aiTaskAddCommand) Name() string     { return "add" }
func (*aiTaskAddCommand) Synopsis() string { return "Add a prompt on a schedule" }

func (*aiTaskAddCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast ai task add <instance> <name> [--depth <depth>] [--every <rhythm>]
         [--at <HH:MM>] [--within <duration>] [--time-zone <zone>]
         [--ceiling <minutes>] [--prompt-file <path>] [--yes]

Add a prompt that AllThing asks on a schedule. In a terminal it asks for what
no flag gives, most of it from lists: how much thought the work needs, how
often, at what time, and the prompt. It then shows what was understood, what
that adds to the month, what all the tasks then cost and what the cost limit
leaves for them, and asks before it adds anything.

A task that does not fit in the month is refused, with what would fit.`) + "\n" + aiTaskAddFlags + `
The prompt is never an argument: arguments are visible to every process on this
machine and stay in the shell's history. It goes to the gateway in a session
FatLine cannot read, and rests encrypted.`
}

func (c *aiTaskAddCommand) SetFlags(fs *flag.FlagSet) {
	fs.StringVar(&c.depth, "depth", "", "how much thought the work needs: casual, focused or deep")
	fs.StringVar(&c.every, "every", "", "how often: 1h, 2h, 3h, 4h, 6h, 8h, 12h, day, week or month")
	fs.StringVar(&c.at, "at", "", "the time of day, HH:MM, for day, week and month")
	fs.StringVar(&c.within, "within", "", "how late it may start, such as 30m or 3h")
	fs.StringVar(&c.zone, "time-zone", "", "the schedule's time zone by its IANA name (default: this machine's)")
	fs.IntVar(&c.ceiling, "ceiling", 5, "the most minutes the model may work on it each time")
	fs.StringVar(&c.promptFile, "prompt-file", "", "read the prompt from this file, or from stdin with -")
	fs.BoolVar(&c.assumeYes, "yes", false, "add it at the price the gateway names, without asking")
	fs.BoolVar(&c.assumeYes, "y", false, "add it at the price the gateway names, without asking")
}

func (c *aiTaskAddCommand) Run(ctx context.Context, env *Env, args []string) error {
	name, taskName, err := aiTaskOperands("add", args)
	if err != nil {
		return err
	}
	zone := cmp.Or(c.zone, machineZone())
	if err := c.checkFlags(zone); err != nil {
		return err
	}
	if !c.assumeYes && !isInteractive(env) {
		return usagef(msgAITaskAddYes)
	}
	if c.assumeYes {
		if c.depth == "" || c.every == "" || c.promptFile == "" {
			return usagef("--yes asks nothing, so it needs --depth, --every and --prompt-file")
		}
		if zone == "" {
			return usagef("this machine does not name its time zone; pass --time-zone, such as Europe/Copenhagen")
		}
	}
	meta, err := deployedAI(env, name)
	if err != nil {
		return err
	}

	task := control.Task{
		Name: taskName, Depth: backend.Depth(c.depth), Every: c.every, At: c.at, Within: c.within,
		Zone: zone, CeilingMinutes: c.ceiling,
	}
	// One prompter for the whole command: it reads ahead, so a second one
	// would miss what the first had taken.
	p := newPrompter(env.In, env.Err)
	if c.promptFile != "" {
		if task.Prompt, err = readPromptFrom(env, p.r, c.promptFile); err != nil {
			return err
		}
	}

	warnAILeaf(env, name, meta, time.Now())
	gw, done, err := openAllThingDefault(ctx, env, name)
	if err != nil {
		return err
	}
	defer done()

	if !c.assumeYes {
		// What the gateway has is looked at first, so that nobody writes a
		// prompt for a task that could not be added.
		st, err := gw.State(ctx)
		if err != nil {
			return aiFailed(name, err)
		}
		if err := roomForTask(name, task, st); err != nil {
			return err
		}
		if err := askTask(p, &task, st.Depths); err != nil {
			return err
		}
	}

	q, err := gw.Quote(ctx, task)
	if err != nil {
		return aiFailed(name, err)
	}
	cur := currencyOf(meta)
	if q.Refused != "" {
		return quoteRefused(name, cur, taskName, q)
	}
	if env.Printer.Mode == output.ModeHuman {
		writeQuote(env.Err, name, cur, q, task.Prompt)
	}
	if !c.assumeYes {
		ok, err := p.yesNo(fmt.Sprintf("Add %q to %q?", taskName, name))
		if err != nil {
			return err
		}
		if !ok {
			fprintln(env.Err, "Aborted.")
			return nil
		}
	}

	// What is added is what was shown: the gateway's reading of the task, with
	// its defaults filled in. The name and the prompt are this machine's.
	accepted := q.Task
	accepted.Name, accepted.Prompt = task.Name, task.Prompt
	added, err := gw.AddTask(ctx, control.AddTask{Task: accepted, AddsUSD: q.AddsUSD, MonthUSD: q.MonthUSD})
	if err != nil {
		return aiFailed(name, err)
	}
	q.First = added.First // the quoted one may have passed before the yes
	// A result can end in a script's log, so the prompt is not in it.
	q.Task.Prompt = ""
	return env.Printer.Print(aiTaskAddResult{Instance: name, Added: true, Quote: q})
}

// checkFlags refuses what the flags already show to be wrong, before anything
// is read, asked or sent.
func (c *aiTaskAddCommand) checkFlags(zone string) error {
	if c.depth != "" && !slices.Contains(backend.Depths, backend.Depth(c.depth)) {
		return usagef("--depth is casual, focused or deep")
	}
	if c.every == schedule.Always {
		return usagef(msgAIAlways)
	}
	if c.ceiling < 1 {
		return usagef("--ceiling is a number of minutes, 1 at least")
	}
	if c.every == "" {
		if c.at != "" || c.within != "" {
			return usagef("--at and --within go with --every")
		}
		return nil
	}
	if _, err := schedule.Parse(c.every, c.at, c.within, cmp.Or(zone, "UTC")); err != nil {
		return usagef("%v", err)
	}
	return nil
}

// roomForTask refuses, before anything is asked, a task that no answer to the
// questions would make possible.
func roomForTask(instance string, task control.Task, st control.State) error {
	switch st.Storage {
	case control.StorageReady:
	case control.StorageSealed:
		return fmt.Errorf("storage in %q is sealed, and a task is kept there; %s", instance, refusalAdvice(instance, aiCodeSealed))
	default:
		return fmt.Errorf("storage in %q cannot be used now, and a task is kept there; 'farcast ai status %s' says more", instance, instance)
	}
	for _, t := range st.Tasks {
		if t.Owner == aiOperator && t.Task.Name == task.Name {
			return fmt.Errorf("%q has a task %q already; remove it first, or give this one another name", instance, task.Name)
		}
	}
	if !slices.ContainsFunc(st.Depths, func(d control.Depth) bool {
		return d.Model != "" && (task.Depth == "" || d.Depth == task.Depth)
	}) {
		return fmt.Errorf("no model serves %s work in %q, so nothing would answer the task; 'farcast ai status %s' shows the depths",
			cmp.Or(string(task.Depth), "any"), instance, instance)
	}
	if !st.Money.Metered {
		return fmt.Errorf("AllThing would not take a task now: %s; %s", terminalText(st.Money.Why), refusalAdvice(instance, control.CodeUnmetered))
	}
	return nil
}

// ------------------------------------------------------------ the questions

// depthMeans says in one line what each depth is for (ADR 0025 decision 1).
var depthMeans = map[backend.Depth]string{
	backend.Casual:  "sorting, tagging, picking out fields, short summaries",
	backend.Focused: "drafting, longer summaries, questions with several steps",
	backend.Deep:    "long reasoning over a lot of material",
}

// askTask asks for what the flags did not give, in the order a person thinks
// of it: what kind of work, how often, when, and then the words.
func askTask(p *prompter, task *control.Task, depths []control.Depth) error {
	if task.Depth == "" {
		choices := make([]choice, 0, len(backend.Depths))
		for _, d := range backend.Depths {
			model := ""
			if i := slices.IndexFunc(depths, func(have control.Depth) bool { return have.Depth == d }); i >= 0 {
				model = depths[i].Model
			}
			c := choice{cells: []string{string(d), depthMeans[d], terminalText(model)}}
			if model == "" {
				c.cells[2] = "no model yet"
				c.closed = fmt.Sprintf("No model serves %s work yet.", d)
			}
			choices = append(choices, c)
		}
		i, err := p.choose("How much thought does it need?", choices)
		if err != nil {
			return err
		}
		task.Depth = backend.Depths[i]
	}
	if err := askRhythm(p, task); err != nil {
		return err
	}
	if task.Prompt == "" {
		return askPrompt(p, task)
	}
	return nil
}

func askRhythm(p *prompter, task *control.Task) error {
	for task.Zone == "" {
		zone, err := p.line("This machine does not name its time zone. Which one is the schedule in, such as Europe/Copenhagen")
		if err != nil {
			return err
		}
		if _, err := schedule.Parse("day", "", "", strings.TrimSpace(zone)); err != nil {
			fprintf(p.out, "%s\n", sentence(err))
			continue
		}
		task.Zone = strings.TrimSpace(zone)
	}
	if task.Every != "" {
		return nil
	}

	rhythms := []string{"1h", "", "day", "week", "month"}
	i, err := p.choose("How often?", []choice{
		{cells: []string{"every hour"}},
		{cells: []string{"every few hours"}},
		{cells: []string{"every day"}},
		{cells: []string{"every week, on Monday"}},
		{cells: []string{"every month, on the 1st"}},
	})
	if err != nil {
		return err
	}
	switch every := rhythms[i]; every {
	case "1h":
		task.Every = every
		return nil
	case "":
		for {
			hours, err := p.lineDefault("How many hours apart: 2, 3, 4, 6, 8 or 12", "4")
			if err != nil {
				return err
			}
			every := strings.TrimSpace(hours) + "h"
			if _, err := schedule.Parse(every, "", "", task.Zone); err != nil {
				fprintln(p.out, "Hours are counted from midnight, so it is one of those.")
				continue
			}
			task.Every = every
			return nil
		}
	default:
		for {
			at, err := p.lineDefault("At what time, as HH:MM? Enter leaves it open from midnight to noon, which can cost less", "")
			if err != nil {
				return err
			}
			at = strings.TrimSpace(at)
			if _, err := schedule.Parse(every, at, "", task.Zone); err != nil {
				fprintf(p.out, "%s\n", sentence(err))
				continue
			}
			task.Every, task.At = every, at
			return nil
		}
	}
}

func askPrompt(p *prompter, task *control.Task) error {
	// Not an empty line: of a text with paragraphs, the second would answer the
	// next question, and the shell would run the third.
	fprintln(p.out, "What should it do each time? Type or paste it, and end with a line that holds only a dot.")
	fprintln(p.out, "A terminal takes no line of more than about 1000 characters; for such a text stop here")
	fprintln(p.out, "and use --prompt-file.")
	var lines []string
	for {
		fprintf(p.out, "> ")
		line, err := p.read()
		if err != nil {
			return err
		}
		if strings.TrimSpace(line) != "." {
			lines = append(lines, line)
			continue
		}
		if strings.TrimSpace(strings.Join(lines, "")) != "" {
			break
		}
		lines = nil
		fprintln(p.out, "It has to say something.")
	}
	prompt, err := checkPrompt(strings.Join(lines, "\n"))
	if err != nil {
		return err
	}
	task.Prompt = prompt
	return nil
}

// readPromptFrom reads the prompt from a file, or from in with "-".
func readPromptFrom(env *Env, in io.Reader, path string) (string, error) {
	if path == "-" {
		if isTerminal(env.In) {
			fprintln(env.Err, "Reading the prompt from stdin; end with Ctrl-D.")
		}
	} else {
		f, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("read the prompt: %w", err)
		}
		defer func() { _ = f.Close() }()
		in = f
	}
	raw, err := io.ReadAll(io.LimitReader(in, allthing.MaxRequest+1))
	if err != nil {
		return "", fmt.Errorf("read the prompt: %w", err)
	}
	if len(raw) > allthing.MaxRequest {
		return "", fmt.Errorf("the prompt is %w: AllThing takes at most %d MiB", allthing.ErrTooLong, allthing.MaxRequest>>20)
	}
	return checkPrompt(string(raw))
}

// checkPrompt takes the white space around a prompt away, and refuses one that
// asks nothing or that would not arrive as it was written.
func checkPrompt(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("the prompt is empty")
	}
	if !utf8.ValidString(s) {
		return "", errors.New("the prompt is not text in UTF-8")
	}
	return s, nil
}

// choice is one row of a numbered list.
type choice struct {
	cells []string
	// closed is why it cannot be taken now, "" if it can.
	closed string
}

// choose asks for one of a numbered list until one that can be taken is given,
// and returns its index.
func (p *prompter) choose(question string, choices []choice) (int, error) {
	rows := make([][]string, len(choices))
	for i, c := range choices {
		rows[i] = append([]string{strconv.Itoa(i + 1)}, c.cells...)
	}
	fprintln(p.out, question)
	aiTable(p.out, "  ", rows)
	for {
		answer, err := p.line(fmt.Sprintf("1 to %d", len(choices)))
		if err != nil {
			return 0, err
		}
		n, err := strconv.Atoi(strings.TrimSpace(answer))
		switch {
		case err != nil || n < 1 || n > len(choices):
			fprintf(p.out, "Please enter a number from 1 to %d.\n", len(choices))
		case choices[n-1].closed != "":
			fprintln(p.out, choices[n-1].closed)
		default:
			return n - 1, nil
		}
	}
}

// sentence is an error as something to say to a person who is being asked.
func sentence(err error) string {
	s := err.Error()
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// ---------------------------------------------------------------- the quote

// writeQuote is what the operator accepts. The prompt is told by its size, so
// that one that was cut short is noticed.
func writeQuote(w io.Writer, instance, cur string, q control.Quote, prompt string) {
	loc := location(q.Task.Zone)
	fprintf(w, "\n%q in %q, as AllThing understood it:\n", terminalText(q.Task.Name), instance)
	aiTable(w, "  ", [][]string{
		{"when", whenText(q.Task)},
		{"first", aiTime(q.First, loc)},
		{"depth", terminalText(string(q.Task.Depth)) + ", which " + terminalText(q.Model) + " serves"},
		{"at most", plural(q.Task.CeilingMinutes, "minute", "minutes") + " of the model each time"},
		{"prompt", promptSize(prompt)},
	})
	fprintf(w, "\n  adds   %s %8.2f  to a month, if it uses all it may\n", cur, q.AddsUSD)
	fprintf(w, "  tasks  %s %8.2f  what every task then costs in a month\n", cur, q.MonthUSD)
	fprintf(w, "  limit  %s %8.2f  what the cost limit leaves for them\n\n", cur, max(q.FreeUSD, 0))
}

func promptSize(prompt string) string {
	return fmt.Sprintf("%s, %s", plural(strings.Count(prompt, "\n")+1, "line", "lines"),
		plural(utf8.RuneCountInString(prompt), "character", "characters"))
}

// whenText is a schedule in words, with its zone and its slack.
func whenText(t control.Task) string {
	s := everyText(t) + ", " + terminalText(t.Zone) + " time"
	if d, err := time.ParseDuration(t.Within); err == nil {
		return s + ", and it may start up to " + slackText(d) + " later"
	}
	return s
}

// slackText is a duration without its empty parts: 1h, 1h30m, 45m.
func slackText(d time.Duration) string {
	s := strings.TrimSuffix(d.String(), "0s")
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// quoteRefused is the gateway saying that it would not take the task. Its own
// words name the figures and what would fit, and this adds the flags for it.
func quoteRefused(instance, cur, task string, q control.Quote) error {
	why := fmt.Sprintf("AllThing would not take %q: %s (%s)", task, terminalText(q.Text), terminalText(q.Refused))
	switch q.Refused {
	case control.CodeOverLimit:
		return fmt.Errorf("%s\nThis task would add %s %.2f to a month. --every, --within, --ceiling and a shallower --depth make it cheaper", why, cur, q.AddsUSD)
	case control.CodeNoModel:
		return fmt.Errorf("%s\n'farcast ai status %s' shows the depths that have one", why, instance)
	}
	if advice := refusalAdvice(instance, q.Refused); advice != "" {
		return fmt.Errorf("%s\n%s", why, advice)
	}
	return errors.New(why)
}

type aiTaskAddResult struct {
	Instance string `json:"instance"`
	Added    bool   `json:"added"`
	// Quote is what was accepted, its prompt left out.
	Quote control.Quote `json:"quote"`
}

func (r aiTaskAddResult) Human(w io.Writer) error {
	name := terminalText(r.Quote.Task.Name)
	fprintf(w, "Added %q to %q. It is due first at %s.\n", name, r.Instance, aiTime(r.Quote.First, location(r.Quote.Task.Zone)))
	fprintf(w, "'farcast ai task show %s %s' shows its answers.\n", r.Instance, name)
	return nil
}

// ----------------------------------------------------------------- list

type aiTaskListCommand struct{}

func (*aiTaskListCommand) Name() string     { return "list" }
func (*aiTaskListCommand) Synopsis() string { return "List every task" }

func (*aiTaskListCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast ai task list <instance>

Every task AllThing keeps: yours by name, and an application's by the
application and the name its manifest gives it. Each with its depth, its
schedule, its next slot, how much of its work waits, how many slots it is
behind, and when it was last answered. Times are in the task's own zone.

No prompt is shown, and none is sent: see 'farcast ai task show'.`)
}

func (*aiTaskListCommand) SetFlags(*flag.FlagSet) {}

func (*aiTaskListCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 1 {
		return usagef("ai task list takes one instance argument")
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
	ts, err := gw.Tasks(ctx)
	if err != nil {
		return aiFailed(name, err)
	}
	if ts.Tasks == nil {
		ts.Tasks = []control.TaskState{}
	}
	return env.Printer.Print(aiTaskListResult{Instance: name, Tasks: ts.Tasks})
}

type aiTaskListResult struct {
	Instance string              `json:"instance"`
	Tasks    []control.TaskState `json:"tasks"`
}

func (r aiTaskListResult) Human(w io.Writer) error {
	if len(r.Tasks) == 0 {
		fprintf(w, "No tasks in %q. 'farcast ai task add %s <name>' adds one.\n", r.Instance, r.Instance)
		return nil
	}
	writeTasks(w, r.Tasks)
	return nil
}

// ----------------------------------------------------------------- show

type aiTaskShowCommand struct{}

func (*aiTaskShowCommand) Name() string     { return "show" }
func (*aiTaskShowCommand) Synopsis() string { return "Show one of your tasks and its newest answers" }

func (*aiTaskShowCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast ai task show <instance> <task>

One of your own tasks: its schedule, its prompt and its ten newest answers, or
fewer if they are long, the newest first. It says how many older ones are kept,
and no command shows those. Reading an answer does not delete it. An answer is
kept for 7 days, and the newest until the next one comes.

An application's prompts and answers are the application's, and no command
shows them.`)
}

func (*aiTaskShowCommand) SetFlags(*flag.FlagSet) {}

func (*aiTaskShowCommand) Run(ctx context.Context, env *Env, args []string) error {
	name, task, err := aiTaskOperands("show", args)
	if err != nil {
		return err
	}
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
	as, err := gw.Answers(ctx, task)
	if err != nil {
		return aiFailed(name, err)
	}
	if as.Answers == nil {
		as.Answers = []control.Answer{}
	}
	return env.Printer.Print(aiTaskShowResult{Instance: name, Task: as.Task, Answers: as.Answers, Older: as.Older})
}

type aiTaskShowResult struct {
	Instance string           `json:"instance"`
	Task     control.Task     `json:"task"`
	Answers  []control.Answer `json:"answers"`
	Older    int              `json:"older"`
}

// Human prints the prompt and the answers indented, so that no line of theirs
// reads as one of the report's.
func (r aiTaskShowResult) Human(w io.Writer) error {
	loc := location(r.Task.Zone)
	fprintf(w, "%q in %q\n\n", terminalText(r.Task.Name), r.Instance)
	aiTable(w, "  ", [][]string{
		{"depth", terminalText(string(r.Task.Depth))},
		{"when", whenText(r.Task)},
		{"at most", plural(r.Task.CeilingMinutes, "minute", "minutes") + " of the model each time"},
	})
	fprintf(w, "\nPrompt:\n")
	writeText(w, r.Task.Prompt)
	if len(r.Answers) == 0 {
		fprintf(w, "\nNo answers yet.\n")
		return nil
	}
	for _, a := range r.Answers {
		fprintf(w, "\nFor %s, ", aiTime(a.Slot, loc))
		if a.Failed != "" {
			fprintf(w, "there is no answer (%s)\n", terminalText(a.Failed))
			continue
		}
		fprintf(w, "answered at %s", aiTime(a.AnsweredAt, loc))
		if a.Depth != r.Task.Depth {
			fprintf(w, " by a %s model", terminalText(string(a.Depth)))
		}
		fprintln(w, ":")
		writeText(w, a.Content)
	}
	if r.Older > 0 {
		fprintf(w, "\n%s kept that this farcast does not show.\n", plural(r.Older, "older answer is", "older answers are"))
	}
	return nil
}

// writeText prints a prompt or an answer: its own lines, each made safe for a
// terminal as every other remote text is.
func writeText(w io.Writer, s string) {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\r\n", "\n")
	for line := range strings.SplitSeq(output.ErrorText(s), "\n") {
		fprintln(w, strings.TrimRight("    "+line, " "))
	}
}

// --------------------------------------------------------------- remove

type aiTaskRemoveCommand struct {
	assumeYes bool
}

func (*aiTaskRemoveCommand) Name() string     { return "remove" }
func (*aiTaskRemoveCommand) Synopsis() string { return "Remove one of your tasks" }

func (*aiTaskRemoveCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast ai task remove <instance> <task> [--yes]

Remove one of your own tasks. The work it has waiting and the answers it has
go with it, and cannot be brought back, so it asks first.

An application's tasks go when the application does.`)
}

func (c *aiTaskRemoveCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.assumeYes, "yes", false, "remove it without asking")
	fs.BoolVar(&c.assumeYes, "y", false, "remove it without asking")
}

func (c *aiTaskRemoveCommand) Run(ctx context.Context, env *Env, args []string) error {
	name, task, err := aiTaskOperands("remove", args)
	if err != nil {
		return err
	}
	if !c.assumeYes && !isInteractive(env) {
		return usagef(msgAITaskRemoveYes)
	}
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

	if !c.assumeYes {
		ts, err := gw.Tasks(ctx)
		if err != nil {
			return aiFailed(name, err)
		}
		i := slices.IndexFunc(ts.Tasks, func(t control.TaskState) bool { return t.Owner == aiOperator && t.Task.Name == task })
		// One that is not listed is not asked about, and the gateway is told all
		// the same: adding it may have broken off halfway.
		if i >= 0 {
			due := ""
			if ts.Tasks[i].Waiting > 0 {
				due = ", and so does the one that is due now"
			}
			ok, err := newPrompter(env.In, env.Err).yesNo(fmt.Sprintf("Remove %q from %q? Its answers go with it%s.", task, name, due))
			if err != nil {
				return err
			}
			if !ok {
				fprintln(env.Err, "Aborted.")
				return nil
			}
		}
	}
	err = gw.RemoveTask(ctx, task)
	if refused, ok := errors.AsType[*allthing.Refusal](err); ok && refused.Code == control.CodeNotFound {
		return fmt.Errorf("you have no task %q in %q; if adding it broke off, what was left of it is gone now, and %s",
			task, name, refusalAdvice(name, control.CodeNotFound))
	}
	if err != nil {
		return aiFailed(name, err)
	}
	return env.Printer.Print(aiTaskRemoveResult{Instance: name, Task: task, Removed: true})
}

type aiTaskRemoveResult struct {
	Instance string `json:"instance"`
	Task     string `json:"task"`
	Removed  bool   `json:"removed"`
}

func (r aiTaskRemoveResult) Human(w io.Writer) error {
	fprintf(w, "Removed %q from %q, with its waiting work and its answers.\n", r.Task, r.Instance)
	return nil
}
