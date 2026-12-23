package runtime

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/allthing/internal/memstore"
	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/allthing/store"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
)

// What storage, the cluster, the kernel or a caller can do to a gateway at the
// wrong moment. Each of these once lost work, money or the truth.

// one is a call that goes wrong once. done says that it was carried out.
func (w *world) one(op, kind string, done bool) {
	happened := false
	w.store.Slip(func(_ context.Context, o, key string) (bool, error) {
		if happened || o != op || !strings.HasPrefix(key, kind) {
			return false, nil
		}
		happened = true
		return done, memstore.ErrDown
	})
}

// slow makes the calls of a kind take this long, or as long as their caller
// waits.
func (w *world) slow(op, kind string, takes time.Duration) {
	w.store.Slip(func(ctx context.Context, o, key string) (bool, error) {
		if o != op || !strings.HasPrefix(key, kind) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(takes):
			return false, nil
		}
	})
}

// again ends the gateway in order, and starts the next one.
func (w *world) again() {
	w.stop()
	w.run()
}

func (w *world) keys(kind string) []string {
	return slices.DeleteFunc(w.store.Keys(), func(k string) bool { return !strings.HasPrefix(k, kind) })
}

// An answer whose slot was not noted as finished must not stand in the way of
// every window after it, now or after a restart.
func TestAnAnswerWithoutItsNote(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		w.add("canary-weekly", backend.Focused, "week", "") // on Mondays: the 3rd
		w.add("canary-brief", backend.Casual, "day", "07:00")
		w.one("put", "slots/operator/canary-weekly", false)
		until(4, 12, 0)
		if n := len(w.answers("canary-weekly")); n != 1 {
			t.Fatalf("%d answers on the first Monday", n)
		}
		until(5, 12, 0)
		w.again()
		until(9, 12, 0)
		if got := w.cluster.windows(); len(got) != 9 || w.answers("canary-brief")[0].Slot.Day() != 9 {
			t.Errorf("windows in nine days: %v", got)
		}
		// On Monday both rode in the deeper model's window.
		if small, medium := len(w.small.Asked()), len(w.medium.Asked()); small != 8 || medium != 2 {
			t.Errorf("asked %d and %d times", small, medium)
		}
	})
}

// Work that is over stays over, also if it could not be deleted at first.
func TestWorkIsNotAskedAgainAfterItsAnswerIsGone(t *testing.T) {
	for name, end := range map[string]func(*world, string){
		"collected": func(w *world, id string) {
			if _, err := w.Result(w.t.Context(), web, id); err != nil {
				w.t.Fatal(err)
			}
		},
		"cancelled": func(w *world, id string) {
			if err := w.Cancel(w.t.Context(), web, id); err != nil {
				w.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.declare("canary-triage", backend.Casual, "day", "07:00")
				w.run()
				defer func() { w.stop() }()
				id := w.submit("canary-triage")
				w.one("delete", "work/", false)
				until(1, 9, 0)
				if len(w.keys("work/")) != 1 {
					t.Fatal("the work was deleted")
				}
				end(w, id)
				until(1, 12, 0)
				if left := append(w.keys("work/"), w.keys("answers/")...); len(left) != 0 {
					t.Errorf("storage holds %q", left)
				}
				w.again()
				until(3, 0, 0)
				if n := len(w.small.Asked()); n != 1 {
					t.Errorf("asked %d times", n)
				}
			})
		})
	}
}

// Cancelling that fails halfway is not forgotten: asking again finishes it.
func TestCancellingIsFinishedByAskingAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "day", "07:00")
		w.run()
		defer func() { w.stop() }()
		id := w.submit("canary-triage")
		until(1, 9, 0)
		w.store.Slip(func(_ context.Context, op, key string) (bool, error) {
			if op == "delete" && strings.HasPrefix(key, "answers/") {
				return false, store.ErrSealed
			}
			return false, nil
		})
		// "Sealed" would promise that nothing was cancelled.
		if err := w.Cancel(t.Context(), web, id); !errors.Is(err, ErrUnavailable) {
			t.Errorf("got %v", err)
		}
		w.store.Slip(nil)
		time.Sleep(time.Minute)
		if err := w.Cancel(t.Context(), web, id); err != nil {
			t.Error(err)
		}
		if left := w.keys("answers/"); len(left) != 0 {
			t.Errorf("storage holds %q", left)
		}
	})
}

