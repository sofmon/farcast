package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

// Public is what this machine keeps about the public side of an instance (ADR
// 0026). What is open stands in the instance's route record, in the cluster.
// Here is what the record cannot say: which addresses were asked for, also those
// that nothing uses, because each of them costs money until it is given back.
//
// Nothing secret lives here. The keys of the account at the certificate
// authority are files of their own (PublicKeyFile).
type Public struct {
	// Account is the account at the certificate authority that this machine
	// last wrote into the route record, or saw there with the operator's
	// consent. It is noted before the record is written. Another one there is a
	// change that this machine did not make.
	Account string `yaml:"account,omitempty"`
	// Addresses are the reserved addresses that this machine knows of, in the
	// order in which it learned of them. None is ever taken out: nobody tells
	// farcast that an address was given back.
	Addresses []PublicAddress `yaml:"addresses,omitempty"`
}

// PublicAddress is one reserved address of the instance.
type PublicAddress struct {
	// Name is the address's name at the provider. It says nothing of FarCast
	// or of the instance.
	Name string `yaml:"name"`
	// ShownAt is when this machine last showed the block that reserves it. Zero
	// for one that this machine knows from the route record alone.
	ShownAt time.Time `yaml:"shown_at,omitzero"`
	// Address is the number, "" while nobody has said it here.
	Address string `yaml:"address,omitempty"`
	// Line is true while Address is from the line that the block printed, and
	// no opening has used it yet. A line is good for one opening.
	Line bool `yaml:"line,omitempty"`
}

// AccountHere is Account, "" on an instance with nothing public.
func (p *Public) AccountHere() string {
	if p == nil {
		return ""
	}
	return p.Account
}

// address is the entry of name, made when there is none.
func (p *Public) address(name string) *PublicAddress {
	i := slices.IndexFunc(p.Addresses, func(a PublicAddress) bool { return a.Name == name })
	if i < 0 {
		i = len(p.Addresses)
		p.Addresses = append(p.Addresses, PublicAddress{Name: name})
	}
	return &p.Addresses[i]
}

// Of is what this machine knows of the address name.
func (p *Public) Of(name string) (PublicAddress, bool) {
	if p == nil {
		return PublicAddress{}, false
	}
	i := slices.IndexFunc(p.Addresses, func(a PublicAddress) bool { return a.Name == name })
	if i < 0 {
		return PublicAddress{}, false
	}
	return p.Addresses[i], true
}

// LastShown is the address whose block this machine showed last.
func (p *Public) LastShown() (PublicAddress, bool) {
	if p == nil || len(p.Addresses) == 0 {
		return PublicAddress{}, false
	}
	last := slices.MaxFunc(p.Addresses, func(a, b PublicAddress) int { return a.ShownAt.Compare(b.ShownAt) })
	return last, !last.ShownAt.IsZero()
}

// Show notes that the block for the address name is about to be shown. It is
// saved before the block is printed: afterwards the address may exist. A number
// from an earlier opening is forgotten, because the block reserves a new one when
// the old one was given back.
func (p *Public) Show(name string, now time.Time) {
	a := p.address(name)
	a.ShownAt = now.UTC().Truncate(time.Second)
	if !a.Line {
		a.Address = ""
	}
}

// TakeLine notes the number that the block of name printed. It takes the place
// of an earlier one.
func (p *Public) TakeLine(name, number string) {
	a := p.address(name)
	a.Address, a.Line = number, true
}

// ForgetLine makes the number of name one that no opening may use. The number
// stays, to be told to the operator.
func (p *Public) ForgetLine(name string) {
	if _, known := p.Of(name); known {
		p.address(name).Line = false
	}
}

// Learn notes the address that the route record names. A number from a line
// stays: only the block says what is reserved now.
func (p *Public) Learn(name, number string) {
	if a := p.address(name); !a.Line {
		a.Address = number
	}
}

// ------------------------------------------------------------------ the account's keys

// publicSubdir holds the keys of the instance's account at the certificate
// authority.
const publicSubdir = "concourse"

// PublicKeyFile is the key of the account that the route record names.
const PublicKeyFile = "account.key"

// NewPublicKeyFile is the key of an account at the authority that no route
// record names yet. It is saved before the account is opened, and used again
// when it is there, so that a stopped command leaves no account behind that
// nobody can close.
func NewPublicKeyFile(authority string) string { return "account.new." + authority + ".key" }

// AuthorityOfNewKey is the authority that NewPublicKeyFile named file for, and
// ok false for any other file.
func AuthorityOfNewKey(file string) (authority string, ok bool) {
	m := publicKeyFile.FindStringSubmatch(file)
	if m == nil || m[1] == "" {
		return "", false
	}
	return m[1], true
}

