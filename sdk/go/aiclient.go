package farcast

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Environment the platform sets when it gives an application AI.
const (
	envAIEndpoint = "FARCAST_AI_ENDPOINT"
	envAICA       = "FARCAST_AI_CA"
	// envAIServerName pins the identity the gateway must present, separately
	// from the address used to reach it, as envStorageServerName does for the
	// keyholder.
	envAIServerName = "FARCAST_AI_SERVER_NAME"
	// envAIClientCert and envAIClientKey are this application's identity: a
	// leaf naming it farcast://<instance>/app/<namespace>/<name>. The gateway
	// takes the caller's name from it and from nowhere else.
	envAIClientCert = "FARCAST_AI_CLIENT_CERT"
	envAIClientKey  = "FARCAST_AI_CLIENT_KEY"
)

const (
	// aiCallTimeout bounds a call that only stores or fetches: Submit,
	// Result, Cancel and Status.
	aiCallTimeout = 30 * time.Second
	// aiHeaderTimeout bounds the wait for the gateway to say anything. It
	// answers at once, even when the answer itself takes minutes.
	aiHeaderTimeout = 30 * time.Second
	// aiSilenceTimeout is how long a stream may be silent before it is given
	// up. The gateway sends something every 15 seconds, so this is four
	// missed signs of life and not a slow model.
	aiSilenceTimeout = 60 * time.Second

	// maxAIAnswer bounds an answer held in memory at once, and maxAIEvent one
	// event of a stream. Both are far above anything a model writes: they
	// bound a fault.
	maxAIAnswer = 16 << 20
	maxAIEvent  = 1 << 20
)

// aiClient is the real AIAPI, talking to the instance's AllThing gateway.
type aiClient struct {
	endpoint string
	http     *http.Client
	// Its own clocks: for a whole call, and for the silence in a stream.
	bound, silence time.Duration
}

var (
	_ AITasksAPI  = (*aiClient)(nil)
	_ AIStatusAPI = (*aiClient)(nil)
)

// newAIFromEnv builds the capability from the environment, with storage's
// three outcomes: nothing configured, something unusable, or a live client.
func newAIFromEnv() AIAPI {
	endpoint := strings.TrimSpace(os.Getenv(envAIEndpoint))
	if endpoint == "" {
		return aiUnwired{err: ErrNotImplemented}
	}
	client, err := newAIClient(
		endpoint,
		[]byte(os.Getenv(envAICA)),
		strings.TrimSpace(os.Getenv(envAIServerName)),
		[]byte(os.Getenv(envAIClientCert)),
		[]byte(os.Getenv(envAIClientKey)),
	)
	if err != nil {
		return aiUnwired{err: err}
	}
	return client
}

