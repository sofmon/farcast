# site: the website of farcast.one, with its discussion board

One program for farcast.one and for every copy of it. It is also FarCast's sample application: a real site whose pages are plain files and whose conversations come out of locked storage. It is written in Go with the standard library and the SDK, and nothing else.

**State.** Steps 1 and 2 of [the board's design](../../../../docs/design/discussion-board-design.md) (section 7), *Reading* and *Writing*, are built and tested offline, against a pretended storage and a folder on one Mac. Nothing here has run on a FarCast, and the image has not been built. The form has not met the public door it is written for (ADR 0026, decision 15, which is not built). No phone, and no browser other than the one in the Claude app, has been asked to save a password from it.

## What it does

| | |
|---|---|
| **Serves the finished pages** | The folder that [`website/build`](../../../../website/build) writes, as any web server would. It reads the folder once, when it starts, and answers from memory |
| **Puts the board into the site's frame** | `/board/` lists the conversations, the liveliest first, and `/board/<title>/` shows one. Both begin with a short summary and end with the form or the way to it. Both stand in the bar and the foot of every other page, with no script. The frame is a file the site's builder writes for the board |
| **Reads the board from storage** | Through `farcast.Storage()`. It reads everything once and then looks for changes when somebody visits, at most every five minutes |
| **Takes what visitors write** | One form, at `/board/write`. A post waits in storage until its owner has read it. Nobody else sees it before that |

It listens on port 8080 on every address and needs no Linux capability. It writes no line to the log for a request, and nothing of a post or a writer ever: no name, no text, no title, no mark, no password and no name of an object. The log gets numbers and conditions.

Beside it is [`helper`](helper), the program its owner reads the waiting posts with, on their own machine.

## Look at it on this machine

From the repository's root:

```bash
go -C sdk/go run ./examples/site -site ../../website/site -board /tmp/a-board -listen 127.0.0.1:8080
```

Then open `http://127.0.0.1:8080/board/`. `-board` names a folder that stands in for storage, laid out as the application's own part of storage is. The form writes into it, and the program deletes from it what a board must not keep. [`testdata/board`](testdata/board) is a small board to look at or to copy from. It holds a file named `read-only`, and a folder with that file takes no write and no delete: to try the form, copy the folder without it.

To read what was written, as the owner:

```bash
go -C sdk/go run ./examples/site/helper -folder /tmp/a-board read
```

- **To see the board locked,** put a file named `locked` into the folder. A program that is running goes on showing what it has, says since when, and closes the form. One that starts then says that the conversations are locked away.
- **To see it out of reach,** name a folder that is not there.
- **To only look,** put a file named `read-only` into the folder. The form then answers that nothing was stored.
- **Without `-board`,** on a machine that is no FarCast, the pages are served and the board says that it cannot be reached.

A post that the owner lets through appears within five minutes: that is how often the program looks.

## What is in storage

Everything lies in the application's own part of storage, which for farcast.one is `app/farcast-one/web/`. The names and the formats are in [`internal/boardfile`](internal/boardfile), which this program and the helper share.

```
board/waiting/known/<post>    sent, not yet read, from somebody who has a post on the board
board/waiting/new/<post>      sent, not yet read, from somebody new
board/shown/<title>/<post>    read and let through
board/gone/<post>             taken back, refused or run out: no text
board/quiet/<mark>/<day>      this writer may not write before that day
board/writer/<mark>/<time>    the fingerprint of this mark's password, or that it is blocked
board/closed-to-new           while this exists, only people with a post on the board can write
board/summary/<time>          where the whole board wants FarCast to go, written by an AI
board/summary/<title>/<time>  the main points of one conversation, written by an AI
agreed/<post>                 what the writer agreed to: no text, no name
```

`<title>` is the short title the owner gave the conversation, in small letters, digits and dashes. It is also its address: `photos-for-five` is shown as *Photos for five* at `/board/photos-for-five/`. `write` cannot be a title, because the form has that address. `<post>` is the day and the writer's mark, `2027-01-12-k7f2m9`, so a writer has one place a day and nothing is counted. The owner's own posts carry a number as well, `2027-01-13-farcast-1`.

A post is a small text file. Four lines name it, an empty line follows, and then come the words:

```
name: Ana
mark: k7f2m9
time: 2027-01-12T14:05:33Z
title: photos-for-five

The words, as plain text. An empty line begins a new paragraph.
```

A post that waits is written the same way. Its title is the conversation it was added to, or empty where it begins one. The others are a few lines each:

```
board/gone/<post>             day: 2027-01-16
                              reason: taken-back
                              title: photos-for-five

agreed/<post>                 day: 2027-01-12
                              mark: k7f2m9
                              sentences: 1
                              text: sha256:9f2c…

board/writer/<mark>/<time>    password: sha256:5b1e…        or        blocked: yes

board/summary/<time>          posts: 2027-01-12-k7f2m9 2027-01-13-farcast-1

                              One goal: People want [one place](photos-for-five) for it.

board/summary/<title>/<time>  posts: 2027-01-12-k7f2m9 2027-01-13-farcast-1

                              What is asked for: One or two sentences about it.
```

- **An object is written once and never changed.** So the program fetches each post a single time.
- **Gone beats shown, and shown beats waiting.** This settles what happens when the program, a second copy of it and the owner's machine act at the same moment, without a lock.
- **Under `board/writer/<mark>/` the latest counts,** and a block is final.
- **A note under `gone` names the conversation only where others could already read the post.** That is how one line stays in its place: *Taken back by the writer.* A note that names no conversation leaves no line, whatever lies under `shown`: a writer may take a post back while its owner is still reading it, and the owner's upload then comes after the note. Nothing of such a post becomes public, and its text is deleted.

## The order, the pages and the summaries

**The liveliest conversation comes first.** Its heat is one small sum, in [`heat.go`](internal/boardfile/heat.go):

> heat = the sum over its posts of ½^(age/7) + 2 × the sum over its people of ½^(age/7)

The age is in days, and a person's is that of their latest post. So a post of today counts 1 and its writer 2, and after a week half of that. Of two that are equally warm, the one written in last comes first. Everything cools at the same pace, so the order changes only when somebody writes or a post goes, and a reader who turns the page finds the same list. The number is about a conversation and never about a person, no page shows it, and nothing stores it.

**The list has 12 conversations to a page and a conversation 20 posts,** at `?page=2` and so on. The first page is the address without a number, and a number that is no page answers 404. The pager is the last pane under a list and under a conversation, also when there is one page. A board with nothing to show has none. It counts pages, and never posts or people.

**The page of all conversations begins with one to six goals,** each a few words and at most 360 characters about them. They say where people want FarCast to go. A goal is not a conversation: it is what several of them have in common, also where they are about different things. While the board is young and nothing comes up twice, it is what people ask for most. They are made from the 20 liveliest conversations. **The page of a conversation begins with one to five points,** each a topic and a sentence or two. A page without a summary says so in one sentence.

- **If it cannot be read,** the page has none, and the log counts it under `unreadable_summaries`.
- **Nothing in a FarCast writes one by itself today.** The owner has an AI of their choice write it, with the helper's `summary`, and reads it before anybody else does. When AllThing runs a job once a day, that job can write the same object. Whether such a summary may be shown before its owner has read it is the owner's to decide, and the page says today that a person read it.
- **It names the posts it was written from,** and is shown only while every one of them is shown, with its text. When a writer takes a post back, or the owner removes one, every summary that was written from it is deleted from storage with the text. Where that fails, nobody is shown it, and the program deletes it when it tidies. So nothing of such a post lives on in a summary. It takes a new one to have one again.
- **The latest counts.** The program deletes those before it.
- **It is text like a post,** and no markup of it reaches the page. Only one thing in it becomes a link: `[a few words](the-title)`, where a conversation with that title stands on the board. Where no such conversation stands, only the words are shown. Anything else in that form, such as a web address, stays the text it is. So a summary cannot lead away from the board.

## Writing

One form, at one address, `/board/write`. It takes four things: a post, the form that lets a browser save a password, taking a post back, and blocking a password.

- **A name, the words and a tick** under three sentences. Nothing else is asked. Somebody who was here before also sends a username and a password, which their phone or browser fills in.
- **The site makes the password.** 24 characters in four groups, drawn from the system's random source, shown once on the page that answers the first post. Storage gets a fingerprint. The username is the name they began with and their mark, such as `ana-k7f2m9`. A mark is 4 to 16 small letters and digits. The site makes six-character ones, of 32 characters that do not look alike.
- **One post a day** for each writer, by the calendar in UTC. A post that was refused or taken back uses up its day too.
- **Somebody new has one try,** and waits in a pile of their own. A writer is *known* once a post of theirs stands on the board.
- **What a writer agreed to is written first,** under `agreed/`, then the fingerprint of a new password, then the post. If storage fails on the way, what was written is taken back and the text comes back in the page.
- **The board limits itself,** because nothing else does yet: 4,000 characters a post, 40 a name, 200 posts waiting of which 100 may be from new people, 300 posts a day of which 100 from new people, 10,000 on the board. They are the design's first guesses, in [`index.go`](index.go).
- **Forms are decided one at a time,** each by what storage says at that moment. One that has waited eight seconds for its turn is turned away, with its text in it: forms that come faster than storage answers must not pile up. What can be refused without reading the whole board is refused first: a username and password that are nobody's, and somebody new from an address that sent too many.
- **The form can come twice.** A browser sends one again by itself when the connection ends before the answer. A writer with a mark has one place a day, so the second finds the first. Somebody new has no mark yet, so the form carries a number that the program made, and remembers.

**What the program expects of the public door,** which is not built: that a form reaches it only at `/board/write`, as an ordinary web form of at most 64 KiB, from this site's own pages; and the header `Farcast-Too-Many` when the visitors' entrance counted too many forms from one internet address (`limit`) or could not ask (`unknown`). With that header the board takes posts only from people who have one on it. The program checks the kind, the size and the origin itself too, because it also runs where no door stands.

**What it deletes by itself,** at most every six hours and only after it looked: the text of a post that is gone; a summary that was written from one, or that a later one replaced; a post that waited 30 days unread, with its agreement; the note of a post that was never shown, 30 days on; the fingerprint of a password once neither a post nor an agreement names its mark, two days after it was made; and a wait that has ended. The owner's helper takes the same out of the copy in its own folder (below).

## The owner's helper

```bash
go -C sdk/go run ./examples/site/helper -instance one read
```

`one` stands for the FarCast's own name. The helper fetches what waits and asks about each post: show, refuse, later, and whether the writer must wait. Then it uploads and deletes through `farcast storage cp` and `farcast storage rm`, which ask once each. It never answers them for the operator. There is no administrator login on the internet.

| | |
|---|---|
| `read` | Read what waits. People with a post on the board come first, then the new ones, with texts that are alike together |
| `remove <post>` | Take a post off the board. Its text is deleted, with the summaries that were written from it and the ones those replaced, and one line stays |
| `close`, `open` | Close the form to new people, and open it again |
| `clear-new` | Throw the pile of new people's posts away, unread, each with what its writer agreed to |
| `write -title <title> -words <file>` | Put in a post of the owner's own. With `-by-mail <name>`, one that somebody sent by mail: the helper makes a username and a password to give them |
| `summary` | Put in the goals found in the liveliest conversations. With `-title <title>`, the points of a single conversation |
| `copy` | Only fetch: the weekly copy of the design's section 5 |

- **`summary` calls no AI itself.** It writes a file with a question and the posts, for the owner to give to an AI, and reads the answer out of another file. It refuses an answer that is too long, or in which a link is broken or leads to a conversation that is not in the question. In the question are only posts that everybody can read, without the names and marks beside them. What a writer put into the words themselves is in it. An AI outside the FarCast learns what is in that file, and the helper says so. At most 1,000 posts go in, with 200,000 characters: the latest ones of each conversation, in turns, so that a busy one does not push the others out. The helper says how many did not. The owner's own posts are marked in it as FarCast's, so that an answer is not taken for a wish.
- **The owner sees the summary and is asked before it is uploaded.** After a no they can change the answer and go on, and also after a farcast that did not answer. If a post went meanwhile, nothing is uploaded. If one goes in the moment of the upload, the helper says that nobody is shown the summary. Both files are deleted at the end, and at the next fetch if the helper was stopped.
- **It shows a post only if the agreement in storage is one to that very text.**
- **What is shown is what was read:** the helper uploads the text from its own folder, under shown first, and deletes what waited second. If it stops in between, the next run cleans up.
- **It looks again before it uploads.** A post that its writer took back while the owner read is left out.
- **It believes nothing it has not read back.** `farcast` answers a no to its own question with *Aborted.* and no failure. So the helper fetches what it sent from storage before it deletes anything, and looks for what it deleted before it says that it is done.
- **After a delete that did not happen it says what is true for what is left.** What still waits is cleaned up by another run. The text of a post that was taken off the board is hidden by its note all the same, and the program deletes it when it tidies. What is left of a pile that was to be thrown away still waits, and another run throws it away.
- **A post can go in the moment of the upload,** taken back by its writer or run out. Its note beats what was sent, so nobody is shown it. The helper says how many such posts there were. What it sent of them lies in storage until the program tidies.
- **Its folder** holds a copy of the board, by default `farcast-board/<instance>` in the home folder and never in the repository. It is the only copy outside storage, and it lies unlocked on that machine.
- **A fetch takes out of the folder what the board has forgotten.** `read`, `remove`, `clear-new`, `summary` and `copy` fetch first, `write` once its title and its words are in order, and `close` and `open` once they are carried out. A fetch deletes from the folder:
  - what waited, and the switch. Both are fetched anew every time;
  - the text under `shown` of a post that is gone, so an old copy cannot bring back a post that somebody took back;
  - what a writer agreed to, unless others can read the post or could. It is deleted from the folder and asked of storage again, so it is in the folder only while storage has it. That is done at every fetch for a post that waits, and at the first fetch of a run of the helper for the others;
  - every summary, and it comes down anew from storage. Of those, one that a later one replaced, or that was written from a post that is gone, goes again;
  - a wait that has ended; the note of a post that was never shown, 30 days on; and the fingerprint of a password once neither a post nor an agreement names its mark, two days after it was made. These go by the rules the program tidies its storage by. The program tidies only after somebody looked at the board, so the folder can be ahead of storage, and what storage still has then comes down again at every fetch and is deleted here again;
  - the folder that carried a writer's mark or a conversation's title, when the helper deletes the last object in it. A file that the Finder put there does not keep it, any other file does;
  - what a run that was stopped left behind to upload, under `out`.
- **Between two fetches the folder holds what the last one saw.** A post that waited then, and has run out or was taken back since, lies in it with its text until the helper fetches again.
- **After a fetch the folder still has,** because the board has it:
  - the posts that are shown, and what waits now, with its text;
  - the latest summary of the whole board and of each conversation, unless a post it was written from is gone;
  - every note of a post that others could read; and the note of one that was never shown for 30 days, or longer while storage still has something of that post;
  - what a writer agreed to, wherever storage still has it: with a post that waits, that is shown, that stood on the board, that was refused or that they took back. Storage keeps the last four for good;
  - the fingerprint of every password whose mark one of these names, and for two days one that nothing names yet;
  - a wait that has not ended, and the switch while the form is closed.
- **A text that still lies under `waiting` in storage comes down with what waits,** also when its post is gone or shown already: a delete that was answered with no leaves it there. The next `read` offers to delete it in storage.
- **A fetch never deletes a post from the folder because storage lacks it.** Only a note under `gone` does that, so the folder still has the board when storage has lost it. A fetch from such a storage does take out what was never public: what waited, the switch, and what the writers of posts that were never shown agreed to. The fingerprints of their passwords follow once no note names their marks any more. Whoever restores a board uploads the folder before the helper runs against the emptied storage, and closes the form again if it was closed.
- **It goes by this machine's clock.** A clock that is ahead makes the folder forget early. What storage still has comes back with the first fetch after the clock is right.
- **Every run asks storage again for what the writers of posts that were never shown agreed to.** That is one small object for each post that was refused or taken back, however old, so a run gets longer as those add up. How much longer was not measured.
- **`clear-new` leaves nothing that a writer agreed to behind.** An agreement without its post would stay in storage for good, with the fingerprint of that writer's password, because nothing could find it again. So:
  - it deletes the posts it counted and no others, each with what its writer agreed to in the same `farcast storage rm`, the agreement before its post. `farcast` deletes in the order it is given, stops where a delete fails, and deletes nothing after a no;
  - a no leaves every post of that command with its agreement, and another run finds them;
  - where `farcast` stops in the middle, at most one post is left without its agreement. It cannot be shown, waits in the pile, and goes with the next run;
  - a post that came into the pile after it was counted is not touched. When the helper is done, it says how many did. That holds for a writer whose post went and who wrote again at once, too: their new post has the old one's name, and the helper tells the two apart by what they say;
  - one command takes 100 posts, which is as many as the program lets into the pile today. With a higher limit there, a larger pile takes a command for every 100, each with `farcast`'s own question. Before the next one the helper looks whether the last one's posts are gone, and a no ends the whole;
  - when all is done it reads everything back. Should it find an agreement in storage without its post and without a note that says where the post went, it looks for the post once more, and then names the agreement, to be deleted by hand.
- **Three things `clear-new` does not do.** A post that its writer takes back while the pile is thrown away loses what they agreed to with the pile, where the board keeps it otherwise. A text that lies in the pile although its post is gone or shown already is no post of the pile: `read` offers to delete it, and the program deletes it when it tidies. And an object in the pile whose name is no post's name stays where it is: the program writes none, and the helper counts none.
- **It needs a reader that may read the bucket.** By `farcast`'s code, a download is refused where no reader may, unless it is given `--yes`, and the helper gives it none. So `farcast reader grant` comes before the helper's first run. This was read and not tried.
- With `-folder` in place of `-instance` it works on a folder that stands in for storage. That is how it was tried. **It has not run against `farcast` or a FarCast.**

## What a visitor sees when storage does not answer

| What happened | Reading | Writing |
|---|---|---|
| All well | Everything | Works |
| Storage is locked, and the program kept running | Everything it still has in memory, with *as of 14:05 UTC* | The form is closed. A text sent while it locked comes back in the page, with the request to keep a copy |
| Storage is locked, and the program was started again | *The conversations are locked away. They are not lost. They come back when the storage is unlocked.* | Closed |
| Storage cannot be reached | The same two rows, without the promise that it is only locked | Closed |
| A limit is reached | Everything | Closed, with the reason and where to find the email address |
| Storage answered, and there is nothing in it | *Nobody has written yet* | Works |

A locked or unreachable storage never reads as an empty board, and neither does a post that is there and cannot be read. The pages beside the board are served in every row.

## Where things are

| | |
|---|---|
| [`main.go`](main.go) | The flags, the server, and how the program finds its own part of storage |
| [`pages.go`](pages.go), [`frame.go`](frame.go) | The finished pages, and the frame that is cut out of the builder's file for the board |
| [`board.go`](board.go), [`index.go`](index.go) | Reading the board, and what the names in storage say about who waits, who is known and how full it is |
| [`write.go`](write.go), [`tidy.go`](tidy.go) | Whether a post is taken and what is written then; and what the board deletes by itself |
| [`form.go`](form.go), [`stamp.go`](stamp.go), [`board.css`](board.css) | The form's address and its checks, the number in each form, and the style of what only the board's pages have |
| [`render.go`](render.go), [`words.go`](words.go) | The board's pages, and every sentence the program itself says |
| [`serve.go`](serve.go) | Which address gets which answer, and what every answer tells the browser |
| [`folder.go`](folder.go) | A folder that stands in for storage |
| [`internal/boardfile`](internal/boardfile) | How every object is named and written, and how long the board keeps what nobody may read. The three sentences a writer agrees to are there too, under a version number |
| [`helper`](helper) | The owner's side |
| [`website/one/`](../../../../website/one) | The `farcast` file and the Containerfile that make farcast.one out of this |

Five things are worth knowing before changing it:

- **The board's frame comes from the site's builder,** which writes it as `website/frame.html`, beside the folder of finished pages and not in it: a page with nothing in it, whose bar marks the board as the part a reader is in. The program looks for it beside the folder that `-site` names, or where `-frame` says. It cuts the file at its title, its description, its address and its `<main>`, and refuses to start if the file or one of those is not where it expects it. A page elsewhere that is not there gets the frame of the first page, `index.html`, cut the same way. A test cuts the real files, so a change in the builder is noticed there first. The board's title stands in the builder and in [`words.go`](words.go), and that test fails when the two differ.
- **The theme has no style for a form, a summary or a pager,** because no other page has one. The board's pages load one sheet more, [`board.css`](board.css), which the program sends itself and which uses the theme's own colours and sizes.
- **The program keeps the board below its own part of storage,** `app/<namespace>/<app>/`, which `farcast.StoragePrefix()` names. An application writes its keys in full.
- **What the board forgets is written twice:** in [`tidy.go`](tidy.go) for storage, and in `forget` in [`helper/desk.go`](helper/desk.go) for the owner's folder. Which agreement the folder asks storage for again is in `fetchAnd`, beside it. Both sides take how long from [`internal/boardfile/keep.go`](internal/boardfile/keep.go). Nothing compares the rules of the two: each has its own tests, and a comment in each place names the other. Whoever changes one changes the other.
- **The number in a form is good only for the copy of the program that made it,** and until that copy is started again. A form that was open across an update comes back to its writer with their text in it, to be sent once more.
