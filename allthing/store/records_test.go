package store_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/internal/memstore"
	"github.com/sofmon/farcast/allthing/store"
)

var (
	noon  = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	brief = store.Ref{Owner: store.Operator, Task: "brief"}
	sort  = store.Ref{Owner: store.AppOwner("shop", "web"), Task: "triage"}
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, r *store.Records) store.Contents {
	t.Helper()
	c, err := r.Load(t.Context())
	must(t, err)
	return c
}

// Everything the planner needs comes back from one listing and the tasks, with
// no work and no answer read.
func TestWhatIsWrittenIsLoadedAgain(t *testing.T) {
	m := &memstore.Store{}
	r := store.NewRecords(m)
	ctx := t.Context()
	task := store.Task{Depth: backend.Casual, Every: "day", At: "07:00", Zone: "Europe/Copenhagen", CeilingMinutes: 5, Prompt: "Good <morning> & …", Added: noon.Add(-time.Hour)}
	must(t, r.SaveTask(ctx, brief, task))
	must(t, r.SaveTask(ctx, sort, store.Task{Depth: backend.Casual, Every: "6h", Zone: "UTC", CeilingMinutes: 5, Added: noon}))
	old, young := store.NewID(noon, 90*time.Second), store.NewID(noon.Add(time.Hour), time.Minute)
	for _, id := range []string{young, old} {
		must(t, r.SaveWork(ctx, store.Piece{Ref: sort, ID: id}, store.Work{Messages: []backend.Message{{Role: backend.RoleUser, Content: "secret"}}}))
	}
	must(t, r.SaveStart(ctx, store.Piece{Ref: sort, ID: old}, 1))
	must(t, r.SaveStart(ctx, store.Piece{Ref: sort, ID: old}, 2))
	slot := store.Piece{Ref: brief, ID: store.SlotID(noon)}
	must(t, r.SaveAnswer(ctx, slot, 0, store.Answer{AnsweredAt: noon.Add(time.Minute), Content: "Hello", Served: backend.Private, Depth: backend.Focused}))
	must(t, r.SaveCollected(ctx, slot, noon.Add(time.Hour)))
	must(t, r.SaveFinished(ctx, brief, noon, time.Time{}))
	lost := store.Piece{Ref: brief, ID: store.SlotID(noon.Add(24 * time.Hour))}
	must(t, r.SaveAnswer(ctx, lost, 0, store.Answer{AnsweredAt: noon.Add(25 * time.Hour), Failed: "failed"}))
	must(t, r.SaveHold(ctx, "operator", noon))
	opened := []store.Opened{{Model: "small", At: noon}, {Model: "medium", At: noon.Add(time.Hour)}}
	for _, o := range opened {
		must(t, r.SaveOpened(ctx, o))
	}
	if keys, err := r.Held(ctx); err != nil || len(keys) != 3 || !slices.Contains(keys, store.OpenedKey(opened[1])) {
		t.Errorf("held: %q, %v", keys, err)
	}

	m.Damage("work/") // nothing may read it
	m.Damage("answers/")
	c := load(t, r)
	task.Version = 1
	if !reflect.DeepEqual(c.Tasks[brief], task) || len(c.Tasks) != 2 {
		t.Errorf("tasks: %+v", c.Tasks)
	}
	if !slices.Equal(c.Work[sort], []string{old, young}) {
		t.Errorf("work is not there with the oldest first: %v", c.Work)
	}
	if c.Starts[store.Piece{Ref: sort, ID: old}] != 2 || !c.Finished[brief].Equal(noon) || !c.Holds["operator"].Equal(noon) ||
		c.Answers[slot] != (store.Kept{At: noon.Add(time.Minute), Collected: noon.Add(time.Hour)}) || !c.Answers[lost].Failed || len(c.Answers) != 2 || !slices.Equal(c.Opened, opened) || len(c.Stale) != 0 {
		t.Errorf("got %+v", c)
	}
	if at, takes, ok := store.ParseID(old); !ok || !at.Equal(noon) || takes != 90*time.Second {
		t.Errorf("the ID says %s and %s", at, takes)
	}
	if _, err := r.Work(ctx, store.Piece{Ref: sort, ID: old}); !errors.Is(err, store.ErrDamaged) {
		t.Errorf("reading damaged work: %v", err)
	}
}

