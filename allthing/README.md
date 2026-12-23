# AllThing

> Sovereign intelligence — open models the instance runs itself, on GPUs that exist only while there is work; public models only by permission.

AllThing turns a question into an answer that the operator's policy admits. It owns the semantics of asking: who may answer, where the content may be, how much thought the work needs, and when it runs. It owns nothing about the machines that answer ([Planck](../planck/README.md), Kubernetes), the bytes that leave ([FatLine](../fatline/README.md)) or the money that stops them ([TechnoCore](../technocore/README.md)). Applications reach it through the [SDK](../sdk/go/README.md), and the operator through `farcast`. A `Chat` or a task that says nothing about privacy is answered inside the instance or not at all.

This is the specification. The reasons and the prices are in [ADR 0012](../docs/adr/0012-allthing-private-inference-first.md) and [ADR 0025](../docs/adr/0025-allthing-depths-and-scheduled-windows.md), which changes it. Where this text and the ADRs differ on a detail of the contract, this one is newer: it was rewritten as one text in phase 6.0.

> **Status, 2026-12-23.** **Phases 6.0 and 6.1 are built, offline: the contract, and a gateway that refuses.** 6.1 adds the kernel's half, the planner, the store with an identity of its own, the gateway, and `farcast ai deploy`, `status`, `task`, `hold` and `release`. **There is no model yet.** The catalog is empty, so on every instance every depth is `absent`, every `Chat` is `refused` and no task can be added. The code that opens a window is there and is tested against a simulated cluster; the deployed gateway has no model to use it on, no permission to start one, and no route to one. Nothing of 6.1 has run in a cluster. `farcast run` gives no application AI before 6.3, so `farcast.AI()` returns `ErrNotImplemented`.
>
> Built is only what is marked built here, and what the [roadmap](#roadmap) names for 6.0 and 6.1. The rest is a plan, whether or not its phase stands beside it, and its types may change. The contract with applications is frozen.
>
> Every price is a published rate read on 2026-12-22 or before, and no invoice has confirmed one. Every item marked *[to confirm live]* is a question for a Phase 6 runbook. What the design itself leaves open is listed in ADR 0025, [*Left open*](../docs/adr/0025-allthing-depths-and-scheduled-windows.md#left-open).

---

## What AllThing is, and is not

**It is** a router with a policy and a clock. It holds the models the operator deployed or permitted, split by whether content stays inside the instance. It decides for each request which of them may answer. It gathers work that can wait, starts a GPU for it, and lets the GPU go. It never widens what a request permitted.

**It is not:**
- **a provider shim.** An application names no provider, no model and no price, and holds no key;
- **a compute manager.** It scales its own inference Deployments and touches nothing else in Kubernetes;
- **a budget.** It takes part in the instance's one cost limit and adds no second one;
- **a way around FatLine.** Content that leaves the instance leaves through the same boundary as everything else, under AllThing's name.

**It is honest about what private means.** Prompts and answers are in plain text in memory on the provider's hardware, and are protected by the provider not looking. [What the cloud still sees](#what-the-cloud-still-sees) says the rest.

## Words

| Word | Meaning |
|---|---|
| **depth** | how much thought the work needs: `casual`, `focused` or `deep`, in that order. It describes the work, not the model |
| **task** | something an application or the operator has declared: a name, a depth, a schedule, and whether its content may leave |
| **work** | one request handed to a task, waiting for its next slot |
| **slot** | the moment a schedule makes a task's waiting work due |
| **slack** (`within`) | how long after its slot the work may still start |
| **window** | the time one model is up on one GPU, answering the work of one or more tasks |
| **owner** | whose work it is: `app/<namespace>/<name>`, or `operator` |

---

## What an application sees

There are two ways to ask.

**`Chat` asks for an answer now.** It never starts a GPU. It is answered from an open window or an always-on model of the stated depth or deeper, or by a public model when the request, the manifest and the operator all allow it. Otherwise it says at once why not. On most instances, most of the time, that is `ErrAIAsleep`.

**A task is for work that can wait,** which is most work, and the reason AllThing is affordable. The application submits it whenever it likes and collects the answer later:

```go
tasks := farcast.AITasksOf(farcast.AI())

id, err := tasks.Submit(ctx, farcast.WorkRequest{
	Task:     "triage", // declared in the manifest, which also says how deep and how often
	Messages: []farcast.Message{{Role: farcast.RoleUser, Content: mail}},
})
// store id; later, perhaps after a restart:
res, err := tasks.Result(ctx, id)
if errors.Is(err, farcast.ErrAIPending) {
	wait, known := farcast.AIRetryAfter(err)
	// ask again then
}
```

Nothing calls the application back: applications cannot be called yet ([ADR 0022](../docs/adr/0022-app-to-app-through-fatline.md) is not built).

### The surface

The whole of it, with its documentation, is [`sdk/go/ai.go`](../sdk/go/ai.go). In short:

```go
type ChatRequest struct {
	Privacy  Privacy   // Private (the zero value) | ExternalAllowed
	Depth    Depth     // Casual | Focused | Deep; required
	Messages []Message // the whole conversation; AllThing keeps none of it
}

type ChatResponse struct {
	Content string
	Served  Privacy // where the content went, whoever answered; never empty
	Depth   Depth   // the depth that answered: the one asked for, or deeper
	Usage   Usage   // a count, not a cost
}

type AIAPI interface { // frozen: applications fake it in their tests
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)
	ChatStream(ctx context.Context, req ChatRequest) (Stream, error)
}

type AITasksAPI interface { // optional: AITasksOf(ai)
	AIAPI
	Submit(ctx context.Context, req WorkRequest) (WorkID, error)
	Result(ctx context.Context, id WorkID) (WorkResult, error) // ChatResponse + AnsweredAt
	Cancel(ctx context.Context, id WorkID) error
}

type AIStatusAPI interface { // optional: AIStatusOf(ctx, ai)
	AIAPI
	Status(ctx context.Context) (AIStatus, error)
}
```

- **Two methods are frozen, and the rest is optional.** An application's two-method fake keeps compiling whatever is added. `AITasksOf` and `AIStatusOf` answer `ErrNotImplemented` for one.
- **Requests and answers are structs,** so a field can be added. None will be for a model, a provider or a price.
- **The conversation belongs to the application.** It sends all of it each time.
- **A stream can say where its content went** once it is complete: `StreamSummaryOf(stream)`.
- **An answer is whole or it is an error.** `Chat` never returns part of one, and `Recv` returns `io.EOF` only after the gateway said the answer is complete. An answer cut off by a length limit is an error too.
- **`Served` tells the truth about the content, not about the author.** If a public model was asked first and failed, and a private one then answered, `Served` still says that the content left.

### Errors

| Error | What an application does |
|---|---|
| `ErrAIAsleep` | submits the work to a task. `AIRetryAfter` gives the time until its own next window, if it has one |
| `ErrAIStarting` | asks again in a while. A window is starting now, and the request did not cause it |
| `ErrAIPending` | asks for the result later |
| `ErrAIHeld` | waits or tells its user; it may still submit work, unless storage is sealed. Time or the operator clears it. For the private models `AIStatusOf` says why: the cost limit, sealed storage, a model that will not run, or the operator. It is also the answer when the application has used up what it may ask of a public model |
| `ErrAIRefused` | gives up: nothing here may answer this. It does **not** ask again with `ExternalAllowed` |
| `ErrAIFailed` | stops: there will be no answer. The model could not or would not finish it, or the work can no longer run. The same again will most likely fail again |
| `ErrAIGone` | stops waiting. The work was cancelled, its answer was collected more than an hour ago or has expired, or it was never this application's |
| `ErrAIBadRequest` | is fixed by its author: the request is malformed and always will be |
| `ErrAIUnavailable` | asks again later. AllThing did not answer, has no room now, or the answer broke off. A task that already has 1000 pieces waiting has no room for another. It says nothing about submitted work |
| `ErrStorageSealed` | waits: nothing was accepted or read. Work and answers rest in storage |
| `ErrTooLarge` | shortens the request, or asks for less |
| `ErrPermission` | is fixed in its manifest: no such task is declared |

Work may run twice, if a GPU was taken back or the gateway restarted before the answer was written. It still gets one result.

### Asking for the state

`AIStatusOf` says, for each depth, what a private `Chat` would get now (`ready`, `starting`, `asleep`, `held` with a reason, or `absent`), and whether a public model may answer this application. It names no model, no provider and no price. An application never needs it: every call reports its own state.

### How an application is known

By its certificate and by nothing else. `farcast run` is to issue each application that has AI a leaf naming it `farcast://<instance>/app/<namespace>/<name>` (6.3), as it does for storage ([ADR 0018](../docs/adr/0018-thin-device-storage.md) decision 1). The gateway takes the owner of all work from it. No header states a name. An application therefore sees only its own work, cannot use another's tasks, and cannot borrow another's permission to send content out.

The platform sets five variables, for the applications that are given AI and no others: `FARCAST_AI_ENDPOINT`, `FARCAST_AI_SERVER_NAME` and `FARCAST_AI_CA` in the ConfigMap, `FARCAST_AI_CLIENT_CERT` and `FARCAST_AI_CLIENT_KEY` in the Secret. With them comes one egress rule, to AllThing's data port. An application without AI has neither.

### On the wire

[`docs/wire.md`](docs/wire.md) is the normative contract, for every SDK in every language: the routes, headers, codes, bodies and events, and [whole exchanges](docs/wire-fixtures.json) that both ends are tested against. It is frozen: codes and fields may be added, and nothing may be renamed or reused. Four rules matter most:

- **what a request may do is in headers, and what it says is in the body,** so a request can be refused before a word of it is read. A FarCast header or a body field that the gateway does not know is refused, and never ignored;
- **the code decides, not the HTTP status,** and a code nobody knows is `ErrAIUnavailable`;
- **a stream that ends without `done` is a failure,** never a short answer;
- **a client ignores what it does not know in an answer,** so that a later gateway can say more.

---

## Declaring a task

In the manifest, from 6.3, reviewed at `farcast run`:

```yaml
    ai:
      external:
        reason: "Newsletter summaries may use the public model"
      tasks:
        - name: triage        # a DNS label, unique in the application
          depth: casual       # casual | focused | deep
          every: 6h           # <n>h | day | week | month | always; counted from midnight, Monday, the 1st
          within: 3h          # default: 1h with `at`, else half the period, at most 12h
        - name: newsletters
          depth: casual
          every: day
          at: "07:00"         # optional, with day, week or month
          external: true      # default false; needs ai.external.reason
```

Hours are counted from midnight, so `<n>` divides 24: 1, 2, 3, 4, 6, 8 or 12. The slack is at least 15 minutes, less than which no machine could keep, and at most the period (28 days for a month). Each task keeps the time zone it was added with, and a slot falls at that zone's time of day through the change of the clocks.

A task that is not declared is refused, so an application cannot spend on a GPU through a task the operator has not seen. The manifest never names a model, a GPU or a resource.

The operator's own tasks (a morning brief, a weekly review) are added with `farcast ai task add <instance> <name>`, which asks for a depth and a rhythm from lists, and then for the prompt. There may be 50 of them.

**Both show what the task adds to the month and what the whole schedule then costs.** `farcast ai task add` shows it and asks; in `run`'s plan, from 6.3, it is a fact that `--confirm` binds, and so is the ceiling. The figure rests on that ceiling: how many minutes of model time the task may use in one slot, five by default. The operator sets it when accepting the task, and the manifest cannot. For a public model it is a number of tokens. An application that may use the public model in `Chat` gets a ceiling as well, in tokens a day.

A task is refused if its depth has no model, if the month would no longer fit the limit, or if it is `always`, which no version can do yet. The refusal names what would fit: less often, more slack, a lower ceiling, a shallower depth.

---

## Private and external

**Content leaves only if four things are true:** the request or the task says it may, the application's manifest gives a reason, the operator reviewed that reason, and the operator enabled a public model. Every absence is a no. The operator's own requests need no manifest, and are held to the rest.

From 6.3 the permission of submitted work is recorded when it is submitted, and fixed. Making a task external later does not release work that is already waiting, and **work with no permission recorded is private**. Until then none is recorded, and all of it is private.

**Private work never falls back to a public model.** When it cannot run, it is held. Work that may go out can still be answered inside, and the operator chooses for each depth which comes first.

| The request | A private model serves the depth | A public model is permitted for this owner and depth | May be answered by |
|---|---|---|---|
| private, or says nothing | yes | either | the private model only |
| private, or says nothing | no | either | nobody: `refused` |
| external | yes | yes | both, in the operator's order for that depth |
| external | yes | no | the private model only |
| external | no | yes | the public model |
| external | no | no | nobody: `refused` |

"Serves the depth" means at that depth or deeper, for private and public models alike.

**Seven layers hold this,** each with a named test in the phase that builds it. While no public model is enabled, layers 4 and 5 each keep everything inside on their own. Once one is enabled those two are open, and layers 1 to 3 together keep private work in. Layer 7 stops nothing; it notices.

1. The SDK's zero value is private, and it states the privacy on every `Chat`. Work has its task's. *(Built.)*
2. The gateway reads silence as private and refuses every word but the two. Nothing near `external` is ever read as `external`. *(Built.)*
3. `policy.Candidates` never returns an external backend for a private request, whatever the operator configured. The router splits the backends when it is built, and the private path is a function of its own. *(Built.)* That it cannot import an external adapter is a test owed with the first one. *(6.3.)*
4. An external adapter exists in memory only if the gateway was started with `--external`. *(6.3. Until then there is neither.)*
5. The public model's host is in no FatLine policy until the operator enables it, and then only in AllThing's own. *(6.3.)*
6. NetworkPolicies: the gateway reaches DNS, the keyholder, and private addresses on port 443. The last is for the API server, whose address is not known when the policy is rendered, so it is wider than the one thing it is for; that the API server answers under it is *[to confirm live]*. *(Built.)* It is to reach the inference Pods from 6.2, and FatLine and the node's metadata server from 6.3, only while a public model is enabled. The inference Pod reaches nothing. *(6.2.)*
7. Each decision is one event, which Shrike compares with FatLine's own log. An answer from outside on an instance that enabled no public model is critical. *(6.3.)*

---

## Architecture

```
allthing/
├── README.md                  — this specification
├── docs/
│   ├── wire.md                — the normative wire contract                              built
│   └── wire-fixtures.json     — whole exchanges, for both ends and every SDK             built
├── backend/                   — the words; Backend: somewhere a request can be answered      built
├── gateway/                   — reading a request, and the three listeners                   built
├── control/                   — the documents between the gateway and `farcast`              built
├── policy/                    — Candidates: who may answer; pure                             built
├── router/                    — split when built; tries the candidates in order              built
├── schedule/                  — rhythms; Plan: waiting work → windows; Predict: the month    built
├── runtime/                   — opens and closes windows: the checks, the scale, the money   built
├── store/                     — tasks, work and answers, in DataSphere                       built
├── catalog/                   — which model serves which depth (built, and empty)
├── internal/backends/fake/    — a model for tests                                            built
├── internal/memstore/         — storage for tests: sealed, broken or damaged on demand       built
├── deploy/                    — Render(Config) → the gateway's objects (built); the models'
├── cmd/allthing/              — one binary: serve (built), fetch, verify
├── internal/backends/openaicompat/ — the OpenAI dialect: the private runtime, and Gemini     6.2
└── backendtest/               — what every adapter must pass                                 6.2
```

Work that waits:

```
 app ── Submit ──► allthing :8443 ──► store (DataSphere, system/allthing)
                                          │   … until its slot …
                        schedule.Plan ◄───┘
                             │ a window: which model, when, whose work
                        runtime: kernel status? money? storage? free? ──no──► held, with a reason
                             │ yes: scale 0 → 1
                        allthing-inference (vLLM, one GPU) ──► answers, each stored as it finishes
                             │ done, or the window's end: scale → 0
 app ── Result ──► allthing ◄── store
```

Deployments, all in `farcast-system`: `allthing`, the gateway (tier `system`, one replica), and one inference Deployment for each model and capacity (tier `elective`, zero or one replica, one window up at a time). A release `farcast` carries the gateway's image, as it carries FarCast's others ([ADR 0023](../docs/adr/0023-one-download-farcast.md)); the inference image is a third party's, pinned by digest.

### Backends

```go
package backend

// Backend answers one request incrementally. There is no second method for a
// complete answer to keep in step: that is a fold over Chat.
type Backend interface {
	Name() string     // for the operator; never crosses to an application
	Privacy() Privacy // fixed when it is built
	Depth() Depth     // the deepest depth the operator mapped to it
	Chat(ctx context.Context, req Request, emit func(Chunk) error) error
}

type Request struct {
	Owner     string // from the caller's certificate; also the cache's salt
	Messages  []Message
	MaxTokens int
}

type Chunk struct {
	Content string
	Done    bool
	Usage   Usage // with Done
}
```

Adapters are `net/http` and a hand-written event reader. No provider SDK enters the module. The OpenAI dialect serves both the private runtime and Gemini's endpoint, so privacy is a property of the backend and not of the dialect. The adapters are compiled in, and a rendered flag chooses between them.

### Policy and router

```go
package policy

// Policy is the operator's.
type Policy struct {
	// First is where work that may leave goes first, for each depth. A depth
	// that is not here stays inside if it can.
	First map[backend.Depth]backend.Privacy
	// External holds the owners whose manifest declared ai.external and whose
	// reason the operator accepted.
	External map[string]bool
}

// Candidates returns the backends that may answer, in order. It is pure and
// total. For a private request it never returns an external backend, and it
// never returns one of a shallower depth. Empty means refuse.
func Candidates(privacy backend.Privacy, depth backend.Depth, owner string, p Policy,
	private, external []backend.Backend) []backend.Backend
```

`router.New` refuses a backend in the wrong half. The router tries the candidates in order and stops at the first that answers. Work that may leave goes on to the next candidate in the operator's order. **A private request has no candidate outside,** so its failure is never tried there. From 6.3 every decision emits one event before the answer starts.

---

## From waiting work to a window

### The planner

```go
package schedule

// Due is a task's waiting work at one slot.
type Due struct {
	Owner, Task string
	Slot        time.Time
	Deadline    time.Time     // Slot and the task's slack: the latest start
	Depth       backend.Depth
	Items       []Item        // the oldest first; each with the time it is estimated to take
	Ceiling     time.Duration // the most model time the task may still use in this slot
	Newest      bool          // a repeating prompt: an older slot that still waits is dropped
}

type Window struct {
	Open   time.Time
	Model  string        // a catalog entry
	Runs   []Run         // whose work, in the order it is done
	Work   time.Duration // the model time it plans
	Bound  time.Duration // when it closes at the latest, counted from Open
	USD    float64       // what the kernel will count for it, if the work takes as long as estimated
	MostUSD float64      // and if every task in it uses its budget
	Late   bool          // some of its work starts after its deadline
	// …
}

// Plan is pure: the same input gives the same windows, in whatever order it
// comes. It never puts a Due in a window shallower than its Depth.
func Plan(now time.Time, due []Due, c catalog.Catalog, m Measured) []Window

// Predict plans the three whole months after now with every task at its
// ceiling, and averages them: what a set of tasks costs.
func Predict(now time.Time, tasks []Task, c catalog.Catalog, m Measured) Forecast
```

Times are estimated for a model of speed 1, and each model has a measured factor. Until 6.2 has measured any, every figure is an assumption that errs towards long and dear: 8 minutes to start, 6 of them billed, 25 tokens a second.

1. Take the due work with the earliest deadline. The window opens at that deadline, less the measured start-up time.
2. Everything whose slot has come by then joins, if it needs the same GPU class or a smaller one.
3. The model is the one for the deepest of them, unless answering the first work with it would cost more than a window of its own. Then the deeper work waits for its own.
4. Shallower work rides along only if that costs less than its own window, or if its deadline would pass first. It boards after the work the model is up for, so a deeper window always does some of its own.
5. A task gets at most its ceiling in one slot, counted at the speed of the slowest model that may answer it on its GPU. What is left waits for its next slot, and `ai status` says how many slots the task is behind.
6. Work is taken item by item, oldest first. What does not fit the longest window, less the start-up and any wait for a machine, keeps its deadline and opens the next one. An item whose own estimate exceeds the longest window or the task's ceiling is refused at `Submit` with `too-large`.
7. If a window would still be open when the next one must open, it opens earlier by the overlap, but not before its work's slot. If that is not enough, the later one starts late, and `ai status` says so.
8. With Spot (6.4), a window opens earlier than rule 1 says, by up to an hour but at most half the slack. If no machine has come by rule 1's moment, the on-demand Deployment opens instead, after the money check. That is not a failure to hold for.

A slot with no work waiting opens nothing. An operator task that carries its own prompt always has work, for its newest slot only. An always-on model is not planned: work of its depth or shallower goes to it at its slot.

### Before a window opens

All four checks, in this order. Any failure starts nothing and leaves a reason.

| Check | If it fails |
|---|---|
| `technocore-status` is fresh, complete and written since the last window closed, the kernel enforces the limit, and the level is below `reached` | held, `cost`. A status that is missing, unreadable, of another version, more than four of the kernel's ticks old or from the future opens nothing: what cannot see the meter does not spend. Nor does a kernel that was told to stop nothing, because a GPU needs its stop. A level nobody knows is read as `reached` |
| the most the window may cost, with every task in it using its budget ≤ limit × 0.95 − spent − the cluster fee for the hours gone, where `spent` does not hold it − what everything else that runs, and that fee, will cost in the hours left. From 6.2 also − the weights' disk, and from 6.3 − accepted public work still to come | held, `cost`; `ai status` says how much is missing |
| storage is unsealed and the inputs have been read, up to a fixed size and for at most half a minute; the rest are read as the window runs | held, `storage`. One input that cannot be read is `failed` and does not hold the others |
| no other window is open | it waits |

A window the operator opens with `farcast chat` skips the third check. While storage is sealed it takes no waiting work, and the conversation is not saved.

The kernel publishes both figures in `technocore-status`, as `uncounted_usd` and `standing_usd_per_hour`, because only it knows them. A confirmed bill, and the calibration taken from it, have already put part of the fee into `spent`, and they say how far its prices are off for what is still to come. From 6.3 the same money check is made before each public call.

When the cause clears, the newest slot runs once, with the work that waited, oldest first and up to the task's ceiling. Older slots are not repeated.

### Closing a window

A window ends whatever goes wrong. Three things end it, and the last is outside the gateway:

- the gateway closes it when its work is done or its bound is reached, and sets the Deployment to zero. The bound is the model's start deadline and then the time its tasks may use, their budgets, and never more than the longest window;
- on start, the gateway sets to zero any inference Deployment that no open window and no accepted always-on model accounts for;
- **TechnoCore stops an inference Deployment that has stood above zero for longer than the longest window the operator accepted.** The bound is an annotation that `farcast` renders and the gateway cannot change: two hours by default, two hours if it is missing, and `none` only on a Deployment the operator accepted as always-on.

Each answer is written as it finishes. If a GPU is taken back, the gateway sets the Deployment to zero and closes the window; the unfinished work goes back to the planner, and its next window passes the checks again. Work that was started three times without an answer is marked `failed`.

**A window that failed is not tried again at once.** It failed if the model did not start in time, stopped answering, was put down by something else, or broke off twice in a row or without giving any answer. The models then rest for an hour, because each try costs a start. After two failed windows in a row they are held, `runtime`, until the operator says `farcast ai release`; only a window that gave a good answer starts the count again. A window that was open when the gateway stopped counts as one that failed, so a gateway that a model takes down with it does not try for ever.

If storage seals during a window, no further work starts and the window closes, unless the operator's chat holds it open; the conversation is then no longer saved. Finished answers wait in the gateway's memory until storage is unsealed. If the gateway restarts first, they are lost and that work runs again.

One piece of work is done at a time. A conversation joins a window that is open. Once the work is done it keeps the window open for at most a minute. Until then it shares the model with the work, so the work can take longer, up to its ceiling and the window's bound, and may have to wait for its next slot.

### What is kept, and where

Everything is in DataSphere, under `system/allthing/`, in a scope of its own that is named `system-allthing`. The gateway reaches it as `farcast://<instance>/system/allthing`. Only that identity and the operator's may; the keyholder refuses a device's certificate there, and an application's.

| Object | Written | Deleted |
|---|---|---|
| `tasks/<owner>/<task>` | at `ai task add`, and from 6.3 at `farcast run` | with the application or the task |
| `work/<owner>/<task>/<id>` | at `Submit`. From 6.3 with its permission | when it is answered, cancelled or failed. Work whose task is removed fails |
| `starts/<owner>/<task>/<id>/<n>` | before each start of the work | with the work |
| `slots/<owner>/<task>/<slot>` | when a slot's work is finished | when a later slot of the task is finished, or with the task |
| `answers/<owner>/<task>/<id>/<when>` | as each answer finishes, or when the work is marked failed; then the name ends in `-failed` | an hour after it is first collected, or after 7 days. The newest answer of an operator's task stays until the next one |
| `collected/<owner>/<task>/<id>/<when>` | when an application first collects the answer | with the answer |
| `holds/operator/<reason>/<when>` | when the operator holds the windows | at `farcast ai release` |
| `opened/operator/<model>/<when>` | before a window opens | when it has ended. Of one that failed or broke off, after the next good window or at `farcast ai release` |
| `sessions/operator/<session>/<turn>` (6.2) | after each turn | by the operator |

Everything the gateway has to know when it starts is in the names, so it lists them once and opens only the tasks. An operator's prompt has no `work` object: its work is its slot.

A task keeps at most 1000 pieces of waiting work, and the next is `unavailable` until some are answered or cancelled. An answer is at most 2 MiB; a longer one is `too-large`.

The owner in the path separates applications by a check in the gateway, **not by a different key**. Inside a window all the work passes through one model process, so the gateway gives each owner its own cache salt, and timing does not show what another asked. A compromised runtime could still put one application's text into another's answer.

A **session** is text, and only the operator's chat has one in the first version. It keeps the privacy it began with: a private session is never sent to a public model. The model reads the text again each time. Its working memory is never saved, because the only places to save it are ones the provider can read.

---

## The gateway

`allthing serve` has three listeners, each for a different audience. It has the keyholder's shape and does not import it.

| Listener | Routes | Who |
|---|---|---|
| data `:8443`, mutual TLS as `<instance>.allthing.farcast` | `POST /v1/chat`, `POST /v1/tasks/<task>/work`, `GET` and `DELETE /v1/work/<id>`, `GET /v1/status`: [`docs/wire.md`](docs/wire.md) | an application's leaf |
| control `:9443`, mutual TLS | the full state (models, windows, money, holds), the tasks and what one would cost, their answers, and the hold: [`control/control.go`](control/control.go). From 6.2 the chat route | `farcast://<instance>/operator`, through FatLine's tunnel; later `farcast://<instance>/system/<name>` |
| health `:8444`, plain HTTP | `GET /livez`, `GET /readyz` | the kubelet. No application has a route to it, and it says nothing about AllThing's state |

The gateway checks each certificate's name itself and does not rely on FatLine for it. It is ready as soon as it can classify a request, whatever the runtime is doing, so a sleeping model is an honest answer and never a failed connection.

A refusal carries fixed words. Neither a prompt nor a provider's own error text is ever in one.

**No single caller can take the gateway for itself.** Each may hold 32 connections. Calls that carry content are bounded, at once and for each owner (8 and 4, and 16 and 8 for conversations); an application's body has to arrive in ten seconds, and a listener has to keep reading. Two callers together can fill the places there are. Whoever finds no room is told `unavailable`, which means later. It reads none of the content of a call it refuses for its certificate, its headers or a sleeping model.

The process keeps the keyholder's precautions: TLS material from a Secret as environment, no core dumps, `GOTRACEBACK` checked, JSON logs that are given no content, which tests check with a marked prompt, no `pprof` or `expvar` in the import graph, and a handler of its own on every server.

---

## The private runtime

### What it has to be

A server that speaks the OpenAI dialect on `:8000`, with `GET /health` and `POST /v1/chat/completions`, started from one container image, reading weights from a directory, on one accelerator of a named class. Nothing in `policy`, `router`, `schedule`, `gateway`, the SDK or the wire contract knows what a GPU, a node or vLLM is. The cloud's facts live in two places: the placement block of the inference template, filled from Planck, and the accelerator rows of `technocore/pricing`.

```go
// planck/accelerator.go: an optional capability of a provider.
type AcceleratorClass struct {
	Name      string            // FarCast's name, e.g. "nvidia-l4"
	MemoryGiB int               // 24 for an L4
	Selector  map[string]string // GKE: {"cloud.google.com/gke-accelerator": "nvidia-l4"}
	Resource  string            // "nvidia.com/gpu"
	HourlyUSD float64           // the smallest machine that fits one, all-in; dated by AsOf
	AsOf      string
}
```

### Its phases

| Phase | Meaning | A private `Chat` at this depth gets |
|---|---|---|
| `absent` | no model is mapped to this depth or a deeper one | `refused` |
| `unfetched`, `fetching` | mapped, but the disk holds no verified weights yet | `held`, `runtime` |
| `asleep` | at zero by our own choice | `asleep` |
| `starting` | scaled up for a window, not serving yet | `starting` |
| `ready` | a window is open, or the model is always on | an answer |
| `closing` | the window is over; answers in flight finish | `asleep` |
| `held` | a check failed, the runtime failed, or the operator said so | `held`, with the reason |

In 6.2 the runtime scales with the few calls of `technocore/kube` it needs, and clamps replicas to 0 or 1 in code, because a Role cannot bound a count. A start has a deadline: 20 minutes until five starts have been measured.

### The workload

From 6.2 `deploy.Render` emits these beside the gateway's objects, all in `farcast-system`, with FarCast's labels on workload and Pod template both, because the kernel meters Pods.

| Object | Shape |
|---|---|
| Deployment, one per model and capacity | rendered at zero replicas; `Recreate`; tier `elective`; the longest-window annotation; no ServiceAccount token |
| its init container `verify` | our image, running `allthing verify`: hashes every file on the disk against the catalog, and refuses extra, missing or changed ones. If it fails the model never starts |
| its container `vllm` | an image pinned by digest; the node selector and one GPU from Planck's class; arguments verbatim from the catalog, never `--trust-remote-code`; offline and no-telemetry variables; read-only root with three scratch volumes; no privilege, all capabilities dropped |
| Service | ClusterIP `:8000`, ready when `/health` is |
| Secret | the runtime's server leaf and a random key the gateway presents |
| NetworkPolicy | ingress only from the gateway's Pods; **egress an empty list**, not even DNS |
| PVC | the weights, `ReadWriteOnce`, 1.2 times their size; read-only in the Pod |
| Job `allthing-fetch` | `allthing fetch`: downloads one catalog entry through FatLine, under an allowance that exists only for the fetch; hashes as it streams; renames on success |

**The documented exception.** vLLM is third-party code that runs as root by default. It is on the application side of FarCast's posture line, as Kaniko is in [ADR 0010](../docs/adr/0010-application-image-builds.md). It is the least hardened Pod in `farcast-system`, and the control that makes up for it is the empty egress list: it can talk to one peer.

*[To confirm live]* in 6.2: that Autopilot admits the Pod and what its webhook changes; the runtime's flags on the pinned digest; whether a GPU Pod under a NetworkPolicy starts without reaching the node's metadata server, as GKE's documentation says it must not. If the list has to be opened, the Pod runs as an account with no rights.

### Models

The catalog is reviewed constants: for each entry its name, source hosts, files with sizes and SHA-256, licence, GPU class, runtime image and arguments, start deadline, and the date and reviewer. Only `safetensors`, configuration and tokenizer files are allowed; a pickle is code, and is refused by a test and by the fetch. A redirect off the entry's hosts is refused, not followed. A new model is a new entry in a reviewed commit, fetched beside the old one.

The operator maps each depth to an entry. Two depths may name the same one, and a depth may have none. The candidates of 2026-12-22 are in [ADR 0025](../docs/adr/0025-allthing-depths-and-scheduled-windows.md), decision 3: Gemma 4 12B for casual, Muse Glimmer 1.5 30B for focused once a released vLLM runs it, and **none for deep** at first.

The weights are checked twice, as they arrive and before every start, because the provider can write to the disk. They are not kept in DataSphere: they are public, and sealing them would tie the model to the storage key.

The inference image is pulled by the node from a third party's registry, over egress FatLine does not see. The digest makes that registry an untrusted transport; it does not make it an audited author. A mirror inside the instance becomes necessary with private nodes.

### How long a start takes

Minutes. Reported for an L4 on Autopilot, none of it measured by this project: 1 to 2 minutes for the machine, 30 to 90 seconds for the image (the first pull on new machines took about 4 in one Google test), 1 to 4 for the engine, 10 to 30 seconds for the weights. The walk that ends 6.2 measures five starts, on demand and Spot, and then tests [Pod snapshots](../docs/adr/0025-allthing-depths-and-scheduled-windows.md#the-snapshot-test) by hand. Nothing here ships them.

---

## Public intelligence

From 6.3, and Gemini on Google Cloud first. The operator enables it, for each depth it should serve. [ADR 0025](../docs/adr/0025-allthing-depths-and-scheduled-windows.md) decision 11 has the reasons.

- **There is no API key.** The gateway's Kubernetes identity holds a Google role with two permissions, to ask a model and to read one setting. A project Owner grants it by a paste, to the ServiceAccount's uid. Google does not document this for this endpoint, so 6.3 probes it first.
- **Only Google's EU or US endpoint, with its prompt cache off.** If the gateway finds the cache on, or cannot read the setting, it sends nothing.
- **Google may still keep some prompts.** It says it does not train on them, that it may keep those its abuse checks flag for up to 90 days, and that staff may read those.
- **Three things each prove that nothing can leave:** no `--external` argument, no host in FatLine's policy, no external backend in the gateway's state. The missing Google role is not a fourth: Google refuses a request only after it has received the prompt.
- **Its cost is in the one limit from the first call,** counted by the gateway in tokens at list price.

---

## The operator's surface

| Command | What it does | Asks |
|---|---|---|
| `farcast ai deploy` | the gateway, its identity and its storage scope. Needs FatLine, storage and the kernel. Prints the lines that enrol the keepers again | the standing cost, about $4 a month |
| `farcast ai status` | which model serves each depth, the next windows and whose work they serve, the month's cost, what is held and why | |
| `farcast ai private enable` / `disable` (6.2) | maps depths to models; fetches the weights; renders the inference objects | what it costs while a window is open, and what the limit leaves |
| `farcast ai task add` / `list` / `show` / `remove` | the operator's own tasks. `show` prints the ten newest answers, or fewer if they are long, without deleting them, and says how many older ones are kept | what the task adds to the month |
| `farcast ai hold` / `release` | stops new windows; allows them again, also after a runtime that failed. Both need storage to be unsealed | |
| `farcast ai external enable` / `disable` | a public model for chosen depths; which side goes first (6.3) | that this content leaves the instance, and to whom |
| `farcast ai remove` (6.2) | the gateway, the inference objects and the disk. Whether it also deletes what `system/allthing` holds is open. `farcast release` calls it first | yes |
| `farcast chat` (6.2) | a conversation. When nothing is open it says how long waking takes and what it costs, and asks | before it opens a window |

Every command here that writes to the cluster takes `--plan` and `--confirm`. In 6.1 that is `ai deploy`, the fourteenth of `farcast`'s that do. The instance's record holds what was deployed and from what, and nothing secret.

---

## What the cloud still sees

Overpromising privacy is worse than not promising it.

- **For private work, the text is in plain memory on the provider's hardware:** in the gateway, the inference container and the GPU. It is protected by the provider not looking, as the keyholder's keys are ([ADR 0008](../docs/adr/0008-in-cluster-key-delivery.md)). A snapshot of a machine's memory would expose it. No GPU that Autopilot offers changes this.
- **The provider sees every window:** when, how long, which GPU and which model. Its audit log keeps that for 400 days ([ADR 0019](../docs/adr/0019-what-the-cluster-tells-its-provider.md)). A window says that scheduled work was due, or that the operator woke it. A missing one says there was nothing to do.
- **It sees AllThing's stored objects:** how many, how large, when, and how they are grouped. Names and text are encrypted; the grouping is not hidden, so it can count applications and tasks and follow each one's rhythm.
- **It sees the size and timing of traffic** between the gateway and the model. The content is to be under TLS. If the pinned runtime cannot do that, 6.2 ships that hop in clear text, and this line will say so.
- **It can read the kernel's status and `allthing-usage`:** amounts, counts and applications' names, never prompts.
- **For public work it sees all of the content,** under its own terms. The application is told, in `Served`. What has left is gone.

After the fetch, no model hub and no telemetry service learns anything. **One third party still may:** the registry the inference image comes from can see new machines pull it, and so roughly when windows open. It never sees what is asked. The hub sees one download, from the instance's address.

---

## Cost

Rates for us-central1; [ADR 0025, *What it costs*](../docs/adr/0025-allthing-depths-and-scheduled-windows.md#what-it-costs) has the tables.

| | |
|---|---|
| the gateway | about $4 a month |
| the disk for two models | about $3 a month |
| one L4 while a window is open | $0.81 an hour on demand, $0.47 on Spot, the whole machine included |
| one window a day with five minutes of work | about $8 a month as the gateway and the kernel count it: 8 minutes for the start, 6 for loading, 5 of work. About $5 if the start is billed for 8 minutes in all |
| always on | about $589 a month |

**A $100 limit leaves about $11 a month for GPUs, before any application runs:** the floor is about $77, and 5 % is kept back. That is about 13 hours of GPU, or one short window a day as the gateway counts it; a second is refused as over the limit. Below a limit of roughly $90 next to nothing fits. `farcast ai deploy` warns when the limit does not cover the floor with the 5 %, about $86, and `farcast ai task add` says what the limit leaves.

**The kernel's half** came first, before any GPU can start. TechnoCore has learned:

- to price a GPU Pod by the machine the cloud will bill, from a dated ladder of shapes, with the class read from the node selector. An unknown class is priced as the dearest known one, never at zero;
- to add a fixed charge for each start, for the boot and the removal it cannot see: 8 minutes until they are measured;
- the tier `elective`, stopped before every application;
- to publish `technocore-status` on every tick: the level, what is spent, what the hours to come will add by themselves, and what it stopped;
- and is to learn, in 6.3, to accrue what public calls cost, which the gateway writes to `allthing-usage`. A missing document is a named state, and never zero;
- to stop a window that outlives its bound;
- to report window spending beside its projection and not inside it. An always-on model stays inside.

| Kernel's level | Private | Public |
|---|---|---|
| below `reached` | a window opens if the money check passes | a call is made if the money check passes |
| `reached` | the window closes; none opens | refused |
| stale, missing or unreadable | none opens. One that is open goes on until its work is done or its own end, two hours at most. If the kernel is down, nobody meters it, and most of its cost reaches the ledger only with the next bill | refused |

What protects the applications' money is the check before each window. Stopping GPU work first, at the limit, does not: by then the money is gone.

---

## Security

The privacy guarantee is the [seven layers](#private-and-external) above. The rest:

| Threat | Control |
|---|---|
| the model's Pod sends something out | its empty egress list; telemetry variables only as a belt |
| a poisoned model | reviewed hashes, `safetensors` only, checked twice, never `--trust-remote-code` |
| prompts in logs | nothing gives the log any content, and tests look for a marked prompt in it; the runtime's request log stays off |
| one application reads another's work | the owner comes from the certificate; a check in the gateway, not a separate key |
| cost as an attack | an application's question cannot start a GPU, and its tasks do only at slots the operator accepted; every task has a ceiling the operator set; the money check; the kernel's stop |
| a forged kernel status | could open windows that the money check would have held, for work that was accepted anyway. The kernel stops one only when the limit is really reached, or when it has been up longer than its bound |
| a prompt that gives orders | **AllThing's output never authorises an action,** in FarCast's own tasks above all |
| a compromised gateway | **not defended.** It can read all of AllThing's stored work, and with a public model enabled it has a way out that FatLine cannot tell from permitted use |

**The gateway's Role** has one verb on one object: `get` on `technocore-status`. From 6.2 it is to have `get` on the inference Deployments, `patch` on their scale, and `list` on Pods, which cannot be limited by name; and from 6.3 `get`, `update` and `patch` on `allthing-usage`. `farcast ai deploy` is to create that one empty, because a gateway that may create ConfigMaps could forge the kernel's. It creates and deletes nothing. A test holds the list to exactly this.

---

## When something fails

| Failure | An application sees | What happens |
|---|---|---|
| no GPU in the zone, or no quota | `starting`, then `held` | scaled to zero at the start deadline; the status shows the scheduler's words. The disk ties the Pod to one zone |
| the model's files are wrong | `held` | the model never starts; the status names the file |
| a window failed | `held`: for an hour after the first, and after a second one in a row until `farcast ai release` | the models rest for an hour, and after the second stay down until `farcast ai release` |
| a GPU is taken back mid-window | `pending` | the unfinished work is planned again |
| the limit is reached, or the kernel's status is stale | `held` | no window opens |
| storage is sealed | `sealed` for tasks, and for a `Chat` that may leave when its permission cannot be read. A private `Chat` still works if a model is up | nothing is accepted; windows are held |
| the public model fails | an answer from inside if one is up, else `ErrAIUnavailable` | inward, never outward |
| the gateway is down | `ErrAIUnavailable` | restarted; waiting work is in storage |
| FatLine is down | nothing, for private work | the operator cannot reach `ai` or `chat` |
| no enrolled keeper at night | `sealed` | every task is held until someone unseals |

---

## The binary

One binary in one image: `allthing serve`, the gateway; from 6.2 `allthing fetch`, the Job, and `allthing verify`, the init container. It is not the user's command line; `farcast` is.

---

## Testing

`go test -race`, `go vet` and `golangci-lint`, in `./check.sh`; fakes, not clouds.

**What 6.0 has:** the codes, words and headers of the SDK and the gateway compared in both directions; the document's table compared with both; every chat and submission in the fixtures read by the gateway's parser, the gateway's own answers checked against its types, and every exchange played against the SDK over real mutual TLS; and the translator's output, which names exactly the variables the SDK reads and does not change by a byte for an application without AI.

**What 6.1 adds:**

- *Privacy:* no candidate outside for a private request, over random policies, and one that fails is never tried outside; the gateway's egress rules are exact; no content, task or application name in any log or error, with a canary through whole days of work.
- *Cost:* no window when the level is `reached`, unknown, stale or missing; a start past its deadline ends at zero; a model that something else put down is not brought up again; no machine priced below the smallest that fits.
- *The planner:* months of random schedules, each checked against its rules and against the ADR's prices.
- *The engine:* months on a simulated clock in which storage seals, the cluster loses calls, models crash and the gateway restarts. Every piece of work gets one answer, no model is left up, and none is up twice.
- *The gateway:* the fixtures played from its end over real mutual TLS, callers that stall, vanish or stop reading, and a whole day seen by an application and the operator. `farcast`'s client is tested against the same gateway.

**What each later phase owes,** by name:

- *Privacy:* the private path imports no external adapter; the runtime has no egress rule; no prompt in any event.
- *Cost:* replicas never above one, against a real Deployment.
- *Every backend* passes one suite: one `Done`, an error after the first piece is an error, a cancelled call closes the upstream, no content in an error.
- *Live*, behind a build tag and never in `./check.sh`: a runbook for each phase. The criterion that matters most is a witness outside AllThing: FatLine's own log shows no allowed connection for it during a whole private walk, but for the fetch.

---

## Roadmap

| Phase | Adds | State |
|---|---|---|
| **6.0** | The contract: this text; the SDK's AI surface and client; the wire contract and its fixtures; the gateway's reading of a request; the translator's `FARCAST_AI_*` block and egress rule | built 2026-12-22, offline |
| **6.1** | The kernel's half, over fakes. The gateway that refuses, the planner, the store and its `system/allthing` identity. `farcast ai deploy`, `status`, `task`, `hold`, `release`. No GPU. About $4 a month while deployed | built 2026-12-23, offline; never deployed |
| **6.2** | The catalog, the fetch, the disk, the first window from an operator's task, then `farcast chat`. Ends with the walk that measures starts and speeds and tests snapshots. **The first milestone.** Billable | |
| **6.3** | Applications' tasks: the manifest's `ai` block, the leaves `farcast run` issues. Gemini as the public model, in the one limit from the first call. Shrike compares AllThing's events with FatLine's | |
| **6.4** | Spot as the default; limits for each application; TLS to the runtime, if 6.2 shipped without it | |
| **6.5** | FarCast's own tasks: Shrike's review of traffic, TechnoCore's advice | |
| **Later** | A model for deep; OpenAI and Anthropic; a second cloud | |

Put off until something asks for it: a mirror of the inference image (private nodes); embeddings, vision and reranking, each a new route; an "on request" schedule; a separate storage scope for each application; SDKs for Node and Python, written against [`docs/wire.md`](docs/wire.md).

---

## Known limitations

- **Private means the provider does not look.** [What the cloud still sees](#what-the-cloud-still-sees) is the whole claim.
- **There is no quick private answer at an arbitrary moment.** Outside a window an application submits work and collects the answer later, or the operator allows the public model.
- **Work at night needs an enrolled keeper.** After both keyholder replicas restart, storage is sealed and every task is held.
- **One window at a time, with one model.** Only an always-on model may stand beside a window.
- **The disk ties the model to one zone** of the cluster. If that zone has no GPU, windows wait although another zone may have one.
- **Every price is modelled,** and the GPU's holds only while Autopilot picks the smallest machine. Until the first bill is confirmed nothing corrects the model: if its prices are a third too low, windows opened before that bill may have spent what the applications needed at the end of the period. No check before a window can see that.
- **The gateway's certificates last 90 days.** `farcast ai deploy` renews them, and nothing does it by itself. Only the other `farcast ai` commands warn, from three weeks before. After that storage refuses the gateway, applications cannot reach it, and every task stops.
- **A hold needs storage.** `farcast ai hold` is refused while storage is sealed. No window opens then either, but one may as soon as storage is unsealed.
- **Applications are separated inside AllThing by code,** not by keys.
- **The gateway is one replica.** While it restarts, a `Chat` fails and submissions wait. What it had accepted is in storage.
- **Nobody outside `farcast ai` sees it yet.** `farcast world` and the Apple app do not show AllThing.

---

## References

- Decisions: [ADR 0012](../docs/adr/0012-allthing-private-inference-first.md), [ADR 0025](../docs/adr/0025-allthing-depths-and-scheduled-windows.md); the plan: [`PLAN.md`](../PLAN.md); the two pillars: [`AGENTS.md`](../AGENTS.md)
- The contract: [`docs/wire.md`](docs/wire.md), [`sdk/go`](../sdk/go/README.md)
- The kernel and its two cost figures: [TechnoCore](../technocore/README.md), [ADR 0009](../docs/adr/0009-technocore-kernel-and-cost-metering.md)
- The boundary and the tunnel: [FatLine](../fatline/README.md), [ADR 0005](../docs/adr/0005-fatline-data-plane-ingress.md); who an application is: [ADR 0013](../docs/adr/0013-per-application-egress-identity.md), [ADR 0018](../docs/adr/0018-thin-device-storage.md)
- Storage and the pattern this module copies: [DataSphere](../datasphere/README.md), [ADR 0008](../docs/adr/0008-in-cluster-key-delivery.md)
- Compute: [Planck](../planck/README.md), [ADR 0003](../docs/adr/0003-gke-autopilot.md); the witness: [Shrike](../shrike/README.md)