// Work that is cancelled while its answer is being written leaves nothing
// behind, also if that answer cannot be deleted at first.
func TestCancellingWhatIsBeingWritten(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "day", "07:00")
		w.run()
		defer func() { w.stop() }()
		id := w.submit("canary-triage")
		failed := 0
		w.store.Slip(func(_ context.Context, op, key string) (bool, error) {
			switch {
			case !strings.HasPrefix(key, "answers/"):
			case op == "put":
				time.Sleep(20 * time.Second)
			case op == "delete" && failed == 0:
				failed++
				return false, memstore.ErrDown
			}
			return false, nil
		})
		until(1, 8, 0)
		time.Sleep(10 * time.Second)
		if err := w.Cancel(t.Context(), web, id); err != nil || len(w.keys("answers/")) != 0 {
			t.Fatal(err, "or it is written already")
		}
		until(1, 9, 0)
		if left := append(w.keys("answers/"), w.keys("work/")...); len(left) != 0 || failed != 1 {
			t.Errorf("storage holds %q, after %d failures", left, failed)
		}
		if _, err := w.Result(t.Context(), web, id); !errors.Is(err, ErrGone) {
			t.Errorf("got %v", err)
		}
	})
}

// Storage that is slow holds up neither the end of a window nor the end of the
// gateway: the model goes down first.
func TestSlowStorageDoesNotKeepAModelUp(t *testing.T) {
	for name, end := range map[string]func(*world){
		"the gateway is told to stop": func(w *world) {
			begun := time.Now()
			w.stop()
			if w.cluster.anyUp() {
				w.t.Errorf("it stopped after %s and left the model up", time.Since(begun))
			}
			w.store.Slip(nil)
			w.run()
		},
		"the limit is reached": func(w *world) {
			w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.Level = cost.LevelReached.String() } })
			time.Sleep(idle/2 + busy)
			synctest.Wait()
			if w.cluster.anyUp() {
				w.t.Error("the model is up, while the loop waits for an answer to be written")
			}
			w.store.Slip(nil)
			w.kernel.set(func(m *meter) { m.bend = nil })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.declare("canary-triage", backend.Casual, "day", "07:00")
				w.run()
				defer func() { w.stop() }()
				id := w.submit("canary-triage")
				w.submit("canary-triage")
				w.slow("put", "answers/", 50*time.Second)
				until(1, 8, 0)
				time.Sleep(10 * time.Second)
				if len(w.small.Asked()) != 1 || !w.cluster.anyUp() {
					t.Fatal("no answer is being written")
				}
				end(w)
				until(2, 9, 0)
				if a, err := w.Result(t.Context(), web, id); err != nil || a.Content != "ok" {
					t.Errorf("the answer that was being written: %+v, %v", a, err)
				}
			})
		})
	}
}

// A prompt has one slot. If its window is cut short and the rest of its time is
// not enough, the operator is told, and not left to wonder.
func TestAPromptThatWasCutShort(t *testing.T) {
	for name, cut := range map[string]struct {
		after time.Duration
		by    func(*world)
	}{
		"with time left":     {2 * time.Minute, func(w *world) { w.cluster.put("small", false) }},
		"with a moment left": {4*time.Minute + 50*time.Second, func(w *world) { w.cluster.put("small", false) }},
		"by a crash":         {2 * time.Minute, func(w *world) { w.crash(); w.run() }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.small.Takes = 6 * time.Minute
				w.run()
				defer func() { w.stop() }()
				w.add("canary-brief", backend.Casual, "day", "07:00")
				until(1, 7, 59)
				time.Sleep(cut.after)
				if len(w.small.Asked()) != 1 || !w.cluster.anyUp() {
					t.Fatal("it is not being answered")
				}
				cut.by(w)
				until(1, 14, 0)
				if got := w.answers("canary-brief"); len(got) != 1 || got[0].Failed != failed {
					t.Errorf("after %d windows: %+v", len(w.cluster.windows()), got)
				}
				if left := w.keys("starts/"); len(left) != 0 {
					t.Errorf("storage holds %q", left)
				}
			})
		})
	}
}

