package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// ADR 0024 M3b.10, fix round 9, P1 (W2, W3; the operator's decision D8): on
// a machine that holds no storage keyring for an instance whose recorded
// bucket was created (its CreatedAt is set), Open makes no fresh keyring.
// A mint and a read alike are KeyringNotHereError, before the provider is
// opened. A bucket recorded with no CreatedAt, and a record that names no
// bucket, keep what they did: a mint makes the bucket and the keyring, and
// a read of the first keeps its old words.

// m3b10wNotHere is KeyringNotHereError's text for prod, word for word.
const m3b10wNotHere = `this machine holds no storage keyring for instance "prod", whose storage bucket was created; ` +
	`copy the instance's keyring here with 'farcast storage key import'`

// m3b10wIntent is the storage block of a bucket recorded and never
// confirmed: a name, and no CreatedAt.
func m3b10wIntent() *config.Storage {
	return &config.Storage{
		Bucket:     "farcast-prod-0badc0de",
		Location:   "us-central1",
		RecordedAt: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC),
	}
}

// m3b10wRig is prod recorded on the Google-made-key route with store as its
// storage block, its storage a fakeProvider whose factory counts each
// Config it is handed, and no keyring.
type m3b10wRig struct {
	dir     config.Dir
	f       *fakeProvider
	configs *[]datasphere.Config
	record  string
}

func newM3b10wRig(t *testing.T, store *config.Storage) *m3b10wRig {
	t.Helper()
	dir := newTestDir(t)
	f := newFakeProvider(dir, "prod")
	var configs []datasphere.Config
	recordInstance(t, dir, "prod", registerProvider(t, f, &configs), store)
	return &m3b10wRig{dir: dir, f: f, configs: &configs, record: filepath.Join(dir.InstancePath("prod"), "metadata.yaml")}
}

// keyringHere reports whether the rig's machine holds prod's keyring.
func (r *m3b10wRig) keyringHere(t *testing.T) bool {
	t.Helper()
	exists, err := r.dir.InstanceKeyringExists("prod")
	if err != nil {
		t.Fatalf("the keyring could not be checked: %s", pathless(err))
	}
	return exists
}

// recordBytes is prod's metadata.yaml as it stands.
func (r *m3b10wRig) recordBytes(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(r.record)
	if err != nil {
		t.Fatal("the record could not be read back")
	}
	return b
}

// A mint (the writer's), the writer's open without a mint and a read, each
// on a record whose bucket was created and with no keyring here, are
// *KeyringNotHereError naming prod, in its words exactly. The provider's
// factory is never handed a Config, so nothing is sent: no bucket is
// ensured or validated. No keyring is created, the record's bytes are as
// they were, and credentials.yaml is not read.
func TestOpenRefusesACreatedBucketWithNoKeyringHere(t *testing.T) {
	for _, row := range []struct {
		name string
		opt  Options
	}{
		{"the writer's mint", Options{Role: RoleWriter, Mint: true}},
		{"the writer", Options{Role: RoleWriter}},
		{"a read", Options{Role: RoleRead}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10wRig(t, ensuredBucket("farcast-prod-0badc0de", ""))
			before := r.recordBytes(t)
			reads := observeReads(t)
			opt := row.opt
			opt.Dir, opt.Instance, opt.Tokens = r.dir, "prod", standInTokens{}
			session, err := Open(context.Background(), opt)
			notHere, ok := errors.AsType[*KeyringNotHereError](err)
			switch {
			case session != nil || !ok:
				t.Errorf("%s = %v, %q; want a *KeyringNotHereError", row.name, session != nil, pathless(err))
			case notHere.Instance != "prod" || err.Error() != m3b10wNotHere:
				t.Errorf("%s refused for %q in\n %q\nwant prod's, in\n %q", row.name, notHere.Instance, pathless(err), m3b10wNotHere)
			}
			if n := len(*r.configs); n != 0 {
				t.Errorf("%s opened the provider %d times; want none", row.name, n)
			}
			if len(r.f.ensured) != 0 || len(r.f.validated) != 0 {
				t.Errorf("%s ensured %d buckets and validated %d", row.name, len(r.f.ensured), len(r.f.validated))
			}
			if r.keyringHere(t) {
				t.Errorf("%s created a keyring", row.name)
			}
			if !bytes.Equal(r.recordBytes(t), before) {
				t.Errorf("%s changed the record", row.name)
			}
			if slices.Contains(reads(), credentialsPath(r.dir, "prod")) {
				t.Errorf("%s read credentials.yaml", row.name)
			}
		})
	}
}

