# Concourse

> The public side of an instance: how a stranger on the internet reaches an application that the operator chose to open, and nothing else.

FarCast has two ways in. **FatLine is the private one:** it lets in only holders of this instance's own certificates. **Concourse is the public one:** visitors have no certificate, so it takes everybody, and it leads only to the applications the operator has published. The two share no listener, no key and no process, so an attack on the public side does not touch the operator's way in.

This is the specification. The reasons, the prices and the risks are in [ADR 0026](../docs/adr/0026-publishing-an-application.md), accepted in part on 2026-12-24. Where this text and the ADR differ, the ADR is right until a phase lands and says otherwise.

> **Status, 2026-12-30. No application was ever opened to the internet on a real instance.** Phase P1 is built offline: the route record ([`routes/`](routes/)), the origin label on every application's Pod, the place of the app's door in a published application's Pod ([`planck/translate`](../planck/translate/)), what `farcast run` and `storage deploy` do with the record, the price of both containers in `ps`, and the door's lines kept apart in `logs`. The tests against a real Kubernetes API server, the ADR's five and two more, ran on 2026-12-25 and passed ([runbook](../docs/runbooks/adr-0026-p1-realapi.md)). Phase P2 is built offline too: TechnoCore's budget for public traffic and the lease that the entrance will need ([`lease/`](lease/)), and the operator's commands for the money. On 2026-12-27 its kernel ran on a real instance, with nothing published. Of P3 the three programs are built, offline: the visitors' entrance with its separate meter, the app's door and the certificate renewer. They have tests on one Mac and nothing more. A release `farcast` carries their images, and [`deploy/`](deploy/) renders the objects that put them into a cluster. `farcast publish` applies them and writes the route record *(built 2026-12-26, offline: `add`, `check`, `budget`, `rekey` and `rm`, [how](../docs/design/concourse-publish-design.md))*. `farcast redeploy` starts them anew with the images of the farcast that runs it *(built 2026-12-30, offline)*. `ps`, `costs`, `usage`, `logs` and the commands that deploy look at the public side and warn when visitors cannot come in *(built 2026-12-30, offline)*. `world` and `release` do not know these parts yet, so no instance should publish before they do. How P3 is built, step by step, is in [its design](../docs/design/concourse-p3-design.md). Everything below that is not in that list is a plan.

---

## What Concourse is, and is not

**It is** a strict and small way in. It reads the hostname a visitor asks for, finds the application the operator opened under that name, and carries the visitor's encrypted connection into that application's own Pod, where it is opened.

**It is not:**

