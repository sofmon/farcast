package cli

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/control"
)

// fullState has something in every field a gateway can fill.
func fullState() control.State {
	at := time.Date(2026, 12, 24, 5, 30, 0, 0, time.UTC)
	digest := control.Task{Name: "digest", Depth: backend.Focused, Every: "4h", Within: "2h0m0s", Zone: "UTC", CeilingMinutes: 10}
	return control.State{
		Version: control.Version, At: at, Instance: "prod",
		Depths: []control.Depth{
			{Depth: backend.Casual, Model: "small-8b", State: "ready"},
			{Depth: backend.Focused, Model: "large-70b", State: "asleep"},
			{Depth: backend.Deep, State: "absent"},
		},
		External: true,
		Holds: []control.Hold{
			{Reason: "cost", Text: "the next window does not fit in the month", MissingUSD: 4.2},
			{Reason: "operator", Since: at.Add(-2 * time.Hour), Text: "you asked for it; 'farcast ai release prod' ends it"},
			{Reason: "runtime", Since: at.Add(-30 * time.Minute), Text: "a window failed. The next may open at 06:00 UTC"},
		},
		Storage: "ready", Loaded: true,
		Window: &control.Window{
			Open: at.Add(-10 * time.Minute), Model: "small-8b", Phase: "ready", Until: at.Add(50 * time.Minute),
			USD: 0.8, Tasks: []string{"operator/brief", "app/shop/web/tags"},
		},
		Next: []control.Window{{
			Open: at.Add(3 * time.Hour), Model: "large-70b", Phase: "planned", Until: at.Add(4 * time.Hour),
			USD: 2.25, Tasks: []string{"app/shop/web/digest"}, Late: true,
		}},
		Tasks: []control.TaskState{
			{Owner: "operator", Task: brief, Added: at.Add(-240 * time.Hour), Next: at.Add(30 * time.Minute), Waiting: 1, Last: at.Add(-23 * time.Hour)},
			{Owner: "app/shop/web", Task: digest, Added: at.Add(-240 * time.Hour), Next: at.Add(150 * time.Minute), Waiting: 7, Behind: 2, Last: at.Add(-90 * time.Minute), LastFailed: true},
		},
		Money: control.Money{
			Metered: true, At: at.Add(-20 * time.Second), Level: "warning", LimitUSD: 150, SpentUSD: 91.5,
			WindowsUSD: 12.25, FreeUSD: 31, PeriodEnd: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), MonthUSD: 22.4,
		},
	}
}