// Nor if it used up its time to the second.
func TestAPromptWithNothingLeft(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		w.add("canary-brief", backend.Casual, "day", "07:00")
		until(1, 7, 10)
		ref, slot := store.Ref{Owner: store.Operator, Task: "canary-brief"}, time.Date(2000, 1, 1, 7, 0, 0, 0, time.UTC)
		w.mu.Lock()
		w.c.Starts[store.Piece{Ref: ref, ID: store.SlotID(slot)}] = 1
		w.used[ref] = used{slot: slot, worth: 5 * time.Minute}
		w.mu.Unlock()
		until(1, 9, 0)
		if got := w.answers("canary-brief"); len(got) != 1 || got[0].Failed != failed || len(w.cluster.windows()) != 0 {
			t.Errorf("after %d windows: %+v", len(w.cluster.windows()), got)
		}
	})
}

// Work that was answered at the last try, and waits to be written, has not
// failed.
func TestAnAnswerThatWaitsIsNotAFailure(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "day", "07:00")
		w.run()
		defer func() { w.stop() }()
		id := w.submit("canary-triage")
		w.mu.Lock()
		w.c.Starts[store.Piece{Ref: store.Ref{Owner: web, Task: "canary-triage"}, ID: id}] = maxStarts - 1
		w.mu.Unlock()
		w.store.Slip(func(_ context.Context, op, key string) (bool, error) {
			if op == "put" && strings.HasPrefix(key, "answers/") {
				return false, memstore.ErrDown
			}
			return false, nil
		})
		until(1, 10, 0)
		w.store.Slip(nil)
		until(1, 11, 0)
		if a, err := w.Result(t.Context(), web, id); err != nil || a.Content != "ok" {
			t.Errorf("got %+v, %v", a, err)
		}
		if n := len(w.small.Asked()); n != 1 {
			t.Errorf("asked %d times", n)
		}
	})
}

// Work that had to share the model with conversations did not have its ceiling.
// It waits for its next slot, and is not told that it is too long.
func TestWorkIsNotTooLongBecauseOthersTalk(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "day", "07:00")
		w.run()
		defer func() { w.stop() }()
		id := w.submit("canary-triage")
		w.small.Set(10*time.Minute, nil)
		until(1, 8, 0)
		go func() { // it only has to be there for a moment
			ctx, leave := context.WithTimeout(t.Context(), time.Second)
			defer leave()
			_, _ = w.Chat(ctx, "app/shop/other", backend.Private, backend.Casual, words(), func(string) error { return nil })
		}()
		until(1, 9, 0)
		if _, err := w.Result(t.Context(), web, id); !errors.Is(err, ErrPending) {
			t.Fatalf("got %v", err)
		}
		w.small.Set(time.Minute, nil)
		until(2, 9, 0)
		if _, err := w.Result(t.Context(), web, id); err != nil {
			t.Errorf("a day later: %v", err)
		}
	})
}

