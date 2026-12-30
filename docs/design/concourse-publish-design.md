# `farcast publish`: how the command is built

Status: the plan of step P3.9 of [Concourse P3](concourse-p3-design.md), written 2026-12-26 before its code and corrected the same day after six reviews. Its steps **a** to **g** are built, offline, and what two reviews of the finished commands found is corrected in it. That document and [ADR 0026](../adr/0026-publishing-an-application.md) say **what** the command does. This one says **how**, settles what they leave open, and splits the work. *What this changes* lists where it differs from them.

Marks: **[inf]** is a conclusion and not something read or tried. **[guess]** is a first number that a walk measures.

## The command

```
farcast publish add    <instance> https://<hostname> --app <namespace>/<application>
                       [--budget <USD a month>] [--mbps <n>] [--authority google|google-staging]
                       [--setup-only] [--address-line <line>|-] [--source|--embedded] [--plan | --confirm <digest>]
farcast publish budget <instance> <USD a month> [--mbps <n>] [--plan | --confirm <digest>]
farcast publish rm     <instance> https://<hostname> | --everything [--yes] [--plan | --confirm <digest>]
farcast publish check  <instance>
farcast publish rekey  <instance> [--account [--authority google]] [--plan | --confirm <digest>]
```

- `add`, `budget` and `rekey` refuse `--yes` in words, and no text offers it for them. `rm` takes it. `check` changes nothing, in the cluster or on this machine, and has none of the three.
- All five have `-o json`. `add --setup-only -o json` gives the block as a document. In every other JSON run of the first half, `add` refuses and names `--setup-only`.
- `check` ends with 0 when it could look, also when the site is not well. Its document has one field, `well`, that a script can read.

## Who reads and who writes

- **Before consent the instance's reader reads, and nobody else.** `add`, `budget` and `rekey` therefore need a reader that `reader grant` has verified. On a record without one they are refused in every mode, with `credential_missing` and the command that helps. A question that says "the cluster was not read" is not enough for opening something to the internet.
  - An instance that was installed with `--google-made-key` and never got a reader can therefore not publish. That is a limit, and goes to the backlog.
- **`rm` must always go through,** because it ends a flood. Without a reader it asks in a terminal, or takes `--yes`, and the writer reads after that, as the other commands do.
- **The reader gets no new right,** so nobody runs `reader grant` again. It cannot see Secrets, Services, policies, or the door's rules. So no command concludes from the reader's view alone that nothing is left.
- **The certificate authority is asked for its directory in the plan of a first `add` and of `rekey --account`,** because the link to its agreement belongs into what the operator says yes to. That request holds nothing about the instance. The link is in the digest. If it has changed after the yes, the run ends before the account is made.

## Two commands at once

There is no lock between two machines. The route record takes its place, because it is written at the version that was read.

- **Every `add` and every `rm` writes the record before it changes anything else that another command could be using.** `add` puts its hostname into the list `former`: *its DNS may lead here*. The route takes it out again at the end. `rm` takes the route out, or, when there is only something to clean up, raises the record's number and nothing else.
- **A write of the record whose answer was lost is looked up.** Only a refusal (4xx) of a write that was sent once is certain. After anything else the record is read again, also when somebody has just stopped the command, and once more 3 seconds later if nothing has changed, because the cluster may still be at work with the write. If the record holds what the command wrote, the command goes on. In every other case it says that nobody knows, whether the record could not be read, is as it was, or was written by somebody else on top, and names `check`. The cluster client sends a write again after a 503, so without this a command could be refused because of its own first try.
- **A command goes on only while the record is still its own.** It reads the record again before each step that could harm another command, and stops if the number is not the one that it wrote. It then says that another `publish` changed the record, and names what to run.
- **After such a stop, and after a wait of minutes, a command speaks from the record as it is then** *(added 2026-12-26, after the last review)*:
  - an `add` whose hostname another command has opened says that it leads there. When the other command may still be at work, it says only that this one did not open the hostname, and names `check`. It names no `rm`, which would close what the other one opens;
  - an `add` that waited until visitors are served prints the DNS records of the account that the record names now. If the hostname was closed in that time, it says so and prints none;
  - an `rm` whose hostname was opened again does not say *closed*, and does not name itself as the next step;
  - no command closes an account at the certificate authority before it has read the record once more. When the record names another account than the one that this command knows, or cannot be read, it closes none and leaves that to the next command.
