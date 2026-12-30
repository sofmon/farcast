# Concourse P3: how the public side is built

Status: written 2026-12-25, after the operator said to start P3, and reworked the same day after four reviewers had tried to break it (*What the review changed*). [ADR 0026](../adr/0026-publishing-an-application.md) decides **what** is built. This document says **how**, and fixes what the ADR leaves open: names, formats, numbers and the order of work. Where the two differ, the ADR is right, except for the points in *What this changes in the ADR*. The state of each step is in *Steps*.

Marks: **[inf]** is a conclusion and not something read or tried. **[guess]** is a first number that a walk measures.

## In short

P3 brings three programs and one command:

- **the app's door** (`concourse-door`), beside the application in its Pod. It opens the visitor's encrypted connection and applies the rules for public pages;
- **the visitors' entrance** (`concourse-entrance`), which reads the hostname and passes encrypted bytes on. The same program, started another way, is the separate meter;
- **the certificate renewer** (`concourse-renewer`);
- **`farcast publish`** with `add`, `budget`, `rm`, `check` and `rekey`, and what `redeploy`, `ps`, `world`, `costs` and `release` do with a published site.

It also brings the renewal of the instance's own certificates ([design](instance-certificates-design.md), its steps 1 and 2), because the first walk needs it.

Everything here is built and tested offline. **P3 opens nothing to the internet.** The free test at Google and the first walk each need the operator's own yes.

## What two parts must agree on

These are fixed first, because the parts are built apart.

### 1. The route record gets six more fields

No instance runs anywhere, so the record can still change without a second version. The strict reader refuses a record that lacks them.

| Field | Meaning | Who needs it |
|---|---|---|
| `address`, `address_name` | the reserved public address and its name at Google, both or neither | `publish check` and `world` on any machine, and the block that gives the address back |
| `entrance_key` | the public key of the entrance's counting line, spelled like a door's key | `publish add` from any machine writes the same rules |
| `rekey` | goes up at each `publish rekey` | the renewer: a certificate made under a lower number is replaced and revoked |
| `replaced` | goes up at each `redeploy` | every part's Pod carries it as an annotation, so a `redeploy` replaces Pods even when nothing else changed |
| `former` | hostnames that were open once and may still point at the address, at most 64 | the block that gives the address back refuses while one still points there |

`replaced` is in the record, and not only in the Pod, because `run` must render the same bytes as `publish`. Otherwise the next `run` would drop the annotation and restart the application once more. At 0 there is no annotation.

- A record with a route has an `address` with its name, and an `entrance_key`. The empty record has none of the six. A record may have them without a route: the first `publish add` writes them first, and after the last `publish rm` they stay.
- **`former` never blocks a closing.** `publish add` refuses when the open and the former hostnames together would pass 64, so `rm` always has room. Opening a hostname takes it out of `former`. A hostname in both is refused.

### 2. Which authority

There is no field for it. The account's own address says it. The package `concourse/authority` has a closed table:

| Name | Host of its account addresses | Name in DNS records |
|---|---|---|
| `google` | `dv.acme-v02.api.pki.goog` | `pki.goog` |
| `google-staging` | `dv.acme-v02.test-api.pki.goog` | `pki.goog`, to be confirmed by the free test |

An account at another host is refused, by every part.

- **`--authority` has a default, `google`, only while the record has no account.** After that `publish add` uses the record's authority and refuses another one. `google-staging` is for the walks, and `publish` says that browsers will warn.
- **From staging to production:** `publish rekey --account --authority google`. It makes the new account and writes the record, the account's Secret and the renewer's FatLine entry. It prints the new `TXT` and `CAA` records, and its question says that every published hostname is closed until they are changed.

### 3. The certificate Secret: one application, one Secret, one pair for each hostname

An application can have two hostnames, `farcast.one` and `www.farcast.one`, and each has a certificate of its own. The package `concourse/sitecert` is the only code that knows the layout:

- `<stem>.crt`: the certificate and its chain, PEM. `<stem>.key`: the key, PKCS#8 PEM, ECDSA P-384.
- `<stem>.json`: for the renewer alone. The account, the `rekey` number, and when the pair was obtained. Then a list of earlier certificates that have not ended, without their keys, **each with its own account and `rekey` number.** Without those two, nobody would know after a restart which ones still have to be revoked, and who may do it.
- **The stem is the first 32 characters of the hostname's SHA-256 in hex.** So no hostname is in a key's name. The provider can keep those names in its log.

The renewer writes all of one hostname in one request. The door reads `.crt` and `.key` and takes a pair only if key and certificate belong together, the certificate names exactly this one hostname, its date is good, its key is on P-384, and the next certificate of the chain has signed it. A chain of one is refused, because a browser does not know who signed it.

### 4. The door's rules and its key

The package `concourse/doorrules`:

- The ConfigMap `farcast-door-<app>` has one key, `rules.json`: `version` 1, `entrance_keys` (one or two public keys), and `hostnames`, each with its `kind`.
- The Secret `farcast-door-key-<app>` has one key, `door.key`: PKCS#8 PEM, ECDSA P-256. Its public half is in the route record.
- The reader is as strict as the route record's. A kind that is not open yet is refused as *later*, and the door keeps its last good rules.

**In P3 nothing uses the key or `entrance_keys`.** They are there so that a form, later, restarts nothing (ADR 0026 decision 15). The door checks its key and says so when it is damaged.

### 5. The status record of the renewer

The ConfigMap `farcast-system/farcast-certificates`, key `certificates.json`, package `concourse/certstatus`, at most 384 KiB. The renewer alone writes it. farcast reads it as the instance's reader, which may read no Secret, so everything that farcast says about a certificate is in here. **No text that the authority or DNS sent is in it.** What went wrong is one word of a closed list.

| Part | Holds |
|---|---|
| the record | the time of the last look; the revision and the account of the route record it works with; the last `rekey` number; the times of the last hour's orders |
| `hostnames` | for each open one: the application it leads to; its state, the problem, and when the renewer goes on; what DNS shows and since when both records are right; when the certificate begins, ends and is renewed, and its serial number; how long its pauses have become, why the last order failed and until when it waits; the orders of this day; how many certificates still wait to be revoked; while a pair from before a `rekey` is in use, since when that is known, when the hostname last waited for its turn, and when the pair is taken away. One that was closed today stays with the number of its orders, so that closing and opening it gives no new ones |
| `applications` | for each one that the renewer looks after, also after it was closed: when the last certificate made for it ends, and which closed hostnames still have something to revoke, and the revision with which its Secret was last read. When that one is behind the record's, nobody knows yet what is left there. A closed one stays then, for 100 days if nothing is known about it at all, because every certificate has ended by that time |

