// Package kube is farcast's own client for an instance's Kubernetes API
// server (ADR 0023 decision 2, milestone M2). It replaces the kubectl
// subprocess, the gke-gcloud-auth-plugin and gcloud on the cluster path: it
// mints its own token in memory, speaks HTTPS and JSON to the instance's DNS
// endpoint, and writes with server-side apply.
//
// Its dependency surface is deliberately four packages beyond the standard
// library, all already linked into farcast, so the vendored module count does
// not move:
//   - github.com/sofmon/farcast/technocore/kube, as tkube, for its sentinels,
//     its Status and ObjectMeta, and its quantity parsers;
//   - cloud.google.com/go/auth, the root package only (never httptransport,
//     whose header helper would add Google's trust-boundary header to cluster
//     requests);
//   - github.com/goccy/go-yaml and its parser and ast packages, used only to
//     check and identify rendered documents, never to re-encode them.
//
// TestKubeImportsOnlyItsFour holds that list.
//
// The kernel never links this package: technocore cannot import
// farsight/cli/internal/... under Go's internal-package rule, and the kernel's
// own small client stays in technocore/kube (ADR 0009 decision 3).
//
// The pure half of the package needs no server and is tested by tables:
//   - endpoint.go classifies a recorded endpoint (ParseEndpoint);
//   - credential.go parses a service-account key without deciding where it
//     may go (ParseServiceAccountJSON);
//   - kinds.go is the table of kinds farcast applies;
//   - stream.go splits and checks a rendered stream (SplitStream);
//   - rollout.go and reads.go port kubectl's rollout status rules and its
//     choice of a workload's pod for logs;
//   - readerkey.go makes the reader identity's key and generic certificate.
//
// The identity path (ADR 0024 decision 8) is wired, from M3b.7, into cli's
// role opener (cli/identity.go), which builds the reader's federated
// credential on the certificate route for every cluster read and plan read,
// and from M3b.8 the writer's, after the command's consent, for every
// cluster write; from M3b.9 the writer's, after consent, makes planck's
// writes too (the registry ensure, its pull grant and the push token, as
// TokenSourceFor's ScopesRegistry); from M3b.10 it makes storage's and
// secrets' writes (ScopesStorage) and release's deletes (ScopesRegistry
// for the cluster and the registry, ScopesStorage for the bucket); and
// since M3b.11 the reader's makes the Google reads made before consent:
// storage's reads (ScopesStorage), the plans' reads of the registry
// (ScopesRegistry) and of the bucket (ScopesStorage), and reader grant's
// probes of the reader's grants, federated on the certificate route and,
// on the uploaded-key route, reader.key through TokenSourceFor's key
// route; where the reader does not make them, the writer's does, only
// after the command's consent:
//   - federated.go is its wire code: the mTLS exchange at STS,
//     generateAccessToken at IAM Credentials, the Federation (Google's hosts,
//     or loopback fakes through NewLoopbackFederation, which only the
//     rehearsal and tests call) and its transports;
//   - credential.go's NewFederatedCredential is a role's federated
//     credential, from which New builds a cluster client (M3b.3): one
//     federated token per credential, shared by its copies and consumers,
//     and one impersonation per consumer;
//   - tokensource.go's TokenSourceFor is one consumer's token source for a
//     role, federated or a service-account key, with its scopes from a closed
//     list (N9: ScopesCluster, ScopesStorage, ScopesRegistry);
//   - iamread.go's IAMReader reads the instance's providers at IAM's API
//     host, as the reader's service account alone.
package kube
