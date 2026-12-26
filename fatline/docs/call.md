# Calling another application, on the wire

How one application of an instance calls another through FatLine. This text and its [fixtures](call-fixtures.json) are what a client is written against. The reasons are in [ADR 0022](../../docs/adr/0022-app-to-app-through-fatline.md).

> **State, 2026-12-26.** FatLine's side is built and tested offline. Nobody can use it yet: `farcast run` refuses a manifest that has `calls`, no application gets its certificate for it, and the SDK has no client. **Not frozen:** the SDK's client is the first reader of this page and may still find something. From then on, things may be added and nothing may be renamed, removed or given another meaning.

## The name

`<app>.<namespace>.app.farcast`

- `<app>` is the name the called application has in its manifest, and `<namespace>` is where its deployment runs. Each is one DNS label.
- The name is in no DNS. FatLine looks it up in its policy. A client must never resolve it.
- FatLine reads it without regard to case and to one final dot. **Every** name under `.app.farcast` is meant for this, also one that names no application, and none is ever treated as a host on the internet.

## Opening a call

The caller uses the proxy it has, `FARCAST_FATLINE_PROXY`, with the credential in it:

```
CONNECT api.shop.app.farcast:443 HTTP/1.1
Host: api.shop.app.farcast:443
Proxy-Authorization: Basic …
```

The port is recorded and decides nothing. The called application has one port, and the policy knows it.

| Answer | It means | Was anything sent to the application? |
|---|---|---|
| `200` | the application took the connection, and the call is open | not yet |
| `403` | this application may not call that name. The same for one it does not declare and for one that does not exist | no |
| `407` | FatLine does not know who is asking | no |
| `502` | the application is not there: stopped, starting, or not reached in 5 seconds | no |
| `503` | too many calls are open, this application's or everybody's | no |

- After `502` and `503` it is safe to try again, after a pause. `403` stays until the policy changes.
- **`407` can pass by itself.** Each `farcast run` gives an application a new credential, and FatLine learns it up to a minute or two later.
- A `403` does not say which of its two cases it was. The operator can see it, in FatLine's log and with `farcast usage`.

## Inside the call

After `200` the two applications run **TLS 1.3 with a certificate on each side**. FatLine copies it and cannot read it.

- **The caller speaks first,** within 10 seconds. Its first record is a ClientHello, and the server name in it is the name it asked for. Anything else ends the call.
- **The caller** trusts the instance's CA and no other. It checks that the certificate it gets is for the name it asked for, and shows its own.
- **The called application** asks for a certificate from the same CA. The caller is the application named in it, `farcast://<instance>/app/<namespace>/<name>`. Nothing else says who is calling: no header, and not FatLine.
- **It has to answer in TLS,** within 10 seconds of the greeting. If it answers in anything else, FatLine ends the call and passes none of it on.

What the two say to each other after that is theirs. HTTP/1.1 and HTTP/2 both work.

## While it is open

| Limit, for each of FatLine's replicas | Value |
|---|---|
| open calls of one application | 64 |
| open calls of all applications | 256 |
| speed of one application's calls together, both ways added | 10 MiB a second |
| silence in both directions, after which the call is closed | 5 minutes |

All are first guesses. A walk is to measure them.

- **Keep a call open and send many requests over it.** Opening one costs two connections and a handshake.
- **Give an unused connection up after 4 minutes.** FatLine closes it after 5. A request that is sent just then would be lost, and its sender could not know whether it arrived.
- **A call can end at any moment.** FatLine ends it when a new policy no longer allows it, and when FatLine itself is replaced. If that happens after a request was sent, it may or may not have arrived. A client must not send it a second time by itself, unless a second time does no harm.
- Each side can end its own half and still hear the other out.
