# After `farcast publish`: what the other commands do with a public site

Status: the plan of step P3.10 of [Concourse P3](concourse-p3-design.md), written 2026-12-27 before its code and corrected the same day after three reviews. **Steps a to d are built** (a and b on 2026-12-27, c and d on 2026-12-30, offline). Nothing of the others is. That document and [ADR 0026](../adr/0026-publishing-an-application.md) say **what** `redeploy`, `ps`, `costs`, `world` and `release` do once something is public. This one says **how**, settles what they leave open, and splits the work. *What this changes* lists where it differs from them, and *What the operator decided* has the three questions that were not the author's.

Marks: **[inf]** is a conclusion and not something read or tried. **[guess]** is a first number that a walk measures.

Until P3.10 is built, nobody should publish anything on an instance: `release` would forget a reserved address that costs money.

## What the operator decided

The operator agreed to all three recommendations on 2026-12-27. The plan below is written for them.

1. **Does `redeploy --yes` also restart the public sites?** **No.** It renews the private tunnel, as today, and says that the public side was left as it is. The price: after a security fix somebody runs `redeploy` without `--yes`. A script that runs it every month does not bring the fix to the sites.
2. **Does `release` ask whether to keep the key of the account at the certificate authority, for a reinstall?** ADR 0026 (decision 9) says that it will. **Not now.** It erases the key and says so. The price: whoever installs the instance again changes the DNS records once more.
3. **Does `redeploy` update the public parts on a machine that does not have the key of the instance's own authority, or in that authority's last 90 days?** Today it refuses there before it does anything. **It stays so.** The price: the operator goes to the machine that installed the instance.

## One look at the public side

Every command below needs the same things, so one piece of code reads them: the route record, TechnoCore's checkpoint, and the renewer's record. All three are ConfigMaps that the reader may read since P1. It also lists the Deployments in `farcast-system` once. That shows whether an entrance is there beside an empty record, and whether the entrance and the renewer have a copy, which no record says.

**The instance's reader takes the look.** Where the writer reads a command's plan, under `--yes` or on a record that names no reader route, the writer takes it after its consent. So warning 8 does not come every time on such an instance.

It gives one of five answers, and no command makes two of them into one:

| Answer | When | What a command does |
|---|---|---|
| **never published** | the record is empty or not there, and the checkpoint has never seen a route | prints nothing new. `release` is the exception when this machine knows an address |
| **nothing is open now** | the record says that something was published, and has no route | says so where it matters |
| **open** | there is a route | the rest of this document |
| **lost or damaged** | the record is empty or not there, but the checkpoint has seen something public, or the entrance is there. Or the record cannot be understood | says which of the two, and names `farcast publish rm <instance> --everything`. Never "nothing is public": until step a, a record that somebody deleted came back as "never published" |
| **not read** | the reader may not (it was granted before P1), a read failed, the record is from a newer farcast, or it is empty and one of the other reads failed | says that it is not known, and why. It names `farcast reader grant` once more, or a newer farcast |

- **"Published" is `there is a route`,** and not "the record is there": `kernel deploy` makes an empty one on every instance. It is not "this machine knows an address" either, because another machine may have published.
- **A checkpoint older than 15 minutes** makes the state "as it was at …", and the renewer's record older than 20 minutes makes a certificate's state the same. Neither is shown as the present. What the renewer was about to do then is left out, and so is its next step.
- **A missing renewer's record is told apart from an empty one.** Until step b `publish check` said "it runs, and has not looked yet" in both cases. Without the record the renewer orders nothing, because it may change it and not make it.

**The warnings are one list, made in one place,** from that look. They are lines of `publish check`: it prints every line, and marks those that all other commands print too. So no two commands say different things about one instance *(settled when step b was built)*. In its JSON such a line has a member `warning`, with the same word that `world` uses for its alert. A line that is *not known* has no such member, and the others print the first of these too (number 8). The list:

