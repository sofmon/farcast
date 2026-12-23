package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
)

const sdk = "../../sdk/go/"

// The SDK is a separate module and cannot import this package, so the words of
// the contract exist twice. This asserts that the two copies agree, in both
// directions. If it fails, make them match; do not relax it.
func TestWireCodesMatchTheSDK(t *testing.T) {
	ours := constants(t, "wire.go", `Code([A-Za-z]+)`)
	theirs := constants(t, sdk+"aiwire.go", `AICode([A-Za-z]+)`)

	// The two codes the SDK has no word for, by design.
	if ours["Upstream"] != CodeUpstream || ours["Unavailable"] != CodeUnavailable {
		t.Fatalf("parsed as %q and %q from our own source", ours["Upstream"], ours["Unavailable"])
	}
	delete(ours, "Upstream")
	delete(ours, "Unavailable")

	if !maps.Equal(ours, theirs) {
		t.Errorf("the codes differ:\nhere    %v\nthe SDK %v", ours, theirs)
	}
}

// Words other than the codes that both ends must spell the same.
func TestWireWordsMatchTheSDK(t *testing.T) {
	src := read(t, sdk+"ai.go") + read(t, sdk+"aiwire.go") + read(t, sdk+"storageclient.go")
	for name, want := range map[string]string{
		"Private": string(backend.Private), "ExternalAllowed": string(backend.External),
		"Casual": string(backend.Casual), "Focused": string(backend.Focused), "Deep": string(backend.Deep),
		"RoleSystem": string(backend.RoleSystem), "RoleUser": string(backend.RoleUser), "RoleAssistant": string(backend.RoleAssistant),
		"AIReady": StateReady, "AIStarting": StateStarting, "AIAsleep": StateAsleep, "AIHeld": StateHeld, "AIAbsent": StateAbsent,
		"HoldCost": HoldCost, "HoldStorage": HoldStorage, "HoldRuntime": HoldRuntime, "HoldOperator": HoldOperator,
		"headerPrivacy": HeaderPrivacy, "headerDepth": HeaderDepth, "headerCode": HeaderCode, "headerRetryAfter": HeaderRetryAfter,
		"aiEventState": EventState, "aiEventDelta": EventDelta, "aiEventDone": EventDone, "aiEventError": EventError,
	} {
		m := regexp.MustCompile(`(?m)^\s*` + name + `(?:\s+[A-Z][A-Za-z]*)?\s*=\s*"([^"]*)"`).FindStringSubmatch(src)
		if m == nil {
			t.Errorf("the SDK does not declare %s", name)
			continue
		}
		if m[1] != want {
			t.Errorf("%s is %q in the SDK and %q here", name, m[1], want)
		}
	}
}

// The document's table, this package and the SDK's mapping are one table.
func TestTheDocumentListsEveryCode(t *testing.T) {
	doc := read(t, "../docs/wire.md")
	rows := regexp.MustCompile("(?m)^\\| `([a-z-]+)` \\| ([0-9]{3}) \\| `(Err[A-Za-z]+)` \\|").FindAllStringSubmatch(doc, -1)

	sentinels := map[string]string{} // code → the SDK's sentinel, from its map
	codes := constants(t, sdk+"aiwire.go", `AICode([A-Za-z]+)`)
	for _, m := range regexp.MustCompile(`(?m)^\s*AICode([A-Za-z]+):\s*(Err[A-Za-z]+),`).FindAllStringSubmatch(read(t, sdk+"aiwire.go"), -1) {
		sentinels[codes[m[1]]] = m[2]
	}
	sentinels[CodeUpstream] = "ErrAIUnavailable"
	sentinels[CodeUnavailable] = "ErrAIUnavailable"

	listed := map[string]bool{}
	for _, row := range rows {
		code, status, sentinel := row[1], row[2], row[3]
		listed[code] = true
		if got := strconv.Itoa(HTTPStatus(code)); got != status {
			t.Errorf("%s: the document says %s and the gateway %s", code, status, got)
		}
		if sentinels[code] != sentinel {
			t.Errorf("%s: the document says %s and the SDK %q", code, sentinel, sentinels[code])
		}
	}
	for code := range httpStatus {
		if !listed[code] {
			t.Errorf("the document does not list %q", code)
		}
	}
	for code := range sentinels {
		if _, ok := httpStatus[code]; !ok {
			t.Errorf("%q has no HTTP status", code)
		}
	}
}

