package datasphere

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/sofmon/farcast/datasphere/internal/crypto"
)

// MetaName is the provider-metadata key under which every object carries the
// base64 of its sealed logical name. It is a mirror of the authoritative copy
// in the blob header, and it exists for one reason: it makes Store.List cost
// one list call per page instead of one full object fetch per name.
const MetaName = "farcast-name"

// Store is the encrypting layer over a Provider — and the layering rule of
// this whole module: Store is the only code in FarCast that holds storage
// plaintext or logical object names together with the ability to reach a
// cloud. Everything below it operates on ciphertext and opaque tokens, which
// is why "the cloud provider sees only encrypted blobs" is a structural fact
// rather than a promise each adapter has to keep.
//
// Its four methods are the shape of sdk/go's StorageAPI, so wiring the SDK to
// it (3.2) is transport rather than translation.
type Store struct {
	provider Provider
	bucket   string
	keys     Keyring

	// nameKey is the active name key's material and tokenKey the HMAC key
	// derived from it. Both are resolved once at construction: they are stable
	// for the life of a Store, and re-deriving per call would put an HKDF in
	// front of every object operation for nothing.
	nameKey  []byte
	tokenKey []byte
}

// NewStore wraps a Provider and a bucket with the instance's keyring. It is
// the only constructor; there is no unencrypted path, in code or in tooling.
//
// It deliberately does not talk to the cloud, so it takes no context. The
// composition root — the harness now, the CLI and the in-cluster service
// later — is what runs Provider.Validate against the recorded BucketRef before
// getting here, so that tampered local metadata cannot point writes at a
// stranger's bucket.
func NewStore(p Provider, bucket string, keys Keyring) (*Store, error) {
	if p == nil {
		return nil, errors.New("datasphere: a provider is required")
	}
	if bucket == "" {
		return nil, errors.New("datasphere: a bucket name is required")
	}
	if err := keys.Valid(); err != nil {
		return nil, err
	}
	nameKey, err := keys.ActiveNameKey()
	if err != nil {
		return nil, err
	}
	tokenKey, err := crypto.NameTokenKey(nameKey.key)
	if err != nil {
		return nil, fmt.Errorf("datasphere: derive name token key: %w", err)
	}
	return &Store{
		provider: p,
		bucket:   bucket,
		keys:     keys,
		nameKey:  nameKey.key,
		tokenKey: tokenKey,
	}, nil
}

// Read returns the plaintext stored under key, or an error. Never both, and
// never partial output: a blob that fails authentication anywhere yields
// ErrIntegrity with nothing attached.
func (s *Store) Read(ctx context.Context, key string) ([]byte, error) {
	stored, err := s.StoredName(key)
	if err != nil {
		return nil, err
	}
	obj, err := s.provider.Get(ctx, s.bucket, stored)
	if err != nil {
		return nil, err
	}
	return crypto.Open(s.keys.lookup(), key, obj.Data)
}

// Write stores data under key, encrypting it under a fresh single-use data key
// wrapped by the keyring's active key-encryption key.
//
// It is an upsert: writing an existing key atomically replaces it, object and
// metadata together, on the Provider contract's atomicity. Lost-update
// protection — generations, preconditions, compare-and-swap — is out of
// scope here; if a multi-writer reality demands it, it arrives as an interface
// addition, not as a reinterpretation of this method.
func (s *Store) Write(ctx context.Context, key string, data []byte) error {
	stored, err := s.StoredName(key)
	if err != nil {
		return err
	}
	kek, err := s.keys.ActiveKEK()
	if err != nil {
		return err
	}
	blob, sealedName, err := crypto.Seal(
		crypto.Key{ID: kek.ID.raw(), Material: kek.key},
		s.nameKey, stored, key, data, rand.Reader,
	)
	if err != nil {
		return err
	}
	return s.provider.Put(ctx, s.bucket, Object{
		Name: stored,
		Data: blob,
		Meta: map[string]string{MetaName: encodeMirror(sealedName)},
	})
}

// Delete removes the object stored under key. Deleting an absent key is not an
// error.
func (s *Store) Delete(ctx context.Context, key string) error {
	stored, err := s.StoredName(key)
	if err != nil {
		return err
	}
	return s.provider.Delete(ctx, s.bucket, stored)
}