1. **Visitors cannot come in.** The site is closed, with the reason, both numbers when the reason is the meter, and what opens it. Or it is open, and no entrance runs or none may send. A site that rests has no lease on purpose, so there only a missing copy counts. TechnoCore writes its checkpoint before each new lease, so "none may send" is true in it as soon as it stands there. When its last look could not list the entrance's Pods, it counts none, and then that is not known. The money beside it is what the month was charged, the same number as in `costs`: what was sent, and for a Pod that is gone also what it may have sent under its last lease.
2. **The site rests** until midnight UTC.
3. **A certificate** has ended, or is near its end. Near its end is when a quarter of the time that the renewer has for renewing is over and there is still no new one. The renewer starts when a third of the lifetime is left, so for a certificate of 90 days that is 22 days before the end, and for one of 47 days 12. Or there is none, and the last order failed; or a rekey takes the old one away soon, and the last order failed. One that was taken away and then waits for DNS cannot be told from one that never was ([backlog](../backlog.md), B307).
4. **The certificate renewer** is not there, has no copy, has been silent for 20 minutes, or its record is missing, beside an open route. The 20 minutes count from its last record, or from when its newest Pod was made, whichever is later. When nobody could read the Pods, it is not known and no warning of this kind. The record outlives the last `publish rm`, so without that every site that opens again would begin with a dead renewer. And one that never comes up has no record at all.
5. **Nobody guards the public side:** TechnoCore is not there or silent, or it has no keys to give a lease with, so there are no new ones. After the 15 minutes the last lease has run out too, and the text says that visitors cannot come in, unless this machine's clock is ahead.
6. **The last `redeploy` did not end.** An entrance runs that does not have the newest keys, for more than 10 minutes. Everything looks well then, and the site closes some minutes after TechnoCore has started again. If it has done that already, there is no lease, and the text says so. When only TechnoCore's own copy of the newest keys is damaged or gone, `publish check` has a note and there is no warning yet ([backlog](../backlog.md), B309).
7. **The record is lost or damaged,** so nobody can say what is public.
8. **It is not known,** with the reason. When several reads failed, the first one stands for all.

**Which commands warn:** `world`, `ps`, `costs`, `usage`, `logs`, `publish check` and the other `publish` commands, `run`, `redeploy`, `kernel deploy`, `kernel confirm` and `storage deploy`. The last three look beside their plan and not inside it, because `install --plan` makes such plans without a cluster.

- `costs`, `world` and `publish check` have them in their report. All others print them on stderr, as `warning: …`, also with `-o json`. `logs` prints them **before** the log, because with `--follow` nobody sees the end.
- The list has one printer. Under `--events` it says each with the code `public_side`, a new one, and no hostname.
- **A look that fails never fails a command that only shows something,** and neither does a lost record. The command prints the warning and goes on. The look has 5 seconds **[guess]**, and then the warning is number 8. `publish check` has no such limit, because the look is its own work.
- **`run` refuses on a lost record.** Today it takes a missing one for "nothing is public" and takes the door out of the site.

## `redeploy`

**The tunnel's part is what it is today, and comes first:** the images, FatLine and Shrike, the wait, and both saves on this machine. Only then does the public part begin. So whatever happens there, the new certificates of the tunnel are in place and noted. A rollout of FatLine that fails ends the command before the record is touched.

### Who reads, and what the operator says yes to

- **The plan takes the look as the reader.** It then binds the namespace's uid, names every published application first, because each restarts, and lists the writes. It says that Services, Secrets and policies are written anew and were not looked at, because the reader may not read them.
- **Where no reader may read,** the plan says "whether something is public was not read". After the yes the writer takes the same look once. If nothing was ever published, that was all. If something is open, the public part is left alone, and the command ends with an error that names `farcast reader grant`. It does not ask a second question for things that the first one could not name.
- **`--yes` covers the tunnel's part alone.** Everything here is newly automated, and such things are never covered by it (AGENTS.md, *Consent*). The writer takes the look, says on stderr what was left as it is, and names the way without `--yes`. The command ends with 0, also when the record is lost or damaged, because it did what it was asked, and a script that renews the certificates goes on working.
- **Bringing back a part that is missing costs money.** A part is missing when its Deployment is not there, or, for the renewer, when it has no copy. The load balancer is missing when TechnoCore's fresh checkpoint says neither `load-balancer` nor `unobserved` for visitors beside an open route. Only then does the plan have a cost fact and the question a price. The balancer has a line of its own only when the tunnel has none: one price covers both.
- **On an instance that never published** the command prints what it prints today, with and without `--yes`. Its plan has two more facts: that something public was looked for, and the namespace's uid. Where no reader may read, there is the sentence from above.

### The three images

They follow the rules and flags of FatLine's: `--embedded`, `--source`, and an image that is kept because the operator built it. They are **noted on this machine right after the push,** as `publish add` does. Without that note the next `redeploy` of the same farcast would find an image of "another version" and refuse, with the tunnel's certificates not renewed.