// The numbers of the contract. Applications already built rely on them, so
// they are written out here instead of being compared with themselves.
func TestTheNumbersAreTheDocuments(t *testing.T) {
	if MaxRequestBytes != 4<<20 {
		t.Errorf("a request may have %d bytes, not 4 MiB", MaxRequestBytes)
	}
	if Heartbeat != 15*time.Second {
		t.Errorf("the heartbeat is %v, not 15 s", Heartbeat)
	}
	sdk, err := os.ReadFile("../../sdk/go/aiclient.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"aiSilenceTimeout = 60 * time.Second", // four heartbeats
		"aiHeaderTimeout = 30 * time.Second",
		"aiCallTimeout = 30 * time.Second",
		"maxAIAnswer = 16 << 20",
		"maxAIEvent  = 1 << 20",
	} {
		if !strings.Contains(string(sdk), line) {
			t.Errorf("the SDK no longer says %q, and the document does", line)
		}
	}
	doc, err := os.ReadFile("../docs/wire.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, words := range []string{
		"At most 4 MiB", "at least one event every 15 seconds", "after 60 seconds of silence",
		"within 15 seconds", "gives up after 30", "larger than 1 MiB", "larger than 16 MiB",
	} {
		if !strings.Contains(string(doc), words) {
			t.Errorf("the document no longer says %q", words)
		}
	}
}

func TestAMomentIsWrittenOneWay(t *testing.T) {
	at := time.Date(2026, 12, 22, 9, 4, 9, 987654321, time.FixedZone("", 2*60*60))
	got, err := json.Marshal(ResultBody{AnsweredAt: Moment{at}})
	if err != nil || !strings.Contains(string(got), `"answered_at":"2026-12-22T07:04:09Z"`) {
		t.Errorf("%s, %v", got, err)
	}
}

func TestAnUndeclaredCodeIsAServerError(t *testing.T) {
	if got := HTTPStatus("no-such-code"); got != http.StatusInternalServerError {
		t.Errorf("HTTPStatus = %d, want 500", got)
	}
}

type exchange struct {
	Name string `json:"name"`
	Call struct {
		Op string `json:"op"`
	} `json:"call"`
	Request struct {
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Headers map[string]string `json:"headers"`
		Body    json.RawMessage   `json:"body"`
	} `json:"request"`
	Response struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    json.RawMessage   `json:"body"`
		Stream  *string           `json:"stream"`
	} `json:"response"`
}

