package dns

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type SecretBox struct {
	key        []byte
	keyVersion int
}

func NewSecretBox(key []byte) (*SecretBox, error) {
	if len(key) != 32 {
		return nil, errors.New("主密钥必须是 32 字节")
	}
	cp := make([]byte, 32)
	copy(cp, key)
	return &SecretBox{key: cp, keyVersion: 1}, nil
}

func parseMasterKey(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if len(s) == 64 {
		if b, err := hex.DecodeString(s); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, errors.New("主密钥必须是 32 字节（base64 或 64 位 hex）")
}

func LoadSecretBox(explicit string, dnsDir string) (*SecretBox, error) {
	if strings.TrimSpace(explicit) == "" {
		if env := strings.TrimSpace(os.Getenv("HOSTLENS_DNS_MASTER_KEY")); env != "" {
			explicit = env
		} else if env := strings.TrimSpace(os.Getenv("DNSIT_MASTER_KEY")); env != "" {
			explicit = env
		}
	}
	if strings.TrimSpace(explicit) != "" {
		k, err := parseMasterKey(explicit)
		if err != nil {
			return nil, err
		}
		return NewSecretBox(k)
	}

	return LoadFileSecretBox(dnsDir)
}

// LoadFileSecretBox uses a directory-specific key independent of DNS settings.
func LoadFileSecretBox(dnsDir string) (*SecretBox, error) {
	keyPath := filepath.Join(dnsDir, "master.key")
	if data, err := os.ReadFile(keyPath); err == nil {
		k, perr := parseMasterKey(string(data))
		if perr != nil {
			return nil, fmt.Errorf("主密钥文件损坏 %s: %w", keyPath, perr)
		}
		return NewSecretBox(k)
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	if err := os.MkdirAll(dnsDir, 0o700); err != nil {
		return nil, err
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	encoded := base64.StdEncoding.EncodeToString(k)
	if err := os.WriteFile(keyPath, []byte(encoded), 0o600); err != nil {
		return nil, err
	}
	return NewSecretBox(k)
}

func (b *SecretBox) Encrypt(plaintext string, aad string) (SealedSecret, error) {
	block, err := aes.NewCipher(b.key)
	if err != nil {
		return SealedSecret{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return SealedSecret{}, err
	}
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return SealedSecret{}, err
	}
	sealed := gcm.Seal(nil, iv, []byte(plaintext), []byte(aad))
	tagSize := gcm.Overhead()
	cipherBytes := sealed[:len(sealed)-tagSize]
	tagBytes := sealed[len(sealed)-tagSize:]
	return SealedSecret{
		Cipher:     base64.StdEncoding.EncodeToString(cipherBytes),
		IV:         base64.StdEncoding.EncodeToString(iv),
		Tag:        base64.StdEncoding.EncodeToString(tagBytes),
		KeyVersion: b.keyVersion,
	}, nil
}

func (b *SecretBox) Decrypt(s SealedSecret, aad string) (string, error) {
	block, err := aes.NewCipher(b.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	iv, err := base64.StdEncoding.DecodeString(s.IV)
	if err != nil {
		return "", err
	}
	if len(iv) != gcm.NonceSize() {
		return "", errors.New("无效的加密数据")
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(s.Cipher)
	if err != nil {
		return "", err
	}
	tagBytes, err := base64.StdEncoding.DecodeString(s.Tag)
	if err != nil {
		return "", err
	}
	combined := make([]byte, 0, len(cipherBytes)+len(tagBytes))
	combined = append(combined, cipherBytes...)
	combined = append(combined, tagBytes...)
	plain, err := gcm.Open(nil, iv, combined, []byte(aad))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func MaskAccessKey(id string) string {
	id = strings.TrimSpace(id)
	if len(id) <= 4 {
		return "****"
	}
	if len(id) <= 10 {
		return id[:2] + "****" + id[len(id)-2:]
	}
	return id[:4] + "****" + id[len(id)-4:]
}

var (
	reAliKey = regexp.MustCompile(`LTAI[A-Za-z0-9]{8,}`)
	reTxKey  = regexp.MustCompile(`AKID[A-Za-z0-9]{8,}`)
)

func RedactSecrets(text string) string {
	text = reAliKey.ReplaceAllString(text, "LTAI****")
	text = reTxKey.ReplaceAllString(text, "AKID****")
	return text
}