- **The application is read again** after its new version is ready, before anything of it is undone, and before the route is written. Image, origin, copies and door must be what this command wrote. Otherwise a `run` came in between: no route, nothing undone, and the text says so.

## The account's key on this machine

It lies in `<instance>/concourse/`, mode 0600 in a folder of 0700, written whole or not at all, and refused when others can read it.

- **`account.key`** is the key of the account that the route record names. Its first line is the account's address, so the two are one file.
- **`account.new.<authority>.key` is the key of an account that no route record names yet.** It is saved before the account is opened, and used again when it is there, so a stopped run never leaves an account that nobody can close. The address is added once the authority has named it.
  - **The record says first what a key is, and only then the file's name.** If the address in such a file is the record's, the file becomes `account.key`: for a first `add` as soon as the record names the account, and for `rekey --account` once the renewer has it. Until then a plan finds it under its first name and renames nothing. `check` reads no key file.
  - It is used again only at the authority in its name. So a key for the test side is never shown to the other one.
  - **Just before a command writes the record, it notes that in the key's file:** the first line begins with `offered:` in place of `account:`. A command can be stopped or overtaken in the moment after. If the record then names an account whose key is here, or none, the write never happened, and the key is used again. If it names one whose key is not here, another machine made that one, and nobody can say what it replaced. Then the key is never used again, because it may be known.
- **`account.old.<n>.key` is the key of an account that was replaced.** It gets this name when the new key becomes `account.key`, and is there only until its account is closed. It is never used for anything else, whatever the record says later. No file ever takes the place of another one.
- **"This machine has the account's key" always means: the address saved with a key is exactly the one in the route record.** Any other key counts as not here, and is never written into the cluster.
- **No key goes away before the authority has answered for its account.** At their end `rekey --account` and every `add` close each account whose key lies here and that the instance does not use any more. The plans of `rekey --account` and of a first `add` name them. **It is the last step and never fails the command** *(changed 2026-12-26)*: the instance does not need it, and the `CAA` record keeps such an account out. When the authority gives no answer, the command says so, the key stays, and the next of these commands tries again. When it answers with a no, the key goes, and the command says whether the account may be closed already or may still be open.
- **When an `add` loses against another machine,** it keeps the new key for a later `rekey --account`. No DNS record names that account, so it can do nothing. When somebody has deleted the route record, `add` goes on with the account in `account.key`. If that one is at another authority than the new site's, it is closed at the end.
- **`add` of a further hostname refuses while a `rekey --account` is half done** *(added 2026-12-26, after the last review)*: the record names the new account, and the renewer may not have it yet. The refusal names `rekey --account`, which only finishes its work.
- **A key file that cannot be used** stops only a command that needs these keys. The error says to move the file away, and that the account in it can then not be closed any more.

`release`'s plan names these files, as one line, among what it erases.

## The first half: the address

It runs on every `add` whose route record has no route.

1. **Which name.** If the route record names an address, that name is used, also on a machine that has another one. Otherwise the last name that this machine showed in a block. Otherwise a new one is drawn: one letter and 15 more from `a-z0-9`, with nothing of FarCast or the instance in it. It is saved in this machine's instance record together with the time, **before** the block is printed.
2. The block goes to stdout with its SHA-256, as at `install`.
3. The line `a1 <address> <name>` is read at the prompt, or from `--address-line` (`-` is stdin). It is checked and saved at once. A new line replaces the number that was saved.

- In a terminal the command then goes on with the plan and the question.
- **`--setup-only`** does this half and nothing else: without `--address-line` it prints the block, also when a number is saved, and with it it saves the line. That is the way for scripts.
- **`--plan` and `--confirm` never do this half,** because they change nothing before the yes. Without a saved line the plan is blocked and names `--setup-only`. `--address-line` beside them is a usage error.
- **Before the block is shown, everything is refused that would stop the second half anyway:** a source build without the parts, an application that cannot be published, a sum over 90%, a kernel that is too old. An address costs money from the paste on.
- **A saved line is good for one opening.** The last `rm` and write 13 forget it. A number that was only copied from the route record never takes the place of a line.
- **This machine keeps every name that it showed in a block.** When two machines both began, one of the two addresses is not used and still costs money. `add` says so, and `check` and `release` print the block that gives it back.

