# The terminal walk of the whole install

One paid walk of `farcast install` as it is since the install wizard's steps W2 to W7, W5b and W5c: one command at a terminal, one paste into Cloud Shell, one yes, and a whole FarCast whose storage is open. Then a short look at it, `release`, and nothing left that bills. It is a first piece of the terminal's part of W13 in [the wizard's design](../design/install-wizard-design.md#11-the-step-plan) (§10, *The app last*, its step 1, which also asks for install's `--confirm` with `--events`), and with a new project it takes in most of W8, the free walk, which has not run.

**Status.** *Written 2026-12-27, against the code at 01f7e2c, its kit tried on this Mac with the network shut. Walked the same day at 01f7e2c with option (b), the project of the last walks: it passed, with two findings, both in Cloud Shell ([Results](#results)).* The operator had chosen this walk ahead of W8 on its own and of Concourse's walk. The yes to its cost was asked in the session that walked, at [G0](#g0-the-operators-yes), and it carries over to no other walk.

**What was new for Google.** Every block had changed after the last walk (2026-12-21), so none had run in Cloud Shell as it was. The plan of the whole, its question, the wait for DataSphere, the opening of the storage, `release --plan` and `--confirm`, and the kernel of ADR 0026's P2 with its two empty records had run against tests alone.

## What the operator does

About an hour and a half at the Mac, most of it waiting. One terminal tab, which the agent opens, and one browser tab with Cloud Shell. The agent does the rest and says what comes next, one step at a time.

| | Where | What |
|---|---|---|
| 1 | Chat | The yes of G0, and which project |
| 2 | Cloud Shell | Look at the account first: your FarCast account, never a work account. Paste the setup, already on the clipboard. Type `y` if the one billing account it shows is the agreed one, or, if it lists several, the small number in front of that account (1, 2, ...) |
| 3 | Cloud Shell | Copy the last line, which begins `s1` and may run over two rows. Paste it into the terminal, Enter. Allow Little Snitch's prompts at once, about four of them |
| 4 | Cloud Shell | On the agent's word, paste the check. At `d ready`, copy the whole window and write `copied` in the chat |
| 5 | Terminal | On the agent's word, read the question and its cost, then type `y`. **Billing starts here** |
| 6 | Mac | Allow Little Snitch's further prompts while the parts come up. When the agent asks, copy the Cloud Shell window once more |
| 7 | Cloud Shell | Later: paste the teardown, type `y`. When it ends, copy the window and write `copied` |
| 8 | Cloud Shell | Paste the end check, type `y` to shut the project down, copy the window, write `copied` |

**After each paste into Cloud Shell:** if the text just sits there, press Enter once. Then press nothing until a question stands on the last line, because an Enter too many counts as a no. A no changes nothing: say so in the chat, and paste again.

**If a window shows anything else than announced,** type nothing. For Cloud Shell, copy the whole window and write `copied`. For the terminal, write `terminal`, and the agent reads its files.

## What it costs

- **By farcast's own model:** USD 0.11 an hour, USD 0.24 at most. The high figure is for a cluster without bursting and a billing account whose free tier is taken by another cluster. An hour to an hour and a half of billing is about **USD 0.10 to 0.45** with small extras [inf]. The last walk's instance lived 60 minutes.
- **The cap asked for at G0 is USD 5,** as on earlier walks.
- **If it were forgotten:** USD 2.55 to 5.85 a day. The cost limit does not end that: TechnoCore stops applications, never the instance.
- **Free:** the project, its billing link, the setup's pool, accounts and roles.

## G0. The operator's yes

The agent asks once, before anything is made, and records the answer and its date. The yes covers:
- **the project:** (a) a new one, which the setup block makes and step 8 shuts down, or (b) the project of the last walks, which stays;
- **up to USD 5** for one instance in `us-central1` with `--cost-limit 100`;
- **what the pastes make,** each on the operator's own answer in Cloud Shell: the link to the billing account named here, the APIs, the pool, two providers and three accounts with their roles, and at the end their removal;
- **the agent's own writes:** one 64 KiB test object stored and removed; `storage unseal`, if only the opening is missing; and `release`, which deletes the cluster, the registry and the bucket for good;
- **on this Mac:** `install --abandon --yes`, which erases the install's keys, if it ends before the yes; and at the end the removal of the walk directory with everything in it;
- **the 2-hour rule:** if a question to the operator stays unanswered for 2 hours after billing began, the agent ends an install that still runs, by Ctrl-C's signal, and runs `release` with `--delete-data --yes`. With each question after the yes it starts a 2-hour timer in the background, whose end wakes it. The pastes wait for the operator.

The yes typed at step 4 of the walk is the operator's own, in the terminal, with the cost on the screen. `y`, `Y` or `yes` is the yes. `d` shows every detail and asks again. Any other answer makes nothing.

**(a) is proposed.** Most people will install this way, it answers W8's open questions, and shutting a project down stops its billing by [Google's own page](https://docs.cloud.google.com/resource-manager/docs/delete-restore-projects) (read 2026-12-27; what was used before can still be charged). That is the last resort, and `release` still comes first. Its risk is a project without a `default` network, whose cluster could not be made. Step 3 sees that before the yes. If (a) stops before the yes, the walk can begin again with (b), free, in a new walk directory.

**(b) differs in this:**
- the tab runs `install.zsh old`, which first asks for the project's ID. `FarCast install` and `w.err` come only after it, so there the agent asks whether the operator sees that question, and opens no second tab;
- no `end.sh` is written, so nothing offers to shut the project down;
- WP.7's block of [the last runbook](adr-0024-m3b-install-walk.md#wp-setup-on-the-dev-mac-and-in-cloud-shell-no-cloud-spend) is pasted before the setup, and again at the end in place of step 8, and the two are compared as W6.4 there says. Its stops hold.

## Rules

- **Nothing private is recorded:** no name of the instance, no project, account, pool or billing account, by name, ID or number, no address or host, no bucket or registry path, no block, no setup line, no plan digest, no time of day. Dates, minutes, counts, exits, kinds and states are. `$INSTANCE` and `$PROJECT` stand for the names.
- **The agent never sees Cloud Shell or the terminal tab.** It reads the files the kit writes, through helpers that print counts and states. It reads the clipboard by `clip` alone, never by `pbpaste`, and only once the operator writes `copied`. An error text is read through `mask`. Raw text is never pasted into the chat.
- **The Mac runs `farcast` alone.** Every `gcloud` runs in Cloud Shell, as the operator's FarCast account. No service-account key, no Application Default Credentials.
- **The agent never types into Cloud Shell or answers a question for the operator.**
- **The clipboard has one user at a time.** The agent puts a block there with `give`, which checks it, and only after the operator is done with what they copied. Before every paste, a second one too, the agent runs `give` again and says that the block is there: a copied window replaces the block, and `clip` empties the clipboard.
- **No release while an install runs.** `release.zsh` refuses it. If the operator is away, the agent runs `stopit` first and waits until `running` finds no install (`w.exit` may never come if the tab was closed). A release beside a running create could end before the cluster is there, which would then bill with no record of it.
- **A finding stops the walk** before the next step that costs or deletes. After the yes the agent looks for the cause for 15 minutes at most, reading only, then either goes on by the command farcast names or releases.
- **If the session, the app or the Mac is lost after the yes,** a new session finds the directory by `ls -d ~/.farcast-walk.*` and runs `release.zsh now` there. If a release had ended unseen, that finds its teardown block instead. If the directory is lost too, the operator ends the bill in Google's console: with (a) by shutting the project down, whose ID is 16 letters and digits with no hyphen; with (b) by deleting the cluster, the registry and the bucket. The agent says this in the chat right after the yes.

## Before the operator sits down (agent, free)

1. **The release farcast,** from a clean clone of the walked commit, whose whole `./check.sh` has passed:
   ```bash
   GOWORK=off GOTOOLCHAIN=go1.27.5 GOPROXY=off GOFLAGS=-mod=vendor \
     go run ./farsight/cli/cmd/farcast-release build -targets darwin/arm64 -out <the walk directory>/rel
   ```
   Expect 17 of 17 in `SHA256SUMS`, `-tags=farcast_embedded`, the commit, `vcs.modified=false`, and `version` naming seven parts.
2. **The walk directory:** `mktemp -d "$HOME/.farcast-walk.XXXXXX"`, 0700. Not in the temporary folder, which macOS cleans: it holds the only keys that can release. In it `bin/farcast`, an empty `decoy/`, `instance` (a name the agent picks, never one that begins `farcast-`), and the kit below. `config/` is not made; farcast makes it.
3. **The kit tried** on farcast's own test data, a stand-in and a pretended `gcloud`, and `install` in a pretended terminal with the network shut, up to its first prompt.
4. **At the start:** `caffeinate -is` in the background until the end, the Mac on its charger with the lid open, 10 GB of free disk, and no heavy run of another session.

Every step of the agent runs in the walk directory like this, the long ones in the background:
```bash
(cd <the walk directory> && env -i HOME="$HOME" TMPDIR="$TMPDIR" PATH="$PWD/bin:/usr/bin:/bin" \
  FARCAST_CONFIG_HOME="$PWD/config" GOOGLE_APPLICATION_CREDENTIALS="$PWD/decoy/adc.json" zsh -f ./<step>.zsh </dev/null)
```
The terminal tab runs the same line with `TERM="$TERM"`, `./install.zsh`, and no `</dev/null`. The clipboard helpers run without `env -i`.

**Little Snitch** asks about this new `farcast` for each host at its first dial, about ten times: STS's mTLS host, IAM Credentials, IAM, Container, Artifact Registry and its Docker host, `gcr.io`, the cluster's `gke.goog` name, the load balancer's address on port 8443, and Cloud Storage. The operator allows each **for good, not once or until quit,** because every step is a new `farcast` and a release with nobody at the Mac must not meet a prompt; or, at the first prompt, allows this one program everything for the walk. The rules are removed at the end. `oauth2.googleapis.com`, `cloudresourcemanager.googleapis.com` and `sts.googleapis.com` are not dialled on this route: a prompt for one is denied and is a finding.

## The walk

**1. The setup is shown (free).** The agent opens the tab with `install.zsh`, shows the Terminal panel and asks whether the operator sees `FarCast install`. If `w.err` is not there after 15 seconds, the tab's shell is asking something of its own: the operator leaves it unanswered, and the agent opens another. Then `shown.zsh`, and `give setup.sh`. The operator opens <https://shell.cloud.google.com/?ephemeral=true&show=terminal>, checks the account by the prompt and the picture, pastes, and answers.
- **Expect,** within about 10 minutes, the project made and linked, each API `enabled`, the pool, two providers, three accounts, seven grants and two bindings, `Setup complete.`, and the `s1` line.
- **Stops:**
  - a wrong account, or a billing account that is not the agreed one: answer `n`, nothing was changed;
  - the billing accounts are not read: nothing was changed, so allow Cloud Shell and paste once more in the same window *(2026-12-27: since that day's fix the block waits for the permission itself, so this line means another cause, as the wrong account)*. If it says so again, or Cloud Shell will not run the block, paste it at <https://shell.cloud.google.com/?show=terminal>;
  - a question about the Workload Identity counts: answer `n`, wait two minutes, paste again;
  - `Setup not complete` with no policy named: paste again;
  - the setup pasted into the Mac's terminal by mistake prints `Refused` hundreds of times and asks again. Nothing broke: paste it in the browser.
- **Record:** whether the ephemeral session worked, whether it asked for permission and when, the labels, the minutes.

**2. The line back (free).** The operator pastes it into the terminal. Expect `Verifying the setup`, silent for up to 10 minutes, then `Verified` with two settle times, then the question of the whole, which waits. **Record:** refusals, the settle times.
- **If it stops before `Verified`:** the operator copies the `s1` line in Cloud Shell again and writes `copied`. The agent runs `takeline` and opens `install.zsh line` in the tab. After `Verified`, the way on is `install.zsh name`. Both are free until the yes.

**3. The check (free).** Once `w.err` says `Verified`, the agent runs `give check.sh` and asks for the paste. The block only reads. `clip` shows the agent its lines. Go on only with:
- `d default network: 1`, `d clusters: 0`, `d billing enabled: True`, and `container`, `compute`, `artifactregistry` and `storage` on;
- `Setup complete.` among the setup's labels;
- the question on the screen (`w.err` holds `Make all of this?`).

No `default` network, or `compute` off, is backlog B218: no yes is typed. The agent says what it found and asks. A line that says `not read`: the operator presses Ctrl-C and pastes the check once more; if it says so again, the agent says which line and asks, and no yes is typed meanwhile. The block then stays and says when the cluster appears, with which node account, until it runs. That settles whether Google names another account while a cluster is being made (§11, W6).

**4. The yes (billing starts).** The agent starts `parts.zsh` in the background and says go. The operator reads the question and types `y`. Expect in order the cluster (6 minutes on 2026-12-21, 30 at most), FatLine with its load balancer (4), the reader (1), TechnoCore, DataSphere, the reader's read of the bucket, the wait for DataSphere (15 at most), the opening (5 at most). Then exit 0, `✓ instance … installed`, and every part `up`.
- **When the cluster is made,** the agent asks for the Cloud Shell window once more and reads its `d watch` lines with `clip`.
- **Do not press Ctrl-C.** If the run stops, it says what is up and bills. The agent reads `w.err` through `mask`, starts `parts.zsh` again and opens `install.zsh name` in the tab, where the operator types `y` once more; or the walk goes to step 6. If every part is recorded and only the storage is not open, `farcast storage unseal "$N"` is the way on.
- **Record:** the minutes of each part, each warning, each `IAM changes typically take` line and after which `Next:`, whether `DataSphere's replicas do not all answer yet` came, and the `d watch` states.

**5. The look (agent, about 5 minutes).** `look.zsh`. Expect every kind `none`, `missing: none`, every section read, no alert, both replicas `unsealed`, `stored and read back: the same`, and `objects: 1 after the upload, 0 at the end`. `usage` may fail once (F2 of the last walk). From the logs, FatLine's holding Shrike's lines too:
- `overhead_per_hour=0.0250`: the kernel counts one load balancer, not two;
- `rate_per_hour` near 0.055 means the cluster has bursting from its first day, near 0.093 that it has not (ADR 0026 left it open);
- no problem of the public side, and no `ranges unknown to FatLine` (ADR 0022's question about a real cluster).

**6. Release (agent).** `release.zsh` in the background. It makes the plan as the reader, and confirms it only if nothing blocks it. Expect about 7 minutes, 15 at most for the cluster alone, exit 0, `teardown.sh: digest matches`, and `instances left: 0`. After any other end the agent runs `release.zsh now`, which is `release` with `--delete-data --yes`, and again until it ends 0, a few minutes apart, because Google refuses the delete while it still makes the cluster. If it has stopped at the same thing for 30 minutes, the operator deletes that in Google's console, the cluster first, and the agent runs it once more. With (a), shutting the project down is the last resort. The earlier files are kept, and `teardown.sh` is never written over by an empty one. **No teardown is pasted before `release` has ended 0:** it removes the account that deletes.

**7. The teardown (operator).** If the last line in Cloud Shell is a `d watch` line other than `d watch: done`, press Ctrl-C there first; it ends the watch and changes nothing. If Cloud Shell has disconnected, open the same address again and check the account; nothing of the earlier session is needed. `give teardown.sh`, the paste, `y`. Expect every line `removed`, `deleted` or `absent`, and `Teardown complete.`. `Teardown not complete`: paste it again.

**8. The end check (operator).** Once `clip` has shown `Teardown complete.`, `give end.sh`. It reads what is left, and only if every line is 0 asks to shut the project down, `y`. Google keeps the project 30 days, restorable, then deletes it. If a line is not 0, the operator pastes `end.sh` once more after five minutes. If it is still not 0, the agent says which, and it is a finding. A project that will not come clean can still be shut down in the console (IAM and admin, Settings).

**9. After.** The agent keeps the results as counts, stops `caffeinate`, clears the clipboard, checks that `decoy/` is empty, and removes the walk directory by its literal path once the last paste has passed, or none is needed. The operator closes the tab and removes the Little Snitch rules.

## If it ends before the yes

Ctrl-C or Ctrl-D at the terminal's prompt, or an answer that is not the yes. Nothing bills. The agent runs `abandon.zsh` once. It writes `teardown.sh`, the only copy of that block. Then:
- **No paste of the setup made or found the project** (no `project: created`, `found` or `exists`): nothing is in Google, and nothing is pasted.
- **The project's APIs are on,** whether the setup ended complete, was answered `n` at the Workload Identity counts, or was refused by a policy: in Cloud Shell Ctrl-C first if a `d watch` runs, then the teardown, and then, with (a) alone, `end.sh`.
- **It made the project and stopped before its APIs were on:** neither block can finish, and `not read` is no finding. The operator shuts the project down in the console (IAM and admin, Settings).

## What it settles, and what it does not

**Settles,** if its step passes:
- today's setup and teardown blocks in Cloud Shell, and whether the ephemeral session runs them (Q2, S4's address); *(2026-12-27: the blocks ran at the ordinary address. The ephemeral session is still open: it was never authorized, T1.)*
- with (a), W8's list for a new project: the network, the APIs, Google's own accounts with Editor, whether reading the billing needs an API, whether the counts are asked about, the minutes;
- the question of the whole at a real terminal, and one yes that makes every part and opens the storage;
- the times of the load balancer, the grants and DataSphere's first answer;
- that Autopilot admits today's TechnoCore, whose Pod mounts a Secret that is not there;
- `release --plan` and `--confirm` with `--events`, and a release that needs no hand;
- F3's fix, for a name that does not begin `farcast-`.

**Does not settle:** `install --plan`, `--confirm` and `--events`, which the app's walk uses; a create that is quit and gone on with; `release` at a terminal with the name typed again; any application, `run`, publishing or calls between applications; the graphical install, which waits for W10 to W12; the bill itself, which nobody has read yet.

## Results

*Walked 2026-12-27 at 01f7e2c, with option (b). The operator's choice of the project was also G0's yes, for all it lists there.* It passed: one paste, one yes, a whole FarCast with its storage open, and nothing left that bills. Two findings, T1 and T2.

| Step | Result | Notes |
|---|---|---|
| The baseline, WP.7's block | 57 lines, all read at its third paste | As the last walk left the project, but for one soft-deleted pool less, which Google had purged. The two pastes before it are T1 |
| 1 The setup | Complete at the first paste | With `--project`. Its labels and minutes were not copied |
| 2 The line back | Verified | Both roles' tokens after 38 s, both providers after 40 s. No refusal |
| 3 The check | Passed | Every API on, `default` network 1, clusters 0, billing on, 4 accounts of the project with a role, one of them older, no other account with Editor |
| 4 The yes | Exit 0 before minute 15 | The question came once, USD 77.42 a month and at most 104.80, and took one `y`. Recorded after the yes, in minutes: the cluster 6, FatLine 7, the address 10, the reader 13, TechnoCore 13, DataSphere and the reader's read of the bucket 14. No warning. `IAM changes typically take` once, after `Next: the reader`. `DataSphere's replicas do not all answer yet` once, for less than a minute |
| 4 The node account | The one of the setup | Seen by `gcloud` at `PROVISIONING` and at `RUNNING`, never another (§11, W6) |
| 5 The look | As expected | Missing: none. Six sections read, no alert, both replicas `unsealed`, none had died before. `overhead_per_hour` 0.0250; `rate_per_hour` 0.0452 with 3 Pods, then 0.0554 with 5, so the cluster had bursting. No problem of the public side, no range unknown to FatLine. The object came back the same, and none was left. `usage` worked both times |
| 6 Release | Exit 0 in less than 6 minutes | The plan was blocked by nothing. About 5 minutes were the cluster's. The block's digest matched, instances left 0. Billed 21 minutes, USD 0.04 to 0.08 by farcast's model. The real bill is not read |
| 7 The teardown | Complete at the second paste | T2 |
| 8 The baseline block again | 57 lines, equal to the first | But for the two lines expected: one more pool `DELETED`, one more whose providers cannot be listed |
| 9 After | Done | `decoy/` empty, the walk directory removed |

**T1. A Cloud Shell that is not authorized reads nothing, and nothing says why.** The baseline block found nothing readable in a window at the ephemeral address, and then nothing at the ordinary address either. The kit's blocks hide what `gcloud` says, so it took two more blocks to find the cause. After a reload, a block that repeated one read every 5 seconds brought up Google's question, the operator pressed **Authorize**, and Google answered after 18 waits. Every block after it worked. The setup itself met no such window. Tried offline, it and both teardowns stop there without naming the cause. Whether an ephemeral session works once it is authorized is still open. *(2026-12-27, fixed offline the same day, not tried in Cloud Shell yet: every block now makes one harmless read before its first other call. Where Google refuses it, the block asks for **Authorize**, tries again every 5 seconds, 40 times in all, and goes on by itself, or stops, says why, and has changed nothing. What is typed while it waits answers none of its questions.)*

**T2. The teardown took two pastes.** The first removed the bindings, the roles and both providers. Then it counted a third provider as refused, though the setup had made two, deleted the pool, kept the three accounts and ended `Teardown not complete`. Most likely Google's list still named one that had just been deleted [inf: its message was not seen]. The second paste found everything absent, deleted the accounts and ended `Teardown complete.` On 2026-12-21 one paste was enough. *(2026-12-27, fixed offline the same day, not tried in Cloud Shell yet: the block leaves the providers it has just deleted, or found gone, out of the list. The same late list made `install --abandon`'s block keep an empty pool, offline, and does no more.)*

**Deviations.**
- With (b) the baseline is pasted after the terminal has shown the setup, because the block needs the project's ID, which the operator types there.
- Two blocks more than the kit has, both of T1: one that says why nothing is read, and one that waits for the authorization.
- At step 3 the operator copied only the check's own lines, so `Setup complete.` was not read there. farcast's own verification stood in for it.
- One block was put on the clipboard twice, because a copy had replaced it.

**For a later walk.** Before the first block, paste one that repeats a small `gcloud` read until Google answers. While it runs, Google asks to authorize Cloud Shell, and the operator presses **Authorize**. If no question comes, reload the window and paste it again. By Google's page an authorization lasts for the session, so every new session most likely needs it, at either address [inf]. *(2026-12-27: farcast's own blocks wait by themselves since that day's fix. The kit's do not, and the baseline comes first.)*

**Not walked:** option (a) with `end.sh`, `abandon.zsh`, `install.zsh line` and `name`, `release.zsh now`, `d` or a no at the question. Which prompts Little Snitch showed was not recorded.

## The kit

As tried on 2026-12-27. `shown.zsh` writes `check.sh` and `end.sh` from the two templates and the setup that `install` printed, and prints no value of it. `end.sh` is written only where the setup makes the project.

**`walk.zsh`,** the helpers:
```zsh
N="$(cat instance)"
J=/usr/bin/jq
SBLABELS='^(API [a-z.]+|APIs|project|project number|project policy|billing|billing accounts|billing link|Workload Identity counts?[^:]*|pool|providers?|accounts|(reader|writer|node) (provider|account|binding|account binding|account policy|grant roles/[A-Za-z.]+)): |^(Setup|Teardown) (not )?complete|^Stopped|^Nothing was changed|^Ask an administrator about that policy'
# the clipboard: put a block on it, read what the operator copied, take the setup line
give()   { pbcopy < "$1"; [ "$(pbpaste | sum)" = "$(sum < "$1")" ] && print "on the clipboard: $1" || print 'the clipboard holds something else'; }
clip()   { pbpaste | tr -d '\r' | grep -E "^d ready|^[bdz] [^?(]*: |$SBLABELS"; pbcopy </dev/null; }
takeline(){ (umask 077; pbpaste > line); pbcopy </dev/null; print "line: $(grep -c . line) piece(s)"; }
# blocks
sum()    { shasum -a 256 | cut -d' ' -f1; }
isblock(){ [ -n "$2" ] && [ "$(sum < "$1")" = "$2" ] && print "$1: digest matches" || print "$1: DIGEST DOES NOT MATCH"; }
val()    { sed -n "s/^$1='\(.*\)'\$/\1/p" setup.sh | head -1; }
fill()   { local t="$(<"$1")"; t="${t//@PROJECT@/$(val PROJECT)}"; t="${t//@NODE@/$(val NODE_SA)}"; t="${t//@CLUSTER@/farcast-$N}"; t="${t//@REGION@/us-central1}"; print -r -- "$t" > "$2"; grep -qE "@[A-Z]+@|=''" "$2" && print "$2: NOT FILLED" || print "$2: filled"; }
tear()   { $J -j '.teardown.block // empty' "$1" > tear.tmp; [ -s tear.tmp ] || { print 'no teardown block'; return 1; }; mv tear.tmp teardown.sh; isblock teardown.sh "$($J -r .teardown.sha256 "$1")"; }
aside()  { local f; for f in "$@"; do [ -f "$f" ] && mv "$f" "old-$(date +%s)-$f"; done; return 0; }
running(){ pgrep -qf "farcast (install --name|-o json --events release) $N"; }
stopit() { local p="$(pgrep -f "farcast install --name $N")"; [ -n "$p" ] && kill -INT ${(f)p}; }
# farcast's documents: counts and states alone
kind()   { [ -s "$1" ] || { print 'kind: no document'; return; }; $J -r '"kind: " + ((.error.kind // "none")|tostring)' "$1" 2>/dev/null || print 'kind: no document'; }
missing(){ $J -r --arg n "$N" '.instances[]? | select(.name==$n) | "missing: " + (if .error then "not read, " + .error.kind elif (.missing|length)==0 then "none" else (.missing|join(" ")) end)' "$1"; }
sections(){ $J -r '.sections // {} | to_entries[] | "section \(.key): " + (if .value.read then "read" else "not read, " + ((.value.skipped // .value.error.kind // "no reason")|tostring) end)' "$1"; }
alerts() { $J -r '[.alerts[]?.kind] | if length==0 then "alerts: none" else "alerts: " + join(" ") end' "$1"; }
blocked(){ $J -r '[.. | objects | .blocked? // empty | .[]? | .kind] | if length==0 then "blocked: none" else "blocked: " + join(" ") end' "$1"; }
digest() { $J -r '.digest // empty' "$1"; }
seals()  { $J -r '.replicas[]? | "replica \(.ordinal): \(.phase // "no answer")"' "$1"; }
phases() { grep '^{' "$1" | $J -rs 'def s: sub("\\.[0-9]+Z$";"Z") | fromdateiso8601; if length==0 then "no events" else (.[0].at | s) as $t | .[] | "minute \(((.at | s) - $t) / 60 | floor): \(.phase // ("warning " + .code)) \(.part // "") \(.state // "")" end'; }
mask()   { sed -E -e "s/${$(val PROJECT):-no-project-yet}/<project>/g" -e "s/farcast-$N-[0-9a-f]+/<bucket>/g" -e "s/$N/<instance>/g" -e 's/[^ "]+@[^ "]+/<account>/g' -e 's/[a-z0-9.-]+\.gke\.goog/<endpoint>/g' -e 's/[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+/<address>/g' -e 's/[0-9A-F]{6}-[0-9A-F]{6}-[0-9A-F]{6}/<billing account>/g' -e 's/[a-z0-9]{25,}/<id>/g' -e 's/[0-9]{9,}/<number>/g' -e 's/[0-9]{2}:[0-9]{2}(:[0-9]{2})?/<time>/g' "$@"; }
```

**`install.zsh`,** the terminal tab: `new` (or nothing), `old`, `line` or `name`:
```zsh
trap : INT
case "${1:-new}" in
  new)  [ -s w1.out ] && { print -u2 'The setup was shown already.'; exit 1; }
        out=w1.out; a=(--new-project --region us-central1 --cost-limit 100) ;;
  old)  [ -s w1.out ] && { print -u2 'The setup was shown already.'; exit 1; }
        read -r "P?The project's ID: "; print -r -- "${P//[^a-z0-9-]/}" > project
        out=w1.out; a=(--project "$(cat project)" --region us-central1 --cost-limit 100) ;;
  line) out=w2.out; a=(--coordinates "$(cat line)") ;;
  name) out=w2.out; a=() ;;