They are decided only when the plan has a public part. So no refusal about them can stop the tunnel's part of a `--yes`, or of a run without a reader.

On a second machine nothing says which farcast put the running images there. The plan then shows the image that runs, from the record and the Deployments, and the one that takes its place. It cannot say which of the two is newer, and says that.

### When the public part is left alone

In all these cases the tunnel's part is done, the command says what was left and why, and ends with an error, but for the first one and under `--yes`:

| Case | What it names |
|---|---|
| nothing is open now | nothing, when no public part runs and no application has a door. Otherwise what still runs, that it was not updated, and `farcast publish rm <instance> --everything`, which finishes it. It ends with 0 |
| the record is lost or damaged, or not read | what `publish check` names |
| TechnoCore is not there, or its checkpoint is older than 15 minutes | `farcast world`, `farcast kernel deploy` |
| TechnoCore is older than this farcast: something is open, the checkpoint is fresh, and it has **no field** for the lease keys | `farcast kernel deploy`, then `redeploy` again |
| `--fatline-image` when the registry cannot be read | the same command without it |

**This is decided before the record is written,** and again as the writer after the yes. A half-way public part would restart every site now, and once more after the other command.

### The order of the writes

Each write goes out only while the record is still the one that this command wrote, as in `publish`. If a `publish` came in between, the command stops there and says so.

1. **The three images** are pushed, if they are not there. A record that names an image nobody has would break the next `run`.
2. **The route record:** `replaced` goes up by one, and the door's image is the new one, in one write at the version that was read. From here on every `run` uses the new door.
3. **The renewer's record,** made again when it is missing. If a renewer runs then, the command waits up to 2 minutes until it has written into the new one, and only then goes on. It alone still knows which closed applications have a certificate to revoke, and has that in memory. If it does not write, the command goes on and says that certificates of closed hostnames may still be good.
4. **The renewer's way out,** both halves with a new password, as `publish add` writes them: its entry in FatLine's policy first, then its Secret. FatLine already runs in this version, so it can read the policy. After a stop between the two the renewer cannot get out, and `publish check` names `redeploy` for that first.
5. **The renewer,** with the new image and one copy, also when it stood at 0. Beside an open route nobody but farcast sets that number, so 0 means missing. Then the command waits for the new Pod, and names it at the end if it does not come.
   - **The old Pod ends before the new one starts.** So the writer looks first whether the Secret with the account's key is there. If it is not, a renewer that runs is left as it is, because the new one could not start. One that is missing is made all the same, because `publish rekey --account` works only beside a renewer. The end of the command names that, and then `redeploy` again.
6. **The applications, one after the other.** Each is read directly before its own write: only its door changes. Its image and size stay as they are at that moment, and **the number of copies is left out,** so one that TechnoCore stopped stays stopped. First goes the empty certificate Secret with the renewer's right to it, never with data; then the Deployment and the Service. The command waits up to 5 minutes until the new Pod is ready, and compares the application once more.
   - A `run` in these minutes may have deployed a newer version. That one already has the new door, from the record, and counts as done. It is never written over.
   - **The command goes on when one fails,** and names every one at the end. Otherwise one broken application would keep a security fix from all the others. The old Pod serves the site until the new one is ready. So the text says: the old version serves the site, a second copy runs beside it and is billed, Kubernetes may still finish the change, and `run` or `redeploy` ends that.
   - An application that is gone, comes from another repository than the route says, or has a shape that farcast did not write, is skipped and named.
7. **New lease keys** for TechnoCore, the entrance and the meter, TechnoCore's first. **Before that the command waits, for 6 minutes at most, for a checkpoint that shows the record's number from step 2 and is no older than 6 minutes.** TechnoCore writes the number at its next look, and a checkpoint at least every 5 minutes. So it is alive now, and not only 14 minutes ago. If none comes, the command stops here. No key was written, and nothing closes because of it.
8. **The wait until TechnoCore has them.** farcast waits for the hash of the ones that it wrote, for 6 minutes at most: TechnoCore writes its checkpoint at least every 5. **If the hash does not come, the entrance is not replaced,** and the command ends with an error. Which one depends on what it can see:
   - *A look that is newer than the keys still has the old hash:* the old entrance goes on, because TechnoCore keeps the old keys for it. Run `redeploy` again, and do not restart TechnoCore before that. TechnoCore's own words are printed, but only from that look.
   - *There was no look since:* TechnoCore is away. The one that comes back knows only the new keys, and the site closes some minutes later. Run `redeploy` again as soon as `farcast world` shows TechnoCore.
   - *It had no usable keys before:* there is nothing to go on with. Visitors cannot come in until this is through.