- **something an application can ask for.** The manifest has no key for it and never will. Only the operator publishes, from their own machine, with a question that says what it means. See [the manifest's *Reserved* section](../manifest/README.md);
- **a way out.** Everything an application starts itself still goes through [FatLine](../fatline/README.md), deny-by-default;
- **a load balancer or a content network.** One entrance, one copy of the application, one speed limit;
- **a login, an upload or a live connection.** Version 1 opens *pages*, and later one short form. What does not work is in [What a website must do](../manifest/docs/website.md).

## Its parts

| Part | Image | Runs as | Built |
|---|---|---|---|
| visitors' entrance | `concourse-entrance` | a Deployment in `farcast-system` | the program: P3, built; its Deployment: P3, rendered by `deploy/`, applied by `farcast publish` |
| separate meter | the entrance's, started another way | a second container, `meter`, in the entrance's Pod | the program: P3, built; asked by TechnoCore from P2 |
| app's door | `concourse-door` | a container, `farcast-door`, in the published application's own Pod | its place in the Pod: P1; the program: P3, built |
| certificate renewer | `concourse-renewer` | a Deployment in `farcast-system` | the program: P3, built; its Deployment: P3, rendered by `deploy/`, applied by `farcast publish` |
| hall | `concourse-hall` | a Deployment in `farcast-system`, only for hostnames shared by several applications | P6 |

In everything the operator reads, the parts have their full names: *the visitors' entrance* and *the app's door*, never *the entrance* or *the door* alone. The word *gate* is not used, because on FarSight's map the IN and OUT gates are FatLine's.

## The way a visitor takes

1. The visitor's browser asks for `https://site.example`. Google's load balancer forwards the bytes. It has no certificate and opens nothing.
2. **The visitors' entrance** reads the TLS greeting only: the hostname, at most 16 KiB, within 5 seconds. An unknown or missing name is refused before any application is reached. It holds no key of any site and cannot open the connection.
3. It copies the encrypted bytes to **the app's door**, a small FarCast container in the application's own Pod, on port 10443. TLS ends there and nowhere before. The site's certificate and key are mounted in the app's door alone, and the application cannot read them.
4. The app's door applies the rules for *pages*, builds a new request and passes it to the application on port 8080, inside the Pod.

So the page is encrypted on Google's network all the way into the Pod. It is readable in the Pod, on a machine that Google runs, and it is public anyway.

## The route record

What is open is written in one small document in the instance, the ConfigMap `farcast-system/farcast-routes`. The package [`routes`](routes/) is the only code that reads or writes its format.

- **Its key is protocol, port and hostname.** Its value is a list of paths, each with a namespace, an application, that application's *origin*, the public key of its door and a kind.
- **Version 1 opens `https`, port 443, the path `/` and the kind `pages`, and nothing else.** The record already has a place for the rest. A value it does not open yet is refused as *later*, never ignored.
- **It is strict.** An unknown version, an unknown or a missing field, a field written twice or a hostname that appears twice is refused. A command that cannot read the record refuses to go on. It never acts as if nothing were public. The one exception is the way out: `farcast publish rm <instance> --everything` closes all that is public without a readable record, and writes a new one with nothing open.
- **Only `farcast publish` writes it,** at the version it read, so a change that another machine made since then is not overwritten. TechnoCore may read it and never writes it.
- **It is there from the kernel's first deploy on,** empty, at revision 0 *(since 2026-12-25, built offline, walked 2026-12-27)*. `farcast kernel deploy` makes it before TechnoCore gets the right to make a ConfigMap of any name, and leaves one that is there as it is. An empty record means that the instance has never published, unless the visitors' entrance is there or TechnoCore has seen something public. Then somebody deleted the real one, and every command says that it was lost *(since 2026-12-27, built offline)*. A record is empty only while it holds nothing at all: with any value in it, it has a revision of 1 or more and a first day.
- **Every write raises its revision,** a plain number. The parts of Concourse answer with the revision they work with, so `farcast publish` can wait until a change has reached them.
- **It stays after the last site is closed,** and says since which day the instance has had something public, because the bill for a flood comes later.
- Hostnames stay in this record. They are in no label, no argument and no object name, because the provider can keep those in its log for 400 days.

### The origin

A route belongs to a repository, not only to a name. `farcast run` puts a label, `farcast.sofmon.com/origin`, on every application's Pod: a digest over the instance, the namespace, the repository and the path of the manifest. `publish add` records the origin of the application it opens, and the cluster will let the visitors' entrance reach only Pods with that name **and** that origin.

So other code deployed under the same name, from any machine and with any flag, gets no visitors, no door and no certificate. `run` refuses it first and says why. Moving the manifest file inside its repository changes the origin too. The version that is online stays online, and `run` refuses the next one until the operator closes the address and publishes the application again.

The digest is not a secret. Whoever guesses the repository can check the guess.

## What `farcast run` does with it

- `run` never publishes.
- It keeps the app's door in an application that is already published from the same repository and manifest, counts what that container costs, and shows *public at https://site.example*.
- It refuses another repository in a namespace that holds a published application, also under `--replace-repository`.
- It reads the record again after its builds. If what is public has changed since, it stops before it deploys anything.
- New commits of the same repository go live at the operator's next `run`. **So whoever can push there can change what the public sees.** `run --yes` does this without a question.

## What it costs, and what stops it

Public traffic will have a monthly budget of its own inside the instance's one cost limit. The entrance will serve only while it holds a *lease* from [TechnoCore](../technocore/README.md): permission for a stated number of bytes, for a few minutes. When the budget is used, or the instance reaches 90% of its limit, the site closes. Private applications are not stopped for it. TechnoCore's half is built, offline (P2, [its README](../technocore/README.md#what-visitors-may-cost)). The entrance's program is built (P3), and `farcast publish add` starts it (built, offline). On a real instance only the kernel has run, with nothing published (2026-12-27). The figures are in ADR 0026, *Costs*.

The operator's commands for the money are built too, offline. `farcast kernel deploy --cost-limit` changes the instance's limit. `farcast kernel confirm --public-cost` says which part of a bill was for data that strangers sent, so that part can close the site and never stops an application. `farcast costs` shows what the site sent, what strangers sent, and why the site is closed.

**What no budget limits is data that strangers send to the address.** Only `farcast publish rm <instance> --everything` ends that, because it takes the public load balancer away. `farcast costs` says so when the total is over the limit.

## What the provider sees

- **Of a published site:** the address of everyone who visits it, when, and how much they load. That is new. On the private side Google sees the operator's connection only.
- **The hostname,** in the greeting of every visit, in public DNS and in the public certificate logs.
- **Not the pages on the way.** They are encrypted until they are inside the Pod. If Google looked inside its own machines, it could read them there, and the certificate's key too.

## Development

```bash
go test -race ./concourse/...
```

`routes` and `lease` use Go's standard library alone, so every part can read the record and speak about the lease: the CLI, the kernel and Concourse's own programs. `lease/leasetest` is an entrance for tests, with a clock the test moves.

| Package | What it is |
|---|---|
| [`routes`](routes/), [`lease`](lease/) | the route record; the lease and its encrypted call |
| [`entrance`](entrance/), [`greeting`](greeting/) | the code that strangers reach at the visitors' entrance. Neither uses a TLS, HTTP or certificate library |
| [`meter`](meter/) | the separate meter |
| [`door`](door/), [`doorrules`](doorrules/) | the app's door, and the rules that farcast gives it |
| [`renewer`](renewer/), [`order`](order/), [`authority`](authority/) | the certificate renewer, one order at an authority, and the authorities it knows. `order/ordertest` is an authority for tests |
| [`sitecert`](sitecert/), [`certstatus`](certstatus/) | an application's certificates in their Secret, and what the renewer says about them |
| [`dnsrecords`](dnsrecords/) | the two standing DNS records, read the same way by every part |
| [`cmd`](cmd/) | the three programs |
| [`deploy`](deploy/) | the objects that put the entrance, the meter and the renewer into a cluster, with their Secrets, rights and policies. Only farcast imports it. An application's own part, the app's door, is in `planck/translate` |

`concourse/internal` holds what only these need.

| Phase | What it brings | State |
|---|---|---|
| **P1** | the record, the origin, the shape of the Pod | built offline, 2026-12-24 to 2026-12-25 |
| **P2** | the kernel's half: budget, lease, the price of traffic | built offline, 2026-12-24 to 2026-12-25; the kernel ran with nothing published 2026-12-27 |
| **P3** | entrance, door, renewer, `farcast publish` | begun on 2026-12-25: the three programs, their objects for the cluster and `farcast publish` are built offline, the rest is not ([steps](../docs/design/concourse-p3-design.md#steps)) |
| **P4** | the first walk with a test website, billable | not walked |
| **P5** | a real site opens | |
| **P6** | several applications under one hostname, through the hall | decided, later |

The rest, with the tests each phase must pass, is in [ADR 0026](../docs/adr/0026-publishing-an-application.md).