// A gateway that stopped anywhere leaves only what Load finds again.
func TestWhatAnInterruptedGatewayLeavesIsFound(t *testing.T) {
	m := &memstore.Store{}
	r := store.NewRecords(m)
	ctx := t.Context()
	must(t, r.SaveTask(ctx, sort, store.Task{Depth: backend.Casual, Every: "6h", Zone: "UTC", CeilingMinutes: 5}))
	p := store.Piece{Ref: sort, ID: store.NewID(noon, time.Minute)}
	must(t, r.SaveAnswer(ctx, p, 0, store.Answer{AnsweredAt: noon}))
	must(t, r.SaveWork(ctx, p, store.Work{})) // the answer was written, and the work not yet deleted
	must(t, r.SaveStart(ctx, p, 1))
	must(t, r.SaveFinished(ctx, sort, noon, time.Time{}))
	must(t, r.SaveFinished(ctx, sort, noon.Add(6*time.Hour), time.Time{}))
	gone := store.Piece{Ref: sort, ID: "gone"}
	must(t, r.SaveCollected(ctx, gone, noon))
	// A task of the operator's that was being removed, and one of an
	// application's that is not declared any more.
	must(t, r.SaveFinished(ctx, brief, noon, time.Time{}))
	must(t, r.SaveAnswer(ctx, store.Piece{Ref: brief, ID: store.SlotID(noon)}, 0, store.Answer{AnsweredAt: noon}))
	undeclared := store.Piece{Ref: store.Ref{Owner: sort.Owner, Task: "gone"}, ID: store.NewID(noon, time.Minute)}
	must(t, r.SaveWork(ctx, undeclared, store.Work{}))

	c := load(t, r)
	if len(c.Work[sort]) != 0 || len(c.Work[undeclared.Ref]) != 1 || len(c.Answers) != 1 || len(c.Starts) != 0 {
		t.Errorf("got %+v", c)
	}
	if !c.Finished[sort].Equal(noon.Add(6 * time.Hour)) {
		t.Errorf("the newest finished slot is %s", c.Finished[sort])
	}
	if left, err := r.Delete(ctx, c.Stale...); err != nil || left != nil {
		t.Fatal(left, err)
	}
	want := []string{"answers/" + sort.Owner + "/triage/" + p.ID, "slots/" + sort.Owner + "/triage/", "tasks/" + sort.Owner + "/triage", "work/" + sort.Owner + "/gone/" + undeclared.ID}
	keys := m.Keys()
	if len(keys) != len(want) {
		t.Fatalf("left: %q", keys)
	}
	for i := range want {
		if !strings.HasPrefix(keys[i], want[i]) {
			t.Errorf("left %q, want %q…", keys[i], want[i])
		}
	}
	if again := load(t, r); len(again.Stale) != 0 {
		t.Errorf("a second look finds %q", again.Stale)
	}
}

func TestRemovingATaskRemovesAllThatIsItsOwn(t *testing.T) {
	m := &memstore.Store{}
	r := store.NewRecords(m)
	ctx := t.Context()
	near := store.Ref{Owner: store.Operator, Task: "brief-2"} // whose name begins the same
	for _, ref := range []store.Ref{brief, near} {
		p := store.Piece{Ref: ref, ID: store.SlotID(noon)}
		must(t, r.SaveTask(ctx, ref, store.Task{Every: "day", Zone: "UTC", Prompt: "?"}))
		must(t, r.SaveStart(ctx, p, 1))
		must(t, r.SaveAnswer(ctx, p, 0, store.Answer{AnsweredAt: noon}))
		must(t, r.SaveCollected(ctx, p, noon))
		must(t, r.SaveFinished(ctx, ref, noon, time.Time{}))
	}
	must(t, r.DeleteTask(ctx, brief))
	if keys := m.Keys(); len(keys) != 9 {
		t.Errorf("only the task itself goes at once: %q", keys)
	}
	_, err := r.Delete(ctx, load(t, r).Stale...)
	must(t, err)
	keys := m.Keys()
	if len(keys) != 4 { // the note of a start went with its answer
		t.Errorf("left: %q", keys)
	}
	for _, k := range keys {
		if !strings.Contains(k, "/brief-2") {
			t.Errorf("left %q", k)
		}
	}
}

