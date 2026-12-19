//go:build unix

package devicekey

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// ADR 0024 M3b.14, builder B (T-B1a, H7): AnchorToRemove reads a role's
// anchor certificate from a store opened for a removal, whatever the mode,
// and never a key, so install --abandon prints the exact teardown of a
// pending install whose store other accounts can reach before it erases it.

// m3b14Anchor is AnchorToRemove(r) on s, failing the test if it does not
// return within 10 s: an open of a FIFO blocks until a writer opens it, so a
// call that opened one would not return.
func m3b14Anchor(t *testing.T, s *Store, r Role) ([]byte, RoleID, error) {
	t.Helper()
	type result struct {
		der []byte
		id  RoleID
		err error
	}
	done := make(chan result, 1)
	go func() {
		der, id, err := s.AnchorToRemove(r)
		done <- result{der, id, err}
	}()
	select {
	case res := <-done:
		return res.der, res.id, res.err
	case <-time.After(10 * time.Second):
		t.Fatal("AnchorToRemove did not return in 10 s: it opened a file it should not")
		return nil, RoleID{}, nil
	}
}

// m3b14Same fails t unless der and id are ident's anchor and role ID.
func m3b14Same(t *testing.T, what string, ident Identity, der []byte, id RoleID, err error) {
	t.Helper()
	if err != nil {
		t.Errorf("%s: AnchorToRemove(%s) = %v", what, ident.Role(), err)
		return
	}
	if !bytes.Equal(der, ident.AnchorDER()) || !id.Equal(ident.ID()) {
		t.Errorf("%s: AnchorToRemove(%s) is not the enrolled anchor and ID", what, ident.Role())
	}
}