// A task that vanishes while storage is read must not leave the gateway empty
// and content.
func TestATaskThatVanishesWhileItIsRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "day", "07:00")
		w.declare("canary-weekly", backend.Focused, "week", "")
		happened := false
		w.store.Slip(func(_ context.Context, op, key string) (bool, error) {
			if op == "get" && strings.HasPrefix(key, "tasks/") && !happened {
				happened = true
				return false, store.ErrNotFound
			}
			return false, nil
		})
		w.run()
		defer func() { w.stop() }()
		if err := w.Accepts(web, "canary-triage"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("before it was read again: %v", err)
		}
		time.Sleep(time.Minute)
		if got, err := w.Tasks(t.Context()); err != nil || len(got.Tasks) != 2 {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

// A write whose answer was lost may have happened. What the operator was told
// then, that it did not, stays true.
func TestWhatWasReportedAsFailedDoesNotComeBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		task := control.Task{Name: "canary-brief", Depth: backend.Casual, Every: "day", At: "07:00", Zone: "UTC", CeilingMinutes: 5, Prompt: secret}
		w.one("put", "tasks/", true)
		if _, err := w.AddTask(ctx, control.AddTask{Task: task, AddsUSD: 100, MonthUSD: 100}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("got %v", err)
		}
		if keys := w.store.Keys(); len(keys) != 0 {
			t.Errorf("storage holds %q", keys)
		}
		time.Sleep(time.Minute)

		// It cannot even be deleted, and the operator is told what to do.
		w.store.Slip(func(_ context.Context, op, key string) (bool, error) {
			if strings.HasPrefix(key, "tasks/") {
				return op == "put", memstore.ErrDown
			}
			return false, nil
		})
		var r *Refused
		if _, err := w.AddTask(ctx, control.AddTask{Task: task, AddsUSD: 100, MonthUSD: 100}); !errors.As(err, &r) || r.Code != codeUnavailable {
			t.Fatalf("got %v", err)
		}
		w.store.Slip(nil)
		time.Sleep(time.Minute)
		if err := w.RemoveTask(ctx, task.Name); !errors.As(err, &r) || r.Code != control.CodeNotFound || len(w.store.Keys()) != 0 {
			t.Errorf("removing it: %v; storage holds %q", err, w.store.Keys())
		}

		w.one("put", "holds/", true)
		if err := w.Hold(ctx); err == nil {
			t.Fatal("the hold did not fail")
		}
		time.Sleep(time.Minute)
		if err := w.Hold(ctx); err != nil || len(w.keys("holds/")) != 2 {
			t.Fatal(err, w.keys("holds/"))
		}
		if err := w.Release(ctx); err != nil {
			t.Fatal(err)
		}
		w.again()
		if got := w.reasons(); got != "" {
			t.Errorf("released, and held again for %q", got)
		}

		// Work nobody has the name of is not kept, and not paid for.
		w.declare("canary-triage", backend.Casual, "day", "07:00")
		w.again()
		time.Sleep(time.Minute)
		w.store.Slip(func(_ context.Context, op, key string) (bool, error) {
			if op == "put" && strings.HasPrefix(key, "work/") {
				return true, store.ErrSealed
			}
			return false, nil
		})
		if _, err := w.Submit(ctx, web, "canary-triage", words()); !errors.Is(err, ErrUnavailable) {
			t.Errorf("got %v", err)
		}
		w.store.Slip(nil)
		until(3, 0, 0)
		if n := len(w.small.Asked()); n != 0 || len(w.keys("work/")) != 0 {
			t.Errorf("asked %d times; storage holds %q", n, w.store.Keys())
		}
	})
}

