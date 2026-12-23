package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
)

// Operator owns the tasks that no application declared. Every other owner is
// app/<namespace>/<name>.
const Operator = "operator"

// AppOwner is an application as an owner.
func AppOwner(namespace, name string) string { return "app/" + namespace + "/" + name }

// Ref names a task. Work, answers and slots all hang under one.
type Ref struct{ Owner, Task string }

func (r Ref) path() string { return r.Owner + "/" + r.Task }

// Piece names one piece of work, and its answer.
type Piece struct {
	Ref
	ID string
}

// version is what every record written today says. One that says another was
// written by a farcast that knew more, and is not guessed at.
const version = 1

// Task is an accepted task.
type Task struct {
	Version        int           `json:"v"`
	Depth          backend.Depth `json:"depth"`
	Every          string        `json:"every"`
	At             string        `json:"at,omitempty"`
	Within         string        `json:"within,omitempty"`
	Zone           string        `json:"zone"`
	CeilingMinutes int           `json:"ceiling_minutes"`
	// Prompt is what the task asks at every slot. Only the operator's have
	// one; an application's tasks are given their work.
	Prompt string    `json:"prompt,omitempty"`
	Added  time.Time `json:"added"`
}

// Work is one piece of submitted work.
type Work struct {
	Version  int               `json:"v"`
	Messages []backend.Message `json:"messages"`
}

// Answer is what came of a piece of work.
type Answer struct {
	Version    int       `json:"v"`
	AnsweredAt time.Time `json:"answered_at"`
	// Failed is a code of ../docs/wire.md, and then there is no content.
	Failed  string `json:"failed,omitempty"`
	Content string `json:"content,omitempty"`
	// Served is where the content went, and Depth what answered.
	Served       backend.Privacy `json:"served,omitempty"`
	Depth        backend.Depth   `json:"depth,omitempty"`
	InputTokens  int             `json:"input_tokens,omitempty"`
	OutputTokens int             `json:"output_tokens,omitempty"`
}

// Contents is what one listing says, and the tasks themselves. It holds no
// work and no answer.
type Contents struct {
	Tasks map[Ref]Task
	// Work is every piece that has no answer, the oldest first.
	Work map[Ref][]string
	// Finished is the newest slot each task has finished.
	Finished map[Ref]time.Time
	// Starts counts how often work was started.
	Starts  map[Piece]int
	Answers map[Piece]Kept
	// Holds are the reasons that outlive a restart, and since when.
	Holds map[string]time.Time
	// Opened is every window that was opened and not seen to end well, the
	// oldest first.
	Opened []Opened
	// Stale is every object that another one has made useless, as a gateway
	// that stopped halfway leaves them behind.
	Stale []string
}

// Kept is an answer that storage has, without its content.
type Kept struct {
	At time.Time // when it was written
	// Failed says that there is none: this is why. It is in the object's name,
	// so that an overview does not have to read them all.
	Failed    bool
	Collected time.Time // when it was first collected, or zero
}

// Keeps is what is known of an answer that is written now.
func (a Answer) Keeps() Kept { return Kept{At: a.AnsweredAt, Failed: a.Failed != ""} }

// Opened is a window, by when it was opened and for which model.
type Opened struct {
	Model string
	At    time.Time
}

// Records reads and writes AllThing's objects.
type Records struct{ o Objects }

// NewRecords is AllThing's records in this scope.
func NewRecords(o Objects) *Records { return &Records{o: o} }