9. **The visitors' entrance with its meter:** the new image, and the address and its name from the record. The Deployment is read again right before, and it gets the lower one of the plan's number of copies and this one. So the command never starts more than the plan named. **A stopped entrance stays stopped, and gets the new image too,** because `publish budget` starts it with the image that stands there.
   - **With a copy, it is done when all of this is true,** in a checkpoint from after the rollout: the meter answers, the record's number is right, and every Pod that TechnoCore sees has a lease, at least as many as the wanted copies (for a site that rests, without the leases). The rollout alone proves nothing. The old Pod runs on for a minute and still has its lease, and a new one says "ready" after 3 minutes also without one. The rollout has 8 minutes **[guess]**, and the look after it 6.
   - Without a copy there is nothing to wait for.
   - A site that was closed or resting before, or that TechnoCore closed in the meantime, is no failure of this command. It says so, and what opens it.

**An entrance that is missing** comes back with one copy when the site is open or resting, and with none when TechnoCore holds it closed, or when that is not known. Then `publish budget` starts it. It gets the address of the record. If the balancer comes up with another one, the command says so and ends with an error. It does not close anything.

**An application that has a door but no route** is not touched. Either somebody is opening it from another machine now, or an earlier `add` or `rm` was stopped. The plan says so before the question, and to wait in the first case, because this command would stop that `add`. If nobody is at work, the same `publish add` goes on, or `publish rm` clears it away. `ps` and `world` use the same words.

**Run twice, everything restarts twice.** Each run raises `replaced`. That is also the cure for a part that somebody took over, so the command does not try to find out whether an earlier one was half done.

**What it never does:** it writes neither the counting line's key nor a door's own key, makes no account at the authority, and does not add the account's Secret. It never touches TechnoCore's Deployment, and a test holds that.

### What building it added

*(2026-12-30, step c.)*

- **The public side is read a second time, by the writer, right after the yes** and before the first write of the tunnel's part. If the plan would now be another one, the command refuses and has changed nothing. Without that, the new certificates would be made first, and only then somebody would learn that the plan is out of date.
- **TechnoCore's checkpoint is looked at once more after the images are pushed.** The tunnel's part takes minutes. If TechnoCore stopped in that time, the public side is left alone.
- **One reading has one minute** **[guess]**. A cluster that does not answer the reader does not keep the tunnel from its new certificates.
- **"Left out" has a rule of its own in Kubernetes.** When farcast leaves out the number of copies, the number stays only if somebody else set it, as TechnoCore does when it stops an application. A number that farcast itself set goes, and Kubernetes puts 1. So a stopped application stays stopped, and no command of farcast sets an application to 0. The cluster that the tests pretend did not know this rule. Now it does, so the tests can see a command that starts a stopped application.
- **A skipped application is known before the question.** The plan names it with the reason, and the result lists it.
- **The result has a member `public`** when there is something to say: what was done, which applications have the new door, which were left out, and how the site stands. It is not there on an instance that never published.
- **An error of the public part says first that the tunnel is done,** because that part worked.

**What its review added:**

