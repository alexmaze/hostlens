package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

const (
	argonMemory  uint32 = 64 * 1024 // 64 MiB
	argonTime    uint32 = 3
	argonThreads uint8  = 2
	argonKeyLen  uint32 = 32
	argonSaltLen        = 16

	MinPasswordLen = 8
	MaxPasswordLen = 128
)

// ValidatePasswordPolicy ensures a new password meets basic length rules.
func ValidatePasswordPolicy(password string) error {
	if len(password) < MinPasswordLen {
		return fmt.Errorf("密码长度至少需要 %d 位", MinPasswordLen)
	}
	if len(password) > MaxPasswordLen {
		return fmt.Errorf("密码长度不能超过 %d 位", MaxPasswordLen)
	}
	return nil
}

// HashPassword hashes password with Argon2id and encodes it in PHC string format.
func HashPassword(password string) (string, error) {
	if err := ValidatePasswordPolicy(password); err != nil {
		return "", err
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64Salt, b64Hash), nil
}

// VerifyPasswordHash checks password against an Argon2id PHC hash or legacy bcrypt hash.
func VerifyPasswordHash(password, encoded string) bool {
	if encoded == "" || password == "" {
		return false
	}
	if strings.HasPrefix(encoded, "$argon2id$") {
		return verifyArgon2id(password, encoded)
	}
	if strings.HasPrefix(encoded, "$2a$") || strings.HasPrefix(encoded, "$2b$") || strings.HasPrefix(encoded, "$2y$") {
		return bcrypt.CompareHashAndPassword([]byte(encoded), []byte(password)) == nil
	}
	return false
}

func verifyArgon2id(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	var memory, timeCost uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); err != nil {
		return false
	}
	if memory == 0 || timeCost == 0 || threads == 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return false
	}
	expectedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expectedHash) < 16 {
		return false
	}
	actualHash := argon2.IDKey([]byte(password), salt, timeCost, memory, threads, uint32(len(expectedHash)))
	return subtle.ConstantTimeCompare(actualHash, expectedHash) == 1
}

// ValidateUsername checks that the admin username is well-formed.
func ValidateUsername(username string) (string, error) {
	u := strings.TrimSpace(username)
	if len(u) < 2 || len(u) > 64 {
		return "", errors.New("用户名长度需在 2 到 64 个字符之间")
	}
	for _, r := range u {
		if r < 0x21 || r > 0x7e {
			return "", errors.New("用户名仅允许可见 ASCII 字符且不能包含空格")
		}
	}
	return u, nil
}