- The states: `good`, `waiting_for_dns`, `settling`, `waiting_for_turn`, `ordering`, `waiting_to_retry`, `closed`.
- It is written when something has changed, and every 10 minutes in any case. So farcast may say after 30 minutes that the renewer is silent.
- **The first `publish add` makes it, empty, before the renewer gets its rights.** It is created and never applied, so what the renewer wrote is never overwritten. `farcast kernel deploy` makes only the two records that TechnoCore needs, and an instance that publishes nothing has no third one. The renewer has the right to change it and none to create one. If it is missing on an instance that publishes something, `world` and `publish check` say so, and `publish add` and `redeploy` make it again.
- **Without a readable record nothing is ordered. A pair from before a rekey is still taken away after its hour,** and old certificates are still revoked. So `publish rekey` looks first whether the record is there, and makes it again if not. Otherwise the site would close after an hour with nobody ordering a new certificate.
- **A damaged one, or an empty one beside a Secret that already holds a pair, does not give new orders away:** the renewer replaces it, and each hostname has one order left for today. Otherwise a renewer that crashes in a circle would order every minute until the authority blocks the account.

### 6. One reader for DNS

The entrance, the renewer and farcast look for the same two records, so they use one package, `concourse/dnsrecords`. It imports neither TLS nor HTTP nor certificates.