- **A new entrance that does not start is taken away again,** and the old one is put back with its image and its number. TechnoCore counts the minutes in which a copy of the entrance does not answer, over all copies, and closes the site at ten in one day. A new copy that crashes would have closed a site whose old copy was healthy. The old one is put back only when it served until then, and only when the wait ended, not when nobody could ask.
- **What goes back is what the copy that serves was made from,** its image and its number, and not what the Deployment named before the write. After an earlier run that stopped, the Deployment may name an image that never started. When no copy was ready, nothing is put back, and the text says so.
- **TechnoCore can close the site while the command waits.** To Kubernetes a Deployment without a copy is a finished one, so the wait ends well. The command now says that the new entrance did not start, and puts the old one back **without a copy**. So `publish budget` opens the site with an entrance that is known to run, and not with the new one. The text gives the order, because a second `redeploy` before that would put the new one into the stopped entrance again.
- **Closed for another reason, before the new entrance had started:** nobody knows whether it starts, and that is an error. The old one does not go back then: the new one may be healthy, and it may carry a security fix.
- **Whether the old entrance still serves is read from its own entry in TechnoCore's checkpoint:** its meter answered at the last look, and that look is younger than a lease. The number of leases says less. After TechnoCore has started again it knows only the new keys, and still counts the last lease of the old entrance for some minutes.
- **Every "did not start" rests on a wait that ended.** When the cluster stopped answering, the text says that nobody knows, for the renewer and the applications too. The same after a write that failed half way: the Deployment is read again before anybody says that the old one goes on.
- **A look in which TechnoCore could not list the Pods counts for nothing.**
- **A read that failed says nothing about TechnoCore.** When this machine lost its network for the length of a wait, the command said that TechnoCore does not look any more, and named `kernel deploy`. That would have started TechnoCore again, which then forgets the old keys. Now it says that nobody knows, and why.
- **No message says that the old entrance goes on when TechnoCore is silent.** A lease ends after five minutes and the command waits six. So then visitors probably cannot come in, and the text says what brings TechnoCore back.
- **The load balancer's address is compared every time,** also when the Service was there all along. TechnoCore does not look at the address, so a site that nobody can reach would have counted as open. DNS is right in that case, so the text does not send to `publish check`.
- **After the yes, "could not be read" is not "has changed".** The command keeps the kind of the failure and says that nothing was written.
- **"Today" in the plan is what runs in the cluster.** This machine notes an image when it is pushed. After a run that stopped, the note would have named an image that never ran.
- **A site that TechnoCore closed because of the meter** gets the next step in the result, `publish rekey`, and not `redeploy` once more.
- **The rule that only `farcast publish` writes the route record** has one exception now. Its test lets `redeploy` make one change, the door's image and the record's own number, and nothing else.

### TechnoCore's half

- **The field `lease_keys`.** While something is published TechnoCore always writes it: a hash, or the word `none` when it has no usable set. **Only a missing field means "older than this farcast".** With `none`, `redeploy` goes on and says that this is what it repairs. No other command can: the first draft of this plan sent the operator to `kernel deploy` and back, for ever.
- **The hash** is one function in `concourse/lease`, used by both sides: SHA-256 over the three certificates, in a fixed order, each with its length before it. TechnoCore has a sum already, but a private key is in that one, so it must not be shown. It is taken from the set that TechnoCore **works with**, not from the files. A new one is written at once and not at the next turn.
- **Since when an entrance runs without the newest keys** is a second new field. Warning 6 comes from it. `kernel deploy` says it before its question, because it is the command that would close the site. Where no reader may read, its question comes before anything is read. There the question says that the public parts were not looked at, and warning 6 comes after the yes, before the first write.
- **`public_version` stays 1.** A higher number would make `publish check` say that nobody guards the site.
- **A lost record:** when TechnoCore has worked with a route record before and finds it empty or gone, it names that as a problem. `kernel confirm` refuses to call such an instance "never published", with or without `--public-cost`. `kernel deploy` says when it made an empty record on an instance where TechnoCore has seen one.
- **What building it added.** TechnoCore also keeps the first day on which something was public (`published_since`). Without it, `publish rm --everything` wrote a new record with today's date, and a bill for the days before needed no second amount. And the rule for a lost record is now one: TechnoCore keeps a ledger for the public side from the first record or the first entrance that it sees, and that ledger beside an empty record means that the record was lost. The `publish` commands also look for the entrance's Deployment themselves. `kernel confirm` asks TechnoCore alone. So `publish add` no longer opens a "first" site on an instance that lost its record and its entrance.
- **What its review added.** The time of old keys is kept for each Pod, so a new Pod that never answers does not inherit it. `publish check` no longer says "nothing was ever public" when nobody could ask. `publish rm --everything --yes` no longer says "closed" when it could not know and wrote nothing. `costs` still says "nothing is published now" beside a lost record: that line changed in step d.

## `ps`, `costs`, `usage`, `logs`, and the floor

- **`ps` shows on the application's row where it is public:** `public at https://…`. An application in the record that is not in the list is named below it, because another machine may have deployed it.
- With `--all`, the entrance and the renewer are rows, as today. Their words change: "a protective shutdown scales to zero" is wrong for an entrance that the public budget closed, and for both parts after the last `publish rm`.
- **`costs` names the hostnames** beside the money of the public side. Its line "nothing is published now" comes from TechnoCore's state alone today. It takes the look's answer, so that a lost record and one that was not read are "not known" there. The amount and the lever for "the total is over the limit and applications go on" are there since P2.
- **`usage`** says that visitors' traffic is not in its network part, and where it is. Its help says today that FatLine sees all of an application's traffic. For a published application that is wrong.
- **The floor.** Entrance, meter and renewer join it while there is a route, in `run`'s plan and question, in `storage deploy`, which reads the record already, and in `kernel deploy`, which gets that one read, where its plan reads the cluster. There a limit can be set below what the public parts need. On its other paths the question says that they were not looked at.
  - A record that cannot be read never blocks `kernel deploy`, because other texts name it as the cure. It then says that the public parts are not in the sum. Inside these plans only the route record is read: the stand-in for a cluster in `install --plan` answers nothing more.
  - They are added by these commands and **not** inside `floorFull`: `publish` adds them to it itself, and `install` takes its list of parts from it. The plan of `run`'s fetch does not have them, because it reads no record.
