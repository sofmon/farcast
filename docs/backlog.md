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

### B2. `release`'s JSON result: three fields are untested
- **What.** Under `-o json`, which needs `--yes`, no test checks `keeper` (this machine's wipe), `keepers_elsewhere` (devices that still hold the instance's bundle) or `registry`.
- **Why it waited.** The behaviour is right; the fields predate M3b.10.
- **Fix.** An `-o json --yes` row on a release with keepers on two other devices and a recorded registry that decodes all three and compares them exactly.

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

### B16. `release` can drain objects written after its gate counted the bucket
- **What.** Without `--delete-data`, release counts the bucket before its question and stops if it holds objects. It does not count again before deleting the bucket, which empties it first. Objects that applications write while the operator answers or while the cluster is being deleted are destroyed.
- **Why it waited.** It predates M3b.10, which changed only which credential the gate and the delete use. The window is narrow: the bucket must be empty at the gate and written to during a teardown the operator has just confirmed.
- **Fix.** Without `--delete-data`, count the bucket again as the writer just before deleting it; if it holds objects, stop with the gate's words, keep the record and say what is already gone. A row whose fake bucket gains an object between the gate and the delete.

### B17. A second `storage deploy` after a failed first one does not create the bucket
- **What.** `storage deploy` decides whether to create storage by whether the record names a bucket. After a first deploy whose bucket creation failed, the record names the bucket as an intent, so a second deploy creates nothing; the next storage write does. Reported by fix round 10's builder and not yet checked by a reviewer.
- **Why it waited.** It predates M3b.10 and loses nothing.
- **Fix.** Check it first; if it holds, decide by whether the bucket is recorded as created, with a row.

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

### B23. `storage deploy --grant-bucket` with no project number recorded asks, opens the writer, then refuses
- **What.** On the records `install` writes (no reader route, and no project number until M3b.14), `--grant-bucket` in a terminal asks the cost question and opens the writer, and only then is refused because the record holds no project number. The refusal depends on the record alone, so it could come before the question. Before M3b.11 the same run worked, because the writer read the number from Google.
- **Why it waited.** Nothing is written, and the writer opens only after a yes. M3b.14 ends it when `install` records the number.
- **Fix.** In a terminal run with `--grant-bucket`, check the recorded number right after the record loads, before any question or writer open; keep the plan's block for `--plan` and `--confirm`. A summary-path row: refused before the question, with no writer opened.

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

### B28. After the retype, two of `release`'s storage refusals do not say the cluster is still billing
- **What.** On a terminal `release` whose bucket the reader did not count, the writer counts it after the retype. If the writer cannot open the bucket or count it, the refusal says to re-run, but not that nothing was deleted or that the cluster may still be running and billing, as `release`'s other refusals do. Before M3b.11 these refusals came before the question in a terminal.
- **Why it waited.** Nothing is deleted, and the exit is non-zero. Wording on the cost pillar.
- **Fix.** Wrap both refusals in the "stopped before anything was deleted … may still be running and billing" text, and add a row for a failed count.

### B29. `reader grant` grants on the record's repository field without checking it is the instance's
- **What.** `reader grant`'s plan, its question and the record name the registry by its prefix, but the grant and the probe go to the repository the record's repository and location fields name, and nothing checks that the two agree or that the repository belongs to the instance. A hand-edited record whose repository field names another instance's repository in the same project would grant this instance's reader read access to that repository. `release` deletes the repository by the same field, and its ownership check takes the instance from that same name, so it would not catch such an edit either.
- **Why it waited.** It needs a hand edit of the operator's own config directory, which already holds the instance's keys. An untouched record always writes the prefix and the repository together. `release`'s use of the field predates M3b.11.
- **Fix.** Check that the repository field names the instance's own repository (derived from the instance's name) before granting, probing or deleting, and refuse otherwise; bind the repository itself into `reader grant`'s plan. Rows for a record whose fields disagree.

