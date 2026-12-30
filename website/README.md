# The website of farcast.one

The first thing most people will read about FarCast. It says in plain words what FarCast is, and keeps the detail one step further away, for whoever wants it.

**State.** All pages are written, as they should read on the day the site goes live. Nothing is published. [`docs/launch.md`](docs/launch.md) lists what has to be true first, and what only the operator can fill in.

## What is here

| | |
|---|---|
| [`pages/`](pages) | The words: one file for each page |
| [`build/`](build) | A small Go program that puts the bar, the foot and the HTML `<head>` around each page. [`site.go`](build/site.go) holds the list of pages, the bar and the foot |
| [`site/`](site) | The finished site, written by the program. Any web server can serve this folder as it is, all but the board |
| [`frame.html`](frame.html) | What every page shares, with an empty middle, written by the program too. It is made for the program that will serve farcast.one, for the pages of the board. It is not a page, so it lies outside `site/` |
| [`site/theme/golden-hour.css`](site/theme/golden-hour.css) | The whole theme, in one file |
| `site/theme/golden-hour-4k.avif`, `golden-hour.avif`, `.jpg` | The sky behind every page: 3840 × 2560 for a large or high-resolution screen, 2560 × 1707 for the rest, and a JPEG for browsers without AVIF |
| [`site/theme/logo.svg`](site/theme/logo.svg), [`site/favicon.svg`](site/favicon.svg) | The logo before the name, and the icon in the browser's tab |
| `art/golden-hour-master.heic` | The same picture at 3840 × 2560 and high quality, to make others from. It is not part of the site |
| [`art/logo.svg`](art/logo.svg) | The logo for large sizes. It is not part of the site either |
| [`docs/sitemap.md`](docs/sitemap.md) | What each page answers, says and rests on. Written by the program |
| [`docs/launch.md`](docs/launch.md) | What must be true before the site goes live |

To write the site again after changing a page, and to check it:

```bash
go run ./website/build
```

```bash
go test ./website/build
```

To look at it:

```bash
python3 -m http.server 8791 --bind 127.0.0.1 --directory website/site
```

Then open `http://127.0.0.1:8791/`. *Conversations*, in the bar and in the foot, leads nowhere there: the pages at `/board/` will come from the program that serves farcast.one. Before publishing, `go run ./website/build -ready` must succeed: it fails while a page still has a blank.

### Writing a page

A file in `pages/` begins with two lines, `desc:` for search engines and `rests:` for the documents its claims rest on. After a line of three dashes comes the page, in HTML with a few short tags:

| Tag | Makes |
|---|---|
| `<section id="…">` | A section. With an `id` it is listed under *On this page* |
| `<open label="…" title="…">` | Its opening. The first one on a page holds the page's title, and its section becomes the head of the page |
| `<cards n="3">`, `<card t="…">` | Cards. `n` is how many stand side by side, `parts` how many parts of them line up. A card may have `icon`, `to`, `amount`, `state` or `id` |
| `<steps n="4" label="…">`, `<step t="…">` | Numbered cards |
| `<beside t="…">` | A title at the left, words at the right. With `limit` it carries that mark |
| `<limit>` | The limit of a card's promise |
| `<ask q="…?">` | A folded question |
| `<close to="…" say="…">` | The last line of a section, with a button |
| `<contents/>` | *On this page*: the way through the page, in its head |
| `<blank>` | Something only the operator can fill in |

A new page needs its file, a line in `site.go`, and a place in the bar and in the foot. The tests say so if one is missing.

The board has its line there too, `board`, and no file. The program that will serve farcast.one writes its pages, and gets its place in `sdk/go/examples/site`. What surrounds them it cuts out of a finished page, at the title, the description, the address and `<main id="main">`, so a change to one of those is a change for that program as well. A test here holds the marks in place. There are two pages to cut:

- `frame.html` marks *Conversations* in the bar. It is for the addresses under `/board/`, and for nothing else.
- The first page of the site marks nothing. It is for a page that belongs to no part of the site, such as *No such page*.

## The theme

Golden hour is the look of the FarCast app, and the site takes it from there: the colours come from [`Palette.swift`](../farsight/client/apple/FarSightKit/Sources/FarSightUI/Wallpaper/Palette.swift), and the sky is the app's own wallpaper. A page is glass lying over that picture, as in the app. The colours of the lines, the labels and the marks are a step lighter than the app's, because the panels here are lighter at night.

