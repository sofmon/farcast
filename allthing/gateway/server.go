//go:build go1.27

package gateway

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	goruntime "runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/allthing/router"
	"github.com/sofmon/farcast/allthing/runtime"
	"github.com/sofmon/farcast/allthing/store"
)

// Engine is what the gateway stands in front of: a *runtime.Engine.
type Engine interface {
	Answerable(ctx context.Context, owner string, privacy backend.Privacy, depth backend.Depth) error
	Chat(ctx context.Context, owner string, privacy backend.Privacy, depth backend.Depth,
		messages []backend.Message, emit func(string) error) (router.Served, error)
	Condition(ctx context.Context) map[backend.Depth]runtime.Condition
	Accepts(owner, task string) error
	Submit(ctx context.Context, owner, task string, messages []backend.Message) (string, error)
	Result(ctx context.Context, owner, id string) (store.Answer, error)
	Cancel(ctx context.Context, owner, id string) error

	State(ctx context.Context) control.State
	Tasks(ctx context.Context) (control.Tasks, error)
	Quote(ctx context.Context, t control.Task) (control.Quote, error)
	AddTask(ctx context.Context, add control.AddTask) (control.Quote, error)
	RemoveTask(ctx context.Context, name string) error
	Answers(ctx context.Context, name string) (control.Answers, error)
	Hold(ctx context.Context) error
	Release(ctx context.Context) error

	Alive() bool
}

// Server answers applications, the operator and the kubelet, each on a
// listener of its own.
//
// It logs no name of an application or a task, and nothing anybody wrote:
// what it logs, the cloud provider can read.
type Server struct {
	Instance string
	Engine   Engine
	Log      *slog.Logger

	reading, talking places
}

// New builds a Server.
func New(instance string, e Engine, log *slog.Logger) (*Server, error) {
	if instance == "" || e == nil || log == nil {
		return nil, errors.New("gateway: an instance, an engine and a log are required")
	}
	return &Server{Instance: instance, Engine: e, Log: log,
		// The Pod is small, and every one of these holds up to 4 MiB of what
		// somebody wrote.
		reading: newPlaces(8, 4), talking: newPlaces(16, 8)}, nil
}

const (
	// answerWithin is when a call is answered at the latest, but for what a
	// model says. The contract allows 15 seconds.
	answerWithin = 12 * time.Second
	// sendWithin is how long a caller may take to send what it asks, and to
	// take in what it is answered.
	sendWithin = 10 * time.Second
	// operatorWithin is both of these for the operator, who may be on a slow
	// line.
	operatorWithin = 4 * time.Minute
	// connections is how many one caller may have open. Each costs the Pod
	// memory, also if nothing is ever asked over it.
	connections = 32
)

// Data is the listener for applications.
func (s *Server) Data(addr string, t *tls.Config) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat", s.chat)
	mux.HandleFunc("POST /v1/tasks/{task}/work", s.submit)
	mux.HandleFunc("GET /v1/work/{id}", s.result)
	mux.HandleFunc("DELETE /v1/work/{id}", s.cancel)
	mux.HandleFunc("GET /v1/status", s.status)
	return s.listener(addr, t, mux, sendWithin, func(owner string) bool { return owner != "" && owner != store.Operator })
}

// Control is the listener for the operator. FatLine's tunnel leads to it.
func (s *Server) Control(addr string, t *tls.Config) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+control.PathState, s.state)
	mux.HandleFunc("GET "+control.PathTasks, s.tasks)
	mux.HandleFunc("POST "+control.PathQuote, s.quote)
	mux.HandleFunc("PUT "+control.RouteTask, s.addTask)
	mux.HandleFunc("DELETE "+control.RouteTask, s.removeTask)
	mux.HandleFunc("GET "+control.RouteTask+control.PathAnswers, s.answers)
	mux.HandleFunc("PUT "+control.PathHold, s.hold)
	mux.HandleFunc("DELETE "+control.PathHold, s.release)
	mux.HandleFunc("POST "+control.PathChat, s.chat)
	return s.listener(addr, t, mux, operatorWithin, func(owner string) bool { return owner == store.Operator })
}

// Health is the listener for the kubelet, which has no certificate. It says
// two things about the process, and nothing about AllThing.
func (s *Server) Health(addr string) *http.Server {
	mux := http.NewServeMux()
	// Ready is being able to say why not. That needs no model and no storage.
	mux.HandleFunc("GET /readyz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) {
		if !s.Engine.Alive() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	srv := s.server(addr, mux)
	srv.ReadTimeout, srv.WriteTimeout = sendWithin, sendWithin
	return srv
}

func (s *Server) listener(addr string, t *tls.Config, mux *http.ServeMux, within time.Duration, may func(owner string) bool) *http.Server {
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { refuse(w, unsupported) })
	srv := s.server(addr, s.guard(mux, within, may))
	srv.TLSConfig = t
	srv.ConnState = (&guests{who: map[net.Conn]string{}, n: map[string]int{}}).see(s.owner)
	return srv
}