### B30. `reader grant` cannot succeed while the record names a bucket not yet created
- **What.** A first storage write records the bucket's name before it creates the bucket. If that creation fails, the record names a bucket that does not exist. `reader grant` then fails on that bucket every time with "run 'farcast reader grant X' again", and the pure reads keep sending the operator to `reader grant`, until a storage write creates the bucket.
- **Why it waited.** Nothing is lost or sent unasked, the error says the bucket does not exist, and the storage write the operator re-runs anyway ends it.
- **Fix.** Leave a bucket recorded but not created out of `reader grant`'s resources and out of the reads' "not yet granted" state, and say that the bucket is created by the next storage write. A row for a recorded bucket with no creation time.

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

### B37. `install`'s registry calls pass a token endpoint's answer through unwithheld
- **What.** With a key, which farcast hands planck only in `install`, the registry's client mints its tokens through Google's auth library. A refused mint comes back with the token endpoint's whole answer in its text, and planck returns it as it is, so it reaches `install`'s registry warning without the account withholding M3b.12 added to Google's other messages.
- **Why it waited.** No known answer of Google's token endpoint names the account, and only `install` reaches it, until M3b.14 replaces its key.
- **Fix.** Classify a refused mint as kube's token errors do: keep the status and the OAuth error code, drop the body. A gke row with a loopback token endpoint whose answer names an account.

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

### B42. The reader tests no longer check that only `world` reaches IAM's API
- **What.** M3b.12 let a test helper accept any request to the fake IAM API that carries the reader's token, for every caller, because `world`'s identity section now makes one. The plans and `ps`, `logs`, `costs` and `usage` lost the check that they send nothing there.
- **Why it waited.** Nothing else builds an IAM API client today; the check is a guard against a later change.
- **Fix.** Give the helper an expected count of IAM API requests: one for `world`, none for the others.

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

### B50. `release` kinds a missing or unreadable record `internal`
- **What.** `release` of a name with no instance directory says "no such instance", since M3b.13 with a pending entry's clause, and of a record that does not parse "load instance …"; neither wraps a kind, so both are `internal`. `world` and the read commands say the same of a missing record as `not_found`, and of an unreadable one as `record_unreadable` (`cli/world.go`, `loadRecord`). Only a missing `metadata.yaml` in an instance's directory is `not_found` in `release`.
- **Why it waited.** It predates M3b.13 and lies outside it; the words are right, and the exit code is the same.
- **Fix.** Kind them as `loadRecord` does, in `release` and in the other commands that say "no such instance" (`connect`, `redeploy`, `git-credential`, `storage`), with rows through the router under `-o json`.

### B51. `release`'s status write drops its error
- **What.** Before its first cloud delete, `release` saves the record at `deleting` and ignores the save's error (`cli/release.go`, `_ = env.ConfigDir.SaveInstanceMetadata`). A record that could not be written stays at its earlier status while its cluster is deleted, so `world` does not show the release as unfinished if it then stops. The `cloud_deleted` mark M3b.13 saves after the cloud deletes is checked; this save is not.
- **Why it waited.** It predates M3b.13. A failed save there loses nothing: the deletes go on, and a rerun of `release` converges.
- **Fix.** Refuse before the first delete when the save fails, in `msgReleaseNothingDeleted`'s words, with a row that makes the instance's directory read-only before the run.

### B52. A marked record `release` cannot print a block from is told its cluster was not deleted
- **What.** On a record an earlier release marked `cloud_deleted`, `release` still renders the teardown block before its question. If a hand edit since made the record one the block cannot be rendered from, the refusal (`msgTeardownRefused`) says the cluster "was not deleted and may still be running and billing", though the earlier run deleted it.
- **Why it waited.** Wording, reached only by a hand edit of a marked record; the refusal itself is right, since the record holds the only copy of the IDs the block deletes.
- **Fix.** A form of the text for a marked record that says an earlier run deleted the cloud resources, with a row on a marked record whose project is out of shape.