// Hundreds of answers take longer to delete than anybody waits.
func TestRemovingATaskWithManyAnswers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.kernel.limit = 1000
		ref := store.Ref{Owner: store.Operator, Task: "canary-hourly"}
		records, begun := store.NewRecords(w.store), time.Now()
		if err := records.SaveTask(t.Context(), ref, store.Task{Depth: backend.Casual, Every: "1h", Zone: "UTC", CeilingMinutes: 5, Prompt: secret, Added: begun}); err != nil {
			t.Fatal(err)
		}
		until(7, 0, 30)
		for at := begun.Truncate(time.Hour).Add(time.Hour); at.Before(time.Now()); at = at.Add(time.Hour) {
			if err := records.SaveAnswer(t.Context(), store.Piece{Ref: ref, ID: store.SlotID(at)}, 0, store.Answer{AnsweredAt: at, Content: "ok"}); err != nil {
				t.Fatal(err)
			}
			if at.Add(time.Hour).After(time.Now()) {
				if err := records.SaveFinished(t.Context(), ref, at, time.Time{}); err != nil {
					t.Fatal(err)
				}
			}
		}
		w.run()
		defer func() { w.stop() }()
		time.Sleep(time.Minute)
		if got, err := w.Answers(t.Context(), ref.Task); err != nil || len(got.Answers) != maxAnswers || got.Older < 130 {
			t.Fatalf("%d answers and %d older, %v", len(got.Answers), got.Older, err)
		}
		w.slow("delete", "", 200*time.Millisecond)
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
		defer cancel()
		if err := w.RemoveTask(ctx, "canary-hourly"); err != nil {
			t.Fatal(err)
		}
		asked := len(w.small.Asked())
		time.Sleep(5 * time.Hour)
		if n := len(w.small.Asked()); n != asked {
			t.Errorf("it was asked %d times more", n-asked)
		}
		if keys := w.store.Keys(); len(keys) != 0 {
			t.Errorf("storage still holds %d objects", len(keys))
		}
	})
}

// One caller for whom storage is slow does not close it to the others.
func TestOneSlowCallIsNotAnOutage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "day", "07:00")
		w.run()
		defer func() { w.stop() }()
		time.Sleep(time.Minute)
		first := true
		w.store.Slip(func(ctx context.Context, op, key string) (bool, error) {
			if op == "put" && strings.HasPrefix(key, "work/") && first {
				first = false
				<-ctx.Done()
				return false, ctx.Err()
			}
			return false, nil
		})
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
		defer cancel()
		if _, err := w.Submit(ctx, web, "canary-triage", words()); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("got %v", err)
		}
		if _, err := w.Submit(t.Context(), web, "canary-triage", words()); err != nil {
			t.Errorf("the next one, at once: %v", err)
		}
		// And if it is one, the loop finds out.
		w.store.Slip(func(ctx context.Context, _, _ string) (bool, error) {
			<-ctx.Done()
			return false, ctx.Err()
		})
		ctx, cancel = context.WithTimeout(t.Context(), 12*time.Second)
		defer cancel()
		_, _ = w.Submit(ctx, web, "canary-triage", words())
		time.Sleep(patience + time.Second)
		if got := w.Condition(t.Context())[backend.Casual]; got.Hold != "storage" {
			t.Errorf("it says %+v", got)
		}
		w.store.Slip(nil)
	})
}

// The kernel has to have seen that one model is gone before the next comes up,
// however long that takes it. Or it would stop the second for the first one's
// hours.
func TestTheKernelSeesEveryWindowEnd(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		var last time.Time // when it looked last, which is before the first model went
		w.kernel.bend = func(s *kernel.Status) {
			s.IntervalSeconds = 3600
			if !last.IsZero() {
				s.At = last
			}
		}
		w.run()
		defer func() { w.stop() }()
		w.add("canary-a", backend.Casual, "day", "07:00")
		w.add("canary-b", backend.Casual, "day", "08:20") // due at 09:20 at the latest
		until(1, 7, 55)
		if !w.cluster.anyUp() {
			t.Fatal("the first window is not open")
		}
		w.kernel.set(func(*meter) { last = time.Now() })
		until(1, 10, 0)
		if n := len(w.cluster.windows()); n != 1 || w.cluster.anyUp() {
			t.Errorf("%d windows before the kernel looked again", n)
		}
		w.kernel.set(func(*meter) { last = time.Time{} })
		until(1, 11, 0)
		if n := len(w.cluster.windows()); n != 2 {
			t.Errorf("%d windows after it did", n)
		}
	})
}

