package order

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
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
	if a.Key == nil || a.Key.Curve != elliptic.P256() {
		return nil, errAccount
	}
	der, err := x509.MarshalPKCS8PrivateKey(a.Key)
	if err != nil {
		return nil, errAccount
	}
	return map[string][]byte{
		AddressFile: []byte(a.Address),
		KeyFile:     pem.EncodeToMemory(&pem.Block{Type: accountKeyBlock, Bytes: der}),
	}, nil
}

// ParseAccount reads what Files wrote, and nothing else.
//
// The key is on P-256, because that is the one kind of signature that every
// authority must accept (RFC 8555, section 6.2).
func ParseAccount(address, key []byte) (Account, error) {
	if _, err := authority.ByAccount(string(address)); err != nil {
		return Account{}, err
	}
	block, _ := pem.Decode(key)
	if block == nil || block.Type != accountKeyBlock || !bytes.Equal(pem.EncodeToMemory(block), key) {
		return Account{}, errAccount
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	private, ok := parsed.(*ecdsa.PrivateKey)
	if err != nil || !ok || private.Curve != elliptic.P256() {
		return Account{}, errAccount
	}
	return Account{Address: string(address), Key: private}, nil
}