## From ADR 0024's M3b.13 (review round 1, 2026-12-18)

### B53. `release`'s finish names this machine's wiped keeper as still holding the bundle
- **What.** A finish, a rerun on a record an earlier release marked `cloud_deleted`, lists every device in the record's keepers under "elsewhere", this machine's own included, though the earlier run wiped its bundle (`keepersElsewhere(meta.Keepers, nil)`, `cli/release.go`). That run's keeper line ("wiped", "NOT wiped", "kept") is never printed, because its result was not written.
- **Why it waited.** Wording in a rare result, reached only by a failure on this machine after the keeper's wipe. Following it loses nothing: `keeper uninstall` wipes again, idempotently, and keeps the ledger.
- **Fix.** In the finish, read this machine's keeper store locally (`keeper.OpenStore`, then `Config`: no key, no cloud call), leave its device out of "elsewhere" when `WipedAt` is set, and report the wipe as the full path does; a row with this machine as a keeper and a local failure after the wipe, in human and JSON.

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

### B62. A second save after a merged one merges against no base
- **What.** `SaveInstanceMetadata` keeps no merge base after a save that merged: the merged copy carries no `loadedRaw`, and only `LoadInstanceMetadata` sets it. A command's later save that meets a changed record then reports every field it holds that another writer moved as a conflict. `release`'s `cloud_deleted` save, new in M3b.13 and made after its status write, meets this when two other record writes land during one release (a scheduled `kernel confirm --yes` or `kernel meter`, which do not check the status): the mark is not saved, and `release` says the file system refused it.
- **Why it waited.** Nothing is lost or stranded: every cloud delete has returned, the keys stay whole, the record stays at `deleting` unmarked, and a rerun repeats the deletes, which find nothing, then marks and finishes, as the refusal says. The merge-base gap predates the step and lives in `config`; the cause words are wording.
- **Fix.** After a successful write, set `loadedRaw` to the bytes written, beside `loaded` and `loadedSum`; give `localWords` a case for `config.ErrMetadataConflict` in fixed words ("another farcast command changed the record at the same time"); a `config` row with two saves, each after a foreign write, expecting a clean merge, and a `release` row with one foreign write during its question and one during the cluster delete, expecting the mark saved and the finish done.

## From FarSight's cards as app panels (build and review, 2026-12-18)

### B63. A card framed at one to one shows empty page under its foot
- **What.** A card is 112 units of title bar, the 32 points a bar takes where a panel turns full, over its page's height rounded up to 20. The bar is 32 points at every zoom, so at scale 1 it takes 32 of its 112 units, and a card framed at one to one shows about 80 to 100 points of empty page under its state line (seen in a 1440 × 900 Mac window).
- **Why it waited.** Cosmetic: it follows the approved geometry, and nothing is cut.
- **Fix.** Decide with the operator. One way: end the page at its last note and draw the state line (B65) at the card's foot, so the space reads as a short page's margin; another: reserve less for the bar and let the page's bottom padding take the overrun where a card turns full, checking that no line is cut at 280 and 320 points.

### B64. At glance level the title row's own ground covers TechnoCore's top edge
- **What.** From about 0.107 to 0.15 the sheet's title row is taller than its 140-unit band, and below the band it draws on its own panel ground, over the top padding of TechnoCore's glance: a dark strip across the card's top edge (seen in a 1440 × 900 Mac window at the whole world).
- **Why it waited.** Cosmetic: the card's name and lines stay whole.
- **Fix.** At glance level, size the title row's words to the band, as marker level already keeps the row to the band; drop its own ground, and check the title row's contrast on the glass (B67).

### B65. A card's page repeats its title bar's state
- **What.** The page ends in a state and version line, so a running card says "running" in its title bar and again at its foot.
- **Why it waited.** Wording.
- **Fix.** Keep the version alone at the foot, or drop the line where the title bar shows the state whole; decide with B63.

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
- **Fix.** A row at 280 points with a short pill and a long state word, asserting the name and the state whole while the role, then the pill, yield.

