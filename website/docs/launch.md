# Before the site goes live

The pages were written for a day on which everything works: they are served by a FarCast, and the graphical installation, publishing, private AI, apps on the map and the app in the App Stores are all there. On 24 December 2026 none of that is so yet.

**The site opens earlier than that.** The operator decided on 2026-12-24 that farcast.one opens when three things work: the graphical installation, publishing, and the discussion board on the site itself. Private AI, apps on the map and the App Stores come after it. So a page that promises one of those needs other words for opening day, and gets the words it has now back when that part arrives. The pages still have the old words. The operator reads the new ones before they go in.

This list is what has to become true, or has to be changed on the page. Check it again from the top on the day. A page that promises something this list has not ticked must not go out.

## What is still blank

`go run ./website/build` lists these blanks each time, and `-ready` fails while one is left. The first three rows are the operator's to fill before the site opens, except a blank that the words for opening day leave out. The dates come out of the tests.

| Page | What is missing |
|---|---|
| Open to everyone, for good | The links to the App Store. Whether one subscription covers Mac, iPad and iPhone, and what the app does when it ends |
| Get your own FarCast | Where people with the App Store app get the `farcast` command. Running an app, opening one to the internet and private AI are typed commands, and a command inside a sandboxed app cannot be started from the Terminal |
| About this website | A contact address, also for companies and for reports of misuse. Sofmon's legal name and postal address |
| What works today | The dates of the first real tests of the guided installation, publishing, private AI and the map |
| Closing it down, What works today, How we test it | The date `farcast release` was tried again on Google Cloud, after the fix of 21 December 2026 |
| How we test it | How long farcast.one has been running |
| Bring an idea, not the code | Nothing on the page itself. But it sends people to the contact address on *About this website*, for whoever prefers an email to the board and for a weak spot that puts people at risk |

Some words speak for the operator. They said yes to these on 2026-12-24, from a short description of each. Show them the full text on the pages once more before the site opens:

- *Written by AI, decided by people* on How we test it, and the closing line about the novels on Words and names.
- **What *Bring an idea, not the code* says of code from others:** a pull request is closed with thanks. If its idea is taken, AI writes the code anew, because to keep the sender's somebody would have to read every line. One person decides, with no vote, and not every idea gets an answer. A sender gets no share of what the app earns.

The letter on *Bring an idea, not the code* has that yes: the operator approved it on 2026-12-24 as it stands, signed "The person who started FarCast". It is written in their first person, so do not change a word of it without asking them.

It has no name under it on purpose. The operator's principle, of the same day, has a chapter of its own on that page, *Here, an idea belongs to nobody*: an idea is separated from the person who had it, FarCast does not write down whose idea a feature was, and no page names the person who started it. Keep names out of new pages for the same reason. The principle ends where it would endanger FarCast: because ideas are free, FarCast is not bound by anybody's claim to one.

**A lawyer reads that chapter before the site goes live.** The operator takes it to one, together with the nine questions about the board and the check of the trade marks. It says how FarCast answers a claim, not how a court would. "We make none ourselves" also means that Sofmon patents no idea in FarCast. Whether a sentence on a page binds somebody who sends an email is another matter, and so are patents, and the rights to the words of a post. The discussion board needs terms that a writer agrees to before the first post.

Nobody has checked yet whether the logo and the name are free to use as trade marks. That comes before the App Stores at the latest.

## Records that still say something else

