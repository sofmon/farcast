# Backlog

Work that is known, not critical, and set aside until FarSight's graphical install works. Then it is fixed, item by item.

## The rule

Every review finding is sorted when it is found (the operator's decision, 2026-12-13, during ADR 0024's M3b.10):

- **Fixed in the step that found it:**
  - a product defect an operator can meet that loses or strands data, or acts without consent;
  - a security or privacy hole;
  - anything a later step builds on: an interface, a record format, a decision.
- **Added here:**
  - a missing test for behaviour that is already right;
  - wording, comments and other cosmetics;
  - a gap that predates the step and lies outside it.

Accepted limitations, which are not work to do, stay where the design records them: as known gaps in the design notes (for M3b.10, [the ADR 0024 design](design/adr-0024-design.md) §23).

Each item names its origin, what is wrong, why it waited and the fix it needs. When one is fixed, delete its entry in the same commit as the fix.

## From ADR 0024's M3b.10 (review round 10, 2026-12-13)

### B1. `secret set`'s "replaced" result is untested
- **What.** After `--force` replaces an existing secret, no test checks the human line ("✓ replaced …" against "✓ stored …") or the JSON `replaced` field. It is the only place the operator learns that an old value was overwritten.
- **Why it waited.** The behaviour is right; the gap predates M3b.10.
- **Fix.** A row in the cli's secret write tests: `--force` over an existing secret asserts the whole first line and, under `-o json --yes`, `"replaced":true`; a control row on a new name asserts "✓ stored" and `"replaced":false`.

### B3. Other JSON result fields are untested
- **What.** `secret rm`'s `status`, `storage cp -r --skip-existing`'s `skipped` and `secret set`'s `trimmed_newline`. Each can be dropped from the JSON with no test failing.
- **Why it waited.** The behaviour is right; the fields predate M3b.10.
- **Fix.** `-o json --yes` rows that compare the whole JSON document for each.

### B4. Refusals after the yes are not run under `-o json`
- **What.** No test runs these under `-o json --yes`: the upload's and `secret set`'s "already exists" (exit 2, usage), and `storage rm -r`'s and `storage key rekey`'s keyring-changed refusal (kind `internal`).
- **Why it waited.** The product maps kinds and exit codes in router code shared by every mode, and the human `--yes` rows pin them, so no command-specific JSON code is unpinned.
- **Fix.** Optional rows through the router under `-o json --yes` asserting exit code, kind and stream.

### B6. JSON-mode warnings of `storage ls` and the download are untested
- **What.** Under `-o json`, `storage ls`'s listing warning (an object whose name does not authenticate) and the download's skip warning (a key that would leave the destination) are printed on stderr, but no test checks either in that mode.
- **Why it waited.** The behaviour is right; both predate M3b.10.
- **Fix.** `-o json` rows that assert the exact warning on stderr and the JSON result on stdout.

### B7. Test comments left unwrapped
- **What.** Several test doc comments added in M3b.10's fix round 9 run past the files' usual width (in the storage, release, writes, deletes, upload and sources tests).
- **Why it waited.** Cosmetic.
- **Fix.** Re-wrap without changing a word.

### B8. Nothing inside the cli tests refuses the real Cloud Storage adapter
- **What.** A test row that resolves an instance's storage to the real `gcs` adapter would try to reach Google. Today only the network sandbox the tests run under stops it; M3b.10's round 9 probes hit it, and the sandbox stopped them at the name lookup, so nothing left the machine.
- **Why it waited.** The sandbox is mandatory for every test run and held. The gap predates M3b.10.
- **Fix.** A seam in the storage package that opens a provider, defaulting to the real one, which the cli's test defaults set to refuse `gcs`.

### B9. `storage cp -r` of a prefix that does not end at '/'
- **What.** `cp -r <instance>:notes out` takes every key that starts with "notes", including `notes.txt` and `notes-old/b`, and writes them as `out/.txt` and `out/-old/b`. `--force` replaces a file at such a name.
- **Why it waited.** It predates M3b.10, and aligning the prefix at '/' changes what the command does, which is a product decision.
- **Fix.** Decide whether a prefix aligns at '/'; then change the mapping and its tests.

### B10. A partial `-r` copy that stops at an existing key says no count
- **What.** A plain `cp -r` upload stopped at a key that already exists, or a download stopped at a local file that already exists, exits 2 with the earlier objects already written, and does not say how many.
- **Why it waited.** It predates M3b.10, whose spec kept the refusal's words.
- **Fix.** Say how many objects were copied before the stop, in both directions, with rows.

### B11. One download test depends on the umask
- **What.** The test that a download makes owner-only directories catches a world-readable mutant only under a umask that leaves group or other bits (022 on the dev Mac).
- **Why it waited.** Test robustness only; the product is right.
- **Fix.** Set and restore the umask inside that test, or check the mode the code asks for rather than the one the file gets.

## From ADR 0024's M3b.10 (fix round 10 and review round 11, 2026-12-13)

### B20. A first write with an unusable keys.yaml creates the bucket before it fails
- **What.** Before anything is sent, a first write checks only that `keys.yaml` exists, not that it loads. With a `keys.yaml` that is present but unusable (corrupt, empty, a directory, the wrong mode, or a newer farcast's), the write creates the bucket and records it as created, then fails on the keyring. If the operator then discards the bad file, every later write is refused because the bucket was created, and the empty bucket stays blocked until it is removed outside farcast. A wrong mode or a newer version recovers without that, by `chmod` or the newer farcast.
- **Why it waited.** The operator's decision, 2026-12-14: it needs a hand edit or disk damage, which already loses that keyring. The review's two verifiers disagreed: one sorted it fix-now (the strand the rule names), the other backlog. Since round 9's change; at 49e06f3 a retry made a fresh keyring.
- **Fix.** On a first write whose record names no created bucket and a `keys.yaml` here, load and parse it before the provider opens, discarding the result, so an unusable keyring fails with nothing sent. Storage rows for a corrupt, empty, directory and wrong-mode file, each asserting that nothing was ensured and the record is unchanged, then that a write after removing the file converges; one `storage cp --yes` row and one `storage deploy` row; a mutant that drops the check.

### B12. `storage.Open` accepts `Mint` together with `WithoutKeyring`
- **What.** The keyring check before the provider opens is skipped under `WithoutKeyring`, but the bucket is still created and stamped as created under `Mint`. So that combination would record a created bucket with no keyring anywhere, and every later write would be refused.
- **Why it waited.** No caller passes both: the upload, `secret set` and `storage deploy` pass `Mint` alone, and `release` and `usage` pass `WithoutKeyring` alone. No operator can reach it.
- **Fix.** Refuse the combination among Open's option checks, beside `ErrMintNeedsWriter`, with one row.

### B13. A first write killed after the keyring is made never announces it
- **What.** Since M3b.10 the keyring is made before anything is sent, but the "Created the storage keyring" lines, the key-loss warning and the back-up line print only after `storage.Open` returns. A run killed in between (a closed terminal, SIGKILL, a crash) leaves a keyring that no later run mentions, since a retry finds it already here.
- **Why it waited.** Nothing is lost and nothing is sent without consent; only the back-up prompt is missed. Ctrl-C and SIGTERM still print the report.
- **Fix.** Print the keyring lines as soon as it is made (a callback or notice sink the cli hands Open), or remember that the keyring has not yet been announced.

### B14. Two storage paths are untested
- **What.** No cli test checks that a failed first write's report prints the provider's notices (a forced retention window), and no storage test reaches `openKeyring`'s stat error on a read of an intent record.
- **Why it waited.** The behaviour is right.
- **Fix.** A router row where the bucket's creation reports a forced retention window and the check then fails, asserting the exact "Warning: …" line on stderr; a storage row reading an intent record with the instance's datasphere directory unsearchable, asserting the stat's error.

### B15. `storage key import` into a fresh keyring hides the imported objects
- **What.** Import merges the incoming keyring into the one here, and the merge keeps the one here's name key active. Imported into a freshly made keyring, the instance's existing objects no longer list or read, though the keyring looks healthy.
- **Why it waited.** It predates M3b.10, and import's own comment names the hazard. After M3b.10's change it needs a contrived state: an intent record for a bucket that another machine filled.
- **Fix.** Refuse, or warn and name the keyring to discard, when the two keyrings share no name key and the one here has no scopes, as the scope merge already does; rows for both merge orders.

### B18. Small output and test-fake gaps
- **What.**
  - The storage session report prints a provider's notice, the keyring's path and the instance directory's path raw. No cloud text reaches the notice today, and the paths are the operator's own.
  - A download's "does not map to a path inside" error prints the destination with `%s`, where the other download message escapes it; the warning line now escapes both.
  - A comment in the session report reads "gu ard".
  - The storage package's test fake returns no bucket with a forced retention notice, so a test that injects that notice would crash.
- **Why it waited.** Cosmetic or test-only.
- **Fix.** Pass the notice and the paths through the terminal-safe escape, match the download message, fix the typo, and make the fake return the bucket with the notice.

### B19. Decide: bidi and C1 characters in JSON output
- **What.** Under `-o json`, error envelopes and listings keep bidi and C1 characters literal, because JSON escapes only control bytes. M3b.10 decided that the JSON form escapes a key as JSON does.
- **Why it waited.** It is a decision, not a defect.
- **Fix.** Decide whether JSON output escapes these too; if so, change the encoder and add rows.

### B21. `check.sh`'s time limit for the cli tests is getting close
- **What.** `check.sh` step 6 ends any test binary after 30 minutes. The `cli` package took 1,210 s in M3b.10's check, and once took 1,714 s on a loaded Mac during M3b.9, against a limit of 1,800 s. Each step adds tests, so a loaded Mac may soon end a run that would have passed.
- **Why it waited.** Every check so far finished inside the limit; it is a gate's robustness, not a product defect.
- **Fix.** Raise step 6's limit for the `cli` package (the fix rounds ran it with 40 minutes), or split the package's slowest tests, and update the comment beside it.

## From ADR 0024's M3b.11 (review round 1, 2026-12-15)

### B22. A consent test still exempts the deploy plans from its installer-key check
- **What.** `TestWriterNeverOpensBeforeConsent`'s "answered no" rows skip the check that nothing reads `credentials.yaml` before the question for `connect`, `redeploy`, `build`, `kernel deploy`, `storage deploy` and `run` (the `d5` field in `m3b8d_test.go`). Its comment says those plans read the registry with the installer's key before their question. Since M3b.11 they read as the reader or not at all, so the exemption is no longer needed and the comment is untrue.
- **Why it waited.** The behaviour is right: the test passes with the exemption removed, and the installer-key scan still covers the shipped code.
- **Fix.** Drop the exemption so every row asserts that nothing reads `credentials.yaml` before the answer, and remove the `d5` field or reword its comment.

### B24. A gone kept build's refusal names remedies that are refused
- **What.** When a `redeploy` or `run` plan could not read the registry and the writer then finds a kept build gone, the refusal always ends "or run 'farcast reader grant X' so plans read the registry, or plan with --yes". On a record whose reader is not set up, which is every record `install` writes, `reader grant` is refused, and `--plan` with `--yes` is refused as exclusive. The plan's own notice names the right steps for the reader's state.
- **Why it waited.** Wording. The text's other remedies (`--source`, `--embedded`) work, so the operator is not stuck.
- **Fix.** Build the tail from the plan's unread state, as the notice does, and say "or run it with --yes, which plans as the writer". Rows for reader route none and a key not uploaded.

### B25. `storage key rekey` reports "nothing to rekey" when the reader's listing fails
- **What.** If the reader may open the bucket but its listing fails (a 403 from a deny policy or a condition added in the console), rekey prints the error as a warning, then "nothing to rekey", and exits 0; `--dry-run` reports 0 objects. The spec says such a read is refused. Separately, the Cloud Storage adapter maps a 401 or 403 to a permission error only when it validates the bucket, not on a listing or a read. So the deletes' "run reader grant again, or run it with --yes" remedy for a refused listing never shows against Google.
- **Why it waited.** Nothing is lost or written: the old keys stay in the keyring, so every object still reads, and the error is printed. The trigger needs a deny policy or a condition. Warning and going on after a listing error predates M3b.11 and is also what the writer's path does.
- **Fix.** Refuse rekey's failed reader listing with its error and the reader's remedy, as `rm` does, and map 401 and 403 to the permission error in the adapter's listing and read too. Rows for rekey, `--dry-run` and a plain 403.

### B26. A failed reader read offers `reader grant` and `--yes` where neither helps
- **What.** When the reader's open of the bucket fails for a delete, the refusal adds "run 'farcast reader grant X' again if its grant was lost, or run it with --yes" to every cause but a missing bucket and a missing keyring. For a record with no storage yet, or a bucket another instance owns, neither remedy changes anything. On a record with no usable reader and no bucket, `rm` and `rekey` ask their first question, and `secret rm` its typed name, before the writer reports that there is no storage.
- **Why it waited.** Nothing is deleted and nothing is sent unasked. Wording and flow.
- **Fix.** Add the remedy only where the failure is the reader's credential (a permission error, or a refusal from the reader's source or token source), and return any other refusal as it is. Optionally refuse a record with no bucket before any question. Rows for no bucket recorded, on the reader's and the writer's path.

### B27. `release` with an unreadable reader state is untested
- **What.** If `release` cannot tell the reader's state (a failing stat of `reader.key` or of the identity store), it leaves the bucket uncounted and the writer counts it after the retype. That is right, but no test reaches it: a mutant that treats the bucket as counted, which would let `release` drain a bucket holding objects without `--delete-data`, survives every release test.
- **Why it waited.** The behaviour is right today.
- **Fix.** A terminal `release` row, without `--yes`, whose reader state fails, asserting that the writer counts the bucket after the retype and that a bucket holding objects stops the release without `--delete-data`.

### B28. No answer to `release` ends the cluster's cost where the writer cannot look into the bucket
- **What.** Where the instance's writer may not open or may not count the storage bucket, for example after its storage role was taken away, `release` stops before it deletes anything, however it is answered and with `--delete-data` too. The cluster bills on. Until 2026-12-30 a release at a terminal whose reader had counted the bucket deleted the cluster and the registry and stopped at the bucket. *(The words are done, 2026-12-30: both refusals say that nothing was deleted and that the cluster may still be running and billing.)*
- **Why it waits.** It is for the operator to decide. The way out is to give the writer its role back, or to delete the cluster in the provider's console and run `release` again once the bucket can be reached.
- **Fix.** Decide whether `release` needs a way to end the cluster's cost and leave a bucket that nobody can count, with the bucket, this machine's keys and the record kept at `deleting`. If so, by a flag of its own or by an answer, and what the question and the plan then say. Cost control speaks for it. Against it speaks that every release now counts before it deletes anything, which is one rule for all answers.

### B29. `reader grant` grants on the record's repository field without checking it is the instance's
- **What.** `reader grant`'s plan, its question and the record name the registry by its prefix, but the grant and the probe go to the repository the record's repository and location fields name, and nothing checks that the two agree or that the repository belongs to the instance. A hand-edited record whose repository field names another instance's repository in the same project would grant this instance's reader read access to that repository. `release` deletes the repository by the same field, and its ownership check takes the instance from that same name, so it would not catch such an edit either.
- **Why it waited.** It needs a hand edit of the operator's own config directory, which already holds the instance's keys. An untouched record always writes the prefix and the repository together. `release`'s use of the field predates M3b.11. *(2026-12-25: `release`'s plan, the install wizard's W7, names the repository by the prefix too, so it would show another one than `--confirm` deletes on such a record.)*
- **Fix.** Check that the repository field names the instance's own repository (derived from the instance's name) before granting, probing or deleting, and refuse otherwise; bind the repository itself into `reader grant`'s plan and `release`'s. Rows for a record whose fields disagree.

### B30. Storage reads point at `reader grant` while the record names a bucket not yet created
- **What.** A first storage write, and a `storage deploy` that stopped, record the bucket's name before the bucket is there. The storage reads that run as the reader then refuse, with nothing sent: the reader is not yet granted that bucket, run `farcast reader grant $INSTANCE`. That command passes over a bucket that was only named (fixed 2026-12-25), so it grants nothing there and the reads say the same again, until `storage deploy` or a storage write makes the bucket.
- **Why it waited.** Nothing is lost or sent, and the write or the deploy the operator runs again anyway ends it.
- **Fix.** In `readerTarget` (`googlecreds.go`) leave a bucket recorded but not created out of the reads' "not yet granted" state too, and say that `storage deploy` or the next storage write makes it. The row in `storageintent_test.go` that holds today's refusal changes with it.

### B31. The pure reads offer `--yes` on a machine that cannot open the writer
- **What.** When the reader may not read the bucket, `storage ls`, `storage usage`, a download and `secret ls` add "or run it with --yes, which reads the bucket as the writer" whenever the record's writer route allows it. On a machine without the writer's key (no `credentials.yaml` on the Google-made-key route, or no writer keys on the certificate route), that `--yes` is then refused. The deletes check for the writer's key, by a stat that opens nothing, before they offer `--yes`.
- **Why it waited.** Wording: the `--yes` run is refused cleanly, with nothing sent.
- **Fix.** Offer `--yes` only where the writer's key is also here (the same stat-only check the deletes use), with rows for both routes.

### B32. Google's refusals are kinded `internal`
- **What.** `reader grant`'s probe timeout wraps a registry refusal or a storage permission error, and the JSON error kind is `internal`, the kind for farcast's own bugs; the matching cluster timeout is `forbidden`. The same holds for a reader's 403 from the pure reads: the CLI maps neither refusal to a kind.
- **Why it waited.** A CLI-wide gap that predates M3b.11; the text of each refusal is right.
- **Fix.** Map the storage permission error and the registry refusal to `forbidden` where errors are classified, with rows for a probe timeout and a refused `storage ls`.

### B33. Help and refusal texts M3b.11 left behind
- **What.**
  - The text shared by `build`, `kernel deploy` and `storage deploy` says a terminal run checks the installer key by a stat of `credentials.yaml`; on the certificate route it checks this machine's writer keys.
  - The storage help says `rm` lists as the reader once one is granted; under `--yes` it lists as the writer.
  - `rm`'s `-y` line says it is needed with no terminal when an object is found; with no usable reader it is needed whatever the bucket holds, and the help's "with nothing found rm asks nothing" is untrue on that path.
  - `release`'s note after a failed reader count says "the writer counts it after your answer" also with no terminal and no `--yes`, where the run is refused without asking.
  - For a reader that is verified but not granted a resource, the remedy says "'farcast reader grant X' verifies it"; it grants it.
  - Two writer-route refusals say "the instance's Google API calls on the uploaded-key (or public-key) route are not made"; since M3b.11 the reader's are, and only the writer's are not.
  - `storage deploy --grant-bucket`'s plan says its policy write "removes the shared one from them" also when it could not read whether the bucket grants the shared principal; the terminal's question says "if it holds them" (fix round 1).
  - One line of `reader grant`'s help is no longer wrapped.
- **Why it waited.** Wording.
- **Fix.** Reword each to match the code, and pin the texts in the usage tests and release rows.

## From ADR 0024's M3b.12 (build, 2026-12-16)

### B34. `world`'s scrub keeps a project number escaped twice
- **What.** `world` replaces the project's number in a section's message only where no digit stands beside it, and undoes one URL escape before it: in `projects%20<number>` the number is replaced, but in a twice-escaped `projects%2520<number>` the escape's `0` is taken for a digit beside the number, and the number stays in the document (`replaceNumber`, `farsight/cli/internal/cli/worlddoc.go`).
- **Why it waited.** No Google message is known to escape a path twice, and the number is the project's, which the provider knows. M3b.12 fixed the scrub's case and its principal composition (F8b), and left this limit recorded.
- **Fix.** Let the escape check walk back over any number of `%25` repeats, as the principal's separators do, with rows for `%2520`, `%252520` and a lower-case escape.

### B35. Only `world`'s identity section checks that a federation has the record's endpoint mode
- **What.** M3b.12's mode guard refuses, before anything is sent, a certificate-route record whose reader federation's mode differs from its cluster endpoint's, but only in `world`'s identity section. The certificate route's two openers, `certificateReaderCredential` and `certificateWriterCredential`, do not compare the federation's mode (`kube.Credential.FederationMode`) with the record's before the store opens. The cluster path is paired when it mints, and the storage and registry token sources have no mode check.
- **Why it waited.** A shipped farcast's federation is always Google's, so a mismatch needs a hand-edited record with a loopback endpoint and its `cluster-ca.crt`. A guard in the openers could refuse existing certificate-route tests whose records pair the loopback federation with a Google-mode endpoint; they were not counted.
- **Fix.** Compare the modes in both openers, before the store opens, refusing `endpoint_refused` with nothing opened or sent; move the fixtures that pair them otherwise; rows for both openers, in both directions.

### B36. `instances` hangs on a FIFO `metadata.yaml`
- **What.** `LoadInstanceMetadata` reads a record with no check that it is a regular file, so a FIFO at an instance's `metadata.yaml` blocks `instances`, and any command that names that instance, until something writes to it. Since M3b.12 the router checks each record before it reads it for its warnings (`CheckInstanceRecordFile`), so the router itself does not hang, but `instances`' own read of the record is not checked.
- **Why it waited.** It predates M3b.12 and needs a FIFO planted in the operator's own config directory; nothing is lost or sent.
- **Fix.** Check the file in `LoadInstanceMetadata` itself, as `CheckInstanceRecordFile` does (a regular file, or nothing), so every reader of a record refuses a FIFO, a symbolic link or a directory in config's words, `record_unreadable` in `instances`; rows for `instances` and one command, each returning within a bound.

## From ADR 0024's M3b.12 (review round 1, 2026-12-16)

### B38. `credential_expired` is documented as told before anything is sent
- **What.** Two code comments, on `errCredentialExpired` and on its case in `clusterKind`, say an expired anchor is reported "before anything is sent"; the README's kinds table said so too, until M3b.12's records rewrote its row. That holds for the reader. The writer's anchor is found when the writer opens, after the command's consent, which under `--confirm`, and in a terminal run on a record that names a reader route, comes after the plan's reads as the reader.
- **Why it waited.** Wording; the error itself is right.
- **Fix.** Say that the reader's is told at its open with nothing sent, and the writer's when the writer opens, after consent and after any reads the plan made as the reader.

### B39. Three Swift remedies name steps that cannot work
- **What.**
  - A reader recorded on the public-key or Google-made-key route is offered `reader init`, the script, `reader record` and `reader grant`, each of which refuses that route. No command writes such a record today.
  - On the certificate route, a record with no reader block but this Mac's reader keys present is told "this Mac holds no reader keys", while the listing's roles name the reader.
  - On the certificate route, a reader not yet granted is offered `reader grant` even when this Mac's anchor has ended, which `reader grant` then refuses.
- **Why it waited.** Wording in the app's remedies; every case needs a record that only fixtures make until M3b.14, and nothing is sent or changed.
- **Fix.** No remedy for those two reader routes; branch the certificate `key_missing` step on the roles; name the ended anchor in place of `reader grant`. Rows for each.

### B40. Settings' text on what a Refresh tells Google lost a clause
- **What.** M3b.12 rewrote Settings' disclosure. On the uploaded-key route, which every reader a command writes today is on, it no longer says that Google can time each read; on the certificate route it does not say that each exchange shows Google a stable ID for this Mac's reader leaf, which AGENTS.md states.
- **Why it waited.** Wording: nothing new is sent on the uploaded-key route, and the README states both facts.
- **Fix.** Make the "Google learns the account, this Mac's address and the time of each read" clause cover both routes, and name the leaf's stable ID on the certificate route.

### B41. The Swift decoders' strictness on a malformed identity is untested
- **What.** The decoders refuse a present but malformed `instance.identity` or listing `identity.routes`, which is right, but two mutants that make them lenient survive every Swift test. No world vector carries a refused record's `"identity": null`, and the hand-made test document for that case skips its identity section, where Go reports an error in all six.
- **Why it waited.** The behaviour is right today.
- **Fix.** Rows that expect a shape refusal for each malformed form; the refused-record test document made as Go makes it; optionally a world vector for a refused record.

### B42. The reader tests no longer check which commands reach IAM's API
- **What.** M3b.12 let a test helper accept any request to the fake IAM API that carries the reader's token, for every caller, because `world`'s identity section now makes one. The plans and `ps`, `logs`, `costs` and `usage` lost the check that they send nothing there. Since M3b.14 `install`'s verification reaches IAM's API too: it reads each of its roles' providers back as the reader (`verifyEnrolment`), so `world` is no longer the only command that builds an IAM API client.
- **Why it waited.** The check is a guard against a later change: of the read commands, only `world` builds an IAM API client; `install`'s verification builds one too, as the reader, and its read-backs are counted by its own tests.
- **Fix.** Give the helper an expected count of IAM API requests per command: one for `world`, one per verified role for `install`'s verification, none for the others.