esac
for f in w.err w.exit; do [ -f $f ] && mv $f "old-$(date +%s)-$f"; done
print -u2 'FarCast install. Leave this window open.'
case "${1:-new}" in new|old)
  print -u2 'It waits for the line that begins with s1. Cloud Shell, in the browser, prints it at the end of the setup.' ;; esac
print -u2 'When it asks "Make all of this?", wait for the word in the chat. A yes starts the billing.'
print -u2
farcast install --name "$(cat instance)" $a > $out 2> >(tee -i w.err >&2)
x=$?; sleep 1; print "exit $x" | tee w.exit
sed -n '/^✓ instance/,$p' $out
```

**`shown.zsh`,** step 1, the blocks from the setup:
```zsh
source ./walk.zsh
sed -n "/^sh -s <<'END_OF_SETUP'\$/,/^END_OF_SETUP\$/p" w1.out > setup.sh
isblock setup.sh "$(grep -oE 'sha256 [0-9a-f]{64}' w1.out | head -1 | cut -d' ' -f2)"
fill check.tmpl check.sh
if grep -q 'gcloud projects create "$PROJECT"' setup.sh; then fill end.tmpl end.sh; else print 'end.sh: not written, the setup does not make this project'; fi
```

**`parts.zsh`,** step 4, which part is recorded when:
```zsh
source ./walk.zsh; last=; i=0
made() { [ -f t.yes ] || { grep -qsE 'Provisioning [^ ]+ in |Next: [a-zA-Z]' w.err && date +%s > t.yes; }; }
look() { farcast -o json instances > p.json 2> p.err; local m="$(missing p.json)"
  [ "$m" = "$last" ] || print "minute $(( ($(date +%s) - $(cat t.yes)) / 60 )): $m" | tee -a parts.txt; last="$m"; }
