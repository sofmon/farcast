# The sitemap of farcast.one

Written by `go run ./website/build` from the pages themselves. Do not edit it here.

26 pages. Each answers one question, opens with the whole answer, and keeps the detail one step further away.

## The bar at the top

| Title | First page | In this part | See also |
|---|---|---|---|
| **What it is** | What is FarCast? | The clouds it runs on, Open to everyone, for good, Bring an idea, not the code, Words and names, About this website | Everything on one map, Why it is built this way |
| **Privacy** | What stays private | What the cloud provider still sees, When something goes wrong | How your files are locked, What gets in and out |
| **Cost** | What it costs | Closing it down | Open to everyone, for good, The spending guard, Get your own FarCast |
| **Apps and AI** | What you can run | Opening an app to the internet, Private AI, Everything on one map | From code to a running app, What gets in and out |
| **How it works** | How it works | What gets in and out, How your files are locked, The spending guard, From code to a running app, The access you give it, Why it is built this way |  |
| **Conversations** | `/board/` | a link, with no sheet | |
| **Get started** | Get your own FarCast | What works today, How we test it | Open to everyone, for good, The clouds it runs on, The access you give it |

The foot of every page lists all of them.

**Conversations**, `/board/`, is not one of the 26. The program that will serve the site writes it, from what people post. It answers: *What do others say, and where can I write?*

## Turn a public cloud into your own private space `/`

**What is it, in one minute?**

- **On the page:** An operating system, for a cloud; Five things and one to come, each with its limit; Made for any cloud, starting with one; Everything on one map; Know what your private space runs on; What does it cost to run?
- **Only if they want more:** What is in that figure?
- **Rests on:** README.md, AGENTS.md, docs/adr/0026-publishing-an-application.md, allthing/README.md, docs/design/install-wizard-design.md

## What is FarCast? `/what-it-is/`

**What is it, in ordinary words?**

> FarCast is an operating system for a cloud. It takes your rented part of a public cloud and turns it into a private space: your apps and your files, under your keys and your rules.

- **On the page:** An operating system, for a cloud; What it is not; What it means that it is yours; Who does what; Who it suits today, and who should wait
- **Only if they want more:** How will I hear about a new version? Can my FarCast talk to somebody else’s? What does FarCast itself cost? Why is it called FarCast?
- **Rests on:** README.md, AGENTS.md, docs/hyperion-reference.md, docs/adr/0021-farsight-native-client.md, docs/design/instance-certificates-design.md

## The clouds it runs on `/what-it-is/clouds/`

**Which cloud provider do I need, and can I choose?**

> FarCast is made for any cloud. Google Cloud is the first one it runs on, Amazon Web Services comes next, and more will follow. The first thing the installer asks you is which cloud you want.

- **On the page:** Which clouds, and when; What stays the same; What will differ; Does it matter which one?
- **Only if they want more:** Is FarCast connected to Google? Why was Google Cloud first? Can I move my FarCast to another cloud later? Can I use the servers in my own cellar?
- **Rests on:** planck/README.md, datasphere/README.md, docs/adr/0024-paste-the-certificate.md, docs/adr/0026-publishing-an-application.md, PLAN.md (Phase 8), docs/design/install-wizard-design.md

## Open to everyone, for good `/open-source/`

**What does FarCast itself cost, and can I see the code?**

> Everything we write for FarCast is public, under the MIT licence. Anyone may use it, change it and share it, without paying and without asking. An app that is ready to use, for €2.50 a month from the App Store, is planned. It will support the work.

- **On the page:** You should know what your private space runs on; Three ways to the same FarCast; What your €2.50 will do; How to check what you run; What MIT means, in plain words
- **Only if they want more:** Will you learn who I am when I subscribe? Will one subscription be enough for all my devices? And on Android, Windows and Linux? Can I put my own build on my iPhone?
- **Rests on:** the operator’s decisions of 2026-12-23 and 2026-12-25, docs/adr/0021-farsight-native-client.md, docs/adr/0023-one-download-farcast.md, Apple’s help pages on personal teams, subscriber reports and Family Sharing

