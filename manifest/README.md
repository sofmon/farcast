# Manifest Specification (`./farcast`)

> The contract between a Git repository and a FarCast instance.

## Purpose

The `./farcast` manifest declares **what** a repository deploys, not **how** to run it. It is deliberately minimal: a deployment identity and a per-application security contract. Base images and startup commands are expressed in a Containerfile (build + run concerns), and resources are handled automatically by TechnoCore (resource management). Two things are declared nowhere, because FarCast assumes them:

- **The port.** Every application is expected to listen on port **8080**, at every address of its container and not only on `127.0.0.1`. Its Service leads to that port and to no other. A Containerfile's `EXPOSE` is not read.
- **The health check.** An application gets none today. One that the operator publishes to the internet will get one readiness check from FarCast, that port 8080 accepts a connection, so that an update does not show visitors an error. Publishing is built offline and was never used on a real instance ([ADR 0026](../docs/adr/0026-publishing-an-application.md), decision 11).

What a website must do before it can be published is on a page of its own: [`docs/website.md`](docs/website.md).

A single manifest can describe one or more applications grouped as a single deployment. Planck (see [`planck/README.md`](../planck/README.md)) translates the manifest into a Kubernetes namespace containing one workload per application. This lets a monorepo deploy its full set of services with one file.