// Load lists everything, and reads the tasks. A task that cannot be read fails
// it: a schedule nobody can read must be seen, and not be skipped.
func (r *Records) Load(ctx context.Context) (Contents, error) {
	keys, err := r.o.List(ctx, Prefix)
	if err != nil {
		return Contents{}, err
	}
	c := Contents{
		Tasks: map[Ref]Task{}, Work: map[Ref][]string{}, Finished: map[Ref]time.Time{}, Starts: map[Piece]int{},
		Answers: map[Piece]Kept{}, Holds: map[string]time.Time{},
	}
	for _, key := range keys {
		if kind, ref, rest := split(key); kind == "tasks" && len(rest) == 0 {
			var t Task
			if err := r.read(ctx, key, &t, &t.Version); err != nil {
				return Contents{}, err
			}
			c.Tasks[ref] = t
		}
	}
	starts, collected, first := map[Piece][]string{}, map[Piece][]string{}, map[Piece]time.Time{}
	for _, key := range keys {
		kind, ref, rest := split(key)
		if kind == "opened" && len(rest) == 1 {
			if at, ok := unstamp(rest[0]); ok {
				c.Opened = append(c.Opened, Opened{Model: ref.Task, At: at})
			}
			continue
		}
		if _, ok := c.Tasks[ref]; !ok && kind != "holds" && kind != "" && (ref.Owner == Operator || kind == "slots") {
			// Its task was being removed. An application's work without a task
			// is not touched here: it still gets an answer, that it failed.
			c.Stale = append(c.Stale, key)
			continue
		}
		switch {
		case kind == "work" && len(rest) == 1:
			c.Work[ref] = append(c.Work[ref], rest[0]) // sorted, and an ID begins with its time
		case kind == "slots" && len(rest) == 1:
			at, ok := unstamp(rest[0])
			if !ok {
				continue
			}
			// Sorted, so a later one makes the earlier one useless.
			if before, ok := c.Finished[ref]; ok {
				c.Stale = append(c.Stale, slotKey(ref, before))
			}
			c.Finished[ref] = at
		case kind == "starts" && len(rest) == 2:
			p := Piece{ref, rest[0]}
			c.Starts[p]++
			starts[p] = append(starts[p], key)
		case kind == "answers" && len(rest) == 2:
			// A task may have been removed, and another added under its name
			// before all of the first was gone.
			p := Piece{ref, rest[0]}
			when, failed := strings.CutSuffix(rest[1], failedMark)
			if t := c.Tasks[ref]; t.Prompt != "" && !mine(t, p.ID) {
				c.Stale = append(c.Stale, key)
			} else if at, ok := unstamp(when); ok {
				c.Answers[p] = Kept{At: at, Failed: failed}
			}
		case kind == "collected" && len(rest) == 2:
			p := Piece{ref, rest[0]}
			collected[p] = append(collected[p], key)
			if at, ok := unstamp(rest[1]); ok && first[p].IsZero() {
				first[p] = at
			}
		case kind == "holds" && len(rest) == 1:
			if at, ok := unstamp(rest[0]); ok {
				c.Holds[ref.Task] = at
			}
		}
	}
	// An answer is written before its work is deleted, so work that has one is
	// done.
	for p := range c.Answers {
		if i := slices.Index(c.Work[p.Ref], p.ID); i >= 0 {
			c.Work[p.Ref] = slices.Delete(c.Work[p.Ref], i, i+1)
			c.Stale = append(c.Stale, workKey(p))
		}
	}
	for p, keys := range starts {
		// The operator's own work has no object: it is its task's prompt, at a
		// slot that is not finished.
		waits := slices.Contains(c.Work[p.Ref], p.ID)
		if t := c.Tasks[p.Ref]; t.Prompt != "" {
			at, _ := unstamp(p.ID)
			waits = mine(t, p.ID) && at.After(c.Finished[p.Ref])
		}
		if _, answered := c.Answers[p]; answered || !waits {
			c.Stale = append(c.Stale, keys...)
			delete(c.Starts, p)
		}
	}
	for p, keys := range collected {
		if a, ok := c.Answers[p]; ok {
			a.Collected = first[p]
			c.Answers[p] = a
		} else {
			c.Stale = append(c.Stale, keys...)
		}
	}
	slices.Sort(c.Stale)
	slices.SortFunc(c.Opened, func(a, b Opened) int { return a.At.Compare(b.At) })
	return c, nil
}

// mine reports whether the work of this ID, which is a slot, is of this task
// and not of one that had its name before.
func mine(t Task, id string) bool {
	at, ok := unstamp(id)
	return ok && at.After(t.Added)
}

// SaveTask writes a task, over the one of its name.
func (r *Records) SaveTask(ctx context.Context, ref Ref, t Task) error {
	t.Version = version
	return r.write(ctx, taskKey(ref), t)
}

// DeleteTask deletes a task, and nothing else that has its name. The rest means
// nothing without it: Load says that it is stale.
func (r *Records) DeleteTask(ctx context.Context, ref Ref) error {
	return r.o.Delete(ctx, taskKey(ref))
}

// SaveWork writes submitted work.
func (r *Records) SaveWork(ctx context.Context, p Piece, w Work) error {
	w.Version = version
	return r.write(ctx, workKey(p), w)
}