func newAIClient(endpoint string, caPEM []byte, serverName string, clientCertPEM, clientKeyPEM []byte) (*aiClient, error) {
	if u, err := url.Parse(endpoint); err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("%w: %s must be an https URL", ErrAIUnavailable, envAIEndpoint)
	}
	if serverName == "" {
		return nil, fmt.Errorf("%w: %s is not set, so nothing says who must answer", ErrAIUnavailable, envAIServerName)
	}
	tlsCfg, err := instanceTLS{
		unavailable: ErrAIUnavailable, peer: "AllThing",
		envCA: envAICA, envCert: envAIClientCert, envKey: envAIClientKey,
		caPEM: caPEM, certPEM: clientCertPEM, keyPEM: clientKeyPEM,
		serverName: serverName,
	}.config()
	if err != nil {
		return nil, err
	}
	return &aiClient{
		endpoint: strings.TrimRight(endpoint, "/"),
		bound:    aiCallTimeout,
		silence:  aiSilenceTimeout,
		http: &http.Client{
			// No Timeout: it would cut a long answer off in the middle. Each
			// call sets its own bound.
			Transport: &http.Transport{
				// No Proxy, so a proxy named in the environment never sees a
				// prompt.
				TLSClientConfig:       tlsCfg,
				DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
				TLSHandshakeTimeout:   10 * time.Second,
				ResponseHeaderTimeout: aiHeaderTimeout,
				ExpectContinueTimeout: 5 * time.Second,
				IdleConnTimeout:       90 * time.Second,
			},
			// The gateway never redirects, and a redirect would carry the
			// request's content somewhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Bodies on the wire. allthing/docs/wire.md is their specification.
type (
	aiMessageBody struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	aiMessagesBody struct {
		Messages []aiMessageBody `json:"messages"`
	}
	aiUsageBody struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	}
	// aiServedBody is what every finished answer says about itself.
	aiServedBody struct {
		Served string      `json:"served"`
		Depth  string      `json:"depth"`
		Usage  aiUsageBody `json:"usage"`
	}
	aiDeltaBody struct {
		Content string `json:"content"`
	}
	aiAcceptedBody struct {
		ID string `json:"id"`
	}
	aiResultBody struct {
		aiServedBody
		Content    string    `json:"content"`
		AnsweredAt time.Time `json:"answered_at"`
	}
	aiStatusBody struct {
		Depths map[string]struct {
			Private  string `json:"private"`
			Hold     string `json:"hold"`
			External bool   `json:"external"`
		} `json:"depths"`
	}
)

func messagesBody(messages []Message) aiMessagesBody {
	b := aiMessagesBody{Messages: make([]aiMessageBody, len(messages))}
	for i, m := range messages {
		b.Messages[i] = aiMessageBody{Role: string(m.Role), Content: m.Content}
	}
	return b
}

// summary reads what a finished answer says about itself. One that does not
// say where its content went is not understood: an application told nothing
// would take it for private. A depth this build has no word for is passed on.
// Refusing it would take every answer away from an application built before
// that depth existed.
func (b aiServedBody) summary() (StreamSummary, error) {
	served, depth := Privacy(b.Served), Depth(b.Depth)
	if served != Private && served != ExternalAllowed {
		return StreamSummary{}, fmt.Errorf("%w: the answer does not say where its content went", ErrAIUnavailable)
	}
	if depth == "" {
		return StreamSummary{}, fmt.Errorf("%w: the answer does not say its depth", ErrAIUnavailable)
	}
	return StreamSummary{Served: served, Depth: depth, Usage: Usage(b.Usage)}, nil
}

// Chat collects a stream. There is one way to ask for an answer, so a short
// answer and a long one fail in the same ways.
func (c *aiClient) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	s, err := c.chatStream(ctx, req)
	if err != nil {
		return ChatResponse{}, err
	}
	defer func() { _ = s.Close() }()

	var content strings.Builder
	for {
		piece, err := s.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			// Never what arrived so far: half an answer with an error beside
			// it is still read as an answer.
			return ChatResponse{}, err
		}
		if content.Len()+len(piece) > maxAIAnswer {
			return ChatResponse{}, fmt.Errorf("%w: the answer is too long to hold", ErrAIUnavailable)
		}
		content.WriteString(piece)
	}
	sum, err := s.Summary()
	if err != nil {
		return ChatResponse{}, err
	}
	return ChatResponse{Content: content.String(), Served: sum.Served, Depth: sum.Depth, Usage: sum.Usage}, nil
}

func (c *aiClient) ChatStream(ctx context.Context, req ChatRequest) (Stream, error) {
	s, err := c.chatStream(ctx, req)
	if err != nil {
		return nil, err // never a typed nil in the interface
	}
	return s, nil
}

func (c *aiClient) chatStream(ctx context.Context, req ChatRequest) (*aiStream, error) {
	privacy := req.Privacy
	if privacy == "" {
		privacy = Private
	}
	// The gateway checks the words themselves. Checking them here too would
	// freeze its rules into every application already built. Only something
	// that is not a word at all, and so not a header value either, stops here.
	if !isWord(string(privacy)) || !isWord(string(req.Depth)) {
		return nil, &aiFailure{sentinel: ErrAIBadRequest, detail: "a depth or a privacy that is not a word"}
	}
	header := http.Header{}
	header.Set(headerPrivacy, string(privacy))
	if req.Depth != "" { // the gateway has the better answer for a missing one
		header.Set(headerDepth, string(req.Depth))
	}

	streamCtx, cancel := context.WithCancelCause(ctx)
	// The stream's own clock starts with the stream. Until then this one
	// covers what no other limit does: a gateway that stops reading the
	// prompt, or stalls in the middle of a refusal.
	guard := time.AfterFunc(c.silence, func() { cancel(errAISilent) })
	resp, err := c.send(streamCtx, http.MethodPost, "/v1/chat", header, messagesBody(req.Messages), http.StatusOK)
	if !guard.Stop() && err == nil {
		_ = resp.Body.Close()
		err = aiTransportError(streamCtx, "AllThing did not answer in time")
	}
	if err != nil {
		cancel(nil)
		return nil, err
	}
	return newAIStream(streamCtx, cancel, resp.Body, privacy, c.silence), nil
}

func (c *aiClient) Submit(ctx context.Context, req WorkRequest) (WorkID, error) {
	if !validTaskName(req.Task) {
		// No manifest can declare it, so this is the gateway's own answer.
		return "", &aiFailure{sentinel: ErrPermission, detail: "the task's name is not one a manifest can declare"}
	}
	var body aiAcceptedBody
	if err := c.call(ctx, http.MethodPost, "/v1/tasks/"+req.Task+"/work", messagesBody(req.Messages), http.StatusCreated, &body); err != nil {
		return "", err
	}
	if !validWorkID(WorkID(body.ID)) {
		return "", fmt.Errorf("%w: the work was accepted without a usable name", ErrAIUnavailable)
	}
	return WorkID(body.ID), nil
}