// guests counts who is connected.
type guests struct {
	mu  sync.Mutex
	who map[net.Conn]string
	n   map[string]int
}

// see is a listener's ConnState. Who a connection is of is known once its
// first request begins, and until then ReadHeaderTimeout bounds it.
func (g *guests) see(owner func(tls.ConnectionState) string) func(net.Conn, http.ConnState) {
	return func(c net.Conn, state http.ConnState) {
		conn, ok := c.(*tls.Conn)
		if !ok {
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		who, known := g.who[c]
		switch {
		case state == http.StateActive && !known:
			who = owner(conn.ConnectionState())
			if g.n[who] >= connections {
				_ = conn.NetConn().Close() // and not conn, whose last word could wait for the caller
				return
			}
			g.who[c] = who
			g.n[who]++
		case state == http.StateClosed && known:
			delete(g.who, c)
			if g.n[who]--; g.n[who] == 0 {
				delete(g.n, who)
			}
		}
	}
}

func (s *Server) server(addr string, h http.Handler) *http.Server {
	only := &http.Protocols{}
	only.SetHTTP1(true)
	return &http.Server{
		Addr: addr, Handler: h, Protocols: only,
		// Idle for longer than the SDK keeps one, which is 90 seconds. If the
		// gateway were first, a call could go out on one that is just closing.
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10,
		DisableGeneralOptionsHandler: true,
		// It writes of handshakes that fail: an address and a reason.
		ErrorLog: slog.NewLogLogger(s.Log.Handler(), slog.LevelWarn),
	}
}

var unsupported = &Refusal{CodeUnsupported, "this gateway has no such call"}

// guard is what every call passes first: who asks, whether there is such a
// call, and that a mistake in here ends one call and says nothing of what was
// in it.
func (s *Server) guard(next *http.ServeMux, within time.Duration, may func(owner string) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			// Of a panic's value only what the language itself says is known
			// to hold no content.
			what := "a panic"
			if err, ok := v.(goruntime.Error); ok {
				what = err.Error()
			}
			s.Log.Error("a call ended in a mistake", "what", what, "stack", string(debug.Stack()))
			panic(http.ErrAbortHandler) // the caller sees a connection that broke, never half an answer
		}()
		conn := http.NewResponseController(w)
		// The connection may have been used before, and its last deadline with it.
		_ = conn.SetWriteDeadline(time.Time{})
		if r.ContentLength != 0 {
			// Until the body is here. It holds for a refusal too: net/http
			// waits for what was announced before it sends one.
			_ = conn.SetReadDeadline(time.Now().Add(within))
		}
		switch {
		case !may(s.caller(r)):
			refuse(w, &Refusal{CodePermission, "this caller may not ask"})
		// ServeMux would answer a path that is not clean with a redirect, and
		// a HEAD as the GET it is for, which counts as collecting an answer.
		case r.Method == http.MethodHead || r.URL.Path == "" || path.Clean(r.URL.Path) != r.URL.Path:
			refuse(w, unsupported)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// said is this package's words for what an Engine answers.
var said = []struct {
	err error
	Refusal
}{
	{runtime.ErrRefused, Refusal{CodeRefused, "nothing on this instance may answer this request"}},
	{runtime.ErrStarting, Refusal{CodeStarting, "a model is starting"}},
	{runtime.ErrAsleep, Refusal{CodeAsleep, "no model of this depth is up"}},
	{runtime.ErrHeld, Refusal{CodeHeld, "models are held down on this instance"}},
	{runtime.ErrPending, Refusal{CodePending, "the work has not been answered yet"}},
	{runtime.ErrUndeclared, Refusal{CodeUndeclared, "no such task is declared"}},
	{runtime.ErrFailed, Refusal{CodeFailed, "the work was tried without an answer"}},
	{runtime.ErrGone, Refusal{CodeGone, "no such work"}},
	{runtime.ErrTooLarge, Refusal{CodeTooLarge, "this is more than the task may use in one slot"}},
	{runtime.ErrFull, Refusal{CodeUnavailable, "1000 pieces of this task wait already"}},
	{runtime.ErrSealed, Refusal{CodeSealed, "storage is sealed"}},
	{runtime.ErrUnavailable, Refusal{CodeUnavailable, "storage did not answer"}},
	{backend.ErrTooLarge, Refusal{CodeTooLarge, "the request or its answer is longer than the model can take"}},
	{backend.ErrUnfinished, Refusal{CodeFailed, "the model stopped before the end"}},
}

// words turns an error into a refusal with fixed text. One it does not know is
// other. Nothing of the error itself is passed on.
func words(err error, other *Refusal) *Refusal {
	if r, ok := errors.AsType[*Refusal](err); ok {
		return r
	}
	for _, s := range said {
		if errors.Is(err, s.err) {
			return &s.Refusal
		}
	}
	return other
}

var broken = &Refusal{CodeUnavailable, "the gateway could not do this"}

// fail answers with why not.
func fail(w http.ResponseWriter, err error) {
	if later, ok := errors.AsType[*runtime.Later](err); ok {
		// Rounded up, so that who waits this long is not early.
		w.Header().Set(HeaderRetryAfter, strconv.Itoa(max(1, int((later.In+time.Second-1)/time.Second))))
	}
	refuse(w, words(err, broken))
}

func refuse(w http.ResponseWriter, r *Refusal) {
	w.Header().Set(HeaderCode, r.Code)
	write(w, HTTPStatus(r.Code), ErrorBody{Code: r.Code, Message: r.Message})
}

// quiet is the context of a call that changes something. It goes on when the
// caller leaves, so that what the engine knows and what storage holds do not
// part.
func quiet(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), answerWithin)
}