// Work reads submitted work.
func (r *Records) Work(ctx context.Context, p Piece) (Work, error) {
	var w Work
	err := r.read(ctx, workKey(p), &w, &w.Version)
	return w, err
}

// SaveStart notes that work is about to be started for the nth time.
func (r *Records) SaveStart(ctx context.Context, p Piece, n int) error {
	return r.write(ctx, startKey(p, n), struct{}{})
}

// SaveAnswer writes an answer, and then deletes the work it came from. The
// answer is what counts: it returns an error only if that was not written.
// Work that is left behind is known to be done for as long as its answer is
// there, and DeleteAnswer deletes the work first.
func (r *Records) SaveAnswer(ctx context.Context, p Piece, starts int, a Answer) error {
	a.Version = version
	if err := r.write(ctx, answerKey(p, a.Keeps()), a); err != nil {
		return err
	}
	_ = r.DeleteWork(ctx, p, starts)
	return nil
}

// Answer reads an answer.
func (r *Records) Answer(ctx context.Context, p Piece, k Kept) (Answer, error) {
	var a Answer
	err := r.read(ctx, answerKey(p, k), &a, &a.Version)
	return a, err
}

// SaveCollected notes when an answer was first collected.
func (r *Records) SaveCollected(ctx context.Context, p Piece, at time.Time) error {
	return r.write(ctx, collectedKey(p, at), struct{}{})
}

// WorkKeys are the objects of a piece of work: itself, and the notes of its
// starts.
func WorkKeys(p Piece, starts int) []string {
	keys := []string{workKey(p)}
	for n := range starts {
		keys = append(keys, startKey(p, n+1))
	}
	return keys
}

// AnswerKeys are the objects of an answer, in the order to delete them in: the
// work it came from, which may have been left behind and would be asked again
// without it, itself, and the note that it was collected.
func AnswerKeys(p Piece, k Kept) []string {
	keys := []string{workKey(p), answerKey(p, k)}
	if !k.Collected.IsZero() {
		keys = append(keys, collectedKey(p, k.Collected))
	}
	return keys
}

// SlotKey is the note that a task has finished a slot.
func SlotKey(ref Ref, slot time.Time) string { return slotKey(ref, slot) }

// DeleteWork deletes work and the notes of its starts.
func (r *Records) DeleteWork(ctx context.Context, p Piece, starts int) error {
	_, err := r.Delete(ctx, WorkKeys(p, starts)...)
	return err
}

// DeleteAnswer deletes an answer, and what AnswerKeys has beside it.
func (r *Records) DeleteAnswer(ctx context.Context, p Piece, k Kept) error {
	_, err := r.Delete(ctx, AnswerKeys(p, k)...)
	return err
}

// SaveFinished notes that a task has finished a slot, and forgets the one
// before.
func (r *Records) SaveFinished(ctx context.Context, ref Ref, slot, before time.Time) error {
	if err := r.write(ctx, slotKey(ref, slot), struct{}{}); err != nil {
		return err
	}
	if !before.IsZero() {
		_ = r.o.Delete(ctx, slotKey(ref, before)) // Load finds it
	}
	return nil
}

// SaveHold notes a hold that must outlive a restart.
func (r *Records) SaveHold(ctx context.Context, reason string, since time.Time) error {
	return r.write(ctx, holdKey(reason, since), struct{}{})
}

// SaveOpened notes that a window is about to open. Who closes it deletes the
// note if it ended well, so one that is found tells of a window that did not.
func (r *Records) SaveOpened(ctx context.Context, o Opened) error {
	return r.write(ctx, OpenedKey(o), struct{}{})
}

// OpenedKey is that note.
func OpenedKey(o Opened) string {
	return Prefix + "opened/" + Operator + "/" + o.Model + "/" + stamp(o.At)
}

// Held lists every hold, and every note of a window. It asks storage because
// the memory of a gateway may lack one: a write whose answer was lost.
func (r *Records) Held(ctx context.Context) ([]string, error) {
	holds, err := r.o.List(ctx, Prefix+"holds/")
	if err != nil {
		return nil, err
	}
	opened, err := r.o.List(ctx, Prefix+"opened/")
	return append(holds, opened...), err
}

// Delete deletes these objects, in this order. If it fails, left is what may
// still be there.
func (r *Records) Delete(ctx context.Context, keys ...string) (left []string, err error) {
	for i, key := range keys {
		if err := r.o.Delete(ctx, key); err != nil {
			return keys[i:], err
		}
	}
	return nil, nil
}