func (c *aiClient) Result(ctx context.Context, id WorkID) (WorkResult, error) {
	if !validWorkID(id) {
		return WorkResult{}, &aiFailure{sentinel: ErrAIGone, detail: "this is not a name Submit returns"}
	}
	var body aiResultBody
	if err := c.call(ctx, http.MethodGet, "/v1/work/"+string(id), nil, http.StatusOK, &body); err != nil {
		return WorkResult{}, err
	}
	sum, err := body.summary()
	if err != nil {
		return WorkResult{}, err
	}
	return WorkResult{
		ChatResponse: ChatResponse{Content: body.Content, Served: sum.Served, Depth: sum.Depth, Usage: sum.Usage},
		AnsweredAt:   body.AnsweredAt,
	}, nil
}

func (c *aiClient) Cancel(ctx context.Context, id WorkID) error {
	if !validWorkID(id) {
		return nil // nothing by that name exists, so nothing is left to cancel
	}
	return c.call(ctx, http.MethodDelete, "/v1/work/"+string(id), nil, http.StatusNoContent, nil)
}

func (c *aiClient) Status(ctx context.Context) (AIStatus, error) {
	var body aiStatusBody
	if err := c.call(ctx, http.MethodGet, "/v1/status", nil, http.StatusOK, &body); err != nil {
		return AIStatus{}, err
	}
	st := AIStatus{Depths: make(map[Depth]DepthStatus, len(body.Depths))}
	for depth, d := range body.Depths {
		state := AIState(d.Private)
		switch state {
		case AIReady, AIStarting, AIAsleep, AIHeld, AIAbsent:
		default:
			state = AIUnknown
		}
		st.Depths[Depth(depth)] = DepthStatus{Private: state, Hold: HoldReason(d.Hold), External: d.External}
	}
	return st, nil
}

