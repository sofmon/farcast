# A discussion board on farcast.one, and the site as FarCast's sample app: design

Status: proposed 2026-12-24. The operator answered its eight questions the same day, and two more that came out of them (§11). It is written around those answers, and around the ones that followed on 2026-12-24 and 2026-12-25 (§11, *Since then*). Their words of that day about ideas and people came through the session that writes the website, and shape §4. **Steps 1 and 2 of §7 are built, offline** (2026-12-24 to 2026-12-25): the program in [`sdk/go/examples/site`](../../sdk/go/examples/site/README.md), and the owner's helper beside it. Nothing of it has run on a FarCast, its image was never built, the helper has not run against a real `farcast`, and nothing is deployed or published. Steps 3 and 4 are not begun. Prices are list prices for us-central1, read on 2026-12-24 where they are new, and taken from ADR 0025 and ADR 0026 where they are not. Nothing was measured on a FarCast.

*First read at 8f02d10. "ADR 0026" is [the ADR on publishing an application](../adr/0026-publishing-an-application.md), which the operator accepted in part on 2026-12-24. Its decision 15 is the kind `form`, written after this design asked for it. The parts of FarCast's public side have the same names here as there. The website's pages were read as they stood on 2026-12-24, uncommitted, in another worktree. [inf] marks our own conclusion, which nobody has tested.*

*Brought up to date on 2026-12-25, by the operator's decision of that day (§11, *Since then*). Two marks show where something is otherwise than this design first said. **As built** is the program: its [README](../../sdk/go/examples/site/README.md) has the details. **In the ADR** is ADR 0026's decision 15, which is the newer text on the form's rules.*

---

## 1. What was asked, and the short answer

On 2026-12-24 the operator said that they would probably add a discussion board to farcast.one that keeps its discussions in DataSphere, so that the website is "the sample application for anyone that wants to run and try FarCast". People should bring ideas and discussions, not pull requests, because AI made execution cheap.

**What was decided:**

- **The site opens when people can write on it,** and not before. Until then they write by email.
- **Anybody can write under a name they choose.** Whoever wants to come back under it lets their phone or browser save a password that the site made. From then on it is filled in for them. Nobody thinks up a password, and there is no email address. One post a day. They may change their name. Whoever acts in bad faith can be made to wait longer.
- **The operator reads every post before others see it.** Later, a job of AllThing sorts the new ones once a day.
- **Nobody can shut the others out by flooding the board.** The visitors' entrance counts forms for each internet address, and tells nobody whose they are. New people get one try, and a pile of their own.
- **The sample is a copy of farcast.one,** all its pages and the board.
- **An idea is kept apart from the person who had it.** FarCast does not write down whose idea a feature was, and no claim to an idea may bind it.

**What this design adds:**

- **The board does not need ADR 0026's kind `app`.** It needs one small form: no cookie, no login, no upload, no live connection. The operator agreed to a small kind of its own, `form` (§9).
- **A post's name in storage is its day and its writer's mark.** So a writer has one place a day, and the rule needs no counter (§5).
- **Removing a post and taking back an idea are two things,** also in storage. What a writer agreed to is kept in a place of its own, without their text (§4, §5).
- **The copy is what anybody gets by default.** Naming Sofmon as the maker takes a file of its own that only farcast.one uses (§8).

**What the first decision costs is time.** Before the site opens, these must be done: publishing up to ADR 0026's walk, the kind `form`, the board, nine legal answers, two keepers, and the country the posts are stored in.

---

## 2. What is true today

Checked in the code and the documents.

| Fact | Where | What it means for the board |
|---|---|---|
| An app can read, write, list and delete through the Go SDK. Since 2026-12-24 `farcast.StoragePrefix()` tells it where its own part of storage is | `sdk/go/storage.go` | Enough. Other languages have no SDK yet |
| The last writer wins. There is no protection against two writers | `datasphere/README.md`, *The encrypting Store* | Write each object once and do not change it (§5) |
| An app runs as one copy, but **during an update two run for a moment** | `planck/translate/workload.go` sets no update strategy, so Kubernetes' default applies [inf] | "One copy" is not a promise that there is one writer |
| Listing returns names only | `sdk/go/storage.go` | What the board must sort by has to be in the name |
| Storage forgets its keys when both key-holding copies restart. It is then locked until the operator or a keeper unlocks it | ADR 0008 | The board must say *locked*, never *empty* |
| An app's certificate for storage lasts 90 days, and only a new `farcast run` renews it. After that the SDK reports *unavailable*, not *locked* [inf] | `fatline/internal/crypto/crypto.go:45`, `sdk/go/storageclient.go` | A site nobody updates loses its board after 90 days |
| **Nothing limits how much an app may store,** and TechnoCore does not count storage | `datasphere/keyholder/server.go`, `farcast costs` | The board needs limits of its own, and FarCast should have one too (§9) |
| Storage has no bin and no older versions. FarCast makes no backups | `datasphere/README.md`, the site itself | Good for removing a post. Bad for a mistake |
| The operator can put files into an app's storage and take them out: `farcast storage cp` | `farsight/cli/README.md` | Approving needs no new way in |
| `farcast run` can take a manifest from any folder of a repository: `--manifest` | `farsight/cli/internal/cli/run.go:244` | A copy can be run straight from FarCast's own repository |
| **No command opens a private app in a browser,** and the map does not show app pages yet | the command list; ADR 0021 decision 5 | Today somebody who runs the copy could not look at it without giving it a public address |
| `website/one/` has farcast.one's `farcast` file and its Containerfile, and the server program is in `sdk/go/examples/site` (since 2026-12-24). `website/` has no `farcast` file for a copy. The repository has no `LICENSE` | the folders | The last two are still needed |

---

## 3. How to begin

These were compared:

| | How people write | What it needs | What it proves about FarCast | Result |
|---|---|---|---|---|
| **A. Pages in the repository** | By mail. We write the conversation into the site | ADR 0026's `pages` | That a site can be public. Nothing about storage | Refused. A post stays in the public Git history for good, also after its writer wants it gone |
| **B. Read here, write by mail** | By mail. We put the post into storage | `pages`, storage, a small server program | An app with real content in locked storage | **Built first, and tried.** The site does not open with it |
| **C. A mirror of GitHub** | On GitHub, with an account there | `pages`, one approved outside service, a GitHub token | That an app reaches one service and no other | Refused, see below |
| **D. The form** | Here, in the browser. Shown after a person has read it | The kind `form`, limits, the legal answers | That strangers can write into a FarCast without telling it who they are | **Opening day** |
| **E. Accounts** | Here, after signing in | The full kind `app`: cookies and logins | Logins | Not planned. A name and a saved password do what a board needs |

**Why C is refused,** in one line: the operator wants email only until the board works, and nothing on the site that leads to GitHub but the link to the code. There is more against it: people need an account there, and the ideas page is written for people who do not program. GitHub's terms (section D.5) let other users show a post *within GitHub*, and do not mention another website, so we would need each writer's yes anyway. And it would show that a conversation about FarCast lives with somebody else.

**A trick we do not use.** ADR 0026's `pages` lets a search box work, and a board could be built on that: the text of a post would travel in the address. Then strangers would write into the instance through a rule made for reading, and a mere link could post something. We wait for `form`.

**On the same hostname, in the same app.** The operator spoke of a board "embedded in" the site. The other way is a hostname of its own, such as `board.farcast.one`, and so a second app:

| | Same hostname, one app | A hostname of its own, two apps |
|---|---|---|
| Cost a month | nothing more | $4.74 more (its Pod $3.70, its door $1.04) |
| If the board's program has a fault | the pages are away too | the pages stay |
| Where strangers can send something | one address of the site | nowhere on the site itself |
| If somebody uses up the visitors' budget | both close | **both close as well:** they share the entrance, its speed and its budget |
| For a copy | one app, one address | two apps, two addresses, two certificates |

**We take one app and one name.** The one real gain of the other way is that a fault in the board cannot take the pages down. It can be changed later: the board's files are copied as in §5, *Moving*, and the old addresses lead to the new ones.

---

## 4. Who writes, and who answers for it

### A name, and a way to come back

*Decided by the operator on 2026-12-24, after a try with Apple's Passwords app.*