## Bring an idea, not the code `/ideas/`

**How can I take part?**

> Open source usually asks for your code. We ask for your ideas, your questions, and your best reasons why we are wrong. AI writes the code.

- **On the page:** I cannot believe I am saying this; Here, an idea belongs to nobody; Bring us your Tuesday; Four questions you can answer tonight; From a conversation to a working thing; And if you have already built it?; Where to write
- **Only if they want more:** What if I only found a small mistake? Is that still open source? Who earns something from my idea?
- **Rests on:** the operator’s words of 2026-12-24, AGENTS.md, docs/adr/0002-backend-language-strategy.md, docs/adr/0009-technocore-kernel-and-cost-metering.md, docs/adr/0024-paste-the-certificate.md, docs/adr/0026-publishing-an-application.md, docs/runbooks/adr-0024-m3b-install-walk.md, website/docs/launch.md, docs/design/discussion-board-design.md

## Words and names `/names/`

**What does this word mean?**

> We try to use ordinary words. Where one is unusual, it is explained here in a sentence or two. You need none of these names to use FarCast.

- **On the page:** What the marks mean; Everyday words; The names of the parts
- **Rests on:** README.md, docs/hyperion-reference.md, docs/adr/0026-publishing-an-application.md

## About this website `/about/`

**Who makes this, and does the site run on FarCast?**

> This website is an app on a FarCast, opened to the internet like any other. It is made by Sofmon, the company behind FarCast. It sets no cookies and keeps no list of who visits.

- **On the page:** This site runs on what it describes; What is known about you; Contact
- **Only if they want more:** What do you keep of my password? What if it is lost, or somebody else has it? How does my post go away again?
- **Rests on:** AGENTS.md, docs/adr/0026-publishing-an-application.md, website/README.md, docs/design/discussion-board-design.md

## What stays private `/privacy/`

**Who can see my files, and what I do?**

> The cloud provider cannot read the files it stores for you, because they are locked with your keys before it gets them. It can still see some things around them. And while an app works, what it works on is open in the memory of the provider’s machines.

- **On the page:** Four things that stay with you; What the cloud provider still sees; Who else could look?
- **Only if they want more:** What if someone demands my files from the cloud provider? What does my internet provider see? Does the FarCast app watch me?
- **Rests on:** datasphere/README.md, fatline/README.md, shrike/README.md, docs/adr/0008-in-cluster-key-delivery.md, docs/adr/0019-what-the-cluster-tells-its-provider.md, docs/adr/0026-publishing-an-application.md, allthing/README.md

## What the cloud provider still sees `/privacy/what-the-cloud-sees/`

**What exactly is not hidden?**

> FarCast hides what is in your stored files, and what they are called. This page lists what it does not hide, how long the records stay, and what the provider could do if it wanted to.

- **On the page:** About your files; About your apps; About you and your visitors; How long the records stay; What the provider could do
- **Only if they want more:** How do you know all this? Do my apps’ own messages go into the provider’s logs?
- **Rests on:** docs/adr/0019-what-the-cluster-tells-its-provider.md, datasphere/README.md, docs/adr/0024-paste-the-certificate.md, docs/adr/0026-publishing-an-application.md, allthing/README.md

## When something goes wrong `/trouble/`

**What if I lose my device, or something breaks or is stolen?**

> If you lose the keys to your files and have no copy, everything you stored is gone for good, and nobody can bring it back, not even us. This page says what happens in each case, and what to do before it does.

- **On the page:** Keep a copy of your keys; Storage has locked itself; Your device is gone; Somebody attacks your website; What nobody will tell you
- **Only if they want more:** What if a keeper is stolen?
- **Rests on:** docs/adr/0008-in-cluster-key-delivery.md, datasphere/README.md, farsight/cli/README.md, docs/adr/0024-paste-the-certificate.md, docs/adr/0026-publishing-an-application.md, docs/design/instance-certificates-design.md