// List returns the logical keys under prefix, sorted.
//
// The cloud-side listing narrows to the longest /-aligned portion of the
// prefix — a token is an HMAC of a whole segment, so a partial one cannot be
// tokenized — and the recovered logical names are then filtered against the
// full prefix here. Arbitrary string prefixes are honoured exactly, at the
// honest cost of over-listing within one segment.
//
// Names come from each object's metadata mirror. An object whose mirror is
// missing or does not authenticate falls back to a full fetch of that object,
// whose header carries the authoritative copy — degraded, never silently
// wrong. An object that fails even there is reported in a joined error
// alongside the names that did resolve: the caller sees what could be read and
// is told, loudly, what could not.
func (s *Store) List(ctx context.Context, prefix string) ([]string, error) {
	entries, err := s.ListEntries(ctx, prefix)
	if entries == nil {
		// A provider failure carries nothing back. The distinction from an
		// empty listing is load-bearing: "no objects" and "could not look" are
		// different answers, and an empty slice would conflate them.
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Key
	}
	return names, err
}

// Entry is one listing entry with its logical name recovered, and everything
// an operator listing needs beside it. Size is the stored (ciphertext) size —
// what the cloud bills — and Created is when the cloud recorded the object.
type Entry struct {
	Key     string
	Stored  string
	Size    int64
	Created time.Time
}

// ListEntries is List with the sizes and timestamps kept, sorted by logical
// key. It is what `storage ls --long` and usage reporting read; List is the
// name-only projection of it that the frozen SDK contract asks for.
func (s *Store) ListEntries(ctx context.Context, prefix string) ([]Entry, error) {
	infos, err := s.provider.List(ctx, s.bucket, crypto.TokenPrefix(s.tokenKey, prefix))
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(infos))
	var failures []error
	for _, info := range infos {
		name, err := s.logicalName(ctx, info)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		entries = append(entries, Entry{Key: name, Stored: info.Name, Size: info.Size, Created: info.Created})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	return entries, errors.Join(failures...)
}

// WriteStream stores everything r yields under key, as a chunked v2 blob, with
// neither this process nor the cloud ever holding more than a frame.
//
// It is an upsert, exactly as Write is. The sealed name is minted before the
// upload begins because a streaming upload must declare its metadata before it
// can send a body.
func (s *Store) WriteStream(ctx context.Context, key string, r io.Reader) error {
	stored, err := s.StoredName(key)
	if err != nil {
		return err
	}
	kek, err := s.keys.ActiveKEK()
	if err != nil {
		return err
	}
	sealedName, err := crypto.SealName(s.nameKey, stored, key, rand.Reader)
	if err != nil {
		return err
	}

	// The crypto layer writes a blob; the provider reads one. A pipe joins them
	// without either side buffering the object.
	blobReader, blobWriter := io.Pipe()
	go func() {
		blobWriter.CloseWithError(crypto.SealStream(
			crypto.Key{ID: kek.ID.raw(), Material: kek.key},
			stored, key, sealedName, crypto.DefaultChunkExp,
			r, blobWriter, rand.Reader,
		))
	}()
	// Closing the read half unblocks the sealer if the provider gave up early,
	// so a failed upload cannot leave that goroutine wedged on a write.
	defer func() { _ = blobReader.Close() }()

	return s.provider.PutStream(ctx, s.bucket, StreamObject{
		Name: stored,
		Data: blobReader,
		Size: -1,
		Meta: map[string]string{MetaName: base64.StdEncoding.EncodeToString(sealedName)},
	})
}

// ReadStream writes the plaintext stored under key to w, one frame at a time,
// and accepts either blob format.
//
// It carries one caveat Read does not, and callers must honour it: v2
// authenticates per frame, so damage is detected when the reader reaches it —
// after earlier frames have already reached w. A non-nil error therefore means
// **the output is incomplete and must not be used**. Anything writing to a
// durable destination should stage it and commit only on success.
func (s *Store) ReadStream(ctx context.Context, key string, w io.Writer) error {
	stored, err := s.StoredName(key)
	if err != nil {
		return err
	}
	body, err := s.provider.GetStream(ctx, s.bucket, stored, 0, -1)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	return crypto.OpenStream(s.keys.lookup(), key, body, w)
}

// encodeMirror renders a sealed name for the provider metadata map.
func encodeMirror(sealed []byte) string { return base64.StdEncoding.EncodeToString(sealed) }