// Another task may have a name that was used before, and what is left of the
// first is not its own.
func TestAnotherTaskOfTheSameName(t *testing.T) {
	m := &memstore.Store{}
	r := store.NewRecords(m)
	ctx := t.Context()
	first := store.Piece{Ref: brief, ID: store.SlotID(noon)}
	must(t, r.SaveStart(ctx, first, 1))
	must(t, r.SaveAnswer(ctx, first, 0, store.Answer{AnsweredAt: noon.Add(time.Minute)}))
	started := store.Piece{Ref: brief, ID: store.SlotID(noon.Add(time.Hour))}
	must(t, r.SaveStart(ctx, started, 1))
	must(t, r.SaveTask(ctx, brief, store.Task{Every: "day", Zone: "UTC", Prompt: "?", Added: noon.Add(2 * time.Hour)}))
	own := store.Piece{Ref: brief, ID: store.SlotID(noon.AddDate(0, 0, 1))}
	must(t, r.SaveAnswer(ctx, own, 0, store.Answer{AnsweredAt: noon.AddDate(0, 0, 1)}))
	c := load(t, r)
	if len(c.Answers) != 1 || c.Answers[own].At.IsZero() || len(c.Starts) != 0 || len(c.Stale) != 3 {
		t.Errorf("got %+v", c)
	}
}

// An answer is the only sign that its work is done. If deleting the work
// failed once, deleting the answer must not bring it back.
func TestAnAnswerIsNotDeletedBeforeItsWork(t *testing.T) {
	m := &memstore.Store{}
	r := store.NewRecords(m)
	ctx := t.Context()
	must(t, r.SaveTask(ctx, sort, store.Task{Depth: backend.Casual, Every: "6h", Zone: "UTC", CeilingMinutes: 5}))
	p := store.Piece{Ref: sort, ID: store.NewID(noon, time.Minute)}
	must(t, r.SaveWork(ctx, p, store.Work{}))
	fail := func(op, kind string) {
		m.Slip(func(_ context.Context, o, key string) (bool, error) {
			if o == op && strings.HasPrefix(key, kind) {
				return false, memstore.ErrDown
			}
			return false, nil
		})
	}
	fail("delete", "work/")
	must(t, r.SaveAnswer(ctx, p, 0, store.Answer{AnsweredAt: noon}))
	if err := r.DeleteAnswer(ctx, p, store.Kept{At: noon}); !errors.Is(err, memstore.ErrDown) {
		t.Errorf("got %v", err)
	}
	if c := load(t, r); len(c.Work[sort]) != 0 || len(c.Answers) != 1 {
		t.Errorf("the work is back: %+v", c)
	}
	fail("delete", "answers/")
	if err := r.DeleteAnswer(ctx, p, store.Kept{At: noon}); !errors.Is(err, memstore.ErrDown) {
		t.Errorf("got %v", err)
	}
	m.Slip(nil)
	must(t, r.DeleteAnswer(ctx, p, store.Kept{At: noon}))
	if keys := m.Keys(); len(keys) != 1 {
		t.Errorf("left: %q", keys)
	}
}

// A schedule nobody can read is not skipped, nor one from a later farcast.
func TestATaskThatCannotBeReadFailsTheLoad(t *testing.T) {
	m := &memstore.Store{}
	r := store.NewRecords(m)
	must(t, r.SaveTask(t.Context(), brief, store.Task{Every: "day", Zone: "UTC"}))
	must(t, m.Put(t.Context(), store.Prefix+"tasks/operator/newer", []byte(`{"v":2,"every":"blue moon"}`)))
	if _, err := r.Load(t.Context()); !errors.Is(err, store.ErrDamaged) {
		t.Errorf("a task of version 2: %v", err)
	}
	must(t, m.Put(t.Context(), store.Prefix+"tasks/operator/newer", []byte(`{"v":1,"every":`)))
	if _, err := r.Load(t.Context()); !errors.Is(err, store.ErrDamaged) {
		t.Errorf("half a task: %v", err)
	}
	m.Fail(store.ErrSealed)
	if _, err := r.Load(t.Context()); !errors.Is(err, store.ErrSealed) {
		t.Errorf("sealed: %v", err)
	}
	if err := r.Probe(t.Context()); !errors.Is(err, store.ErrSealed) {
		t.Errorf("a probe while sealed: %v", err)
	}
	m.Fail(nil)
	must(t, r.Probe(t.Context()))
}

// What a newer gateway keeps here under the operator's name is not this one's
// to delete, although it finds no task it belongs to.
func TestObjectsOfAnotherKindAreLeftAlone(t *testing.T) {
	m := &memstore.Store{}
	for _, key := range []string{"sessions/operator/monday/0001", "holds/operator/operator/00000000001", "work/operator/gone/1"} {
		if err := m.Put(t.Context(), store.Prefix+key, []byte("{}")); err != nil {
			t.Fatal(err)
		}
	}
	c, err := store.NewRecords(m).Load(t.Context())
	if err != nil || !slices.Equal(c.Stale, []string{store.Prefix + "work/operator/gone/1"}) || len(c.Holds) != 1 {
		t.Errorf("stale %q, holds %v, %v", c.Stale, c.Holds, err)
	}
}