## From FarCast's menu at its depth (2026-12-18)

### B69. Whether an app under the sheet is live is read from the sheet's world frame
- **What.** `WorldModel.liveApps` leaves out an app wholly under the open sheet's world frame. The sheet is drawn hung from its button, down and across, and at its depth: up to 48 points, the hang (about 100 up at one to one on a Mac) and the hang across (160 × scale − 40 points right, closer than a quarter scale: 120 at one to one, 280 at the closest zoom) from that frame, so an app the drawn sheet no longer covers can be left out, and one it now covers counted.
- **Why it waited.** No web tile runs yet: the live budget decides nothing that is drawn.
- **Fix.** Before tiles run, read the cover on screen from the drawn ground at the camera (`WorldModel.farcastGround`), or leave out only what the world frame shrunk by the reach and the hang, both ways, still covers.

### B70. The sheet's camera chooses its scale from the world's rects
- **What.** `sheetView` fits the header band and the sheet's world frame, then centres the header row and the sheet as drawn. Hung, they are shorter than that by twice the hang and 8 points (the band above the button's top, and the hang), so where the sheet does not fit at the scale its cards turn full, as in the smallest Mac window, it zooms out a little more than it needs. The hang across moves the sheet but not its width, so it changes nothing here.
- **Why it waited.** Cosmetic: what is drawn is centred in the free area, but where the header row's rule lowers it to keep the row clear of the top HUD, its foot then running as far down as it must (`FarCastDepthTests`, `HUDClearanceTests`).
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
- **What.** `WorldModel.noteCurrentInstance` counts the camera as over the open sheet where its centre is in the sheet's world frame. Zoomed in the sheet is drawn hung, up to the hang and its depth above that frame, so in the strip between the drawn foot and the world foot the camera counts as over the sheet's instance (F, the HUD's instance button and the app strip act on it) though the map there may be the next instance's. Closer than a quarter scale it is also drawn right of that frame by the hang across, up to 160 × scale − 40 points (120 at one to one), and its depth: where it hangs over the next instance, a camera under the drawn sheet's right side, past the world frame, counts as over the next instance.
- **Why it waited.** Only where a sheet hangs over another instance, which the fixture does not have; like B69, a world-rect read that predates the step.
- **Fix.** Decide it from the drawn sheet at the camera: the world frame moved by `farcastShift(at: camera)`'s offset, across and down, in world units, or `farcastGround`'s path at the free area's centre.

### B74. No test zooms over the sheet to the zoom-out limit
- **What.** A pinch, a wheel's zoom or a zoom step over the drawn sheet (`WorldModel.zoomed(_:by:keeping:sheet:)`) clamps the scale to the zoom-out limit before it keeps the sheet's point under the pointer. No test reaches the limit there: a mutant without the clamp passes, though it leaves the point about 106 points off the pointer (the review's probe).
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** In `FarCastDepthTests.zoomAboutTheSheet`, pinch and wheel out past the limit over the drawn sheet, away from the free area's centre; expect the camera at `reach.minScale` and the sheet's point within 0.5 of the pointer.

### B75. A card's camera fits it in a free area whose top lies above the HUD's foot
- **What.** The free area starts 84 points down on the Mac (`WorldModel.regularInsets`) and 64 on the iPhone (`compactInsets`), but the top HUD's foot (`WorldModel.topHUDFoot`) lies lower. On the Mac, in a test window like the app's, the alerts' row ends 111 points down and the illustrative label 133; the Connected view's Refresh ends about 138. On the iPhone 17 Pro, upright, the HUD stands below the Dynamic Island's 62-point safe area, and its alerts' row ends about 171 points down (the hand check's screenshot, and its simulator offscreen with that safe area, `HUDClearanceTests`). A card's camera fits a whole card, or its head 12 points under the free area's top, in that free area. So where the header row's rule keeps the card's camera (its row far above the screen, or a screen too short to lower or raise it), the card's top can stand behind the alerts' row. A review's probe found DataSphere's card's top 96 points down in a 1440 × 600 Mac window, against the alerts' foot of 111, so up to 15 points of its 32-point title bar behind the pills, and about 100 down in the smallest window, against 110.5. An app's, a group's and the world's cameras fit in the same free area. The sheet's camera does not leave its own header row there: since 2026-12-19 it lowers the row 12 points below the HUD's foot, wherever the sheet's foot then runs.
- **Why it waited.** It is what the approved rule says for a card: where the card and its row do not fit together, frame the card as before. The insets predate the step.
- **Fix.** Take the free area's top from the safe area and the HUD's foot (`WorldModel.topHUDFoot`), not a constant, so every camera, a card's whole and head fits among them, fits below the HUD on every platform.

### B76. In the smallest Mac window a sliver of TechnoCore's header row shows at the top
- **What.** In the smallest Mac window (667 × 460), the HUD laid out, TechnoCore's framed card keeps a camera that leaves the foot of its instance's header row, 4 to 10 points of it, at the window's top edge, in the hidden title bar's strip. Step 1 of the header row's rule (`WorldModel.clearOfTheHUD`) counts a row as clear only when it is wholly off the top, and raising it those few points would put the card's top 6 to 10 points above the HUD's foot and 12. A review's probe found the row at −32 to 10 points down (atlas) and −37.6 to 4.4 (borealis). `FarCastDepthTests.framedCards` checks that window with no HUD laid out, where the same card is raised off the top.
- **Why it waited.** Cosmetic, and what the approved rule says.
- **Fix.** In step 1, count a row whose foot shows by less than a few points as off the top, or allow a raise that moves the card's top by no more than the row's visible sliver; add the smallest window with the HUD laid out to `HUDClearanceTests`.

### B77. No test shows the illustrative label leaves taps and drags to the map
- **What.** The illustrative label takes no pointer (`IllustrativeLabel`, `allowsHitTesting(false)`), so taps and drags over it are the map's. `HUDClearanceTests.illustrativeLabel` checks only that a scroll over it reaches the map, which goes through the model's region check and not through hit testing, and no click or hit test draws the screen with the label. A review's mutant without `allowsHitTesting(false)` passed every test.
- **Why it waited.** A missing test for behaviour that is already right.
- **Fix.** On the Mac, in a test host of `WorldScreen(model:library:marked: true)`, click and drag at the label's centre and expect the map to take them (a pan moves the camera), and an accessibility hit test there not to find the label.

### B78. The FarCast button stops short of World and Jump that stand far above it
- **What.** The header row stops 8 points short of a HUD piece on the right whose height overlaps the row (`TerritoryLabel.visible`), and the row it checks is the header band's whole height, not the button's. Closer in the band is hundreds of points tall, so World and Jump hold the button back even where they stand far above it. Framing TechnoCore's card at 1440 × 900 puts the button at 145 to 187 points down, World and Jump at 48 to 72, and the button still stops at 1261.5, so the sheet's right edge, hung across to the band's end, stands 78.5 points past the button's trailing end. On the iPhone 17 Pro, zoomed in, the button stops in mid-screen under the HUD's buttons. The tail still meets the button's foot in both, as `FarCastDepthTests.heldAtTheHUD` checks. Unchanged since 639292d; the header row's rule brings the row onto the screen where it shows.
- **Why it waited.** Cosmetic, and older than the change that shows it.
- **Fix.** Check the HUD pieces against the button's own height in the row (the row's rule centres it: `FarCastSheet.Shift.buttonFoot` and `FarCastButton.height`), not the band's, and add a case with World and Jump above the button to `HUDClearanceTests`.