// isWord reports whether s holds only printable ASCII without spaces. An empty
// s passes: the gateway has a better answer for it.
func isWord(s string) bool {
	for i := range len(s) {
		if s[i] <= ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

// validTaskName reports whether s is a DNS label, which is what a manifest
// requires of a task's name. It also keeps anything that could change the
// request's path out of it.
func validTaskName(s string) bool {
	if s == "" || len(s) > 63 || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	for i := range len(s) {
		if c := s[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// validWorkID reports whether id has the shape of one the gateway makes.
func validWorkID(id WorkID) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// call performs one bounded exchange and decodes its answer into out, unless
// out is nil.
func (c *aiClient) call(ctx context.Context, method, path string, body any, want int, out any) error {
	ctx, cancel := context.WithTimeoutCause(ctx, c.bound, errAISilent)
	defer cancel()
	resp, err := c.send(ctx, method, path, nil, body, want)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAIAnswer)).Decode(out); err != nil {
		return aiTransportError(ctx, "the answer could not be read")
	}
	return nil
}

// send performs one request. It returns a response only when the gateway gave
// the one answer the call hopes for: the wanted status, and no code. Every
// other response becomes an error here, a 2xx with a code among them.
func (c *aiClient) send(ctx context.Context, method, path string, header http.Header, body any, want int) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("%w: the request could not be encoded", ErrAIBadRequest)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, reader)
	if err != nil {
		return nil, fmt.Errorf("%w: the request could not be made", ErrAIUnavailable)
	}
	if header != nil {
		req.Header = header
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		// Most requests that find no model up are refused from their headers
		// alone. Waiting for the gateway to ask for the body, for as long as
		// ExpectContinueTimeout, keeps such a prompt from being sent at all.
		// Close belongs to it: net/http sends the body after a refusal too,
		// if the connection is to be used again.
		req.Header.Set("Expect", "100-continue")
		req.Close = true
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// The cause is left out: it names addresses and certificates, which
		// are the operator's and not the application's.
		return nil, aiTransportError(ctx, "AllThing could not be reached")
	}
	if resp.StatusCode == want && resp.Header.Get(headerCode) == "" {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	return nil, aiRefusal(resp)
}

// Why this client ended an exchange itself. Neither reaches an application as
// a context error: its own context was not what ended it.
var (
	errAISilent = errors.New("silent")
	errAIClosed = errors.New("closed")
)

// aiTransportError reports an exchange that broke. When the application's own
// context ended it, that is reported as well, so a caller that gave up can
// tell.
func aiTransportError(ctx context.Context, what string) error {
	switch context.Cause(ctx) {
	case nil, errAISilent, errAIClosed:
		return fmt.Errorf("%w: %s", ErrAIUnavailable, what)
	default:
		return fmt.Errorf("%w: %s: %w", ErrAIUnavailable, what, ctx.Err())
	}
}

// aiStream reads one streamed answer.
type aiStream struct {
	ctx     context.Context
	cancel  context.CancelCauseFunc
	body    io.ReadCloser
	r       *bufio.Reader
	privacy Privacy // what the request allowed

	silence time.Duration
	timer   *time.Timer

	summary StreamSummary
	err     error // how the stream ended; io.EOF is a complete answer
}

var _ StreamSummaryAPI = (*aiStream)(nil)

func newAIStream(ctx context.Context, cancel context.CancelCauseFunc, body io.ReadCloser, privacy Privacy, silence time.Duration) *aiStream {
	s := &aiStream{
		ctx: ctx, cancel: cancel, body: body, r: bufio.NewReader(body),
		privacy: privacy, silence: silence,
	}
	s.timer = time.AfterFunc(silence, func() { cancel(errAISilent) })
	s.timer.Stop() // it runs only while Recv waits
	return s
}

func (s *aiStream) Close() error {
	// Only what is safe beside a Recv in another goroutine.
	s.cancel(errAIClosed)
	_ = s.body.Close()
	return nil
}

func (s *aiStream) Summary() (StreamSummary, error) {
	switch s.err {
	case io.EOF:
		return s.summary, nil
	case nil:
		return StreamSummary{}, fmt.Errorf("%w: the answer is not complete yet", ErrAIUnavailable)
	default:
		return StreamSummary{}, s.err
	}
}

func (s *aiStream) Recv() (string, error) {
	for s.err == nil {
		event, data, err := s.next()
		if err != nil {
			s.end(err)
			break
		}
		switch event {
		case aiEventDelta:
			var d aiDeltaBody
			if json.Unmarshal(data, &d) != nil {
				s.end(errAIGarbled())
				break
			}
			if d.Content != "" {
				return d.Content, nil
			}
		case aiEventDone:
			s.end(s.finish(data))
		case aiEventError:
			var e aiErrorBody
			if json.Unmarshal(data, &e) != nil {
				s.end(errAIGarbled())
				break
			}
			s.end(&aiFailure{sentinel: aiSentinel(e.Code), detail: aiDetail(e.Message)})
		default:
			// aiEventState, and whatever a newer gateway adds: a sign of life
			// and nothing more.
		}
	}
	return "", s.err
}

// finish reads the event that completes an answer. It returns io.EOF, or why
// the answer does not count as complete.
func (s *aiStream) finish(data []byte) error {
	var d aiServedBody
	if json.Unmarshal(data, &d) != nil {
		return errAIGarbled()
	}
	sum, err := d.summary()
	if err != nil {
		return err
	}
	if s.privacy != ExternalAllowed && sum.Served != Private {
		// A gateway that keeps its word never sends this. One that did must
		// not have it pass for an ordinary answer.
		return fmt.Errorf("%w: a private request was answered outside the instance", ErrAIUnavailable)
	}
	s.summary = sum
	return io.EOF
}

func (s *aiStream) end(err error) {
	s.err = err
	_ = s.Close()
}

func errAIGarbled() error {
	return fmt.Errorf("%w: the answer was not understood", ErrAIUnavailable)
}

// next reads one server-sent event. The time between calls does not count as
// silence: an application may take as long as it likes over each piece.
func (s *aiStream) next() (event string, data []byte, err error) {
	defer s.timer.Stop()
	for room := maxAIEvent; ; {
		line, err := s.line(room)
		if err != nil {
			return "", nil, err
		}
		room -= len(line)
		line = bytes.TrimRight(line, "\r\n")
		if len(line) == 0 {
			if event == "" && data == nil {
				continue // blank lines, or only comments
			}
			return event, data, nil
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "event":
			event = string(value)
		case "data":
			if data != nil {
				data = append(data, '\n')
			}
			data = append(data, value...)
		}
	}
}

// line reads up to and including the next newline, and refuses to hold more
// than limit bytes for it.
func (s *aiStream) line(limit int) ([]byte, error) {
	var line []byte
	for {
		s.timer.Reset(s.silence)
		part, err := s.r.ReadSlice('\n')
		if len(line)+len(part) > limit {
			return nil, errAIGarbled()
		}
		line = append(line, part...)
		switch err {
		case nil:
			return line, nil
		case bufio.ErrBufferFull:
		default:
			return nil, s.broken()
		}
	}
}

// broken says why a stream ended without a done event.
func (s *aiStream) broken() error {
	switch context.Cause(s.ctx) {
	case nil:
		return fmt.Errorf("%w: the answer broke off", ErrAIUnavailable)
	case errAISilent:
		return fmt.Errorf("%w: AllThing went silent in the middle of the answer", ErrAIUnavailable)
	case errAIClosed:
		return fmt.Errorf("%w: the stream is closed", ErrAIUnavailable)
	default:
		return aiTransportError(s.ctx, "the answer was cut short")
	}
}