- **`TXT` at `_validation-persist.<hostname>`:** `pki.goog; accounturi=<account>`. Read from [Google's page](https://developers.google.com/public-key-infrastructure/updates/september2026-dns-persist-01), checked on 2026-12-23. `policy=wildcard` makes it wrong for us, and so does a `persistUntil` that has passed.
- **`CAA`:** `0 issue "pki.goog; accounturi=<account>"`. It is right only if there is at least one such record and **no other** `issue` that allows anybody. An `issuewild` must be absent, empty or the same. A critical property we do not know makes it wrong.
- **The `CAA` records of a name are those at the end of its aliases.** If there are none, it climbs from the name that was asked, one level at a time, and stops at the first level that has one (RFC 8659).
- Tags, parameter names and the authority's name are compared without regard to upper and lower case, and spaces around them do not count. The account is compared byte for byte. A parameter that comes twice is wrong. If there is a `validationmethods`, it must allow `dns-persist-01`.
- One right `TXT` record is enough, and those for other authorities are ignored. If another one names our account with `policy=wildcard`, `publish check` says so.
- **"No such record" and "no answer" are never the same.** An empty answer or *no such name* means: go one level up. A timeout, a refusal or a server's failure means: we do not know. Then the entrance keeps what it saw last, and a route it has never seen the record for stays closed. The renewer orders nothing.

The answers are not signed. Whoever controls the cluster's DNS controls what the parts see. The authority looks for itself, and that is what really counts.

## The app's door

One process, Go's own library, no other module.

**What it is given** is fixed since P1 ([`planck/translate/door.go`](../../planck/translate/door.go)): `serve` with five flags, `FARCAST_POD_IP`, three folders, and `ready` with none. **It ignores a flag that it does not know, and says so in its log.** `run` from a newer farcast starts the older door that the record names, and a door that ended over a new flag would close the site.

**Connections**

- TLS 1.3 only, HTTP/1.1 and HTTP/2, no session tickets. With a ticket a browser could come back to a hostname that is closed by now.
- **At most 64, and 8 requests at once on each. A new visitor always has a chance of a place.** When all are taken, one of those that are older than 300 ms [guess] goes: the one whose visitor the door has been waiting for longest. The door waits for a visitor who has not finished the handshake, who has no request under way, or who has not taken a piece of an answer for a tenth of a second [guess]. The door cannot tell whether that is the visitor or the entrance's speed limit, so both count. When it waits for nobody, the oldest goes. When all came within the last 300 ms, lots are drawn, and the new one takes part.
  - The ADR spared every connection with a request. In a test, strangers from two addresses held all 64 places that way for almost nothing: they asked for a small page, and did not take it. No honest visitor got in. Each other reason to spare a connection for good could be used in the same way: take each piece a little late, or ask again and again for a slow page.
  - Without the 300 ms, strangers who come back at once push out everybody who is still saying hello. With them and without the lots, 64 connections in one burst every 300 ms close the site. Both were tried.
  - **The price:** while a site is full, a long download or an event stream can be ended in the middle. And whoever opens many hundred connections a second still takes most of the chances. The lots only make that a matter of how many, and not of who is first.
- **A connection from the Pod's own address is closed at once and not counted.** Only the readiness check comes from there. Counted, it would take a place every 5 seconds.
- 10 seconds for the handshake [guess], and with HTTP/1 for the headers. 60 seconds idle [guess]. With HTTP/2 those 60 seconds are also the time for a request's headers, because Go has no other limit there. Such a connection counts as one the door waits for.
- **A visitor who sends more than 32 KiB while the line takes nothing is ended.** Go answers every PING of HTTP/2 and keeps up to 10,000 of those answers for each connection.
- An answer of which nothing is taken for 10 seconds ends, also one that the door gives by itself. This needs two guards: one for each HTTP/2 stream, and one below TLS for a connection that stops reading altogether.
- **The browser's order of what is urgent is ignored,** so all answers on a connection move forward together. Since Go 1.27 a less urgent one would wait for the others, and on a slow line that ends it after 10 seconds, although the visitor reads all the time.
- An answer in which the application falls silent for 60 seconds ends [guess]. Otherwise 64 endless answers close the site.

**Memory**

- At most 64 KiB ahead on a connection, and HTTP/2 frames of at most 16 KiB. Go's default frame is 1 MiB, and Go takes that memory before it looks at the window.
- 16 KiB for the headers of a request, 16 KiB for the table in which HTTP/2 remembers headers, and 16 KiB in at most 100 lines for those of an answer. Go needs some hundred bytes for each line, however short. HTTP/2 does not count headers in its windows, and with Go's default one address could fill the container.
- The operating system's part is bounded too, because it counts against the container: 16 and 64 KiB for a visitor's connection, 8 and 16 KiB for one to the application. It may take twice that.
- **Measured on one Mac on 2026-12-25:** 64 connections with 8 answers each that nobody reads needed 35 to 55 MiB, with the visitors and the application inside the same process. In a container on Linux it is not measured yet (P3.5).

**The order of the rules for a request of kind `pages`**

1. `Host` is the greeting's hostname and is in the rules **now**, or 421. This is asked at every request, so a closed hostname ends on open connections too.
2. `GET` or `HEAD`, or 405. A body, an upgrade, or an address with a space, a control character, `#` or a byte outside ASCII: 400. HTTP/2 can carry `/?x HTTP/1.0`, and in the line that the application gets this would be an address and a version. **Any refusal of an HTTP/1 request that announced a body ends the connection** and does not wait for the body.
3. A path under `/.well-known/acme-challenge/` or `/.well-known/pki-validation/`: 404. The path is compared decoded and cleaned.
4. A request for a service-worker script: 403.
5. A new request goes to the application: the path and the query byte for byte as they came (one exception: a path that begins with `//` and has a character in it that belongs behind a percent sign is written anew by Go), the hostname, `Accept`, `Accept-Encoding`, `Range`, `If-Range`, `If-None-Match`, `If-Modified-Since`, `If-Match`, `If-Unmodified-Since`, and `Farcast-Public: 1`. Nothing else, and nothing in a header's place that the visitor chose.
6. No answer within 5 seconds, or one that is not HTTP: FarCast's page, 503.

**Every request gets a connection of its own to the application, and it is never used again.** When the visitor leaves, the attempt to connect ends too. An application that sends more than it announced leaves the rest on the line. A body for `HEAD` is a common mistake. On a connection that is used again, the next visitor gets that rest as an answer, and the visitor before could choose what is in it. In a test, 216 of 1,500 honest visitors got a stranger's page that way. **It is also ended the hard way,** without the minute that Linux keeps a port after an ordinary end. Otherwise a visitor who asks and cancels 500 times a second uses up all ports.

**The answer: only known headers pass.** The ADR lists headers that are taken away, and asks in its tests that *no answer header outside the rules reaches a visitor*. A list of what passes gives both, and it also stops a header that browsers learn next year. These pass: `Content-Type`, `Content-Length`, `Content-Encoding`, `Content-Language`, `Content-Range`, `Content-Disposition`, `Accept-Ranges`, `ETag`, `Last-Modified`, `Cache-Control`, `Vary`, `Location`, `Retry-After`, `Content-Security-Policy`, `X-Content-Type-Options`, `X-Frame-Options`, `X-Robots-Tag`, `Referrer-Policy`, `Permissions-Policy`, `Cross-Origin-Opener-Policy`, `Cross-Origin-Embedder-Policy`, `Cross-Origin-Resource-Policy`. No trailer passes. `Date` is the door's own, because its clock is the one that counts.

- **An application's own `X-` header, `Link`, `Refresh`, `WWW-Authenticate` and `Access-Control-Allow-Origin` do not pass.** [What a website must do](../../manifest/docs/website.md) will say so.
- From the application's own content policy the door takes `report-uri` and `report-to`, in any spelling and in each policy of a list.
- **An answer without a `Content-Type` stays without one.** Go would guess. A browser guesses too, and a stranger's plain text could become a page whose scripts run. So the door adds `X-Content-Type-Options: nosniff` there. An empty type, or one that no browser takes for a type, counts as none. It does not when the browser asks for a script or a style, because the browser would then use none without a type.
- **An answer with 204, 205 or 304 has no body,** whatever the application sends behind it. Behind such an answer a browser takes what comes next for the next answer.
- The door's own content policy: `default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'; webrtc 'block'`. Whether every browser honours the last part is not known [inf].
- `Strict-Transport-Security: max-age=86400` [guess], without subdomains.
- **Keeping a page:** `max-age` is cut to one hour [guess] and never raised. `Expires` is turned into a `max-age`. `s-maxage`, `immutable`, `stale-while-revalidate` and `stale-if-error` go. `no-store` and `no-cache` stay. Without any instruction it is `no-cache`.
- **A redirect** to one of this door's own hostnames becomes `https` without a port. One that leads elsewhere passes. One that starts with `http:` or `//` and whose hostname cannot be read, or has a `%` or a letter outside ASCII in it, is dropped. A browser could read this door's own hostname out of it.
- If the application breaks off in the middle, the visitor's connection breaks off too. A short answer never looks complete.

**Files.** Rules every 5 seconds, certificates and key every 60. A damaged file changes nothing. The log says it when it begins, when the number of damaged ones changes, and when it is over. A certificate that has ended is treated as none. A pair that is gone is forgotten.

**`ready`** prints nothing. It asks the door's port and port 8080 at the Pod's address, 2 seconds in all.

**The end.** 5 seconds after Kubernetes says stop, the door asks browsers to open a new connection and gives answers under way 35 seconds.

**The log** has counts and conditions, at most one line a minute for refused connections, and never an address, a hostname, a path or a text from outside. **What Go itself wants to write goes into a counter,** in all three programs: its server writes callers' addresses, and its HTTP client writes up to 4 KB of what the application said into the standard logger. The log then gets one fixed sentence at the first of them, the second, the fourth, the eighth and so on.

## The visitors' entrance

**The code that touches visitors is a package of its own** and imports no TLS, HTTP or certificate library, not even through the route record or the lease. The program translates both into plain tables. A test reads the import list.

**What it is given:** `serve --listen=:8443 --listen-plain=:8080 --lease=<folder> --routes=<folder>`, `meter --lease=<folder>`, and `ready` with none. In the lease's folder are `tls.crt`, `tls.key` and `technocore.crt`. **`ready` asks the program at port 10448 of the Pod's own machine,** which no NetworkPolicy opens. The container has 256 MiB for `serve` [guess], of which Go uses 112 before it begins to save. What the system holds for 512 visitors and their doors is on top of that.

**Ports.** The program has no right to a port below 1024, so it listens on 8443 and 8080, and its Service leads 443 and 80 there. A NetworkPolicy names the Pod's ports, so it says 8443 and 8080. Only this Pod's own 8080 is meant. The entrance has no way to an application's 8080.

**The greeting** (package `concourse/greeting`): at most 16 KiB with everything around it, within 5 seconds. It is read as Go's TLS library reads it, or more strictly, never more loosely. Otherwise the entrance and the door could read two hostnames out of one greeting. A test gives the same greetings to both.

- Refused: no hostname, two, one with capital letters or a last dot, `acme-tls/1` or `farcast-count/1` anywhere in the list of protocols, an extension that comes twice, anything behind the greeting in the same record. An internet address in place of a name is read like a name, as Go does it, and leads nowhere: no route has one.
- **An encrypted-hostname extension is ignored,** because ordinary browsers send an empty one [inf]. The outer name counts, and a real encrypted one leads nowhere.
- **A refused visitor gets nothing, only the end of the connection.** Even an error message would cost some of the budget.

**A visitor comes in** if the lease is open, the hostname is in the table and its `CAA` record was seen. The entrance looks for that record again every 3 minutes, every 30 seconds while it is wrong or DNS is silent, and every 3 seconds as long as DNS has not answered once [guess, all]. It closes the hostname when the record is gone or names another account (ADR 0026, decision 5). **One wrong answer closes nothing by itself.** While a zone is being changed, one of its servers may give an empty answer, and a server on the way may repeat it for as long as the zone allows. So a hostname closes when the answer is still wrong after that time, but not before a minute and not later than an hour. The time that a top-level name such as `one` allows does not count, because it is a day or more there. A new account in the route record closes at once what DNS does not name yet. The entrance then tries the application's Service, and after it the second one, up to 10 seconds, one second for each try. The second Service has no address of its own and lists every Pod, so all of them are tried. It keeps a Service's address for a minute and a failure for a second, so that strangers cannot cause one question to DNS each. Once a door has accepted the connection there is no second try, so nothing is ever sent twice.

**Limits** [guess, all]: 512 connections in total, 2 minutes without a byte in either direction, 16 seconds for one piece that a visitor does not take. Waiting for our own speed limit does not count as the visitor's delay.
- **When full, a new visitor always has a chance of a place, as at the door.** For who goes, waiting for our own speed limit counts as idle. Among those that are older than 300 ms [guess], the first to go is one whose door has said everything, then the one that has waited longest for its greeting, then the one that has been idle longest. When all came within the last 300 ms, lots are drawn.
- **16 for each address,** a quarter of what one door has. A whole office can stand behind one address, so the 17th is not refused: it takes the place of another one of the same address, by the same rule.
- Its connections to a door are ended the hard way too, or a stranger who only opens and closes uses up the ports to that door. On the visitor's side that would throw away what is still on its way. So there the entrance says that it has finished, and gives the visitor up to a minute to take the last of it and to end. Only then does it end the hard way. When the visitor's side ends, both do. The entrance keeps no half-open connection.

**Speed.** One measure for all and one for each address, half of the total [guess], in the lease's own way of counting. Each begins empty and holds a quarter of a second. **A piece is sent when everything before it is paid for,** so it may be larger than what a measure can save up, and at most one piece is ahead of its payment. While a piece waits for the measure of all, it keeps its turn at the measure of its address. So one address has one piece in the line for all, however many connections it has. A turn is worth 2 KiB: a large piece needs several, so it does not hold up others for longer than a small one does. The turn comes before the connection to the door, so strangers cannot make the entrance open more of those than the speed allows. What was booked and then not sent is given back. **The kernel excuses at most one second's worth** (ADR 0026, *Phases*, P3).

**Every byte is taken from the lease before it is sent,** in both directions, the greeting and the answers on port 80 included.
- The lease adds 4% for the headers of packets. That is right for large ones only, and the visitor chooses how large they are. So the entrance adds 100 bytes for each piece, 500 for each connection and each attempt to reach a door, and 66 for each packet when the visitor allows only small ones [guess, all].
- The separate meter may not see that part: Linux counts a large block before the network card cuts it into packets, with the header of one [inf]. P4 compares both counts with the bill, also for a visitor who allows only small packets.

**The ports are open only while the lease still allows 32 KiB** [guess]. Below that, or without a lease, both are closed and all connections end. Otherwise visitors would come in and get nothing.

**A changed record.** The file is read every 5 seconds.
- A hostname that is gone: its connections end now.
- A hostname that leads to another application or origin: a connection ends when it is quiet, or after a minute.
- A changed key, kind or speed: nothing happens to connections.
- A record that cannot be read: the last good one stays. A program that just started has none and serves nothing.
- **The revision that the entrance reports is the one whose effect is complete.** So when `publish rm` reads it, the connections of that hostname have ended. A hostname that leads elsewhere now can hold the number back for a minute.

**Port 80.** 404 for the two paths of the authorities, on every name. A redirect to `https` for a hostname that is open, with the hostname from our own table. Anything else is closed. The path is compared decoded and cleaned, and a request that names a whole address in its first line is refused.

**`ready`** says yes when the entrance has held a lease once and every one of its hostnames is open, or 3 minutes after its start, and then for good.
- With an earlier yes, an update would close the site until the new Pod has its first lease.
- With only a lease as the yes, `redeploy` would wait for ever on a site that is resting.
- With a yes that is taken back, the balancer would need seconds to find the Pod again [inf].
- If one hostname is still closed for the new Pod, the old one may still serve it, and may have the better answer from DNS.

**The separate meter** reads `/proc/net/dev`, adds up what every interface but the loopback has sent, and answers TechnoCore. A file it cannot read is an error, never a zero and never the last number. It goes on for 50 seconds after Kubernetes says stop, a little longer than the entrance beside it. There is no second source, because a change between two could make the number fall. The first walk looks whether Autopilot lets a container read it.

**The end.** The entrance goes on for 10 seconds while the balancer notices, then ends connections when they are quiet, all after 45. So its Pod needs a grace period of 60 seconds. The lease's port and the meter answer until the last one has ended.

## The certificate renewer

It looks every 60 seconds and keeps nothing on a disk. What it must not forget is in the Secrets and in its status record.

- It reads the route record and its account key as mounted files. At the cluster's API it may read and change the certificate Secret of each published application, and its own status record. Each right names one object. **It can create, list and delete nothing.**
- **A certificate is due** when there is none, when it is damaged, when less than a third of its time is left, when another account obtained it, or when its `rekey` number is lower than the record's.
- **It orders only when `CAA` and `TXT` are both right at that moment,** by an answer that is at most 30 seconds old. The `A` record is `publish check`'s work, not the renewer's.
- **An attempt is written into the status just before the order,** after the authority's directory was fetched, so that a closed way out costs no attempt. If that write fails, or somebody else has written in the meantime, it does not order. An order that the authority never accepted does not count for the day.
- **At most 6 orders a day for a hostname, and 80 an hour in all** [guess]. A `rekey` needs one for each of up to 64 hostnames, and none of them may wait longer than the hour below.
- After it first sees both records it waits 5 minutes [guess], because the authority may still see the old ones. After a failure it waits 10 minutes, then 1 hour, 3 hours, 8 hours, and then a day. Five orders spread over half a day that way, and the sixth is for the next rule. When the authority asks for a longer pause, the hostname waits that long, a day at the most, and 3 hours [guess] when it has no certificate now. When the way to the authority was closed and it never accepted the order, an hour is the longest. That costs no order. A new revision of the route record or a change in DNS ends the waiting, but not the count.
  - While a pair is there that will go, at its end or an hour after a `rekey`, no waiting is longer than half of the time that is left, or 10 minutes, whatever the authority asks for. **Only one order a day comes sooner that way.** Each such order is missing after the pair has gone, and that is when the site is closed. So the pauses of 1, 3 and 8 hours still follow, and the last order of the day is left for when somebody has repaired something. When no order may come sooner any more, the next one comes an hour after the pair has gone, at the latest. A new `rekey` begins the count of failures again.
  - Tried with troubles of 10 minutes to 10 hours that begin with a `rekey`: up to 30 minutes close nothing. A longer one closes the site for at most two and a half times as long as it lasted. That is on a day without an earlier order. When the hostname had one that day, a trouble of 12 to 30 minutes already closes it, mostly for about 10 minutes.
- **Hostnames that failed least come first,** so one that always fails cannot hold up the others. Among them, the one whose old pair has waited longest since a `rekey` comes first. One look begins no new order after 10 minutes [guess], because the next look starts with what must not wait. When the authority asks for a pause, all orders rest, 10 minutes at the most [guess]. **What it says to a revocation holds up revocations alone,** and one look spends at most 5 minutes [guess] on those, because the orders come after them.
- **It keeps the order's address from the first answer.** The library loses a certificate that was already issued when the authority's last answer leaves out a header (tried on 2026-12-25). So the package `concourse/order` takes only the signing of requests from the library, and follows the order itself. One order has 10 minutes in all [guess]. While the authority looks at the hostname, a lost answer is asked for again for 30 seconds, because the order is there and counts.
- **The certificate is checked before it is written:** what the door checks, that each certificate of the chain signed the one before it, and that the status record can describe it. For an authority that browsers accept, also up to a root that they know. A chain that fails never replaces a pair that is still good.
- The record is read again before the write: the hostname must still lead to the same application. The write names the version it read. If it fails, the renewer keeps the certificate in its memory and writes the same one at the next look. It never orders a second one for that. Whatever pair stood there goes into the list of earlier ones.
- **Only one renewer runs at a time.** Its Deployment ends the old Pod before it starts the new one. After Kubernetes says stop, an order that has begun gets a minute, and its certificate 20 seconds more to be written, so its Pod needs a grace period of 90 seconds.
- A pair whose hostname is closed, while its application keeps another one, is taken out of the Secret. Its certificate stays in the list until it ends.

**Rekey: the new certificate first, and then the old ones are revoked.** The other order would leave the site without a valid certificate whenever the authority says no.
- It revokes every certificate in the Secret that was made under a lower number, those of closed hostnames too, 10 minutes after the new pair was **written**. The doors need that time to take it. It takes one out of the list only when the authority has said yes, or that it was revoked already.
- **It does not wait for ever.** An hour [guess] after the renewer saw the number, a hostname without a new certificate loses the old pair, and it closes. A key that has leaked is worse than a closed site, and the operator has said that it leaked.
  - The hour is counted for each hostname. It ends between two looks, so up to 20 minutes later when an order is under way.
  - A hostname that had to wait until others had their turn gets 30 minutes [guess] from then on, but at most 2 hours more in all. What goes wrong once in a long queue, one lost answer or a new start of the program, therefore closes nobody.
  - A second `rekey` in between does not begin the hour again. If the first key leaked, it is still out there. A pair that the first one has already replaced gets a whole hour of its own.
  - A new pair that cannot be written is no new pair, and the hour goes on.
- An application stays in the status record until everything in it is revoked, also when none of its hostnames is open any more. The renewer has the list in its memory too, for when the record is damaged. Only when the record is lost and the program starts again at the same time can a closed application be forgotten. The log says so when the record was damaged. One that somebody has emptied looks like a new one.
- **Every write of the record is true at that moment,** also one in the middle of a look, before an order.
- For each hostname the Secret keeps the last 20 certificates that may still be revoked. When there are more, the oldest from after the last `rekey` is forgotten, and the log says so.
- After `rekey --account` the new account signs the revocation, once its own order for that hostname has succeeded (RFC 8555, section 7.6). Whether Google accepts that is a question for the free test. A certificate from another authority, staging before production, is dropped from the list and never sent.
- **What the new account cannot show, it cannot revoke:** certificates of a hostname that is closed. `rekey --account` closes the old account at once, so it was to revoke those **with the old account, before it closes it** (P3.9). Without that they stay good until they end. *(2026-12-26: `rekey --account` does not do it, because farcast would have to read the Secrets with the sites' keys. Its question says how many there are and until when, and that a plain `rekey` first is the other way. [The command's design](concourse-publish-design.md), What this changes, 3.)*
- `publish rm` writes the route first. Then it waits up to 5 minutes [guess] until the status record has the new revision, **the application's entry has it too or is gone**, and nothing of that hostname is left to revoke. The Secret, the right to it and the renewer stay until then. **The Secret goes before the right to it:** the renewer knows that nothing is left in a Secret that is gone, and knows nothing about one that it may not read. If the time is up, it says which certificates stay valid until when.
- **`publish rekey` refuses to go from `google` to `google-staging`.** Certificates that browsers accept would stay out there, and the test side does not know them.

