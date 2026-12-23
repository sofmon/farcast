# ADR 0025 — AllThing: Three Depths of Intelligence, and GPUs That Run on a Schedule

**Status:** Accepted (2026-12-22) by the operator, with the names casual, focused and deep, and with decision 3's recommendation to leave deep without a model at first. Proposed the same day. [ADR 0012](0012-allthing-private-inference-first.md), which this ADR changes, was accepted with it. Of the phases below, 6.0 (2026-12-22) and 6.1 (2026-12-23) are built, offline; see [*As built*](#as-built). There is a gateway, never deployed, and no model for it to ask. What *Left open* lists is still open, but for the time zone. Every price is a published rate read on 2026-12-22, and every start-up time is somebody else's measurement or an assumption. Nothing here was measured on a FarCast instance.

**Date:** 2026-12-22

**Relates to:**
- **Amends [ADR 0012](0012-allthing-private-inference-first.md):**
  - 2 and 19: an application may now state a depth and a schedule;
  - 3: new answers and wire codes, and `starting` no longer means that the request woke the model;
  - 4: the operator's choice for each depth replaces `--fallback`;
  - 5, 6 and 19: the public model needs no API key, and the gateway's egress list (layer 6) gains the keyholder's data and status ports and, only while the public model is enabled, the node's metadata server;
  - 10 and 13: one inference Deployment for each model and capacity;
  - 14 and 17: what the kernel does with a GPU, and a fixed charge for each start from the beginning;
  - 15: the wake rule, replaced;
  - 16: a request no longer starts a GPU;
  - 18: public spending is in the ledger from the first call;
  - 22: the phases.

  It also ends "one private model per instance" and the deferral of Spot. The rest of ADR 0012 stands: the two privacy classes, "private never falls back", the reviewed catalog, the verified weights, the GPU Pod's empty egress list, "output never authorises an action".
- **Amends [ADR 0009](0009-technocore-kernel-and-cost-metering.md):** the kernel keeps scheduled GPU spending out of its month-end projection, adds a fixed charge for each GPU start, and stops a GPU workload that has been up longer than the operator allowed.
- **Amends [ADR 0018](0018-thin-device-storage.md):** the keyholder's data path gains one more identity, for AllThing, and its NetworkPolicy one more source, the gateway's Pods. A device's certificate does not reach AllThing's scope.
- **Amends [ADR 0023](0023-one-download-farcast.md) decision 2:** the kinds `farcast` applies gain PersistentVolumeClaim, for the weights.
- **Amends [ADR 0021](0021-farsight-native-client.md) decision 9:** AllThing's work may start beside FarSight's.

---

## Context

The operator's brief, on 2026-12-22:

> *"Define three level of intelligence in AllThing (low, medium, high) (please suggest better terms …). For each level of intelligence we can define open weight model that will be used that will be deployed on the hosted GPUs in GCP (later other cloud providers). Every task that AllThing will perform will need to specify the level of intelligence it needs and it will have a scheduler … It is possible for some tasks to have always on, but those will be exceptions. AllThing will look at all pending tasks and group them by schedule and intelligence. Then it would put the model that is needed for the group of the tasks and perform them. Once the tasks are done it would pull down the model from the GPUs and release them. The sessions will be persisted in DataSphere and even the model can be offloaded and uploaded on demand in couple of seconds/minutes … A lower intelligence task can be executed on higher intelligence uptime, if it is required by the scheduler, but it can not be done the other way around. There is still an option to offload it to 'public' intelligence (i.e. Gemini for GCP)."* (typing corrected)

A **window**, below, is the time one model is up on one GPU. The gateway, the keyholder, keepers, sealing and the kernel's levels are explained in ADRs [0012](0012-allthing-private-inference-first.md), [0008](0008-in-cluster-key-delivery.md) and [0009](0009-technocore-kernel-and-cost-metering.md).

ADR 0012 has one private model that wakes when somebody asks and sleeps ten minutes after the last question. That is right for a conversation and expensive for everything else: twenty unrelated questions spread over a day are twenty wakes, and a wake costs more than the answer. We expect that most of what an instance asks a model will not be a conversation, but sorting, summarising and reviewing that can wait an hour. No application exists yet to show it.

### What the evaluation found

The idea holds. It makes AllThing much cheaper to run, but not simpler to build: it adds a planner, waiting work, a storage identity and rules in the kernel. Six findings shape the decisions.

1. **What costs money is how often a GPU starts, not how long it thinks.** Google bills the whole GPU machine, not the Pod. We assume from the moment the machine exists until it is deleted: Google's page says so for Standard clusters and is silent for Autopilot. Before it answers anything, the machine must boot, pull the image, load the model and compile. This ADR assumes 8 billed minutes for that and for the machine's removal. Reports range from 3 to 12, and the removal delay is unpublished. A task that needs 5 minutes of work once a day then costs about $5 a month. The same task every hour costs about $128.
2. **So a schedule needs slack, not only a frequency.** "Every hour" forces 24 starts a day. "Every hour's work, started within six hours" allows four, shared with everything else that is waiting. Slack is what makes grouping possible.
3. **The first two depths should fit the same GPU.** The best open models that should fit one small GPU (an L4, about $0.81 an hour) look strong enough for light and medium work, but no source we found has run either on an L4. Memory speed caps the medium one near 17 tokens a second for one stream, so the 5 minutes of work priced here are about 5,000 tokens. Its index score used about 75,000 tokens a task, and the light one has no score. The step up to a large model needs a GPU at about six times the price, and today buys two points on a public index (31 to 33, both at the highest effort).
4. **Google's "seconds" are real, but not for this.** GKE Pod snapshots, generally available since 2026-05-06 and supported on Autopilot, brought an 8B model on an L4 from 162 seconds (its download included) to 28, counted after the machine was ready. They do it by writing the GPU's and the process's memory to a bucket that Google can read. By our estimate they save about $0.03 a window, and nothing at five minutes of work if they need the larger machine Google tested on. 6.2 tests them. See *Loading the model*.
5. **The cost guard would misread a GPU that comes and goes.** The kernel projects the month from the current hour. One L4 window in mid-month would look like $295 of extra spending. It would use up the one projection warning, and hold back applications that need more memory. And at the limit the kernel stops everything stoppable in one pass, so GPU windows that spend the last dollars take every application down with them.
6. **A sealed instance cannot do scheduled work.** The inputs rest in DataSphere, and after both keyholder replicas restart nothing can be read until a keeper or the operator unseals it. A 03:00 schedule needs an enrolled keeper to be dependable.