var publicKeyFile = regexp.MustCompile(`^account(?:\.new\.([a-z]+(?:-[a-z]+)*)|\.old\.[1-9][0-9]{0,3})?\.key$`)

// publicKeyPath is the place of file, after the checks that every use of it
// needs: none of the folders on the way may be a link or, when private, open to
// other accounts of this machine.
func (d Dir) publicKeyPath(name, file string, private bool) (string, error) {
	if err := ValidateInstanceName(name); err != nil {
		return "", err
	}
	if !publicKeyFile.MatchString(file) {
		return "", fmt.Errorf("%q is not a file for the key of a certificate account", file)
	}
	if err := d.checkTree(d.instancesDir(), name, publicSubdir, private); err != nil {
		return "", err
	}
	return filepath.Join(d.instanceDir(name), publicSubdir, file), nil
}

// LoadPublicKey reads a key file, ok false when there is none. One that other
// accounts of this machine can read is refused, because its key may be known.
func (d Dir) LoadPublicKey(name, file string) (data []byte, ok bool, err error) {
	path, err := d.publicKeyPath(name, file, true)
	if err != nil {
		return nil, false, err
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, d.relPath(err)
	}
	if err := d.fileRefused(path, fi); err != nil {
		return nil, false, err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, false, fmt.Errorf("%s is mode %04o, which other accounts on this machine can read: %w", d.rel(path), fi.Mode().Perm(), ErrUnsafePath)
	}
	data, err = d.readFile(path)
	return data, err == nil, err
}

// SavePublicKey writes a key file, whole or not at all.
func (d Dir) SavePublicKey(name, file string, data []byte) error {
	return d.writePublicKey(name, file, data, (*stagedFile).place)
}

// CreatePublicKey is SavePublicKey for a new key. When the file is there, it is
// left as it is, and the error matches fs.ErrExist: another command may have
// opened an account with the key in it.
func (d Dir) CreatePublicKey(name, file string, data []byte) error {
	return d.writePublicKey(name, file, data, func(s *stagedFile) error {
		if err := os.Link(s.tmp, s.path); err != nil {
			return d.fileErr("write %s", s.path, err)
		}
		return nil
	})
}

func (d Dir) writePublicKey(name, file string, data []byte, place func(*stagedFile) error) error {
	path, err := d.publicKeyPath(name, file, true)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return fmt.Errorf("write %s: there is no key", d.rel(path))
	}
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return d.fileErr("create %s", filepath.Dir(path), err)
	}
	s, err := d.stageFile(path, data)
	if err != nil {
		return err
	}
	defer s.drop()
	return place(s)
}

// KeepPublicKey makes file the key of the account that the route record names.
// The one before has another name by then: RetirePublicKey.
func (d Dir) KeepPublicKey(name, file string) error {
	return d.movePublicKey(name, file, PublicKeyFile)
}

// RetirePublicKey gives the key of an account that was replaced a name of its
// own, until the account is closed.
func (d Dir) RetirePublicKey(name, file string) (now string, err error) {
	for n := 1; ; n++ {
		now = fmt.Sprintf("account.old.%d.key", n)
		if err = d.movePublicKey(name, file, now); !errors.Is(err, fs.ErrExist) {
			return now, err
		}
	}
}

// movePublicKey never takes the place of another file: its key may be the only
// one that can close an account. A stop in between leaves the key under both
// names.
func (d Dir) movePublicKey(name, file, to string) error {
	from, err := d.publicKeyPath(name, file, true)
	if err != nil {
		return err
	}
	path, err := d.publicKeyPath(name, to, true)
	if err != nil {
		return err
	}
	if err := os.Link(from, path); err != nil {
		return d.fileErr("write %s", path, err)
	}
	return d.DropPublicKey(name, file)
}

// DropPublicKey removes the key of an account that is closed.
func (d Dir) DropPublicKey(name, file string) error {
	path, err := d.publicKeyPath(name, file, true)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return d.fileErr("remove %s", path, err)
	}
	return nil
}

// PublicKeys are the key files that are there, the recorded account's first. It
// opens none of them, and a folder that others can reach is no reason not to
// say what is in it.
func (d Dir) PublicKeys(name string) ([]string, error) {
	path, err := d.publicKeyPath(name, PublicKeyFile, false)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, d.relPath(err)
	}
	var files []string
	for _, e := range entries {
		if publicKeyFile.MatchString(e.Name()) {
			files = append(files, e.Name())
		}
	}
	slices.SortFunc(files, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
	})
	return files, nil
}