func fixtures(t *testing.T) []exchange {
	t.Helper()
	var doc struct {
		Version   int        `json:"version"`
		Exchanges []exchange `json:"exchanges"`
	}
	if err := json.Unmarshal([]byte(read(t, "../docs/wire-fixtures.json")), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != 1 || len(doc.Exchanges) == 0 {
		t.Fatalf("version %d with %d exchanges", doc.Version, len(doc.Exchanges))
	}
	return doc.Exchanges
}

func header(m map[string]string) http.Header {
	h := http.Header{}
	for k, v := range m {
		h.Set(k, v)
	}
	return h
}

// The requests in the fixtures are read the way the fixtures say: accepted, or
// refused with exactly the refusal that is written there.
func TestFixtureRequestsAreReadAsWritten(t *testing.T) {
	refusedHere := 0
	for _, x := range fixtures(t) {
		if x.Call.Op != "chat" && x.Call.Op != "submit" {
			continue
		}
		t.Run(x.Name, func(t *testing.T) {
			err := func() error {
				if x.Call.Op == "chat" {
					if _, err := ReadTerms(header(x.Request.Headers)); err != nil {
						return err
					}
				} else if err := NoTerms(header(x.Request.Headers)); err != nil {
					return err
				}
				messages, err := readBody(bytes.NewReader(x.Request.Body))
				if err != nil {
					return err
				}
				same(t, x.Request.Body, MessagesBody{Messages: messages})
				return nil
			}()

			wantRefused := x.Response.Headers[HeaderCode] == CodeBadRequest
			if (err != nil) != wantRefused {
				t.Fatalf("reading the request gave %v; the fixture answers %d", err, x.Response.Status)
			}
			if err == nil {
				return
			}
			refusedHere++
			var r *Refusal
			if !errors.As(err, &r) {
				t.Fatalf("%v is not a Refusal", err)
			}
			same(t, x.Response.Body, ErrorBody(*r))
		})
	}
	if refusedHere == 0 {
		t.Error("no fixture is refused by the reader, so its refusals are not pinned")
	}
}

// The responses in the fixtures are ones this package's types can say, with
// nothing left over, and every code has one.
func TestFixtureResponsesAreOnesTheGatewayCanGive(t *testing.T) {
	seen := map[string]bool{}
	// Some exchanges answer as something else would: a newer gateway, a
	// faulty one, or whatever stands in front of a dead one.
	foreign := []string{"chat-unknown-code", "chat-no-code", "cancel-no-code",
		"chat-depth-missing", "chat-damaged-piece",
		"result-origin-missing", "result-depth-missing", "result-code-beats-status",
		"chat-from-a-newer-gateway", "result-from-a-newer-gateway", "status-from-a-newer-gateway"}

	for _, x := range fixtures(t) {
		if slices.Contains(foreign, x.Name) {
			continue
		}
		t.Run(x.Name, func(t *testing.T) {
			if code := x.Response.Headers[HeaderCode]; code != "" {
				seen[code] = true
				if got := HTTPStatus(code); got != x.Response.Status {
					t.Errorf("%s travels with %d, not %d", code, got, x.Response.Status)
				}
				if body := says[ErrorBody](t, x.Response.Body); body.Code != code {
					t.Errorf("the header says %q and the body %q", code, body.Code)
				}
				return
			}
			switch x.Call.Op {
			case "chat":
				if x.Response.Stream == nil || x.Response.Status != http.StatusOK {
					t.Fatal("a chat is answered with 200 and a stream")
				}
				for _, code := range eventCodes(t, *x.Response.Stream) {
					seen[code] = true
				}
			case "submit":
				says[AcceptedBody](t, x.Response.Body)
			case "result":
				says[ResultBody](t, x.Response.Body)
			case "status":
				says[StatusBody](t, x.Response.Body)
			}
		})
	}
	for code := range httpStatus {
		if !seen[code] {
			t.Errorf("no fixture answers %q", code)
		}
	}
}

// eventCodes checks the events of a stream that are whole, and returns the
// codes of its error events. The deliberately damaged fixtures end in an event
// that is not, or carry a done event this package would never write.
func eventCodes(t *testing.T, stream string) []string {
	t.Helper()
	var codes []string
	blocks := strings.Split(strings.ReplaceAll(stream, "\r\n", "\n"), "\n\n")
	for _, block := range blocks[:len(blocks)-1] {
		event, data, _ := strings.Cut(block, "\n")
		raw := json.RawMessage(strings.TrimPrefix(data, "data: "))
		switch strings.TrimPrefix(event, "event: ") {
		case EventState:
			says[StateData](t, raw)
		case EventDelta:
			says[DeltaData](t, raw)
		case EventDone:
			if strings.Contains(string(raw), `"served"`) {
				says[Served](t, raw)
			}
		case EventError:
			codes = append(codes, says[ErrorBody](t, raw).Code)
		}
	}
	return codes
}

// says decodes raw as a T and asserts that a T says exactly that.
func says[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var v T
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("%T cannot say %s: %v", v, raw, err)
	}
	same(t, raw, v)
	return v
}