- **The word floor keeps two meanings,** and the texts say which: what the instance costs before any application (`farcast`), and what still runs when everything that may be stopped is stopped (TechnoCore). The entrance is in the first and not in the second.
- **What building it added (step d).**
  - `ps` says for a public application without a row why it has none: this machine does not look into its namespace, the namespace could not be read, or the application does not run there. The last one is a site that nobody can reach.
  - The warning about a limit below the floor has one more branch. TechnoCore closes the public side at 90% of the limit, so a limit can be high enough for all that stands and still close the site. The text tells whether the site would close with no application running, or only with the ones of this `run`. It also says when what runs on after that still reaches the limit. The renewer counts as what runs on, because TechnoCore never stops it.
  - `costs` does not show an old word of TechnoCore as the present, by the same 15 minutes as `publish check`. When TechnoCore could not see the entrance, it no longer says that no copy runs.
  - The question of `kernel deploy` and the one of `storage deploy`, when they come before the cluster is read, say that nobody looked at what is public. After the yes the look is taken and the warnings are printed.
  - `run` also refuses when an application in the namespace has the app's door, the record names nothing, and nobody could read whether the instance has published. Without a door there it goes on with a warning.
  - `storage deploy` goes on when the record is missing. It takes no door out of anything.
  - A route record that somebody deleted looks to the plans of `kernel deploy` and `storage deploy` like one that was never used, because they read nothing else. The look beside the plan knows better, so both commands then say on stderr that the public parts are not in the floor.
  - `ps` names an application that has the app's door while no hostname leads to it, as `redeploy` does.
  - `kernel confirm` looks after it has read its own things, so that a failure there says what it always said.

## `world`, `instances` and the Mac app

**Schema 4, for both documents.** One number serves both today, in Go and in the app. The app refuses every other number, so everything here is one commit: Go, the test documents in both trees, the rehearsal, and Swift.

- **A new section, `public`,** with the states of the others. `never_published` is a reason to skip it, and then nothing else changes in the document.
- **A block `concourse`, not a fifth component.** It is there when something is or was public:
  - the state of the site, the reason, since when, and both numbers after a stop because of the meter;
  - each hostname with its application, and when its certificate ends;
  - the entrance and the renewer, each with its copies and whether its image is the one that this farcast carries;
  - the connections that were accepted and refused since the entrance started.

  In the app, "component" means "a part of every FarCast": the install screens and "4 of 4 running" count them. An instance that publishes nothing would never be whole with five. The app draws Concourse as a card of its own beside the four when the block is there, with the words *visitors' entrance* under it.
- **An application says where it is public,** and the app shows that on its panel and marks its tile. No new kind of line is drawn on the map yet.
- **The new alerts** are the warnings of the look, one kind for each: `public_not_served`, `public_resting`, `site_certificate`, `renewer_down`, `public_unguarded`, `redeploy_unfinished`, `public_record_lost`. Warning 8 is the state of the section and no alert. `public_part_differs` comes on top. When only the total is over the limit, the alert that is there gets other words: applications go on, the amount, and which lever is left.
- **The words when closed** are *visitors cannot come in*, never "Concourse has stopped". The renewer goes on.
- **A part is "not the one that this farcast carries",** and not "older". Two digests only say that they differ. It is said only when this farcast carries its parts and the running one was not put there on purpose from source. It covers the door in each application, the entrance and the renewer, in `world` and in `publish check`. In `publish check` it is a note, and `well` stays true: nothing is broken, and on a second machine with an older farcast it would never be true again.
- **The public address is not in the document.** The rule that `world` carries no address of the instance stays. `publish check` shows it.
- **The renewer's entry in FatLine's policy** is no line of `world`, by namespace and name. Every other entry there is still told. When FatLine refuses something of the renewer, that is still counted, because then certificates cannot be renewed.
- The numbers from the entrance can be anything. They are capped before they are written, because the app reads them as 64-bit numbers with a sign.
- `world` asks no DNS and visits no site. The app reads it again and again.

