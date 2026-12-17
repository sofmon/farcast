package kube

import "testing"

// ADR 0024 M3b.12: FederationMode is the mode of the federation a
// federated credential exchanges through, for each of the two
// constructors, and none for a service-account key or the zero Credential.
// world's identity section compares it with the recorded endpoint's before
// it sends anything to IAM's API (cli's readIdentity).
func TestFederationModeOfEachConstructor(t *testing.T) {
	id := newFedIdentity(t, fedHexID)
	client := NewClientIdentity([][]byte{id.leafDER}, id.key)
	google, err := NewFederation()
	if err != nil {
		t.Fatal(err)
	}
	loopback, err := NewLoopbackFederation("127.0.0.1:1", "127.0.0.1:2", "127.0.0.1:3", fedPool(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		name string
		fed  *Federation
		role Identity
		want Mode
	}{
		{"Google's, the reader", google, Reader, ModeGoogle},
		{"Google's, the writer", google, Writer, ModeGoogle},
		{"loopback, the reader", loopback, Reader, ModeLoopback},
		{"loopback, the writer", loopback, Writer, ModeLoopback},
	} {
		t.Run(row.name, func(t *testing.T) {
			cred, err := NewFederatedCredential(row.fed, fedAudience, client, fedEmail, row.role)
			if err != nil {
				t.Fatal(err)
			}
			if mode, ok := cred.FederationMode(); !ok || mode != row.want {
				t.Errorf("FederationMode = %v, %v; want %v, true", mode, ok, row.want)
			}
			copied := cred
			if mode, ok := copied.FederationMode(); !ok || mode != row.want {
				t.Errorf("a copy's FederationMode = %v, %v; want %v, true", mode, ok, row.want)
			}
		})
	}
	for _, row := range []struct {
		name string
		cred Credential
	}{
		{"a service-account key", Credential{Email: fedEmail, PrivateKeyID: "k1", PrivateKeyPEM: []byte("not parsed")}},
		{"the zero Credential", Credential{}},
	} {
		t.Run(row.name, func(t *testing.T) {
			if mode, ok := row.cred.FederationMode(); ok || mode != 0 {
				t.Errorf("FederationMode = %v, %v; want none", mode, ok)
			}
		})
	}
}