// same asserts that v encodes to the JSON in raw.
func same(t *testing.T, raw json.RawMessage, v any) {
	t.Helper()
	enc, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(enc, &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Errorf("written %s\nfixture %s", enc, raw)
	}
}

func TestSayingNothingAboutPrivacyIsPrivate(t *testing.T) {
	for _, h := range []http.Header{{}, {HeaderPrivacy: {""}}, {HeaderPrivacy: {"private"}}} {
		if p, err := parsePrivacy(h); err != nil || p != backend.Private {
			t.Errorf("parsePrivacy(%v) = %q, %v", h, p, err)
		}
	}
	if p, err := parsePrivacy(http.Header{HeaderPrivacy: {"external"}}); err != nil || p != backend.External {
		t.Errorf("external = %q, %v", p, err)
	}
}

// The one word that lets content out is matched exactly. Everything near it is
// refused, and nothing is ever read as external that is not the word itself.
func TestAnUnknownPrivacyIsRefusedNotDowngraded(t *testing.T) {
	for _, v := range [][]string{
		{"External"}, {"EXTERNAL"}, {"external,private"}, {"external private"}, {"extern"}, {"public"}, {"Private"}, {"\u0435xternal"},
		{"private", "external"}, {"external", "private"}, {"external", "external"}, {"", "external"},
	} {
		p, err := parsePrivacy(http.Header{HeaderPrivacy: v})
		var r *Refusal
		if p != "" || !errors.As(err, &r) || r.Code != CodeBadRequest {
			t.Errorf("parsePrivacy(%q) = %q, %v; want a bad-request", v, p, err)
		}
	}
}

func TestDepthMustBeStated(t *testing.T) {
	for _, d := range []backend.Depth{backend.Casual, backend.Focused, backend.Deep} {
		if got, err := parseDepth(http.Header{HeaderDepth: {string(d)}}); err != nil || got != d {
			t.Errorf("parseDepth(%q) = %q, %v", d, got, err)
		}
	}
	for _, v := range [][]string{nil, {""}, {"Casual"}, {"deeper"}, {"casual", "casual"}, {"", "deep"}} {
		h := http.Header{}
		if v != nil {
			h[HeaderDepth] = v
		}
		d, err := parseDepth(h)
		var r *Refusal
		if d != "" || !errors.As(err, &r) || r.Code != CodeBadRequest {
			t.Errorf("parseDepth(%q) = %q, %v; want a bad-request", v, d, err)
		}
	}
}

// FarCast's own headers are refused where they mean nothing, like a field. The
// case that matters: work goes out or stays by its task's permission, so an
// application that says "private" beside its work has to hear that nobody
// listened.
func TestAHeaderNobodyReadsIsRefused(t *testing.T) {
	chat := func(extra string) http.Header {
		h := http.Header{HeaderDepth: {"casual"}, HeaderPrivacy: {"private"}, "User-Agent": {"x"}, "X-Request-Id": {"1"}}
		if extra != "" {
			h[extra] = []string{"private"}
		}
		return h
	}
	if got, err := ReadTerms(chat("")); err != nil || got != (Terms{backend.Private, backend.Casual}) {
		t.Errorf("ReadTerms = %+v, %v", got, err)
	}
	if err := NoTerms(http.Header{"User-Agent": {"x"}, "Content-Type": {"application/json"}}); err != nil {
		t.Errorf("NoTerms: %v", err)
	}
	var r *Refusal
	for _, name := range []string{"X-Farcast-App", "X-Farcast-Retention", "x-farcast-privacy", "X-Farcast-"} {
		if got, err := ReadTerms(chat(name)); got != (Terms{}) || !errors.As(err, &r) || r.Code != CodeBadRequest {
			t.Errorf("a chat with %s: %+v, %v", name, got, err)
		}
	}
	for _, name := range []string{HeaderPrivacy, HeaderDepth, "X-Farcast-App"} {
		if err := NoTerms(http.Header{name: {"private"}}); !errors.As(err, &r) || r.Code != CodeBadRequest {
			t.Errorf("another call with %s: %v", name, err)
		}
	}
}