var (
	taskName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	workID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	owner, task := s.caller(r), r.PathValue("task")
	if err := NoTerms(r.Header); err != nil {
		fail(w, err)
		return
	}
	err := error(runtime.ErrUndeclared)
	if taskName.MatchString(task) {
		err = s.Engine.Accepts(owner, task)
	}
	if err != nil {
		fail(w, err)
		return
	}
	leave, err := s.reading.enter(r.Context(), owner)
	if err != nil {
		fail(w, err)
		return
	}
	defer leave()
	messages, err := ReadMessages(w, r)
	if err != nil {
		fail(w, err)
		return
	}
	ctx, cancel := quiet(r)
	defer cancel()
	id, err := s.Engine.Submit(ctx, owner, task, messages)
	if err != nil {
		fail(w, err)
		return
	}
	write(w, http.StatusCreated, AcceptedBody{ID: id})
}

func (s *Server) result(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := NoTerms(r.Header); err != nil {
		fail(w, err)
		return
	}
	if !workID.MatchString(id) {
		fail(w, runtime.ErrGone)
		return
	}
	owner := s.caller(r)
	leave, err := s.reading.enter(r.Context(), owner)
	if err != nil {
		fail(w, err)
		return
	}
	defer leave()
	ctx, cancel := context.WithTimeout(r.Context(), answerWithin)
	defer cancel()
	a, err := s.Engine.Result(ctx, owner, id)
	if err != nil {
		fail(w, err)
		return
	}
	write(w, http.StatusOK, ResultBody{Content: a.Content, AnsweredAt: Moment{a.AnsweredAt},
		Served: Served{Served: a.Served, Depth: a.Depth, Usage: Usage{a.InputTokens, a.OutputTokens}}})
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := NoTerms(r.Header); err != nil {
		fail(w, err)
		return
	}
	if workID.MatchString(id) {
		ctx, cancel := quiet(r)
		defer cancel()
		if err := s.Engine.Cancel(ctx, s.caller(r), id); err != nil {
			fail(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	if err := NoTerms(r.Header); err != nil {
		fail(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), answerWithin)
	defer cancel()
	body := StatusBody{Depths: map[backend.Depth]DepthState{}}
	for d, c := range s.Engine.Condition(ctx) {
		body.Depths[d] = DepthState(c)
	}
	write(w, http.StatusOK, body)
}

// receive reads a body, and lifts its deadline once all of it is here. From
// then on the connection is watched for a caller that leaves, and a deadline
// that passes would look like one.
func receive(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	tooLarge := &Refusal{CodeTooLarge, "the request is larger than 4 MiB"}
	if r.ContentLength > MaxRequestBytes {
		return nil, tooLarge
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxRequestBytes))
	if _, over := errors.AsType[*http.MaxBytesError](err); over {
		return nil, tooLarge
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		// It may all be right with it: the line is slow, and the caller may
		// try again.
		return nil, &Refusal{CodeUnavailable, "the body did not arrive in time"}
	}
	if err != nil {
		return nil, badRequest("the body could not be read")
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	return raw, nil
}