On an instance with a route, `add` copies the address's name and number into this machine's record after the yes, so that `release` can name them.

## What `add` refuses

All of it before the question, and before anything is written. In a plan each is a block. What cannot be read at all ends the command, a plan too, as it does for `run`: that is the limit, the route record and the applications.

| Refused | Names |
|---|---|
| the instance is being released (looked at again after the paste and after the yes) | `release` |
| the hostname is open already, for this or another application | `publish check` |
| no kernel, or a checkpoint without `public_version` | `kernel deploy` |
| no checkpoint, or none for 15 minutes | `world` |
| no route record | `kernel deploy` |
| a route record from a newer farcast | update farcast on this machine |
| a route record that the reader may not read | `reader grant` |
| a damaged route record, or one that is gone while the entrance is there or TechnoCore has seen something public | `publish rm --everything` |
| the application is not there, is stopped, has no origin label, has another container than its own and the door, or its requests cannot be read | `run` |
| its name is longer than 50 characters, or its namespace is not one that FarCast manages | |
| another origin is published in the same namespace | `publish rm` |
| open and former hostnames together would be more than 64 | |
| `google` where the record has `google-staging` | `rekey --account --authority google` |
| `google-staging` where the record has `google` | the same `add` without `--authority`: an instance never goes back to the test side |
| **the record names an account and has no route, and this machine does not have the key of exactly that account** | the machine that has it, or `rekey --account` |
| `--budget` is missing at the first `add`, or differs from the record's later | `publish budget` |
| **no route yet, and the budget is not above what the month has already used,** whatever the site's state is | the same `add` with the smallest `--budget` that helps |
| **a route is there, and the site is closed for any reason, or its entrance has no copy** | `publish budget` |
| the instance is at 90% of its limit or above | `kernel deploy --cost-limit` |
| the standing cost and the budget pass 90% of the limit | the same, with the smallest limit that is enough and the largest budget that fits |
| the limit is not in USD a month | `kernel deploy --cost-limit` |

- *Used* has the same room for the lease that may still be out as in `budget`.
- **A resting site refuses nothing.** The question says that it opens at midnight UTC. It says the same when a tenth of the new budget is not above what today has used.

**The sum** is counted in USD a month and compared before rounding. Exactly 90% is allowed. The limit is the one in TechnoCore's Deployment, not the one in this machine's record. The applications are those of every namespace that the kernel meters or this machine knows. One that cannot be read refuses the `add`.

- the full floor (`floorFull`), with everything an instance can have, also what it does not have yet;
- the entrance with its meter as one Pod ($2.24) and the renewer ($1.85), from the sizes in `concourse/deploy`;
- every other application at its own requests. **A stopped one counts as one copy,** because the operator may start it again;
- this application at the standard size with its door;
- the budget.

`publish budget` makes the same sum when the amount goes up. The refusal prints every part of it.

## The plan and the question

**Four new facts:**

| Fact | Says |
|---|---|
| `public_route` | opened or closed, hostname, application, its image, its origin and repository, whether it restarts, whether it is the application's or the instance's first or last |
| `public_budget` | the month's amount and the speed, before and after, the limit, and that the sum fits. The state of the site and its reason |
| `certificate_authority` | the name, whether browsers accept it, the agreement's link, and what happens to the account: `opened`, `kept`, `replaced`, or `replaced_not_closed` when this machine does not have the old one's key |
| `dns_record` | name, type and the value that must be there. Not what is there now |

