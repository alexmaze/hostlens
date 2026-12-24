package release

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestSignatureBoundary(t *testing.T) {
	dir := t.TempDir()
	pub, key, _ := ed25519.GenerateKey(nil)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("test.pem", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	for _, a := range []string{"amd64", "arm64"} {
		write("hostlens-linux-"+a, []byte(a))
	}
	p, err := Sign(dir, "test", "1.2.3", "abcdef", key)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Save(dir); err != nil {
		t.Fatal(err)
	}
	p, err = Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, err := p.Verify(dir, "1.2.3", "1.2.2")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "hostlens-linux-amd64")
	if err = m.Check("hostlens-linux-amd64", path); err != nil {
		t.Fatal(err)
	}
	if err = m.Check("hostlens-linux-arm64", path); err == nil {
		t.Fatal("wrong architecture")
	}
	write("hostlens-linux-amd64", []byte("alter"))
	if err = m.Check("hostlens-linux-amd64", path); err == nil {
		t.Fatal("tampering")
	}
	for _, tc := range []struct {
		p                    Proof
		dir, target, current string
	}{
		{p, dir, "1.2.3", "1.2.4"}, {p, dir, "1.2.4", "1.2.2"}, {p, t.TempDir(), "1.2.3", "1.2.2"},
		{Proof{Data: p.Data}, dir, "1.2.3", "1.2.2"}, {Proof{append(p.Data, ' '), p.Signature}, dir, "1.2.3", "1.2.2"},
	} {
		if _, e := tc.p.Verify(tc.dir, tc.target, tc.current); e == nil {
			t.Fatal("untrusted metadata accepted")
		}
	}
}