**Everywhere:**
- **What the authority or DNS says never reaches the log or the status.** The library's errors hold such text, so they are turned into codes first.
- **The form of the `TXT` record can still change:** Google calls the method new, and the standard behind it is a draft. A refusal with both records right may mean that. `publish check` then says so, and that a newer farcast may be needed. A record in a new form can stand beside the old one.
- It reaches the authority through FatLine, which lets it reach that one host. A new entry there takes about a minute and a half to work. Until then the renewer says that it waits, and counts no attempt.
- It writes under its own name, `concourse-renewer`. TechnoCore's client for the cluster gets a way to say so.

**Its way to the cluster's API is not proven.** A NetworkPolicy cannot name the API server. The rule allows port 443 at private addresses only [inf], and P4 checks it. Allowing 443 everywhere would open a way around FatLine.

## The objects in the cluster

A new package, `concourse/deploy`, renders them, and only farcast imports it. An application's own objects stay in `planck/translate`.

In `farcast-system`, beside what P2 has:

| Object | Holds | Notes |
|---|---|---|
| Secret `technocore-concourse` | TechnoCore's lease key, both certificates it accepts | the name is fixed since P2 |
| Secrets `concourse-entrance-lease`, `concourse-meter-lease` | each part's own lease key | two Secrets, because the entrance must not read the meter's |
| Secret `concourse-entrance-line` | the entrance's key for the counting line | made once. `redeploy` never changes it |
| Secret `concourse-renewer-account` | the account key | written by farcast alone |
| Secret `concourse-renewer-egress` | the renewer's own FatLine credential | |
| Deployment, Service, NetworkPolicy `concourse-entrance` | the entrance and the meter | tier `public` |
| Deployment, ServiceAccount, Role, RoleBinding, NetworkPolicy `concourse-renewer` | | tier `system` |