- **The licence.** The repository has no `LICENSE` file, and it is already public. Until the MIT text is there, nobody has the rights these pages promise. The operator decided on 2026-12-24 that its copyright line names the company and no person, as the unsigned letter and the chapter on attribution ask. It waits for the company's full legal name, which *About this website* needs too.
- **The Mac App Store.** Whether the Mac app is sold there is decided later. The installer is built as it was designed, outside the sandbox. So on opening day no page says that the app is in a store. [ADR 0021](../../docs/adr/0021-farsight-native-client.md) (decision 6) and [ADR 0023](../../docs/adr/0023-one-download-farcast.md) (decision 7) say that the Mac app is not sandboxed and is downloaded outside the Mac App Store, which requires the sandbox. The reason they give is that the app and a terminal `farcast` share one folder. Since `kubectl`, the plugin and `gcloud` went, `farcast` starts no other program but Go, and that only with `--source`, so the sandbox looks possible. What it needs:
  - the `farcast` command inside the app (ADR 0023's M5), instead of the app starting the operator's own copy;
  - its folder in the app's own container, which a terminal `farcast` and an app built from the code then do not share. The pages promise both: unlocking storage by a command (When something goes wrong), and going on without the subscription (Open to everyone, for good). So the keys need a way across;
  - a separate way to the terminal command;
  - a trial of all of it in the sandbox, M5's probe of keys in the Secure Enclave among them. Nothing has been tried.
- **The installer's own words.** Its first step says "you pay FarCast nothing". That is true while there is no subscription, so it stays on opening day. With the app in an App Store it needs new words.
- **[AGENTS.md](../../AGENTS.md)** calls farcast.one "not a marketing page" and says that no FarCast stays running before FarSight is finished. The operator decided on 2026-12-24 that farcast.one may be the first that stays. AGENTS.md also says that Android and Windows are decided when they start, and PLAN.md parks Linux and Windows. The pages say all three come soon after the Apple apps.
- **Taking part.** On 24 December 2026 the repository has Issues switched on and Discussions switched off, and no `CONTRIBUTING.md`, the file GitHub shows to people who are about to send code. GitHub can limit pull requests to collaborators (Settings, General, Features). Then none can come from outside, and the page must say so instead of "if one comes anyway". The operator decided the same day that people write by email only for now, so nothing on the site leads to GitHub but the link to the code.
- **The other clouds.** The installer calls Amazon’s and Microsoft’s "In development". The pages say they come later, and no work on either has begun.

## What has to work

| What the site says | Where | True once |
|---|---|---|
| This site is served by a FarCast | Foot of every page, About, Opening an app to the internet | [ADR 0026](../../docs/adr/0026-publishing-an-application.md) is built, and tried twice on a test address under farcast.one: first a small site with pages only, then this site with its storage, the form and the board. The site then runs on a FarCast that stays, which the operator allowed on 2026-12-24 |
| Anyone can open an app to the internet with one command, one paste and three address entries | Opening an app to the internet, From code to a running app | The same. Compare every step, price and limit with what was built. The ADR's choices 3, 4, 7 and 10 are still open and may change them. What a page may hold (its own scripts, styles and small pictures, nothing from another site) is a rule of the ADR that the operator has not decided by itself, and the tests may change it |
| FarCast has a public door for visitors, called Concourse. It is separate from the private one, and there only while an app is open | What gets in and out, How it works, Words and names, Opening an app to the internet, and in fewer words on other pages | The same, and the part kept that name. What its row on Words and names says about the novels comes from a fan wiki: check it in the books |
| FarCast renews a site's certificate by itself, and its own certificates do not lock anyone out | Opening an app to the internet, What gets in and out | The renewal of FarCast's own 90-day certificates is built. The operator sees its design first |
| An app on the Mac installs FarCast in eight steps with one yes | Home, Get your own FarCast | The guided installation is built and tried from start to end. Time it, and put the real minutes in |
| The app offers a copy of the storage keys | Get your own FarCast, When something goes wrong | Built |
| You open an app inside its place on the map, on Mac, iPad and iPhone | Everything on one map | Built. Three decisions it needs are not written: how an app’s page reaches the map, how an iPad or iPhone joins, and how it reads what is running without the cloud keys |
| The monthly limit can be changed with a command | What it costs, Get your own FarCast | Publishing brings that command (ADR 0026, its step P2). If it does not, the page must say openly, where the limit is chosen, that it cannot be changed |
| Private AI that was planned goes on by itself in a new month | What it costs, The spending guard | AllThing is built that way |
| Closing down takes one command or one button | Closing it down, What it costs | The button is built, or the words go |
| Access at the cloud company will be renewed by a paste each year | The access you give it, When something goes wrong | The pages say that this part is still being built. Take that out once it is |
| Private AI answers, wakes and sleeps as described, in a chat, on a schedule and from an app | Private AI, From code to a running app | AllThing's steps up to 6.3 are built and tried on a real graphics processor. Then replace the times, the costs and the name of the model with what was measured |
| A public AI can be allowed | Private AI | AllThing's step 6.3 |
| The app is in the App Stores for €2.50 a month | Home, Open to everyone, What it costs, Get your own FarCast | It is |
| Parts in the cloud can be rebuilt and compared | Open to everyone, for good | True on one Mac, and the page says so. Change it after a second machine |

**Not true on opening day,** by the operator's decision above: the rows on private AI, on a public AI, on an app inside its place on the map, and on the App Stores. The pages they name need the other words by then.

## When several apps can share one address

The operator decided on 2026-12-24 that a path, such as `/docs`, can lead to another app. It is step P6 of ADR 0026, after the first site is open, so the pages call it planned. farcast.one stays one app, and what the pages say about it stays true. On the day paths work, these change:

- *Opening an app to the internet*: the question whether two apps can share one address, the list of what comes later, the price (about $2 a month more, while an address has paths), and *Pages travel locked*.
- *What gets in and out*: *It passes pages on unopened* is then true only of an address with one app. With paths, FarCast opens a page once on the way, in a part of its own inside the instance, and encrypts it again.
- *How your files are locked*: where the key of such a site is.
- *What works today*: the list of what comes next.

Do not say that apps under different paths are kept apart, and do not say "end to end" of either way.

## When the discussion board opens

The site opens only when people can write on its board: the operator decided that on 2026-12-24. The board keeps its conversations in DataSphere, and with it this site is the sample app for anyone who wants to try FarCast. [Its design](../../docs/design/discussion-board-design.md) is a document of its own. Its section 12 lists the sentences on these pages that change, with their new words. Until the board works, *Bring an idea, not the code* asks for emails, marks board and sample app as planned, and says that nothing has begun. The menu and the foot already lead to the board, under the name *Conversations*, so for now they and that page disagree. The operator has still to choose the name, and whether the board gets a title of its own in the menu. What it takes:

- **To read here:** a small server program for this site, which gets its place in `sdk/go/examples/site`, a `farcast` file and a Containerfile, and storage that is deployed and unlocked. After some restarts it is locked until the operator unlocks it, and an app's access to it ends 90 days after its last deployment.
- **To write here:** a small kind of route of ADR 0026, `form`, which lets one short form in and nothing else. Writers choose a name, can have a password made for it if they want to come back, and can post once a day. The operator reads every post before others see it. ADR 0026 asks for a limit on what an application may store before a form is open.
- **Before it opens:** nine legal questions answered by somebody who knows the law, and two devices that unlock the storage after a restart, which the operator names before the second trial. The posts are to be kept in the European Union. That is the operator's intent, still to be confirmed with the legal answers.
- **To be the sample app:** the `LICENSE` file, a copy that does not name Sofmon as its maker, and one trial on a fresh FarCast.

If the site opens with the board, every page is to be written as if it were there from the first day. Then these change: on *Bring an idea, not the code* the card *Not to whoever brings it* (it calls the board planned), *Where to write* (its opening, the first two cards and the limit) and the first step of *From a conversation to a working thing*, *About this website* (plain files, no form, what the program learns of a visitor), and the pages that say an open site has no logins and no forms: *Home*, *Opening an app to the internet*, *From code to a running app*, *What you can run*, *What works today* and *What is FarCast?*

## Figures to check again

All of them come from price lists for one US region. None was compared with a bill. farcast.one is to run in the European Union, so the $86 a month that *What it costs* gives for this website has to be read again for its region. The pages for readers may keep the US prices, as long as they say so. The estimates are in [`pricing.go`](../../technocore/pricing/pricing.go), ADR 0026 and AllThing's README.

- $77 for an empty FarCast, $4 for a small app, $5 for the first open app and $1 for each further one, $7 for AI that is ready and $8 for a short session a day. The sizes behind the $5 and the $1 are first guesses. ADR 0026 measures them in its step P4, and they may rise by about a dollar a month or more.
- 240,000 first visits for $10, counted on 24 December 2026 with the home page, its style, the logo and the large picture, about 420 KB. Count again when the home page changes.
- One real bill before launch would let the site drop its weakest sentence, "not yet checked against a real bill".

## Not said on purpose

No page names a date for anything that is planned, compares the AI with other models, or gives a price for another cloud.