- **Every sentence of the question is a notice fact of the plan,** in the same words, for `add`, `budget` and `rekey`. So whoever confirms a digest has been told the same as whoever answers in a terminal. The terminal prints the facts and then asks. There is one exception, the next point.
- **What stands in DNS now, and what it breaks, is beside the plan and not in it.** An operator who sets the `A` record between `--plan` and `--confirm` must not make the plan invalid. The same goes for the sum. The plan's document gets a member `seen` for such lines, next to `bound` and outside the digest, so `-o json` shows them too.
- **The repository** comes from this machine's record of the deployment, and only when its origin is the one that runs. Otherwise the fact says that this machine cannot tell which repository runs there.
- **A record that this machine did not write:** when the route record has an address or an account that this machine's record does not have, a notice says so and lists the open hostnames with their applications, the address and the account.
- **Keys are made after the yes,** and their public halves stand in the route record and in the door's rules. So the plan renders those documents with fixed keys that are part of the source and that everybody knows, as `run` does with a credential, and with a fixed day as `since`. A `mint` fact names each key. A test replaces them and compares the rest byte for byte.
- **The account's address is not known before the yes either.** The plan has a fixed one in its place, and the DNS records in the plan say `<account>`. The real ones are printed after the writes, and `check` prints them again.
- **Nothing that moves by itself is in the digest:** no spending, no sum, no time, nothing found in DNS, no count of connections. The one exception is the state of the site and its reason: from another state the same command does something else, so the plan no longer holds. A plan that raises the budget of a closed site says that it asks TechnoCore to open it again.

**The question of `add`** says what ADR decision 1 lists, in this order: what becomes public and what a flaw in it would open. That whoever can push to the repository can change what visitors see. What will not work. **That strangers can send text into the application through links, and that one which stores such text can be filled by them.** That the application restarts once and goes back to one copy at the standard size. The certificate logs. The DNS records that stand there now and what they break. The money: standing, the most that downloads may cost, how much traffic that is, and that data sent *to* the address has no limit. On a closed site, why it was closed. The agreement is a question of its own before it, at the first `add` only.

## After the yes: what `add` writes, in order

The writer opens. It reads the route record, the checkpoint, the limit, the FatLine policy and the application again, and a difference from the plan ends the run. The images are pushed. Then:

| # | What | First `add` | New application | New hostname | How |
|---|---|---|---|---|---|
| 1 | the account, if the record names none: the key is saved here, then the one-time secret, then the account, then its address is saved here | x | | | at the authority |
| 2 | the route record with this hostname in `former`. At a first `add` also address, account, entrance's key, door's image, budget, speed | x | x | x | at the version read |
| 3 | the entrance's key for the counting line | x | | | create, never replace |
| 4 | the account's Secret | x | | | apply |
| 5 | the renewer's entry in FatLine's policy, then its credential | x | | | at the version read, then apply |
| 6 | the renewer's empty status record | x | | | create if missing |
| 7 | the empty certificate Secret and the renewer's right to it | x | x | | apply, never with data |
| 8 | the door's key | x | x | | create, never replace |
| 9 | the door's rules with this hostname added | x | x | x | create, or at the version read |
| 10 | the door's Service, then the application with its door, and the wait for it, up to 5 minutes | x | x | | apply |
| 11 | the policy that admits the entrance | x | x | x | apply |
| 12 | new lease keys, if no entrance runs | x | | | apply |
| 13 | the renewer, then the entrance with its balancer, and the wait for its address, up to 5 minutes | x | | | apply |
| 14 | the route | x | x | x | at the version of write 2 |
| 15 | the wait until visitors can be let in, up to 8 minutes [guess] | x | x | x | |

- **"First" means: the record has no route.** So a stopped first `add` does all of it again, and every line is safe to do twice.
- **1, the role is new.** The block gave it a moment ago, and Google may need minutes. While the answer is "not allowed", the command asks again until 10 minutes after the block was shown, and for 2 minutes at least, and says what it waits for. Then it names both ways on: the same command again, or the paste again.
- **2, on an instance whose site was closed when its last route went:** the kernel still holds it closed, and would stop the entrance at once. So the command waits here until the kernel's checkpoint has this number of the budget and the site is not closed. The kernel looks every 5 seconds to 5 minutes, as the operator set it. So the bound is that interval and a minute. If the site stays closed, the command says why and ends with nothing started.
- **3 and 8, a key that is made once.** The cluster client gets a create for a Secret that never replaces one. When the answer is "there already":
  - for 8, the record's own path for this application has the public half. If no path has it, the add before was stopped, and nobody uses the key: it is deleted by its uid and made new;
  - for 3, the record has the public half from write 2. If the Secret is missing although the record has one, the private half is lost. While no route is open nothing uses it, so write 2 takes a new one. `Prepare` learns to replace it then.