// bytesReader is bytes.NewReader, named here so rekey.go does not have to
// import bytes for one call.
func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// ValidateKey is the check every Store applies to a logical key before it
// derives a name from it, for a caller that has no Store yet: an upload
// that must refuse a key no store would take before it asks anyone to
// approve the write. It opens nothing, and like every Store refusal it
// names the rule broken, never the key.
func ValidateKey(key string) error { return crypto.ValidateLogicalKey(key) }

// StoredName returns the opaque path a logical key is stored under.
//
// It is the module's transparency surface: `datasphere ls --tokens` prints it
// so an operator can hold the stored name next to the logical one and see for
// themselves that the cloud holds neither the name nor the data.
func (s *Store) StoredName(key string) (string, error) {
	if err := crypto.ValidateLogicalKey(key); err != nil {
		return "", err
	}
	return crypto.TokenPath(s.tokenKey, key), nil
}

// StoredPrefix returns the opaque prefix a listing of this logical prefix
// actually queries the provider with.
//
// It is the companion to StoredName and exists for the same reason: the
// transparency surface. When a listing comes back empty there is otherwise
// nothing to distinguish "the prefix is genuinely empty" from "this keyring
// tokenizes it to somewhere nothing was ever written" — and those two have
// very different remedies. A tool that cannot show what it asked for cannot be
// debugged against a bucket it can only read through a keyring.
//
// The result narrows a listing rather than naming an object, so it is empty
// when the prefix has no /-aligned part to narrow with.
func (s *Store) StoredPrefix(prefix string) string {
	return crypto.TokenPrefix(s.tokenKey, prefix)
}

// Bucket is the bucket this Store writes to.
func (s *Store) Bucket() string { return s.bucket }

// logicalName recovers one listing entry's logical name, preferring the
// metadata mirror and falling back to the object's authoritative header.
func (s *Store) logicalName(ctx context.Context, info ObjectInfo) (string, error) {
	if mirror := info.Meta[MetaName]; mirror != "" {
		if sealed, err := base64.StdEncoding.DecodeString(mirror); err == nil {
			if name, err := crypto.OpenName(s.nameKey, info.Name, sealed); err == nil {
				return name, nil
			}
		}
	}
	// Only the header is needed, so only the header is fetched. Reading the
	// whole object here would mean downloading gigabytes of a streamed blob to
	// recover a name that lives in its first kilobyte — and this fallback runs
	// precisely when something is already wrong.
	head, err := s.header(ctx, info.Name)
	if err != nil {
		// A fetch that failed is an I/O problem and says so. Only the open
		// below can speak to whose object this is.
		return "", &NameError{Stored: info.Name, Err: err}
	}
	// Parsing and opening are separated deliberately, because the two failures
	// mean opposite things and HeaderName folds them together.
	//
	// A header that does not PARSE is structurally not a blob this module
	// wrote: wrong magic, wrong version, impossible lengths. No key can change
	// that, so it is damage and ErrIntegrity is exactly right.
	//
	// A header that parses and whose sealed name does not OPEN is an AEAD
	// failure, and in an instance holding several key spaces the overwhelmingly
	// likely cause is that this keyring did not write the object. Reporting
	// that as an integrity failure is what sent an operator hunting for
	// corruption on the Phase 4.3 walk.
	h, err := crypto.ParseHeader(head)
	if err != nil {
		return "", &NameError{Stored: info.Name, Err: err}
	}
	name, err := crypto.OpenName(s.nameKey, info.Name, h.SealedName)
	if err != nil {
		return "", &NameError{Stored: info.Name, Err: ErrForeignObject}
	}
	return name, nil
}

// NameError is a failure to recover one stored object's logical name, carrying
// the stored name so a caller spanning several key spaces can tell whether any
// OTHER key space managed it.
//
// That distinction is the whole point: an instance's listing asks every key
// space that could hold a prefix, and each is expected to fail on the others'
// objects. Only an object no key space can name is worth an operator's
// attention.
type NameError struct {
	Stored string
	Err    error
}

func (e *NameError) Error() string {
	return fmt.Sprintf("datasphere: recover name of stored object %s: %v", e.Stored, e.Err)
}

func (e *NameError) Unwrap() error { return e.Err }

// header fetches at most a blob's header. A short object simply yields fewer
// bytes, which is not an error — the header parser is what judges it.
func (s *Store) header(ctx context.Context, stored string) ([]byte, error) {
	body, err := s.provider.GetStream(ctx, s.bucket, stored, 0, crypto.MaxHeaderLen)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return io.ReadAll(io.LimitReader(body, crypto.MaxHeaderLen))
}
