# AllThing on the wire

How an application talks to AllThing. This is the normative text: every SDK is written against it, and not against another SDK. The [fixtures](wire-fixtures.json) are part of it.

**Frozen since phase 6.0 (2026-12-22),** before any application used it. From here on, things may be added and nothing may be renamed, removed or given another meaning. An application built today must still understand a gateway built years later. The gateway that speaks this is built since phase 6.1, and has no model to ask yet ([roadmap](../README.md#roadmap)).

What the words mean, and why, is in [the specification](../README.md). This page is only about bytes.

## The connection

- **HTTP/1.1 over TLS 1.3,** to `FARCAST_AI_ENDPOINT`.
- **The gateway proves who it is** with a certificate from the instance's own CA (`FARCAST_AI_CA`) for the name `FARCAST_AI_SERVER_NAME`, which is `<instance>.allthing.farcast` and not the address. A client trusts that CA and no other, so never the system's.
- **The application proves who it is** with the certificate in `FARCAST_AI_CLIENT_CERT` and `FARCAST_AI_CLIENT_KEY`. It names the application `farcast://<instance>/app/<namespace>/<name>`, and that name decides what the caller may do. No header states a name, and one that did would be [refused](#what-a-request-may-do-in-headers).
- A client uses no proxy, even if the environment names one, and follows no redirect. The gateway never sends one.

If `FARCAST_AI_ENDPOINT` is missing, the application has no AI (`ErrNotImplemented`). If it is there and anything else is missing or unusable, that is a fault in the setup (`ErrAIUnavailable`, with the cause).

## The calls

| Call | Request | Success |
|---|---|---|
| ask now | `POST /v1/chat`, with both headers below and a messages body | `200`, a [stream](#a-streamed-answer) |
| submit work to a task | `POST /v1/tasks/<task>/work`, with a messages body | `201`, `{"id": "…"}` |
| collect an answer | `GET /v1/work/<id>` | `200`, a [result](#a-result) |
| give up on work, and delete it with its answer | `DELETE /v1/work/<id>` | `204`, also when there was nothing left to delete |
| ask how things are | `GET /v1/status` | `200`, a [status](#a-status) |

- `<task>` is the task's name in the manifest: a DNS label.
- `<id>` is what submitting returned: 1 to 64 letters, digits, `-` and `_`. It means nothing else.
- An application sees its own work only. Another's `<id>` is answered like one that never existed.
- **Work is accepted whenever storage is unsealed,** also while models are held, until 1000 pieces of the task wait. After that a submission is `unavailable` until some are answered or cancelled. The result of waiting work is `pending`, and never `held`. It does not expire.
- The gateway answers within 15 seconds: a chat with the status line, and every other call in full. A client gives up after 30.

### What a request may do, in headers

| Header | Values | Left out or empty |
|---|---|---|
| `X-Farcast-Privacy` | `private`, `external` | read as `private` |
| `X-Farcast-Depth` | `casual`, `focused`, `deep` | refused, `bad-request` |

- **Only `/v1/chat` has them,** and a client states the privacy on every chat, `private` included.
- Any other word is refused, also one that differs only in capitals, and so is a header sent twice.
- **A request header that begins with `X-Farcast-` and does not belong to the call is refused, `bad-request`.** Work has the depth and the privacy of its task. An application that says `private` beside its work must not find out later that nobody listened.

They are headers so that the gateway can refuse a request before it reads the content, and it decides on them before it does anything slow. A client should send `Expect: 100-continue`, wait a few seconds for the answer, and close the connection after a refusal. Then a prompt that is refused for its headers, or because no model is up, is not sent.

### What a request says, in the body

```json
{"messages": [{"role": "system", "content": "…"}, {"role": "user", "content": "…"}]}
```

- JSON in UTF-8, sent as `Content-Type: application/json`. At most 4 MiB; a longer one is `too-large`. A client states the length, and the gateway refuses a body that is too long without reading it.
- After an optional first `system` message, `user` and `assistant` take turns, and the last message is the user's. No message is empty.
- A field the gateway does not know is refused, `bad-request`. A newer application that sends one must not find out later that it was ignored. A name in other capitals is one it does not know. A name given twice and text that is not UTF-8 are refused as well.

## Refusals

A refusal has the header `X-Farcast-Code`. **The code decides, and the HTTP status does not:** `pending` travels with a 202 and is still not a result. So an answer counts as a success only if it has the status in the table above *and* no code.

| Code | Status | SDK error | Given to | Meaning |
|---|---|---|---|---|
| `starting` | 503 | `ErrAIStarting` | chat | a model that can answer is starting now. The request did not cause it |
| `asleep` | 503 | `ErrAIAsleep` | chat | no model of this depth or deeper is up, and a request does not start one |
| `pending` | 202 | `ErrAIPending` | result | the work has not been answered yet |
| `held` | 503 | `ErrAIHeld` | chat | what could answer is held down: models, or this application's allowance of a public one. Only time or the operator clears it |
| `refused` | 403 | `ErrAIRefused` | chat, submit | nothing on this instance is permitted to answer this |
| `undeclared` | 403 | `ErrPermission` | submit | the manifest declares no such task |
| `permission` | 403 | `ErrPermission` | any | the caller's certificate is not one that may ask |
| `sealed` | 503 | `ErrStorageSealed` | chat, submit, result, cancel | storage is sealed. Nothing was accepted, read or cancelled |
| `failed` | 502 | `ErrAIFailed` | chat, result | tried, and there will be no answer: the model could not or would not finish it. For work also: its input could not be read, or its task is gone. Asking for the same again will most likely fail again |
| `gone` | 410 | `ErrAIGone` | result | no such work: cancelled, collected some time ago, expired, or never this application's |
| `too-large` | 413 | `ErrTooLarge` | chat, submit, result | the request, or the answer it needs, is longer than what may answer it can take, or than the operator allows |
| `bad-request` | 400 | `ErrAIBadRequest` | any | malformed, and will be refused every time |
| `unsupported` | 404 | `ErrNotImplemented` | any | this gateway has no such call. A newer application is talking to an older instance |
| `upstream` | 502 | `ErrAIUnavailable` | chat | the model broke off or answered nonsense |
| `unavailable` | 503 | `ErrAIUnavailable` | chat, submit, result, cancel | the gateway or the task has no room now, the body did not arrive in time, or something the gateway needs did not answer, storage above all. It says nothing about the work: a submission may have been accepted. *(Added in 6.1.)* |

**Every other code, and a missing one, is `ErrAIUnavailable`.** So is an answer that cannot be read, and a connection that breaks. It must never be read as "not implemented" or as `refused`: an application would stop asking for good. A client is ready for any code from any call, whatever the table says.

**Which code, when several fit.** A chat that no model can answer gets what the private side has to say: `starting`, `held` or `asleep`. Only where no private model serves the depth does the public side decide: `held` if an allowance, the cost limit or the operator is in the way, else `refused`. While the gateway cannot read what an application may do, because storage is sealed, it answers `sealed`, and never `refused` or `undeclared`. A private chat needs no such permission and is answered as ever.

The body is `{"code": "…", "message": "…"}`. The message is fixed text for a log. It never holds a piece of the prompt, a name, or what a model said. A client that cannot read the body goes by the header.

`Retry-After` may come with `asleep`, `starting`, `pending` and `held`, in whole seconds, never as a date. After `asleep` it is the time until this application's own next window. After the others it is an estimate. It is never a promise.

## A streamed answer

`text/event-stream`, one JSON object in each event's data. **Here and in every other answer, a client ignores a field it does not know.** The gateway of a later year may add one.

| Event | Data | Meaning |
|---|---|---|
| `state` | `{}` | something is still there. Ignore the data |
| `delta` | `{"content": "…"}` | the next piece of the answer, whole characters only |
| `done` | `{"served": "private", "depth": "casual", "usage": {"input_tokens": 21, "output_tokens": 3}}` | the answer is complete |
| `error` | `{"code": "…", "message": "…"}` | the answer failed. The code is one of those above |

- **A stream that ends without `done` is a failure and never a short answer.** What arrived before must not be passed on as if it were whole.
- **An answer the model did not finish by itself is never `done`,** and never a result. Cut short by a length limit or a ceiling, it is `too-large`. Stopped by the model or by a provider's filter, it is `failed`.
- **`served` says where the content went, and not only who wrote the answer.** It is `external` if any of the content was, or may have been, sent to a public model for this request or this work, also when that model failed and a private one then answered. `private` means that none of it was. An answer that does not say one of the two is not understood (`ErrAIUnavailable`), and neither is an `external` one to a request that said `private`.
- An error says nothing about where permitted content went before it failed.
- `depth` is the depth that answered: the one asked for, or a deeper one. A client passes on a word it does not know. Only a missing one is not understood.
- The gateway sends at least one event every 15 seconds, also while a request waits for its turn. A client gives up after 60 seconds of silence.
- No event is larger than 1 MiB, and no answer larger than 16 MiB. A client gives up on one that is.
- A client ignores events with a name it does not know.
- A client must not close its sending side while it reads: the gateway takes that for a client that left.

## A result

```json
{"content": "…", "served": "private", "depth": "focused",
 "usage": {"input_tokens": 21, "output_tokens": 3}, "answered_at": "2026-12-22T07:04:09Z"}
```

The fields mean what they mean in a stream. `answered_at` is RFC 3339, in UTC, in whole seconds. An answer can be collected again for an hour after the first time. One that nobody collects is kept for seven days. The same goes for `failed` and `too-large`.

If the answer to a submission is lost, the work may have been accepted. Submitting it again may do it twice.

## A status

```json
{"depths": {
  "casual":  {"private": "ready", "external": true},
  "focused": {"private": "held", "hold": "cost", "external": true},
  "deep":    {"private": "absent", "external": false}}}
```

`private` is what a private chat of that depth would get now:

| Word | The chat would get |
|---|---|
| `ready` | an answer |
| `starting` | `starting` |
| `asleep` | `asleep` |
| `held` | `held`. `hold` says why: `cost`, `storage`, `runtime` (the model would not run) or `operator` |
| `absent` | `refused`: no private model serves this depth |

`external` is whether a public model would answer this application at that depth now, for a request that allows it. It is `false` as well while an allowance is used up, and while nobody can tell.

A word or a depth that a client does not know, or that is missing, never means ready. The status names no model, no provider and no price, and it is out of date as soon as it is sent: a client uses it to explain, never to decide whether to believe an answer.

## The fixtures

[`wire-fixtures.json`](wire-fixtures.json) holds whole exchanges: what an application calls, the request that must leave, the response that comes back, and what the application must see. They are in no language, and every SDK is tested by playing them.

| Field | Holds |
|---|---|
| `call` | the operation and its arguments. A privacy that is not there was not stated |
| `request` | the method, path, body and the headers that must be there. The body is compared as JSON |
| `response` | the status and headers, and a `body` (JSON) or a `stream` (the exact text) |
| `outcome` | an `answer`, an `id`, a `status`, or an `error` by its SDK name, with `retry_after` when the application can know it |

The gateway is tested against the same file, from the other end. A fixture may be added. One that is there is changed only together with this page's first promise.