- **A page opens in full daylight, and dusk falls as a reader starts to scroll.** A dark sheet comes over the picture, up to 82% (`--night`; 86% on a phone), and stays. It is warm where the sun stands, or the sun would turn grey. On the home page it falls over the first screen (`--dusk`). On every other page it falls while the head leaves, however high that head is, so it is night when the first section arrives (`--landing`, the place where a link to it lands). A browser that cannot follow the head uses the first screen there too.
- **The panels light up as the sky goes dark.** By day they are dark glass on a bright sky, and at night lit glass on a dark sky, so they stand out in both. In between, panel and sky are equally bright for a moment. That moment is kept short, and a gold edge holds the panels through it. If you change one side, change the other: with 60 to 75% dusk, or with panels only a little lighter, the two blend together.
- **Where a reader has asked for less transparency or more contrast**, and on paper, the panels are plain and do not change.
- **The words are readable on the panels alone**, at every moment of the change: 4.5 to 1 or better, even with a white picture behind them.
- **The picture moves a little** as the page scrolls, slower than the page. That is the app's rule too (`LayerDepth.swift`). It stops for a reader who has asked for less motion. A link to a place on the same page glides there, and that stops for the same reader. The panels themselves stand still.
- **Every section is built the same way**, so a reader always knows where they are. What changes from one section to the next is only the thing in its middle.
- **Text is 16 pixels**, a little more in openings and 15 in cards, and a paragraph is never wider than about 90 characters.

### Laying out a page

Two fine lines run down the whole page. A third crosses them halfway between two sections, with a point of light at each crossing and the same sky above it and below (`--sky`). The first of them on an inner page is the lower edge of the head, with sky only below it. Everything stands inside that frame, on one grid, with one gap between panels (`--gap`).

A page is a list of `<section class="section">`, and a section has up to three parts, in this order:

| Part | Class | What it holds |
|---|---|---|
| Opening | `pane opening`, with an `hgroup` and a `div` | A small label and the heading in the left half, one short paragraph at the foot of the right |
| Body | one of those below | The thing itself |
| Closing | `pane closing` | One short line at the left, one button at the right |

| Body | Class | For |
|---|---|---|
| Cards | `cards` with `data-across="2"`, `"3"` or `"4"` | Things of the same kind. Four across from 1280 pixels, three from 768, two from 704, one below that |
| Numbered cards | the same on an `<ol>`, with `counted` | Steps |
| Words beside words | `pane halves` | A title at the left, what there is to say at the right |
| A drawing | `open` | It lies on the picture with no panel behind it, and each box in it brings its own ground |
| A table or code | `pane` | |

- `data-parts="4"` on cards lines up their four parts across the row: the icon, the title, the words and the limit. The number must cover every part a card has, or they are printed over each other; a test checks it. A line opened in such a card gives it a whole row, with its text in columns.
- `data-wide` on a card gives it two places in a row of three.
- The bar has the glass of the panels. Each of its titles but *Conversations* opens a sheet that comes out of the bar, with the first page of that part at the left, the pages behind it, and a few from other parts (`family`, with `head`, `pages` and `also`). It opens under the mouse, on a click, a tap or Enter, and closes on Escape or on a click beside it. In a window under 1024 pixels, such as a phone or a tablet held upright, everything waits behind one word, *Menu*, as one list. There is no script in it: a sheet is a popover, and an older browser shows plain links.
- *Conversations* is the one title without a sheet. It is a link, so the board is one click away on every page. Behind *Menu* it stands near the end of the list, and on a phone a reader has to scroll to it. A title in `site.go` with no other page behind it becomes such a link by itself.
- The seven titles just fit into those 1024 pixels. If you add one or lengthen one, measure again: a title that finds no room breaks into two lines.
- The pages of one family, such as *How it works*, have a second line under the bar (`pane kin`) that names them all.
- Every page but the home page begins with `section masthead`. It has the glass of the bar and hangs from it, square, between the two fine lines. The title and the first words stand at the left (`words`). At the right a line of light leaves the bar, passes one stop for each section that has an `id`, and lands where the page begins (`way`). It stands on the left edge of the third of three cards. In a window under 704 pixels it runs under the words.
- The home page begins with `section hero`, one panel low in the right half, opposite the sun, so that the picture has the first screen almost to itself.

Keep a card to a title and two or three lines. If a section needs two kinds of body, it is usually two sections.

The picture is the app's wallpaper, `default.heic` in the same folder as `Palette.swift`, enlarged from 1536 × 1024 on 2026-12-23. macOS's own super resolution model (`VTSuperResolutionScaler`) enlarged it four times from a slightly cleaner JPEG of the same picture; it was then reduced to 3840 × 2560, with its broad colours held to the original's. That sharpens what is there and redraws nothing.

On the same day SeedVR2 (3B, an open model under Apache 2.0, run on the Mac with mflux 0.25.0, seed 42) redrew the finer detail from the same JPEG. The picture here takes its drawing for the towers, the icons and the lines, about half of it in the clouds and less near the sun, and keeps the original's colours everywhere. The operator chose this version over one that was only sharpened. The app still uses the smaller original.

