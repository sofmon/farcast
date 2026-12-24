# Before the site goes live

The pages are written as they should read on launch day: served by a FarCast, with the graphical installation, publishing and private AI working. On 23 December 2026 that is not so yet. This list is what has to become true, or has to be changed on the page.

Check it again from the top on the day. A page that promises something this list has not ticked must not go out.

## Only the operator can fill in

`go run ./website/build` lists these blanks each time, and `-ready` fails while one is left.

| Page | What is missing |
|---|---|
| Open to everyone, for good | The links to the App Store. Whether one subscription covers Mac, iPad and iPhone, and what the app does when it ends |
| Get your own FarCast | Where people with the App Store app get the `farcast` command. Running an app, opening one to the internet and private AI are typed commands, and a command inside a sandboxed app cannot be started from the Terminal |
| About this website | A contact address, also for companies and for reports of misuse. Sofmon's legal name and postal address |
| What works today | The dates of the first real tests of the guided installation, publishing, private AI and the map |
| Closing it down, What works today, How we test it | The date `farcast release` was tried again on Google Cloud, after the fix of 21 December 2026 |
| How we test it | How long farcast.one has been running |

Two sentences there need the operator's yes, because they speak for them: *Written by AI, decided by people* on How we test it, and the closing line about the novels on Words and names.

Nobody has checked yet whether the logo and the name are free to use as trade marks. That comes before the App Stores.

## Records that still say something else

- **The licence.** The repository has no `LICENSE` file, and it is already public. Until the MIT text is there, nobody has the rights these pages promise.
- **The Mac App Store.** [ADR 0021](../../docs/adr/0021-farsight-native-client.md) (decision 6) and [ADR 0023](../../docs/adr/0023-one-download-farcast.md) (decision 7) say that the Mac app is not sandboxed and is downloaded outside the Mac App Store, which requires the sandbox. The reason they give is that the app and a terminal `farcast` share one folder. Since `kubectl`, the plugin and `gcloud` went, `farcast` starts no other program but Go, and that only with `--source`, so the sandbox looks possible. What it needs:
  - the `farcast` command inside the app (ADR 0023's M5), instead of the app starting the operator's own copy;
  - its folder in the app's own container, which a terminal `farcast` and an app built from the code then do not share. The pages promise both: unlocking storage by a command (When something goes wrong), and going on without the subscription (Open to everyone, for good). So the keys need a way across;
  - a separate way to the terminal command;
  - a trial of all of it in the sandbox, M5's probe of keys in the Secure Enclave among them. Nothing has been tried.
- **The installer's own words.** Its first step says "you pay FarCast nothing". With a subscription in the App Store that needs new words.
- **[AGENTS.md](../../AGENTS.md)** calls farcast.one "not a marketing page". It also says that Android and Windows are decided when they start, and PLAN.md parks Linux and Windows. The pages say all three come soon after the Apple apps.
- **The other clouds.** The installer calls Amazon’s and Microsoft’s "In development". The pages say they come later, and no work on either has begun.

## What has to work

| What the site says | Where | True once |
|---|---|---|
| This site is served by a FarCast | Foot of every page, About, Opening an app to the internet | [ADR 0026](../../docs/adr/) is accepted, built and tried, and farcast.one may be an instance that stays |
| Anyone can open an app to the internet with one command, one paste and three address entries | Opening an app to the internet, From code to a running app | The same. Compare every step, price and limit with what was built: the ADR's choices 3 to 8 and 10 may change them. What a page may hold (its own scripts, styles and small pictures, nothing from another site) is decision 5, and still a proposal |
| FarCast renews a site's certificate by itself, and its own certificates do not lock anyone out | Opening an app to the internet, What gets in and out | The renewal of FarCast's own 90-day certificates is built. It is not designed to the end yet |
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

## When several apps can share one address

The operator decided on 2026-12-24 that a path, such as `/docs`, can lead to another app. It is step P6 of ADR 0026, after the first site is open, so the pages call it planned. farcast.one stays one app, and what the pages say about it stays true. On the day paths work, these change:

- *Opening an app to the internet*: the question whether two apps can share one address, the list of what comes later, the price (about $2 a month more, while an address has paths), and *Pages travel locked*.
- *What gets in and out*: *It passes pages on unopened* is then true only of an address with one app. With paths, FarCast opens a page once on the way, in a part of its own inside the instance, and encrypts it again.
- *How your files are locked*: where the key of such a site is.
- *What works today*: the list of what comes next.

Do not say that apps under different paths are kept apart, and do not say "end to end" of either way.

## Figures to check again

All of them come from price lists for one US region. None was compared with a bill. The estimates are in [`pricing.go`](../../technocore/pricing/pricing.go), ADR 0026 and AllThing's README.

- $77 for an empty FarCast, $4 for a small app, $5 for the first open app and $1 for each further one, $7 for AI that is ready and $8 for a short session a day. The sizes behind the $5 and the $1 are first guesses. ADR 0026 measures them in its step P4, and they may rise by about a dollar a month or more.
- 240,000 first visits for $10, counted on 24 December 2026 with the home page, its style, the logo and the large picture, about 420 KB. Count again when the home page changes.
- One real bill before launch would let the site drop its weakest sentence, "not yet checked against a real bill".

## Not said on purpose

No page names a date for anything that is planned, compares the AI with other models, or gives a price for another cloud.
