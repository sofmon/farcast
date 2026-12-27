package order

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"

	"github.com/sofmon/farcast/concourse/authority"
)

// The files of an instance's account at the certificate authority, in the Secret
// that farcast writes and the certificate renewer reads.
const (
	AddressFile = "account"
	KeyFile     = "account.key"
)

// Account is the instance's account at the certificate authority.
type Account struct {
	Address string
	Key     *ecdsa.PrivateKey
}

// errAccount says nothing about what is in the files. One of them is a key.
var errAccount = errors.New("the account at the certificate authority cannot be read, or its key is not on the curve P-256")

const accountKeyBlock = "PRIVATE KEY"

// Files are the account's two files.
func (a Account) Files() (map[string][]byte, error) {
	if _, err := authority.ByAccount(a.Address); err != nil {
		return nil, err
	}
	key, err := EncodeAccountKey(a.Key)
	if err != nil {
		return nil, err
	}
	return map[string][]byte{AddressFile: []byte(a.Address), KeyFile: key}, nil
}

// NewAccountKey makes the key of a new account.
//
// Whoever calls it saves the key before [Client.Open]. The key is the account:
// with it, an account whose opening was not heard of is found again, and without
// it nobody can close that account.
func NewAccountKey() (*ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, errors.New("this machine could not make a key")
	}
	return key, nil
}

// EncodeAccountKey writes the key alone, as the file [KeyFile] has it.
func EncodeAccountKey(key *ecdsa.PrivateKey) ([]byte, error) {
	if key == nil || key.Curve != elliptic.P256() {
		return nil, errAccount
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, errAccount
	}
	return pem.EncodeToMemory(&pem.Block{Type: accountKeyBlock, Bytes: der}), nil
}

// ParseAccount reads what Files wrote, and nothing else.
func ParseAccount(address, key []byte) (Account, error) {
	if _, err := authority.ByAccount(string(address)); err != nil {
		return Account{}, err
	}
	private, err := ParseAccountKey(key)
	if err != nil {
		return Account{}, err
	}
	return Account{Address: string(address), Key: private}, nil
}

// ParseAccountKey reads what EncodeAccountKey wrote, and nothing else.
//
// The key is on P-256, because that is the one kind of signature that every
// authority must accept (RFC 8555, section 6.2).
func ParseAccountKey(file []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(file)
	if block == nil || block.Type != accountKeyBlock || !bytes.Equal(pem.EncodeToMemory(block), file) {
		return nil, errAccount
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	private, ok := parsed.(*ecdsa.PrivateKey)
	if err != nil || !ok || private.Curve != elliptic.P256() {
		return nil, errAccount
	}
	return private, nil
}
