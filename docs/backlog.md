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

### B5. `release`'s confirmation: one reader case is untested
- **What.** On the certificate route, the confirmation says the reader's account, pool and providers stay in Google. No test covers a record whose reader block is not recorded; the existing rows all record one.
- **Why it waited.** The behaviour is right; the code is M3b.7's.
- **Fix.** A terminal row on a certificate-route record with no reader block that asserts the reader line before the retyped name is read.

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