// A hold that comes while a window is being prepared still holds: whoever asked
// for it is told that none opens any more.
func TestAHoldThatComesWhileAWindowIsPrepared(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		w.add("canary-brief", backend.Casual, "day", "07:00")
		w.slow("put", "opened/", 20*time.Second)
		until(1, 7, 0)
		for range 3600 {
			if len(w.keys("opened/")) > 0 || w.cluster.anyUp() {
				t.Fatal("the window opened before it could be held")
			}
			if planned := w.State(t.Context()).Next; len(planned) > 0 && !planned[0].Open.After(time.Now()) {
				break
			}
			time.Sleep(time.Second)
		}
		time.Sleep(5 * time.Second)
		if err := w.Hold(t.Context()); err != nil || w.cluster.anyUp() {
			t.Fatal(err, "or it is up already")
		}
		time.Sleep(6 * time.Hour)
		if n := len(w.cluster.windows()); n != 0 || len(w.keys("opened/")) != 0 {
			t.Errorf("%d windows; storage holds %q", n, w.store.Keys())
		}
		if err := w.Release(t.Context()); err != nil {
			t.Fatal(err)
		}
		until(2, 12, 0)
		if len(w.answers("canary-brief")) == 0 {
			t.Error("nothing is answered after the release")
		}
	})
}

// The overview does not say that all is well with a task that fails each day,
// nor that nothing waits when something does.
func TestTheOverviewIsTrue(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		w.add("canary-brief", backend.Casual, "day", "07:00")
		task := func() control.TaskState {
			got, err := w.Tasks(ctx)
			if err != nil || len(got.Tasks) != 1 {
				t.Fatalf("%+v, %v", got, err)
			}
			return got.Tasks[0]
		}
		until(1, 12, 0)
		if s := task(); s.LastFailed || s.Last.Day() != 1 || s.Waiting != 0 {
			t.Errorf("after an answer: %+v", s)
		}
		w.small.Set(time.Second, func(backend.Request) ([]string, error) { return nil, backend.ErrUnfinished })
		until(2, 12, 0)
		w.again()
		time.Sleep(time.Minute)
		if s := task(); !s.LastFailed || s.Last.Day() != 2 || s.Waiting != 0 {
			t.Errorf("after a failure, and a restart: %+v", s)
		}
		w.small.Set(time.Second, nil)
		w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.Level = cost.LevelReached.String() } })
		until(3, 9, 0)
		if s := task(); s.Waiting != 1 || s.Behind != 0 {
			t.Errorf("while this morning's waits: %+v", s)
		}
		if h := w.State(ctx).Holds; len(h) != 1 || h[0].Reason != "cost" || !h[0].Since.IsZero() {
			t.Errorf("the holds are %+v", h)
		}

		// What is not known is not said to be nothing.
		w.store.Fail(store.ErrSealed)
		time.Sleep(time.Minute)
		if s := w.State(ctx); s.Storage != "sealed" || !s.Loaded || len(s.Tasks) != 1 {
			t.Errorf("sealed: %+v", s)
		}
		w.again()
		if s := w.State(ctx); s.Storage != "sealed" || s.Loaded {
			t.Errorf("sealed since before it started: %+v", s)
		}
		w.store.Fail(nil)
		w.stop()
		w.store.Damage("tasks/")
		w.run()
		time.Sleep(time.Minute)
		if s := w.State(ctx); s.Storage != "damaged" || s.Loaded {
			t.Errorf("damaged: %+v", s)
		}
	})
}

// A task of which a thousand pieces wait takes no more. That is not the
// request's fault, and a shorter one would not help.
func TestAFullTask(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "day", "07:00")
		w.run()
		defer func() { w.stop() }()
		first := w.submit("canary-triage")
		for range maxWaiting - 1 {
			w.submit("canary-triage")
		}
		if _, err := w.Submit(t.Context(), web, "canary-triage", words()); !errors.Is(err, ErrFull) {
			t.Errorf("one more: %v", err)
		}
		if err := w.Cancel(t.Context(), web, first); err != nil {
			t.Fatal(err)
		}
		w.submit("canary-triage")
	})
}