func TestReadMessagesIsStrict(t *testing.T) {
	const user = `{"role":"user","content":"hi"}`
	const assistant = `{"role":"assistant","content":"yes"}`
	const system = `{"role":"system","content":"be brief"}`
	wrap := func(m ...string) string { return `{"messages":[` + strings.Join(m, ",") + `]}` }

	for name, body := range map[string]string{
		"one message":     wrap(user),
		"with a system":   wrap(system, user),
		"a conversation":  wrap(system, user, assistant, user),
		"space around it": " " + wrap(user) + "\n",
	} {
		if _, err := readBody(strings.NewReader(body)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, body := range map[string]string{
		"nothing":              ``,
		"not JSON":             `messages`,
		"no messages":          wrap(),
		"null messages":        `{"messages":null}`,
		"no field":             `{}`,
		"an unknown field":     `{"messages":[` + user + `],"max_tokens":5}`,
		"a model":              `{"messages":[` + user + `],"model":"x"}`,
		"unknown in a message": wrap(`{"role":"user","content":"hi","name":"x"}`),
		"two bodies":           wrap(user) + wrap(user),
		"only a system":        wrap(system),
		"system last":          wrap(user, system),
		"system in the middle": wrap(user, system, user),
		"two systems":          wrap(system, system, user),
		"assistant first":      wrap(assistant, user, user),
		"assistant last":       wrap(user, assistant),
		"user twice":           wrap(user, user, user),
		"an unknown role":      wrap(`{"role":"tool","content":"hi"}`),
		"a role in capitals":   wrap(`{"role":"User","content":"hi"}`),
		"an empty message":     wrap(`{"role":"user","content":""}`),
		"an empty system":      wrap(`{"role":"system","content":""}`, user),
		"no role":              wrap(`{"content":"hi"}`),
		"a null message":       wrap(`null`),
		"a null role":          wrap(`{"role":null,"content":"hi"}`),
		"a null content":       wrap(`{"role":"user","content":null}`),
		"only null":            `null`,
		"other capitals":       `{"Messages":[` + user + `]}`,
		"capitals inside":      wrap(`{"role":"user","Content":"hi"}`),
		"the list twice":       `{"messages":[` + user + `],"messages":[` + user + `]}`,
		"the content twice":    wrap(`{"role":"user","content":"a","content":"b"}`),
		"not UTF-8":            wrap("{\"role\":\"user\",\"content\":\"caf\xe9\"}"),
		"half a character":     wrap(`{"role":"user","content":"\ud800"}`),
	} {
		got, err := readBody(strings.NewReader(body))
		var r *Refusal
		if got != nil || !errors.As(err, &r) || r.Code != CodeBadRequest {
			t.Errorf("%s: %v, %v; want a bad-request", name, got, err)
		}
	}
}

func TestReadMessagesStopsAtTheLimit(t *testing.T) {
	const head, tail = `{"messages":[{"role":"user","content":"`, `"}]}`
	fill := MaxRequestBytes - len(head) - len(tail)

	if _, err := readBody(strings.NewReader(head + strings.Repeat("a", fill) + tail)); err != nil {
		t.Errorf("a body of exactly the limit: %v", err)
	}

	// One that never ends must not be read to its end.
	src := &endless{}
	_, err := readBody(io.MultiReader(strings.NewReader(head), src))
	var r *Refusal
	if !errors.As(err, &r) || r.Code != CodeTooLarge {
		t.Errorf("an endless body gave %v, want too-large", err)
	}
	if src.read > MaxRequestBytes+(1<<20) {
		t.Errorf("%d bytes were read of a body limited to %d", src.read, MaxRequestBytes)
	}
}

// A body of a great many worthless messages is refused at the first, before
// each has become a value in memory many times its size.
func TestReadMessagesStopsAtTheFirstWorthlessMessage(t *testing.T) {
	for _, filler := range []string{`{}`, `0`, `null`, `{"role":"user"}`} {
		body := `{"messages":[` + strings.Repeat(filler+",", (MaxRequestBytes-100)/(len(filler)+1)) + filler + `]}`
		allocated := testing.AllocsPerRun(1, func() {
			if _, err := readBody(strings.NewReader(body)); err == nil {
				t.Errorf("%s was accepted", filler)
			}
		})
		if allocated > 200 {
			t.Errorf("%s: %v allocations for a body refused at its first message", filler, allocated)
		}
	}
}

// What a client sees of the limit, over a real connection. One that is still
// sending when the server hangs up reads a broken pipe instead of the answer.
func TestAnOversizedBodyIsToldSo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := ReadMessages(w, r)
		var refusal *Refusal
		if !errors.As(err, &refusal) {
			t.Errorf("ReadMessages: %v", err)
			return
		}
		w.Header().Set(HeaderCode, refusal.Code)
		w.WriteHeader(HTTPStatus(refusal.Code))
	}))
	defer srv.Close()
	body := strings.Repeat("a", 3*MaxRequestBytes/2)
	for i := range 20 {
		// A reader net/http cannot measure is sent without a length.
		var reader io.Reader = strings.NewReader(body)
		stated := i%2 == 0
		if !stated {
			reader = io.MultiReader(reader)
		}
		req, err := http.NewRequest(http.MethodPost, srv.URL, reader)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Expect", "100-continue")
		req.Close = true
		resp, err := (&http.Client{Transport: &http.Transport{ExpectContinueTimeout: 5 * time.Second}}).Do(req)
		if err != nil {
			t.Fatalf("length stated %v: the refusal was lost: %v", stated, err)
		}
		_ = resp.Body.Close()
		if got := resp.Header.Get(HeaderCode); got != CodeTooLarge {
			t.Errorf("length stated %v: %d %q", stated, resp.StatusCode, got)
		}
	}
}