See the root [README.md](../README.md#the-farcast-manifest) for the design intent and [AGENTS.md](../AGENTS.md#architectural-principles) for the guiding principle.

---

## File Location & Format

- **Path**: repository root. `farcast run --manifest <path>` reads one from elsewhere in the repository, for a project that keeps deployment descriptors together in a directory. Everything *inside* the document stays **repository-relative** either way — a manifest describes the repository it belongs to, and moving the document must not move what it points at. See [`examples/manifest-elsewhere`](examples/manifest-elsewhere/farcast).
- **Moving it stops the updates of an open website.** The operator publishes an application of one repository and one manifest file, and a file that was moved counts as another one. `farcast run` refuses it, and the version that is online stays online. To go on, the operator has to close the website and publish it again ([ADR 0026](../docs/adr/0026-publishing-an-application.md), decision 3).
- **Filename**: `farcast` (no extension). Referenced as `./farcast` in documentation.
- **Format**: YAML 1.2, UTF-8 encoded, LF line endings. The file holds one YAML document: after a `---` or a `...` behind the manifest, only comments and blank lines may follow.
- **Companion files**: one or more `Containerfile`s, referenced by each app's `containerfile` field. The manifest parser does **not** read or validate Containerfiles — Planck does that at build time.

---

## Schema

### Top-level

| Field  | Type   | Required | Description |
|--------|--------|----------|-------------|
| `name` | string | yes      | Deployment identity. Maps to a Kubernetes namespace. |
| `apps` | list   | yes      | One or more applications. Must contain at least one entry. |

#### `name`

The identifier for the deployment as a whole. Planck uses this as the Kubernetes namespace name when deploying the applications.

**Rules:**

- Non-empty.
- Lowercase letters (`a`–`z`), digits (`0`–`9`), and hyphens (`-`).
- Must start with a letter.
- Must not end with a hyphen.
- Maximum 63 characters (DNS label limit, which K8s namespace names must satisfy).
- Not one of the words `true`, `false`, `null`, `yes`, `no`, `on`, `off`, `y` and `n`, with or without quotes. The cluster reads these words as true, false or nothing and not as a name, so it would refuse what farcast sends it, after a part of the deployment was already there. `my-on` and `online` are fine.

**Valid:**

```yaml
name: my-app
name: payments-platform
name: team42-services
```

**Invalid:**

```yaml
name: ""                # empty
name: MyApp             # uppercase
name: 1service          # starts with a digit
name: my_app            # underscore
name: my-app-           # trailing hyphen
name: on                # not text to the cluster
```

### `apps` entries

Each entry in `apps` is an object describing one application. The parser enforces that `apps` is a non-empty list; a repository with a single deployable expresses it as a list with one element.

| Field           | Type   | Required | Description |
|-----------------|--------|----------|-------------|
| `name`          | string | yes      | Application identity within the manifest. Maps to a Kubernetes workload name. |
| `containerfile` | string | yes      | Relative path to the Containerfile that builds this app's image. |
| `context`       | string | no       | Relative path to the build context directory. Defaults to the directory containing `containerfile`. |
| `external`      | list   | no       | Declared outbound network allowlist. Absent or empty means no external access. |
| `calls`         | list   | no       | The other applications of this manifest that this one calls. Absent or empty means none. **`farcast run` refuses a manifest that has any, for now.** |

#### App `name`

Same rules as the top-level `name` (DNS label: lowercase, digits, hyphens, starts with a letter, max 63 chars, and none of the nine words such as `on` or `null`). Must be unique across all entries in `apps` within a single manifest.

Must not begin with `farcast-`. FarCast gives such names to its own parts beside an application, such as the app's door in the Pod of a published one ([ADR 0026](../docs/adr/0026-publishing-an-application.md), decisions 5 and 11). The top-level `name` may begin so: `farcast-one` is a good deployment name.

An application whose name is longer than 50 characters can run, but it cannot be published. FarCast's own objects beside a published application carry its name with a prefix, and Kubernetes allows 63 characters in all (ADR 0026, decision 5). The parser accepts such a name, because most applications are never published.

#### `containerfile`

Path to the Containerfile that builds this application, relative to the repository root.

**Rules:**

- Non-empty string.
- Must be a **relative** path (no leading `/`).
- Must not contain `..` segments. This prevents a manifest from referencing files outside the repository.
- Must hold only characters that print, and neither a double quote nor a backslash. The path becomes an argument of the build Job farcast applies with the operator's credential, so a newline in it, or a line break only the API server's YAML reader sees (U+0085, U+2028, U+2029), would add documents of its own to that stream. "Print" is Go's `unicode.IsPrint`: no control character (a tab included), no line or paragraph separator, no format character such as the byte order mark or a bidi override, and the text must be UTF-8. A space, `#`, `:` or a letter outside ASCII is kept as written.
- The parser does **not** verify the file exists on disk. Planck will report an error at build time if the file is missing.
- Only the filename `Containerfile` is canonical. `Dockerfile` is not accepted as an alternative.

**Valid:**

```yaml
containerfile: ./Containerfile
containerfile: services/api/Containerfile
containerfile: ./apps/worker/Containerfile
```

**Invalid:**

```yaml
containerfile: ""
containerfile: /etc/Containerfile         # absolute
containerfile: ../other-repo/Containerfile # escapes repo
containerfile: ./services/../Containerfile # contains ..
containerfile: "Containerfile\n---\nkind: RoleBinding" # a newline
containerfile: 'services\api\Containerfile'          # backslashes
```

#### `context`

The build context directory passed to the container build, relative to the repository root. When omitted, the build context defaults to the directory containing the `containerfile`.

Use `context` when a service's Containerfile needs to include files from a parent directory — the classic monorepo case where multiple services share code. For example, with `containerfile: ./services/api/Containerfile` and `context: .`, the build runs from the repository root and the Containerfile can `COPY ./shared` to pull in shared libraries.

**Rules:** identical to `containerfile` — non-empty when present, relative, no `..`, no absolute paths, only characters that print, and neither a double quote nor a backslash. Parser does not verify the directory exists.

**Valid:**

```yaml
context: .
context: ./services/api
context: services
```

**Invalid:**

```yaml
context: ""
context: /opt/build
context: ../shared
```

#### `external`

A list of outbound network endpoints this application is permitted to reach. FarCast denies all outbound traffic by default. An application can only connect to hosts declared here, and each declaration must include a human-readable reason that the operator reviews at `farcast run` time. FatLine ([`fatline/README.md`](../fatline/README.md)) enforces this contract at runtime, refusing any undeclared connection, and Shrike ([`shrike/README.md`](../shrike/README.md)) watches its decisions and treats each undeclared connection as a violation.

`external` is **per-app**. Application A cannot use application B's declarations; each app's allowlist is scoped strictly to itself.

Each entry is an object:

| Field    | Type   | Required | Description |
|----------|--------|----------|-------------|
| `host`   | string | yes      | DNS hostname of the external service. |
| `reason` | string | yes      | Human-readable justification shown to the operator. |

**`host` rules:**

- Non-empty.
- Valid DNS hostname syntax.
- **No** scheme (`https://`), **no** port, **no** path, **no** wildcards (`*.example.com`), **no** IP addresses. These may be added in a future version of the specification.
- **No** name that leads inside a network: a single word without a dot (`localhost`, `api`), or a name that ends in `.local`, `.internal` or `.farcast`. `external` is for hosts on the internet, and another application of the same manifest belongs in `calls`. This tells an author early. The check that counts is FatLine's: it looks at where a name really leads, at every connection ([`fatline/README.md`](../fatline/README.md#where-an-approved-name-may-lead)).

**`reason` rules:**

- Non-empty string.
- Only characters that print, as for `containerfile`; quotes and backslashes are fine. The reason is carried in the egress policy farcast applies, and an escape sequence, a carriage return or a bidi override in it could rewrite the review the operator reads.
- Shown verbatim to the operator. Write it for a human reviewer.

**Example:**

```yaml
external:
  - host: api.stripe.com
    reason: Payment processing
  - host: smtp.mailgun.org
    reason: Transactional email delivery
```

#### `calls`

*(Since 2026-12-25, [ADR 0022](../docs/adr/0022-app-to-app-through-fatline.md), decision 1.)* **The parser reads this list, and nothing carries a call yet.** So `farcast run` refuses a manifest that has one, before anything is built. It will accept it once FatLine carries calls.

A list of the applications of the **same manifest** that this one calls. Applications cannot reach each other by default. The caller declares the call, because its code is what reaches out. The operator will review it at `farcast run` time beside `external`.

Each entry is an object:

| Field    | Type   | Required | Description |
|----------|--------|----------|-------------|
| `app`    | string | yes      | The `name` of another application in this manifest. |
| `reason` | string | yes      | Human-readable justification shown to the operator. |

**Rules:**

- `app` names an application that this manifest declares, and not the application itself.
- An application names another one once.
- Two applications may call each other, if both declare it.
- `reason` follows the rules of the `reason` in `external`.
- No port, protocol, path or address. An application has one port, and what it is asked there is between the two.
- An application of another deployment cannot be named. The keys that this will need, `deployment` in a call and `accepts` in an application, are refused with a sentence that says so.

**Example:**

```yaml
name: shop
apps:
  - name: web
    containerfile: ./web/Containerfile
    calls:
      - app: api
        reason: Renders pages from the order API
  - name: api
    containerfile: ./api/Containerfile
```

---

## The Containerfile Companion

The manifest does not contain build instructions, base images, language runtimes, or startup commands. All of those live in each app's Containerfile, an OCI-standard build recipe that Docker, Podman, and Buildah all understand.

This keeps responsibilities clean:

- **Manifest** — identity (what to call it) and security contract (what it's allowed to reach).
- **Containerfile** — build recipe (how to assemble the image) and startup command (`CMD`/`ENTRYPOINT`).

The manifest parser's job ends at the YAML file. It does not open, read, or validate any Containerfile. Planck is responsible for resolving the `containerfile` path, applying the `context` directory, and producing a runnable image. A missing Containerfile is a Planck-time error, not a parser-time error.

FarCast canonicalises on the filename `Containerfile`. There is no `Dockerfile` fallback. Modern container tooling reads Containerfiles natively, so this costs developers nothing while eliminating ambiguity when both files might otherwise exist.

---

## Complete Examples

### Single-app repository

Repository layout:

```
my-repo/
├── farcast
├── Containerfile
└── server.js
```

`./farcast`:

```yaml
name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
```

### Single-app with external access

```yaml
name: my-app
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: api.stripe.com
        reason: Payment processing
      - host: smtp.mailgun.org
        reason: Transactional emails
```

### Multi-app monorepo

Repository layout:

```
my-platform/
├── farcast
├── services/
│   ├── api/
│   │   └── Containerfile
│   ├── worker/
│   │   └── Containerfile
│   └── web/
│       └── Containerfile
└── shared/
    └── proto/
```

`./farcast`:

```yaml
name: my-platform
apps:
  - name: api
    containerfile: ./services/api/Containerfile
    context: .
    external:
      - host: api.stripe.com
        reason: Payment processing

  - name: worker
    containerfile: ./services/worker/Containerfile
    context: .
    external:
      - host: smtp.mailgun.org
        reason: Sending notification emails

  - name: web
    containerfile: ./services/web/Containerfile
```

The `api` and `worker` apps use `context: .` so their Containerfiles can `COPY ./shared/proto` from the repository root. The `web` app omits `context`, so its build context defaults to `./services/web`.

Planck will deploy this manifest as a single Kubernetes namespace called `my-platform` containing three workloads: `api`, `worker`, and `web`. Each workload has its own independent `external` allowlist, enforced by FatLine and watched by Shrike.

### A website

[`examples/website`](examples/website/farcast) is a few pages and a small server for them, written to be read by anyone. Its manifest looks like every other one here: whether a website is open to the internet is not something a manifest can say. What the website itself must do is in [`docs/website.md`](docs/website.md).

```yaml
name: website
apps:
  - name: web
    containerfile: manifest/examples/website/Containerfile
    context: manifest/examples/website
```

---

## Validation Rules

The parser must reject a manifest when any of the following conditions hold. Each rule corresponds to at least one test case in `manifest/parser/parser_test.go`.

### Document-level

1. **Malformed YAML** — any YAML syntax error. The parser wraps the underlying library error and preserves line/column information where available. A file on which the library itself fails is refused in the same way. The one exception is a file made with a very deep nesting, which can still end `farcast` with a crash ([`docs/backlog.md`](../docs/backlog.md), B231).
2. **Empty document** — a file that is empty or contains only comments/whitespace fails because required fields are missing.
3. **Unknown top-level key** — any key other than `name` and `apps`.

### Top-level `name`

4. `name` is missing.
5. `name` is not a string.
6. `name` is empty.
7. `name` contains characters outside `[a-z0-9-]`.
8. `name` does not start with a lowercase letter.
9. `name` ends with a hyphen.
10. `name` is longer than 63 characters.

### `apps`

11. `apps` is missing.
12. `apps` is not a list. A YAML tag in the place of the list (`apps: !x ...`) is refused too, also when a list follows it.
13. `apps` is an empty list.
14. Two entries in `apps` have the same `name`.

### Per-app fields

15. An app entry is not a mapping/object.
16. An app entry contains an unknown key (anything other than `name`, `containerfile`, `context`, `external`, `calls`).
17. App `name` is missing, not a string, empty, or violates the DNS-label rules (same rules 6–10 as the top-level `name`).
18. `containerfile` is missing, not a string, or empty.
19. `containerfile` is an absolute path.
20. `containerfile` contains a `..` segment.
21. `context` is present but not a string, or empty.
22. `context` is an absolute path.
23. `context` contains a `..` segment.

### `external` entries

24. `external` is present but not a list. A YAML tag in its place is refused, as in rule 12.
25. An `external` entry is not a mapping/object.
26. An `external` entry contains an unknown key (anything other than `host`, `reason`).
27. `host` is missing, not a string, or empty.
28. `host` is not a valid DNS hostname.
29. `reason` is missing, not a string, or empty.
30. Two entries in the same app's `external` list have the same `host`. (Duplicates *across* different apps' lists are allowed — each app has its own independent allowlist.)

### Characters

Added 2026-11-14. Each of these fields reaches a stream farcast applies to the cluster, or the operator's terminal, so text that does not print is refused before anything is built.

31. `containerfile` is not UTF-8, holds a character that does not print (Go's `unicode.IsPrint`), or holds a double quote or a backslash.
32. `context` is not UTF-8, holds a character that does not print, or holds a double quote or a backslash.
33. `reason` is not UTF-8, or holds a character that does not print.

### One document, text keys and reserved names

Added 2026-12-24 for [ADR 0026](../docs/adr/0026-publishing-an-application.md) (decisions 1, 5 and 11). Rule 37 came with them and is about every deployment, published or not. The operator is shown what the parser read. The YAML library reads the first document of a file and says nothing about a second one, and it drops a merged mapping without a word if one of its keys is not text. So a repository could show the operator one manifest and carry another.

34. App `name` begins with `farcast-`. (The top-level `name` may.)
35. The file holds a second YAML document, whatever is in it. A document that holds only comments or blank lines counts as none.
36. A key is not written as text, at any level or inside a merge (`<<`): a number, `true`, `null`, an alias or a tagged value. It is reported as an unknown key, as in rules 3, 16 and 26, and the rules for the values (4 to 34, and 37) are then not checked: the library returns nothing of the mapping the key stands in, so fields would be called missing that are there.
37. The top-level `name` or an app `name` is one of `true`, `false`, `null`, `yes`, `no`, `on`, `off`, `y` and `n`. YAML readers differ about these words, and the cluster's reads all of them as true, false or nothing. farcast writes names without quotes, so the cluster would refuse them halfway through a `run`.

### `calls` entries, and hosts inside a network

Added 2026-12-25 for [ADR 0022](../docs/adr/0022-app-to-app-through-fatline.md) (decisions 1, 2 and 6).

38. `calls` is present but not a list. A YAML tag in its place is refused, as in rule 12.
39. A `calls` entry is not a mapping/object, or contains an unknown key (anything other than `app`, `reason`).
40. `app` is missing, not a string, or empty.
41. `app` names no application of this manifest.
42. `app` names the application that the entry stands in.
43. Two entries in the same app's `calls` list have the same `app`.
44. The `reason` of a call is missing, not a string, or empty, is not UTF-8, or holds a character that does not print.
45. An `external` `host` is a single word without a dot, or ends in `.local`, `.internal` or `.farcast`, in capitals or not.

A manifest that passes all of these and has a call is a good manifest. That `farcast run` refuses it for now is `run`'s rule and not the parser's.

---

## Reserved / Not Yet Specified

The following are deliberately absent from Phase 0.1. They are listed here so readers know these concerns have been considered and intentionally deferred, not forgotten.

- **Ports, protocols, or schemes on `external` hosts.** `external` declares reachable hostnames only. FatLine enforces the deny-by-default boundary at the DNS level.
- **Inbound / ingress declarations.** Not deferred: the manifest will never have a key for this. How applications are exposed to users is handled by FarSight and FatLine, and only the operator can open one to the internet, with a command ([ADR 0026](../docs/adr/0026-publishing-an-application.md), decision 1). Whoever can push to a repository can change its manifest, so with such a key they could open the operator's instance to strangers. That is why `ingress`, `routes`, `hostname`, `port`, `public` and the like are unknown keys at every level, also through an anchor or a merge, and a test in `manifest/parser/parser_test.go` keeps them so. The operator may later open whatever answers on port 8080 of any application. Visitors will then reach the port of the app's door and never port 8080 itself. The command is [`farcast publish`](../farsight/cli/README.md#farcast-publish--open-an-application-to-the-internet-adr-0026-p3), built offline and never used on a real instance.
- **Calls to an application of another deployment.** Both sides will have to declare one: the caller with `deployment` in its call, the other with `accepts`. That is phase B of [ADR 0022](../docs/adr/0022-app-to-app-through-fatline.md) and not built. Until then both are unknown keys and are refused.
- **Resource hints** (CPU, memory, replicas). TechnoCore observes running applications and adapts resources automatically.
- **Environment variables and configuration.** Provided through the SDK via `farcast.Config()` (Phase 5.3).
- **Secrets.** Provided through the SDK via `farcast.Secrets()` (Phase 5.3). Never stored in plaintext, never declared in the manifest.
- **Storage bindings.** Applications access DataSphere through `farcast.Storage()`. There are no manifest-level volume declarations.
- **Base images, build steps, language runtimes.** Expressed in the Containerfile.
- **Startup command.** Expressed in the Containerfile via `CMD` / `ENTRYPOINT`.
- **Ports.** Every application is expected on port 8080, so there is nothing to declare.
- **Health checks and probes.** TechnoCore monitors applications automatically, and no application has a check of its own today. A published application will get one readiness check from FarCast, that port 8080 accepts a connection. Others will get none, because an application that serves nothing would never become ready.
- **AI tasks and public models** (`ai`). Decided in [ADR 0025](../docs/adr/0025-allthing-depths-and-scheduled-windows.md) and planned for Phase 6.3: an application will declare the AI tasks it needs, each with a depth and a schedule, and whether it may use a public model. Never a model or a GPU. Until then `ai` is an unknown key and is refused.
- **Wildcard hosts** (e.g. `*.stripe.com`) and **IP address hosts**. A future version of the specification may add these; Phase 0.1 is DNS-hostname-only to keep FatLine's Phase 2 enforcement, and Shrike's monitoring of it, simple.
- **Schema version field.** Strict unknown-key rejection leaves room to introduce `schema_version` additively in a future version without ambiguity.

---

## Grammar Reference

A compact summary for implementers. Formal types are for illustration; YAML does not enforce them at the syntax level.

```
File           := one YAML document that holds a Manifest
Manifest       := { name: Name, apps: [App, ...] }
Name           := string matching /^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$/  (1..63 chars);
                  not true, false, null, yes, no, on, off, y or n
AppName        := Name that does not begin with "farcast-"
App            := { name: AppName,
                    containerfile: RelPath,
                    context?: RelPath,
                    external?: [External, ...],
                    calls?: [Call, ...] }
External       := { host: Hostname, reason: Text }
Call           := { app: AppName of another App in this Manifest, reason: Text }
RelPath        := non-empty relative path; no leading '/'; no '..' segments;
                  only printable characters; no '"' and no '\'
Hostname       := valid DNS hostname with at least one dot; no scheme, no port, no path, no wildcards, no IPs;
                  not under .local, .internal or .farcast
Text           := string with length >= 1; only printable characters
```

All keys not listed above are rejected, and so is every key that is not text. All fields marked as required must be present; a missing required field is an error, not a default.