// Probe asks storage for something that is not there, to learn whether it
// answers.
func (r *Records) Probe(ctx context.Context) error {
	if _, err := r.o.Get(ctx, Prefix+"probe"); !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}

func (r *Records) write(ctx context.Context, key string, v any) error {
	// Without the escapes json.Marshal makes for HTML: a prompt may be code,
	// and would grow to six times its size.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return errors.New("store: a record cannot be encoded")
	}
	return r.o.Put(ctx, key, buf.Bytes())
}

// read reads one record. ver is its Version, once it is read.
func (r *Records) read(ctx context.Context, key string, v any, ver *int) error {
	data, err := r.o.Get(ctx, key)
	if err != nil {
		return err
	}
	// What the decoder says can quote the record.
	if json.Unmarshal(data, v) != nil || *ver != version {
		return ErrDamaged
	}
	return nil
}

func taskKey(ref Ref) string { return Prefix + "tasks/" + ref.path() }
func workKey(p Piece) string { return Prefix + "work/" + p.path() + "/" + p.ID }
func startKey(p Piece, n int) string {
	return Prefix + "starts/" + p.path() + "/" + p.ID + "/" + strconv.Itoa(n)
}
func slotKey(ref Ref, slot time.Time) string {
	return Prefix + "slots/" + ref.path() + "/" + stamp(slot)
}

// failedMark ends the name of an answer that says there is none.
const failedMark = "-failed"

func answerKey(p Piece, k Kept) string {
	key := Prefix + "answers/" + p.path() + "/" + p.ID + "/" + stamp(k.At)
	if k.Failed {
		key += failedMark
	}
	return key
}
func collectedKey(p Piece, at time.Time) string {
	return Prefix + "collected/" + p.path() + "/" + p.ID + "/" + stamp(at)
}
func holdKey(reason string, since time.Time) string {
	return Prefix + "holds/" + Operator + "/" + reason + "/" + stamp(since)
}

// split takes a key apart: its kind, the task it is about, and what follows.
// A key of no form this version writes has no kind.
func split(key string) (kind string, ref Ref, rest []string) {
	kind, path, _ := strings.Cut(strings.TrimPrefix(key, Prefix), "/")
	switch kind {
	case "tasks", "work", "starts", "slots", "answers", "collected", "holds", "opened":
	default:
		// A newer gateway's. What this one does not know it does not delete.
		return "", Ref{}, nil
	}
	parts := strings.Split(path, "/")
	switch {
	case parts[0] == Operator && len(parts) >= 2:
		return kind, Ref{Operator, parts[1]}, parts[2:]
	case parts[0] == "app" && len(parts) >= 4:
		return kind, Ref{AppOwner(parts[1], parts[2]), parts[3]}, parts[4:]
	}
	return "", Ref{}, nil
}

// stampWidth holds every time until the year 2527 in milliseconds.
const stampWidth = 11

// stamp writes a time as part of a name, so that names sort by it.
func stamp(t time.Time) string { return fmt.Sprintf("%0*x", stampWidth, t.UnixMilli()) }

func unstamp(s string) (time.Time, bool) {
	ms, err := strconv.ParseInt(s, 16, 64)
	if err != nil || len(s) != stampWidth || ms < 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(ms).UTC(), true
}

// NewID names a piece of submitted work: when it came, how many seconds a
// model of speed 1 is estimated to need for it, and a random part, so that no
// two are the same. To the application it means nothing.
func NewID(at time.Time, takes time.Duration) string {
	var unique [8]byte
	_, _ = rand.Read(unique[:]) // it never fails
	return fmt.Sprintf("%s-%x-%s", stamp(at), int64(takes/time.Second), hex.EncodeToString(unique[:]))
}

// ParseID reads the two figures back.
func ParseID(id string) (at time.Time, takes time.Duration, ok bool) {
	parts := strings.Split(id, "-")
	if len(parts) != 3 {
		return time.Time{}, 0, false
	}
	at, ok = unstamp(parts[0])
	seconds, err := strconv.ParseInt(parts[1], 16, 32)
	return at, time.Duration(seconds) * time.Second, ok && err == nil && seconds >= 0
}

// SlotID names the work an operator's task has at a slot. It has no object of
// its own.
func SlotID(slot time.Time) string { return stamp(slot) }

// SlotOf reads the slot back.
func SlotOf(id string) (time.Time, bool) { return unstamp(id) }
