# ADR 0026 — Publishing an Application: the Operator Opens It to the Internet, the Repository Never Does

**Status:** Accepted in part (2026-12-24) by the operator. Proposed on 2026-12-23. Of what is below, the first two preconditions (*What must be true first*) and P1 and P2 (*Phases*) are built. P1 and P2 were built 2026-12-24 to 2026-12-25, offline, and P1's tests against a real API server ran on 2026-12-25 and passed. P3 is begun: its three programs were built on 2026-12-25 and `farcast publish`, which starts them, on 2026-12-26, both offline ([design](../design/concourse-p3-design.md)). No application was ever opened on a real instance.

- **Accepted:**
  - what the operator asked for: only the operator can open an application, certificates come from the cloud provider where that is possible, and public traffic is encrypted inside Google's network too;
  - what the operator settled on 2026-12-24: a hostname and a path together can lead to different applications, and such a hostname is opened in a Pod of its own, which is built after the first site is open (decision 14); the name *Concourse* for the public side (decision 4); and a small kind of route that lets visitors send one short form (decision 15);
  - the building of P1 to P3, beside FarSight and AllThing. Concourse goes to main before AllThing's 6.1 (*Choices*, 9);
  - two walks before farcast.one, each asked for first (*Choices*, 12), and that farcast.one may stay (*Choices*, 6);
  - that `run --yes` may update a published application of the same repository, but not on a hostname shared by applications from different repositories (*Choices*, 5), that version 1 carries a separate meter (*Choices*, 8), and that the bill for a flood of strangers' data may close the site but stops no private application (*Choices*, 13);
  - on 2026-12-25: the starting budget and speed (*Choices*, 3), the two pastes and the exception to ADR 0024 (4), 7 days for a security fix (7), the query string (10), and how the instance's own certificates are renewed (*What must be true first*, 3). Five smaller answers of that day are under *Added since* at the end.
- **Still a proposal,** until the operator answers: *Choices*, 2, with its recommended answer. It is asked when a cloud without a suitable authority is to be supported.
- **The details:** the operator did not decide the other rules and numbers below one by one. They are this ADR's way to do it, and P1 to P3 build them as they are written here.

Prices are list prices read on 2026-12-23. The visitors' entrance, the door and the hall were tried in a small prototype on one Mac. The form and its counting line (decision 15) were not. Nothing here was measured on a FarCast instance.

**Date:** 2026-12-23

**Relates to:**
- **Keeps:**
  - [ADR 0005](0005-fatline-data-plane-ingress.md) decision 5: the operator's tunnel stays mutually authenticated and is never relaxed. Public traffic gets an entrance of its own;
  - the rule of [ADR 0015](0015-what-the-boundary-can-measure.md) decision 1 for FatLine: a shared component copies encrypted traffic and never opens it. The visitors' entrance follows it too. The hall of decision 14 is the one exception, by the operator's choice, and only for a hostname that carries paths.
- **Amends:**
  - [ADR 0009](0009-technocore-kernel-and-cost-metering.md): the kernel meters public traffic and sees a second load balancer. It stops the *visitors' entrance* (the new component that takes visitors' connections) on a budget of its own and at 90% of the limit, where decision 9 only warns today, and when the separate meter shows that it does not keep to its lease, or stays silent. A bill the operator enters can carry a second amount, for data strangers sent to the public address. It counts in the total and stops no application (decision 10);
  - [ADR 0015](0015-what-the-boundary-can-measure.md) decision 5: two network figures now reach the kernel, because something is enforced on them: the bytes the entrance says it has sent, and the bytes the separate meter has read. The entrance's counts of connections and refusals come with it, only to be shown (decision 12). From P6 a third one does, what the hall fetches;
  - [ADR 0016](0016-adaptive-resources.md): the kernel never resizes a published application, up or down. Its Pod has two containers, and decision 7 there already refuses such a Pod;
  - [ADR 0021](0021-farsight-native-client.md) decision 2: a digest of the repository, not its name, now rests in the cluster, on every application's Pods, published or not;
  - [ADR 0022](0022-app-to-app-through-fatline.md) (Proposed): an application may admit a second FarCast component, the visitors' entrance, when the operator says so. The TLS container in the application's Pod, which ADR 0022 describes and defers, is built here first, for public traffic. The hall opens TLS in a shared component, which ADR 0022 refuses for FatLine;
  - [ADR 0023](0023-one-download-farcast.md): four more embedded components, and `farcast publish` joins the commands with `--plan` and `--confirm`;
  - [ADR 0024](0024-paste-the-certificate.md): two more pastes by a project Owner, one before publishing and one to give the address back, and a named exception to decision 2 (decision 8 below).
- **Constrained by:**
  - [ADR 0013](0013-per-application-egress-identity.md): a component on attacker-controlled bytes gets no cluster credential;
  - [ADR 0019](0019-what-the-cluster-tells-its-provider.md): what the provider's audit log keeps.
- **Leaves to its own ADR:** the operator's own access to application interfaces, the tile ingress of [ADR 0021](0021-farsight-native-client.md) decision 5. That is private traffic inside the tunnel. This is public traffic outside it.

---

## Context

The operator's brief, on 2026-12-23 (typing corrected):

> *"Currently FarCast can run apps, but those apps cannot serve internet connections. I would like to change this. … I want to be able to specify requests on which protocol (let's start with HTTP over SSL, later we can have TCP, UDP, etc.), hostname, and port will be reverse proxied (ingress) to which app. It is important that this setup cannot be requested by the app (from its git repository) but needs to be set explicitly by the operator."*

> *"The first [use] for this will be a FarCast instance to host an app that serves a website (it will be used for the farcast.one website)."*

> *"On the certificates, for the ingress, if we can get those from the cloud provider I would prefer this. Let's Encrypt is nice but I do not want to tie FarCast to it."*

And after the first draft, which passed public pages to the application as plain HTTP:

> *"I would prefer it if the traffic is encrypted within Google's network even for public pages. I remember that Google's load balancer does not validate the certificates on the internal instance that receives the calls. … So maybe having the public line encrypted end-to-end is not that troublesome if, for example, the new gate has a self-signed HTTPS."*

> *"We still need farcast.one to not show as an untrusted certificate in the client's browser."*

And on 2026-12-24:

> *"I want it encrypted end to end, but also it would be best if specific domain+paths are redirected to different apps (pods). So we need to balance the installation of the certificates, or we would terminate the trusted certificate on the gate and use self-signed certificates between the gate and the pods."*

Shown the options, with who can read a page in each, the operator chose to open such a hostname *"in a separate Pod"*. The *gate* in the operator's words above is the part this ADR now calls the *visitors' entrance*.

**In short:**

1. **Yes, for HTTPS on port 443, and at first only for public pages that people read:** no login, no upload, and no form that uses `POST` (the full list is in decision 5). Before farcast.one opens comes one short form, at an address the operator names (decision 15). TCP and UDP fit the same record later.
2. **Only the operator's `farcast publish` opens an application.** Nothing in a repository can.
3. **An application with a hostname to itself: the visitor's encryption runs unopened from the browser into that application's own Pod.** Google's load balancer and the visitors' entrance, a part of FarCast, only pass it on. Google still runs the machine that opens it.
4. **Browsers trust the certificate, with no warning.** On Google it is signed by Google's public authority, for a key the instance makes, over an open standard. So another authority can be added. Version 1 works with Google's alone.
5. **Several applications can share a hostname, each under its own path.** Then one more FarCast part, the hall, has to open the traffic to read the path. It encrypts it again for the application's Pod, with self-signed certificates that both sides know exactly. It is built after the first site is open (*Phases*, P6).

### What the research found