- **4 is written only with the key of exactly the record's account.**
- **5:** the credential cannot be read back. So at a repeated run both are made again.
- **10:** just before the write, the application is read once more. This makes the moment in which a `run` could be overwritten short. It does not take it away, and the text of `run` and `publish` says not to run both at once.
- **When 10 fails, or 13 gets another address or none in time, the command cleans up.** First it reads the record again. If the number is not the one that this command wrote, it cleans up nothing, because another `add` may have opened a site in those minutes, and it names what to run. Otherwise it goes on as `rm` does in its steps 4 to 7. So nothing runs any more that costs money but the reserved address. Then it says what went wrong:
  - **10:** which container is not ready, and Kubernetes' own word for why, from a closed list. **When everything runs and only `farcast-door` is not ready, that is the application:** nothing answers on port 8080 at the Pod's own address. It may listen on another port, or on 127.0.0.1 alone.
  - **13:** that the reserved address may not be there any more. The saved line is forgotten, so the next `add` shows the block again. The block prints the same address if it is still held. So a slow Google costs one more paste and nothing else.
- **11 is applied for every hostname,** because an `rm` that was stopped may have closed it. It changes nothing when all is well.
- **12:** the keys cannot be read, so nobody can see whether the three Secrets belong together. While no entrance runs, new ones cost nothing. When one runs they are left alone.
- **15 looks at TechnoCore's checkpoint and never at the Deployment alone.** The entrance says that it is ready after 3 minutes in any case, and a Deployment with 0 copies counts as done. The wait ends when the checkpoint has the revision of write 14 and says one of these:
  - *open*, with at least one Pod that has a lease;
  - *resting*, with the time when it opens;
  - *closed*, with the reason in TechnoCore's words.
  - When the time is up, the command says that the site is recorded and nobody is served yet, with TechnoCore's own problems, and ends with an error.

  It does not wait for the certificate, because the DNS records come after the command.
- **At the end** it prints the DNS records with their real values and what to do next. An `add` that ends without a route, a "no" at the question included, says what the reserved address costs, about $0.24 a day, that a later `add` uses it again, and that `check` prints the block that gives it back.

**Tests** stop the command after every line of the table, run it again, and compare the end with a run that was not stopped. A second test does the same and then runs `rm`. A third runs a second command of every kind between any two lines: another `add`, an `rm`, a `run`. `rm` and `rekey` get the same three.

## `rm`

`rm <instance> https://<hostname>` closes one hostname, and `rm <instance> --everything` closes them all. It works towards a state, and a second run finishes what the first one left.

1. If this is the application's last hostname, the policy admits nobody any more. This works without the kernel or the entrance.
2. The record without the hostname. If somebody changed it since it was read, it is read again and written anew. **If the application still has a route then, the open policy is applied again.** So it is when the record could not be written and still has the route, also after somebody stopped the command: a site is closed as a whole or not at all. That write of the policy is tried three times. If it fails too, the command says that visitors may be kept out already, and that the same command goes on. If the other route is what stays shut out, it says that `rm` and then `add` of that hostname helps.
3. While other routes stay: wait until no entrance works with an older record, 5 minutes at most [guess]. Only if an entrance runs and the checkpoint is fresh. In any case it goes on.
4. **If the record that was just written has no route: the entrance goes to 0 copies and its Service gives the balancer up.** This follows 2 at once, with nothing read in between, and is applied every time, because nobody but the writer can see whether the balancer is gone. It is what ends a flood. The image is the one that is there. Without a Deployment there is nothing to do.
5. The hostname goes out of the door's rules, if the record that was just read has no route for it.
6. For each application without a route: wait until the renewer's status has the new revision, for the record and for the application, and nothing of it is left to revoke, 5 minutes at most [guess]. Then the application without its door, at the copies and the size that it has. Then its certificate Secret and the door's key are deleted, by their uid.
   - **If the time runs out, the door goes, and the certificate Secret, the right to it and the renewer stay.** That Secret is the only list of what must still be revoked, and a certificate whose key has leaked would stay good for up to 90 days. The command says so, and that the same `rm` finishes it.
   - **What no account of the record can revoke is not waited for:** a certificate that an earlier account obtained, for a hostname that is closed. The renewer does not count it as *to revoke*. Otherwise no `rm` after a `rekey --account` could finish. It says apart from that how many certificates of closed hostnames are still good at an application, and until when, whether somebody can revoke them or not. One of a hostname that moved to another application is counted, because the new account gets an order there and may revoke it afterwards.
   - **It waits only for a renewer that has a copy.** Without one, no certificate was made since the last one stopped with nothing left, so nothing counts as left.