until running || [ $i -ge 30 ]; do i=$((i + 1)); sleep 1; done
while running; do
  if made; then
    [ $(( $(date +%s) - $(cat t.yes) )) -lt 7200 ] || { print 'two hours since the yes'; exit; }
    look
  fi
  sleep "${1:-15}"
done
sleep 3; [ -f w.exit ] && cat w.exit || print 'install has not said how it ended'
if made; then look; else print 'nothing was made'; fi
```

**`look.zsh`,** step 5:
```zsh
source ./walk.zsh
j() { local f="$1"; shift; farcast -o json "$@" > "$f.json" 2> "$f.err"; print "$f: exit $?, $(kind "$f.json")"; }
j l-instances instances; missing l-instances.json
j l-world world "$N"; sections l-world.json; alerts l-world.json
j l-ps ps "$N"; j l-costs costs "$N"; j l-usage usage "$N"; sleep "${1:-10}"; j l-usage2 usage "$N"
j l-connect connect "$N" --status
j l-state storage state "$N"; seals l-state.json
for a in technocore fatline datasphered; do
  farcast logs "$N" "$a" --namespace farcast-system --tail 400 > "l-$a.log" 2> "l-$a.err"; print "log $a: exit $?, $(wc -l < "l-$a.log" | tr -d ' ') lines"