// The whole report, so that a line that goes wrong or goes missing shows.
func TestAIStatusShowsAllItWasTold(t *testing.T) {
	dir, _ := aiInstance(t)
	out, errOut, code := runAI(t, dir, &fakeAI{state: fullState()}, "", "ai", "status", "prod")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	const want = `AllThing in "prod", at 2026-12-24 06:30 CET

  casual   small-8b   up, and answers now
  focused  large-70b  down until a window needs it
  deep     -          no model serves it, so work of this depth is refused
  public   enabled    work that may leave the instance can go to a public model
  storage  ready      tasks, waiting work and answers can be read and kept

No window opens now:
  Held by the cost limit: the next window does not fit in the month
    USD 4.20 is missing for the next one
    it clears when there is room again: 'farcast costs prod' shows what spends, and the month starts over at its end
  Held by you since 2026-12-24 04:30 CET: you asked for it; 'farcast ai release prod' ends it
  Held by a failed model since 2026-12-24 06:00 CET: a window failed. The next may open at 06:00 UTC
    'farcast ai release prod' clears it

Open now: small-8b, answering, since 2026-12-24 06:20 CET and until 2026-12-24 07:20 CET at the latest, for about USD 0.80
  for operator/brief, app/shop/web/tags

Next windows:
  2026-12-24 09:30 CET  large-70b, for about USD 2.25
    for app/shop/web/digest
    some of this work starts later than its task allows

Tasks:
  TASK                 DEPTH    WHEN                NEXT                  WAITING  BEHIND  LAST
  brief                casual   every day at 07:00  2026-12-24 07:00 CET  1        0       2026-12-23 07:30 CET
  app/shop/web/digest  focused  every 4 hours       2026-12-24 08:00 UTC  7        2       2026-12-24 04:00 UTC, without an answer

This month, until 2027-01-01, as the kernel counted it at 2026-12-24 06:29 CET:
  limit      USD   150.00  the whole instance's; the kernel says "warning"
  spent      USD    91.50  by everything in the instance
  windows    USD    12.25  of that, what AllThing's windows have cost
  free       USD    31.00  what a window may still cost
  tasks      USD    22.40  what the tasks cost in a full month, each using all it may
`
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

// What a gateway answers before it has a model, a task or a kernel to read:
// the first thing an operator sees after 'ai deploy'.
func TestAIStatusOfAGatewayThatHasNothingYet(t *testing.T) {
	dir, _ := aiInstance(t)
	st := control.State{
		Version: control.Version, At: time.Date(2026, 12, 24, 5, 30, 0, 0, time.UTC), Instance: "prod", Storage: "sealed",
		Depths: []control.Depth{{Depth: backend.Casual, State: "absent"}},
		Holds:  []control.Hold{{Reason: "storage", Text: "storage is sealed"}},
		Money:  control.Money{Why: "the kernel has written no status yet"},
	}
	out, _, code := runAI(t, dir, &fakeAI{state: st}, "", "ai", "status", "prod")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, want := range []string{
		"  casual   -       no model serves it, so work of this depth is refused\n",
		"  public   none    no work goes to a public model\n",
		"'farcast storage unseal prod' opens storage",
		"The gateway has not read its tasks since it started",
		"so no window opens: the kernel has written no status yet\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("it does not say %q:\n%s", want, out)
		}
	}
	for _, wrong := range []string{"0.00", "No tasks", "none is planned", "the cost limit", "since 0001"} {
		if strings.Contains(out, wrong) {
			t.Errorf("what is not known is said to be %q:\n%s", wrong, out)
		}
	}

	// Once it has read them, that there are none is true.
	st.Loaded, st.Storage, st.Holds = true, "ready", []control.Hold{{Reason: "cost", Text: "the kernel has written no status yet"}}
	out, _, _ = runAI(t, dir, &fakeAI{state: st}, "", "ai", "status", "prod")
	for _, want := range []string{
		"No window is open and none is planned.",
		"No tasks. 'farcast ai task add prod <name>' adds one.",
		"  Held because the spending is not known: the kernel has written no status yet\n",
		"'farcast kernel deploy prod'",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("it does not say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "the month starts over") {
		t.Errorf("a new month does not bring a meter:\n%s", out)
	}

	st.Loaded, st.Storage, st.Holds = false, "damaged", []control.Hold{{Reason: "storage", Text: "something AllThing keeps in storage cannot be read"}}
	out, _, _ = runAI(t, dir, &fakeAI{state: st}, "", "ai", "status", "prod")
	if !strings.Contains(out, "it answers, but something AllThing keeps under system/allthing/ cannot be read") || strings.Contains(out, "storage state") {
		t.Errorf("a key holder that is well is blamed:\n%s", out)
	}

	st.Storage, st.Holds = "unavailable", []control.Hold{{Reason: "storage", Text: "storage does not answer"}}
	out, _, _ = runAI(t, dir, &fakeAI{state: st}, "", "ai", "status", "prod")
	for _, want := range []string{"the key holder, or the bucket behind it, does not answer AllThing", "if that is serving, the bucket or the key holder's grant on it is what fails"} {
		if !strings.Contains(out, want) {
			t.Errorf("it does not say %q:\n%s", want, out)
		}
	}
}

func TestAIStatusAsJSONIsTheStateAsItCame(t *testing.T) {
	dir, _ := aiInstance(t)
	out, _, code := runAI(t, dir, &fakeAI{state: fullState()}, "", "-o", "json", "ai", "status", "prod")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var doc struct {
		Instance string
		State    control.State
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Instance != "prod" || !reflect.DeepEqual(doc.State, fullState()) {
		t.Errorf("got %+v\nwant %+v", doc.State, fullState())
	}
}