7. If no route is left and nothing to revoke: wait for the renewer to see that the Secret is gone, then the renewer goes to 0 copies, and its entry in FatLine's policy goes too.

- **Before 5, before the door goes, before the deletes, and before 7, the record is read again** (*Two commands at once*).
- **What is a leftover:** an application with a door and no route. One without a route whose two Secrets are still there, which the writer looks up for every application. One that the renewer's status still lists. A renewer with a copy, or its entry in FatLine's policy, without a route. **On a record that was ever used, `rm` looks for all of it after its consent,** also when the reader saw nothing. When there was nothing, it says so and ends with 0.
- **A hostname that the record does not know** goes into `former` with the write of 2, because its DNS record may lead here all the same.
- What the ADR leaves behind stays: the closed policy, the right, the rules, the second Service.
- It says which certificates stay valid until when, and names the `TXT` record that should go. **The last `rm` also says what the reserved address costs from now on,** and forgets the saved line.
- **What it says of the hostname goes by the last reading of the record** and not by what this run did: closed already, still open, or nobody knows.
- **When it ends before the entrance was stopped,** for example because somebody stopped the command right after 2, it says that the entrance and its load balancer may still run and what they cost, and not that only the address costs money. In JSON that is `entrance_left`.
- **It never says that nothing was ever public when it could not look.** A record that is gone or empty says so only when the entrance is not there and TechnoCore has seen nothing public *(the second since P3.10, step a, 2026-12-27)*. If one of the two cannot be read, the command is refused.
- Each wait that ran out is said, with what it means. A failed write does not stop the lines that do not depend on it, and the command then ends with an error.

**`--everything` needs no record that can be read** *(added 2026-12-26, after the review)*. A route record that somebody damaged or deleted by hand would otherwise keep a site open that no command could close, while a flood costs money. So with this flag:
- what is public is taken from the cluster: every application with a door, the entrance and the renewer;
- the record is written anew with nothing open. It keeps each value of the old one that is right by itself, and every hostname that can still be found, as `former`. Its numbers go above all numbers that anybody has seen;
- the plan has a notice of what was wrong, and the option is a part of the digest;
- a record from a newer farcast is treated the same way, because this command must always go through. What this farcast does not know in it is lost, so the refusals and `check` name the update of farcast first.

A record that is gone counts as deleted when the entrance is there or TechnoCore has seen something public. `add`, `budget`, `rekey` and `rm` with one hostname then refuse, and name `rm --everything`.

## `budget`

1. Refused before the write, because a raise is used only once: everything about the kernel and its checkpoint that `add` refuses too; no route; no Deployment of the entrance; the amount is not above what the month has used, with room for the lease that may still be out; the instance is at 90%; the sum does not fit; the instance is being released.
2. The record with the amount, the speed and the next number.
3. Wait until the kernel's checkpoint has this number or a higher one, for its interval and a minute. If it does not come, the command says that TechnoCore did not look, and starts nothing.
4. If the site is open or resting and the entrance has no copy, it gets one: rendered with **the image that its Deployment has now**, and with `replaced`, the address and its name from the record. No image is pushed.
5. The wait of line 15 above, with the new number, and the same three answers.

- To close a site there is `rm`. So an amount below what is used is refused, with the smallest one that helps.
- **After a stop because of the separate meter** a notice shows both numbers and says: the entrance may have been taken over, so first `redeploy`, then `rekey`, then this. The reason is in the digest beside the state. If it changes between plan and confirm, the plan no longer holds.

## `check`

It reads as the reader: the record, the checkpoint, the renewer's status, the Deployments. From this machine it looks up `A`, `AAAA`, `TXT` and `CAA`, and opens one encrypted connection to each hostname at the reserved address, as a browser would. Every source that could not be read is *not known*, and never a guess. It says where it looked from. For a damaged route record, or one that is gone while the entrance is there or TechnoCore has seen something public, it says what is wrong and names `rm --everything`, because TechnoCore's own text sends the operator here.

