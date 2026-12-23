package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/farsight/cli/internal/allthing"
)

// quoteOf is what the gateway makes of a task, as the tests' gateway answers
// it: its defaults filled in, and its prompt with it.
func quoteOf(task control.Task) control.Quote {
	return control.Quote{
		Version: control.Version, Task: task, Model: "small-8b", First: time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC),
		AddsUSD: 5.5, MonthUSD: 27.9, FreeUSD: 60,
	}
}

// In a terminal it asks for all of it, most of it from lists, says when an
// answer cannot be taken, shows what the gateway understood, and adds that.
func TestTaskAddAsksForWhatNoFlagGives(t *testing.T) {
	dir, _ := aiInstance(t)
	setInteractive(t, true)
	understood := brief
	understood.Prompt = "whatever the gateway echoes"
	gw := &fakeAI{state: fullState(), quote: quoteOf(understood), adds: quoteOf(understood)}
	gw.adds.First = gw.quote.First.AddDate(0, 0, 1) // the yes came after the first slot
	gw.state.Tasks = nil

	out, errOut, code := runAI(t, dir, gw, strings.Join([]string{
		"9", "3", "1", // no such number, a depth without a model, casual
		"3",             // every day
		"7 am", "07:00", // not a time, a time
		"", ".", // nothing yet
		"What is due today?", "", "Three lines at most.", ".", // the prompt and its end
		"y",
	}, "\n")+"\n", "ai", "task", "add", "prod", "brief")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if want := []string{"state", "quote", "add"}; !slices.Equal(gw.calls, want) {
		t.Errorf("asked %v, want %v", gw.calls, want)
	}
	asked := brief
	asked.Within, asked.Prompt = "", "What is due today?\n\nThree lines at most."
	if gw.quoted != asked {
		t.Errorf("the quote was for %+v, want %+v", gw.quoted, asked)
	}
	accepted := brief
	accepted.Prompt = asked.Prompt
	if want := (control.AddTask{Task: accepted, AddsUSD: 5.5, MonthUSD: 27.9}); gw.added != want {
		t.Errorf("added %+v, want %+v", gw.added, want)
	}
	for _, want := range []string{
		"  1  casual   sorting, tagging, picking out fields, short summaries     small-8b\n",
		"  3  deep     long reasoning over a lot of material                     no model yet\n",
		"Please enter a number from 1 to 3.\n",
		"No model serves deep work yet.\n",
		"  5  every month, on the 1st\n",
		"The time must be written as HH:MM, from 00:00 to 23:59.\n",
		`
"brief" in "prod", as AllThing understood it:
  when     every day at 07:00, Europe/Copenhagen time, and it may start up to 1h later
  first    2026-12-24 07:00 CET
  depth    casual, which small-8b serves
  at most  5 minutes of the model each time
  prompt   3 lines, 40 characters

  adds   USD     5.50  to a month, if it uses all it may
  tasks  USD    27.90  what every task then costs in a month
  limit  USD    60.00  what the cost limit leaves for them

Add "brief" to "prod"? [y/N]: `,
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("it does not say %q:\n%s", want, errOut)
		}
	}
	if want := "Added \"brief\" to \"prod\". It is due first at 2026-12-25 07:00 CET.\n'farcast ai task show prod brief' shows its answers.\n"; out != want {
		t.Errorf("the result is %q, want %q", out, want)
	}
}

// Each rhythm of the list becomes the word the gateway reads, and only the
// ones that have a time of day are asked for one.
func TestTaskAddAsksForTheRhythm(t *testing.T) {
	dir, _ := aiInstance(t)
	setInteractive(t, true)
	for _, row := range []struct{ answers, every, at string }{
		{"1\n", "1h", ""},
		{"2\n5\n6\n", "6h", ""}, // 5 does not divide the day
		{"2\n\n", "4h", ""},     // the one it offers
		{"3\n\n", "day", ""},
		{"4\n18:30\n", "week", "18:30"},
		{"5\n00:15\n", "month", "00:15"},
	} {
		gw := &fakeAI{state: fullState()}
		_, errOut, _ := runAI(t, dir, gw, row.answers+"a prompt\n.\nn\n", "ai", "task", "add", "prod", "other", "--depth", "casual")
		if gw.quoted.Every != row.every || gw.quoted.At != row.at || gw.quoted.Prompt != "a prompt" {
			t.Errorf("%q gives every %q at %q:\n%s", row.answers, gw.quoted.Every, gw.quoted.At, errOut)
		}
		if !strings.HasSuffix(errOut, "Aborted.\n") || slices.Contains(gw.calls, "add") {
			t.Errorf("%q: a no added it, or was not said: %v", row.answers, gw.calls)
		}
	}
}