done
grep -oE '(overhead|rate)_per_hour=[0-9.]+' l-technocore.log | sort | uniq -c
print "public side problems: $(grep -c 'the public side.*problem\|could not read the Service' l-technocore.log)"
print "ranges unknown to FatLine: $(grep -c 'outside the address ranges' l-fatline.log)"
farcast logs "$N" datasphered --namespace farcast-system --previous --tail 50 > l-prev.log 2> l-prev.err
print "keyholders that died before: exit $?, $(wc -l < l-prev.log | tr -d ' ') lines, $(grep -c 'no previous instance' l-prev.err) without one"
head -c 65536 /dev/urandom > obj
j s-up storage cp --yes ./obj "${N}:walk/obj"; j s-ls storage ls "${N}:walk/"
j s-down storage cp "${N}:walk/obj" ./obj2; cmp obj obj2 && print 'stored and read back: the same'
j s-rm storage rm --yes "${N}:walk/obj"; j s-ls2 storage ls "${N}:"
print "objects: $($J -r '.count // "not read"' s-ls.json) after the upload, $($J -r '.count // "not read"' s-ls2.json) at the end"
```

**`release.zsh`,** step 6, plain or `now`:
```zsh
source ./walk.zsh
running && { print 'an install or a release still runs: nothing was done'; exit 1; }
for f in r.json old-*-r.json(N); do [ -s teardown.sh ] || tear "$f" > /dev/null 2>&1; done
[ -s teardown.sh ] && { print 'released already: teardown.sh is here'; exit 1; }
aside r.json r.err r.exit
if [ "${1:-}" = now ]; then a=(--delete-data --yes); else
  farcast -o json release "$N" --plan > rp.json 2> rp.err; print "plan: $(kind rp.json), $(blocked rp.json)"
  [ "$(blocked rp.json)" = 'blocked: none' ] && [ -n "$(digest rp.json)" ] || { print 'no plan to confirm: nothing was released'; exit 1; }
  a=(--confirm "$(digest rp.json)")