It prints for each hostname what is right, what is missing and the next step. A hostname that is recorded, with everything running and no answer, may be one whose `rm` was stopped: the next step is that `rm`. If the site is to stay open, it is that `rm` and then `add`, because nothing else opens the policy of 1 again.

**Since P3.10, step b** *(2026-12-27, [its design](concourse-p310-design.md), *One look at the public side*)* the lines about the instance and about each certificate come from the one look that later commands take too, and these are new:
- a renewer whose record is gone is told apart from one that has not looked yet. One that never writes, because it does not come up, is wrong after 20 minutes and no longer waits for ever. One that has only begun is not called silent because of an old record;
- what a renewer was about to do is not told as the present when it is silent, not there or without a copy;
- once the new certificate of a rekey is in use, the line no longer calls it old, and says that the one before is not revoked yet. Until step b it called the new one "from before the last rekey" until everything was revoked;
- a renewer that still has to revoke certificates after the last closing, and says nothing, is wrong. The line names `farcast logs`, because `redeploy` leaves it alone while nothing is open;
- the money is what the month was charged, as in `costs`, without what live leases still allow;
- a hostname without a certificate whose last order failed says *there is none*, and no longer *none yet*;
- when TechnoCore has said nothing for 15 minutes, visitors cannot come in any more, and the line says so;
- when nobody could see whether the entrance still uses an address, no block gives it back, and a note says that one may cost money;
- a certificate near its end is wrong, with the time from which a new one was due;
- an entrance that still has the keys from before the last `redeploy` after 10 minutes, one that is ready and that TechnoCore lets serve nobody, and a TechnoCore without usable keys;
- a note names each part that does not run the image which this farcast carries;
- a record from a newer farcast is *not known* and no longer *wrong*. The command still ends with an error.

`well` in the JSON is true when every line is right and every hostname serves. The next step of a hostname is there also while the site still serves: a renewal that fails is said weeks before the certificate ends. On the test side a visit takes the certificate that the renewer got and no other, and goes on to the application's answer.

When nothing is open and no name of the record leads to the address, it prints the block that gives the address back. It says that after the paste the next `add` begins with `--setup-only` again. When the record has no names at all, or this machine has a name that was never used, the block's question says that nobody knows which hostnames lead there.

## `rekey`

- **Plain:** it is refused while the renewer says that it can order nothing at all: the authority refuses the account or cannot be reached, it has a new agreement, or the account's key is missing. Every hostname would be closed an hour later. An account that is refused counts as soon as one hostname has met it, also in the pause after a failed order and at a renewal. An authority out of reach counts only when nothing is ordered at all, because a rekey ends the pause of one hostname. It is refused too while the renewer has no copy, or has written nothing for 20 minutes, because nobody knows then whether it would make the new ones, and names `redeploy`.
  - What only one hostname waits for is said beside the question, and again in the result: a DNS record that is missing or wrong, a last order that failed, or its 6 orders of today. It is said also while its present certificate is good, because that one goes. The orders of today count with `--account` too. A hostname whose certificate the renewer cannot write into the cluster keeps the old one, which is not revoked either, also with `--account`. `rm` and then `add` helps there, but only when no other hostname leads to the application: the certificate's Secret and the right to it are made with an application's first hostname. So the text names all of them, to be closed first and opened again afterwards. *(Since 2026-12-30:)* `redeploy` makes both again and closes nothing, so the text names it first, and `rm` with `add` only for when that does not help.
  - Otherwise the status record is made again if it is missing. Then the record's number goes up by one. The renewer does the rest, and the command says what will happen: an old certificate goes an hour after the renewer saw the number, or up to three hours when many hostnames wait for their turn.
