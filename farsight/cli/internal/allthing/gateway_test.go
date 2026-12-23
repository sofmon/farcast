//go:build go1.27

package allthing

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/catalog"
	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/allthing/gateway"
	"github.com/sofmon/farcast/allthing/policy"
	"github.com/sofmon/farcast/allthing/router"
	"github.com/sofmon/farcast/allthing/runtime"
	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/allthing/store"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/pricing"
)

// objects is the instance's storage, as a map.
type objects struct {
	mu  sync.Mutex
	all map[string][]byte
}

func (o *objects) Get(_ context.Context, key string) ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if data, ok := o.all[key]; ok {
		return slices.Clone(data), nil
	}
	return nil, store.ErrNotFound
}

func (o *objects) Put(_ context.Context, key string, data []byte) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.all[key] = slices.Clone(data)
	return nil
}

func (o *objects) Delete(_ context.Context, key string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.all, key)
	return nil
}

func (o *objects) List(_ context.Context, prefix string) ([]string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.DeleteFunc(slices.Sorted(maps.Keys(o.all)), func(k string) bool { return !strings.HasPrefix(k, prefix) }), nil
}

// limit is a kernel that counts, with this much for the period.
type limit float64

func (l limit) Status(context.Context) (kernel.Status, error) {
	now := time.Now().UTC()
	return kernel.Status{Version: kernel.StatusVersion, At: now, IntervalSeconds: 30, Level: "ok", Enforcing: true, LimitUSD: float64(l),
		PeriodStart: now.AddDate(0, 0, -1), PeriodEnd: now.AddDate(0, 0, 29)}, nil
}

// off is a cluster with no model up, which none is asked to be here.
type off struct{}

func (off) Observe(context.Context, string) (runtime.Observed, error) { return runtime.Observed{}, nil }
func (off) Scale(context.Context, string, bool) error                 { return nil }

// silent is a model nobody asks.
type silent struct{}

func (silent) Name() string             { return "small" }
func (silent) Privacy() backend.Privacy { return backend.Private }
func (silent) Depth() backend.Depth     { return backend.Casual }
func (silent) Chat(context.Context, backend.Request, func(backend.Chunk) error) error {
	return errors.New("asked")
}