- **An application's Pod with a door gets a label for it,** `farcast.sofmon.com/door: "true"`. The entrance's way out leads to Pods with that label, on 10443, in namespaces that FarCast manages. It never changes, so two machines cannot overwrite each other's rule.
- The renewer's right to a certificate is a Role and a RoleBinding for each application, `farcast-certificate-<app>`. One shared list would be overwritten by the machine that knows fewer applications.
- **Both Deployments always say how many copies.** For the entrance farcast reads the number first and writes 0 or 1. For the renewer it is 1 from the first `publish add` on, already before the route is in the record, and 0 again only after the last `publish rm`, once the status record shows nothing left to revoke. If farcast once wrote 0 and later left the number out, Kubernetes would start one copy.
- No Pod here has a disruption budget. With one copy it only delays each update of a machine by up to an hour, and then Google removes the Pod all the same ([its page](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/cluster-upgrades-autopilot), read 2026-12-25).
- **The policies.** Visitors reach the entrance from any address on two ports. TechnoCore's Pod alone reaches ports 10446 and 10447. The entrance reaches DNS and the doors, and nothing else: no internet, no cluster API. The renewer reaches DNS, FatLine and the cluster API. A policy has no name for the API, so that last rule opens port 443 at private addresses.
- **The renewer's rights** are to read and change two kinds of object, each by its name: its status record, and one Secret for each published application. It can create, list and delete nothing.
- **Whoever writes new lease keys also raises the record's `replaced`.** The entrance and the meter read their keys once, when they start.
- **A Git credential cannot take the name of one of these Secrets.** `git-credential set` refuses every name that begins with `concourse-` or `farcast-certificate-`, and `technocore-concourse`.