fi
farcast -o json --events release "$N" $a > r.json 2> r.err
print "exit $?" > r.exit
cat r.exit; kind r.json; phases r.err
[ "$(cat r.exit)" = 'exit 0' ] || { print 'release has not ended: no teardown yet'; exit 1; }
tear r.json
[ -f t.yes ] && print "billed minutes: $(( ($(stat -f %m r.exit) - $(cat t.yes)) / 60 ))"
farcast -o json instances > r-i.json 2> r-i.err; print "instances left: $($J '.instances | length' r-i.json)"
```

**`abandon.zsh`,** if it ends before the yes:
```zsh
source ./walk.zsh
running && { print 'an install still runs: nothing was removed'; exit 1; }
[ -s teardown.sh ] && { print 'the teardown block is here already'; exit 1; }
aside ab.json
farcast -o json install --name "$N" --abandon --yes > ab.json 2> ab.err; print "abandon: exit $?, $(kind ab.json)"
tear ab.json
```

**`check.tmpl`,** step 3, in Cloud Shell:
```bash
bash -s <<'END_OF_STEP'
set -u
PROJECT='@PROJECT@'; CLUSTER='@CLUSTER@'; REGION='@REGION@'; NODE='@NODE@'
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
g() { gcloud "$@" --quiet </dev/null 2>/dev/null; }
n() { local o i; for i in 1 2 3; do if o=$(g "$@" --project="$PROJECT" --format='value(name)'); then printf '%s\n' "$o" | grep -c .; return; fi; sleep 5; done; echo 'not read'; }
net() { local o; if o=$(g compute networks list --project="$PROJECT" --format='value(name)'); then printf '%s\n' "$o" | grep -cx default; else echo 'not read'; fi; }
if g services list --enabled --project="$PROJECT" --format='value(config.name)' >"$T/apis"; then
  for a in iam iamcredentials sts cloudresourcemanager container artifactregistry storage compute cloudapis; do
    if grep -qx "$a.googleapis.com" "$T/apis"; then echo "d api $a: on"; else echo "d api $a: off"; fi
  done