// What applications ask as often as they like does not plan months of windows
// each time, and the kubelet's question waits for nobody.
func TestAskingIsCheap(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		w.add("canary-brief", backend.Casual, "day", "07:00")
		time.Sleep(10 * time.Second)
		w.Condition(t.Context())
		w.mu.Lock()
		planned := w.recentAt
		w.mu.Unlock()
		time.Sleep(busy / 2)
		w.Condition(t.Context())
		_ = w.Answerable(t.Context(), web, backend.Private, backend.Casual)
		w.mu.Lock()
		if !w.recentAt.Equal(planned) {
			t.Error("asking planned everything anew")
		}
		if !w.Alive() { // with mu held
			t.Error("it is not alive")
		}
		w.mu.Unlock()
	})
}

// A note that a window is about to open can be written although the call
// failed. It is not a window that failed, whenever it is found.
func TestANoteWhoseWriteWasLost(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		w.add("canary-brief", backend.Casual, "day", "07:00")
		for _, day := range []int{1, 3} {
			until(day, 6, 0)
			w.one("put", "opened/", true)
			until(day, 12, 0)
		}
		if n, notes := len(w.cluster.windows()), w.keys("opened/"); n != 3 || len(notes) != 0 {
			t.Errorf("%d windows in three days, and these notes: %q", n, notes)
		}
		w.again()
		until(5, 12, 0)
		if n := len(w.cluster.windows()); n != 5 || w.reasons() != "" {
			t.Errorf("%d windows in five days, held by %q", n, w.reasons())
		}
	})
}

// What Release lets go is what had failed when it began. A window that ends
// well while it works does not come back as one that failed.
func TestReleasingWhileAWindowEnds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		w.add("canary-brief", backend.Casual, "day", "07:00")
		until(1, 7, 59)
		if !w.cluster.anyUp() {
			t.Fatal("no window is open")
		}
		if err := w.Hold(t.Context()); err != nil {
			t.Fatal(err)
		}
		w.slow("delete", "holds/", 5*time.Minute)
		if err := w.Release(t.Context()); err != nil {
			t.Fatal(err)
		}
		if w.cluster.anyUp() {
			t.Fatal("the window is still open")
		}
		w.mu.Lock()
		left := len(w.c.Opened)
		w.mu.Unlock()
		if left != 0 {
			t.Errorf("%d windows count as failed", left)
		}
	})
}

// The ceiling is what the operator agreed to pay for, so a window lasts as
// long as its tasks may use, and not only as long as was guessed.
func TestAWindowLastsAsLongAsItsTasksMayUse(t *testing.T) {
	for name, row := range map[string]struct{ starts, takes time.Duration }{
		"a slow start":        {17 * time.Minute, 4 * time.Minute},
		"a long answer":       {7 * time.Minute, 290 * time.Second},
		"both, to the second": {19 * time.Minute, 290 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.cluster.starts, w.small.Takes = row.starts, row.takes
				w.run()
				defer func() { w.stop() }()
				q := w.add("canary-brief", backend.Casual, "day", "07:00")
				until(3, 12, 0)
				if n := len(w.cluster.windows()); n != 3 {
					t.Errorf("%d windows in three days", n)
				}
				for _, a := range w.answers("canary-brief") {
					if a.Failed != "" {
						t.Errorf("the slot of %s was not answered: %s", a.Slot, a.Failed)
					}
				}
				// What the operator agreed to, as far as the start took what was
				// assumed of it.
				late := (row.starts - schedule.Assumed.Loading).Hours()
				if spent := (w.cluster.spent.Hours() + 3*schedule.Assumed.StartCharge.Hours() - 3*late) * w.catalog.Models[0].HourlyUSD(); spent > q.AddsUSD/30.4*3*1.1 {
					t.Errorf("$%.2f were spent in three days, and $%.2f a month agreed to", spent, q.AddsUSD)
				}
			})
		})
	}
}