**What Google's balancer reads from the Service.** Read on 2026-12-25 in Google's documentation and in the public source of its controller, and tried in P4:

| What | How it behaves |
|---|---|
| The class `networking.gke.io/l4-regional-external` | needs GKE 1.33.1, and cannot be added or changed later. It is there from the first write |
| The annotation for the cheaper network, `Standard` | the reserved address must be of the same kind, or the controller refuses. A word it does not know means the dearer network, without an error |
| The annotation with the address's name | **a name that is not found is no error. The controller takes another address,** and the site's DNS would lead nowhere. So the Service also says the address itself, which the controller uses next, and `publish` compares the address that the Service got with the record's |
| `externalTrafficPolicy: Local` | the balancer asks each machine every 3 seconds and takes one out after 2 bad answers. The entrance goes on for 10 seconds after it is told to stop, so that is enough |
| The type goes back to `ClusterIP` | the controller deletes the balancer, its check and its firewall rule, and never a reserved address |

**Not found on any page, so P4 looks:** whether the cheaper network and this class work together, whether a policy lets the kubelet's and the balancer's checks through, what a changed policy does to open connections, whether the rule for the cluster API is right, and whether a new cluster allows a memory limit above the request.

**New lease keys at `redeploy` must not close the site.** *Built on 2026-12-25 (P3.6b).* Until then TechnoCore knew one set of keys. From the moment it read the new ones, the entrance that was still running was a stranger to it: it got no new lease, and its meter counted as silent. If the command stopped there, the site closed after ten minutes and only `publish budget` opened it again. If all went well, the old entrance still had at least two minutes of its lease, and a new machine can take longer.

So **it keeps the last complete set of keys in memory, and goes on with it for a Pod that it knows already and that does not know the new set.** Such a Pod is asked, gets new leases and gives its last one back as before, until it is gone. TechnoCore's Secret is written first. A Pod that has never answered is asked with the new set alone.

**What is left**, and what `redeploy` does about it in P3.10:

- **This is in memory only.** A TechnoCore that starts again between the new keys and the new entrance knows only the new ones. Then visitors get nothing after two to five minutes, and after ten the site is closed. So `redeploy` does not start TechnoCore again in between.
- **The new entrance must not start before TechnoCore has the new keys,** which need about a minute to arrive there. Until then the new Pod is a stranger, and each look counts its meter as silent: 30 to 120 seconds at each `redeploy`, of the ten minutes that a day allows. Visitors notice nothing, because the old Pod goes on. But about ten of them in one day would close the site. So `redeploy` waits until TechnoCore says that it has the new set. For that, TechnoCore will publish a hash of the three certificates, never of a key.

**A second change there:** TechnoCore reports the lowest revision of all entrances, and left out one that is ending. But that one still carries visitors for up to 45 seconds, and `publish rm` would have said too early that a hostname's connections have ended. Now it leaves out only one that is still there after its time. It also writes its checkpoint at once when one of the two revisions changes, and publishes the counts of connections and refusals.

## `farcast publish`

The order of the writes is in ADR 0026, decision 1. What is added here:

**The first `publish add` has two halves,** like `install`:
1. It draws a name for the address, saves it in this machine's instance record, and shows a block for Cloud Shell. The block reserves the address, turns on Google's certificate service and gives the instance's writer the one role. It prints `a1 <address> <name>`, which is short enough for any window. The name is last, so a line that was copied without its end is refused.
2. The operator gives the line back, at the prompt or with `--address-line`. farcast saves it in the same place at once, because the address costs money already. Then come the plan, the question and the writes.

**The two blocks as built** *(P3.8, 2026-12-25, offline: against a pretended `gcloud`, never against Google)*:

- **The first** asks, then turns on the two services, gives the role, looks whether an address with this name is there, and reserves it if not. The address comes last, because it alone costs money, from that moment on and not from the pasted line. The question says so. Only when nothing was refused does it print the line. It can be pasted again after every failure, and prints the same line again if that one got lost. It stops at an address of the dearer network or an internal one, because it did not make that one.
- **The second gives the address back.** It looks first where every name leads that the instance ever opened, and stops while one still leads to this address: whoever gets it next would get its visitors. It also keeps an address that is still in use, that has another number than ours, or that is not of our kind.
- **A name that cannot be looked up keeps the address too.** The block asks with Python, which Cloud Shell has, because `getent` ends the same way for a name that does not exist and for a server that is silent. farcast asks the names' own servers as well before it prints the block, but at `release` the block is the last guard: the records often still stand then.
- **That there is no address must be said by Google, about this very name.** `gcloud`'s list is no proof: when Google refuses it, `gcloud` prints a warning and an empty list, and ends as if all were well. So the block uses `describe`. The first version trusted the list, and a reviewer showed that it said "complete" while the address was still held.
- **The second block also works with less.** Where the names are not known, its question says that nobody looked. Where the number is not known, because the first block's line never came back, it goes by the drawn name. `release` prints it in that case too (P3.10): otherwise nothing would ever name an address that still costs money.
- **`release` and `install --abandon` take the role back** only on an instance that was shown the first block. For that the instance's record on this machine needs a mark, which P3.9 writes.
- **For the walk to look at:** that a new address shows its number in the list at once, that the words of `describe` for a missing address are the ones we look for, what the block says under a wrong Google account, and that the lookup with Python works in Cloud Shell.

