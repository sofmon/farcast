package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/farsight/cli/internal/allthing"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/fatline/tunnel"
)

// fakeAI is AllThing's gateway as the commands see it: it answers what the
// test gave it, or fails every call with err, and keeps what it was asked.
type fakeAI struct {
	state   control.State
	quote   control.Quote
	adds    control.Quote // what AddTask says was added
	tasks   control.Tasks
	answers control.Answers
	err     error
	remove  error // of RemoveTask alone

	opened int
	calls  []string
	quoted control.Task
	added  control.AddTask
}

func (f *fakeAI) State(context.Context) (control.State, error) {
	f.calls = append(f.calls, "state")
	return f.state, f.err
}

func (f *fakeAI) Quote(_ context.Context, task control.Task) (control.Quote, error) {
	f.calls, f.quoted = append(f.calls, "quote"), task
	return f.quote, f.err
}

func (f *fakeAI) AddTask(_ context.Context, add control.AddTask) (control.Quote, error) {
	f.calls, f.added = append(f.calls, "add"), add
	return f.adds, f.err
}

func (f *fakeAI) RemoveTask(_ context.Context, name string) error {
	f.calls = append(f.calls, "remove "+name)
	return errors.Join(f.err, f.remove)
}

func (f *fakeAI) Tasks(context.Context) (control.Tasks, error) {
	f.calls = append(f.calls, "tasks")
	return f.tasks, f.err
}

func (f *fakeAI) Answers(_ context.Context, name string) (control.Answers, error) {
	f.calls = append(f.calls, "answers "+name)
	return f.answers, f.err
}

func (f *fakeAI) Hold(context.Context) error {
	f.calls = append(f.calls, "hold")
	return f.err
}

func (f *fakeAI) Release(context.Context) error {
	f.calls = append(f.calls, "release")
	return f.err
}

// aiInstance is a connected instance with AllThing deployed, on a machine in
// Copenhagen.
func aiInstance(t *testing.T) (config.Dir, *config.InstanceMetadata) {
	t.Helper()
	t.Setenv("TZ", "Europe/Copenhagen")
	dir := config.Dir(t.TempDir())
	meta := connectedInstance(t, dir, "prod")
	meta.AI = &config.AI{Deployed: true, Applied: true, LeafExpires: time.Now().Add(80 * 24 * time.Hour)}
	saveMeta(t, dir, meta)
	return dir, meta
}

func saveMeta(t *testing.T, dir config.Dir, meta *config.InstanceMetadata) {
	t.Helper()
	if err := dir.SaveInstanceMetadata(meta.Name, meta); err != nil {
		t.Fatal(err)
	}
}

// runAI runs `farcast <args>` through the router, with stdin and with gw in
// the place of the gateway.
func runAI(t *testing.T, dir config.Dir, gw *fakeAI, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	saved := openAllThingDefault
	openAllThingDefault = func(context.Context, *Env, string) (aiClient, func(), error) {
		gw.opened++
		return gw, func() {}, nil
	}
	defer func() { openAllThingDefault = saved }()
	var out, errb bytes.Buffer
	code = run(t.Context(), append([]string{"farcast", "--config", string(dir)}, args...), strings.NewReader(stdin), &out, &errb)
	return out.String(), errb.String(), code
}

// aiEnvelope is the message and the kind in a JSON error envelope.
func aiEnvelope(t *testing.T, stdout string) (message, kind string) {
	t.Helper()
	var doc struct {
		Error struct{ Message, Kind string }
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("not an error envelope: %q", stdout)
	}
	return doc.Error.Message, doc.Error.Kind
}

// everyAICommand is each command that speaks to the gateway, with nothing left
// to ask.
var everyAICommand = [][]string{
	{"ai", "status", "prod"},
	{"ai", "hold", "prod"},
	{"ai", "release", "prod"},
	{"ai", "task", "list", "prod"},
	{"ai", "task", "show", "prod", "brief"},
	{"ai", "task", "remove", "prod", "brief", "--yes"},
	{"ai", "task", "add", "prod", "brief", "--depth", "casual", "--every", "day", "--prompt-file", "-", "--yes"},
}

// An instance that could not answer is refused from its record, with what
// would help, and no tunnel is opened to find out.
func TestAIIsRefusedFromTheRecordWhereThereIsNoGatewayToAsk(t *testing.T) {
	dir, meta := aiInstance(t)
	for _, row := range []struct {
		name   string
		change func()
		want   string
		kind   string
	}{
		{"no AI block", func() { meta.AI = nil }, `instance "prod" has no AllThing; run 'farcast ai deploy prod'`, kindInternal},
		{"not deployed", func() { meta.AI = &config.AI{} }, `instance "prod" has no AllThing; run 'farcast ai deploy prod'`, kindInternal},
		{"no tunnel", func() { meta.AI, meta.Carrier = &config.AI{Deployed: true}, nil }, `instance "prod" has no tunnel; run 'farcast connect prod' first`, kindNotConnected},
	} {
		row.change()
		saveMeta(t, dir, meta)
		for _, args := range everyAICommand {
			gw := &fakeAI{}
			out, _, code := runAI(t, dir, gw, "a prompt", append([]string{"-o", "json"}, args...)...)
			if msg, kind := aiEnvelope(t, out); code != 1 || msg != row.want || kind != row.kind {
				t.Errorf("%s: %v: exit %d, %q (%s), want %q (%s)", row.name, args, code, msg, kind, row.want, row.kind)
			}
			if gw.opened != 0 {
				t.Errorf("%s: %v opened a tunnel", row.name, args)
			}
		}
	}
}