### B43. The router skips the anchor warning of an instance whose name holds a backslash
- **What.** The router's record check refuses a name with a backslash as "not one directory", though on macOS and Linux a backslash is an ordinary filename byte. `instances` lists such an instance; the router gives it no anchor warning.
- **Why it waited.** It needs a hand-made directory name; nothing is lost or sent.
- **Fix.** Refuse only an empty name, `.`, `..` and names holding `/` or the platform's separator; rows for a backslash name in the check and the router.

### B44. The router's anchor warning says "ends in 1 days" and "ends in 0 days"
- **What.** The warning counts days with no singular, and on the anchor's last instant it says 0 days. `world`'s alert for the same fact says "1 day".
- **Why it waited.** Wording.
- **Fix.** Use the same plural helper as `world`, and "ends today" at 0, with the router tests' rows updated.

### B45. No test reaches `heldRoles` with the writer alone on the certificate route
- **What.** `instances` opens the identity store when either role is on the certificate route, and the code is right, but every test record that reaches it has the reader there. A writer on the certificate route beside a reader on the uploaded-key route or none is untested.
- **Why it waited.** The behaviour is right.
- **Fix.** Rows for a certificate writer with a reader on the uploaded-key route (with and without `reader.key`) and with none.

## From ADR 0024's M3b.12 (review rounds 2 to 4, 2026-12-17)

### B46. A token answer's decode error can quote four bytes of an account
- **What.** When the registry's token answer is not valid JSON, `fetchToken`'s refusal carries Go's own decoder message beside the excerpt. For a `\u` escape followed by bytes that are not hex, that message quotes the four bytes after `\u`; if they start an account, the first four bytes of its ID reach the error. The excerpt itself is withheld.
- **Why it waited.** It needs a token endpoint that answers malformed JSON with an account right after a broken escape, which no known registry does, and it shows four bytes at most.
- **Fix.** Stop quoting the decoder's words where `oci` decodes a registry's body: name the failure by its kind and offset alone; a row with a broken escape before an account.

### B47. No test cuts a body labelled as JSON
- **What.** Every test that cuts a registry body labels it `text/html` or not at all, while Artifact Registry and Google's token endpoint label theirs `application/json`. A change that skipped the trailing-run drop for JSON-labelled bodies would pass every test.
- **Why it waited.** The code is right: it looks at no header.
- **Fix.** Let the test server take the content type, and run the close-framed and cut-transfer rows again labelled `application/json; charset=utf-8`.

### B48. Decide: accounts written as `%40` or `&#64;`
- **What.** M3b.12 withholds an account whose `@` is literal or JSON-escaped. One written with `%40` (at any escaping depth) or as an HTML entity is withheld by no source, whole or cut. No Google message is known to write an account that way in what farcast quotes; kube never keeps a request's URL.
- **Why it waited.** It is a decision about how far the withholding reaches, not a defect in what M3b.12 set out to do.
- **Fix.** Decide whether the account pattern also takes `%40` and `&#64;`; if so, widen it in every source alike, with rows.

## From ADR 0024's M3b.13 (build, 2026-12-18)

### B49. `world` says a record `release` marked `cloud_deleted` may still be billing
- **What.** A release whose cloud deletes all returned and that then failed on this machine leaves its record at `deleting` with `cloud_deleted`. `world`'s `release_incomplete` alert reads the status alone and still says "A release did not finish: this instance may still be billing" (`cli/worldbuild.go`), though nothing of the instance is left to bill.
- **Why it waited.** Wording: the alert is right that the release did not finish, and a rerun of `release` finishes it. The title is held by a world vector and shown by the Swift client, which this step does not touch.
- **Fix.** A second title for a marked record (its cloud resources are deleted, and `farcast release <name>` finishes on this machine and prints its teardown block), with a world vector and the Swift client's copy.

### B50. Four commands kind a missing or unreadable record `internal`
- **What.** `connect`, `redeploy`, `git-credential` and `storage` say of a name with no instance directory "no such instance", since M3b.13 with a pending entry's clause, and of a record that does not parse "load instance …"; neither wraps a kind, so both are `internal`. `world`, the read commands and, since the install wizard's W7 (2026-12-24), `release` say the same of a missing record as `not_found`, and of an unreadable one as `record_unreadable` (`cli/world.go`, `loadRecord`).
- **Why it waited.** It predates M3b.13 and lies outside it; the words are right, and the exit code is the same.
- **Fix.** Kind them as `loadRecord` does, with rows through the router under `-o json`.

## From ADR 0024's M3b.13 (review round 1, 2026-12-18)

### B54. `RemoveInstanceState` can follow an instance directory swapped for a link during its run
- **What.** `config`'s `RemoveInstanceState` checks `instances/` and `instances/<name>/` by `Lstat`, then lists and removes by path (`os.ReadDir`, `os.RemoveAll`), resolving the name again. A symbolic link put in place of the instance's directory between the two is followed, and everything in its target but a file named `metadata.yaml` is removed. `RemoveInstance` does not follow such a swap. The doc's "neither is followed" holds only when nothing races it.
- **Why it waited.** Hardening: it needs another local account with write access to `instances/`, which farcast creates `0700`, and such an account can already replace the record `release` acts on.
- **Fix.** Open `instances/<name>` with `os.OpenRoot`, require `os.SameFile` with the `Lstat` result, and list and remove through the root (`root.RemoveAll`); correct the doc; a row with a hook between the check and the listing.

### B55. No test sees a finish skip the storage gate
- **What.** A finish skips `gateOnStoredData`, but T7 b's rig records no bucket, so its check that the finish opens no storage cannot fail; a mutant that runs the gate on a finish survives.
- **Why it waited.** The code is right.
- **Fix.** A finish row on a record with a bucket, asserting no storage session, no token and no count.

### B56. No test sees a finish's M2 reader lines under `--yes`
- **What.** Under `--yes` a finish sets the reader after the consent (`releaseReaderOf`), so a record with an `uploaded_key` reader keeps M2's two lines in the finish's result. No test runs that case, and a mutant that drops it survives.
- **Why it waited.** The code is right.
- **Fix.** A `--yes` finish row on `reader init`'s record, asserting M2's reader lines in human and JSON.

### B57. No test sees the teardown block's SHA-256 kept out of the question
- **What.** T1 and T10 check that nothing of the block reaches stderr before the cloud deletes, but neither looks for its SHA-256; a mutant that prints it in the gate line survives.
- **Why it waited.** The code is right.
- **Fix.** Assert the digest absent from stderr in T1's and T10's rows.

### B58. T10's bucket exemption is by line prefix
- **What.** T10 (`TestReleaseTeardownGoesToStdoutAlone`) lets the bucket's name appear in lines that begin `  storage:` and in the JSON `bucket` field (the build's departure C-1), so a new line beginning so that names it, in a finish's result for instance, goes unseen.
- **Why it waited.** The code is right: no new line names the bucket.
- **Fix.** Exempt exactly the lines and the field `release` printed before M3b.13, by their whole text, and fail on any other occurrence of the bucket.

### B59. `release`'s help says a rerun after a local failure calls no cloud API
- **What.** `release`'s usage says a failure on this machine after the cloud deletes keeps the record and that "running release again calls no cloud API". When the `cloud_deleted` mark's own save fails, the record is not marked, and a rerun repeats the deletes, which find nothing, as `msgReleaseNotRecorded` says. `Run`'s comment lists the mark's save under `finishLocal`, which does not save it.
- **Why it waited.** Wording: the refusal's own text is right, and the rerun's deletes come after its consent.
- **Fix.** Usage: "running release again finishes and prints it, calling no cloud API once the record is marked, and otherwise repeating the deletes, which find nothing"; in `Run`'s comment, the mark before "(finishLocal)"; pin the sentence in the usage test.

## From ADR 0024's M3b.13 (review round 2, 2026-12-18)

### B60. No test sees the bucket's other reads and deletes still run at `deleting`
- **What.** Fix round 1 refuses a record at `deleting` only where a bucket or registry is created, and keeps reads and deletes allowed. `TestM3b13Fix1ReadsStillRunAtDeleting` covers `storage cp`'s download and `storage ls` alone; a mutant that also refuses `storage usage`, `storage rm`, `secret ls`, `secret rm` and `storage key rekey` there passes every test.
- **Why it waited.** A missing test for behaviour that is already right: none of the five calls `releasingRefused` or opens with a mint.
- **Fix.** Add rows on a marked and an unmarked record, human and JSON, for `storage usage`, `secret ls`, `storage rm --yes`, `secret rm --yes` and `storage key rekey --yes`, each asserting no refusal, nothing ensured or minted, and the record unchanged; the mutant must then die.

## From ADR 0024's M3b.13 (review round 3, 2026-12-18)

### B61. No window row for `storage deploy`'s bucket mint, `connect` or `redeploy`
- **What.** Fix round 2 re-reads the record on disk where a bucket or registry is created. Its window rows answer a question after a release has marked the record, for `storage cp`'s upload, `secret set`, `toolchain`, `kernel deploy` and `storage deploy`; but `storage deploy`'s row runs on a record that already names a bucket, so it reaches only the registry's re-read, and no row runs `connect` or `redeploy`, which reach it through `realizeRegistry`. A mutant whose `mintStorage` bypasses `openStorageWriter` passes every test; it creates nothing, since `storage.Open` still refuses the mint, but resolves the writer's token source and refuses in the sentinel's own words.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** A `storage deploy` window row on a record that names no bucket, with the real `mintStorage`, asserting the refusal's words, kind internal, exit 1, no storage source resolved, nothing ensured or applied and the record still marked; rows for `connect`'s first deploy, its resume, its resume that mints, and `redeploy`, marking the record at their question and asserting the ensure refused with nothing pushed, built or deployed.

## From FarSight's cards as app panels (build and review, 2026-12-18)

### B65. A card's page repeats its title bar's state
- **What.** The page ends in a state and version line, so a running card says "running" in its title bar and again at its foot.
- **Why it waited.** Wording.
- **Fix.** Keep the version alone at the foot, or drop the line where the title bar shows the state whole.

### B66. The menu's camera tests use the mockup's page heights
- **What.** `FarCastMenuTests` gives borealis the mockup's page heights (220/260/180/160) and atlas made-up ones. The drawn pages measure about 14 points taller (borealis 232/274/194/176), partly because the state line is on the page, so the sheet and card cameras are tested on heights the app never draws.
- **Why it waited.** Test data: the geometry's rules are the same at either height.
- **Fix.** Take both instances' heights from `measureCard` on the fixture, and keep one made-up set only where a test needs unrounded heights.

### B67. Some text on the menu is not held to a contrast test
- **What.** The title row on the glass, in the sheet's title band, is not checked: an offscreen render does not draw the glass, and it was checked by eye over the fixture's wallpaper only. A pill's words and an alert banner's text are checked against the panel bar, not against their own tints.
- **Why it waited.** Missing tests for text that reads on the fixture's wallpaper, by eye on a Mac and an iPhone 17 Pro simulator.
- **Fix.** `WallpaperTests` rows for the pill's and the banner's text against each tint composited on the panel bar; a by-eye check of the title row over the library's lightest wallpaper, recorded in the client README, and a darker tint for the band alone if it fails.

### B68. No test tells the title bar's name and state priorities apart
- **What.** `titleBarDrawn` cannot tell the name's and the state's layout priority apart: with the fixture's widest card SwiftUI already cuts the longer pill first, so a mutant that swaps them passes.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** A row at 320 points, the narrowest a card spans (a narrow iPad split's), with a short pill and a long state word, asserting the name and the state whole while the role, then the pill, yield.

## From FarCast's menu at its depth (2026-12-18)

### B69. Whether an app under the sheet is live is read from the sheet's world frame
- **What.** `WorldModel.liveApps` leaves out an app wholly under the open sheet's world frame. The sheet is drawn hung from its button, down and across, and at its depth: up to 48 points, the hang (about 124 up at one to one in a 1440 × 900 Mac window) and the hang across (the wall's side inset, 0.2u, × scale − 40 points right: 140 at one to one, the closest zoom, in that window) from that frame, so an app the drawn sheet no longer covers can be left out, and one it now covers counted.
- **Why it waited.** No web tile runs yet: the live budget decides nothing that is drawn.
- **Fix.** Before tiles run, read the cover on screen from the drawn ground at the camera (`WorldModel.farcastGround`), or leave out only what the world frame shrunk by the reach and the hang, both ways, still covers.