**This happens again at every `publish add` on a record without a route.** After the address was given back, it can belong to somebody else, and nothing in the record can know that. The block uses the same name, so it prints the same address as long as it is still held. If it prints another one, farcast replaces it, empties `former`, and prints every DNS record again.

With `--plan` and no address yet, the plan is blocked, and names that one step.

- **It reads as the instance's reader** and writes as the writer after the yes. `add`, `budget` and `rekey` refuse `--yes`, and no text offers it for them. `rm` accepts it, because it only closes something (ADR 0026, decision 1).
- After the yes it reads the record, the checkpoint and the application again. A difference ends the run.
- **The record is written twice at the first publish:** first the shared values without a route, the address, the account, the entrance's key, the door's image, the budget and the speed, and at the very end the route. A second machine that does the same at the same time is refused at its first write, before it has replaced anybody's keys. A later run uses the values that are there. The door's rules are written at the version that was read, and `add` only adds to them.
- The first `add` does not wait for the entrance before it writes the route, because without a route there is no lease and the wait would always fail. It waits afterwards, **up to 8 minutes [guess], not the 3 of other commands,** because an entrance without a lease is ready only after 3. A wait that fails does not skip the parts that come after it.
- **What cannot be undone is refused before it is written:** the kernel uses a raise of the budget only once, also when the site cannot open.
- The one-time secret from Google is used in the next call and never stored or printed. The account key is on the operator's machine, beside the instance's authority.
- A second application keeps the image of the door that the record names. Only `redeploy` changes that image, for all of them.

**`publish rm` works towards a state and does not only act on an entry.** If it is stopped halfway, a second run finds what is left and finishes it, also when the record no longer has the hostname. The same command cleans up after a first `add` that was stopped. Tests stop it after each write.
- After the last route: the entrance goes to 0 copies, its Service gives up the balancer, and **the renewer goes to 0 copies too,** because it has nothing left to renew and costs $1.85 a month. Certificates are not revoked, except where a rekey is still open. Their keys are deleted.
- While other routes stay, it waits until the entrance says that the connections of that hostname have ended, for 5 minutes at most [guess]. **It waits only for an entrance that runs and a checkpoint that is fresh,** and it goes on in any case. A flood has stopped the entrance, and `rm` is how a flood is ended.

**`publish check`** writes nothing. It says from where it looked, because DNS can look different to a visitor.

**`redeploy`** on an instance that never published changes nothing but the two certificates of the tunnel. On one that has, it also updates the entrance, the meter, the renewer and every door, raises `replaced`, and leaves stopped what is stopped.
- **It writes the record first,** the door's new image and the new `replaced` in one write, and the Pods after it. In the other order, a `redeploy` that stops halfway leaves the old image in the record, and the next `run` puts the old door back without a word.
- It reads the record as the reader. Where no reader may, the plan says that the record was not read, and the writer reads it after the yes.
- **A record that cannot be read never stops the tunnel's part.** FatLine, Shrike and the certificates are updated, Concourse is left alone, and the command says so and ends with an error.

**What it costs is counted** once something is public: the entrance, the meter and the renewer join the instance's floor.

**`world`** gets schema 4: a part *Concourse*, what is public, and warnings when the site is closed or resting, when a certificate is near its end, when a door is older than this farcast, and when the total is over the limit. The Mac app changes with it.

**`release`** names a public site in its question, takes the role back in its teardown block, and prints the block that gives the address back. For that it reads the record **before** the question, and saves the address, its name and every open and former hostname on this machine before the first delete. A second run then prints the same block, when there is no cluster left to ask. If the record cannot be read, the question says so, and the block says that the hostnames could not be checked.

## What this changes in the ADR

Each is a detail that came up when both sides were written down. They are marked in the ADR when their step is built.