### Names

"Tier" and "level" are taken: TechnoCore has workload tiers and cost levels. The property here is called **depth**, and its values say how much thought the work needs, not how clever the model is:

| Depth | In the brief | For |
|---|---|---|
| **casual** | low | sorting, tagging, extracting fields, short summaries |
| **focused** | medium | drafting, longer summaries, questions with several steps |
| **deep** | high | long reasoning over a lot of material |

Other sets that were considered: *light / steady / deep*; *quick / thoughtful / profound*; *everyday / skilled / expert* (this one describes the model, and makes the first sound like a fault). The operator chose casual, focused and deep on 2026-12-22. They can still be changed cheaply until 6.0 freezes them.

"Public" is **not** a fourth depth. It is a place, not an amount of thought. Any depth may be answered in a public model, if the task allows it and the catalog has one for that depth. In the contract the word stays `external`, as in ADR 0012.

---

## Decisions

**1. Scheduled work is a task, and a task states four things.** Its depth, how often it runs, how late it may start, and whether its content may leave the instance. It never states a model, a GPU, a provider or a price: those are the operator's. ADR 0012 forbade any hint of quality in a request. This lifts that for one word, because the word says what the work needs and not what should serve it. A `Chat` request states two of the four: its depth, and whether its content may leave. A request without a depth is refused, so nobody gets the lightest model by forgetting a field.

An application declares its tasks in the manifest, and the operator reviews them at `farcast run`, beside its external hosts:

```yaml
apps:
  - name: mail
    containerfile: ./Containerfile
    ai:
      external:
        reason: "Newsletter summaries may use the public model"
      tasks:
        - name: triage
          depth: casual
          every: 6h
          within: 3h
        - name: newsletters
          depth: casual
          every: day
          external: true
```

- `every` is a number of hours, `day`, `week`, `month` or `always`. Slots are counted from midnight, a week's from Monday and a month's from the 1st. A `day`, `week` or `month` may add a time.
- `within` is the slack: how long after its slot the work may still start. Left out, it is one hour when a time is given, so "every day at 07:00" starts by 08:00. Otherwise it is half the period, and at most twelve hours.
- `external: true` needs the application's reviewed `ai.external.reason`. Left out, the task is private.
- **A task that is not declared is refused,** so an application cannot spend on a GPU through a task the operator has not seen.

The operator's own tasks (a morning brief, a weekly review) are added with `farcast ai task add`, and later in FarSight, where the operator picks a depth and a rhythm from a list and sees the monthly figure change. `farcast ai task show` prints their answers.

**2. A schedule costs nothing when there is nothing to do.** An application hands AllThing work whenever storage is unsealed (`Submit`) and collects the answer later (`Result`). Work waits in DataSphere until the task's next slot. A slot with no work waiting opens nothing. An operator task that carries its own prompt always has work.

Answers are collected, never delivered, because nothing on an instance can call an application back yet ([ADR 0022](0022-app-to-app-through-fatline.md) is not built).

**3. The operator maps each depth to a model, per cloud.** The mapping is an entry in ADR 0012's reviewed catalog: model, files with their hashes, licence, GPU class, runtime image by digest, runtime arguments, and the date and name of the review. Two depths may name the same model, and `farcast ai status` shows which model serves which depth. A depth may be left unmapped, and then a task that asks for it is refused at `farcast run` with the reason. Work is never answered by the model of a shallower depth.

The first entries, to be reviewed when they are built. This field changes monthly, so this table is a dated record and not a decision:

| Depth | Candidate on 2026-12-22 | GPU | Per hour, on demand / Spot |
|---|---|---|---|
| casual | Gemma 4 12B, 4-bit, 10.3 GB, Apache-2.0 | one L4 | $0.81 / $0.47 |
| focused | Muse Glimmer 1.5 30B, 4-bit, 17.4 GB, Apache-2.0 with a usage policy; needs a vLLM version that is not released yet | one L4 | $0.81 / $0.47 |
| deep | **left unmapped.** The candidate is Mistral 5 Nano 95B, 63.3 GB, a preview under a modified licence, which needs a nightly vLLM | one RTX PRO 6000 (96 GB) | about $5 / about $2 (Google does not publish the full price) |

**The recommendation is to launch with casual and focused, and leave deep empty.** Until a released vLLM runs the focused candidate, or if a test on real tasks shows no difference, focused names the casual model. The contract has all three words from the first day. Deep gets a model when one is clearly better than focused, or when an operator has work too large for an L4.

