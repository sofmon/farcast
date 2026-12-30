# ADR 0026: the free test of Google's certificate authority

[ADR 0026](../adr/0026-publishing-an-application.md) decisions 7 and 8 rest on what Google's documentation says about a standing DNS record: the operator sets it once, and the certificate renewer can then get a certificate for the site again and again, with nothing on the site that answers a question. **FarCast has never tried it.** This test tries it, with the renewer's own code, at the test side of Google's public certificate authority. It needs no FarCast instance and no cluster.

**Status: written 2026-12-30, not run.** The programs were tried against the authority that FarCast's tests pretend, and with about twenty faults in it. The run needs the operator's yes to the list in [G0](#g0-what-the-operator-says-yes-to), in the session that runs it.

**It costs nothing.** Google makes no charge for these certificates, and nothing here rents a machine, an address or storage. The page about the one-time secret names no price and no need for a billing account. If Google asks for one, the run stops.

**It takes** about two hours, most of it waiting for DNS.

## What it decides

| | Question | If the answer is no |
|---|---|---|
| 1 | May a service account ask for the one-time secret that opens an account? No page of Google's shows one that does | `farcast publish add` cannot ask for it. A project Owner would have to make the secret and carry it over, and ADR 0026's *Choices*, 4, is opened again |
| 2 | Can farcast read Google's answer? The documentation does not say how the key is wrapped | the reader is repaired |
| 3 | Does the test side offer the standing record? | this test and the walks cannot use the test side. The real side is looked at next, with a yes of its own. Only a "no" there opens decision 8 again |
| | And under the name that FarCast writes into the records? | the name in `concourse/authority` is repaired, and the test runs again |
| 4 | Does Google refuse an order when the `CAA` record names another account? | the `CAA` record does not stop an entrance that was taken over from getting a certificate of its own, and the ADR must say so |
| 5 | Do the two records that farcast prints give a certificate that the renewer and the app's door take? And a second one, as at a renewal? | the renewer is repaired |
| 6 | May the new account take back a certificate of the old one, once it has shown that the name is its own? `publish rekey --account` counts on it | the command says that the old certificates stay good until they end |
| 7 | Does a used secret open no second account? Does a closed account get nothing? | the ADR's sentences about them change |

It also shows things that decide nothing yet: how long a new right needs until it works, how long an order takes, how long a certificate is good, whether the test side writes into public logs, and whether Google already takes the record as the newest draft of the standard wants it. **That draft, number 04, calls today's record malformed.** Two records may stand side by side.

**It does not show:**
- that the real side behaves the same;
- that the instance's own writer, which proves itself with a certificate of this machine, is treated like the test's service account [inf: both are service accounts with the same right and the same kind of credential];
- for certain that a renewal works weeks later. Google may use what it has seen for up to 8 days. The test asks it to forget, and says so if it still remembers. But Google may also remember where nobody sees it. Only an order after more than 8 days shows it for certain, and that is the first walk or a later one.

## G0. What the operator says yes to

The agent presents this list with the project and the hostname filled in, and waits. A yes counts for this run only.

1. **The project,** any project of the operator's own. The block turns on up to three services there (IAM, IAM Credentials and the Public Certificate Authority). They stay on and cost nothing.
2. **One service account** with a drawn name, with the right to ask the authority for one-time secrets. That right is the same for its real side, which nothing here asks. For the length of the test the operator's own account gets the right to act as it. The second block removes the account and both rights.
3. **Two one-time secrets for the test side,** and two more if the first block has to be pasted twice. They pass over the clipboard once, from Cloud Shell to the Mac. Each opens one account, and is worth nothing after that or after 7 days. *A real instance never does this: there farcast asks for the secret itself.*
4. **Two accounts at the authority's test side, and with them Google's agreement for its certificates,** <https://pki.goog/GTS-SA.pdf>. The operator reads it and says yes to this link. The step `terms` checks that the authority still names the same one, and `open` refuses another. Both accounts are closed at the end.
5. **The test hostname and nine DNS records.** Take a name of its own, like `t1.example.org`, that nothing uses and nothing has used, and that says nothing. Whoever asks DNS for it sees the name and the addresses of the two accounts, and the name may stand in public certificate logs for good. Best at the DNS provider that the real site will use, because some providers refuse a `CAA` record with an account in it. The records stand at and below this name alone.
6. **About ten orders, and at most one certificate for each.** If Google answers as it should, there are four certificates, or five, and no browser accepts them. Two are taken back in the test. The others stay good until they end by themselves, and nobody can take them back after step 11. Each repeat of step 8 is eight more orders and about as many certificates again.

**What Google learns:** the project, the account that pasted, the test hostname, the Mac's internet address, and when. **What stays afterwards** is the list in [step 12](#12-take-the-rest-away).

## Rules

- **The scrub rule.** A record of this run names no project, account, hostname, address or key, and no time of day. It holds what the steps print, which is made for that. `raw.log` holds the authority's whole answers. It helps to find a fault, stays in the directory of the run, and is never copied anywhere.
- **The agent never types into Cloud Shell** and never prints a secret, a block or the clipboard. **What Cloud Shell prints never goes into the chat.** The operator copies it and types `copied`, and the program in step 3 shows the harmless lines.
- **DNS is the operator's.** They set and remove the records.
- **After the first paste, every early end still does steps 10, 11 and 12.** If the step `open` stopped half way, run it again first: it goes on with the same keys, and only then can both accounts be closed. Step 4 says when an account does not exist.

## The run

### 0. Build, and read the agreement's link (agent)

From a clean, committed tree. Three programs, because three packages hold the code that is tried. Only `authority.test` goes to the internet. The directory is not macOS's own temporary one, which macOS cleans.

```bash
REPO=<the checkout, at that commit>
RUN=$(mktemp -d "$HOME/.farcast-walk.XXXXXX")
mkdir -m 700 "$RUN/state"
for p in "blocks ./farsight/cli/internal/setupblock/" "secrets ./planck/internal/providers/gke/" "authority ./concourse/order/"; do
  env GOWORK=off GOTOOLCHAIN=go1.27.5 GOPROXY=off GOFLAGS=-mod=vendor \
    go test -C "$REPO" -tags walk -c -o "$RUN/${p%% *}.test" "${p#* }"
done
{ printf 'RUN=%s\n' "$RUN"; cat <<'E'; } > "$RUN/run.sh"
step() { local program="$1" test="$2"; shift 2; env -i HOME="$HOME" TMPDIR="$TMPDIR" PATH=/usr/bin:/bin FARCAST_WALK=1 FARCAST_WALK_CA_DIR="$RUN/state" "$@" "$RUN/$program.test" -test.run "^$test\$" -test.timeout 0; }
google() { step authority TestWalkGoogle FARCAST_WALK_CA_STEP="$@"; }
E
echo "$RUN/run.sh"
```

Every later command begins with `. <that path>` on a line of its own. Then try the programs without Google. *Expect* three times `PASS`:

```bash
"$RUN/blocks.test" -test.run 'CertificateTestsBlocks' && "$RUN/secrets.test" -test.run 'CertificateTestsLine' && \
  "$RUN/authority.test" -test.run 'TheGoogleTest|WhatAnOrderSays|NewestDraft'
```

Now the first question to the authority, which needs no account and makes nothing:

```bash
google terms
```

It must show the link that the operator said yes to, and no `NO`. Otherwise the run ends here, and there is nothing to clean up. The outbound firewall asks for `authority.test` alone: the authority's test side on port 443, and later the Mac's own DNS server on port 53. If that server is in the local network, macOS asks for its own *Local Network* permission too.

### 1. The two blocks (agent)

```bash
step blocks TestWalkCertificateBlocks FARCAST_WALK_PROJECT=<the project>
pbcopy < "$RUN/state/begin.sh"
```

### 2. The first paste (operator)

Paste into Cloud Shell, signed in as an Owner of the project, and answer `y`. New rights at Google need some minutes, so the block may wait up to 10 minutes. It ends with a long line that begins with `c1:`. Then select everything that the block printed, with that line, copy it, and type only the word `copied` in the chat. **Do not paste it there.**

If it ends with *Wait some minutes and paste this block again*, do that. The block goes on with the same service account.

### 3. The answer (agent, at once)

```bash
pbpaste | step secrets TestWalkCertificateSecrets; pbcopy </dev/null
```

It shows the block's harmless lines and answers question 1. **Record** after how many seconds the service account was given its secret, or with which reasons it was refused. Question 2 is answered yes only when step 4 opens an account with the key. If the program says that the line is not whole, the operator copies again, from a wider window.

**Only 401 or 403 is a refusal.** `(token)`, `(none)`, `(429)` and 500 or more leave question 1 open, and so does a 403 with the reason `SERVICE_DISABLED`, or one without a line of reasons. After any of these, and after a first refusal too, the operator pastes the same block once more before it goes on. If the block then gives the secrets to the operator's own account, the rest of the test runs with those.

### 4. The two accounts (agent)

```bash
google open FARCAST_WALK_CA_AGREED=https://pki.goog/GTS-SA.pdf
```

If it stops, or a line says `UNCLEAR`, run it again. It goes on with the same keys. If the authority refuses the same account twice with the same words, and FarCast does not call it `authority_unreachable`, `authority_limit` or `not_finished`, that account does not exist. Record the words, count question 2 as not answered, and go on with step 10.

### 5. What the authority offers (agent)

```bash
google look FARCAST_WALK_CA_HOSTNAME=<the test hostname>
```

This places one order for the name `look-<the test hostname>`, which has no records. Nothing asks for the test hostname itself yet, so that no DNS server remembers that it is not there.

**Go on to step 6 only when the line about the standing record and the line about the authority's name both begin with `OK`.** If one begins with `NO`, the rest is not run, and nobody edits DNS for nothing: go on with step 10. If one is missing, wait and run the step again.

### 6. The records (agent, then operator)

`google records`, and the agent shows `records.txt` to the operator, who sets the nine records. **Record** whether the provider takes a `CAA` record with an account in it.

### 7. DNS (agent)

`google dns` waits until every record is there, 30 minutes at the most, and then 5 minutes more, as the renewer does. If it ends with `NO`, step 8 is not run. Wait and run it again, or set the records at another provider. If neither helps, go on with step 10. Questions 4 to 6 then have no answer.

Another provider mostly means another hostname. Then the operator says yes to the new name and removes the records of the first one. The agent removes the file `$RUN/state/hostname` and goes on with step 5. This works only before step 8.

If it says that this machine's DNS server *gives no answer at all*, that says nothing about the records. The operator looks them up at another DNS server. If they are there, step 8 may go on with `google orders FARCAST_WALK_CA_RECORDS=looked-up`.

### 8. The orders (agent)

`google orders`. What each of the eight parts asks stands in what it prints. It refuses to begin while DNS does not show the records.

It may be repeated: the authority allows 100 orders an hour. In a repeat the first half of question 6 is not asked again, because the second account has shown by then that the name is its own. The first run's line counts.

### 9. Read what came out (agent)

- **`OK`** is the answer that FarCast is built for.
- **`NO`** is another one. Look into the table above.
- **`UNCLEAR`** is no answer in this run: the connection, a limit, DNS trouble on Google's side, an account that takes no orders, or a refusal in other words. Look into `raw.log`, wait an hour, and run the step again that printed the line. `open`, `look` and `orders` only before step 11. If DNS trouble on Google's side stays, look in `raw.log` for the name that Google asked for: it may be another one than FarCast writes.
- **`SEEN`** decides nothing.

A `NO` in part 1, 4, 5 or 7 counts only when a repeat an hour later says the same. A DNS server on Google's side may still have an old answer. If part 1 is `UNCLEAR` with a refusal that does not name the `CAA` record, question 4 stays open. The answer is yes only if `raw.log` gives that record as the reason, or if a repeat does. A certificate in part 4 proves nothing about it, because part 4 has another name with a TXT record of its own.

### 10. The second paste (operator)

`pbcopy < "$RUN/state/clean-up.sh"`, and the operator pastes it and answers `y`. **Its last line must be `Clean-up complete.`** Otherwise paste it again. If it says that the IAM service is not enabled, the first block had made nothing. The operator types into the chat only `complete`, `not complete` or `not enabled`, and copies nothing.

### 11. Close (agent)

`google close`. It closes both accounts and tries one order with a closed one. If a line begins with `UNCLEAR`, run it again. If the service account was given the secrets, this also shows that an account still answers some minutes after that service account was removed. It says nothing about later. Before step 4 there is nothing to close.

### 12. Take the rest away

The operator removes the nine records, and the agent looks that they are gone. Then the agent removes the directory `$RUN`, by its full path, with the keys in it. **Only after both of these:**
- the second paste ended with `Clean-up complete.`, or said that the IAM service is not enabled;
- for each account that `open` had opened, `close` said that it is closed, or said `account_refused` in two runs. Such an account takes no request any more, so its key is worth nothing.

The directory holds the only block that knows the service account's name and the only keys of the two accounts.

**What stays:**
- the services that were turned on;
- the certificates that were not taken back, until they end. Part 4 says after how many hours;
- the two closed accounts, in the authority's own books;
- the project's audit log, which Google keeps for 400 days, with the account that pasted, the service account and the times;
- the deleted service account, which Google can bring back for 30 days;
- in public certificate logs perhaps the hostname, for good.

## Results

Not run yet.
