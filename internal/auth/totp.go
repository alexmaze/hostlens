package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpPeriodSeconds = 30
	totpDigits        = 6
	totpSkewSteps     = 1
	totpIssuer        = "HostLens"

	recoveryCodeCount    = 10
	recoveryCodeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
)

// GenerateTOTPSecret generates a 160-bit random Base32-encoded TOTP secret (unpadded).
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate totp secret: %w", err)
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf), nil
}

// BuildOTPAuthURI constructs a standard otpauth:// URI for authenticator apps.
func BuildOTPAuthURI(accountName, secret string) string {
	label := url.PathEscape(fmt.Sprintf("%s:%s", totpIssuer, accountName))
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", totpIssuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return fmt.Sprintf("otpauth://totp/%s?%s", label, q.Encode())
}

// GenerateTOTPCode computes the 6-digit RFC 6238 TOTP code for a given time step.
func GenerateTOTPCode(secret string, step int64) (string, error) {
	norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(norm)
	if err != nil {
		return "", fmt.Errorf("decode totp secret: %w", err)
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))

	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	codeInt := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	otp := codeInt % 1000000
	return fmt.Sprintf("%06d", otp), nil
}

// VerifyTOTPCode verifies a 6-digit TOTP code against now (+/- 1 step) and rejects
// any step <= lastUsedStep to prevent replay within the same 30s window.
func VerifyTOTPCode(secret, code string, now time.Time, lastUsedStep int64) (int64, bool) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(cleaned) != totpDigits {
		return 0, false
	}
	for i := 0; i < len(cleaned); i++ {
		if cleaned[i] < '0' || cleaned[i] > '9' {
			return 0, false
		}
	}

	curStep := now.Unix() / totpPeriodSeconds
	for delta := int64(-totpSkewSteps); delta <= totpSkewSteps; delta++ {
		step := curStep + delta
		if step <= lastUsedStep {
			continue
		}
		expected, err := GenerateTOTPCode(secret, step)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(cleaned), []byte(expected)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// GenerateRecoveryCodes returns n human-readable one-time recovery codes (XXXX-XXXX)
// along with their SHA-256 hashes for storage.
func GenerateRecoveryCodes(n int) ([]string, []string, error) {
	if n <= 0 {
		n = recoveryCodeCount
	}
	plain := make([]string, 0, n)
	hashes := make([]string, 0, n)
	alphabetLen := byte(len(recoveryCodeAlphabet))
	buf := make([]byte, 8)

	for i := 0; i < n; i++ {
		if _, err := rand.Read(buf); err != nil {
			return nil, nil, fmt.Errorf("generate recovery code: %w", err)
		}
		var chars [8]byte
		for j := 0; j < 8; j++ {
			chars[j] = recoveryCodeAlphabet[buf[j]%alphabetLen]
		}
		code := fmt.Sprintf("%s-%s", string(chars[:4]), string(chars[4:]))
		plain = append(plain, code)
		hashes = append(hashes, HashRecoveryCode(code))
	}
	return plain, hashes, nil
}

// NormalizeRecoveryCode strips dashes/spaces and uppercases a recovery code.
func NormalizeRecoveryCode(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, " ", "")
	return s
}

// HashRecoveryCode hashes a normalized recovery code using SHA-256.
func HashRecoveryCode(raw string) string {
	norm := NormalizeRecoveryCode(raw)
	sum := sha256.Sum256([]byte("hl-recovery:" + norm))
	return hex.EncodeToString(sum[:])
}
