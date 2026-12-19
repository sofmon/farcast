// Package devicekey holds a device's own keys for one FarCast instance, and
// the public text made from them (ADR 0024 decision 4; design D2, D3 and D7).
//
// Per role, reader and writer, the device makes an anchor: a P-256 key and a
// self-signed CA certificate whose only subject field is the role's random ID.
// The anchor issues the role's leaf, from a key of its own, which is what the
// device presents at Google's token exchange. The anchor's certificate is the
// one trust anchor of that role's X509 provider; the human pastes it in, and
// nothing secret leaves the device. Every private key stays behind
// crypto.Signer, and one opening function per role and purpose (read,
// consented write, renewal, enrolment) holds the custody rules in one place.
//
// No command used the package until M3b. In M3a only its own tests and the
// walk probe (a test file) imported it. From M3b.6 farcast links it, through
// cli's enrolment verification (cli/enrolverify.go), which opens no key and
// which no command calls yet; setupblock's input.go (M3b.5) imports it too,
// and since M3b.13 release imports setupblock, for its teardown block. From
// M3b.7 cli's role opener (cli/identity.go) imports it: every read command
// and every plan opens the reader on the certificate route through it, with
// Open, RoleState (the reader's, a stat) and OpenForRead. From M3b.8 it
// opens the writer there too: before a command's question it opens the
// store and asks RoleState for the writer's state (writerReadyHere), a stat
// that opens no key, and it opens the writer's keys only through
// OpenForWrite, after the command's consent, which cli's writerConsent alone
// gives (GiveConsent). From M3b.13 release erases this machine's keys for an
// instance, asked for by release alone after every cloud delete, through the
// same opener with its erase purpose (purposeErase): OpenForRemoval, which
// checks only that the store's directory is a real one and opens no file,
// then Erase. From M3b.14 install --abandon erases a pending install's keys
// through OpenForRemovalIn, the same check made through a root on the
// pending entry its caller opened, so the erase acts on the directory its
// checks saw.
//
// Its custody checks read mode bits only. An access control list can let
// another account read a 0600 key, and the package does not read ACLs: the
// caller places the store where none reaches it (Store).
//
// The import rule:
//   - production files import the standard library only;
//   - test files import the standard library, devicekey itself, and
//     github.com/goccy/go-yaml (the root package only, to parse the trust
//     store document), which is already vendored and linked into farcast by
//     kube;
//   - nothing outside tests imports devicekey but the files custodyImporters
//     lists (custody_scan_test.go), each reviewed under ADR 0024's custody
//     rules.
//
// TestDevicekeyImportsOnlyTheStandardLibrary holds the first two, and
// TestNothingShippedImportsDevicekey the third.
package devicekey
