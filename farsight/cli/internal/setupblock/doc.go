// Package setupblock renders the Cloud Shell blocks and the console guide of
// ADR 0024's procedure (design D3, D4, D7; the M3b plan's M3b.5): the text an
// Owner of a Google Cloud project pastes into Cloud Shell, or follows in the
// console, to create, change or remove an instance's identity objects. It
// renders public material only, from recorded values only, and the same
// values always give the same bytes and the same digest.
//
// Every block is a POSIX shell paste shaped as readerinit.go's scripts are:
// sh -s reading a here-document with a neutral tag, then set -eu; a y/N for
// the project, or in SetupNewProject's block the number of one of several
// billing accounts, read from the terminal (TerminalIn) because the
// here-document is the shell's standard input; every gcloud line --quiet and reading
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
//   - SetupNewProject, install --new-project's block (2026-12-24): a head that
//     makes the project and links it to the billing account the human picks,
//     then what Setup does;
//   - InstancePart, the part every route shares: the APIs, the number, the
//     counts, the accounts and their grants, then the setup line with no pool
//     and no provider;
//   - AddDevice and AddWriterRole: a device's providers and bindings;
//   - Renew: each provider's trust store replaced by its new anchor alone;
//   - DeviceRm, AbandonDeviceAdd, Abandon and Release: the teardowns, each
//     line skipping an object that is absent (not found, or DELETED; an
//     account as account_absent reads it) and keeping one it could not
//     read, which marks the block incomplete;
//   - GoogleMadeKey, fallback 3: InstancePart, then the console steps that
//     make the writer's key, which the block never makes;
//   - ConsoleGuide, the console route beside Setup, as structured steps, and
//     ConsoleGuideNewProject, the same beside SetupNewProject;
//   - ReserveAddress and ReturnAddress (address.go, ADR 0026 P3, 2026-12-25):
//     the public address of an instance that publishes something, with the
//     right to open an account at Google's certificate authority, and the
//     address given back. No command calls them yet. Instance.CertificateGrant
//     has Abandon and Release take that right back.
//
// ReserveAddress's block prints a line of its own (AddressLineTag), which
// CheckAddressLine reads and holds to the name that was drawn.
//
// The three others (lines.go, M3b.6) are the non-secret values a human
// carries back by hand, each a neutral, versioned tag, then fields
// separated by single spaces: the setup line the creating blocks print
// (SetupLineTag); the device-coordinates line (DeviceCoordinatesTag), which
// ends with the region and the cluster's name, so a new machine finds its
// cluster from the line alone, whatever it names the instance; and the
// device line (DeviceLineTag). Each kind has a parser, which refuses a
// control byte or a second line, a separator other than one space, another
// tag, another count of fields, a field out of its shape or absent where
// the line needs it, and an ID named twice, each as a *LineError (ErrLine)
// that names the field and never quotes the line; and a renderer, whose line
// its parser reads back to the same values. CheckSetupLine also holds each
// field of a setup line but the number to the values drawn, and
// CheckDeviceLine a device line's pool to the instance's, refusing another
// instance's line.
//
// The role table (roles.go) is the one source of the grants for the blocks,
// the guide and the tests. The package opens no key and makes no call: it
// imports the standard library and devicekey alone, and no file I/O, exec or
// network package. Since M3b.13 release calls Release, for the teardown
// block it prints once its cloud resources are deleted; since M3b.14
// install calls Setup, GoogleMadeKey and ConsoleGuide, and for a project the
// setup makes SetupNewProject and ConsoleGuideNewProject, for the setup it
// shows, Abandon, for the teardown --abandon prints, and CheckSetupLine,
// for the line that comes back, all through cli/installsetup.go; nothing
// else outside it but tests calls it. imports_test.go lists every file
// outside it that imports it.
package setupblock