// A machine that does not name its zone is asked, and is never guessed for.
func TestTaskAddAsksForAZoneTheMachineDoesNotName(t *testing.T) {
	dir, _ := aiInstance(t)
	t.Setenv("TZ", "CET-1CEST")
	setInteractive(t, true)
	gw := &fakeAI{state: fullState()}
	_, errOut, _ := runAI(t, dir, gw, "Nowhere\nEurope/Paris\na prompt\n.\nn\n",
		"ai", "task", "add", "prod", "other", "--depth", "casual", "--every", "day")
	if gw.quoted.Zone != "Europe/Paris" || !strings.Contains(errOut, "The time zone is not one this version knows") {
		t.Errorf("zone %q:\n%s", gw.quoted.Zone, errOut)
	}
}

// Nobody writes a prompt for a task that could not be added whatever they
// answered.
func TestTaskAddRefusesBeforeItAsks(t *testing.T) {
	dir, _ := aiInstance(t)
	setInteractive(t, true)
	none, sealed, away, blind := fullState(), fullState(), fullState(), fullState()
	blind.Money = control.Money{Why: "the kernel has stopped saying what the instance spends"}
	for i := range none.Depths {
		none.Depths[i].Model = ""
	}
	sealed.Storage, away.Storage = "sealed", "unavailable"
	for _, row := range []struct {
		args  []string
		state control.State
		want  string
	}{
		{[]string{"brief"}, fullState(), `"prod" has a task "brief" already; remove it first, or give this one another name`},
		{[]string{"other"}, none, `no model serves any work in "prod", so nothing would answer the task; 'farcast ai status prod' shows the depths`},
		{[]string{"other"}, blind, `AllThing would not take a task now: the kernel has stopped saying what the instance spends; nothing can be said to fit until the kernel meters the instance; 'farcast costs prod' says what it knows`},
		{[]string{"other"}, sealed, `storage in "prod" is sealed, and a task is kept there; 'farcast storage unseal prod' opens storage`},
		{[]string{"other"}, away, `storage in "prod" cannot be used now, and a task is kept there; 'farcast ai status prod' says more`},
		{[]string{"other", "--depth", "deep"}, fullState(), `no model serves deep work in "prod", so nothing would answer the task; 'farcast ai status prod' shows the depths`},
	} {
		gw := &fakeAI{state: row.state}
		_, errOut, code := runAI(t, dir, gw, "", append([]string{"ai", "task", "add", "prod"}, row.args...)...)
		if code != 1 || errOut != "farcast: "+row.want+"\n" {
			t.Errorf("exit %d, %q, want %q", code, errOut, row.want)
		}
	}
}