1. **The hard part is not the proxy. It is the bill.** A public address lets strangers spend the operator's money. The kernel meters Pod requests and one named load balancer ([`technocore/kernel/reconcile.go:554-581`](../../technocore/kernel/reconcile.go)). It does not count bytes that leave, and Google's own spend caps cover neither GKE nor network traffic. One machine can send up to 7 Gbps, about $375 an hour at the dearer network tier. The provider's bill shows it about a day later.
2. **"The repository cannot ask" needs more than a missing key.** The manifest parser already refuses unknown keys. But `run` compares a deployment's repository only with this machine's own record ([`run.go:2142-2163`](../../farsight/cli/internal/cli/run.go)). From another machine, or under `--replace-repository`, different code deployed under the same names would inherit a public hostname in silence.
3. **Most "certificates from the cloud" are the wrong kind.** A provider can sign a key the instance made, make the key itself and hand over a copy, or keep the key and open the traffic on its own load balancer. Only the first fits FarCast (decision 7).
4. **A public entrance cannot share FatLine's.** ADR 0005 decision 5 forbids it. FatLine also carries the operator's recovery path and all egress, and on 2026-12-23 its public listener had no timeouts (precondition 2).
5. **An ordinary web application speaks plain HTTP.** Something has to end the visitor's TLS session. Wherever that is, the page is readable there, on a machine the provider runs. If it ends outside the application's own Pod, the page must cross Google's pod network once more. Google encrypts that network between machines, but with its own keys.
6. **A self-signed certificate cannot face the visitor here, but it can work behind the entrance.** It works behind Google's own web load balancer too. That balancer [accepts any certificate](https://docs.cloud.google.com/load-balancing/docs/ssl-certificates/encryption-to-the-backends) from a server behind it. But it also holds the site's key, opens every visit and reads it before it encrypts again. FarCast's balancer only passes bytes, so the visitor's browser itself checks the first certificate it meets. A browser refuses a self-signed one. Between the entrance and the application's Pod a self-signed certificate would work. The hall of decision 14 does that.
7. **A path cannot be chosen without opening the traffic.** It is inside the encryption, and one connection carries requests for many paths. No product was found that does it. The [Kubernetes Gateway API](https://gateway-api.sigs.k8s.io/reference/api-types/tlsroute/), nginx, Traefik and Envoy choose by hostname alone when they pass TLS on.
8. **Applications on one hostname have no wall between them in the visitor's browser,** wherever the traffic is opened. In Chrome 159, a page under `/docs` read what the main site had stored, read and changed the main site's page, and showed the main site's `/login` address over its own content. With a hostname of its own it could do none of these. No certificate changes that.

### Words used below

- **Publish**: make one application reachable by anyone on the internet.
- **Route**: one line that says which protocol, hostname, port and path lead to which application. Until P6 the path is always `/`.
- **Concourse**: the public side of an instance, a new FarCast module beside FatLine. It has four parts: the visitors' entrance, the doors, the hall and the certificate renewer. The operator chose the name on 2026-12-24, after the Grand Concourse in the *Hyperion Cantos*: one public street whose pieces stand on different worlds.
- **Separate meter**: a second small container in the visitors' entrance's Pod. It reads how many bytes that Pod has really sent, so that TechnoCore can check the entrance's own count (decision 10). It belongs to the entrance and is not a fifth part.
- **Entrance**, in full the *visitors' entrance*: the part of Concourse that takes public connections. It reads the hostname and passes the encrypted bytes on.
- **Door**, in full the *app's door*: a small new FarCast container inside a published application's own Pod. It ends the visitor's TLS session, or the hall's on a hostname with paths, and applies the rules for public requests.
- **Hall**: the new FarCast Pod behind the entrance. The hall opens hostnames with paths, and leads each request to the right application's door (decision 14). It runs only while such a hostname is published.
- **Path**: the part of an address after the hostname, such as `/docs`.
- **Kind**: which set of rules the door applies to a route. `pages` is for reading (decision 5), `form` adds one short form (decision 15), and `app` comes later.
- **Counting line**: an encrypted connection between the entrance and a door. On it the door asks whether a visitor has already sent too many forms today (decision 15).
- **Renewer**, in full the *certificate renewer*: the part of Concourse that requests the site certificates, the first one and every later one. It signs nothing itself. The certificate authority does that, for example Google.
- **`CAA` record**: a DNS entry that says which certificate authority, and which account there, may issue for a hostname.
- **Lease**: TechnoCore's permission for the entrance to send, or for the hall to fetch, a stated number of bytes, for a few minutes.
- **P0 to P6**: the steps in which this would be built, listed under *Phases*. P4 is the first test on a real, paid instance, and P6 builds the hall.
- **[inf]**: our own conclusion. No source says it, and nobody has tested it.

### The parts and their connections

Two drawings of what the decisions below describe. The parts of Concourse are violet. The gray boxes are not part of it. A dashed frame is one Pod, or in the second drawing the whole cluster. Of this, the route record's format, the door's place in the application's Pod, TechnoCore's part, the three programs and their objects for the cluster are built, all offline. `farcast publish` applies them, and none of it ever ran on a real instance.

**The way of a visitor.** farcast.one is the case on the left: one application with a hostname to itself. The hall and the two Pods behind it are the case with paths, from P6. Everything from the visitors' entrance down runs in the instance's cluster.

```mermaid
flowchart TB
    browser["Visitor's browser"]
    balancer["Google's load balancer<br/>only passes bytes on"]
    entrance["<b>Visitors' entrance</b><br/>Pod concourse-entrance<br/>reads only the hostname"]
    hall["<b>Hall</b>, from P6<br/>Pod concourse-hall<br/>opens TLS, reads the path"]
    subgraph podA["Pod A: farcast.one"]
        direction TB
        doorA["<b>App's door</b><br/>container farcast-door<br/>opens TLS"]
        appA["Application A"]
    end
    subgraph podB["Pod B: example.com/"]
        direction TB
        doorB["<b>App's door</b><br/>container farcast-door<br/>opens the second TLS"]
        appB["Application B"]
    end
    subgraph podC["Pod C: example.com/docs"]
        direction TB
        doorC["<b>App's door</b><br/>container farcast-door<br/>opens the second TLS"]
        appC["Application C"]
    end
    browser ==>|"port 443"| balancer ==> entrance
    entrance ==>|"hostname with<br/>one application:<br/>door, port 10443"| podA
    entrance ==>|"hostname<br/>with paths"| hall
    hall -.->|"door, port 10444"| podB
    hall -.->|"door, port 10444"| podC
    doorA -->|"port 8080"| appA
    doorB -->|"port 8080"| appB
    doorC -->|"port 8080"| appC
    classDef part fill:#EEEDFE,stroke:#534AB7,color:#26215C
    classDef other fill:#EFEFEF,stroke:#5E5E5E,color:#2C2C2C
    classDef frame fill:none,stroke:#878787,stroke-dasharray:5 4
    class entrance,hall,doorA,doorB,doorC part
    class browser,balancer,appA,appB,appC other
    class podA,podB,podC frame
```

In this drawing:
- **Thick line:** the visitor's own TLS session, with the certificate that browsers trust.
- **Dotted line:** a second TLS session, with self-signed certificates that both sides know exactly.
- **Thin line:** plain HTTP, inside one Pod only [inf].

Google runs the machines on which the door and the hall open the traffic (*What the provider still sees*).

**How the parts get their routes, certificates and budget.** Visitors reach none of these connections. Here a line shows only who writes, reads or calls, not how it is encrypted. TechnoCore's call is encrypted (decision 10). The renewer's call to FatLine begins in plain HTTP (decision 8).

```mermaid
flowchart TB
    publish["farcast publish<br/>on the operator's machine"]
    authority["Google's certificate authority"]
    subgraph cluster["The instance's cluster"]
        routes["Route record<br/>ConfigMap farcast-routes"]
        entrance["<b>Visitors' entrance</b><br/>holds no site key"]
        technocore["TechnoCore<br/>grants bytes<br/>from the budget"]
        renewer["<b>Certificate renewer</b><br/>Pod concourse-renewer"]
        fatline["FatLine<br/>lets the renewer reach<br/>only this authority"]
        secretHall["Certificate Secret<br/>of the hall, from P6"]
        secretApp["Certificate Secret<br/>of one application"]
        hall["<b>Hall</b>, from P6<br/>hostnames with paths"]
        door["<b>App's door</b><br/>hostname with one application"]
    end
    publish -->|"writes"| routes
    routes -->|"read by"| entrance
    technocore -->|"lease"| entrance
    technocore -->|"lease"| hall
    routes -->|"read by"| hall
    routes -->|"read by"| renewer
    renewer -->|"writes"| secretHall
    renewer -->|"writes"| secretApp
    renewer -->|"requests certificates"| fatline --> authority
    secretHall -->|"read by"| hall
    secretApp -->|"read by"| door
    classDef part fill:#EEEDFE,stroke:#534AB7,color:#26215C
    classDef other fill:#EFEFEF,stroke:#5E5E5E,color:#2C2C2C
    classDef frame fill:none,stroke:#878787,stroke-dasharray:5 4
    class entrance,hall,door,renewer part
    class publish,authority,routes,fatline,secretHall,secretApp,technocore other
    class cluster frame
```

**Not drawn:**
- the entrance's port 80 (decision 6);
- the look at the DNS records, before a site opens and every few minutes after (decisions 5 and 8);
- the self-signed keys between the hall and the doors, and each door's list of paths. farcast makes them, not the renewer (decision 14);
- the counting line, which the entrance opens to the door of an application with a form (decision 15);
- the separate meter in the entrance's Pod, which TechnoCore asks how much the Pod has sent (decision 10);
- the renewer's account key at the certificate authority. It is on the operator's machine and in a Secret of its own (decision 8);
- what `farcast publish` makes before it writes the route (decision 1);
- that TechnoCore reads the route record too (decision 2), and stops the entrance and the hall when the budget is used, when the instance is at 90% of its limit, or when the separate meter shows that the entrance does not keep to its lease, or stays silent (decision 10);
- the network policies of the entrance, the hall and the published applications (decisions 3, 4 and 14);
- the cluster's API, through which `farcast publish` and the renewer write.

---

## Decisions

**1. Only the operator publishes, with a command, and never in a file an application ships.**

```
farcast publish add    <instance> https://farcast.one --app farcast-one/web --budget 10
farcast publish budget <instance> 10 [--mbps 10]     (changes it, and reopens a closed site)
farcast publish rm     <instance> https://farcast.one
farcast publish check  <instance>
farcast publish rekey  <instance>        (new certificates after a site key may have leaked, decision 8)

farcast publish add    <instance> https://farcast.one --app farcast-one/web --form /board/write (one short form, decision 15)
farcast publish form   <instance> https://farcast.one --close                   (or --open)

farcast publish add    <instance> https://farcast.one/docs --app docs/web        (a path, from P6, decision 14)
```

- `add`, `budget`, `rekey` and `form --open` take `--plan` and `--confirm <digest>`, or ask in a terminal. **`--yes` is refused.** `rm` and `form --close` take them too, and also accept `--yes`, because they only close something.
- The first `add` of an instance starts with a paste by a project Owner (decision 9). The question comes after it, and states what becomes true:
  - *anyone on the internet can read everything this application serves, and a flaw in it would open its stored data, its secrets and its approved hosts*;
  - what will not work for a public page (decision 5);
  - strangers can send text into the application through links, and one that stores such text can be filled by them (decision 5);
  - **the application restarts once,** and goes back to one copy at the standard size;
  - the hostname enters public certificate logs for good;
  - the standing cost, the most that visitors' downloads may cost, and that data strangers send *to* the address is not limited (decision 10).
- The first time, it also asks the operator to accept the certificate authority's agreement, and links it. Google's lets it refuse or revoke a certificate at its own judgement.
- **After the yes, `publish add` writes in a fixed order:** the empty certificate Secret and the renewer's right to it (decision 8), the door's own key and its small ConfigMap (decisions 14 and 15), then the application with its door, then, once the new Pod is ready, the policy that admits the entrance to it (decision 3), and the route last. If the Pod is not ready within 5 minutes, it takes the door out again, records no route and says why, for example that nothing answers on port 8080 at the Pod's address.
  - The first time, the entrance, its load balancer and the renewer are made only after the new Pod is ready, just before the route. So a failed first `publish add` leaves nothing running that costs money. The entrance's key for the counting line is made before the Pod, because the ConfigMap needs its public half.
  - **A second hostname for an application that is already published changes only the route record and, if needed, the door's rules in the ConfigMap.** It does not touch or restart the Pod, and if it fails, the first hostname stays open.
- **`publish` and `redeploy` need no manifest.** They read the image from the running application and apply its complete Deployment and Service, from the same code `run` uses. They never send its Secret, its ConfigMap or its own NetworkPolicy, because that would replace its credential and its approved hosts.
- The manifest gets no key for this, now or later. A test will name `ingress`, `routes`, `hostname`, `port`, `public` and the like as refused, so a later change cannot add one by accident. Until P1 the parser also ignored a second YAML document in the same file without a word. Now it refuses it.
- `run` does not publish. It keeps the door in an application that already is published, and shows *"public at https://farcast.one"* for it. If the route record is there and cannot be read, `run` refuses. It never deploys without the door because it could not look. It reads the record again after its builds, just before it applies the application, because a route can change while they run. If the new manifest no longer names an application that is published, that one stays deployed and public, and `run` says so.

**2. A route is a small typed record, kept in the instance.** Its key is protocol, port and hostname. Its value is a list with one entry for each path: the path, a namespace, an application, that application's origin (decision 3), the public key of its door (decisions 14 and 15) and a kind (decision 5). For the kind `form` the entry also names the form's addresses, says whether the form is open, and how many a day one visitor's address may send (decision 15). Until P6 the list has one entry, for `/`. From P6 an entry can be *waiting*. The record then also says for each hostname whether it is opened in the Pod or in the hall, and whether it ever carried paths (decision 14). Beside the routes, the record holds one budget and one speed limit for the whole instance (decision 10), the digest of the door's image, so `run` renders the same door from any machine, and the address of this instance's ACME account, so the entrance and the renewer know which `CAA` record to look for. The kernel may read the record and never write it.

- It lives in its own ConfigMap, `farcast-system/farcast-routes`, with its own version. It is not in FatLine's egress policy: an older FatLine refuses to start on a version of that document it does not know.
- `publish` writes at the version it read, so two machines cannot overwrite each other.
- Version 1 accepts `https` on port 443 and nothing else. The record has a place for a path and for all three kinds from the start. Until P6 only `/` is accepted, and `form` only once decision 15 is built. Other values are refused with *"later"*, not ignored.
- Hostnames stay out of Pod arguments, labels and object names, because the audit log can keep those for 400 days.
- The entrance reads the record as a mounted file. A running entrance keeps its last good table when it meets an unknown version or a duplicate. A starting one serves nothing. The hall will do the same.

**3. A route belongs to a repository, and the cluster enforces it.**

- `run` puts an **origin label** on every application Pod: a digest over the instance, the namespace, the repository and the manifest's path. P1 fixes one spelling for each of the four, so the same repository always gives the same digest, and an encoding that fits the 63 characters of a label.
- **Moving the manifest file inside its repository therefore stops the site's updates.** `run` refuses the new version and says why, and the version that is online stays online. To go on, the operator closes the address, runs the new version and publishes it again.
- `publish add` records the origin of the application it opens. It also writes a separate NetworkPolicy that admits the entrance only to Pods with that name **and** that origin, and only on the door's port, 10443. The entrance is never admitted to port 8080, so it cannot send plain HTTP to an application at all. The hall gets the same kind of policy, with the same name and origin, on the door's second port. The other applications of the same deployment cannot reach the door today, but only because their own outgoing rules do not allow it. The incoming rule of the published application admits everything in its namespace, on every port ([`planck/translate/workload.go`](../../planck/translate/workload.go); [ADR 0022](0022-app-to-app-through-fatline.md), Context, point 1), so a Pod there that farcast did not write could reach the door past the entrance. The door therefore never trusts a caller for its place in the network. *(Corrected 2026-12-25: this said that such applications can reach each other.)*
- `run` puts a door into a Pod only when namespace, application and origin all match the record.
- Different code under the same name therefore gets no visitors, no door and no certificate, whichever machine deployed it and whatever flags were used. `run` refuses it first, with a message. It refuses every other repository or manifest in a namespace that holds a published application, also when the new manifest does not name that application, and also under `--replace-repository`.
- An application deployed before origin labels existed needs one `run` before it can be published. So does one that is stopped.
- New commits of the same repository go live at the operator's next `run`, from whichever branch it names. **So whoever can push there can change what the public sees.** The question and `run` say so. `run --yes` does this without asking (*Choices*, 5).

The digest is not a secret. Anyone who guesses the repository can confirm the guess.

**4. The public side is a module of its own, Concourse, apart from FatLine. Its first part is the visitors' entrance.**

- The entrance has its own Deployment, Service, address, label and image. It shares no listener, key or process with the tunnel. `farcast redeploy`, which today updates only FatLine and Shrike in its Pod, will update the entrance, the hall, the certificate renewer and every door too. It replaces their Pods even when nothing in them has changed, because it is also the cure for a part that was taken over (decision 8). An apply that changes nothing would replace no Pod.
- **The names.** The module's folder is `concourse/`. As with DataSphere and its keyholder, the module has the name from the books and its parts have plain ones:

  | Part | Image | Runs as |
  |---|---|---|
  | visitors' entrance | `concourse-entrance` | a Deployment, `concourse-entrance` |
  | separate meter (decision 10) | the entrance's, started another way | a second container, `meter`, in the entrance's Pod |
  | app's door | `concourse-door` | a container, `farcast-door`, in the published application's Pod |
  | hall (from P6) | `concourse-hall` | a Deployment, `concourse-hall` |
  | certificate renewer | `concourse-renewer` | a Deployment, `concourse-renewer` |

  - In everything the operator reads, the parts are called by their full names. The word *gate* is not used for them: on FarSight's map the IN and OUT gates are FatLine's, and elsewhere in the project a gate is a check that must pass.
  - **The website speaks of two doors, and the app's door is neither of them.** On 2026-12-24 the operator decided that both stay doors there, and that the pages must be clear about which is which: FatLine is the private one, Concourse the public one. The app's door is only one part of Concourse, inside the application's Pod. So in everything the operator or a visitor reads, the parts have their full names, *the app's door* and *the visitors' entrance*, never *the door* or *the entrance* alone. Only this ADR and the design of the website's discussion board use the short words. Until the pages are changed, *the door* means FatLine there.
  - FarSight shows one entry, *Concourse*, beside TechnoCore, FatLine, Shrike and DataSphere, with the words *visitors' entrance* under it.
  - When the kernel stops the entrance, FarCast says that *visitors cannot come in*. It does not say that Concourse has stopped, because the renewer keeps running.
- **The entrance reads only the TLS greeting:** the hostname, and whether it offers one of two protocol names that no visitor may use, `acme-tls/1` (decision 5) and the name of the counting line (decision 15). At most 16 KiB, and within 5 seconds. It looks the name up, connects to that application's door, or to the hall if the hostname is opened there, sends the greeting on and copies bytes in both directions.
- **It holds no key of a published site and cannot open a visitor's session.** It also holds no Kubernetes token, no key of the instance CA and no storage identity. It has a key for its talk with TechnoCore (decision 10) and one for the counting line (decision 15). Neither opens anything a visitor sends.
- Its NetworkPolicy lets in visitors from any address on the two public ports, TechnoCore's lease call, and TechnoCore's question to the separate meter on a port of its own (decision 10). It lets the entrance reach the doors of published applications, the hall and DNS. Nothing else.
- **It connects to the door directly, not through FatLine.** FatLine accepts only holders of this instance's certificates, and visitors have none. FatLine also carries the operator's recovery path, storage and all egress, which must keep working while the public side is attacked. And it would add nothing: it would only copy the same bytes once more. Everything the application itself starts still goes through FatLine.
- Its Service is a second L4 passthrough load balancer. Google's balancer forwards bytes. It has no certificate and opens nothing.
  - It is set to keep each visitor's own address (`externalTrafficPolicy: Local`), or the limits below would hit everybody at once.
  - It names its load-balancer class from the first apply, because that cannot be changed later.
  - It uses Google's cheaper network tier, **Standard**, whose price does not depend on where a visitor is. The cost of that: visitors with IPv6 only cannot reach the site, and changing the tier later changes the address.
- One replica at first. The application behind it has one too, and one entrance keeps the cost control simple.
- From the first commit it has a time limit for the greeting and for idle connections, a lowest speed below which a stalled answer is cut, and connection limits in total and per visitor address. It cannot count requests, because it cannot read them. The door limits those. It keeps no visitor log. Addresses are held in memory, for the limits only.
- **When the total is reached, the entrance closes the connection that has waited longest for its greeting, or else the one that has been idle longest.** It refuses a new one only when all are busy. Otherwise a few silent connections could keep every visitor out.
  - *Changed on 2026-12-25, while P3 was built.* It never refuses a new one because all are busy, and nobody loses a place in the first 300 ms. When all came within that time, lots are drawn. Strangers who stay busy could keep everybody out otherwise. The same holds for the app's door (decision 5).
- **When a hostname is closed, the entrance ends its open connections at once.** When the hostname only moves to another door or to the hall, they get a minute to finish. Without this rule a browser keeps the old way: in the prototype an open connection still reached the old application 8 seconds after the change.

**5. For an application with a hostname to itself, TLS ends in its own Pod, and nowhere before it.** The operator wished for encryption inside Google's network, for public pages too. Ending TLS in the Pod is this ADR's way to do that. A hostname with paths is opened once before the Pod (decision 14).

The visitor's browser makes one TLS session. It passes through Google's load balancer and through the entrance, and ends in the **door**, a small FarCast container in the application's own Pod. Nothing on the way can open it.

- **There is no second certificate between the browser and the door.** Nothing is self-signed and nothing expires except the site's public certificate, which the renewer renews (decision 8). If something else answers in the door's place, the visitor's browser refuses it.
- **The door passes the request to the application on port 8080, at the Pod's own address.** That step stays inside the Pod [inf]. FarCast assumes that port for every application, so a route has no setting for it. The door never calls `127.0.0.1`, because much software trusts a caller from there. An application that listens only on `127.0.0.1` cannot be published.
- **The application needs no TLS code and no FarCast code.**
- **The door is an ordinary second container,** listed after the application, 25m and 64 MiB, with a memory limit of 128 MiB. It accepts at most 64 connections and 8 requests at once on each, first guesses for P3 to measure. When it is full, it closes the connection that has been longest without a request, unfinished handshakes included, and refuses a new one only when all are busy (changed on 2026-12-25, see decision 4: a request under way protects no connection either). It ends an answer of which the visitor takes nothing for 10 seconds, as the hall does (decision 14). Otherwise a few visitors could keep all 64 connections busy and close the site. Over HTTP/2 it lets a connection send at most 64 KiB ahead. Go's own setting is 1 MiB: in a test on one Mac on 2026-12-24, 64 connections made a server hold 75 MiB that way. The door sees only the entrance's address, so the limit per visitor stays the entrance's work. Without a limit, a flood of the door could take the application in the same Pod down too. It must not be a Kubernetes *native sidecar*: the kernel would then miss its cost and could enlarge the application again.
- **It is given little.** The site's certificate and key are mounted in the door alone, and the application cannot read them. The door gets no egress credential, no storage identity and no Kubernetes token.
- An application may not have a name that begins with `farcast-`. The parser refuses it. A deployment may: `farcast-one` in the examples above is one. An application whose name is longer than 50 characters can run but not be published, because FarCast's own objects beside it need the rest of the 63 that Kubernetes allows.

**The first kind of route is `pages`: public pages that people read.** The door enforces the rules. They protect visitors, and they limit what strangers can do:

- It accepts `GET` and `HEAD`, with no body and no upgrade.
- It builds a new request from a short list: the path, the query string, the hostname, `Accept`, `Accept-Encoding`, `Range` and the cache validators.
- **Cookies, credentials, the user agent and the referrer stop at the door.** The visitor's address stops at the entrance, so even the door never learns it.
- It adds a `Farcast-Public` header, so an application can tell a public request and refuse it.
- From answers it removes `Set-Cookie`, `Clear-Site-Data`, `Alt-Svc`, `Strict-Transport-Security`, `NEL`, `Report-To`, `Reporting-Endpoints` and `Content-Security-Policy-Report-Only`, and any report address in the application's own content policy. Otherwise the visitor's browser could be made to call another site. It sets its own short HSTS.
  - *Changed on 2026-12-25, while P3 was built.* It is the other way round now: the door has a list of the headers that pass, and takes away everything else. So a header that browsers learn next year does not pass before somebody has looked at it. The list is in the [design](../design/concourse-p3-design.md).
- It sets a `Content-Security-Policy` that lets a page load only from its own hostname, and blocks WebRTC. Fonts, scripts, pictures and trackers from elsewhere do not load. But a page can still make the browser contact another host, for example to prepare a connection to it. Forms may be sent only to the same hostname, and no other site may show the page in a frame. Scripts and styles written in the page itself are allowed, and so are small pictures and fonts embedded in it, because many ordinary websites need them. An application may send a stricter policy, and the browser then applies both. It does not stop a page from sending the visitor to another site, by a link, a redirect or a script.
- It refuses service-worker scripts, and shortens how long a browser may keep a page without asking again. Otherwise a page could stay in visitors' browsers and answer for the hostname long after its route is gone.
- **It repairs redirects.** If an answer sends the visitor to the site's own hostname, the door makes that address `https` without a port. Common web servers otherwise send visitors to `http://farcast.one:8080/docs/` or `http://farcast.one/docs/` when an address lacks its last slash.

**What the rules do not do:**
- They do not make an application read only. One that stores something on a plain `GET`, such as a search log or a visit counter, can still be filled by strangers, and TechnoCore does not meter bucket storage.
- They do not stop a script that comes in through a link. If an application puts text from the query into its pages without care, a stranger's link can show false content at the site's own address. In Chrome it did.
- They cannot stop an application that marks its visitors on purpose, with a link or an `ETag` made for each one. A query can also carry marks that other sites put into links.

**An application must not be able to get a certificate for the operator's hostname.** It shares the Pod's network with the door and could take the door's port first. It would then receive visitors' encrypted connections. It could not read them, but it could pass a certificate authority's check. A test on one Mac showed exactly that. So:
- the entrance refuses a greeting that offers `acme-tls/1`;
- the entrance answers `/.well-known/acme-challenge/` and `/.well-known/pki-validation/` on port 80 with 404 and never redirects them. The door does the same on 443;
- the entrance opens a route only after it has seen the `CAA` record of decision 8. It looks itself, at the cluster's DNS, when it starts and every few minutes after. It closes the route if the record is gone or names another account, and keeps its last answer if DNS does not reply. The record is what really stops this, because some authorities also check over port 443.

There is no override. **As `pages`, these do not work:** a login, a form that uses `POST`, an upload, a live connection (WebSocket), and fonts, video or scripts from another site. A search box and pages chosen by a query (`?page=2`) do work. An application that needs more still opens, but parts are missing. FarCast cannot tell beforehand, so the publish question says it.

**The second kind, `form`, is `pages` and one short form.** Decision 15 has its rules.

**The third kind, `app`, comes later and is named now:** logins, forms of every sort, uploads and WebSocket. It is another set of rules in the same door. The network, the entrance and the certificates do not change for it, and the route record carries the kind from version 1. It needs its own decision, because cookies and logins need protection that neither other kind has to give.

**6. The entrance is strict about names.**

- A missing or unknown hostname in the TLS greeting is refused by the entrance, before any certificate is shown and before any application is reached. The door checks that the `Host` header matches the greeting, and answers 421 (*wrong server*) if it does not. On a hostname with paths the hall does this, because the visitor's greeting ends there, and the door behind it goes by its own list (decision 14). That, and one certificate for each hostname, keep a browser from using one site's connection for another.
- There is no default application. **`www.farcast.one` is a name of its own:** publish it as a second route to the same application, or visitors who type it get an error. FarCast does not redirect one name to the other. The application can, because the door tells it the hostname [inf].
- The door speaks TLS 1.3 only, with HTTP/1.1 and HTTP/2. It uses the HTTP/2 server in Go's own library, not the copy in the vendored `golang.org/x/net` 0.52.0, which has the flaw GO-2026-7052 until 0.64.0. On `pages` it reads no form. It passes no trailers on from the application.
- The entrance and the door count failed handshakes and write at most one line a minute, with no address. Go's server writes a line with an address for each one, so a stranger could fill the log and push the useful lines out.
- **Port 80 gives two answers:** 404 on the two paths of decision 5, and for everything else on a routed name a redirect to `https`. What a browser sends over `http://` is readable on the way until that redirect: the path, the query, the browser's name and any cookies.
- The entrance must be able to read the hostname, so browsers' encrypted hostnames (ECH) are not supported.

**7. The certificate comes from the cloud the instance runs on, and the key is made in the instance.**

FarCast speaks **ACME**, the open standard for requesting certificates (RFC 8555). FarCast is tied to the standard, not to a company. The authority belongs to the provider adapter, as compute and storage do. The adapter prepares the account and each hostname, and returns the DNS records to print.

| Cloud | Signs a key the instance made? | What the adapter uses |
|---|---|---|
| **Google** (today's only adapter) | Yes, free | Google's Public CA, over ACME |
| **AWS** (phase 8.1 in PLAN.md, the second cloud) | Yes by its documentation, free since 2026-11-29. **But AWS's Service Terms (41.2 xi) still say that only Amazon may control the key.** AWS must clear that up first | The ACME service of AWS Certificate Manager, launched mid-2026 |
| **Azure** | **No.** Azure either keeps the key, or makes it and hands over a copy. No ACME service of Microsoft's was found | Nothing by default. The operator picks from a list (*Choices*, 2) |
| Most smaller clouds | No. Many resell Let's Encrypt, on their own load balancer | As Azure |

- **There is no silent fallback to Let's Encrypt.** It is one entry on the list, beside Google's and AWS's authorities, which also serve instances on other clouds if the operator has an account there. Let's Encrypt does not offer decision 8's standing record today, so with it something would have to answer challenges, on the entrance's port 80 or in the door. No phase below builds that.
- **So version 1 works with Google's authority alone.** The open standard makes a change of authority possible later. It is not a switch on the first day.
- **Google as the authority adds nobody who learns about the site.** Google already carries the visitors' connections and controls the address. A separate authority would be one more company.
- **It also adds no protection from Google.** Google is the authority, and it runs the machines that hold the account key. The `CAA` record of decision 8 keeps others out. It cannot keep out the authority it names. Public certificate logs would show such a certificate. Nothing prevents it.
- The provider's ready-made certificates, on its own load balancer or CDN, are refused whatever they cost: there the provider holds the key and reads the traffic.

**8. One standing DNS record proves ownership, so a renewal needs neither the operator, nor an open entrance, nor a restart.**

- Google and AWS both accept a record that is set once and stays: Google the `dns-persist-01` method, since 2026-09-28, and AWS a CNAME. The operator adds it when pointing the hostname at the instance, and does not touch DNS at renewals.
- `publish add` prints every record at once and ends. The renewer orders only after it sees them, so the site opens by itself some minutes after DNS is right *(2026-12-25: it waits for `TXT` and `CAA`. The `A` record is `publish check`'s work)*. `publish check` shows which one is missing:
  - `A`, the address;
  - `TXT` at `_validation-persist`, naming Google's authority and this instance's ACME account, and never `policy=wildcard` (Google's example has it), which would cover every subdomain;
  - `CAA`, allowing that authority alone, and this account alone.
- **On a bare domain a `CAA` record also binds every name below it that has none of its own.** Another site or a mail host there could no longer renew with its own authority. `publish add` first reads what is there, and names what may break and any old `A`, `AAAA` or `CAA` record that must go.
- **A name below it needs only the `A` and `TXT` records.** The parent's `CAA` record covers it, because authorities look up the name tree (RFC 8659). The renewer and the entrance look the same way.
- FarCast holds no DNS credential and edits no DNS.
- **farcast itself talks to the certificate authority,** from the operator's machine, because the records it prints contain the account's address. That is a new outside connection for the program that holds the cloud credentials. It goes to the one authority the operator chose, and only in `publish`.
- **The record will probably change once.** The method is still an IETF draft. Google follows draft 01. Draft 04, of 2026-12-02, already uses a different record. So expect one more DNS edit when Google follows the final standard. `publish check` says when.
- The fallback at the same authority is `http-01`. It is not a switch: the entrance would first need a release that answers on port 80. Until then the site lives on the certificate it has.

**Who holds what:**

- **The renewer, not the entrance or the door, requests certificates.** It is a separate small Pod with no public listener. It reaches the authority through FatLine, by an entry that names that one host. It reaches the cluster's DNS, to look for the records, and the cluster's API directly.
  - Its rights are by name: it may read the route record, use the Secret that holds the account key, and read and change one certificate Secret for each published application and, from P6, the hall's one Secret. It can create, list and delete nothing. It orders only names in the route record.
  - It also writes one small status record, `farcast-system/farcast-certificates`: which DNS records it sees, when each certificate ends, and the last error. The reader may read it, so the warnings of decision 12 need no Secret.
  - Its first line to FatLine is plain HTTP, as for every application today. That line shows the certificate service's name and the renewer's own FatLine credential, which opens that one host only. The certificate traffic itself is encrypted, and the site's key never leaves the cluster.
- **How a certificate reaches the door.** `publish add` creates an empty Secret, of the plain type (`Opaque`), in the application's namespace, and a rule that lets the renewer change that one Secret. The renewer makes the key, gets the certificate and writes both there. The cluster refreshes the door's file by itself. The door looks once a minute, and changes over only if certificate and key belong together and the date is good. Nothing restarts. No farcast command ever writes the content of that Secret, because a later apply could then erase it.
- **Until the first certificate arrives, the door refuses every visitor.** It still opens its port at once and counts as ready. Otherwise the application's update would hang while the operator edits DNS.
- **So no public component answers a challenge. But an entrance taken over still receives the hostname's traffic,** and could ask an authority for a certificate of its own. With one it could open visitors' sessions, which it otherwise cannot. Only the `CAA` record stops that, so the renewer orders nothing, and the entrance opens nothing, until the record is seen. Google's guide says it honours the account limit. Its formal policy says only that it may, until every authority must on 2027-03-15. P3 tests it.
- Certificate keys are ECDSA **P-384**, new at each renewal, one exact hostname per certificate. The instance's own PKI stays P-256 ([ADR 0020](0020-instance-pki-ecdsa-p256.md)). This month browsers and authorities began moving public certificates off P-256 as a precaution. No break is published.
- **The ACME account key is made on the operator's machine,** beside the instance CA, and copied to the renewer's Secret. **Whoever steals it can obtain certificates for every published name, from anywhere, without touching DNS.** Closing the account stops new ones at once. If the thief changed the account's key first, FarCast cannot close it. Then the `CAA` record is the quick way: once it no longer names Google, Google stops within about 8 hours, or the record's own lifetime if that is longer. Removing the `TXT` record alone takes up to about 8 days.
- **`publish rekey` is for a site key that may have leaked:** a door, the hall or an application's Pod was taken over, or somebody read a Secret with a key in it. If a part was taken over, run `redeploy` first. It replaces the Pods, and otherwise the attacker's one gets the new key too. `rekey` then revokes the certificates FarCast obtained and gets new ones, with no DNS edit. *(2026-12-25: in the other order. The new certificate comes first, and the old one is revoked 10 minutes after the door could take the new one. If there is no new one after an hour, the old one is taken away all the same, and the site closes. A hostname that only waits for its turn gets two hours more.)* It also changes the keys of the counting line (decision 15) and, from P6, those between the hall and the doors (decision 14). An entrance that was taken over never held a site key, but it held its key for the counting line. So it too needs `redeploy` first and then `rekey`. In both cases look in the public certificate logs for one that FarCast did not ask for.
- **`publish rekey --account` is for a stolen account key.** It also closes the account, if its key still works, and makes a new one. The operator must then change the `TXT` record of every published name, and every `CAA` record that names the old account. Until the renewer sees them, the site has no valid certificate. A certificate the thief already obtained stays valid for up to about 90 days, unless someone finds it in the public logs and has it revoked.
- `publish rm` and `release` ask the operator to remove the `TXT` record, unless the operator keeps the account key for a reinstall (decision 9). Then a stolen key stays dangerous for as long as the record stands, and `release` says so.
- **Registering at Google needs a one-time secret that Google makes.** The instance's writer asks for it inside the first `publish add`, and again at each `rekey --account`, after consent. It uses it at once and never stores it. Decision 9's paste switches on Google's Public CA and gives the writer that one role. This needs a named exception to [ADR 0024](0024-paste-the-certificate.md) decision 2, which the operator gave on 2026-12-25 (*Choices*, 4). No Google page shows a service account doing it, so P3 tests it.
- By the documentation, renewals need no Google credential after that [inf]. Deleting the Google project ends the account.

**9. The address is reserved before anything is public, and it is given back last.** If DNS still points at an address the instance has released, whoever gets that address next gets the visitors.

- An instance's identity cannot reserve an address, and a permission to do so could not be limited to FarCast's own addresses. So the first `publish add` shows a block, a project Owner pastes it into Cloud Shell, and the operator gives back the line it prints, as at `install`. This happens once per instance.
- `publish rm` removes the route and keeps the address. With an application's last route it first closes the door's ports, by applying the policy that admits the entrance to this application, and the one for the hall if there is one, now with nobody admitted. Then it removes the route, then the door, which restarts the application once, and last the keys in that application's namespace. A key in the hall stays as long as its hostname is opened there. With the instance's last route it stops the entrance and the hall and gives up the load balancer, which is how to end a flood. farcast's client can delete only a Secret today, so it applies the Service without a balancer. P4 checks that Google then removes it. The application's second Service (decision 11), the closed policy, the door's small ConfigMap and the renewer's right to the certificate Secret, which is then gone, stay behind. They lead to nothing and cost nothing.
- **`publish rm` and `redeploy` never start a stopped application.** They change its Deployment and leave it at zero copies. The shared template says one copy today, so for these two it leaves the number out, which should keep zero [inf]. P1 tests it on a real API server.
- `publish check` prints the block that gives the address back, once no name points at it. `release` prints it too, because afterwards no command knows the instance. The block refuses while a name still points there. Deleting the Google project skips that check.
- A held address costs about $0.24 a day, and `release` says so.
- **Reinstalling without touching DNS** works only in the same Google project, and only if `release` leaves the account key and the address's name on the machine. Today it erases everything, so `release` will ask.

**10. Public traffic has a budget of its own, inside the one cost limit.** This keeps what the site *sends* from stopping the rest of the instance.

- The first `add` needs a monthly amount, shared by everything the instance publishes. There is no "unlimited". It is refused if the instance's full floor, the entrance, the renewer, the doors, the hall, its applications and this amount together would pass 90% of the limit. Every later `add` makes this check again, because another application, its door or the hall raises the standing cost.
- **The entrance serves only while it holds a lease from TechnoCore:** permission for a stated number of bytes, for a few minutes. TechnoCore writes the number down before it grants it. With no lease the entrance accepts nothing. If the kernel dies, the site closes within about ten minutes. If the entrance restarts, its budget does not refill. A Pod that is about to end gets one lower lease, enough for a minute, because a Pod that is gone is charged for all it was still allowed.
- **The kernel must know the rules of this decision first.** A kernel from before P2 does not know the tier `public` and would never stop the entrance. So `publish add` refuses such an instance and names `farcast kernel deploy`.
- **The entrance takes bytes from the lease before it sends them,** to visitors and on to the doors alike. So a stranger who sends much uses up the budget like one who downloads much. It counts the encrypted bytes and adds 4% for packet headers and resends, which it cannot see. P4 compares the count with the bill.
- **The lease crosses Google's network too, so it is encrypted.** Here the operator's idea of a self-signed certificate fits. The first `publish add` makes one key pair for TechnoCore and one for the entrance. Each side accepts only the other's exact certificate, so neither has an end date that matters. The separate meter has a key of its own that the entrance cannot read. From P6 the hall has a key of its own for its lease too. `redeploy` makes these lease keys new, but never those of the counting line (decision 15) or between the hall and the doors (decision 14).
- **A separate meter checks the entrance's own count** (*Choices*, 8). It is a second small container in the entrance's Pod and reads how many bytes the Pod has really sent. TechnoCore asks it directly at least every 30 seconds, also when the operator has set a longer interval, and charges the budget with the higher of the two numbers. It compares each Pod's number only with that Pod's own leases, and writes both down: two Pods run for a moment during an update, and a new one counts from zero. The meter also sees what the system sends by itself, such as its answers to a flood of new connections. Those cost money too.
  - An honest entrance stops when its lease is used up. A Pod may send more than its leases explain: 1 GiB in a UTC day, plus a tenth of what they explain of that day (first guesses, P4 measures them). An honest entrance has such a difference every day, because the acknowledgements to the doors alone are about 2 to 3% that it cannot count [inf]. What is left unexplained is excused when the day turns, and all of it is charged. If the Pod sends more than that, TechnoCore stops the entrance, and only the operator starts it again. It may have been taken over. **A flood of new connections can do it too, on a quiet site in about a minute from one fast line, and without downloading anything** [inf]: the system answers each attempt by itself, and no speed limit of ours holds that back. TechnoCore could reopen the site by itself, but then it would also start an entrance again that was taken over.
  - While the meter is silent, TechnoCore gives no new lease. So the site closes by itself and opens again when the meter answers, which also covers a restart or a change of machine. TechnoCore also adds up the minutes in which an entrance's Pod ran and its meter did not answer. After 10 such minutes in one day, a first guess, counted over all its Pods, it stops the entrance. Minutes in which TechnoCore itself was away do not count. Nor does the silence of a Pod that is still listed after the time it had to stop, because its machine is gone.
  - After such a stop, `world` and `publish check` name the meter as the reason and show both numbers. FarCast cannot tell a flood from an entrance that was taken over. So, unless the operator knows the reason, `redeploy` comes first, which leaves a stopped entrance stopped, and then `rekey` (decision 8). `publish budget` then starts the entrance again, also with the same amount if some of the budget is left. What the Pod sent counts, so the site may first rest until midnight UTC. `publish budget` writes its number, waits until TechnoCore has published it, checks that the site is open, and only then starts the entrance. Otherwise a look that is under way could stop it again on the older number. While TechnoCore cannot read the route record, it leaves an entrance that was started this way running without a lease, but not at 90% of the limit or after a stop because of the meter. If the site is open or resting and the entrance has no copy, the report says so.
  - Whether a container can read that number on Autopilot is untested, and P4 checks it.
- A speed limit applies at all times, in total and per visitor address, so one lease is worth cents and one visitor cannot slow everybody.
- **Resting:** a tenth of the month's budget was used in one day. The site is closed until midnight UTC and reopens by itself.
- **Closed:** the month's budget is used, the instance as a whole reached 90% of its limit, or TechnoCore stopped the entrance because of the separate meter. Only the operator reopens it, with `publish budget`, also after the month has turned. The kernel only reads the route record, and the amount in it may stay the same. (Its rights let it change nothing in a record that exists. They cannot stop it from making one before the operator does, because Kubernetes pins no `create` to a name. *Since 2026-12-25 `farcast kernel deploy` makes the record itself, empty, before the kernel gets that right, so there is always one.*) So each `publish budget` also raises a number there, and the kernel compares it with the last one it saw.
  - The amount is for the whole month, and what is already spent counts against it. So in the same month only a higher amount reopens the site.
  - While the instance is at 90% of its limit, no amount does, and the command says so. The limit must be raised first, or a new month begin. **Until P2 no farcast command could change the limit after `install`. `farcast kernel deploy --cost-limit` does it now,** by `--confirm` or at a terminal's question, and never under `--yes`. Every `kernel deploy` first reads the limit the kernel has, because it can differ from the one this machine records. Raising the limit alone reopens nothing: that stays `publish budget`'s.
- The entrance, and later the hall, get a new workload tier, `public`. The kernel stops them at 90%, before any application. `publish budget` starts the entrance again, and the hall if a hostname has paths. At 100% it stops everything stoppable in one pass, so an entrance stopped only then would protect nothing. The renewer is `system`, so certificates renew while the entrance is stopped.
- **Traffic is counted high on purpose,** and Google's free 200 GiB a month is not counted. So a small site can close at $10 counted when Google has charged under $2. Traffic is therefore kept out of the correction a confirmed bill makes, or the other applications would be counted too low. The bill itself contains the traffic. So what TechnoCore counted for the same days is taken off it first, or it would count twice.
- TechnoCore never resizes a published application, because strangers would then choose what it costs. The door makes that so already: the kernel refuses a Pod with two containers. A test pins it. TechnoCore also holds the unspent budget back before it enlarges any other application.

**What this does not limit: data strangers send *to* the address,** even while the site is closed. A flood of 1 Gbps could cost about $80 a day. Only taking the load balancer away ends it, and TechnoCore names that lever and does not pull it.

**The bill for such data stops no private application, only the site.** The operator decided that on 2026-12-24 (*Choices*, 13). Until P2 a bill counted toward the limit once it was entered, whatever it was for, so one day of flood could have stopped every application. P2 changed that before anything could be published. The details are this ADR's:
- **A second amount.** `farcast kernel confirm` also takes the part of the bill that is for data strangers sent to the public address. Google's price list has a line of its own for data that a load balancer takes in. P4 looks whether the bill shows it too, and whether it tells the public address from the tunnel's. If it does not, the question says that the amount holds both.
- **It must be given.** On an instance that has ever published, `kernel confirm` refuses a bill without the second amount, and zero is an answer. That holds after the last `publish rm` too, because the bill for a flood comes a day or more later. The route record stays, and says since when. A bill for days before that needs no second amount. Otherwise a daily push with `--yes` could enter a flood whole and stop everything.
- **It is never covered by `--yes`,** unless it is zero, because it takes money out of the guard. It needs `--confirm`, or a terminal's question, which names both amounts and what will not count. A script that always says zero could still enter a flood whole. So on such an instance `--yes` also refuses a bill of more than twice what TechnoCore counted for the same days, a first guess, and a person enters it.
- **What it does.** The part counts in the total and in every report of its month. If the total reaches 90% of the limit, the site closes and stays closed, as above. It does not count when TechnoCore decides whether to stop applications. The site's own application therefore keeps running too, behind the closed entrance.
- **Two levels.** The kernel publishes one level for the whole total, and one without this part and without the traffic above the month's budget, which alone stops applications. What asks about the limit before it adds cost looks at the first: a larger size for an application, `run --yes`, `publish add` and `publish budget`. `run` in a terminal says that the total is over the limit and that TechnoCore will not stop the application for it.
- **The same holds for traffic above the month's budget.** The site's own traffic counts toward stopping applications only while the month's public budget covers it. What is above counts in the total and closes the site, and nothing more. So an absurd number from a meter that was taken over costs the applications at most that budget.
- **The correction.** The part and the counted traffic are taken off before the bill corrects TechnoCore's own estimate, and never below zero. In a window with public traffic or such a part, what is left may raise the estimate and never lower it. Otherwise a part that is a little too large would hide much more than itself. The part and the traffic above the budget are added to the total only, so the total never falls below the bill. One thing can hide here: if the meter was taken over and gives a false high number, that much is taken off the bill, and with it what the bill holds above TechnoCore's own estimate. TechnoCore cannot tell such a number from a real flood. Above the day's tolerance the site is closed, with the meter as the reason. The total still shows the whole bill, and `kernel confirm` and `costs` say how much counted traffic was taken off it.
  - *Changed on 2026-12-25, by the operator's decision.* Until then such a window corrected the estimate only when it was dearer than the bills for days without visitors. Where there was no such bill, the dearest window alone spoke for all the days after it. So one short, dear day could make a whole month look dear and stop applications, and a quiet day with visitors said nothing. **Now such a window counts for as long as it lasts, like a bill for days without visitors:** as TechnoCore had estimated it, or at what is left of the bill if that is more. "As estimated" means at the level that the bills for days without visitors give, if there are any. But never at more than the bill without its strangers' part, or than TechnoCore's own count where that is higher, because the applications cannot have cost more than that. A flood moves neither end: what it adds to the bill is in that part too. So such a bill can take the estimate below what the other bills say, but only as far as the bill itself shows it. The window's own days still count at what is left of the bill, or at TechnoCore's own uncorrected count if that is more. A window outside the limits of the correction (what is left is more than twice the estimate, or the bill without the strangers' part is less than half of it) corrects nothing, as before.
  - The price of the change: a second amount that is too large can lower the estimate. In the days of that bill it hides at most what is taken off. The days that no bill covers yet follow in proportion, so there it can hide several times itself, until they have a bill of their own. No day of such a bill counts for less than TechnoCore's own count, or than the other bills say where they say less. And where TechnoCore's price is really too low, and much counted traffic hides that on many days, the days that no bill covers yet are estimated a little lower than before. The bill for each of those days then puts it right.
- **Mistakes.** A part larger than the bill is refused. The same days can be entered again to correct them, which the command refused and the kernel skipped before P2. The newer entry replaces the older one, in the kernel too, and an older entry that another machine still sends never replaces it. The clock of the machine it was entered on says which is newer. So the command refuses to enter anything on a machine whose clock is more than 15 minutes behind the kernel's last look. An entry that a wrong clock dated more than 15 minutes ahead can be corrected at once, because the kernel uses none before its time. A correction that lowers what counts toward stopping applications needs a person's answer to the two figures and never `--yes`, and so does any correction while the kernel's last look is more than 15 minutes old. An entry counts from the kernel's next look and is in no checkpoint for some minutes. So `kernel confirm` also reads the document that it writes over. It keeps an entry there that this machine's record lacks and the kernel had not taken, names it, and writes the document at the version it read. Where this machine's record has another figure for those days, the instance's stays. A bill the kernel cannot use must not stop its metering, as it did before P2: the kernel then keeps its own figure and says so.
- **An older kernel** would ignore the second amount and stop every application. So `kernel confirm` looks at the kernel, at the route record and at the document of confirmed figures after the consent, and before it writes. On an instance that has published it refuses a kernel from before P2 and names `farcast kernel deploy`.

The price of this: the total can pass the limit while applications keep running. `costs` and `world` must then say so, with the amount and the lever. `costs` does since P2, and `world` when P3 lands. The limit stays firm for everything FarCast meters itself except traffic above the public budget, and for the rest of every bill unless the meter lies (*The correction*). As today, a bill for the last days of a month comes too late to be entered, so a flood on those days shows only on Google's bill.

For what the site sends, FarCast therefore chooses an unreachable site over an unbounded bill. For what strangers send to it, it cannot. **Anyone who can download the budget can take the site down until it reopens, and a flood of new connections can take it down faster.** The documents must say that plainly.

**11. When the application is down, the door says so. When its whole Pod is away, nobody can.** FarCast's page needs the site's certificate, and only the door has it. On a hostname with paths the hall has it too, so there the page is shown even then (decision 14). The table is for a hostname with one application. With paths, the hall and not the entrance waits for the Pod, and while the hall itself is away, visitors see the browser's own error.

| What happened | What the visitor sees |
|---|---|
| The application crashed or does not answer, and its Pod is still there | FarCast's page, 503: *"This site is not available right now."* No reason is given, and nothing about the instance |
| The Pod is replaced by `run` or `redeploy` | Normally nothing. A long download may be cut [inf] |
| The Pod is away for up to 10 seconds | A slow page. The entrance holds the visitor and tries again |
| The Pod is away longer: Google updates or removes its machine, perhaps weekly, or the application is stopped | The browser's own error |
| The entrance is resting, closed or being replaced | A failed connection |

- **An error that the application answers itself passes as it is,** with its own status and its own page, a 503 too. FarCast's page is only for an application that gives no answer. The header rules of decision 5 hold for every answer, and the door never lets a browser keep a page longer than the application says.
- The door waits up to 5 seconds for the application before it answers 503. For the answer to a form it waits up to 30 seconds, and its page is another one (decision 15).
- **A published application gets a readiness check,** which none has today. The door runs it: its own port is open, and port 8080 accepts a connection. So an update does not show visitors an error. The check prints nothing, because Google keeps the text of failed checks for 30 days. Other applications get none, because one that serves nothing would never become ready.
- **In a published application both containers wait before they stop, the application several seconds longer than the door,** with Kubernetes' own `sleep` hook, which needs nothing in the image. So the door is told first. It asks browsers to open a new connection, which reaches the new Pod, and finishes running answers while the old application still works.
- The entrance uses the application's Service first. If nothing there is ready, it uses a second Service that also lists Pods that are not ready. That is how a crashed application still shows the page. The keyholder already has such a Service for the same reason. Its name begins with `farcast-`, so it cannot meet an application's name.
- A second copy of the site would close most of this gap, for $4.73 a month. It would not help while the entrance is replaced: the entrance has one copy too, and Google may update its machine as often. Version 1 does not build it.

**12. The operator can always see what is public.**

- `run`, `ps`, `world` and `costs` name every published application, and the world map draws it.
- `publish check` tests the records, the certificate and every published path as a visitor would, and says which line is wrong. It also shows which paths are still *waiting*, and which hostnames are opened in the hall.
- **Shrike does not see public traffic,** because it watches only what passes through FatLine. So the entrance counts connections and refusals, in numbers only. TechnoCore reads them with the lease, and `world` shows them.
- `run`, `ps`, `world` and `costs` also mark a hostname that carries paths, and name every application on it. They mark a route with a form, and say whether the form is open or closed. `publish check` names the form's addresses too.
- `world` and `publish check` warn when a door, the entrance or the hall is older than this machine's farcast, and before a published application's own certificates end.
- Every command that reads the instance warns when a certificate is near its end or the entrance is resting or closed, and names the reason. The others read only this machine's files and cannot know. **FarCast has no way to reach the operator until they run one.**

**13. TCP and UDP fit the same record later.** `tcp://:5432` or `udp://:51820` gives one port to one application. Neither carries a hostname, so a port cannot be shared. Traffic that the application does not encrypt itself would cross Google's network readable. The operator's wish for encryption covers that too, so TCP and UDP need their own decision.

**14. A path can lead to another application. Then the hall opens the hostname, and only that hostname.** The operator chose this on 2026-12-24. It is built in P6, after the first site is open, which the operator agreed to the same day.

```
farcast publish add <instance> https://farcast.one      --app farcast-one/web
farcast publish add <instance> https://farcast.one/docs --app docs/web
```

**Adding the path is the choice.** There is no separate setting for where traffic is opened:

| The hostname has | The visitor's traffic is opened |
|---|---|
| one application, at `/` | in that application's Pod only (decision 5) |
| any other path | in the hall, and once more in the Pod of the application it leads to |

**The way of a request:** browser → Google's balancer → visitors' entrance → hall → the door of the right application → the application.

- **The entrance stays blind.** It sees the hostname, and sends the whole hostname to the hall instead of to a door. It still counts every byte it sends.
- **The hall ends the visitor's TLS,** with a certificate browsers trust. It reads the path and passes the request to that application's door, inside a second TLS session.
- **The second session uses self-signed certificates.** This is the operator's own idea. The hall and each door have a key pair, and each side accepts only the other's exact public key. No name and no date is checked, so nothing here expires. farcast makes the pairs. The operator installs nothing.
- The door has a second port for this, 10444. From P6 every door has it from its first `publish add`, also on a hostname with one application. It accepts the hall alone. The rules of decision 5 still run in the door, but not its limit of 8 requests on a connection: the hall carries many visitors on one connection, and the hall's own limits take that place.
- **Over `https` the entrance knows who visits, and can only guess from the sizes what they read. The hall knows what is read, and sees only the entrance's address.** It does receive the cookies, the referrer and the browser's name, which could show that the same visitor came back. It drops them and passes on only the short list of decision 5. On port 80 the entrance sees the address and the path together.

**The hall is a Pod of its own,** 50m and 128 MiB, a first guess. There is one for the instance.
- Only the entrance may reach it, and TechnoCore for the lease. It may reach DNS, and the second port of every Pod that farcast gave a door, by a label. That rule never changes, so two machines cannot overwrite each other's entry in it. Which door really lets the hall in is decided by that application's own policy (decision 3). It has no way to the internet, no Kubernetes token and no storage identity.
- Its certificates are in one Secret in `farcast-system`. farcast makes it empty before the hall starts, and after that only the renewer writes into it. So a further hostname does not restart it.
- What decision 6 says about the door's TLS, its HTTP/2 library and its log holds for the hall too. It writes no path, no query and no cookie into a log.
- farcast can delete only Secrets today. So when no hostname carries a path, the hall stays as an object with no copies, and costs nothing.
- It uses HTTP/2 to the doors, with windows of 64 KiB or less. With Go's defaults, 16 stalled downloads took it from 12 to 82 MiB of memory in the prototype. HTTP/1.1 let one visitor use up a door's connections.
- It limits connections for each hostname, and answers under way for each connection, for each hostname and in total. **It ends an answer that the visitor does not take.** The entrance cannot do that: it sees that a connection is alive, not that an answer in it stands still. In the prototype one visitor with 8 connections held all 64 places, and everybody else on a hostname with paths got 503.

**Paths:**
- A path is made of whole parts, and upper and lower case differ: `/docs` covers `/docs` and `/docs/x`, not `/docsx` or `/DOCS`. The longest match wins.
- **The path reaches the application unchanged, `/docs` included. So each application must be built for its path.** Most website tools have a setting for that. Otherwise a link such as `/style.css` goes to the application at `/`.
- If no application has `/`, everything that is not under a published path gets FarCast's 404 page.
- Addresses that two programs could read differently get 400: `..`, also in encoded form, `//`, an encoded slash, `;`, a backslash, and double encoding. In the prototype a careless match let 8 of 23 test addresses out of `/docs`. This rule holds only on hostnames with paths.
- The door is told which hostnames and paths the hall may ask it for, and checks again. That is a second wall. This list and the hall's public key are in a small ConfigMap of their own in the application's namespace, and the door's key is in a Secret of its own there. Every door has both from its first `publish add`, because decision 15 needs them earlier than P6, and only the door mounts them. The door looks at the ConfigMap every 5 seconds (decision 15) and at its key once a minute, so a further path restarts nothing [inf]. The door's public key is in the route record from the start, for the entrance's counting line and, from P6, for the hall.
- **A path is not a lock.** Treat everything an application serves as public, also what lies outside its path.
- `/.well-known` and everything below it cannot be published as a path.
- `publish add` first asks the open site for the new path, and says so if the application at `/` already answers there.

**What the question says each time an application joins a hostname with paths:**
- **The applications on this hostname can read and change each other's pages in the visitor's browser.** If they come from different repositories, it names them and says that whoever can push to one can change what the other's visitors see. `run` says so too, for every application on such a hostname, and refuses `--yes` there. It needs a person at a terminal, or `--confirm` (*Choices*, 5).
- A stranger's link can do the same, if one of the applications puts text from the address into its pages without care.
- The new application must be built for its path.

**At the first path it also says:**
- FarCast's hall also reads this hostname's pages from now on. If the hall is not running yet, it adds about $2.07 a month.
- Addresses of the application at `/` that hold `//`, `;` or an encoded slash stop working. Visitors get 400 there.

**A hostname that is already open moves without closing.** Every write of the record raises a number in it. When TechnoCore calls for the lease, the entrance and the hall answer which number they work with. TechnoCore writes that down at once, and `publish` reads it there.
1. The path is written into the record as *waiting*. Visitors notice nothing. This comes first, so a second machine is refused before it changes anything, and a `run` from any machine keeps the new door.
2. The new application gets its door. If its Pod does not become ready, the command takes back the door and the *waiting* line, as in decision 1. Then every door on this hostname gets its list of paths, and its application admits the hall to the door's second port. No other application restarts.
3. The hall starts, if it is not running.
4. The renewer gets a second certificate for the same hostname, for the hall. The DNS records stay as they are.
5. The hall reports that it holds the certificate, and that every running door on this hostname answers it with the right key and knows its paths. `publish add` waits for that, up to 10 minutes. If it does not come, nothing has changed for visitors. The path stays *waiting*, and the hall may already cost money. Run the same command again, or take the path back with `publish rm`.
6. Only then does the path become active. The entrance sends the hostname to the hall, and old connections get their minute.
7. When the entrance has reported the new record and that minute is over, `publish add` marks the move as finished in the record. Only then does the renewer take the old certificate out of the first application's Secret and revoke it, and the door forgets it. If the command was stopped before that, the old certificate stays until the same command is run again.

In the prototype such a move lost none of several thousand requests, in both directions, but that test left the old connections open. When they were cut after the wait, each of 20 busy visitors lost one page, and a long download broke off. So within its minute the entrance ends an old connection as soon as it is quiet, and cuts only what still runs at the end [inf]. In the wrong order every new visitor failed.

- **A hostname that visitors cannot use yet has nothing to move.** `publish add` keeps the order of decision 1, starts the hall just before the route, and writes the path as active. It prints the DNS records and ends. The hall refuses visitors until it has the certificate, and then the site opens by itself.
- **A further path** on a hostname that is in the hall needs no DNS record, no certificate and no move. It too stays *waiting* until its door answers the hall.
- **`publish rm` closes one path, never the whole hostname.** `publish rm <instance> https://farcast.one` takes away only `/`, and `/docs` stays public. The command names every path that stays open.
- **A path is closed when the hall has read the new record,** normally within a minute or two [inf]. The hall then also ends the answers still running under that path. The command says that the path is closed only after the hall has reported it. What was under it then goes to the application at `/`, if there is one, and the command says so.
- **When only `/` is left, the hostname moves back, and again the certificate comes first.** The entrance is admitted to the door, if it is not yet, and the renewer writes a new certificate for it. The door tells the hall over the second port when it has loaded that certificate, and the hall reports it. Only then does the entrance change. Until then the hall serves the hostname. If the command is stopped on the way, or the application is not running, it stays in the hall, `publish check` says so, and the same `publish rm` finishes the move.

**The byte budget covers the hall too.** The entrance cannot see what the hall fetches from the doors. A visitor can start many downloads and cancel them: in the prototype 400 cancelled requests made the hall fetch about 38 MiB, while 14 KiB went to the visitor. Google may charge for that when it crosses between zones. So the hall holds a lease of its own from the same budget, for what it fetches, at $0.01 a GiB, the price of that crossing. **That alone would give strangers a cheap way to close every published site,** because all sites share the budget. In the prototype one visitor who sent about 0.15 Mbps made the hall fetch 160 to 200 Mbps, which uses up a day's part of a $10 budget in under two hours. So the hall's fetching has a speed limit too, at first the entrance's 10 Mbps. Fetching then costs at most about $1 a day. And the hall ends a connection that throws away much more data than it takes. It does not count cancelled requests, because ordinary browsers cancel many: about 90 in a test in which five picture pages were left early.

**Changing the inner keys** is part of `publish rekey`, never of `redeploy`. For a time both sides accept the old and the new key, and connections are renewed before the old one is dropped. The other order fails only at the next new connection, perhaps days later.

**Logins and forms stay off shared hostnames.** The later kind `app` will need a hostname that never carried paths, and `form` needs one too (decision 15). The record remembers which ones did, also after their routes are gone. In Chrome a cookie planted under `/docs` reached the login application that came later. Telling the browser to forget (`Clear-Site-Data`) does not cure that: a tab of the old application that was still open planted the cookie again, and the header also deleted the cookies of `docs.example.com`, which was never shared. A page on `docs.example.com` can also plant a cookie for the whole domain. The decision for `app` must settle that, for example by accepting only cookies whose name begins with `__Host-`.

**15. The kind `form` lets visitors send one short form, and nothing else.** The operator agreed to it on 2026-12-24, because farcast.one opens only when visitors can write on its [discussion board](../design/discussion-board-design.md), whose section 9 lists what this decision must give. The rules below are this ADR's way to do that. They hold for any application, not for the board alone. Nobody has tried them yet.

```
farcast publish add  <instance> https://farcast.one --app farcast-one/web --form /board/write
farcast publish form <instance> https://farcast.one --close        (or --open)
```

`--form` names the address the form is sent to, and may be given more than once. Without it the route is `pages`. The same command with `--form` on an open route adds the form or changes its addresses. It asks again, and restarts nothing.

**In the door. Everything `pages` has, and:**
- **`POST` is accepted at the named addresses only.** Everywhere else it stays `GET` and `HEAD`.
- **One kind of body:** an ordinary web form without files (`application/x-www-form-urlencoded`), 64 KiB at most. The board's design asks for 16 KiB. That is too little for its own 4,000 characters in many languages: in such a form a Cyrillic letter takes 6 bytes and a Chinese character 9, so they can need 36 KB. The door takes the body in whole, within 10 seconds, before it calls the application. It does not look into it.
- **Only from the site's own pages.** The browser's `Origin` header must name exactly this site over `https`. So the site must not ask browsers for `no-referrer`: with that setting they send `Origin: null` even to the site itself.
- **A limit for all visitors together:** one form a second, and ten at once. Above it the visitor gets 429 and a plain page. A form gives its place back as soon as the application begins its answer. Otherwise two addresses with five forms each could hold all ten places the whole day, by never taking the answer. Forms that were answered *too many* have a smaller limit of their own, one in ten seconds and two at once, or one address could close the form for everybody. All four numbers are first guesses.
- **A flood from many addresses still closes the form for everybody while it lasts.** About 700 new addresses an hour are enough, and FarCast cannot tell such forms from others. The pages stay open until the flood has used up the day's part of the budget. What gets through can also fill what the application may store: at one form of 64 KiB a second, 1 GiB is full in less than five hours.
- The application gets the form, its type and its length, and what it gets with every public request. **No cookie, no address and no browser name passes,** as with `pages`. No header of FarCast's own that a visitor sends ever passes. That will hold for the sign of the operator's private way too, once its ADR defines one.
- **FarCast never sends a form twice.** Once a byte of it has gone to the application, neither the door nor the entrance repeats it, also while a Pod is being replaced. **The visitor's browser can.** In a test on 2026-12-24 Chrome sent a form again by itself, when the connection ended before an answer came. So an application must be ready to get the same form twice, and both count.
- The answer to a form is never kept by the browser (`no-store`, set by the door), and the usual redirect after a form (303) works. The door waits up to 30 seconds for that answer. If none comes, its page says that it does not know whether the form arrived.

**A limit for each visitor, counted in the entrance.** The entrance sees the visitor's address and not the form. The door sees the form and not the address. It stays that way:
- **The door first checks what it can see without the body:** the address the form is sent to, the `Origin`, the type, the stated length, and whether the limit for all visitors has a free place. What fails there is refused and not counted. Otherwise another site could use up a visitor's five, and so could a busy minute.
- **Then, before it takes in the body, it asks the entrance to count one** for the connection the form came on. The entrance answers *fine*, *too many* or *unknown*, and nothing else. The answer decides which of the two limits holds, so the door asks this early, and a form that turns out too large or too slow counts too. A form that is not *fine* gives back its place in the limit for all visitors, its second included, and needs a place in the smaller limit.
- **Nobody can use up the questions that the entrance accepts.** Once it has answered *too many*, the door does not ask again for that connection until the day ends. After *unknown* it asks again with the next form. The entrance also limits the questions about one visitor's address, however many connections that visitor opens.
- It names the connection by the entrance's own port number, which it sees anyway [inf]. **It asks only if the form came from the same address as a counting line, and it asks on that line.** A form from any other address is *too many*. Without this rule, another Pod in the namespace that can reach the door (decision 3) could connect from the port number of a visitor's connection and use up that visitor's five.
- **Five a day for each address,** a first guess, decided by the operator on 2026-12-24. The entrance counts for each application by itself, so one application neither uses up nor learns what a visitor sent to another. The day ends at midnight UTC. People behind one address share its number. That can be a whole office, or very many people on a mobile network.
- **The door does not refuse above that.** It adds the header `Farcast-Too-Many`, and the application decides what it still takes. The board then still takes posts from people who already have one on it. But all such forms share the smaller limit, and so do all forms while the counting line is down. One address that keeps sending can use it up, and then these people get 429 until it stops.
- The entrance keeps addresses in memory only, as fingerprints under a key that changes every day. Nothing is written down, and a restart begins at zero.

**The two talk on the *counting line*:**
- **The entrance opens it, on the door's port 10443,** where its policy lets it in already. So the application's Pod needs no new way out, and the entrance no new way in. The line has a protocol name of its own in the TLS greeting. The entrance refuses a visitor's greeting that offers this name, as it refuses `acme-tls/1`.
- **The door keeps two places for such lines beside its 64 connections,** and never closes one to make room for a visitor. Otherwise a full door would close it first, because it carries no requests. It needs two, because two entrances run for a moment while one is replaced. A third line takes the place of the oldest, so a line whose entrance is gone blocks nobody.
- **It is encrypted, and each side accepts only the other's exact public key,** as between the hall and the doors (decision 14). An application that takes the door's port first has no such key, so it can neither ask nor answer. The application's neighbours have none either.
- farcast makes the keys. Each door has a pair, in a Secret that only the door mounts, and its public key is in the route record, where the entrance finds it. The entrance has a pair for this line. The entrance's public key and the door's rules are in the small ConfigMap that decision 14 needs too. **Every door gets the Secret and the ConfigMap at its first `publish add`, also for `pages`,** so a form that is added later restarts nothing. `publish rekey` changes these keys and `redeploy` never does.
- The entrance holds one line to each running Pod of the application. DNS names those Pods if the second Service of decision 11 has no address of its own [inf]. The entrance looks there every few seconds, because after an update visitors reach the new Pod at once. DNS can still give an old answer for some seconds, so right after an update every form can be *unknown* for a short time [inf].
- **The entrance reads messages from a Pod that strangers write to.** So a message has a fixed size, the entrance limits how many it takes, and a door may ask only about connections that lead to its own application.
- **If the line is down, if no answer comes within 2 seconds, or if the connection is unknown or not clear, the door treats the form as *too many*.** A failure never opens the form wider. The header then says `unknown` and not `limit`. So the application can ask the visitor to try again in a minute, and not tomorrow.
- If the door does not see the entrance's own address and port number on a real cluster, the entrance must write a random number of 16 bytes in front of the visitor's first bytes. This number then takes the place of the address and the port in the rules above, and the door asks about it on each line it has. That changes both parts, so the first walk looks at it.

**Closing the form alone.** `publish form --close` turns it off, restarts nothing and leaves the pages open. `--open` turns it on again.
- `--close` writes the door's rules first and then the route record, and `--open` the other way round. So if a command stops between the two, the record never says *closed* while the door still takes forms. Running it again finishes the work. `run` never writes those rules, so an update does not open a closed form.
- **It takes about two minutes [inf].** The board asks for one, and proposes the counting line as the way. That would not be faster, because the entrance reads the route record from a mounted file too, and such a file can be two minutes late. The door looks at its rules every 5 seconds, so it adds nothing. The command says how long it can take, and the second walk measures it.
- While the form is closed, the door answers every form with 403 and a plain page that says so. Nothing reaches the application.
- `publish add` without `--form` is refused on a route that has one, so nobody takes it away by accident. To make the route `pages` again, use `publish rm` and add it anew.

**What an application may store has a limit first.** Asking the application to limit itself is no guard. The keyholder refuses to write above 1 GiB for each application. The operator confirmed that amount on 2026-12-24. The rest is this ADR's proposal:
- Reading and deleting go on, so a text can always be removed. A command changes the amount, and `farcast costs` shows it.
- The number of objects and the writes a day are limited too. A delete does not count as a write.
- The keyholder runs as two copies. The limits hold for both together, and also after one of them restarts.
- On an instance with a keyholder every application has a way to storage, and farcast cannot tell which ones use it. So `publish add --form` and `publish form --open` are refused there, for every application, while the keyholder does not have these limits. And while the record holds a form, open or closed, `storage deploy` refuses to put in a keyholder without them. P1 builds that second refusal, so that a farcast from before the limits refuses too.
- The work belongs to DataSphere and TechnoCore.

**Paths.** `form` is refused on a hostname that carries paths, and a hostname with a form, open or closed, takes no path. Another application's page there could read what a visitor types, a password included. A hostname that once carried paths is refused too, as for `app`: an old page that is still open in a visitor's browser could do the same.

**What the question says for a form:**
- strangers can store text in this application;
- whoever opens it answers for what it shows, and FarCast does not check what people write;
- after five forms a day from one internet address, FarCast only marks the next ones. The application must refuse them itself. If it ignores the mark, one address can send a form every ten seconds, all day;
- everybody behind one internet address shares these five. One of them can use them up for the others, and can probably find out that somebody else there sent a form that day;
- a flood of forms from many addresses closes the form for everybody while it lasts, and can fill what the application may store;
- if the application shows a text to everyone, Google can probably tell which internet address wrote it (*What the provider still sees*).

---

## What must be true first

Publishing puts FarCast code on the open internet. Four things come before a site that stays, and a fifth before a form. A test site that is removed after a few days needs only the first two:

1. **Go 1.27.5 or later.** On 2026-12-23 the repository pinned 1.27.4, which has published flaws in the library the door would use. *(2026-12-24: the move to 1.27.5 is on main as `0f15f74`, tested offline. A search of the source and the built programs found no FarCast component that reaches either flaw today.)*
2. **FatLine's public listener gets timeouts and connection limits.** Without them a stranger could hold connections to it open without ever showing a certificate. Publishing makes the instance easier to find. *(2026-12-24: on main as `02be299`, tested offline, not on a cluster: 10 seconds for a handshake, 64 connections that have not shown a certificate, 2 minutes idle. A flood of handshakes still costs processor time.)*
3. **A way to renew the instance's own certificates.** They last 90 days, and nothing renews them by itself. The certificate renewer of this ADR will not do it either: it handles only the certificates of published sites. As the code is today:
   - **FatLine's and the operator's** are made once, at the first `connect` ([`connect.go:798`](../../farsight/cli/internal/cli/connect.go)), and no command renews them. After 90 days the tunnel is gone, and with it the way to unseal storage. A static website would go on, and so would every command that uses Google's API, such as `run`, `redeploy` and `publish`.
   - **The keyholder's** is new at each `storage deploy`, and an application's own, which it shows to storage, at each `run`. On an instance with a keyholder every application gets one, whether it uses storage or not. farcast.one uses storage, so it would lose it 90 days after the older of the two.
   - **A keeper device's,** a device that unlocks storage by itself, is new only when that device is enrolled again. farcast.one's board needs two such devices.
   - *Proposed. The operator will see the design before it is built:* `redeploy` renews FatLine's and the operator's, every command warns 21 days before an end, and the order for an instance with storage is written down and walked.
   - *2026-12-25: the operator read [the design](../design/instance-certificates-design.md) and agreed to it.* Every `redeploy` renews both, and so restarts FatLine once. The renewal and the warnings are built before the first walk, which then tries them. *(Built that day, offline: the design's steps 1 and 2.)* Renewing an application's storage certificate may build the same commit again, for the first site.
4. **A promised number of days between a Go security fix and a new farcast release** (*Choices*, 7). The door faces strangers directly.
5. **Before `form`: a limit on what an application may store** (decision 15).

---

## What the provider still sees

**The claim, and its limit, for a hostname with one application:** *Google's network and load balancer carry a published site encrypted, all the way into the application's own Pod. Google runs the machine that opens it.* No document may use the first sentence without the second.

**For a hostname with paths:** *What is sent over `https` is encrypted on every stretch of the network. FarCast's hall opens it once on the way, inside the instance, to read the path, and encrypts it again to the application's Pod. Google runs the machines that open it.* No FarCast document calls either way "end to end": in both, a FarCast part opens the visitor's session before the application gets the request.

- **At the load balancer:** each visitor's address, the hostname, sizes and times. Not the content.
- **On the pod network:** encrypted bytes, and which application they go to. So on a hostname with paths Google can probably tell which application a visitor opened, although it cannot read the path [inf].
- **It can still guess.** The pages are public and have different sizes. So Google can probably work out from the size which page a visitor read [inf]. Encryption does not hide that.
- **With a form:** very probably that a visitor sent one, and when: from the sizes and the times, and because the counting line carries a question only when a form arrives [inf]. Google cannot read it on the way. But if the application stores the text, Google also sees a new object of about that size right after it. **So if the text is later shown to everyone, Google can probably tell which internet address wrote it** [inf]. A site with a form must say so.
- **On port 80:** what a browser sends over `http://`, before the redirect.
- **From the readiness check:** when a published application stopped answering and when it came back. Google very likely keeps those times for 400 days ([`planck/README.md`](../../planck/README.md), *System logs and Kubernetes Events*).
- **If it looks inside its own machines and stores:** the pages, in the application's image in the registry and in its Pod's memory, and also the site's certificate key and the ACME account key. For a hostname with paths, also the hall's memory. The keys rest in Kubernetes Secrets, protected by the provider not looking ([ADR 0008](0008-in-cluster-key-delivery.md)'s phrase).
- **As the certificate authority:** the hostname, before anyone else, and the renewal dates. It already sees the hostname as the host.
- **Everyone sees** the hostname, in DNS and in public certificate logs, for good. Automated visitors arrive within minutes.

**What is still readable on Google's network today, published or not:**
- Every call to FatLine's egress port begins in plain HTTP. The host the application asks for and its FatLine credential are readable there. What it then sends to that host is encrypted.
- An application asks the keyholder over plain HTTP whether storage is sealed.

This ADR closes neither, and its renewer adds one more caller of the first kind (decision 8). *Revisit when* names the first.

What stays true: storage, egress content and the operator's tunnel are as blind to content as before. The provider's load balancer never holds the key. FarCast writes down nowhere who visited. With a form, the entrance remembers until midnight UTC how many forms came from each address, in memory only and as fingerprints (decision 15).

---

## Cost

List prices, us-central1, with the repository's own rates ([`technocore/pricing/pricing.go`](../../technocore/pricing/pricing.go)).

| | Per month |
|---|---|
| Visitors' entrance, one replica, 50m / 64 MiB | $1.85 |
| Separate meter, 10m / 20 MiB, in the entrance's Pod | $0.39 |
| Certificate renewer, 50m / 64 MiB | $1.85 |
| Door, 25m / 64 MiB, inside the application's Pod | $1.04 |
| Second load balancer | $0 beside the tunnel's, up to five forwarding rules in the project. Without the tunnel's, this one costs $18.25, so dropping the tunnel's saves nothing |
| Reserved address | $0 in use, about $7.30 unused |
| Certificates | $0 |
| **Added by publishing one application** | **$5.13** |
| Each further published application | $1.04 |
| Hall, 50m / 128 MiB, only while a hostname carries paths | $2.07 |
| **Two applications on one hostname** | **$8.24** |

For farcast.one: the instance's floor of $77.42 (of which the kernel meters $40.42), plus $5.13, plus the website's own Pod at $3.70, is **$86.25 a month before traffic**. A website that uses no storage does not need the keyholder ($7.39), and its instance costs $78.86. These are prices of a region in the United States. farcast.one is meant for a region in the European Union, where a lawyer's answer still has to confirm it. The prices are read again for that region before P5.

**The sizes are first guesses, and the door's is probably too small.** In a prototype on one Mac a first visit of 250 KB in 12 files cost the entrance about 4.7 milliseconds of processor time and the door about 6.1. At the full 10 Mbps, about 5 such visits a second, the entrance then needs about 24m, the hall 33m to 49m and the door 28m to 40m. A processor share at Google is probably slower than on that Mac [inf]. P4 measures the entrance and the door, and P6 the hall. A door of 50m would cost $0.81 a month more for each application, a hall of 100m $1.62 more.

**These prices need a cluster with *bursting*.** Without it Google bills each small Pod as at least 250m and 512 MiB, about $9.90 a month, and lowers a memory limit to the request without a word. The door would then have 64 MiB and not 128. Google's pages disagree on whether a new Autopilot cluster has bursting from its first day. The first walk looks before it measures anything. *(2026-12-27, [the install's terminal walk](../runbooks/install-wizard-terminal-walk.md): a new cluster in `us-central1` had it from its first day. TechnoCore counted its five Pods at the low rate, so Autopilot had not raised their requests [inf]. The bill was not read. Step 1 of the first walk still looks.)*

**Traffic.** On the Standard tier a GiB sent costs $0.085 after the first 200 GiB a month, plus $0.008 for the load balancer. FarCast would count $0.103, which also assumes one crossing between zones. Behind the hall there is a second one, which the hall's own lease counts at $0.01. Together that is $0.113, and $10 is about 88 GiB instead of 97. Encryption adds well under 1% to a large page. The website's home page, as committed on 2026-12-24 and not compressed, is about 300 KB with the smaller picture and 420 KB on a large or high-resolution screen, so:

- **$10 of budget is about 97 GiB, or some 240,000 to 330,000 first visits.**
- Google's real charge for that would probably be under $2, because of the free allowance.
- At the full 10 Mbps, strangers who only read need about 2 hours and 20 minutes together to spend $1. One address alone gets only part of the speed and needs longer.

---

## Alternatives

**Who asks**
- **A key in the manifest that the operator approves.** Rejected by the brief. Systems that let an application's files carry routes have had to restrict it later.
- **A checkbox in `run`'s review.** Rejected. Publishing would become one more line in a list people learn to accept.

**Where TLS ends**
- **At the entrance, then plain HTTP to the application.** The first draft's choice. Dropped at the operator's wish: pages would be readable on Google's network.
- **At the entrance, then encrypted again to a container in the Pod, with a self-signed key the entrance knows.** The operator's idea in its first form. It works, also for paths, and saves $0.45 to $2.07 a month, because the entrance would need more room for the hall's work. Not chosen by the operator on 2026-12-24: the component that every stranger reaches would hold every site's key and read every page. It also counts the bytes, so if the separate meter cannot do its work, whoever takes it over could send up to about $270 an hour uncounted, as with the chosen design. The hall is the same idea in a Pod of its own.
- **At the entrance, then HTTPS to the application, which makes its own self-signed certificate.** The cheapest. Rejected: the entrance still reads everything, something in between could read and change pages unnoticed, and an ordinary web container could not be published without a change. It is the fallback if the door fails its tests on a real API server.
- **Without the visitors' entrance: the load balancer, or Google's own passthrough by hostname, sends visitors straight to the door.** The simplest design with this encryption. It saves one image, one Pod and about $2.24 a month, the separate meter included. Rejected, because the door shares the application's network:
  - the application could take the door's port and send data that nobody counts;
  - it could see visitors' addresses [inf];
  - closing the site would mean changing or stopping the application itself.
- **In the application itself, with the public certificate.** Possible later behind the same entrance. A website should not have to carry TLS code.
- **At Google's web load balancer, with a self-signed certificate behind it.** Rejected. Google would hold the site's key and read every visit before it encrypts again. The self-signed certificate protects only the second half. The same holds for a provider's CDN.
- **Encryption between machines by GKE.** The kind with keys made on the nodes [does not work on Autopilot](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/enable-inter-node-transparent-encryption).

**Several applications under one hostname**
- **Only a hostname for each application,** with a redirect from `/docs` to `docs.farcast.one`. It needs no hall, and it separates the applications in the browser. The address changes, and a redirect serves links only: pictures and scripts loaded that way are blocked by decision 5's rules. It stays the better way for applications that do not trust each other. An application can send such a redirect itself.
- **One application for the whole site.** If `/docs` is only a part of the same website, put it into the same image. The path works, and nothing is opened outside the Pod.
- **The same certificate in every application's door.** Rejected. The entrance still cannot see the path, so each door would have to pass visitors on to the others. Every Pod would hold the hostname's key.
- **The door of the application at `/` passes other paths on.** Rejected. That Pod would read the others' pages, all paths would be away whenever it is, and an application would get a network way to its neighbours, which none has today.
- **Every hostname through the hall.** One behaviour instead of two, and FarCast's page whenever a Pod is away. Rejected, because it opens pages in a second place when no path asks for it, and costs $2.07 from the first site on.
- **The hall as a second container in the entrance's Pod.** It saves $0.81. Rejected, because the two would share one network, and a hall that was taken over could answer strangers past the entrance's own count. Only the separate meter would notice [inf].

**The form**
- **A hostname of its own for the form,** so that the entrance can count by the name alone. Rejected. The hostname travels unencrypted, so Google and the visitor's own network would see that somebody opened the form.
- **The entrance gives the door a number for each address that changes every day.** Rejected. The door could then tell which visits belong together.
- **The door opens the counting line.** Rejected. The application's Pod would need a new way out, and the entrance a new way in.
- **The kind `app` at once.** Rejected. Cookies and logins are what makes `app` hard, and a short form needs neither.

**Certificates**
- **Let's Encrypt by default.** Rejected by the operator. It needs no sign-up and stays on the list, but version 1 could not use it (decision 7).
- **Certificates the provider makes and lets FarCast export.** Rejected. The provider has had the key.
- **The entrance or the door obtains its own certificates.** Rejected. It would give a component that strangers reach the account key and a cluster credential.
- **Challenges answered by the entrance (`http-01`).** The fallback, not the default: it ties renewal to the exposed component and keeps port 80 essential.

**The rest**
- **FatLine carries public traffic,** or the leg from the entrance to the application. Rejected, for the reasons in decision 4.
- **Kubernetes Ingress or Gateway from Google.** Rejected. In its usual form Google ends the TLS session. Its passthrough form is under *Without the visitors' entrance* above.
- **An address that is not reserved.** Rejected. Google does not promise it stays the same, and DNS would point at a stranger the day it changes.
- **A new permission for the instance to reserve addresses.** Rejected. Google cannot limit it to FarCast's own addresses.
- **Another name.** *Tethys*, the river through many worlds in the same books, explains nothing to most readers. *Terminex*, the books' word for a farcaster station, is one letter away from a pest-control company. Plain words alone would give FarCast its first images without a name from the books. The price of *Concourse*: a [build tool](https://github.com/concourse/concourse) that also runs on Kubernetes has the same name. The images and Pods do not collide, but searches will mix the two.
- **Counting bytes only in the entrance.** Rejected. The count dies with the process, so a crash refills the budget.
- **Stopping the entrance at the cost limit, like an application.** Rejected. The kernel stops everything in that same pass.

---

## Consequences

- **An application can be reached by the public, and only because the operator said so.** ADR 0022 refused links made by the operator alone, because the called application's author never agrees. Here the operator exposes their own copy. The author's say is the `Farcast-Public` header, which can only narrow.
- **An instance that publishes announces itself.** That is new, and it is the operator's choice per hostname.
- **Publishing changes the application's Pod.** It restarts once at its first `publish add` and once when its last route goes. It goes back to the standard size and stays there.
- **An entrance taken over by an attacker cannot read or change a page sent over `https`, with or without paths, as long as the `CAA` record keeps it from getting a certificate of its own** (decision 8). It learns visitors' addresses, the hostname, times and sizes, and can cut visitors off. On port 80 it can do more: a visitor who types the name with `http://`, and has not been to the site recently, can be shown a false page or sent to another site.
- **With a form, strangers write into the instance.** The entrance then also learns that a visitor sent a form, and when, because the door asks it about that connection. It cannot read the form. But if the text is later shown to everyone, an entrance that was taken over could probably tell, like Google, which internet address wrote it [inf]. It could also answer *fine* to everybody, and then only the door's limit for all visitors holds.
- **A door taken over** gives that site's key and everything visitors exchange with that application. It can also send the application any request, and reach ports the application keeps for itself on `127.0.0.1`. It has no network way to another application. With a form it can find out whether two visitors come from the same internet address, but not which address that is: it uses up the five of one and then asks about the other. The application can do the same with a script in its page. On a hostname with paths it holds no site key, but the pages it sends can change the other applications' pages in the visitor's browser.
- **A hall taken over** gives the keys and pages of every hostname with paths, and can send requests to the applications there. The doors still refuse everything but `GET` and `HEAD` on their own paths. It reaches no hostname that has one application at `/`. What it sends to visitors still passes the entrance and is counted. What it fetches from the doors it could hide, at most about $29 an hour at 7 Gbps [inf].
- **Applications that share a hostname share their visitors' trust.** One of them can change what the others show. Only applications the operator trusts together belong on one hostname.
- **A public site is a lasting duty.** Nothing updates the door, the entrance or the hall by itself. Relevant Go fixes came about every five weeks in the last series. Each needs a new farcast and then `redeploy`, which restarts every published application, one at a time, and lists them first. A website owner also owes visitors a privacy statement that matches this ADR, and an address for abuse reports.
- **A farcast from before this feature must not be used on an instance that publishes.** Its `run` would remove the door and close the site without a message. Its `kernel deploy` would put back a kernel that counts the bill for a flood against the applications. Update every machine that deploys first. A farcast from before P6 refuses to deploy or publish when the record holds any path but `/`, because its doors have no second port. P1 builds that refusal.
- **"Applications only" stops being the whole story of a cost stop.** The entrance and the hall go first.
- **The cost limit has two exceptions.** The bill for data that strangers send to the public address, and the site's own traffic above the month's public budget, can close the site and stop no application (decision 10).
- **The kernel reads numbers from an exposed component.** The answer has a fixed size and shape. An entrance taken over by an attacker could report too little and send at full speed, at most about $270 an hour, until the operator enters a bill with `farcast kernel confirm`, a day later or more. The speed limit is in that same process, so it does not help. The separate meter is there for this: with it, TechnoCore should notice at its next look. An entrance that keeps the meter silent has about ten minutes, at up to about $4.50 a minute. If P4 shows that the meter cannot read the traffic on Autopilot, the operator decides again (*Choices*, 8), and a site that runs without the meter keeps the risk as described.
- **Updates to a public application go live at `run`,** `run --yes` included, for the same repository. On a hostname shared by different repositories such an update can also change what the other application's visitors see, so there `--yes` is refused (*Choices*, 5).
- **farcast.one will be the first instance meant to stay.** AGENTS.md says no instance persists until FarSight is finished. The operator lifted that for farcast.one on 2026-12-24 (*Choices*, 6).

### Phases

Each phase ends with a review. Nothing is billable before P4. Apart from the world map in P3, P0 to P4 need nothing from the FarSight app.

- **P0, the first two preconditions** above. Useful without this ADR, and on main since 2026-12-24. The third is built between P4 and P5, because the second walk tests it. The fourth needs the operator's answer before P5 (*Choices*, 7). P1 waits for neither. *(2026-12-25: the third's first two parts, the renewal in `redeploy` and the warnings, now come before P4. The fourth is answered: 7 days.)*
- **P1, the record, the binding and the shape of the Pod.** *Built 2026-12-24 to 2026-12-25, offline; the tests against a real API server below ran on 2026-12-25 and passed.* The route document, with its place for a path and for the three kinds, the origin label, the parser's refusals, `run`'s refusals and its *"public at"* line, and `storage deploy`'s refusal while the record holds a form (decision 15). The door in Planck's template, with its port, its readiness check, the places where it mounts its own key and its rules (decisions 14 and 15), the waiting before a stop, the second Service and the policy that admits the entrance, and one piece of code that renders an application's Deployment and Service for `run`, `publish` and `redeploy`. The right price for two containers in `run` and `ps`, and the door's lines kept apart in `logs`. `farcast-routes` and `farcast-certificates` join what the reader may read, so an instance with a reader needs `reader grant` once more. A small example website in `manifest/examples/`, which every later phase uses for its tests, and a page that tells authors what a website must do: listen on port 8080 at every address, and run without any special right. Offline.
  - Then five tests against a real API server, in a Linux VM on the operator's Mac. They cost nothing. They need the operator's yes for a download of about 47 MB: the door survives a forced `run`; it survives a stop to zero and back; an apply without it removes it and its port; a certificate the renewer wrote survives farcast's next apply; and an apply that leaves out the number of copies keeps a stopped application at zero. **If one of the first four fails, P3 does not start and decision 5 is opened again.** If the fifth fails, `publish rm` and `redeploy` need another way to leave an application stopped (decision 9).
- **P2, the kernel's half.** *Built 2026-12-24 to 2026-12-25, offline.* The `public` tier, the lease and its encrypted call, the traffic price and its own correction, the second load balancer, the rule that a published application is never enlarged, a command that changes the cost limit, TechnoCore's question to the separate meter (*Choices*, 8), and the second amount of a confirmed bill, which stops no application (*Choices*, 13). It comes before the entrance, so an unmetered entrance can never open. Offline.
- **P3, the entrance with its separate meter, the door, the renewer, `farcast publish`, `redeploy` for all three, and what `ps`, `world`, `costs` and the world map show.** It also writes the two objects that P1's Pod only names: the Secret with the door's key and the ConfigMap with its rules. Offline, then against Google's staging authority, which is free but needs a project and a test hostname.
  - **A free probe comes first, beside P1,** because decision 8 rests on its answers. The operator agreed to that on 2026-12-24. Does Google's staging service offer the standing record? Does Google refuse an order when the `CAA` record names another account? May the instance's writer ask for the one-time secret? *(2026-12-30: it is written, with [its steps](../runbooks/adr-0026-free-certificate-test.md), and has not run.)*
  - Go's own library cannot look up `CAA` records and has no ACME client. Both come from modules FarCast already uses, so their count stays 31.
  - The `world` document gets a new version, and the FarSight app changes with it.
  - **What the kernel of P2 expects of it:**
    - `publish add` refuses a checkpoint that has no `public_version`, and names `farcast kernel deploy`. It also refuses a second origin in one namespace, and shows a route record that no farcast on this machine wrote: the kernel's right to create ConfigMaps cannot be tied to a name.
    - *(2026-12-25)* The record is always there, because `kernel deploy` makes it, empty, at revision 0. So `publish add` writes the first one like every other, at the version it read, with revision 1 and the day as `since`. Without a record there is no kernel that can guard the site, so it refuses and names `farcast kernel deploy`.
    - `publish budget`, and `publish add` on an instance whose site is closed, write the raise first and wait until TechnoCore's checkpoint shows it (`raised`). Only then does the command start the entrance. An amount that is not above what the month has used, or a raise while the instance is at 90% of its limit, is refused before it is written, because the kernel uses a raise only once.
    - The entrance holds the lease's speed over all visitors together, and never takes more than one second's worth at once. The kernel excuses only that much between the meter's answer and the entrance's own count. A larger burst right after a restart counts as data that no lease explains, and too much of that closes the site.
    - The entrance's Deployment is named `concourse-entrance`, and its Pods carry the tier `public`. Its network policy accepts the kernel's Pod alone on the two ports 10446 and 10447.
- **P4, the first walk.** The example website with `pages`, on a test hostname, for about two days. Billable, asked for first.
- **Between P4 and P5:** `form` (decision 15), the limit on storage, and the renewal of the instance's own certificates. Then **the second walk,** on a fresh instance with storage, the form and the discussion board. Billable too, and asked for first. The board's design, written before there were two walks, still puts its walk into P4. *(Since 2026-12-25: the instance's reader must be able to read the bucket before the board's helper runs for the first time, because the helper downloads without `--yes`. An install of the whole gives it that. Otherwise `farcast reader grant` does, once the bucket is there.)*
- **P5, farcast.one.** Its own approval. The operator decided that the site opens only with its discussion board, so P5 needs `form`, and all five preconditions.
- **P6, the hall: paths that lead to other applications** (decision 14). The hall and its keys, the door's second port, the *waiting* path and the move in both directions, the hall's lease, the path rules, and what `publish`, `run`, `redeploy`, `ps`, `world` and `costs` show. Offline first, then a walk, which is billable and asked for first. Doors made before P6 get their second port at the `redeploy` that brings that farcast, which restarts published applications anyway. TechnoCore needs a `kernel deploy` too. Until both have run, `publish add` refuses a path and says which one is missing.
- **Later:** the rules for the kind `app`; publishing from FarSight (click the application, *"Open to the internet"*); TCP and UDP; other clouds with 8.1.

The branch that builds AllThing's 6.1 changes the same kernel files as P2, and `run`, `ps` and other files of P1 and P3. The operator decided on 2026-12-24 that Concourse goes to main first. 6.1 then adapts. Two points are more than a merge: its planner must leave the unspent public budget alone, and at the limit the entrance stops before its models.

### Verification

**Tests pin:** every refused manifest key and the second document; the URL grammar; that `--yes` never publishes, and that `run --yes` updates a published application of the same repository; that a different repository gets no route, no door and no certificate from any machine; that an application that is not published is rendered as before, except for the origin label; that `run` and `publish` render the same bytes; that neither `publish rm` nor `redeploy` starts a stopped application; that removing one of two hostnames leaves the other open; that the entrance's code for visitors imports no TLS, HTTP or certificate library, and only its lease call, its counting line and the separate meter do; that adding a second hostname leaves the application's Pod alone; that the entrance is never admitted to port 8080; that the door never calls `127.0.0.1`; that the application's container mounts no key; that an application holding the door's port passes neither `tls-alpn-01` nor `http-01` through the entrance; that the entrance opens no route before it has seen the `CAA` record; that a door without a certificate is ready; that only listed headers and the query reach an application; that no answer header outside the rules reaches a visitor; that an application's own 503 arrives with its own page; that no redirect to the site's own name leaves the door with `http` or a port; that a stranger who reads nothing cannot push the door past its memory limit; that an entrance with no lease accepts nothing; that a restart never refills the budget; that TechnoCore and the entrance each refuse any other certificate; that the budget is charged with the higher of the entrance's count and the separate meter's; that an entrance that goes on sending without a lease is stopped; that a silent meter brings no new lease, that the site opens again when it answers, and that after a stop for the meter the same amount reopens the site; that a bill's part for data sent to the public address closes the site at 90%, stops no application and lowers the estimate no further than decision 10 says (its note of 2026-12-25), while the same amount without that mark counts as today; that a bill without that part is refused on an instance with a public address, also under `--yes`; that a bill the kernel cannot use never stops its metering; that a two-container Pod is never resized; that the kernel stops the entrance before any application and never stops the renewer; that no order is placed without the `CAA` record; that the rendered entrance and door have no token.

**For `form`, tests pin:** that `POST` at any other address is refused; that a body that is too large, too slow or of another type never reaches the application; that 4,000 Cyrillic letters fit; that a form from another site, with no `Origin`, or in a minute when the limit for all is reached, is refused and not counted; that a sixth form from one address arrives with `Farcast-Too-Many`, and that one a visitor sends never does; that a flood from one address, on one connection or on many, leaves the form open for the others; that a visitor who never takes the answer holds no place; that a cut line, a line that does not answer, an unknown connection and two that match all give *too many*, marked `unknown`, and that the next form is asked about again; that a form sent straight to the door by a neighbour or by the application, from a visitor's port number, costs that visitor nothing; that a door with 64 open connections keeps its counting line, and takes a new entrance's line beside a dead one; that a visitor's greeting with the line's protocol name is refused; that a neighbour in the namespace and the application itself can neither ask nor answer on the line; that no address reaches the door or a log; that FarCast never sends a form twice; that closing reaches a running door and survives a `run`; that on an instance with a keyholder no application gets a form before the keyholder limits what it may store; that a full application can still delete; that `storage deploy` refuses a keyholder without the limits while the record holds a form; that a hostname which carries paths, or ever did, is refused.

**The first walk is steps 1 to 12, the second is step 13,** which begins with step 1 on a fresh instance. Both use the authority's staging service first. Staging has its own account, so the test hostname's `TXT` and `CAA` records name that one first and are changed before the production run:
1. Publish the example website on a test hostname. Record each step's time and what the operator had to type. First check that the cluster has bursting (*Cost*), and that the separate meter can read its number, because without it the site never opens. Look whether the door sees the entrance's own address and port number, on which the form's count will rest.
2. Name another account in the `CAA` record. The renewer must place no order and the entrance must stay closed. Then place one order with a test build that skips this check. Google itself must refuse it. P3 does the same against staging.
3. Read the site from outside, with common browsers. None may show a warning. Confirm that the certificate is the one in the application's Secret, and that the application's log shows none of the withheld headers.
4. Deploy a different repository under the same name from a second configuration. It must get no visitors.
5. Force a renewal with the entrance stopped, and after the writer's certificate role is taken away. The door must take the new certificate with no restart.
6. Compare the separate meter's number with the entrance's own count. Then use up a small budget. Confirm resting, closed and reopening, and that private applications kept running. Then run a test build of the entrance that reports too little and ignores its lease. TechnoCore must stop it. Reopen the site with the same amount.
7. Stop the kernel. The site must close by itself.
8. Redeploy the entrance and the door while reading the site in a loop, on one open connection and on new ones, with a long download running. The address must not change. Record every error.
9. Unpublish. Confirm that the load balancer is gone and the address is held, then give it back.
10. From a test Pod that carries the entrance's label, call the application. Port 10443 must answer and port 8080 must not.
11. Crash the application, with a second version of the example that ends by itself, then remove its Pod. Record what real browsers show in each case, and for how long.
12. Send a known amount of data to the public address, small enough to cost less than a cent. Two days later, compare the bill with what TechnoCore counted. Look whether the bill shows the data that came in on a line of its own, apart from the tunnel's. Enter that bill with its second amount. No application may stop.
13. With storage, a form and the discussion board. Before that, step 1 of the first walk has looked whether the door sees the entrance's own address and port number.
    - Send forms while the Pod is replaced and while the entrance restarts, one with too large a body, one very slowly, one from another site, and a sixth from one address. After the entrance's restart the count must begin at zero.
    - Flood the form from one address while somebody writes from another. Then flood it from enough addresses to reach the limit for all, while others read the pages. As long as the day's part of the budget lasts, they must not notice it.
    - Cut the counting line. Measure how long new people get *too many* after an update.
    - Close the form and time it. Fill an application's storage, and delete from it.
    - Renew the instance's own certificates, storage's among them, while the board is in use.

**For P6, tests pin:** that two paths on one connection reach two applications; that a hostname with one application at `/` never reaches the hall; that the entrance never holds the path of an `https` request; that the hall answers 421 when `Host` is not the greeting's name; that a wrong key is refused on both sides of the inner session; that an application holding either of its door's ports receives no request from the hall; the table of odd addresses, and that every other path arrives byte for byte as the visitor sent it; that each door refuses a path that is not its own; that an open hostname does not move to the hall before the hall has its certificate and every running door on it answers the hall; that it does not move back before the door has loaded a certificate; that the old certificate stays until the entrance has reported the move; that a new hostname with only a path opens by itself; that a command stopped after any step can be run again or taken back; that a move in either direction loses only what still runs when the minute ends, also when the mounted files arrive minutes apart; that `publish rm` of `/` leaves the other paths open and names them; that a cancelled download is counted; that one visitor can neither hold all the hall's places nor make it fetch faster than its limit; that a hall with no lease fetches nothing; that the kernel stops the hall before any application; that `run --yes` is refused for an application on a hostname shared by applications from different repositories, and works when all are from the same one; that the rendered hall has no token; that changing the inner keys loses no request; that the kinds `form` and `app` are refused on a hostname that carries paths or ever did, and that a hostname with a form takes no path.

**P6's walk:** put a second application under a path of an open test site while reading the site in a loop. Take the first application's Pod away and read both paths. Take the hall away. Change the inner keys. Remove the path and see the hostname move back and the hall stop. Compare the bill for traffic between Pods with the count. Read the site with Safari and Firefox too, because the browser tests so far used Chrome only.

Unknown until then: whether open connections are cut when a NetworkPolicy goes; what Google bills for refused connections; whether the bill shows data sent to the public address apart from the tunnel's; how many visitors an entrance and a door of this size can serve; whether Autopilot accepts a 25m container beside the application, with a memory limit above its request, and a 10m container beside the entrance; whether it accepts the cheaper network tier on a load balancer, which Google documents for GKE without naming Autopilot; whether a door port below 1024 would keep the application from taking it first; how long a refreshed certificate takes to reach the door; how long the site is away when Google replaces its machine; whether the door's call to its own Pod's address stays inside the Pod; whether a NetworkPolicy can hold the renewer to FatLine, DNS and the API on Autopilot; whether a container there can read its Pod's network counter, which the separate meter needs; how long a new certificate and a new path table take to reach the hall; how long all hostnames with paths are away when Google replaces the hall's machine.

### Choices left to the operator

1. **Settled on 2026-12-24: where is the visitor's traffic opened?** For an application with a hostname to itself, in its own Pod (decision 5). For a hostname with paths, in the hall, a Pod of its own behind the entrance, and then again in the application's Pod (decision 14). The operator chose the separate Pod over opening it in the entrance. What that means:
   - While an application's Pod is away, visitors see FarCast's page on a hostname with paths, and the browser's own error on the others. Expect that regularly. Google may update its machines [as often as every week](https://docs.cloud.google.com/kubernetes-engine/upgrades), and a site with one copy is away until the new one has started. P4 measures how long.
   - While the hall is away, every hostname with paths shows the browser's error.
   - A second copy of a site, $4.73 a month more, would shorten the first. Version 1 does not build it.
2. **On a cloud with no suitable authority, which one?** *Recommended: no default. FarCast shows the list and the operator picks.* This matters only once such a cloud is supported.
3. **Settled on 2026-12-25: the starting budget and speed.** $10 a month, and 10 Mbps for all visitors together. 10 Mbps is about 3 to 4 first visits a second. Above that everybody waits. A tenth of the budget, $1, may be used in one day: about 24,000 to 33,000 first visits, or 10 GiB downloaded by strangers. Then the site closes until midnight UTC. Ten such days close it until the operator reopens it. The instance needs a cost limit of about $107, and about $11 more for each further $10 of budget. With a second application under a path, its door and the hall, it is about $115. The budget and the speed can be changed later with `publish budget`. The budget does not cover data that strangers send *to* the address. A flood could cost about $80 a day, and only you can end it, by giving up the load balancer (decision 10).
4. **Settled on 2026-12-25: are two more pastes into Cloud Shell acceptable, and one exception to ADR 0024?** Yes, with the exception. The first paste reserves the address and lets the instance's writer ask Google for a one-time secret, which registers it with Google's authority. ADR 0024 decision 2 allows a secret made by the provider only where the certificate route is closed, so this needed the operator's exception. The secret is used at once and never stored. P3 tests that Google allows this. The second paste gives the address back at the end. Without the first there is no certificate from Google, and the address could change under the DNS record.
5. **Settled on 2026-12-24: may `run --yes` update a public application?** Yes for the same repository, and no on a hostname shared by applications from different repositories. With `--yes` nobody is asked, so whatever was last pushed to that repository becomes public at once. If not, each update of the site needs a person at a terminal, or `--confirm` with the plan's digest. On a hostname shared by applications from different repositories, a push to one can also change what visitors of the other see. No hostname can be shared before P6, so the refusal comes with it.
6. **Settled on 2026-12-24: may farcast.one be the first instance that persists,** before FarSight is finished? Yes. The rule is lifted for farcast.one alone, and the walks still remove what they install. FarCast has no upgrade path today, so a new release may still mean a reinstall until upgrades are built.
7. **Settled on 2026-12-25: how many days may pass between a Go security fix and a new farcast release?** 7, as a first guess. During those days a known flaw stays open in the door, the part of a published site that strangers reach, and from P6 also in the hall. Such fixes came about every five weeks. Nothing updates these parts by itself: each time you must install the new farcast and run `redeploy`, which restarts each published application once. A smaller number means less exposure and more hurried releases. ADR 0023 left this number open.
8. **Settled on 2026-12-24: should version 1 carry a separate meter, so that a hijacked entrance cannot hide its traffic?** Yes. The meter is a second small container in the entrance's Pod. It reads how many bytes the Pod has really sent. TechnoCore asks it directly, on a port of its own that the entrance's NetworkPolicy then also opens to TechnoCore, so the entrance's own count can be checked. Without it, such an entrance could send up to about $270 an hour, uncounted, until you enter a bill a day later or more. A hijacked entrance cannot read pages, with or without paths, as long as the `CAA` record holds (decision 8), but it can lie about its bytes. With the meter, TechnoCore should notice at its next look and stop the entrance. It costs about $0.40 a month. One consequence became clear after the answer: a flood of new connections can also make TechnoCore stop the entrance, and then the site stays closed until you reopen it (decision 10). Whether it can read the traffic on Autopilot is untested, and P4 checks it. If it cannot, this choice comes back to the operator.
9. **Settled on 2026-12-24: may P1 to P3 be built beside FarSight and AllThing?** Yes, and Concourse goes to main before AllThing's 6.1. AGENTS.md puts FarSight first, so this is an exception to it. The price: P2 changes the same kernel files as 6.1, which adapts later, and P3 changes the app's world map.
10. **Settled on 2026-12-25: may the query string reach a public application?** Yes. With it, search boxes, `?page=2` and simple `GET` forms work. The price: strangers can send text into the application, and marks that other sites put into links reach it. A static website ignores it.
11. **Settled on 2026-12-24: may the hall wait until the first site is open?** Yes. farcast.one is one application and needs no path. Building the hall first would delay it and put more untested code in front of strangers at once. So P6 comes after P5, and the record has a place for the path from P1. Until P6, `publish add` refuses any path but `/`.
12. **Settled on 2026-12-24: one walk before farcast.one, or two?** Two. The first is short, with the example website alone, and finds out cheaply what only a real cluster can show. The form, the storage and the board come in the second. An instance without storage costs about $2.60 a day. Each walk is still asked for first.
13. **Settled on 2026-12-24: may the bill for a flood of strangers' data stop the private applications?** No, only the site. Such data arrives and costs money even while the site is closed, and only taking the load balancer away ends it. So stopping the private applications would not help against it. The price: for this one kind of bill the cost limit no longer stops applications, and the total can pass it (decision 10).

### Sentences this ADR corrects

Changed when the phase lands, not before. Some are wrong today: the first three are corrected on acceptance, and the one about confirmed bills is settled in P2. The lists of modules, the order of the work and the rule that no instance persists also change on acceptance, because Concourse is specified from then on and the operator has settled the other two. Acceptance came in part on 2026-12-24, so these changes are the first step of P1. Those marked *on acceptance*, *with P1* and *when P2 lands* are made. The line numbers are those of the day this was accepted, so look for the sentence, not for the line.

- [`AGENTS.md:15`](../../AGENTS.md) and [`README.md:264`](../../README.md) say inbound connections are declared in the manifest. They cannot be. → on acceptance, *Outbound connections are declared in the manifest. Inbound ones cannot be, and nothing opens an application to the internet yet.* → when P3 lands, *Inbound ones are opened by the operator, never by an application.*
- [`README.md:267`](../../README.md) says TechnoCore monitors networking spend. Today it meters the tunnel's load balancer and no traffic. → *say that now, and add public traffic when P2 lands.*
- [`AGENTS.md:17`](../../AGENTS.md) says FatLine encrypts all traffic in transit. → *Traffic that leaves the instance and the operator's tunnel are encrypted. Inside the cluster, an application's call to FatLine still begins in plain HTTP: the host it asks for and its credential are readable there.*
- [`AGENTS.md:21`](../../AGENTS.md), [ADR 0009:65](0009-technocore-kernel-and-cost-metering.md), [`farsight/cli/README.md:1301`](../../farsight/cli/README.md), [`technocore/README.md:13`](../../technocore/README.md) and the help of `farcast kernel confirm` and `farcast costs` say a confirmed bill never drives an action. In the code it does count towards the total that is compared with the limit ([`technocore/cost/ledger.go:235-279`](../../technocore/cost/ledger.go)). → when P2 lands, *a bill the operator enters counts toward the total that is compared with the limit, so it can stop applications. Its part for data that strangers sent to the public address can only close the site.*
- [`AGENTS.md:7`](../../AGENTS.md): a design that shows the provider a user's behaviour is wrong. → *name the one exception: Google sees the address of everyone who visits a site the operator publishes, and when.*
- [`AGENTS.md:13`](../../AGENTS.md): instances do not announce themselves. → *unless the operator publishes a hostname.*
- [`AGENTS.md:17`](../../AGENTS.md), [`README.md:264`](../../README.md) (last sentence) and [`README.md:273`](../../README.md): the provider never sees plaintext or an instance's contents. → *a published site is public, so anyone can read its pages. Google's network carries them encrypted into the application's Pod, and Google runs the machine that opens them there. A hostname with paths is opened once more on the way, in FarCast's hall.*
- [`AGENTS.md:19`](../../AGENTS.md), [`README.md:267`](../../README.md) and the help of `farcast kernel`: a cost stop stops applications only, the most expensive first. → *the visitors' entrance first, at 90% of the limit or when its own budget is used. The bill for data that strangers sent to the public address can close the site and stops no application.*
- [`README.md:190,276`](../../README.md), [`AGENTS.md:71`](../../AGENTS.md) and [`docs/hyperion-reference.md:39`](../hyperion-reference.md): what passes through FatLine and what does not. → *add that a published application's visitors come in, and its answers leave, through Concourse.*
- [`AGENTS.md:67`](../../AGENTS.md), [`planck/README.md:273`](../../planck/README.md) and [`fatline/README.md:7`](../../fatline/README.md): one point of presence, and everything through FatLine. → *one for the operator, and one for the public if something is published.*
- [`planck/README.md:271`](../../planck/README.md) and [`manifest/README.md:333`](../../manifest/README.md): who may reach an application. → *add the visitors' entrance, on the port of the app's door only, and that whatever answers on port 8080 may be made public by the operator.* → when P6 lands, *add the hall, on the second port of the app's door only.* The manifest's README also says there that FarSight and FatLine handle how applications are exposed to users. → when P3 lands, *add that the operator opens an application to the internet with `farcast publish`, and that visitors come in through Concourse, not through FatLine.*
- [`README.md:303`](../../README.md) and [`farsight/client/apple/README.md:3,65`](../../farsight/client/apple/README.md): on FarSight's map, FarCast has four components of its own, with four cards. → when P3 lands, *five, with Concourse.*
- The lists of modules in [`AGENTS.md`](../../AGENTS.md) (*Module Relationships*), [`README.md:190,384,415`](../../README.md) and [`docs/hyperion-reference.md`](../hyperion-reference.md). → on acceptance, *add Concourse, specified and not built.* The table at `README.md:384` links to each module's README, so `concourse/README.md` must be written by then. The folder tree in `README.md` gets `concourse/` too. For the reference: *In the books, the Grand Concourse is a public street of shops, about a hundred kilometres long. Its pieces stand on different worlds, joined by farcasters, so that a crowd walks it as one street. In the OS, Concourse is the public side of an instance. Visitors come in here and not through FatLine. Unlike its namesake it joins no worlds: each instance has its own.*
- [`AGENTS.md:43`](../../AGENTS.md) and [`PLAN.md`](../../PLAN.md): the order of the work, where Concourse has no place yet. → on acceptance, *Concourse's P1 to P3 are built beside FarSight and AllThing, and Concourse goes to main before AllThing's 6.1.*
- [`AGENTS.md`](../../AGENTS.md) (*Key Design Decisions*, twice): no instance persists until FarSight is finished. → on acceptance, *except farcast.one, which may stay.*
- [`manifest/README.md:7`](../../manifest/README.md): ports are expressed in the Containerfile or handled by TechnoCore. Neither is true: every application is expected on port 8080, and no document for authors says so. The comment at [`planck/translate/workload.go:16-19`](../../planck/translate/workload.go) says a Service can lead a low port there. Nothing does. → with P1, *name port 8080.*
- [`technocore/deploy/deploy.go:405-408,448`](../../technocore/deploy/deploy.go) and the help of `farcast kernel deploy`: the kernel holds no key material and has no volumes. → when P2 lands, *it holds one key, for its talk with Concourse, and no key to any data.*
- [`manifest/README.md:340`](../../manifest/README.md): no health checks. → *a published application gets a readiness check.*
- [`AGENTS.md:63`](../../AGENTS.md) and [ADR 0002](0002-backend-language-strategy.md) say that FatLine is the one module that handles hostile bytes from the network, and so the only one where Rust is considered. → when P3 lands, *Concourse is a second such module. It is written in Go, and only a new ADR could change that.*

### Revisit when

- An application with a login, an upload, or more than the one short form of decision 15 needs publishing. Write the rules for `app`.
- Visitors with IPv6 are let in. The count for each visitor must then count blocks of addresses.
- A second application is published. Each has its own door already, and its own key unless they share a hostname. They still share the entrance, its speed and its budget, and the hall if they have paths.
- Google changes its standing DNS record, or the draft becomes a standard.
- AWS answers what its Service Terms mean for a key the customer keeps.
- ADR 0022 is accepted. Its container in the called application's Pod and the door of decision 5 should be one piece of work.
- The operator wants encryption inside Google's network to cover calls to FatLine too. That means TLS on FatLine's egress port, for applications and for the renewer.
- Visitors must see FarCast's page even while the application's Pod is away. Then a second copy of the site is needed, or the hostname goes through the hall too.
- The first real traffic bill is higher than the count, or is more than a third lower once Google's free allowance is added back.
- Browsers or Go stop accepting P-256 in private certificates. That is ADR 0020's question, and it would reach the tunnel.

---

## Sources

Read 2026-12-23 unless dated otherwise.

- **Google, certificates:** [Public CA](https://docs.cloud.google.com/certificate-manager/docs/public-ca) and [its tutorial](https://docs.cloud.google.com/certificate-manager/docs/public-ca-tutorial): registration, the one-time secret, accounts without expiry, the account limit, staging. [`dns-persist-01` support](https://developers.google.com/public-key-infrastructure/updates/september2026-dns-persist-01), 2026-09-28. The [practice statement](https://pki.goog/repo/cp-cps-tls/6.12/GTS-CP-CPS-TLS.html), version 6.12, and the [Subscriber Agreement](https://pki.goog/GTS-SA.pdf). The live [ACME directory](https://dv.acme-v02.api.pki.goog/directory).
- **AWS, certificates:** [ACM's ACME service](https://docs.aws.amazon.com/acm/latest/userguide/acm-acme.html) and its pages on domain validation and account binding; [pricing](https://aws.amazon.com/certificate-manager/pricing/); [Service Terms](https://aws.amazon.com/service-terms/) 41.2(xi), last updated 2026-12-04.
- **Azure, certificates:** [who issues Azure's managed certificates](https://learn.microsoft.com/en-us/azure/security/fundamentals/managed-tls-changes); [Key Vault's integrated authorities](https://learn.microsoft.com/en-us/azure/key-vault/certificates/how-to-integrate-certificate-authority). That no ACME service exists rests on not finding one.
- **Let's Encrypt:** [`dns-persist-01` paused](https://community.letsencrypt.org/t/254629), 2026-12-11.
- **Google, encryption inside its network:** [encryption to the backends](https://docs.cloud.google.com/load-balancing/docs/ssl-certificates/encryption-to-the-backends), which lists the certificates its web balancer accepts; [encryption in transit](https://docs.cloud.google.com/docs/security/encryption-in-transit); [packet mirroring](https://docs.cloud.google.com/vpc/docs/packet-mirroring), whose copies are encrypted only if the workload encrypted them; [encryption between nodes](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/enable-inter-node-transparent-encryption); [passthrough by hostname](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/deploy-tls-passthrough-gateway).
- **Google, machine updates:** [how often](https://docs.cloud.google.com/kubernetes-engine/upgrades) and [how, on Autopilot](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/cluster-upgrades-autopilot).
- **Kubernetes and nginx:** [how a Pod stops](https://kubernetes.io/docs/concepts/workloads/pods/pod-termination/); [Secrets](https://kubernetes.io/docs/concepts/configuration/secret/), for a key only one container can see; nginx's [redirect defaults](https://nginx.org/en/docs/http/ngx_http_core_module.html).
- **The name:** the [fan wiki's page on the Grand Concourse](https://hyperioncantos.fandom.com/wiki/Grand_Concourse), read on 2026-12-24 as a search extract. Nobody has checked it in the novels.
- **A prototype** of the entrance, the door and the lease call, standard library only, run on one Mac on 2026-12-23, and of the hall, its paths, a move and the browser tests in Chrome 159 on 2026-12-24. It is not in the repository.
- **Small tests for the form** (decision 15) on one Mac on 2026-12-24, with Go 1.27.5 and Chrome 159: a form that Chrome sends again by itself, the `Origin` header, a second caller from the same port number, answers that nobody takes, and memory over HTTP/2. The door, the entrance and the counting line were not built for them. They are not in the repository either.
- **Paths and browsers,** read 2026-12-24: the [HTTP/2 standard](https://www.rfc-editor.org/rfc/rfc9113) (RFC 9113), sections 8.3.1 and 9.1.1; [TLS 1.3](https://www.rfc-editor.org/rfc/rfc9846) (RFC 9846, which replaced RFC 8446); the cookie standard's warning that a path is no protection ([RFC 6265](https://www.rfc-editor.org/rfc/rfc6265), section 8.5); [Content Security Policy](https://www.w3.org/TR/CSP3/); the [Gateway API's passthrough routes](https://gateway-api.sigs.k8s.io/reference/api-types/tlsroute/).
- **Google, network:** [load balancer prices](https://cloud.google.com/load-balancing/pricing) and [their announcement](https://cloud.google.com/load-balancing/pricing-announce); [network prices](https://cloud.google.com/vpc/network-pricing); [Service parameters on GKE](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/service-load-balancer-parameters); [Autopilot's smallest requests](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/autopilot-resource-requests) and [bursting](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/pod-bursting-gke), read 2026-12-24; [bandwidth](https://docs.cloud.google.com/compute/docs/network-bandwidth); [spend caps](https://docs.cloud.google.com/billing/docs/how-to/budgets-spend-caps); [IAM condition attributes](https://docs.cloud.google.com/iam/docs/conditions-attribute-reference).
- **P-256:** [Chrome](https://blog.google/security/keeping-https-connections-safe-in-chrome/), [Let's Encrypt](https://letsencrypt.org/2026/12/03/crypto-algorithms), [Go](https://go.dev/blog/go-256ecc-pqc).
- **Standards:** RFC 8555 (ACME), RFC 8657 and RFC 8659 (`CAA`), the [CA/Browser Forum's requirements](https://raw.githubusercontent.com/cabforum/servercert/main/docs/BR.md) section 4.2.2.1.2, and [draft-ietf-acme-dns-persist-04](https://datatracker.ietf.org/doc/draft-ietf-acme-dns-persist/).
- **Go flaws fixed in 1.27.5:** [GO-2026-7037](https://vuln.go.dev/ID/GO-2026-7037.json), [GO-2026-7052](https://vuln.go.dev/ID/GO-2026-7052.json).
- **The code as read on 2026-12-23,** at 4e2aef8, linked where it is cited.

---

*This ADR is a living record. From its acceptance in part on 2026-12-24, when a phase is built or walked, or the operator answers a choice, that is added here with its date, and the text above is not rewritten.*

**Added since:**

- **2026-12-25, the operator's answers.** *Choices* 3, 4, 7 and 10, and the renewal of the instance's own certificates (*What must be true first*, 3), as noted at each place. And five questions that P2 had left:
  1. A bill for a quiet day with visitors counts in the correction as "as estimated", and one dear day no longer raises the whole month (decision 10, *The correction*). Later that day the operator added the upper end: such a window never counts for more than its bill without the strangers' part, or than TechnoCore's own count where that is higher. Without it a short, dear day *before* the site opened still raised every quiet day after it.
  2. The counter of the traffic that no lease explains stays as P2 built it (decision 10).
  3. What is left of a bill after its traffic is taken off raises the estimate by itself only when it is above the estimate as the other bills have corrected it. That stays so. A window that counts "as estimated" (answer 1) can still move it, up or down (decision 10). The bill's own days count at what is left of it, or at TechnoCore's own uncorrected count if that is more.
  4. TechnoCore holds back the whole month's unspent public budget before it enlarges an application, also on an instance whose cost limit is for a day. That is on the careful side.
  5. `kernel deploy` makes both records of the operator's machine, the route record and the confirmed figures, empty, before the kernel gets the right to make a ConfigMap of any name. It never touches one that is there.
- **2026-12-25, built offline:** answers 1 and 5. An instance gets both with one `kernel deploy`.
- **2026-12-25, the tests against a real API server** (*Phases*, P1): all five passed, on `kube-apiserver` v1.36.2 without controllers. So decision 5 stands, and P3 may start when the operator says so. Two more passed beside them: a policy that admits nobody, and the two empty records ([runbook](../runbooks/adr-0026-p1-realapi.md)).
- **2026-12-25, the three programs of P3 were built,** offline: the visitors' entrance with its meter, the app's door and the certificate renewer. Six of the points where the [design](../design/concourse-p3-design.md) differs from this ADR are built with them: the list of headers that pass, the order of a `rekey`, the two DNS records it waits for and not three, six more fields in the route record, what happens when all places are taken, and the renewer's own limits. The design lists all of them under *What this changes in the ADR*.
- **2026-12-25, the objects that put these programs into a cluster were built,** offline (`concourse/deploy`): the entrance, the meter and the renewer with their policies, rights and Secrets. No command applies them. What Google's balancer reads from its Service was read in Google's documentation and in the source of its controller, and one point is new to this ADR: the balancer asks for the reserved address by its name, and if that name is not found it takes another address without an error. So the Service states the address itself too, and `farcast publish` will compare the address it got with the record's.
- **2026-12-25, new lease keys close no site,** built offline. TechnoCore keeps the old keys in memory for an entrance that already works with them, until that Pod is gone, so a `redeploy` that stops halfway closes nothing. It also publishes the entrance's counts of connections and refusals (decision 12).
- **2026-12-25, the two blocks for Cloud Shell were built** (decision 9), offline, with the call for the one-time secret (decision 8). They ran against a pretended `gcloud` and never against Google. The first gives the role before it reserves the address, so a project that refuses the role is left with nothing that costs money. The second keeps the address while a name still leads there, and also while a name cannot be looked up. No command shows them yet.
- **2026-12-25, corrected:** the examples open the form of farcast.one at `/board/write`, where the site has it. They said `/write`.
- **2026-12-26, `farcast publish` was built,** offline: `add`, `check`, `budget`, `rekey` and `rm`, for hostnames with one application and the kind *pages* ([how](../design/concourse-publish-design.md)). It ran against a pretended cluster, a pretended authority and pretended DNS, and never against Google. That document's *What this changes* lists where it differs from this ADR: a closed site is opened with `budget` alone, `rekey --account` revokes nothing itself, and the reserved address goes with a block that `check` prints. A review of the finished commands added `publish rm <instance> --everything`: it closes all hostnames, and it is the way out when somebody damaged or deleted the route record, which every other command refuses to work with.
- **2026-12-27, P2's kernel ran on a real cluster** for the first time, on an instance that publishes nothing ([the install's terminal walk](../runbooks/install-wizard-terminal-walk.md)). Autopilot admitted its Pod although the Secret with the lease key does not exist, the two empty records were made, it counted one load balancer, and it named no problem of the public side. The lease, the traffic price and everything of P3 are not walked.