// instance runs the gateway as cmd/allthing does, with its own TLS and its own
// engine, and gives the operator's client of it.
func instance(t *testing.T, c catalog.Catalog, l limit) *Client {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	var models []backend.Backend
	if len(c.Models) > 0 {
		models = []backend.Backend{silent{}}
	}
	r, err := router.New(policy.Policy{}, models, nil)
	if err != nil {
		t.Fatal(err)
	}
	e, err := runtime.New(runtime.Config{Instance: "prod", Catalog: c, Measured: schedule.Assumed, Router: r,
		Records: store.NewRecords(&objects{all: map[string][]byte{}}), Meter: l, Models: off{}, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	s, err := gateway.New("prod", e, log)
	if err != nil {
		t.Fatal(err)
	}
	m := mint(t)
	cert, key, err := identity.IssueAllThingServer(m.CACertPEM, m.CAKeyPEM, "prod")
	if err != nil {
		t.Fatal(err)
	}
	terms, err := gateway.LoadTLS(m.CACertPEM, cert, key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := s.Control("", terms)
	go func() { _ = srv.Serve(tls.NewListener(listener, srv.TLSConfig)) }()
	ctx, stop := context.WithCancel(context.Background())
	over := make(chan struct{})
	go func() { defer close(over); e.Run(ctx) }()
	t.Cleanup(func() { _ = srv.Close(); stop(); <-over })

	client := clientOf(t, &fakeGateway{addr: listener.Addr().String()}, m)
	for range 100 { // until it has read its storage
		if st, err := client.State(t.Context()); err == nil && st.Storage == "ready" {
			return client
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the gateway never became ready")
	return nil
}

func refusedAs(t *testing.T, err error, code string, status int) {
	t.Helper()
	if r, ok := errors.AsType[*Refusal](err); !ok || r.Code != code || r.Status != status || r.Text == "" {
		t.Errorf("got %v, want %s", err, code)
	}
}

// Every call farcast makes, against the gateway an instance runs.
func TestTheRealGatewayAnswersEveryCall(t *testing.T) {
	t.Parallel()
	c := instance(t, catalog.Catalog{
		Models: []catalog.Model{{Name: "small", Class: pricing.ClassL4, GPUs: 1, GPUMemGiB: 24, CPUMilli: 3500, MemMiB: 12 << 10}},
		Depths: map[backend.Depth]string{backend.Casual: "small"},
	}, 1000)
	ctx := t.Context()

	q, err := c.Quote(ctx, brief)
	if err != nil || q.Refused != "" || q.AddsUSD <= 0 || q.Model != "small" || q.First.Before(time.Now()) || q.Task.Prompt != brief.Prompt {
		t.Fatalf("quote: %+v, %v", q, err)
	}
	refusedAs(t, addTask(c, ctx, control.AddTask{Task: q.Task, AddsUSD: q.AddsUSD / 2, MonthUSD: q.MonthUSD}), control.CodeDearer, http.StatusConflict)
	if added, err := c.AddTask(ctx, control.AddTask{Task: q.Task, AddsUSD: q.AddsUSD, MonthUSD: q.MonthUSD}); err != nil || !added.First.Equal(q.First) {
		t.Fatal(err)
	}
	refusedAs(t, addTask(c, ctx, control.AddTask{Task: q.Task, AddsUSD: q.AddsUSD, MonthUSD: q.MonthUSD}), control.CodeExists, http.StatusConflict)
	if q, err := c.Quote(ctx, brief); err != nil || q.Refused != control.CodeExists {
		t.Errorf("a quote for a name that is taken: %+v, %v", q, err)
	}

	st, err := c.State(ctx)
	if err != nil || st.Instance != "prod" || !st.Money.Metered || st.Money.MonthUSD != q.MonthUSD || len(st.Depths) != 3 || len(st.Tasks) != 1 || len(st.Next) == 0 {
		t.Errorf("state: %+v, %v", st, err)
	}
	ts, err := c.Tasks(ctx)
	if err != nil || len(ts.Tasks) != 1 || ts.Tasks[0].Task.Name != brief.Name || ts.Tasks[0].Task.Prompt != "" {
		t.Errorf("tasks: %+v, %v", ts, err)
	}
	as, err := c.Answers(ctx, brief.Name)
	if err != nil || as.Task.Prompt != brief.Prompt || len(as.Answers) != 0 {
		t.Errorf("answers: %+v, %v", as, err)
	}

	if err := c.Hold(ctx); err != nil {
		t.Error(err)
	}
	if st, err := c.State(ctx); err != nil || len(st.Holds) != 1 || st.Holds[0].Reason != "operator" {
		t.Errorf("held: %+v, %v", st.Holds, err)
	}
	if err := c.Release(ctx); err != nil {
		t.Error(err)
	}
	if st, err := c.State(ctx); err != nil || len(st.Holds) != 0 {
		t.Errorf("released: %+v, %v", st.Holds, err)
	}

	if err := c.RemoveTask(ctx, brief.Name); err != nil {
		t.Error(err)
	}
	refusedAs(t, c.RemoveTask(ctx, brief.Name), control.CodeNotFound, http.StatusNotFound)
	_, err = c.Answers(ctx, brief.Name)
	refusedAs(t, err, control.CodeNotFound, http.StatusNotFound)
	bad := brief
	bad.Every = "5h"
	_, err = c.Quote(ctx, bad)
	refusedAs(t, err, gateway.CodeBadRequest, http.StatusBadRequest)
}

// What this version is on every instance: no model, so no task.
func TestTheRealGatewayWithNoModel(t *testing.T) {
	t.Parallel()
	c := instance(t, catalog.Catalog{}, 1000)
	st, err := c.State(t.Context())
	if err != nil || len(st.Depths) != 3 || st.Window != nil || len(st.Next) != 0 {
		t.Fatalf("state: %+v, %v", st, err)
	}
	for _, d := range st.Depths {
		if d.State != "absent" || d.Model != "" {
			t.Errorf("%s is %s, with %q", d.Depth, d.State, d.Model)
		}
	}
	if q, err := c.Quote(t.Context(), brief); err != nil || q.Refused != control.CodeNoModel {
		t.Errorf("a quote: %+v, %v", q, err)
	}
	refusedAs(t, addTask(c, t.Context(), control.AddTask{Task: brief, AddsUSD: 100, MonthUSD: 100}), control.CodeNoModel, http.StatusConflict)
}

func TestTheRealGatewayKeepsToTheLimit(t *testing.T) {
	t.Parallel()
	c := instance(t, catalog.Catalog{
		Models: []catalog.Model{{Name: "small", Class: pricing.ClassL4, GPUs: 1, GPUMemGiB: 24, CPUMilli: 3500, MemMiB: 12 << 10}},
		Depths: map[backend.Depth]string{backend.Casual: "small"},
	}, 1)
	q, err := c.Quote(t.Context(), brief)
	if err != nil || q.Refused != control.CodeOverLimit || q.Text == "" {
		t.Errorf("over the limit: %+v, %v", q, err)
	}
	refusedAs(t, addTask(c, t.Context(), control.AddTask{Task: brief, AddsUSD: 1000, MonthUSD: 1000}), control.CodeOverLimit, http.StatusConflict)
}

func addTask(c *Client, ctx context.Context, add control.AddTask) error {
	_, err := c.AddTask(ctx, add)
	return err
}