// With --yes a script adds a task from its flags alone. The price is in what
// it gets back; the prompt is not, because that ends in logs.
func TestTaskAddWithYesAsksNothing(t *testing.T) {
	dir, _ := aiInstance(t)
	file := filepath.Join(t.TempDir(), "prompt.txt")
	if err := os.WriteFile(file, []byte("\nWhat is due today?\n\nBe short.\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := control.Task{
		Name: "brief", Depth: backend.Casual, Every: "week", At: "06:30", Within: "3h", Zone: "Asia/Tokyo",
		CeilingMinutes: 12, Prompt: "What is due today?\n\nBe short.",
	}
	gw := &fakeAI{quote: quoteOf(want), adds: quoteOf(want)}
	out, errOut, code := runAI(t, dir, gw, "", "-o", "json", "ai", "task", "add", "prod", "brief", "--yes",
		"--depth", "casual", "--every", "week", "--at", "06:30", "--within", "3h", "--time-zone", "Asia/Tokyo",
		"--ceiling", "12", "--prompt-file", file)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	if !slices.Equal(gw.calls, []string{"quote", "add"}) || gw.quoted != want || gw.added.Task != want {
		t.Errorf("asked %v for %+v and added %+v", gw.calls, gw.quoted, gw.added)
	}
	var doc aiTaskAddResult
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	shown := quoteOf(want)
	shown.Task.Prompt = ""
	if (doc != aiTaskAddResult{Instance: "prod", Added: true, Quote: shown}) {
		t.Errorf("got %+v", doc)
	}
}

// A refusal carries the gateway's words, the figures behind them and what
// would fit, and nothing is added, with or without --yes.
func TestTaskAddShowsWhatWouldFit(t *testing.T) {
	dir, _ := aiInstance(t)
	for _, row := range []struct {
		code string
		want []string
	}{
		{control.CodeOverLimit, []string{
			`AllThing would not take "other": the gateway's words (over-limit)`,
			"This task would add USD 5.50 to a month. --every, --within, --ceiling and a shallower --depth make it cheaper",
		}},
		{control.CodeNoModel, []string{"the gateway's words (no-model)", "'farcast ai status prod' shows the depths that have one"}},
		{control.CodeUnmetered, []string{"the gateway's words (unmetered)", "'farcast costs prod'"}},
		{"later-word", []string{"the gateway's words (later-word)"}},
	} {
		for _, yes := range []bool{true, false} {
			gw := &fakeAI{state: fullState(), quote: quoteOf(brief)}
			gw.quote.Refused, gw.quote.Text = row.code, "the gateway's words"
			args := []string{"ai", "task", "add", "prod", "other", "--depth", "casual", "--every", "day", "--prompt-file", "-"}
			if yes {
				args = append(args, "--yes")
			}
			setInteractive(t, !yes)
			_, errOut, code := runAI(t, dir, gw, "a prompt", args...)
			for _, want := range row.want {
				if code != 1 || !strings.Contains(errOut, want) {
					t.Errorf("%s, --yes %t: exit %d, no %q in:\n%s", row.code, yes, code, want, errOut)
				}
			}
			if slices.Contains(gw.calls, "add") {
				t.Errorf("%s, --yes %t: it was added", row.code, yes)
			}
		}
	}
}

// What the command line alone shows to be wrong is a usage error, before a
// tunnel is opened, and it never repeats an operand: a prompt typed as one
// would be in it.
func TestTaskCommandsRefuseTheirCommandLine(t *testing.T) {
	dir, _ := aiInstance(t)
	yes := []string{"--yes", "--prompt-file", "-", "--depth", "casual"}
	for _, row := range []struct {
		args []string
		want string
	}{
		{[]string{"add", "prod"}, "takes an instance and a task's name"},
		{[]string{"add", "prod", "brief", "summarise", "SECRET"}, "takes an instance and a task's name"},
		{[]string{"add", "prod", "summarise SECRET"}, msgAITaskName},
		{[]string{"show", "prod", "summarise SECRET"}, msgAITaskName},
		{[]string{"remove", "prod", strings.Repeat("a", 64), "--yes"}, msgAITaskName},
		{[]string{"add", "prod", "brief"}, msgAITaskAddYes},
		{[]string{"remove", "prod", "brief"}, msgAITaskRemoveYes},
		{[]string{"add", "prod", "brief", "--yes"}, "it needs --depth, --every and --prompt-file"},
		{append([]string{"add", "prod", "brief", "--every", "always"}, yes...), msgAIAlways},
		{append([]string{"add", "prod", "brief", "--every", "5h"}, yes...), "how often must be"},
		{append([]string{"add", "prod", "brief", "--every", "4h", "--at", "07:00"}, yes...), "a time goes with day, week or month"},
		{append([]string{"add", "prod", "brief", "--every", "day", "--within", "1m"}, yes...), "how late it may start must be from 15m"},
		{append([]string{"add", "prod", "brief", "--every", "day", "--time-zone", "Mars/North"}, yes...), "the time zone is not one"},
		{append([]string{"add", "prod", "brief", "--every", "day", "--ceiling", "0"}, yes...), "--ceiling is a number of minutes"},
		{[]string{"add", "prod", "brief", "--at", "07:00"}, "--at and --within go with --every"},
		{[]string{"add", "prod", "brief", "--depth", "hard"}, "--depth is casual, focused or deep"},
	} {
		gw := &fakeAI{}
		out, errOut, code := runAI(t, dir, gw, "a prompt", append([]string{"ai", "task"}, row.args...)...)
		if code != 2 || !strings.Contains(errOut, row.want) || gw.opened != 0 {
			t.Errorf("%v: exit %d, opened %d, %q; want exit 2 with %q", row.args, code, gw.opened, errOut, row.want)
		}
		if strings.Contains(out+errOut, "SECRET") {
			t.Errorf("%v: the refusal repeats it: %q", row.args, errOut)
		}
	}

	t.Setenv("TZ", "CET-1CEST")
	_, errOut, code := runAI(t, dir, &fakeAI{}, "a prompt", append([]string{"ai", "task", "add", "prod", "brief", "--every", "day"}, yes...)...)
	if code != 2 || !strings.Contains(errOut, "pass --time-zone") {
		t.Errorf("no zone: exit %d, %q", code, errOut)
	}
}

func TestAPromptThatCannotBeAskedIsRefused(t *testing.T) {
	dir, _ := aiInstance(t)
	for _, row := range []struct{ name, prompt, want string }{
		{"empty", " \n\t\n", "the prompt is empty"},
		{"not text", "caf\xe9 CANARY", "the prompt is not text in UTF-8"},
		{"too long", "CANARY" + strings.Repeat("x", allthing.MaxRequest), "AllThing takes at most 4 MiB"},
	} {
		gw := &fakeAI{}
		_, errOut, code := runAI(t, dir, gw, row.prompt, "ai", "task", "add", "prod", "brief", "--yes", "--depth", "casual", "--every", "day", "--prompt-file", "-")
		if code != 1 || !strings.Contains(errOut, row.want) || strings.Contains(errOut, "CANARY") || gw.opened != 0 {
			t.Errorf("%s: exit %d, opened %d, %.300q", row.name, code, gw.opened, errOut)
		}
	}
}

func TestTaskList(t *testing.T) {
	dir, _ := aiInstance(t)
	gw := &fakeAI{tasks: control.Tasks{Version: control.Version, Tasks: fullState().Tasks}}
	out, _, code := runAI(t, dir, gw, "", "ai", "task", "list", "prod")
	if want := "  brief                casual   every day at 07:00  2026-12-24 07:00 CET  1        0       2026-12-23 07:30 CET\n"; code != 0 || !strings.Contains(out, want) {
		t.Errorf("exit %d, want %q in:\n%s", code, want, out)
	}
	out, _, _ = runAI(t, dir, &fakeAI{}, "", "ai", "task", "list", "prod")
	if want := "No tasks in \"prod\". 'farcast ai task add prod <name>' adds one.\n"; out != want {
		t.Errorf("no tasks: %q", out)
	}
	out, _, _ = runAI(t, dir, &fakeAI{}, "", "-o", "json", "ai", "task", "list", "prod")
	if want := `{"instance":"prod","tasks":[]}`; strings.TrimSpace(out) != want {
		t.Errorf("no tasks as JSON: %s", out)
	}
}

// show has the prompt and every answer the gateway sent, one that failed and
// one by a deeper model among them.
func TestTaskShow(t *testing.T) {
	dir, _ := aiInstance(t)
	task := brief
	task.Prompt = "What is due today?\nBe short."
	as := control.Answers{Version: control.Version, Task: task, Older: 7}
	for i := range 3 {
		slot := time.Date(2026, 12, 23-i, 6, 0, 0, 0, time.UTC)
		as.Answers = append(as.Answers, control.Answer{Slot: slot, AnsweredAt: slot.Add(4 * time.Minute), Depth: backend.Casual, Content: fmt.Sprintf("answer %d\n\nand more", i)})
	}
	as.Answers[1].Depth = backend.Deep
	as.Answers[2] = control.Answer{Slot: as.Answers[2].Slot, Failed: "too-large"}

	gw := &fakeAI{answers: as}
	out, _, code := runAI(t, dir, gw, "", "ai", "task", "show", "prod", "brief")
	const want = `"brief" in "prod"

  depth    casual
  when     every day at 07:00, Europe/Copenhagen time, and it may start up to 1h later
  at most  5 minutes of the model each time

Prompt:
    What is due today?
    Be short.

For 2026-12-23 07:00 CET, answered at 2026-12-23 07:04 CET:
    answer 0

    and more

For 2026-12-22 07:00 CET, answered at 2026-12-22 07:04 CET by a deep model:
    answer 1

    and more

For 2026-12-21 07:00 CET, there is no answer (too-large)

7 older answers are kept that this farcast does not show.
`
	if code != 0 || out != want || !slices.Equal(gw.calls, []string{"answers brief"}) {
		t.Errorf("exit %d, asked %v, got:\n%s\nwant:\n%s", code, gw.calls, out, want)
	}

	out, _, _ = runAI(t, dir, gw, "", "-o", "json", "ai", "task", "show", "prod", "brief")
	var doc aiTaskShowResult
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Instance != "prod" || doc.Task != task || !slices.Equal(doc.Answers, as.Answers) || doc.Older != 7 {
		t.Errorf("got %+v", doc)
	}
}

// Its answers cannot be brought back, so it asks, naming what goes, and a no
// removes nothing.
func TestTaskRemoveAsksFirst(t *testing.T) {
	dir, _ := aiInstance(t)
	tasks := control.Tasks{Version: control.Version, Tasks: fullState().Tasks}
	setInteractive(t, true)

	gw := &fakeAI{tasks: tasks}
	_, errOut, code := runAI(t, dir, gw, "n\n", "ai", "task", "remove", "prod", "brief")
	if want := "Remove \"brief\" from \"prod\"? Its answers go with it, and so does the one that is due now. [y/N]: Aborted.\n"; code != 0 || errOut != want {
		t.Errorf("no: exit %d, %q, want %q", code, errOut, want)
	}
	if !slices.Equal(gw.calls, []string{"tasks"}) {
		t.Errorf("no: asked %v", gw.calls)
	}

	gw = &fakeAI{tasks: tasks}
	out, _, code := runAI(t, dir, gw, "y\n", "ai", "task", "remove", "prod", "brief")
	if code != 0 || !slices.Equal(gw.calls, []string{"tasks", "remove brief"}) || !strings.HasPrefix(out, `Removed "brief" from "prod"`) {
		t.Errorf("yes: exit %d, asked %v, %q", code, gw.calls, out)
	}

	// An application's task of the same name is not the operator's to remove.
	// But one that broke off while it was added is listed nowhere, so the
	// gateway is told in any case.
	gw = &fakeAI{tasks: tasks, remove: &allthing.Refusal{Code: control.CodeNotFound, Text: "there is no task of this name"}}
	_, errOut, code = runAI(t, dir, gw, "", "ai", "task", "remove", "prod", "digest")
	if want := `farcast: you have no task "digest" in "prod"; if adding it broke off, what was left of it is gone now, and 'farcast ai task list prod' shows what there is` + "\n"; code != 1 || errOut != want {
		t.Errorf("an application's: exit %d, %q, want %q", code, errOut, want)
	}
	if !slices.Equal(gw.calls, []string{"tasks", "remove digest"}) {
		t.Errorf("an application's: asked %v", gw.calls)
	}

	setInteractive(t, false)
	gw = &fakeAI{tasks: tasks}
	out, _, code = runAI(t, dir, gw, "", "-o", "json", "ai", "task", "remove", "prod", "brief", "-y")
	if want := `{"instance":"prod","task":"brief","removed":true}`; code != 0 || !slices.Equal(gw.calls, []string{"remove brief"}) || strings.TrimSpace(out) != want {
		t.Errorf("--yes: exit %d, asked %v, %s", code, gw.calls, out)
	}
}
