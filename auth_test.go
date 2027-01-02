package sshchat

import (
	"crypto/rand"
	"crypto/rsa"
	"io"
	"testing"

	"golang.org/x/crypto/ssh"
)

func NewRandomPublicKey(bits int) (ssh.PublicKey, error) {
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return nil, err
	}

	return ssh.NewPublicKey(key.Public())
}

func ClonePublicKey(key ssh.PublicKey) (ssh.PublicKey, error) {
	return ssh.ParsePublicKey(key.Marshal())
}

func TestAuthAllowlist(t *testing.T) {
	key, err := NewRandomPublicKey(2048)
	if err != nil {
		t.Fatal(err)
	}

	auth := NewAuth()
	err = auth.CheckPublicKey(key)
	if err != nil {
		t.Error("Failed to permit in default state:", err)
	}

	auth.Allowlist(key, 0)
	auth.SetAllowlistMode(true)

	keyClone, err := ClonePublicKey(key)
	if err != nil {
		t.Fatal(err)
	}

	if string(keyClone.Marshal()) != string(key.Marshal()) {
		t.Error("Clone key does not match.")
	}

	err = auth.CheckPublicKey(keyClone)
	if err != nil {
		t.Error("Failed to permit allowlisted:", err)
	}

	key2, err := NewRandomPublicKey(2048)
	if err != nil {
		t.Fatal(err)
	}

	err = auth.CheckPublicKey(key2)
	if err == nil {
		t.Error("Failed to restrict not allowlisted:", err)
	}
}

func TestAuthPassphrases(t *testing.T) {
	auth := NewAuth()

	if auth.AcceptPassphrase() {
		t.Error("Doesn't known it won't accept passphrases.")
	}
	auth.SetPassphrase("")
	if auth.AcceptPassphrase() {
		t.Error("Doesn't known it won't accept passphrases.")
	}

	err := auth.CheckPassphrase("Pa$$w0rd")
	if err == nil {
		t.Error("Failed to deny without passphrase:", err)
	}

	auth.SetPassphrase("Pa$$w0rd")

	err = auth.CheckPassphrase("Pa$$w0rd")
	if err != nil {
		t.Error("Failed to allow vaild passphrase:", err)
	}

	err = auth.CheckPassphrase("something else")
	if err == nil {
		t.Error("Failed to restrict wrong passphrase:", err)
	}

	auth.SetPassphrase("")
	if auth.AcceptPassphrase() {
		t.Error("Didn't clear passphrase.")
	}
}

func TestBanQuery(t *testing.T) {
	auth := NewAuth()
	for _, query := range []string{"client=foo ip=bad", "ip=127.0.0.1 unknown=x", "client=", "client=foo invalid", "1m"} {
		if err := auth.BanQuery(query); err == nil {
			t.Errorf("accepted %q", query)
		}
		if ips, keys, clients := auth.Banned(); len(ips)+len(keys)+len(clients) != 0 {
			t.Fatalf("partially applied %q: %v %v %v", query, ips, keys, clients)
		}
	}

	if err := auth.BanQuery("ip=127.0.0.1 client=foo 1m"); err != nil {
		t.Fatal(err)
	}
	ips, _, clients := auth.Banned()
	if len(ips) != 1 || ips[0] != "127.0.0.1" || len(clients) != 1 || clients[0] != "foo" {
		t.Errorf("unexpected bans: %v %v", ips, clients)
	}
}

func TestAllowlistReload(t *testing.T) {
	key, err := NewRandomPublicKey(2048)
	if err != nil {
		t.Fatal(err)
	}
	auth := NewAuth()
	auth.SetAllowlistMode(true)
	auth.Allowlist(key, 0)
	auth.allowlistLoader = func() ([]ssh.PublicKey, error) { return nil, io.ErrUnexpectedEOF }
	if err := auth.reloadAllowlist(true); err != io.ErrUnexpectedEOF {
		t.Fatalf("unexpected reload error: %v", err)
	}
	if err := auth.CheckPublicKey(key); err != nil {
		t.Fatal("failed reload removed a valid key")
	}

	auth.allowlistLoader = func() ([]ssh.PublicKey, error) {
		return []ssh.PublicKey{checkedKey{key, auth, t}}, nil
	}
	if err := auth.reloadAllowlist(true); err != nil {
		t.Fatal(err)
	}
	if err := auth.CheckPublicKey(key); err != nil {
		t.Fatal(err)
	}
}

type checkedKey struct {
	ssh.PublicKey
	auth *Auth
	t    *testing.T
}

func (key checkedKey) Marshal() []byte {
	if err := key.auth.CheckPublicKey(key.PublicKey); err != nil {
		key.t.Fatal("old allowlist was cleared before the new one was ready")
	}
	return key.PublicKey.Marshal()
}