// At 0700, and with the store's directory, a role's or both at a mode other
// accounts can reach, AnchorToRemove on a Store from OpenForRemoval gives
// each role's anchor DER and ID, Certificates' own; and a store's widened
// anchor.crt is read too. Every key file made unreadable (0000) or a FIFO,
// which an open blocks on, changes nothing: no key is opened.
func TestAnchorToRemoveReadsAWidenedStore(t *testing.T) {
	for _, mode := range []fs.FileMode{0o700, 0o755, 0o777} {
		for _, which := range []string{"the store", "the roles", "both"} {
			t.Run(which+" at "+mode.String(), func(t *testing.T) {
				s, dir, ids := enrolBoth(t)
				for _, ident := range ids {
					a, _, id, err := s.Certificates(ident.Role())
					if err != nil || !bytes.Equal(a, ident.AnchorDER()) || !id.Equal(ident.ID()) {
						t.Fatalf("Certificates(%s) is not the enrolled anchor: %v", ident.Role(), err)
					}
				}
				var widen []string
				switch which {
				case "the store":
					widen = []string{dir}
				case "the roles":
					widen = []string{filepath.Join(dir, "reader"), filepath.Join(dir, "writer")}
				default:
					widen = []string{dir, filepath.Join(dir, "reader"), filepath.Join(dir, "writer")}
				}
				for _, p := range widen {
					if err := os.Chmod(p, mode); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Chmod(filepath.Join(dir, "writer", anchorCertName), 0o644); err != nil {
					t.Fatal(err)
				}
				removal, err := OpenForRemoval(dir)
				if err != nil {
					t.Fatalf("OpenForRemoval: %v", err)
				}
				for _, ident := range ids {
					der, id, err := m3b14Anchor(t, removal, ident.Role())
					m3b14Same(t, which, ident, der, id, err)
				}
			})
		}
	}
	t.Run("no key is opened", func(t *testing.T) {
		_, dir, ids := enrolBoth(t)
		for _, role := range []string{"reader", "writer"} {
			for _, f := range []string{anchorKeyName, leafKeyName} {
				if err := os.Chmod(filepath.Join(dir, role, f), 0o000); err != nil {
					t.Fatal(err)
				}
			}
		}
		removal, err := OpenForRemoval(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, ident := range ids {
			der, id, err := m3b14Anchor(t, removal, ident.Role())
			m3b14Same(t, "unreadable keys", ident, der, id, err)
		}
		for _, role := range []string{"reader", "writer"} {
			for _, f := range []string{anchorKeyName, leafKeyName, leafCertName, enrollingName} {
				p := filepath.Join(dir, role, f)
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
				if err := syscall.Mkfifo(p, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, ident := range ids {
			der, id, err := m3b14Anchor(t, removal, ident.Role())
			m3b14Same(t, "FIFOs in every other file's place", ident, der, id, err)
		}
	})
}

// An absent role is ErrNoRole; no role at all is refused; a symbolic link in
// place of anchor.crt, of the role's directory or of the store's directory,
// to a file or directory outside the store or to the other role's inside it,
// a directory or a FIFO in place of anchor.crt, and an anchor.crt swapped
// between its Lstat and its open, are ErrUnsafeMode, the link's target
// untouched; and an anchor that is not a CA, whose CN is not a role ID, or
// that does not parse, is ErrInconsistent.
func TestAnchorToRemoveRefusals(t *testing.T) {
	t.Run("an absent role", func(t *testing.T) {
		_, dir, _ := enrolBoth(t)
		if err := os.RemoveAll(filepath.Join(dir, "writer")); err != nil {
			t.Fatal(err)
		}
		removal, err := OpenForRemoval(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := m3b14Anchor(t, removal, Writer); !errors.Is(err, ErrNoRole) {
			t.Errorf("AnchorToRemove of an absent role = %v; want ErrNoRole", err)
		}
		if _, _, err := m3b14Anchor(t, removal, Role(0)); err == nil || errors.Is(err, ErrNoRole) {
			t.Errorf("AnchorToRemove of no role = %v; want a refusal of the role", err)
		}
	})
	unsafeRows := []struct {
		name string
		put  func(t *testing.T, dir string) (target string)
	}{
		{"a link in place of anchor.crt", func(t *testing.T, dir string) string {
			p := filepath.Join(dir, "reader", anchorCertName)
			target := filepath.Join(t.TempDir(), anchorCertName)
			if err := os.Rename(p, target); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
			return target
		}},
		{"a link in place of anchor.crt to another role's", func(t *testing.T, dir string) string {
			p := filepath.Join(dir, "reader", anchorCertName)
			if err := os.Remove(p); err != nil || os.Symlink(filepath.Join("..", "writer", anchorCertName), p) != nil {
				t.Fatal("the link could not be made")
			}
			return filepath.Join(dir, "writer", anchorCertName)
		}},
		{"a link in place of the role directory to another role's", func(t *testing.T, dir string) string {
			p := filepath.Join(dir, "reader")
			if err := os.RemoveAll(p); err != nil || os.Symlink("writer", p) != nil {
				t.Fatal("the link could not be made")
			}
			return filepath.Join(dir, "writer", anchorCertName)
		}},
		{"a link in place of the role directory", func(t *testing.T, dir string) string {
			p := filepath.Join(dir, "reader")
			target := filepath.Join(t.TempDir(), "reader")
			if err := os.Rename(p, target); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(target, anchorCertName)
		}},
		{"a directory in place of anchor.crt", func(t *testing.T, dir string) string {
			p := filepath.Join(dir, "reader", anchorCertName)
			if err := os.Remove(p); err != nil || os.Mkdir(p, 0o700) != nil {
				t.Fatal("the directory could not be made")
			}
			return ""
		}},
		{"a FIFO in place of anchor.crt", func(t *testing.T, dir string) string {
			p := filepath.Join(dir, "reader", anchorCertName)
			if err := os.Remove(p); err != nil || syscall.Mkfifo(p, 0o600) != nil {
				t.Fatal("the FIFO could not be made")
			}
			return ""
		}},
		{"a file in place of the role directory", func(t *testing.T, dir string) string {
			p := filepath.Join(dir, "reader")
			if err := os.RemoveAll(p); err != nil || os.WriteFile(p, []byte("x"), 0o600) != nil {
				t.Fatal("the file could not be made")
			}
			return ""
		}},
	}
	for _, row := range unsafeRows {
		t.Run(row.name, func(t *testing.T) {
			_, dir, _ := enrolBoth(t)
			target := row.put(t, dir)
			var before []byte
			if target != "" {
				before, _ = os.ReadFile(target)
			}
			removal, err := OpenForRemoval(dir)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := m3b14Anchor(t, removal, Reader); !errors.Is(err, ErrUnsafeMode) {
				t.Errorf("AnchorToRemove = %v; want ErrUnsafeMode", err)
			}
			if target != "" {
				if after, err := os.ReadFile(target); err != nil || !bytes.Equal(before, after) {
					t.Errorf("the link's target changed: %v", err)
				}
			}
		})
	}
	// An anchor.crt swapped for another file between AnchorToRemove's Lstat
	// and its open is refused: the file opened is not the one checked.
	t.Run("an anchor swapped after its Lstat", func(t *testing.T) {
		_, dir, _ := enrolBoth(t)
		removal, err := OpenForRemoval(dir)
		if err != nil {
			t.Fatal(err)
		}
		removal.hooks.afterLstat = func(rel string) {
			if rel == "reader/"+anchorCertName {
				if err := os.Rename(filepath.Join(dir, "writer", anchorCertName), filepath.Join(dir, "reader", anchorCertName)); err != nil {
					t.Error("the swap could not be made")
				}
			}
		}
		if _, _, err := m3b14Anchor(t, removal, Reader); !errors.Is(err, ErrUnsafeMode) {
			t.Errorf("AnchorToRemove of a swapped anchor = %v; want ErrUnsafeMode", err)
		}
	})
	t.Run("a link in place of the store after its open", func(t *testing.T) {
		_, dir, _ := enrolBoth(t)
		removal, err := OpenForRemoval(dir)
		if err != nil {
			t.Fatal(err)
		}
		moved := filepath.Join(t.TempDir(), "identity")
		if err := os.Rename(dir, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, dir); err != nil {
			t.Fatal(err)
		}
		if _, _, err := m3b14Anchor(t, removal, Reader); !errors.Is(err, ErrUnsafeMode) {
			t.Errorf("AnchorToRemove through a linked store = %v; want ErrUnsafeMode", err)
		}
	})
	for _, row := range []struct {
		name string
		der  func(t *testing.T, ids []Identity) []byte
	}{
		{"an anchor that is not a CA", func(t *testing.T, ids []Identity) []byte { return ids[0].LeafDER() }},
		{"an anchor whose CN is no role ID", func(t *testing.T, _ []Identity) []byte { return m3b14SelfSigned(t, "not a role id") }},
		{"an anchor that does not parse", func(*testing.T, []Identity) []byte { return []byte("not DER") }},
	} {
		t.Run(row.name, func(t *testing.T) {
			_, dir, ids := enrolBoth(t)
			p := filepath.Join(dir, "reader", anchorCertName)
			if err := os.WriteFile(p, encodeCert(row.der(t, ids)), 0o600); err != nil {
				t.Fatal(err)
			}
			removal, err := OpenForRemoval(dir)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := m3b14Anchor(t, removal, Reader); !errors.Is(err, ErrInconsistent) {
				t.Errorf("AnchorToRemove = %v; want ErrInconsistent", err)
			}
			if der, id, err := m3b14Anchor(t, removal, Writer); err != nil {
				t.Errorf("the writer's anchor beside a bad reader's: %v", err)
			} else {
				m3b14Same(t, "the writer beside a bad reader", ids[1], der, id, nil)
			}
		})
	}
}

// m3b14SelfSigned is a self-signed CA certificate whose CN is cn.
func m3b14SelfSigned(t *testing.T, cn string) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn},
		NotBefore: t0, NotAfter: t0.Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return der
}