else echo 'd api: not read'; fi
w=0; while x=$(net); [ "$x" != 1 ] && [ "$w" -lt 6 ]; do w=$((w + 1)); sleep 15; done
echo "d default network: $x, after $w waits of 15 s"
echo "d clusters: $(n container clusters list)"
echo "d billing enabled: $(g billing projects describe "$PROJECT" --format='value(billingEnabled)' || echo 'not read')"
if g projects get-iam-policy "$PROJECT" --format=json >"$T/pol"; then
  echo "d accounts of this project with a role: $(jq --arg d "@$PROJECT.iam.gserviceaccount.com" '[.bindings[]?.members[]? | select(startswith("serviceAccount:") and endswith($d))] | unique | length' "$T/pol")"
  echo "d other accounts with Editor: $(jq --arg d "@$PROJECT.iam.gserviceaccount.com" '[.bindings[]? | select(.role == "roles/editor") | .members[]? | select(startswith("serviceAccount:") and (endswith($d) | not))] | length' "$T/pol")"
else echo 'd policy: not read'; fi
if o=$(g resource-manager org-policies describe compute.skipDefaultNetworkCreation --effective --project="$PROJECT" --format='value(booleanPolicy.enforced)'); then echo "d no-default-network policy: ${o:-False}"; else echo 'd no-default-network policy: not read'; fi
echo 'd ready'
echo 'd watch: waiting for the cluster. Nothing to type here. Before pasting anything else, press Ctrl-C.'
last=; t0=$(date +%s)
while [ $(($(date +%s) - t0)) -lt 5400 ]; do
  if o=$(g container clusters describe "$CLUSTER" --region="$REGION" --project="$PROJECT" --format='value(status,autoscaling.autoprovisioningNodePoolDefaults.serviceAccount)'); then
    s="${o%%$'\t'*}"; a=; case $o in *$'\t'*) a="${o#*$'\t'}" ;; esac
    case $a in '') c=none ;; "$NODE") c='the one of the setup' ;; default) c=default ;; *) c=another ;; esac
    now="$s, node account: $c"
  else now='no cluster seen'; fi
  if [ "$now" != "$last" ]; then echo "d watch: minute $((($(date +%s) - t0) / 60)): $now"; last=$now; fi
  case $now in RUNNING*) break ;; esac
  sleep 15