**4. AllThing groups waiting work into windows.** The planner lives in the AllThing gateway. TechnoCore stays the part that stops things and never starts them.
- **Wait as long as is safe.** A window opens at the latest moment that still lets the most urgent waiting work start in time: its deadline, less the measured start-up time.
- **Take everything that is due and fits.** Work whose slot has come joins the window, whatever application it belongs to, if it needs the same GPU or a smaller one. Work that needs a bigger GPU waits for its own window.
- **One model for each window:** the deepest that any of its work needs. Swapping models inside a window is possible and left out of the first version.
- **Shallower work may ride in a deeper window. Never the reverse.** It rides when that costs less than a window of its own, or when its deadline would pass first. On the same GPU that is nearly always so: judged by the models' size, not measured, until about 12 minutes of casual work. On the $5 GPU, at equal speed, it is up to about a minute and a half.
- **Then the GPU goes away.** When the work is done the gateway scales the Deployment to zero, and Google removes the machine.
- The planner is a pure function from the waiting work, the catalog and the clock to a list of windows, so a month of schedules can be tested in milliseconds without a cloud.

**5. A window opens only after four checks, in this order.** Each one fails closed, wakes nothing, and leaves a named reason that `farcast ai status` and the world map show.
1. **The kernel's status is fresh and below `reached`.** ADR 0012's principle stands: what cannot see the meter does not spend.
2. **The money is there** (decision 7).
3. **Storage is unsealed, and the inputs have been read** into the gateway's memory, up to a fixed size and for at most half a minute; the rest are read as the window runs. An input that cannot be read is marked failed and does not hold the others. A window the operator opens with `farcast chat` skips this check: while storage is sealed it takes no waiting work, and the conversation is not saved.
4. **No other window is open.** An always-on model is not a window (decision 9).

A missed slot is not repeated. When the cause clears, the newest slot runs once, with the work that waited, oldest first and up to the task's ceiling (decision 7).

**6. A window ends, whatever goes wrong.** Three bounds, the last one outside the gateway:
- the gateway closes it when the work is done, or at the window's own end;
- on start, the gateway scales down any inference Deployment that no open window, and no accepted always-on model, accounts for;
- **TechnoCore stops an inference Deployment that has stood above zero for longer than the longest window the operator accepted.** This is an annotation `farcast ai private enable` renders, two hours by default, which the gateway's Role cannot change. A missing one means two hours. The gateway counts its own end from the same moment, so the start-up and any wait for a machine come out of it. It is one more reason to stop, and still only a stop.

These bound one window. A faulty gateway that opens window after window is stopped only by the instance's limit, and by then the applications are stopped too.

Each answer is written as it finishes. If a GPU is taken back mid-window, the gateway scales the Deployment to zero and closes the window. Only the unfinished work goes back to the planner, and its next window passes the four checks again. Work that was started three times without an answer is marked failed. Work that crashes the runtime can still hold everybody's: after two crash loops in an hour, ADR 0012 decision 16 keeps the runtime down until the operator retries.

**7. The money is checked before it is spent, against the one limit.** There is still no separate AI budget.
- **When a task is accepted,** `farcast run` or `task add` shows what it adds to the month, computed from the windows it adds to the existing plan. A task that shares a window costs only its own minutes.
  - **The figure rests on a ceiling, and the ceiling is enforced:** at most so many minutes of model time a slot, five by default. It is the operator's to change when accepting the task, and never in the manifest. The planner takes no more than that from the task in one slot, and the rest waits for the next. Minutes are counted at the speed of the slowest model that may answer the task on its GPU. For a public model the ceiling is a number of tokens.
  - If the plan no longer fits the limit, the task is refused, and the message names what would fit: more slack, a public model, or a higher limit. With a daily limit the test is made for the dearest day of the plan.