## What it costs `/cost/`

**What will I pay, and can the bill run away?**

> One FarCast on Google Cloud costs about 77 US dollars a month before you run any app, and the cloud provider sends you that bill. FarCast itself is free if you build it from its code. You set a monthly limit first, and your apps are switched off when FarCast’s own count reaches it.

- **On the page:** The bill, line by line; Free, from the code; What people might pay; You set it before anything is created; The real bill can pass the limit; How to stop paying
- **Only if they want more:** I already have a cluster in my cloud account. Does that change it? What does it cost in Europe, or in Asia? And on another cloud? Can I change the limit later? So which limit should I choose?
- **Rests on:** technocore/pricing/pricing.go, farsight/cli/internal/cli/floor.go, technocore/README.md, docs/adr/0009-technocore-kernel-and-cost-metering.md, docs/adr/0026-publishing-an-application.md, allthing/README.md

## Closing it down `/leaving/`

**How do I leave, and what stays behind?**

> You can leave on any day. One command, or one button in the app, deletes your FarCast with its machines and its stored files. One last paste takes away its access to your cloud account.

- **On the page:** Take with you what you want to keep; What happens, in order; What stays with the cloud provider
- **Only if they want more:** Can I make the records go sooner? Will I still pay anything?
- **Rests on:** farsight/cli/README.md, docs/runbooks/adr-0024-m3b-install-walk.md, docs/adr/0019-what-the-cluster-tells-its-provider.md, docs/adr/0026-publishing-an-application.md

## What you can run `/apps/`

**What can I run on it?**

> You can run programs whose code lies in a repository, an online folder of code: your own, or ones that others have published. FarCast builds each one inside your space, starts it closed to the world, and lets it reach only what you approved.

- **On the page:** What people might use it for; What every app gets; How to choose an app; What fits, and what does not yet
- **Rests on:** manifest/README.md, sdk/go/README.md, farsight/cli/README.md, docs/adr/0010-application-image-builds.md, docs/adr/0026-publishing-an-application.md, allthing/README.md

## Opening an app to the internet `/apps/publishing/`

**Can I put my website on it?**

> Every app on your FarCast is closed to the world until you open it. You choose the app, its web address and what its visitors may cost a month. Then anyone can read it in an ordinary browser.

- **On the page:** How a website gets its address; What they can reach, and what is known about them; Visitors have a budget of their own; Good for reading, not yet for logging in; Closing it again
- **Only if they want more:** What are the three lines? Who issues the certificate? Can one app have two addresses? Can two apps share one address? What happens when I change the code?
- **Rests on:** docs/adr/0026-publishing-an-application.md

## Private AI `/ai/`

**Can I use AI without handing my words to an AI company?**

> Private AI is planned, and not there yet. FarCast is to run open AI models inside your own space, on a graphics processor that is rented only while there is work. Nothing you ask will be sent to a public AI, unless you allow it. This page describes the plan. Its times and prices are estimates.

- **On the page:** Three ways to ask; Three depths, not a list of models; It will wake up, work, and be gone again; What private means here; What it will add to your bill
- **Only if they want more:** Which model is it? Is it as good as the famous ones? How do I switch it on? How much can I give it at once? What happens to words that leave?
- **Rests on:** allthing/README.md, docs/adr/0012-allthing-private-inference-first.md, docs/adr/0025-allthing-depths-and-scheduled-windows.md

## Everything on one map `/map/`

**What does it look like, and on which devices?**

> The FarCast app, for now only on a Mac, shows everything you run as places on one large map. Lines show which services each app contacts. So far the map is for looking: opening an app in its place, and using it there, comes later.