## `release`

**A cluster that costs money must always be releasable.** So in a terminal and with `--yes` nothing here stops a release: every read has 10 seconds **[guess]**, and what is not known is said. Under `--confirm` a look that comes out differently than in the plan asks for a new plan, and nothing is deleted. That is so with the bucket's count today. A new plan normally goes through at once.

1. **Before the question it takes the look as the reader,** also under `--yes`: the reader needs no consent. "Lost or damaged" counts here as "not read", and never as "never published". Then the question, the plan and the result say that the instance may have a reserved address and hostnames that nobody here can name, and that the project's list of addresses in the console shows it.
2. **What the reader could not read, the writer reads once after the yes,** as it counts the bucket today. It goes on in any case. What it finds goes into the save, the address blocks and the result. It changes neither the plan nor the teardown block.
3. **A look is taken in every run until one was whole.** It is not taken when the record on this machine names no cluster, or when the cloud part is done. A first run that began and was stopped is no reason to skip it: its cluster may still be there.
4. **The question and the plan name what is open:** the hostnames, that visitors lose them, and that a reserved address costs about $0.24 a day until its block is pasted. An open site does not block a release. The hostnames, and whether they could be read, are a fact in the plan and so under its digest.
5. **Before the first delete this machine saves** the address with its name, every open and former hostname, whether these are all, and the account's address. That is the same write that marks the release as begun. What is saved is only added to: "not known" is replaced by a better answer, never the other way round.
6. **The look from before the question serves the whole run:** the plan, the check right before the first delete, and the save. Otherwise an address that only the instance's record names would give the second plan another teardown block than the first, and every `--confirm` would be refused.
7. **Every name that this machine ever showed in a block gets a block that gives it back,** also without a number, and also when the record says "never published": an address costs money from the paste on, and not from the first site on. **The teardown block takes the certificate role back** in the same cases, for an address from the instance's record, and whenever the look says "not read". It removes only what the project really has, so it may name a role that nobody gave. What it does is saved too, so a second run prints the same block.
8. **The address blocks come after the teardown block,** each with a heading and its SHA-256. They are printed even when a hostname still leads there. The block looks for itself, and afterwards nothing knows the address any more.
   - Only the address that the route record names gets hostnames, the open and the former ones together, and only when these are all and its number is known. Every other block gets none, and says in its question that nobody knows them. That rule becomes one function, which `publish check` uses too.
   - The text says that a block may have to be pasted again some minutes later, while the provider still takes the balancer away **[inf]**. When an address is still in use, the block prints what Google says uses it, so that a human can find and delete it.
9. **The DNS records to remove** are listed for every hostname that is known, also when the list is not whole: `A`, `TXT` and `CAA`. A key that somebody stole stays dangerous for as long as the `TXT` record stands.
10. **The account's keys on this machine are erased,** as built. The accounts are not closed first: `release` does not talk to the authority. With the records gone nobody can use such an account for these names.

A second run prints the same blocks, letter for letter. In JSON they are a list, `give_back`, as in `publish check`. The Mac app reads `release_result`, and would drop a member that it does not know without a word. So its half is in the same commit.

**`install --abandon` needs no change:** an instance that was never recorded cannot have been shown the block that reserves an address. A test says so.

## Steps

Each is whole: code, tests, documents, a review, and one commit on the operator's word.

| Step | What | Needs |
|---|---|---|
| **a**, built | TechnoCore: both fields and the lost record; `kernel confirm` and `kernel deploy` for a lost record | the calls steps A4 to A6 on `main` |
| **b**, built | the one look and its warnings; `publish check`: the renewer's missing record, certificates near their end, parts that differ, the block's rule as one function. The commands that print the warnings on stderr come with steps c to f | a |
| **c**, built | `redeploy`, with the texts of `check`, `budget` and `rekey` that send there | a, b |
| **d**, built | `ps`, `costs`, `usage`, `logs`, `run`, `storage deploy`, the warnings of `kernel deploy` and `kernel confirm`, the other `publish` commands, and the floor | b |
| **e** | `world` and `instances` at schema 4, the rehearsal, and the Mac app | b |
| **f** | `release`, with the Mac app's half | b |
| **g** | the sentences in the other documents: the ADR's list, AGENTS.md, the READMEs, the marks in the ADR and in the P3 design for *What this changes*, and P4's new question | all |

