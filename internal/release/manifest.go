// Package release verifies signed metadata before any downloaded code is run.
package release

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"hostlens/internal/version"
)

const DefaultKeys = "/etc/hostlens/release-keys.d"
const MaxSize = 256 << 20

var idPattern = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([+-][a-zA-Z0-9.+-]+)?$`)

type Asset struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type Manifest struct {
	KeyID   string           `json:"key_id"`
	Version string           `json:"version"`
	Commit  string           `json:"commit"`
	Assets  map[string]Asset `json:"assets"`
}
type Proof struct {
	Data      []byte `json:"manifest"`
	Signature []byte `json:"signature"`
}

func Inspect(path string) (Asset, error) {
	f, err := os.Open(path)
	if err != nil {
		return Asset{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, MaxSize+1))
	if err != nil {
		return Asset{}, err
	}
	if n <= 0 || n > MaxSize {
		return Asset{}, errors.New("invalid binary size")
	}
	return Asset{n, hex.EncodeToString(h.Sum(nil))}, nil
}

func (m Manifest) validate() error {
	if !idPattern.MatchString(m.KeyID) || !versionPattern.MatchString(m.Version) || m.Commit == "" || len(m.Assets) == 0 {
		return errors.New("invalid manifest")
	}
	for name, a := range m.Assets {
		_, err := hex.DecodeString(a.SHA256)
		if (name != "hostlens-linux-amd64" && name != "hostlens-linux-arm64") || err != nil || len(a.SHA256) != 64 || a.Size <= 0 || a.Size > MaxSize {
			return fmt.Errorf("invalid asset: %s", name)
		}
	}
	return nil
}

func (p Proof) Verify(keys, target, current string) (Manifest, error) {
	var m Manifest
	if len(p.Data) > 16384 || json.Unmarshal(p.Data, &m) != nil || m.validate() != nil {
		return m, errors.New("invalid release manifest")
	}
	if keys == "" {
		keys = DefaultKeys
	}
	body, err := os.ReadFile(filepath.Join(keys, m.KeyID+".pem"))
	if err != nil {
		return m, errors.New("untrusted release key")
	}
	b, _ := pem.Decode(body)
	if b == nil {
		return m, errors.New("invalid public key")
	}
	pub, err := x509.ParsePKIXPublicKey(b.Bytes)
	k, ok := pub.(ed25519.PublicKey)
	if err != nil || !ok || !ed25519.Verify(k, p.Data, p.Signature) {
		return m, errors.New("release signature verification failed")
	}
	if m.Version != target || version.CompareSemVer(m.Version, current) < 0 {
		return m, errors.New("version mismatch or downgrade")
	}
	return m, nil
}
func (m Manifest) Check(name, path string) error {
	want, ok := m.Assets[name]
	if !ok {
		return errors.New("platform missing from signed manifest")
	}
	got, err := Inspect(path)
	if err != nil {
		return err
	}
	if want != got {
		return errors.New("signed size or hash mismatch")
	}
	return nil
}
func Read(dir string) (Proof, error) {
	var p Proof
	var err error
	if p.Data, err = os.ReadFile(filepath.Join(dir, "manifest.json")); err != nil {
		return p, err
	}
	p.Signature, err = os.ReadFile(filepath.Join(dir, "manifest.sig"))
	return p, err
}
func (p Proof) Save(dir string) error {
	for name, data := range map[string][]byte{"manifest.json": p.Data, "manifest.sig": p.Signature} {
		f, err := os.CreateTemp(dir, ".manifest-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(data)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if err = os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

func Sign(dir, keyID, ver, commit string, key ed25519.PrivateKey) (Proof, error) {
	m := Manifest{keyID, ver, commit, map[string]Asset{}}
	for _, name := range []string{"hostlens-linux-amd64", "hostlens-linux-arm64"} {
		asset, err := Inspect(filepath.Join(dir, name))
		if err != nil {
			return Proof{}, err
		}
		m.Assets[name] = asset
	}
	if err := m.validate(); err != nil {
		return Proof{}, err
	}
	data, err := json.Marshal(m)
	if err != nil {
		return Proof{}, err
	}
	return Proof{data, ed25519.Sign(key, data)}, nil
}

func CheckDirectory(dir, target, current string) error {
	proof, err := Read(dir)
	if err != nil {
		return err
	}
	m, err := proof.Verify("", target, current)
	if err != nil {
		return err
	}
	for _, name := range []string{"hostlens-linux-amd64", "hostlens-linux-arm64"} {
		if err := m.Check(name, filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}