// Each way a call fails says what to do about it, whichever command met it,
// and none of them holds the prompt that was on its way.
func TestAFailedAICallSaysWhatToDo(t *testing.T) {
	const canary = "CANARY-prompt-7f3a"
	dir, _ := aiInstance(t)
	refused := func(code, text string) error { return &allthing.Refusal{Code: code, Text: text, Status: 409} }
	for _, row := range []struct {
		err  error
		want string
		kind string
	}{
		{fmt.Errorf("reaching: %w", tunnel.ErrUnknownRoute), "run 'farcast redeploy prod'", kindVersionSkew},
		{fmt.Errorf("reaching: %w", tunnel.ErrServiceUnreachable), "is not running in \"prod\"; 'farcast ps prod --all' shows whether it runs, and 'farcast ai deploy prod' deploys it again", kindTunnelUnreachable},
		{fmt.Errorf("%w: expired", allthing.ErrNotTheGateway), "'farcast ai deploy prod' renews them", kindInternal},
		{fmt.Errorf("%w: bad certificate", allthing.ErrCertificateRefused), "'farcast ai deploy prod' gives it the one on this machine", kindInternal},
		{&allthing.VersionError{Got: control.Version + 1}, "use a farcast at least as new as the gateway", kindVersionSkew},
		{&allthing.VersionError{Got: control.Version - 1}, "'farcast ai deploy prod' deploys this farcast's", kindVersionSkew},
		{fmt.Errorf("asking: %w", context.DeadlineExceeded), "asking", kindTimeout},
		{errors.New("connection reset"), "connection reset", kindTunnelUnreachable},
		{fmt.Errorf("asking: %w; %w", io.ErrUnexpectedEOF, allthing.ErrUnanswered),
			"asking: unexpected EOF; it may have been done all the same; 'farcast ai status prod' shows how it stands", kindTunnelUnreachable},
		{refused("sealed", "storage is sealed"), "AllThing refused: storage is sealed (sealed); 'farcast storage unseal prod' opens storage", kindInternal},
		{refused(control.CodeNotFound, "there is none"), "'farcast ai task list prod' shows what there is", kindInternal},
		{refused(control.CodeDearer, "it costs more now"), "nothing was added", kindInternal},
		{refused("unavailable", "storage did not answer"), "'farcast ai status prod' shows how it stands", kindInternal},
		{refused("something-new", "words"), "AllThing refused: words (something-new)", kindInternal},
	} {
		for _, args := range everyAICommand {
			out, errOut, code := runAI(t, dir, &fakeAI{err: row.err}, canary, append([]string{"-o", "json"}, args...)...)
			if msg, kind := aiEnvelope(t, out); code != 1 || !strings.Contains(msg, row.want) || kind != row.kind {
				t.Errorf("%v on %v: exit %d, %q (%s), want %q (%s)", args, row.err, code, msg, kind, row.want, row.kind)
			}
			if strings.Contains(out+errOut, canary) {
				t.Errorf("%v on %v shows the prompt", args, row.err)
			}
		}
	}
}

// The gateway's certificates lapse by themselves and nothing renews them by
// itself, so every command says it in time, on stderr, and goes on.
func TestAICommandsWarnBeforeTheCertificatesLapse(t *testing.T) {
	dir, meta := aiInstance(t)
	for _, row := range []struct {
		left time.Duration
		want string
	}{
		{22 * 24 * time.Hour, ""},
		{20 * 24 * time.Hour, "lapse on "},
		{-time.Hour, "lapsed on "},
	} {
		meta.AI.LeafExpires = time.Now().Add(row.left)
		saveMeta(t, dir, meta)
		for _, args := range everyAICommand {
			_, errOut, code := runAI(t, dir, &fakeAI{}, "a prompt", append([]string{"-o", "json"}, args...)...)
			if code != 0 {
				t.Fatalf("%v: exit %d: %s", args, code, errOut)
			}
			if row.want == "" {
				if errOut != "" {
					t.Errorf("%v warned %s before the end: %s", args, row.left, errOut)
				}
				continue
			}
			if !strings.Contains(errOut, row.want+meta.AI.LeafExpires.UTC().Format("2006-01-02")+"; 'farcast ai deploy prod' renews them") {
				t.Errorf("%v, %s before the end, says %q", args, row.left, errOut)
			}
		}
	}
}