- **On the page:** What you see; How you get around; It does not guess; On the Mac first
- **Rests on:** farsight/client/apple/README.md, docs/adr/0021-farsight-native-client.md, docs/adr/0022-app-to-app-through-fatline.md, docs/adr/0026-publishing-an-application.md, PLAN.md (Phase 7)

## How it works `/how-it-works/`

**What are the parts, and what does each one do?**

> FarCast is made of a few parts, each with one job: a private door, a public door, a watcher, a store for your files, a spending guard, a builder and a screen. Most of them run in the cloud. The last one is on your device. An eighth part, a thinker for private AI, is planned.

- **On the page:** Who does what; The way of a file; The way of an app; Rules that every part keeps
- **Rests on:** README.md, AGENTS.md, fatline/README.md, shrike/README.md, technocore/README.md, planck/README.md, datasphere/README.md, allthing/README.md, docs/adr/0026-publishing-an-application.md

## What gets in and out `/how-it-works/in-and-out/`

**How are my apps kept to what I agreed, and how do I get in?**

> Your FarCast has two doors: a private one for your apps and for you, and a public one for visitors of your websites. The public one is not there until you open it.

- **On the page:** One is private, one is public; How an app gets out; How you get in; How visitors get in; Who keeps an eye on it; What goes through neither door
- **Rests on:** fatline/README.md, shrike/README.md, planck/README.md, docs/adr/0005-fatline-data-plane-ingress.md, docs/adr/0013-per-application-egress-identity.md, docs/adr/0022-app-to-app-through-fatline.md, docs/adr/0026-publishing-an-application.md

## How your files are locked `/how-it-works/files-and-keys/`

**How are my files locked, and where are the keys?**

> A part called DataSphere scrambles each file and its name before the cloud stores it. The main keys stay on your device, the one you installed from. For now that is a Mac. The keys your apps work with are sent to your FarCast, which keeps them only in memory.

- **On the page:** Where each key is; What happens to a file; Your apps’ passwords; Why storage locks itself; What changing keys repairs
- **Only if they want more:** Which method is used? Can the size of a file give something away? How large can a file be?
- **Rests on:** datasphere/README.md, datasphere/docs/blob-format.md, docs/adr/0008-in-cluster-key-delivery.md, docs/adr/0018-thin-device-storage.md, farsight/cli/README.md, docs/design/instance-certificates-design.md

## The spending guard `/how-it-works/spending/`

**How does FarCast know what I spend, and what does it switch off?**

> A small program called TechnoCore runs inside your FarCast and works out your spending every 30 seconds. When its estimate reaches your limit it switches off your apps, the most expensive first. Your storage stays on, and so does the private door, through which you come in.

- **On the page:** How it knows what you spend; What it switches off; A budget for your websites; What it cannot count
- **Only if they want more:** Why does it not read my bill by itself? Can I see what one app costs? Which month does it use? Can it make my apps smaller to save money? Why does it never add copies of a busy app?
- **Rests on:** technocore/README.md, docs/adr/0009-technocore-kernel-and-cost-metering.md, docs/adr/0016-adaptive-resources.md, docs/adr/0026-publishing-an-application.md, allthing/README.md

## From code to a running app `/how-it-works/running-an-app/`

**What do I add to my code, and what happens after I say run?**

> You add one small file to your code that names the program, points to its build recipe and lists every outside service it needs. FarCast shows you that list, builds exactly the version you approved, and starts it.

- **On the page:** The file; What happens when you run it; Updating and removing; Opening it to the internet; Later: letting it use your private AI; The helper library
- **Only if they want more:** Does my program need to change? Can one repository hold several programs? Can I use a private repository? What is set up once? Which tool builds my program? How long does it take?
- **Rests on:** manifest/README.md, docs/adr/0010-application-image-builds.md, docs/adr/0011-build-toolchain-mirroring.md, docs/adr/0013-per-application-egress-identity.md, docs/adr/0026-publishing-an-application.md, allthing/README.md, farsight/cli/README.md, sdk/go/README.md, docs/design/instance-certificates-design.md

