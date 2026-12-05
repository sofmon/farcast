# ADR 0024 and ADR 0023's M3a: paste the certificate the installer shows (design, v3)

*(2026-11-22: kept in the repository from here on, with ADR 0024's records. It was drafted outside it, so the sizing prototypes it cites (`proto/`, `variantb/` and `twoanchor/`, with `twoanchor/perrole_test.go`), the critique of v1 and the earlier versions were working files in a scratch directory, and are not kept. A [ran] result is reproduced only by repeating it. Code citations are file:line at 5ef5ee8, and paths are relative to the repository root. A bare file name is in `farsight/cli/internal/cli/`, or is cited with its directory earlier in this design; `kube/` is `farsight/cli/internal/kube/`.)*

This is the design behind [ADR 0024](../adr/0024-paste-the-certificate.md), the operator's cloud credential, and behind [ADR 0023](../adr/0023-one-download-farcast.md)'s milestone M3a, the identity probe. It was written 2026-11-22 against the repository at 5ef5ee8 (ADR 0023 M2.9b). Nothing in it is built or walked, M3a has not run, and no cloud call was made. *(2026-11-23: M3a's part of it was built 2026-11-22 to 2026-11-23: `devicekey`, `kube/federated.go`, the probe, its runbook and W-FED's steps, offline and wired into no command (§11). M3a has not run.)* *(2026-11-23, M3a walked: it ran 2026-11-23 at bb51a6d and passes in a project in the operator's own organization (§6; [the runbook's Results](../runbooks/adr-0024-m3a-probe.md#results)). The run in a project with no organization stays deferred, and the DNS endpoint with an impersonated token stays unverified.)* *(2026-11-24, ADR 0023's M2 walked: W-FED ran in M2's walk on 2026-11-24, in a project in the operator's own organization. GKE's DNS endpoint accepted a token impersonated with the scope pair from the device's federated reader token, and the username Kubernetes saw was the reader SA's email ("email matches: yes"); the federated token itself got 403, authenticated, then refused.)* *(2026-11-26, M3b.1: M3b's build began; its first step, M3b.1, was built that day in `devicekey`, offline and wired into no command (§12). Nothing of M3b is walked.)* *(2026-11-26, M3b.2: M3b's second step, M3b.2, was built that day in `config`, offline and wired into no command but for the installer key's load, which now refuses a blank key and quotes nothing of a file that does not parse (§13).)* *(2026-11-27, M3b.3: M3b's third step, M3b.3, was built that day in `kube`: the federated credential, per-consumer token sources and the reader's IAM read, offline and wired into no command. Two fixes of the cluster client's token mint, which every cluster call uses, now keep a token endpoint's unparsable answer out of its errors (§14).)* *(2026-11-27, after M3b.3: a fix the same day, outside M3b's plan, keeps an API server's unparsable answer, and an exact echo of the bearer in its own words, out of the cluster client's API errors and warnings, on every command's cluster calls (§15).)* *(2026-11-30, M3b.4: M3b's fourth step, M3b.4, was built that day in `planck` and `datasphere`: a neutral token source and `Ambient` in each config, which names exactly one credential, and the dedicated node account in the cluster create request, its read-back and the pull grant. It is wired into no command but for farcast's environment, from which four more variables are now removed, and the stored key planck's cluster client takes, which must now be a service-account key (§16).)* *(2026-12-01, M3b.5: M3b's fifth step, M3b.5, was built 2026-11-30 to 2026-12-01 in a new package, `setupblock`, which renders ADR 0024's Cloud Shell blocks and the console guide beside the setup's block from recorded values only, with a test-only fake gcloud, `setupblock/gcloudtest`, that its tests run them against. It is offline and wired into no command, and unlike M3b.2 to M3b.4 it changes nothing any command does. Nothing ran against Google for it (§17).)* *(2026-12-01, M3b.6: M3b's sixth step, M3b.6, was built that day: the three lines a human carries by hand, in `setupblock`, and the settle rule and enrolment verification, in `cli`, with a way for kubetest to store a provider in any shape. It is offline and wired into no command. Two things change in what `farcast` is, neither in what a command does: it now links `devicekey`, through a file that opens no key, and the cluster kinds map IAM's refusal of a provider read, which no command meets yet. Nothing ran against Google or in Cloud Shell for it (§18).)* *(2026-12-02, M3b.7: M3b's seventh step, M3b.7, was built 2026-12-01 to 2026-12-02, the first wired into commands. One role opener in `cli` gives every cluster client its credential by the route the instance's record names for the role; every record now names its routes, and every command refuses a record that names none. On the certificate route the reader reads as the federated reader, while the writer, and every Google API call the installer's key would make, refuse until later steps. Only test fixtures make certificate-route records until M3b.14, so for an operator three things change: records name their routes, a record an earlier farcast wrote is refused, and a blank installer key's refusal reads differently. Nothing ran against Google, a cluster or Cloud Shell for it, and nothing was walked (§19).)* *(2026-12-04, M3b.8: M3b's eighth step, M3b.8, "consent, then the writer (cluster)", was built 2026-12-02 to 2026-12-04. Each of the 13 commands that write to a cluster opens its writer only after the command's consent, on every route: `--confirm` once the recomputed plan matched, a terminal's yes, or `--yes`. On the certificate route the writer now opens, from this machine's writer keys, whose leaf it may renew only then, and cluster writes run as the federated writer, while every command that also calls Google is refused there, before anything of the writer opens, until M3b.9 to M3b.11. In a terminal a command whose plan reads the cluster reads it before it asks as the instance's reader, which `reader grant` must have verified, and refuses a reader that is not, but for `storage key rotate`, which says the pin was not read and asks; on a record that names no reader route it shows a summary from the record instead, asks, and reads as the writer after the yes. Every plan of the 13 commands that is not blocked names the writer's route in a new fact, `identity_route`. Only test fixtures make certificate-route records until M3b.14, so for an operator, on the records `install` and `reader init` write, the order, the questions, the refusals with no terminal, the plans' facts and digests, and several texts change. Nothing ran against Google, a cluster or Cloud Shell for it, and nothing was walked (§20).)* *(2026-12-05, after M3b.8: the operator chose a rule for four older behaviours of `storage key rotate` and `storage key pin` that M3b.8's review rounds found and carried. Rotate's final pin, which retires the old keys, needs a replica using the new keys, in every run; and `storage key pin --replace` lowers only a replica whose pin the written one does not contain. Both were built that day in `cli`, offline and not walked. For an operator, on every route, the pin lines and the keyholder line of the endings concerned change, an interactive or `--yes` rotation no longer raises the pin after a hand-over that never put the new keys in use, and the digest of a `--replace` plan changes (§21).)*

This is v3. All three versions are of 2026-11-22.
- **v1** merged three designs written from three priorities: privacy, the operator's procedure, and uniformity across providers. Where they disagreed, privacy and cost control won, then the operator's procedure, then uniformity. Each decision says which answer it took, and why the others lost where that is still true.
- **A critique of v1** found three blocking defects, twelve major and fourteen minor. Among them: one principal per device held both the reader's and the writer's power, so every read carried writer-capable material; a role ID that was its own key's hash marked every FarCast anchor; defaults were recorded as accepted; and the M2 walk's Google-made key was covered by no decision.
- **v2** resolved each finding. From it come the two roles per device (D2), the random role IDs (D2, D3), the accepted and proposed marks, the gating negatives N5 and N6 and the settle rule (§6), and the pending installs (D7).
- **v3** records the operator's answers of the same day. It also makes one provider per role the default, in place of v2's two anchors in one provider. With two anchors in one provider, keeping the reader's key from the writer would rest on Google enforcing the anchor's path length, which none of the Google pages read says it does (D2).

**What the operator decided on 2026-11-22.** These are accepted.
1. **The procedure.** The operator's cloud credential is the same on every provider: **paste the certificate the installer shows**. The installer (the `farcast` CLI today, the FarSight app later) makes its own keys on the device and shows public certificates. The human creates the identity once, in the provider's console or its cloud shell, and pastes them in. Nothing secret leaves the device.
2. **The fallback rule.** A provider-made secret is used only where the certificate route is closed. It is named and consented.
3. **M3a first.** ADR 0023's M3a, the identity probe, is brought forward, before M2's billable walk.
4. **The order.** M2's billable walk runs on its own after M3a, then M3b. That is D9's branch S, the separate walks. There is no merged walk.
5. **The projects.** M3a and M2's walk use a project in the operator's own organization. A project with no organization comes later, when most of FarSight is ready. So M2's walk takes branch [B]: key upload is blocked there, the installer's Google-made key is an exception to ADR 0024 that the operator approves at the walk's G0a, time-boxed and deleted at teardown, and the reader is not walked in M2. *(2026-11-24, ADR 0023's M2 walked: the walk ran 2026-11-24 under [B]. The exception was the installer's existing key, deleted in Google and on the Mac at W6.2, after which the installer held no user-managed key; the reader was not walked.)*
6. **Who enrols (ADR 0023 Choices 5): human only.** Every device addition, renewal and revocation is a human's paste. No FarCast identity can enrol devices.

Everything else here is proposed, with a default, until the operator answers it (§9).

**Marks.**
- **[read]**: read in the repository at 5ef5ee8, or in its vendored source.
- **[ran]**: run locally and offline on the dev Mac, in the scratch directory the opening note names, with go1.27.4 under `GOWORK=off GOTOOLCHAIN=go1.27.4 GOPROXY=off GOFLAGS=-mod=vendor`, no `FARCAST_*` set, against loopback fakes only. The prototypes are not kept.
- **[doc]**: a web page, with its key below.
- **[inf]**: an inference.
- **[unverified]**: not settled by any source read.

**Web sources** (all fetched 2026-11-22):
- [X509] https://docs.cloud.google.com/iam/docs/workload-identity-federation-with-x509-certificates. Fetched a second time that day, for v2, for the trust-store limits, the 390-day wording, the attribute list, the `subject_token` rule and the console's Trust anchors field.
- [TS] https://docs.cloud.google.com/iam/docs/reference/rest/v1/TrustStore. Fetched a second time that day, for v2.
- [PROV] https://docs.cloud.google.com/iam/docs/reference/rest/v1/projects.locations.workloadIdentityPools.providers
- [MGMT] https://docs.cloud.google.com/iam/docs/manage-workload-identity-pools-providers
- [STS] https://docs.cloud.google.com/iam/docs/reference/sts/rest/v1/TopLevel/token
- [AUD] https://docs.cloud.google.com/iam/docs/audit-logging/examples-workload-identity
- [OIDC] https://docs.cloud.google.com/iam/docs/workload-identity-federation-with-other-providers
- [CUS] https://docs.cloud.google.com/iam/docs/workload-identity-federation-custom-constraints
- [DRS] https://docs.cloud.google.com/organization-policy/domain-restricted-sharing
- [SBD] https://docs.cloud.google.com/resource-manager/docs/secure-by-default-organizations
- [QUOTA] https://docs.cloud.google.com/iam/quotas
- [PRICE] https://docs.cloud.google.com/iam/docs/billing-questions
- [GKEAUTH] https://docs.cloud.google.com/kubernetes-engine/docs/how-to/api-server-authentication
- [GKERBAC] https://docs.cloud.google.com/kubernetes-engine/docs/how-to/role-based-access-control
- [GKESA] https://docs.cloud.google.com/kubernetes-engine/docs/how-to/service-accounts (for the node account's minimum role)
- [RN] https://docs.cloud.google.com/iam/docs/release-notes (X.509 federation GA 2025-05-07; WIF custom constraints 2026-04-07)
- [POLHIST] https://docs.cloud.google.com/iam/docs/review-iam-policy-history (from the critique)
- [AUDLOG] https://docs.cloud.google.com/logging/docs/audit/understanding-audit-logs (from the critique)
- [WV-2020] https://developers.googleblog.com/2020/08/guidance-for-our-effort-to-block-less-secure-browser-and-apps.html (from the critique)
- [WV-2021] https://developers.googleblog.com/en/upcoming-security-changes-to-googles-oauth-20-authorization-endpoint-in-embedded-webviews/ (from the critique; fetched a second time that day, for v2: it names WKWebView)
- [WV-HELP] https://support.google.com/accounts/answer/7675428 (from the critique)
- [RA-TRUST] https://docs.aws.amazon.com/rolesanywhere/latest/userguide/trust-model.html
- [RA-START] https://docs.aws.amazon.com/rolesanywhere/latest/userguide/getting-started.html
- [RA-SIGN] https://docs.aws.amazon.com/rolesanywhere/latest/userguide/authentication-sign-process.html
- [RA-QUOTA] https://docs.aws.amazon.com/general/latest/gr/rolesanywhere.html
- [AWS-SCP] https://docs.aws.amazon.com/accounts/latest/reference/scps-and-rcps-for-projects.html
- [AWS-ADV] https://docs.aws.amazon.com/accounts/latest/reference/activate-advanced-features.html
- [ENTRA-CERT] https://learn.microsoft.com/en-us/entra/identity-platform/certificate-credentials
- [ENTRA-RSA] https://learn.microsoft.com/en-us/entra/identity-platform/howto-create-self-signed-certificate
- [ENTRA-FIC] https://learn.microsoft.com/en-us/entra/workload-id/workload-identity-federation-create-trust
- [ENTRA-POL] https://learn.microsoft.com/en-us/entra/identity/enterprise-apps/configure-app-management-policies
- [ENTRA-LOG] https://learn.microsoft.com/en-us/azure/azure-monitor/reference/tables/aadserviceprincipalsigninlogs (the fields)
- [ENTRA-RET] https://learn.microsoft.com/en-us/entra/identity/monitoring-health/reference-reports-data-retention (the retention)

**The scrub rule for this design and everything it records.** Dates only, never a time of day. No host name, address, port, account or project name, home path, uid, resourceVersion, key id or token byte. The only placeholders are `$INSTANCE` and `$PROJECT`; every other value is in words ("the role ID", "the project's number"). Service endpoints are named by what they are ("STS's mTLS token endpoint"), and their exact URLs are given by reference to the page that states them.

---

## 0. Where things stand, and what this design settles

- **M2 is built and not walked** beyond the 2026-11-16 probe walk. M2's billable walk is written (`docs/runbooks/adr-0023-m2-walk.md`) and has not run (ADR 0023:3, AGENTS.md:48, PLAN.md:454-457) [read]. *(2026-11-24, ADR 0023's M2 walked: M2's billable walk ran 2026-11-24 at 3fd79c4 under [B], W-FED included; the reader was not walked.)*
- **Today's writer** is a Google-made installer key that the operator downloads (`docs/runbooks/phase-1-validation.md:85-86`; `install.go:58`) [read].
- **Today's reader is already a certificate paste,** in its service-account-key-upload form. `farcast reader init` makes an RSA-2048 key on the device, with a `CN=unused` certificate (`farsight/cli/internal/kube/readerkey.go:16-72`), and the human uploads only that certificate from Cloud Shell (`farsight/cli/internal/cli/readerinit.go:395-432`) [read]. The operator's organization blocks key upload, so the reader could not be set up there (ADR 0023:119's 2026-11-16 note), and M2's walk, which runs there, does not walk it. *(2026-12-02, M3b.7: `readerinit.go`'s script is now at `:480-517`.)*
- **Reads never mint an admin token** (ADR 0023:115-117). Today the reader's key cannot write, and `world` never opens `credentials.yaml` [read]. This design keeps that rule by key separation (D2).
- **ADR 0023 decision 5** (ADR 0023:153-176) proposed an ES256 JWT signed by the device, an uploaded JWKS and a `.invalid` issuer. This design proposes X.509 federation in its place on Google, where the pasted thing is a certificate [doc: X509].

This design settles D1 to D11 (§1, §2); the outline of a new ADR 0024 (§3); the dated notes to ADR 0023 and the other records (§4, §5); M3a in full (§6); M3b's revised scope (§7); the Phasing changes (§8); the questions for the operator (§9); and the risks (§10). The operator's answers of 2026-11-22 are recorded as accepted where they apply: the procedure and the fallback rule (D7), M3a's place and its project's organization (D8), human-only enrolment (D4), and the order with its branch (D9). Everything else is proposed, with its default.

---

## 1. Decisions at a glance

| # | Question | Decision | Status |
|---|---|---|---|
| D1 | Google's route | X.509 Workload Identity Federation: each role's certificate is the trust anchor of its own X509 provider, exchanged over mutual TLS, then `generateAccessToken`. OIDC with an uploaded JWKS is the measured fallback, not the route. | proposed; gated on M3a |
| D2 | The artifact | Per device, per instance, per role: a self-signed P-256 anchor (the pasted certificate) and a leaf the device issues under it. A reader-only device has two keys; a writer-capable device four. Anchor 390 days, leaf 90 days. The CN is the role ID only. One provider per role: a reader-only device has one provider, a writer-capable device two, each trust store holding one anchor. | proposed |
| D3 | Mapping, condition, grants, names | `google.subject` from the issuer CN; per provider, a condition that the issuer CN equals the subject CN and equals that provider's one role ID; each role ID bound to its own SA only; role IDs of 128 random bits; random object IDs; no names in any certificate or object | proposed |
| D4 | Enrol, revoke, renew | Human only: every device addition, renewal and revocation is a human's paste, and no FarCast identity can enrol devices. The mechanics: enrol by one paste and an automatic read-back; add the writer role by one paste that creates its provider; revoke by removing bindings, then deleting the providers; leaves renew silently, each within its role's rule; anchors by one paste that replaces each provider's anchor | **accepted** (human only, ADR 0023 Choices 5, 2026-11-22); the mechanics proposed |
| D5 | Token path | Each role impersonates its own per-instance SA, with `[cloud-platform, userinfo.email]`, never direct grants. The reads that use the installer today move to the reader with resource-scoped read grants | proposed; reads decided per read in M3b |
| D6 | Code | Hand-rolled on the standard library: `farsight/cli/internal/devicekey` and `kube/federated.go`. No module, no vendor change, no exec site | proposed |
| D7 | The procedure | The same four steps on every provider: show, paste, one non-secret line back, verify. Fallbacks ordered from "still public material" down to "a provider-made secret", each named and consented. Pending installs are listed and can be abandoned | **accepted** (the procedure and the fallback rule); specifics proposed |
| D8 | M3a | An X.509 probe in a project in the operator's own organization (proposed: one fresh scratch project there), free IAM objects only, before M2's walk (§6). The run in a project with no organization is deferred until most of FarSight is ready | **accepted** (its place, and its project's organization); the project and the content proposed |
| D9 | Order | M3a, then M2's walk on its own under [B] in the operator's organization, then M3b. Proposed, as a revisit trigger: if M2's walk has not run when M3b's build is done, the operator decides again | **accepted** (branch S, with [B]); specifics proposed *(2026-11-24, ADR 0023's M2 walked: M2's walk ran 2026-11-24, before M3b's build started, so the trigger cannot arise)* |
| D10 | Records | A new ADR 0024; dated notes in ADR 0023, 0007, 0019 and 0020 and in three runbooks; AGENTS.md, PLAN.md and the README rewritten in place where they summarise; this design in `docs/design/`; the M2 design gains §41. M3a's runbook and W-FED's steps come with M3a's build | proposed |
| D11 | Privacy accounting | Removes, wherever the certificate route or a device-made fallback is open, every Google-made secret, and, on the certificate route, the reader's named display name; fallback 3 keeps a Google-made key where every other route is closed, and M2's walk keeps one as its time-boxed exception; adds opaque per-device, per-role pseudonyms, which are stated, not hidden; lists the marks that remain | proposed *(2026-11-24, ADR 0023's M2 walked: the walk kept the installer's existing key, deleted at its W6.2)* |

---

## 2. The decisions

### D1. Google's route: X.509 federation *(proposed, gated on M3a)*

**Decision.** On Google, the operator's identity is Workload Identity Federation with X509 providers.
- Each role's anchor certificate is the one trust anchor of that role's provider, pasted by the human (D2).
- The device exchanges a role's leaf at STS's mTLS token endpoint, naming that role's provider in the audience, with `subject_token_type` `urn:ietf:params:oauth:token-type:mtls`. The `subject_token` is a JSON list of base64 DER certificates that "must at least include `CLIENT_CERT` as the first item", the handshake's leaf [doc: X509, STS].
- The federated token then impersonates that role's service account through `generateAccessToken` (D5).

OIDC with an uploaded JWKS, ADR 0023 decision 5's proposal, is **not** the route. M3a measures it once, as variant V5, so that it is a measured fallback for three cases only: Google's route, if M3a refuses every X.509 shape, not by a policy, and V5 passes; D7's fallback 1, in an organization that closes X.509 and admits OIDC, built in M3b if V5 passed; and the Mac app's route alone, if M5 finds that the Mac's Secure Enclave key cannot form a TLS client identity. *(2026-11-23, M3a walked: STS accepted every X.509 shape M3a tried, and M3a recorded V5 passing, in a project in the operator's own organization, so the first case did not arise and the other two stand.)*

**Why.**
- **It is literally the procedure.** The console's X509 form has a **Trust anchors** field: "enter your trusted CA certificates in PEM format" [doc: X509, fetched again]. The OIDC form takes the JWKS only as a file upload [doc: OIDC].
- **There is no issuer URI.** That removes ADR 0023:164's `.invalid` workaround. It does not remove the organization-policy question. `iam.workloadIdentityPoolProviders`'s documented values are issuer URIs [doc: MGMT], so whether a restricted list admits an X.509 provider, and under which value, is [unverified]. M3a's P9 records it. *(2026-11-23, M3a walked: P9 read it not enforced, allow all, and its managed twin not enforced with no allowed values, in the operator's own organization, so a restricted list's value for an X.509 provider stays [unverified].)*
- **Possession is proved on every exchange,** by the TLS handshake, if STS binds `subject_token`'s first item to the handshake's certificate. The page says the handshake's leaf "must be specified as the first item" [doc: X509]; that STS enforces it is [unverified], and M3a's N5 and N6 are gating for it. An ES256 subject JWT is a bearer credential that can be replayed until its `exp` [doc: OIDC]. *(2026-11-23, M3a walked: N5 and N6 held, and I6 with them.)*
- **Leaves renew without a human.** The device re-issues a role's leaf under that role's pasted anchor (D2). A JWKS upload "replaces any existing uploaded keys", so every JWKS rotation is a human step [doc: PROV].
- **It is the artifact AWS takes.** A Roles Anywhere trust anchor is a pasted CA certificate [doc: RA-START], so Google and AWS share one artifact and one verb.
- X.509 federation has been GA since 2025-05-07 [doc: RN], and takes P-256 and P-384, and RSA from 2048 to 4096 bits [doc: X509]. Neither `iam.workloadIdentityPoolProviders` nor its managed twin is in Google's secure-by-default set [doc: SBD], so the route is open by default where no one restricted it [inf]. M3a runs in the operator's own organization, and P9 records which of that set the organization carries; it is recorded, not assumed. *(2026-11-23, M3a walked: P9 read both not enforced. Of the set's seven, the organization carries key upload, automatic grants, uniform bucket access and allowed policy member domains, and not managed key creation, managed contact domains or managed protocol forwarding, so not the whole set.)*

**Why the other answers lost.** The three designs agreed on the route. They differed only on V5: the operator's design left OIDC out of M3a and would probe it in a second round only after a failure. It lost because V5 costs one free provider and a few minutes, and it saves a second approval round in each case that needs it.

**Costs.**
- The proof is mutual TLS, so on the Mac at M5 each Secure Enclave leaf key must become a TLS client identity, not only a signer (§7, §10).
- The vendored X.509 credential source cannot be used (D6).
- Google stores every field of every anchor and sees every leaf, so every field must say as little as possible (D2, D11).
- There is no CRL or OCSP: the page mentions neither [doc: X509, fetched again]. Its limits table gives a "Maximum leaf certificate lifetime" of 390 days, and "Certificates with a validity period that's more than 390 days will stop working" [doc: X509]. Whether Google holds anchors to it is [unverified] (V6, V7). *(2026-11-23, M3a walked: V6 and V7 were admitted and exchanged, while a 430-day leaf was refused (I4), so the rule binds leaves and not anchors [inf].)*

### D2. The artifact: per role, an anchor and a leaf the device issues, in a provider of its own *(proposed)*

**Decision.** For each instance it serves, an operator device holds one or two **roles**, reader and writer. For each role it makes two P-256 keys: an **anchor key** and a **leaf key**. *(2026-11-23: built offline in M3a's `devicekey`, wired into no command. Where the build departs, and what its reviews changed, are in §11.)* *(2026-11-23, M3a walked: N7 (i) was accepted: Google built a chain through an intermediate the client sent, under an anchor of path length 0, so it does not enforce path length [inf]. D3's one anchor per provider does not rely on it, and N7 (ii) and (iii) held.)*
- A **reader-only device** makes a reader anchor key and a reader leaf key: two keys.
- A **writer-capable device** also makes a writer anchor key and a writer leaf key: four keys.
- No key is ever an instance-PKI key (ADR 0020), and none is reused across instances, across roles or across a revoke.

| | An anchor (pasted; one per role) | A leaf (never pasted; one per role) |
|---|---|---|
| Key | the role's anchor key | the role's leaf key, new at every renewal |
| Subject | CN = the role ID, and nothing else | CN = the same role ID, and nothing else |
| Issuer | itself (self-signed) | the role's anchor |
| Serial | 128 random bits | 128 random bits |
| basicConstraints | critical, CA:TRUE, path length 0 | critical, CA:FALSE |
| keyUsage | critical, keyCertSign | critical, digitalSignature |
| extendedKeyUsage | clientAuth, as Google's example CA carries [doc: X509] | clientAuth |
| Validity | NotBefore one hour back, truncated to the second; NotAfter = NotBefore + 390 days exactly | NotBefore one hour back, truncated; NotAfter = NotBefore + 90 days, or the anchor's NotAfter if that is sooner; renewed at half its life |
| Key identifiers | the subject key identifier Go adds: the first 20 bytes of SHA-256 of the subjectPublicKey [ran] | an authority key identifier set explicitly to the anchor's; no subject key identifier [ran] |
| Anything else | no O, OU, SAN, policy, AIA or CRL distribution point | the same |

- **NotAfter** is NotBefore plus the lifetime, as `kube/readerkey.go:54-59` does for the reader certificate [read]. So the total is exactly 390 or 90 days, never an hour over.
- **The authority key identifier** is set on purpose. The leaf's DN equals its issuer's, and Go's `crypto/x509` then leaves the field out [ran]. Setting it lets a chain builder match the leaf to its anchor by key as well as by name. Whether Google accepts a leaf whose DN equals its issuer's is [unverified]; M3a's T1 tests exactly this shape, and V1y one whose DN differs (§6). *(2026-11-23, M3a walked: T1 accepted it in all four shapes for both roles, so V1y was not made.)*
- **keyEncipherment is left out of the leaf,** though Google's RSA example carries it [doc: X509], because it has no meaning for an EC key [unverified whether Google requires it]. If M3a refuses V1 in all four chain shapes, it tries V1x, Google's example extensions verbatim, before reading any other variant as the route (§6). *(2026-11-23, M3a walked: T1 passed without it, so V1x was not made.)*

**The role IDs.**
- Each is 128 random bits, written as 32 lowercase hex characters.
- It is drawn once per device, per instance, per role, and kept in the device's record of that instance.
- It is never derived from a key, the instance name or a counter.
- It is kept across anchor renewals (D4), so the principal and its grant do not change.
- It fits `google.subject`'s 127 bytes [doc: QUOTA].
- No human compares it by eye. A block printed elsewhere could print any ID, so a shown value binds nothing. The binding checks are D4's read-back and `device ls`.

**Where the anchors go, on Google: one provider per role.** Each role of each device has an X509 provider of its own, in one pool per instance (D3).
- A reader-only device has one provider, holding its reader anchor.
- A writer-capable device has two providers, a reader's and a writer's. Each trust store holds that role's one anchor, and each condition pins that role's own ID (D3).
- The X.509 page's limits table gives 3 trust anchors and 10 intermediate certificates [doc: X509, fetched again]. The REST reference states no maximum, and says each trust anchor's PEM "Must only contain one ca certificate" [doc: TS, fetched again]. One anchor per trust store is inside both.
- The Cloud Shell block still creates both of a writer-capable device's providers in one paste. The console route takes two provider forms for such a device (D7).

**The key-custody rules.** They keep ADR 0023:115-117's "reads never mint an admin token" by key separation, not only by code.
- Read commands, and every plan under `--plan` and `--confirm`, open only the reader keys. The reader leaf renews silently at half its life inside any command, with the reader anchor key. *(2026-12-02, M3b.7: built for the reader on the certificate route, which only test fixtures record until M3b.14. The read commands, `world`, `ps`, `costs`, `usage` and `logs`, and the plans that read the cluster, under `--plan` and `--confirm`, open the identity store and the reader's keys alone, through `OpenForRead`, which may renew the reader's leaf in `identity/reader/`, as `world`'s help and the plans' help now say (the M3b plan's N10); `instances` and the plans' gates only stat the reader's role. Three tests hold it over fakes, with `identity/writer/` at mode 000 (§19).)* *(2026-12-04, M3b.8: and so does an interactive run, in a terminal, of a command whose plan reads the cluster, up to its question, where the record names a reader route whose reader `reader grant` verified (the M3b plan's N1, at its default): it reads its plan as the reader, and only stats the writer's role. With `identity/writer/` at mode 000, `ps` and `storage key pin --plan` still succeed, and only the reader's leaf files change (§20).)*
- The writer leaf key opens only in a command after its consent (`--confirm`, or a terminal's question), or at enrolment: for D4's one verification exchange and, in `install`, its one read of the project's number (D7). It never opens in a read command or a plan. *Proposed, for the operator to confirm:* on the CLI, `--yes` also counts as that consent wherever a command accepts it today, so a scripted run can still write. On the Mac, the broker keeps ADR 0023:116's `--confirm` alone. *(2026-11-26, M3b.1: confirmed by the operator with §9's question 24's default; built as `ConsentYes` (§12), wired at M3b.8.)* *(2026-12-04, M3b.8: built for every command that writes to a cluster, on the certificate route, which only test fixtures record until M3b.14. The writer's keys open only through `OpenForWrite`, after the command's consent, which `writerConsent` alone gives: `--confirm` once the recomputed plan matched (`ConsentConfirmed`), a terminal's yes (`ConsentAnswered`), or `--yes` (`ConsentYes`), so `ConsentYes` is now wired. `openRole` refuses a writer asked for with no consent, kind `internal`, before anything of it is opened. The writer never opens under `--plan`, and under `--confirm` only after the comparison; under `--yes`, and after the yes on a record that names no reader route, it reads what the command's plan needs itself. Before a question its role is only stat'ed (`writerReadyHere`). `--yes`'s limits stay in each command's own `--yes` refusals, and "`--yes` never selects fallback 3" is read as `install`'s choice of route (M3b.14). The writer's openings at enrolment are not wired (M3b.14, M3b.16) (§20).)*
- The writer anchor key opens only to renew the writer leaf inside such a command, or in `device renew`. It also opens at enrolment, in `install` and `device add --role writer`, and when `device renew` makes a new anchor, to issue the first writer leaf under that anchor, which is exchanged once for verification (D4). So a writer leaf may lapse while unused; the next consented command renews it before its exchange. *(2026-12-04, M3b.8: built for a consented command: `OpenForWrite` opens the writer's anchor key only when the writer's leaf is due, and then renews the leaf in `identity/writer/`, only after consent, as the help of the commands that write now says: opening the writer on the certificate route may renew its leaf on this machine (the M3b plan's N10, for the writer). A no at the question leaves `identity/writer/` byte-identical, and a yes changes only `writer/leaf.key` and `writer/leaf.crt` (`TestAWritersDueLeafIsRenewedOnlyAfterConsent`). `device renew`, `install`'s enrolment and `device add --role writer` are not built (§20).)*
- On the Mac at M5, the broker holds all four keys in the Secure Enclave and issues reader tokens by default, and a writer token only to a child started with `--confirm` (ADR 0023:116, :195).

**AWS** and **Azure:** D7.

**Why.**
- **Two roles, two anchors.** With one principal per device, every read on the CLI, a terminal `farcast`, Linux and Windows would open a key that mints writer power, and the anchor key could mint any number of such leaves. ADR 0023:115 names the outcome: "the read path would become the most privileged path". Two anchors with their own principals and grants make Google refuse a reader key's attempt to act as the writer (M3a's N7 chain carrying the writer ID, N9 and N10), so the split holds outside the Mac's broker too.
- **One provider per role.** With two anchors in one provider, keeping the reader's key from reaching the writer would depend on Google enforcing the anchor's path length. The reader anchor's key can make an intermediate CA whose CN is the writer ID, and the condition, which reads the leaf's immediate issuer, would then admit a writer principal. None of the Google pages read for this design says that X.509 federation enforces path length, so it is [unverified]. A provider per role needs no such assumption: the reader's provider admits only the reader ID, and the writer's provider trusts only the writer's anchor, so a chain the reader anchor's key made is refused at both, whatever the verifier does with path length [ran: `twoanchor/perrole_test.go`, against fakes]. Path length then bounds nothing across roles or devices, and M3a's N7 records it for information. N7's chain carrying the writer ID still gates: accepted at either provider, it fails M3a as N9 or N1 does (§6).
- **It is the documented common shape.** AWS requires the anchor to be CA:true with Certificate Sign and the end entity to be CA:false with Digital Signature [doc: RA-TRUST]. One pair per role serves both providers.
- **Two keys per role,** because neither provider documents a CA and a leaf sharing one key [unverified]. M3a measures the shared key (V2), so that a later dated note may halve the key count. *(2026-11-23, M3a walked: V2 was accepted in S1, and its token impersonated the reader's account (information); the key count stays as it is until a decision.)*
- **Random role IDs.** A CN that is the lowercase hex SHA-256 of its own key would let Google find every FarCast anchor it holds with one hash, with no false positives. After the first anchor renewal it would also stop being true. A random ID marks nothing; it is a pseudonym (D11).
- **Privacy.** The certificate carries a random ID, a public key, a random serial and dates. Nothing in it says FarCast or names the instance. The profile's shape is still a set of traits shared by every FarCast anchor, listed in D11.
- **Human-only enrolment** holds by construction [inf] (ADR 0023 Choices 5, :229, answered 2026-11-22). An anchor reaches Google only by a human's paste, and an anchor can only ever renew its own role on its own device, because its provider trusts it alone and its condition names only its own ID (D3). It holds only while no account the writer can act as holds pool-admin rights, by actAs or through GKE's Workload Identity (D4's *How it holds*).
- **390 days for the anchor.** It meets the 390-day rule whether Google applies it to anchors or only to leaves [unverified], and a device that is forgotten, or stolen unnoticed, stops on its own within about a year. *(2026-11-23, M3a walked: V6, an anchor backdated 400 days and valid two years, and V7, valid five years, were admitted and exchanged, while a 430-day leaf was refused (I4), so the rule binds leaves and not anchors [inf].)*
- **The offline mechanics pass** [ran]: `twoanchor/`, a prototype in the scratch directory, not kept; `go -C twoanchor test -race ./...` and `go vet`, against loopback fakes of STS's exchange and IAM Credentials. It builds this profile exactly: random IDs, the issuer-equals-subject condition, 390-day anchors with clientAuth and path length 0, 90-day leaves, NotAfter = NotBefore + lifetime, every key behind an opaque `crypto.Signer`.
  - Each anchor PEM is 644 or 648 bytes, twelve lines, so each trust store is one such PEM. A leaf PEM is 635 or 639 bytes. The sizes vary with the signature's and the serial's encoding (twenty runs).
  - `perrole_test.go`, written for v3, walks the default: a writer-capable device with a reader provider and a writer provider, and a reader-only device with one. Against the fakes: each role's leaf exchanges at its own provider and impersonates its own SA only; the reader's federated token gets 403 at the writer SA, and the writer's at the reader SA; a reader-anchor leaf carrying the writer ID is refused at the reader provider by the condition and at the writer provider by the trust store; each role's leaf is refused at the other role's provider; a `subject_token` that is not the handshake's leaf, a missing client certificate, a foreign CA, another device's leaf or ID, an expired and a not-yet-valid leaf, and an intermediate under a path-length-0 anchor are refused; a replaced writer anchor with the same ID works and the old one's leaf does not; a deleted writer provider stops the writer and leaves the reader working.
  - It also stands in for a verifier that ignores path length: an intermediate the reader anchor's key made, naming the writer ID, is refused at both per-role providers, and one naming the reader ID reaches the reader SA only. `twoanchor_test.go`, v2's, shows the same chain reaching the writer SA when both anchors share one provider. That is why the default changed.
  - `twoanchor_test.go` also sends T1's four chain shapes, and its `TestProfile` checks the templates.
  - This is a fake, not Google. It shows the client mechanics and the logic of the trust store and the condition only. v1's `variantb/` used another profile (a key-derived ID, a five-year anchor with no EKU, a subject-only pin), and its 615-byte figure does not apply here.

**Rejected.**
- **ADR 0020's instance CA as the anchor.** Its CN is `FarCast Instance CA: ` and the instance (`fatline/internal/crypto/crypto.go:245`). It lives two years (`crypto.go:44`). It is minted only at `connect`, after `install` needs a cloud identity (`farsight/cli/internal/cli/connect.go:643`). Whoever holds `ca.key` could enrol Google identities with no human step. And presenting its leaves to Google would let Google compute `LeafToken`, which `fatline/identity/identity.go:111-121` keeps unknown to the cloud [read].
- **A per-instance federation CA.** Its holder enrols any device with no paste, which breaks Choices 5, and its theft compromises every device until each is re-pasted.
- **One self-signed certificate as both anchor and leaf** (the first prototype's shape). It is undocumented on Google and forbidden on AWS. M3a measures it as V3. *(2026-11-23, M3a walked: V3 was accepted in S1, and its token impersonated the reader's account (information).)*
- **One principal per device for both roles** (v1). It made every read hold writer-capable material.
- **A role ID that is its own key's fingerprint** (v1). It marked every FarCast anchor.

**Why the other answers lost.**
- **Two anchors in one provider** (v2's default). It kept one console form, one provider in `device ls` and one delete per device. It lost because the reader/writer split would then rest on Google enforcing the anchor's path length, which none of the Google pages read says it does (above).
- **Two leaves under one anchor** (the critique's first suggestion), with distinct subject CNs. It lost to two anchors: the one anchor key is opened to renew the reader leaf silently, and it can also mint the writer leaf, so the read path would still hold writer-capable material.
- **Anchor life.** The operator's five years and uniformity's two years lost to privacy's 390 days: a shorter-lived trusted key is the security pillar's side of the trade. The operator may lengthen it if M3a shows the rule binds leaves only (§9, question 6). *(2026-11-23, M3a walked: V6 and V7, anchors valid two and five years, were admitted and exchanged, and a 430-day leaf was refused (I4), so the rule binds leaves alone [inf]. The choice stays the operator's.)*
- **Leaf life.** Privacy's seven-day leaves lost to 90 days, which matches `leafValidity` (`crypto.go:45`). Within a role both keys share one custody (one 0600 directory, or one Secure Enclave), so a shorter leaf protects nothing the anchor key does not also expose [inf].
- **NotBefore.** Privacy's NotBefore truncated to the UTC day lost: a midnight NotBefore would be a profile marker of its own [inf], and the creation date is already in Admin Activity. One hour back is the reader certificate's precedent (`readerinit.go:209`) [read]. *(2026-12-02, M3b.7: that precedent is now `readerinit.go:290`.)*

**Costs.**
- Four keys on a writer-capable device: two Secure Enclave pairs on the Mac at M5, four 0600 files elsewhere. V2, an anchor and its leaf on one key, would halve it if M3a shows Google accepts it. *(2026-11-23, M3a walked: V2 was accepted in S1, and its token impersonated the reader's account (information).)*
- Two providers per writer-capable device: two console forms, two providers in `device ls`, two deletes at revocation, and twice the providers per pool, whose limit is undocumented [doc: QUOTA].
- Each anchor key is a long-lived signing secret Google trusts. The writer anchor's power is the installer's project-wide roles, with actAs on the node account alone and revocable per device. It is confined to one instance only where the project holds one instance.
- A paste per device per instance each year (D4), covering all its providers.
- At M5 the Swift app must build the leaf's to-be-signed bytes with no ASN.1 library: a fixed template and Go conformance vectors, as ADR 0020's request is built (ADR 0020:159-164; ADR 0021 decision 7).

### D3. Mapping, condition, grants and names *(proposed)*

**Decision.**
- **Mapping:** `google.subject = assertion.issuer.dn.cn`. That is the role ID, fixed by the role's anchor and stable across leaf renewals. The page lists `issuer.dn.cn` among the mapping attributes, and its examples use the `assertion.` prefix [doc: X509, fetched again]. Nothing else is mapped: no `attribute.*` key, no `google.groups`.
- **Condition, per provider:** the issuer CN equals the subject CN, and equals that provider's one role ID, quoted:
  `assertion.issuer.dn.cn == '<the role ID>' && assertion.subject.dn.cn == '<the role ID>'`.
  A writer-capable device's reader provider names its reader ID, and its writer provider its writer ID. No condition names two IDs.
- **Principal:** the documented `principal://` form for a pool subject, ending in `/subject/` and the role ID [doc: X509]. Hex keeps `/`, `+` and `=` out of the path.
- **Grants:** the reader ID's principal gets `roles/iam.workloadIdentityUser` on the instance's reader SA only. The writer ID's principal gets it on the writer SA only. Neither gets a project or cluster role (D5).
- **Names:** the pool and the three SAs, the reader's, the writer's and the nodes', get random IDs drawn per instance, and each provider a random ID drawn per device and role, each from the alphabet its ID allows, starting with a letter, with no fixed prefix. None says `farcast`, names the instance or names the role, and none is derived from the instance name. No display name and no description is set. The IDs are kept as non-secret coordinates in the instance's record.
- **The privacy alternative,** a constant subject per role in place of the role ID, is measured in M3a as V8 and revisited at M3b's walk (below). *(2026-11-23, M3a walked: V8 was accepted in S1, and its token impersonated the reader's account (information).)*

**Why.**
- **Pool scope.** Principals are scoped to the pool, not the provider [inf, from the documented principal form]. The mapping takes the leaf's issuer's CN, so a leaf whose own CN names another ID still maps to its anchor's ID. But without the condition, a device's anchor key could make an intermediate CA named with another device's ID, issue a leaf under it, and act as that device, unless Google enforces the anchor's path length 0 [unverified]. That is the X.509 form of ADR 0023:161's caveat. The condition's issuer clause names only this provider's ID, so any other ID is refused here. Its subject clause refuses a leaf whose own CN names another ID. *(2026-11-23, M3a walked: N7 (i) was accepted, so Google builds chains through intermediates the client sends and does not enforce the anchor's path length 0 [inf]. N2 (b), an intermediate carrying another device's ID, was refused 400 unauthorized_client at both checks, so by the condition's issuer clause [inf].)*
- **Issuer equals subject.** It ties the principal to the leaf's issuer. The issuer CN is the leaf's immediate issuer's, and a holder of the provider's one anchor key can make an intermediate CA with any CN. In a provider per role that gains nothing: the condition refuses every CN but the provider's own ID, so such an intermediate can only name the role its maker already holds [ran: `perrole_test.go`, against fakes]. Whether Google enforces path length 0, or builds chains through intermediates the client sends, is recorded in M3a's N7 for information. *(2026-11-23, M3a walked: N7 (i) was accepted, so Google builds chains through intermediates the client sends and does not enforce path length 0 [inf]. N7 (ii) and (iii), a writer-ID intermediate under the reader anchor, were refused at both providers, so such an intermediate gained nothing.)*
- **The leaf's `sha256Fingerprint`** changes with every leaf [doc: X509], so it cannot be the subject.
- **One grant per role** keeps least privilege, and enforces in Google what D2's key custody enforces on the device: a reader key reaches only the reader SA.
- **Random object IDs.** The reader's name today is `farcast-reader-` and eight hex characters of the instance name's hash (`farsight/cli/internal/cli/reader.go:20-27`), with the display name `FarCast reader for` and the instance name (`readerinit.go:412-414`) [read]. That names the product and the instance to Google IAM, and the hash is guessable and repeats in every project. A deleted pool's or provider's ID stays reserved for about 30 days [doc: MGMT, PROV], so IDs derived from the instance name would also collide on a reinstall. *(2026-12-02, M3b.7: those lines are now `readerinit.go:497-499`.)*

**V8, the alternative kept open.** A provider could map `google.subject` to a constant per role, drawn at random per instance, so that every device's reader shares one principal and every writer another.
- **What it gains.** The bindings name the two constants once, at install, so enrolling a device adds no `SetIamPolicy` entry with its IDs. Delegation entries of services that log delegation carry the constant. `fatline/identity/identity.go:111-121` names a stable per-device pseudonym in a provider-ingested log as a harm for FatLine's leaves [read].
- **What it does not gain.** Each provider's condition still names its role ID, and each provider's creation is in Admin Activity. The device count stays visible, one or two providers per device. So the gain is smaller than v1 stated.
- **What it costs.** It goes against Google's advice of a unique, unchanging subject [doc: X509]. Revocation could no longer cut one device's live federated token by removing its binding. Google's own logs could no longer tell devices apart.
- **The rule.** If M3b's walk finds Artifact Registry or Cloud Storage delegation entries carry the role ID, and V8 passed, the operator decides between the two (§9, question 12).

**Why the other answers lost.**
- **Default mapping.** Privacy's default mapping (`assertion.subject.dn.cn`) lost to the issuer's CN, because the leaf's subject is the device's choice and the issuer is chain-verified. The condition pins both, so the difference is only which field names the principal.
- **Pool-wide grant.** Uniformity's grant to the whole pool (`principalSet` and `*`) lost: it makes every enrolled device a writer, and any provider added to the pool, rogue or phished, a writer at once.
- **Fixed prefixes.** The operator's prefixes (a letter and a hyphen per object kind) lost to random IDs, because a fixed pattern across every FarCast pool is itself a mark [inf].
- **A two-clause condition over a device's two IDs** (v2's, with two anchors in one provider). It lost with that shape (D2).
- **Mapping from the subject CN with a role suffix** (the critique's two-leaves shape). It lost with that shape (D2).

**Costs.**
- The console route has one more field per provider, the condition, which the guide shows with a copy button. D4's read-back catches a mistake.
- Random IDs are unreadable in Google's console; the app labels them.
- The marks that exist today stay until a separate decision (§9, question 13):
  - cluster names `farcast-` and the instance (ADR 0023:256);
  - the repository prefix and its labels (`planck/internal/providers/gke/registry.go:44-48`, `:705`), which `registry.go:44-47` chose for recognisability on purpose;
  - the `farcast-` bucket prefix (`datasphere/internal/providers/gcs/gcs.go:28`), which the writer's storage condition names in the project's IAM policy (`docs/runbooks/phase-3-validation.md:60-65`);
  - the installer account's name (`docs/runbooks/phase-1-validation.md:67`);
  - the user agent and field manager `farcast` (`farsight/cli/internal/kube/client.go:13-18`) [read].

### D4. Enrolment, revocation and renewal *(human only: accepted 2026-11-22; the mechanics proposed)*

**Decision, accepted 2026-11-22 (ADR 0023 Choices 5).** Only a human enrols a device. Every device addition, renewal and revocation is a human's paste, and no FarCast identity can enrol devices. *Proposed reading, for the operator to confirm:* the renewal in those words is a device's anchor renewal (`device renew`), which is a human's paste. A leaf's renewal on the device, under an anchor a human pasted, is neither an enrolment nor such a renewal: it adds nothing Google trusts.

**How it holds (proposed).** No FarCast identity holds pool-admin rights or any right over a project's or a service account's IAM policy. The writer SA's role list is an allowlist, tested in the setup generator, that excludes `roles/iam.workloadIdentityPoolAdmin`, `roles/iam.serviceAccountAdmin`, `roles/resourcemanager.projectIamAdmin` and `roles/iam.serviceAccountTokenCreator`. **The actAs rule:** the writer's `roles/iam.serviceAccountUser` is granted on the node service account alone, never at the project level, and the allowlist test checks that. Phase 1 grants it project-wide today (`docs/runbooks/phase-1-validation.md:76-78`), and with `roles/container.admin` that lets the installer run a node as any service account in the project and take its token [inf], so any such account holding pool-admin rights would let it enrol a device with no paste.
- **The node account** is to be a dedicated per-instance one (ADR 0007 decision 3's recorded follow-up), because the default compute account keeps its automatic project Editor grant wherever that grant is not disabled (ADR 0007:34); whether Editor covers pool admin is [unverified]. The actAs rule is built so that it does not rest on that grant. M3a's P9 records the organization's effective `iam.automaticIamGrantsForDefaultServiceAccounts`, which decides whether a new project's default compute account gets it [inf]. The setup block makes the node account, with a random ID and no display name (D3). It holds `roles/container.defaultNodeServiceAccount` on the project, the minimum GKE documents for a node account [doc: GKESA], and the pull grant on the instance's repository, which the writer applies when it ensures the repository (ADR 0007 decision 3). It holds no other role. *(2026-11-23, M3a walked: P9 read `iam.automaticIamGrantsForDefaultServiceAccounts` enforced in the operator's own organization.)*
- **What planck must change for it.** `buildCluster` sets no node account today, so Autopilot nodes run as the default compute account (`planck/internal/providers/gke/client.go:160-174`), and `grantPull` binds the pull role to that account (`planck/internal/providers/gke/registry.go:63-68`, `:384-399`) [read]. M3b has `buildCluster` name the dedicated account through the cluster's autoprovisioning defaults (the vendored API's `AutoprovisioningNodePoolDefaults.ServiceAccount` [read]; that Autopilot takes it at creation is [inf]), has `grantPull` and the instance's metadata name it in place of the default account, and tests that the create request names it (§7). Until then the writer needs actAs on the default compute account, and with it whatever that account holds. *(2026-11-30, M3b.4: built, wired into no command: `buildCluster` names the account through the autoprovisioning defaults, `get` reads it back, `waitReady` refuses nodes that read back as another, and `grantPull` names it with no project-number lookup; an empty account keeps the default compute account until M3b.14, and the instance's metadata names it from then (§16).)*
- **A second route, through GKE's Workload Identity.** `roles/container.admin` alone lets the writer make a cluster in the project, and a namespace and a Kubernetes ServiceAccount of any name in it. Such a ServiceAccount is a principal of the project's one pool, `$PROJECT.svc.id.goog`, named by namespace and name (`farsight/cli/internal/cli/grants.go:41`). So the writer can act as any such principal, and as any Google account that grants one `workloadIdentityUser`, with no actAs [inf]. The property therefore also needs that no principal of that pool holds pool-admin, project-IAM or service-account-IAM rights, directly or through an account it can impersonate. FarCast's own grants to such principals are the bucket grant and the push grant, and neither carries those rights (`storagedeploy.go:1340`; `buildgrant.go:43`) [read]; another workload in a shared project may hold more.
- **The two Workload Identity counts.** The setup block prints them, counts only, before it creates anything (D7). Each is expected to be 0. If either is not, the block asks y/N to go on, and a no stops it with nothing created. The counts are not pasted back, so `install` never sees them. *(2026-12-01, M3b.5: as `setupblock` renders them, the y/N is also asked when a count was not read in full: a role that could not be described, or the project's or an account's policy that could not be read (§17, departure 9).)*
  - *Those rights* are the permissions `iam.workloadIdentityPoolProviders.create`, `iam.workloadIdentityPoolProviders.update`, `resourcemanager.projects.setIamPolicy` and `iam.serviceAccounts.setIamPolicy`. A role carries them if its permission list holds any of them, a basic or custom role included.
  - *A member of that pool* is written in either form: `principal://` or `principalSet://` on the pool `$PROJECT.svc.id.goog`, as `grants.go:39-41` writes it, or `serviceAccount:$PROJECT.svc.id.goog[…]`, the form GKE's Workload Identity pages use to link a Kubernetes ServiceAccount to an account [unverified: not among the pages read].
  - The first count is the bindings, on the project and on each of its accounts, of a role carrying those rights to a member of that pool. The second is the project's accounts that hold such a role and let such a member act as them: a binding, on the account or on the project, to such a member, of a role whose permission list holds `iam.serviceAccounts.getAccessToken` or `iam.serviceAccounts.actAs`, `roles/iam.workloadIdentityUser` and `roles/iam.serviceAccountTokenCreator` included. *(2026-12-01, M3b.5: built wider: such a role is also one whose permission list holds `iam.serviceAccountKeys.create`, `iam.serviceAccounts.signJwt` or `iam.serviceAccounts.signBlob`; signJwt's and signBlob's exchange for the account's token is [inf] (§17, departure 14).)*
  - Not counted: bindings inherited from a folder or the organization, which the block does not read, and chains through more than one account.
- Until M3b's build settles both routes, "by construction" is [inf]. It holds by construction only in a project that holds one instance and nothing else.

**The first device** is enrolled inside `install` (D7). It is writer-capable: two providers, two anchors, two leaves, two grants.

**Adding a device.**
1. On an enrolled device, `farcast device coordinates $INSTANCE` shows the instance's non-secret coordinates line (D7). *(2026-12-01, M3b.6: the line's format is fixed in `setupblock`, with its parser and renderer, wired into no command: the tag `c1`, then the project's ID and number, the pool's ID, the three SAs' IDs, the region and the cluster's name, nine fields, none absent. `device coordinates` prints it from M3b.15 (§18, departure 2).)*
2. On the new device, `farcast device add $INSTANCE --role reader|writer` takes that line, typed or pasted. The role defaults to reader. The command makes the role keys and a first leaf per role, and shows the anchor PEMs, a Cloud Shell block with its digest, and the console steps.
3. The block, or the console steps, create the device's one or two providers, one per role, each with its anchor and D3's mapping and condition, and the device's one or two bindings. *(2026-12-01, M3b.5: the block is rendered, as `AddDevice`, wired into no command, and the console steps beside it are not built. It stops before it changes anything if it cannot read the project's number, if the project's list of enabled APIs is read and lacks the IAM API, or if the pool is absent or `DELETED`, or its read fails otherwise (§17, departures 1, 15 and 16).)*
4. When the human says the paste is done (Enter at the prompt, or the app's Done), the device exchanges and verifies. It retries with backoff within a bound, under M3a's settle rule (§6), because IAM changes take time to apply. Nothing is pasted back. *(2026-11-23, M3a walked: the settle rule's deltas (§6's note): provider changes applied by the first try, within 3 s of their marks; a new binding's first impersonation took up to 78 to 79 s from its mark (V1c's console grant), a lower bound on the settle from the change; a removed binding took effect within 62 s of its mark.)* *(2026-12-01, M3b.6: built, as `verifyEnrolment` under the settle rule's port in `settle.go`, wired into no command: every step's bound is 10 minutes from one mark, taken once the input is checked, and each step's waits start again at 5 s. A refused exchange or impersonation, no answer, and IAM's refusal of the read-back's read are tried again until the bound; anything else is final at once, and a read that answers and does not match is not tried again (§18, departures 6 and 7).)*
5. It ends by printing the device's provider IDs and their roles, one non-secret line. *Proposed:* the human may give that line to `farcast device known $INSTANCE` on each other enrolled device, so its `device ls` labels them, and a revocation run there can name them. *(2026-12-01, M3b.6: the line's format is fixed in `setupblock`, with its parser, renderer and check, wired into no command: the tag `d1`, then the pool's ID and the provider IDs, the reader's first, with `-` for the writer's on a reader-only device. It carries the pool, so `CheckDeviceLine` refuses another instance's line. `device add` prints it from M3b.16, and `device known` checks it from M3b.15 (§18, departure 1).)*

**Adding the writer role to a reader-only device.** On that device, `farcast device add $INSTANCE --role writer` makes the writer anchor and leaf, and prints one block. The block creates the writer's own provider (the writer anchor, D3's mapping, the writer's condition) and binds the writer ID's principal on the writer SA. That is one paste, and the reader's provider is not touched. Run on that device, `device rm $INSTANCE --role writer` does the reverse: it prints the lines that remove the writer binding and delete the writer's provider, and erases the writer keys. *(2026-12-01, M3b.5: `device add --role writer`'s block is rendered, as `AddWriterRole`, wired into no command; it stops where `AddDevice`'s does, at the project's number, the IAM API and the pool (§17, departures 15 and 16).)*

**Verifying every enrolment, install's included.**
- For each role: an exchange at that role's provider, and `generateAccessToken` for that role's SA. *(2026-12-01, M3b.6: built, in `verifyEnrolment`, wired into no command: per role, the reader first, one exchange at its provider and one impersonation of its own account, with the cluster's scopes, under the settle rule (§18).)*
- **The read-back.** The reader reads the device's providers back, holding `roles/iam.workloadIdentityPoolViewer` [unverified role name]. The device refuses unless each trust store holds exactly that role's one anchor, and the mapping and the condition are exactly what it made. *(2026-11-23, M3a walked: `setup.sh` added this role, by this name, as the reader's account's one project grant, and T4's read-back on that account's token answered 200 with every field matching. So the name holds and the role suffices for the read-back; whether it is the smallest such role was not measured.)* *(2026-12-01, M3b.6: built, in `verifyEnrolment`, wired into no command. The reader, through `NewIAMReader` on the reader's credential alone, reads each role's provider under the settle rule, and `devicekey.CheckNamedProvider` holds it to what the device made: the name, `ACTIVE` and enabled, no display name and no description, D3's mapping, the role's condition, its one anchor and no intermediate. A read that answers and does not match fails at once (§18).)*
- **No decoy exchange.** v1 sent a decoy leaf at every enrolment. If M3a passes, its gating negatives show that Google enforces such a condition (§6), and the read-back checks each provider's condition text.
- A failure names the field to fix, and nothing billable has started. *(2026-12-01, M3b.6: a failure of `verifyEnrolment` names the role and the step, then kube's, devicekey's or the settle rule's fixed words, which for a read-back that does not match name the field, as in "the provider's trust store is not what this device made"; never a body, token, email, ID or number (§18).)*
- **The block's digest** is shown beside it, as ADR 0023:219 asks. Like any value a block prints, it binds nothing about a block that came from elsewhere. The binding checks are the read-back and `device ls`.

**Listing devices.** `farcast device ls $INSTANCE` reads the pool's providers through the reader. It shows each provider, names the role of those this machine made or was told of by `device known` (proposed), and marks every other provider as unknown, another enrolled device's included. `world` carries the same mark. On a machine told of every device, a rogue or phished provider in the instance's own pool is the one unknown. Otherwise the human must account for each unknown provider, and a rogue one shows only as one more. A binding of another principal on the writer SA does not show: the reader cannot read the SAs' IAM policies. Nor can `device ls` pair the providers of a device this machine was not told of, because nothing in Google links a device's two provider IDs.

**Revoking a device.** `farcast device rm $INSTANCE <provider>…`, where each `<provider>` is a provider's ID as `device ls` shows it, or FarSight, prints the lines that:
1. remove the device's principals' bindings on both SAs, whatever each principal's role, which stops new SA tokens once IAM applies it;
2. delete its providers, one or two, which stops new exchanges.

Each line skips an object that is absent (D7's *Pending installs*). The human runs them. A principal ends in its role ID, not its provider's ID, so for a provider this machine did not make `device rm` first reads that provider's condition through the reader, as the read-back does, and takes the role ID from it. The console route works from any browser, so a lost device is revoked from anywhere: on each operator SA's permissions page, remove the device's principals' grants; then the pool, each provider, Delete. `device rm` erases this machine's keys only for a role whose provider it names and this machine made. From another machine, a lost writer-capable device's revocation must name both its providers. That machine knows them only if it was told of them (`device known`); otherwise nothing there says which unknown providers are the lost device's. *(2026-12-01, M3b.5: the lines are rendered, as `DeviceRm`, wired into no command, and the console steps beside them are not built. Absent is as D7's Pending installs now pins it; a read that fails otherwise keeps the object, and the block then says the revocation is not complete. It stops before it reads or removes anything if it cannot read the project's number, or if the project's list of enabled APIs is read and lacks the IAM API (§17, departures 1, 12 and 15).)*

What is left after a revocation [inf; M3a measures it]:
- an SA token already issued, for up to one hour;
- if Google lets a federated token issued before the deletion still impersonate, up to about two hours. Removing the bindings first narrows it. *(2026-11-23, M3a walked: P7 measured it. Removing a binding stopped an issued federated token's impersonation within 62 s. After a provider's disable or deletion, new exchanges were refused within 2 s, but tokens already issued impersonated until they expired, about an hour later. Removing the bindings first holds.)*

FarSight warns before revoking an instance's last writer-capable device. The instance keeps running and billing, and an Owner can always enrol again.

**Renewing.**
- **The reader leaf** renews silently at half its life, with a new leaf key, inside any command, with no network and no human. *(2026-12-02, M3b.7: wired for the reader on the certificate route: a command that opens the reader for a read or a plan opens its keys through `OpenForRead`, which renews a due leaf in this machine's identity store, `identity/reader/`, with no network; `world`'s help and the plans' help say so (the M3b plan's N10). Only test fixtures record such a reader until M3b.14 (§19).)*
- **The writer leaf** renews the same way, but only inside a consented command or `device renew` (D2's custody rules). *(2026-12-04, M3b.8: built inside a consented command, on the certificate route, which only test fixtures record until M3b.14; `device renew` is not built (§20).)*
- **The anchors.** From 45 days before an anchor's end, every command and FarSight warn. `farcast device renew $INSTANCE` makes a new anchor key and a new anchor for each of the device's roles, each with the **same role ID as its CN**, and a block, or console steps, that **replace each provider's trust store with its new anchor alone**. That is one paste for all the device's providers. The principals, mapping, conditions and grants do not change, and the old anchor keys stop once the trust-store update applies, within the settle bound M3a measures (P6). The device then exchanges, under the settle rule. If M3a shows a trust store cannot be replaced (P6), renewal becomes new providers and new bindings plus the old providers' revocation, in one block. *(2026-11-23, M3a walked: P6 replaced the trust store by the paste and in the console's edit form, and both committed.)*
- **A missed renewal** stops that device. The instance keeps running and TechnoCore keeps enforcing the cost limit in the cluster. The same block, pasted late, recovers it. *(2026-12-01, M3b.5: the block is rendered, as `Renew`, wired into no command, and no console steps beside it are built. It recovers the device only where the IAM API is enabled: where the project's list of enabled APIs is read and lacks it, the block stops with nothing changed, and a paste after that API is enabled recovers it (§17, departures 1 and 15).)*

**Releasing.** `release` prints one block that deletes the providers, the pool, the three SAs and their bindings, bindings first and the node SA after the cluster, each line skipping an object that is absent. That extends the reader lines it prints today (ADR 0023:238's 2026-11-14 note). *(2026-12-01, M3b.5: rendered, as `Release`, wired into no command. It removes every binding of the pool's principals on the three accounts, then the grants; deletes the providers the record names, then every other provider still listed that is not `DELETED`, then the pool; and deletes the accounts, the node account last, only when nothing above was incomplete. Where the pool's providers cannot be listed, it says any the record does not name go when the pool is deleted [inf: a pool's providers go with it], and a provider the record names that it could not read says "not read" alone. Like every teardown, it stops before it reads or removes anything if it cannot read the project's number, or if the project's list of enabled APIs is read and lacks the IAM API (§17, departures 7, 13, 15 and 17).)*

**Why the other answers lost.**
- **An enrolled device that may add providers** (ADR 0023 Choices 5's other answer). The operator chose human only on 2026-11-22. A device that can add providers holds pool-admin rights, so one stolen device could enrol keys that outlive its own revocation (ADR 0023:229).
- **Renewal as add-plus-revoke.** Privacy's and uniformity's renewal (a new key, a new ID, new bindings, then the old revoked) lost to replacing the anchors in place. It is fewer console steps, and the privacy gain is nil: Google sees the old provider go and the new one come in the same pool on the same day [inf].
- **Keeping old and new anchors.** The operator's `[old, new]` trust store lost to the new anchor alone, so the old key stops once the update applies. With one anchor per provider it would fit the page's limit of three [doc: X509]; v2's second reason, four anchors in one trust store, is gone with v2's shape.
- **Writer by default.** The operator's "every added device gets both roles" lost to privacy's reader by default.
- **No bindings at enrolment.** Uniformity's binding-free enrolment came from its pool-wide grant (D3).
- **Polling STS** every 5 seconds for 15 minutes after the paste (v1) lost to an exchange when the human says done. Polling leaves the same run of refused exchanges in STS's Data Access log at every enrolment, where that log is on.

**Costs.**
- Every add, role change, renewal and revocation needs a human with IAM admin rights on the project. That is the price of human-only enrolment.
- Revocation is not instant.
- The reader's pool-viewer role exposes the pool's configuration, which is public material, to reader tokens.
- A lost Mac's Secure Enclave keys cannot be backed up (ADR 0021:358), so recovery is a new enrolment.

### D5. The token path: impersonation *(proposed; the installer-minted reads are decided per read in M3b's build)*

**Decision.**
1. For each role it needs, the device runs the mTLS exchange with that role's leaf, at that role's provider's audience, with scope `cloud-platform`, and keeps the federated token in memory, one per role per instance. *(2026-11-27, M3b.3: built, wired into no command, as one federated token per credential, which every copy of it and every consumer of it shares, exchanged anew once it is within 225 s of its expiry; one per role per process once M3b.7's opener builds one credential per role, since a second credential for the same role exchanges on its own (§14).)* *(2026-12-02, M3b.7: built, in `openRole`'s cache: the reader's federated credential on the certificate route is built once per identity store and role per process, under one lock, and that one is handed to every consumer, so its federated token is one per role per process. Refusals are not cached, and the record's checks run before the cache is looked up; the key routes still mint per client. The writer on the certificate route opens from M3b.8 (§19).)* *(2026-12-04, M3b.8: built for the writer too: on the certificate route the writer opens after the command's consent, in `certificateWriterCredential`, cached beside the reader's under the same lock, once per identity store and role per process, so its federated token is one per role per process as well. Each cluster client caches its own impersonated token, so a command that builds two clients makes two `generateAccessToken` calls, by design (§20, departure 24).)*
2. It calls `generateAccessToken` on that role's SA only, with `[cloud-platform, userinfo.email]` in `kube.TokenScopes`'s order (`farsight/cli/internal/kube/client.go:34-46`) and a lifetime of 3600 seconds. *(2026-11-27, M3b.3: under the M3b plan's N9, this pair is kept for the cluster client and for the reader's read of the instance's providers at IAM's API host. A Cloud Storage consumer is to take `devstorage.full_control` alone, and an Artifact Registry one `cloud-platform` alone, from a closed list (§14).)*
3. The SA token goes only to the endpoint's host, as today (`TestAuthorizationOnlyToTheEndpointHost`, `kube/transport_test.go:179`).

The rules that keep:
- Read commands, and every plan under `--plan` and `--confirm`, exchange only the reader leaf and impersonate only the reader. A command that writes exchanges the writer leaf only after its consent, and on the Mac only through the broker for `--confirm` (ADR 0023:116, :195). `TestWorldNeverOpensAWriterCredential` (`nosecrets_test.go:59`) gains "never opens a writer key". *(2026-12-02, M3b.7: built for the reader on the certificate route: `world`, `ps`, `costs`, `usage` and `logs`, and the plans of `kernel deploy`, `storage deploy`, `storage key pin`, `storage key rotate`, `build` and `run`'s deploy plan, under `--plan` and `--confirm`, exchange only the reader's leaf and impersonate only the reader's account, and the writer on that route is refused before anything of its own is opened, until M3b.8. The check is three new tests, not a gain to `TestWorldNeverOpensAWriterCredential`: `TestWorldNeverOpensAWriterCredentialOnTheCertificateRoute`, `TestReadCommandsPresentOnlyTheReaderTokenOnTheCertificateRoute` and `TestPlansOpenOnlyTheReaderKeys` (§19, departure 3).)* *(2026-12-04, M3b.8: built for the writer on the certificate route: each of the 13 commands that write to a cluster exchanges the writer's leaf and impersonates the writer's account only after its consent, and the read commands and the plans under `--plan` and `--confirm` still open only the reader's keys; in a terminal a plan that reads the cluster is read as the verified reader before the question. `TestWriterNeverOpensBeforeConsent` holds it for all 13 with a no at the first question, and the custody scan lists the one `GiveConsent` site and the one `OpenForWrite` site. The Mac's broker is M5's (§20).)*
- RBAC subjects stay the SAs' emails (`farsight/cli/internal/cli/readerrbac.go:188-191`). SA tokens stay in FarCast's `tokenCache`, with its re-mint after a 401 (`farsight/cli/internal/kube/token.go:153-199`) [read].
- **The writer SA** holds phase 1's installer roles: `roles/container.admin`, `roles/iam.serviceAccountUser` and `roles/artifactregistry.admin` (`docs/runbooks/phase-1-validation.md:72-83`), with `roles/iam.serviceAccountUser` on the node service account alone, not project-wide (D4's actAs rule). It also holds phase 3's `roles/storage.admin` under its condition, which names `farcast-` buckets (`docs/runbooks/phase-3-validation.md:60-65`). The setup block gives that condition a title drawn at random per instance and no description (D7).
- **The reader SA** holds `roles/container.clusterViewer` and the pool viewer of D4, and from M3b the resource-scoped read grants below.

**The reads that mint the installer's token today.** None of them is covered by the reader's roles [read]:
- the registry image lookups in plans: `planRegistry` mints a registry token from the installer's key (`farsight/cli/internal/cli/fatline.go:608-625`);
- `projects.get` and the repository's `getIamPolicy` in the deploy plans of `build` and `run` (`buildgrant.go:155-180`);
- `projects.get`, the bucket's `GET` (its labels) and its `getIamPolicy` in `storage deploy`'s plan (`storagedeploy.go:1140-1202`; ADR 0023:258-259);
- `storage ls`, `storage usage` and `storage cp`'s downloads, which open storage with the installer's key (`farsight/cli/internal/storage/storage.go:82-100`; ADR 0023:118);
- `secret ls`. It reads the bucket's metadata (`provider.Validate`, its labels; `datasphere/internal/providers/gcs/bucket.go:41-66`), lists the objects under each application's secrets prefix (`farsight/cli/internal/cli/secret.go:354-418`; `datasphere/store.go:179-199`), and fetches an object's header only where a listing entry's name mirror is missing or does not open (`datasphere/store.go:304-321`). It decrypts names on the device and never reads a value [read].

**The proposed default, decided per read in M3b's build:**
- From M3b these reads run as the reader. *(2026-12-02, M3b.7: not yet. A Google API call with the installer's key is now made only where the record's writer is on `google_made_key`, checked before `credentials.yaml` is read, in `cli` and in `storage.Open`, and on every other route it is refused. On the certificate route these reads are refused, by a plan after its cluster reads as the reader and by the storage and secret commands before anything is sent, in words saying the calls are not made before M3b.9: the registry's and planck's writes come as the writer at M3b.9, storage's, the secrets' and `release`'s at M3b.10, and these reads as the reader at M3b.11 (§19, departures 10 and 11).)* *(2026-12-04, M3b.8: still not. On the certificate route every command that also calls Google is refused before anything of the writer opens, until M3b.9 to M3b.11. With the writer on `google_made_key`, a plan's Google reads still mint from `credentials.yaml`, before the question where an interactive run computes its plan before it; and where the record names no registry, its ensure, a Google write, is made before the question in `connect` and `redeploy` in a terminal and on the verified-reader paths of `kernel deploy` and `storage deploy`, until M3b.9 (§20, departure 7).)*
- The reader gains read-only grants scoped to the instance's own repository and bucket, never project-wide and never the writer's. On the repository: reading images and its IAM policy. On the bucket: reading its metadata and its IAM policy, listing its objects and reading them. Which predefined or custom role is the smallest that covers each is [unverified], and is chosen in M3b's build.
- The repository is created by `install` and re-ensured by every deploying command (`install.go:204-269`; `fatline.go:496-520`), and the bucket by `storage deploy`. Neither exists when the setup block runs, and `install` has no `--plan` [read]. So the writer applies the reader's grant on the repository in `connect`'s plan, and on the bucket in `storage deploy`'s, each as a plan fact never covered by `--yes` (ADR 0023 decision 8) [inf]. The first such plan runs before its grant exists: its own lookups are stated in the plan as not yet readable by the reader, and made after the grant, under the same consent. The exact shape is M3b's build's to decide.
- `projects.get` goes from plans: the record holds the project's number, from the coordinates line or, where the line was not asked for, from `install`'s one read after verification (D7), so plans read it from the record.
- What the reader then reaches: ciphertext under opaque names, image layers, and the two resources' policies. A leaked reader token could copy the ciphertext out, and pull the instance's images, which are not encrypted: FarCast's own components and the operator's application images, in plaintext. The keyring stays on the device, so it cannot decrypt the storage ciphertext. That is more than today's reader reaches, and it is the operator's call (§9, question 9). *(2026-11-26, M3b.1: answered with this default before M3b.1; built at M3b.11.)*

**Why.**
- GKE does not log the delegating identity, so cluster entries name only the SA [doc: AUD]. Direct `principal://` grants would put the role ID into the always-on Admin Activity entries of GKE writes [inf].
- The reader/writer split is enforced by Google (one provider and one grant per role) and by the device (one key pair per role).
- GKE's authentication page describes federation as credentials that impersonate SAs and requires `userinfo.email` [doc: GKEAUTH]. GKE's RBAC page lists no pool principal among its subject kinds [doc: GKERBAC]. STS's documented scope is `cloud-platform` [doc: X509].
- A leaked reader federated token reaches only the reader SA, and a leaked writer federated token only the writer SA [inf].

**Unproven until a cluster exists.**
- That GKE's DNS endpoint accepts an impersonated token carrying the scope pair (ADR 0023:121). An impersonated token is an ordinary SA access token [inf]. *(2026-11-24, ADR 0023's M2 walked: settled by W-FED in an organization project. The impersonated reader token read `GET /version` 200, the namespace list 200 and a SelfSubjectReview 201 (shape S1). In the first run `GET /version` was first tried 9 s after the viewer grant's mark and accepted 88 s after it.)*
- That Kubernetes then sees the SA's email as the username [inf]. *(2026-11-24, ADR 0023's M2 walked: shown by W-FED: the review's username was the reader SA's email ("email matches: yes").)*
- What Artifact Registry and Cloud Storage writes record under `serviceAccountDelegationInfo`. *(2026-11-24, ADR 0023's M2 walked: not settled: W-FED made no Artifact Registry or Cloud Storage write, so this stays M3b's walk's.)*

M2's walk can settle the first two in its optional W-FED step (D9), if M3a passed in the organization project and W-FED is approved at the walk's G0a. Otherwise M3b's walk does. M3b's walk settles the third. *(2026-11-24, ADR 0023's M2 walked: W-FED settled the first two on 2026-11-24.)*

**Why the other answers lost.**
- All three designs chose impersonation. Google's own recommendation, direct grants, lost for the privacy reason above.
- **The writer for the installer-minted reads** (the critique's other option) lost: plans would then hold a writer token, which breaks ADR 0023:116's broker rule, and every `storage ls` would open the writer's keys.

**Costs.**
- Two operator SAs per instance, beside its node SA (D4), and two calls per fresh SA token.
- The writer's roles are project-wide, so one project per instance stays the full separation (ADR 0023:113, AGENTS.md:48).
- The writer's federated token can impersonate the writer, so on the Mac the broker keeps it inside the Swift app and hands the helper SA tokens only.
- The reader reaches the instance's ciphertext, and its images, which are not encrypted.

### D6. The code: hand-rolled on the standard library *(proposed)*

**Decision.** FarCast's own code, on `crypto/x509`, `crypto/tls`, `net/http` and `encoding/json`. No vendored external-account code is used. `vendor/` does not change, `VENDORED_MODULES` stays 31 (`check.sh:66`), and `exec-allowlist.txt` gains no line. *(2026-11-23: built in part in M3a's `devicekey` and `kube/federated.go`, offline and wired into no command. Where the build departs from the list below is in §11: among other things, the exchange's TLS floor is 1.3, and kubetest's fakes came with M3a.)*

- **`farsight/cli/internal/devicekey`** (new, built in M3a, wired into no command until M3b): *(2026-12-02, M3b.7: wired for the reader's read alone: `cli`'s role opener, `cli/identity.go`, opens the identity store, stats the reader's role with the new `RoleState` and opens the reader's keys with `OpenForRead`, and names none of the watched functions (§19).)* *(2026-12-04, M3b.8: wired for the writer too: before a command's question `cli/identity.go` opens the store and asks `RoleState` for the writer (`writerReadyHere`), a stat that opens no key, and it opens the writer's keys only through `OpenForWrite`, D6's consented-write opener, after the command's consent. So cli now names two watched functions, each at the one site the custody scan's `custodyCallers` lists: `GiveConsent` in `writerConsent` and `OpenForWrite` in `certificateWriterCredential`; `custodyImporters` is unchanged (§20).)*
  - per instance and per role, the anchor key and the leaf key as PKCS#8 files at 0600, with their certificates, in a new `identity/` directory at 0700 in the instance's config directory; the role IDs and the provider IDs in the instance's record;
  - D2's two templates, with the explicit authority key identifier, the random role IDs, and leaf and anchor renewal;
  - one opening function per role and purpose (read, consented write, renewal, enrolment), so that D2's custody rules are tested in one place;
  - every key behind `crypto.Signer`, so M5's broker signer and a Secure Enclave signer fit later;
  - it needs no `fatline/identity` helper, because no ID is a key fingerprint.
- **`farsight/cli/internal/kube/federated.go`** (new, built in M3a):
  - the exchange and `generateAccessToken`, their URLs Go constants with the values the X.509 page and the IAM Credentials reference give, never read from a file or the environment;
  - an mTLS token transport: `Proxy` nil, the system roots, TLS 1.2 or later, no redirects;
  - `GetClientCertificate` returns the role's leaf with its `crypto.Signer`. The client certificate is presented only to STS's host, and to IAM Credentials' mTLS host only if M3a's I1 shows that endpoint is needed; *(2026-11-23, M3a walked: it is not needed: I1's mTLS endpoint answered 200 with no client certificate, and T2's impersonations at IAM Credentials were accepted.)*
  - no `Authorization` header to STS, and the bearer only to IAM Credentials' host; *(2026-11-27, M3b.3: Q3's note on D6. The reader's service-account token goes to IAM's API host too, Q3's default, through a client of its own; no other identity's token goes there. Built, wired into no command (§14).)*
  - no `x-goog-api-client` header, and the user agent of `kube.UserAgent`;
  - response bodies size-limited and never put into an error. Errors are typed by step, status and OAuth error code. That goes beyond `tokenError` (`token.go:125-146`), which names a refusal by its status alone and never carries the body.
- **M3a's probe:** `farsight/cli/internal/cli/walkm3a_test.go`, `//go:build walk`. It calls the product code above, so what M3a walks is what M3b ships. Three pieces are probe-only:
  - V5's ES256 JWT signer;
  - a token-info check, which POSTs the SA token in the request body, never in a query string, to Google's token-info endpoint, with a firewall rule of its own;
  - a W-FED mode, which M2's walk uses (D9): three reads at a cluster's DNS endpoint with the impersonated reader token (the API server's version, the namespace list and a SelfSubjectReview), and the same reads once more with a direct federated token. *(2026-11-24, ADR 0023's M2 walked: the mode accepted a read only at 200, so the SelfSubjectReview, a create the API answers 201 Created, was retried to its 20-minute bound and "email matches" never printed. The walk ran the reads again with a probe patched by `go test -overlay`, with the operator's approval, to accept 200 or 201 and print the status; the same two lines are now in `walkm3a_test.go`.)*
  - It is built once with `go test -c` to a fixed path, so the firewall's per-binary rules hold.
  - It prints only status, OAuth error code, `issued_token_type`, lifetimes and settle times as deltas, the scope set, counts, and "email matches: yes or no". It never prints a token, key, email, project number or ID (`walkprobe_test.go:1-110`'s rule).
- **M3b's wiring** (§7):
  - `kube.Credential` (`kube/credential.go:13-20`) gains a federated variant: coordinates, the role's leaf and its signer. `newClient` mints from it beside `twoLegged` (`token.go:48-123`), and `pair` and `credentialOrigin` (`token.go:220-282`) learn its origin. `kubetest` gains a loopback STS that requires and verifies a client certificate, and an IAM Credentials fake. *(2026-11-27, M3b.3: built, wired into no command: `NewFederatedCredential`, which holds the Federation, the audience, the leaf with its signer, the account and the role; pairing by the Federation's mode, not by `credentialOrigin`; and kubetest's federation fakes, with an IAM API listener and the cluster fake's `WithFederation` (§14).)* *(2026-12-02, M3b.7: wired: `openCluster`'s step 4 takes the reader's federated credential on the certificate route from `openRole`, so every read command and every plan that reads the cluster mints through it there. The writer's credential stays the installer's key, read only for a writer on `google_made_key`, and on the certificate route the writer is refused until M3b.8 (§19).)* *(2026-12-04, M3b.8: the writer's federated credential is wired too: on the certificate route `openCluster`'s step 4 takes it from `openRole` after the command's consent, for every cluster write. The installer's key is read for the writer's cluster credential only for a writer on `google_made_key`, and only after consent (§20).)*
  - `planck.Config` (`planck/types.go:98`) and `datasphere.Config` (`datasphere/types.go:162`) gain a token-provider field for the CLI, given the reader's or the writer's provider as D5 says. It goes through the vendored `auth.NewCredentials` (`vendor/cloud.google.com/go/auth/auth.go:217-243`), with `option.WithAuthCredentials` (`vendor/google.golang.org/api/option/option.go:504`) for the cluster client (`planck/internal/providers/gke/client.go:87-100`), and `httptransport.Options{Credentials}` for Artifact Registry (`registry.go:568-600`) and Cloud Storage (`datasphere/internal/providers/gcs/client.go:96-119`). *(2026-11-30, M3b.4: built, as `Config.Tokens`, a neutral `TokenSource`, with `Ambient` beside it; the cluster client refuses a token source while `GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB` reads true, under which the library would ignore it (§16).)*
  - The SA-JSON loaders and their service-account-only guard (`registry.go:588-600`) stay, for fallbacks 2 and 3.
  - `DetectDefault` stays only in the in-cluster `datasphered`, which opens storage with no credential unless given `--credentials` (`datasphere/cmd/datasphere/main.go:315-324`) and so falls back to it (`datasphere/internal/providers/gcs/client.go:113-119`).
  - `GOOGLE_API_CERTIFICATE_CONFIG` joins the variables `hardenEnvironment` unsets (`farsight/cli/internal/cli/cli.go:66-78`) and the planck harness unsets (`planck/cmd/planck/main.go:47-57`). This is defence in depth [inf]: `GOOGLE_API_USE_CLIENT_CERTIFICATE=false` already keeps the library's certificate-based access off. *(2026-11-30, M3b.4: built, and it is not depth: unset, the libraries would still read the default configuration under HOME, so `GOOGLE_API_USE_CLIENT_CERTIFICATE=false` stays the control; three more variables are unset beside it (§16, departures 2 and 3).)*

**Why.**
- **The vendored X.509 source cannot be used.** It reads the certificate and key paths from a config file (`vendor/cloud.google.com/go/auth/credentials/internal/externalaccount/x509_provider.go:58-70`). It loads an unencrypted PEM key on every handshake, so it can never take a `crypto.Signer` or a Secure Enclave key (`x509_provider.go:200-219`; `vendor/cloud.google.com/go/auth/internal/transport/cert/workload_cert.go:94-102`). It clones the default transport, with its environment proxy. And it reads its URLs from a file, against ADR 0023:168 [read].
- **The public `credentials/externalaccount` package** is not vendored; it would keep the module count at 31 [inf]. But the vendored internal code it wraps sends `x-goog-api-client` with the Go version (`vendor/cloud.google.com/go/auth/credentials/internal/externalaccount/externalaccount.go:303`, `:424-431`). Its layered caches defeat `tokenCache`'s re-mint. And its errors carry response bodies (`vendor/cloud.google.com/go/auth/credentials/internal/stsexchange/sts_exchange.go:106-108`, `vendor/cloud.google.com/go/auth/credentials/internal/impersonate/impersonate.go:134-136`) [read].
- **Size** [ran]: `proto/wif.go`, a prototype not kept, is 224 non-blank lines, and `go test -race` passes offline against a loopback server that requires a client certificate. Product code is about 350 lines plus about 600 of tests, with the second role [inf].

**Why the other answers lost.**
- **A cross-provider interface.** Uniformity's `cloudid` package lost, because no AWS or Azure adapter is scheduled. The sameness is a product rule, recorded in ADR 0024, and an interface is written when a second adapter starts.
- **A sub-package.** Privacy's `kube/wif` sub-package lost to the operator's split, which keeps the keys apart from the wire code: the keys also serve AWS, Azure and M5's signer later.
- **A neutral user agent.** Privacy's neutral user agent for the identity path lost, for three reasons. Go's default would mark Go instead. The identity calls appear only in Data Access logs, which are off by default, while the same project's cluster writes already carry `farcast` in the always-on log. And two rules would double the work of the marks decision (§9, question 14). *(2026-11-24, ADR 0023's M2 walked: on GKE 1.36.4 the always-on log carried farcast's own cluster writes only on ConfigMaps and Secrets, 21 entries, with the agent "farcast,gzip(gfe)" (Google's front end appends the suffix [inf]); its other applies, sent as YAML, left no entry (W5).)*

**Costs.**
- It departs from ADR 0007 decision 2's "no hand-rolled JWT, signing, or token refresh" (`docs/adr/0007-instance-owned-image-registry.md:32`) and from ADR 0023:168's "the exchange and refresh stay in the vendored library". The departure is smaller than the JWT route's: the standard library signs, there is no JWT, and the refresh has been FarCast's own `tokenCache` since M2.1.
- FarCast must track changes to Google's endpoints itself.

### D7. The procedure on every provider *(accepted: the procedure and the fallback rule; the rest proposed)*

**Decision.** The same four steps everywhere:
1. the installer shows the certificates and a guide;
2. the human creates the identity in the provider's console, or by one paste of public material into its cloud shell, pasting those certificates in;
3. the human pastes back one non-secret line, where the installer cannot learn it;
4. `farcast` verifies, by minting and making one harmless read.

The app shows these on three surfaces: the provider's console, the guide, and the paste-and-drop surface, which shows the certificates with Copy buttons and takes the line back. The app never scripts the console page.
- **The console surface may not be an embedded view.** Google blocks Google Account sign-in from embedded browser frameworks [doc: WV-2020, WV-HELP], and its OAuth policy names WKWebView among the web views that do not comply [doc: WV-2021]. Whether the Cloud console's own sign-in fails inside a macOS WKWebView is [unverified]. If it does, the console surface is the system browser beside the app, with the guide and the paste surface in the app. A no-cost check settles it before the GUI install flow is built. It is not an M3a item (§9, question 10).

**Google, now (the CLI).**
1. `farcast install --name $INSTANCE --project $PROJECT --region … --cost-limit …`, with no `--credentials`. `install` takes the instance as `--name` and refuses a positional argument (`install.go:65-79`); every later command takes it as its first argument, as `reader init <instance>` does, and so do the `device` commands. `install` first refuses a name already recorded, a local read, before it makes any key. That is `install.go:114-121`'s refusal, moved ahead of `planck.Open` and `Validate` (`:105-112`), which then need the credential the paste makes. It refuses a name with a pending install too, naming `--coordinates` to resume it and `--abandon`. Then it makes the device's four keys in a pending directory at 0700, outside any instance record, and shows the anchor PEMs, the setup block with its SHA-256, and the console steps. It makes no cloud call yet. For scripts, `--setup-only` prints and exits, and `--coordinates` takes the line back later.
2. **The setup block** holds only public material. It names neither FarCast nor the instance, with one exception: the writer's storage condition names `farcast-` buckets (D5), an existing mark (D11). The block sets that condition's title to a value drawn at random per instance, from the alphabet a condition title allows, as D3 does for object IDs, so no fixed word repeats in every FarCast project's IAM policy; it gives it no description.
   - **Its shape follows readerinit's** (`readerinit.go:378-432`): `sh -s` reading a here-document, `set -eu`, single-quoted values checked to a narrow alphabet, and a bounded retry for IAM calls, like `readerRetry`. It changes two things. Its here-document tag is neutral, where readerinit's names FarCast. It asks y/N to confirm the project it names, reading the answer from `</dev/tty`, because the here-document is the script's standard input. Each provider's trust store is written from a here-document of its own, also with a neutral tag, into a `mktemp` file that the block removes. The file is the YAML trust-store document Google's X509 provider reads, `trustStore` with one `trustAnchors` entry whose `pemCertificate` is that role's anchor, and no `intermediateCas`. The PEM is in Google's one-line form, each newline written `\n` inside a double-quoted scalar [doc: X509], because a plain multi-line PEM in a double-quoted scalar is folded, its newlines read as spaces [inf]. A generator test parses the file as that YAML, finds exactly one anchor, and decodes its `pemCertificate` to the anchor's DER, byte for byte. The material is public, and everything in it also goes into the project's IAM objects: the project's ID, the role IDs and the `farcast-` condition. So the block does not try to keep itself out of Cloud Shell's history, which persists in the operator's Cloud Shell home [inf]. *(2026-12-02, M3b.7: those lines are now `readerinit.go:463-517`.)*
   - **It does, in order:**
     - enables the IAM, IAM Credentials, STS and Resource Manager APIs, and the APIs `install` needs (phase 1's step 1);
     - prints the two Workload Identity counts of D4's *How it holds*, counts only, and if either is not 0 asks y/N to go on, from `</dev/tty`, so a no stops it before it creates anything;
     - creates the pool if absent; then the device's reader provider, its trust store holding the reader anchor alone, with D3's mapping and the reader's condition; then the device's writer provider, its trust store holding the writer anchor alone, with the mapping and the writer's condition;
     - creates the writer, reader and node SAs, with no display name, and grants their roles (D5): the storage grant under phase 3's condition with the random title, the writer's `roles/iam.serviceAccountUser` on the node SA alone (D4's actAs rule), and the node SA's `roles/container.defaultNodeServiceAccount` (D4);
     - binds `roles/iam.workloadIdentityUser` on the reader SA to the reader ID's principal, and on the writer SA to the writer ID's principal;
     - prints one line: the coordinates. In words, those are the project's ID and number, the pool's ID, the device's provider IDs, one per role, and the three SAs' IDs. *(2026-12-01, M3b.5: rendered, as `Setup`, wired into no command. It enables seven APIs, the IAM API first: the four above, Kubernetes Engine and Artifact Registry (phase 1's), and Cloud Storage; it asks the counts' y/N also when a count was not read in full; and it prints the line only when nothing was refused, as the setup line: the tag `s1`, then these eight values, `-` for the writer's provider on a reader-only setup. M3b.6 owns its parser (§17, departures 4, 9 and 10).)* *(2026-12-01, M3b.6: its parser is built in `setupblock`, wired into no command: `ParseSetupLine` reads the line as `Setup`, `InstancePart` and `GoogleMadeKey` print it, which a test holds under the fake gcloud, and `CheckSetupLine` holds every field but the number to what `install` was given and drew, so the number is the one new value the line gives (§18, departure 3).)*
   - Folding the once-per-project part into this once-per-instance block makes it idempotent. With one project per instance, the recommended layout, that is one paste per instance.
   - A skeleton, with every command elided:

     ```sh
     sh -s <<'END_OF_SETUP'
     set -eu
     PROJECT='$PROJECT'
     printf 'Set up project %s? [y/N] ' "$PROJECT" >/dev/tty
     read -r ANSWER </dev/tty
     [ "$ANSWER" = y ] || { echo 'Nothing was changed.' >&2; exit 1; }
     # … enable the APIs; print the two Workload Identity counts, and ask y/N if either is not 0; create the pool if absent …
     TRUST="$(mktemp)"
     cat > "$TRUST" <<'END_OF_ANCHOR'
     … the YAML trust store: one trustAnchors entry, its pemCertificate the reader anchor's PEM, and no intermediateCas …
     END_OF_ANCHOR
     # … create the reader's X509 provider from "$TRUST", with the mapping and the reader's condition …
     cat > "$TRUST" <<'END_OF_ANCHOR'
     … the same YAML, its one pemCertificate the writer anchor's PEM …
     END_OF_ANCHOR
     # … create the writer's X509 provider from "$TRUST", with the mapping and the writer's condition …
     rm -f "$TRUST"
     # … create the three SAs; grant their roles; bind each role ID's principal …
     # … print the coordinates line …
     END_OF_SETUP
     ```

3. **The console alternative,** about 40 actions for a writer-capable device [inf]:
   - enable the APIs;
   - Workload Identity Federation, Create pool; then one provider form per role, type X509: paste that role's anchor into Trust anchors, and set the mapping and that role's condition from copy buttons. A reader-only device fills one provider form, a writer-capable device two;
   - create the three SAs and grant their roles, the writer's `roles/iam.serviceAccountUser` on the node SA alone;
   - on each operator SA's permissions page, grant `workloadIdentityUser` to that role's principal (a copy button);
   - copy the project's number back.

   This route makes no Workload Identity check (D4); the guide says so.
4. **The line back,** at the prompt, through `--coordinates`, or on the app's drop surface. STS's audience needs the project's number, and the installer holds no credential that could read it. If M3a shows the audience accepts the project's ID (I5), the line becomes optional whenever `--project` was given; the installer then asks only for "done". Plans still need the number, for the uid principals (`buildgrant.go:167-178`; `storagedeploy.go:1152`), so `install` then reads it once, as the writer, after verification and under its own consent, and stores it in the record (D5) [inf]. *(2026-11-23, M3a walked: I5 refused the project's ID in the audience, 400 invalid_target, still refused at the settle bound, so the line stays needed.)* *(2026-12-01, M3b.6: the line back's check is `CheckSetupLine`, built and wired into no command. M3b.14 uses it at the prompt and on `--coordinates`, with the values of the pending draw, and checks fallback 3's line against values with no pool and no provider. The console route's bare number has no parser yet: it is M3b.14's (§18, departure 3).)*
5. **Verification** (D4). Then `install` goes on as today: `planck.Open` and `Validate` (`install.go:105-112`), the floor check and the consent. It creates the instance's record and moves the keys and the coordinates into it, before `CreateCluster`, as `install.go:149-175` records intent before provisioning today. Then the cluster. *(2026-12-01, M3b.6: the verification is `verifyEnrolment`, built and wired into no command. It returns only an error, so `install`, which then opens planck as the reader and later as the writer, exchanges once more per role in the process, unless M3b.14 changes it to hand the verified credentials on (§18).)*
6. After `connect`, `reader grant` writes the reader's RBAC as today, and `reader init` and `reader record` become fallback 2. *(2026-12-02, M3b.7: `reader init` and `reader record` now record the reader on `uploaded_key`, fallback 2, and before they write anything refuse a reader on any route but none and `uploaded_key`. `reader grant` refuses a reader on a route `openRole` refuses, in its words, before anything is opened. On the certificate route it stops at the writer's refusal until M3b.8, and its refusals there name the reader account the record names, though the 401 or 403 its propagation timeout wraps keeps the API server's message, which for an RBAC 403 names the email (M3b.12; §19, departures 14 and 15).)* *(2026-12-04, M3b.8: `reader grant` opens its verifying reader before its question and the writer only after the yes, or after `--confirm`'s comparison, and on the certificate route applies the reader's RBAC as the federated writer, over the fakes. Before its question, and with no terminal before its refusal, `writerReadyHere` refuses a writer this machine cannot open, a machine that holds no writer keys among them, with "'farcast device add %s --role writer' adds it, from M3b.16" (§20).)*

**Pending installs.** Until `install` creates the instance's record, after verification, the keys live in the pending directory, outside any record.
- `farcast instances` lists each pending install with its state (keys made; setup shown; coordinates received) and its age. *(2026-11-26, M3b.2: and a fourth, `verified`, which the hand-off requires of an entry holding keys (§13, departure 1).)*
- Every command warns about a pending install older than 7 days.
- `farcast install --name $INSTANCE --abandon` prints the teardown block for what the setup created (the bindings first, then the providers, the pool if it holds no other provider, and the three SAs), and erases the pending keys. It acts on a pending install's entry alone, so a pending install can always be abandoned, and never on a finished record; that is `release`'s. The device cannot know how far the setup ran, so each line of the block skips an object that is absent, as `readerinit.go:412`'s `describe ||` does in reverse; `release`'s and `device rm`'s blocks do the same. For the pool and a provider, absent means not found, or found in the state `DELETED`, which Google keeps for about 30 days after a delete [doc: PROV]; a provider's line is also skipped once the pool is absent. Whether a describe returns a soft-deleted object is [unverified]. *(2026-12-01, M3b.5: rendered, as `Abandon`, wired into no command. Absent is pinned as a state read exactly `DELETED`, or gcloud's `NOT_FOUND` line at the start of a line of the read's standard error [inf: gcloud's line form], so both answers such a describe may give are handled. Any other failed read keeps the object and marks the block incomplete, and then the three accounts are kept until a paste of the block completes. A pending install can still always be abandoned, but the block completes only where the IAM API is enabled: where the project's list of enabled APIs is read and lacks it, the block stops before it removes anything, and says that if the setup never ran, or stopped before it created anything, nothing of it is here to remove, and otherwise to enable that API and paste again (§17, departures 12, 13 and 15).)* *(2026-12-02, M3b.7: `readerinit.go:412` is now `:497`.)*
- Nothing erases pending keys by age alone.

**The guided default** for a non-technical person is the Cloud Shell block, with the console form beside it (§9, question 7). The guide says to paste only what your own installer shows. `device ls` shows a provider in the instance's pool that this machine does not know, and the read-back a condition the device did not make. Neither shows a binding of another principal on an SA (D4).

**Google's fallbacks, per organization.** The rule is accepted: a provider-made secret only where the certificate route is closed, named and consented. The order below is proposed. Each applies only where the one before is closed. Each is named in a plan fact, `identity_route`, and shown in the `instances` and `world` documents. *(2026-12-02, M3b.7: every record now names each role's route, and every command reads it and refuses a record that names none; the plan fact `identity_route` is M3b.8's and the documents' routes are M3b.12's, neither built. Each route's refusal says what is so. On the certificate route the reader opens, the writer "opens from M3b.8", and Google API calls "are not made before M3b.9". A reader on none is told to run `reader init`. A writer on none, or none recorded, is "instance %q's record names no writer on this machine", and its Google API calls are not made with the installer's key. A route farcast does not open is named as one it does not open (§19).)* *(2026-12-04, M3b.8: `identity_route` is built: every plan of the 13 commands that write to a cluster, unless blocked, states the writer's route, bound into the digest. It names the writer's alone, since a plan's consent is to the writer, so the reader's route is left to the documents, from M3b.12, a reading of this paragraph. On the certificate route the writer now opens, after consent. A writer on none, or none recorded, is now "instance %q's record names no writer on this machine; 'farcast device add %s --role writer' adds it, from M3b.16", and the refusal of its Google API calls carries the same remedy in parentheses (§20, departure 8).)*
1. **OIDC with an uploaded single-key JWKS of a device key** ("paste the public key"). It applies only if M3a recorded V5 passing and the organization admits it. *(2026-11-23, M3a walked: M3a recorded V5 passing, in a project in the operator's own organization, which admitted its provider, so both conditions are met there.)* *(2026-12-02, M3b.7: a role recorded on this route, `public_key`, is refused: the reader with "opens from M3b.18; nothing was sent", the writer with "opens from M3b.18", and Google API calls with the installer's key as "not made before M3b.18" (§19).)*
   - It is a paste only in Cloud Shell, where the block writes the JWKS from a here-document. The console form takes the JWKS only as a file upload [doc: OIDC], so the app offers the file on its drop surface, reversed.
   - As on the X.509 route, one provider per role, each with a single-key JWKS: a claim is not bound to a key, so either key in a shared JWKS could sign the other role's subject (ADR 0023:161).
   - An organization that blocks X.509 by a custom constraint on trust anchors [doc: CUS] may still admit it.
2. **SA-key upload of a device-made RSA-2048 certificate:** today's reader mechanism (`readerinit.go:395-432`), for the reader, and the same way for the writer, where upload is allowed. It is still a certificate paste, and nothing secret leaves the device. The RSA key cannot live in the Secure Enclave, which holds P-256 keys only. On the Mac it is a 0600 PKCS#8 file in the instance's config directory, as `reader.key` is today, in the CLI and in the app at M5 alike; the broker cannot protect it [inf]. *(2026-12-02, M3b.7: the route is recorded as `uploaded_key`. `reader init` and `reader record` put the reader on it, and the reader on it opens `reader.key` as before, with the same texts. The writer on it is refused, "opens from M3b.17", the step that builds this fallback for both roles, and its Google API calls are not made before M3b.17 (§19). `readerinit.go`'s script is now at `:480-517`.)*
3. **A Google-made key download:** today's `--credentials` (`docs/runbooks/phase-1-validation.md:85-86`), where key creation is allowed. It is a provider-made secret. It needs its own flag, and a plan fact or a terminal question stating that Google made it and that it does not expire. `--yes` never selects it. *(2026-12-02, M3b.7: the route is recorded as `google_made_key`. `install`, which still takes `--credentials`, records its writer on it and its reader as none, and the rehearsal records its writer on it. The installer's key is read, for the cluster or for a Google API call, only for a writer on this route, and every other route is refused before `credentials.yaml` is read. A blank key's refusal now reads "instance %q's record names a Google-made key for its writer, and credentials.yaml holds none (a blank key, Application Default Credentials), which farcast does not use". Its own flag and plan fact are not built (§19, departure 11).)* *(2026-12-04, M3b.8: the plan fact is built, as `identity_route`, which on this route reads "the writer: google_made_key, the installer's key in credentials.yaml (fallback 3); Google made this key; it does not expire", in every plan, not blocked, of the 13 commands that write to a cluster. "`--yes` never selects it" is read as `install`'s choice of route, M3b.14's: opening under `--yes` a writer the record already names on this route widens nothing. Its own flag is not built (§20).)*
4. **None open:** `farcast` names the policy that closed each route. It never asks the operator to relax a security default.

If M3a refuses every X.509 shape, not by a policy, and V5 passes, fallback 1 becomes Google's route, by a dated note in ADR 0024.

M2's walk under [B] uses a Google-made installer key before any of this is built. That is not fallback 3: it is an exception to ADR 0024 that the operator approves at the walk's G0a, time-boxed and deleted at teardown (D9). *(2026-11-24, ADR 0023's M2 walked: G0a chose the installer's existing key; it was deleted in Google and on the Mac at W6.2, and the installer's user-managed keys then counted 0.)*

**AWS,** when its adapter starts (not scheduled).
- **The artifact** is the same pair per role, each anchor pasted as a Roles Anywhere trust anchor, "External certificate bundle" [doc: RA-START]: one or two per device per instance, out of a quota of 50 per account, adjustable [doc: RA-QUOTA].
- **Per instance:** a writer role and a reader role trusting the Roles Anywhere service, and one profile. Each role's trust names, per device, `ArnEquals aws:SourceArn` equal to that role's anchor and `StringEquals aws:PrincipalTag/x509Subject/CN` equal to that role ID [doc: RA-TRUST]. A reader anchor is trusted by the reader role only, and a writer anchor by the writer role only.
- **The exchange** is `CreateSession`, signed `AWS4-X509-ECDSA-SHA256` with the leaf key, which is a data signature, so the Secure Enclave fits with no TLS identity. Then HMAC SigV4 and the EKS token, all hand-rolled [doc: RA-SIGN].
- **The departures:**
  - an enrolment edits one or two trust policies;
  - P-256 acceptance is [unverified], and is an AWS probe;
  - the end-entity expiry notices are turned off per anchor, because leaves renew themselves [inf].
- **Accounts from "Sign up for AWS (new)"** have Roles Anywhere closed by AWS-managed SCPs [doc: AWS-SCP] until "Activate advanced AWS features", which is irreversible and removes the account's spend limit [doc: AWS-ADV]. FarCast never asks for that activation, under the cost pillar. There, the fallback is an IAM user access key, a provider-made secret, consented like Google's fallback 3.
- **No CRL URL,** because it would be a central dependency. Revocation deletes the anchor.

**Azure,** when its adapter starts (not scheduled).
- **The artifact** is a self-signed RSA-2048 certificate per role, made by a software key (0600, never the Secure Enclave), because Entra takes RSA only and offers no CA-level trust [doc: ENTRA-RSA, ENTRA-CERT].
- **Setup:** each is uploaded under "Certificates & secrets" to its role's app registration, reader or writer, with neutral names. The portal takes a file, so the app offers the file on its drop surface, reversed; Azure Cloud Shell is the alternative [unverified syntax]. Role assignments are made at the resource group.
- **The exchange** is a PS256 client assertion carrying `x5t#S256` [doc: ENTRA-CERT], hand-rolled.
- **The departures:**
  - no P-256 and no Secure Enclave;
  - every new certificate is a human paste, up to the tenant's maximum lifetime [doc: ENTRA-POL];
  - federated identity credentials are rejected, because they need a public HTTPS issuer, which is a central dependency, and take RS256 only [doc: ENTRA-FIC].
- **Fallback:** a client secret, where tenant policy blocks certificates, consented like Google's fallback 3.

**ADR 0023 Choices 1 (b),** an OAuth client the operator registers, keeps a refresh token at rest, which is a provider-made secret. It is proposed as not planned (§9, question 17).

**Why the other answers lost.**
- **Fallback order.** Privacy's order (SA-key upload before JWKS, and JWKS only as a route-level outcome) lost to the operator's: JWKS is device-made public material, so it ranks above the SA-key upload [inf].
- **Sameness.** Uniformity's "keep the line back even where the project's ID works" lost to the operator's procedure: a line that need not be pasted is not asked for.
- **The console split.** Uniformity's split (Cloud Shell for the instance, the console form for each further device) is offered as question 7's alternative.

**Costs.**
- `install` gains a pause for the human, and a line back.
- The setup still runs in an Owner-level shell, or across many console pages, two provider forms for a writer-capable device.
- AWS and Azure each break one part of the sameness. Some AWS accounts and some Azure tenants land on a provider-made secret.

### D8. M3a, redefined *(accepted 2026-11-22: its place before M2's billable walk, and its project's organization; the project and its content proposed)*

**Decision.** M3a is the X.509 probe of §6. It creates free IAM objects only, makes no cluster, and runs before M2's billable walk. The operator decided on 2026-11-22 that it runs in a project in the operator's own organization. *Proposed:* one fresh scratch project there, approved with M3a (§9, question 1). The run in a project with no organization is deferred until most of FarSight is ready. Its probe calls D6's product code. M3a also lands `devicekey` and `kube/federated.go`, tested offline and wired into no command, and the W-FED mode M2's walk can use (D9).

**Why the other answers lost.** The three variant lists were merged. v2 added the two-role shape and the negatives the critique asked for, and v3 makes V1 the per-role pair. Each kept variant answers a question one of the decisions depends on, and the gating set is the smallest that proves the route. v2's second project, one with no organization, waits for the operator's later run.

### D9. The order *(accepted 2026-11-22: branch S, under [B]; the specifics proposed)*

**Decision, accepted 2026-11-22.** M3a first. Then M2's billable walk on its own, on M2's code, in a project in the operator's own organization, taking G0a's branch [B]. Then M3b. There is no merged walk. *Proposed,* as a revisit trigger: if M2's walk has not run when M3b's build is done, the operator decides again. *(2026-11-24, ADR 0023's M2 walked: M2's walk ran 2026-11-24 at 3fd79c4, before M3b's build started, so the trigger cannot arise.)*

**The steps.**
1. **Now, with no cloud:** the records of §4 and §5, in one commit made when the operator asks (D10).
2. **M3a's build, with no cloud:** D6's two packages and the M3a walk file, its W-FED mode included, with `./check.sh` green; M3a's runbook; and W-FED's steps, appended to M2's walk runbook.
3. **M3a,** in an approved session, in a project in the operator's own organization (proposed: one fresh scratch project there). It is free.
4. **M2's billable walk, on M2's code, after M3a,** in a project in the operator's own organization, under [B]. That organization blocks key upload and allows key creation (`docs/runbooks/adr-0023-m2-probe-walk.md:337`). The walked commit may carry M3a's packages, which no command uses, so the walked `farcast` is M2's [inf]. *(2026-11-24, ADR 0023's M2 walked: walked 2026-11-24 at 3fd79c4, which carries M3a's packages, in the probe walk's project under [B].)*
   - **The installer's key.** The installer's Google-made key is an exception to ADR 0024, which the operator approves at the walk's G0a. It is time-boxed to the walk and deleted at teardown. *Proposed specifics* (§9, question 23): the walk uses the installer's existing key if the operator holds one, or one made at WP.8 as phase 1's step 2 makes it (`docs/runbooks/phase-1-validation.md:85-86`), in Cloud Shell or on the console's Keys tab, because the Mac runs no `gcloud` in the walk, then downloaded through the browser and moved at once to 0600 on the Mac, every other copy deleted; WP.8 counts the installer's user-managed keys, a count only, once the walk's key exists, and the count expected is 1: any other count stops the walk to ask the operator, because any other key is G0a's to decide; after W6.1's release the operator deletes the key in Google from Cloud Shell, and the key file on the Mac, and checks the count is WP.8's less one, which is 0 when WP.8 found 1, and then the installer holds no user-managed key; W6.6 deletes the config home's copy; a no at G0b, or any stop that ends the walk once the key exists, deletes them too. *(2026-11-24, ADR 0023's M2 walked: G0a chose the existing key; WP.8 counted 1; after W6.1 it was deleted in Google and on the Mac, and the count was then 0. No copy was found in the download folder or in the walk's config home, the key never reached Cloud Shell, and W6.6 removed the walk directory, the config home with it.)*
   - **The reader is not walked** in M2, as [B] says today: `reader init` stops at its first policy check (`readerinit.go:402-411`), and M2's records keep "reader not walked". *(2026-11-24, ADR 0023's M2 walked: so it was: W4.3's paste stopped at its first policy check, the legacy upload constraint, with nothing changed.)* *(2026-12-02, M3b.7: those lines are now `readerinit.go:487-496`.)*
   - **[U1] is withdrawn:** the walk takes [B], and FarCast is not to ask for a security default to be relaxed (D7, fallback 4, proposed). Today's `reader init` still says an organization administrator must allow upload (`readerinit.go:404`, `:409`); M3b rewords it (§7). *(2026-12-02, M3b.7: `readerinit.go:404` and `:409` are now `:489` and `:494`.)*
   - **[U2] is deferred** with the project that has no organization, until most of FarSight is ready. When it runs, it is a project outside any organization, and this design proposes (not decided) that key upload is open there, so that the installer and the reader are both fallback 2, device-made RSA certificates uploaded in Cloud Shell, and no Google-made key exists. The reader would be set up by `reader init` and `reader record`, as today. The installer would be set up by a walk-tagged helper, `farsight/cli/internal/cli/walkm2key_test.go` (`//go:build walk`), which makes the key with `kube.NewReaderKey` (`kube/readerkey.go:38-72`), prints the Cloud Shell lines that create the installer SA, grant its roles and upload the certificate, and, given the key ID the upload printed, assembles at 0600 the service-account JSON M2's code reads. That JSON passes `install`'s check (`install.go:384-405`, `kube/credential.go:47-98`) and the registry's service-account-only loader (`registry.go:588-600`), whose vendored 2LO source fills in the default `token_uri` (`vendor/cloud.google.com/go/auth/credentials/filetypes.go:132-155`) [read; not run]. The helper is not built now.
   - **W-FED,** an optional step with its own approval at G0a, offered only if M3a passed in the organization project. Its steps are appended to M2's walk runbook with M3a's build, because they use M3a's probe, and they run after W5 and before W6.1, while the cluster exists. *(2026-11-24, ADR 0023's M2 walked: approved at G0a on 2026-11-23, and run 2026-11-24, after W5 and before W6.1.)*
     1. In the walk's project, in Cloud Shell, M3a's setup paste for one fresh writer-capable device, made by the probe: it creates the pool, the device's two providers and the two SAs, with their bindings. The writer SA gets no role.
     2. The reader SA gets `roles/container.viewer` on the walk's project, for this step only. IAM then authorises its reads with no RBAC and no reader record: GKE's access reviews consult IAM (ADR 0023:121's 2026-11-16 note). That it is the smallest role that does so is [unverified]. *(2026-11-24, ADR 0023's M2 walked: with that role alone and no RBAC, the SA token's three reads were answered 200, 200 and 201. That it is the smallest such role stays [unverified].)*
     3. The probe, with the impersonated reader token at the cluster's DNS endpoint: it reads the API server's version, lists namespaces, and posts a SelfSubjectReview to record the username the cluster sees as "email matches: yes or no", scrubbed. That the cluster serves SelfSubjectReview is [inf]. *(2026-11-24, ADR 0023's M2 walked: it serves it: the review was answered 201 Created, and "email matches: yes". The probe accepted only 200 at first, and was patched to accept 201 too (D6's note).)*
     4. Once more with a direct federated token, recording 401 against 403. 401 means the endpoint refuses that kind of token; 403, that it authenticated it and IAM or RBAC refused it. *(2026-11-24, ADR 0023's M2 walked: 403 for each of the three, authenticated, then refused.)*
     5. Then the grant, the bindings, the providers, the pool and the SAs are deleted, under the settle rule, and the device's keys go with the walk directory. *(2026-11-24, ADR 0023's M2 walked: all were deleted. STS, which W-FED enabled, was disabled without `--force`, and no API was kept; `wfed-gone` saw both roles' exchanges refused at its first try; W-FED's counts returned to its baseline; the device's keys were removed.)*

     It records statuses, counts and "yes or no" only, never a token, email or ID.
5. **M3b,** built after M3a passes. Its build may overlap step 4.
6. **M3b's billable walk,** after M2's walk. Proposed, as a revisit trigger: if M2's walk has not run when M3b's build is done, the operator decides again. *(2026-11-24, ADR 0023's M2 walked: M2's walk ran 2026-11-24, before M3b's build started, so the trigger cannot arise.)*

**Why this order.**
- M2's walk tests what still ships under M3b: the service-account token path that fallbacks 2 and 3 share (the same loaders, `kube/credential.go:47-98` and `registry.go:588-600`) [inf], and every part of M2 that M3b does not change. That is the in-process client, server-side apply, the plans and the uid grants (M2.8's uid member is [unverified] until that walk). It tests them with the only credential shown to work at the DNS endpoint, a 2LO SA token (the probe walk's 200). *(2026-11-24, ADR 0023's M2 walked: it did, at 3fd79c4 under [B], with the installer's 2LO token throughout. The uid member is settled: Cloud Storage accepted and honoured it, and Artifact Registry honoured it for a push.)*
- W-FED moves M3b's largest unknown onto a cluster that exists anyway, at a few minutes' cost, before weeks of M3b are built on it. *(2026-11-24, ADR 0023's M2 walked: it did: GKE's DNS endpoint accepted the impersonated token, and Kubernetes saw the SA's email.)*
- It runs where the operator's own projects are: an organization where key upload is blocked, as in newer organizations by default (ADR 0023:119).

**Why the other answers lost.**
- **One merged walk** (v2's branch M) would have saved a billable session: G0b's floor model puts M2's walk at about USD 0.7 to 1.5, with USD 5 the approval cap (`adr-0023-m2-walk.md:7`, `:235-243`). It would also have made no service-account key. Against it: one session with two sets of unknowns, M3b built on an unproven premise, and M2.1 to M2.9b unwalked for weeks longer. The operator chose the separate walk.
- **A project with no organization now** ([U2]) would have made no Google-made key. The operator deferred it until most of FarSight is ready.

**Costs.**
- Two billable walks.
- One Google-made installer key, an approved exception, for the walk's duration.
- The reader is not walked in M2: A22-7's reader evidence stays open, except the federated reader's cluster reads if W-FED runs. *(2026-11-24, ADR 0023's M2 walked: W-FED ran: the federated reader's impersonated token read the cluster under IAM's `container.viewer`, and Kubernetes saw the SA's email. The evidence for a reader under farcast's own RBAC stays open.)*
- Fallback 2's reader and installer stay unwalked until the deferred project with no organization.

### D10. How it is recorded *(proposed)*

**Decision.** One records commit, made only when the operator asks. It holds:
- **a new ADR,** `docs/adr/0024-paste-the-certificate.md` (§3);
- **dated notes, never rewrites,** in ADR 0023 (§4) and in ADR 0007, 0019 and 0020 (§5). Accepted ADR text is never rewritten;
- **dated notes in two runbooks:** phase 1's key download and phase 3's storage condition (§5);
- **the summaries, rewritten in place:** AGENTS.md, PLAN.md and the README (§5);
- **this design,** as `docs/design/adr-0024-design.md`;
- **the M2 design's §41,** which answers A22-2 and supersedes its open lines (§5). §40 already exists;
- **the M2 walk runbook's dated notes:** its Status line (the header), what is left to choose at G0a (`:9`), deviation 10 (`:21`), T6's stops (`:70`), G0a's branch, project and optional steps, WP.8, and those that carry G0a's key and its deletion and a fresh project's teardown: G0b's no, G0b's list of what the walk creates and its teardown (`:251`, `:252`), W6.2, W6.8, and the Results rows of WP.8 and W6.2 (`:656`, `:687`) (§5).

**Not in that commit:** M3a's runbook, `docs/runbooks/adr-0024-m3a-probe.md`, and W-FED's steps, appended to M2's walk runbook. Both are written with M3a's build, because they use its probe.

**No cited line moves.** Other files cite lines by number (for example AGENTS.md:33, :48, :70 and :78; README.md:280 and :300; PLAN.md:430-435 and :457; many ADR 0023 lines) [read]. So every note is appended at the end of an existing line or, in a table row, at the end of the cell it amends, every summary sentence is rewritten in place within its line, §41 goes after the M2 design's last line, and the two new files are new. AGENTS.md gains no paragraph: one placed before "TimeTomb is deferred" would move :70 and :78, and :78 is cited by ADR 0021:8 and :30, accepted text that cannot be rewritten [read].

**Why the other answers lost.** All three designs agreed on a new ADR. Uniformity numbered the design's amendment §40, which is taken. v2 placed a new AGENTS.md paragraph and a new runbook header line, each of which moved cited lines.

### D11. Privacy accounting *(proposed)*

**Decision.** ADR 0024 records this as *What each provider sees*.

**Google, today:**
- **The writer,** a Google-made key. Google made the private key, and it travelled as a download. One installer serves the whole project, so its token writes every cluster in it. It does not expire. Entries name the SA [read: ADR 0023:113, :290].
- **The reader,** an uploaded device-made RSA key. Google holds a `CN=unused` certificate valid up to 3650 days (`farsight/cli/internal/kube/readerkey.go:14-21`). The SA's name and display name name the product and the instance (D3).

**Google, under this design:**
- **What it holds:** the pool; one provider per role per device per instance, each holding one anchor certificate (a random role ID, a public key, its dates and its serial) and a condition naming that ID; three SAs, the reader's, the writer's and the nodes', and their bindings, all under random IDs.
- **On each exchange,** about hourly while a role is in use: the reader's on reads, the writer's only in consented commands. Google sees the leaf, in the handshake and in `subject_token`, with the source address and the time, then a `generateAccessToken` call. *(2026-12-02, M3b.7: built for the reader on the certificate route: a process exchanges once per role and reuses the federated token until it is within 225 s of its expiry (§14), so in the CLI each run of a command that opens the reader is one exchange and one `generateAccessToken` call, more often than hourly when such commands run more often [inf] (§19).)* *(2026-12-04, M3b.8: built for the writer on the certificate route, only in a command after its consent: a process exchanges the writer's leaf once and shares its federated token among its cluster clients, each of which calls `generateAccessToken` for the writer's account when it mints, so a command that builds two clients makes two such calls (§20, departure 24). Only test fixtures record such a writer until M3b.14.)*
- **Admin Activity** (always on, 400 days, undeletable; ADR 0019:29) records:
  - the creation and deletion of the pool, the providers and the SAs. Whether a provider's entry keeps its request in full, the anchor PEM and the condition with the role ID, is [unverified]; M3a's P8 settles it; *(2026-11-23, M3a walked: P8 read 42 entries for the pool and providers; the condition, with its role ID, is present in them, and no PEM is.)*
  - **every enrolment's `SetIamPolicy` on the SAs.** Its entry carries the binding delta with its member: the principal, with its role ID [doc: POLHIST, AUDLOG, as the critique read them]. So each role ID is in the always-on log for 400 days, whatever delegation logging does. P8 reads these entries too; *(2026-11-23, M3a walked: P8 read 13 entries; the binding delta's member names the role ID.)*
  - cluster writes, naming the SA; *(2026-11-24, ADR 0023's M2 walked: on GKE 1.36.4, with today's installer, the log kept farcast's own cluster writes only on ConfigMaps and Secrets, at the metadata level; its other server-side applies, sent as YAML, left no entry. The controllers' Pod creates, which carry each Pod's template, name GKE's controllers, not the writer (W5).)*
  - the role ID under `serviceAccountDelegationInfo`, only in services that log delegation, which GKE does not [doc: AUD]. Artifact Registry and Cloud Storage are recorded at M3b's walk.

  With random IDs these are pseudonyms, not marks: an ID says nothing but itself.
- **Data Access** (off by default; a parent can force it on, ADR 0019:29) records STS's `principalSubject`, the mapped principal and the anchor's `keyInfo` fingerprint (a Preview feature), and IAM Credentials' federated principal [doc: AUD]. *(2026-11-23, M3a walked: P8 found that every STS and IAM Credentials entry of the exchange and impersonation carries the user agent `farcast`, the caller's address and the role ID as the mapped principal, and a `principalSubject` is present in both services' entries; STS's carry the anchor's or intermediate's SHA-256 fingerprint in `keyInfo`; none of those entries carries a leaf's serial or fingerprint. The user agent is one more FarCast mark the provider logs, beside the anchor profile's traits, for M3b to decide.)*

**New to Google:**
- how many operator devices an instance has, which of them are writer-capable (a provider whose principal is bound on the writer SA is a writer's, and a device's two providers are created in one paste on the same day [inf]), and when each was enrolled, changed and revoked;
- which device and role made which call, where delegation or Data Access is logged.

That is a stable pseudonym per device and role, the kind `fatline/identity/identity.go:111-121` keeps out of provider logs for FatLine's leaves. It is stated here rather than hidden. V8 (D3) is the measured way to narrow it, and it narrows less than v1 said.

**Removed,** from M3b on, wherever the certificate route or a device-made fallback is open:
- every Google-made private key, and the download. Fallback 3 keeps one, named and consented, where every other route is closed; M2's walk keeps one, as the approved, time-boxed exception (D9);
- the shared, non-expiring installer key, on the same condition;
- the product and instance names in the reader's display name, on the certificate route. Fallback 2's `reader init` keeps them, unless it adopts D3's random names;
- linkage across instances by key or by ID, since each instance has its own anchor keys and random IDs.

**Linkability that remains:**
- the operator's source address calling several projects. That holds on every route, because control-plane calls do not pass through FatLine (ADR 0019);
- the profile traits below.

**Marks of FarCast that this design does not remove** (§9, question 13):
- **existing marks:**
  - cluster names;
  - the repository prefix and its labels;
  - the `farcast-` bucket prefix, which the writer's storage condition names in the project's IAM policy (`docs/runbooks/phase-3-validation.md:60-65`), so it sits in an always-on Admin Activity entry from the setup on; *(2026-11-26, M3b.1: M3b.1 added the kind the condition's title is drawn as, 30 characters of `[a-z][a-z0-9]*`; the setup block is to draw it per instance (M3b.5), with no description, so that no fixed word repeats. Its fixed length and alphabet are one more trait of a FarCast project, as the object IDs' are (§12).)* *(2026-12-01, M3b.5: `setupblock` draws nothing: it renders the title it is given, `Instance.ConditionTitle`, with no description, and its import rule refuses randomness; `install` is to draw the title with the other IDs at M3b.14 (§17; the M3b plan's M3b.14, step 2).)*
  - the installer account's name until M3b, and the reader's until M3b;
  - the user agent and field manager `farcast`; *(2026-11-23, M3a walked: P8 found the user agent in every STS and IAM Credentials Data Access entry of the exchange and impersonation too.)* *(2026-11-24, ADR 0023's M2 walked: in GKE's Admin Activity log too, on farcast's ConfigMap and Secret writes, as "farcast,gzip(gfe)" (Google's front end appends the suffix [inf]).)*
  - the same embedded component digests pushed into every instance's registry since M1 [inf];
- **the anchor profile's traits,** shared by every FarCast anchor. Each is common alone; together they let Google cluster FarCast's anchors [inf]:
  - a self-signed CA with path length 0 and the clientAuth extended key usage;
  - a subject that is a CN alone, of 32 lowercase hex characters, and a leaf whose DN equals its issuer's;
  - the key identifiers Go adds: the anchor's subject key identifier is the first 20 bytes of SHA-256 of its subjectPublicKey [ran], which tools that use SHA-1 do not produce [inf]; the leaf has an explicit authority key identifier and no subject key identifier [ran];
  - providers made in pairs in one paste, each trust store holding one such anchor and each condition of the same shape;
  - the lifetimes, 390 and 90 days to the second;
  - the one-hour backdating to a whole second;
  - 128-bit serials.

**AWS** [doc: RA-TRUST; the CloudTrail claims are [unverified], their pages not listed]:
- CloudTrail records `CreateSession` as a management event [unverified];
- every later event carries `sourceIdentity` (the leaf's CN, the role ID) and the session name (the leaf's serial in hex) [unverified];
- the Subject resource keeps recent leaf certificates, for a retention that is [unverified];
- expiry notices are on by default [unverified].

**Azure:**
- `keyCredentials` stores the certificate;
- service-principal sign-in logs keep its thumbprint, key ID, address, ASN and user agent [doc: ENTRA-LOG], for 7 days on Free and 30 on P1 or P2 [doc: ENTRA-RET].

**Why the other answers lost.** The three accountings agreed. This one adds the explicit tension with `identity.go:111-121`, V8, the `SetIamPolicy` entries and the profile traits.

---

## 3. ADR 0024's outline

**File:** `docs/adr/0024-paste-the-certificate.md`.

**Title:** "ADR 0024 — The Operator's Cloud Credential: Paste the Certificate the Installer Shows".

**Status:** Accepted 2026-11-22 by the operator, in part:
- the procedure: paste the certificate the installer shows, the same on every provider;
- the fallback rule: a provider-made secret only where the certificate route is closed, named and consented;
- M3a's advancement, before M2's billable walk;
- the order: M2's billable walk runs on its own after M3a, then M3b, with no merged walk;
- the projects: M3a and M2's walk use a project in the operator's own organization, and a project with no organization comes later, when most of FarSight is ready. So M2's walk takes [B]: the installer's Google-made key is an exception to this ADR that the operator approves at the walk's G0a, time-boxed and deleted at teardown, and the reader is not walked in M2;
- ADR 0023 *Choices* 5: human-only enrolment. Every device addition, renewal and revocation is a human's paste, and no FarCast identity can enrol devices.

Every other decision is proposed, with its default in *Choices*, and is dated when the operator answers it.
- Google's X.509 mechanism is gated on M3a, which has not run. *(2026-11-23, M3a walked: M3a ran 2026-11-23 and passes in an organization project.)*
- The AWS and Azure mappings are gated on their own probes, which are defined and not run.
- Nothing is built.

**Date:** 2026-11-22.

**Relates to:**
- **Answers** ADR 0023 *Choices* 1 in its procedure, *Choices* 5, and its 2026-11-16 note at :119 (A22-2).
- **Amends,** by the operator's decisions of 2026-11-22, ADR 0023's milestone order (M3a before M2's walk, M2's walk on its own, then M3b), the organization of M3a's and M2's walk's project, and M2's walk's branch [B]; and **proposes to amend** ADR 0023 decisions 5 and 7, M3a's content, W-FED in M2's walk, its Phasing rows for M3b and M5, and its revisit trigger on M3a.
- **Keeps** ADR 0023:115-117's "reads never mint an admin token", by key separation.
- **Departs from** ADR 0007 decision 2, if decision 8 below is accepted.
- **Uses** ADR 0020's P-256, and **keeps** ADR 0020's instance PKI apart from cloud identity.
- **Constrained by** ADR 0019 (what the provider logs), ADR 0018:33 (thin devices hold no cloud credential), and ADR 0021 decision 7 (conformance vectors for the Swift template).

**Context.**
- What `farcast` does today (§0).
- The research of 2026-11-22, with URLs and dates:
  - Google: key creation and upload blocked by default in organizations created on or after 2024-05-03; X.509 federation GA since 2025-05-07, with its limits; OIDC with an uploaded JWKS; embedded web views refused for Google sign-in.
  - AWS: Roles Anywhere, and the "Sign up for AWS (new)" accounts' SCPs.
  - Azure: RSA-only certificate credentials; RS256-only federated credentials with a public issuer.
- The operator's install vision (three surfaces), and the operator's decisions of 2026-11-22.

**Decisions,** each marked:
1. **The procedure,** provider-neutral: D7's four steps. *Accepted 2026-11-22.*
2. **The fallback rule:** a provider-made secret only where the certificate route is closed, named and consented. *Accepted 2026-11-22.* The order of fallbacks and their per-provider forms (D7) are *proposed*.
3. **M3a before M2's billable walk, in a project in the operator's own organization.** *Accepted 2026-11-22.* The run in a project with no organization is deferred until most of FarSight is ready. One fresh scratch project there, and M3a's content (D8, §6), are *proposed*.
4. **The artifact:** two roles, an anchor and a leaf per role, one provider per role, random role IDs (D2). *Proposed.*
5. **Mapping, condition, grants and names:** D3. *Proposed.*
6. **Google's route and token path:** D1 and D5. *Proposed,* gated on M3a.
7. **The installer-minted reads:** D5. *Proposed,* decided per read in M3b's build.
8. **The code:** D6, including the departure from ADR 0007 decision 2. *Proposed.*
9. **Enrolment, revocation, renewal and pending installs:** human-only enrolment, ADR 0023 *Choices* 5, *accepted 2026-11-22*. The mechanics (D4) and pending installs (D7) are *proposed*.
10. **AWS and Azure:** D7, each departure named. *Proposed,* gated on their probes.
11. **The order and the projects:** M3a; then M2's billable walk on its own, under [B] in the operator's own organization, with the installer's Google-made key as an approved, time-boxed exception; then M3b (D9). *Accepted 2026-11-22.* W-FED and the exception's specifics are *proposed*.

**What each provider sees:** D11.

**Cost:**
- No new standing cost. IAM is offered at no additional charge [doc: PRICE], STS and impersonation are unpriced [inf], and Roles Anywhere with a self-made CA, and Entra certificate credentials, carry no charge [inf from the readers' sources].
- M3a is USD 0.
- A missed anchor renewal leaves the instance billing under TechnoCore's in-cluster limit, recoverable by one paste.
- AWS's activation path is refused because it removes the spend limit.

**Consequences:**
- *Positive:*
  - no provider-made secret on any route where the certificate route is open, from M3b on;
  - reads hold no key that can write, on every platform;
  - per-device, per-role revocation;
  - the reader/writer split rests on each provider's trust store and condition, not on Google enforcing path length;
  - works where Google blocks SA keys, if M3a passes;
  - one procedure for a non-technical operator;
  - leaves renew themselves.
- *Negative:*
  - up to four keys and two providers per device per instance;
  - a yearly paste per device per instance;
  - stable per-device, per-role pseudonyms in Admin Activity and in some other logs;
  - the reader reaches the instance's ciphertext, and its images, which are not encrypted, from M3b;
  - FarCast owns its token-exchange code;
  - Azure's key is not in the Secure Enclave;
  - some organizations and AWS accounts land on a secret;
  - an Owner-level paste is a phishing pattern;
  - M2's walk keeps one Google-made key, as an approved, time-boxed exception;
  - the route is proven, if M3a passes, in an organization project only, until the deferred run in a project with no organization.

**Alternatives considered:**
- OIDC with an uploaded JWKS as the route;
- the instance CA as anchor;
- a per-instance federation CA;
- one certificate as anchor and leaf;
- one principal per device for both roles;
- two leaves under one anchor;
- two anchors in one provider per device, with a two-clause condition;
- a role ID derived from the key;
- direct principal grants;
- a pool-wide grant;
- the writer for the installer-minted reads;
- vendoring the public external-account package;
- a cross-provider adapter interface now;
- an operator-registered OAuth client (ADR 0023 Choices 1 (b));
- an enrolled device that may add providers (ADR 0023 Choices 5's other answer);
- one merged billable walk for M2 and M3b;
- Azure federated credentials;
- AWS's CRL fetching;
- AWS's advanced-features activation.

**Choices left to the operator:** §9, each with its default.

**Verification:**
1. M3a's Results table (§6);
2. the unit and mutation rows of §7;
3. M2's walk W-FED, or M3b's walk, for the DNS endpoint; *(2026-11-24, ADR 0023's M2 walked: W-FED settled it on 2026-11-24.)*
4. M5's Secure Enclave TLS identity;
5. AWS and Azure probes when their adapters start;
6. the no-cost embedded-sign-in check, before the GUI install flow;
7. M3a's deferred run in a project with no organization.

**Revisit triggers:**
- M3a fails, which brings in D7's order and the operator re-decides;
- M3a is refused by a policy Google sets by default in new organizations, which fails the operator's rule (no route a provider closes by default), and the operator re-decides;
- an organization the operator uses blocks X.509 providers;
- the deferred run in a project with no organization differs from the organization run;
- Google documents that X.509 federation enforces a CA's path length, which would reopen two anchors in one provider (fewer console forms);
- GKE refuses impersonated tokens; *(2026-11-24, ADR 0023's M2 walked: W-FED found that it accepts them.)*
- Artifact Registry or Cloud Storage delegation entries carry the role ID, which reopens V8;
- Google adds CRL support, or certificate-bound tokens leave Preview;
- Google prices STS or impersonation;
- AWS documents P-256 for Roles Anywhere or changes the new accounts' SCPs;
- Entra accepts EC certificates;
- a Secure Enclave TLS identity fails at M5;
- Google admits or refuses Cloud console sign-in in an embedded web view;
- M2's walk has not run when M3b's build is done, and the operator decides again. *(2026-11-24, ADR 0023's M2 walked: M2's walk ran 2026-11-24, before M3b's build started, so the trigger cannot arise.)*

**Sources:** the [doc] list above, and the repository at 5ef5ee8.

---

## 4. ADR 0023's dated notes

Each note is appended at the end of the anchor's line or, in a Phasing table row, at the end of the cell it amends, as ADR 0023's earlier Phasing notes are, in the ADR's own form: `*(2026-11-22, [ADR 0024](0024-paste-the-certificate.md): …)*`. No accepted text is rewritten, and no line is added. Where a line carries two anchors, the two notes are one. Line numbers are at 5ef5ee8. The texts below are where the applied notes started; the applied texts were revised from them, and ADR 0023 itself is the record.

| Line | Anchor text | The note to append |
|---|---|---|
| :3 | "The other choices stay open until the milestone that needs them: 1 and 5 by M3b" and "What remains of M2 is that walk; M3a and every later milestone are not started." | The operator decided on 2026-11-22 that the operator's cloud credential is the certificate the installer shows, pasted in the provider's console or cloud shell, the same on every provider, with a provider-made secret only where that route is closed. That answers Choice 1's procedure; on Google, ADR 0024 proposes X.509 federation, gated on M3a. Choice 5 was answered the same day: human only. M3a was brought forward and comes before M2's walk, which then runs on its own, in a project in the operator's own organization under its branch [B], before M3b. Neither has started. |
| :16 | "This ADR adds the Mac case, a Secure Enclave key kept by a Developer ID app without a sandbox, as an M5 probe." | Google's X.509 exchange proves possession by mutual TLS, so the M5 probe also covers a TLS client identity formed from such a key, for each role's leaf. The AWS route needs only a signature. |
| :74 | "M3a identity probe · M3b device keys" | M3a probes X.509 federation and runs before M2's billable walk. |
| :79 | "Workload Identity Federation adds one package, `credentials/externalaccount`, from an already-vendored module [ran]." | That was measured for the JWT route. The vendored X.509 source is file-based (`credentials/internal/externalaccount/x509_provider.go:58-70`, `:200-219`), against decision 5's "never read from a file" and the Mac broker, so ADR 0024 proposes to hand-roll the exchange on the standard library: +0 modules and +0 packages vendored. |
| :81 | "The cost: an organization that enforces certificate-based access would refuse this CLI." | farcast would present its device certificates only through its own transport, in STS's mTLS exchange, never through the library's certificate-based access. The variable stays false, so the stated cost stands. |
| :113 | "From M3b it is a per-instance SA that the device key impersonates." | Under ADR 0024, a writer-capable device impersonates it with its writer key alone, never a reader key. "Bound to the instance" still does not hold in a shared project: the writer SA's roles are project-wide, so one project per instance stays the full separation. |
| :116 | "From decision 5 on, the device key impersonates it through its own grant." | Under ADR 0024 each device holds a reader anchor and leaf, and a writer-capable device also a writer anchor and leaf. Each role has its own provider, principal and grant. Read commands and plans open only the reader keys. |
| :117 | "**reads never mint an admin token**" | ADR 0024 keeps the rule by key separation, on every platform: no read opens a key whose principal is bound to the writer, with a test. Google refusing a reader key's attempt to act as the writer is gated in M3a. |
| :118 | "and plans' Google reads are to move to a scoped identity at M3b." | ADR 0024 proposes that identity: from M3b the reader, with read-only grants on the instance's own repository and bucket, applied by the writer, as consented acts, when it creates or re-ensures them. `storage ls`, `storage usage`, `storage cp`'s downloads and `secret ls` move to it too. `projects.get` goes, because the coordinates hold the project's number. It is decided per read in M3b's build. |
| :119 | "*Where SA keys are made:* `farcast` generates each SA's RSA key pair on the device" | This holds for the reader only. The installer's key is a Google-made download (`docs/runbooks/phase-1-validation.md:85-86`). The 2026-11-16 options are answered by the operator's decisions of 2026-11-22: the third, no service-account key, is the route; the second's Google-made key is kept only where the certificate route is closed, and for M2's walk, which runs under [B] in the operator's own organization, as an exception the operator approves at its G0a, time-boxed and deleted at teardown; the first, relaxing a security default, is not proposed. |
| :121 | "An impersonated token is still open, for M3b." | M3a makes no cluster. M2's walk can settle it in an optional W-FED step, with its own approval, if M3a passed in the organization project; otherwise M3b's walk does (ADR 0024, D9). |
| :153 | "**5. Identity, proposed: a per-device, per-instance P-256 key, through Workload Identity Federation" | On 2026-11-22 the operator decided the procedure: paste the certificate the installer shows. ADR 0024 proposes X.509 federation as its mechanism on Google: each role's certificate is the trust anchor of its own X509 provider, exchanged over mutual TLS, then `generateAccessToken`. It is gated on M3a. The JWT, uploaded JWKS and `.invalid` issuer of :154-166 are the proposed fallback, measured in M3a as V5. |
| :160 | "*The shape this implies [inf]:*" | Under X.509 the proposed shape is ADR 0024's decisions 4 and 5: per device per instance, one provider per role, each holding that role's anchor, so a reader-only device has one and a writer-capable device two; a CN that is a random role ID and nothing else; and a condition that the issuer CN equals the subject CN and equals that provider's role ID, because principals are pool-scoped (the X.509 form of :161's caveat). X.509 has no issuer URI, so :164's analogue is a certificate that names nothing, though its profile's traits together may mark it as FarCast's [inf] (ADR 0024, *What each provider sees*). |
| :161 | "A token already issued stays valid until it expires, up to one hour." | Possibly about two hours, if a federated token issued before the deletion can still impersonate [inf]. M3a measures it, and ADR 0024 removes the bindings first. |
| :163 | "**An opaque subject:** the key's thumbprint" | ADR 0024 proposes a random 128-bit ID per device per instance per role, never derived from a key. A CN that is its own key's hash would let Google find every FarCast anchor with one hash. |
| :165 | "that pools work in a project with no organization is an inference." | It stays an inference: the operator deferred M3a's run in a project with no organization until most of FarSight is ready. |
| :166 | "*The gate:* real STS accepting a self-signed ES256 JWT" | The gate is now ADR 0024's M3a: STS accepting a device-made P-256 anchor and its leaf over mutual TLS, and refusing every gating negative. It runs in a project in the operator's own organization, by the operator's decision (one fresh scratch project there is proposed); the run in a project with no organization is deferred until most of FarSight is ready. The JWT client's offline pass is evidence for the fallback only. |
| :168 | "The exchange and refresh stay in the vendored library." | Under X.509 no subject JWT is signed. ADR 0024 proposes the exchange and `generateAccessToken` hand-rolled on the standard library, which departs from ADR 0007 decision 2 instead; the refresh has been FarCast's own `tokenCache` since M2.1. The guard now sits at `planck/internal/providers/gke/registry.go:588-600`. |
| :170 | "*SA keys stay as a deprecated legacy path,*" | There are two kinds. An uploaded key with a device-made RSA certificate is still a certificate paste (ADR 0024's fallback 2). A Google-made download is a provider-made secret (fallback 3): its own flag, a plan fact, never `--yes`. |
| :171 | "*What stays at rest:* a 0600 device-key file" | Under ADR 0024, up to four 0600 key files per instance: a reader anchor and leaf, and on a writer-capable device a writer anchor and leaf. The writer's two open only after consent. |
| :172 | "*What Google can see:* the pool, one provider and one public key per enrolled device per instance" | Under X.509, one provider per role per device per instance, each holding one anchor certificate with all its fields, and the leaf on every exchange. Each role ID is also in the always-on `SetIamPolicy` entries of its binding (ADR 0024, *What each provider sees*). |
| :195 | "**The Swift app holds the key and brokers tokens.**" | Under ADR 0024 it holds two pairs on a writer-capable Mac. The exchange needs a TLS client identity from each leaf key, not only a signature. The federated tokens stay inside the app, and the helper receives SA tokens only. |
| :196 | "**A terminal `farcast`** cannot use the app's key. It enrols its own 0600 P-256 key" | Under ADR 0024 it enrols its own reader pair, and a writer pair if writer-capable, by one paste per instance. |
| :198 | "So the no-cost M5 probe tests both creating the key and restoring it from the file." | It also tests a TLS client identity: `SecIdentityCreate` on that key, which worked in ADR 0020's foreground probe and which Apple DTS advised against (ADR 0020:57), or a keychain-formed identity, which brings back the keychain item and access-group entitlement this bullet avoids. If neither holds, the Mac app takes ADR 0024's fallback. |
| :201 | "and a 0600 software P-256 key, as keeper keys are today." | Under ADR 0024, up to four per instance, and a paste per device per instance. |
| :219 | "it shows its digest, because the operator pastes it into an Owner-level shell [inf]." | Like any value a block prints, the digest binds nothing about a block that came from elsewhere. ADR 0024's binding checks are the read-back of the providers and `device ls`. |
| :225 | "*Recommended:* (a), if M3a passes." | The operator decided the procedure on 2026-11-22. (a) is proposed with X.509 certificates. (c) splits into an uploaded device certificate (fallback 2) and a Google-made download (fallback 3). (b) keeps a refresh token at rest, a provider-made secret, and is proposed as not planned. |
| :229 | "*Recommended:* human only." | Answered 2026-11-22 by the operator: human only. Every device addition, renewal and revocation is a human's paste, and no FarCast identity can enrol devices. Under ADR 0024 it holds by construction [inf]: a device's anchors reach Google only by a human's paste, and neither a FarCast identity nor an account the writer can act as is to hold pool-admin rights (ADR 0024 decision 9). |
| :238 | "the devices' providers, which hold public keys only. A Cloud Shell paste does it" | In the console or Cloud Shell, pasting the certificates the installer shows. Per instance there are a pool and three SAs (the reader's, the writer's and the nodes'), and the per-project part folds into one idempotent block per instance. Providers hold certificates, one provider per role per device. |
| :239 | "Enrolling or revoking a device: one Cloud Shell line, creating or deleting one provider." | Enrolling pastes one or two certificates, creating one provider per role and its binding. Revoking removes the bindings, then deletes the device's providers. There is no CRL or OCSP. The window is :161's note. |
| :254 | "each device's public key and provider, per instance, and each token exchange." | Under X.509, each device's one or two providers, each with one anchor certificate and all its fields, and its leaf on every exchange. |
| :258 | "every `storage deploy`, in every mode, calls as the installer: `projects.get`" | ADR 0024 proposes that from M3b these reads, and `build`'s and `run`'s, run as the reader with resource-scoped read grants, and that `projects.get` goes, the number being in the coordinates. Decided per read in M3b's build. |
| :279 | "M3a creates free IAM objects in scratch projects and needs approval too." | In a project in the operator's own organization, by the operator's decision of 2026-11-22 (one fresh scratch project there is proposed); the run in a project with no organization waits until most of FarSight is ready. |
| :289 | "It is kept as an optional mode (*Choices*, 1)." | ADR 0024 proposes it is not planned: it keeps a refresh token at rest, a provider-made secret. Answered when the operator confirms it. |
| :299 | "The probes: STS accepts a self-signed JWT (M3a)" | Now: STS accepts a device-made P-256 certificate over mutual TLS and refuses the gating negatives (M3a), and the Secure Enclave key forms a TLS client identity (M5). |
| :308 | "The operator pastes a script into an Owner-level shell once per project and once per instance." | Or fills the console's forms, pasting the certificates, one provider form per role. Each further device takes one more paste, and each anchor renewal one more. |
| :319 | "**Billable walk:** install a fresh instance; the DNS endpoint accepts the SA token" | It runs after M3a, on its own, then M3b (accepted 2026-11-22, ADR 0024, D9), in a project in the operator's own organization. G0a's A22-2 is answered: the walk takes [B], the installer's Google-made key is an exception the operator approves there, time-boxed and deleted at teardown, and the reader is not walked. [U1] is withdrawn, and [U2] is deferred with a project with no organization. An optional W-FED step, with its own approval, if M3a passed in the organization project. |
| :320 | "WIF probe: a pool, one single-key ES256 provider with a `.invalid` issuer" | Redefined by ADR 0024 as the X.509 probe, before M2's walk: free IAM objects in a project in the operator's own organization (one fresh scratch project there is proposed); the run in a project with no organization is deferred until most of FarSight is ready. At the end of the row's Effort cell: 3 to 4 days, plus one session [inf]. |
| :321 | "the Cloud Shell generator, per-instance SAs and software keys, the reader by impersonation" | Its scope is ADR 0024's, and covers the installer and writer as well as the reader, two roles per writer-capable device with a provider each, and the reader's resource-scoped grants. At the end of the row's Effort cell: 3 to 4 weeks [inf]. |
| :323 | "Secure Enclave broker, `dataRepresentation` probe" | Plus a Secure Enclave TLS client identity for STS. |
| :334 | "decision 2's \"no hand-rolled JWT, signing, or token refresh\"" | Under X.509 there is no JWT. The proposed departure is the hand-rolled exchange (ADR 0024). |
| :358 | "`registry.go:512-517` (the ADC fallback and the service-account-only guard), `client.go:88-92` and `datasphere/README.md:483`" | At 5ef5ee8 these are `registry.go:588-600`, `client.go:87-100` and `datasphere/README.md:485`. |
| :378 | "4. **M3a**, recorded with what STS returned and which audit entries carry the subject." | ADR 0024's M3a, and its Results table. |
| :383 | "**M3a fails,** or `allowedPolicyMemberDomains` blocks the pool." | ADR 0024's fallback order replaces (b) or (c). A refusal by a policy Google sets by default in new organizations fails the operator's rule, no route a provider closes by default, and the operator re-decides. |

---

## 5. The other records

Every edit below appends to the end of an existing line, or rewrites a sentence in place within its line. None adds a line before a line cited elsewhere (D10). A link inside a quoted note or sentence is relative to the file it goes into, not to this design. The texts below are where the applied edits started; the applied texts were revised from them, and the edited files are the record.

**ADR 0007** (dated notes):
- `:32`. Anchor: "departs from \"no hand-rolled JWT, signing, or token refresh\" at its M3b". Note: "*(2026-11-22: [ADR 0024](0024-paste-the-certificate.md) proposes X.509 federation in place of that JWT. No subject JWT would be signed. The departure would instead be the token exchange and `generateAccessToken`, hand-rolled on the standard library; the refresh has been FarCast's own cache since ADR 0023's M2.1. Until M3b lands, tokens are minted as described here.)*"
- `:38`. Anchor: "M3b mints the push token through a device key instead of the stored SA key." Note: "*(2026-11-22, [ADR 0024](0024-paste-the-certificate.md): through the instance's writer SA, impersonated by a writer-capable device's writer key, only in a consented command.)*"

**ADR 0019** (dated note):
- `:95`. Anchor: "**Each operator read mints a token at Google**". Note: "*(2026-11-22, [ADR 0024](0024-paste-the-certificate.md): from its M3b, as proposed, each read mints at Google's STS over mutual TLS with the reader leaf, and then at IAM Credentials, as the reader account. Data Access entries there, where on, name the reader's opaque role ID.)*"

**ADR 0020** (dated note):
- `:266`. Anchor: "the probe both creates the key and restores it from that file." Note: "*(2026-11-22, [ADR 0024](0024-paste-the-certificate.md): the same M5 probe also forms a TLS client identity from such a key, for Google's mutual-TLS exchange: `SecIdentityCreate` or a keychain-formed identity, as this ADR's Context weighs them. It changes nothing this ADR decided, and keeps the instance PKI apart from cloud identity.)*"

**AGENTS.md** (it summarises, so its sentences are rewritten in place; it gains no paragraph, because :70 and :78 are cited, D10):
- `:48`, the sentence "What remains of M2 is that walk; M3a and every later milestone are not started." becomes: "What remains of M2 is that walk. Since 2026-11-22 M3a comes before it, and the walk then runs on its own, in a project in the operator's own organization where key upload is blocked, before M3b ([ADR 0024](docs/adr/0024-paste-the-certificate.md)). Neither has started."
- `:52`, the sentences "The proposed identity is … Application Default Credentials go." become: "What is to replace both stored keys was decided on 2026-11-22 ([ADR 0024](docs/adr/0024-paste-the-certificate.md), accepted in part, not built; M3a has not run): the operator's cloud credential is *paste the certificate the installer shows*, the same on every provider. The installer (the `farcast` CLI first, the FarSight app later) makes its own keys on the device and shows public certificates, a human creates the identity once in the provider's console or its cloud shell and pastes them in, and nothing secret leaves the device. A provider-made secret is used only where the certificate route is closed, and then it is named and consented. Only a human enrols a device: every device addition, renewal and revocation is a human's paste, and no FarCast identity can enrol devices (ADR 0023 *Choices* 5). M3a and M2's walk use a project in the operator's own organization, and a project with no organization comes later, when most of FarSight is ready. Key upload is blocked in that organization, so in M2's walk the installer's Google-made key is an exception to ADR 0024 that the operator approves at the walk's G0a, time-boxed and deleted at teardown, and the reader is not walked. Everything else is proposed, with a default: on Google, X.509 Workload Identity Federation, gated on a probe (M3a) that creates only free IAM objects, needs the operator's approval and runs before M2's walk; per device and per instance, a reader anchor and the leaf it issues and, on a writer-capable device, a writer anchor and leaf too, two keys per role, each anchor the trust anchor of its own provider and each role with a random ID as its subject; each role impersonating its own per-instance service account, so a read never opens a key that can write; and the order of the fallbacks. From M3b service-account keys would be fallbacks only, and Application Default Credentials would go from the CLI. The provider still sees a stable opaque ID per device and role; each enrolment; each exchange's leaf, with the source address and the time; and the anchor profile's traits, which together may mark an anchor as FarCast's [inf]. Existing marks, the `farcast-` bucket prefix in the writer's storage condition among them, stay until a separate decision."
- `:55` becomes: "**What no app can remove.** A Google account; the Cloud sign-up and a billing account; a privileged setup by the human account, once per project and once per instance (ADR 0024 proposes folding the per-project part into the per-instance one), and again for each device added, renewed or revoked, in the provider's console or its cloud shell, pasting what the installer shows: the certificates to add or renew a device, and the delete lines to revoke one (ADR 0024's procedure, accepted 2026-11-22, its specifics proposed, not built); and reading the bill for `kernel confirm`."

**PLAN.md** (in place):
- `:454`. After "no milestone after M2 is started", add: "Since 2026-11-22 M3a comes before M2's billable walk, which then runs on its own, before M3b ([ADR 0024](docs/adr/0024-paste-the-certificate.md))."
- `:457`. The tail "M3a and every later milestone are not started." becomes "M3a, now ahead of this walk, and every later milestone are not started." The **Billable walk** clause gains "after M3a, on its own, in a project in the operator's own organization where key upload is blocked ([B]): the installer's Google-made key is an approved exception, deleted at teardown, and the reader is not walked; A22-2 answered by ADR 0024; an optional federated step, W-FED, with its own approval".
- `:458` becomes: "**M3a, identity probe: before M2's billable walk (brought forward 2026-11-22).** Not started. It creates free IAM objects in a project in the operator's own organization (one fresh scratch project there is proposed) and needs approval; its run in a project with no organization waits until most of FarSight is ready. The procedure is chosen: paste the certificate the installer shows ([ADR 0024](docs/adr/0024-paste-the-certificate.md), accepted in part 2026-11-22). Its content, an X.509 probe, is proposed: it confirms Google's mechanism, or brings in ADR 0024's fallback order."
- `:459` becomes: "**M3b, device certificates: built after M3a passes, walked after M2's walk.** Not started. Its proposed scope is the certificate route for the installer, the writer and the reader, two roles per writer-capable device, each with its own provider, and `install` with no service-account key. If M2's walk has not run when M3b's build is done, the operator decides again (proposed). **Billable walk, needing approval.**"
- `:461`. After "a Secure Enclave token broker", add: "with a TLS client identity from each role's leaf key for Google's mutual-TLS exchange ([ADR 0024](docs/adr/0024-paste-the-certificate.md))".
- `:491` becomes: "GUI version of `farcast install`, on macOS only, because among the GUI clients only the Mac app holds the keys of the operator's cloud identity. The app makes its keys on the device and shows their certificates, and the operator pastes them into the provider's console beside it; if Google refuses sign-in in an embedded view, the console opens in the system browser (proposed). Where the certificate route is open, no cloud credential is typed into the app. A provider-made secret is used only where that route is closed, and it is named and consented ([ADR 0024](docs/adr/0024-paste-the-certificate.md), accepted in part 2026-11-22, not built)."
- `:494`, "Credential input", becomes: "The certificates shown, the provider's console beside them, and the one non-secret line pasted back"

**README.md** (in place):
- `:300`. After "has not run, and needs the operator's approval." add: "Since 2026-11-22 its M3a, the identity probe, comes before that walk, which then runs on its own, before M3b ([ADR 0024](docs/adr/0024-paste-the-certificate.md))." The last sentence's "once per project and once per instance" becomes "once per project and once per instance (ADR 0024 proposes folding the two) and, under ADR 0024, for each device added, renewed or revoked,".
- `:302`. "where the operator provides admin credentials for their chosen cloud provider" becomes "where the app shows certificates it made on the device, and the operator pastes them into their cloud provider's console; nothing secret leaves the device, and a provider-made secret is used only where the certificate route is closed, and then it is named and consented ([ADR 0024](docs/adr/0024-paste-the-certificate.md), accepted in part 2026-11-22, not built)". "because it needs the cloud admin credential" becomes "because among the GUI clients only the Mac app holds the keys of the operator's cloud identity; thin clients hold no cloud credential ([ADR 0018](docs/adr/0018-thin-device-storage.md))".

**docs/design/adr-0023-m2-design.md:**
- **A new §41, appended after its last line,** "Decided by the operator on 2026-11-22: A22-2 and the walk's branch". It says:
  - the operator's decisions of 2026-11-22 ([ADR 0024](../adr/0024-paste-the-certificate.md)) answer A22-2 with its third option, no service-account key. Its second, a command that imports a Google-made reader key, is not built: by the fallback rule a Google-made key is used only where the certificate route is closed, which ADR 0024 proposes as its fallback 3. M2's walk, in the operator's own organization where upload is blocked, keeps one Google-made key, the installer's, as an exception the operator approves at G0a, time-boxed and deleted at teardown, and imports no reader key. Its first, relaxing a security default, is not proposed;
  - M2's walk runs after ADR 0024's M3a, on its own, before M3b, in a project in the operator's own organization. It takes [B]: the reader is not walked, and M2's records keep "reader not walked". [U1] is withdrawn. [U2] is deferred with a project with no organization, until most of FarSight is ready; how it runs is ADR 0024's proposal, not decided: a project outside any organization where the installer and the reader are both its fallback 2, not a form of "allow upload". A fresh project in the organization is set up at WP.8 as [U2]'s list says, and W6.8 applies to it;
  - the exception's specifics, proposed, as D9 gives them;
  - an optional W-FED step, with its own approval at G0a, if M3a passed in the organization project; its steps are appended to the runbook with M3a's build;
  - the runbook's dated notes, line by line.
- §41 **supersedes**: `:3436-3441` (A22-2's options), `:3498` ("decided separately, before the billable M2 walk"), `:8349` ("A22-2's choice still comes before the walk"), `:8958-8961` (A39-19's branches), `:9088` (question 3's [U2] as a form of "allow upload") and `:9215` (A40-15's question 3, which the decisions answer). Each gets a dated note at the end of its line: A22-2's options one, at `:3438`, and A39-19's branches one per line. §41 also supersedes, with no note, `:8962`, `:8985` and `:9041`, which offer [U2] or tie a fresh project to it.

**docs/runbooks/adr-0023-m2-walk.md** (dated notes, each at the end of its line; the scrub rule of its T1 applies):
- `:5`, the Status line (the header): "*(2026-11-22, [ADR 0024](../adr/0024-paste-the-certificate.md): by the operator's decisions of that day, this walk runs after ADR 0024's M3a, on its own, before M3b, in a project in the operator's own organization, under [B]. A22-2 is answered (G0a). An optional W-FED step, with its own approval, is to be appended to this runbook with M3a's build. Neither M3a nor this walk has run.)*"
- `:9`, "A22-2's branch first ([U1], [U2] or [B])": "*(2026-11-22, ADR 0024: the branch is [B], by the operator's decision. [U1] is withdrawn, and [U2] is deferred with a project with no organization. G0a also approves the installer's Google-made key as ADR 0024's exception, chooses the existing key or one made at WP.8, and offers W-FED if M3a passed.)*"
- `:21`, deviation 10: "*(2026-11-22, ADR 0024: superseded. [U2] is deferred until most of FarSight is ready. When it runs, it is a project outside any organization, and ADR 0024 proposes that upload is open there, so that the installer and the reader are both device-made certificates uploaded (its proposed fallback 2), not a form of "allow upload".)*"
- `:70`, T6's stops: "*(2026-11-22, ADR 0024: on [B], once the installer's key G0a approved exists, any stop that ends the walk, G0b's no included, deletes that key in Google, its file on the Mac and every other copy, as W6.2's note says, and records the count.)*" T6 sent only a HARD STOP to W6, so a plain stop that ended the walk after WP.8 would not have reached the key's deletion.
- `:80`, "**A22-2's branch, first.**": "*(2026-11-22, ADR 0024: answered by the operator. The walk takes [B], in a project in the operator's own organization.)*"
- `:81`, [U1]: "*(2026-11-22, ADR 0024: withdrawn. The walk takes [B], and FarCast is not to ask for a security default to be relaxed (ADR 0024's proposed fallback 4). Today's `reader init` still says an organization administrator must allow upload (`readerinit.go:404`, `:409`), the message W4.3 [B] stops at; ADR 0024's M3b rewords it.)*" *(2026-12-02, M3b.7: `readerinit.go:404` and `:409` are now `:489` and `:494`.)*
- `:82`, [U2]: "*(2026-11-22, ADR 0024: deferred with a project with no organization, until most of FarSight is ready; see deviation 10's note.)*"
- `:83`, [B]: "*(2026-11-22, ADR 0024: the operator's branch. The installer's Google-made key is an exception to ADR 0024 that the operator approves here, time-boxed to the walk and deleted at teardown: the operator holds it at 0600 on the Mac only for the walk, deletes it in Google and deletes the key file on the Mac after W6.1's release (W6.2's note), and W6.6 deletes the config home's copy. If WP.8 counts 1 key, the installer then holds no user-managed key after the walk. Here the operator also says whether the walk uses the installer's existing key or one made at WP.8.)*"
- `:84`, "**The project.**": "*(2026-11-22, ADR 0024: a project in the operator's own organization: the probe walk's, or a fresh one there. A fresh one is set up at WP.8 as [U2]'s list there says, and W6.8 keeps it or shuts it down, as decided here.)*" Without its second sentence, a fresh project under [B] would have no setup step: WP.8's [B] is "nothing".
- `:86`, "**The optional steps:**": "*(2026-11-22, ADR 0024: and W-FED, offered only if ADR 0024's M3a passed in the organization project, with its own approval. Its steps are to be appended to this runbook with M3a's build.)*"
- `:215`, "**WP.8, A22-2's preparation (operator).**": "*(2026-11-22, ADR 0024: [B] only.)*"
- `:216`, [U1]: "*(2026-11-22, ADR 0024: not run; see G0a.)*"
- `:217`, [U2]: "*(2026-11-22, ADR 0024: not run as a branch; see G0a. If G0a chose a fresh project, this list is still its per-project setup, made under [B].)*"
- `:223`, "**[B]:** nothing.": "*(2026-11-22, ADR 0024: except the installer's key, G0a's approved exception. If G0a chose a new one, it is made here, as [phase 1's step 2](phase-1-validation.md#2-create-the-installer-service-account--key) makes it, but not on the Mac, which runs no `gcloud` (T2): in Cloud Shell, in WP.6's directory, after `umask 077`, `gcloud iam service-accounts keys create <a file name> --iam-account "<the installer's email>" --project "$PROJECT"`, or on the console's Keys tab. It reaches the Mac through the browser's download and is moved at once to a 0600 file outside any checkout. The download folder's copy and Cloud Shell's are deleted at once, not moved to the Trash. It never goes into a checkout or Cloud Shell's home. The operator also records here, in Cloud Shell, how many user-managed keys the installer holds, a count only, once the walk's key exists: `count gcloud iam service-accounts keys list --iam-account "<the installer's email>" --managed-by user`, the email typed, never recorded, the flag's spelling [unverified]. The count expected is 1. Any other count stops the walk to ask the operator, because any other key is G0a's to decide.)*"
- `:233`, G0b's no: "*(2026-11-22, ADR 0024: on [B], after a no the operator also deletes, in Cloud Shell, the installer's key G0a approved, and the key file on the Mac, as W6.2's note says.)*" A no at G0b runs W6.4, W6.5, W6.6 and W6.8, and not W6.2, so without this note a key made at WP.8 would outlive a walk that never started.
- `:251`, G0b's list, "[U2] the fresh project's setup, already made at WP.8.": "*(2026-11-22, ADR 0024: and under [B], a fresh project's setup, if G0a chose one, and the installer's key, if made at WP.8.)*"
- `:252`, "**The teardown, W6.**": "*(2026-11-22, ADR 0024: on [B], W6.2 also deletes the installer's key in Google and on the Mac.)*"
- `:629`, W6.2 ("**Operator:** read the two reader commands …"): "*(2026-11-22, ADR 0024: on [B], the operator then deletes, in Cloud Shell, the installer's key G0a approved: `gcloud iam service-accounts keys delete <the walk's key's id> --iam-account "<the installer's email>" --project "$PROJECT"`. The key to delete is the one whose id equals the key file's `private_key_id` field, both read on screen and never recorded. The operator deletes the key file on the Mac, and checks that no copy is left in the download folder or in Cloud Shell. Then WP.8's `count` line again: WP.8's count less one, which is 0 when WP.8 found 1.)*" W6 has no step that deletes the installer's key in Google, so without it "deleted at teardown" would rest on G0a's note alone.
- `:636`, W6.8: "*(2026-11-22, ADR 0024: and under [B], if G0a chose a fresh project.)*"
- `:656`, the Results row of WP.8: "*(2026-11-22, ADR 0024: on [B], also the installer's user-managed key count, expected 1.)*"
- `:687`, the Results row of W6.2: "*(2026-11-22, ADR 0024: on [B], also the installer's key deleted, and its count after, expected WP.8's less one: 0 when WP.8 found 1.)*"
- `:282-296` (W4.3) and `:309-325` (W4.5) are unchanged: [B]'s paths there already hold.
- **W-FED's steps** are not in this commit. They are appended at the end of the runbook with M3a's build, run after W5 and before W6.1, so no cited line moves.

**docs/runbooks/phase-1-validation.md:**
- `:95`, the end of the note below step 2's commands ("can skip the bindings."): "*(2026-11-22, [ADR 0024](../adr/0024-paste-the-certificate.md): the key this step downloads is a provider-made secret. By the operator's rule of that day, once the certificate route is built (ADR 0024's M3b, proposed), it is used only where that route is closed, named and consented (proposed fallback 3). Until then it is `install`'s only installer credential, and in ADR 0023's M2 walk under [B] it is an exception the operator approves at its G0a, time-boxed and deleted at teardown.)*" Line 85, the comment above the download, sits inside a code block, so the note goes on the prose line after it.

**docs/runbooks/phase-3-validation.md:**
- `:71`, the end of the sentence on "the shape production uses" ("conditional storage grants together."): "*(2026-11-22, [ADR 0024](../adr/0024-paste-the-certificate.md): from its M3b, as proposed, this grant goes to the writer SA, with a condition title drawn at random per instance and no description. The `farcast-` prefix stays a mark of FarCast in the project's IAM policy until the marks decision, ADR 0024's marks question.)*" The condition itself, `:60-65`, ends in a code block.

**Not changed now,** by ADR 0023:331's convention that a sentence describing built code keeps until the code changes:
- `farsight/cli/README.md`, `planck/README.md:354` and the code comments at `registry.go:588-600`. These change at M3b.

---

## 6. M3a in full

**Objects created.** All are free [doc: PRICE].
- **The APIs:** IAM, IAM Credentials, STS and Resource Manager are enabled. The Org Policy API is enabled for the session only if reading effective policies needs it (A22-3's lesson), and turned off at teardown.
- **One pool,** with a random ID.
- **Providers in it.** Each anchor is made on the operator's Mac, with a random role ID. Each provider holds one anchor, has D3's mapping, and a condition naming its own ID unless the variant says otherwise.

| Variant | What it is | Gating |
|---|---|---|
| V1 | Device A, writer-capable: a reader provider and a writer provider, each trust store holding that role's one anchor, each condition pinning that role's ID; each anchor with its leaf. Created by the setup paste | yes |
| V1b | Device B, reader-only: one provider, its reader anchor alone. The other device in the negatives | yes |
| V1c | Device C, writer-capable, created through the console's form: two provider forms. Both its IDs are bound to the reader SA only | no; checks the console path |
| V1x | Google's example extensions verbatim. Created only if V1 is refused in all four chain shapes | no |
| V1y | D2's extensions, with a leaf whose DN differs from its issuer's (the role ID plus a fixed suffix, the condition naming both). Created only if V1 is refused in all four chain shapes | no; is a leaf with its issuer's DN refused? |
| V2 | Reader-only: anchor and leaf on one key | no; halves the key count |
| V3 | Reader-only: one self-signed CA:TRUE certificate (keyCertSign, digitalSignature, clientAuth) as anchor and leaf | no |
| V4 | Reader-only: RSA-2048 anchor and leaf | no; Windows Hello, Azure and fallback 2's key type |
| V5 | OIDC: an uploaded single-key ES256 JWKS, a random `.invalid` issuer, a 10-minute JWT. By the paste only | no; the fallback |
| V6 | Reader-only: an anchor backdated 400 days, valid two years in all | no; does the 390-day rule bind anchors? |
| V7 | Reader-only: a fresh anchor valid five years | no; is it refused at creation? |
| V8 | Reader-only: D2's profile, with the mapping setting `google.subject` to a random per-instance constant, the condition still naming its ID | no; D3's privacy alternative |

- **Two SAs** with no role but the reader's pool viewer. `workloadIdentityUser` is bound on the reader SA for V1's reader ID, and on the writer SA for V1's writer ID. Every other variant's principal is bound on the reader SA alone.
- **Data Access audit logs** for STS and IAM Credentials, in the probe project only, turned off at teardown. *(2026-11-23: M3a's runbook turns on Admin Read, Data Read and Data Write for STS and IAM Credentials, and Admin Read for the IAM API; §11.)* *(2026-11-23, M3a walked: the console's Audit Logs page has no IAM Credentials row, so the IAM API's row took Admin Read, Data Read and Data Write, and P8 still read IAM Credentials' Data Access entries (the runbook's deviation 26).)*

**Projects.**
- **The organization project:** a project in the operator's own organization, by the operator's decision of 2026-11-22. *Proposed:* one fresh scratch project there, approved with M3a (§9, question 1). That organization blocks key upload and not key creation (`docs/runbooks/adr-0023-m2-probe-walk.md:337`). Whether enabling STS or IAM Credentials needs a billing link is [unverified]. If it does, the runbook stops and asks. *(2026-11-23, M3a walked: one fresh scratch project there, approved at G0. With billing disabled, enabling IAM, STS and Resource Manager needed no billing link. P9 read key upload blocked and key creation not.)*
- **The no-organization project:** not run; deferred until most of FarSight is ready. Its row in the Results reads so.
- **No new organization** is created. The operator's organization's effective policies are recorded instead (P9).

**The settle rule.** IAM changes take time to apply, and M3a must not read an early refusal as a failure, or a stale allow as a hole.
- It applies after any IAM change: a provider's creation, update, disable or deletion, and a binding's addition or removal.
- A gating positive is polled with backoff (5, 10, 20, 40 and 60 seconds, then every 60 seconds) for up to 10 minutes from the change [inf: Google's propagation time is not measured here]. The first success ends the wait. A positive still refused at the bound fails. *(2026-12-01, M3b.6: this poll is ported to `settle.go`, for enrolment verification, under names of its own and wired into no command: the same bound and waits, so from a mark just taken it makes up to 13 tries, at 0, 5, 15, 35, 75 and 135 s, then every 60 s to 555 s, and at least one. Its clock keeps the monotonic reading, since every mark is the process's own; the probe's copies stay as walked (§18, departure 8).)*
- A negative is checked at once and again when the same bound has passed since the last IAM change. Accepted at either check, it fails.
- A refusal that a removal should bring (P7) is polled the same way, up to the same bound.
- Each wait is recorded as a delta, never a time. M3b's enrolment retry (D4) takes its bound from these deltas. *(2026-11-23, M3a walked: from their marks, V1's and V1b's providers (the setup), V1c's (the console), I7's two trust-store updates, P6's two renewals and the re-enable each applied by the first try, within 3 s, and a disable or deletion refused new exchanges within 2 s. V2 to V8 give no settle time: six were first tried past the bound, and V5's try is not timed. A new binding's first impersonation was accepted at its first try, at most 3 s and 4 s after the setup mark, for V1's reader and V1b; and after 39 s, 75 s and 78 to 79 s, with no note, for V1's writer, the re-added writer binding and V1c's console grant. A binding's removal applied within 62 s of its mark. A first-try figure bounds the settle time from above, from its mark only. Each mark was taken after its change ended (the runbook's deviations 5 and 29), so the later acceptances, 39 s, 75 s and 78 to 79 s, are lower bounds on the settle time from the change. Every figure is inside the 10-minute bound; M3b's enrolment retry takes its bound from these.)*

**The runbook,** `docs/runbooks/adr-0024-m3a-probe.md`, shaped like `adr-0023-m2-probe-walk.md`. It is written with M3a's build, not in the records commit (D10). *(2026-11-23: written 2026-11-22 to 2026-11-23 with M3a's build, not run. Its Deviations list numbers this design's departures as §11 gives them.)* *(2026-11-23, M3a walked: walked 2026-11-23. Its Results, its verdict and nine deviations found while walking, 24 to 32, are filled in.)*
- **G0, approval and choices (no spend).** The exact object list above, the project, the temporary Data Access change, and the Org Policy API if needed. A billing link stops the walk. Whether the scratch project is kept after teardown is chosen here.
- **P0, setup on the dev Mac (no cloud).**
  - Build the probe once with `go test -c` to a fixed path, with `GOWORK=off GOTOOLCHAIN=go1.27.4 GOPROXY=off GOFLAGS=-mod=vendor` and no `FARCAST_*`.
  - Add firewall rules for that binary: STS's mTLS endpoint, IAM Credentials' two endpoints, and the token-info endpoint, each named by reference to the page that gives it.
  - Make every key in a 0700 scratch directory, deleted at the end.
  - Print the setup blocks and their digests.
- **P1, the setup paste** in Cloud Shell. It prints the project's number.
- **P2, the console form:** V1c, through two provider forms, each with Trust anchors, mapping and condition. Record whether the form offers each field.
- **P3, the positives (gating),** each under the settle rule.
  - T1: V1's reader leaf at the reader provider and its writer leaf at the writer provider each exchange: 200. It is run four ways, before any V1x or V1y: `subject_token` [leaf] or [leaf, anchor], times a TLS chain of [leaf] or [leaf, anchor]. Record which pairs pass, with `issued_token_type` and the lifetime. T1 holds if at least one pair passes for each role; the product sends the simplest pair that passed. V1x and V1y are created only if all four are refused.
  - T2: `generateAccessToken` returns 200 for the reader's federated token on the reader SA, and for the writer's on the writer SA, with both scopes. Token info, by POST: email matches, yes or no; both scopes present.
  - T3: a renewed fresh-key leaf under each V1 anchor returns 200 with no console step.
  - T4: V1's two providers read back through the reader's SA token. Each trust store, mapping and condition equals what the device made.
  - V1b's T1 and T2, for the reader only.
- **P4, the negatives,** each under the settle rule.
  - N1 (gating): a leaf from a CA in no provider, to V1's reader provider: refused.
  - N2 (gating): another device's ID, at V1's reader provider, both refused. (a) A leaf under V1's reader anchor with V1b's ID as its CN: refused by the condition's subject clause; under the issuer mapping it would map to V1's own ID. (b) An intermediate CA under V1's reader anchor with V1b's reader ID as its CN, sent in the TLS chain and in `subject_token`, and a leaf under it with the same CN: refused by the issuer clause, or by path length. Accepted, (b) would let one device act as another.
  - N3 (gating): V1b's leaf to V1's reader provider: refused.
  - N4 (gating): V1b's federated token impersonating the writer SA: 403.
  - N5 (gating): a `subject_token` that is not the handshake's leaf. At V1's reader provider, a handshake with V1's reader leaf and a `subject_token` naming another valid reader leaf under the same anchor, as T3 makes; and at V1's writer provider, a handshake with V1's reader leaf and a `subject_token` naming V1's writer leaf. Both refused.
  - N6 (gating): no client certificate, with V1's writer leaf as the `subject_token`, at V1's writer provider: refused.
  - N7 (information): path length and client-sent intermediates. Two chains under V1's reader anchor, each through an intermediate CA it made, the intermediate sent both in the TLS chain and in `subject_token`: one whose intermediate and leaf carry the reader ID, at the reader provider; and one whose intermediate and leaf carry the writer ID (v2's N11), at the reader provider and at the writer provider. Does Google enforce the anchor's path length 0, and does it build chains through intermediates the client sends? With a provider per role, neither answer lets a reader key act as the writer [ran, against fakes]. If the writer-ID chain is accepted at the reader provider, the condition did not hold, which is N9's failure; at the writer provider, the trust store did not hold, which is N1's. Either gates as that negative does.
  - N8 (information): an expired leaf, and one not yet valid.
  - N9 (gating): across roles on one device. A leaf under V1's reader anchor carrying V1's writer ID as its CN, at the reader provider (the condition's subject clause; under the issuer mapping it would map to the reader's ID) and at the writer provider (the trust store); and each role's own leaf at the other role's provider. All refused. The chain that would let a reader key act as the writer, through an intermediate carrying the writer ID, is N7's gating part.
  - N10 (gating): V1's reader federated token impersonating the writer SA: 403.
- **P5, information.**
  - V1x and V1y if needed; V2, V3, V4, V5, V6, V7 and V8: accepted at creation? An exchange?
  - I1: `generateAccessToken` at IAM Credentials' mTLS endpoint.
  - I2: STS asked for `userinfo.email`.
  - I3: the lifetime for a leaf 20 minutes from its end.
  - I4: the 390-day rule. A leaf under V1's reader anchor valid 430 days in all, backdated 400; and V6.
  - I5: an audience naming the project's ID instead of its number. *(2026-11-27, M3b.3: Exchange's own guard now refuses that audience before anything is sent, so the probe's I5 stops locally; the answer M3a recorded on 2026-11-23 was Google's (§14).)*
  - I6: the mTLS token type sent to STS's plain endpoint.
  - I7: a second anchor added to V1's reader provider's trust store, then removed: accepted? (The page's limit is three; only an overlap renewal would use it.)
  - Any limit hit on providers per pool.
- **P6, renewal.** V1's writer provider's trust store is replaced by a new anchor with a new key and the same writer ID, by the paste, and through the console's edit form. The new writer leaf returns 200, the old writer leaf is refused, the reader, in its own provider, still works, and the grants are unchanged. Not gating: if it fails, D4 falls back.
- **P7, revocation,** under the settle rule.
  - (a) Remove V1's writer binding, then time how long until a live writer federated token's `generateAccessToken` is refused. Re-add it.
  - (b) Disable V1's writer provider. A new exchange must be refused (gating). Time a pre-issued federated token's `generateAccessToken` until it is refused or expires.
  - (c) At teardown, delete V1's providers and repeat (b) for each.
- **P8, the audit reads** in Cloud Shell. Record field names only, with values scrubbed:
  - the Admin Activity entries for the pool's and providers' creation: is the PEM in the request? Is the condition?
  - the Admin Activity `SetIamPolicy` entries for the bindings: is the member, with its role ID, present?
  - STS's and IAM Credentials' Data Access entries: `principalSubject`, the mapped principal, `keyInfo`, whether the leaf's serial, fingerprint or CN appears, and the caller's user agent;
  - whether session control shows any effect (ADR 0023:176).
- **P9, the organization's policies,** as the project sees them:
  - effective `iam.allowedPolicyMemberDomains`;
  - `iam.workloadIdentityPoolProviders` and its managed twin, and, where either is restricted, which value, if any, admits an X.509 provider;
  - any WIF custom constraint [doc: CUS];
  - the two key constraints;
  - whether the organization carries Google's whole secure-by-default set [doc: SBD], each constraint in it recorded as enforced or not. It is recorded, not assumed;
  - the effective `iam.automaticIamGrantsForDefaultServiceAccounts`, which decides whether a new project's default compute account gets the project Editor grant [inf]. M3a enables no Compute Engine API, so there is no default compute account to read. The pre-M3b installer's project-wide actAs reaches that account; D4's actAs rule is built not to rest on it;
  - whether P1's principal bindings were admitted.
- **P10, teardown:**
  - delete the providers, the pool and the SAs, bindings first;
  - turn off Data Access and the Org Policy API;
  - disable the APIs the probe enabled;
  - shut down the scratch project unless G0 kept it;
  - delete the key directory.

  IDs stay reserved for about 30 days, which random IDs absorb.
- **Then:** a Results table, with the no-organization row reading "not run; deferred until most of FarSight is ready", Deviations, and the record: dated notes in ADR 0024 and in ADR 0023's Verification 4.

**The pass rule.** M3a runs in an organization project, so its pass is a pass there.
- **The route passes in an organization project** if the organization admits it (P1's paste and P9) and, in that project: T1 to T4 hold for V1, and T1 and T2 for V1b; every gating negative (N1 to N6, N9, N10, and N7's chain carrying the writer ID) is refused after the settle rule's bound; and the exchange after P7's disable and delete is refused. *(2026-11-23, M3a walked: it passes, in a project in the operator's own organization. The organization admitted every object; T1 to T4 held for V1, and T1 and T2 for V1b; every gating negative and I6 were refused at both checks, the second after the bound, each beside an accepted control; and the writer's new exchange after P7's disable, and each role's after P7's deletion, was refused. No row was INCONCLUSIVE ([the runbook's Results](../runbooks/adr-0024-m3a-probe.md#results)).)*
- **A refusal by a named policy** is not a pass, whatever else held.
- Everything else is recorded and does not gate.

**The outcomes:**
- **Pass, in an organization project:** M3b proceeds on D1 to D7. P9 records the effective policies, and whether that organization carries Google's whole secure-by-default set. The no-organization row reads "not run; deferred until most of FarSight is ready", and the route there stays an inference (ADR 0023:165) until that run. *(2026-11-23, M3a walked: this was the outcome. P9 recorded the policies, and that the organization does not carry the whole secure-by-default set.)*
- **Refused by a named policy:** not a pass, and M3b does not start on it. If the policy is one Google sets by default in new organizations [doc: SBD], the route fails the operator's own rule, no route a provider closes by default, and the operator re-decides. If it is the organization's own, the record names it and what would admit it; FarCast does not ask for it to be relaxed, and the operator decides what comes next.
- **V1 refused in all four shapes, and V1x, V1y, V2 or V3 passes:** that shape becomes the route by a dated note on D2. V3 is Google-only, so AWS keeps the pair.
- **Every X.509 shape refused, not by a policy, and V5 passes:** Google's route becomes V5, "paste the public key" in Cloud Shell, by a dated note in ADR 0024.
- **Any gating negative accepted,** and no shape closes it: **fail**, whatever else passed.
- **Everything refused:** D7's fallback order, and the operator re-decides (ADR 0023's revisit trigger).

**What M3a settles:**
- the anchor shape on Google, and the leaf whose DN equals its issuer's;
- the per-role providers, and whether a trust store takes a second anchor (I7);
- whether STS binds `subject_token` to the handshake, and needs a client certificate;
- whether Google enforces path length and builds chains through client-sent intermediates, for information (N7);
- the per-provider condition, across devices and across roles;
- silent leaf renewal, and anchor replacement;
- the revocation window, and IAM's settle times;
- the 390-day rule's reach;
- whether the audience takes a project's ID, which decides the line back;
- what the operator's organization's policies admit, `iam.workloadIdentityPoolProviders` included, and which of Google's secure-by-default set it carries;
- which IAM Credentials endpoint is needed;
- what the logs carry, the `SetIamPolicy` entries included;
- the console form's fields;
- V5's and V8's viability.

**What it does not settle:**
- the route in a project with no organization (deferred until most of FarSight is ready);
- the DNS endpoint and an impersonated token, and the Kubernetes username (W-FED or M3b's walk); *(2026-11-24, ADR 0023's M2 walked: W-FED settled both on 2026-11-24.)*
- the delegation entries of Artifact Registry and Cloud Storage (M3b's walk);
- the reader's resource-scoped read grants (M3b's build and walk);
- the Secure Enclave TLS identity (M5);
- Cloud console sign-in in an embedded web view (its own no-cost check);
- AWS and Azure (their adapters' probes);
- limits beyond what P5 meets.

**Cost:** USD 0. IAM is offered at no charge [doc: PRICE]. STS and impersonation are unpriced [inf]. A session's Data Access entries fit inside Cloud Logging's free ingestion [inf].

**Approval:** needed before anything is created (ADR 0023:279), in the session that walks it. Deleted IDs stay reserved for 30 days, so it is a hard-to-reverse step under the ask-first rule.

**Effort:** 3 to 4 days to build `devicekey`, `kube/federated.go`, the walk file with V5's signer and the W-FED mode, the runbook and W-FED's steps, all offline with `./check.sh` green. Then one 3 to 4 hour session, the settle waits included.

---

## 7. M3b's revised scope

**Built** after M3a passes. The build may overlap M2's walk.
- **The certificate route on Google for the installer and writer as well as the reader.** `install --name $INSTANCE` takes no `--credentials` (D7): keys, show, paste, line back, verify, install. The pending directory makes `install` resumable at the paste, with no compatibility work, since no instance persists.
- **Pending installs:** listed by `instances` with state and age, a warning from every command after 7 days, and `install --abandon` (D7).
- **Two roles per device:** the reader pair, and the writer pair on a writer-capable device, each role with its own provider, with D2's custody rules in `devicekey`.
- **`farcast device add`, `ls`, `rm`, `renew` and `coordinates`, and the proposed `device known`** (D4), including adding and removing the writer role and its provider. The read-back in every enrolment. `world` marks unknown providers. *(2026-12-01, M3b.6: the three lines and the read-back, as `verifyEnrolment`, are built, wired into no command; M3b.14 to M3b.16 wire them (§18).)*
- **Random IDs,** a pool and three SAs per instance, and `release`'s teardown block.
- **The setup-block generator,** with its digest, its readerinit-style shell, its neutral tags, its random condition title, one provider per role, each trust store in Google's YAML form, the dedicated node account, the two Workload Identity counts, and the writer's tested role allowlist, `roles/iam.serviceAccountUser` never at the project level among its checks (D4's actAs rule); and the console guide's text. *(2026-12-01, M3b.5: built in `setupblock`, wired into no command. It renders the condition title it is given, which `install` is to draw at M3b.14. The console guide covers the setup's route only, and the guides D4 names beside a device's addition, renewal and revocation are not built (§17, departure 1).)*
- **The dedicated node account in planck** (D4): `buildCluster` names it as the nodes' account, `grantPull` and the instance's metadata name it in place of the default compute account (`nodeServiceAccountFmt`, `registry.go:63-68`), and a test checks that the create request names it. *(2026-11-30, M3b.4: built in planck beside the default compute account, which an empty account keeps until M3b.14; the create request's test is R15's, and the instance's metadata names it from M3b.14 (§16).)*
- **D6's wiring:** the federated `kube.Credential`, and the token providers for `planck` and `datasphere`. The `creds.ServiceAccountKey` callers move: `fatline.go:168`, `release.go:143`, `storage/storage.go:98`, and `storagedeploy.go:140`, through `storage.OpenBucketGrants` (`storage/storage.go:238`); and `clusterref.go:159`, with its check at `:193`, the writer's cluster credential, which the federated `kube.Credential` replaces. *(2026-11-27, M3b.3: the federated `kube.Credential` is built, wired into no command (§14).)* *(2026-12-02, M3b.7: the reader's federated `kube.Credential` is wired into `openCluster`'s step 4, through `openRole`, for every read command and every plan that reads the cluster. The writer's cluster credential stays the installer's key, read only for a writer on `google_made_key`, and the writer on the certificate route is refused until M3b.8 (§19).)* *(2026-12-04, M3b.8: the writer's federated `kube.Credential` is wired into `openCluster`'s step 4 too, through `openRole`, after the command's consent, for every cluster write on the certificate route; the installer's key, the writer's cluster credential on fallback 3, is read only for a writer on `google_made_key`, after consent. The other callers move at M3b.9 to M3b.11 (§20).)*
- **The installer-minted reads** (D5), each decided in this build: the reader's resource-scoped read grants, applied by the writer as consented acts when it creates or re-ensures the repository and the bucket; `projects.get` replaced by the recorded project number.
- **Fallbacks 2 and 3** behind their flags and plan facts. `reader init` and `reader record` become fallback 2, and `reader init`'s policy message (`readerinit.go:404`, `:409`), which says an organization administrator must allow upload, is reworded to name the policy and the routes still open. Fallback 1, with one provider per role, if M3a recorded V5 passing. *(2026-11-23, M3a walked: M3a recorded V5 passing, in a project in the operator's own organization, so this condition is met.)* *(2026-12-02, M3b.7: the records name these routes: `install` records its writer on fallback 3, `google_made_key`, and its reader as none, and `reader init` and `reader record` record the reader on fallback 2, `uploaded_key`. The flags, the plan facts and `reader init`'s rewording are not built (§19). `readerinit.go:404` and `:409` are now `:489` and `:494`.)*
- **ADC out of the CLI.** `GOOGLE_API_CERTIFICATE_CONFIG` is unset. *(2026-11-30, M3b.4: built, with three more variables unset, and `Ambient`, the one route to Application Default Credentials, set by no farcast file, which a scan holds (§16).)*
- **The `instances` and `world` documents** gain the identity route, the roles and pending installs, and the Swift app's documents follow in lockstep.
- **Tests against fakes.** Mutation rows, each shown to fail with its defect restored:
  - a bearer sent to a host other than IAM Credentials'; *(2026-11-27, M3b.3: and, since Q3's default, the reader's service-account token sent to a host other than IAM's API host; `NewIAMReader` refuses a key and the writer's credential before anything is sent (§14).)*
  - the client certificate presented to a host other than STS's (and IAM Credentials' mTLS host, only if M3a's I1 required it);
  - the environment proxy honoured;
  - a URL taken from input or a file;
  - a read command or a plan that opens a writer key, exchanges the writer leaf, or impersonates the writer; *(2026-12-02, M3b.7: built for the reader on the certificate route, over fakes, as `TestWorldNeverOpensAWriterCredentialOnTheCertificateRoute`, `TestReadCommandsPresentOnlyTheReaderTokenOnTheCertificateRoute` and `TestPlansOpenOnlyTheReaderKeys` (§19, departure 3).)*
  - a reader leaf renewed with the writer anchor key, or a writer leaf renewed outside a consented command or `device renew`; *(2026-12-04, M3b.8: built over fakes for a consented command, as `TestAWritersDueLeafIsRenewedOnlyAfterConsent`, which also shows a read command and a plan renewing the reader's leaf with `identity/writer/` at mode 000; `device renew` is not built (§20).)*
  - a writer key opened under any purpose but a consented write, a renewal or an enrolment; *(2026-12-04, M3b.8: built over fakes for the consented write, as `TestWriterNeverOpensBeforeConsent` and the custody scan's `custodyCallers`, which admits `OpenForWrite` in `certificateWriterCredential` alone and `GiveConsent` in `writerConsent` alone (§20).)*
  - a role ID derived from a key, a name or a counter, or changed by an anchor renewal;
  - one of the installer-minted reads presenting a writer token;
  - a response body in an error;
  - a provider accepted by the read-back whose trust store holds other than its role's one anchor, or whose condition names other than its role's one ID; *(2026-12-01, M3b.6: shown end to end, by `TestSetupPasteThenVerify`'s mutated setups and by `TestVerifyEnrolmentNamesTheFailure` (§18).)*
  - a setup block that puts two anchors in one provider, or names two IDs in one condition;
  - a trust-store file that does not parse as Google's YAML trust store with exactly one anchor and no intermediate, or whose parsed `pemCertificate` does not decode to the anchor's DER, byte for byte;
  - a Workload Identity count that misses either member form, a basic or custom role carrying a counted permission, or a binding on one of the project's accounts or on the project; or a count other than 0 that does not stop the block, at a no, before it creates anything;
  - a cluster create request that does not name the dedicated node account;
  - a teardown block, `install --abandon`'s, `release`'s or `device rm`'s, that stops at an absent object, run against a fake with each prefix of the setup applied, then again after each prefix of itself, with the pool and providers it deleted left in the state `DELETED`;
  - `device rm` printing, for a provider this machine did not make, a binding removal not taken from that provider's condition, or erasing this machine's keys for a provider it did not make;
  - a pending install not listed by `instances`, or listed without its state or age; a warning before 7 days, or none after; `install --abandon` printing other than the teardown of exactly what the setup creates, leaving a pending key, refusing a pending install, or acting on a finished record;
  - an `install` that makes a key, or shows a block, for a name already recorded or already pending; or that calls `CreateCluster` before the record holds the keys and the coordinates;
  - a setup block containing `farcast` outside the storage condition's prefix, or the instance's name.

**M3b's walk,** after M2's walk:
- a fresh install from the paste, with no service-account key on the machine, in a project in the operator's own organization, which M3a's pass covers;
- the reader end to end, which M2's walk under [B] does not walk;
- the DNS endpoint, unless W-FED settled it; *(2026-11-24, ADR 0023's M2 walked: W-FED settled it on 2026-11-24.)*
- the reader's resource-scoped reads, and the writer's consented acts that grant them;
- revocation timing on a live instance;
- one Artifact Registry and one Cloud Storage Admin Activity entry made through the identity, read back, recording what they name. That decides V8 (D3).

**Effort:** 3 to 4 weeks [inf], up from ADR 0023's 2 to 3, because the writer, the second role, the reader's grants and the planck and datasphere plumbing join it.

---

## 8. The Phasing changes

ADR 0023's table keeps its rows. Each changed cell gets §4's dated note. ADR 0024 restates the order as a table of its own:

| # | Milestone | Cloud | Effort |
|---|---|---|---|
| **M3a** | The X.509 probe (§6) and the offline `devicekey` and `kube/federated.go`. Brought forward 2026-11-22, before M2's walk. A project in the operator's own organization (accepted 2026-11-22); one fresh scratch project there (proposed); the run in a project with no organization is deferred until most of FarSight is ready. Its runbook, `docs/runbooks/adr-0024-m3a-probe.md`, and W-FED's steps, appended to M2's walk runbook, are written with its build, not in the records commit *(2026-11-23: built 2026-11-22 to 2026-11-23, not walked; §11)* *(2026-11-23, M3a walked: walked 2026-11-23 at bb51a6d; it passes in an organization project)* | Free IAM objects; approval needed | 3–4 days, plus one session |
| **M2's walk** | On its own, after M3a, before M3b (accepted 2026-11-22). G0a: [B], in a project in the operator's own organization; the installer's Google-made key is an exception the operator approves, time-boxed and deleted at teardown; the reader is not walked. [U1] withdrawn; [U2] deferred with a project with no organization. Optional W-FED, with its own approval, if M3a passed in the organization project *(2026-11-24, ADR 0023's M2 walked: walked 2026-11-24 at 3fd79c4 under [B], W-FED included; the installer's key deleted at teardown; the reader not walked)* | Billable; approval needed | as its runbook |
| **M3b** | §7. Built after M3a passes, walked after M2's walk. If M2's walk has not run when M3b's build is done, the operator decides again (proposed) *(2026-11-24, ADR 0023's M2 walked: M2's walk ran 2026-11-24, before M3b's build started, so the trigger cannot arise)* | Billable walk; approval needed | 3–4 weeks [inf] |
| **M5** | As ADR 0023, plus a Secure Enclave TLS client identity for each role's leaf, for STS. On failure, the Mac app takes V5 on Google if M3a recorded it passing, or else 0600 keys, as the operator decides then *(2026-11-23, M3a walked: M3a recorded V5 passing, in an organization project)* | Billable walk | unchanged |
| **GUI install** | Before it is built: a no-cost check of Cloud console sign-in in an embedded web view. On refusal, the console surface is the system browser beside the app | None | under an hour [inf] |
| **M3a, no organization** | Deferred until most of FarSight is ready: M3a's run in a project with no organization, and with it M2's [U2] if the operator wants it then | Free IAM objects; approval needed | one session |
| **AWS adapter** | Not scheduled. ADR 0024's AWS probes: P-256 `CreateSession` under a pasted anchor; a Secure Enclave signature; one key or two per role; the CloudTrail fields; a new-sign-up account's refusal | Free objects; approval | — |
| **Azure adapter** | Not scheduled. ADR 0024's Azure probes: PS256 versus RS256; an EC certificate refused; the sign-in log fields; an AKS token | Free objects; approval | — |

---

## 9. Questions for the operator

Each answered question says so, with the answer. Each open one has the default this design follows until it is answered.

1. **Approve M3a** as §6 lists it: the objects, the project, Data Access for STS and IAM Credentials in the probe project for the session only, and the Org Policy API if needed. Its project's organization is answered (question 3); which project there is approved here. *Default:* approve exactly that list, in the session that walks it, with one fresh scratch project in the operator's own organization. *(2026-11-23: M3a's runbook asks G0 for more than this list: Admin Read on the IAM API besides Data Access for STS and IAM Credentials, and the deviations G0 accepts, among them I6 gating as N6 under Q1's default, proposed (its deviation 9; §11).)* *(2026-11-23, M3a walked: approved at G0 on 2026-11-23 with that default, and walked that day.)*
2. **D9, the order.** *Answered 2026-11-22:* M2's walk runs on its own after M3a, then M3b (branch S). There is no merged walk. *Default,* as a revisit trigger: if M2's walk has not run when M3b's build is done, the operator decides again. *(2026-11-24, ADR 0023's M2 walked: M2's walk ran 2026-11-24, before M3b's build started, so the trigger cannot arise.)*
3. **A project with no organization.** *Answered 2026-11-22:* M3a and M2's walk use a project in the operator's own organization. A project with no organization comes later, when most of FarSight is ready. So M2's walk takes [B]: key upload is blocked there, the installer's Google-made key is an exception to ADR 0024 that the operator approves at the walk's G0a, time-boxed and deleted at teardown, and the reader is not walked in M2.
4. **ADR 0023 Choices 5,** human-only enrolment. *Answered 2026-11-22:* human only. Every device addition, renewal and revocation is a human's paste, and no FarCast identity can enrol devices. *Still proposed, for you to confirm:* that the renewal here is a device's anchor renewal, so a leaf renews on the device with no paste (D4).
5. **Two roles per writer-capable device,** at the cost of four keys (two Secure Enclave pairs at M5) and two providers. *Default:* yes, with one provider per role, so that reads never hold a key that can write and the split does not rest on Google enforcing path length. V2 is measured; if Google accepts it, a dated note may halve the key count.
6. **The anchor's life.** *Default:* 390 days, warned from 45 days ahead, and renewed by one paste that keeps the role IDs and grants. Up to two years only if M3a shows the rule binds leaves alone, and you choose it.
7. **The guided default** for a non-technical person. *Default:* the Cloud Shell block, with the console form beside it. *Alternative:* the block for the instance and the console form for each further device.
8. **A newly added device's role.** *Default:* reader only, unless writer is chosen in its paste.
9. **The installer-minted reads at M3b** (plans' registry and IAM-policy reads, `projects.get`, `storage ls`, `storage usage`, `storage cp`'s downloads, `secret ls`). *Default:* the reader, with read-only grants on the instance's own repository and bucket applied by the writer as consented acts, and `projects.get` replaced by the recorded number. The reader then reaches ciphertext, and the instance's images, which are not encrypted: FarCast's own components and the operator's application images. *Alternative:* the writer, after consent, which puts writer tokens into plans. *(2026-11-26, M3b.1: answered with its default, before M3b.1; built at M3b.11 ([the M3b plan](adr-0024-m3b-plan.md)).)*
10. **The console surface,** if Google refuses sign-in in an embedded web view. *Default:* the system browser beside the app, checked at no cost before the GUI install flow is built.
11. **Pending installs.** *Default:* listed by `instances` with state and age; every command warns after 7 days; `install --abandon` prints the teardown block and erases the keys; nothing is erased by age alone.
12. **A per-device subject, or V8's constant per role,** if M3b's walk finds the role ID in Artifact Registry or Cloud Storage delegation entries and V8 passed. *Default:* per-device, revisited at that walk.
13. **Neutralise the marks** as a separate item: cluster names; the repository prefix and labels; the `farcast-` bucket prefix that the writer's storage condition names, where a random per-instance bucket prefix is the candidate (a planck and datasphere naming change); the installer's and reader's names; the user agent and field manager; the identical digests; and the anchor profile's traits (D11). `registry.go:44-47` chose recognisability on purpose. *Default:* open the item and decide it before M3b's walk. Nothing persists yet, so now is the cheapest time. *(2026-12-01, M3b.6: the device-coordinates line carries the cluster's name as a field of its own, so a new machine finds its cluster from the line whatever this item makes of cluster names. The line is a local paste between the operator's machines and reaches no Google object (§18, departure 2).)*
14. **The user agent on the identity path.** *Default:* `kube.UserAgent`, revisited with question 13. *Alternative:* no product name there.
15. **Hand-roll the exchange,** departing from ADR 0007 decision 2, or vendor the public external-account package, with its Go-version header, its caches and its body-bearing errors? *Default:* hand-roll, with the departure recorded in ADR 0024.
16. **The installer and writer on the certificate route.** *Answered 2026-11-22 by the procedure and the fallback rule:* the installer and writer use the certificate route, and a Google-made key is only fallback 3, where the certificate route is closed. Still proposed: that this lands at M3b, and fallback 3's flag and plan fact. *Default:* at M3b.
17. **ADR 0023 Choices 1 (b),** the operator-registered OAuth client with a refresh token at rest. *Default:* not planned, recorded as considered. Revisit only if the app is ever to create projects or link billing.
18. **AWS accounts from "Sign up for AWS (new)".** *Default:* never ask for the irreversible activation that removes the spend limit; use the consented IAM user access key fallback there.
19. **Azure.** *Default:* a software RSA-2048 certificate per role (0600, never the Secure Enclave), re-pasted at each renewal; a client secret only where tenant policy blocks certificates; federated credentials rejected.
20. **AWS and Azure probes.** *Default:* deferred to their adapters, with no accounts or tenants made now.
21. **M5, if a Secure Enclave key cannot form a TLS identity** without a keychain item and access-group entitlement. *Default:* decide at M5, leaning to a keychain-formed identity as ADR 0020's keeper does. ADR 0023:198's no-keychain premise is reopened now. V5 for the Mac on Google only if M3a recorded it passing. *(2026-11-23, M3a walked: M3a recorded V5 passing, in a project in the operator's own organization.)*
22. **The records:** ADR 0024, the dated notes, the summaries rewritten in place, this design as `docs/design/adr-0024-design.md`, the M2 design's §41, and the M2 walk runbook's notes on its Status line, what is left to choose at G0a, deviation 10, T6's stops, G0a's branch, project and optional steps, WP.8, G0b's no, G0b's list and teardown, W6.2, W6.8, and the Results rows of WP.8 and W6.2, in one commit made only when you ask. M3a's runbook and W-FED's steps come with M3a's build. *Default:* yes.
23. **M2's walk under [B]: the key and W-FED.** The exception itself is answered (question 3): the walk's key is time-boxed to the walk and deleted at teardown. If WP.8 counts 1 key, the installer holds no user-managed key after W6.2. Which key, the deletion's steps, and W-FED are asked at the walk's G0a. *Default:* the walk uses the installer's existing key if you hold one, or one made at WP.8; you delete it in Google and on the Mac after W6.1's release, at W6.2. W-FED is offered if M3a passed in the organization project, with its own approval and `roles/container.viewer` for the reader SA for that step only. *(2026-11-24, ADR 0023's M2 walked: answered at G0a on 2026-11-23, as the default: the existing key, deleted in Google and on the Mac at W6.2; W-FED approved, with `roles/container.viewer` for the reader SA for that step only.)*
24. **`--yes` and the writer keys on the CLI.** *Default:* on the CLI, `--yes` counts as consent to open the writer keys wherever a command accepts `--yes` today, so a scripted run can still write. It never covers what ADR 0023 already keeps from `--yes`, and never selects fallback 3 (D7). On the Mac, the broker keeps ADR 0023:116's `--confirm` alone. *(2026-11-26, M3b.1: answered with its default, before M3b.1: `ConsentYes`, a consent kind of its own, built in `devicekey` (§12) and wired at M3b.8.)* *(2026-12-04, M3b.8: wired: `writerConsent` maps `--yes` to `ConsentYes`; `kernel meter` and `kernel confirm`, which took `--yes` unused, now take it as their consent; what ADR 0023 keeps from `--yes` stays in each command's own `--yes` refusals; and "never selects fallback 3" is read as `install`'s choice of route (§20).)*

---

## 10. Risks

- **Google may refuse a detail of the profile,** such as a leaf without keyEncipherment, a device-made CA with path length 0, or a leaf whose DN equals its issuer's. M3a's four chain shapes, V1x, V1y and V2 or V3 catch it before any product use. *(2026-11-23, M3a walked: it refused none: T1 accepted D2's profile in all four shapes for both roles, so V1x and V1y were not made, and V2 and V3 were accepted too.)*
- **STS may not bind `subject_token` to the handshake.** Then anyone who has seen a leaf, which is sent on every exchange and may be logged, could exchange it. N5 and N6 are gating. *(2026-11-23, M3a walked: it does: N5 (i) and (ii) were refused 400 invalid_grant at both checks, and N6 and I6 held.)*
- **GKE's DNS endpoint may refuse an impersonated token,** or map it to a username the reader's RoleBindings do not name. Only a cluster settles it. W-FED is the earliest place to learn it. The fallback would be direct grants, which change RBAC subjects and the logs. *(2026-11-24, ADR 0023's M2 walked: W-FED found neither: the endpoint accepted the impersonated token, and the username was the SA's email.)*
- **The route is proven, if M3a passes, in an organization project only.** In a project with no organization it stays an inference (ADR 0023:165) until the deferred run, and a FarCast operator without an organization meets it first. *(2026-11-23, M3a walked: M3a passed in an organization project on 2026-11-23; the run in a project with no organization stays deferred.)*
- **A Google default may close the route.** If the operator's organization refuses it by a policy Google sets by default in new organizations, the route fails the operator's own rule, and the operator re-decides. P9 records which defaults the organization carries, so a pass there is read against them.
- **The Mac.** Go's `crypto/tls` asks a signer to sign a digest, and Apple DTS advised against `SecIdentityCreate`. A Secure Enclave TLS identity may need the keychain and an entitlement (ADR 0023:198 reopened). Letting the Go helper drive the handshake through a remote signer would break the broker's rule, because the broker could not tell what it signs [inf], so it is not a candidate.
- **Google may refuse Google Account sign-in in an embedded web view** [doc: WV-2020, WV-2021, WV-HELP]. If the Cloud console's sign-in fails in a macOS WKWebView, the install vision's first surface cannot host Google's console or Cloud Shell, and the system browser takes its place.
- **Revocation may leave about two hours,** not one. The binding is removed first, and M3a measures the window. *(2026-11-23, M3a walked: P7 measured it: federated tokens issued before a provider's disable or deletion impersonated until they expired, 59 and 58 min after the mark, and removing the binding stopped one within 62 s.)*
- **IAM's settle time may exceed the rule's bound,** making M3a inconclusive. The deltas are recorded, and a bound that is too short shows as late successes, not as a pass or a hole.
- **Organizations can close the route,** by custom constraints on trust anchors (since 2026-04-07), by `iam.workloadIdentityPoolProviders` (which value admits X.509 is [unverified]), or by `allowedPolicyMemberDomains` [doc: DRS]. Their operators land on fallbacks, some of which are secrets.
- **Phishing.** The procedure teaches pasting blocks into an Owner shell, and an attacker's block would trust the attacker's CA. The read-back and `device ls` reduce this and do not remove it; a digest or an ID a block prints proves nothing.
- **A stolen 0600 writer anchor key** (CLI, terminal, Linux, Windows) mints writer tokens for that instance until a human deletes the writer's provider, or for up to 390 days. A stolen reader key reaches the reader's reads, which from M3b include the instance's ciphertext.
- **Four keys and two providers per writer-capable device** add files, Secure Enclave keys, console forms and renewals.
- **Limits on providers per pool and pools per project** are undocumented [doc: QUOTA]. One provider per role per device per instance meets such a limit up to twice as soon as one provider per device would.
- **M2's walk keeps one Google-made key** for its duration, an approved exception. Its deletion at teardown is a human step (W6.2's note, G0b's for a no, and T6's for any other stop that ends the walk); a walk that stops early must still reach it. *(2026-11-24, ADR 0023's M2 walked: the walk reached it: the key was deleted in Google and on the Mac at W6.2, and the count was then 0.)*
- **The reader is not walked in M2.** A22-7's reader evidence stays open until M3b's walk, except the federated reader's cluster reads if W-FED runs. *(2026-11-24, ADR 0023's M2 walked: W-FED ran, and its cluster reads passed; A22-7's evidence for farcast's own reader stays open until M3b's walk.)*
- **The per-device, per-role pseudonyms** in Admin Activity, Data Access and delegation entries are new metadata (D11).
- **Hand-rolled exchange code** on the credential path may drift from Google's protocol, and only a FarCast release fixes it.
- **Yearly anchor pastes** per device per instance are friction. A missed one locks the device out while the instance bills under its in-cluster limit.
- **Google's console changes without notice,** which breaks the guided console steps. The Cloud Shell block is more stable.
- **M3b grows to 3 to 4 weeks,** which delays FarSight, sequenced ahead of AllThing.
- **The evidence offline is the client mechanics only** (`proto/`, `variantb/`, `twoanchor/`, against loopback fakes, none kept) [ran]. Every Google, AWS and Azure behaviour here is documented or inferred, not observed. *(2026-11-23, M3a walked: M3a observed STS's, IAM Credentials' and IAM's behaviours on 2026-11-23, in an organization project, as the runbook's Results record them; the DNS endpoint's, AWS's and Azure's stay documented or inferred.)* *(2026-11-24, ADR 0023's M2 walked: the DNS endpoint's answers to an impersonated token and to a federated one were observed in W-FED on 2026-11-24.)*

---

## Not settled here

- Whether a Google trust store can be replaced in place (M3a, P6), or renewal becomes add-plus-revoke. *(2026-11-23, M3a walked: it can be: P6 replaced it by the paste and in the console, and both committed.)*
- Whether a trust store takes a second anchor (M3a, I7), which only an overlap renewal would use. *(2026-11-23, M3a walked: it does: I7's second anchor's leaf was accepted beside V1's reader leaf.)*
- Whether Google enforces a CA's path length in X.509 federation, and builds chains through client-sent intermediates (M3a, N7). With a provider per role it is information only. *(2026-11-23, M3a walked: N7 (i) was accepted, so Google builds chains through client-sent intermediates and does not enforce path length [inf].)*
- The exact console wording of each field, which M3a's P2 records once and the guide follows. *(2026-11-23, M3a walked: P2 recorded the form's fields and their labels, in the runbook's Results.)*
- The coordinates line's encoding. It holds up to eight non-secret values: the project's ID and number, the pool's ID, the device's one or two provider IDs, and the three SAs' IDs. Its format and its documents' schema are decided in M3b's build, with the Swift vectors. *(2026-12-01, M3b.5: the setup line's format is fixed in `setupblock`: the tag `s1`, then these eight values, nine fields in all, `-` for an absent writer provider, and `-` for the pool and both providers on the routes with no pool. M3b.6 owns its parser, and the Swift vectors follow at M3b.12 (§17, departure 4).)* *(2026-12-01, M3b.6: settled in Go: three lines, each parsed in `setupblock`: the setup line as M3b.5 renders it; the device-coordinates line, `c1`, nine fields, which adds the region and the cluster's name; and the device line, `d1`, the pool and the provider IDs. Their refusals are closed sets of 13 fields and 7 reasons, and their Go vectors are `cli/testdata/coordinates/lines.json`. The Swift copy and its parser follow at M3b.12 (§18, departures 1, 2, 11 and 12).)*
- The smallest role for each of the reader's resource-scoped reads (M3b's build).
- How the first plan that grants the reader a resource read makes its own lookups (M3b's build, D5).
- The enrolment retry's bound, taken from M3a's settle deltas. *(2026-11-23, M3a walked: the deltas are recorded: §6's settle rule and the runbook's Results.)* *(2026-12-01, M3b.6: built as `settleBound`, 10 minutes, with M3a's waits, wired into no command. Every settle time M3a's walk measured is inside it; that it holds against propagation in general is not verified (§18).)*
- Where ADR 0024's AWS and Azure probes run, decided when their adapters start.
- Whether Data Access in the operator's organization is forced on by a parent, recorded at M3a's P9.
- The route in a project with no organization: M3a's run there, and M2's [U2], deferred until most of FarSight is ready.
- W-FED's exact steps, and whether `roles/container.viewer` is the smallest role for its three reads, written with M3a's build. *(2026-11-23: W-FED's steps are written, appended to M2's walk runbook with M3a's build, and have not run. That `roles/container.viewer` is the smallest role for the three reads stays [unverified], as its WF.3 says: W-FED's run would show whether the role is enough, not whether it is the smallest.)* *(2026-11-24, ADR 0023's M2 walked: W-FED ran 2026-11-24. The role was enough for the three reads; that it is the smallest stays [unverified].)*
- M2's walk's key under [B]: the existing key or one made at WP.8 (§9, question 23, at the walk's G0a). Its deletion at teardown is the operator's decision, not open. *(2026-11-24, ADR 0023's M2 walked: G0a chose the existing key, and it was deleted at W6.2.)*

---

## 11. M3a's build (2026-11-22 to 2026-11-23)

M3a was built 2026-11-22 to 2026-11-23, on 2b7f461, from a build spec that took this design's D2 to D7, D9's W-FED and §6. The spec, its critique and the review rounds' reports were working files in a scratch directory, and are not kept. Nothing had been committed when this section was written. Nothing has run against Google, and the probe has never run. Deviation numbers here are the M3a runbook's. *(2026-11-23, M3a walked: the probe ran against Google on 2026-11-23, at bb51a6d, and M3a passes in a project in the operator's own organization ([the runbook's Results](../runbooks/adr-0024-m3a-probe.md#results)). Still not settled: the DNS endpoint with an impersonated token, and the run in a project with no organization, which stays deferred.)* *(2026-11-24, ADR 0023's M2 walked: W-FED settled the DNS endpoint with an impersonated token on 2026-11-24, in an organization project.)*

### What landed

- **`farsight/cli/internal/devicekey/`**, new, with its tests and two conformance vectors in `testdata/`: random role IDs and object IDs, D2's profile, the signers, the store (0600 files in 0700 directories), one opening function per role and purpose, and Google's text (the mapping, the condition, the principal, the trust store's YAML and the read-back's check).
- **`farsight/cli/internal/kube/federated.go`**, new, with `federated_test.go` and `federated_wire_test.go`: STS's mTLS exchange and `generateAccessToken`. `kube/export_test.go` gains test hooks, and `kube/doc.go` one sentence.
- **`farsight/cli/internal/kube/kubetest/federation.go`**, new, with `federation_test.go`: a loopback STS that requires and verifies a client certificate, and an IAM Credentials fake.
- **The probe,** `farsight/cli/internal/cli/walkm3a_test.go` (`//go:build walk`), which compiles and has never run, and its two untagged companions, `walkm3ablocks_test.go` and `walkm3achains_test.go`, whose tests run offline. *(2026-11-23, M3a walked: it ran 2026-11-23.)*
- **The runbooks:** `docs/runbooks/adr-0024-m3a-probe.md`, new, and W-FED, appended after line 733 of `docs/runbooks/adr-0023-m2-walk.md`. Neither has run. *(2026-11-23, M3a walked: M3a's runbook was walked 2026-11-23; W-FED has not run.)* *(2026-11-24, ADR 0023's M2 walked: W-FED ran 2026-11-24.)*
- **Wired into nothing.** No command calls the new code. Only tests and the probe import `devicekey`, and `farcast` does not link it (`go list -deps`). `vendor/` stays at 31 modules. `exec-allowlist.txt`, `errorKinds` and `hardenEnvironment` are unchanged, and no new file names an exec function. *(2026-12-01, M3b.6: from M3b.6 `farcast` links `devicekey`, through `cli/enrolverify.go`, which opens no key and calls none of devicekey's watched functions; no command calls it, and `farcast` still links no `kubetest` (§18, departure 9).)* *(2026-12-02, M3b.7: from M3b.7 commands call it: `cli/identity.go`, the role opener, opens the identity store and the reader's keys for a read on the certificate route, and the custody scan lists it beside `cli/enrolverify.go` (§19).)*

### The five open questions, each at its default

The operator has not answered them. The build took each default, which stays proposed until the operator answers. *(2026-11-23, M3a walked: G0 accepted deviation 9, Q1's default, for the walk on 2026-11-23, which ran under it. No answer to Q2 to Q5 is recorded; they stay at their defaults.)* *(2026-11-26, M3b.1: the operator answered Q3 with its default before M3b.1; Q2, Q4 and Q5 stay at theirs.)*
- **Q1, I6 accepted:** I6 gates as N6 does, so an acceptance at I6 fails M3a (deviation 9).
- **Q2, token info:** by POST only, with the token in the body. Any status but 200 reads "not answered by POST", and T2 then holds on `generateAccessToken`'s 200 alone.
- **Q3, the read-back's host:** T4's read-back at IAM's API host is the probe's own (deviation 1). Default: IAM's API host becomes the read-back's one further bearer host, for the reader's SA token only, by a dated note on D6 when M3b builds it. *(2026-11-26, M3b.1: answered with its default before M3b.1; D6's note comes with M3b.3 ([the M3b plan](adr-0024-m3b-plan.md)).)* *(2026-11-27, M3b.3: built, wired into no command, and D6's note made (§14).)*
- **Q4, the TLS floor:** 1.3 wherever a client certificate is carried, that is the exchange and the probe's I1 client; 1.2 for impersonation (deviation 10). If T1 meets a protocol-version alert, the walk stops and the operator decides.
- **Q5, the records:** in this build, made last, as dated notes and in-place rewrites only. They were made before `./check.sh` ran as a whole, where the default puts them after it passes; it then passed on the tree they describe, and no check reads a record.

### Departures from this design

By the number the M3a runbook's Deviations list gives each:
1. T4's read-back sends the reader's SA token to IAM's API host, from the probe; D6's bearer rule holds in `federated.go`.
2. I1, I6 and V5's exchange are probe-only paths, built with the product's body builders.
3. The firewall has six destinations, not four: STS's plain endpoint (V5, I6) and IAM's API host (T4) join.
4. P7 (c) deletes V1's providers while their bindings stand; P10 (b) removes the bindings after.
5. Each settle delta runs from a named mark taken after a paste, so it is a lower bound on Google's settle time.
6. P7's held tokens wait for a mark, read by a background probe, not for stdin.
7. W-FED runs a probe binary in M2's walk, under its own approval and firewall rules.
8. P7 (b) re-enables V1's writer provider, so that P7 (c) can hold a writer token.
9. I6 gates as N6 does (Q1), checked twice beside V5's exchange as its control.
10. The exchange's TLS floor is 1.3 (Q4); impersonation keeps 1.2.
11. Every gating negative, and every gating poll for a refusal, carries a positive control; only a decision is a refusal, and `INCONCLUSIVE` gates.
12. P7's information timings run to the held token's end, not to the 10-minute bound: up to about 2.5 hours more.
13. An anchor renewal is staged, and committed only after its verification exchange; `renew-discard` drops one Google did not take.
14. I4 runs twice: as designed, and nested inside V6's backdated anchor.
15. `blocks` runs twice, because `console-v1c.txt`'s principals name the project's number.
16. The steps that make a leaf record it in the probe's state, for `audit.sh`.
17. P9 reads the secure-by-default baseline's seven constraints, the legacy protocol-forwarding one, and the managed and non-managed twins of the IAM, key and contact constraints.
18. `audit.sh`'s key-path scrub also replaces any field name of 20 or more characters.
19. `wfed-gone` has no positive control, and polls the two exchanges only, in one loop.
20. P3 runs straight after P1's mark, before Data Access and P2.
21. The teardown leaves on an API Google will not disable without `--force`, and keeps its record for the operator.
22. `t1` also polls V1b and each role's first impersonation, in one round-robin from the setup mark.
23. `setup.sh` and `wfed-setup.sh` print the coordinates only when every grant and binding was added.

The code's own departures, which the runbook does not number:
- the anchor's subject key identifier is set explicitly, to the bytes Go adds by default, so no `GODEBUG` setting can change it (D2: "the subject key identifier Go adds");
- `kube.ExchangeRequest` carries M3a's knobs in product code: a separate subject chain, no certificate, and other scopes. M3b may narrow it;
- the exchange is HTTP/1.1, on a fresh transport per call, with no session resumed. That STS takes HTTP/1.1 is [inf]; *(2026-11-23, M3a walked: the runbook's Results do not state the HTTP version, so this stays [inf], though STS's mTLS endpoint accepted every exchange the walk expected to pass.)*
- kubetest's STS and IAM Credentials fakes came with M3a; D6 placed them in M3b's wiring;
- `devicekey` takes a directory, and reads the role ID from the anchor's CN. The `identity/` directory and the instance's record are M3b's wiring;
- object IDs have fixed lengths, 32 for pools and providers and 30 for accounts: one more trait of a FarCast project, for D11;
- Data Access is changed in the console, not by a block, which would rewrite the project's whole IAM policy.

### What the review rounds changed in D2, D6 and §6

- **A staged writer leaf needs consent.** `OpenStaged(Writer)` takes a consent, as D2's custody rule asks of the current writer leaf.
- **Secrets two pointers deep.** `kube.ClientIdentity`, `ExchangeRequest` and `ExchangeAnswer` hold their contents two pointers deep, as `devicekey.RoleID` and `Identity` do, so they format as fixed text even inside another struct's unexported field.
- **Erase and RemoveRole** refuse a symlink or a non-directory, but not a widened mode, so a widened store can still be removed.
- **FederationError's alert words.** It carries a TLS alert's words when they are in shape, and nothing else of the server's.
- **An alert while an answer is read** is no refusal. It reads as unreachable, with no status.
- **A 3xx with an unparsable Location** is the answer itself: the header is dropped, so no server text reaches the error.
- **An answer Go cannot parse** names nothing. kube keeps words only from a short list of Go's own network errors, and otherwise reads "no readable answer".
- **The probe's refusal rule.** Only a 400, 401 or 403, or a certificate alert that ends the exchange's handshake, is a refusal. Anything else, `handshake_failure` and `decrypt_error` included, is no decision and reads `INCONCLUSIVE`.
- **INCONCLUSIVE positives.** A gating positive whose last answer was no decision reads `INCONCLUSIVE`, and gates until it is rerun.
- **T2's token info.** When token info answers 200, it must list both scopes, or T2 fails.
- **The P1 to P3 order.** `t1` runs straight after the setup mark, in one round-robin with V1b and the first impersonations (deviations 20 and 22). Every positive's line says whether its delta can be read as a settle time.
- **Data Access sub-types.** Admin Read, Data Read and Data Write for STS and IAM Credentials, and Admin Read for the IAM API, which Google's audit-logging page for workload identity federation asks for. P0.7 records the baseline, and P10 (c) restores it. *(2026-11-23, M3a walked: the console's Audit Logs page has no IAM Credentials row, so the IAM API's row took Admin Read, Data Read and Data Write, and P8 still read IAM Credentials' Data Access entries (the runbook's deviation 26); P10 (c) turned all six off.)*
- **The teardown keeps what Google will not disable.** Each API is tried once without `--force`. What stays on stays in the record, and the operator decides.

### What stays open

- **The macOS ACL limit** (round 2's X2). `devicekey` and the probe check mode bits only, and an inherited ACL can let another account read a 0600 key. Reading an ACL needs libSystem's ACL API, against `devicekey`'s rule of no platform-only call. The limit is documented in the package and on `Store`, and both runbooks check for an ACL with `ls -led` (P0.2, WF.1). Where M3b places the store needs the same check, or a decision to enforce it. *(2026-11-26, M3b.1: answered with its default, the M3b plan's X2: the store under the 0700 config root, mode bits only, `ls -led` checked at the walk, and a darwin-only check added only if M3b.2's spike shows that a raw `getattrlist` reports an ACL.)* *(2026-11-26, M3b.2: it does, on the dev Mac (§13). A shipped check would cost a raw system call Apple does not support [inf] and FarCast's first `unsafe` import outside a test; X2's enforcement is decided before M3b.14.)*
- **The read-back's host** (Q3), at M3b. *(2026-11-26, M3b.1: answered with its default before M3b.1; built at M3b.3.)* *(2026-11-27, M3b.3: built that day, wired into no command (§14).)*
- **Q1, Q2, Q4 and Q5,** until the operator answers.
- **`handshake_failure` and `decrypt_error`.** A row they leave `INCONCLUSIVE` is the operator's call (P4).
- **`--yes` as writer consent** (ADR 0024 *Choices* 24). `devicekey` has no consent kind for it until that is answered. *(2026-11-26, M3b.1: answered with its default before M3b.1; M3b.1 built `ConsentYes` (§12), and M3b.8 wires it.)* *(2026-12-04, M3b.8: wired, in `writerConsent` (§20).)*
- Round 3 deferred nothing.

### How it was checked

- **The spec.** A critique of its first version found 1 blocker, 13 major and 22 minor findings. Each was checked against the repository, go1.27.4's source or a public page, then applied, applied in part or refuted.
- **Round 1:** three reviews (security, correctness, tests) reported 11 findings, 4 major and 7 minor, two of them the same defect. Each held when checked against the code and go1.27.4's source, and each was fixed.
- **Mutation testing,** after round 1, one record per area. Each mutation was applied to a copy only, and compiled in with `-overlay`:
  - `devicekey`: 55 rows, 74 mutants. 52 rows were killed at once, 2 after a test was strengthened, and 1 is equivalent;
  - `kube` and kubetest: 46 rows, 58 mutants. 44 were killed at once and 2 after a test was strengthened; none is equivalent;
  - the probe's companions: 36 rows, 37 mutants. 30 mutants (29 rows) were killed at once and 5 after a test was strengthened. 2 reached only the walk-tagged file; round 2 moved that code into a companion, whose new test kills both.
- **Round 2:** three reviews (an attacker's lens, the walk's operability, the runbooks) reported 26 findings, 7 major and 19 minor; two pairs named the same defect. Each held when checked. All were fixed but X2, fixed in part (above).
- **Round 3:** three reviews (the product code, a dry run of the walk, Google's pages) reported 19 findings, 4 major and 15 minor. Each held against the code, go1.27.4's source or Google's pages, and each was fixed.
- **The fixers' mutants.** Rounds 2 and 3 proved 11 and 15 more mutants by overlay, each failing its named test. Two of round 2's are the companions' two walk-only mutants, run again against the new test.
- **The network guard.** The test binaries of `devicekey`, `kube`, kubetest and the cli package, the mutants' included, ran under macOS's `sandbox-exec`, with a profile that refuses every outbound connection but loopback and local sockets, and refuses the system resolver's socket.
- **The last gates,** 2026-11-23: `gofmt -l` prints nothing; `go vet` passes untagged and with the integration, walk and realapi tags; `golangci-lint` with those tags reports 0 issues on the three trees; `go test -race` passes for `devicekey`, `kube` and kubetest, for the probe's 36 companion tests, and once for the whole cli package. `./check.sh` passes on this tree, on the dev Mac, 2026-11-23.
- **Google's pages** were read with WebFetch on 2026-11-22 and 2026-11-23, from Google's documentation site only. No cloud call was made. *(2026-11-23, M3a walked: the walk itself made cloud calls on 2026-11-23, recorded in its runbook.)*

### What is not verified

- **Every Google behaviour:** whether STS takes D2's profile and a leaf whose DN equals its issuer's; whether it binds the subject token to the handshake; path length; the 390-day rule's reach; HTTP/1.1 and TLS 1.3 at STS's mTLS endpoint; settle times and the revocation window; what the audit logs carry, and which sub-type `generateAccessToken` logs under; and whether enabling STS or IAM Credentials needs a billing link. *(2026-11-23, M3a walked: settled in an organization project, as the runbook's Results give them: D2's profile and that leaf accepted; the subject token bound to the handshake; path length not enforced [inf]; a 430-day leaf refused; TLS 1.3 at STS's mTLS endpoint; the settle times and the revocation window measured; the audit fields read; and, with billing disabled, enabling the APIs needed no billing link. Still unsettled: HTTP/1.1 at STS's mTLS endpoint, which stays [inf] because the Results do not state the version; and which sub-type `generateAccessToken` logs under, because IAM's row had all three on.)*
- **Every Cloud Shell line** beyond what a fetched page settles. The 17 generated scripts pass `sh -n`, and `setup.sh` ran against a fake `gcloud` only. No `gcloud` ran. *(2026-11-23, M3a walked: the blocks the walk used ran in Cloud Shell on 2026-11-23; `contingent.sh` and `bind-v1c.sh` were not needed, and W-FED's blocks have not run.)* *(2026-11-24, ADR 0023's M2 walked: W-FED's three blocks ran in Cloud Shell on 2026-11-24.)*
- **The walk itself,** and W-FED. The probe compiles and has never run. *(2026-11-23, M3a walked: the walk ran 2026-11-23, and M3a passes in an organization project. W-FED has not run, and the DNS endpoint with an impersonated token stays unverified.)* *(2026-11-24, ADR 0023's M2 walked: W-FED ran 2026-11-24 in M2's walk, and the DNS endpoint accepted the impersonated token. Its probe accepted only status 200 at first; a SelfSubjectReview's 201 needed the fix now in `walkm3a_test.go` (D6's note).)*

---

## 12. Amendments from M3b.1's build (2026-11-26)

M3b.1, the first of the nineteen steps of [the M3b plan](adr-0024-m3b-plan.md), was built 2026-11-26 on 4bbbb5f, after the operator answered, that day, the four questions the plan asks before M3b.1, each with its default: ADR 0024 *Choices* 9 and 24, and the plan's Q3 and X2. It changes `farsight/cli/internal/devicekey/` only. Nothing outside the package calls what it adds: it is tested offline and wired into no command, and nothing has run against Google for it. The reviews' and the mutants' reports were working files in a scratch directory, and are not kept. *(2026-12-01, M3b.6: `cli`'s `enrolverify.go` now calls `CheckNamedProvider`, wired into no command (§18).)* *(2026-12-04, M3b.8: cli's `writerConsent` now gives `ConsentYes` for `--yes` (§20).)*

### What landed

- **The enrolment purpose's opener.** `(*Store).OpenForEnrolment(r, rnd, now)` opens role r's current leaf as `OpenForRead` opens the reader's, renewing a due leaf under r's own anchor, with no consent. It serves D4's verification exchange and `install`'s one read of the project's number when an enrolment resumes in a later process (D2, D6).
- **`ConsentYes`, `Consent.Confirmed()` and `Consent.Kind()`.** `--yes` is a consent kind of its own (ADR 0024 *Choices* 24). `Given` counts it and `Confirmed` does not, so M5's broker can admit `--confirm` alone.
- **`RemoveRole(Reader)`** refuses with `ErrWriterRemains` while any of the writer's three directories is there, by `Lstat` alone, so this call never leaves a store with a writer and no reader (a concurrent `AddRole(Writer)` aside: below).
- **The certificates, read without a key.** `CurrentCertificates(r)` and `StagedCertificates(r)` return a `Certs`, which formats as fixed text, as `Identity` does, and gives the anchor's `NotAfter`. `AnchorWarnsAt` and `AnchorExpiredAt` hold `AnchorWarns`' and the openers' boundaries for a `NotAfter` read from the record. `Certificates` keeps its signature.
- **`ConditionTitle`,** a fourth kind of drawn ID: 30 characters of `[a-z][a-z0-9]*`, for the title of the writer's storage condition (D5, D7).
- **Google's text.** `CheckNamedProvider`, `ParseProviders`, `ParseProvider` and `RoleIDFromCondition`, each strict. `ParseProviders` and `ParseProvider` refuse an answer of more than `MaxProvidersList` bytes; `CheckNamedProvider` leaves the bound to the read that fetched its answer (M3b.3).

### Where it departs from the plan

1. **An enrolment window bounds `OpenForEnrolment`,** where the plan left it to the call-site review (its M3b.1 risk).
   - `Enrol` and `AddRole` write a 0600 `enrolling` marker into each new role's directory, inside the same atomic rename.
   - `EnrolmentVerified(r)`, which opens no file, removes it.
   - `OpenForEnrolment` refuses with `ErrNotEnrolling` when the marker is absent, before it reads anything, and with `ErrUnsafeMode` when the marker is not a plain private file.
   - A staged anchor renewal never holds one, so a committed renewal closes the window too, and `RemoveRole` and `Erase` remove the marker with the role's directory.

   So once an enrolment is verified, the writer's keys open only after a consent. The marker is local to the device, and adds nothing Google sees. The custody scan watches each site by its role, as `OpenForEnrolment(Reader)` or `OpenForEnrolment(Writer)`: a site whose first argument the scan cannot read as `devicekey.Reader` counts as the writer's.
2. **The read-back compares the whole name.** `CheckNamedProvider(answer, projectNumber, pool, provider, anchorDER, id)` builds `projects/<number>/locations/global/workloadIdentityPools/<pool>/providers/<provider>` and compares it whole, where the plan asked only that the name end in `/providers/<id>`. M3a's `CheckProvider` keeps its signature for the walk probe, and a new test refuses it in any shipped file.
3. **The parsers know the instance's pool.** `ParseProviders(listJSON, projectNumber, pool)` refuses an entry outside the instance's pool, where the plan's took the list alone. A new `ParseProvider(getJSON, projectNumber, pool, provider)` reads one provider, for `device rm`, and refuses an answer about any other.
4. **JSON is read strictly.** The read-back and both parsers refuse a key given twice, also when one is spelled with a JSON escape, and trailing data. A list's answer holding any top-level key but the providers and the page token is refused whole, so an error body is never read as an empty pool.
5. **`RoleID` only under D3's exact mapping and condition.** A provider with no mapping, or any other mapping of strings, lists with a zero `RoleID`; a mapping that is not an object of strings is refused, and the whole list with it. Providers are labelled by provider ID only, because a copied mapping and condition can make two providers name one role ID.
6. **An interrupted commit is named.** `StagedCertificates` gives `ErrRenewalInterrupted` at either point `CommitAnchor` resumes from, never "nothing staged".
7. **Size.** About 900 product lines and 2,300 test lines, against the plan's 250 and 450: the reviews' fixes above, and a test that classifies every exported function as watched by the custody scan or unwatched, with a reason.

### What later steps take from it

- **M3b.3:** the providers-list reader requires status 200, caps the pages it follows, and refuses a page token it was already given; `ParseProviders` leaves those to it. Its read of one provider caps the answer's size, which `CheckNamedProvider` leaves to it. *(2026-11-27, M3b.3: done: only a 200 is read, at most 1 MiB, a list makes at most 50 requests, and a page token already given is refused (§14).)*
- **M3b.6:** the read-back is `CheckNamedProvider`. Once a role's verification has passed and is recorded where a resumed command reads it, the caller calls `EnrolmentVerified(r)`. *(2026-12-01, M3b.6: done, wired into no command: the read-back is `CheckNamedProvider`, and `verifyEnrolment` does not call `EnrolmentVerified`; its caller does, once the verification is recorded where a resumed command reads it (§18).)*
- **M3b.12:** `anchor: ok|expiring|expired` comes from `AnchorWarnsAt` and `AnchorExpiredAt` on the record's `AnchorNotAfter`.
- **M3b.14:** a resumed verification opens through `OpenForEnrolment`; the pending state records "verified" before `EnrolmentVerified`, one more state for M3b.2's list; and a resume that meets `ErrNotEnrolling` has nothing left to verify.
- **M3b.15:** `ls` labels providers by ID only. `rm` takes another device's role ID from the `RoleID` of `ParseProvider` or `ParseProviders`, never from `RoleIDFromCondition` alone. Its `RemoveRole` runs under one per-instance lock, which M3b.16's `AddRole(Writer)` takes too.
- **M3b.16:** `device add --role writer` is `AddRole` under that lock, then the verification, then `EnrolmentVerified(Writer)`. `device renew`'s resume after `ErrRenewalInterrupted` is `CommitAnchor`, then `CurrentCertificates` for the record's `AnchorNotAfter`.
- **D11:** the condition title's fixed length and alphabet are one more trait of a FarCast project, as the object IDs' are.

### How it was checked

- **Three reviews,** read-only: custody, correctness against the plan and this design, and the tests' strength. They reported 22 findings, 4 of them major: 7 on custody, 7 on correctness and 8 on the tests, three pairs of them the same defect. A refute-first fixer checked each against the code, the plan and this design. Each held, two in part, and each was fixed.
- **Mutation testing.** 170 mutants, each a copy compiled in with `go test -overlay`, and one more on a scratch copy of the package on disk, for the test that reads source from disk. Against the tests the fix round left, 14 survived. The tests were strengthened, and 13 of the 14 were then killed, each by a failing test. In the final run 168 of the 170 failed a test, one failed to compile against a test file, as it had in the first, and one survived; the one on disk failed its test. The survivor, `refuseWhileWriter` going on after an `Lstat` fails, is equivalent: the error that causes it makes the removal fail too.
- **The network guard.** Every test binary the fix round and the mutation proof ran, the mutants' included, ran with `-race` under macOS's `sandbox-exec`, with M3a's profile, which refuses every outbound connection but loopback. `./check.sh`'s own run of the package is outside the guard.
- **The gates,** 2026-11-26: `gofmt -l` prints nothing; `go vet` and `golangci-lint` are clean for the package; its 65 tests pass under the guard; and `./check.sh` passes on the dev Mac.

### What is not verified

- **The list's shape** is [inf]: M3a read one provider with `get`, and never a list. The parsers refuse any other shape, so a different one fails closed, and M3b's walk reads the real one.
- **The name's project segment.** The three name checks take the project's number. If Google names a provider by the project's ID instead, they refuse it [inf], and M3b's walk settles it.
- **Concurrent removal.** A `RemoveRole(Reader)` racing an `AddRole(Writer)` in another process could still leave a writer alone. No lock guards that yet: config's only lock is the keyring's, and M3b.2 plans none. The M3b plan's notes have `device rm` (M3b.15) and `device add` (M3b.16) take one per-instance lock around those calls.

---

## 13. Amendments from M3b.2's build (2026-11-26)

M3b.2, the second of the nineteen steps of [the M3b plan](adr-0024-m3b-plan.md), was built 2026-11-26 on b0a0237. It changes `farsight/cli/internal/config/`. In `cli` it changes `loadInstallerKey`, which maps config's new refusal, the error classifier `classified`, which gives that refusal its kind, and a doc comment in `fatline.go`. Its tests are in `config`, `cli` and `storage`. Outside `config`, no product code but those two `cli` functions uses what it adds, and they use only the new `ErrNoServiceAccountKey`. It is tested offline, and nothing has run against Google for it. *(2026-12-01, M3b.6: `cli`'s `enrolverify.go` now calls `ServiceAccountEmail`, wired into no command (§18).)* *(2026-12-02, M3b.7: wired into commands: every command that loads a record refuses one that names no identity route or whose identity `CheckedIdentity` refuses; `install`, `reader init`, `reader record` and the rehearsal's layout write routes; and the role opener reads them, through the new `RouteOf`, with `ServiceAccountEmail` and `InstanceIdentityDir` (§19).)*

Two changes reach commands, both where the installer key is loaded: a blank key is refused (below), and a `credentials.yaml` that does not parse is refused in words that quote none of it (departure 5). The reviews', the mutants' and the spike's reports were working files in a scratch directory, and are not kept.

### What landed

- **The record.** `InstanceMetadata.Identity`, with `Identity`, `DeviceRole` and `KnownProvider` as the plan names them, and the five routes, recorded per role. *(2026-12-02, M3b.7: every record now names its routes: `install` writes the writer on `google_made_key` and the reader on `none`; `reader init` and `reader record` set the reader to `uploaded_key` through the new `SetRoute`, which keeps the role and the route alone; and the rehearsal's layout writes the reader on `uploaded_key` and the writer on `google_made_key`. The field set is unchanged (§19).)*
  - `CheckedIdentity(meta)` checks each value that is present against the alphabet it is later rendered in: the project's number, 1 to 20 digits; the pool's and each provider's ID, 32 characters; each service account's ID and the condition's title, 30; each ID `[a-z][a-z0-9]*`. It also checks what each route needs (D7). Its errors name the field and the shape, never the value.
  - `ServiceAccountEmail(id, project)` refuses an ID or a project out of shape.
- **The merge.** `mergeOntoNewer` merges `Identity` field by field, `Roles` per role and `Known` per provider, with the three-way rule `SystemImages` keeps. A time compares by its instant, and a list that names a key twice is refused, not merged.
- **The pending store.** `<config>/pending/<name>/` (0700), holding `pending.yaml` (0600) and `identity/` (0700), beside `instances/`, never in it.
  - `Pending`, as the plan names it, with its draw as `PendingDraw`. It has two kinds, `install` and `device_add`, and four states: `keys_made`, `setup_shown`, `coordinates_received` and `verified`, the one §12 asked for.
  - `CreatePending`, one exclusive `mkdir`; `SavePending` and `LoadPending`, atomic, strict and read through `readFile`; `ListPending`; `PendingExists`; `PendingOnly`, the abandon's precondition; and `RemovePending`.
  - Every function that takes a name checks it with `ValidateInstanceName` before it builds a path. That is config's own copy of `install`'s rule, and a `cli` test holds the two equal for every byte value and every length.
  - Where the store keeps something, it refuses a symbolic link, a directory other accounts can reach, and anything else that is not a directory or a regular file (`ErrUnsafePath`). An abandon still removes a widened directory rather than refusing it.
- **The paths.** `InstanceIdentityDir`, `PendingDir` and `PendingIdentityDir`.
- **The hand-off.** `AdoptPending(name, meta)` in D7's order: `CreateInstance`, then `SaveInstanceMetadata`, then the rename of `identity/` into the instance, then `RemovePending`.
  - `ResumeAdoption(name)` finishes one that stopped after its record; `AdoptPending` again finishes one that stopped before it.
  - A test seam can stop either function before each of its steps.
- **A blank key.** `LoadInstanceCredentials` refuses a key that is empty or white space, `ErrNoServiceAccountKey`.
  - `loadInstallerKey` maps it to the refusal it gave before, with the same text and kind, `credential_missing`. *(2026-12-02, M3b.7: the text is replaced. `loadInstallerKey` is reached only for a writer on `google_made_key`, and a blank key there is "instance %q's record names a Google-made key for its writer, and credentials.yaml holds none (a blank key, Application Default Credentials), which farcast does not use", still `credential_missing` (§19).)*
  - Three callers load the key without `loadInstallerKey`: `release`; the commands that open storage (`storage ls`, `cp`, `rm`, `usage` and `key rekey`, and the `secret` commands); and `toolchain`'s registry ensure. They now refuse such a record at that load, `load credentials for "<name>": …`, as `credential_missing` too: `classified` gives that kind to an error that names no kind of its own and holds `ErrNoServiceAccountKey` anywhere in its chain, as these three do. `storage deploy` opens the writer first and keeps `loadInstallerKey`'s refusal. *(2026-12-02, M3b.7: each now first refuses a record whose writer is not on `google_made_key`, before `credentials.yaml` is read; on that route the load and its refusal are unchanged (§19).)*
  - With an empty key, each of those three would otherwise have opened its provider as the machine's Application Default Credentials. So no farcast command now hands planck or datasphere a blank key. The adapters' own fallback to ADC stays until M3b.4.

### Where it departs from the plan

1. **The hand-off requires `verified`.** `AdoptPending` and `ResumeAdoption` refuse an entry that is not at `verified` while it holds an `identity/` or its record puts a role on the certificate route (`ErrPendingUnverified`).
   - Without it, an entry at `keys_made` could be handed off. The instance's writer would then open through `OpenForEnrolment` with no consent, because devicekey's enrolment markers move with the keys (§12, departure 1).
   - config cannot see those markers, so the state is the only evidence of verification it has, and closing the markers stays the caller's.
   - M3b.14 keeps the order: `SavePending` at `verified`, then `EnrolmentVerified` for each role, then `AdoptPending`. A resume that finds `verified` calls `EnrolmentVerified` again first, which is no error on a closed window.
2. **A device add's record is `running`.** `AdoptPending` requires `provisioning` of an install's entry and `running` of a device add's, whose instance is there already (M3b.16). The plan named `provisioning` alone.
3. **Stops inside a step, and an abandon after step 1.** The plan tested stops between steps. Three more cases are now handled:
   - a stop inside step 2's write, which leaves the record's temporary files in the instance's directory: `AdoptPending` again takes a directory holding nothing else as step 1 done, removes them and goes on;
   - a stop inside step 4's removal, which unlinks `pending.yaml` before the entry's directory: `ResumeAdoption` removes an entry with no `pending.yaml` and no `identity/` beside a record of this instance that `CheckedIdentity` passes;
   - a stop after step 1, then an abandon: `RemovePending` removes the instance's directory too when it holds no record and nothing but those temporary files, so the name can be installed again.
4. **No roles is no identity.** `CheckedIdentity` refuses an identity that names no role as `ErrNoIdentity`. A role a machine cannot act as is named with the route `none`. *(2026-12-02, M3b.7: `install` records its reader as `none`, and the role opener reads a role left out as `none` too: the reader on none is told to run `reader init`, and the writer on none is "instance %q's record names no writer on this machine" (§19).)*
5. **No caller quotes a credentials file that does not parse.** The YAML library's error quotes the lines around the fault, which can hold the installer's private key. `release`, the commands that open storage and `toolchain`'s registry ensure printed it. `LoadInstanceCredentials`' error is now the path and `ParseFault`'s fault and position alone, and it still unwraps to the library's error. The leak predates M3b.2.
6. **Where the draws are checked.** The test that every drawn ID passes config's shapes is in `identity_test.go`, not `config_test.go`.
7. **Size.** About 1,550 product lines and 3,200 test lines, against the plan's 450 and 700: the departures above, and the documentation of each function's refusals.

### The X2 spike

X2 asks whether a raw `getattrlist(ATTR_CMN_EXTENDED_SECURITY)`, with no cgo, reports an inherited ACL (§11). It ran 2026-11-26 as scratch code, twice and independently: once as a standalone program over the standard library's `syscall`, built with `CGO_ENABLED=0`, and once as a test built in with `-overlay` and `-race` over `x/sys/unix`. Neither is shipped.

**Answer: yes, on the dev Mac** (macOS 27.2.1, arm64, go1.27.4). Each case agreed with `ls -le`:
- a file or a directory with no ACL returns no extended security;
- an explicit entry on a file, and an inheritable one on a directory, each return a `kauth_filesec` with one entry;
- so does each object made in that directory, which inherits the entry: a file, a subdirectory, and a key written through a temporary file and a rename, as devicekey writes keys;
- a symbolic link read with `FSOPT_NOFOLLOW` returns its own, which is none.

The filesec came back in the host's byte order.

**What it costs,** for X2's enforcement decision, due before M3b.14:
- Go's `syscall.Syscall6` on darwin/arm64 is a raw trap, not a call into libSystem, and `x/sys/unix` reaches the same trap. Apple supports neither the trap nor the filesec's layout as an interface [inf].
- A shipped check would be the first FarCast Go file outside a test to import `unsafe`.
- amd64 Macs and a sandboxed app (M5) were not tried.
- It needs no new dependency and no cgo.

### What later steps take from it

- **M3b.7:** `loadInstallerKey`'s blank-key text still tells the operator to release the instance, and since M3b.2 `release` refuses such an instance when it loads the key. So the advice leads to a refusal until M3b.7's message replaces it (the plan's §4). No instance with a blank key exists. *(2026-12-02, M3b.7: done. The text names no command: "instance %q's record names a Google-made key for its writer, and credentials.yaml holds none (a blank key, Application Default Credentials), which farcast does not use". It is reached only for a writer on `google_made_key`, and claims nothing of what was sent, since it is reached after a plan's reads (§19).)*
- **M3b.14:**
  - the order in departure 1;
  - whether fallback 3's check records `verified`: the hand-off does not require it where there are no keys and no certificate route;
  - X2's enforcement, from the spike above;
  - `install --abandon` is `PendingOnly`, then the keys' erasure, then `RemovePending`;
  - concurrency in the store. M3b.2 adds no lock, and no step of the plan names one for the store: M3b.15's per-instance lock is for devicekey's `RemoveRole`, which M3b.16's `AddRole(Writer)` takes too. Once M3b.14 wires `install`, its resume and `--abandon`, two processes can race in the store. For example, an abandon could remove the new, empty instance directory of another `install` of the same name. Each check of a path and its use are inside the 0700 config root, so only the same account can race them.
- **M3b.16:** a device add's hand-off records `running`, with the endpoint read through `planck.Open` as the reader. Like an install's, it needs the entry at `verified`, then `EnrolmentVerified`, first (departure 1).

### How it was checked

- **Three reviews,** read-only: security and custody, correctness against the plan and this design, and the tests' strength. They reported 18 findings, 2 of them major: 4 on security, 8 on correctness and 6 on the tests, five pairs of them the same defect. A refute-first fixer checked each against the code, the plan and this design, and each held. Of the 13 defects they name:
  - 11 were fixed in code and tests;
  - the X2 spike, which two findings asked for, was run (above);
  - the blank-key text, two more, M3b.2 keeps by design (M3b.7, above). *(2026-12-02, M3b.7: replaced at M3b.7, as above (§19).)*
- **The records' review.** Two read-only reviews of these records were made, one for accuracy and one for the record rules. The second found that the three callers' refusals of a blank key printed the kind `internal`. That is fixed in `classified`, with a test that fails without the fix: `release`'s and `ensureRegistry`'s kind, and the JSON error of `storage ls` and `secret ls` run through the CLI's router.
- **Mutation testing.** 301 mutants, each a copy compiled in with `go test -overlay`. 22 survived their first run. The tests were strengthened, and 16 of those 22 were then killed. In the final run 295 failed a test, and the 6 that still survive are equivalent:
  - a sort of a list `os.ReadDir` had already sorted;
  - two checks of a name that the next call checks first;
  - a comparison of a key the caller had already matched;
  - a path recomputed to the same string;
  - `RemoveAll` in place of `Remove`, of a directory already emptied.
- **The network guard.** Every test binary run in the build, the reviews, the fix round, the mutation proof and the final runs ran with `-race` under macOS's `sandbox-exec`, with M3a's profile, which refuses every outbound connection but loopback and local sockets, and refuses the system resolver's socket. That includes the mutants' and the X2 spike's test. The exceptions are listings of a binary's tests, which run none (the build's and the mutation proof's among them), and `./check.sh`'s own run.
- **The gates,** 2026-11-26:
  - `gofmt -l` prints nothing;
  - `go vet`, with and without the `walk`, `integration` and `realapi` tags, is clean for `config`, `cli` and `storage`, and so is `golangci-lint` with those tags, as `./check.sh` runs it;
  - under the guard, `config`'s 74 tests, `storage`'s 18 and `devicekey`'s 65 pass, and `cli`'s 979, with its two `TestHandOverModel*` skipped, as they are without `FARCAST_MODEL=1`;
  - `./check.sh` passes on the dev Mac;
  - the vendored modules stay 31, and the exec allowlist gains no entry.

### What is not verified

- **The field set** is fixed before its consumers exist, the plan's M3b.2 risk. M3b.7 is its first reader and M3b.14 its first writer, and either may amend it. *(2026-12-02, M3b.7: M3b.7 is its first reader, and writes its routes, adding `RouteOf` and `SetRoute` and no field: `install`, `reader init`, `reader record` and the rehearsal's layout write the fallback routes. Certificate-route records are made only by test fixtures until M3b.14 (§19).)*
- **The X2 check** held on one OS build, on arm64, as above.
- **Concurrency** in the store: no step yet names a lock for it, as above.

---

## 14. Amendments from M3b.3's build (2026-11-27)

M3b.3, the third of the nineteen steps of [the M3b plan](adr-0024-m3b-plan.md), was built 2026-11-27 on 46f8f23. It changes `farsight/cli/internal/kube/` and `farsight/cli/internal/kube/kubetest/`. In `cli` it changes only tests: the walk-tagged probe `walkm3a_test.go`, whose `Impersonate` calls take `kube.ScopesCluster`, whose I1 body is `ImpersonationBody(kube.ScopesCluster)`, and whose `stepI5` comment is brought up to date; a comment in `walkm3achains_test.go`; and the new `m3b3kube_test.go`. No `cli` product file calls anything it adds, so it is wired into no command. It is tested offline against kubetest's fakes, and nothing has run against Google for it. *(2026-12-01, M3b.6: `cli`'s `enrolverify.go` now calls `NewFederatedCredential`, `TokenSourceFor` with `ScopesCluster` and `NewIAMReader`, and `kinds.go` maps `ErrIAMRefused`, all wired into no command (§18).)* *(2026-12-02, M3b.7: `cli`'s `identity.go` now calls `NewFederatedCredential`, whose credential the cluster client mints through, for the reader on the certificate route in every read command and every plan that reads the cluster. Only test fixtures record such a reader until M3b.14 (§19).)* *(2026-12-04, M3b.8: and for the writer on the certificate route, in `certificateWriterCredential`, only after the command's consent (§20).)*

Two changes reach commands. Both fix code that predates M3b.3, in the cluster client's 2LO mint, which every cluster call uses today: an error from the token endpoint no longer quotes the words Go wrote from an answer it could not parse, and a redirect whose `Location` does not parse is a refusal named by its status (departure 7). The reviews', the mutants' and the fixer's reports were working files in a scratch directory, and are not kept.

### What landed

- **The federated credential.** `NewFederatedCredential(fed, audience, id, email, role)`, in `credential.go`. The federated part is held two pointers deep in an unexported field of `Credential`, so every copy shares it. Formatting is unchanged but for an address, and `encoding/json` shows only the exported fields. `Credential.Federated()`, and `Credential.Role()`, which is empty for a key.
  - Before anything is sent it refuses, in this order, each as `ErrCredentialInvalid` naming the part and never its value: a nil Federation; an audience Exchange's guard refuses; a `ClientIdentity` that is zero, whose chain does not parse or whose signer is not the leaf's; an email not in `GenerateAccessTokenPath`'s shape; and a role other than reader or writer.
  - It sets `Email` and none of the key's other fields.
- **One federated token per credential** (D5.1), which every copy of it and every consumer of it shares. The exchange cache lives in the shared part. It is one per role per process once M3b.7's opener builds one credential per role: a second credential for the same role exchanges on its own. *(2026-12-02, M3b.7: built: `openRole` builds the certificate route's reader credential once per identity store and role per process, and hands that one to every consumer (§19).)*
  - It holds its lock across the exchange, so consumers asking at once exchange once.
  - A token is reused until it is within 225 s of its expiry on the wall clock, the margin a service account's token has.
  - A failed exchange caches nothing.
  - The product exchange passes no subject chain and no scopes (`productExchange`).
- **The federated mint** (D5). The credential's federated token from its cache, then `Impersonate` for the role's service account with the consumer's scopes.
  - An IAM Credentials 401 drops that federated token, if it is still the cached one, exchanges once more and impersonates once more. A second failure is the error. Every other failure is returned as it is.
  - A cluster 401 goes through the unchanged `tokenCache`: it impersonates again with the cached federated token, and does not exchange again.
- **`newClient`.** For a federated credential the mint is the credential's, with `ScopesCluster`, and no token client is built. The 2LO route is unchanged.
- **`pair()`.** A federated credential pairs by its Federation's mode, never by its email's domain: its email is a real service account's in both modes, because `GenerateAccessTokenPath` takes no other. In this order:
  - the Federation's mode must be the endpoint's: a loopback federation only with a loopback endpoint, a Google one only with a Google one;
  - `Config.Identity` must equal the credential's role;
  - the private key, its ID, the token URI and the universe domain must be empty;
  - `Email` must be the account the credential impersonates (departure 4).

  The 2LO table and its tests are untouched.
- **`federated.go`.**
  - `checkAudience` takes the project-number form only, and `TestAudienceShapes` is inverted. The walk-tagged probe's I5, an audience naming the project's ID, is now refused by Exchange's own guard before anything is sent, and `TestWalkM3aAudienceForProjectID` still passes.
  - `Federation` gains a mode, Google or loopback, and a third host, IAM's API (`IAMHost`, `iam.googleapis.com`, in `iamread.go`). `NewFederation()` is Google's three hosts with the system roots.
  - `NewLoopbackFederation(stsAddr, iamCredentialsAddr, iamAPIAddr, roots)` is exported product code, so that the rehearsal can build one. It replaces the test-only `NewFederationForTest`, which is gone.
    - Each address must be exactly the IPv4 or the IPv6 loopback literal with a port from 1 to 65535, written canonically, as a `net.JoinHostPort` round trip gives it: no other loopback address, no name, no `localhost`, no zone, no leading zero.
    - Nil roots are refused.
    - It calls `UnsafeEnvironment` first, and every other refusal wraps `ErrEndpointRefused`.
    - Each host's dialer reaches its own address alone.
  - `ImpersonationBody(s)` and `Impersonate(ctx, federated, serviceAccount, s)` take a `Scopes`. The body is byte-exact for each scope set and nil outside the closed list, and `Impersonate` refuses an unknown set before it sends.
  - `identityTransport` reads one of three bearer sources, each from its own context key: none, for the exchange; the federated token, for IAM Credentials; and the service account's token, for IAM's API. Each is sent only over https to its own host.
  - New steps, `StepProviderGet` and `StepProviderList`. IAM's API errors are `FederationError`s with those steps.
- **Per-consumer scopes, a closed list** (the plan's N9): `type Scopes uint8`, in `tokensource.go`.
  - `ScopesCluster` is `TokenScopes`, `cloud-platform` then `userinfo.email`, exactly D5.2's.
  - `ScopesStorage` is `devstorage.full_control` alone (`ScopeDevstorageFullControl`).
  - `ScopesRegistry` is `cloud-platform` alone.
  - One unexported set, the IAM reader's, is `TokenScopes` too, the pair M3a's T4 read the providers with on 2026-11-23. `TokenSourceFor` refuses it, and only `NewIAMReader` uses it (departure 2).
- **`RoleTokens` and `TokenSourceFor(cred, s)`**, in `tokensource.go`.
  - `Token(ctx) (string, time.Time, error)`, the signature planck's and datasphere's neutral interfaces will take, and `Invalidate(token)`, with `Role()`, `Federated()` and `Scopes()`.
  - It is goroutine-safe: `Token` holds its lock across the mint, so concurrent callers mint once. It never returns an empty value or a zero expiry, each `ErrUnreadable` with nothing held, and it returns the expiry with no monotonic reading. `Invalidate` drops only this consumer's token, only if it is still the one named, and never the credential's federated token.
  - The federated route: one impersonation per consumer over the credential's shared federated token.
  - The key route, for `reader.key` and `credentials.yaml`'s key: the vendored 2LO provider with the consumer's scopes, the token URL fixed to `GoogleTokenURL`, a logger that discards, and a token client with no proxy, the system roots, TLS 1.2 at least, no redirects, 30 s, `User-Agent` farcast and no `Authorization`.
    - Before it sends it refuses a scope set outside the three, an email not in `GenerateAccessTokenPath`'s shape (departure 5), a key the signer cannot use, a token URI other than empty or `GoogleTokenURL`, and a universe other than empty or googleapis.com. A key's token URI is never dialled.
    - The token it holds keeps only its value, type and expiry. The vendored token's metadata, the whole answer, is dropped.
  - It formats as "role tokens (not printed)" under every verb, slog and `encoding/json`, its contents two pointers deep.
- **The reader's IAM read,** Q3's default (D6's note): `IAMReader`, in `iamread.go`, with `NewIAMReader(cred)`, `GetProvider(ctx, projectNumber, pool, provider)` and `ListProviders(ctx, projectNumber, pool)`.
  - It takes the reader's federated credential alone. A service-account key and the writer's federated credential are refused before anything is sent (`ErrEndpointRefused`), so only the reader's service-account token ever goes to IAM's API host. It impersonates the reader's account for itself, with the IAM reader's scope set, sharing the credential's one federated token (departure 1).
  - Its client: IAM's API host alone, no proxy, that host's roots (the system's in Google mode), TLS 1.2 at least, no client certificate of any kind, no redirects, a 64 KiB header cap, 30 s a call, `User-Agent` farcast, and `Accept` JSON.
  - Its paths are built only from shape-checked parts: the project number, 1 to 20 digits; the pool and the provider, `^[a-z0-9-]{4,32}$`, not starting `gcp-`. The get has no query. The list's query is `pageSize=10&showDeleted=true`, then `&pageToken=` and the token, query-escaped.
  - Only a 200 is read, and at most 1 MiB of it: it reads to 1 MiB and one byte, and refuses an answer beyond, never cutting it. A 401 drops the token, impersonates once more, with no exchange, and reads once more. Every other status, and a second 401, is a refusal carrying the status and Google's `error.status` alone, never the body, wrapping the new `ErrIAMRefused` (departure 3).
  - Each list page must be one JSON object with no key given twice, an escaped spelling of a key included, and no trailing data. Its `nextPageToken` is absent, null or empty on the last page, and otherwise 1 to 4096 characters of `[A-Za-z0-9+/=_.~-]`, devicekey's shape. A token already given is refused, and so is a list whose 50th page still names a token, so a list makes at most 50 requests.
  - It returns bytes: `kube` does not import `devicekey`. `cli` will parse them with M3b.1's `CheckNamedProvider`, `ParseProvider` and `ParseProviders`.
  - It formats as "IAM reader (not printed)".
- **No init-time state,** and no environment read but GODEBUG's http2debug, through `UnsafeEnvironment`, and no file or argument read, in the new files: the existing scans now cover `tokensource.go` and `iamread.go`.
- **From package `cli`.** `TestM3b3FederatedReaderChain`, in `m3b3kube_test.go`, runs over kubetest's fakes alone what M3b.7 is to wire as a read command's reader. A device enrolled by `devicekey` opens its reader, and its leaf and signer become kube's client identity. Its cluster client reads as the reader's account, and its IAM reader's answers pass devicekey's parsers. The chain exchanges the reader's leaf once, and never the writer's. *(2026-12-02, M3b.7: wired: its cluster half, opened through `openRole`, is the reader of every read command and every plan that reads the cluster, on the certificate route; the IAM reader is not wired (§19).)*
- **kubetest,** which farcast never links (`./check.sh` step 1b refuses it).
  - Its providers keep their anchor PEM, the mapping `{"google.subject":"assertion.issuer.dn.cn"}`, D3's condition text, a state, `ACTIVE` or `DELETED`, `disabled` and `expireTime`. `AddProvider` keeps its signature, and now panics on a role ID that is not 32 lowercase hex characters.
  - The STS fake refuses a `DELETED` or disabled provider with `invalid_target`, verifies against the stored anchors, and evaluates the stored condition, of which only D3's exact form holds.
  - New controls: `RemoveProvider` (to `DELETED`, with `expireTime` 30 days on), `DisableProvider`, `Unbind`, `GrantPoolViewer` and `RevokeFederatedTokens`.
  - The IAM Credentials fake takes the closed scope lists, and keeps a registry of the service-account tokens it issued, never their values in any record (`ServiceAccountTokens()`). `WithServiceAccountTokenLifetime` sets their lifetime, so that an expired token can be tested.
  - An IAM API listener, `iamapi.go`, at `IAMAPIAddr()`, recorded as the server `iamapi`. It serves the get and the list of providers, in ID order, `pageSize` 50 by default and at most 100, `DELETED` providers only under `showDeleted=true`, in the JSON devicekey's parsers read.
    - Its bearer checks, in order: none, 401; not a live service-account token, 401; scopes without `cloud-platform`, 403; the account not granted the pool viewer, 403.
    - The path (404) and the method (405) are checked before the bearer, and it answers 400 to some inputs Google is not known to refuse [inf].
    - Its page token holds `+`, `/` and `=` on purpose. `WithIAMAPIAnswer(code, body)` overrides every answer.
  - The cluster fake takes `WithFederation(f)` and `WithFederatedIdentity(id, email)`. It authenticates the IAM Credentials fake's service-account tokens, only those with exactly the cluster scope list, as the account's email or the label given. Its own 2LO `/token` check stays. A storage- or registry-scoped token gets 401.
  - `StartFederation`, a start that takes no `testing.T`, for the rehearsal. `NewFederation(t, …)` wraps it.
  - kubetest does not import `devicekey`, and uses no selector name the custody scan watches.

### Where it departs from the plan

1. **The IAM reader takes the credential, not a `RoleTokens`.** The plan says `IAMReader` "accepts only a federated reader's `RoleTokens`". It is built as `NewIAMReader(cred)`, which refuses a key and the writer and builds its own token source with the IAM reader's scope set. So no caller can hand it another identity's tokens, or another consumer's.
2. **A fourth scope set, unexported:** the IAM reader's, `TokenScopes`, the pair M3a's T4 read the providers with on 2026-11-23. N9 named three.
3. **A new sentinel, `ErrIAMRefused`** ("kube: IAM refused a read"), for IAM's refusals, apart from `ErrTokenRefused`: the token was minted, and IAM declined the read. No `cli` kind maps it until M3b.6 wires the reader's provider reads. *(2026-12-01, M3b.6: `clusterKind` maps it before any command reads a provider, row by row and with no new kind: a refusal carrying 401 is `unauthorized`, one carrying 403 `forbidden`, and any other status or none `cluster_rejected`; it comes after `kube.ErrUnreachable`, so an IAM read with no answer stays `cluster_unreachable`. No command meets it yet: `verifyEnrolment`'s read-back, which retries it until the settle bound, is wired into none (§18, departure 5).)*
4. **Pairing also checks the email.** `Email` is exported, so a copy whose `Email` was edited is refused. Otherwise messages would name one domain while the token was another account's.
5. **`TokenSourceFor`'s key route takes only `GenerateAccessTokenPath`'s email shape:** an account ID of 6 to 30 characters at the project ID's `iam.gserviceaccount.com` domain. A key of the Compute default account, of an App Engine account or of a domain-scoped project is refused. farcast's installer and reader accounts fit. M3b.9 confirms it.
6. **The source scans,** in `scan_test.go`.
   - `TestOnlyTheRehearsalCallsNewLoopbackFederation`: only `_test` files and `farsight/cli/internal/rehearsal/` call it.
   - `TestProductExchangesCarryNoKnobs`: every shipped `NewExchangeRequest` site passes the identifier `nil` as its subject and its scopes. After the security review it also flags a function value, an alias, and any declaration of an identifier named `nil`.
   - A planted module checks the scans' walk itself (`TestSourceScansWalkTheModule`).
7. **Two fixes of code that predates M3b.3,** from the security review. Both are in the cluster client's 2LO mint, which every cluster call uses today, and in `TokenSourceFor`'s key route, which shares it.
   - `tokenError` no longer quotes Go's text for an answer it could not parse. Before, an unreachable token endpoint's error carried Go's own error words whole. For an answer net/http cannot parse, a malformed status or header line or a `Location` that does not parse, Go writes those words from the server's bytes, which may echo the request and so the signed assertion. Now the words are only Go's own network words (a dial error, a certificate error, a timeout, EOF), a server's TLS alert in the alert shape, or else "no readable answer", with no cause. One more change is visible: a client timeout now reads "context deadline exceeded", without Go's "(Client.Timeout exceeded …)" suffix.
   - `tokenTransport` drops a redirect's `Location` that does not parse, so a 3xx from the token endpoint is a refusal named by its status, not an error quoting the header. Its `cli` kind is now `credential_refused`, where it was `cluster_unreachable`.

   The leak was in the cluster client's `twoLegged`, and `TokenSourceFor` would have carried it to every consumer.
8. **kubetest's additions beyond the plan:** `WithFederatedIdentity`, `RevokeFederatedTokens`, `WithIAMAPIAnswer`, `WithServiceAccountTokenLifetime`, `ServiceAccountTokens()`, `AddProvider`'s role-ID panic, and the IAM API fake's 404 and 405 before the bearer and its 400s [inf]. The plan's "exported non-testing `Start`" is `StartFederation`.
9. **Test names.** Where package `kube` holds the plan's exact name, the wire half in package `kube_test` carries a suffix: `TestIAMReaderRefusesAWriterAtTheFake`, `TestListProvidersPagesAndDeletedOnTheWire` and `TestPerConsumerScopesAtTheCluster`. So `-run` with the plan's name runs both halves.
10. **Size.** About 1,970 product lines, 1,170 in `kube` and 800 in `kubetest`, and 4,800 test lines, against the plan's 800 and 1,500.

### What later steps take from it

- **M3b.4:** `RoleTokens` is the neutral token source. The vendored httptransport wraps a token provider in a cache that refreshes in the background, treats a zero expiry as fresh forever, and has no invalidate. `RoleTokens` never returns a zero expiry and is goroutine-safe. M3b.4 needs a small adapter from `Token(ctx) (string, time.Time, error)` to the vendored `auth.TokenProvider`. *(2026-11-30, M3b.4: built, as `tokenProvider` in gke and in gcs, which also refuses an empty value (§16).)*
- **M3b.6:** it maps `ErrIAMRefused` to a `cli` kind when it wires the reader's provider reads. kubetest has no way to store a provider in any shape but D3's: `AddProvider` takes no second anchor, no intermediates, no display name and no other condition, which M3b.6's mutated setups need. *(2026-12-01, M3b.6: done. `ErrIAMRefused` is mapped row by row (§18, departure 5), and kubetest's `SetProvider` stores a `ProviderSpec` of any shape: one to three anchors, intermediates, a mapping, a condition with the role ID it holds for at STS (`HoldsFor`), a display name and a description. `AddProvider` is unchanged (§18, departure 10).)*
- **M3b.7:** it wires the federated reader for cluster reads. The walk probe's I5 is now refused locally. Its opener must build one credential per role and hand that one to every consumer, because a second credential for the same role exchanges on its own; only then is the federated token one per role per process (D5.1). *(2026-12-02, M3b.7: done: `openRole` wires the federated reader for cluster reads and plans' reads, and builds one credential per role per identity store per process, cached under one lock, refusals not cached (§19).)*
- **M3b.9:** it confirms the key route's email shape (departure 5).
- **M3b.12:** `StartFederation` has no address option and no recording-off mode, and its leaf names the IPv4 loopback address alone. A restarted rehearsal and a long-lived log will need both.
- **Open, outside this step's plan:** the cluster API path's `unreachable` (`kube/transport.go`, its classifier for an API request that fails) still keeps Go's error words whole. It has the flaw fix 1 removed from the mint: an API server's answer that Go cannot parse would be quoted in the server's own bytes, and the API request carries the bearer. It predates M3b.3, and the plan scopes R10 to the mint and the IAM client. It needs a separate fix, or M3b.18. *(2026-11-27, after M3b.3: fixed the same day, by a separate fix (§15).)*

### How it was checked

- **Two implementers,** one for `kube`, then one for `kubetest` and the tests that need it.
- **Three reviews,** read-only: security and the wire, correctness against the plan and this design, and the tests' strength. They reported 12 findings, 1 of them major:
  - security, 2, both minor: the key mint's errors quoting the server's bytes, and the knobs scan missing a function value;
  - correctness, 4: two stale doc comments, minor, and two nits;
  - the tests, 6. The major one: nothing pinned the key route's discarding logger, and a test showed that without it a debug environment variable makes the library log the minted token and the assertion. Three minor: the scans' walk and the rehearsal's exemption had no planted-tree check, the fakes' expiry rule could not be tested, and R3 was not shown for the key route's token client. And two nits.

  A refute-first fixer checked each against the code, the plan and this design. All 12 held, and all 12 were fixed in code and tests. The tests' review ran 76 mutants and killed 70; its 6 survivors became five of its findings. The fixer ran 13, and all were killed.
- **Mutation testing.** 310 mutants, one rule each, each a copy compiled in with `go test -overlay`. The scans that read source from disk were also run against a shadow copy of the module holding the mutated file. 37 survived their first run. Tests were added or strengthened, in test files only, and 30 of the 37 were then killed; one more, whose first spelling could not differ from the code, was respelled and killed. In the final run 304 failed a test, and the 6 that still survive are equivalent:
  - dropping a step check that `Impersonate` alone can satisfy, since it only ever fails at that step;
  - `newClient` ignoring a mint it is given for a federated credential, which only tests pass;
  - dropping a page's opening-brace check, since the closing-brace and end checks still refuse any non-object;
  - the IAM API client taking another host's roots, since both constructors give the three hosts one roots value;
  - kubetest's revoked 2LO token falling through to the federation's registry, since the two token formats are disjoint;
  - dropping the exchange cache's empty-token check, since the exchange's answer already refuses an empty token.
- **The network guard.** Every test binary run in the build, the reviews, the fix round, the mutation proof and the final runs ran with `-race` under macOS's `sandbox-exec`, with M3a's profile, which refuses every outbound connection but loopback and local sockets, and refuses the system resolver's socket. The exception is `./check.sh`'s own run.
- **The gates,** 2026-11-27:
  - `gofmt -l` prints nothing for `kube`, `cli` and `rehearsal`;
  - `go build ./...` passes; `go vet`, with and without the `integration`, `walk` and `realapi` tags, is clean, so the walk-tagged probe compiles; and `golangci-lint` with those tags reports no issue, as `./check.sh` runs it;
  - under the guard, `kube`'s 155 tests, `kubetest`'s 57, `devicekey`'s 65, `rehearsal`'s 31 and `execgate`'s 7 pass, none skipped in `kube` and `kubetest`, and so do `cli`'s 982, with its two `TestHandOverModel*` skipped, as they are without `FARCAST_MODEL=1`;
  - `./check.sh` passes on the dev Mac. Its first run stopped at step 7d, which found no eligible iPhone simulator although iOS 26 ones were installed and Xcode listed them as eligible straight after; every step before it had passed. A second run passed every step. Two doc comments in `kube` (`credential.go`'s and `doc.go`'s, on one federated token per credential) were corrected after it, and `gofmt`, `go vet`, `golangci-lint` and `kube`'s tests under the guard pass on them; *(2026-11-28: the same fault as §15's first run, fixed in `check.sh` that day; §15's note on it says how, and what was not shown.)*
  - the vendored modules stay 31; `vendor/`, `go.mod`, `go.sum` and `exec-allowlist.txt` are unchanged; and there is no cgo.

### What is not verified

- **Google's answers.** Nothing ran against Google for M3b.3. The fakes' rules are FarCast's model of Google's:
  - Google's code at STS for a deleted or disabled provider is [unverified]; the fake answers `invalid_target`;
  - GKE's answer to a storage- or registry-scoped token is [unverified]; the fake answers 401;
  - the IAM API's answers to malformed requests are [inf]; the fake is stricter.
- **The key route** of `TokenSourceFor` has run only against a loopback token endpoint.
- **The adapters.** That planck's and datasphere's libraries take a `RoleTokens` through an adapter is M3b.4's to show. *(2026-11-30, M3b.4: shown over loopback, through the cluster client's gRPC and the registry's and storage's HTTP transports, a background refresh included; nothing ran against Google (§16).)*

## 15. After M3b.3: the cluster API's errors (2026-11-27)

This fixes the path §14 left open (its *What later steps take from it*, the last bullet): the M3b plan's R10 on the cluster API path. It is a fix of `kube/transport.go` and `kube/token.go`, made after M3b.3's commit and outside M3b's plan. Unlike M3b.3's identity path, it acts on every command's cluster calls. The reviews', the probes', the mutants' and the fixer's reports were working files in a scratch directory, and are not kept.

### What landed

- **`unreachable` keeps only Go's own words.** An API request that fails to send, or whose answer cannot be read, is `ErrUnreachable` with `ownWords`' words. These are `transportFailure`'s: a network operation's error other than a server's alert (a dial, a read or a write, crypto/tls's own alert), a certificate's verification, a record header, a cancelled or expired context, a timeout as "timed out", a body cut short, or an EOF. Failing those, a server's TLS alert in the alert shape; failing that, "no readable answer". Go writes the server's own bytes into its words for a malformed status or header line, a malformed trailer, an HTTP/2 GOAWAY's debug data and HTTP/2's bad header names, and those bytes may echo the request's bearer. Neither those words nor the error carrying them is kept, nor the `*url.Error`: the cause is the kept error alone. The 2LO mint's `tokenError` now words its failures with the same `ownWords`, unchanged in behaviour.
- **Timeouts stay timeouts.** The attempt's deadline passing before the answer's headers reads "no answer within" the attempt's limit, even when a malformed answer arrived as it passed; passing while the body is read, it reads "context deadline exceeded". Either way it unwraps to `context.DeadlineExceeded`. A "timed out" that carries no context error (HTTP/2's response-header timeout, net/http's TLS handshake timeout) unwraps to it too. So `cli` reads every one as `timeout`; those two were `cluster_unreachable` before.
- **A redirect whose `Location` does not parse** loses that header in `apiTransport`, as in the token transport (§14's fix 2). The client returns the 3xx as an `APIError` named by its status, `cluster_rejected`, not an error quoting the header.
- **A server's own words withhold the bearer.** An `APIError` keeps a Status's words and a Google error's message, and the client keeps each 299 Warning's text. Every bearer the call carried, the one a 401 dropped included, is replaced in them by "(bearer withheld)". The words are compared after the JSON or quoted string carrying them is decoded, so no escape hides an exact echo; an echo the server altered is not found.
- **`wireError` unwraps to no nil:** to its sentinel alone when it has no cause.

### How it was checked

- **Tests that fail without the fix,** in four new test files in `kube` and `cli`:
  - white-box tables of `ownWords` and `unreachable`, each row pinning the whole text, the sentinel and the cause, and that no `*url.Error`, no nil and no planted marker is in the error's tree;
  - wire tests through a real client against loopback TLS servers. Over HTTP/1.1 the server echoes the request's own Authorization header inside a malformed answer, and each row first checks that the server saw the bearer the client's 2LO mint got. Over HTTP/2 the server writes the bearer the client carries into a malformed answer, and each row checks, through a recorder inside `apiTransport`, that the request carried that bearer and that HTTP/2 was negotiated. The HTTP/2 server writes its frames with the standard library alone, since `kube`'s import gate keeps `x/net` out of its tests;
  - the five redirect codes, `dropUnparsableLocation`'s contract, a real server's alert, and the withholding: Status, Google error and Warning rows, escaped echoes, and a 401's re-mint;
  - in `cli`, the kinds of a malformed status line (`cluster_unreachable`) and of the 302 (`cluster_rejected`).

  On the `transport.go` of 3933ff2, 45 of the first 51 new `kube` subtests and both `cli` rows fail. The bearer the server echoed is in the error's text in six of the HTTP/1.1 wire rows and in both `cli` rows, and the planted marker is in the error or its tree in 15 white-box rows. All 11 HTTP/2 rows fail, eight with the bearer.
- **Two reviews,** read-only, of security and the wire and of the tests' strength. They reported 12 findings:
  - security, 7: the same leak in the registry client, major, and open (below); the bearer in a server's own Status and Warning words, minor, fixed; no HTTP/2 wire row, minor, fixed; HTTP/2's header timeout read as unreachable, a nit, fixed; a certificate's names in its verification's words, a nit, open (below); planck's gRPC errors keeping a GOAWAY's debug data, a nit, open (below); and a nil in `wireError`'s tree, a nit, fixed;
  - the tests, 5, all fixed in tests: redirect codes other than 302 and 307, `dropUnparsableLocation`'s contract, the alert's nil guard, no real alert on the wire, and two rows misnamed as leak rows. Its 30 mutants left 11 alive, 3 of them equivalent.

  A refute-first fixer checked each finding against the code; it fixed nine and left the three outside `kube`'s two files as reports. Its 20 mutants were all killed.
- **Mutation testing.** 58 mutants, one rule each, each compiled in with `go test -overlay`. 47 of the first 57 were killed; tests were added for five real gaps, in test files only, and in the final run 53 fail a test and 5 are equivalent:
  - dropping the `*url.Error`'s nil-cause guard, since `ownWords` words a nil error and an Err-less `*url.Error` alike;
  - taking the deadline's cause from the attempt's context, whose error is then `context.DeadlineExceeded` itself;
  - dropping the alert branch's `Op` check, since `transportFailure` has already taken every other first `*net.OpError`;
  - dropping the timed-out branch's no-cause check, since only `transportFailure`'s timeout, which has no cause, reads "timed out";
  - `tokenError`'s inline code of 3933ff2, the code `ownWords` was taken from.
- **The network guard.** Every test binary in the reviews, the fix round, the mutation proof and the final runs ran with `-race` under §14's guard. The exception is `./check.sh`'s own run.
- **The gates,** 2026-11-27:
  - `gofmt -l` prints nothing for `kube` and `cli`;
  - `go build ./...` passes; `go vet`, with and without the `integration`, `walk` and `realapi` tags, is clean; and `golangci-lint` with those tags reports no issue;
  - under the guard, `kube`'s 166 tests, `kubetest`'s 57, `devicekey`'s 65, `rehearsal`'s 31 and `execgate`'s 7 pass, and so do `cli`'s 983, with its two `TestHandOverModel*` skipped, as they are without `FARCAST_MODEL=1`;
  - `./check.sh` passes on the dev Mac. Its first run stopped at step 7d, as §14's did: the first `xcodebuild -showdestinations` after the simulator service had been idle listed only the placeholder, and a second call straight after listed every iOS 26 device. Every step before it had passed, and a second run passed every step; *(2026-11-28, fixed in `check.sh`, outside M3b's plan: step 7d now runs `xcrun simctl list runtimes` and `xcrun simctl list devices available` before each `-showdestinations`, asks up to eight times with a five-second pause between tries, and, finding no iPhone simulator, prints the last listing's iOS Simulator lines before the original message. Two phrases of this line say more than was shown. "After the simulator service had been idle": the service had run without a restart since 2026-11-22, and other `xcodebuild` runs had used it in the minute before each failure. "A second call straight after": the first call after this failure, 20 seconds later, still listed no iOS simulator but the placeholder; the call that listed the iOS 26 simulators came straight after the two `simctl` listings, as in §14's run, and its output was cut off after the iPads. The cause is not known, nor whether `simctl` helps. The same fix stops the search at Xcode 27.2's heading "Destinations incompatible" and refuses any line with an `error:`. The old match, "Ineligible destinations", never matches on 27.2, so a listing with no compatible iPhone would have been tested on an incompatible iOS 17.5 one. Tested against stand-ins for `xcodebuild`, `xcrun` and `sleep` in 18 cases, where 35 of 36 mutants fail and the other is equivalent, and by `./check.sh` on the final change, which found the iPhone at the first try; the retry has not met the fault itself.)*
  - the vendored modules stay 31; `vendor/`, `go.mod`, `go.sum` and `exec-allowlist.txt` are unchanged; and there is no cgo.

### What is not verified, and what stays open

- **A real server.** Nothing ran against GKE or a real kube-apiserver; every server was a loopback fake.
- **The registry client** (`oci`) has the same flaw. Its errors keep net/http's words whole, and a registry's answer that Go cannot parse, echoing the request, puts the registry credential into the error's text: the installer's `cloud-platform` token, base64-encoded. A probe showed it on both of its token flows. It needs a fix of its own, with the classifier shared and each of its error sites changed.
- **A certificate's names.** `transportFailure` keeps a certificate verification's words whole, and Go's own verifier quotes names the server chose in them: a candidate authority's common name or organization, which may be an intermediate the server sends, in loopback mode; and the server certificate's DNS names where it checks a DNS host, which on the Mac it does not, since Google mode there uses the platform verifier, which gave fixed words in the probe. These are bytes a man in the middle chooses, though never this connection's bearer, which is sent only after verification.
- **planck's gRPC errors** keep an HTTP/2 GOAWAY's debug data, by a reading of the vendored code (not probed); the only server is Google's front end.
- **A successful answer's data,** object names and log lines among them, carries whatever the server writes; the withholding covers error and warning words only.

## 16. Amendments from M3b.4's build (2026-11-30)

M3b.4, the fourth of the M3b plan's nineteen steps, was built 2026-11-30 in `planck` and `datasphere`, the planck harness and the `datasphere` command (the in-cluster datasphered). It is wired into no command, but for two things: farcast's environment, which every command meets, from which `hardenEnvironment` now removes four more variables; and the stored key planck's cluster client takes, which `install` and `release` meet, and which must now be a service-account key. No command passes a token source or a node account yet; M3b.9, M3b.10 and M3b.14 do. The reviews', the probes' and the mutants' reports were working files in a scratch directory, and are not kept.

### What landed

- **A neutral token source and `Ambient`,** in `planck.Config` and, mirrored rather than imported, `datasphere.Config`. `TokenSource` is `Token(ctx) (string, time.Time, error)`; `Ambient bool` is the provider library's own default credentials. `Check` refuses a config that does not name exactly one credential, wrapping `ErrConfigCredentials`:
  - a key and a token source both;
  - `Ambient` beside either;
  - neither without `Ambient`;
  - a key that is blank;
  - a token source that is a nil pointer, map, slice, channel or function in its interface.

  gke's and gcs's `New` call it, and so does each credential resolver, before anything is read or sent. `String` shows a key by its length and a token source by its presence alone, never formatting it. `kube.RoleTokens` satisfies both interfaces, which a compile-time assertion in `cli`'s tests holds.
- **The adapters** (D6's wiring). `tokens.go`, in gke and in gcs, adapts the source to the vendored `auth.TokenProvider`. It refuses an empty value or a zero expiry, keeps the source's error in the chain, and gives the token as a bearer with no monotonic reading. `tokenCredentials` wraps it with `auth.NewCredentials`, which adds no cache of its own.
  - The cluster client passes it with `option.WithAuthCredentials` (`clusterCredentials`, `dialCluster`); each gRPC call asks for a token.
  - The registry and storage clients pass it in `httptransport.Options{Credentials}`, whose transport wraps the provider in auth's cache in place. A token within 225 s of its expiry is sent while a refresh runs in the background, with a context that carries no deadline; `RoleTokens`' own calls are bounded by their clients' 30 s timeouts.
  - `DetectDefault` runs only under `Ambient`. The service-account loaders stay, for fallbacks 2 and 3. A token source's scopes are the source's: `registryScope` and `storageScope` apply to a key and to `Ambient` only.
- **The cluster client's key** must be a service-account key: `clusterCredentials` reads its type field as the library's own file-type check does (departure 4).
- **The node account** (D4).
  - `ClusterSpec.NodeServiceAccount` and `RegistrySpec.NodeServiceAccount`. `planCreate` and `planEnsureRegistry` check a non-empty one: an account ID of 6 to 30 characters in Google's shape at `$PROJECT.iam.gserviceaccount.com`. The refusal names the field and never the value.
  - `buildCluster` sets `Autoscaling.AutoprovisioningNodePoolDefaults.ServiceAccount` and nothing else of the autoscaling config: no access scopes, so the account's roles bound the nodes.
  - `get` reads the account back from the same field, and `waitReady` refuses a running cluster, made or found under the name, whose nodes read back as another account. It words what it read (none, the default compute account, another account) and never quotes it.
  - `grantPull` binds `serviceAccount:` and the account's email, with no `projects.get`.
  - An empty account keeps the default compute account and compares nothing, as the plan's §4 pins until M3b.14.
- **The harnesses.** `planck` without `--credentials` runs `Ambient`, through `harnessConfig`, and `--node-service-account` names the nodes' account at `create`. The `datasphere` command runs `Ambient` without `--credentials`: in the cluster, as datasphered, that is its workload identity; as the operator's harness, the machine's Application Default Credentials.
- **farcast's environment.** Both `hardenEnvironment`s now also unset `GOOGLE_API_CERTIFICATE_CONFIG` (the plan's), and `GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB`, `EXPERIMENTAL_GOOGLE_API_USE_S2A` and `GOOGLE_CLOUD_QUOTA_PROJECT` (the review's; departure 2).
- **The scan.** `TestCLINeverSetsAmbient` refuses any use of a field named `Ambient`, a keyed literal or a selector, in a shipped file of the module outside the six that define, read or set it: the two configs, the two adapters' directories, and the two harnesses. `TestTheAmbientScanSeesEveryForm` holds the detector and the path rule on synthetic sources and paths.
- **Comments** that described the adapters' old fallback to Application Default Credentials were corrected: `install.go`'s `msgCredentialsEmpty`, `config`'s `LoadInstanceCredentials`, `storage.OpenBucketGrants` and `storagedeploy.go`'s `openInstanceBucketGrants`.
- **The integration tests** run `Ambient` when they are given no key. The GKE lifecycle requires `FARCAST_GKE_TEST_NODE_SA`, names it at create and checks it reads back. They were not run.

### Where it departs from the plan

1. **`Check` refuses more** than the plan's two cases: also `Ambient` beside a credential, a blank key and a typed-nil source. And `New` calls it, so `planck.Open` and `datasphere.Open` refuse such a config, not only the first call.
2. **Three more variables unset,** from the review:
   - `GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB`: true sends the cluster client's dial down the libraries' older path, which ignores the token source and runs as Application Default Credentials without a word. A probe on loopback showed it: the source was never asked, and the cluster saw a token from a decoy `GOOGLE_APPLICATION_CREDENTIALS` key, and in another run from a loopback metadata server. Since planck is a library, `clusterCredentials` also refuses a token source while the variable reads true. A key is unaffected: the older path honours it.
   - `EXPERIMENTAL_GOOGLE_API_USE_S2A`: true makes the cluster client ask a metadata server for an S2A address and hand its TLS to that. It predates M3b.4.
   - `GOOGLE_CLOUD_QUOTA_PROJECT`: it names a project in an `x-goog-user-project` header on every cluster call, whatever the credential, and an empty quota-project provider cannot override it. It predates M3b.4.

   So today's commands no longer honour these three variables.
3. **`GOOGLE_API_CERTIFICATE_CONFIG` unset is not defence in depth,** as D6's line [inf] put it. With it unset, the libraries would still read the default certificate configuration under `HOME`, and run what it names, were `GOOGLE_API_USE_CLIENT_CERTIFICATE=false` ever off: that variable is the control. The unset closes only a file the environment names.
4. **The cluster client took a key of any type.** `option.WithAuthCredentialsJSON`'s `ServiceAccount` restricts nothing on the gRPC path, whose dial drops the type and loads any credential. A probe showed an external-account file sending a token exchange to its own `token_url` and the cluster call carrying the token that came back. It predates M3b.4, whose rewritten comment had repeated the claim; the type is now checked. `install`'s own parser already refused such a key, so only a hand-edited `credentials.yaml` or the harness's `--credentials` could have reached it.
5. **The scan covers the module,** not only the CLI's files, and names the files allowed.
6. **The harness's config** is a function, `harnessConfig`, and a test drives `create` through a registered fake provider; the plan asked for neither.

### What later steps take from it

- **M3b.9 and M3b.10:** they pass `kube.RoleTokens` as `Config.Tokens`, with the consumer's scopes (N9). The adapters' transports honour the environment proxy, as they did before M3b.4, where kube's refuse it (R3); whether the role tokens' consumers should refuse it too is theirs to decide. A review raised it and it was refuted for this step: it predates M3b.4, and R3 is kube's row.
- **M3b.14:** it makes the node account required: an empty one refused, `nodeServiceAccountFmt` and `grantPull`'s project-number path removed, and the instance's metadata recording the node account as the registry's puller (the plan's S7b). The registry integration test moves with it.
- **The walk:** whether Autopilot takes the account through the autoprovisioning defaults, with no access scopes, and what `get` reads back, are [inf] until a cluster is made. The read-back covers the autoprovisioning defaults alone, not each node pool's config; a review raised that and it was refuted as outside the plan, which asks that the field asked for reads back.

### How it was checked

- **Tests that fail without it:** the `Config` rule (`TestConfigRefusesBothCredentials`, `TestConfigRefusesNeitherWithoutAmbient`, `TestConfigStringRedactsBothCredentials`, in both modules); `New`'s refusals; the credential each client resolves, with a default-credentials file only `Ambient` may reach; the adapter's refusals; a token source driving the cluster client over loopback gRPC and TLS, and the registry and storage clients over loopback HTTP, a background refresh included and gated so the stale token's request is deterministic; an unusable token sending nothing; the key type; the auth-path variable; R15's `TestBuildClusterNamesTheNodeAccount`; the node account's shape; `waitReady`'s refusals; the pull grant; both harnesses; both `hardenEnvironment`s; and the scan.
- **Three reviews,** read-only, of security, correctness against the plan and this design, and the tests' strength, each finding sent to a verifier asked to refute it. They reported 18 findings. Four were refuted (the proxy, the node pools' read-back, the registry integration test, and a scan bypass by reflection or a positional mirror struct, which only deliberate evasion writes), and 14 held: 11 defects, three of them reported twice. Four were important: the auth-path variable, the cluster client's key type, the quota-project header, and the scan's untested refusal path. Seven were nits: S2A, the certificate-config comment, four stale comments, the refresh test's ordering, refusal rows that would hang rather than fail, the harness's flag, and the storage client's key type. All 11 were fixed.
- **Mutation testing.** 75 mutants, one rule each, each a copy compiled in with `go test -overlay`. Four at first did not compile or did not apply, and were rebuilt. All 75 fail a test, and none is equivalent.
- **The network guard.** Every test binary in the build, the reviews, the fix round, the mutation proof and the final runs ran under §14's guard. The exception is `./check.sh`'s own run.
- **Two reviews of the records,** for accuracy and for the record rules, each finding sent to a verifier asked to refute it. They reported 23 findings; 10 were refuted and 13 held, among them a README line and a PLAN.md status line that still described the step before, and this section's own reach of the key check. All 13 were fixed.
- **The gates,** 2026-11-30:
  - `gofmt -l` prints nothing; `go build ./...` passes; `go vet`, with and without the `integration`, `walk` and `realapi` tags, is clean; and `golangci-lint` with those tags reports no issue;
  - with `-race` under the guard, every package of `planck`, `datasphere` and `farsight` passes: gke's 80 tests, gcs's 79, planck's 13, datasphere's 111, the two harnesses' 3 and 27, `cli`'s 985 with its two `TestHandOverModel*` skipped, as they are without `FARCAST_MODEL=1`, and `kube`'s 166;
  - `./check.sh` passes on the dev Mac;
  - the vendored modules stay 31; `vendor/`, `go.mod`, `go.sum` and `exec-allowlist.txt` are unchanged; and there is no cgo.

### What is not verified

- **Google.** Nothing ran against Google for M3b.4, and the integration tests were not run. That Autopilot takes the account and what it reads back, and that Artifact Registry takes the named member, are [inf].
- **The libraries' behaviour** under the variables is as the vendored code reads, and as probes showed on loopback.

## 17. Amendments from M3b.5's build (2026-11-30 to 2026-12-01)

M3b.5, the fifth of the M3b plan's nineteen steps, was built 2026-11-30 to 2026-12-01 in a new package, `farsight/cli/internal/setupblock`, and its test-only fake gcloud, `setupblock/gcloudtest`. It is offline and wired into no command: nothing outside the package imports `setupblock` but its own tests and one `cli` test, and only `_test` files import `gcloudtest`. Unlike M3b.2 to M3b.4, it changes nothing any command does. Nothing ran against Google for it, and nothing was walked. The reviews', the mutants' and the fixes' reports were working files in a scratch directory, and are not kept. *(2026-12-01, M3b.6: two more `cli` tests import it, `m3b6lines_test.go` and `m3b6paste_test.go`, and `cli`'s `main_test.go` imports `gcloudtest`; `allowedTestImporters` lists the four, and still no product file imports it (§18).)*

### What landed

- **The package.** It renders ADR 0024's Cloud Shell blocks and the console guide from recorded values only, deterministically: the same inputs give the same bytes and the same digest. It opens no key and makes no call. Its product files import the standard library and `devicekey` alone, and only `input.go` imports `devicekey`; none uses os/exec, net, file I/O, time, randomness, log or embed, and none prints (`TestImportRule`).
- **The inputs.** `Instance{Project, Pool, ReaderAccount, WriterAccount, NodeAccount, ConditionTitle, BucketPrefix}`, with account IDs, not emails, and no instance name; `Anchor{Role, Provider, RoleID, AnchorDER}`; `Device{Roles []Anchor}`; and `Provider{ID, RoleID}`, for `DeviceRm`. Each renderer requires only the fields it needs, and refuses any field it is given outside its shape. A refusal wraps `ErrInput`, names the field and never quotes the value.
- **The renderers,** each returning `(Block, error)`, where `Block{Text, SHA256}` holds the full lowercase hex SHA-256: `Setup`, `InstancePart`, `GoogleMadeKey` (fallback 3), `AddDevice`, `AddWriterRole`, `Renew`, `DeviceRm`, `AbandonDeviceAdd`, `Abandon` and `Release`. `ConsoleGuide` returns a `Guide{Steps []GuideStep{Title, Prose, Values []GuideValue{Label, Value}}, Block}` (departure 1).
- **One role table,** `roles.go`, the plan's, unchanged. It is the one source of the grants for the blocks, the guide and the tests.
- **The shell.**
  - `sh -s` with neutral here-document tags, `set -eu`, and a y/N for the project from `/dev/tty`.
  - Every gcloud line is `--quiet </dev/null`.
  - `retry` makes 5 tries, sleeping 5, 10, 15 and 20 s between them; `retry_slow` makes 7, sleeping 10 s more each time, up to 60 s.
  - Each trust store, from `devicekey.TrustStoreYAML`, and the storage condition, read through `--condition-from-file`, is written into a `mktemp` file the block removes.
  - A refusal names the policy it holds (fallback 4) and never prints Google's message.
- **Setup** runs the plan's nine steps. The setup line is the only line a block prints for the installer: `s1 PROJECT NUMBER POOL READER_PROVIDER WRITER_PROVIDER|- READER_SA_ID WRITER_SA_ID NODE_SA_ID`, where `SetupLineTag` is "s1" and `AbsentField` is "-". `InstancePart` and `GoogleMadeKey` print it too, with "-" for the pool and both providers (departure 4).
- **The fake gcloud,** `setupblock/gcloudtest`, a test-support package. It is the test binary re-executed as `gcloud` through a wrapper on `PATH` in `t.TempDir()`, its state one JSON file.
  - It models: the project's number and APIs; pools and providers, `ACTIVE` or `DELETED`, with the 30-day ID reservation; accounts; the project's and each account's policy, with conditional bindings; `roles describe` of basic, predefined and custom roles; describe of a soft-deleted object, both as `DELETED` and as `NOT_FOUND`; refusal injection per verb; and, with `IAMNeedsItsAPI`, Google refusing the project's iam calls while the IAM API is not enabled [inf].
  - It accepts only the invocations the blocks make, each verb with exactly its flags, `--quiet` and standard input `/dev/null`. It records any other, which fails the test.
  - Only `_test` files import it, which its own scan holds. execgate's `fakeTrees` now lists it, so `./check.sh` step 1b refuses it in farcast, as it does kubetest.
- **Outside the package.** devicekey's `custodyImporters`, which lists files, not packages, lists `farsight/cli/internal/setupblock/input.go`. A `cli` test, `TestM3b5BucketPrefixIsTheOneFarCastMints` in `m3b5setupblock_test.go`, checks that the prefix the storage condition is rendered with equals `datasphere.BucketNamePrefix` and gcs.go's `bucketNamePrefix`, read from source, and is the prefix storagedeploy.go's `bucketNameShape` is anchored on.
- **The rows.** It owns R12, R13, R14, R16 and R20, each tested, and delivers S3a, each role its own provider, and S6, the generator and the console guide.

### Where it departs from the plan

1. **The console guide is structured.** `ConsoleGuide` returns `Guide{Steps, Block}`, not a bare `Block`: steps holding public values only, for the FarSight wizard later, and a `Block` rendered from them. It covers Setup's route only. The guides D4 names beside `AddDevice`, `Renew` and `DeviceRm` are not built.
2. **The guide asks for the project's number.** Its principals carry `PROJECT_NUMBER` (`ProjectNumberPlaceholder`), and its last step asks for the project's number, not the setup line, as D7's console route has it. It tells the human to leave every display name empty, since M3b.6's read-back refuses a provider that has one, and to use the Cloud Shell block if a console form will not save without a name. Whether the console requires a name is [unverified].
3. **GoogleMadeKey's console steps** are printed by the block itself, after its done line, and only when nothing was refused: console prose after the end tag would run as shell. The block makes no key.
4. **The setup line's format is fixed here,** as above. M3b.6 owns its parser. The plan had only Setup print it. `InstancePart` and `GoogleMadeKey` print it too, after their done line and only when nothing was refused, with "-" for the pool and both providers, since those routes have no pool: M3b.14 takes fallback 3's number from the line. `InstancePart` and `GoogleMadeKey` printed none until these records were being written, which found the gap (round 5, below). Its console steps follow the line.
5. **Inputs beyond the plan's two:** `Provider{ID, RoleID}` for `DeviceRm`, `Release(Instance, []string)` and `AddWriterRole(Instance, Anchor)`.
6. **The routes.** `Release` with an empty `Pool` renders no pool lines. `Abandon` accepts an empty `Pool` with an empty `Device`: a pending install on a route with no pool.
7. **Release's order.** It removes every binding of the pool's principals on the three accounts, then the grants; deletes the providers the record names, then every provider still listed that is not `DELETED`, then the pool; then the accounts, the node account last.
8. **Bindings go whatever the role.** A teardown removes a principal's bindings by reading the account's flattened policy and removing each role found with `--all` (D4's "whatever each principal's role"). The project's grants and the node account's grant go with `--condition=None` when the policy holds them, and the storage grant with `--all`.
9. **The counts' y/N** is also asked when the project's or an account's policy cannot be read, not only for an unknown custom role.
10. **Seven APIs are enabled:** D7's four, `container` and `artifactregistry` (phase 1), and `storage`.
11. **Every block ends on its check.** Every create block ends with the `INCOMPLETE` check, not only Setup. The teardowns try every line, then exit 1 if anything was refused or not read.
12. **A teardown's read has three answers** (the first review's S1 and C1).
    - Found.
    - Absent, which is D7's not found, or found `DELETED`: a state read exactly `DELETED`, or gcloud's `NOT_FOUND` line, `^ERROR: (gcloud.<verb>) NOT_FOUND: ` at the start of a line of the read's standard error [inf: gcloud's line form].
    - Not read: anything else. It keeps the object and marks the block incomplete.

    A read is never retried, and Google's message is never printed. The pool's read is yes, no or unread, and an unread pool keeps every provider and runs no listing.
13. **The accounts are deleted only when nothing above was incomplete.** Otherwise every account is kept, with the line "accounts: kept until a paste of this block completes", so a kept grant or binding is never left naming a deleted account that no paste could remove by name.
14. **D4's second Workload Identity count is wider than D4's words** (the first review's S2). A role acts as an account if it holds `iam.serviceAccounts.getAccessToken`, `iam.serviceAccounts.actAs`, `iam.serviceAccountKeys.create`, `iam.serviceAccounts.signJwt` or `iam.serviceAccounts.signBlob`; signJwt's and signBlob's exchange for the account's token is [inf]. D4 names only the first two. Not taken: counting `iam.roles.update` and `iam.roles.create` as unknown.
15. **The IAM API's stops** (the second and third reviews). Google refuses every iam call of a project whose IAM API is not enabled, in words that do not name `NOT_FOUND` [inf]. So before this, an `Abandon` in such a project, as one where the setup never ran and no one had enabled that API, or where it stopped at that first API, could never complete. Now every teardown, and every block that adds to or renews the pool's providers, reads `services list --enabled` after the project's number (`Renew`, which reads no number, first). When that list is read and lacks `iam.googleapis.com`, a whole-line match, the block prints its stop line and exits 1, having changed nothing:
    - `Abandon` and `Release` say that if the setup never ran, or stopped before it created anything, nothing of it is here to remove, and otherwise to enable that API and paste again (`iamOff`);
    - `DeviceRm` and `AbandonDeviceAdd` say the same of an addition of the device that stopped at that API (`iamOffDevice`);
    - `AddDevice`, `AddWriterRole` and `Renew` say that nothing was changed (`iamOffChange`).

    A list that cannot be read stops nothing: each line below answers for itself. The setup enables the IAM API first, so in the real flow it is off only where the setup never ran or stopped there, or where someone disabled it since.
16. **AddDevice and AddWriterRole read the pool with three answers too** (`requirePool`). Absent, not found or `DELETED`, stops with "pool: absent or DELETED. Stopped: nothing was created." A read that fails otherwise is refused, naming any policy, and stops with "Stopped: nothing was created.", never "absent". Setup stops at a `DELETED` pool, and at a `DELETED` provider it would create.
17. **Release's listing.** When the listing of the pool's providers fails while the pool was read, `Release` prints "providers: not listed; any the record does not name go when the pool is deleted", and still asks to delete the pool [inf: a pool's providers go with it]. A provider the record names that it could not read says "not read" alone, since the listing may still delete it.
18. **Renew's refusals** name a limit, or a validity or lifetime, as M3a's did.
19. **The ports, renamed:** `m3aScript` to `script`, `m3aQuote` to `quote`, `m3aRetry` to `retryFuncs`, `grantProject` and `ungrantProject` to `addGrant` and `removeGrant`, and `yn` to `refused`. `requirePool` and `iamEnabled` are new, not ports. M3a's API record in the home directory and its `disableAPIs` are not ported: no block writes outside `mktemp`, and none disables an API. The probe file stays as walked.
20. **The import rule is stricter** than the plan's: no time, crypto/rand, math/rand, log, log/slog or embed, and no printing.
21. **The fake's own choices.**
    - Every prefix is taken from snapshots of the project, not by interrupting the shell.
    - A `mktemp` wrapper sits on `PATH`, since macOS's mktemp ignores `TMPDIR`, and the `gcloud` wrapper exports `GORACE=atexit_sleep_ms=0`.
    - Standard input other than `/dev/null` is not modelled.
    - Every line it writes to standard error ends with a marker, and a block that prints one fails the test.
    - It models IAM refusing a missing account of the project and a principal with another project's number, and Google rewriting a deleted account's members to their `deleted:` form [inf].
    - A `roles describe` that names nothing of the project's, a predefined or basic role, or another project's or an organization's custom role, is not refused while the project's IAM API is off [inf].

**Size.** The plan said about 1,000 product lines and 1,800 test lines, the fake about 500. It is about 2,220 product lines and 5,080 test lines, and the fake about 1,610 non-test lines and 700 test lines.

### What later steps take from it

- **M3b.6:** it parses the setup line as rendered, tag "s1", nine fields and "-", the pool and both providers "-" together on the routes with no pool, or the format changes in both places. Its read-back refuses a provider with a display name, which the guide tells the human to leave empty. Open, for the operator: whether the read-back should accept a display name equal to the provider's ID, if the console requires a name. *(2026-12-01, M3b.6: done: `ParseSetupLine` reads the line as rendered, and `TestSetupLinesAgreeWithTheShell` holds the line that `Setup`, with a writer and reader-only, `InstancePart` and `GoogleMadeKey` print under the fake gcloud equal to the Go rendering. The read-back refuses any display name, and the operator's question stays open (§18).)*
- **M3b.13 to M3b.16** wire the blocks: M3b.13 `release`'s; M3b.14 `install`'s, with `ConsoleGuide` beside it, whose last step asks for the project's number, not the setup line (departure 2), which M3b.14's step 5 does not yet take; `Abandon`; and fallback 3's `GoogleMadeKey`, whose number it takes from the setup line; M3b.15 `DeviceRm`, for `device rm`; and M3b.16 `AddDevice`, `AddWriterRole`, `AbandonDeviceAdd` and `Renew`, for `device add`, its `--abandon` and `device renew`. None reads a teardown's result back: a revocation's "Teardown complete." is the human's to see. The create blocks' results are read back from Google, by `verifyEnrolment` in `install` and `device add`, and by `device renew`'s read of each provider's trust store. Once the human answers y at its question, a teardown has four endings, and each step that wires one meets all four: complete, not complete, the project number's stop, and the IAM API's stop.
- **M3b.17 and M3b.18:** fallbacks 2 and 1, composing `InstancePart`.
- **The console guides** D4 names beside `AddDevice`, `Renew` and `DeviceRm` are not built (departure 1), and no step of the plan builds them yet.
- **Q13,** neutralising the marks, is still open. The renderer takes the bucket prefix as input, so Q13's answer changes the value it is given, not `setupblock`.
- **M3b's walk,** the M3b plan's §9, which runs after M3b.19 writes its runbook, settles the [inf] and [unverified] items below.

### How it was checked

- **The build.** Two implementers. 63 overlay mutants on the renderers and 19 behaviour-only mutants on the runs were all killed.
- **The first review,** by three reviewers, of security, correctness and the tests, each finding verified refute-first. It reported 13 findings, and 12 held.
  - Important: the teardowns read any failed read as absent (S1 and C1, one defect), and the guide's grant principals were unchecked (T1).
  - Defects: the second count missed key creation and JWT signing (S2); no teardown ran with a refusal (T2); and `Release`'s deletion of providers the record does not name never ran (T3).
  - Nits: T4 to T7, C2 and C3.
  - Refuted to a nit: S3, that the inherited phase-3 storage condition admits storage resources that are neither a bucket nor an object, such as managed folders, in every bucket of the project [inf]. It is walked phase-3 text, left for M3b's walk.
- **Round 1** fixed all eleven held items, with 30 overlay mutants, all killed. A recheck held every fix, with 21 mutants killed. A fresh review of the fix found one important regression, that `Abandon` could never complete where the IAM API is not enabled, and three nits.
- **Round 2:** the IAM API's stop in every teardown, the anchored `NOT_FOUND` line, and the fake's IAM gate. Of its 43 mutants one survived, a substring match of the API list, and two were killed by static pins only. A fresh review found one important item, that the IAM stop's stated reason was false in `Abandon` and `Release`, and nits.
- **Round 3:** the stop's words; the stop in the add and renew blocks; `requirePool`'s three answers; `Release`'s listing line; the fake's roles-describe exemption; and tests that kill round 2's survivors by behaviour. Of its 47 mutants three survived: two wording-only, and one in which `requirePool` read "(or it may not exist)" as absent. A fresh review found nothing important, and six nits.
- **Round 4:** `iamOffDevice`; the stale comments; a refusal holding gcloud's whole `NOT_FOUND` line mid-message, and one saying the object may not exist; a test of the three stop lines' words; the change blocks with the IAM API off and with the list unread; and an abandon after an addition stopped at the IAM API. Its 7 mutants were all killed.
- **Round 5,** from writing these records: `InstancePart` and `GoogleMadeKey` print the setup line with no pool and no provider (departure 4). Its 5 mutants were all killed, each by a run test and a static pin.
- **The gates:**
  - `gofmt` is clean; `go vet` is clean with and without `-tags integration,walk,realapi`; and `golangci-lint` reports no issue with and without the build tags;
  - with `-race`, under a sandbox denying every network connection but loopback: `setupblock`'s 69 top-level tests, about 1,215 passing tests and subtests in all (the again-runs of `TestTeardownsCompleteAfterEveryPrefix` vary by a few between runs, as its de-duplication of the projects a run passes through does); `gcloudtest`'s 17 top-level tests, 21 with their subtests; devicekey's custody scan; and execgate;
  - the `cli` package passes, in 723 s within the final `./check.sh`; its only change is the new test;
  - the whole suite again with `/bin/dash` as the outer shell and as every block's `sh`, which passes: every test, and none of the shells it started was bash;
  - `./check.sh` passes on the final tree: the root module, sdk/go and the Apple client;
  - the vendored modules stay 31; `vendor/`, `go.mod` and `go.sum` are untouched, and `exec-allowlist.txt` gains no line; and there is no cgo.

### What is not verified

- **Google and Cloud Shell.** Nothing ran against Google, or in Cloud Shell. The blocks ran only under macOS's `/bin/sh` and `/bin/dash`, BWK awk, and BSD grep, sort and mktemp, against the fake. Cloud Shell's shells, gawk and mawk were not run.
- **The [inf] and [unverified] items,** for M3b's walk (the M3b plan's §9) to settle:
  - gcloud's `NOT_FOUND` line form;
  - Google's words refusing an iam call while the IAM API is off, and which project's enablement a `roles describe` naming no project needs (a quota or consumer project may change it);
  - `--condition-from-file` reading single-quoted YAML scalars with no description;
  - `--all` on `remove-iam-policy-binding` for a conditional binding;
  - describe of a soft-deleted pool or provider, `DELETED` or `NOT_FOUND`: both are handled;
  - whether a providers list names `DELETED` providers: both cases are handled;
  - a pool's providers going with the pool;
  - signJwt and signBlob acting as the account;
  - the console labels the guide uses, and whether a display name is required;
  - the S3 storage-condition question;
  - the flattened-policy format, and an empty policy's line.
- **gcloud with `--quiet`** does not offer to enable a disabled API, and refuses instead [inf].
- **The fake's permission catalog** is abbreviated to the permissions the counts look for and a few others [inf].
- **A deleted account's members** are rewritten by the fake to their `deleted:` form, as it infers Google does [inf].
- **R16 at the setup's zero prefix, where the IAM API was never enabled.** A teardown now ends on its IAM stop line, exit 1 with nothing changed, not "Teardown complete.". It completes only after the operator enables that API, even in a project where nothing was created.
- **Two wordings.** A nit carried from M3a: `refused` captures a constraint name with a trailing full stop when the message ends right after it (cosmetic). And `requirePool` calls any failed pool read "refused", as the creating lines do, where the teardowns call the same failure "not read": a house convention, not a false line.

## 18. Amendments from M3b.6's build (2026-12-01)

M3b.6, the sixth of the M3b plan's nineteen steps, was built 2026-12-01: the three lines, the settle rule and enrolment verification, unwired. It adds `farsight/cli/internal/setupblock/lines.go`, and `settle.go` and `enrolverify.go` in `cli`, and gives kubetest a way to store a provider in any shape. It is offline and wired into no command: no command calls the line parsers, the settle rule or `verifyEnrolment`. Two things change in what `farcast` is, neither in what a command does. It now links `devicekey`, through `enrolverify.go`, which opens no key and calls none of devicekey's watched functions (departure 9); it still links no `setupblock`, `kubetest`, `gcloudtest` or `rehearsal` (`go list -deps`). And `clusterKind` maps `kube.ErrIAMRefused`, which no command meets yet (departure 5). Nothing ran against Google or in Cloud Shell for it, and nothing was walked. The reviews', the mutants' and the fixes' reports were working files in a scratch directory, and are not kept.

### What landed

- **The three lines,** in `setupblock/lines.go`: the non-secret values a human carries by hand, one line each. Each is a neutral versioned tag, then fields separated by single spaces, with a parser and a Go renderer, `Line()`, and each parser gives back what its renderer was given. `lines.go` imports no `devicekey`, and setupblock's `doc.go` describes it.
  - **The setup line,** `s1 PROJECT NUMBER POOL READER_PROVIDER WRITER_PROVIDER READER_SA WRITER_SA NODE_SA`, nine fields, as M3b.5's shell prints it, read into `SetupLine{Project, Number, Pool, ReaderProvider, WriterProvider, ReaderAccount, WriterAccount, NodeAccount}`, with "" for `-`. The pool and the providers take three patterns only: all present; the writer's provider absent, on a reader-only setup; and all three absent, on `InstancePart`'s and `GoogleMadeKey`'s routes, which have no pool. `ParseSetupLine` reads it. `CheckSetupLine(line, want)` holds every field but the number to `want`, "" meaning absent, and returns the parsed line, whose number is the one new value; a `want` with a number, or out of shape, is a caller's bug (`ErrInput`), and no line is read. `TestSetupLinesAgreeWithTheShell` runs `Setup`, with a writer and reader-only, `InstancePart` and `GoogleMadeKey` under gcloudtest, and holds each printed line equal to the Go rendering.
  - **The device-coordinates line,** `c1 PROJECT NUMBER POOL READER_SA WRITER_SA NODE_SA REGION CLUSTER`, nine fields, none absent: `DeviceCoordinates{…, Region, Cluster}`, `ParseDeviceCoordinates` and `Line()`. `device coordinates` is to print it at M3b.15, for a new machine at M3b.16 (departure 2).
  - **The device line,** `d1 POOL READER_PROVIDER WRITER_PROVIDER`, four fields, the writer's `-` on a reader-only device: `DeviceLine`, `ParseDeviceLine`, `Line()`, and `CheckDeviceLine(line, pool)`, which holds the line's pool to the instance's, so another instance's line is refused; a pool out of shape is `ErrInput`, and no line is read. `device add` is to print it at M3b.16, for `device known` at M3b.15 (departure 1).
  - **The parsing rules,** as M3a's walked `m3aParseCoordinates`. At most one trailing newline is removed. Any byte outside 0x20 to 0x7e is refused: a control character, a CR, a tab, a second line, a byte outside ASCII. Fields are separated by single spaces only, so a leading, trailing or doubled space is an empty field. The field count is exact, and the tag must be the kind's; another kind's tag is named as such.
  - **The shapes.**
    - The project `^[a-z][a-z0-9-]{4,28}[a-z0-9]$`, and the number `^[0-9]{1,20}$`, config's, kube's and devicekey's.
    - The pool and the providers, the drawn IDs' shape: a letter, then 31 of a-z and 0-9. The accounts, the drawn IDs' too: a letter, then 29.
    - The region `^[a-z]+-[a-z]+[0-9]{1,2}$`, at most 40 bytes, so a zone is refused [inf: Google's region names].
    - The cluster `^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`, 1 to 40 characters, which every cluster name `install` makes fits: `farcast-` and an instance name of at most 32 [inf: GKE's rule].
    - A line's two providers may not be equal, nor any two of its three accounts.
  - **The refusals.** Every refusal of a pasted line is a `*LineError{Line, Field, Reason}`, which wraps `ErrLine`, each part from a closed set exported as constants: 3 lines (setup, device-coordinates, device); 13 fields (line, tag, fields, project, number, pool, reader_provider, writer_provider, reader_account, writer_account, node_account, region, cluster); and 7 reasons (shape, count, absent, present, duplicate, mismatch, other_line). Its message is fixed words built from those three alone: it names the field, never a value or the line. A renderer's or a check's own bad input is `ErrInput`, naming the Go field.
- **The Go vectors,** `cli/testdata/coordinates/lines.json`, for M3b.12's Swift copy: the tags; the absent field; 120 parse entries, accepted lines with their values and refused ones with their line, field and reason codes, never English; and 16 check entries, `CheckSetupLine`'s and `CheckDeviceLine`'s, each with its `want`. `TestM3b6LineVectors` produces the file, and `TestEveryVectorFileIsProduced` lists it. Every refusal a parser or a check gives is a vector: each kind's empty line, control bytes, tags, separators and counts, every field's shape, every absence and presence each kind refuses, each duplicate, and each mismatch. The test holds the file to that list, refusal by refusal, so a Swift parser that skips a check fails a vector. `./check.sh` does not copy the file yet: M3b.12 adds it to the copy and to Swift.
- **The settle rule,** `settle.go`, ported from M3a's walked probe under names of its own; the probe's copies stay as walked.
  - `settleBound` is 10 minutes, and `settleWaits` are 5, 10, 20, 40 and 60 s, then 60 s each.
  - `settleClock{now, sleep}` is its seam. `wallSettleClock()` is `time.Now` with its monotonic reading, since every mark is this process's own, where M3a's clock was UTC without one, for marks other processes wrote.
  - `settle(ctx, clock, since, try, again)` tries at once, then after each wait while the next try falls inside the bound from `since`, and at least once. From a mark just taken that is up to 13 tries: at 0, 5, 15, 35, 75 and 135 s, then every 60 s to 555 s.
  - It ends with nil at the first success. A try whose error `again` refuses ends it at once, with that error. The context ending, which it reads before the bound and before each sleep, or the sleep failing, gives a `*settleStopped`, "stopped by its context or its clock's sleep", which matches both the context's error and the last try's. The bound gives a `*settleExpired`, "still refused at the settle bound of 10 minutes", which unwraps to the last try's error.
  - `settleNextTry` returns `(next bool, err error)`, so the bound is told apart from a context that ended or a sleep that failed.
- **Enrolment verification,** `enrolverify.go`: `verifyEnrolment(ctx, deps, ids, coords, clock) error`.
  - **Its inputs.** `enrolmentDeps{federation}`, built by the caller: `kube.NewFederation` in a command, a loopback one over kubetest in tests. It has no package-level default, so there is no new refusing seam. `enrolmentIDs{reader, writer}`, each an `enrolmentRole{identity, provider}` whose identity is the caller's: from `Enrol`, `AddRole` or `OpenForEnrolment` for a role being enrolled, and from `OpenForRead` for a reader already verified, as on `device add --role writer`, where the reader's verification runs again so that the read-back has its credential. And `enrolmentCoordinates{project, number, pool, readerAccount, writerAccount}`, with account IDs; the emails come from `config.ServiceAccountEmail`. It opens no key.
  - **Before anything is sent** it checks its input, each refusal an `*enrolmentInputError` that names the input, of kind internal, a caller's bug: a federation; a clock with both functions; each identity's role matching its slot; a writer's account present and not the reader's; each audience and email; and the writer's provider not the reader's.
  - **Then, from one mark,** `since`, read once the input is checked:
    - per role, the reader first, one exchange at its provider and one impersonation of its own account, `NewFederatedCredential` with the leaf alone and then `TokenSourceFor(cred, ScopesCluster).Token`, under the settle rule;
    - then, as the reader, through `NewIAMReader` on the reader's credential (the writer's is never used for it), each role's provider read back with `GetProvider` under the settle rule, and checked with `devicekey.CheckNamedProvider`: the name, `ACTIVE` and enabled, no display name and no description, D3's mapping, the role's condition, its one anchor and no intermediate. A read that answers but does not match fails at once, and is not tried again.

    Every step's bound runs from the one mark, each step gets at least one try, and each step's waits start at 5 s.
  - **Tried again until the bound** (`enrolmentRetries`): `kube.ErrTokenRefused`, an exchange or an impersonation refused, STS's handshake_failure and decrypt_error alerts among them; `kube.ErrUnreachable`, no answer, an alert at IAM Credentials or IAM's API, or kube's own 30 s cap on one call; and `kube.ErrIAMRefused`, the read refused while the reader's pool viewer grant applies. Final at once: `ErrCredentialInvalid`, `ErrEndpointRefused`, `ErrUnsafeEnvironment`, `ErrUnreadable` and anything else. The caller's context ending stops it, through `settle`.
  - **Its errors.** `*enrolmentError{role, step, err}`, the step one of exchange, impersonation, "exchange and impersonation" (a token failure that names neither), read-back read and read-back. Its words are fixed, kube's, devicekey's and the settle rule's, never a body, token, email, ID or number, and it unwraps to kube's sentinel.
  - **The enrolment window.** It does not call `EnrolmentVerified`: its caller does, once the verification is recorded where a resumed command reads it (§12).
  - **The display name.** Any is refused, and `devicekey`'s `CheckNamedProvider` is unchanged. The operator's question, whether to accept one equal to the provider's ID if the console requires a name, stays open.
- **The kind.** `clusterKind` maps `kube.ErrIAMRefused`, IAM's API refusing a read of the instance's providers, as it maps the cluster API's answers, row by row. A refusal whose `FederationError` carries 401 is `unauthorized`, in `tkube.ErrUnauthorized`'s row; 403 is `forbidden`, in `tkube.ErrForbidden`'s; any other status, or none, is `cluster_rejected`, in `*kube.APIError`'s. It comes after `kube.ErrUnreachable`, so an IAM read with no answer stays `cluster_unreachable`. A chain holding an IAM refusal and another row's error has the kind it would have with a cluster API answer of the same status in the refusal's place. No command meets it yet, and no kind is new: a new kind is a Swift change, M3b.12's.
- **kubetest.** `ProviderSpec{Anchors, Intermediates, Mapping, Condition, HoldsFor, DisplayName, Description}` and `SetProvider`, so a test can store and serve a provider in a shape other than D3's; `AddProvider` is unchanged.
  - The STS fake verifies against the anchors, with the provider's intermediates, and decides the condition by `HoldsFor`, the role ID that a condition Google would evaluate true holds for, whatever its text. With no `HoldsFor`, as before, D3's exact text alone holds.
  - IAM's API fake serves `displayName`, `description` and `intermediateCas` when they are set, in an order that is the fake's choice [inf].
- **The tests in `cli`.**
  - **`TestSetupPasteThenVerify`,** the plan's loop end to end: `Enrol`; draw the IDs; render `Setup` and run it under `/bin/sh` with gcloudtest; load what the fake made into kubetest, the `ACTIVE` providers through `SetProvider`, the role IDs' `workloadIdentityUser` bindings and the reader's pool viewer grant, and not a bystander's of another pool or number; `CheckSetupLine` on the printed line; and `verifyEnrolment` passes. Mutated setups fail, each at its field or step:
    - a second anchor in the writer's trust store, edited in the block's here-document: the writer's read-back, "trust store";
    - a condition whose text names more than the reader's ID, while it holds for that ID: the reader's read-back, "attribute condition";
    - the writer bound to the reader's account, edited in the block: the writer's impersonation, at the bound;
    - a display name, set at load, since gcloudtest does not model one: the reader's read-back, "display name".
  - **R11,** a provider accepted by the read-back with another trust anchor or another ID, is shown end to end there and in `TestVerifyEnrolmentNamesTheFailure`.
  - **Also** `TestVerifyEnrolmentPasses`, `…NamesTheFailure`, `…Settles`, `…RetriesTheAlerts` (a loopback proxy answering the first connections with a raw TLS alert record, handshake_failure or decrypt_error, at STS and at IAM's API), `…RefusesItsInput` and `…RetriesBySentinel`; `TestSettleSchedule`, `TestSettleEndsEarly` and `TestSettleStopsWithItsContextOrSleep`; rows of `TestClusterKindIsFoundByErrorsIs`; and `TestM3b6LineVectors`. `cli`'s `TestMain` calls `gcloudtest.IfInvoked()` first.
- **The bookkeeping.** devicekey's `custodyImporters` lists `cli/enrolverify.go`, and devicekey's `doc.go` and the custody scan's comments say `farcast` links `devicekey` from M3b.6. setupblock's `allowedTestImporters` lists the `cli` test files that import it, `main_test.go`, `m3b5setupblock_test.go`, `m3b6lines_test.go` and `m3b6paste_test.go`, and its check compacts a file listed twice. setupblock's `doc.go` describes `lines.go`.

### Where it departs from the plan

1. **The device line carries the pool,** and its roles are positional, the reader's first, where the plan has "provider IDs and their roles". So `CheckDeviceLine` can refuse another instance's line. `device known` (M3b.15) calls `CheckDeviceLine` with the record's pool, not a bare parser.
2. **The device-coordinates line carries the cluster's name,** its last field, where the plan's M3b.6 and its N7 give the project, the number, the pool, the three SA IDs and the region. So a new machine finds its cluster from the line alone, whatever it names the instance locally, and whatever §9's question 13 later makes of cluster names. It is a local paste between the operator's machines, and reaches no Google object.
3. **The plan's checks are two functions.** `CheckSetupLine` and `CheckDeviceLine` are the checks the plan asks for with "the project must equal `--project`, and every ID the drawn one". The console route's bare number (§17, departure 2) has no parser here: it is M3b.14's.
4. **The read-back uses `CheckNamedProvider`,** where the plan's text says `CheckProvider`, which is the probe's and is refused in shipped files (§12, departure 2).
5. **`ErrIAMRefused` is mapped row by row,** 401, 403 and any other, not to one kind, and no kind is new.
6. **`enrolmentRetries` makes `ErrUnreadable` and `ErrUnsafeEnvironment` final,** where M3a's rounds retried them, since no IAM change turns them.
7. **One mark for the whole verification,** with each step's waits starting again at 5 s, where M3a's T1 to T4 shared rounds.
8. **The settle rule's endings are told apart.** `settleNextTry` returns the reason there is no next try; `settleStopped` and `settleExpired` are the two endings' types; and the wall clock keeps its monotonic reading.
9. **`farcast` links `devicekey` from M3b.6,** not from M3b.7 as the plan has it, because `enrolverify.go` imports it; the plan's M3b.6 lists that file in `custodyImporters`.
10. **kubetest gains `SetProvider` and `ProviderSpec`, with `HoldsFor`:** the way to store other shapes that §14 asked for, in its *What later steps take from it*.
11. **`LineError`'s closed sets** are 13 fields and 7 reasons: count and present are beyond the plan's words. The Swift copy mirrors them at M3b.12.
12. **The vector file's shape** is tags, absent, parse and check. It lives at `cli/testdata/coordinates/lines.json`, in Go only until M3b.12.
13. **The paste test sets the display name and `HoldsFor` at load,** since gcloudtest models neither. It fails if a provider holds intermediates, which gcloudtest keeps only as a count.

**Size.** The plan said about 400 product lines and 900 test lines. It is about 1,000 new product lines (`lines.go` 589, `settle.go` 126, `enrolverify.go` 286) and about 200 changed (kubetest about 125 net, `kinds.go` 41 net); and about 3,100 new test lines and about 650 changed.

### What later steps take from it

- **M3b.7:** `farcast` already links `devicekey`, and `TestNothingShippedImportsDevicekey` already lists `cli/enrolverify.go`; `cli/identity.go` joins `custodyImporters` beside it. *(2026-12-02, M3b.7: done: `custodyImporters`, which `TestNothingShippedImportsDevicekey` holds the importers to, lists `cli/identity.go` beside `cli/enrolverify.go`, and the custody scan classifies devicekey's new `RoleState` unwatched, since it stats one role's directories and opens no key (§19).)*
- **M3b.12:** it copies `lines.json` into Swift, with a minimal parser (N8), and adds it to `./check.sh`'s vector copy. In its Swift lockstep it decides whether a refused pasted line and a read-back that does not match what this device made get a kind of their own, or stay `internal`, as both are today, with `verifyEnrolment`'s input refusal. `internal` means anything else, not a farcast bug.
- **M3b.14:**
  - `install`'s line back and its `--coordinates` resume use `CheckSetupLine`, with `want` from the pending draw. Fallback 3's line, with no pool, is checked against a `want` with the pool and both providers "", even where it drew a pool. The line is not `GoogleMadeKey`'s last output: its console steps follow it.
  - `verifyEnrolment` returns only an error. So `install`, which then opens planck as the reader and later as the writer, exchanges once more per role in the process, unless M3b.14 changes the signature to hand the verified credentials on. That is accepted, or changed there. Nor does it record the settle deltas the M3b plan's walk step 2 expects (it drops the settle rule's count of tries); the same signature change, or the caller timing it from its mark, supplies them.
  - The console route's bare number needs a parser of its own there.
- **M3b.15:** `device coordinates` renders `DeviceCoordinates.Line()` from the record. A record with no pool, fallback 3's, is refused as `ErrInput`, so it checks for a pool first. `device known` calls `CheckDeviceLine` with the record's pool, where the plan says the device line's parser. A rehearsal's record has the region "rehearsal-local", which the region's shape refuses, so `device coordinates` cannot render a rehearsal's record unless the rehearsal gets a region-shaped name or keeps coordinates out of it.
- **M3b.16:** a new machine takes the `c1` line with `ParseDeviceCoordinates`, and its cluster from the last field, whatever it names the instance. `device add --role writer` passes the reader from `OpenForRead` and the writer from `AddRole`. `device renew` verifies with the staged anchors.
- **The display name,** for the operator: whether the read-back should accept one equal to the provider's ID, if the console requires a name, stays open.

### How it was checked

- **The build.** Three builders: the lines; the settle rule, kubetest and the kind; and `verifyEnrolment` with the paste test. Their 69 overlay mutants were all killed.
- **Review round 1.** Three reviewers, of security, correctness and the tests, each finding verified refute-first. They reported 11 findings, each held in part or whole, none important.
  - Defects, two: no test stopped the read-back on a final error, or on its context ending.
  - Nits, nine: among them the `ErrIAMRefused` case deciding the kind of any chain it was in, test messages quoting fixture values, two inaccurate comments and three weak test rows.

  All were fixed. A recheck held each fix with its mutant, and found three nits: one fixed, and two accepted. The shared `checkVector` helper prints committed vector values on a mismatch, and kubetest's rows name fixed literal provider IDs: committed fixed values, not drawn or real ones.
- **Round 2.** `CheckDeviceLine` was added. Three reviewers: the lines as a contract with later steps, and their completeness against the plan; the fakes' fidelity and adversarial inputs; and a sweep of 125 distinct overlay mutants, of which 91 were killed and 10 are equivalent. Each finding was verified refute-first. They reported 21 findings, each held in part or whole, none important.
  - Defects, three: the vectors Swift will copy held almost none of the `c1` and `d1` refusals; nothing pinned the retry of a call that kube's 30 s cap ended; and four `c1` fields could have become optional unnoticed.
  - The rest were nits, among them the `c1` line's missing cluster, decided and added (departure 2), and the two later-step notes above, on the verified credentials and the kinds.
- **Round 3.** Two fixers fixed all of them, with 82 mutants between them and the recheck's, and a recheck held each fix. The recheck's six surviving mutants, on the cluster's alphabet and length, a `c1` line one field short, a `d1` line one field long and a 31-character project on `c1`, are killed by rows and vectors added after it. Writing these records found seven refusals with no vector (the setup line's node-account shape and its two account absences, two account-duplicate pairs, and an empty `c1` or `d1` line); they were added, and `TestM3b6LineVectors` now holds the file to every refusal a parser or a check gives, which a dropped vector fails.
- **In all,** over 370 overlay mutants across the build and the three rounds. Every survivor that is not equivalent (12 are) is killed by a test added after it.
- **The gates:**
  - `gofmt` is clean; `go vet` is clean with and without `-tags integration,walk,realapi`; and `golangci-lint` reports no issue with `./check.sh`'s tags;
  - with `-race`, under a sandbox denying every network connection but loopback, `setupblock`, `gcloudtest`, `kube`, `kubetest`, `devicekey`, `execgate`, `rehearsal`, `config` and the whole `cli` package pass;
  - `./check.sh` passes on the dev Mac: the root module, sdk/go and the Apple client;
  - the vendored modules stay 31, and `vendor/`, `go.mod`, `go.sum` and `exec-allowlist.txt` are untouched.

### What is not verified

- **Google and Cloud Shell.** Nothing ran against Google or in Cloud Shell. Google's answers are modelled by kubetest and gcloudtest: among them STS's decision, by `HoldsFor`, and the order of the IAM API's `displayName`, `description` and `intermediateCas` [inf].
- **The region's and the cluster's shapes** are [inf]: every current Google region name, and every cluster name `install` makes, fit them.
- **The display name.** Whether Google omits an unset `displayName` from a provider's get is [inf]; `devicekey` refuses any `displayName` key. Whether the console requires a display name is [unverified].
- **The settle rule's bound** of 10 minutes is not verified against real propagation, though M3a's deltas fit inside it. Nor is it known whether STS answers a provider not yet applied with the handshake_failure or decrypt_error alert at all; if it does, they are retried.
- **The paste test's display name and `HoldsFor`** are set at load, not by a pasted block.

## 19. Amendments from M3b.7's build (2026-12-01 to 2026-12-02)

M3b.7, the seventh of the M3b plan's nineteen steps, was built 2026-12-01 to 2026-12-02, on top of M3b.6, and is the first M3b step wired into commands. One route-aware opener, `openRole` in the new `cli/identity.go`, gives every cluster client its credential by the route the instance's record names for the role. Every record now names its routes, and every command refuses a record that names none. On the certificate route the reader opens from this machine's identity store and reads as the federated reader; the writer, and every Google API call the installer's key would make, refuse until later steps. Certificate-route records are made only by test fixtures until M3b.14, so for an operator three things change: records name their routes; a record an earlier farcast wrote is refused, not upgraded, since no persistent instance exists; and a blank installer key's refusal reads differently. Nothing ran against Google, a cluster or Cloud Shell for it, and nothing was walked: every test is offline, over kubetest's loopback fakes, under a network guard. Nothing had been committed when this section was written. The reviews', the mutants' and the fixes' reports were working files in a scratch directory, and are not kept.

### What landed

- **The role opener,** `cli/identity.go`, new, 634 lines: `openRole(clusterRef, purpose)` and `openRoleAt`, the one opener. It replaces `readerCredential` and `writerCredential` as `openCluster`'s step 4; both names stay, as thin wrappers that the walk-tagged files call. Its purposes are read, plan, verify, write and state, the last for the stat-only gate (departure 4). Before anything else it refuses a record that names no identity route, or whose identity config refuses (below). Per route:
  - **the writer** on `google_made_key`: the installer's key from `credentials.yaml`, as before. Every other route is refused: the certificate route with "instance %q's writer on the certificate route opens from M3b.8", the plan's §4 words; the uploaded-key route with "… opens from M3b.17"; the public-key route with "… opens from M3b.18"; none, or no writer entry, with "instance %q's record names no writer on this machine"; and any other with "… is not one farcast opens". The writer's refusals say nothing of what was sent, because under `--confirm` `storage key pin`, `storage key rotate` and `run`'s fetch plan make the reader's reads first (departure 10); *(2026-12-04, M3b.8: the certificate route's writer now opens after consent, in `certificateWriterCredential`, and this refusal is gone; the uploaded-key and public-key refusals stand; none, or no writer entry, is now "instance %q's record names no writer on this machine; 'farcast device add %s --role writer' adds it, from M3b.16"; and a writer asked for with no consent is refused first, kind `internal` (§20).)*
  - **the reader** on `uploaded_key`: `reader.key`, as before, its texts byte-identical. On none, as before, "instance %q has no reader identity; run 'farcast reader init %s'"; on the public-key route "… opens from M3b.18; nothing was sent"; on any other "… is not one farcast opens; nothing was sent";
  - **the reader on the certificate route,** in this order: `config.CheckedIdentity`; a reader block recorded, which holds the grant; its email equal to `config.ServiceAccountEmail` of the record's reader account and project; `GrantedAt`, or `Verifying` for `reader grant`'s own check; `kube.Audience` of the project's number, the pool and the reader's provider; the instance's identity directory; the cache; the federation (the seam `newFederation`, by default `kube.NewFederation`); the store (the seam `identityOpener`, by default `devicekey.Open`) and `OpenForRead`, which may renew the reader's leaf in `identity/reader/` (the plan's N10); `kube.NewClientIdentity` of the leaf and its signer; and `kube.NewFederatedCredential` at that audience, impersonating the reader's account.
- **One federated credential per role per process** (D5.1): a cache keyed by the identity directory and the role, under one mutex, for the certificate route only. Refusals are not cached, and the record's checks run before the cache is looked up. The key routes mint per client, as before.
- **What it returns:** the `kube.Credential` alone. The plan's `*kube.RoleTokens` comes with M3b.9, which first needs Google token sources (departure 1).
- **Its errors.** devicekey's and config's texts are never returned, since they carry absolute paths. `identityStoreRefused` refuses them again in fixed words naming the instance, the role and the step (the identity directory, the store, or the role's keys):
  - `ErrNoRole`, `ErrUnsafeMode`, `ErrInconsistent`, `ErrRenewalInterrupted`, a missing file, `fs.ErrPermission`, a renewal's write refused for want of permission among them, and `config.ErrUnsafePath` are `credential_missing`;
  - `ErrAnchorExpired` is a new cli sentinel, `errCredentialRefused`, of kind `credential_refused` until M3b.12 gives it a kind of its own;
  - `ErrNoConsent` and anything else are `internal`.

  They are mapped in `identity.go`, not in `clusterKind`, which the store's errors never reach (departure 6). kube's refusals keep their words and kinds.
- **The seams** `identityOpener` and `newFederation` are refused in tests (`refusingdefaults_test.go`), and only test code reaches `kube.NewLoopbackFederation`.
- **config** (`config/identity.go`): `(*Identity).RouteOf(role) (Route, bool)`, nil-safe, the role matched exactly; and `SetRoute(role, route)`, which upserts a role's route and drops its provider and anchor, since a fallback route carries the route alone. The record's field set is unchanged.
- **devicekey:** a stat-only `(*Store).RoleState(r Role) error`, in `store.go`: the store's open and the role check `OpenForRead` makes, for r alone. It is nil when r is present, `ErrNoRole` when it is absent, and `ErrRenewalInterrupted` only for r's own interrupted renewal; it opens no key and reads no file. The custody scan classifies it unwatched, with its reason, and `custodyImporters` lists `cli/identity.go` beside `cli/enrolverify.go`. cli's view of the store is `RoleState` and `OpenForRead`, with no writer opener and no `Roles` (departure 5). *(2026-12-04, M3b.8: cli's view now also holds `OpenForWrite`, reached only after a command's consent, and asks `RoleState` for the writer too, before a question (`writerReadyHere`); `custodyCallers` lists `GiveConsent` in `writerConsent` and `OpenForWrite` in `certificateWriterCredential` (§20).)*
- **The reader's state without opening a key,** for `instances` and the plans' gates. On the certificate route it is the store's open and `RoleState(Reader)` alone, never `OpenForRead` (`certificateReaderState`):
  - no reader role is `key_missing`; with the role present the state is `not_granted` or `granted`, from `GrantedAt`;
  - an unsafe or unreadable store is `credential_missing`, in fixed words, which `instances` shows as `record_unreadable`, as it shows any reader state it cannot tell;
  - a writer's interrupted renewal does not block the reader: the gate and `openRole` judge the reader role alone;
  - a reader on the public-key route, or on any route `openRole` refuses but none, is refused in `openRole`'s words.

  The five state words do not change, so Swift does not move.
- **Every record names its routes.**
  - `install` writes the writer on `google_made_key` and the reader on none.
  - `reader init` and `reader record` set the reader to `uploaded_key`, through `SetRoute`. Before they write anything they refuse a reader on any route but none and `uploaded_key`, each as `credential_missing` (departure 14): on the certificate route "instance %q's reader is on the certificate route; reader init makes an uploaded key, the fallback route; nothing was changed", and `reader record`'s own words; on any other route, in that route's words. The same check inside the record's update refuses a route another command changed while the command ran.
  - The rehearsal's layout writes the reader on `uploaded_key` and the writer on `google_made_key`, and refuses a rehearsal made before M3b.7: "this rehearsal was made before ADR 0024 M3b.7 named its record's identity routes; start a new one in a new directory".
  - In the tests, the plan's one fixture helper is `setTestRoutes`, in `m3b7fixture_test.go`, beside the existing root fixtures, which gained routes (departure 2).
- **A record with no route is refused.** `checkRecordIdentity(name, meta)` runs in every command that loads a record: in `recordNamed` and beside it, in `openCluster`'s step 1 and in `openRoleAt` (departure 7). A record that names no identity route, or whose identity `config.CheckedIdentity` refuses, is `credential_missing`, quoting the name the operator gave, never the record's own name field:
  - "instance %q's record names no identity route; a farcast before M3b.7 wrote it, and that is not supported; nothing was sent", where the plan's §4 had "before M3b", since a farcast from M3b.1 to M3b.6 writes such a record too (departure 10); *(2026-12-04, M3b.8: it no longer ends "; nothing was sent", for either role, since `recordNamed` also runs on a record read again after writes (§20, departure 52).)*
  - or "instance %q's record of its identity is refused (…); nothing was sent", with config's words, which name the field. *(2026-12-04, M3b.8: nor does this one (§20, departure 52).)*

  `instances` lists such a record by its entry's error, kind `credential_missing`. `world` refuses it in all five sections, spend before its kernel check, and dials nothing (departure 8). keeper's cross-instance scans fail closed on it (departure 9). The reader commands check the name first, `recordNamed` before the reader's own checks. The check is not in `config.LoadInstanceMetadata`, which the record's own writers use.
- **The installer's key for a writer on `google_made_key` alone.** It is read for a Google API call only when the record's writer is on that route, at both layers, before `credentials.yaml` is read, so this machine never acts as a writer its own record says it is not (departure 11):
  - in cli, `googleAPIRefused`, called by `loadGoogleKey` (the plans' registry, project-number and IAM reads, the deployer's registry ensure, reconnect's among them, the push grant and the bucket grants), by `release`, by the package's `ensureRegistry` (`toolchain`) and by `storageRefused` (every storage and secret command);
  - in package `storage`, `storage.Open`: `ErrCertificateRoute` for the certificate route, and `ErrWriterRoute` for every other route but `google_made_key` and for a record with no identity, both of kind `credential_missing`.

  The texts: on the certificate route "instance %q's Google API calls on the certificate route are not made before M3b.9; the installer's key was not read", which storage's equals, through "instance %q's %w"; on the uploaded-key route "… are not made before M3b.17 …"; on the public-key route "… are not made before M3b.18 …"; on none, or with no writer, "instance %q's record names no writer on this machine, so its Google API calls are not made with the installer's key; the installer's key was not read"; and on any other route "… are not ones farcast makes …". The plan's §4 had "… from M3b.9". "Not made before M3b.9" is true on every path: the registry's and planck's writes come as the writer at M3b.9, storage's, the secrets' and `release`'s at M3b.10, and the plans' and storage's reads as the reader at M3b.11 (D5; departure 10).
- **The blank installer key's refusal** (`loadInstallerKey`, now reached only on `google_made_key`) is "instance %q's record names a Google-made key for its writer, and credentials.yaml holds none (a blank key, Application Default Credentials), which farcast does not use". It no longer tells the operator to release the instance, which names a command that refuses (§13), and it claims nothing of what was sent, since it is reached after a plan's reads.
- **The plans.** Under `--plan` and `--confirm`, `kernel deploy`, `storage deploy`, `build` and `run`'s deploy plan read the cluster as the reader, on the certificate route the federated reader; their reads with the installer's key are then refused unless the writer is on `google_made_key`. `storage key pin` and `storage key rotate` recompute their plans as the reader, and under `--confirm` stop at the writer's M3b.8 refusal. *(2026-12-04, M3b.8: under `--confirm` they now go on: the writer opens after the comparison, on the certificate route as the federated writer, and the pin's and the rotation's checks and writes follow. `run --confirm` on a record whose writer is not on `google_made_key` is refused in `googleAPIRefused`'s words before anything is opened, with no fetch applied, and `kernel deploy`, `storage deploy` and `build` are refused so in every run but `--plan` and `--confirm` (§20).)*
- **The remedies of the reader's own flow** are keyed on whether this machine opens the writer, which it does on `google_made_key` alone (`writerOpensHere`) (departure 12). Where it does not, they say what the command does and when (`writerStep`): " from M3b.8, when the writer on the certificate route opens"; M3b.17 for the uploaded-key route; M3b.18 for the public-key route; and for none, "; it opens the instance's writer, and this machine's record names none". They are: *(2026-12-04, M3b.8: `writerOpensHere` now holds on the certificate route too, and `writerStep`'s certificate clause is gone, so there these remedies read as on `google_made_key`; its none clause now ends "; 'farcast device add %s --role writer' adds it, from M3b.16" (§20).)*
  - `grantRemedy`: `openRole`'s refusal of a reader not yet verified, and `readerRemedy`'s last steps;
  - the plan gates' and `run`'s clause offering a run in a terminal, dropped where the writer does not open here; *(2026-12-04, M3b.8: replaced by `readerGateClause`: ", or run it with --yes" where a `--yes` run gets past the gate, ", or run it with --yes or in a terminal" where, besides, the refused run was `--plan` or `--confirm` on a record that names no reader route, and nothing otherwise (§20).)*
  - the RBAC 403's "'farcast reader grant %s' binds the reader again", and the ServiceAccount read's "'farcast reader grant %s' adds that read";
  - `kernel meter` for a namespace the reader cannot read, in `world` and in `run`;
  - `reader grant`'s own refusal with no terminal, "'farcast reader grant %s' verifies the reader" and the step;
  - and `meteredReaderNote`'s warning.

  On the certificate route `key_missing` names no command: "this machine holds no reader keys for it on the certificate route; they are made when this machine is enrolled, from M3b.14 and M3b.16", or, with no reader block, "its reader on the certificate route is not recorded on this machine; this machine's enrolment records it, from M3b.14".
- **`reader grant`** refuses a reader on a route `openRole` refuses (the public-key route, the Google-made-key route and any other) in `openRole`'s words, before anything is opened. On the certificate route its refusals (the read failing, the propagation timeout, a reader that is not read-only, and one withdrawn) name "the reader account the record names", though the 401 or 403 the propagation timeout wraps keeps the API server's message, which for an RBAC 403 names the email (M3b.12). Its plan's reader fact, its prompt and its result keep the email on every route, because the RBAC binding the operator consents to names that account and the plan's digest covers it (a decision; departure 15). On the certificate route it stops at the writer's M3b.8 refusal. *(2026-12-04, M3b.8: it no longer stops there: after consent it applies the reader's RBAC as the federated writer (§20).)*
- **`release`** reports a reader on the certificate route, in human and JSON form, as "instance %q's reader on the certificate route, with its account, its pool and its providers, stays in Google; release prints their teardown from M3b.13", with no ID and no email.
- **The kinds.** No kind is new: `errCredentialRefused` is `credential_refused`, and `storage.ErrCertificateRoute` and `storage.ErrWriterRoute` are `credential_missing`.
- **`world`.** On the certificate route a refresh makes an mTLS exchange at Google's STS presenting the reader's leaf, then IAM Credentials' `generateAccessToken`, then the API server's reads. Opening the reader may renew its leaf in this machine's identity store, which changes nothing in the cloud or the cluster (N10). Its help says so, and that a refused record is refused in every section, the seal skipped where no keyholder is deployed, with nothing dialled. `scrubMessage` now also replaces:
  - the record's identity values, as they are written: the pool, the three accounts, the condition's title and every provider;
  - the project's number, only where no digit stands beside it, the second hex digit of one `%XX` escape not counting as one;
  - a Workload Identity principal's subject, the role ID, which the record does not hold, found by its place after the pool, with the principal's separators in their literal, percent-encoded at any depth, JSON-escaped and any-case forms (departure 13).

  Its limits: a composition, a JSON-escaped principal that is then percent-encoded, is not matched, and the identity values are replaced case-sensitively.
- **Help texts** changed: `world`; the `--plan` flag's text (`planUsage`); `build`, `kernel deploy`, `storage deploy` and `run`, which state the reader's mTLS exchange on the certificate route, and that unless the writer is on the Google-made-key route the plan's reads with the installer's key are refused once the cluster is read, on the certificate route until M3b.11, when the reader makes them; `storage key pin` and `storage key rotate`, whose `--plan` help states the reader's mTLS exchange on the certificate route and that opening the reader may renew its leaf in this machine's identity store; and `instances`, a record a farcast before M3b.7 wrote. *(2026-12-04, M3b.8: their help now also says that, unless the writer is on the Google-made-key route, every run but `--plan` and `--confirm` of `build`, `kernel deploy` and `storage deploy`, and every run but `--plan` of `run`, is refused before anything is opened; the sentence above still stands for the first three, and `run`'s, which said its plan's reads were refused having read the cluster, was reworded (§20, departure 20).)*
- **kube and devicekey** change comments only, apart from `RoleState`. kube's `doc.go` now says that the identity path is wired from M3b.7 into cli's role opener, and `federated.go` that the identity path's files run nothing at package initialisation, so linking them, as `cli/identity.go` does, leaves what `farcast` does at start-up unchanged.

### Where it departs from the plan

1. **`openRole` returns the `kube.Credential` alone.** The plan's `*kube.RoleTokens` comes with M3b.9, which first needs Google token sources.
2. **The fixture helper is `setTestRoutes`,** beside the existing root fixtures, which gained routes, not one `writeTestInstance(t, routes)` that replaces them.
3. **The R5 tests are new functions,** `TestWorldNeverOpensAWriterCredentialOnTheCertificateRoute`, `TestReadCommandsPresentOnlyTheReaderTokenOnTheCertificateRoute` and `TestPlansOpenOnlyTheReaderKeys`, not gains to `TestWorldNeverOpensAWriterCredential` and `TestReadCommandsPresentOnlyTheReaderToken`.
4. **A fifth purpose, state,** for the stat-only gate. The plan listed read, plan, verify and write.
5. **devicekey gains `RoleState`,** stat-only and unwatched, so the gate judges the reader role alone, as `OpenForRead` does. The plan had the gate use `Open` and `Roles`.
6. **devicekey's errors are mapped to kinds in `identity.go`** (`identityStoreRefused`), not by `clusterKind` with `errors.Is`, because the store's errors never reach `clusterKind`. A renewal's write refused for want of permission is `credential_missing`.
7. **The record check** sits in `recordNamed` and beside it (`checkRecordIdentity`), in `openCluster`'s step 1 and in `openRoleAt`. It quotes the name given, and it is not in `LoadInstanceMetadata`.
8. **`world` refuses an identity-refused record in every section** and dials nothing. The plan said nothing of its tunnel sections.
9. **keeper's scans fail closed** on such a record.
10. **The plan's §4 words changed in three places:** "a farcast before M3b.7 wrote it", not "before M3b"; "are not made before M3b.9; the installer's key was not read", not "… from M3b.9"; and the writer's refusals drop "nothing was sent".
11. **The rule for the installer's key covers every writer route but `google_made_key`,** at both layers, where the plan named the certificate route alone.
12. **The remedies of the reader's own flow are keyed on the writer's route.** The writer workflows' remedies are left to M3b.8 to M3b.11 (below). *(2026-12-04, M3b.8: it keyed those that name `storage key pin` or `storage key rotate` as a step on the writer's route; the others are left to M3b.9 to M3b.11 (§20).)*
13. **A role ID cannot be found from the record alone,** so `scrubMessage` takes it by its place in a principal.
14. **`reader init` and `reader record` refuse a reader on any route but none and `uploaded_key`,** where the plan named the certificate route.
15. **`reader grant`'s own words name no email on the certificate route;** an RBAC 403 its propagation timeout wraps still does (M3b.12), and its plan fact, prompt and result keep the email, by decision.

**Size.** The plan said about 600 product lines and 1,300 test lines, with fixture churn. It is about 1,660 product lines: `identity.go`'s 634, new, and about 1,030 added and 270 removed across 39 files: 32 cli files, config, devicekey's `store.go` (`RoleState`) and `doc.go`, `storage.Open`, the rehearsal's layout, and comments in kube's `doc.go` and `federated.go`. And it is about 7,500 new test lines in 11 files (cli's `m3b7*_test.go`, `storage/m3b7route_test.go`, `rehearsal/m3b7routes_test.go` and `devicekey/m3b7rolestate_test.go`), and about 330 changed lines in 22 tracked test files. No testdata vector and no Swift file changed.

### What later steps take from it

- **M3b.8:** the writer on the certificate route, after consent, and the plan fact `identity_route`. *(2026-12-04, M3b.8: done, 2026-12-02 to 2026-12-04, offline: the writer opens only after consent on every route, as the federated writer on the certificate route, and `identity_route` names the writer's route alone (§20).)*
- **M3b.8 to M3b.11:** the writer workflows' remedies, named on a record whose writer this machine does not open, are left as they were (departure 12): *(2026-12-04, M3b.8: reached in part: M3b.8 keyed on the writer's route those that name `storage key pin` or `storage key rotate` as a step; the rest, which name a command that also calls Google, are left to M3b.9 to M3b.11 (§20).)*
  - "run 'farcast kernel deploy'": `kernel meter`, `kernel confirm`, `build`'s and `run`'s kernel check, and `world`'s, `costs`' and `usage`'s `kernel_absent` and their prose;
  - "run 'farcast connect' first": `kernel deploy`, `storage deploy`, `redeploy`, `toolchain`, `connect --status`, `build`, `run`, `world`'s tunnel sections, `usage`'s network half and the keyholder commands;
  - the registry refusals' "run the command interactively or with --yes", and `msgNoRegistryRecorded`;
  - `connect`'s "run 'farcast redeploy'", and "'farcast release' and reinstall";
  - "run 'farcast storage deploy'": `storage state`, `unseal` and `key pin`;
  - the lost-keeper and rotation remedies naming `storage key pin` and `rekey`, and the pin notes. *(2026-12-04, M3b.8: keyed on the writer's route where they name `storage key pin` or `storage key rotate` as a step, the pin notes among them; those that name `rekey` are left (§20).)*

  Such a record is made only by a fixture or a hand edit until M3b.14. Each of those commands works on the certificate route from M3b.8 if it calls the cluster alone, and from M3b.9 to M3b.11 if it also calls Google; those steps rewrite these paths. Also left, and older than M3b.7: "instance %q records no cluster endpoint; 'farcast install' records one", though `install` refuses a name already recorded. *(2026-12-04, M3b.8: done for the commands that write the cluster alone, whose writer now opens on such a record after consent: `kernel meter`, `kernel confirm`, `reader grant`, `git-credential set` and `rm`, `storage key pin`, and `storage key rotate`; the remedies that name the last two as a step are keyed on the writer's route. Those that also call Google are refused in `googleAPIRefused`'s words until M3b.9 to M3b.11 (§20).)*
- **M3b.9:** `openRole`'s `*kube.RoleTokens` return, once Google token sources exist (departure 1).
- **M3b.12:**
  - Swift's `ProblemText` offers the reader-setup steps for `credential_missing` on any section, and so now also on the network and seal sections and the instance entry for an identity-refused record, where `reader init` and `reader record` refuse.
  - Settings' reader-state steps, on macOS, meet the same gap. `instances` reports `key_missing` and `not_granted` for a reader on the certificate route, which only test fixtures make until M3b.14; for `key_missing` Settings names `farcast reader init --rotate`, which refuses that route, and for `not_granted` `farcast reader grant`, which stops at the writer's M3b.8 refusal where the writer is on the certificate route too. *(2026-12-04, M3b.8: `reader grant` no longer stops there; on a machine that holds no writer keys it refuses before its question, with "'farcast device add %s --role writer' adds it, from M3b.16", a command not built (§20).)*
  - A Kubernetes RBAC 403 keeps the API server's own message, which names the user by email, so on the certificate route the reader account's email reaches the errors of `ps`, `logs`, `costs`, `usage` and `reader grant`; `world`'s document scrubs it.
  - `scrubMessage` replaces the identity values case-sensitively.
  - An expired anchor gets its own kind in place of `credential_refused`.
- **M3b.13:** `release` prints the teardown of a certificate-route reader's account, pool and providers, which it now only names.
- **M3b.14:** `install` makes the first certificate-route records; until then only test fixtures do.
- **M3b.17 and M3b.18:** the writer on the uploaded-key route, and both roles on the public-key route, which `openRole` refuses, naming those steps.
- **No migration.** No persistent instance exists, so a record an earlier farcast wrote is refused, not upgraded.
- **For the operator,** unchanged: whether the read-back accepts a display name equal to the provider's ID if the console requires a name (by default it refuses any); §9's question 13, the marks; and X2, the ACL check's enforcement, before M3b.14.

### How it was checked

- **R5,** the plan's row for a read command or a plan that opens a writer key, exchanges the writer leaf or impersonates the writer (departure 3): `TestWorldNeverOpensAWriterCredentialOnTheCertificateRoute`; `TestReadCommandsPresentOnlyTheReaderTokenOnTheCertificateRoute`, over `world`, `ps`, `costs`, `usage` and `logs`; and `TestPlansOpenOnlyTheReaderKeys`, over `kernel deploy`, `storage deploy`, `storage key pin`, `storage key rotate`, `build` and `run`'s deploy plan, under `--plan` and `--confirm`. In each, the store seam's log holds only the reader's calls: its open and `OpenForRead`, and, for the plans and for the `instances` run the world test makes first, the open and `RoleState` that tell the reader's state. The fake federation saw no writer audience and no writer account, `identity/writer/` at mode 000 is never read, and `credentials.yaml` is never read on the certificate route.
- **The texts on the fallback routes.** On a record whose writer is on `google_made_key` and whose reader is on `uploaded_key` or none, two probes, of 218 and 185 texts, the remedies among them, found them unchanged by the third and fourth fix rounds: each compared the texts before and after its own round, not with M3b.6's. That they equal M3b.6's rests on the existing tests that pin them, which pass with routes added to their fixtures [unverified beyond those pins].
- **Reviews.** Four read-only review rounds, each finding verified refute-first, and four fix rounds. No review found a security property broken.
- **Mutants.** Over 400 overlay mutants and pre-fix overlays ran across the build and the reviews. Every survivor that is not equivalent is killed by a test added after it.
- **The gates:**
  - `go vet` passes with and without `-tags integration,walk,realapi`, and `golangci-lint` reports no issue;
  - with `-race`, under a network guard, every affected package passes: `cli`, `config`, `devicekey`, `kube`, `kubetest`, `rehearsal`, `setupblock` and `storage`;
  - `./check.sh` passed on the dev Mac on 2026-12-02: the root module, sdk/go and the Apple client. The vendored modules stay 31, and the Swift vectors decode Go's byte for byte.

### What is not verified

- **Google, a cluster and Cloud Shell.** Nothing ran against them for M3b.7, and nothing was walked. `openRole`'s federated reader ran over kubetest's loopback fakes alone, so STS's, IAM Credentials' and the API server's answers to it are modelled, as §14 records.
- **The certificate route for an operator.** Its records are made only by test fixtures until M3b.14, so no operator's command has opened a federated reader. On such a record the writer workflows' remedies still name commands that refuse until M3b.8 to M3b.11. *(2026-12-04, M3b.8: nor has any opened a federated writer. Those that write the cluster alone now open the writer on such a record after consent; those that also call Google are refused until M3b.9 to M3b.11, and their remedies are left as they were (§20).)*
- **`scrubMessage`'s limits.** A JSON-escaped principal that is then percent-encoded keeps its subject; identity values are replaced as written, case-sensitively; and before the project's number only one `%XX` escape is undone, so a number after a twice-escaped one is kept.
- **The RBAC 403's email.** On the certificate route a Kubernetes RBAC 403 carries the reader account's email, in the API server's own message, into the errors of `ps`, `logs`, `costs`, `usage` and `reader grant`; `world`'s document scrubs it (M3b.12).

## 20. Amendments from M3b.8's build (2026-12-02 to 2026-12-04)

M3b.8, the eighth of the M3b plan's nineteen steps, "consent, then the writer (cluster)", was built 2026-12-02 to 2026-12-04, on top of M3b.7. Each of the 13 commands that write to a cluster (`connect`, `redeploy`, `build`, `run`, `kernel deploy`, `storage deploy`, `storage key pin`, `storage key rotate`, `git-credential set` and `rm`, `reader grant`, `kernel meter` and `kernel confirm`) now opens its writer only after the command's consent, on every route: `--confirm` once the recomputed plan matched, a terminal's yes, or `--yes`. One helper, `writerConsent`, is the only `devicekey.GiveConsent` site, and `openRole` refuses a writer asked for with no consent before anything of it is opened. On the certificate route the writer now opens: this machine's writer keys, through `OpenForWrite`, which may renew the writer's leaf, and only after consent; then an mTLS exchange at Google's STS and an impersonation of the writer's account, so cluster writes run as the federated writer. Every command that also calls Google is still refused on that route, before anything of the writer opens, until M3b.9 to M3b.11. In a terminal, a command whose plan reads the cluster now reads it as the instance's reader before it asks (the M3b plan's N1, at its default), or, on a record that names no reader route, shows a summary from the record and this machine's files, says the cluster was not read, asks, and reads as the writer after the yes. Every plan of the 13 commands that is not blocked carries a new fact, `identity_route`, the writer's route. Certificate-route records are made only by test fixtures until M3b.14, so for an operator, on the records `install` and `reader init` write, whose writer is on `google_made_key`, what changes is the order, the questions, the refusals with no terminal, the plans' facts and digests, and several texts. Nothing ran against Google, a cluster or Cloud Shell for it, and nothing was walked: every test is offline, over kubetest's loopback fakes and the fake federation, under a network guard. Nothing had been committed when this section was written. The reviews', the mutants' and the fixes' reports were working files in a scratch directory, and are not kept.

### What landed

- **Consent modes** (`consent.go`). `consentNone` is split into `consentAsk`, the zero value (no `--plan`, `--confirm` or `--yes`), and `consentYes` (`--yes`); `consentPlan` and `consentConfirm` are unchanged, and `planAnswer(m)` is either of them. Every use of `consentNone` was reassigned by what it meant. A change found after the plan (`changedAfterPlan`) is `plan_changed` ending in `msgPlanAgain` under `--confirm`, `plan_changed` ending in "run the command again to review the new plan" (`msgAskAgain`) in an interactive run, and `internal`, the message alone, under `--yes`; `answeredIn` gives a plan the writer made after an interactive yes `--yes`'s treatment. `kernel meter` and `kernel confirm` take `--yes` as their consent, where it was unused.
- **`writerConsent(m, answered)`** (`identity.go`), the one `GiveConsent` site: `--confirm`, called only after the comparison, is `ConsentConfirmed`; a terminal's yes `ConsentAnswered`; `--yes` `ConsentYes`; anything else no consent. `clusterRef.Consent` carries it to `openRole`. It maps the mode only, and `--yes`'s limits stay in each command's own refusals: `reader grant`, `git-credential set` and `rm` and `storage deploy --grant-bucket` refuse `--yes` before anything is opened; `run` at the spending limit refuses after the writer has applied and read the fetch Job and computed the deploy plan, before any deploy write; and `--embedded`'s skew refusal comes after the plan's reads, before anything is pushed or written. "`--yes` never selects fallback 3" (D7; §9's question 24) is read as `install`'s choice of route, M3b.14's: opening under `--yes` a writer the record already names on `google_made_key` widens nothing, as `devicekey/custody.go`'s comment now says.
- **The writer, per route** (`openRoleAt`). A writer with no consent is refused first, after only the record's nil and role checks: "instance %q's writer was asked for before the command's consent; nothing of it was opened", kind `internal`, wrapping `devicekey.ErrNoConsent`, since such a request is farcast's bug. Through `openCluster`, the endpoint, name, record and `cluster-ca.crt` checks (`clusterEndpoint`, its steps 1 to 3) come before it. Then:
  - on `google_made_key`, `installerKeyCredential`, which reads `credentials.yaml` only now; a test-only hook, `installerKeyRead`, nil in production, is told of each open before the file is read;
  - on the certificate route, `certificateWriterCredential`, in this order: `config.CheckedIdentity`; the writer account's email; `kube.Audience` of the project's number, the pool and the writer's provider; the identity directory; the role cache's lock and the cache, keyed by the directory and the role; `newFederation()`, so the environment is checked before any key is opened; `identityOpener`; `OpenForWrite(consent, crypto/rand, now)`, which may renew the writer's leaf in `identity/writer/`, and only now; and `kube.NewFederatedCredential`, impersonating the writer's account. It is cached beside the reader's, once per role per identity store per process;
  - on any other route, `writerRouteRefused`, `credential_missing`: "… opens from M3b.17" on the uploaded-key route, "… opens from M3b.18" on the public-key route, "instance %q's record names no writer on this machine; 'farcast device add %s --role writer' adds it, from M3b.16" on none or with no writer entry, and "… is not one farcast opens" on any other.

  `msgWriterFromM3b8` is gone. The writer's identity-store refusals carry no "; nothing was sent", and its `ErrNoRole` reads "this machine holds no keys for the role; 'farcast device add %s --role writer' adds it, from M3b.16"; the reader's are unchanged. The walk-tagged `walkcluster_test.go` gives its writer `writerConsent(consentYes, true)`.
- **Whether this machine opens the writer.** `writerOpensHere` holds on the certificate route too, and reads the record only. `writerStep`'s certificate clause is gone, and its none clause now ends in the device add remedy, so on the certificate route the reader flow's remedies (§19) read as on `google_made_key`. `writerReadyHere` refuses, before a command's question, a writer whose yes this machine could not carry out, by checking, in its order and words, what the writer's open checks, and opening nothing of the writer:
  1. `clusterEndpoint`: a record with no endpoint, a name the writer refuses, a record `checkRecordIdentity` refuses, a `cluster-ca.crt` that exists and cannot be read, and an endpoint `kube.ParseEndpoint` refuses (`endpoint_refused` for the endpoint and the CA, `credential_missing` for the record);
  2. `writerRouteRefused`;
  3. the writer's key, by a stat: on `google_made_key` the new `config.Dir.InstanceCredentialsExist`, which never opens `credentials.yaml`; on the certificate route the identity store, opened for the state, and `RoleState(Writer)`, which opens no key.

  It reads the record and the public `cluster-ca.crt` only, sends nothing, caches nothing and takes no lock. A key present and unusable (a `credentials.yaml` that cannot be read, does not parse or holds a blank key; writer keys that do not hold together; an expired anchor) is found only after the yes. It runs in no `--plan` or `--confirm` run: in `kernel meter` and `kernel confirm` (but for a report, a no-op or an empty window), `storage key pin`, and `storage key rotate` with a keyholder deployed, in every other run, `--yes` included; in `reader grant` and `git-credential` before the question, or before their refusal with no terminal; at the top of the interactive paths of `kernel deploy`, `storage deploy`, `build`, `run` and `connect`; and in `redeploy` with a terminal or without, before the registry is read or ensured. The state purpose now covers either role.
- **The openers and the comparison** (`fatline.go`). `readyWriter`, `openReady`, `openReadyAt` and `openConfirmed` set the consent on the writer's `clusterRef`. The cluster comparison, `confirmedCluster`, refuses "instance %q's cluster is not the one its plan read: farcast-system's uid is %s, not %s; nothing was written" as `plan_changed` ending in `msgPlanAgain` under `--confirm`, or in `msgAskAgain` in an interactive run, and as `internal`, that head alone, otherwise. `preflightUID` now says "read the instance's cluster as its writer". `registryForPlan` ensures a registry the record does not name only under `--yes` or in a terminal.
- **Who read.** `planRead` and the plans' reads are keyed on the identity that made the read, not on the mode: the reader under `--plan`, `--confirm` and an interactive run with a verified reader; the writer under `--yes` and, after the yes, on the summary path. `readServiceAccountUID`'s RBAC branches apply only to the reader's reads, and `build` reads farcast-system's uid through its reader whenever it reads as the reader.
- **The plan fact `identity_route`** (`plan.TypeIdentityRoute`, `plan.IdentityRouteFact`): the writer's route as config names it, and only the writer's, since the consent a plan gives is to the writer; the reader's route is the documents', from M3b.12 (departure 8). `withIdentityRoute` inserts it after a command's own facts and before its trailing notices, as the last step of every plan of the 13 commands, and returns a blocked plan unchanged: `build`; `connect`'s first deploy, resume and reconnect; `redeploy`; `run`'s fetch plan, before its digest, and its deploy plan; `kernel deploy`; `kernel meter`, its no-op included; `kernel confirm`, its empty window included; `storage deploy`; `storage key pin`; `storage key rotate`; `reader grant`; and `git-credential set` and `rm`. Its text: on `google_made_key` "the writer: google_made_key, the installer's key in credentials.yaml (fallback 3); Google made this key; it does not expire"; on the certificate route "the writer: certificate, this machine's writer certificate"; on none, a line naming the device add remedy. The plan's fact types go from 19 to 20. The 16 plan vectors were regenerated once: each of the 15 plans gains the fact, with the writer on `google_made_key`, and a new digest; `run_deploy.json` binds `run_fetch.json`'s new digest; and `error_plan_changed.json` embeds `kernel_confirm.json`'s. No other vector changed, and the plan vectors are not copied into Swift.
- **The order at every writing site: the plan, then the question, then the writer.** `--plan` is unchanged. `--confirm` recomputes and compares, then opens the writer (`ConsentConfirmed`), then makes `--confirm`'s checks (the uid comparison, `checkPlannedPin`, `pinOnce`), then writes. `--yes` opens the writer at the start (`ConsentYes`) where the plan reads the cluster, or where the command opened it before. In a terminal:
  - **A command whose plan reads the cluster** (`kernel deploy`, `storage deploy`, `build`, `run`'s deploy plan, `storage key pin`, and `storage key rotate` with a keyholder deployed):
    - with a reader route whose reader `reader grant` verified, it reads its plan as the reader, as `--plan` does; ensures, in `kernel deploy` and `storage deploy`, a registry the record does not name; prints its usual lines, with no digest and no confirm line; refuses a blocked plan; asks; and then opens the writer (`ConsentAnswered`), which must reach the farcast-system the plan read, and carries out the plan's decisions as `--confirm` does (`checkPlannedPin`, `pinOnce`, the rotation's waits and its listed pins). `inAskWords` turns a `plan_changed` that ends in `msgPlanAgain` into one that ends in `msgAskAgain`;
    - with a reader route whose reader is not verified (none, `key_missing`, `not_uploaded` or `not_granted`), it is refused before any key or client is opened, `credential_missing`: "'farcast %s' reads the cluster as instance %q's reader before it asks, and that reader's state is %s; %s%s" (`run`'s: "… computes the deploy plan as instance %q's reader before it asks …"). A reader on a route `openRole` refuses is refused in `openRole`'s words. `storage key rotate` is the exception (below);
    - on a record that names no reader route (the summary path; `install`'s record), it prints what it will do from the record and this machine's files, then the writer's line, then "instance %q has no reader route, so the cluster was not read; the writer reads it after your yes and refuses if anything there blocks", and asks the command's cost question, or its own, with no Google call before it. After the yes the writer opens (`ConsentAnswered`), computes the plan with its own reads, ensuring a registry the record does not name, refuses a blocked plan with nothing written, refuses a version skew unless `--embedded`, asks every remaining question from the real plan, and writes as an interactive run always wrote.
  - **The gate's clause** beside the remedy (`readerGateClause`, in `msgPlanNeedsReader`, `msgAskNeedsReader`, `msgRunNeedsReader` and `msgRunNeedsReaderAsk`) is ", or run it with --yes" where a `--yes` run gets past the gate, ", or run it with --yes or in a terminal" where, besides, the refused run was `--plan` or `--confirm` and the record names no reader route, and nothing otherwise. The fixed clause offering a run in a terminal is gone, and `msgPlanNeedsReaderOnly` and `msgRunNeedsReaderOnly` with it.
  - **A command whose plan reads no cluster** (`connect`, `redeploy`, `reader grant`, `git-credential`, `kernel meter`, `kernel confirm`) prints its plan as before, asks, then opens the writer (`ConsentAnswered`) and writes. `connect`'s first deploy and resume and `redeploy` read the instance's registry with the installer's key before the question, and ensure one the record does not name; `reader grant` opens its verifying reader, a read, before its question.
  - **On a writer route `googleAPIRefused` refuses** (every route but `google_made_key`; on the certificate route until M3b.9 to M3b.11), `kernel deploy`, `storage deploy`, `build`, `connect`'s first deploy and resume, and `redeploy` are refused in its words in every run but `--plan` and `--confirm`, `run` in every run but `--plan`, and `toolchain`, `release` and the storage and secret commands as before, each before anything is opened, the reader's gate and any question included. Under `--plan` and `--confirm` the first five meet the same refusal at the plan's Google reads, having read the cluster as the reader where the plan reads it.
  - **On a writer route this machine does not open**, the commands that write the cluster alone (`kernel meter`, `kernel confirm`, `reader grant`, `git-credential`, `storage key pin`, and `storage key rotate` with a keyholder) are refused in `openRole`'s words before the question and before anything is opened (`writerReadyHere`), but for `reader grant` with no terminal, which gives `msgReaderGrantNoWriter` after `clusterEndpoint`.
- **New questions**, each answered by `--yes`; a no prints "Aborted." first. `kernel meter`: "Meter namespace(s) %s on instance %q%s?", naming only the namespaces newly metered, with " and bind its reader there" when the plan binds the reader; with `--remove`, "Stop metering namespace(s) %s on instance %q?", or, when it stops metering none of those it names, "Instance %q meters none of %s; write its metered list again, unchanged?". `kernel confirm`: "Record %s as instance %q's confirmed spending for %s?". `storage key pin`: "Write instance %q's key pin from this keyring, and hand it to the keyholder replicas?", or, when the pin there already matches, "Instance %q's key pin already matches this keyring; hand it to the keyholder replicas?". `connect`'s resume: "Resume connecting instance %q?", preceded, when it mints again, by a line saying FatLine restarts to load the new material. `run`: "Start the fetch Job for %s (billed per run)?". A no at `kernel meter` or `kernel confirm` exits 0, and at `connect`'s resume returns an error.
- **With no terminal and no answer**, a command is refused on its writer paths after the record, its own checks, the local files and, where its text needs them, D5's reads, and before any reader, writer or cluster client, or any key, is opened. The texts are the command's existing ones, or new ones of the same form: `msgKernelMeterYes`, `msgKernelConfirmYes`, `msgKeyPinYes` (with `--replace` or without; `msgKeyPinLowerYes` is removed) and `msgConnectResumeYes`, each "'farcast …' needs a terminal to confirm, or --yes, or --plan and then --confirm <digest>". Where `writerReadyHere` comes before the refusal, it reads `cluster-ca.crt` and stats the writer's key, on the certificate route opening the identity store for that stat, which opens no key; for the commands that call Google, `googleAPIRefused`, from the record, comes first. On a record that names no registry, whose plan is itself refused, the refusals of `connect`, of its resume, of `redeploy`, and of `kernel deploy`'s cost and floor texts and `storage deploy`'s cost text name `--yes` alone, and `storage deploy --grant-bucket`'s names the terminal alone ("--grant-bucket needs a terminal to confirm"); on a record that names one, the texts are byte-identical to before. `redeploy` on such a record is refused from the record before `writerReadyHere` and the registry. Never refused for want of a terminal, as before: `kernel meter`'s report and no-op, `kernel confirm`'s empty window, `connect --status` and `connect`'s reconnect.
- **Texts that changed:**
  - the installer key's refusals, from one loader serving the writer on fallback 3 and every Google call made through `loadGoogleKey`, in one kind, `credential_missing`, none saying "nothing was sent", since a plan's reader may have read the cluster first: "instances/%s/credentials.yaml is missing; this machine holds no installer key for instance %q", "instance %q's credentials.yaml cannot be read (%v)", with the system's error alone, and "instance %q's credentials.yaml does not parse (%s)". `release`, and the `ensureRegistry` that `toolchain` uses, still load `credentials.yaml` directly, unchanged;
  - the writer's endpoint, `cluster-ca.crt` and `ParseEndpoint` refusals drop "; nothing was sent", and the reader's keep it; `openCluster` and `writerReadyHere` share them through `clusterEndpoint`, and `openCluster`'s doc says, mode by mode, why the writer's drop it. The CA refusal now carries the system's error alone, for both roles, never the read's own text, which quoted the absolute path;
  - `msgNoIdentityRoute` and `msgIdentityRefused` drop "; nothing was sent", for both roles, since `recordNamed` also runs on a record read again after writes;
  - `writerRefused` names "instance %q's writer service account", for RBAC and for IAM, in place of the installer service account;
  - `msgGoogleNoWriter`: "instance %q's record names no writer on this machine (%s), so its Google API calls are not made with the installer's key; the installer's key was not read", the device add remedy in the parentheses;
  - a keyring whose stat fails is "instance %q's datasphere/keys.yaml cannot be checked (%v)", `internal`, never quoting `keys.yaml`'s absolute path (`instanceKeyringExists`);
  - the remedies that name `storage key pin` or `storage key rotate` as a step are keyed on the writer's route (`pinStep`, `pinReplaceStep`, `behindRemedyFor`, `keyringBehindFor`): `keeper revoke`'s report line, `storage state`'s pin notes, `unseal`'s `--below-pin` warning and clauses, the hand-over's clauses, `storage key rotate`'s `msgRotateUnplanned`, and `pinNotWrittenLine`. On `google_made_key` and the certificate route they read as before.
- **Per command:**
  - **`kernel deploy`:** `googleAPIRefused`; in a terminal `writerReadyHere`; with no terminal the floor warning, where the limit is below the floor, then the cost refusal; under `--yes` the writer reads the plan; on the summary path the cost and kernel-settings facts, the writer's line and the no-reader-route line, then "Deploy it?"; with a verified reader, the reader's plan, the cost and build questions, then the writer and the comparison. The summary leaves out `meteredReaderNote`'s warning, which follows the writer's plan.
  - **`storage deploy`:** in `kernel deploy`'s order, with no floor warning. Its summary states the cost, the bucket a first deploy creates (under a placeholder name), the keyholder's leaf mint, the keyring's mint on a first deploy where this machine holds no `keys.yaml`, and a restart of deployed replicas; after the yes the writer and the pin open, and the build's and `--grant-bucket`'s questions are asked with the uid the writer read. With a verified reader, the pin must still be where the plan read it, and the record the one the plan read (`sameRecord`). With no terminal, `--grant-bucket` reads the record before its refusal (above).
  - **`build`:** `googleAPIRefused`; with no terminal its cost refusal, unchanged; in a terminal `writerReadyHere`, then the reader's gate. Its summary says that the builder's push grant is read after the yes, and that a grant found missing then does not stop the build: its notice follows.
  - **`run`:** the record's blocks, then `googleAPIRefused` in every run but `--plan`, `--confirm` of either digest included, at the top of `confirmed()`; then, with no terminal, `msgRunYes`, now before anything is opened, where it used to come after a billed fetch. Interactive: `writerReadyHere`; with a verified reader, the reader reads the builder's ServiceAccount uid, the fetch plan is printed and the fetch question asked; after the yes the writer applies the fetch, the reader reads the fetch Job and computes the deploy plan, the review asks "Deploy %q?", and the writer's farcast-system uid is compared with the deploy plan's. On the summary path the question says the push grant is read after the fetch, and the writer reads both plans, with nothing compared. An interactive run with a verified reader into an existing namespace the kernel does not meter is now blocked by the reader's deploy plan; on the summary path and under `--yes` it still deploys into it and meters it.
  - **`storage key pin`:** `writerReadyHere` in every run but `--plan` and `--confirm`; with no terminal `msgKeyPinYes`; `--yes` opens the writer at once and answers the raise's question and `--replace`'s; on the summary path a notice, `msgKeyPinSummary`, stands where a pin fact would, and the question follows; with a verified reader, the reader's plan, a block refused, then `confirmLower` with `--replace` below the pin or the raise's question, then the writer: the uid comparison, `checkPlannedPin`, `pinOnce`, and the hand-over, whose lowering of replicas is asked after the writer opens.
  - **`storage key rotate`** with a keyholder deployed: `writerReadyHere` in every run but `--plan` and `--confirm`, which ends M2's A23-45 tolerance for a writer route this machine does not open and for a writer key it does not hold. Interactive, with no reader route, it prints a summary that says the cluster was not read; with a reader the gate refuses, or one that cannot read the pin, "The key pin was not read before this question (%s); after your yes it is read and written as the instance's writer, and the rotation goes on without it if it cannot be.". Either way it asks, then the writer reads the pin, refusing a keyring behind it before anything is minted, and the rotation tolerates a pin it cannot reach. With a reader whose plan read succeeds, the rotation follows the plan after the yes as `--confirm` does: a writer that will not open, or cannot read the cluster or, with an application scope, the pin, refuses before anything is minted; a hold pin it cannot write stops the rotation with the new keys held and not in use; and once the new keys are in use, a final pin it cannot read or write leaves them in use and exits non-zero. Without a keyholder no writer is opened and nothing is refused.
  - **`kernel meter` and `kernel confirm`:** after the report, the no-op or the empty window, which ask nothing, `writerReadyHere`, then the question, or with no terminal the refusal, then the writer, before the record changes. Their synopses take `-y`. A scheduled `kernel confirm`, such as a daily push from cron, now passes `--yes` (departure 1).
  - **`reader grant`:** with no terminal, `clusterEndpoint` for the writer, then `msgReaderGrantNoWriter` where this machine does not open the writer, then `writerReadyHere`, then its usage refusal. In a terminal, `writerReadyHere`, the verifying reader, the question, then the writer. On the certificate route it now applies its RBAC as the federated writer, after consent.
  - **`git-credential set` and `rm`:** with no terminal the record is read where it loads, and `writerReadyHere`'s refusal replaces the usage error; in a terminal `writerReadyHere`, the question, then the writer, before the Secret is read.
  - **`connect`:** for the first deploy and the resume, `googleAPIRefused` first, in every mode but `--plan` and `--confirm`; with no terminal `unansweredConnect` refuses from the record before the registry is read; in a terminal `writerReadyHere`, the registry, the plan, the questions, then the writer and the bootstrap. `--status` and the reconnect open no writer. `isInteractive` is now a package variable, the tests' seam.
  - **`redeploy`:** `googleAPIRefused` in every mode but `--plan` and `--confirm`; `writerReadyHere` with a terminal or without, before the registry is read or ensured; in a terminal "Re-apply FatLine's workload now?", then the writer.
  - **`toolchain`:** `googleAPIRefused` before a tag is resolved upstream.
- **Custody.** The custody scan's `custodyCallers`, empty until now, lists `GiveConsent` in `cli/identity.go:writerConsent` and `OpenForWrite` in `cli/identity.go:certificateWriterCredential`; `custodyImporters` is unchanged. devicekey changes comments only, in `custody.go` (`ConsentYes`'s doc) and `doc.go`, and no devicekey function changed.
- **kube, config and plan.** kube changes comments only: the identity path is wired for the writer from M3b.8, after the command's consent; and a leaked writer token reaches, on fallback 3, everything the installer holds, and on the certificate route the writer account's roles. config gains `Dir.InstanceCredentialsExist`, a stat. plan gains the fact.
- **No kind is new.** A writer asked for with no consent is `internal`; the interactive comparison's refusals are `plan_changed`; `writerReadyHere`'s are `endpoint_refused` or `credential_missing`. No world, instances, kinds, version, app or coordinates vector changed, and `world`, `ps`, `costs`, `usage`, `logs`, `instances`, `release`, the storage object commands, `secret` and the `storage` package changed no code.
- **Help texts.** The Usage changed for the 13 commands and for `farcast reader`. The `--yes` help of the ten whose `--yes` is the writer's consent begins "the writer's consent:"; `reader grant`'s and `git-credential`'s ("refused: …"), and every other command's, are unchanged. `kernel deploy`, `storage deploy` and `build` carry three paragraphs: what an interactive run checks, reads and asks, and when it opens the writer; that unless the writer is on the Google-made-key route every run but `--plan` and `--confirm` is refused before anything is opened, the plan's Google calls being made on the certificate route from M3b.9 to M3b.11; and that the writer is opened in-process, and only after the command's consent: on the Google-made-key route the installer's key, on the certificate route this machine's writer certificate, an mTLS exchange at Google's STS and then `generateAccessToken` as the writer's account, which may renew its leaf in this machine's identity store. Each other command that writes says the same of its writer, by route, and when it opens it.

### Where it departs from the plan

The departures are grouped as they arose. Departure 10 is quoted as the fifth fix round revised it.

**In the build's spec (v2), before the build:**
1. `kernel meter`, `kernel confirm`, `storage key pin`'s raise and `connect`'s resume gain a question, and `--yes` is their consent; a scheduled `kernel confirm` passes `--yes`. This is visible to an operator.
2. `run` asks before its billed fetch Job, and refuses before it wherever its deploy plan needs Google calls the record does not allow, until M3b.9 to M3b.11.
3. Under `--yes`, the commands that need Google refuse in `googleAPIRefused`'s words before the writer opens.
4. On the summary path the yes stands for the cost question; the questions `--yes` never covers are still asked, after the writer's plan.
5. The interactive comparison's refusal is `plan_changed`, in its own words.
6. `storage key rotate` keeps M2's A23-45 tolerance of an unread pin in an interactive run (narrowed by departures 18 and 53).
7. The registry's ensure before the question, a Google write minted from `credentials.yaml`, departs from the M3b plan's §4 M3b.8 fallback cell, which allows only D5's reads before consent, until M3b.9.
8. `identity_route` names the writer's route only, a reading of D7's paragraph on Google's fallbacks.
9. The `--yes` and terminal clauses beside the reader gate's remedy are kept where true, and keyed per command.
10. "`writerOpensHere` reads the record only. `writerReadyHere` also checks, before the question, what the writer's open checks on this machine: the recorded endpoint, the record, `cluster-ca.crt` and the endpoint's shape, the writer's route, and, by a stat, the writer's key. It does so at the top of every interactive path that will open the writer; in `kernel meter`, `kernel confirm`, `storage key pin` and `storage key rotate` with a keyholder deployed, in every run but `--plan` and `--confirm`, `--yes` included; and before the no-terminal refusals of `reader grant`, `git-credential` and `redeploy`. A key present but unusable is found after the yes."

**In the build's core:**

11. `openConfirmed` takes both the mode and the consent; the mode chooses `confirmedCluster`'s words.
12. `msgGoogleNoWriter` puts the device add remedy in parentheses, so "it" stays the writer.
13. The test hook `installerKeyRead` is a product package variable, nil in production, since a test-only count needs a call on the product's side.
14. So that no shipped seam opens a writer with a zero consent, `recheckPlanned` gained the mode, and `handScopesToTheKeyholder`, `pinScopes` and `raiseScopePin` the consent.
15. `ensureIdentity` passes `consentYes`: it has no plan to review, and it is unreachable for a connected instance.

**In fix round 1:**

16. `answeredIn(m, byReader)` carries the summary path's distinction; `changedAfterPlan` keeps its signature.
17. On the summary path a change found after the plan is `internal`, the message alone, as under `--yes`, not `plan_changed`: no plan was shown.
18. `storage key rotate` with a keyholder deployed refuses a writer route this machine does not open, before its question and in every run but `--plan` and `--confirm`, `--yes` included, ending A23-45's tolerance for such a route; without a keyholder nothing is refused.
19. The early checks: on a writer route this machine does not open, the Google refusal (`kernel deploy`, `storage deploy`, `build`) or `openRole`'s words (`storage key pin`, `storage key rotate`, `kernel meter`, `kernel confirm`) come before the no-terminal texts, and so replace them; `git-credential`'s no-terminal refusal reads the record first from round 2 (departure 30).
20. The Usage: `yesGoogleUsage` became `googleRouteUsage`, every run but `--plan` and `--confirm` refused; and `run`'s line saying that the deploy plan's reads were refused "having read the cluster" was reworded, since its `--confirm` is refused at the top.
21. `msgUnmeterNoneQuestion`, for `--remove` of namespaces none of which is metered.
22. The push grant's line: one constant at round 1, split at round 2 into `build`'s (`msgPushGrantAfterYes`) and `run`'s (`msgRunPushGrantAfterFetch`); M2's A33-22 is amended for `build` alone.
23. `registryForPlan` ensures only under `--yes`, or with no flag in a terminal.
24. `TestOpenRoleOpensTheWriterOncePerProcess` asserts at least one IAM call, not exactly one: the impersonated token is cached per cluster client, so two clients make two impersonations, by design.

**In fix rounds 2 to 12** (Q from round 2, U from round 3, V from round 4, W from round 5, then rounds 6 to 12):

25. Q1: `storage key pin`'s summary states no pin fact; `msgKeyPinSummary` stands in its place.
26. Q2: `storage deploy`'s summary lists the keyring's mint where `plan()` would.
27. Q3: `storage key rotate`'s unread-pin line carries the reader's state and remedy alone (`msgRotateReaderState`), and says neither that it reads before it asks nor `--yes`.
28. Q4, revised by U1 (departure 36): the writer's installer-key refusals drop "nothing was sent".
29. Q5: `writerReadyHere` and `config.Dir.InstanceCredentialsExist`: a missing writer key is refused by a stat before the question, first in the commands that write the cluster alone, then on every interactive writer path (U2); a key present but unusable is found after the yes.
30. Q6: `git-credential`'s no-terminal step reads the record and returns `writerReadyHere`'s refusal in place of its usage error.
31. Q7: `redeploy` with no terminal, on a record that names no registry, is refused from the record before the registry is read (`msgRedeployNoRegistry`), with no "Continuing:" line.
32. Q8: `msgRunPushGrantAfterFetch` for `run`'s summary; `msgPushGrantAfterYes` is `build`'s alone.
33. Q9: `kernel meter`'s Usage says what asks nothing, and that `--remove` always asks.
34. Q10: `msgUnmeteredNamespaceOnly` and its branch are removed, unreachable now that `run`'s deploy plan is computed only with the writer on `google_made_key`.
35. Q11: `kernel deploy`'s and `storage deploy`'s "before it asks anything" is qualified by the reader route, and the interactive paragraph says the command "prints its usual lines and asks".
36. U1, revising Q4: one installer-key text serves the writer and the Google calls, none of it saying "nothing was sent".
37. U2: `writerReadyHere` at the top of every interactive writer path (`kernel deploy`, `storage deploy` and `build` before the summary or the verified-reader path; `run`'s `asked`; `connect`'s first deploy and resume, and `redeploy`, before `registryForPlan`), so no "Warning:" or "Continuing:" line and no question comes first; not under `--yes`, `--plan` or `--confirm`.
38. U3: `reader grant` with no terminal returns `writerReadyHere`'s refusal before `msgReaderGrantTerminal`; the no-terminal usage refusals of `kernel deploy`, `storage deploy`, `build`, `run` and `connect` stay as they are, by design, refused before any open or read.
39. U4: `connect`'s and `redeploy`'s no-terminal refusals on a record that names no registry name `--yes` alone.
40. U5: no refusal quotes `keys.yaml`'s absolute path (`instanceKeyringExists`, `msgKeyringUnchecked`).
41. U6: comments on `RoleState` for either role: the writer's store is opened for that stat before consent, and the writer's keys only through `OpenForWrite` after it.
42. V1: `kernel deploy`'s and `storage deploy`'s no-terminal cost refusals on a record that names no registry name `--yes` alone.
43. V2: `redeploy` calls `writerReadyHere` with a terminal or without, after `unansweredRedeploy` and before `registryForPlan`; one case is recorded (below).
44. V3: `writerReadyHere` checks what the writer's open checks (`clusterEndpoint`, then the route, then the key's stat), so a bad endpoint or an unreadable CA is refused before the question, and before `reader grant`'s, `git-credential`'s and `redeploy`'s no-terminal refusals, kind `endpoint_refused`, exit 1.
45. V4: the writer's endpoint, CA and `ParseEndpoint` refusals drop "; nothing was sent"; the reader's keep it.
46. V5: `consentSuffix`'s doc names the exception (a record whose plan is refused names `--yes` alone; `--grant-bucket` the terminal alone, from W3) and the package functions that choose it.
47. V6: the CA refusal carries the system's error alone, for both roles; the keyring loader's and config's errors that quote a path are carried to a later sweep.
48. W1: `openCluster`'s doc says, mode by mode, what comes before the writer's open.
49. W2: the interactive paragraph names the endpoint, the record and `cluster-ca.crt` before the installer key's stat; `storage key rotate`'s Usage lists the refusals before anything is opened; and departure 10's text.
50. W3: `storage deploy --grant-bucket` with no terminal reads the record and, on a record that names no registry, names the terminal alone.
51. W4: `reader grant` with no terminal checks `clusterEndpoint` for the writer first, so its order and kinds match a terminal run's.
52. W5: `msgNoIdentityRoute` and `msgIdentityRefused` drop "; nothing was sent", for both roles.
53. Fix 6: `storage key rotate`'s Usage scopes the pin tolerance to `--yes` and to an interactive run whose pin no reader read before its question. After an interactive yes to a plan the reader read, and under `--confirm`, a writer that will not open, or cannot read the cluster or the pin, refuses before anything is minted, and a hold pin it cannot write stops the rotation with the new keys held and not in use.
    - 53a, fix 7, help text only: `storage key rotate`'s Usage says that on the tolerant paths, with an application scope, the run exits non-zero and `storage key pin` writes the pin afterwards, and with none no pin moves; and that under `--confirm`, and after a yes to a plan the reader read, past the hold a final pin the writer cannot read or write leaves the new keys in use, exits non-zero, and `storage key pin` writes it afterwards, one another writer moved being `plan_changed`. `storage key pin`'s Usage names the hand-over question, and no longer says "--yes never covers that in a plan's place", since `--yes` answers `--replace`'s questions.
    - 53b, fixes 8 to 12, help text, tests and one test comment, the behaviour unchanged: `storage key rotate`'s Usage scopes the final pin's clause, and the moved pin's, to once the new keys are in use; `storage key pin`'s interactive paragraph was rewritten clause by clause, and its `--confirm` paragraph writes the pin "if its plan writes one". `TestM3b8fRotateAFinalPinNotWrittenLeavesTheKeysInUse`, four rows, replaced fix 7's test of one row.

**Elsewhere in the build:**

54. `storage key pin`'s raise questions, `msgKeyPinRaise` and `msgKeyPinHand`, were worded in the build, not in its spec; the clause ", or run it with --yes or in a terminal" appears only where the reader's route is none and a `--yes` run would get past the gate; `kernel deploy`'s and `storage key rotate`'s no-terminal refusals still print their warnings first; `run`'s interactive deploy with a verified reader rechecks and asks again as an interactive run did, comparing only the uid after "Deploy?"; `inAskWords` and `withWritten` carry `msgAskAgain`; and the summaries carry the writer's line, `kernel deploy`'s leaving out `meteredReaderNote`'s warning.
55. `connect`'s and `redeploy`'s `googleAPIRefused` covers every mode but `--plan` and `--confirm`, not `--yes` alone, so on the certificate route their no-terminal runs refuse in its words, not in the cost texts; `toolchain`'s check comes before it resolves a tag; a no at `kernel meter` or `kernel confirm` exits 0, and at `connect`'s resume returns an error; `keeper revoke`'s static Usage is not keyed on the route.
56. `TestWriterNeverOpensBeforeConsent` runs the plan commands' rows with the real writer seams, and `TestNonInteractiveRefusalsNameThePlan`'s loop over the commands that asked nothing became one over every command with a plan, each gated.

**Size.** The plan said about 650 product lines and 1,300 test lines, across 12 command files. Against f0f5db8, comments included, it is 3,206 product lines added and 883 removed in 30 files: 24 cli files, config's `instance.go`, devicekey's `custody.go` and `doc.go` and kube's `client.go` and `doc.go` (comments only), and `plan/facts.go`. The tests are 17 new files, cli's `m3b8*_test.go`, of 7,900 lines and 67 Test functions, and 1,297 lines added and 506 removed in 41 tracked test files, `devicekey/custody_scan_test.go`, `plan/plan_test.go` and the walk-tagged `walkcluster_test.go` among them. The 16 plan vectors changed one line each. No other testdata, no Swift file, and nothing in `vendor/`, `go.mod` or `exec-allowlist.txt` changed.

### What later steps take from it

- **M3b.9 to M3b.11:**
  - on the certificate route every command that also calls Google is refused in `googleAPIRefused`'s words before anything of the writer opens: `kernel deploy`, `storage deploy` and `build` in every run but `--plan` and `--confirm`, `run` in every run but `--plan`, `connect`'s first deploy and resume, `redeploy`, `toolchain`, `release`, and the storage and secret commands;
  - the registry's ensure before the question, in `connect`, `redeploy` and the verified-reader paths of `kernel deploy` and `storage deploy`, is a Google write minted from `credentials.yaml` before consent, until M3b.9 (departure 7);
  - the remedies that name a command that also calls Google stay unkeyed: `kernel deploy`, `connect`, `storage deploy`, `redeploy`, `release`, `rekey`, the registry's break-glass, and `keeper`'s rotate with rekey. Of M3b.7's writer-workflow remedies (§19), M3b.8 keyed those that name `storage key pin` or `storage key rotate` as a step;
  - M3b.9: `openRole`'s `*kube.RoleTokens` return.
- **M3b.12:** C2: on the certificate route a Kubernetes 403's own message names the writer account's email, and `writerRefused` wraps it, so it reaches the errors of the 13 commands, beside the reader's (§19); only `world`'s document scrubs account emails. Also the reader's route in the documents, since `identity_route` names the writer's alone; and M3b.7's carried items: Swift's `ProblemText`, the reader's RBAC 403 email, `scrubMessage`'s case-sensitivity, and an expired anchor's own kind.
- **M3b.14 and M3b.16:** certificate-route records are made only by test fixtures until M3b.14. `device add` is named as the remedy, "from M3b.16", and is not built. On a certificate-route record the reader flow's remedies name `reader grant` and `kernel meter`, since `writerOpensHere` reads the record only, and on a machine holding no writer keys those commands then refuse before their question, with the device add remedy (`writerReadyHere`).
- **A later sweep of errors that quote a path** (V6, carried by decision; config unchanged; no step owns it yet): config's "read %s", "parse %s", "write %s", "lock %s", "create %s" and "read %s before replacing it", in `config.go` and `instance.go`; the config directory's mode refusal; `pending.go`'s; and `config.LoadInstanceKeyring`'s mode refusal, reached through `storage key import`, `pin` and `rotate`. Also left: `run.go`'s `refuseNoCAKey`, which wraps `InstanceCAKeyExists`'s stat error, and `storage.Open`'s keyring check, which returns `InstanceKeyringExists`'s error as it is [unverified that each quotes a path in practice].
- **V2's recorded case,** not changed: a `redeploy --fatline-image` without `--embedded`, with no terminal, on a record that names a registry that cannot be had for another reason than a missing key (a key present and unusable, or the provider's refusal), prints the lines of a deploy without the registry, then gives its usage refusal, which deploys nothing. A `redeploy` with no terminal on a record that names a registry reads it with the installer's key, for the change its refusal names, and writes nothing.
- **No migration.** No persistent instance exists.
- **For the operator,** unchanged: whether the read-back accepts a display name equal to the provider's ID if the console requires a name (by default it refuses any); §9's question 13, the marks; and X2, the ACL check's enforcement, before M3b.14.

**Older behaviours of `storage key rotate` and `storage key pin`, found by review rounds 8 to 11.** They are not M3b.8's: each is the same at f0f5db8. They are carried by decision, and no step owns them yet. M3b.8 scoped its help text where it claimed otherwise, but rotate's `--confirm` sentence still contradicts the first ending below. *(2026-12-05: the operator chose a rule for the first two rotate bullets below and for `--replace`'s counting, and both are built (§21): rotate's `--confirm` sentence is true now. The concurrent-writer cases of the third rotate bullet, and the first and third `--replace` bullets, stay carried.)*
- **`storage key rotate`:**
  - When every replica refuses the activating push and one cannot be asked what it holds, this machine stays on the new keys, the result says the keys are not in use, and the final pin is still written, retiring the old keys the replicas still write under, which then serve below it. Rotate's `--confirm` sentence "A rotation the replicas did not take as planned leaves the new keys held, writes no further pin" and `finishPlannedPin`'s doc say otherwise for this ending, and the interactive path with no reader (`finishPin`) does the same. The keyholder line in this ending says "held and unused everywhere, this machine included", and then "This machine's keyring stays on the new keys".
  - After a put-back, a final pin read that fails gives `pinNotWrittenLine`'s remedy (`storage key pin`, then `rekey`) in place of `msgRotateUnplanned`'s, which is harmless: the hold already matches, and the rekey moves nothing. And a pin another writer moved after the hold gives `plan_changed` and `msgRotateFinalPinChanged`'s line, though the keys are held and not in use.
  - With a concurrent writer: a pin raised live on one replica after the hold makes that replica refuse the activating push below the pin, and the run ends unfinished, kind `internal`, "not moved: the hand-over did not check this keyring against the replicas"; and a moved pin that requires a key this keyring lacks makes the remedy, `storage key pin`, refuse as behind the pin (`msgKeyPinBehind`), where the export and import it names are the way.
  - **The decision these share:** does the final pin follow this machine's keyring, or does it need a replica using the new keys? The second would gate `finishPlannedPin` and `finishPin` on the result's keys being in use, with a flag for a put-back, not on the outcome, which is the put-back outcome on every activated run. *(2026-12-05: the operator chose the second, and it is built so (§21).)*
- **`storage key pin --replace`:**
  - A no to the replica question, asked after the writer opens, hands the pin to no replica, not even one enforcing none, and prints no result, exit 0, though the ConfigMap may have been written; fix round 1 pinned that as deliberate.
  - The hand-over counts any replica whose valid pin is not equal to the written one, so a replica below it is asked "Lower the key pin", listed among the result's lowered replicas and reported "! lowered" though it was raised, and the plan's notice `msgKeyPinReplaceReplicas` and `msgKeyPinSummary` say "lowers" of it too. Proposed for later: count only a replica whose pin is not contained in the written one. *(2026-12-05: the operator chose this, and it is built (§21).)*
  - With the keyring behind the pin, the result names only the ConfigMap's dropped keys, not what a replica that enforced a third pin dropped.

### How it was checked

- **The plan's named tests,** in `m3b8d_test.go`:
  - `TestWriterNeverOpensBeforeConsent`: all 13 commands answered no at their first question on fallback 3; on the certificate route the seven that call only the cluster answered no and the six that also call Google were refused in `googleAPIRefused`'s words before any question, with nothing opened; and the six whose plan reads the cluster also on the summary path. No writer identity call, exchange, impersonation, installer-key open or write is made; `credentials.yaml` is unread where no D5 read comes before the question; and the rows with no terminal are refused before anything opens;
  - `TestYesIsWriterConsent` and `TestConfirmOpensTheWriterAfterTheComparison`;
  - `TestAnInteractiveYesOpensTheWriterAfterItsQuestion`, which runs the certificate route's writer end to end, over the fakes, for the seven commands whose writer opens there: `kernel meter`, `kernel confirm`, `reader grant`, `git-credential set` and `rm`, `storage key pin` and `storage key rotate`;
  - `TestN1ReadsBeforeTheQuestionOrSaysItDidNot`;
  - R6's `TestAWritersDueLeafIsRenewedOnlyAfterConsent`: a no leaves `identity/writer/` byte-identical; a yes changes only `writer/leaf.key` and `writer/leaf.crt`; and with `identity/writer` at mode 000, `ps` and `storage key pin --plan` succeed and only `reader/leaf.*` change;
  - R7: the custody scan's `custodyCallers` and `TestWriterNeverOpensBeforeConsent`.
- **The flips.** M3b.7's tests that pinned "opens from M3b.8" now pin what M3b.8 does: `reader grant` on the certificate route applies as the federated writer; `storage key pin --confirm` and `storage key rotate --confirm` go on; `run --confirm` on such a record refuses in `googleAPIRefused`'s words before the writer, with no fetch applied; and `redeploy --yes` refuses so too.
- **The other new tests,** 67 Test functions in all, among them `TestTheWriterOpensOnlyWithConsent`, `TestWriterConsentMapsTheAnswer`, `TestOpenRoleOpensTheWriterOncePerProcess`, `TestTheWritersFederationIsCheckedBeforeItsKeys`, `TestTheWritersRefusalsNameDeviceAdd`, `TestWithIdentityRouteBindsTheWritersRoute`, `TestWhatChangedAfterThePlanSaysWhoAnswered`, `TestAWritersEndpointIsRefusedBeforeTheQuestion`, `TestAWritersKeyThisMachineLacksIsRefusedBeforeTheQuestion` and `TestTheWritersKeyRefusalSaysNothingOfWhatWasSent`, and `storage key rotate`'s, whose Usage tests pin each sentence and the absence of each sentence a review found false.
- **Reviews.** Twelve read-only review rounds, each finding verified refute-first, and twelve fix rounds. Round 1 upheld every finding, C2 among them, carried to M3b.12 by decision. Each later round found the previous round's findings fixed, and rounds 3 to 12 found nits only; from round 7 on they were in help text or a test comment, the code's behaviour unchanged. Round 5 refuted one finding, an endpoint quoted in errors, which predates M3b.8 and quotes the operator's own cloud names. Reviews 4 to 7 each record that no change of the round before opened the writer's keys, made its exchange or impersonation, read `credentials.yaml` for the writer, or made a billed or cluster write before consent; review 7's fresh reader found each of the 34 product `writerConsent` call sites after its command's question, after the plan comparison, or under `--yes` alone. Round 12 checked each of the 14 clauses of `storage key pin`'s interactive paragraph against a probe of 120 rows and more, re-run on the final code, found every one true, and found one stale test comment, which its fix round corrected.
- **Mutants.** At the build, 109 overlay mutants, each failing its tests; every fix round showed its new assertions failing on overlays of the code before the fix or of mutants, and the reviews ran their own. The scratch directory held 388 overlay directories from them [inf: a lower bound on the overlays run]. A final sweep after the reviews ran 51 single-replacement mutants over the consent and ordering invariants, across 17 files, each with `-race` under the network guard after a passing baseline: all 51 were killed. Two mutants survive. One differs only on a record whose registry is set with an empty prefix, which no test row builds, and was judged a coverage edge, not a defect. The other, review 1's `storage key rotate` without its asked flag, is masked by `askedPlan`'s outer `inAskWords`, and was not reported.
- **The gates,** on the final code, 2026-12-04:
  - the 16 plan vectors byte-identical to their one regeneration, and no other testdata changed;
  - `go vet ./...` passes with and without `-tags=integration,walk,realapi`, and `golangci-lint`, with `check.sh`'s flags, reports no issue;
  - with `-race`, under the network guard, every affected package passes: `cli`, `config`, `rehearsal`, `storage`, `devicekey`, `kube`, `kubetest`, `plan` and `setupblock`;
  - `./check.sh` passed on the dev Mac: the root module, sdk/go and the Apple client. The vendored modules stay 31, and the Swift vectors decode Go's byte for byte; the model check did not run, as by default.

### What is not verified

- **Google, a cluster and Cloud Shell.** Nothing ran against them for M3b.8, and nothing was walked. The federated writer ran over kubetest's loopback fakes and the fake federation alone, so STS's, IAM Credentials' and the API server's answers to it are modelled, as §14 records.
- **The certificate route for an operator.** Its records are made only by test fixtures until M3b.14, so no operator's command has opened a federated writer, and `device add`, which the writer's refusals name, is not built.
- **The writer's RBAC 403.** On the certificate route a Kubernetes 403 carries the writer account's email, in the API server's own message, into the errors of the 13 commands (C2; M3b.12).
- **Where key upload is blocked.** Which commands still run only interactively or with `--yes` there now depends on the record [inf]: a record whose reader route is none takes the summary path in a terminal, while one whose reader is on `uploaded_key` and not uploaded is refused in a terminal too.
- **`storage key rotate`'s and `storage key pin`'s help** rests on the reviews' probes and on the tests that pin each sentence; rotate's `--confirm` sentence is still false for one ending, recorded above. *(2026-12-05: true now (§21).)*

## 21. Amendments from the pin rules (2026-12-05)

This is not an M3b step. M3b.8's review rounds 8 to 11 found four older behaviours of `storage key rotate` and `storage key pin` (§20, *What later steps take from it*). Each was the same at f0f5db8, and no step owned them. On 2026-12-05 the operator chose a rule for them, and the rules were built that day in `cli` alone, on M3b.8's commit, d709b5e. Nothing ran against Google, a cluster or Cloud Shell, and nothing was walked.

### The operator's rules

- **Rotate's final pin needs a replica using the new keys.** This answers §20's shared decision for its first two rotate bullets: the final pin does not follow this machine's keyring. It is the default, and what rotate's help said twice already: the pin "retires the old ones once the new ones are in use", and a rotation the replicas did not take as planned "writes no further pin".
- **`storage key pin --replace` counts only a replica whose pin the written one does not contain** (`!p.Union(pin).Equal(pin)`), and raises the others with no question. This is §20's proposal.

### What landed

- **`storage key rotate`** (`storagekey.go`):
  - **The gate.** `finishPlannedPin` and `finishPin` each take whether the result's new keys are in use, `result.Active` (some replica writes under them). When they are not, neither reads nor writes a pin. `finishPlannedPin` returns A23-11's line. `finishPin`, the interactive and `--yes` path's, returns a new one, `msgRotateNotInUse`: `not moved: the new keys are in use on no replica (<outcome>), so the old ones are not retired; 'farcast storage key pin <instance>' writes it once the keys settle`, said by the writer's route (`pinStep`). Both end the rotation unfinished, `internal`, as `result.Unfinished` already did. Before, `finishPlannedPin` gated on the hand-over being activated, and `finishPin` on nothing past the hand-over being checked.
  - **The put-back flag.** `putBack` is set only where the save that puts this machine back on its old keys lands. `unplannedOutcome` names `this machine was put back on its old keys` only then. An activated hand-over that did not put it back has a fourth outcome, `outcomeStayed`: `no replica writes under the new keys, and this machine stays on them`. That covers a replica that refused and then could not be asked, a pin that retired the keys this machine would go back to, and a failed save. Before, every activated hand-over was named put back.
  - **The unrecorded outcome.** A written hold whose keys were never put in use is only ever `heldUnrecorded`: every replica held the new keys, and this machine could not save its keyring with them in use, or record the push. `--confirm` named that `a replica refused the new keys`, which is false. It is a fifth outcome now, `outcomeUnrecorded`, `every replica held the new keys, and this machine could not record them as in use`, keyed on the hand-over's `Cause`, not on whether the hold was written. A replica that refused the held push keeps `a replica refused the new keys`.
  - **The keyholder line.** `describeRotation` takes `stays`, why this machine stays on the new keys. In the line of a push that reached no replica, it replaces `The applications' new keys are held and unused everywhere, this machine included (…)`. The three reasons keep their words: `did not say afterwards what it holds`, `the instance's key pin has retired the ones it would go back to`, and `This machine's keyring could NOT be put back (…)`, the last now saying `it writes under the applications' new keys, which no replica uses`.
  - **Its help.**
    - The pin "retires the old ones once the new ones are in use on some replica".
    - "A rotation whose new keys no replica uses retires nothing, in every run: the pin moves no further than the one that holds them".
    - `--confirm`'s sentence now reads "A rotation the replicas did not take as planned writes no further pin, reading none, and exits non-zero, as an interactive one does: the new keys stay held, and in use on this machine only where it could not go back to the old ones, which the result says".
- **`storage key pin`** (`storagepin.go`):
  - **The count.** `handOver` counts a replica only when its pin is not contained in the written one. A replica below the written pin, or equal to it, is raised by `raisePins`, asked nothing and listed nowhere as lowered; its row reports what it took, as any raised replica's does.
  - **The words.** Its help, the plan's notice `msgKeyPinReplaceReplicas` and the summary's `msgKeyPinSummary` say so. The notice is a fact of every `--replace` plan, so that plan's digest changes; no plan vector has `--replace`, and none changed.

### What changes for an operator

On every route, the records `install` writes included:
- **The endings above.**
  - Their pin lines change. Under `--confirm`, a keyring this machine could not record as in use is no longer named a replica's refusal.
  - The keyholder line of an ending where this machine stays on the new keys changes.
  - The pin is not moved past the hold where the new keys are in use on no replica.
- **The interactive and `--yes` path writes no pin after a hand-over that never put the new keys in use.** Such a hand-over is, for example, one a replica missed at the hold, one with every replica sealed, a hold refused, or a keyring this machine could not record as in use. Before, that path wrote the pin from this keyring, held keys included. So it required keys that a replica which had missed them did not hold: at d709b5e, a `--yes` rotation with one replica silent created a pin requiring both scopes' new keys and handed it to both replicas (`TestRotateYesWritesNoPinAfterAHoldAReplicaMissed`). That follows from the rule: the pin requires the new keys only once every replica is about to hold them. It is also what makes `--confirm`'s "as an interactive one does" true.
- **After a put-back, an interactive or `--yes` run's pin line is `msgRotateNotInUse`, naming the put-back.** Before, it was the hold's description from `handPin`, which is no longer called there. So the replicas are not handed the hold a second time; the hold stage handed it to them already.
- **`--replace`'s questions and result.** A replica below the written pin is raised with no question, and is no longer listed or reported as lowered.
- **A `--replace` plan's digest changes.**

### Where it departs from the plan

- **Two more outcomes.** A23-11 named three outcomes. The ending §20 records, where this machine stays on the new keys, was named put back, and is now named for what it is. A keyring this machine could not record as in use was named a replica's refusal; the mutation sweep found it (below), and since the interactive and `--yes` line now prints the outcome too, it is named for what it is as well (ADR 0023's design, A23-11's note of 2026-12-05).
- **The interactive line.** The task named the gate, not the interactive path's words. `msgRotateUnplanned` speaks of a plan, which that path has none of, so it has its own line, `msgRotateNotInUse`, naming the same outcome and the same next step.

### What later steps take from it

- **§20's other carried items stay:**
  - rotate with a concurrent writer: a pin raised live on one replica after the hold, and a moved pin that requires a key this keyring lacks, whose remedy refuses as behind;
  - `--replace`'s no to the replica question, which prints no result;
  - the result naming only the ConfigMap's dropped keys.
- **Noticed, not changed:**
  - **The lowered replicas' line.** When `--replace` lowers replicas and not the pin itself, the result's line reads `! lowered the key pin of "<instance>"; it no longer requires or retires replica 1`. It names replicas in the place where the pin's own lowering names keys, and a fix round of M3b.8 pinned it so.
  - **After a put-back,** A23-11's line names `storage key pin` for "once the keys settle". From a keyring put back on its old keys, that command leaves the hold as it is, and it is the next rotation that retires the old keys.

### How it was checked

- **Failing first.** Eight new Test functions, six in `rotatefinalpin_test.go` and two in `pinreplace_test.go`, thirteen runs in all counting subtests, were built with `-race` against d709b5e's `storagekey.go` and `storagepin.go`, through `go test -overlay` copies to which only the new constants were added. Each failed there, under the network guard:
  - `TestRotateWritesNoFinalPinWhileNoReplicaUsesTheNewKeys`, under `--confirm` and `--yes`;
  - `TestRotateConfirmAfterAPutBackReadsNoFinalPin`: the pin unreadable after the hold, and moved after it;
  - `TestRotateNotPutBackSaysThisMachineWritesUnderTheNewKeys`;
  - `TestRotateYesWritesNoPinAfterAHoldAReplicaMissed`;
  - `TestRotateNamesAKeyringItCouldNotRecordAsSuch`, under `--confirm` and `--yes`, written after the mutation sweep below found the case;
  - `TestRotateUsageSaysTheFinalPinNeedsAReplicaOnTheNewKeys`;
  - `TestKeyPinReplaceRaisesAReplicaBelowWithoutAsking`: interactive, `--yes`, and `--confirm` with one replica below and one above;
  - `TestKeyPinReplaceSaysWhichReplicasItLowers`.
- **The tests changed.**
  - `TestM3b8bUsageSaysWhenTheWriterOpens` pinned `storage key pin`'s old `--replace` sentence and now pins the new one.
  - `rawtext_test.go`'s call to `describeRotation` passes no `stays`.
  - A comment in `storagepin_test.go` names a pin above.
  - No other test changed.
- **Mutants.** Thirteen single-replacement mutants of the two files covered the gates, the put-back flag, the outcomes, the keyholder line and `--replace`'s count. Each was built with `-race` from a `go test -overlay` copy and run under the network guard. On the final code all thirteen were killed. An earlier sweep had one survivor: dropping the hold-written flag on the `--yes` path changed nothing a test saw. A written hold that is not put in use is only ever `heldUnrecorded`, and both outcomes the flag chose between were false there. So the flag went, the outcome is keyed on the hand-over's cause, and a new test, failing at d709b5e, pins it.
- **The network guard.** The failing-first binaries, the mutants' and the final whole-`cli` binary ran with `-race` under macOS's `sandbox-exec`, with M3a's profile. That profile refuses every outbound connection but loopback and local sockets, and refuses the system resolver's socket. The quick runs of single tests while building were plain `go test`, and `./check.sh`'s own run is outside the guard too.
- **The gates,** on the final code, 2026-12-05:
  - the whole `cli` test binary, with `-race`, under the network guard, passes;
  - `golangci-lint`, with `check.sh`'s flags, reports no issue on `cli`;
  - no plan vector changed;
  - `./check.sh` passed on the dev Mac: the root module, sdk/go and the Apple client. The vendored modules stay 31, and the Swift vectors decode Go's byte for byte. The model check did not run, which is the default.

### What is not verified

- **Google, a cluster and Cloud Shell.** Nothing ran against them, and nothing was walked. The endings were reached with the hand-over's fakes, as M3b.8's were.
- **The certificate route.** The rules hold on every route by construction, since nothing in them reads the route but `pinStep`'s words. Their tests ran on the records `writeInstance` and `handOverInstance` write, not on a certificate-route record.