### The logo

A star that stands on a long ray, with a second, shorter line under it, in the gold of the theme. The operator chose it on 2026-12-24. There are three cuts of the one drawing, because a shape that is fine when large is too thin when small:

| Cut | For |
|---|---|
| `art/logo.svg` | Large sizes, with the slimmest lines |
| `site/theme/logo.svg` | The bar and the foot, 30 pixels high. Its ends are a little thicker |
| `site/favicon.svg` | The browser's tab, on a dark tile. Both lines lie on whole pixels at 16 and at 32 |

Keep the ray long: with a shorter one the logo looks like an aeroplane from above. The theme draws it before the name (`.brand::before`), so no page has to name it.

## Rules for the words

- **FarCast is an operating system for a cloud**, and turns a public cloud into a sovereign private space. Never call it a computer: a reader will think of a remote desktop on a machine in a cloud. For the same reason it is not a virtual machine, and not "your own server".
- **The site is read on the day it goes live.** It is then served by a FarCast itself, so publishing, the graphical installation and the discussion board are written as working. Private AI, apps on the map and the App Stores come later, and the pages call them planned.
- **Google Cloud is the first cloud, and more follow.** Say both, and give no dates.
- **FarCast is not connected to Google, and no page may read as if it were.** Who sees, keeps, bills or could do something is "the cloud provider". Google Cloud is named where a thing is true there alone: a price, how long a record is kept, the name of a menu, where we tested. Google itself is named where a visitor of farcast.one must know who carries the connection ("the cloud provider of farcast.one, which is Google"), and where a reader should know who made an AI model. A fact that we know from Google Cloud alone keeps that name beside it, so that it does not read as true of every cloud.
- **FarCast is not tied to Apple either.** The one you install from, and which holds the main keys, is "your device". Others that belong to you are "a device you add" or "a second device". One of those is a keeper, which never holds the main keys. Do not say "your computer", because one day a tablet or a phone alone is meant to be enough. "Mac" stays where a thing is true of a Mac alone: what you need today, which app there is, where we tested, and what Apple’s own shop does. Every page about installing, keys, access or recovery says once that for now it takes a Mac, because many readers see that page alone. No page lets a reader believe that a tablet or a phone can install today, and none says that it never will.
- **Everything is open source under the MIT licence, for everyone.** The app in the App Stores is planned. It will cost €2.50 a month and support the work, and do nothing the version from the code does not. One payment is for one Apple account, on all its devices, and Family Sharing will be on. **Enterprise support**, by contract, is in the making, with a link to the contact address. That is the name of the offer. It is not an enterprise edition, because there is only one FarCast, and a line beside the name says that it is for companies and other organisations, so that a small one does not feel left out.
- **A limit stands beside the promise it changes**, and is never folded away.
- **A state is a word, a shape and a colour**, never a colour alone. *Works* means that it was tried on a real cloud account.
- **A closed line is named by the question it answers**, never "Read more", and holds no closed line of its own.
- **There are two doors, and a page says which.** FatLine is the private door: your apps go out through it, and you come in. Concourse is the public door: visitors come in through it, and it is there only while an app is open to the internet. "The door" alone is for a sentence in which only one of them can be meant, and a page that names a door says in a few words what it is for. Neither is called an entrance. The two gates on the map are the private door's.
- **Plain words first.** "Locked" for encrypted, "your FarCast" for an instance. The names of the parts appear on the pages for whoever wants detail.
- **The one whose machines you rent is the cloud provider**, and "the provider" once a page has said that. "Company" is for real companies: Sofmon, an AI company, the one a reader works for. Where "the cloud" says enough, it is the better word.

Some things the site must not say, because they are not true:

| Not this | Because |
|---|---|
| The cloud provider sees nothing, or cannot see visitors or questions to the AI | It sees sizes, times and addresses, and runs the machines on which everything is unlocked |
| End-to-end encrypted, zero knowledge | The same |
| The bill is capped, or never passes the limit | The limit stops apps. Some costs are not counted, and FarCast's own parts run on |
| All traffic goes through FatLine, or through one of the two doors | Name lookups, builds, image downloads, stored files and most commands go through neither. A site's visitors go through Concourse, not FatLine |
| Shrike blocks | It watches. FatLine refuses |
| Works on any cloud | It is made for any cloud, and works on Google Cloud |
| Always online, protected from attacks | A site has one copy, and a flood costs money |
| Audited, or checked against a real bill | Neither has happened |

## Rules for the pages

- **No script, and nothing loaded from anywhere else.** No trackers, no forms but the board's own, no web fonts, no style inside a page. A FarCast serves a site so that it can load from its own address only.
- **Clouds are named, never shown by their logos.**