// WithoutKeyring, as a read and as the writer, is not refused for a bucket
// that was created with no keyring here: the open returns a session with
// the provider, opened once, and no Store, and no keyring is created.
func TestOpenWithoutKeyringIsNotRefusedForACreatedBucket(t *testing.T) {
	for _, role := range []Role{RoleRead, RoleWriter} {
		name := map[Role]string{RoleRead: "a read", RoleWriter: "the writer"}[role]
		t.Run(name, func(t *testing.T) {
			r := newM3b10wRig(t, ensuredBucket("farcast-prod-0badc0de", ""))
			session, err := Open(context.Background(), Options{Dir: r.dir, Instance: "prod", Role: role, WithoutKeyring: true, Tokens: standInTokens{}})
			if err != nil {
				t.Fatalf("%s without the keyring = %s; want a session", name, pathless(err))
			}
			if session.Provider == nil || session.Store != nil || session.Bucket != "farcast-prod-0badc0de" {
				t.Errorf("%s without the keyring: provider %t, Store %t, bucket %q; want the provider, no Store and the recorded bucket",
					name, session.Provider != nil, session.Store != nil, session.Bucket)
			}
			if n := len(*r.configs); n != 1 {
				t.Errorf("%s without the keyring opened the provider %d times; want once", name, n)
			}
			if r.keyringHere(t) || session.KeyringMinted {
				t.Errorf("%s without the keyring created a keyring", name)
			}
		})
	}
}

// The opens that still mint, each the writer's with no keyring here: on a
// record that names no bucket, on one whose storage block names no bucket
// with a CreatedAt, and on one whose bucket is recorded with no CreatedAt,
// the open creates the bucket and the keyring (BucketCreated and
// KeyringMinted), stamps the record's CreatedAt and leaves keys.yaml here;
// the last ensures the recorded name. And with a keyring here, a mint and
// a read of a created bucket each open with a Store, minting nothing.
func TestOpenStillMintsWhereNoBucketWasCreated(t *testing.T) {
	noName := ensuredBucket("", "")
	for _, row := range []struct {
		name  string
		store *config.Storage
	}{
		{"no bucket recorded", nil},
		{"a storage block that names no bucket and a CreatedAt", noName},
		{"a bucket recorded without CreatedAt", m3b10wIntent()},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b10wRig(t, row.store)
			session, err := Open(context.Background(), Options{Dir: r.dir, Instance: "prod", Role: RoleWriter, Mint: true, Tokens: standInTokens{}})
			if err != nil {
				t.Fatalf("the writer's mint on %s = %s; want a session", row.name, pathless(err))
			}
			if !session.BucketCreated || !session.KeyringMinted || session.Store == nil {
				t.Errorf("the writer's mint on %s: bucket created %t, keyring minted %t, Store %t; want all three",
					row.name, session.BucketCreated, session.KeyringMinted, session.Store != nil)
			}
			if !r.keyringHere(t) {
				t.Errorf("the writer's mint on %s left no keyring here", row.name)
			}
			if got := loadStorage(t, r.dir, "prod"); got == nil || got.CreatedAt.IsZero() || got.Bucket != session.Bucket {
				t.Errorf("the writer's mint on %s recorded %+v; want the session's bucket with a CreatedAt", row.name, got)
			}
			if row.store != nil && row.store.Bucket != "" {
				if len(r.f.ensured) != 1 || r.f.ensured[0].Name != "farcast-prod-0badc0de" {
					t.Errorf("the writer's mint on %s ensured %+v; want the recorded name once", row.name, r.f.ensured)
				}
			}
		})
	}

	for _, row := range []struct {
		name string
		opt  Options
	}{
		{"the writer's mint", Options{Role: RoleWriter, Mint: true}},
		{"a read", Options{Role: RoleRead}},
	} {
		t.Run("a keyring here; "+row.name, func(t *testing.T) {
			r := newM3b10wRig(t, ensuredBucket("farcast-prod-0badc0de", ""))
			mintKeyring(t, r.dir, "prod")
			opt := row.opt
			opt.Dir, opt.Instance, opt.Tokens = r.dir, "prod", standInTokens{}
			session, err := Open(context.Background(), opt)
			if err != nil {
				t.Fatalf("%s with a keyring here = %s; want a session", row.name, pathless(err))
			}
			if session.Store == nil || session.KeyringMinted || session.BucketCreated {
				t.Errorf("%s with a keyring here: Store %t, keyring minted %t, bucket created %t; want a Store and nothing minted",
					row.name, session.Store != nil, session.KeyringMinted, session.BucketCreated)
			}
		})
	}
}

// A read of a bucket recorded without CreatedAt, with no keyring here,
// keeps its old refusal, word for word, and is not a KeyringNotHereError:
// a write there makes the bucket and the keyring both. No keyring is
// created.
func TestOpenReadOfABucketNeverConfirmedKeepsItsWords(t *testing.T) {
	r := newM3b10wRig(t, m3b10wIntent())
	session, err := Open(context.Background(), Options{Dir: r.dir, Instance: "prod", Role: RoleRead, Tokens: standInTokens{}})
	const want = `instance "prod" has no storage keyring yet; a command that writes will create it`
	if _, notHere := errors.AsType[*KeyringNotHereError](err); session != nil || err == nil || err.Error() != want || notHere {
		t.Errorf("a read of a bucket never confirmed = %v, %q (a KeyringNotHereError %t); want\n %q", session != nil, pathless(err), notHere, want)
	}
	if r.keyringHere(t) {
		t.Error("a read of a bucket never confirmed created a keyring")
	}
}