- **Before each window,** the gateway keeps back what the rest of the period needs. A window opens only if its estimated cost is at most: *the limit, less 5 %, less what is spent, less the standing costs the kernel does not meter (the cluster fee and the weights' disk) where what is spent does not already hold them, less everything else's current rate until the period ends, less the accepted public work still to come in the period.* The kernel publishes the standing costs still to be counted in its status document, because only it knows how much of them a confirmed bill, and the calibration taken from it, have already put into what is spent.
- **Before each public call** the same test is made. A task's calls stay within its ceiling. An application's public `Chat` belongs to no task, so the operator sets its ceiling, in tokens a day, when accepting `ai.external`, and the month's figure includes it.

The check before each window is what protects applications from GPU windows. Stopping GPU work first at the limit does not, because by then the money is gone.

This replaces ADR 0012's "no wake above 90 %". That level counts neither the cluster fee nor what the rest of the month needs. On a small limit it would let windows spend the applications' money, and on a large one it would refuse windows the month can pay for.

TechnoCore therefore learns, before any GPU can start:
- to price a GPU Pod by its machine, at the Spot or on-demand rate its node selector names, and at nothing while it has no machine;
- to add a fixed charge for each start, for the boot and the removal it cannot see. It is the whole 8 minutes until 6.2 measures them, which counts too much rather than too little;
- the `elective` tier, whose label it reads today as unknown and so protects;
- to report window spending beside the projection and not inside it.

The kernel's record that it stopped a runtime is information and no longer blocks a window. ADR 0012's note of 2026-11-12 asked for that restatement: the record clears only when the workload runs again, so as written the runtime could never wake.

**8. A question does not start a GPU. The operator can.** An application's `Chat` is answered from an open window or an always-on model of its depth or deeper, or by a public model when the request and the operator allow it. Otherwise it returns at once: `ErrAIStarting` when such a window is starting now, `ErrAIHeld` when a hold prevents one, and `ErrAIAsleep` in every other case. The application submits a task instead. This replaces ADR 0012's rule that a request wakes the runtime.

The operator's own `farcast chat` may open a window now. It says what that means and asks: *"Casual is asleep. Waking it takes some minutes and costs about $0.11, then $0.81 an hour until ten minutes after your last message, two hours at most: at least about $0.25 in all. Wake it?"* While it is up, waiting work rides along.

**9. Always-on is an exception with its price on it.** `every: always` keeps a model up: about $589 a month for one L4 on demand. It is refused unless the limit has room, and it always needs the operator's typed yes.
- **An always-on model is not a window.** It is the deepest mapped model that fits the same GPU, so it answers all work of its depth or shallower at no further cost. A window for a deeper model on another GPU may open beside it, from a disk of its own.
- The operator's yes renders that one Deployment's longest-window bound as `none`, so only the cost limit stops it. Its cost stays inside the kernel's projection.

**10. Sessions, inputs, answers and the schedule rest in DataSphere.**
- In the first version a **session** belongs to the operator's `farcast chat`. It is the conversation's text, and the model reads it again when the chat continues. An application has none: it sends the whole conversation with each `Submit`. The model's working memory is never saved, because the only places to save it are ones Google can read.
- **A session keeps the privacy it began with.** A private session is never sent to a public model. Going public starts a new session, and nothing is carried over.
- AllThing gets its own scope, `system/allthing`, and its own identity on the keyholder's data path, `farcast://<instance>/system/allthing`, which reaches that scope and nothing else. **Only that identity and the operator's may reach it.** Today the keyholder would also admit a thin device's certificate to every scope (ADR 0018 decision 2). It is changed to refuse one here, because the scope holds every application's work and the record of what may leave.
- The scope is made once, at `farcast ai deploy`, which prints the lines that enrol the keepers again, because a new scope makes every enrolled keeper's bundle out of date.
- Inside the scope each application's work sits under its namespace and name, both taken from its certificate and never from a header. That separation is a check in the gateway, **not a different key**. Inside a window all the work passes through one model process. The gateway gives each application and the operator a different cache salt, so timing does not show what another asked. A compromised runtime could still put one application's text into another's answer.
- Storage keeps many small objects written once, never one growing file. Answers are deleted an hour after they are first collected, or after seven days. The operator can delete a session.
- The schedule is there too, so Google sees no application or task name in it. While storage is sealed the schedule cannot be read, and the status says so. A task cannot be added or changed then, and `Submit` and `Result` answer `sealed`.
- If storage seals during a window, no further work starts and the window closes, unless the operator's chat holds it open. The conversation is then no longer saved. Finished answers stay in the gateway's memory and are written once storage is unsealed. If the gateway restarts first, they are lost and that work runs again. They are never written anywhere else.

So `farcast ai deploy` needs storage deployed.

**11. Public intelligence is Gemini on Google Cloud first, by permission. Private work never falls back to it.**
- Work goes there only if the task or request says so, the operator reviewed the reason, and the operator enabled it. A private task that cannot run is **held**. It is never sent out. The permission is fixed when the work is submitted: making a task external later does not release work that is already waiting.
- For work that may go out, the operator chooses for each depth where it goes first. For hourly work the public model is far cheaper (see *What it costs*).
- **The catalog maps public models to depths too, and the upward rule holds there.** Proposed at first: Gemini Flash-Lite for casual, Flash for casual and focused, none for deep. So a deep task is refused until the operator maps one.
- **No API key exists.** The gateway proves who it is with its Kubernetes identity (Workload Identity) and a Google role with two permissions: `aiplatform.endpoints.predict`, and `aiplatform.cacheConfigs.get` to read one setting. Google does not document this identity and this role for this endpoint, so 6.3 probes them first. A project Owner grants the role by a paste, as the install does, to the ServiceAccount's uid, because its name is shared by every instance in the project. `release`'s teardown removes it.
- **Three things each prove that nothing can leave:** no `--external` argument, no host in FatLine's policy, no external backend in the gateway's state. The missing Google grant is not a fourth: Google refuses a request only after it has received the prompt.
- Only while public intelligence is enabled, the gateway may reach the node's metadata server, which mints its token and which FatLine does not see.
- Only on Google's EU or US endpoint, and with Google's prompt cache turned off for the whole project. The Owner's paste turns it off, and if the gateway finds it on, or cannot read the setting, nothing is sent. Google says that it does not train on this content, and that it may keep prompts its abuse checks flag for up to 90 days and have staff read them. The larger "Frontier" models may be logged for up to 30 days whatever the settings, and are left out. The role covers every model, so only the gateway's own list keeps them out, unless the operator also sets Google's policy `vertexai.allowedModels` on the project.
- The gateway counts tokens at list price, and the kernel accrues them in the one limit from the first public call. This merges the two steps of ADR 0012 decision 18.

**12. Spot GPUs become the default once both have been measured.** Scheduled work can wait, and Spot is about 40 % cheaper. Google can take a Spot machine back with 15 seconds' notice, and can have none for an hour.
- With Spot, a window opens earlier than decision 4 says, by up to an hour but at most half the slack. If no Spot machine has come by decision 4's moment, the Spot Deployment goes to zero and the on-demand one opens.
- The operator is shown both prices. A plan is accepted if the Spot price fits, with a warning when the on-demand price would not.
- The turn to on demand still has to pass decision 7's check. If it does not, or if on demand has no machine either (one Google test found no L4 of either kind for about 95 minutes), the work runs late and the status says so.
- Each pair of model and capacity is its own Deployment, rendered at zero. The gateway's Role names them all, and its code lets one window be up at a time.

---

## What it costs

L4, us-central1, 8 billed minutes of start-up and removal and 5 minutes of work a window, 30.4 days. The 8 minutes are **an assumption**. At 6 the figures are about 15 % lower, and at 12 about 30 % higher.

| Windows | On demand, a month | Spot, a month | Same work, public (3.5 Flash-Lite / 3.8 Flash) |
|---|---|---|---|
| every hour | $128 | $74 | $9 / $36 |
| every 6 hours | $21 | $12 | $1.50 / $6 |
| twice a day | $11 | $6 | $0.70 / $3 |
| once a day | $5 | $3 | $0.40 / $1.50 |
| always on | $589 | $339 | |

The public column assumes 20,000 tokens in and 2,000 out each time, on the EU or US endpoint.

**What a $100 limit leaves.** The floor is about $77 (`farsight/cli/internal/cli/floor.go`), the gateway about $4, the disk with two models' weights about $3, and 5 % is kept back. That leaves **about $11 a month for GPUs, before any application runs**: about 13 hours of L4 on demand, or 23 on Spot. It is about two short windows a day. *(6.1 counts more for each window, and by its figures it is one.)* At $150 it is about $58. ADR 0012's figure of 28 hours used a floor of $73, before the Shrike sidecar was counted, and kept nothing back.

**What grouping saves.** Eight example tasks, from 6-hourly to weekly, make 13 runs a day, of 2 to 15 minutes each and about 3 on average.

| | A month | Limit needed |
|---|---|---|
| each run in its own window, on demand | $58 | about $150 |
| grouped into 4 windows a day by 3 to 24 hours of slack, on demand | $28 | about $118 |
| grouped, on Spot | $16 | about $106 |

Grouping halves the cost. **It does not make these eight tasks fit a $100 limit.** The table assumes both models are equally fast. If the focused one is 1.7 times slower, the $28 is about $32. When tasks have set times that do not meet, there are more windows: up to about $41 in the orders we tried.

**The deep GPU,** once a day: about $33 a month on demand, about $12 on Spot, and a disk of its own. That GPU takes only Google's Hyperdisk: from about $6 a month at its slowest to about $54 at its fast kind. It does not fit a $100 limit.

---

## Loading the model

The brief asks for a model that loads in seconds or minutes. It will be minutes, and the model is the small part.

| What Google offers | What it does | First version |
|---|---|---|
| **Pod snapshots** | Restores a running model: 162 s to 28 s in Google's test. Needs its sandbox (gVisor), a newer driver than the default, and a bucket. The bucket holds everything that was in memory. Taken after a prompt, that includes the prompt. Taken right after loading, it holds no prompt. Taking one took Google 4 to 6 minutes at about 20 GB, the most an L4 is likely to need. An upgrade that changes the sandbox or the driver makes it useless. | **Not shipped, but tested in 6.2** (below). Later, only of a model that has seen no prompt and no key, and by its own decision. |
| **Model streaming from a bucket** | 59 GB in 11 to 20 seconds. But loading weights was 4 to 6 % of a start in Google's tests. | No. |
| **Fast-starting machines** | Automatic for L4 on demand, not on Spot. | Yes, by itself. |
| **Image streaming** | Starts before the image has arrived. The first pull on new machines still took about 4 minutes in one Google test. | Yes, by itself. |
| **A disk with the weights** | ADR 0012's volume, verified before every start. Not DataSphere, for the reasons given there. | **Yes.** |
| **Cloud Run GPU jobs** | No cluster machine to wait for, billed only while running. About 30 % dearer an hour, though a short window might cost slightly less than on demand. But outside FarCast's network rules, its cost meter and the kernel's stop. | No. Measure it later as an alternative. |

### The snapshot test

The walk that ends 6.2 also tests Pod snapshots, so that they are taken up or dropped on our own numbers. Google's test used another model, a larger machine, and a cold start that downloaded the model. Ours checks and loads the model from a disk, so it may save less or more.

**What it is.** It runs after the plain starts have been measured, so it cannot change them. An Owner sets it up by hand in Cloud Shell: the cluster's snapshot setting, a bucket, and a test copy of the inference Deployment in Google's sandbox, with the newer driver.
- `farcast` ships none of it.
- The copy stays in `farcast-system` and keeps the original's labels and its longest-window bound, so the kernel meters it and can stop it. The original stays at zero meanwhile.
- It gets no key, and only made-up prompts. The snapshot is taken before the first of them. Its account may use the test bucket and nothing else.
- Afterwards the snapshots, then the bucket, then the grants are deleted by hand, because `release` does not know them. Google's guide puts one of the grants on the project, not on the bucket.

**What it measures,** for each model the walk has mapped:
1. The time from scaling up to the first answer, stage by stage (machine, image, check of the weights, engine), and the whole billed window: a plain start, a plain start in the sandbox, and three restores. Each is on a new machine of the same type and price, after the image has been pulled once, because Google saw the first pull take about four minutes and later ones seconds.
2. The smallest machine it works on: the $0.81 one first, and Google's larger one, about $0.97, only if that fails. The focused candidate starts on the larger one, because it is bigger than the small machine's 16 GB of memory.
3. The model's speed in the sandbox against its speed outside.
4. How long taking the snapshot takes, and how large it is.
5. Whether it works with the weights' disk attached and with the Pod's empty egress list. Google's own pages disagree on the first and do not mention the second.

**How the starts are compared.** A snapshot changes neither the machine's start nor the image's, so both count as equal. The time of the weights' check, which a restore skips, does not count as saved, because what replaces it may take as long. Five minutes of work means the tokens a plain start answers in five minutes, however long the sandbox takes for them.

**When it is worth taking up.** Either of these:
- a window with five minutes of work costs at least 10 % less on the machine it needs, and the month is still cheaper at two windows a day once the bucket and a new snapshot after each upgrade are paid;
- the wait for the first answer in `farcast chat` would fall by at least a third.

And it works as in point 5, without opening the Pod's network further than a plain start needs.

Then a separate ADR decides, and it has to answer three things: what replaces the check of the weights before every start, which reads the disk and not the weights a restore brings back; who may write to the bucket, because whoever can may change what runs; and who takes a new snapshot after an upgrade, while the plain start stays as the fallback.

If it fails, snapshots are dropped until Google changes them. Nothing else in this ADR depends on them.

**What it costs:** about two hours of GPU time, about $2, estimated. It is part of 6.2's billable walk and asked with it.

---

## What the cloud still sees

ADR 0012's statement stands: prompts and answers are in plain text in memory on Google's hardware, and are protected by Google not looking. This ADR changes what the timing and the storage say.
- **Google sees every window:** when, how long, which GPU and which model, because the Pod's specification names it. Its audit log keeps that for 400 days, beyond `release` ([ADR 0019](0019-what-the-cluster-tells-its-provider.md)).
- **A schedule says less than a demand wake.** A machine at 07:00 every day no longer means that somebody just asked something. But a slot with no work opens no window, so a missing window says there was nothing to do. A window outside the usual rhythm may say that the operator is chatting.
- **It sees how many objects AllThing stores, their sizes, when, and how they are grouped.** Names and text are hidden. The grouping is not: under stable opaque names Google can count the applications and tasks, and follow each task's rhythm and the size of its work and answers.
- **For public work Google sees everything in it,** under its own terms.

No GPU that Autopilot offers changes this. Confidential GPUs there are one large, scarce type, without proof the instance could check from outside.

---

## Alternatives

- **Keep ADR 0012 as it is (wake on demand).** Every question may cost $0.25 and several minutes, and an application decides when. Rejected. The operator's chat still works that way.
- **An "on request" schedule for applications** (at most so many wakes a day). Left out until an application needs it. It would be one more value of `every`.
- **TechnoCore runs the schedule.** Rejected, as in ADR 0012: whatever stops spending must not be able to start it.
- **Kubernetes CronJobs, or a Job for each window.** Rejected. `farcast` cannot apply a CronJob, the kernel stops only Deployments, and each run's Job and Pod would write the task's name and rhythm into Google's audit log for 400 days.
- **A fixed monthly GPU budget.** Rejected as a second limit. Decision 7 computes the same protection from the limit that exists.
- **The schedule in a ConfigMap.** It would survive a seal, and it would show Google each application's name beside its rhythm. Rejected.
- **A storage scope for each application inside AllThing.** A real key boundary between applications, at the price of enrolling every keeper again for each new application. Not now. It can be added without changing the contract.
- **One model for all three depths.** The cheapest to build, and allowed by decision 3. As the only choice it gives up what the operator asked for.

---

## Consequences

- **Good:** the GPU's cost follows the work the operator approved, and has an upper estimate before it is spent. Applications get one simple question to answer, how much thought and how soon. Batch work can use Spot.
- **Bad:** an application cannot get a quick private answer at an arbitrary moment. It waits for a window, or the operator allows the public model. This is the price of the whole idea.
- **Bad:** scheduled work at night depends on an enrolled keeper, and AllThing's certificate lasts 90 days, so the instance must warn in time. *(6.1: only the `farcast ai` commands warn. `farcast world` is to, before applications rely on it in 6.3.)*
- **Bad:** the gateway can now read all of AllThing's stored work, answers and sessions, not only the request in hand. If it is compromised, all of that is exposed, and with public intelligence enabled it has a route out that FatLine cannot tell from permitted use.
- **More parts:** a planner, an asynchronous contract, a storage identity, and new rules in the kernel. In exchange an application cannot wake a GPU, and the first public model needs no API key and no Secret. OpenAI and Anthropic, which do, are put off.

### Phases

These replace ADR 0012's. The kernel half comes first, because it is what makes a GPU safe to start.

| Phase | What | Cloud cost |
|---|---|---|
| **6.0** | The contract: `Depth`, tasks, `Submit` / `Result`, the new answers and wire codes, and the older sections of `allthing/README.md` rewritten | none |
| **6.1** | The kernel's half (GPU price, start charge, `elective`, status document, projection, longest window). The gateway that refuses. The planner over fakes, tested on simulated months. AllThing's storage identity. `farcast ai deploy`, `status`, `task` | about $4 a month while deployed |
| **6.2** | The first window: casual and focused on one L4, from an operator task, then `farcast chat`. Ends with a walk that measures five starts, on demand and Spot, the removal delay, both models' speed on an L4, and the machine Google actually picks, and then runs *The snapshot test* | billable, asked first |
| **6.3** | Applications' tasks (manifest and SDK), and Gemini as the public model, its spending in the ledger from the first call | billable, asked first |
| **6.4** | Spot as the default, per-application rate limits | |
| **6.5** | FarCast's own tasks. Shrike's traffic review and TechnoCore's advice are casual, daily and patient, so they are the natural first ones | |
| **Later** | A deep model. OpenAI and Anthropic as public models. A second cloud's mapping | |

**6.0 and 6.1 need nothing from FarSight** and work mostly in other folders (`allthing/`, `sdk/go`, `technocore/`, `datasphere/`, `fatline/identity`), so they can be built while the install wizard is. They meet in `farsight/cli/internal/cli`, `PLAN.md` and `AGENTS.md`. The chat tile still waits for FarSight's server.

### As built

**6.0, 2026-12-22, offline.** The normative text is [`allthing/docs/wire.md`](../../allthing/docs/wire.md), and it is frozen. Where it settles what this ADR and ADR 0012 left open, or says it differently:

- **An application is known by its certificate alone.** No header states a name. It needs `FARCAST_AI_CLIENT_CERT` and `FARCAST_AI_CLIENT_KEY`, which `farcast run` is to issue from 6.3.
- **It asks for the state on the same authenticated port,** because the answer is its own: whether a public model may answer *it*. The state is given for each depth, in the words a private `Chat` would get.
- **`POST /v1/chat` always answers with a stream.** `Chat` in the SDK reads it to its end.
- **Two more answers have their own error:** `failed`, for what was tried and will have no answer, and `bad-request`. Both would otherwise read as "ask again later". A call that an older gateway does not have is `unsupported`, which the SDK reports as not implemented.
- **`Submit` takes a struct,** so that work can gain a field later. Every answer also says which depth gave it.
- **`Served` says where the content went, not who wrote the answer.** By decision 11 a public model may be tried first. If it fails and a private one answers, the content has left all the same, and the answer says `external`.
- **An answer that a limit or a filter cut off is an error,** `too-large` or `failed`, and never a short answer.
- **Work is accepted whenever storage is unsealed,** also while models are held, up to 1000 waiting pieces for each task, and it does not expire while it waits. If its task is removed it fails.
- **The gateway refuses a FarCast header or a field it does not know.** So an application that says `private` beside work for an external task hears about it.
- **The client waits a few seconds for the gateway to accept the headers before it sends the prompt.** Normally one that is refused for its privacy, its depth or a sleeping model is not sent.

**6.1, 2026-12-23, offline.** Built over fakes and simulated time; nothing of it has run in a cluster, and nothing was spent. There is no model, so an application's question is `refused`, its work is `undeclared`, and a task of the operator's is refused with `no-model`. The code that opens a window is complete and tested against a simulated cluster, and the deployed gateway has neither the permission nor the route to start one. Where it differs from what is above:

- **The time zone belongs to each task,** not to the instance. `farcast ai task add` takes the machine's own unless told otherwise, and shows it before the yes. This settles the first point of *Left open*.
- **Rhythms and slack have bounds.** Hours are counted from midnight, so they divide 24. The slack is at least 15 minutes, and at most 28 days for a month.
- **Riders board after the work the model is up for** (decision 5's fourth rule). Otherwise a window opened for focused work could fill up with casual work and be opened again for the same focused work.
- **A deeper model is not chosen if answering the first work with it would cost more than a window of its own.** Decision 5 said this of the work that rides along, and the same holds for the work the window opens for.
- **A repeating prompt is asked once, for its newest slot.** If its older slot is still waiting when the next one comes, the older one is dropped. What applications submit never is.
- **The month's figure is higher than in *What it costs*,** because it is what the kernel will count: for each window 8 minutes for the start, 6 for loading, and the work. With the loading left out the planner gives this ADR's figures.
- **A failed window rests the models for an hour, and a second one in a row holds them** until `farcast ai release`. ADR 0012 counted two crash loops in an hour and had a `retry` command. There is none: one command lets windows open again, whoever held them. A model that answers with nothing usable counts as failed too.
- **What cannot see the meter does not spend, taken further:** a kernel that is told to stop nothing, or that says it cannot see everything, opens no window either, and a level nobody knows is read as the limit reached.
- **The storage scope is named `system-allthing`** and owns the prefix `system/allthing/`, because a scope's name holds no slash. The keyholder takes a closed set of system identities, of which this is the only one.
- **What the gateway may reach is a list:** DNS, the keyholder, and any private address on port 443. That last rule is for the API server, whose address is not known when the policy is rendered, so it is wider than the one thing it is for. That the API server answers under it is still to be confirmed on a live cluster; if it does not, the gateway cannot read the kernel's status and opens no window. Nothing on the Internet is on the list, and neither is FatLine, so there is no way out to a public model whatever the gateway is told to do.
- **The kernel publishes what the hours to come will add,** and the gateway does not work it out. The rate of what runs is modelled, and a confirmed bill says how far the model is off, so `standing_usd_per_hour` holds that correction and the cluster fee. Before the first bill nothing corrects it. If the prices are a third too low, windows opened by then may have spent what the end of the period needed, and no check before a window can see that.
- **The check before a window compares the most it may cost,** with every task in it using its budget, and not the estimate as decision 7 says. A window is also given that long, so an answer that takes longer than guessed is still paid for and finished.
- **A window is written down before it opens.** One that was open when the gateway stopped counts as failed, so a model that takes the gateway down with it is not started for ever.
- **One new code for applications, `unavailable`,** which the SDK reads as "ask again later": the gateway is up and has no room, or storage does not answer. The frozen contract allows additions.
- **Limits that were left open:** 50 tasks of the operator's, 1000 waiting pieces for each task, 2 MiB for an answer, one piece of work at a time, 32 connections for each caller.
- **An operator's newest answer stays until the next one,** so that a monthly review can still be read after a week.

### Left open

1. **The time zone.** *(Settled in 6.1: each task has its own.)* "Every day at 07:00" needs one, and no instance records any today. Proposed: `farcast ai deploy` asks, offering the machine's own. Costs stay in UTC.
2. **FatLine.** ADR 0012 planned a separate listener on `:3129` for AllThing. Since then FatLine tells callers apart by credential, so AllThing may need only its own entry in the ordinary policy. To be settled in 6.2.
3. **The GPU Pod's network.** GKE documents that Pods under a NetworkPolicy need to reach its metadata server. ADR 0012's inference Pod has an empty list. A live test decides. If it must be opened, the Pod runs as an account with no rights.
4. **First guesses:** the 5 % kept back, the two-hour longest window, the five minutes of work a slot, and the snapshot test's 10 % and one third.

### Sentences this ADR corrects

When it was proposed: [`allthing/README.md`](../../allthing/README.md), Phase 6 of [`PLAN.md`](../../PLAN.md), and dated notes in ADRs 0012 and 0021.

On acceptance, the same day: the sentences ADR 0012 promised to correct and that still called AllThing a layer over external AI services, in `README.md`, `AGENTS.md`, `docs/hyperion-reference.md`, `sdk/go/ai.go` and `sdk/go/README.md`; the package comment in `sdk/go/farcast.go`; Shrike's phase number; Phase 6's line in the build progress; the list in `AGENTS.md` of what a manifest declares, and its line on sequencing; the manifest specification's *Reserved* list; and notes in ADRs 0002, 0009, 0018 and 0023 and in `technocore/README.md`. `AGENTS.md` gained a paragraph on AllThing, and ADRs 0012 and 0021, `PLAN.md` and `allthing/README.md` now say accepted.

Left for 6.0: the SDK's shapes, among them `ChatRequest`'s `Model` field, and the older sections of `allthing/README.md`. Left for 6.3: the manifest's rules, which start at 34.

### Revisit when

1. The first walk's numbers are in: above 12 billed minutes of start-up and removal a window, the default slack is too small.
2. An application needs a private answer within minutes.
3. A deep model is clearly better than focused, or fits an L4.
4. A second cloud bills GPUs differently.
5. Google offers a snapshot whose key it does not hold.

---

## Sources

The repository, read at `bbbe4b5`; in particular `technocore/cost/limit.go` (the projection), `technocore/cost/ledger.go` (what a confirmed bill changes), `technocore/kernel/reconcile.go` and `shutdown.go` (what is stopped and in which order), `technocore/kube/types.go` (`Billable`), `technocore/tier/tier.go`, `farsight/cli/internal/cli/floor.go`, `farsight/cli/internal/kube/kinds.go`, `datasphere/keyholder/identity.go` and `datasphere/deploy/deploy.go`.

Read on 2026-12-22:
- GPU machines and prices — https://cloud.google.com/products/compute/pricing/accelerator-optimized, https://cloud.google.com/kubernetes-engine/pricing, https://cloud.google.com/spot-vms/pricing, https://cloud.google.com/compute/disks-image-pricing
- GPUs on Autopilot — https://docs.cloud.google.com/kubernetes-engine/docs/how-to/autopilot-gpus
- Pod snapshots — https://docs.cloud.google.com/kubernetes-engine/docs/concepts/pod-snapshots, https://docs.cloud.google.com/kubernetes-engine/docs/how-to/pod-snapshots-prepare, https://docs.cloud.google.com/kubernetes-engine/docs/troubleshooting/pod-snapshots, https://docs.cloud.google.com/kubernetes-engine/docs/reference/crds/podsnapshotpolicy, https://cloud.google.com/blog/products/containers-kubernetes/gke-pod-snapshots, and Google's L4 test, https://github.com/GoogleCloudPlatform/accelerated-platforms/blob/main/docs/platforms/gke/base/use-cases/inference-ref-arch/online-inference-gpu/vllm-podsnapshots-reference-architecture.md, with its guide, which says disks are not supported, `vllm-with-podsnapshots.md` in the same folder
- Fast-starting machines — https://docs.cloud.google.com/kubernetes-engine/docs/concepts/fast-starting-nodes
- Streaming a model — https://docs.cloud.google.com/kubernetes-engine/docs/how-to/persistent-volumes/run-ai-model-streamer
- Cloud Run GPU jobs — https://docs.cloud.google.com/run/docs/configuring/jobs/gpu, https://cloud.google.com/run/pricing
- Gemini: prices, the OpenAI-compatible endpoint, retention — https://cloud.google.com/vertex-ai/generative-ai/pricing, https://docs.cloud.google.com/gemini/platform/models/start/openai, https://docs.cloud.google.com/vertex-ai/generative-ai/docs/learn/abuse-monitoring, https://docs.cloud.google.com/gemini-enterprise-agent-platform/resources/zero-data-retention
- The models — https://huggingface.co/google/gemma-4-12B-it, https://huggingface.co/meta-models/Muse-Glimmer-1.5-30B, https://huggingface.co/mistralai/NemoChonk-Nano-95B-A7B-Preview, https://artificialanalysis.ai/models/open-source
- vLLM's shared prefix cache and its salt — https://docs.vllm.ai/en/latest/design/prefix_caching.html

The cost tables are arithmetic on those prices: windows a month × (start-up + work) × the hourly price with a 100 GB boot disk. The limits needed are (GPUs + $77.42 floor + $3.70 gateway + $3.09 disk) ÷ 0.95.