**What is asked:** a name of the writer's choice, the text, and a tick under three sentences (*What a writer agrees to*, below). Somebody who has written here before also sends a username and a password, which their phone or browser fills in. Nothing else.

1. **The first post needs no setup.** Otherwise we lose people before their first sentence.
2. The page that answers says: *"Do you want to write again as Ana, or take this post back later? Let your phone or browser save this. If you lose it, nobody can give it back to you, and we cannot either."* It shows a username and a password that the site made, and one button. The browser then asks whether to save them. They also stand there as text, for whoever keeps such things elsewhere. The page is shown once. Whoever skips it loses only the way back.
3. **From then on the browser fills both in.** Taking a post back and blocking work the same way. This part of the form is apart from the one for new people, so nobody thinks that they need a password to begin.
4. **The username is the name they began with and the mark,** such as `ana-k7f2m9`. So no name is ever taken, and it need not be secret.
5. **The name may change, the mark does not.** The mark stands beside each name. Readers can see that "Ana" and "Ana K." are one person, and that another "Ana" is not. Old posts keep their old name.
6. **One post a day for each writer,** counted by the calendar in UTC. A post that was refused or taken back counts too.
7. **A writer can be told to wait.** The operator gives a day before which they may not write: a week, a month, or for good. They are told that day when they try. It ends by itself.

**As built:** a mark is 4 to 16 small letters and digits (the operator, 2026-12-24). The site makes marks of six characters, out of 32 that do not look alike. The owner's own mark is `farcast`. It is longer than those, so the site never makes it for a visitor.

**The password cannot be guessed.** It has 24 characters in four groups, drawn at random by the program from 32 letters and digits that do not look alike. That is 120 bits, or about 10^36 possible passwords. With 10,000 in use and one try a second, a hit would take far longer than the world is old. It is also above the 112 bits from which NIST's rules no longer ask for a salt or a limit on tries (SP 800-63B, read 2026-12-24). So the board needs neither, and no stranger can lock a writer out by trying.
- **Nobody can choose their own,** because people choose guessable ones, and use them elsewhere. A leak here can hurt nobody anywhere else.
- The board stores a fingerprint, not the password. Whoever steals the storage or the copy on the Mac cannot get back to it. A plain fingerprint is enough for a random password, so checking one costs the small Pod nothing.
- The mark is drawn separately and says nothing about the password.
- The password is never part of an address, and never written to the log. The page that shows it is never kept (`no-store`).

**Tried on 2026-12-24, in the iPhone simulator with iOS 26.0.** The form with both filled in, one press on the button, and Safari asked *"Save Password?"*. One tap saved both. On the way back Safari offered the entry by itself, with *"Fill Password"*. Filling it in was not tried to the end, because the phone asks for its passcode there. *Not tried:* a real iPhone, the Mac, other browsers, and whether the entry reaches a second device. The walk does that (§7).

### When the password is lost, or somebody else has it

Whoever has it can write as that person and take their posts back. The browser fills it in only on the true site, so a false copy does not get it that way.

| What happened | What the writer can do |
|---|---|
| **Somebody else has it,** and the writer still has it too | Block it, at once and alone, in the same form. From then on nobody can write or take back with it. That is final. They write as somebody new, with a new mark |
| **It is lost** | Write as somebody new. Nobody can bring the old password back, the operator included. The old posts stay under the old mark |
| **It is lost, and somebody else uses it** | Write to us and name the mark. The operator looks at what waits and decides |

- **A thief can block it too.** That is better than letting them write, and it ends the matter.
- **Nobody gets a writer blocked by asking for it.** Without the password, a request proves nothing, and could come from somebody who wants another person silenced. The operator decides from the posts.
- Because every post is read first, a thief shows nothing to anybody. The worst they can do by themselves is take the writer's posts back.

**What this cannot do.** Anybody can write as somebody new each time. So one post a day, and the longer wait, hold people who care about their name here. **Somebody in bad faith loses only the mark.** Three things make that bearable:
- nothing is shown before the operator has read it;
- the board takes at most 100 posts a day from new people, all together;
- half of the places for waiting posts are kept for people who already have a post on the board. So a flood shuts out newcomers for a while, and not the people who are talking. *That alone is not enough,* hence *When somebody floods the board*, below.

To really shut somebody out, the board would have to know who they are. That is the price of not asking.

**What the operator learns:** the name, the text, the mark, and the time. Not the address, because ADR 0026 stops it at the visitors' entrance. The page shows the day, not the minute.

**What Google learns, and the form must say so:** it carries the connection. It sees the visitor's internet address, how much they sent and when, and right after that a new object of about that size in storage. **So it can probably tell which address wrote which post** [inf]. Filling every post up to one size would not hide it, because the time gives it away.

### When somebody floods the board

*Asked by the operator on 2026-12-24, and decided the same day: all four ways below.*

**The gap.** With only the limits above, one person with a small script needs under two minutes a day. At one form a second they take all 100 places for new people, and no newcomer can write until midnight UTC. If they go on sending, they also use up the door's limit for all visitors together (§9, no. 5), and then nobody can write at all.

**It cannot be prevented completely** while a person may write without telling anybody who they are. It can be made hard for one person, and pointless for everybody else. The aim: a flood of posts shows nothing, costs cents, takes the operator one action, and does not shut out people who already write here. (A flood of plain traffic is another matter. ADR 0026 says what that can cost, and no form changes it.)

| Way | What it stops | What it costs |
|---|---|---|
| *Chosen* | | |
| **A. Count for each internet address, in the entrance** | One person with a script at one connection | An addition to ADR 0026: the *counting line*, on which the door asks the entrance. People behind one address share its number. Somebody who changes addresses gets round it |
| **B. New people get one try** | Saving up passwords for a bigger flood | Nothing |
| **C. New people in a pile of their own** | Work for the operator | One more view in the helper |
| **D. New people only by mail, while a flood lasts** | All of it | A newcomer has to write a mail on those days |
| *Not chosen* | | |
| A link by mail for every new person | Little. Whoever owns a domain has as many mail addresses as they like | A mail company, which was not chosen |
| A picture puzzle, or a sum that the browser works out | Simple programs. Not one written for this board [inf] | A script, or another company. Puzzles also shut out people who cannot see them |
| A small payment | Nearly all | A payment company, and the writer's name with it |

**Why all four.** A alone is not enough, because a VPN gives out new addresses for a few euros. B, C and D alone leave the two minutes.

**A. How to count without anybody learning more.** A visitor passes two parts of Concourse, the public side of a FarCast (ADR 0026). On the website Concourse is *the public door*, and FatLine is *the private door* (the operator, 2026-12-24). The *visitors' entrance* sees the internet address and not the form, because everything is encrypted. The *app's door*, a small container in the app's own Pod, sees the form and not the address. That is on purpose, and it stays:
1. Somebody sends the form to farcast.one, like any page of the site.
2. The door sees that it is a form. It asks the entrance: *count one for this connection.* It names the connection by the number of the port it came from, which both of them see anyway.
3. The entrance knows the address behind that connection. It counts, and answers only *fine* or *too many*.
4. **Five a day for each address,** a first guess. Every form counts, also the one that saves the password. Opening the form counts nothing.
5. The door passes *too many* on to the board. The board then accepts posts only from people who already have one on it. Taking back and blocking go on for everybody. New people get their text back, with *"Too many new people wrote from your network today. Try tomorrow, or send us a mail."*
6. The door's limit for all visitors together gets two parts, one for forms that got the answer *too many*. So one address can no longer close the form for the others.
7. If the entrance does not answer, the door treats the form as *too many*. People with a post on the board go on writing.

- To fill the 100 places, somebody then needs 20 addresses, every day. And they still have nothing to show for it.
- The addresses stay in the entrance's memory, as a fingerprint under a key that changes every day. Nothing is written down, and a restart begins at zero. Today the entrance needs them only for as long as its limits on connections and speed do, so the lawyer should know (§10, no. 5).
- It works better here than on most sites. ADR 0026's cheaper network carries only the older kind of address (IPv4), of which nobody has many for free. If that changes, the entrance has to count whole blocks of addresses.
- **Its price** is that the entrance and the door need this protected counting line between them, which ADR 0026 does not have. Nobody has tried it. It costs nothing more a month [inf].
- **What it could give away:** a door that somebody took over could use up the share of one connection and then ask about another. So it could find out whether the two come from the same address, but not which address that is.