// readBody is ReadMessages for a body alone, its length not stated.
func readBody(body io.Reader) ([]backend.Message, error) {
	r := httptest.NewRequest(http.MethodPost, "/v1/chat", io.MultiReader(body))
	return ReadMessages(httptest.NewRecorder(), r)
}

type endless struct{ read int }

func (e *endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'a'
	}
	e.read += len(p)
	return len(p), nil
}

// A refusal's words are read by whoever keeps an application's log, so none of
// them may come from the request.
func TestRefusalsRepeatNothingFromTheRequest(t *testing.T) {
	const secret = "hunter2"
	var errs []error
	_, err := parsePrivacy(http.Header{HeaderPrivacy: {secret}})
	errs = append(errs, err)
	_, err = parseDepth(http.Header{HeaderDepth: {secret}})
	errs = append(errs, err)
	for _, body := range []string{
		secret,
		`{"` + secret + `":1}`,
		`{"messages":"` + secret + `"}`,
		`{"messages":[{"role":"` + secret + `","content":"` + secret + `"}]}`,
		`{"messages":[{"role":"user","content":"` + secret + `"}]}` + secret,
	} {
		_, err := readBody(strings.NewReader(body))
		errs = append(errs, err)
	}
	for i, err := range errs {
		if err == nil {
			t.Errorf("case %d was not refused", i)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("case %d repeats the request: %v", i, err)
		}
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// constants parses the string constants of a file whose names match pattern
// whole, keyed by the pattern's one group.
func constants(t *testing.T, path, pattern string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^(?:\s*|const )`+pattern+`\s*=\s*"([^"]*)"`).FindAllStringSubmatch(read(t, path), -1) {
		out[m[1]] = m[2]
	}
	if len(out) == 0 {
		t.Fatalf("no constants found in %s", path)
	}
	return out
}