// hostile sets every string below v to one that would act on a terminal, so
// that a field a later version adds is covered as well.
func hostile(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString("x" + hostileControls)
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			return
		}
		for i := range v.NumField() {
			hostile(v.Field(i))
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		hostile(v.Index(0))
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		hostile(v.Elem())
	}
}

// Every word of the gateway's, and through it an application's or a model's,
// is made safe before a terminal sees it.
func TestNothingTheGatewaySaysActsOnTheTerminal(t *testing.T) {
	dir, _ := aiInstance(t)
	gw := &fakeAI{}
	hostile(reflect.ValueOf(&gw.state).Elem())
	hostile(reflect.ValueOf(&gw.quote).Elem())
	hostile(reflect.ValueOf(&gw.tasks).Elem())
	hostile(reflect.ValueOf(&gw.answers).Elem())
	gw.state.Money.Metered = true

	for _, unmetered := range []bool{false, true} {
		gw.state.Money.Metered = !unmetered
		if unmetered {
			gw.quote.Refused = "" // the task is shown, and not only refused
		}
		for _, args := range everyAICommand {
			out, errOut, _ := runAI(t, dir, gw, "a prompt", args...)
			if slices.Contains([]string{"hold", "release"}, args[1]) || slices.Contains(args, "remove") {
				continue // they print nothing of the gateway's
			}
			quotedOnTheTerminal(t, "x", map[string]string{"stdout": out, "stderr": errOut})
		}
	}

	// The answer itself is in there, line by line.
	gw.answers = control.Answers{Task: control.Task{Name: "brief", Zone: "UTC"}, Answers: []control.Answer{{Content: "one\r\n\ntwo\ta\x07b"}}}
	out, _, _ := runAI(t, dir, gw, "", "ai", "task", "show", "prod", "brief")
	if want := "    one\n\n    two\ta\\ab\n"; !strings.Contains(out, want) {
		t.Errorf("the answer's lines are not kept, want %q in:\n%s", want, out)
	}
}

func TestAIHoldAndRelease(t *testing.T) {
	dir, _ := aiInstance(t)
	for _, row := range []struct {
		command string
		held    bool
		says    []string
	}{
		{"hold", true, []string{"One that is open goes on until its work is done.", "'farcast ai release prod'"}},
		{"release", false, []string{"may open windows in \"prod\" again", "'farcast ai status prod' shows whether the cost limit or storage still holds them"}},
	} {
		gw := &fakeAI{}
		out, _, code := runAI(t, dir, gw, "", "ai", row.command, "prod")
		if code != 0 || !slices.Equal(gw.calls, []string{row.command}) {
			t.Errorf("%s: exit %d, asked %v", row.command, code, gw.calls)
		}
		for _, want := range row.says {
			if !strings.Contains(out, want) {
				t.Errorf("%s does not say %q:\n%s", row.command, want, out)
			}
		}
		out, _, _ = runAI(t, dir, &fakeAI{}, "", "-o", "json", "ai", row.command, "prod")
		if want := fmt.Sprintf(`{"instance":"prod","held":%t}`, row.held); strings.TrimSpace(out) != want {
			t.Errorf("%s gives %s, want %s", row.command, out, want)
		}
	}
}

func TestTheMachinesZoneIsAnIANAName(t *testing.T) {
	link := func(target string, err error) func() (string, error) {
		return func() (string, error) { return target, err }
	}
	for _, row := range []struct {
		name, tz string
		link     func() (string, error)
		want     string
	}{
		{"macOS", "", link("/var/db/timezone/zoneinfo/Europe/Amsterdam", nil), "Europe/Amsterdam"},
		{"Linux", "", link("../usr/share/zoneinfo/America/Argentina/Ushuaia", nil), "America/Argentina/Ushuaia"},
		{"TZ comes first", "Asia/Tokyo", link("/usr/share/zoneinfo/UTC", nil), "Asia/Tokyo"},
		{"TZ as a file", ":/usr/share/zoneinfo/Asia/Tokyo", nil, "Asia/Tokyo"},
		{"TZ as a rule", "CET-1CEST", link("/usr/share/zoneinfo/Asia/Tokyo", nil), ""},
		{"no link", "", link("", errors.New("not a link")), ""},
		{"Local names no place", "Local", nil, ""},
	} {
		if got := zoneOf(row.tz, row.link); got != row.want {
			t.Errorf("%s: %q, want %q", row.name, got, row.want)
		}
	}
}

// brief is the operator's task the tests use.
var brief = control.Task{
	Name: "brief", Depth: backend.Casual, Every: "day", At: "07:00", Within: "1h0m0s",
	Zone: "Europe/Copenhagen", CeilingMinutes: 5,
}