### B70. The sheet's camera chooses its scale from the world's rects
- **What.** `sheetView` fits the header band and the sheet's world frame in the free area the HUD's measured pieces leave (`hudFree`), at least at 0.4, the scale the cards turn full, and at most 0.6, then centres the header row and the sheet as drawn. Hung, they are shorter than that by twice the hang and 8 points (the band above the button's top, and the hang), so where the fit falls between 0.4 and 0.6, it zooms out a little more than it needs. With the cards as drawn and the HUD laid out, of the six sizes the card cameras' tests use that is an 11-inch iPad upright alone: a fit of about 0.49 to 0.51 with the HUD laid out offscreen as an iPad lays it out, on the iOS simulator, and of 0.55 to 0.58 in a Mac window that size, 834 × 1210 (probes of 2026-12-20). An upright iPhone's fit is about 0.3, so its camera is at 0.4. The hang across moves the sheet but not its width, so it changes nothing here.
- **Why it waited.** Cosmetic: what is drawn is centred in the free area, but where the header row's rule lowers it to keep the row clear of the top HUD, its foot then running as far down as it must (`FarCastDepthTests`, `HUDClearanceTests`, `ViewportTests`).
- **Fix.** Choose the scale from the drawn extent, the button's top to the hung sheet's foot, solving for the scale since the hang changes with it, and hold the result inside the free area at the same tolerance.

### B71. The sheet's layer takes a viewport of its own, its shift the model's
- **What.** `FarCastSheetLayer` places the sheet in the viewport it is given, by the shift the model works out in its own viewport (`WorldModel.farcastShift`). In the app both are the map's size; a layer drawn in another viewport, as tests that draw the sheet alone do, gets a depth worked out for the wrong one.
- **Why it waited.** No drawing in the app mixes them; those tests turn the depth off and centre the hung sheet (`FarCastDepthTests.still`).
- **Fix.** Take the viewport from the model in the layer, or give `farcastShift` the viewport, and drop the tests' workaround.

### B72. No test taps the drawn sheet on iOS
- **What.** A click on a glance drawn past its world rect frames it, and an accessibility hit test finds the card drawn under the point, on the Mac in a test host (`FarCastDepthTests`). An iOS test run has no window scene to send a tap to. (Markers neither hang nor move at their depth, so a marker is tapped where its world rect is on every platform.)
- **Why it waited.** A missing test for behaviour the layout gives every platform: the cards' views are placed at their drawn rects.
- **Fix.** In the hand check on the iPhone simulator, tap a glance and a full card's link with the menu panned to one side, and record it in the client README.

### B73. The instance the camera is over reads the sheet's world frame
- **What.** `WorldModel.noteCurrentInstance` counts the camera as over the open sheet where its centre is in the sheet's world frame. Zoomed in the sheet is drawn hung, up to the hang and its depth above that frame, so in the strip between the drawn foot and the world foot the camera counts as over the sheet's instance (F, the HUD's instance button and the app strip act on it) though the map there may be the next instance's. Zoomed in it is also drawn right of that frame by the hang across, up to the wall's side inset, 0.2u, × scale − 40 points (140 at one to one in a 1440 × 900 window), and its depth: where it hangs over the next instance, a camera under the drawn sheet's right side, past the world frame, counts as over the next instance.
- **Why it waited.** Only where a sheet hangs over another instance, which the fixture does not have; like B69, a world-rect read that predates the step.
- **Fix.** Decide it from the drawn sheet at the camera: the world frame moved by `farcastShift(at: camera)`'s offset, across and down, in world units, or `farcastGround`'s path at the free area's centre.

### B74. No test zooms over the sheet to the zoom-out limit
- **What.** A pinch, a wheel's zoom or a zoom step over the drawn sheet (`WorldModel.zoomed(_:by:keeping:sheet:)`) clamps the scale to the zoom-out limit before it keeps the sheet's point under the pointer. No test reaches the limit there: a mutant without the clamp passes, though it leaves the point about 106 points off the pointer (the review's probe).
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** In `FarCastDepthTests.zoomAboutTheSheet`, pinch and wheel out past the limit over the drawn sheet, away from the free area's centre; expect the camera at `reach.minScale` and the sheet's point within 0.5 of the pointer.

### B77. No test shows the illustrative label leaves taps and drags to the map
- **What.** The illustrative label takes no pointer (`IllustrativeLabel`, `allowsHitTesting(false)`), so taps and drags over it are the map's. `HUDClearanceTests.illustrativeLabel` checks only that a scroll over it reaches the map, which goes through the model's region check and not through hit testing, and no click or hit test draws the screen with the label. A review's mutant without `allowsHitTesting(false)` passed every test.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** On the Mac, in a test host of `WorldScreen(model:library:marked: true)`, click and drag at the label's centre and expect the map to take them (a pan moves the camera), and an accessibility hit test there not to find the label.

### B78. The FarCast button stops short of World and Jump that stand far above it
- **What.** The header row stops 8 points short of a HUD piece on the right whose height overlaps the row (`TerritoryLabel.visible`), and the row it checks is the header band's whole height, not the button's. Closer in the band is hundreds of points tall, so World and Jump hold the button back even where they stand far above it. Framing TechnoCore's card in a 1440 × 900 Mac window, the HUD laid out, lowers its header row to 123 to 165 points down, 12 under the HUD's foot (the card's camera since 2026-12-20), World and Jump standing at 48 to 72, and the button still stops about 8 points short of World and Jump's left edge, at about 1260 (the build's render `card-camera-1440x900-technocore.png`, kept outside the repository), though the row it stands in is wholly below them. On the iPhone 17 Pro, zoomed in, the button stops in mid-screen under the HUD's buttons. The tail still meets the button's foot in both, as `FarCastDepthTests.heldAtTheHUD` checks. Unchanged since 639292d; the card's camera brings the row onto the screen, where it shows.
- **Why it waited.** Cosmetic, and older than the change that shows it.
- **Fix.** Check the HUD pieces against the button's own height in the row (the row's rule centres it: `FarCastSheet.Shift.buttonFoot` and `FarCastButton.height`), not the band's, and add a case with World and Jump above the button to `HUDClearanceTests`.

## From ADR 0024's M3b.14 (build, 2026-12-18)

### B80. GKE's errors may name the project's number
- **What.** planck's `withheldStatus` and the registry's `parseAPIError` withhold accounts from Google's error texts, not project numbers. A container or registry API refusal can name `projects/<number>/…`, for example in a network or operation path [inf], and would then reach `install`'s and the other commands' errors with the number in it. farcast's own operation paths are built from the project's ID.
- **Why it waited.** It predates M3b.14, no such message is known, and it is not critical by this file's rule. M3b.14's `install` makes the first certificate-route clusters, so M3b's walk should look for it.
- **Fix.** Withhold `projects/<digits>` in planck's errors as the accounts are, in fixed words, with gke rows whose fake answers name a number in a resource path.

### B81. A fallback-3 instance holds two reader accounts once its reader is set up
- **What.** Fallback 3's block creates the drawn reader account, which its record names, and records the reader route `none` (N14). `farcast reader init` then makes another account, `farcast-reader-<8 hex>`, for the uploaded key. Such an instance holds two reader accounts: `release`'s block deletes the drawn one, and M2's reader lines delete the other.
- **Why it waited.** It is M3b.17's scope, which switches `reader init` to the drawn reader account; both accounts are released.
- **Fix.** M3b.17: `reader init` on a record that names a drawn reader account uploads its key to that account, and makes no other.

### B83. A pending install whose `pending.yaml` cannot be parsed is neither resumed nor abandoned
- **What.** `install` refuses a pending entry whose `pending.yaml` does not parse or config refuses, and so does `install --abandon`, with nothing removed. The file holds the only copy of the IDs the teardown block needs. The refusal names restoring it, or removing `pending/<name>/` by hand and what its setup made in Google in the console. It is the one departure from the plan's R18c, under which a pending install can always be abandoned.
- **Why it waited.** It is the operator's decision of 2026-12-18 (H7): erasing the keys with no block would strand what the setup made in Google.
- **Fix.** None planned. If one is wanted: an `--abandon` that erases the keys and removes the entry with no block, behind its own question naming what stays in Google, and a console guide for removing it.

### B84. A fallback-3 record emptied of its drawn IDs releases with no block
- **What.** config checks a writer on `google_made_key` all or nothing: a record that names any of the three accounts or the condition's title must name all four and the project's number (H8, narrowed at M3b.14's build so that the number alone still passes). A record emptied by hand of those IDs, with or without its number, reads as one that names the route alone. `release` then deletes the cluster and prints no block, and the writer account keeps its project roles and its Google-made key, which never expires; the reader and node accounts stay too, and no output names any of them.
- **Why it waited.** Only a hand edit that removes exactly those fields reaches it; `install` always writes all five. Refusing every record that names the route alone would move about 150 test fixtures and the rehearsal's record (H8's T-yes), which the operator did not choose.
- **Fix.** Under T-yes, require the three accounts, the title and the number for every `google_made_key` writer, so such a record is refused by every command, `release` included, before anything is deleted; move the fixtures and give the rehearsal's record drawn IDs.

## From ADR 0024's M3b.14 (review round 1, 2026-12-19)

### B85. Two refusals in the resumes are untested
- **What.** Two guards in M3b.14's resumes are right, but no test fails without them. (a) `resumeHandOff` refuses a stopped hand-off's resume that has neither a terminal nor `--yes` (H2, `msgProvisionNeedsYes`), and it does so before `ResumeAdoption`. The one "neither a terminal nor yes" row, in `TestInstallResumesInANewProcess`, runs on an entry at `setup_shown`. (b) `resumeGoogleMadeKey` checks the `--coordinates` answer of a fallback-3 entry at `verified` (`checkAnswer`, `msgAnswerRefused`). Every fallback-3 resume at `verified` in the tests passes the right number. A mutant that removes either guard survives the install, resume, hand-off and floor tests. Without (a), a script's run would move the keys and remove the entry before `costGate` refuses. That leaves a record at `provisioning` with no entry, which the same install, run again, goes on with *(since 2026-12-25)*. Without (b), an entry at `verified` would hand off and create a cluster on any line.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** Two rows. First, a stopped hand-off run with no terminal, no `--yes` and the right line: expect usage, `msgProvisionNeedsYes`, exit 2, the configuration tree unchanged, the keys still in the entry and nothing created. Second, a fallback-3 entry at `verified` under `--yes`, run once with a wrong number and once with a line drawn for another entry: expect `msgAnswerRefused`, nothing created, no STS or Google request and the entry unchanged. Both mutants must then die.

### B87. The no-block texts say a setup was never shown on an entry an interrupted abandon left
- **What.** `RemovePending`, whose body the abandon's `RemovePendingIn` shares, removes the entry's `identity/`, `credentials.yaml` and `pending.yaml`, and only then the entry itself. Suppose an abandon prints its block and then stops between those last two removals, because it was killed or because the entry holds an item it cannot remove. On either route, it leaves an entry with no `pending.yaml`, no keys and no key file, with anything the removal could not remove still in it; a kill leaves whatever else it held, such as an atomic write's temporary file, and an empty entry only if it held nothing else. A rerun of `install --abandon` on that entry asks `msgAbandonQuestionNoBlock` and prints `msgAbandonNoBlock` ("its setup was never shown, so nothing of it is in Google"). `install` itself refuses the name with `msgInstallPendingEmpty`, which blames an install that stopped as it began. The same texts meet a certificate entry at `keys_made` whose first abandon printed a block and then stopped after its erase and before the removal. (`show` prints before it saves `setup_shown`, so an entry at `keys_made` can have had its setup shown.) One variant of the first state: a crash inside `SavePendingCredentials`' atomic write can leave a temporary key file in the entry, and `PendingCredentialsExist` counts `credentials.yaml` alone, not that file. The crash alone does not reach these texts: fallback 3 stages its key while `pending.yaml` is on disk, so an abandon of that entry prints fallback 3's block. But an entry an interrupted abandon left holding such a file, its `pending.yaml` gone too, reads as never shown (`msgAbandonQuestionNoBlock`, `msgAbandonNoBlock`) rather than as keys erased with no block (`msgAbandonQuestionNoYaml`, `msgAbandonNoYamlKeys`), although the rerun removes the file with the entry. `TestInstallAbandonAfterItsPrint`'s row "the removal stops" builds the first state on the certificate route, but does not check what the rerun says.
- **Why it waited.** Wording in a rare state, which needs a stop inside the removal. The first run had already printed the block and said to paste it. The keys and the staged key are erased. Nothing that stays in Google bills: the pool, its providers, the accounts and their roles, and on fallback 3 any key the human made for the writer account.
- **Fix.** Say only what is known, in the question, the result and `msgInstallPendingEmpty`: no block can be printed from this entry, and if an earlier abandon of it printed one, that block is the one to paste. Say "never shown" only where it is certain. Another way is a marker, left by `RemovePending`, by which an interrupted abandon is recognised. Check the rerun's words in the "the removal stops" rows on both routes, in human form.
- *(2026-12-24: W4 of the install wizard did the part of an entry with no `pending.yaml`: the question, the result and its document say that the IDs a block needs are gone, and that a block an earlier abandon printed is the one to paste. `msgInstallPendingEmpty`, and an entry at `keys_made` whose abandon stopped after its erase, are as described.)*

### B88. Two abandon warnings speak of a printed block where none was printed, and one calls another abandon a hand-off
- **What.** `msgAbandonLeft` ("teardown block was printed ... paste the block printed above") and `msgAbandonRacedAfter` ("do not paste the block printed above") are fixed texts that do not depend on whether a block was printed. `msgAbandonLeft` follows a failed `RemovePending` on every path. It also follows a failed erase of an entry whose `pending.yaml` was gone while keys remained. So on the paths with no block (no `pending.yaml`, or a certificate entry at `keys_made` with no store), stdout says "teardown: none" while stderr says to paste a block. `msgAbandonRacedAfter` is the error wherever the abandon finds the entry gone after its print, with a record on disk or not. With no record, the cause is another abandon of the same entry, or a removal by hand. The text still says the install was handed off to its record, and it tells the human not to paste a block that is in fact the right teardown. It also names `release`, which finds no instance.
- **Why it waited.** Wording, reached by a rare failure or by two abandons of one entry at once. The remedy `msgAbandonLeft` names, a rerun of `--abandon`, is right on the paths this entry covers, and nothing is lost or done without consent. At worst, following the wrong words leaves free IAM objects in Google. The remedy is not right after `RemovePendingIn` refuses a directory that is not the entry the abandon holds, which B107 records.
- **Fix.** Pass whether a block was printed (`res.Teardown != nil`), and use forms of both texts for when none was. `msgAbandonLeft`'s form says the files on this machine were not all removed and a rerun of `--abandon` removes them, with no clause about pasting. `msgAbandonRacedAfter`'s form drops its clause about the block. Split the check for another farcast, after a failed erase and after the removal. With a record on disk, return `msgAbandonRacedAfter`. With the entry gone and no record, return a text saying another farcast removed the entry and the block printed above is still the teardown to paste. Add rows for both paths with no block, each with a failed removal (a 0500 entry, and a 0500 `identity/` with no `pending.yaml`), and a row for two abandons of one entry.
- *(2026-12-24: the same texts are reached by `install --abandon --confirm` too, W4 of the install wizard.)* *(2026-12-30, its W10: a second abandon, or an install of the name, is refused while one is at work. So `msgAbandonRacedAfter` is met only where the system has no such lock, or where somebody removed the entry by hand.)*

### B90. No test pins the fixed words of nine pending-store refusals
- **What.** Nine refusals pass a pending store's error through `pendingStoreWords`: `readNameState`'s `msgInstallPendingUnsafe`; `fresh`'s two `msgKeysNotMade`, after `PendingIdentityDir` and after `enrolDevice`; and the `msgPendingKeys` of `closeEnrolment`, `pendingAnchorEnds`, `wholeRoles`, `resume`'s R5 after `openPendingEnrolment`, `openStoreOf` and `pendingReaderCredential`. devicekey's raw errors of the forms "devicekey: %s: %w" and "devicekey: erase %s: %w" name the store's absolute directory; at R5, a widened key file in the pending store is refused in such words. config's raw errors, at `readNameState`'s and `PendingIdentityDir`'s sites, name their paths relative to the configuration directory. The code is right, but no test would see a raw error at any of the nine. A mutant that passes it at the seven sites other than `PendingIdentityDir`'s and R5's at once survives every install, pending, abandon, enrolment, setup and release test, and one that passes it at those two survives the whole cli package. No test names `msgKeysNotMade` or `msgPendingKeys`. The abandon's own two sites are pinned by `TestInstallAbandonRefusals`. M3b.15 and M3b.16 reuse these helpers for device add.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** A table with nine rows, one per site. Each row forces a store error and asserts that the error is the site's message with `pendingStoreWords`' words, and that it holds no part of the configuration directory's path. The second assertion bites only where the raw text names the store's absolute directory: a 0500 `identity/`, an enrolment into an `identity/` that already holds keys, a missing writer `anchor.crt`, and for R5 a widened key file, such as the reader's `anchor.crt` at 0644, at a `setup_shown` resume (a widened role directory is refused earlier, by `openStoreOf`). Elsewhere the exact words alone kill the mutant: a removed role directory, whose raw text is devicekey's `ErrNoRole` and names no path, and the config errors of `readNameState` and `PendingIdentityDir`, which are relative. `PendingIdentityDir`'s row needs a seam between `CreatePending` and that check, as nothing else reaches it. The per-site mutant must die for each of the nine.

### B91. Fallback 3's two answer refusals are not tested for quoting the line
- **What.** `resumeGoogleMadeKey` refuses a bad `--coordinates` answer, both before `verified` and at `verified`, with `msgAnswerRefused`. The refusal is built from `checkAnswer`'s fixed words, which quote nothing. No test refuses an answer on the fallback-3 resume, so a mutant that adds the pasted line to either refusal survives. The certificate resume's refusal and the hand-off's are pinned, by `TestInstallRefusesAForeignLine` and `TestInstallRecordsBeforeItCreates`. A regression of this kind would put the project's number and the three drawn account IDs on stderr. Otherwise only the setup block on stdout names them.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** Two fallback-3 rows in `TestInstallRefusesAForeignLine`. One is an entry at `setup_shown`, run with a foreign line and `--google-made-key` at a terminal. The other is an entry at `verified`, run with a foreign line and `--yes`, and can be B85's row. Each asserts the exact `msgAnswerRefused` text, and that stderr, stdout and the error quote none of the entry's values and none of the line's fields.

### B92. A fallback-3 re-show at `verified` points to `--google-made-key`, which that resume refuses
- **What.** `installSetup.Human` picks its last line by route alone (builder departure B-8). So `install --name $INSTANCE --setup-only` on a fallback-3 entry at `verified` ends with `msgSetupThenKey`, which adds the `--google-made-key` flag. At `verified`, `resumeGoogleMadeKey` refuses that flag (`msgGoogleMadeKeyHeld`). The re-shown block is byte for byte the setup's, and it ends with the console steps that make the writer account's key. Nothing in the re-show says the install already holds one. An operator who follows it downloads a second key, which never expires, and is then refused.
- **Why it waited.** A wrong hint about the next step. The refusal corrects it, and farcast keeps only the first key. Release's or the abandon's block deletes the account and all its keys. A second key can come only from a human's action in the console.
- **Fix.** Carry the entry's state, or whether it holds the key, from `show` into `installSetup`. At `verified` on fallback 3, print `msgSetupThen`, with a line saying the install already holds the writer's Google-made key, so the block's key steps need not be repeated. Add a fallback-3 row at `verified` in `TestInstallSetupOnlyIsReproducible` that checks the last lines.

### B93. An unusable `--google-made-key` file is refused as "the stored service-account key"
- **What.** `readGoogleMadeKey` wraps the one refusal of `kube.ParseServiceAccountJSON`, `msgCredential` ("the stored service-account key is not a service-account key farcast uses (%s)"), in `msgGoogleMadeKeyUnusable`. But the file is a download that farcast has not stored, and `TestGoogleMadeKeyMustNameTheDrawnWriter` pins the text. The text suggests farcast already holds a key for the instance. It is true where it was written, for the stored installer key (`installerKeyCredential`).
- **Why it waited.** Wording. Nothing is quoted, and the same text reached `install --credentials` until M3b.14 removed that flag.
- **Fix.** Give kube's text a neutral subject ("the service-account key is not a service-account key farcast uses (%s)") and update the tests that expect it: `clusterref_test.go` and the fallback-3 test. Another way is to have `readGoogleMadeKey` map `ErrCredentialInvalid` to its own words, naming the field alone.

### B94. An unquoted setup line is refused with no hint to quote it
- **What.** If the setup line is pasted without quotes, the shell splits it. `--coordinates` takes its first word, the line's tag, and `parseInterspersed` keeps the rest as positional arguments. `install`'s step 0a then refuses with "install takes no positional arguments; got %q", which quotes the line's next field, the project's ID. It never says to quote the line, although the usage asks for it "quoted as one argument". Before M3b.14, nothing a human pasted reached this text.
- **Why it waited.** Wording. The text predates M3b.14, quotes only the operator's own argument and discloses nothing new, so the privacy half of the finding does not hold.
- **Fix.** In step 0a, when `--coordinates` was given and positional arguments follow, refuse in fixed words that quote nothing: `--coordinates` takes the setup line as one argument, quoted. Keep the current text otherwise. Add a row to the install usage table.

### B95. No test pins the puller an ensure returns when the pull grant is already there
- **What.** gke's `grantPull` returns the node account's member when the binding already holds it (`!changed`). Since M3b.14, `answeredAsAsked` refuses any ensure whose `Puller` is not that member. So every consented `redeploy`, `kernel deploy`, `storage deploy`, `build`, `run` and `toolchain` after the first ensure depends on that value. No test would catch a change to it:
  - `TestEnsureRegistryIdempotent` discards the registry `EnsureRegistry` returns;
  - the other unit tests check the puller only where the grant is written;
  - the one check of a second ensure's puller is in an integration test that needs live Google;
  - the cli's fakes always answer with the right puller.

  A mutant that returns "" on that branch passes every planck test. If this regressed, every deploying command after the first would be refused with `msgRegistryAnswered`, with nothing recorded, pushed or deployed.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** In `TestEnsureRegistryIdempotent`, keep the returned registry and assert that its `Puller` is `testNodeMember`. Do the same in `TestEnsureRegistryPreservesOtherBindings`.

### B96. No deploying command is run on the record a fallback-3 install writes
- **What.** The cli's planck fake accepts a cluster or registry spec that names no node account (`fakeProvider.CreateCluster`, `EnsureRegistry`). `derivedRegistry` then answers with a fixed principal that no record names. The gke adapter refuses such a spec before anything is sent. Most deploying-command tests on `google_made_key` fixtures run on records that name no node account. The exact record `install --google-made-key` writes has the writer on `google_made_key` with all five values and the reader on `none`. Only `world`'s tests use it (`fallback3Identity`). Each half of that record is covered:
  - install's own P5 runs it through `registrySpec`, `ensureRegistryAs` and `answeredAsAsked`;
  - later deploying commands are tested on records with a node account and the writer on `google_made_key`;
  - the reader on `none` is tested on route-only fixtures.

  No row joins the two halves.
- **Why it waited.** A missing test for behaviour that is already right. Making the fake refuse an empty node account would mean moving the route-only fixtures. That is H8's T-yes, which the operator did not choose (B84). Since M3b.14 only a hand edit reaches a route-only record, and planck refuses it before anything is sent.
- **Fix.** One deploying-command row, `redeploy` or `kernel deploy` under `--yes`, on the record a fallback-3 install writes. Assert that the ensure names the node account's email and that the recorded puller is its member. Leave the fake accepting an empty node account while H8 stays as decided. If the fixtures move under T-yes, make it refuse as the adapter does.

### B97. `nodeAccountEmail`'s doc says its refusal cannot be reached
- **What.** `nodeAccountEmail` (`cli/connect.go`) returns "" when `config.ServiceAccountEmail` refuses the node account's ID or the project. Its doc says `config.CheckedIdentity` makes that unreachable for a record that loads [inf]. But `CheckedIdentity` checks the identity's IDs, roles and routes, never the record's project. So a hand-edited record whose project is out of shape loads and passes it, and `registrySpec` then names no node account. On the certificate route, the writer's open refuses the project first. On fallback 3 the writer opens `credentials.yaml` without reading the project, so after consent planck refuses the ensure with `msgNodeAccountRequired`. That text says a node account is required, of a record that names one.
- **Why it waited.** A comment and wording. Only a hand edit reaches it, nothing is sent or stranded, and the text names no ID.
- **Fix.** Correct the doc: install and the pending store check the project, `CheckedIdentity` does not, and a hand-edited project reaches the "" return. Optionally, before the writer opens, refuse a record whose identity names a node account that `ServiceAccountEmail` rejects. Use config's words, naming the field and not the value.

### B98. The planck harness's create-only `--node-service-account` rule is untested for its other subcommands
- **What.** `planck/cmd/planck` refuses `create` without `--node-service-account`, and no other subcommand. `TestHarnessCreateNamesTheNodeAccount` runs only `create`, so a mutant that refuses every subcommand without the flag survives. `validate`, `status` and `delete` would then be refused with exit 2, which makes a test cluster harder to clean up by hand.
- **Why it waited.** A missing test for behaviour that is already right, in a developer tool.
- **Fix.** Rows in which `validate`, `status` and `delete` run against the registered fake with no `--node-service-account`. Each must exit 0 with the provider opened.

### B99. No test sees a certificate entry past `keys_made` with no store print its block
- **What.** By H7 and C19, a certificate entry past `keys_made` whose store is gone still gets the setup's teardown, rendered with no roles and marked `Partial`. The code does this: `removalRoles` of no store is no roles. But the rows of `TestInstallAbandonReadsWhateverTheMode` leave `identity/` in place with one role gone. So a mutant that drops `p.State == config.PendingKeysMade` from the no-block case survives every test M3b.14 changed or added. Under it, an entry at `verified` whose `identity/` is gone would be removed with no block and the words "nothing of it is in Google".
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** Rows for a certificate entry at `setup_shown` and at `verified` with `identity/` removed. Expect the block rendered with no roles, `Partial`, `msgAbandonPartial`, `msgAbandonQuestion` and the entry removed.

### B100. The fresh-install row of `TestInstallNamesNoIDOutsideTheSetup` checks no role ID
- **What.** The row "a fresh install" builds its values from `entryOf`, which carries no identities, so the role IDs are not among what it looks for on stderr and stdout. The test's other rows use `m3b14cPending`, which carries them. A mutant that writes a role's ID to stderr after `enrolDevice` in `fresh` survives, although §2.10 forbids that.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** In that row, read both roles' IDs from the pending store (`CurrentCertificates`, as `m3b14cPasteFromStore` does) into the values it checks, on stderr and on stdout outside the setup.

### B101. Two of the floor warning's placements are untested
- **What.** C4 has a resume warn of the floor right before its cost question. `TestInstallWarnsOfTheFloorOnEveryPath` has no row for a fallback-3 resume at `verified`. Its one certificate-resume row runs under `--yes` and checks stderr as a whole, so it cannot see a warning moved after the question. `TestTheFloorCheckRunsOnTheUnattendedInstallPath` compares two places in `install.go`: the first `warnIfBelowFloor(`, which is in `warnFloor`'s body, and the first `if !c.assumeYes {`. It never sees where `warnFloor` is called. Two mutants survive: one removes `resumeGoogleMadeKey`'s `warnFloor` at `verified`, the other moves `finishCertificate`'s resume warning after `costGate`.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** Rows for a fallback-3 resume at `verified`, under `--yes` and at a terminal, and for a certificate resume at a terminal. Each captures stderr when the cost question is read (`m3b10cAnswers.at`) and requires the warning there, once.

### B102. A floor row installs its `enrolDevice` seam after the install has started
- **What.** In the row "a fresh install at a terminal" of `TestInstallWarnsOfTheFloorOnEveryPath`, `m3b14cAtTerminal` starts `Run` in a goroutine, and only then does `atEnrol` replace the package variable `enrolDevice`. Nothing orders that write before the run reads the variable. The row passes because the test goroutine wins. With a 300 ms pause between the two lines it fails ("the floor warning came after the keys were made").
- **Why it waited.** Test-only. It passes today, and on a loaded host the worst is a flaky failure or a race report.
- **Fix.** Install the seam before the run starts. Either create the terminal's stderr buffer first and have `atEnrol` close over it, or split `m3b14cAtTerminal` into a step that builds and a step that starts.

## From ADR 0024's M3b.14 (review round 2, 2026-12-19)

### B104. A link that leaves `pending/`, swapped in before a removal's open, is refused in the file system's words
- **What.** config's `openRemovalRoot` Lstats a directory, refuses a symbolic link or anything but a directory, then opens it as an `os.Root` and requires the root to be the directory the Lstat saw (`os.SameFile`). `openPendingEntryRoots`' doc says anything refused is `ErrUnsafePath`. But the entry is opened through `pending/`'s root, and if it is replaced, between the Lstat and the open, by a link that `os.Root` counts as leaving `pending/` (one to an absolute path, or one whose `..` climbs out), the open itself fails with os.Root's path-escape error ("openat pending/$INSTANCE: path escapes from parent"). That error is neither `ErrUnsafePath` nor `ErrNoPending`. devicekey's `openRootIf` has the same gap on a store from `OpenForRemovalIn`: such a link put in place of `identity/` between `lstatStoreDir` and `openStoreDir` fails the open in "devicekey: …" words, not as `ErrUnsafeMode`. Nothing is removed, as the open fails before any removal. Only the words change. In an abandon, `msgAbandonUnsafe` at its first open (`OpenPendingEntryToRemove`), or `msgAbandonLeft` after its erase or its removal, says "the file system refused it" (`localWords`). It should say "a directory on its path is a symbolic link or not a directory", or for the store "the key store's directory is a symbolic link or not a directory". `TestRemovalRootsRefuseADirectorySwappedBeforeTheirOpen` swaps in only a relative link that stays inside `pending/`, which the `os.SameFile` check refuses. Review round 2's K-1 fix moves the abandon's removal to `RemovePendingIn`, which opens `pending/` and the entry as `RemovePending` does before it compares the entry with the root the abandon holds, so the same holds there.
- **Why it waited.** Wording, in the microseconds between an Lstat and an open, which only another account that can write a widened `pending/` or entry reaches (H7). Nothing is removed, and no caller acts on the kind: the abandon's checks branch on `ErrNoPending` and `ErrInstanceRecorded` alone.
- **Fix.** In `openRemovalRoot`, when the open fails after the Lstat passed, Lstat the path again, and refuse with `ErrUnsafePath` ("… is not the directory its check found") where it is no longer the directory the first Lstat saw, a link included. Keep other errors as they are, such as a permission refusal (B106). Do the same in devicekey's `openRootIf`, with `ErrUnsafeMode`. Add an absolute-link row to `TestRemovalRootsRefuseADirectorySwappedBeforeTheirOpen`, and a devicekey row that swaps `identity/` between `lstatStoreDir` and `openStoreDir`, through a fault hook devicekey does not have yet.

### B105. A stopped hand-off names `RemoveAll` and the top directory, not the file that failed
- **What.** Since review round 1's fix, `RemovePending` removes the entry's `identity/`, `credentials.yaml`, `pending.yaml` and whatever is left through the entry's `os.Root`. `Root.RemoveAll` wraps every failure in a `PathError` with the operation `RemoveAll` and the name it was given, and drops the operation and the path of the file that failed. So the error `RemovePending` returns to the hand-off reads differently on a private tree. The hand-off here is `AdoptPending`, in `finishCertificate` and `handOffGoogleMadeKey`, and `ResumeAdoption` with its `finishRemoval`, in `resumeHandOff`. Where a file in a 0500 `identity/writer/` cannot be removed, the cause was "unlinkat pending/$INSTANCE/identity/writer/leaf.crt: permission denied", and is now "RemoveAll pending/$INSTANCE/identity: permission denied". `msgHandOffStopped` prints it with `%v`. The abandon puts its removal's error in fixed words (`localWords`), so its text does not change. Review round 2's K-1 fix shares `RemovePending`'s body with `RemovePendingIn` and keeps its behaviour for these callers, so the text stays.
- **Why it waited.** Wording. The path is still relative to the configuration directory, the error keeps its kind (`fs.ErrPermission`), and the text still names the directory to fix.
- **Fix.** None planned: the new text is accepted. If the detail is wanted, `RemovePending` walks the entry through its root itself and names the operation and the relative path of what failed, as `Root.RemoveAll` does not. Add a row that pins the cause `msgHandOffStopped` prints.

### B106. A hand-off on an owner-unreadable pending entry stops after its record and keys have moved
- **What.** config's private checks (`dirRefused` with private set) refuse a mode that lets another account in, and look at none of the owner's own bits. So an entry at 0300, which its owner can write and search but not list, passes `LoadPending` and every check `AdoptPending` makes before it saves the record and moves the keys. Since review round 1's fix, `RemovePending` opens the entry as an `os.Root` (`openRemovalRoot`), and that open needs the owner's read bit; the removals by path before it needed only write and search. So it refuses with "openat pending/$INSTANCE: permission denied". `AdoptPending` calls `RemovePending` last, so the hand-off stops (`msgHandOffStopped`) with the record saved, the keys moved and `pending.yaml` left. `ResumeAdoption` stops at the same place on every resume until `chmod u+r`, after which it finishes. An abandon of such an entry with no record is refused at its first open (`msgAbandonUnsafe`, "permission denied"), with nothing removed. Review round 1's fix named it as a departure. Review round 2's K-1 fix leaves `RemovePending` as it is for the hand-off.
- **Why it waited.** Nothing is lost or stranded, and nothing billable exists yet: `provision` runs after the hand-off. The refusal names the entry and the permission it lacks, and `chmod u+r` recovers it. It needs a mode the operator set by hand; farcast makes entries 0700.
- **Fix.** Have the private checks also refuse an entry, or a `pending/`, without the owner's read and search bits (`dirRefused` when private), naming the mode. Another way is to open the entry's roots (`openPendingEntryRoots`) in `AdoptPending` and `ResumeAdoption` before anything is saved or moved. Either way a hand-off never starts on an entry it cannot finish. Add a 0300 row to `TestAdoptPendingRefusals`, and one for `ResumeAdoption`.

## From ADR 0024's M3b.14 (review round 3, 2026-12-19)

### B107. The abandon's words after `RemovePendingIn` refuses a directory that is not the entry it holds
- **What.** Since review round 2's K-1 fix, the abandon removes its entry through `RemovePendingIn`, which refuses with `ErrUnsafePath` a directory at `pending/$INSTANCE` that is not the entry the abandon holds (`heldEntry`). On H7's widened `pending/`, another account can rename the entry aside after step 5's look and before the removal, as after the print, and put another real directory in its place. On the certificate route the erase, through the held root, has already erased this machine's keys for the install. Step 8 then warns with `msgAbandonLeft`: its cause, from `localWords`, reads "a directory on its path is a symbolic link or not a directory", and its remedy says a rerun of the abandon removes the rest. The rerun meets the other directory. If its `pending.yaml` names another instance, the rerun is refused with `msgAbandonUnreadable`, whose remedy, H7's decided text (B83), says to remove `pending/$INSTANCE/` by hand; that directory is now another install's entry, and its `pending.yaml` holds the only copy of that install's teardown IDs. If an empty directory was put there, the rerun abandons it and says "its setup was never shown" (`msgAbandonNoBlock`). The abandoned entry's leftovers, its `pending.yaml` and on fallback 3 its staged key, lie at the path they were moved to, which no text names. Review round 3's probes ran both reruns.
- **Why it waited.** Wording in an attack case. It needs another account that can write H7's widened `pending/`, and renames timed after step 5. farcast itself removes nothing of the other entry, and the block printed above is the right one, since step 5 checked that the entry was the one the abandon holds. The by-hand remedy is B83's decided text, which a rename made before an abandon starts reaches without this path.
- **Fix.** A distinct sentinel, such as `config.ErrNotHeldEntry` wrapping `ErrUnsafePath` so the kinds stay, and a dedicated warning for it in `runAbandon`, exit 0. It says that another directory was put at `pending/$INSTANCE` after the checks, that nothing of it was removed and it must not be removed by hand, that on the certificate route this machine's keys for the install were erased, that the block printed above is the one to paste, and that the install's remaining files were moved by another account, so a rerun cannot reach them. It does not point to `farcast instances`, which refuses a widened `pending/`. Optionally, refine `msgAbandonUnreadable`'s remedy for the "names another instance" cause, to rename the directory back and never delete it, noted as a refinement of H7's words. A row in `TestInstallAbandonRemovesNoOtherEntryRenamedIn` asserting both runs' texts, and an empty-directory row whose rerun says only what is known (B87).

### B108. No owner check on a widened pending entry, and the abandon's reads by path (R3)
- **What.** Nothing checks that a pending entry, or the `pending.yaml` in it, belongs to the operator's account. The abandon's checks (`PendingOnly`, `OpenPendingEntryToRemove`, `LoadPendingToRemove`) refuse a symbolic link and anything but a directory or a regular file, whatever the mode (H7), and `heldEntry` and `heldEntryHere` compare with the root step 1 opened. On H7's widened `pending/`, another account can, before an abandon starts and with no timing, rename the operator's entry aside and rename in a directory of its own whose `pending.yaml` names the instance with IDs of its choosing. The abandon accepts it, prints that block, removes the planted directory and reports the install abandoned. The operator's entry stays whole at the moved path, where no farcast command acts on it until it is renamed back, and its setup stays in Google. A widened entry the operator owns whose `pending.yaml` another account replaced is the same gap: the replacement's block is printed and the entry is removed. Review round 3's probes ran both. The destructive case, a block that deletes a live instance's accounts, needs that instance's random drawn IDs, which farcast's files do not expose under this precondition: `instances/` is private and checked, and a pending entry is readable to another account only if the operator widened it by hand [inf]. Fix round 2's residual R3 lies beside it: the abandon still reads `pending.yaml`, and looks for `credentials.yaml`, by path (`LoadPendingToRemove`, `PendingCredentialsExist`). So with four exactly timed renames, another directory swapped in and back around step 2's read and again around step 5's, the printed block can come from another entry's `pending.yaml` while the held entry's keys are erased and it is removed.
- **Why it waited.** It follows from H7's accepted default, read whatever the mode, and closing it amends H7, which is the operator's decision. The precondition is the operator's own widening of the configuration directory's chain and of `pending/`, which every other command refuses. In the planted case farcast erases and removes nothing of the operator's entry; R3 needs four renames timed to the abandon's reads.
- **Fix.** If the operator agrees, an owner check: on unix, the file's `Stat_t` uid equal to `os.Getuid`, behind a seam for tests, with a stub elsewhere; no new import (config already imports `syscall` for its keyring lock), no cgo and no `unsafe`. It applies to the held entry's root, to the identity store opened through it, and to `pending.yaml` and `credentials.yaml`, read through the held root as they are not today; reading them through the held root also closes R3. Its refusal is `msgAbandonUnsafe` in fixed words, with nothing removed. Rows through the seam for an entry, a `pending.yaml` and an `identity/` another account owns, and a control row the operator owns.

## From apps the size of the screen (2026-12-19)

The build that made every app's panel the size of the screen, and FarCast's cards its width (`farsight/client/apple/README.md`, *On the map*), its reviews and the spec's items left out of it. Paths are under `farsight/client/apple/FarSightKit` unless named otherwise. The renders named were drawn outside the repository.

### B109. The line planner still fails a few random drags
- **What.** Over 2000 random drags (1020 kept drops) at five window sizes, the planner fails 5 arrangements, in three kinds: a line that could keep clear of a border only by crossing to its far side, where three lines share a street that a frame's border crosses (a band's boxes are one interval each, with no "either side of this border"); an outer box cut short by a repo's header beside the bend's start, so forge's two lines and api's share 63 units across shop's foot and the middle one runs on it, at 1440 × 900; and two lines of one app that climb to one height and share an intermediate run, which the planner never spaces, so they merge and split and count as a crossing, at 834 × 1210 only. The suite's 600 tries find none of them.
- **Why it waited.** No local rule fixes them, and the standard arrangement and every layout the reviews named route cleanly at every size.
- **Fix.** A per-line side choice when spacing a band, outer boxes that ignore obstacles the bend crosses anyway, and spacing of intermediate runs; then 2000 tries in the suite.

### B110. Lines in a gap bundle read as on a frame border
- **What.** Lines spaced at least `gapClearance` (0.01u) off a frame's border are drawn less than 2 points from it at instance views, and their casings cover the dashed border: the street bundle under photos reads as running on shop's top border at every size; at 874 × 402 and 667 × 460 four lines lie in about 4 points, the solid lines hidden under the dotted and dashed; and on an upright iPhone notes's line is knocked out for about 15 points where it bends into the street under shop's "illustrative" header chip, which overflows its band (the renders of 2026-12-20, `size-*-atlas.png`, `size-*-street.png`).
- **Why it waited.** The look, for the operator: no line crosses a panel, and each line is still told apart at closer scales.
- **Fix.** A spacing floor in points for a gap's bundle, or thinner strokes inside a gap; and keep the header chip inside its band where it is drawn under 11 points.

### B111. Host names are cut mid-glyph at the world's view
- **What.** A host's card draws its name at a 9-point floor, clipped to the card's shape, with no ellipsis, so at the world's view in a 1120 × 740 window and on an 11-inch iPad upright (834 × 1210) it reads "tracker.example.", "maps.example.te", "wiki-sync.examp". On an upright iPhone, on a phone on its side (874 × 402) and in the Mac's smallest window (667 × 460), host and device cards draw no text at all at the world's view, and no line's label is drawn there either (the renders of 2026-12-20, `size-402x874-world.png`, `size-874x402-world.png` and `size-667x460-world.png`); on the upright iPhone the IN and OUT gate labels are also cut at the screen's edges. Older than the build. Holding the gates' labels whole by fitting the world's view out for them was built on 2026-12-20 and reverted the same day: on an upright iPhone 17 Pro it halved the first view, from 0.096 to 0.048, the zoom-out limit, so app names vanished, borealis's chip read "b" and the hosts and devices still drew no text; the iPhone 393 × 852 went from 0.0953 to 0.0476, the smallest Mac window from 0.0553 to 0.0497, and an iPad's narrowest split from 0.088 to 0.0578, where no gate's label is drawn at all (the build's renders `size-402x874-world.png` before and after, kept outside the repository).
- **Why it waited.** Cosmetic; the world's fit keeps the lines' label chips beside the hosts on screen (`ViewportTests.worldViewHoldsItsLabels`), and fitting it out for the gates' labels too costs the phone's whole first view.
- **Fix.** A tail ellipsis, or the host's name shortened, where the card is narrower than its text; on phones, a host's or device's name drawn where its card is too small for it, or none. For the gates' labels, one of: the labels clamped on screen as host chips are, or "IN" and "OUT" alone where the whole label does not fit. Either is a visual change, so a mockup goes to the operator first.

### B112. Line labels lie over pages and glances
- **What.** The "via FatLine · decided, not built" chips of shop's app-to-app lines stand on their lines, over web's, api's and worker's pages and glance lines, at the world's and instances' views on every size (the renders of 2026-12-20). They no longer overlap each other.
- **Why it waited.** Cosmetic: the chips stay whole and readable, and say what the line is.
- **Fix.** Slide a line's chip along its line into the cell gap where one is in reach, or hide app-to-app labels below a scale where they would cover a page.

### B113. Some test scenes were chosen by sweeping the output
- **What.** `NameKnockoutTests.endBelowAMarkersName` searches a thousandth at a time for the first scale where the line's tip lies in photos's name, then asserts it; `endsOnTheMap`'s `windowSmall` scale, 0.033, was swept until the test's crowded set held, which it does only from 0.0315 to 0.034; and `gateLabelsOverTheGround`'s premise was widened from 1.28 to 1.6 times the gate labels' threshold, the camera now at 1.52 times, where fixed-size labels cover less world than just over it. `WallpaperTests`' gate band screen, 700 × 1100, was also chosen by sweeping. The rules asserted are unchanged.
- **Why it waited.** A test gap: each scene still checks its rule, but a change in text layout on one platform could move a swept edge.
- **Fix.** Report each chosen scale and require it a stated margin inside its band; in `gateLabelsOverTheGround`, also pinch to 1.05 times the threshold and run the same checks there.

### B114. A stored arrangement with a huge cell traps at launch
- **What.** `ArrangementStore.load` decodes cells with no range check, and `Arrangement.Cell`'s `+` traps on overflow, so a stored origin near `Int.max` traps in `completed(for:from:)` on every launch, which Reset cannot reach.
- **Why it waited.** Only a hand-edited or corrupt defaults entry reaches it; no FarCast instance persists until FarSight is finished.
- **Fix.** Fall back to the standard arrangement for any column or row beyond ±1,000,000 on load, as drags are bounded.

### B115. The slot tests run at the reference size only
- **What.** `SlotTests`' fixture, three-instance and short-band cases run only at `.reference`; on 874 × 402 the IN band is about 530 units, where another branch of `slots(_:top:foot:metrics:)` may run.
- **Why it waited.** A missing test for behaviour the renders show right at every size.
- **Fix.** Run the slot assertions, derived from the metrics, for each of `Layout.viewports`, or add a slot rule over `Layout.all`.

### B116. Routes can differ between a phone's orientations
- **What.** `MapMetrics.labelScale` depends on the panel's shape (0.198 upright on an iPhone 17 Pro, 0.230 on its side), and the planner's name estimate divides by it, so turning the phone can move a line, api's from the strip under shop to the street between the rows, with the cells unchanged.
- **Why it waited.** Both orientations route cleanly; it is a difference, not a defect.
- **Fix.** Decide whether routes should be the same in both orientations; if so, take the estimate from a shape-free scale.

### B117. Two planner steps have no test that fails without them
- **What.** Reverting the wide column (the `column` filter to `$0.maxX > o.x`) and removing the snap of a level line's exit to its crossing each leave every planner test passing.
- **Why it waited.** Missing tests; whether the wide column is still needed is open.
- **Fix.** Find layouts that fail without each (a larger sample, or a rect layout) and add them as fault scenarios, or remove the step.

### B118. No test drags an app whose repo does not start at cell (0, 0)
- **What.** The app drags tested are photos and wiki, whose offsets equal their cells; a `beginMove` that took the grab corner from the app's offset instead of its cell passes every drag test.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** Drag api or worker in shop (origin (0, 1)) one pitch right and expect the next cell.

### B119. A tap on bare ground or a repo's header is not held by the tap guard
- **What.** The 450-ms guard holds taps on apps, cards and FarCast buttons; a double click's second tap on bare ground clears the focus mid-flight, so the app lands at one to one not active, with its title bar, and one on the next row's header sends the camera to that repo.
- **Why it waited.** The prototype guards every map hit; this is a second tap's edge case.
- **Fix.** Route the ground's and the header's taps through `mapTapActs()`, as `tapApp` does.

### B120. The generated-world Esc test skips repos a new HUD re-framed
- **What.** `escapingClimbsAfterTheLevelMoved` asserts the camera rests at the repo's new view after a HUD change, then skips the climb, so an Esc fault after a re-frame in a generated world goes unseen.
- **Why it waited.** A test gap; the fixed 4K cases cover Esc after a HUD change.
- **Fix.** Start the climb from the re-framed view and run it.

### B121. The page insets are tested only with equal sides
- **What.** Every page-insets test uses equal side insets (0/0 or 62/62), so swapping leading and trailing in `notePageInsets` passes.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** Unequal sides, 10 and 12, in `pageInsetsRules`.

### B122. A page's caption overlaps its blocks; a line's cap shows on the active page
- **What.** The placeholder caption, at the content box's bottom-leading corner, overlaps list rows and a sidebar on some pages; and a line's starting cap shows at the screen's right edge over the active app's page at one to one (the renders of 2026-12-20, `size-*-active.png`).
- **Why it waited.** Cosmetic, and the page is a placeholder until tiles exist.
- **Fix.** Put the caption under the last block or drop it at the active level; clip line starts under the active app's panel.

### B124. The minimap's walls and dots are drawn in order by code no test covers
- **What.** `Minimap.marks` returns the apps', hosts' and devices' marks in the world's order and is tested; the canvas's walls and FarCast dots loop over `world.instances` in the view, untested.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** Fold the walls and dots into `marks` and assert their order in `minimapMarks`.

### B125. `tooShort`'s premise holds on the Mac alone
- **What.** `HUDClearanceTests.tooShort` asserts that the screen is too short for the card and its header row only on the Mac; on iOS the offscreen HUD's foot is 93, the premise fails, and the iOS run tests an ordinary framing.
- **Why it waited.** A premise gated by platform, not a loosened rule.
- **Fix.** Choose the height per platform from the measured foot so the premise holds, and assert it on both runs.

### B126. A name never goes under a marker in a one-row repo
- **What.** A marker's own repo's frame border, 0.06u under its foot, blocks its name from going under it, so in every repo of one row, all of the fixture's, names go inside; on an upright phone between 0.1531 and 0.1592 names go inside where the approved prototype put them under. The room is measured across the panel's width only, though a name under may be wider than its marker.
- **Why it waited.** A stricter reading of the prototype's rule, for the operator to confirm.
- **Fix.** Decide with the operator; measure the room across the name's own width.

### B127. No test re-frames a card the camera has left
- **What.** A tap on the card the camera rests framed at does nothing; on a card framed before and then panned off it frames it again. Deleting the "rests" half of `tapCard`'s rule passes every test.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** In `tappingCards`, frame TechnoCore, pan off without a named flight, wait past the guard and tap it: framed again.

### B128. No test sends the cards' and the context menu's taps through the views
- **What.** The marker's and glance's taps on the sheet go through `tapCard` and its guard, and the FarCast button's context menu "Open" calls the unguarded toggle; rewiring the card taps to `frameCard`, or the menu item, passes every test (the button's own click and VoiceOver press are tested, `buttonGuardIsThePointers`).
- **Why it waited.** Missing tests for behaviour that is already right.
- **Fix.** Mac click tests that double-click a glance and a marker on the open sheet, and choose the context menu's "Open".

### B129. A large world's rebuild is slow in a debug build
- **What.** A viewport change rebuilds the geometry, routes and rooms at once: about 2 ms a change on the fixture in a debug build and 0.2 in release, but with atlas copied ten times (11 instances, 147 lines) about 29 ms in debug (geometry 9, routes 14, rooms 6) and 2 in release.
- **Why it waited.** Release builds stay inside a frame, and no instance has that many lines yet.
- **Fix.** During a live resize, draw the last plan mapped onto the new geometry and plan again after 300 ms of quiet, as the cards' heights wait; skip the climb pass's second trace for instances with fewer than two egress lines.

### B130. A live read does not frame a resting app again
- **What.** `update(world:)` keeps the camera where it is, but for bringing it inside the bounds, so where a read moves an active app, it no longer fills the screen.
- **Why it waited.** Esc's tests rely on a still camera after a view moves, and no live read moves an app in place yet.
- **Fix.** Frame a resting level again after a read, as a resize does, and check Esc's tests against it.

### B131. The instance's header chip's type is not held to its band
- **What.** The approved prototype holds the instance chip's type to its band's height; the build keeps the chip's own type ladder.
- **Why it waited.** Not built: the chip fits its band by saying less (`TerritoryLabel.variants`).
- **Fix.** Decide with the operator; if wanted, clamp the chip's type to a share of the band.

### B132. The Mac's minimum window and the HUD's layout by points
- **What.** `WorldScreen.minimumWindow`, 667 × 460, was chosen for 1120 × 740 panels. With an active app filling the window the bottom widgets fold to their bars (the operator's decision of 2026-12-21), so the HUD leaves about 290 of its 460 points clear, from the alerts' row's foot, about 111, to the bars' tops, 400; with the widgets open, as the operator may open them for the visit, about 106, to the open legend's top, 217 (measured in a test host, 2026-12-21). macOS has no size classes: the HUD's layout there is regular at every size.
- **Why it waited.** Open for the operator, as the spec says.
- **Fix.** Decide the least window, and whether a narrow or short Mac window takes the compact or short layout by points.

### B133. The minimap's box does not take the screen's aspect
- **What.** The open minimap is a fixed box, 230 × 160 (110 × 80 in the compact layout), each padded 10 points, whatever the screen's aspect; folded, it is a bar as wide as that box and its padding (since 2026-12-21).
- **Why it waited.** Out of the build's scope.
- **Fix.** Size the box to the world's aspect within its region.

### B134. What waits for a web view
- **What.** Left out until tiles run a web view (ADR 0021's probes first):
  - `WKWebView.obscuredContentInsets`, for which the page insets stand in;
  - who owns a gesture over a full-screen web page, and a back control there;
  - the probe of a web view drawn scaled below one to one;
  - one live web view per app across windows;
  - a page layout ceiling of about 1600 points, with `pageZoom` above it;
  - VoiceOver for live tiles.
- **Why it waited.** No web view exists in FarSightKit.
- **Fix.** Each with the tile-ingress ADR and the web view's probes.

### B135. A tile would learn the window's size
- **What.** Once tiles run, an app's page is laid out at the window's size, so each application learns the operator's screen or window size and every resize and rotation: a behavioural signal leaving the client for the instance.
- **Why it waited.** No tile runs yet.
- **Fix.** Name it where FarCast says what a tile can see, as AGENTS.md's privacy principle asks of anything that gives a party visibility into the operator's behaviour, or round the size a tile is told.

### B136. Dynamic Type in FarCast's cards
- **What.** A card's text has fixed sizes; it does not follow Dynamic Type.
- **Why it waited.** Out of the build's scope; a card's height is measured from its laid-out content, so larger text would only make it taller.
- **Fix.** Scale the card's type with the content size category, and re-measure on a change of it.

### B137. The HUD loses VoiceOver's hit test where the sheet lies under it
- **What.** SwiftUI answers an accessibility hit test with the first element in reading order whose frame holds the point, and FarCast's open sheet is read before the HUD, so wherever the sheet's ground lies under a piece of the HUD, a hit test there finds the sheet or one of its cards: on the Mac the minimap with TechnoCore's card framed, its fold button in its top right corner (added 2026-12-21) with it; the alerts, World and Jump once the operator pans the sheet under them; and, with a later card framed, the alerts over the card above it. `HitTestTests.hudOverTheSheet` pins two of these as they stand, on the Mac: the minimap and its fold button with TechnoCore's card framed, and the alerts with DataSphere's card framed; no test pins the alerts, World and Jump once the operator pans the sheet under them. With TechnoCore framed, the card's camera lowers the header row below the HUD's foot, so the alerts lie above the sheet and are found. On an iPhone, with a later card framed, the card above lies under the alerts' pill and the instance chips, and no iOS test run can host the tree, so it is untested there.
- **Why it waited.** The drawing is right; the reading order decides.
- **Fix.** Read the HUD before the map in the accessibility order, or cut the sheet's accessibility shape by the HUD's regions; check with VoiceOver on the Mac and the iPhone.

### B138. A quiet size change can draw one frame with the cards' old heights
- **What.** A quiet size change measures the open sheet's cards at the end of its main-actor turn, in a task (`WorldModel.noteViewportCards`). `viewportChanged` and the safe area's setter are called from SwiftUI's `onChange` and `onGeometryChange` actions, inside the view update, so the task can run after a frame is committed. Where the safe area does not change and so does not measure (an iPad turned, a split view's change, a Mac resize after a quiet size), one frame can draw the cards at the new width with their old heights, a framed card or the sheet framed for them, before the measure frames it again. And one measure a card per rotation holds only where the viewport's `onChange` comes before the safe area's `onGeometryChange` (`WorldScreen.swift` against `Map/WorldViewport.swift`); the other way round each card is measured twice, with the same end.
- **Why it waited.** Reasoned from the scheduling, not seen on a device; the state that settles is right.
- **Fix.** A hand check on the iPad simulator, turning it with a card framed and watching for a one-frame jump; have the safe area's setter schedule the same end-of-turn measure as a quiet size change instead of measuring at once.

### B139. One flight is read by two clocks
- **What.** `WorldModel.drawnCamera()` reads a flight's progress from `now` and the flight's `begun`, while `fly(to:)`'s starting camera, `land()`, `beginMove`, `move` and `zoomStep` read `camera(at: Date())` from the flight's `start`. In the app the two agree to within a frame; in a test that drives `now`, a resize mid-flight anchors at the driven progress while a drag or a landing stops the same flight at its wall-clock progress.
- **Why it waited.** Only tests that drive the clock see the difference.
- **Fix.** Route the `camera(at: Date())` callers through `drawnCamera()` and drop `Flight.start`.

### B140. The hung sheet cuts a repo's header on a phone on its side
- **What.** At the sheet's view on an iPhone 17 Pro on its side, the hung sheet's top edge crosses dev's header band and cuts "dev  github.com/example/forge" through the middle of its letters, just above "FarCast in atlas" (the render of 2026-12-20, `size-874x402-sheet.png`); at the other sizes the name stands whole above the sheet or wholly under it.
- **Why it waited.** Cosmetic: the sheet is drawn over the map, as designed.
- **Fix.** Knock out or fade a repo's header that falls under the sheet's frame and a few points round it, as names knock out lines, or let the title row's ground cover the whole header band it overlaps.

### B141. Jump's field autocorrects on iOS
- **What.** Typing "DataSphere" into Jump's field and pressing Return turned it into "The" on the iPhone 17 Pro simulator (hand check, 2026-12-20), so Return found nothing. HEAD's field does the same; this build did not cause it. The field (`Sources/FarSightUI/HUD/JumpPalette.swift`) leaves autocorrection and autocapitalisation as the system sets them.
- **Why it waited.** Found by the hand check after the build; older than it.
- **Fix.** Turn autocorrection and autocapitalisation off on the field.

### B142. Jump's rows get a sliver of room on a phone on its side with the keyboard up
- **What.** On an iPhone on its side, with the keyboard up, Jump's rows get only a sliver of room between the field and the keyboard, about 12 points (hand check, 2026-12-20). The rows' scrolling, added in this build so that none is cut on a phone on its side (`JumpPalette`, whole where they fit, else scrolled), holds only with the keyboard down.
- **Why it waited.** A layout change on a short screen, which needs the operator's eye.
- **Fix.** On a short screen, give the rows the room above the keyboard (the field higher, or the rows above it); this needs a mockup for the operator first.

### B143. Two lines from one app can share a long level run at rare sizes
- **What.** The line planner spaces a band's lines a line spread apart only in their last street and at the app's exits (`Sources/FarSightCore/Map/LinePlanner.swift`). A height a line levels out at on its way to the wall is not spaced, so two lines from one panel can climb to the same height and share a long level run, drawn as one line: B109's third kind, which the build's last review, of 2026-12-20, found at sizes the suite does not use. In the arrangement "random 354" (dev one cell right; atlas/dev/forge −3, 2; borealis/lab/wiki −3, 1; atlas/dev/forge −3, −1; atlas/shop/web −2, 0), on an iPad Pro 13-inch upright, a map of 1032 × 1376, forge's lines to git ("7 ok") and to tracker ("2 denied") run within a point of each other for about 2120 points, two screen widths, before they part at the wall, and `Rules.crossingPairs` counts them as crossing. The review's sweep of 120 sizes and 365 arrangements found two such layouts in 43,800, both at 320 × 1440: "random 354", the same two lines, and "random 508", photos's lines to maps and cdn. The tests' five sizes show none. This build reproduced the three layouts named, not the sweep.
- **Why it waited.** Rare, and no line crosses a panel; the standard arrangement and every layout the reviews named route cleanly at the tests' sizes.
- **Fix.** Space a level run on the way as a band's last street is spaced: the lines of one app or one band that level out at one height on their way to the wall get heights a line spread apart, in the order they leave the app. Then add 1032 × 1376 to `Layout.viewports`, or this arrangement at that size to `Layout.faultScenarios`; fix B144 first, since a new size can trip it.

### B144. A border test compares two frames' feet exactly
- **What.** `WallLineTests.borders` (`Tests/FarSightCoreTests/MapTests.swift`) expects home's and dev's frames' feet in the standard arrangement to be equal, with `==`. home's frame holds two panels and dev's one, and their feet can differ in the last bits: with 1133 × 744, an iPad mini on its side, home's foot is 2.3e-13 points above dev's, so the expectation would fail there with nothing wrong on the map (the build's last review, of 2026-12-20; reproduced by the build). None of the tests' five sizes trips it, but adding sizes for B143 can.
- **Why it waited.** A test's fault, not the map's, and no size in the suite shows it.
- **Fix.** Compare within a tolerance, for example `abs(home.maxY - dev.maxY) < 1e-9`, before adding sizes for B143.

## From the install walk and its fixes (2026-12-21)

ADR 0024's M3b install walk of 2026-12-21, at 4edf229 ([the runbook](runbooks/adr-0024-m3b-install-walk.md)); the fixes of its findings F1, F3 and F4 in 9d45b75, by the operator's decisions J1 to J3 of 2026-12-21, with their builds' open points and their review round; and the re-walk of 2026-12-21 at 9d45b75, which walked the fixes of F1 and F4. Paths are under `farsight/cli/internal` unless named otherwise.

### B145. `usage`'s first read once answered `cluster_unreachable`
- **What.** In the walk's W4.9, `usage`, run as the instance's federated reader, exited 1 with the kind `cluster_unreachable` on its first read, and a second read a few seconds later exited 0 (the walk's finding F2). `world`, `ps` and `costs` just before it, and `logs` after it, passed. The walk kept the kind alone, not the step that failed: `kube.ErrUnreachable` covers a transport failure at the API server's DNS endpoint, at STS's exchange or at the impersonation, and a TLS handshake that failed; a timeout is `timeout`. The cluster client sends a call again only after a 401, with a fresh token, or, for a GET or an apply, after a 429 or a 503 (D12, `kube/transport.go`), so one dropped connection ends a read command. *(2026-12-27, the terminal walk: `usage` read twice, both exit 0. It did not repeat.)*
- **Why it waited.** Transient: it did not repeat, a read changes nothing, and a rerun recovers it.
- **Fix.** A later walk keeps the step and the fixed words of such a failure (a `kube.FederationError`'s step, or the transport's), never an address. If it repeats, the operator decides whether a read command's GET is sent once more after a transport failure, a change to D12, with a row that pins the number of tries.

### B146. An account created seconds before a teardown's read can be called absent [inf]
- **What.** Since 9d45b75 (J2) a teardown calls an account absent on gcloud's NOT_FOUND line, or on its PERMISSION_DENIED line that says "(or it may not exist)" together with a successful `gcloud iam service-accounts list`, read once a run, that does not name it (`accountAbsentFunc`, `setupblock/shell.go:553-568`). Both answers come from IAM, which settles a new account over time. If neither has caught up with an account created seconds earlier, the account is called absent [inf]: for example in an abandon pasted within that window after a setup that stopped right after the account's create. `deleteSA` then says the account is absent, keeps it, and the block can end "Teardown complete.". Before 9d45b75 the same refusal said "not read" and kept the block incomplete. The fix round's review (R1-02) bounded it: project grants are removed through the project's policy whatever the account's read says; bindings and the node grant are added only after `retry_slow` has waited for the account, so an account in that window holds none; no key exists so early; and farcast's local erase does not depend on the paste. The worst case is a stranded service account with no key and no grant.
- **Why it waited.** Inferred, not seen: the fake cannot model IAM's lag, and no test does. Nothing is lost and no consent is crossed. The re-walk showed the list leaving out accounts deleted minutes earlier, which J2 needs, but read no account within seconds of its create.
- **Fix.** A walk reads an account's describe and the list within seconds of its create. If they lag together, one remedy, the operator's choice, is to call an account absent through the list only when the list was read a fixed time after the block's first account refusal.

### B147. Three parts of the teardown's account test are untested
- **What.** The fix round's review (R1-03) found three parts of 9d45b75's account test right in the code and held by no test: `mayNotExist`'s anchor, `^ERROR: \(gcloud\.iam\.service-accounts\.[a-z-]+\) ` (`setupblock/shell.go:539`); its status word `PERMISSION_DENIED`, where the build's mutant tested only the words "(or it may not exist)"; and the rule that a grep that fails on `$ACCTS` (exit 2) never makes an account absent (`setupblock/shell.go:568`). `notFound`'s anchor has a case ("not-found-in-words", `setupblock/runrefusals_test.go:35`); `mayNotExist`'s has none. Three overlay mutants survived setupblock's whole set: a grep error counted as absent, the anchor dropped, and any status taken. The reviewer's shell harness showed the product code keeping the account in each case under five shells.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** Three cases in `setupblock/runrefusals_test.go` or `setupblock/runaccounts_test.go`, each against accounts that are gone, so that the list alone would make them absent: the walked denial after another status's words; another status carrying "(or it may not exist)"; and a shell-level check of `account_absent` with an unreadable `$ACCTS`. Each keeps the account "not read".

### B148. Two of the line join's refusals at once are untested
- **What.** Since 9d45b75 (J3) install's prompt joins a setup line a terminal broke, and refuses at once, reading on no further, a first piece with no number (`match`'s `case n == 0`, `cli/installsetup.go:581`) and a first piece shorter than the project's ID that is not a prefix of it, such as "s1 zzz" (`cli/installsetup.go:562`). No test holds either (review R2-1): mutants that drop each survived the line tests. A regression would make `askLine` read on silently, and a whole line pasted next would be pulled into the join and refused. The reviewer's overlay probes showed the code right today.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** Both cases in `TestAskLineRefusesABrokenLineFollowedByAWrongOne` or `TestAskLineJoinsOnlyALineThatBeginsWithTheTag` (`cli/m3b14walk_line_test.go`): a first piece, then this install's whole line, asserting exactly one refusal and the whole line taken at the second prompt.

### B149. Three lenient edges of the line join are not pinned
- **What.** No test holds (review R2-2): white space before the tag on a broken first piece (`starts`' `TrimLeftFunc`, `cli/installsetup.go:518`); a 20-digit number, at the bound (`maxNumberDigits`, `cli/installsetup.go:479`; 21 digits is held); and Unicode white space such as a no-break space, removed as ASCII white space is (`unicode.IsSpace` in `text`, `cli/installsetup.go:532`). The F3 and F4 build's open point 2 says a no-break space is taken, as is a one-line answer with runs of spaces or tabs. Mutants that drop the trim, set the bound to 19, or remove only space, tab and CR survived; the reviewer's probes showed all three taken today.
- **Why it waited.** A missing test for behaviour that is already right. The review left each case to assert whichever behaviour is settled; none quotes the answer or takes another install's IDs.
- **Fix.** Cases in `TestAskLineJoinsALineBrokenInTwo` and `TestAskLineChecksAJoinedLineAsAnAnswer`: a first piece after spaces or a tab, a 20-digit number taken (broken inside the number too), and a line whose separators are no-break spaces, each asserting today's behaviour unless it is changed first.

### B150. planck's registry prefix and install's reserved prefix are not held to agree
- **What.** 9d45b75 (J1) refuses an instance name that begins "farcast-" because planck's `repositoryName` keeps such a name whole and `instanceFromRepository` trims the prefix (`planck/internal/providers/gke/registry.go:50`, `:564-572`), which stranded the walk's registry and bucket (F3). `TestConfigInstanceRuleIsInstallsRule` (`cli/m3b2config_test.go:34`) holds `config.ReservedInstancePrefix` to cli's `clusterPrefix`, the cluster's prefix, not the registry's. If `repositoryNamePrefix` changed, install would guard the wrong prefix and no test would fail (review R2-3).
- **Why it waited.** Nothing is wrong today, J1 left planck unchanged, and `planck/internal` is not importable from cli.
- **Fix.** In planck, export the prefix, or add a planck test that pins how a name beginning with it maps through `repositoryName` and `instanceFromRepository`; then hold cli's `reservedName` to it.

### B151. A copy broken into too many pieces, or a whole line pasted after a first piece, is refused without saying why
- **What.** Two cases of 9d45b75's line join (review R2-4; the F3 and F4 build's open points 3 and 4). *(2026-12-24, the wizard's W3, built: the first is fixed in the words and in what is taken. The fourth piece is refused as a line still not whole, naming the wider window and `--coordinates`, which now joins any number of pieces. What stays open of it is that the guide does not say how wide the window must be. The second stands.)*
  - A copy broken into more than four lines (`maxLinePieces`): the first four are refused in `checkAnswer`'s words for the pieces joined by spaces, usually that the line does not hold exactly 9 fields, and the fifth is then refused on its own (`join`, `cli/installsetup.go:618-627`). Nothing says the copy came in too many pieces, or to copy it from a wider window or pass it with `--coordinates`. A line is 196 bytes plus its project's ID and number (228 for a 20-character ID and a 12-digit number), so a Cloud Shell window narrower than about 57 columns gives five pieces, and every paste from it is refused the same way. Any failed join is checked as its pieces joined by spaces, so a break inside a field also gives the 9 fields words.
  - A first answer that is a proper prefix of this install's line waits, with no prompt, for up to three more lines. An operator who then pastes the whole line again has that paste taken into the join and refused, and must paste once more.
- **Why it waited.** Wording: nothing is quoted, no other install's IDs are taken, and a line copied whole, or passed with `--coordinates`, is taken.
- **Fix.** Give the bound its own fixed refusal, quoting nothing: the line came in more than four pieces; copy it from a wider window, or pass it with `--coordinates`. Name the least window width in the setup's guide. For the wait, a line on stderr after the first piece saying the rest of the line is awaited, or a whole line read during a join taken as a fresh answer: either changes what the operator sees at the prompt, so it is the operator's choice.

### B153. Code comments still mark as inferred what the walk answered
- **What.** A search of the Go and Swift sources for comments that leave something to a walk ("until a walk", "walk settles", `[inf]`, `[unverified]`) found these, which the walk or the re-walk of 2026-12-21 answered against Google; no Swift comment is among them:
  - `planck/internal/providers/gke/client.go:286`: that Autopilot takes the node account at creation "is [inf] until a walk shows it". W2.1: Autopilot took the node account and read it back.
  - `devicekey/google.go:285-286`: that Google names a provider with its project's number, "[inf: … and M3b's walk settles it]". install's verification checks each provider it reads back against that name (`CheckNamedProvider`, called at `cli/enrolverify.go:209`), and both providers passed at Google in the walk and in the re-walk.
  - `devicekey/google.go:248`: that Google's JSON leaves an unset string out, "[inf]". The same check refuses a display name or a description of any value, and passed.
  - `kube/federated.go:187`: which body shapes STS takes "is [unverified]". STS took the form-encoded body farcast sends, on every exchange of the walk; JSON, which farcast never sends, was not tried.
  - A pair that disagrees: `setupblock/gcloudtest/doc.go:19-21` and `setupblock/run_test.go:57` call which answer Google gives for a soft-deleted pool or provider "[unverified]", while 9d45b75's note beside the second (`setupblock/run_test.go:59-61`) says the walk met a deleted pool described as DELETED. The walk's log records the second teardown paste's pool as absent, which DELETED or NOT_FOUND gives, and the baseline listing deleted pools as DELETED (W6.4); no deleted provider was described, since a deleted pool's providers cannot be listed.
- **Why it waited.** Comments only: the code is right, and the runbook's Results are the walk's record.
- **Fix.** Rewrite each to cite the install walk of 2026-12-21 for what it showed, keeping `[inf]` or `[unverified]` for what it did not: JSON at STS, and a deleted provider's answer. Settle the pool's half of the pair against the walk's log, or keep it `[unverified]` and narrow 9d45b75's note. Format only the files changed.

### B154. The docs' line citations into the files 9d45b75 changed have drifted
- **What.** 9d45b75 added lines to the files it changed, so a citation by line number to a line at or after a file's first changed hunk now names a line its text no longer sits at. Counted in `docs/` and every README at 9d45b75 against `git diff -U0 4edf229 9d45b75`: 261 such citations, none in a README, into nine files: `cli/install.go` 162 (its first hunk at line 133), `cli/installsetup.go` 25 (line 11), `config/instance.go` 23 (line 520), `cli/clusterref.go` 23 (line 114), `setupblock/shell.go` 13 (line 489), `setupblock/blocks.go` 7 (line 43), `setupblock/imports_test.go` 4 (line 176), `setupblock/doc.go` 3 (line 30) and `farsight/client/apple/FarSightKit/Sources/FarSightCore/CLI/CLIDocuments.swift` 1 (line 491). By document: `docs/design/adr-0024-design.md` 90, `docs/runbooks/adr-0024-m3b-install-walk.md` 60, `docs/design/adr-0023-m2-design.md` 56, `docs/design/adr-0024-m3b-plan.md` 48, `docs/adr/0024-paste-the-certificate.md` 5, `docs/adr/0021-farsight-native-client.md` 1 and `docs/adr/0023-one-download-farcast.md` 1. A range counts once, and a bare `:N` or `, N` after a file's citation on the same line counts as that file's (93 of the 261). 81 more citations into these files lie before the first hunk and still hold; `keeper/request.go`, `rehearsal/spec.go` and `setupblock/gcloudtest/exec.go` have none past theirs. The count does not say how many already pointed elsewhere before 9d45b75: the M2 design's, for one, were written against earlier trees.
- **Why it waited.** Cosmetic: each cited text is still found by its name, and the records pass of 2026-12-21 kept every existing line of every document where it was, appending only at the end of three, so citations into the docs hold.
- **Fix.** Re-point the citations that describe the current tree by 9d45b75's hunks: a line after a hunk moves by the lines the hunks before it added, and a line inside one is read again. Leave the runbook's walked text, and dated notes that describe an earlier tree, as written, or name the commit they were read at.

## From folding the bottom widgets (review round 1, 2026-12-21)

The build that folds the Connections legend and the minimap, by the operator's tap and while an app fills the screen (`farsight/client/apple/README.md`, *Folding the bottom widgets*), and its first review's findings left for later. Paths are under `farsight/client/apple/FarSightKit` unless named otherwise.

### B155. Folding the minimap drops VoiceOver's focus
- **What.** The open minimap's "Collapse minimap" button and the folded "Minimap" bar are two views swapped by an `if` (`Sources/FarSightUI/HUD/Minimap.swift`), and nothing moves VoiceOver's focus to the one that replaces the other, so a VoiceOver user who folds or opens the minimap loses the element they were on, and focus jumps elsewhere, often to the top of the screen. The legend's title button survives its own fold.
- **Why it waited.** Not critical; the fold works, and no VoiceOver run has checked it.
- **Fix.** Hold an `AccessibilityFocusState` in `Minimap` and, after a toggle, focus the bar on folding and the fold button, or the map, on opening, as FarCast's menu moves focus where it replaces what is read; check with VoiceOver on the Mac and the iPhone.

### B156. The two folded bars' glass is not one glass
- **What.** The minimap keeps its glass's corner radius, 20, when it folds, while the legend's is 22 (`Minimap.swift`, `ConnectionLegend.swift`), so on the Mac, where both bars are 44 points tall, the folded legend is a capsule and the folded minimap is not, side by side and level. And the folded minimap is one button the size of its glass, yet its glass is not interactive (`hudGlass(in:interactive:)`), as the HUD's other whole-glass buttons, the alerts, the alerts' pill and the strip's chips, are.
- **Why it waited.** Cosmetic, and the radius was listed for the operator in the README.
- **Fix.** Give the folded minimap the legend's radius, 22, or animate between 20 open and 22 folded, and pass `interactive: true` while it is folded; check the look with the operator.

### B157. The folded legend takes a tap on its title row's line alone
- **What.** The folded legend's 14-point padding lies outside its title button (`ConnectionLegend.swift`), so it takes a tap only on the row's line, about 20 of its 48⅓ points on an iPhone, under the platform's 44-point least, while the folded minimap's bar beside it, which looks the same, takes a tap anywhere on it. A tap near the top or foot of the legend's bar does nothing.
- **Why it waited.** Not critical: the row itself works, and the spec asks a tap anywhere of the minimap's bar alone.
- **Fix.** While folded, make the whole bar the toggle's hit area, the padding inside the title button's label, leaving the open legend's filter and entries out of it; add a click near the bar's edge to `WidgetFoldTests.clicks`.

### B158. The minimap's fold button's press on touch screens
- **What.** The fold button takes a press in a circle 40 points across round the 28 it draws, as the approved mockup's does (`Minimap.swift`, since review round 1). That is under iOS's and iPadOS's 44-point least and visionOS's 60, on a compact minimap of 130 × 100 with the button in its corner, and a miss lands on the map, whose touch glides the camera there, which ends a visit's opened widgets while an app fills the screen. Only the Mac's clicks are tested.
- **Why it waited.** The mockup's size was approved as drawn; a larger target on a small map is the operator's trade-off.
- **Fix.** Ask the operator; if wanted, give touch platforms a 44-point press (60 on visionOS) round the 28-point circle, and test it on the iPhone 17 Pro simulator.

### B159. No test compares the phone's legend open and folded
- **What.** On an iPhone upright the legend starts folded, and `WidgetFoldTests.laidOut` folds only the widgets that are open, so the open regions it checks the phone's folded legend against already hold it folded, and its width check passes whatever the open legend's width. The Mac and the iPads are compared open against folded.
- **Why it waited.** A test's gap; the widths agree today by the layout's reading.
- **Fix.** In the iPhone case, open the legend first, settle, record its open region, and fold both, so `checkFolded` compares a legend open, 244 points wide, with it folded.

### B160. No test pins the layout change's note of a full screen
- **What.** `WorldModel.layoutChanged` notes whether an app fills the screen once, after the change (`noteFullScreen(after:)`), and no test fails when that note is taken away: an app's view does not depend on the HUD's insets today, so a layout change at an app filling the screen keeps it filled whether or not it notes. The live read's note in `rebuild()` is pinned since review round 1 (`WidgetFoldTests.liveReadMovesTheApp`).
- **Why it waited.** Insurance against a later change of the app's view, with no behaviour of its own to pin today.
- **Fix.** Pin it once an app's view depends on the layout, or find a layout change that moves the app's view under a camera that is not placed again, and test it in `WidgetFoldTests.signal`.

### B161. No test reads the folded minimap's hint
- **What.** The folded minimap's bar has the hint "Expands the minimap" (`Minimap.swift`), which the spec asks for, and no test reads it: `WidgetFoldTests.clicks` reads the bar's value, "collapsed", alone.
- **Why it waited.** A test's gap.
- **Fix.** Read the bar's `accessibilityHelp`, AppKit's name for the hint, in `clicks` (a `HitTestTests.Tree` accessor beside `value(of:)`), and expect "Expands the minimap".

## From the install wizard's prototype (W1, review round 1, 2026-12-22; the items of the screens replaced on 2026-12-23 are gone)

[The wizard's design](design/install-wizard-design.md); W numbers are its steps (§11).

### B174. A changed plan does not say what changed
- **What.** When farcast answers `plan_changed`, the new plan is shown under one sentence, and nothing marks the lines that differ.
- **Why it waited.** The consent is sound: nothing was done, and only the new plan's digest can be confirmed.
- **Fix.** Keep the confirmed plan's facts in the flow, compare them with the new plan's, and mark what is new or different.

### B175. A pending install's cost limit cannot be changed
- **What.** The cost question shows the limit and offers no way to change it: `--cost-limit` exists only on a fresh `install`, so a second thought means a removal and a new paste.
- **Why it waited.** farcast has no command that changes a pending install's limit; it is not the wizard's defect.
- **Fix.** Let a verified pending install take a new limit and be planned again, then offer Change the limit beside it. The setup block does not carry the limit [inferred from its text]. Since ADR 0026's P2 `farcast kernel deploy --cost-limit` changes the limit of an instance that is installed and connected, so the text may say that.

### B176. VoiceOver is not told of what changes within a step
- **What.** A new step, a failure, a removal's page and the end are announced. The start of the check with Google, the start of the install after the yes, each part that comes up, and a plan that changed are not, and focus is moved nowhere.
- **Why it waited.** The design puts VoiceOver among W11's builds; nothing built before then has to be redone.
- **Fix.** Announce those four in `InstallJourney`, beside `say`. Move focus only after someone has listened to it.

### B178. A page's coasting scroll may stop on the region map after a ⌘-zoom [inferred]
- **What.** `RegionMapModel` keeps that it took a scroll until the next one that is not momentum, so a later page fling can be taken by the map. Reproduced on the model only. It needs a window narrower than 1060 points or lower than 690, where the step scrolls.
- **Why it waited.** The worst case is a page that stops coasting once.
- **Fix.** Clear it in `hover(_:in:)` when the pointer leaves the map, and add the case to `RegionMapTests.scroll()`.

### B180. The wizard shows no way to choose a `farcast` it did not find
- **What.** With none found the first step names Settings (⌘,) and has no Choose…, no dropped file and no Look again, so the operator leaves the window to go on. The wizard's core takes a file the operator chose, and looks again, since 2026-12-30 (`InstallAction.offer` and `.lookAgain`, `FarcastFinder.candidate`). Nothing on the screen asks it to.
- **Why it waits.** It belongs to the live window (the wizard's W11), and no course of the prototype plays none found.
- **Fix.** The three ways of the design's §6 on the first step, under the same rules as a found one, and a course where none is found.

### B181. The operator cannot leave while a plan is being made
- **What.** `InstallFlow.isBusy` counts making a plan as a run that sends something, so Not now and Keep it are out until it answers. Back and the steps still show what was chosen.
- **Why it waits.** A plan takes seconds, and the design lets a read be left but not a run that reaches Google.
- **Fix.** Decide it when the plans' real times are known, which no walk has measured yet (the wizard's W8).

### B182. The flow forgets that Google refused the setup by policy
- **What.** Where the setup stopped at an organization's policy, the operator says so on the Google step, and the choice is gone once they leave it. So the removal's last page asks "Did a policy refuse it?" of everyone whose setup is not known to have run, instead of telling the one it concerns.
- **Why it waited.** The removal is the same either way, and the terminal's way in is named for whoever presses it.
- **Fix.** Keep the trouble chosen in `InstallFlow` until the install is left, and open that help by itself on the last page.

### B183. One of the package's UI test files does not build for visionOS
- **What.** `HUDStripTests` (two lines) does not compile for visionOS. `./check.sh` never builds it there.
- **Why it waited.** It predates W1.
- **Fix.** Put the two lines under the platform they need.

### B186. A record farcast cannot read stays on the first screen for good
- **What.** For an instance whose record cannot be read, the wizard explains how to end its billing in Google's console. Afterwards the entry is still listed, and nothing says how to clear it.
- **Why it waited.** farcast has no command that removes such a record. Rare.
- **Fix.** A farcast command that removes an unreadable record and this Mac's keys for it, by consent, and a button for it on that screen.

### B187. The map flies under Reduce Motion
- **What.** With Reduce Motion on, the app world map still flies its camera from place to place, up to about a second; the setting reaches only its wallpaper, its cards and its widgets. The install wizard, its region map included, cuts instead.
- **Why it waited.** Found while evaluating the install on the map (2026-12-22), which was not taken; it predates the wizard.
- **Fix.** `WorldModel.fly` puts the camera there at once under Reduce Motion, as `RegionMapModel` does.

### B188. The app cannot unlock storage after a restart
- **What.** When Google restarts every machine, both keyholders come back sealed and applications have no storage until the operator unseals them from this Mac (ADR 0008). The wizard's help says so, and the app has no way to do it: it takes a terminal.
- **Why it waited.** Nothing in the app writes to an instance before 7.1. Due before the live wizard installs DataSphere.
- **Fix.** The storage card says that storage is locked, and unlocks it with the operator's yes.

### B189. A dot can lie under the region map's Whole world button
- **What.** After going in on a crowd, the button at the map's lower left may lie over another region's dot, as Dallas's after going in on Ashburn at 1440 by 900. Labels keep clear of it.
- **Why it waited.** The dot is hidden, not pressed by mistake, and the place is in the list and at another zoom.
- **Fix.** Keep a margin at the foot when going in, or give the button a place outside the map.

### B190. Small gaps in the guide through Google
- **What.** On the wizard's Google step:
  - Copy pressed first, or a later step pressed to read about it, ticks the steps before it, which nobody did;
  - copying the setup from "Read it first…" does not move the guide on, so the third step still offers Copy;
  - the place for the line sometimes does not get the keyboard back when the operator returns to the step while it slides in, so Command V does nothing there; the Paste button does;
  - with the help open in a narrow window two buttons are named "Close the explanation".
- **Why it waited.** Each has a way on beside it, and nothing is sent, made or lost.
- **Fix.** Tick only what was said to be done; let that copy count; give the place the keyboard when the slide ends; and name the two apart.

### B191. Keep it leads to the first step, not to where the removal began
- **What.** Whoever presses "Remove this install…" on the Google step and then "Keep it" lands on Welcome, not on Google.
- **Why it waited.** Nothing is lost: the install is listed there, and Go on leads back to it.
- **Fix.** `InstallFlow` remembers the screen a removal began on, and its way out returns there.

### B192. A failed Swift test run may not name the test that failed
- **What.** When `swift test` or `xcodebuild test` fails, `check.sh` prints the first 40 lines of its log that hold "error", "✘" or "failed", and then deletes the log.
  - The tests' own names hold "failed" often enough to fill those lines, and this toolchain marks a failure with another symbol.
  - On 2026-12-23 the test that failed was missing from what it printed.
- **Why it waited.** The check still fails as it should. The tests run again by hand, with the log kept, name it.
- **Fix.** Print the lines with "recorded an issue" or "error:" first, and the rest after them.

### B193. The Mac's screen tests take half of their time limit
- **What.** `FarSightUITests` hosts whole windows on one thread, so they run one after the other. With the install wizard's tests a run took 5 to 8 minutes on the dev Mac, and `check.sh` ends one after 15. On 2026-12-23, beside a virtual machine and another worktree's tests, one took 752 seconds, and on the iOS simulator `WallpaperLibraryTests.manyAtOnce`, which waits a minute at least for twenty wallpapers, gave up; run again, it passed.
- **Why it waited.** The limit is there against a hang, and nothing comes near it on a Mac that does little else. The wizard's own fixed waits were cut to a tenth the same day, and its suites from 230 seconds to 105, run by themselves.
- **Fix.** Let the other hosted tests too wait for what they look for, not for a fixed time (`LegendFilterTests.Host.settle` holds the thread for a tenth of a second each time), or run them in two processes.

### B194. The Mac app measures the whole wallpaper folder at every start
- **What.** Each image's thumbnail, clusters and palette are kept in memory only, so every start of the app measures every image in the operator's folder again. On 2026-12-23 a debug build spent about 7 minutes of processor time on it, over about 4 minutes, on up to four queues; after that the app was idle. A release build was not measured.
- **Why it waited.** It predates the install wizard. Nothing waits for it: FarCast's own wallpaper shows first, and the main thread stays free.
- **Fix.** Measure a release build first. Then keep the measurements on the Mac by path, size and modification date, in the app's own caches, or measure an image only when it is about to be shown.

### B195. A step gone back to while the name is checked is left again
- **What.** Whoever presses Next on the wizard's Name step and, while "Checking the name…" shows, goes back to Cloud, Place or Limit, is taken on to Keys when the check passes, if they changed nothing meanwhile.
  - `InstallJourneyTests.leftAlone` says they are left where they went; it changes the limit, and so misses this.
- **Why it waited.** It predates the Cloud step. The check is short, nothing is made or sent, and Back undoes it.
- **Fix.** `InstallJourney.turn` flies from the form to Keys only for whoever is on Name or asked for the keys. Add the case that changes nothing to the test.

### B196. Small text on a picked or lit card is under the contrast of the rest
- **What.** The second line of a card, in the wizard's secondary colour, measured about 3.7 to 1 against a card that is picked or lit, in the drawings of 2026-12-23, and 4.6 to 1 or more on one that is not. The Cloud step's cards no longer use that colour.
- **Why it waited.** The words can be read, and it is one colour in one place.
- **Fix.** Draw the second line of a picked or lit card in the text's own colour, a little faded, for all steps at once.

### B197. The command line's tests take half an hour or more
- **What.** `farsight/cli/internal/cli` runs its tests one after another, and under `-race` they took 1618 to 2932 seconds on the dev Mac on 2026-12-23, the longest beside other heavy work. Most of `./check.sh`'s time is spent there. The timeout was 30 minutes, was met once that day, and is 60 minutes since.
- **Why it waited.** They pass, and the longer limit still ends a hung test.
- **Fix.** Measure where the time goes first. Many fixtures make a new RSA key each, which a few keys made once for the whole run could replace; then see which tests can run side by side, or split the package.

## From the install wizard's W2 (build and review round 1, 2026-12-24)

[The wizard's design](design/install-wizard-design.md), §5 and §11. The numbers go on from B209, which another branch holds.

### B210. A cost limit no document can carry is taken
- **What.** Any finite amount above 0 is a limit. One under half a cent is written as 0 cents in the setup document, and one past the 64-bit range as a wrong number. The app reads neither, nor a limit above a billion dollars, and so shows no setup for that install. A pending entry an older farcast began, or one edited by hand, can also hold `inf` or a negative amount, which a resume does not judge again.
- **Why it waited.** It takes an absurd amount typed at a terminal. The app cannot send one, and a terminal can still go on or abandon.
- **Fix.** One rule for a limit, at least a cent and at most what the app draws, at the flag, the prompt, `--check` and wherever a kept limit is used again. Not in the entry's own reading: an abandon must still open it.

### B212. A listing that is refused has two kinds
- **What.** Where `pending/` or `instances/` cannot be listed, `install --check --project` says `record_unreadable` and `instances` says `internal`.
- **Why it waited.** Both refuse, in the same words.
- **Fix.** Give `instances`' two listing errors `record_unreadable`, with its comment, its test and the README's row.

### B213. No golden vector shows an abandon that could not remove everything
- **What.** An abandon's document is printed before anything is erased, so `abandoned` is true even where the keys or the entry stayed. Under `--events` the warning `files_left` names what stayed, and since 2026-12-30 the app reads it and says that not all of it is removed. A setup that is taken out only in part, `partial`, stands in no vector: the app's test makes one by editing `install_abandon.json`.
- **Why it waits.** The document and the decoder are each tested.
- **Fix.** A vector of a partial teardown, written by Go's own test.

### B215. The list of install's vectors is kept by hand
- **What.** `TestEveryVectorFileIsProduced` compares the directory with a list in the test, so a vector whose test row was deleted stays, and the app's decoder is held to a document nothing prints.
- **Why it waited.** Every vector in the list is written by a test today.
- **Fix.** Build the list from the tests' own tables, as `worldVectors` does.

## From the install wizard's W2b (build and review, 2026-12-24)

### B218. Nothing checks that a new project has a network
- **What.** The cluster is created on the network `default`. An organization's policy can keep a new project from getting one (`compute.skipDefaultNetworkCreation`), and the create would then fail after the cost question's yes.
- **Why it waited.** Whether a project the block makes has that network by the time of the create is not known before W8's walk. A project the operator names has the same gap. *(2026-12-27: still open. The terminal walk used an old project, which had the network.)*
- **Fix.** Measure it in W8. Then the block, which runs as the project's Owner, reads the network once the APIs are on and stops where there is none. Install's plan (W4) cannot read it: it reads as the reader, which holds no role that shows networks. Where the create itself fails for want of one, a kind of its own for the app.

### B219. A second device cannot say who made the project
- **What.** config refuses `project_origin` on a device add's entry, so a record made by a device add would not hold it, and `release` from that device would not say that the project stays.
- **Why it waited.** No command adds a device yet.
- **Fix.** With the device add: carry the mark in what the first device hands over, or have `release` say it does not know.

## From the install wizard's W3 (build and review, 2026-12-24)

### B221. Ctrl-C does not leave a prompt
- **What.** The router turns an interrupt into a cancelled context, and a prompt's read watches none, so Ctrl-C leaves the run waiting and Ctrl-D ends it. Since 2026-12-25 the prompts of `install` and of its `--abandon` do end on it. Those of every other command do not: `connect`, `redeploy`, `reader grant`, `kernel deploy`, `storage deploy`, `build`, `run`, `release` and the rest.
- **Why it waited.** It predates W3 and loses nothing: nothing is made before the answer.
- **Fix.** Give every prompter its run's context, as `install` does (`until`, `prompt.go`), and then make that the only way to make one. Try it at a real terminal, whose driver keeps what was typed for the next program: `install`'s was tried in tests alone.

### B222. At the prompt, the end of a line in five pieces or more can be taken for the project's number
- **What.** After four pieces the prompt refuses the line as still not whole, and reads the next line as a new answer. On the certificate route a last piece of digits alone is then a bare project number, taken and saved, and the verification runs against that number for up to 10 minutes and fails. About one such paste in fifty.
- **Why it waited.** It predates W3. Nothing is made, the refusal before it says what to do, and the line given again puts the right number in its place.
- **Fix.** After the bound, read what the paste still holds without asking, as far as this install's line goes, and only then ask again; or take no bare number until a line of another shape was read.

### B223. Words and test gaps of the line on stdin and `--verify-only`
- **What.** In words: a run of `--coordinates -` with neither `--yes` nor `--verify-only` is refused with "pass --yes" alone, though `--verify-only` or the line at a terminal is what keeps the cost question; and a verification that fails under `--verify-only` names `--coordinates <line>` as the way on, though `--verify-only` alone tries again. In tests, each for behaviour that is right today: the codes of a bare number under `--verify-only`; that a stopped hand-off and a verified fallback-3 entry read no stdin before the consent rule; the bound on the read itself, and the kind and exact words of a failed read; a fourth piece that breaks the line at the prompt; what a resume says on stderr while it verifies; `--verify-only` on the uploaded-key route; a broken line in the flag on fallback 3 before it is verified; the rounding of the settle times and their places in the human form.
- **Why it waited.** Wording and missing tests for right behaviour.
- **Fix.** The two texts, and a row for each.

## From the site's program, steps 1 and 2 (2026-12-24)

The program behind farcast.one and its discussion board, [`sdk/go/examples/site`](../sdk/go/examples/site/README.md), built offline. None of these could be settled offline, or belonged to the step.

### B250. The SDK cuts an application's own prefix out of the secrets' prefix
- **What.** `farcast.StoragePrefix()` reads `FARCAST_SECRETS_PREFIX` and takes its last segment off. The platform knows the prefix exactly and does not state it by itself.
- **Why it waited.** The two cannot differ today: `datasphere.AppSecretsPrefix` is the scope's prefix and the reserved segment. Stating the prefix needs a line in Planck's template, which another track was changing that night.
- **Fix.** Planck renders a variable of its own for the scope's prefix. The SDK reads that first and cuts only where it is missing. A test in the root module pins that the two agree.

### B251. The owner's helper needs Go on the operator's machine
- **What.** `sdk/go/examples/site/helper` is started with `go run`. A Mac that has only the `farcast` app cannot read what waits on its board.
- **Why it waited.** The design puts the same list into the map, once the map can open an application's page. Until then the helper is how a board is read, and the dev Mac has Go.
- **Fix.** The list in the map (the design's section 4). If the site opens before that, a built helper beside `farcast`.

### B252. The helper has never run against `farcast`
- **What.** Its three commands, `storage cp -r --skip-existing` in both directions and `storage rm`, were written from the command line's README and code, and tested with a stand-in. Not known: how farcast's questions read in the middle of the helper's own, and how long thousands of small objects take. Known by reading, and not tried: where no reader may read the bucket, farcast refuses a download without `--yes`, and the helper passes none, so every command of it stops at its first fetch until `farcast reader grant` was run. The helper reads back from storage what it sent and what it deleted, so one reading of what waits is some eight downloads, one upload and one delete, each a start of `farcast`.
- **Why it waited.** It needs an instance with storage.
- **Fix.** In the walk that has storage and the board: run each of the helper's commands once, write down what farcast asked, and mend the flow.

### B253. A form that is open across an update must be sent twice
- **What.** The number in a form is signed with a key that one copy of the program draws when it starts. After an update, or while two copies run, a form comes back to its writer with their text in it, to be sent again. If a new writer's form reaches the other copy a second time, that copy does not know it was taken.
- **Why it waited.** Nothing is lost, and a writer with a mark has one place a day whichever copy answers. An update is rare and short.
- **Fix.** Decide whether the copies share the key, as an object in storage that is written once, and what the form does then while storage is locked.

### B254. Every form lists the whole board
- **What.** A form makes the program list everything under `board/`, unless it can be refused before: a username and password that are nobody's, or somebody new from an address that sent too many. At 10,000 posts that is some 25,000 names [inf]. The public door's one form a second bounds how often. A form waits at most eight seconds for its turn and is turned away after that.
- **Why it waited.** A form must be decided by what storage says at that moment. How long such a listing takes was not measured on a FarCast.
- **Fix.** Measure it in the walk. If it is slow, list `board/waiting/` and the one writer's names, and take what is shown from memory while the last look is young.

### B255. Whether a browser saves a password from read-only fields is not known
- **What.** The page that shows a new writer their username and password has both fields read-only, so that nobody changes them before saving. The browser in the Claude app sent that form. Whether Safari on an iPhone, Safari and Chrome on a Mac, and Firefox offer to save from such fields was not tried.
- **Why it waited.** It needs real devices: the design's walk.
- **Fix.** Try each. Where one does not offer, drop `readonly`, and make sure that a changed field cannot lose the password: the page shows both as text too.

### B257. A name that only looks like the owner's passes
- **What.** The form refuses the owner's name, "FarCast", however it is spaced or written large and small. A name with a letter of another script that looks the same, such as a Cyrillic "а", passes. The mark beside it is not the owner's.
- **Why it waited.** The standard library cannot fold look-alikes, and the SDK's module takes no dependency. Every post is read before it is shown, so the owner sees such a name first.
- **Fix.** Show the owner's own posts differently from everybody's, with a word beside the name, or refuse a name that mixes scripts.

### B258. Two gaps of a few minutes around a post that goes
- **What.** The copy of the program that takes a post back stops showing it at once. Another copy, which runs for a moment at every update, goes on showing what it read until its next look, at most five minutes later. The same holds for a post that its owner removes with the helper. And the program runs a post out after 30 days unread: if its owner lets that very post through in those minutes, the helper finds it gone and leaves it out, and the writer is not told.
- **Why it waited.** The first is the price of looking at storage only when somebody visits, which the design chose for its cost, and two copies run only while one replaces the other. The second needs a post that is exactly 31 days old during a reading. Nothing becomes public by either.
- **Fix.** If the first matters: a look at `board/gone/` alone, every minute while somebody reads. For the second: the helper says which posts run out within a day, and shows them first.

### B259. The time a form takes can tell a blocked password from one that is nobody's
- **What.** A mark whose password is blocked costs the program two reads of storage, any other one. Both answers read the same, and somebody who measures many forms might still tell them apart [inf]. What they would learn is that a writer blocked a password.
- **Why it waited.** Nothing can be done with that knowledge, and the difference was not measured.
- **Fix.** Read the same number of notes in both cases.

## From W4 of the install wizard (its review, 2026-12-24)

### B224. Plans of a damaged pending install that `--confirm` cannot carry out, and words of its blocks
- **What.** In each of these `install --plan` prints a plan with no block, and `--confirm` of its digest then fails with nothing created: a stopped hand-off whose record and entry were edited apart; another program's file in `instances/$INSTANCE`; an `identity/` in both the entry and the instance; an entry whose `pending.yaml` is gone while its `identity/` stands beside a record. The error names `farcast install --name $INSTANCE` and `--plan`, which fail the same way, and `release` cannot finish such a hand-off either. A writer key file that is missing or widened while its certificates are whole is not seen either: there `--confirm` records the instance, cannot open the writer, and names `release`, which needs the same key; a widened file is mended with `chmod`, a missing one leaves the free setup in Google with no block to remove it. In words: a 429 or a 5xx of Google's token services is a block, `credential_refused`, where "try again" would be right; the blocks for an ended anchor and for a key that cannot be opened do not name `--abandon`; those of an install at `keys_made` and of one on fallback 3 name a command that then refuses and names the right one; the setup line names no `--name`, and an abandon's plan leaves to its result that an earlier block, a project the setup made or a downloaded key file may be there; a provider's FailedPrecondition or Unimplemented is told as a region it may not know; the plan's human cost line of an install says "1 replica(s) at 0m CPU and 0 MiB"; and an entry with no usable date is called pending since year 1.
- **Why it waited.** Each needs farcast's own files to have been changed or removed by hand, or is wording. Nothing is created, billed or deleted, and what a wrong hint names refuses too.
- **Fix.** Make `adoptionMatches`' and the adoption's own checks in the plan, as `install_state` blocks that name the path in the way; look at the writer's four files by stats in `anchorEnds`; give a token service's 429 and 5xx a kind of their own in `kube`; and the texts. Test rows with them, for what is right today: only the writer's anchor ended; the caller's own stop and the bound at once; a record that names another instance; keys and certificates that do not belong together.

### B225. A record that cannot be saved after the cluster was made says nothing of the cluster
- **What.** The error is the file's alone: it does not say that a cluster runs and bills, or name `release`. Since 2026-12-30 the record is saved to the disk before a cluster is asked for, so a disk that is full by then is met first.
- **Why it waited.** It is older than the wizard's W4, and needs a disk that fills up during the create.
- **Fix.** Wrap the save's error.

## From W5 of the install wizard (its review, 2026-12-24)

### B226. Under `--events`, texts that point at what was dropped, and loggers that pass it by
- **What.** (1) stdout can point at a text that stood on stderr and that `--events` drops: the error of a failed `build` or of a `run` whose manifest read failed says that the log's end "is printed above", and `storage deploy` without `--grant-bucket`, run as a command of its own, answers `bucket_grant` "printed" while the commands, with the ServiceAccount's uid, were printed nowhere; one warning `other` is all that is said. An install does not meet it: its deploy applies the grant, and a stop there names the command that prints the commands. (2) gRPC's own logger writes to the real stderr, past farcast's lines: its errors by default, and addresses where whoever starts farcast sets GRPC_GO_LOG_SEVERITY_LEVEL. Go's own logger is caught. (3) `reader grant`'s `probe.wait` counts one attempt over both of its reads, where an install counts each by itself, and the last `retry_in_s` of a wait can lie after its `until`, but not `storage.wait`'s.
- **Why it waited.** No command that has phases today is met by (1), and the app passes `--events` to no other yet; it must take a line that is no JSON as text in any case, which covers (2).
- **Fix.** Before the app passes the flag to `storage deploy` as a command of its own, the commands in its result; the log's end in the error envelope of `build` and `run`. Unset gRPC's two variables in `hardenEnvironment`, and point its logger at the log. The two counts.

## From W7 of the install wizard (its reviews, 2026-12-24 to 2026-12-25)

### B227. What `release`'s plan and result say in rare states
- **What.** (1) A keeper that this machine keeps, because the instance has a keyring and no bucket or its CA is gone, is listed under `elsewhere` too, as a device release cannot reach. (2) For a record that names no registry the plan's delete names the instance (`atlas`) where the repository deleted is `farcast-atlas`. (3) A record that another release removed just before this one's status write is refused as `not_found`, in words that say the cluster may still be billing and the instance is kept; nothing was deleted, and `plan_changed` would be right. (4) A finish's plan still says "once everything in the cloud is gone" and why the block is not shown before that. (5) A file of the instance that cannot be looked at refuses the plan, kind `internal`, naming the file and the cause. (6) The result's count is the writer's, taken after the answer and before the first delete *(since 2026-12-30)*. With `--delete-data` an object written after it is destroyed and not counted, unless the human was told that the bucket is empty or gone.
- **Why it waited.** Words and rare states. No delete is wrong in any of them, and with (6) the flag was given for whatever the bucket holds.
- **Fix.** Leave this machine's device out of `elsewhere` whenever the plan's `here` speaks of it, but not where the keeper is another instance's of the same name. The provider's own name of the repository in the fact. `changedAfterPlan` for a record that went away. The finish's own words. An item that cannot be looked at listed as there. The count from the drain itself.

## From W6 of the install wizard (2026-12-25)

### B228. Three commands treat an instance whose create did not finish as one that has a cluster
- **What.** On a record at `provisioning` or `error`, `connect --plan` prints a full plan though there may be no cluster, and `storage cp` and `secret set` create the instance's bucket, which only `release` then removes.
- **Why it waited.** It predates W6: a record could stand at those statuses before. Nothing is lost, `release` covers the bucket, and the app offers none of the three before the install is whole.
- **Fix.** Refuse the three on such a record, in words that name the resume and `release`, or block the plan.

### B229. What a create that did not finish still says wrongly, and one case no command gets past
- **What.** (1) In a region Google refuses, the plan's way out is `release`, whose own look-up of the cluster is refused the same way: it fails each time, prints no teardown block, and leaves the record at `deleting`, which no command then gets past. The setup's pool and accounts stay at Google. (2) On the route of a Google-made key, a cluster that failed is answered with "`--coordinates` finishes it", which it cannot. (3) Where the reader cannot be used, only `farcast install --name $INSTANCE` and `--plan` are named, not `--coordinates <line> --yes`, which needs the writer alone; and the plan's block then says to paste a setup block that `--setup-only` no longer shows. (4) `--abandon` on such a record names `release` alone, and not the way on, against the README.
- **Why it waited.** In (1) no cluster can be there and what stays costs nothing; what Google answers for such a region is not known before the walk, W8. The rest is words.
- **Fix.** (1) After the walk: `release` takes a look-up refused in that way as no cluster, where a create in that region was refused the same way. (2) to (4) the words, each with a row.

## From ADR 0026's P1 (build and review, 2026-12-24)

### B230. An instance can have a name that YAML reads as another value
- **What.** `install` accepts an instance named `on`, `off`, `yes`, `no`, `y`, `n`, `true`, `false` or `null`. planck writes the instance's name into its documents without quotes (`planck/translate/workload.go`), where Kubernetes expects text and would read such a word as a truth value or as nothing. By reading, every `run` there is refused at its first document. It was not tried against an API server.
- **Why it waited.** It predates P1 and lies outside it. P1 refuses these words as names of applications and of deployments. No data is lost, but the instance has to be released and installed again under another name.
- **Fix.** Refuse the same words in `instanceNameShape`, with their own sentence, and quote the name in planck's templates.

### B231. A manifest has no limit on its size or depth
- **What.** The parser reads a manifest of any size and any nesting. A file made for it, with a very deep nesting, could use up the stack and end `farcast` with a crash, which the parser cannot turn into an error [inf]. Nothing is written by then but the fetch Job.
- **Why it waited.** It predates P1. Whoever can write that file can already have its code built and run on the instance, and a crash there stops only the operator's own command.
- **Fix.** A limit on the bytes, checked before the parser, and one on the nesting, counted in the text.

## From ADR 0026's P2 (build and review, 2026-12-25)

### B232. After one look with a clock in a later month, the cost ledger counts nothing until that month begins
- **What.** `Reconciler.Roll` (`technocore/kernel/reconcile.go`) opens the ledger of the month its clock shows, and never goes back. One look with a clock that is ahead by weeks therefore begins a later month. With the right clock again, every amount lies before that ledger's period, so the total stands still, and no threshold fires until the month really begins. The spending of the running month is gone from the total too. Two reviewers of ADR 0026's P2 showed it with a program on the code before P2: a limit of $20, one such look, then ten days: total $3.08, where the right number was $61.54.
- **Why it waited.** It predates P2 and needs the clock of one of Google's machines to be wrong by days. P2's own budget for public traffic does not have the fault, and its report and `technocore/README.md` name this one.
- **Fix.** In `Roll`, when the stored period begins more than a day after now, open the period of now again, keep the ledger from before the jump until a second look confirms the jump, and report it once.

### B233. A cost limit with a part of a cent is rounded in some texts
- **What.** `install` accepts a limit such as 49.999. `kernel deploy` names it exactly, but for one line: its cost line, which compares the kernel's own cost with the limit, works in cents. `farcast costs` rounds it too. `kernel deploy --cost-limit` takes whole cents only.
- **Why it waited.** The guard compares the exact limit. Only the text is off, by less than a cent.
- **Fix.** `install` refuses a part of a cent, as `kernel deploy --cost-limit` does. The wizard's three amounts are whole already.

### B235. For a few minutes a corrected figure can count as none
- **What.** A machine whose clock is up to 15 minutes ahead corrects a figure that TechnoCore had not taken yet. The new entry replaces the old one in the document, and TechnoCore uses no entry before its time. Until then its own estimate counts for those days, which can be lower than both figures.
- **Why it waited.** It needs a clock that is wrong, a figure that was entered seconds before, and it ends by itself. The result names the time from which the figure counts.
- **Fix.** Take the time from the API server's answer in place of this machine's clock.

### B236. At a month's end a machine whose clock is a day ahead can drop another machine's last figure
- **What.** `kernel confirm` leaves a figure of an earlier period out of the document, because nothing counts it any more. It tells the period by its own clock. A machine whose clock is in the next month already drops the last figure of this one, when it writes before TechnoCore has taken that figure, and does not say so.
- **Why it waited.** The clock has to be a day or more ahead, and the write has to come within the minute after the figure was entered. What is lost is the last day's correction of a month that is over.
- **Fix.** Leave a figure of an earlier period out only when TechnoCore's checkpoint is of a later one, and name it otherwise.

### B237. Two deploys of the kernel within seconds can overwrite each other's limit
- **What.** `kernel deploy` compares the kernel's cost limit with its plan once more just before the apply. A deploy from another machine that lands between that read and the moment the apply reaches the kernel's Deployment is overwritten, and neither operator is told.
- **Why it waited.** Two people have to deploy the kernel of one instance within the same few seconds. The next `kernel deploy` finds a limit that differs from the record and asks.
- **Fix.** Have that last read take the Deployment's `resourceVersion` too, and send that one document at it: a deploy that landed meanwhile then refuses it.

### B238. Two wrong entries at once can stop `kernel confirm` on one machine for days
- **What.** This machine's record holds an entry that never reached the instance, and another machine's clock dated a figure for overlapping days far ahead. Until that time comes, every push from this machine is refused. The message says to wait until TechnoCore has taken that figure, and names neither the time nor the way out, which is to correct the figure on a machine whose record holds no overlapping days.
- **Why it waited.** It needs a run that ended between two of its own steps and a clock that is hours or days ahead, on overlapping days. Nothing is counted wrongly.
- **Fix.** Name the time and the way out in the message.

### B240. One bill for a few dear hours speaks for every day that has no bill yet
- **What.** The bills together correct TechnoCore's estimate, and a bill for two hours corrects it as well as a bill for two weeks. An instance is installed at 22:00, its first two hours are billed at twice what TechnoCore counted, and no other bill is entered. Then every later day is estimated at twice its cost. With a limit of $107 the applications stop on day 20, with $107 counted and about $54 really spent. No visitor is needed for it. A first bill that is too cheap, for example one that was read before it was complete, does the reverse: billed at 0.55 of the count and with no other bill, a month of $84 is counted as $46, and an overrun is not seen.
- **Why it waited.** It is as old as the correction ([ADR 0009](adr/0009-technocore-kernel-and-cost-metering.md)) and concerns every instance. The next bills put it right, though a bill for days with much traffic does so only in part. A change of that rule is the operator's decision.
- **Fix.** Let a bill correct the estimate only by the weight of its hours, for example towards TechnoCore's own count until the bills cover some whole days.

## From ADR 0026's P3 (build and reviews, 2026-12-25)

### B241. An emptied Secret reads as if everything in it had been revoked
- **What.** The certificate renewer keeps the certificates that a `rekey` still has to revoke in the application's Secret and nowhere else. If somebody empties or deletes that Secret by hand in the ten minutes before they are revoked, the status record goes from "1 to revoke" to "done". Nobody has revoked them, and they are good until they end.
- **Why it waited.** It needs somebody who changes the Secret by hand at that moment, and nothing of farcast does. The review showed it with a test of its own, and none is in the repository.
- **Fix.** An entry of the record goes to "done" only when the renewer has revoked what it counted before, or when that has ended. Until then it keeps the number and says until when.

### B242. In the last 90 days of an instance's own authority `redeploy` refuses, so FatLine gets no update
- **What.** Every `redeploy` makes the tunnel's two certificates new, for 90 days, and refuses when the instance's authority ends before that. The authority lasts two years and cannot be changed. So from about day 640 a security update of FatLine or Shrike reaches that instance by no command.
- **Why it waited.** The refusal is what the operator agreed to on 2026-12-25, and no instance is that old. The message names the only cure there is, `farcast release` and a new install. So do the warnings about the tunnel in that time, but they begin only 21 days before the last certificates end. The macOS app's sentence about an ended certificate always names `redeploy`, also in that time. `farcast`'s own words, one click behind it, name the right cure.
- **Fix.** A way to change the authority of a running instance, which the storage's, the applications' and the keeper devices' certificates also need. Or, as a smaller step, certificates that end with the authority, with a plain warning.
- **Wider since 2026-12-27.** `redeploy` refuses in the same place on a machine that does not have the authority's key. From step P3.10 on ([design](design/concourse-p310-design.md)) it is also the command that updates the public parts, and that replaces them when somebody took one over. So on such a machine, and in those 90 days, the parts that strangers reach get no update either. The refusal names the machine that installed the instance. The operator decided that day that this stays so (decision 3 there).

### B243. After a `rekey` of many sites, one that is already closed waits behind all that are still open
- **What.** The certificate renewer first serves the hostname whose old pair has waited longest. One whose pair was already taken away counts as new there, so it comes last. Tried with 26 to 61 hostnames, an authority that takes three minutes for each certificate, and DNS that was silent for one hostname for an hour: that one site was closed for 31 to 123 minutes and not for 4.
- **Why it waited.** It needs a `rekey` of dozens of sites, a slow authority and a fault at one hostname, all at once. farcast.one has one hostname.
- **Fix.** The status record keeps since when a hostname has waited until it has a new pair. Then the closed one comes before those that are still open.

### B244. An entrance that answers only sometimes makes TechnoCore write its checkpoint at every look
- **What.** TechnoCore writes its checkpoint at once when the revision that the running entrances work with changes, so that `publish rm` does not wait for the next write in five minutes. An entrance that fails to answer every second time changes that number each time. Then there are up to 120 writes of one ConfigMap in an hour and not about 20, each with an entry in Google's audit log.
- **Why it waited.** It costs no money and closes nothing. An entrance that somebody took over can cause the same writes in another way, and that was so before.
- **Fix.** Write at once only when the route record's own revision changes, and the first time that all entrances have reached it. Everything else waits for the next write.

### B245. With more than 128 applications in the renewer's record, a closed one can read as done
- **What.** The certificate renewer's status record has room for 128 applications. One that does not fit is missing there, and a missing one means that nothing is left to revoke. The renewer forgets it too, so its certificates stay good until they end. The log says once that there is no room.
- **Why it waited.** It needs more than 128 applications that were published, and most of them closed after a `rekey` while the authority refused every revocation.
- **Fix.** The renewer keeps the whole list in memory and cuts only what it writes. The record gets a field that says it was cut.

### B246. An instance installed with `--google-made-key` cannot publish without a reader
- **What.** `publish add`, `budget` and `rekey` read the cluster before the question, and only as the instance's reader. `install --google-made-key` makes none. So on such an instance they are refused until `reader init` and `reader grant` have run, which need an uploaded key. Where key upload is blocked, there is no way on ([the command's design](design/concourse-publish-design.md), *Who reads and who writes*).
- **Why it waited.** The certificate route, which `install` takes by default, has a reader. A question that says "the cluster was not read" is not enough for opening something to the internet.
- **Fix.** Either say it already at `install --google-made-key`, or give such an instance a reader on the certificate route.

### B247. After 64 hostnames the way out that `publish add` names is refused too
- **What.** The route record keeps every hostname that was ever open, because its DNS records may still lead to the instance. It holds 64, the open ones included. When it is full, `add` refuses and says that the old ones are forgotten once nothing is public and the instance gets another address. But the check for 64 comes first, so an `add` with another address is refused as well.
- **Why it waited.** It needs 64 different hostnames on one instance. farcast.one has one.
- **Fix.** Count the former hostnames only when the address stays. Or let `publish check` forget one whose DNS leads somewhere else.

### B248. On a Mac, `publish` may ask other DNS servers than the system does
- **What.** `add` and `check` ask the servers that `/etc/resolv.conf` names. With a VPN, or a DNS profile, macOS can use others for some names and not write them there. Then `check` can call a record missing that a browser on the same Mac finds. The help and the README say which servers are asked.
- **Why it waited.** The certificate renewer in the cluster asks servers of its own and decides alone when it orders, so nothing opens or closes because of it.
- **Fix.** On macOS read the resolvers from the system's configuration, without a new module.

### B249. When the certificate authority answers with an unexpected no, farcast forgets an account that may be open
- **What.** `publish rekey --account` closes the old account and then removes its key from this machine. A no ends that too, because an account that somebody closed already gets one. But an authority can also say no for another reason, for example because it has a new agreement. The command says then that the account may still be open and that farcast cannot close it any more.
- **Why it waited.** The new `CAA` records keep the old account out in any case. What Google answers for a closed account is not known yet, and a key that is kept for every no would be asked about for ever.
- **Fix.** After the probe at Google, remove the key only at the answer that means *closed*. Keep it at the others, and accept a new agreement before the account is closed.

### B300. `publish rm --everything` can put an account into the new route record that is closed already
- **What.** When somebody has damaged or deleted the route record, `rm --everything` writes a new one. It takes the account from the certificate renewer's status, and only without that from this machine's own note. After the last `rm` the renewer has stopped, so its status names the account from before a `rekey --account` that came later. The new record then names a closed account, and the next `add` asks for a machine that has its key.
- **Why it waited.** It needs a record that was deleted by hand, right after a `rekey --account` without a site. `rekey --account` gets out of it.
- **Fix.** Note the number of the record beside the account on this machine, and take whichever of the two is newer.

### B301. `add` on another machine does not see that a `rekey --account` is half done
- **What.** `add` of a further hostname is refused while a stopped `rekey --account` may have left the renewer without the new account. It sees that by the name of the key's file, so only on the machine that ran the rekey, and not when that file is damaged or gone. Elsewhere the hostname is opened. Its result says that visitors get no page before the certificate is there, and the renewer cannot order one.
- **Why it waited.** It needs a stopped command together with a second machine or a damaged file. `check` says what is missing, and `rekey --account` is the way out.
- **Fix.** Let `add` read the renewer's status too, and say beside the question when the renewer has no key for the record's account.

### B302. An `rm` that lets visitors in again can do that a moment after another `rm` closed the site
- **What.** When `rm` cannot write the route record and the site is still open in it, it opens the application's policy again. Another `rm` can close everything between that reading and that write. The application then keeps an open policy that nothing leads to, and no later `rm` looks for it.
- **Why it waited.** Nobody gets in: the policy admits only the visitors' entrance and only at the port of the app's door, and both are gone. It needs two commands in the same second and a failed write.
- **Fix.** Read the record once more after the policy was opened, and close it again when nothing leads there.

### B303. An account at the certificate authority whose address nobody learned stays open
- **What.** farcast saves an account's key before it asks the authority to open the account. When the answer is lost, the key has no address. The same command uses that key again and gets the address. But when the operator goes on with another authority, for example with the real one after a try on the test side, the key is not needed any more. farcast removes it then, says that it cannot close that account, and the account stays open there.
- **Why it waited.** It needs a lost answer and then another authority. The account has no order and can make no certificate that the new `CAA` records allow. Nobody has its key any more.
- **Fix.** Ask the authority which account the key has, with ACME's `onlyReturnExisting`, and close that one before the key goes.

### B304. After a reinstall the DNS records of a public site must be changed once more
- **What.** ADR 0026 (decision 9) says that `release` will ask whether to keep the key of the account at the certificate authority and the name of the reserved address. With both, the same instance could be installed again and its site opened without any change of DNS. `release` erases the key, as part of this machine's files, and does not ask.
- **Why it waited.** The two things need a place that outlives the instance's record, and `install` or `publish add` must find them there. And a key that is kept is one more secret on the machine. The operator decided on 2026-12-27 that this waits ([the design of P3.10](design/concourse-p310-design.md), decision 2).
- **Fix.** The question in `release`, a place for the two outside the instance's folder, and `publish add` that offers them for the same project.

### B305. `release` leaves the account at the certificate authority open
- **What.** `release` erases the account's keys from this machine, and the cluster's copy goes with the cluster. It does not ask the authority to close the account. Everywhere else no key goes away before the authority has answered.
- **Why it waited.** `release` must work without the authority, and ADR 0026 has farcast talk to it only in `publish`. Nobody holds the key afterwards, except somebody who stole it before. Against that `release` names the `TXT` and `CAA` records to remove.
- **Fix.** After the cloud's deletes, and before this machine's files go, close each account whose key is here, for half a minute at most, and say in the result what the authority answered.

### B306. `publish add` does not know yet that applications may call each other
- **What.** Two tasks from [the calls between applications](design/app-to-app-phase-a-design.md), due once its step A4 is on `main`. The question of `add` should name every application that the opened one calls, because a visitor reaches those through it. And `add` should refuse an application that others call: a published one is closed to everything but the visitors' entrance, so those calls would fail without a word.
- **Why it waited.** `farcast run` still refuses a manifest with such calls, so no application can call another one today.
- **Fix.** Read FatLine's policy, which shows who may be called, in the plan of `add`. Before `run` accepts calls (step A8 there).

### B307. A certificate that a rekey took away is not told from one that never was
- **What.** When a rekey brings no new certificate, the renewer takes the old one away after an hour, or up to three, and the hostname is closed. `publish check` shows that, and other commands warn while the last order failed. But when the renewer waits for a DNS record at that moment, its record says the same as at a hostname that was opened a minute ago: no certificate, and it waits for DNS. So no other command warns.
- **Why it waited.** `publish rekey` names every such hostname beside its question and in its result, and `publish check` names the DNS record. It needs a new field in the renewer's record.
- **Fix.** The renewer notes since when a hostname has had no certificate after it had one. Then that is a warning like an ended one.

### B308. `publish rekey` can call a renewer silent that has only begun
- **What.** The renewer's record outlives the last `publish rm`. In the first minute or two after a site was opened again, `publish rekey` still sees the old one, refuses, and says that the renewer has written nothing since then. `publish check` and the warnings look at when the renewer's Pod was made and do not say that.
- **Why it waited.** Somebody has to rekey in the minutes after an opening. The refusal harms nothing, and the same command works a little later.
- **Fix.** The plan of `rekey` takes the same look as `publish check`.

### B309. No warning when only TechnoCore's copy of the lease keys is gone
- **What.** Somebody deletes or damages TechnoCore's Secret with the keys for the visitors' entrance while it runs. TechnoCore goes on with the last ones that it read, so the site stays open, and it closes when TechnoCore starts again. `publish check` prints TechnoCore's own sentence about that as a note, and `costs` prints it too. But every line of the check is right, `well` is true, and no command gives it as a warning.
- **Why it waited.** No farcast command deletes that Secret or writes half of it, so it takes somebody's hand in the cluster. Nothing that is printed is false.
- **Fix.** The kernel sets a field of its own in what it says about the public side, and the look makes it the warning `redeploy_unfinished`. The text of the note is no good for that, because the kernel in the cluster can be another version.

## From the helper's folder (2026-12-25)

Found while the owner's helper was made to forget what the board forgets, in [`sdk/go/examples/site/helper`](../sdk/go/examples/site/README.md). None of these could be settled at night. The numbers were handed out that night, after B250 to B259 were used up.

### B271. What the board forgets is written twice
- **What.** The site's program deletes from storage in `tidy.go`. The helper deletes by the same rules from its folder, in `forget` and `fetchAnd` of `helper/desk.go`. Both take how long from `internal/boardfile/keep.go`, and each has its own tests. Nothing compares the two. A rule that is changed in one place and not in the other makes the folder keep what the board forgot, or forget early what it then fetches again.
- **Why it waited.** One works on what a listing says and the other on a folder of files, in two programs that cannot use each other's code. Bringing them together means rewriting the program's tidying.
- **Fix.** One function in `boardfile` that takes the names and the notes and returns what to forget, used by both. Or one table of cases that both tests run.

### B272. Every run of the helper fetches again what the writers of never-shown posts agreed to
- **What.** To hold an agreement only while storage has it, the helper deletes its copy and lets the fetch bring it back: once in a run for every post that was refused or taken back, however old, and at every fetch for a post that waits. Storage keeps the agreements of refused and taken-back posts for good, so their number only grows.
- **Why it waited.** Each is one small object, the board is new, and nothing was measured. `farcast` has not carried for the helper yet (B252).
- **Fix.** Measure first. Then ask `farcast storage ls` for the names instead, or keep a list in the folder of the agreements that storage was seen to keep after their post was gone.

## From W5b of the install wizard (its reviews, 2026-12-25)

### B281. Closing a tunnel closes only its idle connections
- **What.** `Close` on an open tunnel lets go of the connections that carry nothing. One that still carries a stream stays open until that stream ends or farcast does. Since W5b a request to the keyholder ends its stream with its context; any other stream that is left open holds its connection.
- **Where.** `Conn.Close` in `fatline/tunnel/tunnel.go`.
- **Why it waited.** farcast ends soon after it is done with a tunnel, and the streams it opens today end with their requests. The wait for DataSphere, which opens a tunnel for each try, is covered.
- **Fix.** End the open streams in `Close`, then close the connections, with a row for a stream left open.

### B282. The wait for DataSphere reads this machine's CA key on each try
- **What.** Each try opens the tunnel as every storage command does, which reads all six of the instance's certificate files, the CA's key among them. A dial uses three. The wait's own check, just before, reads those three alone.
- **Where.** `askStorage` in `storagewait.go`, by way of `keyholderClientOver` in `storagekeyholder.go` to `instanceTunnel` in `usagenet.go`, which calls `LoadInstanceMTLS`.
- **Why it waited.** Every storage command and `usage` do the same, and did before W5b. The key stays in farcast's memory, on the machine that holds it anyway.
- **Fix.** Dial from `LoadDialIdentity` in `instanceTunnel`, whose callers use nothing else of what it reads, with a row that opens a tunnel on a machine whose CA key is gone.

### B283. A plan of the whole can name flags that `install` does not have
- **What.** `install --plan` decides each part with the code of that part's own command, and four texts of that code name a flag of it: the note that an image the operator or a development farcast built is kept (`--embedded`, `--source`), the refusal where the operator's build is gone from the registry (the same two), and the refusal of a recorded kernel interval or cooldown that is not in whole seconds (`--interval`, `--adapt-cooldown`), and the line that says how to keep the limit of a kernel that has another one than the record (`--cost-limit`). `install` has none of the first four, and refuses its own `--cost-limit` beside `--plan` and `--confirm`. Since W5c `install`'s question at a terminal says the same four, and there it refuses `--cost-limit` too, since an install keeps the values it began with.
- **Where.** `keepingNote` and `operatorBuildGone` in `fatline.go`, `wholeSecondKnobs` in `kernel.go` and `keepLimit` in `kernellimit.go`, which `installwholeplan.go` reaches.
- **Why it waited.** It takes a record that already names such a build or such a knob, or a kernel with another limit, while a part is missing. A changed limit is stated in the plan before anybody says yes. The flags exist, on `connect`, `kernel deploy` and `storage deploy`.
- **Fix.** Say the command with its flag in these texts, as `farcast kernel deploy $INSTANCE --interval …`, where `install` prints them.

### B284. What the test rig of a whole FarCast does not notice
- **What.** The rig that runs an install from its plan to its result passes each of these: an object sent into a namespace that is not there; a record that names another node account or another project number, since it takes the values it expects from the record it checks; a certificate of the keyholder's that this machine's CA did not sign, and one of FatLine's where no test dials the tunnel; a cluster, a registry or a bucket asked for in another project than the instance's; and a second apply of an object that the cluster refused, which it counts as what the object now is. After a create that was cut short it holds no cluster, and where a test scripts a cluster that was there before, it reports that one as created.
- **Where.** `farsight/cli/internal/cli/wholerig_test.go`: `noteWrite`, `lacks`, the two `Register` calls of `newWholeRig`, and `rigCloud.CreateCluster`.
- **Why it waited.** Only tests, and no run that does one of these is known.
- **Fix.** Refuse an object whose namespace is not there; take the expected values from the pending entry the rig began with; verify both certificates against the CA; keep the project a provider was opened for, and compare it; note a write once the cluster took it; and keep a cluster that is still being made.

### B286. The table of `farcast instances` does not say that parts are missing
- **What.** Its columns come from what the record calls deployed, which is written before an apply. So after a stop at the keyholder's apply an instance looks as a whole one does, while `-o json` names the keyholder and the reader's read of the bucket in `missing`.
- **Where.** `humanInstances` in `instances.go`.
- **Why it waited.** The columns said the same before W5b, and the stop itself, `install --plan` and the JSON all name the parts.
- **Fix.** Under the table a line for each instance that runs and lacks parts: which, and `farcast install --name $INSTANCE --plan`, or the parts' own commands where that cannot plan them.

### B287. A stop at a cluster that does not answer says that the cluster is up
- **What.** Where the look that `install --confirm` begins with finds the control plane unreachable, the message ends "The cluster is up and bills", from the record. The next plan, where no reader is granted, reads no cluster, and does not say that the last look found none. So for a cluster that somebody deleted by hand each plan looks right, and each confirm stops at the same place.
- **Where.** `goOn` and `upAndBills` in `installwholerun.go`, and the notices of `installwholeplan.go`.
- **Why it waited.** Only words. The run looks before it writes, so nothing is sent or spent, and the message names `release`.
- **Fix.** Say there that the cluster did not answer and bills if it is still there. In the plan of an instance recorded `unreachable`, a notice that the run begins by asking it again.

### B288. A stopped install does not say which cost limit the kernel has
- **What.** `kernel deploy` that fails while it changes a cost limit says which limit the kernel has now. Inside `install --confirm`, whose plan can hold the same change, the stop at TechnoCore gives the cause alone. The next `install --plan` states the change again where the two still differ.
- **Where.** The failed apply and the save after it in `kernelDeployCommand.apply` (`kernel.go`), and `limitAfterFailure` and `limitUnrecorded` in `kernellimit.go`, whose sentences also name what to run.
- **Why it waited.** It takes a kernel in the cluster that has another limit than the record, on an instance whose record still lacks TechnoCore. Nothing is hidden: the plan said the change, and the next one says it.
- **Fix.** Split the two sentences into what is so and what to run, and put the first into the cause (`inBothWords`).

### B289. `install --yes` alone does not say what the instance of that name needs
- **What.** `farcast install --name $INSTANCE --yes`, with no line and no terminal, is refused in words that name the three steps of a script, whatever that instance is: `--setup-only`, `--verify-only`, and `--plan` with `--confirm`. Since W5c the last is said to make what an install already begun still lacks. On an instance whose cluster is up and that lacks other parts it is the only one of the three that works.
- **Where.** The refusal for want of a terminal in `install.go`, which is given before the record is looked at.
- **Why it waited.** Nothing is made or sent, and the second refusal is right.
- **Fix.** Look at the record first, and name `--plan` alone there.

### B290. A stop by the person can carry the kind of what it interrupted
- **What.** A run stopped with Ctrl-C while farcast fetches a token for the cluster ends with `cluster_unreachable`. One stopped just after the cluster was made warns `registry_not_created` and records the instance `unreachable`. The next `install --plan` goes on from both.
- **Where.** The token's mint in `kube`, whose error loses that the context ended, and `provision` in `install.go`. `TestStopWhereTheRunIsCut` holds the kinds as they are.
- **Why it waited.** The person knows that they stopped it, and nothing is lost.
- **Fix.** Keep the context's end in the mint's error, and give every run that was stopped one kind.

### B291. An instance can stay recorded as `unreachable` though it is whole
- **What.** `install --confirm` looks at a recorded instance's cluster first, and one failed look records `unreachable`, the person's own Ctrl-C during it too. The next look puts `running` back. But where `farcast connect`, `reader grant`, `kernel deploy` or `storage deploy` then makes the last missing part, nothing looks again: `install` refuses an instance that lacks nothing, and `instances` goes on saying `unreachable`.
- **Where.** `recordHealth` in `install.go`, `whatIsThere` in `installwholerun.go` and `wholeOf` in `installwholeplan.go`.
- **Why it waited.** It is what a list says and no more: every command goes on working, and only a mix of the two ways to finish an install leads there.
- **Fix.** Record nothing where the context has ended, and let a command that reached the cluster as the writer record `running`.

### B292. A stop at TechnoCore can say too much about the cost limit
- **What.** Where the kernel's limit is not what the plan said, the run stops with `plan_changed`, in the words of `kernel deploy`: "nothing was written to the cluster", though the same run may have applied FatLine and the reader's rights before, and "changed while this command ran", though a plan made before the reader was granted never looked at the kernel.
- **Where.** `msgLimitMoved`, `msgLimitRecordMoved` and the three `msgLimitUnsent` texts in `kernellimit.go`, as `kernel` in `installwholerun.go` meets them.
- **Why it waited.** The stop, its kind and what the message says is up and bills are right, and the next plan states the change. It takes a kernel that another machine deployed during the install.
- **Fix.** In the run of the whole, say that TechnoCore was not deployed, and that the plan could not look where it did not.

### B293. A cluster that answers with no endpoint sends install in a circle
- **What.** Where the provider says that the cluster runs and names no endpoint, `install --confirm` stops and names `install --plan`, which is then refused with `endpoint_refused`, in words that name `farcast install`. `release` works, and neither text names it.
- **Where.** `missingParts` in `installwhole.go`, which counts such a cluster as missing, and `wholeOf` in `installwholeplan.go`, which does not plan it.
- **Why it waited.** GKE gives the endpoint of every cluster that farcast makes. No walk has met this.
- **Fix.** Go on with it as with a create that did not finish, which asks for the cluster again and records the endpoint.

## From W5c of the install wizard (2026-12-25)

### B295. The opening's look at a replaced keyholder has never met a real cluster
- **What.** Where an install deploys a keyholder that its record already names, the cluster replaces the replicas one after another, and each new one comes up sealed. So the opening ends only once the cluster says that it has replaced them all. That look was tried against scripted answers alone. A replacement that never ends uses the whole 5 minutes, though every replica is open meanwhile, and the run then warns `storage_not_opened` and says `starting`.
- **Where.** `wholeRun.settled` in `storageopen.go` and `StatefulSetSettled` in `farsight/cli/internal/cluster/cluster.go`.
- **Why it waited.** A first install does not make this look. It takes a stop at DataSphere's apply and a run that goes on. The warning says why, and `storage unseal` opens what is left.
- **Fix.** Meet it at W13, by stopping a run at DataSphere's part. *(2026-12-27: W13's terminal walk was a first install and was not stopped, so it did not meet it.)* Then decide whether replicas that are all open deserve a warning of their own.

### B296. `release` deletes a cluster by its name alone
- **What.** `release` hands planck the cluster's name and region, and the GKE adapter's `DeleteCluster` deletes what stands there. Its look-up brings the account that the cluster's nodes run as, and nothing compares it with the instance's own. So a release of an instance beside another install's cluster of the same name, in the same project and region, deletes the other's, and its plan does not say so. The registry's delete checks a mark, but the mark is the instance's name, so another install's registry of the same name passes it. An install that stopped in its hand-off deletes nothing in the cloud since 2026-12-30. A record at `provisioning` with neither `cluster_asked` nor an entry beside it, as after a "no" to the cost question of such a hand-off on a Google-made key, may have asked for no cluster either, and is still released by name; `instances` says `cluster_asked: true` of it.
- **Where.** `DeleteCluster` in `planck/internal/providers/gke/gke.go`, and `destroy` in `cli/release.go`.
- **Why it waited.** It is older than W10, and takes two installs of one name in one project. Where farcast can tell that the cluster is another's (`cluster_foreign`), its words and the app's no longer send anybody there; B329 and B332 are where it cannot. But `farcast release <name>` typed by hand still does it, and so will a removal from an app started anew, which has not heard farcast say so yet, once the app runs one (W11).
- **Fix.** Hand the delete the expected node account, which the record has. Refuse a cluster that reports another one with `planck.ErrClusterForeign`, before anything is sent and before the wait for a delete that already runs. Look as the reader too, for the plan and before the question. A cluster that reports no account, as a broken one may, is deleted as now, and the words say that farcast cannot tell. `release` then needs a way to leave a foreign cluster and take the rest, and the registry the same thought. The look-up and the delete stay two calls, so a cluster replaced between them would still be deleted.

### B299. Smaller things around the question of the whole
- **What.** (1) The warning of a limit below the floor says that TechnoCore would reach it "before a single application ran". It compares what the month has cost so far, so it reaches such a limit some days before the month's end; the question of the whole says that rightly. (2) Where some applications have working keys and another ran before there was a keyholder, neither the question nor the plan says that the other needs `farcast run` once more. It takes a `storage deploy` that failed halfway, and a `run` after it. (3) On Windows what was typed before a question is not dropped.
- **Where.** `warnIfBelowFloor` in `floor.go` and the bullet on it in `farsight/cli/README.md`; `lastNotices` in `installwholeplan.go` and `askDoes` in `installask.go`; `prompt_other.go`.
- **Why it waited.** The first errs on the careful side and is older. The second is rare, and `storage deploy` says it in every case. Windows is parked.
- **Fix.** (1) The words of the question. (2) Say it wherever the cluster was up before. (3) `FlushConsoleInputBuffer`, which is vendored, when Windows is taken up.

### B298. A storage that took its keys as the time ran out is called sealed
- **What.** The opening sends the keys, and then asks each replica what it says. Where its 5 minutes end between the two, or the network fails for the rest of them, no replica answers that question, though each took the keys. The result then says `sealed`, and the warning that the storage is not open, while every replica is open.
- **Where.** `openOnce` in `storageopen.go`: it goes by the answers after the push alone, and leaves out `res.Loaded`, the replicas that took exactly these keys.
- **Why it waited.** The gap is milliseconds long, and a try that only met its own bound of one minute is followed by another. Nothing is lost and nothing is left open by mistake. `farcast storage unseal $INSTANCE`, which the warning names, works there and changes nothing.
- **Fix.** Count each replica in `res.Loaded` as open with the keys that were sent; an answer that follows takes its place. Where on a first deploy every replica took them and none could be asked again, the warning says that. One row in `TestStorageOpening`.

## From the fix of `clear-new` (2026-12-25)

`clear-new` left what a writer agreed to in storage for good in two cases (B270, fixed by the operator's decision of 2026-12-25). The fix has a price.

### B273. `clear-new` rests on the order of farcast's deletes, and asks once for every hundred posts
- **What.** To leave no agreement without its post, `clear-new` names every post and its agreement to `farcast storage rm`, where one `farcast storage rm -r` took the whole pile before. It rests on two things farcast does today: a keyed `rm` deletes its objects in the order they were given, and stops at the first delete that fails. Both were read in farcast's code. Its tests pin the stop, for `rm -r`. No test there makes a delete of a keyed `rm` fail, so none pins its order. And one command takes 200 objects, so 100 posts. That is as many as the program lets into the pile today. With a higher limit there, a pile of 3,000 posts would be 30 commands, each with farcast's own question and a look into the pile after it.
- **Why it waited.** The order is in farcast's code and in the comment of `rmExact`, in another track's files. How long farcast takes for 200 objects was not measured (B252): by its code it reads each of them in every key space before it asks.
- **Fix.** A test in farcast for the order of a keyed `rm` whose delete fails. Measure in the walk. Before the limit on the pile is raised: a larger number for one command, or a `farcast storage rm` that reads its names from a file.

## From the terminal walk of the whole install (2026-12-27)

[The runbook](runbooks/install-wizard-terminal-walk.md#results), walked at 01f7e2c. Its two findings, T1 and T2, were B310 and B311, and were fixed offline the same day.

### B312. `reader init`'s scripts do not wait for Cloud Shell's authorization
- **What.** Every block of `setupblock` waits since 2026-12-27 until Google lets Cloud Shell act for the human (T1). The two scripts of `farcast reader init`, the first setup and the new key, are not among them. In a window nobody has authorized the first reads both key-upload policies without an answer, silently, then stops at the account's create with gcloud's own message; the second tries its upload for about two minutes and stops the same way.
- **Where.** `readerInitTemplate` and `readerRotateTemplate` in `cli/readerinit.go`.
- **Why it waits.** They serve only the uploaded-key route, which no install takes by default and which has not been walked. Nothing is made, gcloud's message is on the screen, and a second paste works.
- **Fix.** The same first read and the same wait.

## From the review of `redeploy` for the public side (2026-12-30)

[Concourse's P3.10](design/concourse-p310-design.md), step c. Its three reviews found more than this. What could take a site down or say something untrue was fixed at once.

### B313. The old entrance goes back with its image, and with this farcast's template
- **What.** When the new visitors' entrance does not start, `redeploy` puts the old one back: its image and its number. Everything else in the Deployment comes from the farcast that runs the command. A later farcast that changes the template, a new flag for example, would give the old image a flag that it does not know.
- **Why it waits.** There is one template today, so nothing differs. Kubernetes finds the old copies again only when the template is the same letter for letter.
- **Fix.** Before the template changes for the first time: read the whole Deployment before the write, and put back that. Then the put-back needs no template.

### B314. A second try on the same day has only what is left of the ten minutes
- **What.** TechnoCore closes the site when a copy of the entrance has not answered for ten minutes in one day. A new entrance that does not start uses up to eight of them. The next try on the same day may close the site after two. `redeploy` says how many were counted when it puts the old one back, and not before its next question.
- **Fix.** The question names the minutes that are left, when they are fewer than the command waits.

### B315. A new entrance that fails where nobody could come in before stays
- **What.** When visitors could not come in before the command either, or TechnoCore lets the old entrance serve no more, there is no old entrance worth going back to. So a new one that does not start stays, does not answer, and TechnoCore closes the site after ten minutes.
- **Why it waits.** Nobody loses anything that worked, and the message says that visitors cannot come in and to run the same command again.
- **Fix.** Give it no copy until the next run, once a walk has shown how it looks.

## From the Mac app's core, the install wizard's W10 (2026-12-30)

[The design](design/install-wizard-design.md), §11. Built offline and not walked, and the app starts none of it before its live window (W11).

### B316. What does not take the lock of an instance
- **What.** `install`, its abandon and `release` hold a lock on the instance's name while they work, so a second one is refused (`run_in_progress`). (1) `connect`, `reader grant`, `kernel deploy`, `storage deploy`, the uploads and the other commands that write to an instance take none, and can run beside them. What keeps a bucket from being made beside a release is only that the record says `deleting` by then. (2) `install --verify-only`, and an `install` that waits for its line or its answer, look at the pending entry again just before they save it, and hold no lock. Between that look and the save another run can move or remove the entry.
- **Where.** `holdRun` in `cli/runlock.go` and who calls it; `stillPending` and its callers in `cli/install.go`.
- **Why it waits.** It was so before. Each of the others reads the record again before it writes, and the app runs none of them. In (2) the time is very short, and nothing is asked of Google in it that costs money.
- **Fix.** (1) The same lock, from the command's answer to its end, with a row for each in the lock's tests. (2) The lock around the look and the save alone.

### B317. A verification can run out of time while the Mac sleeps
- **What.** The app counts a run's time with a clock that goes on while the Mac sleeps. A read is not harmed. A verification may take minutes, and one that slept past its limit is stopped as soon as the Mac wakes.
- **Where.** `ProcessExecutor.swift`.
- **Why it waits.** Nothing is lost: `farcast` keeps the setup's line, and the same check runs again with no paste. The app starts no verification before W11.
- **Fix.** Keep the Mac awake while a run that is not a read is at work, as the design's §6 has it, or count only the time the Mac was awake.

### B318. No test that runs by itself starts a process through the app's executor
- **What.** The rules of stopping, the splitting of lines and the keeping of output are tested values in FarSightCore. `ProcessExecutor.swift`, which starts the process, fills its stdin and sends the signals, is in the app target and was tried by hand alone, a start that fails too.
- **Why it waits.** The app target has no tests of its own, and what the project may hold is a fixed list in `check.sh`.
- **Fix.** Move the file into a target that the package's tests can reach on macOS, or give the app target a test bundle, with a small program that prints, waits and ignores SIGTERM.

### B319. Nothing in the source gate holds the pasteboard and the browser to their one file each
- **What.** One file writes to the pasteboard (`Pasteboard.swift`, which keeps a copy on this device) and one opens an address (`SystemAddressOpener.swift`, one of three fixed ones). A second writer or opener would pass `./check.sh`.
- **Why it waits.** There is no second one, and a review would see it.
- **Fix.** Refuse `NSPasteboard`, `UIPasteboard` and `NSWorkspace` in every other Swift file, tests aside.

### B320. The only copy of a teardown can be lost
- **What.** `release` prints the text that takes the setup out of Google once, in its result, and then removes the record it was made from. Its plan names the text by its SHA-256 alone. An abandon that is done prints it no more either. So it is gone where (1) that answer never comes, since the app crashed or `farcast` was killed; (2) the app ends by the Dock's Quit, a logout or a forced quit before anybody copied it, since only the menu's Quit asks; (3) the operator leaves a page whose answer nobody could read with "Leave anyway". The app can then only say what to look for in Google.
- **Where.** `cli/release.go`, `cli/releaseplan.go` and `cli/installabandon.go`; `OnlyCopy.swift` and `ConnectedApp.swift`.
- **Why it waits.** What stays at Google costs nothing. (1) takes a run that is cut off at its very end. The app starts no removal before W11.
- **Fix.** Print the text in the release's plan too, or keep it on this machine until somebody has copied it. That is a new file that names accounts, so it is the operator's choice, and it would end all three. For (2) alone an app delegate would do, which needs an attribute that `check.sh`'s source gate refuses today.

### B321. `farcast` does not tell the app that the storage keys are not on this Mac
- **What.** (1) Where the storage is locked and its keys are on another machine, the way on is `farcast storage key import` and then `farcast storage unseal`. The wizard names `unseal` alone, and `unseal` refuses there. `install`'s plan says it in a sentence, and neither a fact nor `world` has a code for it. (2) Where `keys.yaml` is missing or cannot be read, the page for a copy of the keys is offered all the same, says that they are in a file on this Mac, and after the failure says to choose another place, which cannot help. The news stands only in `farcast`'s own words.
- **Why it waits.** It takes an instance whose keys are elsewhere or damaged, and `farcast` itself names what is wrong when it refuses.
- **Fix.** A kind of its own for a keyring that is not here or cannot be read, and a code in `world`'s alert or a fact in the plan. Then the app's words, "another place" only where the failure is about the place, and a course of the prototype.

### B322. The notices in a plan have no codes
- **What.** A plan's notices are `farcast`'s own sentences. Some name a flag or a command, which means nothing to somebody who uses the app alone, and the app shows them under "Every detail…" as they are. One it has to act on: where an instance has storage keys and its record names no bucket, `release` says in a notice which buckets to look for. The app tells that case from two facts and writes the pattern `farcast-<name>-*` itself. If `farcast` changes the pattern, the app is wrong and no test says so.
- **Where.** `PlanWords.swift`.
- **Why it waits.** What the operator must know before the yes is said in the app's own words, and both sides say the one pattern there is today.
- **Fix.** A code for each notice, as the warnings have one, with the pattern in the one about the bucket, and the app's words for each.

### B323. What a plan may say is held to Go's by hand
- **What.** The app refuses a plan with a word, a fact or a member that it does not know, on purpose: one yes covers everything a plan states. Its lists of them are written in Swift, and a Swift test writes Go's lists of words out again. One that Go gains closes the app's yes, and no check fails until a golden plan has it.
- **Where.** `WirePlanDocument.swift` (`WirePlanOdd.members`), `CLIPlanDocument.swift` and `CLIPlanDocumentTests.swift`.
- **Why it waits.** Every one that a golden plan uses is covered, and an unknown one refuses and is not passed over.
- **Fix.** Files written by Go's tests, as `kinds.json` is, with every word a plan can use and every member it can have, copied to the app's vectors.

### B324. The boxes for the passphrase take what cannot be typed later, and misjudge a line's end
- **What.** (1) A passphrase of 1024 bytes or more, or one with a carriage return inside, opens the copy of the storage keys from a file or a pipe, and cannot be typed into `farcast storage key import` at a terminal, which the page names as the way back. The page does not say so. (2) One pasted with the end of its line is called one that ends with a space, "and it counts", and one with an unusual character. Both are untrue: the end of a line is dropped.
- **Where.** `PassphraseEntry` in `KeyCopy.swift`.
- **Why it waits.** Nobody types 1024 bytes, and the copy is not lost. The page saves nothing before W11.
- **Fix.** Take the cautions from the passphrase after its line ends are dropped, as `Passphrase` drops them. A caution for one too long to type, or a limit of 1023 bytes. Refuse a carriage return inside.

### B325. A place for the copy is called free that `farcast` then refuses
- **What.** A folder that cannot be written or read, a name that is too long, and a link that leads nowhere all count as free. `farcast` refuses after the passphrase was typed twice, and it has to be typed again.
- **Where.** `KeyCopyPlace` in `KeyCopy.swift`, and `LocalFileProbe`, which follows links.
- **Why it waits.** Nothing false is said of the copy, and nothing is written.
- **Fix.** With W11's save panel: ask whether the folder can be written and whether the name fits, and take a link of any kind as taken. `farcast`'s own refusal stays the last word.

### B326. When the page for a copy of the keys is offered, and when it closes
- **What.** (1) If a press on the first screen is still being answered as the page is opened, that answer can move the screen and close the page, over what it has just said ("The copy is saved") or while somebody types. (2) The last page of an install offers a copy of an instance that is being released or has a pending entry beside it. The first screen does not.
- **Where.** `mayCopyKeys` and the reads that are made again in `InstallFlow.swift`; `KeyCopy.isOffered`.
- **Why it waits.** (1) is rare, since that read asks this machine alone. In (2) the copy is a true one of the keys still there.
- **Fix.** (1) Hold such a read back until the page is left. (2) One rule for both screens.

### B327. Nothing says that a copy of the storage keys is out of date
- **What.** A copy holds the keys there are that day. A new application's keys, made at its first `run`, and the new ones of `storage key rotate` are in no older copy. `run` says so on stderr, `rotate` does not, and the app's page says it once, for applications alone. The app cannot tell whether a copy is out of date.
- **Why it waits.** The live keyring has them all. Only a lost Mac with an old copy meets it.
- **Fix.** `rotate` says it too, and `instances` says when the keyring last changed, so that the first screen can offer another copy. A page that brings a copy back, in the place of a command for Terminal, belongs to 7.1.

### B328. Smaller things in the app's core
- **What.** (1) A `farcast` that crashes ends with exit 2, as a refused command line does. The app tells the two apart for runs that write, and not for a read, whose message then calls the crash a refused command. (2) After an abandon whose plan changed, the page can show the teardown from before beside a new plan that has none, and does not give `farcast`'s reason for that. (3) `SetupLines.SetupLine`, the value of a parsed setup line, has Swift's own description, with the line's IDs. Nothing keeps or prints one.
- **Why it waits.** (1) A read does nothing. (2) The older text is the useful thing, and the page says that it may not name everything. (3) Nothing holds the value.
- **Fix.** (1) A kind of its own for a crash. (2) Show the reason beside the older text. (3) The same description as `PastedLine`'s.

### B329. The record says that a cluster was asked for, and not whether it is this install's
- **What.** (1) An `install --yes` that asked for no cluster before and finds one under its name says `cluster_foreign`, but the record was marked `cluster_asked` before planck looked. So the next plan calls that cluster, where it failed, logs otherwise or reports no node account, `cluster_failed`, most likely this install's own, and names `release`, which deletes it. A wait that is cut or reaches its bound over such a cluster says "its cluster" too. (2) An instance whose own cluster read back with another node account is told by the run that made it that the cluster may be there and bill. Every later plan says `cluster_foreign` and to leave it, and the app offers no removal.
- **Where.** `provisionAsked` in `cli/install.go`, `cluster` in `cli/installplan.go`, and `waitReady` in the GKE adapter.
- **Why it waits.** (1) takes two installs of one name in one project, and the app always plans first, whose plan before such a run is right. (2) Nobody has seen GKE read an account back differently, and the words name the provider's console.
- **Fix.** Keep in the record that Google took this install's create, which planck's progress says (`CreateAsked`), and not only that one was asked for, and let the plan, the create and the app's list go by it. In (1) save the record without the mark again where the cluster was there before. The new mark must not outlive the cluster: where the own one was deleted by hand, one of the same name is another's.

### B330. A hand-off that came back with its keys is told to release, and `release` refuses it
- **What.** Where a power cut brings a pending entry back whole beside a record that says `cluster_asked`, the plan's block and the words after a "no" name `farcast release <name>`. `release` refuses such an entry while it holds the keys, with nothing deleted, and says how to go on by hand.
- **Where.** `mayHaveAsked` in `cli/installplan.go`, `handOffUnfinished` in `cli/release.go`.
- **Why it waits.** It needs that power cut and a cluster that cannot be used.
- **Fix.** Let the words ask what `release` asks (`releaseStepOf`), and where it refuses, give its own way on.

### B331. Words around an upload that meets a release
- **What.** (1) An upload whose bucket was made while the record was being marked says that it created the bucket, and then that farcast creates nothing for the instance. (2) A bucket that has only a name in the record, and is being made at that moment, is said to "no longer exist". (3) Three of `release`'s stops say that it deleted "its cluster and its image registry" on a record that names no registry. (4) An upload that meets the moment in which a release counts a bucket recorded late is told to finish the release, though the release may refuse, take its mark back, and the instance go on.
- **Where.** `ensureBucket` in `farsight/cli/internal/storage/storage.go`; `msgReleaseBucketAppeared`, `msgReleaseBucketFilled` and `msgReleaseNotRecounted` in `cli/release.go`.
- **Why it waits.** Words only: nothing is lost or left billing, and whoever follows (4) is asked again.
- **Fix.** (1) Words of its own after a create: the bucket was made, nothing was written into it, and the release deletes it. (2) "was not found" for a bucket that the record does not call created. (3) Name the registry only where there is one. (4) Say that the upload can be tried again if the release stops.

### B332. A create that finds its cluster's name taken in between names `release`
- **What.** Where planck's look finds no cluster and Google then answers the create with AlreadyExists, `install` says that "its cluster may be there all the same, and bill" and names `release`, which would delete a cluster that another run made in between.
- **Why it waits.** It is older than W10, and the answer is ambiguous: a create whose first answer was lost can get it for its own cluster. `release` asks for the typed name first.
- **Fix.** Say there that farcast cannot tell whose the cluster is, and to look at it in the provider's console before a release.

### B333. An instance that farcast no longer finds still reads as installed and billing
- **What.** Where farcast answers `not_found` and the look after it fails, the removal pages say that it found no such FarCast here and that what there is may still bill. Three other pages do not say so. (1) The ready page, after a look at the storage: "All of it is made", and that it bills. (2) The same page, after a copy of the storage keys that ended so: that answer is followed by no look at all, so "All of it is up" stays until something else is pressed. (3) The install's page, after a yes that ended so.
- **Where.** `doubtListing` and `asksForLook` in `InstallFlow.swift`, and the ready and install pages in `InstallJourney.swift` and `InstallJourneyHelp.swift`.
- **Why it waits.** It takes a removal in a terminal while the app stands on that page, and then a look that fails. The page errs toward "it bills", and nothing is deleted or left without a word.
- **Fix.** Take a `not_found` of a storage read, a copy or an install's confirm as doubt in what was listed, look after a copy that ends so, and say the removal pages' sentence where that look fails.

### B334. A refused copy of the storage keys always advises another place
- **What.** "No copy was made" ends with "Choose another place to try again", also where no place helps: another farcast is at work, the instance is not there, its record cannot be read, or farcast could not be started or is of another build.
- **Where.** `again` in `KeyCopyWords.swift`.
- **Why it waits.** Words only. farcast's own reason stands above them, and the keys are as safe as before.
- **Fix.** Keep "another place" for a failure of the file itself. For the kinds that `InstallWords.meaning` has words for, say those, and only that the passphrase is typed again.

### B335. A new plan with a partial teardown takes the place of the whole one
- **What.** An abandon that is cut off while it erases the keys can leave the pending entry without all of them. The next plan's teardown is then a partial one, which may leave the identity pool and some of its providers in Google. The app shows that text in the place of the whole one from before, does not say that a better one was there, and a quit does not ask about it. `farcast`'s own words in a terminal say the opposite: paste the block of the earlier abandon.
- **Where.** `receive` in `InstallFlow.swift`, for the plan and the result of an abandon, and `isTeardownLastCopy` in `OnlyCopy.swift`.
- **Why it waits.** What stays in Google is free, and the page names it. It takes a removal that is cut off while it erases.
- **Fix.** Take a new text over the one held only where it may not leave the pool (`mayLeaveThePool`). Otherwise keep and show the one held, and count it as the last copy. `teardown` then prefers it to a partial plan's.

### B336. "This may be the only copy left" stands where nothing is at stake
- **What.** (1) Where the first confirm of an abandon never began (`farcast` could not be started, is of another commit, or was refused beside another farcast), nothing is erased, and any plan prints the text again. The page still says that this may be the only copy, and a quit asks. (2) So they do over a new plan that has a text of its own and is blocked.
- **Where.** `isTeardownLastCopy` in `OnlyCopy.swift`, which goes by whether the plan can be agreed to.
- **Why it waits.** It is on the careful side, and ends with the next good plan.
- **Fix.** No last copy where the plan on screen, not agreed to yet, has a text of its own, blocked or not, nor where the run ended before anything of it began.

### B337. Three rare turns in which the app's words about another install's cluster are not right
- **What.** After farcast has answered `cluster_foreign` for a name, the app keeps that for as long as it runs (`anothers`), until farcast says otherwise. (1) The other cluster goes, the install is gone on with in a terminal, and its own create ends in an error state. farcast then blocks every plan as `cluster_failed`: most likely this install's own, but it cannot tell. The page shows that, and beside it still says for certain that the cluster is another install's, and to keep this one. No removal is offered here until the app is started anew. (2) Where a release's plan and the look after it both fail, the page says that "this removal may have deleted it already", though none was begun, and no longer says that leaving keeps the cluster. (3) On the install's page of one whose removal has begun, "going on would delete it" stands beside "Look again ... FarCast asks Google, and asks you before it goes on".
- **Where.** `noteAnothers` in `InstallFlow.swift`, `saysAnothers` and `mayHaveDeleted` in `InstallJourneyRemoval.swift`, `installHelp` in `InstallJourneyHelp.swift`, and `StartEntry.swift`.
- **Why it waits.** Words only, and on the careful side: nothing is deleted by them. (1) takes two installs of one name in one project and a create in a terminal that fails, all while the app runs, and farcast's own words on the same page name the way out.
- **Fix.** (1) Remember where the last word was `cluster_failed`, say "may be another install's" there, that farcast cannot tell now, and to look at it in the provider's console, on the install's page and on the start, and still offer no removal. (2) Say that a removal may have deleted it only where one was confirmed since the last listing, or the record is at `deleting`. (3) Leave the last sentence out once a removal has begun, and say that the start goes on with it. B296 makes most of this unnecessary. Whoever builds that one looks at `noteAnothers` too, since a listing that shows an instance whole takes its name out.

### B338. With the box ticked, the page still says to take the setup out now
- **What.** Where the only copy of a teardown stands on the page and the operator has said that it ran, the first line still says to take the setup out of Google now, and the pane still warns that this may be the only copy left.
- **Where.** `removalAbout` in `InstallJourneyRemoval.swift`, and the last copy's pane in `RemovalChoices.swift`.
- **Why it waits.** Words only: the hint, the quit and the button already go by the tick, and nobody is held up.
- **Fix.** Say what is left instead: the setup is out of Google, and this device still has to forget it. Keep the pane's button to read the text, without the warning.
