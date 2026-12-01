// Package setupblock renders the Cloud Shell blocks and the console guide of
// ADR 0024's procedure (design D3, D4, D7; the M3b plan's M3b.5): the text an
// Owner of a Google Cloud project pastes into Cloud Shell, or follows in the
// console, to create, change or remove an instance's identity objects. It
// renders public material only, from recorded values only, and the same
// values always give the same bytes and the same digest.
//
// Every block is a POSIX shell paste shaped as readerinit.go's scripts are:
// sh -s reading a here-document with a neutral tag, then set -eu; a y/N for
// the project, read from the terminal (TerminalIn) because the here-document
// is the shell's standard input; every gcloud line --quiet and reading
// /dev/null; a bounded retry (retry, and retry_slow for an account the block
// may have just created); every value single-quoted from a narrow alphabet;
// each trust store and the storage condition written from a here-document of
// its own into a mktemp file the block removes. A refusal names the policy
// that refused, when the message names one (D7's fallback 4). No block names
// the product or the instance: the one exception is the writer's storage
// condition, whose expression names the bucket prefix it is given (D11).
//
// The renderers:
//   - Setup, install's block: the APIs, the project's number, the two
//     Workload Identity counts (D4), the pool, one provider per role, the
//     three accounts, their grants and the bindings, then the setup line;
//   - InstancePart, the part every route shares: the APIs, the number, the
//     counts, the accounts and their grants, then the setup line with no pool
//     and no provider;
//   - AddDevice and AddWriterRole: a device's providers and bindings;
//   - Renew: each provider's trust store replaced by its new anchor alone;
//   - DeviceRm, AbandonDeviceAdd, Abandon and Release: the teardowns, each
//     line skipping an object that is absent (not found, or DELETED) and
//     keeping one it could not read, which marks the block incomplete;
//   - GoogleMadeKey, fallback 3: InstancePart, then the console steps that
//     make the writer's key, which the block never makes;
//   - ConsoleGuide, the console route beside Setup, as structured steps.
//
// The role table (roles.go) is the one source of the grants for the blocks,
// the guide and the tests. The package opens no key and makes no call: it
// imports the standard library and devicekey alone, and no file I/O, exec or
// network package. Nothing outside it and its tests calls it until M3b.13
// and M3b.14 wire it.
package setupblock
