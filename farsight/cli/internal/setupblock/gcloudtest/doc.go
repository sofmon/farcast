// Package gcloudtest is a fake gcloud for setupblock's tests (ADR 0024, the
// M3b plan's M3b.5): it runs the real Cloud Shell blocks under sh, offline,
// against a model of the one Google Cloud project they touch.
//
// It is the test binary itself, re-executed as gcloud. New writes a wrapper
// named gcloud into a directory of its own, first on the PATH a block runs
// with; the wrapper starts the test binary with the state file's path in its
// environment, and the binary's TestMain calls IfInvoked first, which then
// answers as gcloud and exits. The state, the modelled project and how the
// fake behaves, is one JSON file, read and written whole by each invocation;
// a block's gcloud lines run one at a time, so nothing else locks it.
//
// What it models (World): the project's ID and number and its enabled APIs;
// a project not made yet, one shut down, and an ID that is taken; the billing
// accounts there are and the one the project is linked to (project.go);
// workload identity pools and their X.509 providers, ACTIVE or DELETED, a
// DELETED one keeping its ID for 30 days of World.Day; service accounts; the
// project's IAM policy and each account's, with conditional bindings; and
// roles describe, for the predefined and basic roles of Catalog and for custom
// roles in a project or an organization, any of which may be unreadable to the
// caller. A Cloud Shell that nobody has authorized fails every invocation for as
// long as a test says (State.Unauthorized), and a providers list may name a
// provider that was just deleted (State.ListLag). How a describe answers for a soft-deleted pool or provider is one of
// two modes (DescribeDeleted, DescribeNotFound), because which Google does is
// [unverified]. How an invocation naming an account the project does not
// hold answers is one of two modes too: AccountDenied, PERMISSION_DENIED in
// the words that say it may not exist, with its detail lines, as gcloud
// answered a describe and a get-iam-policy of a deleted account in the
// install walk of 2026-12-21, and the default; or AccountNotFound, gcloud's
// NOT_FOUND line. Any invocation of a verb can be refused with a message of the
// test's (Refusal); with IAMNeedsItsAPI, every iam invocation of the
// project's is refused while the IAM API is not enabled, as Google does
// [inf]; and every invocation is logged, with a snapshot of the world after
// each one that changed it when Snapshots is set.
//
// A project not made yet (NewUnmadeWorld) refuses every verb that names it
// but its create, in the words gcloud has for one that is not there and for
// one of someone else's alike. A create or a link may be carried out and
// reported as failed (Refusal.Applied), may be followed by reads that do not
// see it yet (State.ProjectReads, State.BillingReads), and a link exits 0
// whether or not billing is then enabled, as gcloud's does. A world that
// names billing accounts refuses to enable an API that needs billing until
// the project's is enabled; one that names none enables every API, unless the
// fake made its project.
//
// It accepts only the invocations the blocks make, each verb with exactly its
// flags, every value as --name=value, --quiet always, and standard input
// /dev/null. Anything else is not modelled: it exits 2, and is recorded in
// the state's Unmodelled list, which Run fails the test on, so a block that
// calls gcloud in a new way fails a test even where the block sends gcloud's
// errors to /dev/null.
//
// What it is not: Google. The permission lists of Catalog are abbreviated to
// the permissions the blocks' counts look for and a few others [inf], and the
// answers' formats (the flattened policy rows, the soft-deleted states, the
// error words) are the fake's reading of gcloud's [inf]. A project it makes
// has no parent and no API, and an API enabled turns on no other [inf]. What
// a project being deleted answers is modelled for its describe, its billing's
// describe and a create alone. It is a test-support package, imported only by
// _test files (scan_test.go); farcast never links it.
package gcloudtest