**Tests that hold what matters most:**
- `redeploy` stopped after each single write, and then run again to the end. With a `publish` or a `run` between any two writes. With a lost answer to the record's write.
- It never starts what is stopped, also when TechnoCore stops it while the command runs, and never writes to TechnoCore's Deployment.
- TechnoCore's Secret is gone and TechnoCore started again: `redeploy` makes the site whole.
- With the hash that never comes, the old entrance is still there. With a new meter that never answers, the command does not say "open".
- `redeploy --embedded`, and then a plain `redeploy` with the same farcast, is not refused.
- Every plan names every write, and its digest confirms this command alone.
- An instance that never published gets, byte for byte, the output of today from `ps`, `costs`, `usage`, `logs` and `redeploy`, but for the two facts in the plan of `redeploy` and its sentence where no reader may read. So does `release` where this machine knows no address. Another test has one from `publish add --setup-only`.
- The five answers give five different texts in every command.
- `release` stopped after each delete prints the same blocks in the next run. `release --confirm` works on a machine that knew no address before.

**Before P4, after c, with the operator's own yes:** the tests of `concourse/deploy` and of `publish` against a real API server are written and have not run. `redeploy` is the first command that applies all these objects over ones that are in use. What rests on that run: an applied Secret without data keeps the renewer's certificate, and the Service keeps its balancer.

**One more question for P4:** is the balancer of the public class gone after the cluster's delete, with its check and its firewall rule? So far that was seen only for the tunnel's, which is of another class. If it stays, `release` first turns the Service back.

## What this changes

1. **`redeploy` without a granted reader leaves the public part alone** and says so. The P3 design let the writer read the record after the yes and go on. That would restart sites which no plan and no question had named, and the ADR wants them listed first.
2. **`redeploy --yes` does the tunnel's part alone.** The P3 design does not mention `--yes`.
3. **`redeploy` updates public parts only while a route is open.** The P3 design says "on one that has published". What a stopped `publish rm` left running is named.
4. **Concourse is a block and not a fifth component in `world`.** The ADR's sentence that FarCast has five components stays right for people. The app shows a fifth card.
5. **`world` does not show the public address.** The P3 design says that the address stands in the record for `publish check` and `world`.
6. **`world` and `publish check` say that a part is not the one this farcast carries,** and not that it is older (ADR 0026, decision 12). A farcast built from source says nothing.
7. **`connect`, `build`, `kernel meter`, `reader grant`, `storage key rotate` and `storage key pin` do not warn,** and `connect` and `build` do not count the public parts in the floor that they show. The ADR says "every command that reads the instance". These do their own work, and would need the reads for nothing else.
8. **A renewer is silent after 20 minutes.** The P3 design says 30, and `publish check` had 15 until step b. It writes at the first look after 10 minutes, and a look that revokes certificates can take 5, so 15 would now and then call a healthy one silent. `publish rekey` uses the same number.
9. **`release` erases the account's keys and does not ask** (decision 2 above), **and closes no account at the authority.** That is the one exception to "no key goes away before the authority has answered". Both are in the backlog (B304, B305).
10. **The warning before a published application's own storage certificate ends** (ADR 0026, decision 12) comes with the step that renews these, [instance certificates](instance-certificates-design.md) steps 3 and 4. Here it is only the site's certificate.

**What stays open, and is in the backlog:** `redeploy` on a machine without the instance's authority key and in its last 90 days (B242). And two tasks from [the calls between applications](app-to-app-phase-a-design.md) for `publish add` (B306): its question names every application that the opened one calls, and it refuses one that others call. They come before `run` accepts such calls.

## What the reviews found

Six readers mapped the five commands before the plan was written, and a seventh looked for mistakes in the maps. Then three reviewers read the plan, each from one side: what goes wrong while it runs, whether everything is there, and whether it can be built. For each of them another one tried to refute what was found. Of 39 findings none was refuted, and 9 were smaller than reported. A last reader compared this text with all of them and with the code, and found 13 smaller contradictions, which are corrected. Two were called critical:

- **A TechnoCore without keys looked like an old one,** so `redeploy` refused the only repair (*TechnoCore's half*).
- **An address that was reserved and never used would have been forgotten at `release`,** by the table and a test of the plan, although its text had it right.

One finding was a fault in what is built: `publish check` never offered an address back after a regular `publish rm`, because it took a Service without a load balancer for one with it. It is repaired with this plan.