// A window is not opened on the money its work is guessed to need, but on what
// its tasks may use.
func TestAWindowIsCheckedForAllItMayCost(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		w.add("canary-brief", backend.Casual, "day", "07:00")
		plan := w.State(t.Context()).Next[0]
		// What is free is between the two: enough for the guess alone.
		w.kernel.set(func(m *meter) { m.rate, m.spent = 0, m.limit*0.95-plan.USD-0.01 })
		until(1, 12, 0)
		if n := len(w.cluster.windows()); n != 0 || w.reasons() != "cost" {
			t.Errorf("%d windows, held by %q", n, w.reasons())
		}
	})
}

// The kernel puts the models down first, and says that the limit is reached
// some seconds after. That is not a model that fails.
func TestTheKernelsStopIsNotAFailure(t *testing.T) {
	for _, gap := range []time.Duration{0, 2 * time.Second, 4 * time.Second} {
		for _, offset := range []time.Duration{0, 3 * time.Second, 7 * time.Second, 13 * time.Second} {
			t.Run((gap + time.Hour + offset).String(), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					w := newWorld(t)
					w.run()
					defer func() { w.stop() }()
					w.add("canary-brief", backend.Casual, "day", "07:00")
					for day := 1; day <= 2; day++ {
						until(day, 7, 55)
						time.Sleep(offset)
						if !w.cluster.anyUp() {
							t.Fatal("no window is open")
						}
						w.cluster.put("small", false)
						time.Sleep(gap)
						w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.Level = cost.LevelReached.String() } })
						until(day, 8, 10)
						if got := w.reasons(); got != "cost" {
							t.Errorf("day %d: held by %q", day, got)
						}
						// The next slot is tomorrow's.
						until(day, 23, 0)
						w.kernel.set(func(m *meter) { m.bend = nil })
					}
					until(3, 12, 0)
					if got := w.reasons(); got != "" || w.answers("canary-brief")[0].Slot.Day() != 3 {
						t.Errorf("the models are held by %q", got)
					}
				})
			})
		}
	}
}

// Much waiting work and slow storage. The window opens on what it has read in
// half a minute, and reads the rest while it is up.
func TestSlowReadingDoesNotKeepAWindowShut(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.small.Takes = 10 * time.Second
		ref := store.Ref{Owner: web, Task: "canary-triage"}
		if err := store.NewRecords(w.store).SaveTask(t.Context(), ref, store.Task{Depth: backend.Casual, Every: "day", At: "07:00", Zone: "UTC",
			CeilingMinutes: 100, Added: time.Now().Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
		w.run()
		defer func() { w.stop() }()
		for range 150 {
			w.submit("canary-triage")
		}
		w.slow("get", "work/", 450*time.Millisecond)
		until(1, 12, 0)
		if n, asked := len(w.cluster.windows()), len(w.small.Asked()); n != 1 || asked != 150 {
			t.Errorf("%d windows, and %d of 150 pieces were asked", n, asked)
		}
	})
}

// Whoever asks how things are is told about the money also while storage takes
// for ever, and is not told that the kernel is silent.
func TestStorageThatHangsDoesNotHideTheMoney(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		w.store.Slip(func(ctx context.Context, _, _ string) (bool, error) { <-ctx.Done(); return false, ctx.Err() })
		for i := range 3 {
			time.Sleep(2 * time.Minute)
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second) // as the gateway gives it
			s := w.State(ctx)
			cancel()
			if !s.Money.Metered {
				t.Errorf("%d: the money is said to be unknown: %s", i, s.Money.Why)
			}
			for _, h := range s.Holds {
				if h.Reason != holdStorage {
					t.Errorf("%d: held by %s: %s", i, h.Reason, h.Text)
				}
			}
		}
	})
}

// After a release the models have as many tries as at the start, and not the
// one that a count from before would leave them.
func TestAReleaseStartsTheCountAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.cluster.starts = 0
		w.run()
		defer func() { w.stop() }()
		w.add("canary-brief", backend.Casual, "day", "07:00")
		for round := 1; round <= 3; round++ {
			until(round, 23, 0)
			if n := len(w.cluster.windows()); n != 2*round {
				t.Errorf("%d windows after %d rounds", n, round)
			}
			if err := w.Release(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	})
}
