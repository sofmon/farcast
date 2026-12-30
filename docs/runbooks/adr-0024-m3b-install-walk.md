# ADR 0024 M3b — the install walk: one instance from the paste

[ADR 0024](../adr/0024-paste-the-certificate.md)'s M3b.1 to M3b.14 are built and tested offline only. Nothing from M3b.7 on has run against Google, a cluster or Cloud Shell. Since M3b.14, `farcast install` does five things, in this order:
1. It draws the instance's IDs and makes this machine's own reader and writer keys.
2. It shows a setup block for a project Owner to paste into Cloud Shell, and takes back the line the block prints.
3. It verifies each role's exchange and each provider read back.
4. It reads the project's clusters as the reader, then asks the cost question.
5. Only after the yes, it records the instance and creates its cluster as the federated writer, with the instance's own node account (`farsight/cli/internal/cli/install.go:596-664`, `:768-810`, `:944-1045`) [read].

Every command after that runs on the record's certificate route. Reads and plans run as the reader, once `reader grant` has verified and granted it. Writes run as the writer, after each command's consent. `release` prints a teardown block for the Owner to paste.

This walk installs one fresh GKE Autopilot instance that way. It uses a release farcast built by `farcast-release`, from a shell with no Go, `kubectl`, `gcloud` or checkout on `PATH`, and with no service-account key anywhere on the Mac. On that instance it makes the reader and the writer do real work. It reads back what Artifact Registry's and Cloud Storage's Admin Activity entries name, which decides V8 ([the design's D3](../design/adr-0024-design.md#d3-mapping-condition-grants-and-names-proposed)) and question 12. Then it releases the instance, pastes the teardown block, and checks that the cloud is back at its baseline.

By the operator's decision of 2026-12-19, this walk runs now. That is before M3b.15 to M3b.18 (the device commands, fallbacks 2 and 1) and before the macOS install wizard. Against [the M3b plan's §9](../design/adr-0024-m3b-plan.md#9-the-billable-m3b-walk) it differs in five ways:
- §9's "Before" asks for M3b.1 to M3b.17 built; only M3b.1 to M3b.14 are.
- §9's steps 8 and 9 (a second device, `device renew`, revocation timing with `device rm`) cannot run. They are in [Not walked here](#not-walked-here).
- Q13 is still open, so the walk runs under the `farcast-` bucket prefix that M3b.14 wired, unless G0a answers Q13 first (the design's §27, departure 16).
- Step 10's abandon is optional, and pastes a whole setup, not a partial one.
- This walk adds the DNS endpoint as the federated writer: [W-FED](adr-0023-m2-walk.md#w-fed-the-federated-reader-at-the-cluster-optional-adr-0024) settled it for the reader only.

This runbook does not replace M3b.19's, which the plan keeps for the rest of M3b.

**Status.** *Written 2026-12-19, against the code at a2b2c9e. Walked 2026-12-21 at 4edf229, in the M2 walk's project in the operator's own organization, G0a and G0b answered that day, and torn down to the baseline. Three of its four findings, F1, F3 and F4, were fixed at 9d45b75, and F1 and F4 were re-walked against Google the same day, free; F3's fix is checked offline only ([Results](#results), [Findings](#findings-2026-12-21)).* It needs the operator's own approval in the session that walks it: the choices at G0a, and the yes to spend at G0b. The approval to write this runbook is not approval to walk it. No earlier walk's approval carries over.

**It is billable.** One Autopilot instance, installed with `--cost-limit 100` (USD a month, the M2 walk's), billed from the cost question's yes to `release`'s end. That is about 2 to 3 hours: no W3 and no adaptation hour, both of which M2's walk settled. G0b asks for under USD 5, the plan's cap. By the repository's floor model the walk costs about USD 0.6 to 0.9 [inf], reusing the M2 walk's arithmetic:
- one instance is about USD 0.106 an hour [inf], the M2 walk's sum of `floorFull`'s lines (`farsight/cli/internal/cli/floor.go:93-104`) [read]; 2 to 3 hours is about USD 0.21 to 0.32;
- two builds, alpha and beta, each at most about USD 0.027 (`planck/build/build.go`): at most USD 0.06;
- the per-Pod floor without bursting, about USD 0.05 an hour by M2's figure of about USD 0.2 for 4 hours: about USD 0.10 to 0.15;
- the cluster fee of USD 0.10 an hour, if the free tier does not waive it ([unverified] for this billing account): up to about USD 0.20 to 0.30;
- the fetch Job, the registry, image pulls and egress: cents.

The IAM objects bill nothing. M2's walk ran about 3.3 hours and cost about USD 0.6 to 1.0 by the same model [inf]. The plan's figure is USD 1 to 2.

**What is left to choose at G0a:**
- the project: the M2 walk's project, or a fresh one in the operator's organization;
- the region;
- Q13, or the walk under the `farcast-` prefix;
- Little Snitch's method;
- Data Access audit logs for the walk;
- the optional steps: W1.3's pending read at the cost question, W4.10's abandon of a second pending install, the second pastes of the teardown blocks, ADR 0019's checklist as W5.4, and fallback 3 only if wanted and allowed;
- the real-API suite before G0b;
- how the instance name, the project id and W4.10's second name reach the walk directory: through the chat, or written by the operator.

## Not walked here

Each item below needs code or a policy this walk does not have, and stays open after it:
- **A second device, revocation timing and renewal.** They need M3b.15's `device rm`, M3b.16's `device add`, `device ls`, `device known` and `device renew`, and a second config home (§9 steps 8 and 9). The design's §7 walk item "revocation timing on a live instance" stays open. M3a measured a binding's removal within 62 s in a scratch project, which is not a live instance's figure ([M3a's Results](adr-0024-m3a-probe.md#results), P7 (a)).
- **Fallback 2 and fallback 1.** These are M3b.17 (`reader init` reworded and `reader record` on the drawn reader) and M3b.18 (optional, free). Fallback 2 needs key upload, which the operator's organization blocks: M3a's P9 read `iam.disableServiceAccountKeyUpload` enforced.
- **Fallback 3,** `install --google-made-key`. It needs a key Google made for the writer account. M3a's P9 read `iam.disableServiceAccountKeyCreation` and its managed twin not enforced in a project in the organization on 2026-11-23. So creation was allowed there then; whether the walk's project allows it is read at WP.7. G0a offers it only if the operator wants it and the organization allows it. This runbook holds no steps for it, so choosing it means writing them first, with the key's handling and its deletion at teardown. Fallback 3 also reaches `oauth2.googleapis.com` and Resource Manager, which this walk treats as findings (WP.5).
- **The console route.** These are `install`'s console steps and the bare project number (`farsight/cli/internal/setupblock/guide.go`). The walk pastes the Cloud Shell block.
- **The real-API suite's twelve tests,** on the keeper VM by [their own runbook](adr-0023-m2-realapi.md). Optional before G0b, with their own approval.
- **Also not walked:**
  - `redeploy`, `git-credential`, `storage key pin` and `rotate`, `kernel meter` and `kernel confirm`;
  - W3's convergence checks, settled by M2's walk;
  - the 7-day pending warning and the 45-day anchor warning, which time, not code, keeps out of one session;
  - a project with no organization;
  - R0, the second host;
  - a mandatory proxy;
  - the macOS app's Connected view.

---

## Throughout

- **T1, the scrub rule,** for every record the walk makes: the Results, and every dated note after it.
  - **No:**
    - an address, host name, port, account, email, project or organization name;
    - a path under a home directory;
    - a uid, resourceVersion, pid, key id, token byte or plan digest;
    - a project id or number;
    - a pool, provider or role ID (a role ID is each anchor's and leaf's CN, and ends every principal);
    - a principal string;
    - an account's ID or email, or the storage condition's title;
    - a bucket name, an instance name or a registry path;
    - the setup line (`s1 …`);
    - an anchor's PEM, serial or fingerprint;
    - a block's text.
  - Dates only, never a time of day. Three texts name a time of day, and none is recorded:
    - `reader grant`'s "checking again until …" (`farsight/cli/internal/cli/readergrant.go:75`);
    - every plan's `generated_at`;
    - any clock the Cloud Shell output shows.
  - A block's digest is recorded only as "digest matches: yes/no". `install`'s two settle times in its `Verified:` line are deltas, rounded to the second, and may be recorded (`farsight/cli/internal/cli/install.go:748`) [read]. So may whole minutes from the agent's timing files.
  - The placeholders are `$INSTANCE` and `$PROJECT`. Every other value is described in words: "the walk directory", "the second name", "the node account's email".
  - No raw output is to reach the agent. Cloud Shell's output reaches it only through T4's clipboard filters, and the walk terminal's only through T5's files. Raw output that reaches the agent anyway, through the chat or a screen, is a deviation: recorded as one, without its content, and nothing of it is recorded elsewhere (M2's deviation 31).
- **T2, two places.**
  - The walk shell on the Mac runs `farcast` and the system's own tools from `/usr/bin` and `/bin`: `openssl`, `jq`, `pbcopy`, `pbpaste`, `stat`, `shasum`. None of them reaches a cloud.
  - Cloud Shell runs every `gcloud`, every `kubectl` and every audit read.
  - The Mac runs no `gcloud` or `kubectl` and reads no kubeconfig. It holds no service-account key at any time.
  - `GOOGLE_APPLICATION_CREDENTIALS` names a decoy file that does not exist and must never be read (WP.2).
- **T3, credentials.**
  - No Application Default Credentials, ever. `install --credentials` is gone, and the flag parser refuses it, exit 2. No key route is used here.
  - Cloud Shell runs only as the operator's FarCast account, checked by eye before each paste, never a work account.
  - Never print a token. Never run `gcloud auth print-access-token`, even with its output redirected: zsh's MULTIOS still pipes it.
  - The walk shell has no `GODEBUG`, no proxy variable, no `KUBECONFIG`, no `CLOUDSDK_*` variable, and no `GOOGLE_*` variable but the decoy. farcast refuses an `http2debug` setting (`farsight/cli/internal/kube/transport.go:84-89`) [read].
  - Another `gcloud auth login` on the Mac, for other work, does not touch the walk if it is another configuration and never ADC. It is never done in the walk's Cloud Shell (M2's deviation 34).
- **T4, who does what.**
  - **The agent:**
    - WP.1 to WP.4, WP.6 and WP.8;
    - every non-interactive farcast line, the billable ones only within what G0b approved;
    - writing every Cloud Shell block, each into its own file in the walk directory, and putting it on the clipboard with `pbcopy`, by T5's clipboard line, before each paste;
    - writing each of the operator's walk-terminal lines, as a step shows it, into `<step>.op.zsh` in the walk directory, after a first line `source ./walk.zsh`, as `step.zsh` and `clip.zsh` have, so that the operator's lines have the helpers, `digest` among them. The operator runs it with `source ./<step>.op.zsh`, so the file is what ran;
    - reading Cloud Shell's output from the clipboard, through a filter (below).
  - The agent never reads the walk terminal's screen, in the app's Terminal panel or otherwise: it shows the project, the reader's email, principals, the bucket and the registry path. It learns what ran only from the tee'd `<step>.err`, `<step>.out` and `<step>.exit` files, through T5's helpers. If the operator wants a second look, the operator reads the screen and relays only exits, counts and states.
  - **The operator:**
    - in option (b), creating the project and linking its billing, before WP.7;
    - every Cloud Shell paste and its `y`, then copying its output to the clipboard and typing `copied` in the chat;
    - `source ./walk.zsh` in the walk terminal once it opens (WP.4), which the agent cannot type there;
    - running each walk-terminal line from its `<step>.op.zsh`;
    - every typed answer in the walk terminal:
      - `install`'s line, pasted at its prompt from the clipboard;
      - the cost question;
      - `reader grant`'s first run, and its second run's `--confirm`;
      - `storage deploy --grant-bucket`'s `--confirm`;
    - accepting the toolchain's two digests;
    - Little Snitch.
  - The agent offers to make console changes in the built-in browser, one explicit yes per change: Data Access, if G0a chose it (W1.0, W6.4). If the console asks for a password, the operator signs in again, and the agent continues read-only.
  - The agent never types into Cloud Shell.
  - **Cloud Shell's output never enters the chat.** It holds the project, the `s1` line, the question's `(project …)`, and the shell's echo of the pasted block, with the account emails, the anchors and the IDs [inf for the echo]. The operator copies it to the clipboard only, and types `copied` in the chat. The agent, by T5's clipboard line, keeps only the step's lines in a 0600 file, prints them, and clears the clipboard:
    ```bash
    pbpaste | grep -E '^<tag> ' > <step>.cs; chmod 600 <step>.cs; cat <step>.cs; pbcopy </dev/null
    ```
    - The agent's own blocks tag every line: `b` (WP.7 and W6.4), `d` (W1.2's network check), `n` (W2.1), `k` (W4.2), `p` (W4.6), `a1` (W5.1), `a2` (W5.2) and `a3` (W5.3).
    - A line counted with `uniq -c` gets its tag in front of the count, `| sort | uniq -c | sed 's/^ */<tag> /'`, the tag left out of what is counted: `uniq -c` puts the count, right-aligned, before the line, and a tag behind it would not pass the filter (W5.1) [read: tried, 2026-12-19].
    - A farcast block's lines have no tag, so the filter is its fixed labels, `walk.zsh`'s `$SBLABELS` (WP.2). It keeps every `<label>: <state>` line, the ending and the stops, and never the `s1` line or the question.
    - A step that wants the `s1` line takes it by its prefix into its own 0600 file, before the clipboard is cleared, and never prints it (W1.2).
  - **Before every paste, a re-paste included,** the agent puts the block on the clipboard again from its kept file, by T5's clipboard line: `block <file> <TAG> | pbcopy` for a farcast block, `cat <file> | pbcopy` for its own. Then it checks, by the same line, printing only the answer: `clipof block <file> <TAG>`, or `clipof cat <file>`. The operator's copy of the last output has replaced the clipboard, so a re-paste never takes what the clipboard holds.
- **T5, output.**
  - The agent never moves its own shell. It makes the walk directory with `mktemp -d` and uses its path by value. The path is never recorded.
  - Each step's lines go into `step.zsh` in the walk directory, after a first line `source ./walk.zsh`, and run in a subshell. The name and the project id come from the walk directory's 0600 files (M2's deviation 17):
    ```bash
    (cd <the walk directory> && env -i HOME="$HOME" TMPDIR="$TMPDIR" INSTANCE="$(cat instance)" PROJECT="$(cat project)" \
      FARCAST_CONFIG_HOME="$PWD/config" GOOGLE_APPLICATION_CREDENTIALS="$PWD/decoy/adc.json" \
      PATH="$PWD/bin:/usr/bin:/bin" zsh -f ./step.zsh </dev/null)
    ```
  - **The clipboard line.** A line that uses `pbcopy` or `pbpaste` runs without `env -i`, so that it reaches the login session's pasteboard, and still with `walk.zsh`'s helpers and `/usr/bin`'s and `/bin`'s tools alone. The agent writes it into `clip.zsh` in the walk directory, after a first line `source ./walk.zsh`, and runs:
    ```bash
    (cd <the walk directory> && INSTANCE="$(cat instance)" PATH=/usr/bin:/bin zsh -f ./clip.zsh </dev/null)
    ```
    - Every step below that says "by T5's clipboard line" means this form. Its paths are relative to the walk directory: `block w1.out END_OF_SETUP | pbcopy`. No farcast line runs this way.
    - `zsh -f` reads no profile. The agent's own shell loads the user's profile, which may define functions or aliases for the tools the helpers call and puts other directories before `/usr/bin`: on 2026-12-19 it defined `grep` and `diff` as functions. `walk.zsh` sourced there gave the same answers on sample text that day, but no step relies on it.
    - No helper reads the environment `env -i` removes: they read their arguments, the working directory, and `$INSTANCE` (`readerrec` alone).
  - **Stdin is `/dev/null`.** farcast counts it as a terminal, since it is a character device (`farsight/cli/internal/cli/prompt.go:15-25`) [read]. So a line that would ask reads end of input and stops with `input closed`, exit 1. Every agent line passes `--yes` or `--confirm`, or asks nothing. `toolchain`'s mirror, `storage cp`'s upload and `secret set` ask since M3b.9 and M3b.10, so the agent passes `--yes` there.
  - Every farcast line writes `> <step>.out 2> <step>.err; echo "exit $?"`. Never `2>&1 >/dev/null |`, which MULTIOS still pipes. A `-o json` document is one line, so a count on it is `grep -o … | wc -l`, never `grep -c`. Plans and human texts stay in the walk directory. The agent prints only exits, kinds, counts, states and booleans, and the dates and fixed words named below (`retention`, `rgfail`, W1.3's greps), through `walk.zsh`'s helpers and the steps' own greps.
  - **A kind is read from a `-o json` envelope alone,** by `errkind`. A human run prints `farcast: <message>` on stderr and no kind (`farsight/cli/internal/output/output.go:85-100`) [read]. So the agent's `--confirm` lines run with `-o json`. Where a human run's failure is to be recorded, the step names the fixed words to look for, and a grep or a helper prints only those (W1.3's branches; `rgfail`, W3.2), never the message.
  - **Long agent lines run in the background.** A foreground Bash call stops at 2 minutes by default and at 10 at most, and a call that reaches its limit can be killed, farcast with it, mid-write [inf]: a `release` killed in its cluster wait keeps the record at `deleting`, with no `cloud_deleted` mark, and needs a rerun (`farsight/cli/internal/cli/release.go:344-356`) [read]. So each agent line that can take more than a minute or two runs alone, in a background call (`run_in_background`), from its own file `<step>.zsh` rather than `step.zsh`, which the next step rewrites, with the same first line `source ./walk.zsh` and in the same `env -i` form:
    ```bash
    date +%s > t.<step>; farcast … > <step>.out 2> <step>.err; echo "exit $?" > <step>.exit
    ```
    - The agent waits for the call's notification. It never polls, never sets a foreground timeout in its place, and runs no other farcast line until the call has ended. Then it reads `<step>.exit` and runs the step's checks as the next step; `mins <step>` prints the whole minutes from `t.<step>` to the exit.
    - These lines are W3.1's, W4.1's and both of W4.7's `--confirm`, W4.5's mirror, and W6.1's `release`, which T6's unattended branch runs too. `reader grant`'s waits, up to 8 minutes for its cluster read and up to 8 more for its probes, are the operator's, in the walk terminal, which has no such limit (W3.2, W4.3).
    - A background call that ended with no `<step>.exit` was stopped before farcast returned. The line runs again, from its plan where it has one, into new names, `<step>r.*`, so that a file holding a block or a plan is never truncated (W6.1).
  - **A path that holds a name,** the instance's or the second name's, under `config/pending/` or `config/instances/`, reaches `stat`, `ls`, `find`, `grep`, `sed` or `openssl` only behind a test that it exists, `[ -d <path> ]`, which prints `<what>: absent` otherwise. Each of those tools quotes a missing path in its error, on the step's stderr, which the Bash tool shows [read: tried, 2026-12-19]. Steps that run only while the record is known to exist, from W1.4 until W6.1 removes it, need no test for the record's paths.
  - **The operator's interactive lines** send stdout to a file and stderr through `tee`, so that the prompts reach the screen and the agent can read them after: `> <step>.out 2> >(tee <step>.err >&2); echo "exit $?" | tee <step>.exit`. The agent reads those files, never the screen's raw text.
    - A prompt ends in `: ` with no newline (`farsight/cli/internal/cli/prompt.go:77`, `:100`) [read], and the operator's answer is echoed by the terminal, not written to stderr. So in a tee'd `.err` file the text that follows a prompt continues the prompt's line: "Proceed with installation? [y/N]: Provisioning …", "Paste the line …: Refused: …". Such text is counted unanchored, `grep -o '<text>' <step>.err | wc -l`, never with `^`.
  - **The Cloud Shell blocks** are `bash -s <<'END_OF_STEP'` … `END_OF_STEP`. Each one:
    - is self-contained: it defines its own helpers, and its own temporary `KUBECONFIG` under a `mktemp -d` that a trap removes, so an idle reset loses nothing;
    - runs every `gcloud` and `kubectl` call `--quiet </dev/null`, and gives `</dev/null` to anything else that could read stdin, which is the block itself;
    - reads any y/N from `/dev/tty`;
    - prints only labelled counts, kinds, states and booleans, each line starting with a short tag.
  - The agent fills each block's values from the walk directory's 0600 files and from the instance's record, by a script that prints none of them. It never prints a block: a block's bytes go only into a pipe, to `pbcopy` or `shasum`.
- **T6, stops.** A **HARD STOP** records what was seen, then goes to the teardown. Anything else unexpected is a finding: record it, stop, and ask the operator.
  - **Before the cost question's yes,** only free IAM objects, a pending entry and, if W1.0 turned it on, Data Access exist. If `install` still waits at its prompt, the operator presses Ctrl-D. The agent then runs `farcast install --name "$INSTANCE" --abandon --yes > ab0.out 2> ab0.err` as a step, checks and copies its block as W4.10 does, and the operator pastes it until it ends "Teardown complete." with its pool's line `deleted` or `absent`. `pool: kept; it still holds a provider` does not mark the block incomplete, so a paste can delete the accounts and end "Teardown complete." with the pool left (`farsight/cli/internal/setupblock/blocks.go:340-351`; `farsight/cli/internal/setupblock/shell.go:808-818`) [read]; the next paste deletes it once the listing no longer shows a provider that is not DELETED [inf]. The agent puts the block on the clipboard again from `ab0.out` before each paste (T4), and keeps `ab0.out` until W6.4 has passed. The path then ends as the walk's own end does: W6.4, Data Access back and the cloud against the baseline, where only W6.4's expected lines for one setup may differ (none, if the setup never ran) and a leftover is removed by pasting `ab0.out`'s block again; then W6.5 to W6.7. A "no" at the cost question leaves the install pending and verified, exit 0, and is ended the same way.
    - **Where the setup never enabled the IAM API,** the paste ends otherwise. That is so when WP.7 read `b api iam: off` and the setup either never ran (not pasted, or its question not answered `y`) or stopped at its `API iam.googleapis.com` line, the first it enables. The abandon block then prints `project number: read` and `API iam.googleapis.com: not enabled. Stopped before removing anything: …`, and exits 1, having read nothing else (`farsight/cli/internal/setupblock/blocks.go:328-329`; `farsight/cli/internal/setupblock/shell.go:648-651`, `:680-686`) [read]. That line ends the paste: nothing of the setup is in Google. Record it, and do not paste again or enable the API, which the line offers only for a setup that created something.
    - A `not read; kept` for an object the setup never made is, as at W4.10's second paste, a finding against gcloud's `NOT_FOUND` line form [unverified], not a reason to paste again: record it, stop, and ask.
  - **After the yes,** the teardown is W6: `release`, then its block.
    - The one exception is an `install` whose hand-off to its record stopped: `release` refuses a record with a pending install beside it, and the abandon refuses a recorded name (`farsight/cli/internal/cli/release.go:226-228`, `:755-765`; `farsight/cli/internal/cli/installabandon.go:35-37`) [read]. `install --coordinates` finishes it first (W1.3's branch).
    - A question to the operator that goes unanswered for 2 hours after the yes ends the walk: the agent goes to W6 and runs W6.1 itself, as a background call (T5), which ends the billing, keeps `w6-1.out` and puts its block on the clipboard. The pastes and the console changes wait for the operator. G0b's yes covers this.
  - A held first dial shows as an EOF or a timeout, not as a refusal (WP.5). The operator allows it, for that destination only, and the step runs again from its plan.
- **T7, Cloud Shell.**
  - Its session resets when idle. The blocks are self-contained, so nothing needs pasting again but the block that was cut off.
  - A list that failed counts nothing: each block prints `not read`, never 0, for a read that failed. M3a found list calls answering 0 while an API was off (its deviation 30), so every block reads the APIs first.
  - A large paste may make the browser ask whether to paste many lines. The operator confirms.
  - Each block is copied exactly, from its first line to its closing tag. A setupblock block reads its y/N from `/dev/tty`, and text left after the tag could be read as the answer.
  - Type a lowercase `y` alone: any other answer stops a farcast block with `Nothing was changed.` (`farsight/cli/internal/setupblock/shell.go:231-235`) [read].
- **T8, zsh and the terminal.**
  - An instance path is written `"${INSTANCE}:walk/…"`, with the braces: zsh reads a bare `$INSTANCE:w…` as a modifier.
  - Ctrl-C does not leave `install`'s line prompt, which does not watch the context [inf, `farsight/cli/internal/cli/install.go:695-712`]. Ctrl-D does.
  - Never press Ctrl-C during `install` once the line was given. After the yes it cancels the cluster wait and records `error`, while the cluster bills until `release` deletes it; only `release` and a new setup get past such a record (backlog B82) [inf for Ctrl-C]. Through `tee` it can also break farcast's stderr [inf].

---

## G0a. The walk's choices (no spend)

Before any step that names the project or changes it, the agent presents these. The operator answers in the session that walks. Record the answers and G0a's date.

1. **The project.**
   - **(a) The M2 walk's project,** in the operator's own organization. Its baseline is known from 2026-11-24 ([M2's Results](adr-0023-m2-walk.md#results), W6.3):
     - billing linked;
     - container, compute, artifactregistry, cloudresourcemanager, storage, IAM and IAM Credentials on; STS, orgpolicy, gkehub and anthos off;
     - firewall rules 4, so the default network is there [inf];
     - service accounts 2. One of them is M2's installer account, which keeps its four role bindings and has no key;
     - one DELETED pool from W-FED, reserved until about 2026-12-24 [unverified].

     The setup block would enable only STS.
   - **(b) A fresh project in the operator's organization,** the plan's default. The operator creates it and links its billing, by the step *Option (b) only, the fresh project*, right before WP.7. It needs billing linked, since enabling container and artifactregistry is believed to need it [unverified]. The setup enables all seven of its APIs. Enabling container is believed to bring in compute, the default network and the default compute account [unverified]. The counts may then read "not read in full" right after IAM comes on [inf]. G0a also says whether W6.7 keeps the project or shuts it down.
2. **The region:** `us-central1` (the default, M2's, and the pricing model's), or another. `install` never checks the region before `CreateCluster` (`farsight/cli/internal/cli/install.go:558-566`) [read]. A typo or a location policy fails only after the yes, so WP.7 reads the effective `gcp.resourceLocations`. Every command below writes `us-central1`. Another region replaces it everywhere, `install` prints a pricing caveat in its result (`farsight/cli/internal/cli/install.go:1573`; `farsight/cli/internal/cli/pricedregion.go:37-50`) [read], and the registry host in WP.5 changes.
3. **Q13:** walk under the `farcast-` bucket prefix, which the writer's storage condition names, with every other mark as the design's D3 lists them. Or answer Q13 first, which changes the code, and so the walked commit, before the walk.
4. **Little Snitch:** prompts allowed as each host is first dialled (the operator's preference), with EOF-then-rerun as the rule; or rules made at WP.5. Either way `oauth2.googleapis.com`, `cloudresourcemanager.googleapis.com` and `sts.googleapis.com` are denied, and a prompt for any of them is a finding.
5. **Data Access audit logs** for the walk's span: Admin Read, Data Read and Data Write for Artifact Registry and Cloud Storage, and optionally STS and IAM, as M3a did. They show what the reader's reads record under delegation (the design's §24 and §25). This is a project configuration change: made at W1.0, right after G0b's yes and after WP.7's baseline, and put back at W6.4, before the cloud is compared with the baseline. Its ingestion is [inf] free at this volume. Without it, W5 reads Admin Activity alone, which is all the design's §7 asks.
6. **The optional steps:**
   - **W1.3's pending read:** while the cost question waits, the operator holds the answer until the agent has read `instances`, which shows the pending listing at `verified` (the design's §25). A minute, before anything bills;
   - **W4.10:** a second pending install, its setup pasted in full, then `install --abandon`, its teardown block pasted. Free IAM objects only, and one more pool ID reserved for about 30 days [unverified]. It runs in W4.6's wait. The second name is chosen here, reaches the walk directory's 0600 file `name2` at WP.2 as item 10 chooses, and is never recorded or written into a command line;
   - **the second pastes** of the release block (W6.3) and of the abandon block (W4.10). Free, and recommended: after `project number: read`, which every teardown prints first (`farsight/cli/internal/setupblock/shell.go:239-248`) [read], every line should read `absent`, which walks the describe of a soft-deleted pool, a deleted account's `NOT_FOUND` line, and a deleted account's `get-iam-policy` (the design's §17). A soft-deleted provider's describe is not walked: once the pool reads DELETED, each block marks its providers absent without describing them (`farsight/cli/internal/setupblock/shell.go:692-736`) [read];
   - **ADR 0019's checklist** as W5.4: about 20 minutes, no cost beyond instance time;
   - **fallback 3,** only if wanted and allowed ([Not walked here](#not-walked-here)).
7. **The cost limit:** `--cost-limit 100`, as on the M1, probe and M2 walks. It is above the modelled floor, so no floor warning is expected [inf].
8. **The real-API suite,** before G0b, by its own runbook and approval. It costs no cloud and is not part of this walk.
9. **The operator's word** that the Mac holds no service-account key. M2's installer key was deleted in Google and on the Mac on 2026-11-24 (M2's W6.2). WP.8 checks what it can.
10. **What reaches the session transcript.** T4 keeps Cloud Shell's output and the walk terminal's screen out of it. Two paths stay open:
    - the console pages the agent drives in the built-in browser (W1.0, W6.4), which show the project and its settings;
    - the instance name, the project id and W4.10's second name, if typed in the chat.

    So G0a also chooses how those values reach the walk directory: typed in the chat, as on M2's walk; or written by the operator at WP.2, so none is typed in the chat. Then the agent opens a Terminal tab with one line that reads them all, `(cd <the walk directory> && umask 077 && read -r p && printf '%s\n' "$p" > project && read -r i && printf '%s\n' "$i" > instance)`, with W4.10 `&& read -r n && printf '%s\n' "$n" > name2` before its closing parenthesis, and the operator types the project id, then the name, and with W4.10 the second name, each followed by Return [read: tried on sample text, 2026-12-19]. One line serves them all because the agent cannot type again in a tab the operator has typed in. For the same reason that tab is not the walk terminal: WP.4 opens a new one.

The cost is shown here for information. The yes to spend is G0b's.

---

## WP. Setup on the dev Mac and in Cloud Shell (no cloud spend)

**WP.1, the commit (agent).** From a clean tree in the checkout: `./check.sh`, in the background, since it takes over 20 minutes [inf: M3b.14's run had the `cli` package alone at 1,351 s, the design's §27].
- **Record:** the commit; the summary line; `git status --porcelain | wc -l` before and after, each 0.
- The walked commit may be a later one that adds this runbook. `git diff --stat a2b2c9e <the commit> -- . ':!docs'` should be empty. Otherwise the steps are read again against what changed.

**WP.2, the walk directory and its helpers (agent).**
- `mktemp -d` makes the walk directory, 0700, outside any checkout.
- In it, make `bin/` and `decoy/` (0700, left empty).
- `instance` and `project` (0600) hold G0a's name and the project id, and with W4.10 `name2` (0600) the second name: written by the agent from the chat, or by the operator, as G0a's item 10 chose. Every line reads `name2` as `"$(cat name2)"`, never the name itself. Do not make `config/`: farcast makes it 0700, and refuses a 0755 one (`config.Dir.CheckPerms`).
- `GOOGLE_APPLICATION_CREDENTIALS` names `decoy/adc.json`, which never exists. farcast neither unsets nor refuses it (`farsight/cli/internal/cli/cli.go:84-95`) [read]. The guarantee is structural: no farcast file sets `Ambient`, the one route to ADC (the design's §16, M3b.4).
  - What the decoy shows: no farcast run created anything in `decoy/`, and no command failed for want of the file (`ls -A decoy | wc -l` stays 0).
  - What it cannot show: an open that failed silently. That is WP.5's job: no dial of `oauth2.googleapis.com`.
- `walk.zsh`: M2's helpers but `resets`, `sections` widened, and the new ones. Each prints kinds, counts or states, never a name, ID or principal:
  ```bash
  digest()   { grep -o '"digest":"sha256:[0-9a-f]*"' "$1" | head -1 | cut -d'"' -f4; }
  blocked()  { if grep -q '"blocked":\[\]' "$1"; then echo 'blocked: none'; else grep -o '"blocked":\[{"kind":"[a-z_]*"' "$1" | cut -d'"' -f6; fi; }
  errkind()  { grep -oE '"code":[0-9]+,"kind":"[a-z_]+"\}\}$' "$1" | tr -d '{}"'; }
  grant()    { grep -o "\"type\":\"grant\",\"name\":\"$2\"[^}]*" "$1" | grep -oE '"(state|shared)":"[a-z]*"|"apply":[a-z]*' | tr -d '"'; }
  sections() { grep -o '"sections":{.*' "$1" | grep -oE '"(spend|apps|policy|network|seal|identity)":\{"read":(true|false)(,"skipped":"[a-z_]*")?(,"error":\{"kind":"[a-z_]*")?' | tr -d '{"'; }
  reader()   { grep -o '"reader":"[a-z_]*"' "$1" | tr -d '"'; }
  writes()   { grep -o '"type":"write"' "$1" | wc -l | tr -d ' '; }
  apps()     { grep -oE '"name":"[a-z0-9-]+","image":"[^"]*@sha256:[0-9a-f]{64}"' "$1" | cut -d'"' -f4 | sort | uniq -c; }
  routes()   { grep -oE '"routes":\{"reader":"[a-z_]*","writer":"[a-z_]*"\}' "$1" | tr -d '{}"'; }
  providers(){ grep -oE '"providers":\{"read":(true|false)(,"known":[0-9]+,"unknown":[0-9]+)?' "$1" | tr -d '{"'; }
  anchor()   { grep -oE '"anchor":"[a-z_]*"' "$1" | tr -d '"'; }
  alerts()   { grep -oE '"kind":"[a-z_]+","severity":"[a-z]+"' "$1" | cut -d'"' -f4 | sort | uniq -c; }
  pending()  { grep -oE '"kind":"[a-z_]+","state":"[a-z_]+"' "$1" | cut -d'"' -f4,8 | tr '"' ' '; }
  route()    { grep -o '"type":"identity_route","writer":"[a-z_]*"' "$1" | cut -d'"' -f8; }
  rgrants()  { grep -oE '"type":"reader_grant","resource":"[a-z]+"' "$1" | cut -d'"' -f8 | sort | uniq -c; }
  readerrec(){ sed -n '/^reader:/,/^[a-z_]*:/p' "config/instances/$INSTANCE/metadata.yaml" | grep -oE '^  (granted_at|scope|repository|bucket):' | tr -d ' :'; }
  block()    { sed -n "/^sh -s <<'$2'\$/,/^$2\$/p" "$1"; }
  bcheck()   { local w; w=$(grep -oE 'sha256 [0-9a-f]{64}' "$1" | head -1 | cut -d' ' -f2); if [ -n "$w" ] && [ "$(block "$1" "$2" | shasum -a 256 | cut -d' ' -f1)" = "$w" ]; then echo 'digest matches: yes'; else echo 'digest matches: no'; fi; }
  oneline()  { awk '{n=NF} END{print NR " line(s), " n " fields"}' "$1"; }
  clipof()   { if [ "$(pbpaste | shasum -a 256)" = "$("$@" | shasum -a 256)" ]; then echo 'clipboard: the block'; else echo 'clipboard: not the block'; fi; }
  dirmodes() { local d; for d in "$@"; do printf '%s acl entries %s\n' "$(stat -f '%Sp' "$d")" "$(ls -led "$d" | sed 1d | wc -l | tr -d ' ')"; done; }
  fileacls() { find "$1" -type f -exec ls -le {} + | grep -cE '^ +[0-9]+: '; }
  mins()     { echo "minutes: $(( ($(stat -f %m "$1.exit") - $(cat "t.$1")) / 60 ))"; }
  retention(){ grep -oE 'until about [0-9]{4}-[0-9]{2}-[0-9]{2}' "$1" | cut -d' ' -f3 | awk 'BEGIN{split("audit-log system-logs metrics",k," ")} {print k[NR] " until " $0}'; printf 'workload output may be among them: %s\n' "$(grep -c '^               this instance was not verified as system-only logging' "$1")"; }
  rgfail()   { awk '/its RBAC applied, and its grant on gs:\/\// {print "grant on the bucket: failed"; next}
    /its RBAC applied, and its grant on / {print "grant on the repository: failed"; next}
    /reader was granted gs:\/\/.* and still cannot read it after / {print "probe of the bucket: timed out"; next}
    /reader was granted .* and still cannot read it after / {print "probe of the repository: timed out"; next}
    /reader was granted gs:\/\/.*, and its read of it failed: / {print "probe of the bucket: failed"; next}
    /reader was granted .*, and its read of it failed: / {print "probe of the repository: failed"; next}
    match($0, /may (create deployments|get secrets|patch deployments\/scale|list secrets in every namespace|list pods in kube-system)/) {print "review: " substr($0, RSTART, RLENGTH); next}' "$1"; }
  SBLABELS='^(API [a-z.]+|project number|project policy|Workload Identity counts?[^:]*|pool|providers?|accounts|(reader|writer|node) (provider|account|binding|account binding|account policy|grant roles/[A-Za-z.]+)): |^(Setup|Teardown) (not )?complete|^Stopped|^Nothing was changed'
  ```
  - `$SBLABELS` is every label a farcast block prints (`farsight/cli/internal/setupblock/shell.go:239-248`, `:272-281`, `:287-298`, `:309-474`, `:538-623`, `:648-651`, `:713-834`; `farsight/cli/internal/setupblock/counts.go:148-154`; `farsight/cli/internal/setupblock/blocks.go:345-349`, `:412`) [read]. A label names a role, an account kind, an API or a role name, never an ID. It keeps no `s1` line and no question, which opens `Create` or `Remove` and names the project.
  - `world` has six sections since M3b.12: `identity` is read as the reader on the certificate route (`farsight/cli/internal/cli/worlddoc.go:186-196`) [read].
  - `reader` prints two lines on `instances`: the state, then the reader's route.
  - `routes` and `providers` keep their object's name: `routes:reader:certificate,writer:certificate`, `providers:read:true,known:2,unknown:0` (`farsight/cli/internal/cli/identity.go:1070-1072`; `farsight/cli/internal/cli/worlddoc.go:230-241`) [read].
  - `alerts` matches only alert objects, whose `kind` is followed by `severity` (`farsight/cli/internal/cli/worlddoc.go:427-433`) [read].
  - `mins` reads a background line's two time files (T5). `retention` prints, of `release`'s result on stdout, only the three dates its `cloud logs:` lines name, in the order the code prints them, the audit log's, the system logs' and the metrics', and whether the line saying the applications' output may be among them is there (`farsight/cli/internal/cli/release.go:1333-1348`, `:919-932`) [read]: a date, never a name. `rgfail` prints, of a human `reader grant`'s stderr, only which of its grant, probe and review failures it holds, and of which resource, by fixed words (`farsight/cli/internal/cli/readergrant.go:79-82`, `:99-103`, `:130-141`; `farsight/cli/internal/cli/googlecreds.go:121-127`) [read]: never the target, the reader or Google's words.
  - `dirmodes` prints, per directory and never its name, `stat`'s mode bits and the count of ACL entries `ls -led` lists under it. macOS's `ls` marks a file holding both an ACL and an extended attribute with `@` alone, not `+`, so the first line's `+` would miss such an ACL; the entry lines do not [read: tried on the dev Mac, 2026-12-19]. `fileacls` counts the ACL entry lines of every file under a directory.
  - Every JSON helper above, `block`, `bcheck`, `oneline`, `readerrec`, `dirmodes`, `fileacls`, `mins`, `retention`, `rgfail` and `$SBLABELS` gave the answers the steps below expect on 2026-12-19, on the code's own JSON vectors (`farsight/cli/internal/cli/testdata/`) and on sample blocks, outputs and Cloud Shell text written in the shapes the code prints, under `zsh -f` with `/usr/bin` and `/bin` [read: tried].
  - Every setupblock block opens `sh -s <<'TAG'` and ends with the tag line, `END_OF_SETUP` for the setup and `END_OF_STEP` for a teardown (`farsight/cli/internal/setupblock/shell.go:41-44`, `:202-226`) [read]. Its SHA-256 is over exactly that text, tag line and its newline included (`farsight/cli/internal/setupblock/shell.go:22-25`, `:195`) [read], and `install`, `release` and the abandon print the text as it is (`farsight/cli/internal/cli/installsetup.go:292-294`; `farsight/cli/internal/cli/release.go:1354-1356`; `farsight/cli/internal/cli/installabandon.go:111-112`) [read]. So `bcheck` compares `block`'s bytes with the first `sha256 <hex>` its file holds: `install`'s header (`farsight/cli/internal/cli/installsetup.go:220-224`), or the `teardown:` line of `release` and of the abandon (`farsight/cli/internal/cli/release.go:515`; `farsight/cli/internal/cli/installabandon.go:66`) [read]. That `sed` reproduces those bytes exactly held on sample files of that shape [read: tried, 2026-12-19].

**WP.3, the release farcast (agent).** As M2's WP.3, from the checkout's root, in a subshell, with no `FARCAST_` variable:
```bash
(cd <the checkout> && GOWORK=off GOTOOLCHAIN=go1.27.4 GOPROXY=off GOFLAGS=-mod=vendor \
  go run ./farsight/cli/cmd/farcast-release build -targets darwin/arm64 -out <the walk directory>/rel)
(cd <the walk directory>/rel && wc -l < SHA256SUMS && shasum -a 256 -c SHA256SUMS | grep -c ': OK$')
shasum -a 256 <the walk directory>/rel/SHA256SUMS
go version -m <the walk directory>/rel/farcast-darwin-arm64 | grep -E -- '-tags=|vcs\.(revision|modified)'
cp <the walk directory>/rel/farcast-darwin-arm64 <the walk directory>/bin/farcast
cmp <the walk directory>/rel/farcast-darwin-arm64 <the walk directory>/bin/farcast && echo same
```
- **Expect:** the OK count equal to the line count; `-tags=farcast_embedded`; WP.1's commit; `vcs.modified=false`; `same`.
- **Record:** the OK count, the sha256 of `SHA256SUMS`, the revision and `vcs.modified`.
- **Stop:** another revision, or a modified tree.

**WP.4, the walk shell, which is also the operator's walk terminal.**
- **Agent,** as a step (T5):
  ```bash
  command -v kubectl gke-gcloud-auth-plugin gcloud go gofmt | wc -l
  env | grep -iE '^(godebug|google_[a-z0-9_]*|https?_proxy|all_proxy|no_proxy|kubeconfig|cloudsdk_[a-z0-9_]*)=' | cut -d= -f1
  ls -A decoy | wc -l
  farcast -o json version > version.json 2> version.err; echo "exit $?"
  grep -o '"name":"[a-z]*","go":"[^"]*","manifest":"sha256:[0-9a-f]*"' version.json
  ```
  - **HARD STOP** if the first count is not 0.
  - **Stop** if the second line prints anything but exactly `GOOGLE_APPLICATION_CREDENTIALS`, or the third count is not 0. The `[a-z0-9_]*` after `google_` and `cloudsdk_` matters: M2's pattern (`docs/runbooks/adr-0023-m2-walk.md:140`, which only counted, with no decoy set) put the `=` right after them, so it matched only variables named exactly `GOOGLE_` or `CLOUDSDK_`, and would print nothing for the decoy or for `CLOUDSDK_CONFIG`.
  - **Expect:** four components, each `go1.27.4`.
  - **Record:** that nothing resolved; the variable list; each manifest's first 12 hex.
- **The walk terminal.** The agent opens it in a new tab of the app's Terminal panel, never WP.2's, with the same `env -i` line as T5's, on one line, without `./step.zsh` and `</dev/null`. That line leaves an interactive `zsh -f` running in the tab, where the agent can type nothing more. So the operator types `source ./walk.zsh` there first, and then runs `command -v kubectl gke-gcloud-auth-plugin gcloud go gofmt`, which prints nothing. Every `<step>.op.zsh` sources `walk.zsh` again (T4). The agent never reads this tab (T4). Closing the tab after W6.6 is left to the operator.

**WP.5, the outbound firewall (operator).** Little Snitch, per binary, for `<the walk directory>/bin/farcast`, each rule for its destination only, as G0a chose (prompts as they come, or rules now). The hosts the certificate route dials:
- **STS's mTLS token endpoint,** `sts.mtls.googleapis.com:443`, and **IAM Credentials,** `iamcredentials.googleapis.com:443` (`farsight/cli/internal/kube/federated.go:45`, `:50`) [read]: every role's token, from `install`'s verification on;
- **IAM's API host,** `iam.googleapis.com:443`: `install`'s read-back, and `world`'s identity section;
- `container.googleapis.com:443`: `install`'s `Validate`, then the cluster's create, reads and delete;
- `artifactregistry.googleapis.com:443`, and the registry's `us-central1-docker.pkg.dev:443`: the registry's ensure, grants and delete, and every push;
- `storage.googleapis.com:443`: the bucket, its objects and its grants (`datasphere/internal/providers/gcs/client.go:38-39`) [read];
- `gcr.io:443`: the base image's layers, as the M1 walk found;
- the cluster's DNS endpoint (`*.gke.goog:443`): every cluster call, first at W3.1;
- the carrier's address on port 8443: at the end of W3.1's `--confirm`, and every tunnel read after it;
- for W4.5, the builder's and the fetcher's upstream registries, which [`phase-5-session-a.md`'s S3](phase-5-session-a.md#bring-up) names.

**Never dialled on this route:**
- `oauth2.googleapis.com`: a 2LO mint, on the key routes alone (`farsight/cli/internal/kube/client.go:21`) [read];
- `cloudresourcemanager.googleapis.com`: planck's `ProjectNumber` (`planck/internal/providers/gke/registry.go:306`, `:850`) has one caller, fallback 3's (`farsight/cli/internal/cli/install.go:1349`) [read];
- `sts.googleapis.com`: product code presents its certificate to STS's mTLS host alone (M3a's deviation 2).

A prompt for any of these three is a finding: deny it, record it, stop and ask. A held first dial shows as an EOF or a timeout:
- During `install`'s verification, a held dial is retried under the settle rule.
- A held `Validate` fails once, and is resumed (W1.3).
- After the yes, `container.googleapis.com` is already allowed. A held registry ensure only warns, and `connect` ensures it again (`farsight/cli/internal/cli/install.go:1002-1007`) [read].

**WP.6, the Cloud Shell blocks (agent).** The agent writes the blocks of WP.7 (which W6.4 pastes again), W1.2's network check (option (b) only), W2.1, W4.2, W4.6, W5.1, W5.2 and W5.3 from the spec in each step, as T5 says, each into its own file in the walk directory, from which T4 puts it on the clipboard before each paste. It tests W5's offline first, against a synthetic audit file with `gcloud` stubbed, so that no email reaches the screen (M2's deviation 16), and passes each block's output through T4's filter for its tag, `grep -E '^a1 '`, `'^a2 '` and `'^a3 '`, so that a line the filter would drop shows as missing. The file holds an entry that names a role ID outside `serviceAccountDelegationInfo`, for W5.1's `role-id-anywhere` column. W5.1's block is tested with its narrowings too. Each block's `gcloud` spellings are [unverified] until it has run in Cloud Shell. Nothing is pasted at WP.6.

**Option (b) only, the fresh project (operator), before WP.7.** Both acts are free [inf: a project and a billing link bill nothing until a service is used], and G0a's choice of (b) is their approval.
- The operator creates the project in the console, in the operator's own organization, under the organization or a folder, with the project id in the walk directory's `project`, and checks the account by eye first. If Google refuses that id, as taken or reserved, the operator picks another, and it replaces `project` the way G0a's item 10 chose: from the chat, or typed by the operator in a new Terminal tab whose one line reads it. The agent then writes WP.6's blocks again, which carry the id.
- The operator links the billing account G0a's cost is meant for, on the project's Billing page.
- The agent does neither in the built-in browser: those pages name the organization and the billing account, which would reach the transcript (G0a's item 10).
- **Record:** created: yes, under the organization or a folder, in words; billing linked: yes. Never the id, the organization or the billing account. WP.7's `b billing enabled` line then reads the link.

**WP.7, the baseline (operator, Cloud Shell),** in the project G0a chose. One paste. The operator copies its output to the clipboard (T4), and the agent keeps its `b ` lines, by T5's clipboard line: `pbpaste | grep '^b ' > base.txt; chmod 600 base.txt; cat base.txt; pbcopy </dev/null`. W6.4 pastes the same block and compares. The block, with the project id filled in:
```bash
bash -s <<'END_OF_STEP'
set -u
PROJECT='<the project id>'
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
g() { gcloud "$@" --quiet </dev/null 2>/dev/null; }
n() { local o; if o=$(g "$@" --project="$PROJECT" --format='value(name)'); then printf '%s\n' "$o" | grep -c .; else echo 'not read'; fi; }
D="@$PROJECT.iam.gserviceaccount.com"
if g services list --enabled --project="$PROJECT" --format='value(config.name)' >"$T/apis"; then
  for a in iam iamcredentials sts cloudresourcemanager container artifactregistry storage compute orgpolicy gkehub anthos; do
    if grep -qx "$a.googleapis.com" "$T/apis"; then echo "b api $a: on"; else echo "b api $a: off"; fi
  done
else echo 'b api: not read'; fi
echo "b res clusters: $(n container clusters list)"
echo "b res repositories: $(n artifacts repositories list --location=us-central1)"
echo "b res buckets: $(n storage buckets list)"
for r in forwarding-rules addresses target-pools disks instances firewall-rules health-checks http-health-checks backend-services network-endpoint-groups networks; do echo "b res $r: $(n compute $r list)"; done
echo "b res instance-groups unmanaged: $(n compute instance-groups unmanaged list)"
echo "b res instance-groups managed: $(n compute instance-groups managed list)"
echo "b res instance-templates: $(n compute instance-templates list)"
if o=$(g compute networks list --project="$PROJECT" --format='value(name)'); then echo "b res default network: $(printf '%s\n' "$o" | grep -cx default)"; else echo 'b res default network: not read'; fi
echo "b iam pools: $(n iam workload-identity-pools list --location=global)"
if g iam workload-identity-pools list --location=global --show-deleted --project="$PROJECT" --format='value(state)' >"$T/ps"; then
  echo "b iam pools by state: $(sort "$T/ps" | uniq -c | awk '{printf "%s %s; ", $2, $1} END{if (NR == 0) printf "none"}')"
else echo 'b iam pools by state: not read'; fi
if g iam workload-identity-pools list --location=global --show-deleted --project="$PROJECT" --format='value(name.basename())' >"$T/pn"; then
  : >"$T/pv"
  while read -r P; do g iam workload-identity-pools providers list --workload-identity-pool="$P" --location=global --show-deleted --project="$PROJECT" --format='value(state)' >>"$T/pv" || echo NOT_READ >>"$T/pv"; done <"$T/pn"
  echo "b iam providers by state: $(sort "$T/pv" | uniq -c | awk '{printf "%s %s; ", $2, $1} END{if (NR == 0) printf "none"}')"
else echo 'b iam providers by state: not read'; fi
if g iam service-accounts list --project="$PROJECT" --format='value(email)' >"$T/sa"; then
  echo "b iam accounts: $(awk -v d="$D" '$0!=""{if (substr($0,length($0)-length(d)+1)==d) a++; else o++} END{printf "project %d, other %d", a, o}' "$T/sa")"
  k=0; ku=0; pp=0; am=0; dm=0; pu=0
  while read -r A; do
    if o=$(g iam service-accounts keys list --iam-account="$A" --managed-by=user --project="$PROJECT" --format='value(name)'); then k=$((k + $(printf '%s\n' "$o" | grep -c .))); else ku=$((ku + 1)); fi
    if g iam service-accounts get-iam-policy "$A" --project="$PROJECT" --flatten='bindings[].members' --format='value(bindings.members)' >"$T/ap"; then
      pp=$((pp + $(grep -cE '^principal(Set)?://' "$T/ap"))); am=$((am + $(grep -c '^serviceAccount:' "$T/ap"))); dm=$((dm + $(grep -c '^deleted:' "$T/ap")))
    else pu=$((pu + 1)); fi
  done <"$T/sa"
  echo "b keys user-managed: $k, accounts not read: $ku"
  echo "b iam account policies: pool principals $pp, account members $am, deleted $dm, not read $pu"
else echo 'b iam accounts: not read'; fi
if gcloud projects get-iam-policy "$PROJECT" --format=json --quiet </dev/null >"$T/pol" 2>/dev/null; then
  echo "b policy members: $(jq '[.bindings[]?.members[]?] | length' "$T/pol")"
  echo "b policy project accounts: $(jq --arg d "$D" '[.bindings[]?.members[]? | select(startswith("serviceAccount:") and endswith($d))] | length' "$T/pol")"
  echo "b policy deleted members: $(jq '[.bindings[]?.members[]? | select(startswith("deleted:"))] | length' "$T/pol")"
  echo "b policy pool principals: $(jq '[.bindings[]?.members[]? | select(startswith("principal"))] | length' "$T/pol")"
  echo "b policy conditional bindings: $(jq '[.bindings[]? | select(.condition != null)] | length' "$T/pol")"
  for r in container.admin artifactregistry.admin storage.admin iam.serviceAccountUser container.clusterViewer iam.workloadIdentityPoolViewer container.defaultNodeServiceAccount; do
    echo "b policy role $r: $(jq --arg r "roles/$r" '[.bindings[]? | select(.role == $r) | .members[]?] | length' "$T/pol")"
  done
  echo "b da project: $(jq -r '[.auditConfigs[]? | .service + " " + ([.auditLogConfigs[]?.logType] | join(","))] | if length == 0 then "none" else join("; ") end' "$T/pol")"
else echo 'b policy: not read'; fi
g projects get-ancestors "$PROJECT" --format='value(type,id)' | while read -r K I; do
  case $K in folder) c="resource-manager folders" ;; organization) c="organizations" ;; *) continue ;; esac
  if gcloud $c get-iam-policy "$I" --format=json --quiet </dev/null >"$T/anc" 2>/dev/null; then
    echo "b da $K: $(jq -r '[.auditConfigs[]? | .service + " " + ([.auditLogConfigs[]?.logType] | join(","))] | if length == 0 then "none" else join("; ") end' "$T/anc")"
  else echo "b da $K: not read"; fi
done
for c in gcp.resourceLocations iam.disableServiceAccountKeyCreation iam.disableServiceAccountKeyUpload compute.skipDefaultNetworkCreation; do
  if gcloud resource-manager org-policies describe "$c" --effective --project="$PROJECT" --format=json --quiet </dev/null >"$T/op" 2>/dev/null; then
    echo "b org $c: $(jq -r 'if .booleanPolicy then "enforced " + ((.booleanPolicy.enforced // false) | tostring) elif .listPolicy then "a list policy, allowed " + ((.listPolicy.allowedValues // []) | length | tostring) + ", denied " + ((.listPolicy.deniedValues // []) | length | tostring) + (if .listPolicy.allValues then ", all " + .listPolicy.allValues else "" end) else "no policy" end' "$T/op")"
  else echo "b org $c: not read"; fi
done
echo "b billing enabled: $(g billing projects describe "$PROJECT" --format='value(billingEnabled)' || echo 'not read')"
echo "b sh: $(basename "$(readlink -f /bin/sh)")"
echo "b awk: $( { awk -W version </dev/null 2>&1; awk --version </dev/null 2>&1; } | grep -oiE 'mawk|gnu awk|busybox' | head -1)"
echo "b gcloud: $(gcloud version --format='value("Google Cloud SDK")' </dev/null 2>/dev/null)"
END_OF_STEP
```
- **Record,** in words, every `b ` line, each on its own:
  - the eleven APIs, on or off. The setup keeps no record of what it enables and no block disables an API (`farsight/cli/internal/setupblock/shell.go:287-300`) [read], so this is the only record of what was off;
  - the resources, the default network, the pools and providers by state, the accounts, the keys, and the account policies' counts. The legacy HTTP health checks, the network endpoint groups and the unmanaged instance groups are information, not a stop: GKE's service controller can make them for a LoadBalancer Service, beside the forwarding rule, target pools, backend services and health checks [unverified], so W6.4 compares them too. So are the managed instance groups and the instance templates, which GKE makes for a cluster's nodes and deletes with it [inf]; a leftover of either bills nothing [inf], and W6.4 would see it;
  - the project policy's counts, and the members of each of the role table's roles;
  - the Data Access configuration of the project and of each ancestor read, as levels (W5's reading of "no entries" depends on it);
  - the four org-policy states, and billing;
  - Cloud Shell's `sh`, `awk` and `gcloud`. The blocks ran only under macOS `/bin/sh`, dash and BWK awk (the design's §17), and Debian's `sh` being dash and its awk mawk is [inf].
- **ADR 0019's precondition** is read from the API states: gkehub and anthos off and no cluster mean no fleet membership and no GKE Enterprise enablement [inf]. The operator accepted that reading on 2026-11-24 (M2's deviation 20). The GKE Hub API is not turned on.
- **Stop:**
  - **a cluster count other than 0:** every cluster in the project shares the Workload Identity pool;
  - **user-managed keys other than 0:** this walk's claim is no key anywhere, and §9 step 1 asks for 0 that stays 0;
  - **a `gcp.resourceLocations` policy:** the operator checks the region against it before G0b;
  - **no default network:** `CreateCluster` names none, so GKE uses `default` (`planck/internal/providers/gke/client.go:264-286`) [read: facts], and it would fail after the yes. The line reads 0 only when the list was read. In option (b) compute is off at WP.7, so it reads `not read`; then `compute.skipDefaultNetworkCreation` enforced is the stop, since enabling compute would make no default network [inf], and W1.2's network check reads the network before the cost question;
  - **billing not enabled.**

**WP.8, the Mac holds no key (agent).** Counts only, with the walk directory as the working directory:
- files in the Downloads folder holding a service-account key, and the search's errors, counted apart: `grep -rlE '"type": *"service_account"' "$HOME/Downloads" 2>wp8.err | wc -l; wc -l < wp8.err`. An error, such as macOS privacy settings refusing the agent's process the folder, makes the first count 0 whether or not a key is there [read: tried on sample text, 2026-12-19]. `wp8.err` quotes paths under the home directory, so only its count is printed;
- whether an ADC file exists, `test -e "$HOME/.config/gcloud/application_default_credentials.json" && echo present || echo absent`;
- `ls -A decoy | wc -l`.

Expect 0 and 0 errors, `absent`, and 0. With any error, the Downloads count is recorded as not read, not as 0. This is evidence beside G0a's word, not a search of the whole Mac. Data Access, a change to the project, waits for G0b's yes (W1.0).

**WP.9, free checks (agent with a web view, or the operator).** The public repository's main holds `manifest/examples/sdk-demo/farcast` and `sdk/go/examples/demo`, and that manifest declares no external host. S3 still names the builder and the fetcher by tag.

---

## G0b. The approval to spend (right before W1.0)

The agent presents the items below and waits for the operator's explicit yes in the session that walks. W1.0, if G0a chose Data Access, changes the project's audit configuration, whose ingestion is [inf] free at this volume; W1.1 to the verification in W1.3 are free. The cost question's yes is the first billable act, and the operator types it only after G0b's yes. With no yes, nothing is shown, made or changed, the agent deletes the walk directory, and the no and its date are recorded. In option (b), the project made before WP.7 stays, free, for the operator to keep or shut down (W6.7).
- **The cost:** under USD 5; about USD 0.6 to 0.9 by the floor model for 2 to 3 hours [inf] (*It is billable*, above).
- **What the walk creates:**
  - **free IAM objects, in the setup's paste:**
    - one pool, and two X.509 providers, each holding its role's one anchor;
    - three service accounts with no display name: the writer, the reader and the node account;
    - the role table's seven grants (`farsight/cli/internal/setupblock/roles.go:85-93`) [read]:
      - the writer: `roles/container.admin`, `roles/artifactregistry.admin`, and `roles/storage.admin` under the `farcast-` bucket condition, on the project; `roles/iam.serviceAccountUser` on the node account alone;
      - the reader: `roles/container.clusterViewer` and `roles/iam.workloadIdentityPoolViewer`;
      - the node account: `roles/container.defaultNodeServiceAccount`;
    - two `roles/iam.workloadIdentityUser` bindings, each role's principal on its own account;
    - any of the seven APIs that were off;
    - with W4.10, the same set again, removed by its teardown;
  - **billable:**
    - one Autopilot cluster, its nodes running as the node account;
    - its registry, with the node account's pull grant and the reader's read grant;
    - its bucket, with the keyholder's uid grant and the reader's two grants;
    - its load balancer, which GKE's service controller makes for the carrier;
    - the builder's uid push grant, added by hand in Cloud Shell;
  - Data Access, if G0a chose it: turned on at W1.0, right after this yes.
- **The teardown:**
  - W6.1's `release --delete-data --yes` deletes the cluster, the registry and the bucket with its objects, for good;
  - W6.2's paste removes the pool, its providers, the grants, the bindings and the three accounts;
  - W6.4 puts Data Access back, then compares the cloud with the baseline.
  - A question to the operator unanswered for 2 hours after the cost question's yes ends the walk: the agent runs W6.1 itself, and the pastes wait for the operator (T6).
- **What the project keeps after it:**
  - Admin Activity for 400 days: the setup's providers with their conditions naming each role ID, and the bindings' deltas naming them (M3a's P8); the controllers' Pod creates with every workload's spec and each build's repository and commit (M2's W5.3); and whatever W5 finds Artifact Registry and Cloud Storage name;
  - logs for 30 days, and metrics for 24 months (ADR 0019);
  - the deleted pool's and providers' IDs, reserved for about 30 days, and the deleted accounts, recoverable for about 30 days [unverified];
  - the APIs the setup enabled, unless W6.5 disables them;
  - in a fresh project kept by W6.7, what enabling container is believed to create [unverified]: compute, the default network and its firewall rules, and the default compute account, which gets Editor on the project unless `iam.automaticIamGrantsForDefaultServiceAccounts` is enforced, as M3a's P9 read it for a project in the organization on 2026-11-23 (WP.7 reads neither that policy nor the account's roles).
- **G0a's choices, restated.**

**Record:** the yes and its date.

---

## W1. The install from the paste (free to its cost question; billable from its yes)

**W1.0, Data Access (agent in the built-in browser; only if G0a chose it).** Right after G0b's yes, and after WP.7 read the baseline's `b da` lines, the agent offers to turn it on in the built-in browser, one yes per change, on IAM & Admin's Audit Logs page: the sub-types G0a chose. The console has no IAM Service Account Credentials row (M3a's deviation 26). If the console asks for a password, the operator signs in again (T4). **Record:** the sub-types turned on. W6.4 puts them back; a stop before the cost question's yes puts them back too (T6).

**W1.1, the fresh install (operator in the walk terminal, then agent).**
- **Operator,** in the walk terminal, `source ./w1.op.zsh`, which the agent wrote (T4) and which holds:
  ```bash
  farcast install --name "$INSTANCE" --project "$PROJECT" --region us-central1 --cost-limit 100 > w1.out 2> >(tee w1.err >&2); echo "exit $?" | tee w1.exit
  ```
  It is a fresh interactive install, the plan's first form. It needs a terminal, which the walk terminal is (`farsight/cli/internal/cli/install.go:380-382`) [read].
  - It draws the IDs, makes this machine's keys under `pending/$INSTANCE/identity`, writes the setup to `w1.out` in one write, records `setup_shown`, and then waits. Its prompt is on the screen: "Paste the line the block printed, or the project number the console steps end with:" (`farsight/cli/internal/cli/install.go:238`, `:695-712`) [read].
  - Nothing is sent to Google before the line comes back [read: facts].
  - No `-v`: at a terminal the progress lines print anyway (`farsight/cli/internal/cli/install.go:723-725`, `:747-749`) [read], and `-v` adds a debug log.
- **Agent,** while it waits, as a step:
  ```bash
  grep -c '^Set up instance ' w1.out; bcheck w1.out END_OF_SETUP
  block w1.out END_OF_SETUP | grep -vF -- "$PROJECT" | grep -c farcast; block w1.out END_OF_SETUP | grep -vF -- "$PROJECT" | grep -c -- "$INSTANCE"
  if [ -d "config/pending/$INSTANCE/identity" ]; then
    dirmodes config config/pending "config/pending/$INSTANCE" "config/pending/$INSTANCE/identity"
    find "config/pending/$INSTANCE" -type f ! -perm 600 | wc -l; fileacls "config/pending/$INSTANCE"
  else echo 'pending entry: absent'; fi
  farcast -o json instances > w1-1i.json 2> w1-1i.err; echo "exit $?"; pending w1-1i.json
  ```
  then, by T5's clipboard line, `block w1.out END_OF_SETUP | pbcopy; clipof block w1.out END_OF_SETUP` (T4).
- **Expect:**
  - 1 header; `digest matches: yes`;
  - lines naming farcast: 1, the storage condition's bucket prefix, the block's one product mark (D11); lines naming the instance: 0 [inf from D3's names; a name of a few letters can match a random ID, or `farcast`, by chance];
  - both counted over the lines that do not name the project: the `PROJECT=` line and the three accounts' emails name it (`farsight/cli/internal/setupblock/shell.go:206`, `:221-224`) [read], so a project id holding `farcast`, or the instance name, would count them too [read: tried on sample text, 2026-12-19];
  - four `drwx------ acl entries 0`: mode bits are farcast's only check, and an ACL would let another account read a 0600 key (H1; `farsight/cli/internal/cli/install.go:148-151`) [read];
  - files not 0600: 0; file ACL entries: 0;
  - `install setup_shown`.
- **Record:** the header count, the digest's match, the two counts, the four modes and ACL counts, the files' two counts, and the pending state.
- **Stop:** an ACL entry, a mode other than `drwx------`, a file not 0600, or a digest that does not match. The operator presses Ctrl-D (T6). `pending entry: absent` means `install` stopped before it made its keys: a finding, with `w1.exit`'s exit recorded.

**W1.2, the setup's paste (operator, Cloud Shell).**
- Check the account by eye, paste the block, and answer the project's question, "Create a workload identity pool, its providers, three service accounts and their roles in this project? (project …) [y/N]", with `y` (`farsight/cli/internal/setupblock/blocks.go:24`) [read]. It may run 3 to 10 minutes: a grant or binding after a new account is retried for up to 210 s (`farsight/cli/internal/setupblock/shell.go:70-100`) [read].
- **Expect,** in order:
  - `API <name>: already enabled` or `enabled`, for each of the seven;
  - `project number: read`;
  - `Workload Identity count 1, bindings that give a Kubernetes workload of this project rights over providers or IAM policies: 0`, then `Workload Identity count 2, accounts of this project holding such rights that a Kubernetes workload can act as: 0`, each ending in `: 0` (`farsight/cli/internal/setupblock/counts.go:148-149`) [read];
  - `Workload Identity counts: both 0`, with no second question;
  - `pool: created`; `reader provider: created`; `writer provider: created`;
  - `writer account: created`, `reader account: created`, `node account: created`;
  - seven `… grant roles/…: added`;
  - `reader binding: added`, `writer binding: added`;
  - `Setup complete.`, then "Paste the next line back where the installer asks for it:", then the line.
- **The operator** copies Cloud Shell's output to the clipboard and types `copied` in the chat, never the text (T4). **The agent**, by T5's clipboard line, takes the line first, then the labelled lines:
  ```bash
  pbpaste | grep -E '^s1 ' | tail -1 > line; chmod 600 line; oneline line
  pbpaste | grep -E "$SBLABELS" > w1-2.cs; chmod 600 w1-2.cs; cat w1-2.cs; pbcopy </dev/null
  ```
  **Expect** `1 line(s), 9 fields` (`farsight/cli/internal/setupblock/blocks.go:5-19`) [read], then the labelled lines above. `line` is kept until W1.4, for a resume.
- **Option (b) only, the default network (operator, Cloud Shell),** before the line goes back. WP.7 read compute off, so it could not see the network the setup's container API is believed to bring in [unverified]. A read-only block, tagged `d`, put on the clipboard as T4 says:
  ```bash
  bash -s <<'END_OF_STEP'
  set -u
  PROJECT='<the project id>'
  g() { gcloud "$@" --quiet </dev/null 2>/dev/null; }
  if o=$(g compute networks list --project="$PROJECT" --format='value(name)'); then echo "d default network: $(printf '%s\n' "$o" | grep -cx default)"; else echo 'd default network: not read'; fi
  if o=$(g resource-manager org-policies describe compute.skipDefaultNetworkCreation --effective --project="$PROJECT" --format='value(booleanPolicy.enforced)'); then echo "d org compute.skipDefaultNetworkCreation: enforced ${o:-False}"; else echo 'd org compute.skipDefaultNetworkCreation: not read'; fi
  END_OF_STEP
  ```
  - **Expect** `d default network: 1` and `enforced False`. A `not read` or 0: wait two minutes, and paste again.
  - **HARD STOP** if it still reads 0, or the policy reads enforced: `CreateCluster` would fail after the yes. T6's abandon.
  - **Stop** if the network still reads `not read` after that second paste: compute may not be on, and the network `CreateCluster` needs cannot be checked before the yes [inf]. Record it and ask. Nothing bills yet; the way on without a cluster is T6's abandon, and a fix the operator makes in the project is recorded, then the block pasted again.
- **Then the agent** puts the line on the clipboard for W1.3, by T5's clipboard line: `tr -d '\n' < line | pbcopy`. It never prints it.
- **Record:** each labelled line's label and state, the two count lines' numbers and the counts line, the ending, and Cloud Shell's minutes for the paste, rounded; in option (b), the two `d` lines. Never the line.
- **Branches:**
  - **A count not 0, or "not read in full",** asks a second y/N. Answer `n`: it stops with the APIs left enabled and nothing created (`farsight/cli/internal/setupblock/counts.go:150-157`) [read]. On a fresh project right after IAM came on, wait two minutes and paste again; the block is idempotent (`farsight/cli/internal/setupblock/runsetup_test.go:140`) [read: facts]. Otherwise stop and ask the operator.
  - **`Setup not complete: …`, with no policy named,** means paste it again. Each line skips what exists, and grants and bindings are added again.
  - Every paste again takes the block from `w1.out`, which the agent puts on the clipboard again and checks first (T4).
  - **`refused by policy: <constraint>`** is a **HARD STOP**: record the constraint, then T6's abandon.
  - **`pool: DELETED` or `<role> provider: DELETED`** should not happen with fresh random IDs. It is a finding.

**W1.3, the line back, the verification, the cost question and the cluster (operator in the walk terminal, then agent).**
- **Operator,** at the waiting prompt: Cmd-V, then Return. Then watch the screen:
  - "Verifying the setup: each role's token, then each provider read back; Google's IAM can take up to 10 minutes to settle…";
  - "Verified: both roles' tokens after …, both providers read back after ….";
  - the summary: name, provider `gke`, project, region, cluster, "cost limit: USD 100.00 / monthly", "identity: certificate route, this machine's keys", then "This creates billable cloud resources." (`farsight/cli/internal/cli/install.go:869-883`) [read];
  - "Proceed with installation? [y/N]:". Check the summary, then type `y` and Return, only with G0b's yes given.
    - **Optional, W1.3's pending read (G0a's item 6).** Before answering, the operator types `asked` in the chat and holds the answer. The agent, as a step:
      ```bash
      grep -c '^Proceed with installation' w1.err; test -e w1.exit && echo 'w1.exit: present' || echo 'w1.exit: absent'
      farcast -o json instances > w1-3q.json 2> w1-3q.err; echo "exit $?"; pending w1-3q.json
      ```
      **Expect** 1, `w1.exit: absent`, `exit 0` and `install verified`: the entry is saved at `verified` before `Validate` and the question (`farsight/cli/internal/cli/install.go:739-751`) [read], and `instances` reads local files alone, opening no key (`farsight/cli/internal/cli/instances.go:30-50`) [read: facts]. The agent says it is done in the chat, and only then does the operator answer. Nothing bills while the question waits.
  - "Provisioning … — this can take several minutes…", then `exit 0`. Do not press Ctrl-C (T8).
  - A refused paste prints "Refused: …" and asks again, never quoting the answer (`farsight/cli/internal/cli/install.go:695-712`) [read]. Paste again.
- **What runs** [read: `farsight/cli/internal/cli/install.go:717-809`, `:944-1045`; facts]:
  - each role's STS exchange with its leaf alone, then `generateAccessToken` for its account, under the settle rule. The rule is one mark for every step, a first try at once, then waits of 5, 10, 20, 40 and 60 s between tries, then 60 s each, until 10 minutes from the mark, each call capped at 30 s (`farsight/cli/internal/cli/settle.go:23-27`, `:54-67`) [read];
  - each provider read back at IAM's API as the reader, held exactly to what this device made: the name with the project's number, ACTIVE, no display name or description, the mapping, the condition, and one anchor;
  - `Validate` as the reader: `ListClusters` once, not under the settle rule;
  - the question;
  - the hand-off to the record;
  - the writer's own new exchange and impersonation;
  - `CreateCluster` with the node account, polled every 15 s with no timeout until RUNNING, logging read back system-only, and the node account read back equal;
  - the registry's ensure and the node account's pull grant, as the writer;
  - the health check, which checks the endpoint string and RUNNING and does not dial the DNS endpoint.
- **Agent,** after `w1.exit` exists. First, by T5's clipboard line, `pbcopy </dev/null`, which clears the clipboard. Then, as a step:
  ```bash
  cat w1.exit; grep -E '^Verified: ' w1.err; grep -o 'Refused: ' w1.err | wc -l
  grep -c '^Proceed with installation' w1.err; grep -o 'Provisioning ' w1.err | wc -l; grep -c '^Warning' w1.err
  grep -c '^✓ instance ' w1.out; grep -c '^  identity:    writer certificate, reader certificate$' w1.out
  grep -oE '^  state: +[a-z]+' w1.out; grep -c '^  registry:' w1.out
  [ -d "config/instances/$INSTANCE" ] || { echo 'record: absent'; exit 0; }
  echo "create minutes: $(( ($(stat -f %m w1.out) - $(stat -f %B "config/instances/$INSTANCE")) / 60 ))"
  stat -f %B "config/instances/$INSTANCE" > t.start; chmod 600 t.start
  ```
  The `Verified:` line holds two durations and no ID, so it is printed.
  - `Refused: ` and `Provisioning ` are counted unanchored: each follows a prompt, so it continues the prompt's line in `w1.err` (T5; `farsight/cli/internal/cli/install.go:702-710`, `:856`, `:975`) [read]. `Verified: `, `Proceed` and `Warning` start their lines, since text ending in a newline comes before each (`farsight/cli/internal/cli/install.go:723-725`, `:882`) [read].
  - The instance directory's birth time is the hand-off, right after the yes [inf: APFS's birth time]. `t.start` times the instance to W6.1 (M2's deviation 32), and only the difference is recorded.
  - Before the yes no record exists, since the hand-off follows the question (`farsight/cli/internal/cli/install.go:793-806`) [read]. So on the branches below that end there, "did not verify", "reader could not read" and "Aborted.", the step prints `record: absent` in place of the create minutes, and the directory's path is never given to `stat` (T5).
- **Expect:**
  - `exit 0`, and two settle times, each well inside 10 minutes. M3a measured a new binding's first impersonation at 39 s and a read-back at 61 s, from its setup mark ([its Results](adr-0024-m3a-probe.md#results), T1 and T4).
  - 0 refused pastes; 1 question; 1 provisioning line; no warning;
  - 1 result; the identity line 1; `state: running`; a registry line;
  - about 4 to 5 create minutes, M2's figure.
- **Record:**
  - the exit, the two settle times, the counts, the state and the create minutes;
  - with the optional read, its three answers and the pending state at the question;
  - that the settle times run from verification's start, not from the paste's end, which came minutes before through the relay (M3a's deviation 29).
- **Branches:**
  - **"… did not verify: … still refused at the settle bound of 10 minutes: …"** is a finding. The human text carries no kind (T5), so the agent records the role and the step word, which it prints by fixed words alone, `grep -oE "the (reader|writer)'s (exchange and impersonation|exchange|impersonation|read-back read|read-back) failed: (still refused at the settle bound of 10 minutes)?" w1.err` (`farsight/cli/internal/cli/enrolverify.go:61-67`, `:81-83`; `farsight/cli/internal/cli/settle.go:108`) [read], and nothing of the words after it [read: tried on sample text, 2026-12-19]. The entry stays at `coordinates_received`. The operator decides: correct the setup and resume, by the resume below, which verifies again (`farsight/cli/internal/cli/install.go:1108-1137`) [read]; or abandon.
  - **"… did not verify: … devicekey: the provider's <field> is not what this device made"** comes at once, and is final (`farsight/cli/internal/devicekey/google.go:240-288`) [read: facts]. It is a **HARD STOP**: record the field word, printed by `grep -oE "the provider's [a-z ]+ is not what this device made" w1.err` (`farsight/cli/internal/devicekey/google.go:236-238`) [read], then abandon. Getting past it is a code change. Whether Google omits an unset display name, normalises the condition and returns the name with the number are each [unverified] until here (the design's §18).
  - **"… reader could not read the project's clusters: …"**: `Validate` is one try, not under the settle rule, and the reader's `roles/container.clusterViewer` was granted in the same paste. The entry stays at `verified`. After a minute, the resume below. It reads as the reader again, and asks the cost question again (`farsight/cli/internal/cli/install.go:1085-1152`) [read]. A second failure: stop and ask.
  - **The resume (operator, then agent).** The operator runs `source ./w1r.op.zsh`, which holds `farcast install --name "$INSTANCE" --coordinates "$(cat line)" > w1r.out 2> >(tee w1r.err >&2); echo "exit $?" | tee w1r.exit`, and answers the cost question as at the first run. The agent's step above read the first run's files, so once `w1r.exit` exists it runs the resume's own:
    ```bash
    R=w1r
    cat "$R.exit"; grep -E '^Verified: ' "$R.err"; grep -c '^Proceed with installation' "$R.err"; grep -o 'Provisioning ' "$R.err" | wc -l; grep -c '^Warning' "$R.err"
    grep -c '^✓ instance ' "$R.out"; grep -c '^  identity:    writer certificate, reader certificate$' "$R.out"
    grep -oE '^  state: +[a-z]+' "$R.out"; grep -c '^  registry:' "$R.out"
    [ -d "config/instances/$INSTANCE" ] || { echo 'record: absent'; exit 0; }
    if [ -e "t.$R" ]; then S=$(cat "t.$R"); else S=$(stat -f %B "config/instances/$INSTANCE"); fi
    echo "create minutes: $(( ($(stat -f %m "$R.out") - S) / 60 ))"; printf '%s\n' "$S" > t.start; chmod 600 t.start
    ```
    - **Expect** as for the first run, but: a `Verified:` line only where the entry was at `coordinates_received`, since an entry at `verified` is not verified again (`farsight/cli/internal/cli/install.go:1138-1149`) [read]; no `Refused:` count, since no line is pasted; and the create minutes from `w1r.out`, the instance directory being born at the resume's hand-off. `t.start`, which times the instance to W6.1, is then the resume's.
    - **Record** the same rows, marked as the resume's, and the first run's exit and branch beside them.
  - **"… hand-off to its record stopped (…); nothing was created: 'farcast install --name … --coordinates <line>' finishes it"**, after the yes (`farsight/cli/internal/cli/install.go:265-266`, `:801-807`) [read]. A local failure between the question and the cluster: no cluster exists, and the pending entry is there, with a record beside it at `provisioning` where the hand-off got that far (`farsight/cli/internal/config/pending.go:1021-1035`) [read]. The agent's step reads `exit 1`, 1 question and 0 provisioning lines, and `grep -c "'s hand-off to its record stopped (" w1.err` reads 1; create minutes it prints are not recorded, since no cluster was made. The words in the parentheses are this machine's, which can name a path under the home directory [inf], and are never recorded.
    - `release` refuses that record, and the abandon a recorded name (T6), so the way on is the resume. The operator runs `source ./w1h.op.zsh`, which holds `date +%s > t.w1h; farcast install --name "$INSTANCE" --coordinates "$(cat line)" > w1h.out 2> >(tee w1h.err >&2); echo "exit $?" | tee w1h.exit`. With a record, it checks the line against the record, finishes the hand-off on this machine, and asks the cost question again, with no `Validate`, which passed before (`farsight/cli/internal/cli/install.go:1217-1277`) [read]. With none, it is the resume above of an entry at `verified`.
    - **`y`,** G0b's yes still standing: the cluster is created as on the first run. The agent runs the resume's step above with `R=w1h`: the minutes then run from `t.w1h`, since the instance directory was born at the first run's hand-off. Then W1.4 and the normal path.
    - **`n`:** with a record, "… is recorded and no cluster was created; install does not resume a recorded instance: 'farcast release …' releases it and prints the block that removes its setup", exit 0 (`farsight/cli/internal/cli/install.go:263-264`, `:1253-1260`) [read]. Then W6: `release` finds no cluster and deletes none (`planck/internal/providers/gke/gke.go:157-163`) [read], and prints the teardown block. With no record, `n` leaves the install pending and verified, as at "Aborted.": T6's abandon.
    - A second stop: stop and ask.
  - **"Aborted."** at the question: pending and verified, exit 0, then T6's abandon.
  - **"provisioning failed: …"**, a node account that reads back otherwise (`planck/internal/providers/gke/gke.go:293-297`) [read], or "… not reachable (recorded 'unreachable' …)": a **HARD STOP**. Record the words' shape, never the project's number, which B80 says a GKE error may carry. Then W6.
  - **"Warning: the instance's image registry could not be created"** is a finding. W3.1's `connect` creates it.

**W1.4, the record (agent).**
```bash
farcast -o json instances > w1-4i.json 2> w1-4i.err; echo "exit $?"; reader w1-4i.json; routes w1-4i.json; anchor w1-4i.json; pending w1-4i.json
M="config/instances/$INSTANCE/metadata.yaml"
grep -c '^endpoint:' "$M"; grep -c '^registry:' "$M"; grep -oE '^status: [a-z]+' "$M"; grep -c 'route: certificate' "$M"; readerrec | wc -l
find config -name credentials.yaml | wc -l; ls -A config/pending 2>/dev/null | wc -l
dirmodes "config/instances/$INSTANCE" "config/instances/$INSTANCE/identity" "config/instances/$INSTANCE/identity/reader" "config/instances/$INSTANCE/identity/writer"
find "config/instances/$INSTANCE/identity" -type f | wc -l; find "config/instances/$INSTANCE/identity" -type f ! -perm 600 | wc -l; fileacls "config/instances/$INSTANCE/identity"
find "config/instances/$INSTANCE/identity" -name enrolling | wc -l; ls -A decoy | wc -l
```
- **Expect:**
  - `reader:not_granted` and `reader:certificate`; `routes:reader:certificate,writer:certificate`; `anchor:ok`; no pending entry;
  - endpoint 1, registry 1, `status: running`, two certificate routes, and no `granted_at` (`handOffMeta`, `farsight/cli/internal/cli/install.go:893-924`) [read];
  - `credentials.yaml` 0 (§9 step 2) and no pending entry;
  - four `drwx------ acl entries 0`;
  - 8 files (`farsight/cli/internal/devicekey/store.go:43-49`) [read], none other than 0600, file ACL entries 0, and no `enrolling` marker;
  - `decoy/` empty.
- **Record:** each. Then `rm line`.

---

## W2. The new record, before the reader

**W2.1, the node account read back (operator, Cloud Shell).** §9 step 3: that Autopilot takes the account is [inf] until here (`planck/internal/providers/gke/client.go:280-294`) [read]. The block carries the node account's email as data, from the record, and compares it in Cloud Shell:
```bash
bash -s <<'END_OF_STEP'
set -u
PROJECT='<the project id>'; INSTANCE='<the instance name>'; EN='<the node account email>'
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
if gcloud container clusters describe "farcast-$INSTANCE" --region=us-central1 --project="$PROJECT" --format=json --quiet </dev/null >"$T/c" 2>/dev/null; then
  echo "n autopilot: $(jq -r '.autopilot.enabled // false' "$T/c")"
  echo "n node account default matches: $(jq -r --arg e "$EN" 'if .autoscaling.autoprovisioningNodePoolDefaults.serviceAccount == $e then "yes" else "no" end' "$T/c")"
  echo "n node scopes: $(jq -r '[.autoscaling.autoprovisioningNodePoolDefaults.oauthScopes[]?] | join(" ")' "$T/c")"
  echo "n node pools: $(jq '[.nodePools[]?] | length' "$T/c"), as the node account: $(jq --arg e "$EN" '[.nodePools[]? | select(.config.serviceAccount == $e)] | length' "$T/c")"
  echo "n logging: $(jq -r '[.loggingConfig.componentConfig.enableComponents[]?] | join(",")' "$T/c")"
  echo "n public endpoint: $(jq -r '.controlPlaneEndpointsConfig.ipEndpointsConfig.enablePublicEndpoint | if . == null then "unset" else tostring end' "$T/c"); dns external: $(jq -r '.controlPlaneEndpointsConfig.dnsEndpointConfig.allowExternalTraffic | if . == null then "unset" else tostring end' "$T/c")"
  echo "n version: $(jq -r '.currentMasterVersion' "$T/c")"
else echo 'n cluster: not read'; fi
END_OF_STEP
```
- **Expect:**
  - `autopilot: true`;
  - the default `yes`, and every node pool as the node account;
  - the scopes as Autopilot sets them, since farcast sets none: the account's roles bound what the nodes can do (`planck/internal/providers/gke/client.go:284-286`) [read];
  - logging `SYSTEM_COMPONENTS`;
  - the public endpoint `false`, and external DNS `true`, as farcast asks (`planck/internal/providers/gke/client.go:374-387`) [read].
    - `unset` is its own answer: the describe holds no such field. A public endpoint `unset` is recorded as read, not a stop, since Google may leave out a false field [unverified]. A public endpoint `true`, or external DNS other than `true`, is a finding.
    - The test is `== null`, not jq's `//`, which takes `false` as missing and would print `unset` for farcast's own `false` [read: tried, 2026-12-19].
- **Record:** each line; the GKE version and its minor. M2 saw 1.36.
- The field names are [unverified].

**W2.2, `world` and `instances` before the reader (agent).**
```bash
farcast -o json world "$INSTANCE" > w2-2.json 2> w2-2.err; echo "exit $?"; sections w2-2.json; routes w2-2.json; anchor w2-2.json; providers w2-2.json; alerts w2-2.json
```
- **Expect:** exit 0, with each section as follows:
  - `spend` `kernel_absent`;
  - `apps`, `policy` and `identity` `credential_missing`, refused locally before any key opens, "has not been verified read-only" (`farsight/cli/internal/cli/identity.go:775-777`, `:1309-1311`) [read];
  - `network` `not_connected`;
  - `seal` skipped, `not_deployed`;
  - `routes:reader:certificate,writer:certificate`, `anchor:ok`, `providers:read:false`;
  - no `fallback_route` alert (`farsight/cli/internal/cli/worldbuild.go:371-398`) [read: facts].
- **Record:** each section's state and kind, and the alert kinds.
- **Stop:** `apps`, `policy` or `identity` with a kind other than `credential_missing`.

---

## W3. `connect`, `reader grant`, and the reader's first reads

**W3.1, `connect`: the federated writer at the DNS endpoint (agent).** Its plan reads no cluster, and the registry is not looked up while the reader is not granted (`farsight/cli/internal/cli/connect.go:463-476`) [read: facts].
```bash
farcast -o json connect "$INSTANCE" --plan > w3-1.plan.json 2> w3-1.plan.err; echo "exit $?"; blocked w3-1.plan.json; route w3-1.plan.json
```
Then the confirm, a background call from `w3-1.zsh` (T5), since it takes about 5 minutes, the carrier's address alone waited for up to 5 (`farsight/cli/internal/cli/connect.go:909`) [read]:
```bash
date +%s > t.w3-1; farcast -o json connect "$INSTANCE" --confirm "$(digest w3-1.plan.json)" > w3-1.json 2> w3-1.err; echo "exit $?" > w3-1.exit
```
Then, after its notification, as a step:
```bash
cat w3-1.exit; mins w3-1; errkind w3-1.json; grep -o '"connected":[a-z]*' w3-1.json
farcast -o json connect "$INSTANCE" --status > w3-1s.json 2> w3-1s.err; echo "exit $?"; grep -o '"connected":[a-z]*' w3-1s.json
grep -c '^carrier:' "config/instances/$INSTANCE/metadata.yaml"
```
- **Expect:** exits 0; `blocked: none`; `certificate`; no kind; `"connected":true` twice; carrier 1; about 5 minutes.
- **What it settles:** the writer opens only after the comparison: its leaf exchanged at STS, its account impersonated. It then makes its first cluster calls through GKE's DNS endpoint with farcast's scope pair, pushes FatLine and Shrike, and the nodes pull them under the node account's pull grant. W-FED walked this for a reader's token, not the writer's.
- **During it:** Little Snitch's first dials of the DNS endpoint, the registry host, `gcr.io` and the carrier's address. On an EOF: allow it, then `--status`. If not connected, run the plan and `--confirm` again, into `w3-1r.*` (T5).
- **Record:** the exits, the block, the route, the kind, `connected`, the carrier count and the minutes.
- **Stop:** `unauthorized`, `forbidden` or `endpoint_refused` from `errkind w3-1.json` is a finding against the writer's scope pair at the DNS endpoint.

**W3.2, `reader grant` (agent's plan, then the operator in the walk terminal).**
- **Agent:**
  ```bash
  farcast -o json reader grant "$INSTANCE" --plan > w3-2.plan.json 2> w3-2.plan.err; echo "exit $?"; blocked w3-2.plan.json; writes w3-2.plan.json; rgrants w3-2.plan.json; route w3-2.plan.json
  ```
  **Expect:** `blocked: none`; 6 writes (5 and `farcast-system`; `readerBoundNamespaces`, `farsight/cli/internal/cli/readerrbac.go:104-115`) [read]; `1 repository`, no bucket yet; `certificate`.
- **Operator,** in the walk terminal: `date +%s > t.rg0; farcast reader grant "$INSTANCE" > w3-2.out 2> >(tee w3-2.err >&2); echo "exit $?" | tee w3-2.exit; date +%s > t.rg1`.
  - Read the question: the reader's RBAC in the cluster, then the grant at Google of read on the instance's registry (`farsight/cli/internal/cli/readergrant.go:59-66`) [read]. Answer `y` at once, since the minutes include the prompt.
  - `--yes` is never taken here.
  - farcast applies the reader's RBAC as the writer, then verifies: one cluster read as the reader, retried on a 401 or a 403 for up to 8 minutes, then five reviews that must answer no. Then it grants as the writer, and probes the registry as the reader, retried on a refusal for up to 8 more minutes (`farsight/cli/internal/cli/readergrant.go:436-447`, `:680-708`, `:871-893`) [read].
- **Agent:**
  ```bash
  cat w3-2.exit; echo "minutes: $(( ($(cat t.rg1) - $(cat t.rg0)) / 60 ))"; grep -o 'IAM changes typically take 2 minutes' w3-2.err | wc -l
  grep -c 'was verified read-only$' w3-2.out; grep -c 'may now read the image registry' w3-2.out; readerrec; rgfail w3-2.err
  ```
  **Expect:** `exit 0`; 1, 1; `granted_at`, `scope` and `repository`; nothing from `rgfail`.
  - The IAM line is printed once by each loop that retries: the cluster read's and the Google probe's (`farsight/cli/internal/cli/readergrant.go:703`, `:889`) [read]. So the count is 0, 1 or 2. Here 2 means both retried, and 1 is ambiguous between the cluster read and the registry probe. The first stderr text after the yes continues the prompt's line, so it is counted unanchored (T5).
- **Record:** the exit, the minutes, the count of IAM lines (never the time they name), the counts, and the record's keys.
- **Stop:** a review answering "may …" stops the reader steps: record which, as `rgfail` prints it. A failed grant or probe is a finding. This run is human, so its stderr holds no kind (T5): record what `rgfail` prints, the grant or the probe and its resource, and the exit, never the message, which names the target and carries Google's words (`farsight/cli/internal/cli/readergrant.go:99-103`) [read].

**W3.3, the reader's first reads (agent).**
```bash
farcast -o json world "$INSTANCE" > w3-3.json 2> w3-3.err; echo "exit $?"; sections w3-3.json; providers w3-3.json; anchor w3-3.json; alerts w3-3.json
farcast -o json instances > w3-3i.json 2> w3-3i.err; echo "exit $?"; reader w3-3i.json
```
- **Expect:**
  - `spend` `kernel_absent`;
  - `seal` skipped, `not_deployed`;
  - every other section read, `identity` included;
  - `providers:read:true,known:2,unknown:0`;
  - `anchor:ok`;
  - no `unknown_provider`, `fallback_route` or anchor alert;
  - `reader:granted`.
- **What it settles:** `world`'s identity section lists the pool's providers at IAM's API as the reader, in the shape `devicekey.ParseProviders` reads (`farsight/cli/internal/cli/identity.go:1298-1338`) [read], which only kubetest's fake has answered so far. The cluster sections run through farcast's own `openRole`, with farcast's RBAC rather than W-FED's `container.viewer`.
- **Record:** each section's state and kind, the providers' counts, the anchor and the alert kinds.
- **Stop:** `credential_refused`, `unauthorized`, `forbidden` or `endpoint_refused` is a finding against the reader's scope pair, `roles/container.clusterViewer` and the RBAC, or the pool viewer role (A22-7; N3).

---

## W4. The instance at work

**W4.1, `kernel deploy`, a reader plan (agent).** Adapt stays off: M2's walk settled the adaptation.
```bash
farcast -o json kernel deploy "$INSTANCE" --plan > w4-1.plan.json 2> w4-1.plan.err; echo "exit $?"; blocked w4-1.plan.json; route w4-1.plan.json
```
Then the confirm, a background call from `w4-1.zsh` (T5), and after its notification `cat w4-1.exit; mins w4-1; errkind w4-1.json`:
```bash
date +%s > t.w4-1; farcast -o json kernel deploy "$INSTANCE" --confirm "$(digest w4-1.plan.json)" > w4-1.json 2> w4-1.err; echo "exit $?" > w4-1.exit
```
- **Expect:** exits 0; `blocked: none`; `certificate`; no kind; about 1 minute.
- The plan reads `farcast-system`'s uid and the image's registry as the reader (`farsight/cli/internal/kube/reads.go:692-710`) [read: facts].
- **Record:** the exits, the block, the route, the kind and the minutes.

**W4.2, `storage deploy --grant-bucket`, a reader plan with the operator's `--confirm`.**
- **Agent:** `farcast -o json storage deploy "$INSTANCE" --grant-bucket --plan > w4-2.plan.json 2> w4-2.plan.err; echo "exit $?"; blocked w4-2.plan.json; grant w4-2.plan.json bucket; route w4-2.plan.json`.
  - **Expect:** `blocked: none`; `state:missing`, `shared:missing`, `apply:true` (a first deploy binds the placeholder, `farsight/cli/internal/cli/storagedeploy.go:1423-1496`) [read]; `certificate`.
  - The record holds the project's number, so the plan is not blocked for want of it, as it was in M2's walk.
- **Operator,** in the walk terminal: `farcast storage deploy "$INSTANCE" --grant-bucket --plan`. Read it, and check that its last line's digest equals `digest w4-2.plan.json`. Then:
  ```bash
  farcast -o json storage deploy "$INSTANCE" --grant-bucket --confirm "$(digest w4-2.plan.json)" > w4-2.json 2> w4-2.err; echo "exit $?" | tee w4-2.exit
  ```
- **Agent:** `cat w4-2.exit; grep -o '"bucket_grant":"[a-z]*"' w4-2.json`. **Expect** `exit 0` and `applied`. The bucket and the keyring are made after the consent, the keyring locally, as the writer under its conditioned `roles/storage.admin`.
- **Operator, Cloud Shell,** a block that gets credentials through the DNS endpoint and prints:
  - every line tagged `k` (T4);
  - `k farcast-builder: exists` or `absent or not read`;
  - for each of `roles/storage.objectAdmin` and `roles/storage.legacyBucketReader` on the instance's bucket, the members ending in `datasphered`'s uid (`uid`), other uid members (`other uid`) and the shared name principal (`shared`), as M2's `bucketroles`;
  - the keyholder Pods' READY, STARTED and RESTARTS.

  **Expect** `exists`, then `uid 1, other uid 0, shared 0` per role, then both replicas STARTED true, READY false.
- **Agent,** once both are STARTED true with 0 restarts, after one read (M2's deviation 22): `farcast storage unseal "$INSTANCE" > w4-2u.out 2> w4-2u.err; echo "exit $?"; grep -c 'holding no application scopes' w4-2u.out`. An unseal that reaches no listener fails harmlessly. Wait a minute, and unseal again.
- **Record:** the plan's states; the result; the block's lines; the minutes from the deploy to both STARTED; the unseal's exit and count.
- **Stop:** Google refusing the policy write. Record its kind, `errkind w4-2.json`.
- **During it:** Little Snitch's first dial of `storage.googleapis.com`. On an EOF, plan and confirm again (M2's deviation 21).

**W4.3, `reader grant` again, for the bucket: its `--confirm` (agent's plan, then the operator).** M3b.11 grants only what the record names, and the bucket did not exist at W3.2 (`readerGrantResources`, `farsight/cli/internal/cli/readergrant.go:481-489`, whose grants the run makes at `:464-468`) [read].
- **Agent:** `farcast -o json reader grant "$INSTANCE" --plan > w4-3.plan.json 2> w4-3.plan.err; echo "exit $?"; blocked w4-3.plan.json; writes w4-3.plan.json; rgrants w4-3.plan.json`. **Expect** `blocked: none`; 6 writes, since no application namespace is metered yet [inf]; `1 bucket` and `1 repository`.
- **Operator,** in the walk terminal: `farcast reader grant "$INSTANCE" --plan`. Read it, and check its digest against `digest w4-3.plan.json`. Then:
  ```bash
  date +%s > t.rg2; farcast -o json reader grant "$INSTANCE" --confirm "$(digest w4-3.plan.json)" > w4-3.json 2> w4-3.err; echo "exit $?" | tee w4-3.exit; date +%s > t.rg3
  ```
- **Agent:** `cat w4-3.exit; echo "minutes: $(( ($(cat t.rg3) - $(cat t.rg2)) / 60 ))"; grep -o 'IAM changes typically take 2 minutes' w4-3.err | wc -l; readerrec; errkind w4-3.json`. **Expect** `exit 0`, the record's keys now including `bucket`, and no kind.
  - Here the RBAC and the repository's grant already hold, so the cluster read and the repository's probe are believed to pass at once [inf], and an IAM line belongs to the bucket's probe.
- **Record:** the exit, the minutes, the count of IAM lines (0 or 1, the bucket probe's), and the keys. This walks `reader grant`'s `--confirm`, which M2 did not.
- **Stop:** a kind, from a failed grant or probe, is a finding: record it. This run is `-o json`, so the kind is in its envelope.

**W4.4, the storage reads as the reader, and an upload (agent).**
```bash
head -c 1048576 /dev/urandom > w-a.bin
farcast storage cp w-a.bin "${INSTANCE}:walk/a.bin" --yes > w4-4a.out 2> w4-4a.err; echo "exit $?"
farcast storage cp "${INSTANCE}:walk/a.bin" w-a.back > w4-4b.out 2> w4-4b.err; echo "exit $?"
cmp -s w-a.bin w-a.back && echo same
farcast -o json storage ls "$INSTANCE" > w4-4l.json 2> w4-4l.err; echo "exit $?"; grep -o '"count":[0-9]*' w4-4l.json; errkind w4-4l.json
farcast -o json storage usage "$INSTANCE" > w4-4u.json 2> w4-4u.err; echo "exit $?"; errkind w4-4u.json
farcast -o json storage deploy "$INSTANCE" --plan > w4-4p.json 2> w4-4p.err; echo "exit $?"; blocked w4-4p.json; grant w4-4p.json bucket
```
- **Expect:**
  - the upload, the writer's after `--yes`, exit 0;
  - the download, `ls` and `usage` read as the reader, with no `--yes` and no kind; `same`; `"count":1`;
  - the last plan writes nothing. Its bucket grant reads `state:present` if the reader may read the bucket's IAM policy, or `state:unknown` if it may not. `roles/storage.objectViewer` and `roles/storage.legacyBucketReader` are believed not to hold `storage.buckets.getIamPolicy` [unverified]. Either answer is N3's, not a failure.
- **Record:** the exits, `same`, the count, and the grant's states.
- **Stop:** a `credential_missing` from `ls` or `usage`, whose message names `reader grant` (`grep -c 'reader grant'` on its file), means W4.3 did not record the bucket. That is a finding. The download is human: a failure there shows as its exit, and is read again by `ls`'s kind.

**W4.5, `toolchain` (agent, then the operator, then agent).**
- **Agent:** `farcast toolchain "$INSTANCE" --builder <S3's builder, by its tag> --fetcher <S3's fetcher, by its tag> > w4-5a.out 2> w4-5a.err; echo "exit $?"; grep -cE '^  [^ ]+@sha256:[0-9a-f]{64}$' w4-5a.err`. **Expect** exit 2, and a count of 2.
- **Operator:** `cat w4-5a.err` in the walk terminal. Read both references, and accept them or not.
- **Agent,** once accepted, the mirror, a background call from `w4-5b.zsh` (T5), since it copies two images into the registry; after its notification, `cat w4-5b.exit; mins w4-5b`:
  ```bash
  date +%s > t.w4-5b; farcast toolchain "$INSTANCE" --builder "$(grep -oE '^  [^ ]+@sha256:[0-9a-f]{64}$' w4-5a.err | sed -n 1p | tr -d ' ')" \
    --fetcher "$(grep -oE '^  [^ ]+@sha256:[0-9a-f]{64}$' w4-5a.err | sed -n 2p | tr -d ' ')" --yes > w4-5b.out 2> w4-5b.err; echo "exit $?" > w4-5b.exit
  ```
  `toolchain` runs no cluster and no reader; its mirror is the writer's, after `--yes`.
- **Declined:** nothing is mirrored or recorded, and W4.6's and W4.7's lines, which name no builder or fetcher, would be refused for want of a recorded one (`farsight/cli/internal/cli/toolchain.go:80-91`) [read]. W4.6, W4.7 and W4.8 are not reached, nor W4.9's `ps` and `logs`, nor W4.11's `secret rm`, each recorded as not reached. W4.10, if chosen, runs on its own in their place. Then W4.9's `world`, `costs`, `usage` and `instances`, and W4.11's `storage rm`. W5.1 then has no push-grant add in the `user` class.
- **Record:** refused, then mirrored: yes or no, or declined; the mirror's minutes.

**W4.6, the push grant (agent, operator in Cloud Shell, wait).**
- **Agent:**
  ```bash
  farcast -o json build "$INSTANCE" --repo <the public repository's https:// address> --app alpha \
    --containerfile sdk/go/examples/demo/Containerfile --context sdk/go --plan > w4-6.plan.json 2> w4-6.plan.err; echo "exit $?"
  blocked w4-6.plan.json; grant w4-6.plan.json push; route w4-6.plan.json
  farcast build "$INSTANCE" --repo <the public repository's https:// address> --app alpha \
    --containerfile sdk/go/examples/demo/Containerfile --context sdk/go --plan > w4-6.plan.txt 2> w4-6.plan.terr; echo "exit $?"
  grep -cE '^ *gcloud artifacts repositories add-iam-policy-binding ' w4-6.plan.txt
  ```
  - **Expect:** `blocked: none`, and the push grant `state:missing` if the reader may read the repository's policy, or `state:unknown` if it may not. `roles/artifactregistry.reader` is believed not to hold `getIamPolicy` [unverified]; this is N3. Then `apply:false` and `certificate`, and one add line.
  - The add line is indented four spaces, not two: it is rendered with two (`farsight/cli/internal/cli/buildgrant.go:366`), carried as a notice fact (`farsight/cli/internal/cli/build.go:312-313`), and the human plan puts two more before every notice line after the first (`farsight/cli/internal/cli/planhuman.go:551-562`) [read]. So the pattern takes any indent.
  - The build is never confirmed, so nothing is applied or billed (M2's deviation 23).
  - With the state unknown, the human text prints the add under "If repository … does not grant it yet:", and a remove under its own condition (`farsight/cli/internal/cli/buildgrant.go:363-391`) [read]. A fresh repository never held the shared principal, so only the add runs.
- **Agent,** a block from the add line, into its file and on the clipboard (T4), never printed: `bash -s` with a y/N from `/dev/tty`, "Add the push grant on the instance's repository? (project …) [y/N]", then the add line, taken by `grep -m1 -E '^ *gcloud artifacts repositories add-iam-policy-binding ' w4-6.plan.txt | sed 's/^ *//'`, with `--quiet </dev/null >/dev/null 2>&1`, then `echo "p add exit $?"`.
- **Operator:** paste, `y`. **Expect** `p add exit 0`.
- **Wait** at least 10 minutes. The 5.1 walk measured nine and more. W4.10 runs here if G0a chose it.
- **Operator, Cloud Shell,** a block printing, each line tagged `p`, from the repository's policy, the members of `roles/artifactregistry.writer` ending in `farcast-builder`'s uid and those naming the shared principal, as M2's `repomembers`. **Expect** `uid 1, shared 0`.
- **Record:** the plan's states, the add's exit, the two counts.

**W4.7, `run`: the fetch plan, the deploy plan, the deploy (agent).** As M2's W4.13 [U], now possible because the reader is granted:
```bash
farcast -o json run "$INSTANCE" <the public repository> --manifest manifest/examples/sdk-demo/farcast --plan > w4-7.F.json 2> w4-7.F.err; echo "exit $?"; blocked w4-7.F.json; route w4-7.F.json
```
Then each confirm, a background call of its own (T5): the first from `w4-7.D.zsh`, which runs the fetch Job and prints the deploy plan D; after its notification, `cat w4-7.D.exit; mins w4-7.D; errkind w4-7.D.json; blocked w4-7.D.json; grant w4-7.D.json push`:
```bash
date +%s > t.w4-7.D; farcast -o json run "$INSTANCE" <the public repository> --manifest manifest/examples/sdk-demo/farcast \
  --confirm "$(digest w4-7.F.json)" > w4-7.D.json 2> w4-7.D.err; echo "exit $?" > w4-7.D.exit
```
then the second from `w4-7.zsh`, which builds and deploys; after its notification, `cat w4-7.exit; mins w4-7; errkind w4-7.json; apps w4-7.json`:
```bash
date +%s > t.w4-7; farcast -o json run "$INSTANCE" <the public repository> --manifest manifest/examples/sdk-demo/farcast \
  --confirm "$(digest w4-7.D.json)" > w4-7.json 2> w4-7.err; echo "exit $?" > w4-7.exit
```
- Confirm D within 15 minutes of the fetch Job's end: the agent starts the second call as soon as the first's checks pass.
- **Expect:**
  - exits 0, `blocked: none` twice, no kind;
  - D's push grant `present` if the reader reads the policy, or `unknown` [unverified, as W4.6];
  - `1 alpha` and `1 beta`, each by digest, in about 3 minutes.
- **What it settles:** `requireRunReader` lets both confirms through on a granted reader (`farsight/cli/internal/cli/run.go:699`) [read]. The fetch Job is applied as the writer and read as the reader. The builds push by the uid grant. `run` binds the reader in `sdk-demo`.
- **Record:** the exits, the blocks, D's push state, the apps, the minutes.
- **Stop:** a refused push fails the second confirm with farcast's push-denial text in its envelope, of which the agent prints only the kind. Wait 10 minutes, and run the plan and both confirms once more, into `w4-7r.*` (T5). Refused again: record it, and skip W4.8 and W4.9's `ps` and `logs`, each recorded as not reached. `secret set` needs the application's storage scope, which `run` mints only in its deploy step, after the builds (`farsight/cli/internal/cli/secret.go:125-136`; `farsight/cli/internal/cli/run.go:1471-1488`) [read]. Go on to W4.9's `world`, `costs`, `usage` and `instances`.

**W4.8, a secret (agent).**
```bash
head -c 24 /dev/urandom | base64 | farcast secret set "$INSTANCE" sdk-demo/alpha DB_PASSWORD --yes > w4-8s.out 2> w4-8s.err; echo "exit $?"
farcast -o json secret ls "$INSTANCE" sdk-demo/alpha > w4-8l.json 2> w4-8l.err; echo "exit $?"; errkind w4-8l.json; grep -o '"DB_PASSWORD"' w4-8l.json | wc -l
```
- `secret set` asks on the controlling terminal, never on stdin. `--yes` is its consent, and the writer's (`farsight/cli/internal/cli/secret.go:345-357`) [read: facts]. The value is never kept.
- **Expect:** exits 0; no kind; 1. `secret ls` reads as the reader.
- **Record:** the exits and the count.

**W4.9, the reader's reads after the run (agent),** a minute after W4.8:
```bash
farcast -o json world "$INSTANCE" > w4-9w.json 2> w4-9w.err; echo "exit $?"; sections w4-9w.json; providers w4-9w.json; alerts w4-9w.json
farcast -o json ps "$INSTANCE" > w4-9p.json 2> w4-9p.err; echo "exit $?"; grep -oE '"(alpha|beta)"' w4-9p.json | sort | uniq -c; errkind w4-9p.json
farcast -o json costs "$INSTANCE" > w4-9c.json 2> w4-9c.err; echo "exit $?"; errkind w4-9c.json
farcast -o json usage "$INSTANCE" > w4-9u.json 2> w4-9u.err; echo "exit $?"; errkind w4-9u.json
farcast logs "$INSTANCE" alpha --namespace sdk-demo --tail 40 > w4-9.log 2> w4-9l.err; echo "exit $?"; grep -o '"state":"[a-z-]*"' w4-9.log | sort | uniq -c
farcast -o json instances > w4-9i.json 2> w4-9i.err; echo "exit $?"; grep -o '"components":{[^}]*}' w4-9i.json
```
- **Expect:**
  - every `world` section read, `providers:read:true,known:2,unknown:0`;
  - `ps` naming alpha and beta;
  - `costs` and `usage` with no kind. A "has not checkpointed yet" means wait a minute and read again;
  - `logs` with `"state":"present"` only. M2 counted 10;
  - all three components `true`.
- **Record:** each exit, kind, count and state, and the alert kinds.
- **Stop:** `unauthorized`, `forbidden` or `endpoint_refused` is a finding against A22-7, the RBAC or N3. The design's §19 asks that any RBAC 403 text carry "(account withheld)" and no email; record it yes/no if one arises.

**W4.10, a second pending install, abandoned (optional; agent and operator, in W4.6's wait).** §9 step 10, but after a whole setup. Free IAM objects only.
- **Agent:**
  ```bash
  farcast install --name "$(cat name2)" --project "$PROJECT" --region us-central1 --cost-limit 100 --setup-only > ab1.out 2> ab1.err; echo "exit $?"
  bcheck ab1.out END_OF_SETUP
  if [ -d "config/pending/$(cat name2)/identity" ]; then dirmodes "config/pending/$(cat name2)/identity"; fileacls "config/pending/$(cat name2)"; else echo 'pending entry: absent'; fi
  farcast -o json instances > ab1i.json 2> ab1i.err; echo "exit $?"; pending ab1i.json
  ```
  then, by T5's clipboard line, `block ab1.out END_OF_SETUP | pbcopy; clipof block ab1.out END_OF_SETUP` (T4).
  - `--setup-only` needs no terminal, refuses `--yes`, and sends nothing (`farsight/cli/internal/cli/install.go:312-329`, `:380-382`) [read].
  - The second name comes from `name2` (WP.2), so no command line the agent writes holds it.
  - **Expect:** exit 0; `digest matches: yes`; `drwx------ acl entries 0` and file ACL entries 0; `install setup_shown`.
  - `pending entry: absent`, with an exit other than 0, means `--setup-only` made nothing, the second name perhaps refused: record the exit, and the rest of W4.10 is not walked. The guard keeps the name's path from `stat`'s and `find`'s errors (T5).
- **Operator:** paste, `y`, then copy the output (T4). **Expect** W1.2's lines, ending `Setup complete.` and a line, which nobody takes: the agent reads the output through `$SBLABELS` alone, by T5's clipboard line, into `ab1.cs`, and no `s1` line is kept.
- **Agent:**
  ```bash
  farcast install --name "$(cat name2)" --abandon --yes > ab2.out 2> ab2.err; echo "exit $?"
  grep -c '^✓ pending install ' ab2.out; bcheck ab2.out END_OF_STEP; ls -A config/pending | wc -l
  ```
  then, by T5's clipboard line, `block ab2.out END_OF_STEP | pbcopy; clipof block ab2.out END_OF_STEP` (T4).
  - The abandon makes no network call. It prints the block on stdout before it erases this machine's keys and removes the entry (`farsight/cli/internal/cli/installabandon.go:139-265`) [read: facts].
  - **Expect:** exit 0; 1; `digest matches: yes`; 0. `ab2.out` is the block's only copy. It is kept until W6.4 has passed, and every paste takes the block from it again (T4): a pool the first paste left, and a leftover of this setup that W6.4 finds, are removed by pasting it again.
- **Operator:** paste, and answer "Remove what the unfinished setup created? (project …) [y/N]" with `y`.
  - **Expect** (`farsight/cli/internal/setupblock/blocks.go:312-355`) [read]:
    - `project number: read`;
    - `reader account binding: removed` and `writer account binding: removed`;
    - each of the seven grants `removed`;
    - `reader provider: deleted` and `writer provider: deleted`;
    - `pool: deleted`;
    - the three accounts `deleted`;
    - `Teardown complete.`.
  - `pool: kept; it still holds a provider` does not mark the block incomplete, and the accounts are deleted after it (`farsight/cli/internal/setupblock/blocks.go:340-351`; `farsight/cli/internal/setupblock/shell.go:808-818`) [read]. So read the pool's line, not only the ending. On that line the agent puts the block on the clipboard again from `ab2.out` (T4), and the operator pastes it again, not optionally, until the pool's line reads `deleted` or `absent` (T6).
  - T6's other ending, `API iam.googleapis.com: not enabled. Stopped before removing anything: …`, cannot end this paste: W1.2's setup enabled that API in this project and no block disables one (`farsight/cli/internal/setupblock/shell.go:287-300`) [read]. Here it is a finding: record it, stop, and ask.
- **Optional:** the agent puts the block on the clipboard again from `ab2.out` (T4), and the operator pastes it again. **Expect** `project number: read`, then every other line `absent`, then `Teardown complete.` (`farsight/cli/internal/setupblock/shell.go:239-248`) [read]. A `not read; kept` is a finding against gcloud's `NOT_FOUND` line form [unverified]. The providers' lines read `absent` without a describe, since the pool is gone (G0a's item 6).
- **Record:** each paste's labelled lines and ending, the exits, and the counts.

**W4.11, the deletes as the writer (agent),** after W4.9. `storage rm` and `secret rm` ask unless `--yes`, which is their consent and the writer's: with it each reads and deletes as the writer in one session, and stdin `/dev/null` is never read (`farsight/cli/internal/cli/storage.go:908-933`; `farsight/cli/internal/cli/secret.go:593-608`) [read]. They delete only what W4.4 and W4.8 made.
```bash
farcast -o json storage rm "${INSTANCE}:walk/a.bin" --yes > w4-11r.json 2> w4-11r.err; echo "exit $?"; grep -o '"deleted":[0-9]*' w4-11r.json; grep -o '"status":"[a-z ]*"' w4-11r.json
farcast -o json secret rm "$INSTANCE" sdk-demo/alpha DB_PASSWORD --yes > w4-11s.json 2> w4-11s.err; echo "exit $?"; grep -o '"status":"[a-z ]*"' w4-11s.json
farcast -o json storage ls "${INSTANCE}:walk/" > w4-11l.json 2> w4-11l.err; echo "exit $?"; grep -o '"count":[0-9]*' w4-11l.json; errkind w4-11l.json
```
- **Expect:** exits 0; `"deleted":1` and `"status":"deleted"`; `"status":"deleted"`; then, as the reader, `"count":0` and no kind (`farsight/cli/internal/cli/storage.go:1216`, `:1291`; `farsight/cli/internal/cli/secret.go:802`) [read].
- Deletes are immediate and final: the bucket's soft delete is off by design. W6.1's `--delete-data` stays, for whatever else the bucket holds.
- With W4.8 not reached (W4.7's refused push, or W4.5 declined), the `secret rm` line is left out and recorded as not reached.
- **What it settles:** `storage rm` and `secret rm` on a certificate-route record that names a bucket, as the federated writer after `--yes`, which no operator's command has run (the design's §19 and §24). The paths that ask, the reader's listing then a typed count or name, are not walked.
- **Record:** the exits, the deleted count, the statuses, the count after, and the kind.

---

## W5. The audit (operator, Cloud Shell)

**W5.1, Artifact Registry and Cloud Storage through the identity (V8, question 12).** The block carries as data the pool, both role IDs and the three accounts' emails, and prints none of them. The agent reads the role IDs from the anchors' CN, before `release` erases them (`openssl x509 -noout -subject -in config/instances/$INSTANCE/identity/<role>/anchor.crt`, its 32 hex taken by `sed`; the CN is the role ID, `farsight/cli/internal/devicekey/profile.go:97`) [read; LibreSSL's output form inf]. It reads the pool and the accounts from the record. The block first checks that both role IDs are 32 lowercase hex, `printf '%s' "$RW$RR" | grep -qxE '[0-9a-f]{64}'`, and otherwise prints `a1 role IDs: not filled` and stops, since `contains("")` holds for every entry. For each log (`activity`, and `data_access` if W1.0 turned it on):
```bash
gcloud logging read "logName=\"projects/$PROJECT/logs/cloudaudit.googleapis.com%2F$L\" AND (protoPayload.serviceName=\"artifactregistry.googleapis.com\" OR protoPayload.serviceName=\"storage.googleapis.com\")" \
  --project="$PROJECT" --freshness=1d --limit=2000 --format=json --quiet </dev/null >"$T/a.json" 2>/dev/null \
  && echo "a1 $L entries: $(jq length "$T/a.json") of at most 2000" || echo "a1 $L entries: not read"
jq -r --arg pool "$POOL" --arg rr "$RR" --arg rw "$RW" --arg er "$ER" --arg ew "$EW" --arg en "$EN" --arg l "$L" '
  .[] | tostring as $t | .protoPayload as $p | ($p.authenticationInfo // {}) as $a | ($a.principalEmail // "") as $e |
  (if $e == $ew then "writer" elif $e == $er then "reader" elif $e == $en then "node"
   elif ($e | test("^service-[0-9]+@|@gcp-sa-|@cloudservices|@container-engine-robot")) then "google-agent"
   elif ($e | endswith(".gserviceaccount.com")) then "other-account" elif $e == "" then "none" else "user" end) as $c |
  [$a.serviceAccountDelegationInfo[]? | (.principalSubject // "")] as $s |
  (if ($s | length) == 0 then "no-delegation"
   elif any($s[]; endswith("/workloadIdentityPools/" + $pool + "/subject/" + $rw)) then "writer-role-id"
   elif any($s[]; endswith("/workloadIdentityPools/" + $pool + "/subject/" + $rr)) then "reader-role-id"
   elif any($s[]; contains("/workloadIdentityPools/" + $pool + "/")) then "pool-other" else "other-subject" end) as $d |
  (if ($t | contains($rw)) then "role-id-anywhere writer" elif ($t | contains($rr)) then "role-id-anywhere reader" else "role-id-anywhere none" end) as $w |
  (($p.requestMetadata.callerSuppliedUserAgent // "") as $u | if $u == "farcast" then "farcast" elif ($u | startswith("farcast")) then "farcast-prefixed" else "other-agent" end) as $g |
  [$l, $c, ($p.serviceName | split(".")[0]), ($p.methodName | split(".") | .[-2:] | join(".")), $d, $w,
   (if $a.serviceAccountKeyName then "key" else "no-key" end), $g, ("status " + (($p.status.code // 0) | tostring))] | @tsv' "$T/a.json" | sort | uniq -c | sed 's/^ */a1 /'
```
- Each counted line reads `a1 <count> <log><TAB><class><TAB>…`. The tag is put back in front of `uniq -c`'s right-aligned count, so that T4's filter `^a1 ` keeps it: with the tag inside the counted text, the filter kept only the entries line [read: tried on a synthetic file under `zsh -f`, 2026-12-19; GNU `uniq` pads the count too].
- The `role-id-anywhere` column says whether either role ID appears anywhere in the entry, as a substring of its whole JSON, and whose: `writer`, `reader` or `none`. So a role ID that Google records outside `serviceAccountDelegationInfo[].principalSubject`, in another field or in another form, still shows, and a `no-delegation` entry carrying one is read as carrying it. It prints the class alone.
- The last column is the entry's status code: 0 for success, 7 for permission denied, 16 for unauthenticated [unverified for these entries]. With Data Access on, the reader's denied reads of the repository and the bucket around W3.2 and W4.3 are propagation's answer, attributable per service (N3's propagation item, under *What this walk settles*).
- **A log that reads `2000 of at most 2000` was cut.** Entries come newest first, so the oldest, `install`'s `CreateRepository` and `SetIamPolicy` among them, can be missing [inf]; with Data Access on, the nodes' image pulls are the likely bulk [inf]. The block takes two narrowings, a service and a principal, empty by default, which WP.6 tests offline with the rest. For that log alone, the agent fills them into a copy of the block, which T4 puts on the clipboard, and the operator pastes it; each narrowed read prints its own `a1 <log> <narrowing> entries: <n> of at most 2000` line, naming the service and the class, never the email:
  - first one read per service, `AND protoPayload.serviceName="artifactregistry.googleapis.com"`, then `"storage.googleapis.com"`;
  - for a service that still reads 2000, one read per class the block carries, `AND protoPayload.authenticationInfo.principalEmail="<the email>"` for the writer, the reader and the node account in turn.
  - A narrowed read that still reads 2000 is recorded as cut, and the answer then holds only for what was read. The operator's own push-grant add is in the service reads, not the principal reads.
- **Expect** [inf]:
  - in `activity`, the writer's Artifact Registry `CreateRepository` and `SetIamPolicy` (install's ensure and pull grant; `reader grant`'s repository grant), and Cloud Storage `buckets.create` and `storage.setIamPermissions` (the bucket grant, `reader grant`'s bucket grant);
  - no entry with a key, since no key exists;
  - the operator's own push-grant add in the `user` class, unless W4.5 was declined;
  - with Data Access on, the reader's reads: repository and object reads.
- **The answer:** whether the writer's and the reader's entries carry delegation, whether a delegation subject ends in its role ID, and whether a role ID appears anywhere in them (`role-id-anywhere`). Google's field names are [unverified]. The expected subject is the `principal://…/subject/<role ID>` form the setup binds (`farsight/cli/internal/setupblock/shell.go:138`) [read].
- **The rule (D3):** if an Artifact Registry or Cloud Storage entry carries the role ID, by its delegation subject or by `role-id-anywhere`, then, since V8 passed in M3a, the operator decides between per-device subjects, the default, and V8's constant per role (the design's §9, question 12). The provider conditions and the binding deltas name the role IDs in Admin Activity whatever V8 decides (M3a's P8), so V8 gains less than first said (D3).
- **Record:** the counts per log, class, service, method, delegation class, `role-id-anywhere` class, key class, agent class and status, and for a cut log its narrowed reads and whether any was still cut. Never an email or an ID.

**W5.2, the cluster's Admin Activity: the writer at the DNS endpoint.** Narrowed from the start, since GKE's own entries fill 5,000 in about 95 minutes, newest first (M2's deviation 25):
```bash
F="logName=\"projects/$PROJECT/logs/cloudaudit.googleapis.com%2Factivity\" AND resource.type=\"k8s_cluster\" AND resource.labels.cluster_name=\"farcast-$INSTANCE\" AND (NOT protoPayload.authenticationInfo.principalEmail=~\"^system:\" OR protoPayload.authenticationInfo.principalEmail=~\"^system:serviceaccount:farcast-system:\")"
```
- It reads that filter with `--freshness=1d --limit=5000` and checks the count against the limit. It classes each principal in `jq`, as W5.1 does, plus `farcast-system:<name>` for farcast-system's ServiceAccounts, `user`, and other. It prints counts per class, agent (`farcast`, farcast-prefixed, `kubectl`, other), method's last two parts, body or no body, and delegation or none, each line tagged `a2`, a counted line with the tag in front of its count, as W5.1 does (T4).
- **Expect,** as M2 found:
  - farcast's own YAML server-side applies leave no entry, but on ConfigMaps and Secrets, which carry no body;
  - those now in the `writer` class, agent farcast-prefixed ("farcast,gzip(gfe)", M2's deviation 26);
  - the kernel's ServiceAccount's ConfigMap writes;
  - no `reader` entries, which are Data Access, but perhaps `selfsubjectaccessreviews.create`: `reader grant` makes its five reviews as the reader on each run, each a `create` (`farsight/cli/internal/cli/readergrant.go:130-141`; `farsight/cli/internal/kube/review.go:19`) [read], so up to 10 across W3.2 and W4.3, more if a run was repeated. Whether GKE keeps them in Admin Activity is [unverified]. A `reader` entry of any other method is a finding;
  - no delegation on any `k8s_cluster` entry, since GKE does not log the delegating identity (the design's D11, citing [AUD]) [unverified].
- **What it settles:** with W3.1's exit, that Kubernetes takes the federated writer's impersonated token through the DNS endpoint and names the writer account [inf from W-FED's reader].
- **Record:** the counts. Never an email.

**W5.3, the setup's IAM entries (optional).** M3a's two reads, with the role IDs as data (`farsight/cli/internal/cli/walkm3ablocks_test.go:2193-2253`) [read: facts]: Admin Activity of `iam.googleapis.com` `WorkloadIdentityPool` methods (a PEM in the request: yes/no; the condition: yes/no; a role ID: yes/no), and `SetIAMPolicy` on service accounts (a binding delta naming a role ID: yes/no), each line tagged `a3`, a counted line with the tag in front of its count, as W5.1 does (T4). **Expect** M3a's answers: no, yes, yes; yes.

**W5.4, ADR 0019's checklist (optional).** [Its Verification](../adr/0019-what-the-cluster-tells-its-provider.md#verification)'s steps 1 to 8, as M2's W5.3 walked them. Step (3) is now `farcast logs`, as W4.9 read it. Step (8)'s seal and unseal are the agent's: `farcast storage seal "$INSTANCE" > w5-4s.out 2> w5-4s.err; echo "exit $?"`, then `farcast storage unseal "$INSTANCE" > w5-4u.out 2> w5-4u.err; echo "exit $?"`. Record each in counts and levels.

---

## W6. Release, the teardown block, and the cloud at its baseline

**W6.1, `release` (agent).** A background call from `w6-1.zsh` (T5), since it waits up to 15 minutes for the cluster's delete alone (`farsight/cli/internal/cli/release.go:1364`) [read]:
```bash
date +%s > t.w6-1; farcast release "$INSTANCE" --delete-data --yes > w6-1.out 2> w6-1.err; echo "exit $?" > w6-1.exit
```
Then, after its notification, as a step:
```bash
cat w6-1.exit; mins w6-1; grep -c '^  teardown:    paste the block below into Cloud Shell' w6-1.out; bcheck w6-1.out END_OF_STEP; retention w6-1.out
farcast -o json instances > w6-1i.json 2> w6-1i.err; echo "exit $?"; grep -o '"instances":\[\]' w6-1i.json; pending w6-1i.json
ls -A config/instances 2>/dev/null | wc -l; echo "instance minutes: $(( ($(stat -f %m w6-1.exit) - $(cat t.start)) / 60 ))"
```
then, by T5's clipboard line, `block w6-1.out END_OF_STEP | pbcopy; clipof block w6-1.out END_OF_STEP` (T4).
- **What runs:** as the writer after `--yes`, it marks the record `deleting`, deletes the cluster (waiting up to 15 minutes), the registry and the bucket, and saves `cloud_deleted`. Then it erases this machine's keys, removes the local state, prints the result with the block last at column 0, and removes the record (`farsight/cli/internal/cli/release.go:349-486`, `:508-516`) [read: facts].
- **Expect:** exit 0 within 15 minutes; 1; `digest matches: yes`; three dates and `workload output may be among them: 0`, since the record holds the system-only logging `install` read back (`farsight/cli/internal/cli/install.go:994-996`; `farsight/cli/internal/cli/release.go:923`) [read], or 1 after W1.3's stopped hand-off answered `n`, whose record never read it back; `"instances":[]`; no pending entry; 0; the instance minutes.
- **A rerun,** after an exit other than 0 that kept the record, a wait that ran out among them, or a call stopped with no `w6-1.exit` (T5): the same line into `w6-1r.out`, `w6-1r.err` and `w6-1r.exit`, from `w6-1r.zsh`, never over `w6-1.out`, then the same step on the `w6-1r` files. A rerun on a marked record makes no cloud call and prints the same block. Where `w6-1.out` holds no block, its teardown count 0, `w6-1r.out` is the block's file, and every later step's `w6-1.out` reads `w6-1r.out`.
- **Keep** `w6-1.out` until W6.4 shows nothing of the setup left: the record is gone, so farcast cannot print the block again, and W6.2's re-pastes, W6.3 and a leftover found at W6.4 each take the block from this file (T4). W6.6 removes it with the walk directory.
- **Record:** the exit, the minutes, the counts, the digest's match, the instance minutes. Of the result's `cloud logs:` lines on stdout, only what `retention` prints: until which dates the provider keeps the audit log, the system logs and events, and the metrics, and whether the applications' output may be among them (T5). Nothing of stderr.

**W6.2, the teardown block (operator, Cloud Shell).** Paste it, and answer "Remove the workload identity pool, its providers, the three service accounts and their roles? (project …) [y/N]" with `y` (`farsight/cli/internal/setupblock/blocks.go:33`, `:374-421`) [read].
- **Expect:**
  - `project number: read`;
  - `reader account binding: removed`, `writer account binding: removed`, `node account binding: absent`;
  - the seven `… grant roles/…: removed`. The conditional `roles/storage.admin` is removed with `--all`, which no walk has run;
  - `provider: deleted` twice, and no other provider listed;
  - `pool: deleted`;
  - `reader account: deleted`, `writer account: deleted`, `node account: deleted`;
  - `Teardown complete.`.
- **Branches:** `Teardown not complete: …` with no policy named means paste it again, the agent first putting the block on the clipboard again from `w6-1.out` (T4). Each line skips what is absent. A just-deleted provider still listed as active can need a second paste [inf]. *(2026-12-27: the terminal walk needed one, most likely for this. Since that day's fix, built offline and not walked, the block leaves out of its list what it deleted or found gone itself.)*
- **Record:** the labelled lines, read through `$SBLABELS` (T4), and the ending.

**W6.3, the second paste (optional, recommended; operator).** The same block again, which the agent puts on the clipboard again from `w6-1.out` and checks with `clipof` (T4). **Expect** `project number: read`, then every other line `absent`, then `Teardown complete.` (`farsight/cli/internal/setupblock/shell.go:239-248`) [read]. This walks the describe of a soft-deleted pool, a deleted account's `NOT_FOUND` line, and a deleted account's `get-iam-policy` (`farsight/cli/internal/setupblock/shell.go:515-522`, `:569-585`, `:692-706`, `:822-834`) [read: facts]. It does not walk a soft-deleted provider's describe: with the pool DELETED, each provider's line reads `absent` with no call (`farsight/cli/internal/setupblock/shell.go:713-736`) [read]. A `not read; kept` is a finding, with nothing left to remove. **Record:** the lines.

**W6.4, Data Access back, then the cloud against the baseline (agent for the console, then operator, then agent).**
- **Data Access** goes back first, as WP.7 recorded it, if W1.0 changed it: the agent offers it in the built-in browser, one yes per change. It goes back before the read, so that `b da project` compares with the baseline: WP.7 read it before W1.0 turned it on.
- **The read:** WP.7's block again, which the agent puts on the clipboard again from its file and checks with `clipof` (T4). Then the agent runs, by T5's clipboard line, `pbpaste | grep '^b ' > w6.txt; chmod 600 w6.txt; pbcopy </dev/null; diff base.txt w6.txt`, which prints labels and counts only. Every line equals the baseline, `b da project` included, but these, which are expected:
  - **pools by state:** one more `DELETED`, two with W4.10, reserved for about 30 days [unverified]. In option (a), W-FED's pool, deleted on 2026-11-24, is purged about 2026-12-24 [unverified]; a purge between WP.7 and W6.4 takes one `DELETED` pool away, so the count can equal the baseline, or read one more with W4.10;
  - **providers by state:** two more `DELETED` per walked setup, or `NOT_READ` where a deleted pool's providers cannot be listed [unverified]; less those of W-FED's pool, if it was purged;
  - **the APIs:** any of the seven the setup enabled, now on, and compute, if enabling container brought it in [unverified];
  - **in a fresh project,** where WP.7 read compute off and so its compute lines `not read`: those lines now read. Expected, if enabling container made them [unverified]: the default network (`networks` 1, `default network` 1), its firewall rules (`firewall-rules`, about 4), the default compute account (`other` accounts plus 1), and its Editor grant (`policy members` plus 1) unless `iam.automaticIamGrantsForDefaultServiceAccounts` is enforced. Every other compute line reads 0;
  - **`policy members`:** Google's service-agent grants for the APIs enabled. The role table's members, the project accounts, `deleted` and pool principals equal the baseline.

The resources are back at the baseline. GKE removed the carrier's forwarding rule and address with the cluster in M2's walk (W6.3 there), which is [inf] on this route. User-managed keys stay 0. Any other difference is a finding, removed by hand only with the operator's yes; a leftover of the setup is removed by pasting `w6-1.out`'s block again, and one of W4.10's setup by pasting `ab2.out`'s (T4). A `b da project` that differs means Data Access did not go back: a finding, put right in the console with the operator's yes, then read again. **Record:** the Data Access sub-types turned back; the diff's labels, each marked expected or not.

**W6.5, the APIs (operator).** In a kept project, the operator decides per API the setup enabled. `services disable` refuses, without `--force`, a service used in the last 30 days or enabled in the last 3, and `--force` also disables its dependents (M3a's deviations 21 and 32). Keeping them on is a reasonable default there. In a fresh project, W6.7's shutdown covers them. **Record:** each API's decision.

**W6.6, local (agent).** `ls -A decoy | wc -l` is 0, and `find config -name credentials.yaml | wc -l` is 0. Then, by T5's clipboard line, `pbcopy </dev/null`: the clipboard may still hold a block naming the project and the IDs, which Universal Clipboard offers to the operator's other devices while it is there. Then list the walk directory and remove it with `rm -rf` on its literal path: the release, the config home, the CA keys, the keyring, the plans and the outputs, `w6-1.out`, `ab2.out` and `ab0.out`, where made, among them. `release` already erased the instance's identity keys, and W4.10's abandon, or T6's, its pending keys. The walk terminal's tab is the operator's to close.

**W6.7, the project (operator):** kept or shut down, as G0a chose. Cloud Shell's history holds the pasted blocks, which name the walk's IDs as public material (D7). Clearing it is the operator's choice.

---

## Results

Walked 2026-12-21, at 4edf229, in the M2 walk's project in the operator's own organization, where key upload is blocked, and torn down to the baseline. G0a was answered and G0b's yes given that day, without the real-API suite. Four findings arose, F1 to F4 ([Findings](#findings-2026-12-21)). Three were fixed at 9d45b75 the same day, and F1's and F4's fixes were re-walked against Google, free ([the re-walk](#the-re-walk-after-the-fixes-j4)).
- **The project and the choices:** option (a), the M2 walk's project, billing linked, with no service-account key on the Mac (the operator's word, and WP.8) and none made; `us-central1`; Q13 open, so walked under the `farcast-` prefix; Little Snitch's prompts allowed as they came; Data Access on for Artifact Registry and Cloud Storage from W1.0 to W6.4; W1.3's pending read, W4.10 and the second pastes chosen, W6.3 then not run (F1); W5.4 and fallback 3 not chosen; `--cost-limit 100`.
- **Who ran what:** the operator typed the values into a Terminal tab of their own; ran every `<step>.op.zsh` in the walk terminal, `install` with its line and its cost question, both `reader grant` runs and `storage deploy`'s `--confirm`; pasted every Cloud Shell block as their FarCast account and answered each `y`; copied each output to the clipboard and typed `copied`; accepted the toolchain's two digests; and allowed Little Snitch's prompts. The agent ran `./check.sh`, the release build and every non-interactive farcast line; opened the walk terminal; wrote every block and put it on the clipboard; read Cloud Shell's output only through T4's filters, and the walk terminal's through T5's files; and made W1.0's and W6.4's Data Access changes in the built-in browser, on the operator's yes. What T1 bars reached the transcript twice (deviations 1 and 3), none of it recorded.
- **The instance's time and cost:** 60 minutes from the cost question's yes to the end of `release`'s rerun, 57 of them to the first run's failure, when the cluster was already gone, by the agent's timing files. By the floor model above [inf]: the instance about USD 0.11; two builds at most about USD 0.06; the per-Pod floor about USD 0.05; the cluster fee up to about USD 0.10 if the free tier does not waive it; the rest cents: about USD 0.2 to 0.35 in all, inside G0b's under USD 5. The bill was not read.
- **The table** holds one row per step, as the M1, probe and M2 walks have. The findings, the deviations found while walking, the follow-ups and the re-walk come after *What this walk settles*, at this runbook's end.

A row may hold exits, kinds, counts, states and booleans; settle times and minutes; the dates `retention` prints; the fixed words `rgfail` and W1.3's greps print; the GKE version; manifests' first 12 hex and the sha256 of `SHA256SUMS`; and "digest matches". Never what T1 bars.

| Step | Result | Notes |
|---|---|---|
| G0a choices; G0b yes | G0a answered 2026-12-21; G0b's yes 2026-12-21 | G0a: project (a), the M2 walk's; the rest stood as proposed on 2026-12-19, the operator answering only the project: `us-central1`; Q13 open, walked under the `farcast-` prefix; Little Snitch's prompts allowed as they came; Data Access for Artifact Registry and Cloud Storage; W1.3's pending read, W4.10 and the second pastes yes; W5.4 and fallback 3 no; `--cost-limit 100`; no real-API suite; the values typed by the operator in a Terminal tab of their own, not in the chat. The operator's word that the Mac holds no service-account key, 2026-12-21. G0b: "Yes, approve G0b", on the items presented (under USD 5; the free IAM objects, with W4.10's set; the cluster, registry, bucket, carrier and push grant; Data Access on at W1.0 and back at W6.4; the teardown; the 2-hour rule; what Google keeps), conditional on WP.1's `./check.sh` passing, which it did. |
| WP.1 commit, `./check.sh` | Passed at 4edf229 | From a clean tree, `git status --porcelain` 0 before and after: "check passed: root + sdk/go + Apple client · go1.27.4 · golangci-lint 2.15.0 · 31 vendored modules · Swift 6.4.4 · model: not run (--model)". Lint 0 issues; `go test -race` ok, the `cli` package in 1,541.7 s; Swift 842 tests on macOS and on the iOS simulator; builds for macOS, iOS and visionOS. The diff from a2b2c9e outside `docs/` held the Apple client (591cfa7), PLAN.md and a planck test: none of farcast's product code, so the steps stood. |
| WP.3 release: OK count, tags, revision, `vcs.modified` | OK 11 of 11; `-tags=farcast_embedded`; revision 4edf229; `vcs.modified=false` | `farcast-release build -targets darwin/arm64` exit 0. sha256 of `SHA256SUMS`: d9d9642e263e041b4ec9db20c565e8d4ee553c710c1bf6e2eae6a43be48b6786. `bin/farcast` the same bytes. One host, not R0. WP.2 before it: the walk directory 0700, `bin/` and `decoy/` 0700 and empty, `walk.zsh` 32 lines taken from this runbook, its helpers defined. |
| WP.4 walk shell: nothing resolved; the variable list; decoy; components | Nothing resolved; `GOOGLE_APPLICATION_CREDENTIALS` alone; decoy 0; four components, each go1.27.4 | `version` exit 0. Manifests' first 12 hex: datasphered d0095149bf60, fatline 49e984103518, shrike 23b21c4b1d31, technocore 75741aa40fc2. The walk terminal opened by the agent in a new Terminal tab with the `env -i` line; the operator sourced `walk.zsh` there, and again after deviation 1, when `digest` read as a function. |
| WP.5 Little Snitch: method; any prompt for oauth2, Resource Manager or plain STS | Prompts allowed as each host was first dialled | As G0a chose; the operator answered the prompts. No prompt for `oauth2.googleapis.com`, `cloudresourcemanager.googleapis.com` or `sts.googleapis.com` was reported, and no EOF [inf: the walk's log keeps no WP.5 entry]. |
| WP.6 blocks written; W5's tested offline, W5.1's narrowings included | Written; tested offline, 29 tests passed | WP.7's block 68 lines, `bash -n` clean. The templates of W2.1 (`n`), W4.2 (`k`), W4.6's add and read (`p`), W5.1 (`a1`), W5.2 (`a2`) and W5.3 (`a3`), filled by a script that prints only line counts and placeholder names; 29 offline tests passed against a stubbed `gcloud` and `kubectl` and synthetic audit entries, the filters dropping no expected line and showing no fake value. Whether they covered W5.1's narrowings is not in the walk's log; no log was cut, so none was filled. Four departures from this runbook, following the code ([Follow-ups](#follow-ups-and-corrections-2026-12-21)). W1.2's network check, option (b)'s, not written. Read-only blocks written during the walk: x1 (WP.7), e1 (F1); and r1, the repository's delete by hand (F3). |
| Option (b): the project created, under the organization or a folder; billing linked (or option (a)) | Option (a): not run | The M2 walk's project, its billing linked (WP.7). |
| WP.7 baseline: APIs, resources, network, IAM, keys, policy, Data Access, org policies, billing, Cloud Shell's sh, awk and gcloud | Taken 2026-12-21, by the operator in Cloud Shell, at its second paste (deviation 2); no stop fired | APIs on: iam, iamcredentials, cloudresourcemanager, container, artifactregistry, storage, compute; off: sts, orgpolicy, gkehub, anthos. Resources: clusters 0; repositories 0; buckets not read (transient [inf]: the diagnostic x1 read 0, two ways); forwarding rules 0; addresses 0; target pools 0; disks 0; instances 0; firewall rules 4; health checks 0; HTTP health checks 0; backend services 0; network endpoint groups 0; networks 1; unmanaged and managed instance groups 0; instance templates 0; default network 1. IAM: pools 1, by state ACTIVE 1 and DELETED 1, the ACTIVE pool predating M2's W-FED, which option (a)'s text omits; providers by state NOT_READ 2, neither pool listing its providers, with or without `--show-deleted` (x1); accounts: project 1, other 1; user-managed keys 0, accounts not read 0; account policies: pool principals 0, account members 0, deleted 0, not read 0. Policy: members 14; project accounts 4; deleted 0; pool principals 0; conditional bindings 1; roles container.admin 1, artifactregistry.admin 1, storage.admin 1, iam.serviceAccountUser 1, container.clusterViewer 0, iam.workloadIdentityPoolViewer 0, container.defaultNodeServiceAccount 0. Data Access: the project none; the organization none, no folder among the ancestors. Org policies: `gcp.resourceLocations` a list policy, allowed 0, denied 0, all ALLOW, so no restriction; key creation enforced false; key upload enforced true; `compute.skipDefaultNetworkCreation` enforced false. Billing enabled: True. Cloud Shell: gcloud 581.0.0; `sh` and `awk` misread, as `sh` and nothing; x1: Ubuntu 24.04, `/bin/sh` a link to bash, awk mawk 1.3.4 20240123. |
| WP.8 the Mac's key evidence; the Downloads search's errors (with any, not read) | Key files 0, search errors 0; ADC `absent`; decoy 0 | Beside the operator's word of 2026-12-21 (G0a). Not a search of the whole Mac. |
| WP.9 free checks | Held | The public repository's main held `manifest/examples/sdk-demo/farcast` and `sdk/go/examples/demo`, and the manifest declares no external host. S3 still names the builder and the fetcher by tag (W4.5's first call). |
| W1.0 Data Access turned on: the sub-types, or not chosen | Admin Read, Data Read and Data Write, for the Artifact Registry API and Google Cloud Storage | By the agent in the built-in browser, on the operator's yes, after the operator signed in there; each row saved ("Changes saved") and read back with its three checks. Before: the default configuration disabled, both rows empty. Cloud Storage for Firebase left off; STS and IAM not chosen. |
| W1.1 setup shown: header, digest, marks, directory modes and ACL entries, file modes and ACL entries, pending state | 1 header; digest matches: yes; farcast 1, the instance 0; four `drwx------`, 0 ACL entries; files not 0600 0, file ACL entries 0; `install setup_shown` | The operator ran `w1.op.zsh` in the walk terminal, and `install` waited at its prompt. `instances` exit 0. The block on the clipboard, `clipof`: the block. |
| W1.2 setup paste: labelled lines, the two count lines and the counts line, ending; the line taken (1 line, 9 fields); option (b)'s network check, or its stop | `Setup complete.` at the first paste; counts 0 and 0, `both 0`; the line came back in two pieces (F4), rebuilt: 1 line, 9 fields | On the operator's `y`. APIs: sts enabled, the other six already enabled. `project number: read`. The pool, the reader and writer providers, and the writer, reader and node accounts created; seven grants added; the reader and writer bindings added. Cloud Shell's copy broke the line at the window's edge, and `grep -E '^s1 '` with `tail -1` kept a first piece of 182 characters and 8 fields, the writer's account cut and the node account missing. From a second copy the agent rebuilt the line from its two lines, checking the project prefix, the number's digits and the six IDs' fixed lengths; the first piece agreed with it, 8 of 8 fields. Put on the clipboard with no newline, never printed. Option (b)'s network check: not run, option (a). The paste's minutes not recorded. |
| W1.3 line back: refused pastes, settle times, `Validate`, question, provisioning, exit, create minutes; the pending read at the question (optional); a failed verification's role and step words; a resume (`w1r` or `w1h`) and its rows | Exit 0; 0 refused; verified, both roles' tokens after 5 s, both providers read back after 7 s; 1 question; 1 provisioning line; 0 warnings; create minutes 6 | The rebuilt line pasted at the prompt (F4). The settle times run from verification's start, not from the paste's end, which came minutes before through the relay. `Validate` passed as the reader: the question followed it. The pending read at the question: 1 question, `w1.exit` absent, `instances` exit 0, `install verified`; then the operator answered `y`. After it: 1 result; the identity line "writer certificate, reader certificate" 1; `state: running`; a registry line. No failed verification and no resume. Billed from the yes, `t.start` the instance directory's birth. |
| W1.4 the record: routes, reader, endpoint, registry, status, `credentials.yaml`, directory modes and ACL entries, files and their ACL entries, markers, decoy | `reader:not_granted`, `reader:certificate`; `routes:reader:certificate,writer:certificate`; `anchor:ok`; no pending entry | `instances` exit 0. The record: endpoint 1, registry 1, `status: running`, certificate routes 2, no reader-grant keys. `credentials.yaml` 0; pending entries 0. Four `drwx------`, 0 ACL entries. Identity files 8, none other than 0600, file ACL entries 0, no `enrolling` marker. `decoy/` empty. The line's files removed. |
| W2.1 node account read back; scopes; logging; endpoints; GKE version | Autopilot took the node account and read it back: `yes`; GKE 1.36.6-gke.1146000, minor 1.36 | The operator's paste: the container API on; `autopilot: true`; node scopes userinfo.email and cloud-platform, Autopilot's default pair, farcast setting none; node pools 0, none made yet, so as the node account 0; logging `SYSTEM_COMPONENTS`; public endpoint `false`; dns external `true`. M2 saw minor 1.36. |
| W2.2 `world` and `instances` before the reader | Exit 0; as expected | `spend` `kernel_absent`; `apps`, `policy` and `identity` `credential_missing`, refused locally; `network` `not_connected`; `seal` skipped, `not_deployed`; `routes:reader:certificate,writer:certificate`; `anchor:ok`; `providers:read:false`; no alerts. `instances` is W1.4's. |
| W3.1 `connect`: plan, route, confirm's exit and kind, status, carrier, minutes | Exits 0; blocked: none; `certificate`; no kind; `"connected":true` twice; carrier 1; 4 minutes | `--plan`, then `--confirm` in the background, then `--status`. The federated writer at GKE's DNS endpoint: walked. |
| W3.2 `reader grant`: plan (writes, grants, route); minutes; IAM lines (0, 1 or 2); result; `rgfail`'s words on a failure | Plan: blocked: none, 6 writes, `1 repository`, `certificate`. Run: exit 0, 1 minute, IAM lines 1 | The operator's terminal run, answered `y`. The one IAM line is ambiguous between the cluster read and the registry probe. "verified read-only" 1; "may now read the image registry" 1; the record: `granted_at`, `scope`, `repository`; `rgfail`: nothing. |
| W3.3 the reader's first reads: six sections, providers, anchor, alerts, `reader:granted` | Exit 0; every section read but `spend` `kernel_absent` and `seal` skipped, `not_deployed`; `providers:read:true,known:2,unknown:0`; `reader:granted` | As the reader: `identity` read, IAM's API listing the pool's providers to the federated reader; `anchor:ok`; no alerts. `instances` exit 0, the reader granted, `certificate`. |
| W4.1 `kernel deploy`: plan, route, confirm's exit and kind, minutes | Exits 0; blocked: none; `certificate`; no kind; under a minute | `--plan`, then `--confirm` in the background. |
| W4.2 `storage deploy --grant-bucket`: plan states, result, `bucketroles`, keyholder, unseal | Plan: `state:missing`, `shared:missing`, `apply:true`, blocked: none, `certificate`; `bucket_grant` `applied`; per role uid 1, other uid 0, shared 0; unseal exit 0 | The operator read the human plan, whose digest equalled the agent's, then `--confirm`, exit 0. Cloud Shell's `k` block: the container and storage APIs on; credentials read; `farcast-builder` exists; `datasphered`'s uid read; `roles/storage.objectAdmin` and `roles/storage.legacyBucketReader` each uid 1, other uid 0, shared 0; `datasphered-0` and `-1` STARTED true, READY false, 0 restarts. The unseal after that one read: exit 0, "holding no application scopes" 1. The minutes to both STARTED not recorded. |
| W4.3 `reader grant --confirm`: plan, minutes, IAM lines (the bucket probe's), the bucket recorded, kind | Plan: blocked: none, 6 writes, `1 bucket` and `1 repository`. `--confirm`: exit 0, 0 minutes, IAM lines 0, no kind; the bucket recorded | The operator read the human plan and checked its digest against the agent's, then `--confirm` with `-o json`. The record: `granted_at`, `scope`, `repository`, `bucket`. With no IAM line, the bucket's probe passed at its first try. `reader grant`'s `--confirm`: walked. |
| W4.4 upload, download, `same`, `ls`, `usage`; the bucket grant read back (N3) | Exits 0; `same`; `"count":1`; no kind; the bucket grant `state:unknown`, `shared:unknown`, `apply:false` (N3) | Upload of 1 MiB, the writer's under `--yes`; the download, `storage ls` and `storage usage` as the reader, with no `--yes`. `storage deploy --plan` exit 0, blocked: none: the reader may not read the bucket's IAM policy, so `roles/storage.objectViewer` and `roles/storage.legacyBucketReader` do not hold `storage.buckets.getIamPolicy` (W5.1's status 7). |
| W4.5 `toolchain`: refused, then mirrored and its minutes, or declined | Refused, then mirrored: yes; 1 minute | By S3's tags: exit 2, 2 digest lines. The operator read both references in the walk terminal and accepted them. The mirror, the writer's under `--yes`, in the background: exit 0. |
| W4.6 push grant: plan states (N3), add, uid and shared counts (or not reached, W4.5 declined) | Push grant `state:unknown`, `shared:unknown`, `apply:false` (N3); blocked: none; `certificate`; add exit 0; uid 1, other uid 0, shared 0 | `build --plan` exit 0, as JSON and as text, 1 add line. The add block, filled from it and never printed, pasted by the operator, `y`: `p add exit 0`. The read-back at least 10 minutes later, at W4.7: the container and artifactregistry APIs on; credentials read; `farcast-builder`'s uid read; `roles/artifactregistry.writer` uid 1, other uid 0, shared 0. W4.10 ran in the wait. |
| W4.7 `run`: F, D, D's push state, apps, kinds, minutes (or not reached, W4.5 declined) | Exits 0; blocked: none twice; no kind; D's push grant `unknown` (N3); 1 alpha, 1 beta, each by digest | F as the reader, `certificate`. The fetch confirm, the writer's, in the background: 0 minutes; D blocked: none, push state `unknown`, shared `unknown`, `apply:false`. The second confirm, started 10 minutes after the add: 2 minutes. The builds pushed by the builder's uid grant. |
| W4.8 `secret set`; `secret ls` (or not reached, after a refused push or W4.5 declined) | Exits 0; no kind; `DB_PASSWORD` 1 | `secret set` the writer's under `--yes`, the value piped and never kept; `secret ls` as the reader. |
| W4.9 `world`, `ps`, `costs`, `usage`, `logs`, components (`ps` and `logs` not reached after a refused push or W4.5 declined) | `world`, `ps`, `costs` and `logs` exit 0; `usage` exit 1, `cluster_unreachable`, then exit 0 (F2); components 3 of 3 `true` | A minute after W4.8. `world`: all six sections read; `providers:read:true,known:2,unknown:0`; no alerts. `ps`: alpha 1, beta 1, no kind. `costs`: no kind. `usage`: the first read `cluster_unreachable`, a second a few seconds later no kind. `logs`: of the demo app's four secret checks, `not-found` 1, then `present` 3, its first check made before W4.8 set the secret. `instances` exit 0: fatline, kernel and keyholder `true`. No RBAC 403 arose [inf: every read but `usage`'s first exited 0]. |
| W4.10 abandon (optional): setup shown, paste, abandon, teardown paste, second paste | Setup shown; `Setup complete.`; abandoned; `Teardown complete.` at the first paste, the pool deleted; the second paste `Teardown not complete` (F1) | In W4.6's wait. `--setup-only`: exit 0; digest matches: yes; the identity directory `drwx------`, 0 ACL entries; file ACL entries 0; `instances` exit 0, `install setup_shown`, the second name's. The setup paste, `y`: all seven APIs already enabled; `project number: read`; counts 0 and 0, `both 0`, with the first instance running; the pool, two providers and three accounts created; seven grants and two bindings added; no line kept. `--abandon --yes`: exit 0; 1 result; digest matches: yes; pending entries 0. The teardown paste, `y`: `project number: read`; both account bindings removed; seven grants removed; both providers and the pool deleted; three accounts deleted. The second paste, `y`: `project number: read`; the reader and writer accounts `not read`, their bindings kept; six grants `absent`; the writer's `roles/iam.serviceAccountUser` grant on the node account `not read; kept`; both providers and the pool `absent`; the accounts kept until a paste completes; `Teardown not complete`. Nothing was left in Google: the first paste had deleted all. |
| W4.11 `storage rm` and `secret rm` under `--yes`: exits, deleted count, statuses, count after (the secret not reached after a refused push or W4.5 declined) | Exits 0; `"deleted":1`, `"status":"deleted"`; `"status":"deleted"`; `"count":0`, no kind | `storage rm` and `secret rm` the writer's under `--yes`; `storage ls` of `walk/` after them as the reader. |
| W5.1 Artifact Registry and Cloud Storage: classes, methods, delegation, role ID, role ID anywhere, key, agent, status (V8); a cut log's narrowed reads | Not cut: activity 14, Data Access 450, each of at most 2000. Every entry made as the writer or the reader carries its role ID, in the delegation subject; no entry with a key (V8) | One paste with W5.2 and W5.3, filled before W6.1 from the anchors. Activity: `user` Artifact Registry `SetIamPolicy` 1, no delegation, the operator's push-grant add; `writer` `CreateRepository` status 0 ×2 and 6 ×4, `SetIamPolicy` status 0 ×2, Cloud Storage `buckets.create` status 0 ×1 and 6 ×2, `storage.setIamPermissions` status 0 ×2, each `writer-role-id` and `role-id-anywhere writer`. Data Access: `reader` Artifact Registry `GetIamPolicy` status 7 ×4, `GetRepository` 0 ×2 and 7 ×4, `Docker-HeadManifest` 0 ×1 and 5 ×5, Cloud Storage `buckets.get` 0 ×7, `objects.get` 0 ×1, `objects.list` 0 ×7, `storage.getIamPermissions` 7 ×1, each `reader-role-id` and `role-id-anywhere reader`; the writer's reads, pushes and object writes, each `writer-role-id`; the nodes' pulls `other-subject`, no role ID; entries with no principal email, the builder's pushes and the keyholder's reads among them, no role ID. Every entry's agent class: other. The block counts by class, not by step, so no refusal is attributed to a probe. |
| W5.2 the cluster's Admin Activity: count against limit, classes, agents, methods, bodies; the reader's reviews, if kept | Not cut: 74 of at most 5000. M2's finding holds: farcast's YAML applies leave no entry but on ConfigMaps and Secrets, with no body; no reader entries; no delegation | `writer`, agent farcast-prefixed, no body: `configmaps.create` 1, `patch` 5, `update` 1, `secrets.patch` 4. The kernel's ServiceAccount, no body: `configmaps.create` 2, `update` 12. A Google service agent, with a body: `gatewayclasses.create` 4, `update` 36, `status.update` 5. Other, `kubectl`, with a body: `roles.create` 1, `rolebindings.create` 1; other, agent other, with a body: `certificatesigningrequests.create` 2 (both GKE's own [inf]). No `selfsubjectaccessreviews.create`: the reader's reviews are not kept in Admin Activity. No `k8s_cluster` entry carries delegation (D11). |
| W5.3 the setup's IAM entries (optional) | M3a's answers hold: a PEM in a request no; the condition yes; a role ID yes; a binding delta naming a role ID yes | Pools: 18 of at most 1000, creates of pools 4 and providers 8, deletes of pools 2 and providers 4: the walk's setup, W4.10's setup and its teardown, each operation's two entries [inf]. Account policies: 9 of at most 1000, ADD and REMOVE deltas. |
| W5.4 ADR 0019's checklist (optional) | Not chosen at G0a | Not run. W5.2 read M2's audit finding again. |
| W6.1 `release`: exit, minutes, teardown line, digest, retention dates, record gone, instance minutes; a rerun | First run exit 1 after 6 minutes, the cluster deleted and the registry's delete refused (F3); rerun exit 0 in under a minute; teardown line 1; digest matches: yes; instance minutes 60 | The first run, in the background: the cluster deleted, its wait at 6 of 15 minutes, then `release`'s own ownership check refused the registry; the record left at `deleting` with no `cloud_deleted` mark; stdout empty, no block; the registry and the bucket left in Google. On the operator's "Yes, delete and rerun" (2026-12-21), block r1 read the repository's labels, `managed-by` farcast and the instance's own, and deleted it: exit 0, the repository then absent. The rerun on the record at `deleting` with no mark: the cluster and the repository absent, so passed; the bucket deleted; retention: audit log until 2028-01-25, system logs until 2027-01-20, metrics until 2028-12-21; workload output may be among them: 0. `instances` exit 0, `"instances":[]`, no pending entry; instance directories 0. Instance minutes, the yes to the rerun's end: 60, 57 of them to the first run's failure. The rerun's file held the block. |
| W6.2 teardown paste: labelled lines, ending | `Teardown complete.` at the first paste | From the rerun's block, `y`: `project number: read`; the reader and writer account bindings removed; the node account binding `absent`; seven grants removed, the conditional `roles/storage.admin` with `--all`: walked; `provider: deleted` twice; `pool: deleted`; the reader, writer and node accounts deleted. |
| W6.3 second paste (optional) | Not run | F1, shown at W4.10's second paste: a paste after a complete teardown could not end complete. After the fix, the re-walk's second paste walked it for an abandon block ([the re-walk](#the-re-walk-after-the-fixes-j4)). |
| W6.4 Data Access back; the cloud against the baseline, `b da project` included | Data Access back; the cloud at its baseline, but the expected lines | By the agent in the built-in browser, on the operator's yes: Admin Read, Data Read and Data Write unticked for the Artifact Registry API and Google Cloud Storage, each saved ("Changes saved"), both rows read back with no checks. Then WP.7's block again, 57 lines, against the baseline: STS off to on, expected, the setup having enabled it; buckets `not read` to 0, the baseline's read transient [inf]; pools by state DELETED 1 to 3, expected, this walk's pool and W4.10's; providers by state NOT_READ 2 to 4, expected, a deleted pool's providers not listable; Cloud Shell's own lines, not the project's: `sh` bash, `awk` mawk, gcloud 595.0.0. Every resource line, the accounts, user-managed keys 0, every policy count (members 14) and `b da project` none equal the baseline. |
| W6.5 the APIs decided | STS kept on | Option (a), a kept project: the runbook's default, the operator saying nothing otherwise. |
| W6.6 local: decoy, `credentials.yaml`, clipboard cleared, walk directory removed | Decoy 0; `credentials.yaml` 0; clipboard cleared; the walk directory removed | No instance or pending entry. The walk directory, 180 entries (the plans, outputs and blocks, the release, the config home with no keys left), listed, then removed with `rm -rf` on its literal path. 16 count-only files, holding no email or ID, kept outside it for this record. The walk terminal's tab is the operator's to close. |
| W6.7 the project | Kept | Option (a). Clearing Cloud Shell's history, which holds the pasted blocks, is the operator's choice. |

Afterwards, each record the walk bears on gets a dated note, and walked text stays as walked: *(2026-12-21, walked: these notes were made by the records pass of 2026-12-21, after the fixes and the re-walk.)*
- ADR 0024's Phasing and Verification;
- ADR 0023's status line;
- the design's "What is not verified" lists;
- AGENTS.md and PLAN.md;
- the plan's §9;
- the code comments that say "[inf] until a walk shows it". *(2026-12-21, walked: not changed in that pass, which edits no code; listed in the backlog, under "From the install walk and its fixes (2026-12-21)".)*

---

## What this walk settles, and what it does not

Each item holds only if its step passes. A failure is recorded as the answer the other way.

**It settles:**
- **The install from the paste,** in a project in the operator's own organization where key upload is blocked, with no service-account key on the Mac and no `oauth2.googleapis.com` dial (W1, WP.5, WP.8): *(2026-12-21, walked: held, in the M2 walk's project: WP.8's counts 0 and 0, ADC `absent`, and no prompt reported for the three hosts WP.5 names [inf: the walk's log keeps no WP.5 entry]; but the line back held only once rebuilt (F4), below.)*
  - the setup block under Cloud Shell's real `gcloud`, `sh` and `awk`, `--condition-from-file` included; *(2026-12-21, walked: held: `Setup complete.` at the first paste, the conditional grant added, under gcloud 581.0.0 at WP.7 and 595.0.0 by W4.10, `/bin/sh` a link to bash run in sh mode, and mawk 1.3.4. Dash was not met.)*
  - the Workload Identity counts at real scale; *(2026-12-21, walked: held: 0 and 0 at each setup, W4.10's with the first instance running, and the re-walk's.)*
  - the line back at the prompt; *(2026-12-21, walked: answered the other way, then fixed. Cloud Shell's copy broke the line in two at the window's edge, and the agent rebuilt it before the paste (F4). Since 9d45b75 the prompt joins the pieces, and the re-walk pasted the copy's own two pieces: 0 refused, verified.)*
  - the verification and read-back under real propagation, inside the 10-minute bound, with their settle times. Whether Google omits an unset display name and returns the name with the number is the read-back's pass (the design's §18); *(2026-12-21, walked: held: both roles' tokens after 5 s and both providers read back after 7 s, from verification's start, so Google's answer met the read-back's exact fields; the re-walk's 3 s and 4 s.)*
  - `Validate` as the reader with `roles/container.clusterViewer`; *(2026-12-21, walked: held, at its one try.)*
  - the cost question; *(2026-12-21, walked: held: `y` at the walk; `n` at the re-walk, "Aborted.", exit 0, no record.)*
  - `CreateCluster` as the federated writer with the node account, which Autopilot takes and reads back (W2.1); *(2026-12-21, walked: held: 6 minutes; W2.1 read the node account back as the default, `yes`.)*
  - the registry's ensure through a token source; *(2026-12-21, walked: held: a registry line, and W5.1's writer `CreateRepository`.)*
  - no `credentials.yaml`, and no ACL on either store or on the keys; *(2026-12-21, walked: held: 0, and 0 ACL entries.)*
  - the pending listing at `setup_shown` (W1.1), and with W1.3's optional read at `verified` (the design's §25). *(2026-12-21, walked: both held.)*
- **The certificate-route writer,** through planck's gRPC and REST, datasphere's Cloud Storage and the cluster's DNS endpoint (W3.1, W4, W5.2), `storage rm` and `secret rm` under `--yes` among them (W4.11). The DNS endpoint was walked only for a reader's token before. *(2026-12-21, walked: held: `connect` at the DNS endpoint in 4 minutes, and every write after it exit 0, but `release`'s registry delete, which its own ownership check refused (F3).)*
- **The reader end to end** (A22-7's open reader evidence, which M2 left open): *(2026-12-21, walked: held; A22-7's reader evidence is walked, on the certificate route.)*
  - `world` with its identity section, and the providers list's shape; *(2026-12-21, walked: held: six sections; providers known 2, unknown 0.)*
  - `ps`, `costs`, `usage` and `logs`; *(2026-12-21, walked: held, `usage` at its second read, a few seconds after a first `cluster_unreachable` (F2).)*
  - the `--plan` and `--confirm` of `kernel deploy`, `storage deploy` and `run`, and `build`'s plan; *(2026-12-21, walked: held, `storage deploy`'s `--confirm` the operator's.)*
  - `reader grant`: verified as a federated reader, its Google grants made as the writer and probed as the reader, by a terminal yes and by `--confirm`; *(2026-12-21, walked: held: by a terminal yes in 1 minute, 1 IAM line; by `--confirm` in 0 minutes, none.)*
  - the reader's resource-scoped reads of the registry and the bucket. *(2026-12-21, walked: held: the download, `ls`, `usage`, `secret ls` and the plans' reads; the IAM policy reads refused, N3 below.)*
- **N3:** *(2026-12-21, walked: see each.)*
  - whether the reader's roles suffice for `Validate`, the listings, the downloads, the lookups and the probes; *(2026-12-21, walked: they suffice.)*
  - whether the reader lacks `getIamPolicy` on the repository and the bucket (W4.4, W4.6, W4.7); *(2026-12-21, walked: it lacks it on both: the plans read `unknown`, and W5.1's Data Access entries hold the reader's `GetIamPolicy` and `storage.getIamPermissions` refused, status 7.)*
  - for the registry or the bucket, whether Google answers a grant not yet propagated with a refusal that farcast retries and then passes. It is settled for a resource only where a retry attributable to its probe was seen and then passed: at W4.3 an IAM line is the bucket probe's; at W3.2 one line is ambiguous between the cluster read and the registry probe, and two mean both retried. With Data Access on, W5.1's status column attributes the refusals per service. *(2026-12-21, walked: not settled for either. W3.2 printed one IAM line, ambiguous between the cluster read and the registry probe; W4.3 printed none, its bucket probe passing at its first try. W5.1 counts by class, not by step, so none of the reader's refused reads there is attributed to a probe.)*
- **V8 and question 12:** what Artifact Registry's and Cloud Storage's Admin Activity entries name for a federated caller (W5.1). *(2026-12-21, walked: every Artifact Registry and Cloud Storage entry made as the writer or the reader carries its role ID, in the delegation subject (`principal://…/subject/<role ID>`), in Admin Activity and in Data Access, and no entry carries a key. By D3's rule the operator decides between per-device subjects, the default, and V8's constant per role; question 12 stays open.)*
- **`release` on a certificate-route record:** *(2026-12-21, walked: answered the other way, then fixed: the walk's instance name began with "farcast-", and `release` deleted the cluster, then refused the registry (F3); after the registry's delete by hand its rerun finished. Since 9d45b75 such a name is refused, checked offline only.)*
  - its teardown block under real `gcloud`, the conditional binding's removal with `--all` included; *(2026-12-21, walked: held: `Teardown complete.` at the first paste, the conditional grant removed with `--all`.)*
  - with W6.3, the describe of a soft-deleted pool, a deleted account's `NOT_FOUND` line, and a deleted account's `get-iam-policy`; *(2026-12-21, walked: answered otherwise: W6.3 was not run. At W4.10's second paste the soft-deleted pool read `absent`, but gcloud answered each deleted account's describe and `get-iam-policy` with PERMISSION_DENIED and "(or it may not exist)", never `NOT_FOUND`, and the block never ended complete (F1). Since 9d45b75 an account reads absent by the project's account list, and the re-walk's second paste ended complete.)*
  - the cloud back at its baseline. *(2026-12-21, walked: held, after the registry's delete by hand (F3), with W6.4's expected lines: STS on, two more soft-deleted pools whose providers cannot be listed, and buckets 0 where the baseline did not read them.)*
- **With W4.10:** `install --abandon`'s block after a whole setup. **With W5.4:** ADR 0019's checklist again. *(2026-12-21, walked: W4.10's abandon block held at its first paste, `Teardown complete.` with the pool deleted; its second paste was F1. W5.4 was not chosen; W5.2 read M2's audit finding again.)*

**It does not settle:**
- revocation timing on a live instance, a second device, renewal and the device commands (M3b.15, M3b.16); *(2026-12-21, walked: still open.)*
- fallbacks 1, 2 and 3, and the console route; *(2026-12-21, walked: still open.)*
- the abandon against a partial setup; *(2026-12-21, walked: still open.)*
- the real-API suite, R0, a project with no organization, and a mandatory proxy; *(2026-12-21, walked: not run.)*
- Q13: the walk runs under the `farcast-` prefix and the other marks; *(2026-12-21, walked: still open; walked under the prefix.)*
- whether a pool's providers go with the pool, since the blocks delete them first; *(2026-12-21, walked: still open.)*
- a soft-deleted provider's describe: once the pool reads DELETED, no block describes its providers (W6.3); *(2026-12-21, walked: still open. WP.7's diagnostic found that a DELETED pool's providers cannot be listed, with or without `--show-deleted`.)*
- propagation's answer for a resource whose probe passed at its first try, or where an IAM line cannot be attributed, unless Data Access shows it (W3.2, W4.3, W5.1); *(2026-12-21, walked: still open, as N3's propagation item above records.)*
- whether GKE refuses a cluster's delete while its create runs (gap 9); *(2026-12-21, walked: still open.)*
- whether Google deletes an account's keys with it, since no key exists here; *(2026-12-21, walked: still open.)*
- the 7-day and 45-day warnings; *(2026-12-21, walked: not walked.)*
- what the reader's reads record under delegation, unless W1.0 turned Data Access on; *(2026-12-21, walked: W1.0 turned Data Access on for Artifact Registry and Cloud Storage, and the reader's reads there carry its role ID in the delegation subject (W5.1). IAM's and STS's were not turned on.)*
- `redeploy`, `git-credential`, the key pin and rotation, `kernel meter` and `kernel confirm`; *(2026-12-21, walked: not walked.)*
- the paths of `storage rm` and `secret rm` that ask: the reader's listing, then a typed count or name (W4.11 walks `--yes` alone); *(2026-12-21, walked: not walked.)*
- of the design's §17, which no label shows or no step reaches: Google's words refusing an IAM call while the IAM API is off, and which project's enablement `roles describe` needs; whether a providers list without `--show-deleted` names `DELETED` providers, and an empty policy's flattened line, both of which the blocks handle either way; signJwt and signBlob acting as the account; and the S3 storage-condition question; *(2026-12-21, walked: still open. F1 answered another of §17's forms: gcloud's answer for a deleted account.)*
- how STS answers a provider not yet applied, or an unknown audience, in a way the settle rule retries (§18, §27), unless W1.3's settle times show a retry: the line reaches `install` minutes after the paste, through the relay; *(2026-12-21, walked: still open: the settle times, 5 s and 7 s, and the re-walk's 3 s and 4 s, do not show whether a try was retried.)*
- the region's and the cluster's shapes, and the Swift parser's copy of them (§18, §25), beyond `us-central1` and one name; and an account email of another shape at Google (§22); *(2026-12-21, walked: still open. The Swift parser also does not join a broken line (F4), which waits in the backlog.)*
- the cloud's words (§19, §20, §23, §25, §27): whether GKE's RBAC 403 names the impersonated account by its email, whether Cloud Storage's, Artifact Registry's and GKE's refusals name the caller or the project's number (B80), the forced-retention warning's format, and `scrubMessage`'s twice-escaped number (B34). farcast withholds accounts at the source and the agent sees no raw output, so only a refusal that arises shows the withheld form (W4.9); *(2026-12-21, walked: still open: none of these refusals arose.)*
- what IAM's audit keeps of `world`'s providers list, and the second `generateAccessToken` of a refresh (§25): no W5 block reads IAM's or STS's Data Access entries, even with those sub-types on; *(2026-12-21, walked: still open.)*
- Cloud Storage and Artifact Registry taking kube's 2LO tokens from a Google-made key or `reader.key` (§23, §24): the key routes, fallbacks above; *(2026-12-21, walked: still open.)*
- of `release` (§26): a rerun on a marked record (branch F), which only a local failure after the cloud deletes leaves; a push to a deleted repository; the spec's merge (B62); a run as root; SIGPIPE; *(2026-12-21, walked: still open. A rerun on a record at `deleting` with no mark was walked instead (W6.1, F3).)*
- what the builds' own records leave conditional (§23 to §25): Windows, the umask, race and normalization results, the walk-tagged probes, compiled and not run, and Part R, the rehearsal; *(2026-12-21, walked: still open.)*
- the macOS app and every FarSight client claim, the SF Symbols on visionOS among them (§25). *(2026-12-21, walked: still open. The macOS install wizard comes next, by the operator's decision of 2026-12-19.)*

---

## Findings (2026-12-21)

Four, from the walk's log. By the operator's decisions of 2026-12-21, "Fix them first", then J1 to J5 "All recommended", the three product defects were fixed at 9d45b75 before this record was written, and `./check.sh` passed on it. F2 waits in the backlog.

- **F1, setupblock: a teardown pasted again after a complete one never ended complete** (W4.10). W4.10's first paste of the abandon block removed everything and ended `Teardown complete.`. Its second paste read the reader and writer accounts `not read`, their bindings kept, and the writer's grant on the node account `not read; kept`, every other line `absent`, and ended `Teardown not complete`. A read-only diagnostic, e1, which printed masked error shapes, found that gcloud, by then 595.0.0, answered each describe and `get-iam-policy` of the three accounts deleted minutes earlier with PERMISSION_DENIED and "(or it may not exist)", never NOT_FOUND, though the caller was the project's Owner. The blocks called an account absent only on gcloud's NOT_FOUND line, which the code had marked [inf].
  - **Consequence:** nothing was left in Google, but a teardown interrupted after its account deletes could never report complete, and W6.3 would only show it again. The operator chose "Paste it, carry on" (2026-12-21).
  - **Fix (9d45b75), by J2:** every account read in a teardown block calls `account_absent`. An account is absent on gcloud's NOT_FOUND line, or on that refusal together with a list of the project's accounts that succeeded and does not name it, read once a run, at the first such refusal. A failed list, an account it names, any other error and a grep error stay `not read`, keep the account and mark the block incomplete. Block texts and digests change.
  - **Re-walked** 2026-12-21: the second paste ended `Teardown complete.`, the three accounts `absent`. Two review findings wait in the backlog: that both signals may lag together right after an account's create [inf], and missing tests.
- **F2, `usage`: one read answered `cluster_unreachable`** (W4.9). The first read exited 1 with that kind; a second, a few seconds later, exited 0 with no kind.
  - **Consequence:** none seen beyond the one refusal; transient [inf].
  - **Decision:** not fixed; it waits in the backlog's section *From the install walk and its fixes (2026-12-21)*.
- **F3, planck's naming and `install`'s rule: an instance named "farcast-…" could not be released whole** (W6.1). The walk's instance name began with "farcast-", which `install` accepted. planck's `repositoryName` keeps such a name whole, so the repository was named as the instance and labelled with the whole name. `DeleteRegistry` reads the instance back with `instanceFromRepository`, which trims the prefix, so `release`'s ownership check expected the shorter name. `release` deleted the cluster, then refused the registry: exit 1, the record at `deleting` with no `cloud_deleted` mark, and no block.
  - **Consequence:** billable resources stranded. The registry and the bucket stayed in Google, and only a delete by hand let `release` finish. On the operator's "Yes, delete and rerun" (2026-12-21), block r1 checked the repository's labels and deleted it, and `release`'s rerun finished (W6.1).
  - **Fix (9d45b75), by J1:** both name rules, config's and cli's, refuse a name that begins "farcast-", in the same words, and `install` refuses it at its first step, before any key is made. `checkRecordIdentity` refuses a record under such a name as `credential_missing`, so every command refuses it before it sends anything. The keeper's, the rehearsal's and the Apple app's copies of the rule follow. planck is unchanged.
  - **Checked offline only** (J4). A review finding waits in the backlog: no test holds planck's repository prefix and config's reserved prefix to agree.
- **F4, cli: the setup line came back in two pieces** (W1.2). Cloud Shell's copy broke the line at the window's edge: a first piece of 182 characters, the break inside the writer's account. W1.2's line kept the first piece alone, which `install`'s prompt would have refused. The agent rebuilt the line from the copy's two lines and the IDs' fixed lengths, and it went back at the first paste (W1.3).
  - **Consequence:** the line as copied, or as W1.2 takes it, could not be given back.
  - **Fix (9d45b75), by J3:** `askLine` joins up to four pieces while their text, with every white space removed, is a proper prefix of this install's line. It rebuilds the line with single spaces and checks it as an answer is checked. A line that breaks the prefix or the bound is refused in `checkAnswer`'s fixed words, quoting nothing. The Swift parser does not join yet.
  - **Re-walked** 2026-12-21: the copy broke again in the same place, and the operator pasted its two pieces at the prompt: 0 refused, the prompt shown once, verified. Review findings on the join's tests and its refusal's words, and the Swift parser, wait in the backlog.

## Deviations found while walking (2026-12-21)

Numbered 1 to 3 from the walk, and R1 and R2 from the re-walk. None of their content is recorded.

1. **The walk terminal's raw screen reached the chat once,** before WP.7. The operator pasted it to ask about a stray quote prompt, against T4. Two lines typed while the nested shell started had been read by it [inf]. The operator sourced `walk.zsh` again, and `digest` then read as a function.
2. **WP.7's first paste ran on the Mac, not in Cloud Shell,** in a shell with no `gcloud` [inf: most likely the walk terminal]. Every read printed `not read`, and nothing reached Google. Its lines were kept apart, never as the baseline, and the block went again into Cloud Shell.
3. **Part of the instance name reached the session transcript** (W6.1). The agent's masked print of `release`'s refusal left the expected label value unmasked.

- **R1. The re-walk's values came out wrong.** The project file held a stray character and a space before the id, and no line end; the operator entered it again before anything reached Google. The instance file then disagreed with the name the walk shell gave `install`, and the agent set it to the pending entry's name. A directory listing made in finding that printed the re-walk's instance name into the transcript.
- **R2. A stray terminal tab.** The agent's first line in a new tab carried a placeholder path, a `cd` to a missing directory, which changed nothing. The operator closed every tab, and the re-walk ran in one fresh tab.

## Follow-ups and corrections (2026-12-21)

The steps above stay as walked. What the walk found wrong in them, for a later walk of this runbook:
- **W1.2's line.** `grep -E '^s1 '` with `tail -1` keeps only the first piece of a copy Cloud Shell broke at the window's edge. The walk rebuilt the line from the IDs' fixed lengths (F4). Since 9d45b75 `install` joins the pieces, so the line can go back as copied: the operator pastes the copy's pieces at the prompt, as the re-walk did.
- **WP.7 and G0a's option (a).** Option (a)'s text omits the project's ACTIVE pool, which predates M2's W-FED: M2 counted the pools without DELETED, 1. That pool and every DELETED pool answer the providers list with an error, with or without `--show-deleted`, so the baseline's providers line reads `NOT_READ` once per pool. The baseline's first buckets read was `not read`, transient [inf]: the diagnostic x1 read 0 two ways, and W6.4 read 0.
- **Cloud Shell's tools.** Ubuntu 24.04; `/bin/sh` a link to bash, so the blocks run under bash in sh mode, as on macOS, not under dash; awk mawk 1.3.4 20240123. WP.7's `b sh` and `b awk` lines misread them, as `sh` and nothing; W6.4's read bash and mawk. Cloud Shell's gcloud updated from 581.0.0 to 595.0.0 between sessions.
- **WP.6's templates** departed from this runbook, following the code: `kubectl` takes no `--quiet`, which T5 gives it as it gives `gcloud`; W5.1 and W5.2 filter by timestamp from the anchors' NotBefore date, not `--freshness=1d`, so W5 is filled before W6.1 erases the anchors; W5.3 tests `assertion.subject.dn.cn`, the condition alone, not M3a's issuer CN; W2.1 takes the cluster and the region from the record.
- **W4.10's and W6.3's second pastes, and T6.** Their expectation of "a deleted account's NOT_FOUND line", and T6's line on `not read; kept`, were wrong for gcloud 595.0.0 (F1). Since 9d45b75 an account reads `absent` on gcloud's NOT_FOUND line or by the project's account list.
- **W4.9's logs.** The demo app's first secret check ran before W4.8 set the secret: `not-found` 1, then `present` 3. "`present` only" assumed a later tail.
- **The instance name.** Nowhere did this runbook ask that the name avoid the `farcast-` prefix. `install` now refuses it (F3).

## The re-walk after the fixes (J4)

Re-walked 2026-12-21, at 9d45b75, free, by the operator's decision J4: in the M2 walk's project, `us-central1`, `--cost-limit 100`, the cost question answered `n`, no Data Access, nothing billable. Its release: revision 9d45b75, `vcs.modified=false`, `-tags=farcast_embedded`, OK 11 of 11, the sha256 of `SHA256SUMS` 0c53e38db2647f31d76d28eae9cbd4427f25ad207d3c984d23b2431753c6d676, the four manifests' first 12 hex equal to the walk's. The walk shell as at WP.4: nothing resolved, `GOOGLE_APPLICATION_CREDENTIALS` alone, decoy 0, four components each go1.27.4; WP.8's counts 0 and 0, ADC `absent`. The operator ran `install` in the walk terminal, pasted each block as their FarCast account and answered it; the agent ran the abandon and every other step. F4's and F1's fixes were walked against Google; F3's stays checked offline only. Its deviations are R1 and R2, above.

| Step | Result | Notes |
|---|---|---|
| RW1.1 setup shown | 1 header; digest matches: yes; farcast 1, the instance 0; four `drwx------`, 0 ACL entries; `install setup_shown` | Files not 0600 0; file ACL entries 0. The block's project line the saved project. |
| RW1.2 setup paste | `Setup complete.`; counts 0 and 0, `both 0` | All seven APIs already enabled; `project number: read`; the pool, both providers and three accounts created; seven grants and two bindings added. The copy broke the line again as at the walk: 2 pieces, the first 182 characters, the break inside the writer's account, no white space at either end of a piece. The agent put the copy's own two pieces on the clipboard as copied, with no final newline. |
| RW1.3 the line back; the cost question | 0 refused; the prompt shown once; verified, tokens after 3 s, read-backs after 4 s; `n`: "Aborted.", exit 0 | The operator pasted the two pieces at the prompt. 0 provisioning lines; 0 warnings; no record; `instances` exit 0, `install verified`. F4's fix: walked. |
| RW2.1 `install --abandon --yes` | Exit 0; 1 result; digest matches: yes; pending entries 0 | By the agent. No record; config files 0, this machine's keys erased. |
| RW2.2 first teardown paste | `Teardown complete.` | `project number: read`; both account bindings removed; seven grants removed; both providers and the pool deleted; three accounts deleted. |
| RW2.3 second teardown paste | Every line `absent`; `Teardown complete.` | `project number: read`; the node account's `roles/iam.serviceAccountUser` grant read too; the three deleted accounts `absent`. F1's fix: walked. |
| RW3 the cloud; local | The walk's end state, but one more soft-deleted pool | The baseline block again, 57 lines, against W6.4's: pools by state DELETED 3 to 4, providers by state NOT_READ 4 to 5; every account, key (0), policy count and resource line equal. Decoy 0; config files 0; `credentials.yaml` 0; the clipboard cleared; the walk directory, 31 entries, removed by its literal path. |