1. **Answers: a list of what passes** instead of a list of what is taken away (decision 5).
2. **Rekey gets the new certificate first** and revokes after it (decision 8 says revoke, then renew).
3. **The renewer needs `CAA` and `TXT`, not `A`** (decision 8 says it orders after it sees "them").
4. **The renewer stops with the last route** (decision 9 does not mention it).
5. **The route record holds six more values** (decision 2), and the first publish writes it twice.
6. **When the door is full, a request under way does not protect a connection** (decision 5), **and neither the door nor the entrance ever refuses a new visitor because all are busy** (decisions 4 and 5). Nobody loses a place in the first 300 ms, and lots are drawn when all came within that time. The ADR's rule was a way to close a site for almost nothing.
7. **The paste that reserves the address comes back** when a site is opened again after the last `publish rm` (decision 9 says once for each instance).
8. **In P3 `rekey` renews certificates only** (decisions 8 and 15 give it the counting line's keys too). Nothing uses those yet. The step that builds `form` adds them, and makes all of them new before the first form opens.
9. **The renewer places up to 80 orders an hour,** and a rekey takes the old pair away after an hour in any case (decision 8 has no number and no end).

## Steps

Each step is whole: code, tests, documents, reviewed, and it leaves the repository working. None needs a cloud.

| Step | What | Needs | State |
|---|---|---|---|
| **P3.1** | the shared formats: route record, `authority`, `sitecert`, `doorrules`, `certstatus`; the renderers of the door's Secret and rules; the door's label and the annotation | | built 2026-12-25 |
| **P3.2** | the app's door | P3.1 | built and reviewed 2026-12-25 |
| **P3.3** | `dnsrecords`, the greeting, the meter, the visitors' entrance | P3.1 | built and reviewed 2026-12-25 |
| **P3.4** | the renewer, with an authority for tests that speaks the real protocol | P3.1, P3.3's `dnsrecords` | built 2026-12-25, reviewed twice, and then the repairs of the second review |
| **P3.5** | the three images in the release tool, the carried parts and `check.sh` | P3.2 to P3.4 | built 2026-12-25 |
| **P3.6** | `concourse/deploy`, with the policy that lets only TechnoCore's Pod reach ports 10446 and 10447, and a test of everything against a real API server | P3.5 | built 2026-12-25. The test for a real API server is written and has not run |
| **P3.6b** | TechnoCore: it keeps the last set of keys, publishes the counts of connections and refusals, writes its checkpoint at once when the record's or the entrance's revision changes, and counts the revision of an entrance that is ending | nothing here | built 2026-12-25 |
| **P3.7** | `redeploy` renews the tunnel's certificates, and the warnings 21 days before | nothing here | built 2026-12-25 |
| **P3.8** | the two Cloud Shell blocks and the call for the one-time secret | nothing here | built 2026-12-25; no command uses them yet |
| **P3.9** | `farcast publish` | P3.6, P3.8 | [designed on its own](concourse-publish-design.md), 2026-12-26, in seven steps. Built, offline: all seven, `add`, `check`, `budget`, `rekey` and `rm` |
| **P3.10** | `redeploy`, `ps`, `costs`, `world` with the app, `release` | P3.9, and P3.6b before `redeploy` makes new lease keys | [designed on its own](concourse-p310-design.md), 2026-12-27, in seven steps. Steps a to d are built, 2026-12-27 to 2026-12-30, offline: TechnoCore's half, `publish check`, `redeploy`, and the warnings of the other commands with `ps`, `costs`, `usage`, `logs` and the floor. The others are not |
| **P3.11** | one rehearsal of the whole on one Mac: TechnoCore, entrance, meter, door, renewer and the test authority, with a browser | P3.10 | Not begun. Since 2026-12-30 the free test at Google comes before it, below |

**What "built" means here:** offline, on one Mac, with tests of their own. A release farcast carries the three images, about 10 MB more than before. No command of farcast deploys one, and none has run in a cluster. The authority in the renewer's tests is one that we wrote.

**What the ADR asks and which step does it,** so that nothing falls between two steps:

| What | Step |
|---|---|
| `publish add` refuses when the floor, the public parts, the applications and the budget pass 90% of the limit, at every `add` | P3.9 |
| It asks for the operator's yes to the authority's agreement | P3.9 |
| It reads the DNS records that are there, and names what may break or must go | P3.9 |
| It refuses a checkpoint without `public_version` and a second origin in one namespace, and shows a record that no farcast on this machine wrote | P3.9 |
| The entrance looks for the `CAA` record again every few minutes | P3.3 |
| `redeploy` brings back an entrance or a renewer that is missing, and writes the renewer's way out anew, both halves. The texts of `check`, `budget` and `rekey` name it for the first | P3.10, step c, built |
| `redeploy` applies each published application's empty certificate Secret and the renewer's right to it anew, never with data. Until then a certificate that cannot be written needed every hostname of the application closed and opened again | P3.10, step c, built |
| Every command that reads the instance warns about its public side | P3.10, step d, built, but for `world` (step e) and the commands that the plan leaves out |
| The sentences in other documents that change when P3 is there | P3.10 |

**The first thing that needs the operator** is the free test at Google (ADR 0026, *Phases*, P3). Its answers can change P3.4 and P3.8, so on 2026-12-30 the operator put it before P3.11. Its programs and [its runbook](../runbooks/adr-0026-free-certificate-test.md) are written since that day, and it has not run: a test hostname, nine DNS records and two pastes. Two of the records are the ones that `publish add` prints. The others are there for the questions that a working site never asks.

## What is not built here

The form (decision 15), the hall and paths (decision 14), the kind `app`, other clouds, and publishing from the FarSight app.

Nothing notices either when the authority itself has revoked a certificate, or asks for an early renewal (RFC 9773). `publish rekey` is the cure. The renewer can ask for it later, at the same host.

## What the review changed

Four reviewers worked apart from each other on 2026-12-25: one as a stranger from the internet, one on what stops halfway, one on what two parts must agree on, one on certificates. They wrote programs against the door while it was built. Two more then tried to refute what they had found. Of 42 findings, none was refuted, and three were true only in part.

- **One finding would have let two strangers close every site** (*Connections*). It is the reason for the sixth change in the ADR.
- **One would have shown a stranger's page to other visitors** (*Every request gets a connection of its own*).
- The rest of that first round are the bounds of a rekey, what a command does after it was stopped, the order of `redeploy`'s writes, TechnoCore's keys, and the way from staging to production. They are written into the parts above.

**The finished programs were reviewed again, by others,** the entrance with the meter, and the renewer. Two things weighed most:

- **At the entrance, strangers could make each packet as small as they liked,** and the lease counted the bytes and not the packets. That is why the entrance adds a price for them.
- **In the renewer, one hostname could stop the others, and a rekey could end without revoking everything.** Its core was written anew. The new one was tested by stopping it after each single call to the cluster and to the authority, in four ways, and with random stories.

**The renewer that was written anew was reviewed once more, by two others.** They made 18 findings, 15 of them different. One half of one is left ([backlog](../backlog.md) B241): a Secret that somebody empties by hand. The others are repaired. None needed an attacker: most came from an authority that is slow, or away for some minutes. Three of them weighed most:
- **When a revocation failed, no hostname got an order.** After a rekey, sites would have closed for hours.
- **One lost answer took the longer time away from every hostname that waited for its turn,** and all of them closed at once.
- **In the middle of a look the record said that a rekey was done for a closed hostname, and it was not.** `publish rm` would have deleted what the revocation needs.

**The repairs were reviewed too, by one more, with one who tried to refute the findings.** All eight held, and all are repaired. Three were new, made by the repairs themselves:
- **The quicker tries before the hour is over used up the orders of the day.** So a trouble of 50 minutes at the authority closed the site for almost eight hours, and before the repairs for ten minutes. That is why only one order a day comes sooner, and why there are six and no longer five.
- When the record could be read and not written, old pairs stayed for three hours and not one.
- With two renewers at once, one took the other's mark for its own.

The others were there before. One answer of the authority that asks for a day of pause closed a site for that day. An application whose Secret nobody had read was dropped at its closing, and that reads as *done*. The last three are smaller: a pair that came back after a lost answer was revoked while in use, a Secret that cannot be written made the renewer ask the authority again every minute, and after a second `rekey` those that had their turn came first again.

Each repair has a test, and each was taken out again to see that its test notices.

**A last round looked at those repairs, at the lease keys (P3.6b) and at the tunnel's certificates (P3.7).** In the renewer it found one thing that weighs: when the hour of a `rekey` ended while an order was under way, one answer of the authority could still close a site for a day. That is repaired, and so is an order that could begin up to half a minute after the stop. For the lease keys it found five small things: three are corrected, one is a rule for `redeploy` now, and one is in the [backlog](../backlog.md) (B244). B245 is there too, for an instance with more than 128 applications.