- **`--account`:** the question says that every hostname is closed until the new DNS records stand.
  1. The new account is opened with its key, which is saved first and used again when it is there.
  2. This machine notes in the key's file that it offers this account. Then it writes the record. **The note comes before the record:** if the command stops in between and another machine replaces the account again, this machine must know that its key may belong to an account that was replaced, and must not use it for the next one. A command that only finishes a stopped one writes the record too, with nothing changed but its number. Of two that finish at the same time, the second then stops before it writes a half of 3 that does not fit the first one's.
  3. The renewer's entry in FatLine's policy and its credential are written, **every time**: after a stop nobody can see whether they belong together. Then the account's Secret. They come after the record, so that whoever stops the command in between leaves a record that says so, and the same command finishes it. Then the record is read once more, because another machine may have put its own account there at that moment.
  4. The new key becomes `account.key`, and the old one `account.old.<n>.key`.
  5. **Then the old account is closed** *(changed twice on 2026-12-26, after two reviews)*. At first it was closed before the record, because a stolen key is one reason for this command. A stop in between left a record that named a closed account, and the next `add` opened a site with it that could never get a certificate. Then it was closed before the command could end well, and an old authority that said nothing kept back the new DNS records and every later `add`. Now nothing waits for it. The thief gains the seconds of 3 and 4, and the `CAA` record is the cure in any case, also when the old key is not on this machine. The result says what became of the old account, in JSON as `old_account`: `closed`, `not_closed`, `no_answer`, or `key_missing` when this machine does not have its key. A command that finishes a stopped one says the same of the account that was replaced, by the key that is still here.
  - Two commands on one machine at the same time: a new key never takes the place of another file. The second command ends, and finds the first one's key when it is run again. A key that lies there under two names, because a command was stopped between the two, is one key: the second name goes before a new key is made.
  - A key whose account never got an address, because the authority's answer was lost, cannot be closed. It goes away with a line that says so ([backlog](../backlog.md), B303).
  - `rm`, `budget` and a plain `rekey` do not read these files. A damaged one never keeps a site open.
  - From `google` to `google-staging` is refused.
  - Certificates of closed hostnames that still wait to be revoked can no longer be revoked afterwards. The status record says how many are still good and until when, before the rekey too. The question says so. When a plain `rekey` would run now, it also says that one before this command revokes those that the present account obtained.
  - It also works on a record without a route. That is the way on for a machine without the account's key.

## Steps

| Step | What |
|---|---|
| **a**, built | what has no command: `DeploymentState` with origin and door number, the reason why a Pod is not ready, a create that never replaces, for a Secret and for the door's rules; `dnsrecords.Addresses`; the account key's making; the lease keys made apart from their rendering; the record's two new changes (a hostname that is on its way, and a number without a change); the prices and the sum; the local record and its key files; the application's workload from what runs; the four facts and the plan's `seen`; the renewer's count of what can still be revoked, and of what is still good |
| **b**, built | `add`'s first half |
| **c**, built | `rm`, because `add` cleans up with it |
| **d**, built | `add`'s second half |
| **e**, built | `budget` |
| **f**, built | `check` |
| **g**, built | `rekey` |

Every step brings its tests and its texts. **P3.9 goes to main as one piece,** when all five commands are there, because each names the others. Each text elsewhere that says `publish` does not exist changes in that piece. New seams to the network, for the authority and for DNS, refuse in tests until a test sets them.

## What this changes

1. **farcast does not ask a name's own servers** before it prints the block that gives an address back (the P3 design said so). It asks this machine's resolver, and the block looks again from Cloud Shell. An answer from a cache can only be older, and an older one still names the address. The other direction needs a name that was moved back to the address within its record's lifetime.
2. **An address line is never part of a plan.** It is saved before one is made.
3. **`rekey --account` revokes nothing itself** (the P3 design said that it does so with the old account). To do it, farcast would have to read the Secrets that hold the sites' keys.
4. **The renewer's entry in FatLine's policy goes with the last route.** The design did not say.
5. **A later `add` on a closed site is refused** and names `budget`. The ADR lets it raise the number itself. Only `budget` has the words for a stop by the separate meter.
6. **When the wait for a revocation runs out, `rm` keeps the certificate Secret.** The P3 design only had it say which certificates stay valid.
7. **`former` also holds hostnames that never opened,** because their DNS record may be there.
8. **ADR 0022 asks `add` for two more things:** to name every application that the published one calls, and to refuse one that others call. Nothing says today who calls whom, because `run` refuses such a manifest. So this comes with ADR 0022's step A8.