**In the ADR,** since then: it has the counting line, in its decision 15, which is not built. Two things are otherwise than in the seven steps above. The entrance answers *fine*, *too many* or *unknown*, and the door passes the last two on in the header `Farcast-Too-Many`, as `limit` or `unknown`. After `unknown` the board asks somebody new to try again in a minute, and not tomorrow. And a form may be 64 KiB, not 16 (§9, no. 3).

**Why the form has no name of its own.** For a few hours of that day this design sent it to `write.farcast.one`, so that the entrance could count by the name alone. But the name of a site travels unencrypted. Google, and the network the person is on, would have seen that they opened the form. The operator asked why it needs a second name. It does not, and one name is also better for saved passwords and for copies.

**B. New people get one try.** A new writer may have one post waiting. It can send the next one only when the first was let through. If the first is refused, the writer begins as somebody new. Without this rule, somebody could collect passwords for weeks and use them all on one day.

**As built:** a writer is *known* while a post of theirs can be read on the board. Somebody whose only post was removed or taken back is new again. Of the 100 places a day for new people, each person uses one who got a password that day, or who wrote that day and has no post on the board, wherever their post lies by now.

**C. A pile of their own.** The helper shows people with a post on the board first, then the new ones, with texts that are alike together. A whole pile can be thrown away in one go. Then it was not read, so the agreements go with it.