done
echo 'd watch: done'
END_OF_STEP
```

**`end.tmpl`,** step 8, in Cloud Shell:
```bash
bash -s <<'END_OF_STEP'
set -u
PROJECT='@PROJECT@'; REGION='@REGION@'
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
D="@$PROJECT.iam.gserviceaccount.com"; bad=0
g() { gcloud "$@" --quiet </dev/null 2>/dev/null; }
n() { local o i; for i in 1 2 3; do if o=$(g "$@" --project="$PROJECT" --format='value(name)'); then printf '%s\n' "$o" | grep -c .; return; fi; sleep 5; done; echo 'not read'; }
zero() { echo "z $1: $2"; [ "$2" = 0 ] || bad=$((bad + 1)); }
zero clusters "$(n container clusters list)"
zero repositories "$(n artifacts repositories list --location="$REGION")"
zero buckets "$(n storage buckets list)"
for r in forwarding-rules addresses target-pools backend-services health-checks http-health-checks network-endpoint-groups instances disks; do zero "$r" "$(n compute $r list)"; done
echo "z firewall rules: $(n compute firewall-rules list)"
zero 'pools in use' "$(n iam workload-identity-pools list --location=global)"
if g iam service-accounts list --project="$PROJECT" --format='value(email)' >"$T/sa"; then
  zero 'accounts of the setup' "$(awk -v d="$D" '$0 != "" && substr($0, length($0) - length(d) + 1) == d {a++} END {print a + 0}' "$T/sa")"
  k=0; while read -r A; do
    if o=$(g iam service-accounts keys list --iam-account="$A" --managed-by=user --project="$PROJECT" --format='value(name)'); then k=$((k + $(printf '%s\n' "$o" | grep -c .))); else k='not read'; break; fi
  done <"$T/sa"
  zero 'account keys' "$k"
else zero accounts 'not read'; fi
if g projects get-iam-policy "$PROJECT" --format=json >"$T/pol"; then
  zero 'roles of the setup' "$(jq --arg d "$D" '[.bindings[]?.members[]? | select((startswith("serviceAccount:") and endswith($d)) or startswith("deleted:") or startswith("principal"))] | length' "$T/pol")"
else zero policy 'not read'; fi
if [ "$bad" != 0 ]; then echo "z verdict: $bad line(s) not as expected. The project was not touched."; exit 1; fi
echo 'z verdict: clean'
printf 'Shut down the project %s, which this walk made? Google deletes it and all in it after about 30 days. [y/N] ' "$PROJECT" >/dev/tty
read -r ANSWER </dev/tty
[ "$ANSWER" = y ] || { echo 'z project: kept'; exit 0; }
g projects delete "$PROJECT" >/dev/null
echo "z project: $(g projects describe "$PROJECT" --format='value(lifecycleState)' || echo 'not read')"
END_OF_STEP
```