## The access you give it `/how-it-works/cloud-access/`

**What do I paste into the cloud provider’s site, and what does it allow?**

> FarCast has to work in your cloud account, but it never asks for your password there. The device you install from, for now a Mac, makes its own keys and shows you a text without any secret in it. You paste that into the cloud provider’s site, and from then on the provider trusts this one device, for a few things only.

- **On the page:** How it is done; Three accounts, each with one job; Access that ends by itself; What the provider learns
- **Only if they want more:** What does the provider see each time? Can someone else still get in through my cloud account? Are the keys on my device safe? What do the two pastes for websites do? What if my company forbids this? Will it be the same on other clouds?
- **Rests on:** docs/adr/0024-paste-the-certificate.md, docs/design/install-wizard-design.md, docs/runbooks/adr-0024-m3b-install-walk.md, docs/runbooks/adr-0024-m3a-probe.md, docs/adr/0008-in-cluster-key-delivery.md

## Why it is built this way `/how-it-works/why/`

**What was chosen, what was turned down, and what does it cost me?**

> Every part of FarCast follows from two questions: does anyone else learn something about you, and can the bill surprise you? These are the main decisions, what we turned down, and what each one costs you.

- **On the page:** What it stands on; No headquarters; Closed, until you open it; A limit, always; Saying what is not protected
- **Only if they want more:** Why an app for Apple devices first? Is there a full snapshot I can go back to? Why is all of it open? Who made these decisions?
- **Rests on:** AGENTS.md, docs/adr/0003-gke-autopilot.md, docs/adr/0005-fatline-data-plane-ingress.md, docs/adr/0008-in-cluster-key-delivery.md, docs/adr/0009-technocore-kernel-and-cost-metering.md, docs/adr/0021-farsight-native-client.md, docs/adr/0024-paste-the-certificate.md, docs/adr/0025-allthing-depths-and-scheduled-windows.md, docs/adr/0026-publishing-an-application.md

## Get your own FarCast `/your-own/`

**What does it take to have one?**

> You need about 20 minutes, a cloud account with a way to pay, and a device to install from. For now the account has to be at Google Cloud, and the device has to be a Mac. Others will follow. The app guides you through eight steps, from choosing a cloud to the finished map. You choose, and hardly type anything. Nothing costs money before you say yes.

- **On the page:** What you need; How the installation goes; Three things to do first; If you do not like it
- **Only if they want more:** Is it a good idea for me? Do I need an account with you?
- **Rests on:** docs/design/install-wizard-design.md, docs/adr/0024-paste-the-certificate.md, docs/runbooks/adr-0024-m3b-install-walk.md, farsight/cli/README.md

## What works today `/today/`

**What is finished, and what comes next?**

> With a Mac, you can install FarCast on Google Cloud, run apps, open a website, and close it all down again. We say that something works only after trying it on a real cloud account. This page says when, and what comes next.

- **On the page:** What you can use; What comes next; What you may miss
- **Rests on:** PLAN.md, docs/runbooks/adr-0024-m3b-install-walk.md, docs/runbooks/adr-0023-m2-walk.md, docs/runbooks/phase-4-4-validation.md, docs/runbooks/phase-5-session-a.md, docs/runbooks/phase-3-validation.md, website/docs/launch.md, docs/design/instance-certificates-design.md

## How we test it `/today/how-we-test/`

**Why should I believe any of this?**

> We say that something works only after we have tried it on a real cloud account, step by step, and written down what happened. What fails stays in the notes. No outside expert has checked FarCast yet, and we say that too.

- **On the page:** A test we call a walk; Mistakes we would have missed; What a machine checks; Written by AI, decided by people; What nobody has tested
- **Rests on:** docs/runbooks/, check.sh, AGENTS.md, docs/adr/0002-backend-language-strategy.md, docs/backlog.md, PLAN.md (Phase 8)