**As built** (2026-12-25, by the operator's decision of that day): the helper throws away the posts it counted, and no others. Each goes in the same `farcast storage rm` as what its writer agreed to, the agreement first, 100 posts to a command, which is as many as the board lets into that pile. So no agreement is left in storage without its post, where nothing would find it again. A post that came into the pile meanwhile stays, and the helper says how many did.

**D. While a flood lasts,** the operator closes the form for new people. The helper puts one small object into storage (§5), and the board follows within five minutes. People with a post on the board go on writing. The form tells newcomers to send their first post by mail, which they may do anyway. The operator puts it in and answers with a username and a password. The board does not store the address.

**Also, against simple programs that fill in every form they find:** a field that people do not see and that must stay empty, and a time in the form, so that a form sent within a few seconds is refused. Neither stops anybody who means this board.

### Other ways to know a writer

The operator looked at all of these on 2026-12-24. They first chose a long code to keep by hand, then had the idea of a number from an authenticator app. The try with Apple's app decided it. The others stay here for whoever asks again.

| | The writer | If it is lost or stolen | Who learns what | What it needs |
|---|---|---|---|---|
| **Chosen: a password from the site, kept by the phone** | presses a button and "Save" | On a new phone it is there if the browser copies its passwords, as Apple's does. Lost is lost. Stolen can be blocked | Nobody learns anything | Nothing more |
| **1. A number from an authenticator app** | scans a QR code, and then writes with a username and a number that changes every 30 seconds | A number that somebody has seen is worthless after a minute | Nobody learns anything | One key from which the board works out everybody's numbers. See below |
| **2. The password, and mail by hand** | may write to us once, from their own address, naming their mark | They write again from that address. The operator gives the same mark a new password | Only the operator, and only for those who want it. The addresses stay in the mailbox and on the Mac | One more question in the helper on the Mac |
| **3. A link by mail** | types their address with each post, and presses a button on the page behind the link | Their mailbox is the key. Whoever can read it can write as them | **The company that sends our mail learns the address of everyone who writes here, and when.** We need to keep only a fingerprint of it | See below |
| **4. A passkey** | uses their face, finger or device lock | Usually comes back with the person's Apple or Google account [inf]. It works only on the true site, so a false one cannot take it | We keep a public key. Nobody else learns anything | A script on one page. The site promises none today |
| **5. Signing in with Google, Apple or GitHub** | presses a button | That company helps them | That company learns who writes here | Cookies, so the full kind `app`. Refused |

**Why not the number.** It was the operator's own idea, and it was tried in the simulator that day:
- Apple's app says *"Choose a password to add this verification code"*. **It does not save an entry while the password is empty,** and it takes neither the website nor the username from the link. So the number alone would mean three things to type, one of them an invented password.
- With a password from the site it works: two more taps, and the number was right. But then the password already does the job. The number would only help somebody whose password was stolen. For one post a day that the operator reads first, that is little, and it costs a second step and one key that opens everybody's entry.

**What the link by mail needs.** FarCast sends no mail today, and the site says so. Google blocks the ordinary way out for mail (port 25) and advises a mail company. So farcast.one would name its first outside service, and hold a password for it. It works without a cookie: the writer sends post and address, gets one mail, and presses a button on the page it leads to. Only then does the post wait to be read. The button is there because some mail programs open links by themselves [inf]. Strangers could make our site send mail to people who never asked, so it needs limits of its own: one mail a day for each address, and a number for all together. NIST's rules do not accept email as proof at a login, only to confirm an address.

**What it solves, and what not:**
- *Losing the way back:* yes. So does 2, and 4 mostly.
- *Bad faith:* hardly. A new address costs a minute.
- *Telling somebody that they have an answer:* **only an address can do that.** This is the one good reason for mail.

**What the choice means.** A person can write here without telling anybody who they are, and the board needs nothing that FarCast does not have. In return, a lost password is lost, and the board cannot tell a writer that somebody answered. No address is collected for getting a password back either (way 2).

**It can be changed later** without touching the old posts. A post carries only the mark, and not how its writer proved that the mark is theirs.

### Ideas apart from people

The operator's principle of 2026-12-24: *"If we want the purest idea we need to separate the idea form the person."* FarCast does not write down whose idea a feature was. The board may still show who took part in a conversation, for whoever likes history. So:

- **A post shows a name of the writer's choice, the mark and the day.** Nothing else about them. The name may be made up, and the form says so.
- **There are no** points, ranks, counts of posts, best answers, "started by" or "idea by" lines, and no page that lists what one person wrote. **As built** (2026-12-27): the conversations stand in the order of how lively they are, by the operator's wish of that day. That measure is about a conversation and no person, and no page shows the number.
- **A conversation is not named after its first post or its writer.** The operator gives it a short title when they let the first post through, such as `photos-for-five`. That is also its address.
- **Nothing leads from a feature or a decision back to a post or a person.** A conversation does not say "this was built from here" either, because that is the same link from the other end.
- **The operator's own name appears nowhere,** not on farcast.one and not in a copy. What they write on the board stands under "FarCast", and nobody else can use that name. In a copy it is "the owner", unless the owner's file says otherwise. Whether the law asks for a person's name somewhere on the site is open (§10, no. 2).

### What a writer agrees to

No claim to an idea may bind FarCast. So nobody can send a post without agreeing to this. The words are a proposal for the lawyer:

> *Everyone may use the ideas in this post, FarCast included, for ever.*
> *They are mine to give: not patented as far as I know, not my employer's, not somebody else's.*
> *I can have this post removed. The ideas in it stay free.*

- **Where it sits:** in the form, right above the button, with a tick to set. It is there **every time,** and not only before the first post. The site has no script and cannot know who is writing until the form arrives. And each post then stands on its own agreement. At one post a day that is little to ask.
- Without the tick nothing is stored. The form comes back with the text still in it.
- **What is kept as proof,** in a place of its own (`agreed/`, §5): the day, the mark, the version of the sentences, and a fingerprint of the text. No name, no text, no address. All versions of the sentences are in the public repository.
- **What it can show:** somebody who claims an idea from a post has to show that the post was theirs. Their password leads to the mark, and the same mark stands on the agreement [inf].
- **What it cannot show:** who the person is. Whether such a tick is worth anything in law, and against what, is open (§10, no. 1).
- **By mail,** the operator asks for the same yes before they put a post in. The mail is then the proof. It holds an address, so it says more about the writer than the board does.

### Removing a post is not taking back an idea

- **Removing** deletes the text: from the board, from the copy on the Mac, and from the program's memory. It happens at the writer's wish, because the law asks for it, or because the operator decides so.
- **It does not touch the agreement.** What was built from the idea stays, and so do other people's posts about it.
- Whoever takes a post back reads: *"Your post is gone. The ideas in it stay free, as you agreed when you sent it."*
- **A refused post keeps its agreement too,** because the operator has read it. A post that runs out unread takes its agreement with it.
- How long the proof may be kept after the post is gone is open (§10, no. 5).

### Reading, removing, limiting

- **Every post is read by the operator before anyone else sees it,** also from people whose earlier posts were fine.
- **They decide on the Mac,** not on the public site. A small helper beside the site's builder fetches what is waiting and asks for each: show, refuse, later, and whether the writer must wait. At the end it uploads and deletes, through `farcast storage cp` and `rm`, which ask once each. There is **no administrator login on the internet**, and so none to break into. **As built:** the helper lives beside the program and not beside the builder, in `sdk/go/examples/site/helper`, because the two share the formats of what is in storage. It believes nothing that it has not read back: `farcast` answers a no to its own question with *Aborted.* and no failure.
- **What is shown is what was read.** The Mac uploads the text the operator saw. Nothing that changes on the server in between can slip through.
- **Later, in the map.** Once the map can open an app's page (the tile-ingress ADR), the same list belongs there, as buttons.
- **Taking back.** With the saved password, a writer removes their own post at once, waiting or shown. The text is deleted. Where others could already read it, a line stays: *"Taken back by the writer."* Whoever did not save it writes a mail, and the operator decides. **As built:** the form asks for the day of the post, because a writer has one post a day.
- **Refused posts are deleted at once,** and posts that wait for 30 days as well. The form says both.
- **Plain text only.** No pictures, no formatting, and an address in a text is not a link. That takes away most of what spam is for, and most ways to attack a reader. The program also forbids scripts on these pages altogether, which is stricter than the door.
- **Mail stays** for whoever prefers it. The operator puts such a post in, with the writer's yes and the name they want. The mail address never goes into the file.

**Limits, all first guesses:** five forms a day from one internet address, 4,000 characters a post, 40 a name, 200 posts waiting (100 of them for known writers), 300 accepted a day, 100 of them from new people, 10,000 shown. When a limit is reached the form says which, and when it opens again. Captchas are refused: they need a script, and most tell another company who visits.

### Later: a job that sorts, once a day

When AllThing runs (ADR 0025, from its step 6.3), the site asks for one task: `casual`, once a day, private. An open model inside the FarCast reads what is waiting and puts a note beside each post: *idea, question, experience, advertising, names another person, needs an answer soon, like this other one*. The operator then finds them in piles.

- **It sorts. It does not decide.** ADR 0012's rule is that a model's output never authorises an action. So it shows nothing, refuses nothing, and makes nobody wait.
- A post can contain text that is meant to steer the model. The worst that does is a wrong pile.
- The posts stay in the FarCast. No public model gets them.
- It suits the board's rhythm: a person writes once a day, the job sorts once a day, and the operator reads once a day.
- It costs more than the rest of the board together (§6). Below some ten posts a day it hardly saves time [inf].

### Summaries, and the liveliest first

**As built** (2026-12-27), by the operator's request of that day:

- **The page of all conversations and the page of each one begin with a short summary,** written by an AI. The first shows where people want FarCast to go: at most six goals, found in the 20 liveliest conversations. A goal is what several conversations have in common, also where they are about different things, and its text can lead into them. The second is at most five points, a topic and a sentence or two each.
- **AllThing does not run yet, so nothing in the FarCast can write them.** Until it does, the operator gives the posts to an AI of their choice, by a file that the helper writes, reads the answer and lets it through like a post. The file holds only posts that everybody can read, without names and marks. Only FarCast's own posts are marked as such, so that an answer is not taken for a wish. The posts that wait are never in it.
- **When the daily job runs, it can write them too.** The rule above, *it sorts, it does not decide*, was made for posts that wait. Whether a summary of posts that everybody can read may go up before a person has read it is not decided. The page says today that a person read it.
- **A summary names the posts it was written from and is shown only while all of them stand on the board.** Otherwise a post that its writer took back would live on in it.
- **How lively a conversation is** comes from three things: how many posts it has, how many people wrote them, and how long ago. A post counts 1, a person 2, and both count half after a week. The order changes only when somebody writes or a post goes.

**Who answers for it:** the operator, as Sofmon. Everything shown was let through by them. What that means in law is open (§10).

---

## 5. How posts are stored

**One object for each post, written once.** All of them lie in the app's own part of storage, `app/farcast-one/web/`:

```
board/waiting/known/<post>    sent, not yet read, from somebody who has a post on the board
board/waiting/new/<post>      sent, not yet read, from somebody new
board/shown/<title>/<post>    read and let through
board/gone/<post>             taken back, refused, removed or run out: no text, only the day and the reason
board/quiet/<mark>/<day>      this writer may not write before that day
board/writer/<mark>/<time>    the fingerprint of the password that this mark belongs to, or "blocked"
board/sorted/<post>           the daily job's note (later)
board/closed-to-new           while this exists, only people with a post on the board can write
board/summary/<time>          where the whole board wants FarCast to go (§4)
board/summary/<title>/<time>  the main points of one conversation (§4)
agreed/<post>                 what the writer agreed to: no text, no name (§4)
```

- **`<post>` is the day and the mark,** `2027-01-12-k7f2m9`. **So each writer has one place a day, and nothing has to be counted.** If a form is sent twice, or two copies of the program take one at the same moment, there is still one post. The operator's own posts carry a number as well, because they may write more than one.
- `<title>` is the short title that the operator gives a conversation. It holds nobody's name or mark.
- **`agreed` is written before `waiting`,** so no post is without its agreement. It is not part of `board/`, and removing a post does not reach it. The one exception is a post that nobody read, because it ran out or was thrown away with its pile: then both go. The helper checks that the text it shows the operator is the one that was agreed to.
- A post is a small text file: a few lines (name, mark, time, title of the conversation) and then the words. It can be read without FarCast.
- **`gone` beats `shown`, and `shown` beats `waiting`.** This settles the races between the app and the operator's Mac without a lock. If a writer takes a post back while the operator lets it through, both objects exist, and the post stays hidden.
- To let a post through, the Mac writes `shown` first and deletes `waiting` second. If it stops between the two, nothing is lost, and the next run cleans up.
- For a writer who must wait, the latest day counts. To end the wait early, the operator deletes the object.
- Under `board/writer/<mark>/` the latest counts, and the older ones stay. So an old agreement can still be traced to the password of its day, also after that was blocked. A mark never gets a second password today. The layout leaves room for it, in case another way to know a writer is added (§4).
- After 30 days the program deletes from `gone` whatever was never shown. It forgets a password's fingerprint once neither a post nor an agreement names its mark. **As built,** it deletes six things by itself, at most every six hours and only after somebody looked at the board: the text of a post that is gone; a summary that was written from one, or that a later one replaced; a post that waited 30 days unread, with its agreement; the note of a post that was never shown, 30 days on; such a fingerprint, two days after it was made; and a wait that has ended. The two days are there because the board counts the people who began today by their fingerprints.
- **As built,** a note under `gone` also names the conversation, but only where others could already read the post (the operator, 2026-12-24). That is how one line stays in its place. A note that names none leaves no line.
- Before it takes a post, the program looks for that writer's post of the day in both parts of `waiting`, in `shown` and in `gone`. Otherwise somebody who was new in the morning and known by noon could write twice.
- New people have a part of `waiting` of their own, so the helper can throw the whole pile away with one `farcast storage rm -r`. It deletes the agreements that belong to it after that. **As built** (2026-12-25): not so. That order could leave an agreement in storage for good: after a no to the second command, and for a post that came in after the pile was counted. The helper names each post it counted, with its agreement before it, in one `farcast storage rm` for every 100 posts (§4, *C*).
- There is no list or counter as an object of its own. Two writers would overwrite each other there.

**Reading.** The program loads everything into memory when it starts, and answers from there. It looks for changes when somebody visits, at most every five minutes. 10,000 posts of 2 KB are about 20 MB, which fits into a standard app. TechnoCore never enlarges a published app (ADR 0026), hence the limit of 10,000.

**What a visitor sees when storage does not answer:**

| What happened | Reading | Writing |
|---|---|---|
| All well | Everything | Works |
| Storage is locked, and the program kept running | Everything the program still has in memory, with *"as of 14:05"* | The form is closed. If storage locks while somebody is sending, their text comes back in the page, with *"not stored, please keep a copy"* |
| Storage is locked, and the program was started again | *"The conversations are locked away. They are not lost. They come back when the storage is unlocked."* | Closed |
| The 90-day certificate has ended, or storage cannot be reached | The same, without the promise that it is only locked | Closed |
| A limit is reached | Everything | Closed, with the reason and the mail address |

The program says *"Nobody has written yet"* only when storage has answered and the list is empty. The rest of the site works in every row.

**Two keepers are part of the board.** Without them it can stay locked for as long as the operator sleeps or travels. Google may update its machines as often as every week, and a keeper looks every 15 minutes.

**A copy, by hand, on the Mac,** once a week and after every removal. Shown posts never change, so a plain copy that skips what it already has is complete:

```
farcast storage cp -r --skip-existing one:app/farcast-one/web/board/shown  ./board/shown
farcast storage cp -r --skip-existing one:app/farcast-one/web/board/gone   ./board/gone
farcast storage cp -r --skip-existing one:app/farcast-one/web/board/quiet  ./board/quiet
farcast storage cp -r --skip-existing one:app/farcast-one/web/board/writer ./board/writer
farcast storage cp -r --skip-existing one:app/farcast-one/web/agreed       ./agreed
```

(`one` stands for the FarCast's own name, which may not begin with `farcast-`. `farcast-one` is the name in the site's `farcast` file.)

- What was written since the last copy can be lost, and a password blocked since then would work again.
- What waits is not copied: nobody has agreed to show it, and it is gone within 30 days.
- After each copy the helper deletes from the Mac what is in `gone`. **An old copy could otherwise bring back a post that somebody took back.** For the same reason a restore puts `gone` back first.
- The copy lies unlocked on the Mac. The texts were public. The fingerprints, the waits and the agreements were not.

**As built,** the copy is one command of the helper, `copy`. It fetches `board` and `agreed` into a folder of the operator's, by default `farcast-board/<instance>` in the home folder, and never into the repository. Three things are otherwise than above:
- **The same folder is where the operator reads.** So it also holds what waited at the last fetch, with its text, until the next fetch. Those texts were shown to nobody.
- **Every fetch takes out of the folder what the board has forgotten,** and not only the texts of what is in `gone`. It goes by the program's own rules (above): a wait that has ended, the note of a post that was never shown, and a fingerprint that nothing names. What the writer of a post agreed to stays in the folder only while storage has it, unless others can read the post or could.
- **A fetch never deletes a post from the folder because storage lacks it.** So the folder still has the board when storage has lost it. Whoever restores a board uploads the folder before the helper runs against the emptied storage.

**Moving to a new FarCast.** Every FarCast has its own keys, so the files are unlocked on the Mac and locked again:
1. Close the form, and make a last copy.
2. On the new one: deploy storage, then `farcast run`. **The app must have run once before anything is uploaded.** Its part of storage is made by that run, and files uploaded earlier land where the app cannot see them.
3. Upload `agreed`, `gone`, `quiet` and `writer`, and `shown` last.
4. Publish, and point the address at the new one.

The passwords that people saved keep working, because the fingerprints move too, and as long as the site keeps its name. Nobody has tried any of this, or timed it for thousands of small files.

---

## 6. What it costs

| A month | |
|---|---|
| FarCast, the site's app and the visitors' entrance (ADR 0026) | $86.25, the same as without a board |
| The keyholder, `datasphered`: the program that holds the keys to storage | $0 more. Its $7.39 is in that figure already. **In the ADR:** a website that uses no storage needs no keyholder, and then costs $78.86. So on a FarCast that would run without storage, the board is what the $7.39 is paid for |
| Storage: 10,000 posts of 2 KB | less than 1 cent |
| Looking for changes, every five minutes all month: 1,000 posts / 10,000 posts | 4 cents / 44 cents |
| Writing, at the limit of 300 posts a day | about 15 cents |
| **The board** | **cents, below $1** |
| Two keepers | $0 at the cloud. Two devices of the operator's that stay on |
| **Later, the daily job** (ADR 0025's figures) | **about $12:** a GPU once a day $5 (about $3 on Spot), AllThing's gateway $3.70, the disk with two models $3.09 |

- Google asks $0.02 a month for a GiB, $0.005 for 1,000 writes or lists and $0.0004 for 1,000 reads.
- **TechnoCore sees none of the board's cents.** That is acceptable only because the board limits itself. A faulty app could write without end, and nothing in FarCast would stop it.
- **The dearest part is a person's time.** At two minutes a post, 20 posts a day are 40 minutes.
- The cost limit that farcast.one needs, about $107, does not change for the board. With the daily job it becomes about $120 [inf].

**The visitors' budget.** The board is part of the same app, so it has no budget of its own. It shares the $10 with the site:
- A page of the board is about 30 KB for a reader who has already loaded the style and the picture. $10 is then some 3 million pages.
- Whoever uses the budget up closes the board together with the site. Then nobody can write either.
- What strangers *send* is not in the budget, with or without a board. The form's own limits keep posts small. They do nothing against a flood.

---

## 7. What has to be built

**One program,** for farcast.one and for every copy. It is written in Go, with the standard library and the SDK, and does three things:
- it serves the finished pages, as any web server would;
- it puts the conversations into the site's own frame, which the builder writes as one more file. No script, as on the rest of the site. **As built:** the file is `website/frame.html`, and the program does not start without it;
- it keeps the board.

**Where it lives:** `sdk/go/examples/site`. The SDK's examples are the natural place for a sample. The SDK has no dependencies, and `./check.sh` already covers that module. The repository keeps its rule of one Go module with one exception. `website/` gets two small folders, one for a copy and one for farcast.one (§8), and keeps the words. The one for farcast.one is there, `website/one/`. The one for a copy comes with step 3.

```yaml
name: farcast-one
apps:
  - name: web
    containerfile: website/one/Containerfile
    context: .
```

It names no outside service, so the running site can contact none.

| In this order | Needs |
|---|---|
| **1. Reading.** The program, the storage layout, the locked states, uploading by hand. *Built offline, 2026-12-24* | Nothing new. Offline, then on a FarCast that is not public |
| **2. Writing.** The form, the password made by the site and the page that lets the browser save it, one post a day, the waits, the limits, one try and a pile of their own for new people, the switch that closes the form to them, the helper on the Mac. *Built offline, 2026-12-24 to 2026-12-25* | Nothing new offline. In public: ADR 0026 up to its walk, with the kind `form` and the count in the entrance |
| **3. The copy.** The owner's file, the page *Try it on your own*. *Not begun* | §8 |
| **Opening day** | 1 and 2, the nine legal answers, two keepers, an app's certificate renewed without a new `run` (or a `run` every two months), and the new sentences (§12) |
| **4. The daily job** | AllThing's step 6.3, which is not built |

**What of steps 1 and 2 was never run,** by 2026-12-25: anything on a FarCast; the image; the helper against a real `farcast`; the form behind the public door; and a password saved by a real phone, or by any browser but the one in the Claude app. What the two steps set aside is in [the backlog](../backlog.md), from B250 on.

**The smallest board that is good enough to open with:**
- read the conversations, begin one, or add to one;
- a name and the tick; a password from the site to come back; one post a day; blocking; the limits, with all four ways against a flood;
- the operator reads first, on the Mac, and can remove a post;
- the pages for locked, unreachable and full;
- a mail address to report a post, and the weekly copy.

**If it must be smaller still,** two things can wait. Taking a post back in the form: a mail does the same. And making a writer wait: nothing is shown unread anyway.

**What can follow after opening:** the copy and *Try it on your own*; the daily job; approving in the map instead of on the Mac; a feed; a search over the conversations. None of them changes how posts are stored.

**Tests, offline:** all five rows of the table in §5, against a pretended storage; the races (take back while letting through, stop between the two writes, one writer twice on one day through two copies of the program); that a refused or withdrawn post still uses up the day; that a wait holds and ends; that a blocked password can neither write nor take back; that a password has its full length, is drawn from the system's random source, is shown once and is never one that a person chose; that new people cannot take the places kept for known ones; that somebody new has one try, and that after *too many* an address can still send posts from known writers, take back and block; that a pile thrown away leaves neither texts nor agreements; that closing the form to new people leaves it open to the others; that a locked storage never reads as an empty board; that hostile text comes out as text; that no password, name or text reaches the log; that no post is stored without its agreement, and that removing a post leaves the agreement and none of the text; that no page counts, ranks or lists a person's posts.

**The walk** joins ADR 0026's P4, because it needs the same paid FarCast. **In the ADR,** there are two walks since, and this is the second: between P4 and P5, on a fresh instance with storage, the form and the board. Lock the storage while reading and while writing. Remove both key-holding copies. Update the app while posting. Save a password on a real iPhone, on a Mac and in two other browsers, come back with it, and look for it on a second device. Check that one form counts as one in every browser, and that opening the form counts nothing. Flood the form from one address while somebody writes from another. Take the copy, and move the board to a second instance. It is billable, so it is asked for first.

---

## 8. The site as the sample app

**What a person runs,** on a FarCast they have:

```
farcast run my-farcast github.com/sofmon/farcast --manifest website/farcast
```

It comes straight from FarCast's own repository, so there is one source and nothing to keep in step. The review says that it wants no outside service and costs about $3.70 a month. To change it, they make their own copy of the repository, edit a page, and run that.

**What they see:** all of farcast.one, with an empty board that is theirs. They can write on it **at once**. The owner comes by the private way, which passes neither the visitors' entrance nor the app's door, so the form works before the copy is public. Their own posts need no password and no approval.

**The risk of a full copy** is that they end up with a second farcast.one and nothing of their own. So one page is added, *Try it on your own*. On farcast.one it says how to start a copy. In the copy it lists six things to do, each of which shows one promise:
1. Write something, start the app again, and find it still there.
2. Lock the storage with `farcast storage seal --hold`, and read what the board says. Unlock it.
3. Look into the storage on Google's own website: scrambled names, no words.
4. See what the app was told about you: the page prints everything it received from your browser.
5. Change a page, and run it again.
6. Open it to the internet, under an address of your own.

**How a copy avoids naming Sofmon as its maker.** Two things are kept apart: *who makes FarCast*, which is Sofmon and stays true in every copy, and *who runs this site*.
- **There are two `farcast` files.** `website/farcast` makes a copy, and is what anybody finds. `website/one/farcast` makes farcast.one. Both use the same pages and program, each with its own **owner's file**: who runs the site, how to reach them, and its address on the internet.
- **An empty owner's file is fine while the copy is private.** Its foot then says: *"A copy of farcast.one, on somebody's own FarCast. Sofmon makes FarCast and does not run this copy."*
- **It is not fine in public.** The program answers a public request only if the owner's file names somebody, a way to reach them, and the very address that was asked for. Otherwise the visitor gets one plain page: *"This site is not ready yet."* This also stops farcast.one's own file from working anywhere else. It needs the door's `Farcast-Public` header and the hostname, both of which ADR 0026 already passes on.

**What reads differently in a copy:**
- the foot, and all of *About this website*, which is written from the owner's file;
- *Where to write*: "This board belongs to this copy. To reach the people who make FarCast, go to farcast.one";
- the three sentences above the button. They come from the owner's file, because the owner of a copy asks for themselves and not for FarCast. A public copy without them keeps its form closed;
- a line at the top of each page: these pages are as of such a day, "we" on them are the makers of FarCast, and today's are on farcast.one. Copies grow old, and nobody updates them;
- a note for search engines that the original is on farcast.one.

A test builds the copy with an empty owner's file and with a made-up one, and fails if a page calls Sofmon the maker of the site or shows our contact address.

**What has to be true before the copy is offered:**
- the `LICENSE` file. MIT asks that its text stays with the code, and asks nothing of the pages;
- **an answer about the picture.** The sky behind every page is the app's wallpaper. No record in the repository says where it came from, or that it may be given away. Until somebody knows, a copy gets a plain sky drawn by the style sheet;
- whether a copy may show the star and the name FarCast (§10, no. 10);
- an app's page that opens in the map. Otherwise trying the sample needs a bought address;
- one trial on a fresh FarCast by somebody who has not seen it before.

The site need not wait for these. Until they are true, the card *Later, on your own* stays as it is.

---

## 9. What the board asks of ADR 0026

For the session that owns that ADR. The operator agreed on 2026-12-24 that it gets a small kind, `form`, instead of going straight to `app`. Its *Revisit when* says: *"Write the rules for `app`, and meter bucket storage first."* The second half holds for `form` too.

**In the ADR,** decision 15 has answered this list, and is the newer text on the form's rules. The list stays as what was asked. Where the ADR decided otherwise, the item says so.

1. **Name a kind between `pages` and `app`:** `form`, everything `pages` has, and one short form. No cookies, no login, no upload, no WebSocket. Cookies are what makes `app` hard, and a board can do without them.
2. **`POST` only on paths that the operator names** when opening the route. For farcast.one that is the form's one address, which takes all three: writing, taking back, and blocking a password. **As built,** it is `/board/write`. Everywhere else `GET` and `HEAD`, as now. An ordinary web form can send nothing but `GET` and `POST`, so no other method is needed.
3. **One kind of body,** an ordinary web form without files (`application/x-www-form-urlencoded`), 16 KiB at most. The door takes it in whole, within 10 seconds, before it calls the application. It need not understand it. **In the ADR:** 64 KiB. In such a form a Cyrillic letter takes 6 bytes and a Chinese character 9, so the board's own 4,000 characters can need 36 KB.
4. **Only from the site's own pages.** The door refuses a form that another site sent, by the browser's `Origin` header. The site must then not ask browsers for `no-referrer`, because with it they send `Origin: null` even to the site itself (the Fetch standard, read 2026-12-24).
5. **A limit in the door for all visitors together,** for example one form a second and ten at once. Above it, 429 with a plain page. Forms that got the answer *too many* (no. 6) get a smaller limit of their own, or one address could close the form for everybody.
6. **A limit for each visitor, counted in the entrance.** *Decided by the operator on 2026-12-24.* The entrance sees the address and not the form, and the door sees the form and not the address. It stays that way:
   - For every form, before it calls the application, the door asks the entrance to count one for the connection it came on. It names the connection by the entrance's own port number, which it sees already [inf]. The entrance answers *fine* or *too many*, and nothing else. **In the ADR:** or *unknown*.
   - Five a day for each address, a first guess. The day ends at midnight UTC.
   - The door does not refuse above that. It tells the application by a header, `Farcast-Too-Many`, and removes the same header if a visitor sent it. The application decides what it still accepts. **In the ADR:** the header says `limit` or `unknown`.
   - **The two talk on a line of their own, the *counting line*. The entrance opens it, not the door.** Its NetworkPolicy lets it reach the doors already. The application's Pod then needs no new way out, and the entrance no new way in.
   - The counting line crosses Google's network, so it is encrypted, and each side accepts only the other's exact certificate, as with the lease in its decision 10. The application shares the Pod's network with the door and could take a port first. How is for that ADR.
   - The entrance reads messages from a Pod that strangers write to. So a message has a fixed size, and the entrance limits how many it takes. A door may ask only about connections that lead to itself.
   - If the counting line is down, the door treats every form as *too many*. **In the ADR:** and the header then says `unknown`, so that the application can ask the visitor to try again in a minute.
   - The addresses stay in the entrance's memory, as fingerprints under a key that changes every day. Nothing is written down, and a restart begins at zero.
   - Two other ways were refused. With a daily number for each address, the door could tell which visits belong together. With a second hostname for the form, the entrance could count connections, but the name in the TLS greeting would show the cloud and the visitor's network that somebody opened the form.
   - The Standard network tier carries IPv4 only. With IPv6 the entrance would have to count blocks of addresses.
7. **Close writing alone, quickly.** One command that turns the form off within a minute, restarts nothing and leaves the pages open. It is the last thing to reach for in a flood of posts, after closing the form to new people (§4). The counting line could carry it to the door [inf]. **In the ADR:** `farcast publish form --close`, which takes about two minutes [inf]. While the form is closed, the door answers every form itself, with 403.
8. **What the publish question says:** strangers can store text in this application, whoever opens it answers for what it shows, and FarCast does not check posts.
9. **Three signs the application can trust.** `Farcast-Public` stands on every public request, forms included. `Farcast-Too-Many` (no. 6) comes from the door alone. The sign of the private way, once the tile-ingress ADR defines it, is always removed by the door. The hostname that was asked for keeps reaching the application, because a copy of the site checks it (§8).
10. **A form is never sent twice.** Neither the entrance nor the door may repeat a `POST` when a Pod is being replaced. An answer to a form is never kept (`Cache-Control: no-store` passes), and the redirect after a form (303) works. **In the ADR:** FarCast never sends a form twice, but the visitor's browser can, and Chrome did so by itself in a test. **As built,** the program expects that: a writer with a mark has one place a day, and the form of somebody new carries a number that the program made and remembers.
11. **A limit on what an application may store,** in bytes, objects and writes a day. The keyholder refuses above it, and `farcast costs` shows it. Asking the application to limit itself is no guard. This belongs to DataSphere and TechnoCore, and must come before any kind that stores.
12. **Paths.** Refuse `form` on a hostname that carries paths: another application's page there could read what a visitor types, the password included. Whether a hostname that *once* carried paths must be refused too is for that ADR, since `form` has no cookies. **In the ADR:** it is refused too. farcast.one stays one app.
13. **The 90-day certificates** (its *What must be true first*, 3). This must include the certificate an application shows to storage, because farcast.one depends on storage from its first day.
14. **Tests and the walk:** a form while the Pod is replaced; one with too large a body; one sent very slowly; one from another site; a flood that hits the door's limit while others read; a sixth form from one address; a flood from one address while somebody writes from another; a restart of the entrance, which begins the count at zero; the counting line cut; a visitor who sends the header of no. 6 themselves.
15. **The order of its phases.** P5 is farcast.one, and the site now opens only with the form. So `form` must be built, and be part of the walk (P4), before P5. **In the ADR:** `form` comes between P4 and P5, and after it a second walk with storage, the form and the board.

**What the board does not ask for:** cookies, the visitor's address, uploads, live connections, scripts, or a longer list of headers.

**Who decides what.** `form` comes earlier than the draft plans for `app`, so these are needed soon:

| For the operator | Answer, or default |
|---|---|
| May strangers write into a FarCast through a small kind of its own? | **Decided: yes** (§11, no. 8) |
| Does it come before farcast.one opens? | **Follows** from §11, no. 1 |
| Is there a limit for each visitor (no. 6)? | **Decided: yes,** five forms a day, counted in the entrance (§11, no. 10). Even the door never learns who somebody is |
| How much may an application store (no. 11), and what happens then? | **Confirmed: 1 GiB** (§11). *Default for the rest:* a command changes it; above it, writing is refused and reading goes on |
| May a flood of posts close writing by itself (no. 5, no. 7)? | The door refuses above its limit. Closing the form to new people, or to everybody, is the operator's command |

| For the session that owns ADR 0026 | For DataSphere and TechnoCore |
|---|---|
| The rules in the door: 1 to 5, 9, 10. The count in the entrance, and the counting line: 6. The commands and the question: 7, 8. Paths: 12. Certificates: 13. Tests, walk and order: 14, 15 | The limit on storage and what `farcast costs` shows of it: 11 |

---

## 10. Legal questions, all open

Nothing here is an answer. They are for somebody who knows the law where Sofmon is registered. **The site opens only when the first nine are answered.**

1. **What can the three sentences of §4 achieve?** For the text of a post, for the idea in it, and for patents: the writer's own, their employer's, and those of others. Does a tick without a real name bind anybody? Do we need more, so that no claim can stop FarCast? What of a post or an idea that comes by mail, also before the site opens?
2. What must the site say about the names and texts it shows, how long it keeps them, and how somebody has them removed? Must a person's name stand on the site? The operator does not want theirs there.
3. Which duties does the EU's Digital Services Act, or another law, put on a board like this, run by a company of this size? For example a contact point, a way to report a post, reasons for a refusal or for making somebody wait, or rules for the board.
4. Does it change our responsibility that a person reads every post *before* it is shown?
5. What does data protection law ask for: a legal ground, a privacy statement, an agreement with Google? Is the saved password enough to show that a post is one's own? What of somebody who did not save it and asks for their post to be removed? How long may we keep the fingerprint of a password that is blocked or must wait? May we keep the proof of an agreement when its post is removed, and for how long? Does it matter that a model sorts the posts, or sums up the ones that are shown? And that until AllThing runs, the shown ones go to an AI outside for that? May the entrance remember until midnight, in memory alone, how many forms came from an internet address?
6. **In which country may the posts be stored?** The bucket lies in the region of the instance. Another region means another instance, so **this one must be answered before farcast.one is installed.**
7. What about posts by children, and posts that name other people?
8. Which posts must be reported to somebody, or kept, instead of deleted at once?
9. Under which terms do people write? May others copy the conversations?

**Before a copy is offered:**

10. May a copy of the site show the name FarCast, the star and the picture, and on which terms?

The legal name, the postal address and the contact address are blanks on *About this website* already.

---

## 11. The operator's answers, 2026-12-24

| | Asked | Answered | Where |
|---|---|---|---|
| 1 | May the site open with conversations to read, while people write by mail? | **No. It waits for the form.** This design had recommended yes | §3, §7 |
| 2 | Does a person read every post before it is shown? | **Yes.** Later, with AllThing, a job once a day processes and classifies the messages | §4 |
| 3 | What does the board ask of a writer? | **A name and a code of their own that they use again.** With it they may change the name. One post a day for each code, and a longer wait for bad faith. *The code has since become a password that the site makes and the phone keeps (no. 9)* | §4, §5 |
| 4 | What does a stranger get as the sample? | **A copy of farcast.one.** This design had recommended a small site of three pages | §8 |
| 5 | Does opening wait for the legal answers? | **Yes, all nine** | §10 |
| 6 | Is a copy by hand on the Mac enough? | **Yes** | §5 |
| 7 | Which two devices are the keepers? | **To be decided before opening.** On Linux, `farcast` has to be built from source for now, because its release for Linux is parked. The Mac alone is not enough, because it sleeps | §5 |
| 8 | Does ADR 0026 get a small kind `form`? | **Yes.** The session that owns the ADR writes it | §9 |
| 9 | How does the board know a writer? Asked by the operator, after the eight | **By a password that the site makes and the phone or browser keeps. No number, and no email address.** Before that, on the same day: a long code to keep by hand, and a number from an authenticator app, which Apple's app did not take without a password | §4 |
| 10 | How do we stop one person from filling the queue as somebody new each time? Asked by the operator, after the eight | **With all four ways:** the entrance counts five forms a day for each internet address; new people get one try; they have a pile of their own; and the operator can close the form to them while a flood lasts. **The form stays on farcast.one:** a second name for it was in this design for a few hours, and went after the operator asked why | §4, §9 |

**How we read two of them.** They said that the job "processes and classifies". We take it that it sorts, and that they still let each post through themselves (§4). They said that a writer can post once a day. We take a day as a day of the calendar in UTC, and count refused posts too.

**Said the same day in the website's session,** and built in here: people write by email only until the board works; an idea is separated from the person who had it; nobody's claim to an idea may bind FarCast or endanger it. Questions 1, 2 and 5 of §10 grew after the operator's answer that all nine come first. We take it that the answer covers them as they stand now.

**Confirmed the same day, after this design was changed:**
- the board stands on the same hostname and in the same app as the pages (§3);
- the tick comes at every post (§4);
- the agreement is kept when a post is removed, without its text, if the lawyer agrees (§4);
- an application may store 1 GiB (§9). *That there is no limit for each visitor was confirmed with it, and changed by no. 10.*

**Added by the operator with that:** what a writer uses must not be guessable, and a writer can have it blocked (§4). We read the second as *their own*. Somebody else's is the operator's decision.

**How we read the ninth.** "Yes, no number" was the answer to: *let the site make a password that the phone saves, and leave out the number?* The operator had said no to a password a little earlier. That was about one that people choose, and nobody chooses one here. Two things are this design's: the first post needs no setup, and the username is the name and the mark. No address is collected for getting a lost password back. Mail stays what it was: a way to send a post, to report one, or to ask for one to be removed.

**Still to come, all before opening:** the two keepers (no. 7), the nine legal answers (§10), and what is left for the operator in the table of §9.

**Since then.** These came through the session that directs the tracks. The words in quotes are the answer the operator chose.

| Day | Asked | Answered | Where |
|---|---|---|---|
| 2026-12-24 | May the SDK tell an application where its own part of storage is? | "Add the call to the SDK". It is `farcast.StoragePrefix()` | §2 |
| 2026-12-24 | May a note under `gone` name the conversation a post stood in? And is a mark 4 to 16 small letters and digits? | "Yes to both" | §4, §5 |
| 2026-12-25 | Throwing a pile away can leave what a writer agreed to in storage for good. Is that fixed now? | "Yes, fix it now" | §4, *C*; §5 |
| 2026-12-25 | Who brings this document up to date with what was built? | "The site program's session" | the note under the title |
| 2026-12-25 | What do visitors read as the board's name? | "Conversations" | §12 |
| 2026-12-25 | Where does it stand in the bar at the top of every page? | "A title of its own" | §12 |

**On 2026-12-27 the operator asked the website's session for five things,** which are built. They first asked for the summary of all conversations as one text, saw it that day, and changed it: one paragraph cannot hold what matters in many conversations.

| Asked | Built | Where |
|---|---|---|
| Three stops at the head of the list and of each conversation, the first a short summary by an AI | Summary, Conversations or Posts, and Write | §4, *Summaries* |
| The summary of all conversations shows where the community wants FarCast to go: at most six goals that reach over several conversations, with links into them | One to six panes, three in a row (two or four stand in pairs, so that no row ends with a hole), between an opening and a closing one, written from the 20 liveliest | §4 |
| Pages, with a closing element that is there with one page too | 12 conversations or 20 posts to a page | the program's README |
| The form spreads over a wide screen | The post at the left; what the writer agrees to and the way back in at the right; the button under both | the program's README |
| Hot conversations first, by how recent the posts are, how many people discuss and how many posts there are | As described in §4 | §4 |

---

## 12. Sentences on the website that change

The rule in `website/README.md` is that the site reads as on its opening day, and it opens with the board. So the second column is written before it opens, and nobody ever sees the first.

| Page | Today | On opening day |
|---|---|---|
| **Bring an idea**, *Where to write* | "Where to write, today and later" | "Where to write" |
| | "We want to build that and have not begun. Until then, please send us an email." | "So here is one, and you can write on it." |
| | "Write to us. You need no account and no form." | **On the board.** "Choose a name and write. You need no account and no email address. If you want to come back under that name, we make a password for you, and your phone or browser keeps it. One post a day, and we read each before others see it." |
| | "Later, on this site" … "A discussion board that everyone can read and write on" | **By email**, for whoever prefers it: "Tell us whether we may show it, and under which name." |
| | "Later, on your own" … "We would like this site, with its board, to be the sample app you try FarCast with: start a copy, and change it." | Stays until a copy was tried on a fresh FarCast. Then: "This site, with its board, is the sample app …" and a link to *Try it on your own* |
| | "An email is not a discussion" … "We read it, but nobody else can add to your idea, or disagree with it. That is what the board is for, and there everyone will read what you write." | **Public means public.** "Everyone can read what you write, under the name you choose. We read it first, so it can take days. Google can probably tell which internet address it came from." |
| the same, *Attribution* | "the discussion board we plan is to show who talked about what" | "the discussion board shows who talked about what" |
| | "send an idea only if everyone, FarCast included, may use it for ever" | "write down an idea only if …" Add: "The form asks you to agree to that. You can have your post removed later, but not the idea." |
| the same, *From a conversation* | "You tell us, and we ask, and doubt, and add what others told us." | "You write, and others ask, and doubt, and add their own stories. So do we." |
| **About this website** | "The pages are plain files, sent by a small program that runs as a single copy in one place." | "The pages are plain files, and the conversations come out of locked storage. One small program sends both, as a single copy in one place." |
| | "If something on these pages is slow, or away for a moment, you are seeing one of the limits we write about." | Add: "Sometimes the conversations are locked while the rest works." |
| | "The program behind the pages gets the page you asked for, and not your address, your browser or where you came from." | Add: "If you write, it also gets what you typed." |
| | "From the size it can probably tell which page it was." | Add: "If you write, it can probably tell which post was yours." |
| | nothing yet | "When you send something, the public door counts it for your internet address until midnight. It keeps that in memory only, and tells the board nothing but whether too much came from there." |
| | "There is no form, because a form would have to store what you write." | "Ideas and questions belong on the board. Its form stores what you write, because that is what it is for." |
| | "One address for everything: questions, support contracts for companies, a mistake on these pages, or misuse of something that runs on this address." | Add how to report a post |
| | nothing yet | What is kept of a post, of a password (only a fingerprint) and of what the writer agreed to, for how long, what to do when the password is lost or stolen, how a post goes away, and that refused posts are deleted at once and waiting ones after 30 days |
| **Opening an app to the internet** | "Good for reading, not yet for logging in" | stays |
| | "Logins, and forms that send something in" | "Short texts from visitors" moves to *Works today*. Logins stay |
| **From code to a running app** | "It is not told who the visitor is, and gets no cookies, no posted forms and no uploads." | "… no cookies and no uploads. A short form reaches it only at the address you name." |
| **What you can run** | "Public sites with logins, forms or uploads" | "Public sites with logins or uploads" |
| **What works today** | "Pages to read, no logins" | "Pages to read and short texts to send, no logins" |
| | "Logins, forms and uploads." | "Logins and uploads." |
| **Home** | "So far for pages people read, not for sites with a login." | "So far for pages people read and short texts they send, not for sites with a login." |
| **What the cloud sees**, visitors | "Each one’s internet address, the name of the site, the time and the size of what they got." | "… and the size of what they got and sent." |

**New pages:** the board, and *Try it on your own*. When the daily job runs, the board's page says that a model inside this FarCast sorts new posts, and that a person decides.

**Since 2026-12-27** the board's pages say that an AI wrote the summary and a person read it, and the form says that an AI outside the FarCast may sum up what is shown. *About this website* does not say it yet. The sentence in the form changes when AllThing writes the summaries.

**These stay true, and must:** no cookies, no list of visitors, no script, nothing from elsewhere, "Nothing of ours but ordinary copies" in the browser, one app and one copy, no backups made by FarCast, about $86 a month, and *What is FarCast?*, which names only logins.

**Beside the pages:**
- `website/README.md`: *Rules for the pages* says "no forms". From then on: one, on the board.
- `website/build/main_test.go`: `TestNothingFromElsewhere` refuses `<form`, and stays as it is, because the builder's pages have none. The board's pages come from the program and get the same test there, with one form allowed. `TestLinks` learns the board's address.
- `website/build/site.go`: the board gets a line, and a place in the bar and in the foot. The foot's *"Made by Sofmon …"* comes from the owner's file. *Decided on 2026-12-25: visitors read the board as "Conversations", and it gets a title of its own in the bar.*
- `website/docs/launch.md`: *When the discussion board opens* should lead here. Its *To write here* names the kind `app`, and the decision is `form`. The nine legal answers, the keepers, the region and the 90-day certificate join the things that must be true.
- `AGENTS.md` says of farcast.one that it is "an actual FarCast instance". That stays.

---

## 13. Not decided here

- **Telling a writer that somebody answered.** It needs an address, so the board does not do it (§4, *Other ways to know a writer*). A feed that a reader's own program can fetch needs none, and fits `pages` [inf].
- **Other languages.** The posts may be in any. The frame is English.
- **Who reads posts besides the operator.** The helper works from any machine that may write to the instance. A right to read posts and nothing else does not exist.
- **What happens at 10,000 posts.** Old conversations could become plain pages of the site. That is years away, or a sign that it went well.
