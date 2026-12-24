package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	SessionTTLShort    = 24 * time.Hour
	SessionIdleShort   = 6 * time.Hour
	SessionTTLRemember = 30 * 24 * time.Hour
	SessionIdleLong    = 7 * 24 * time.Hour

	PendingTTL         = 5 * time.Minute
	PendingMaxFailures = 5

	MaxAuditEvents        = 200
	sessionTouchFlushFreq = 2 * time.Minute
)

var (
	ErrNotInitialized     = errors.New("管理员账号尚未初始化")
	ErrAlreadyInitialized = errors.New("管理员账号已初始化")
	ErrInvalidCredentials = errors.New("用户名或密码错误")
	ErrInvalidTOTP        = errors.New("动态验证码或恢复码错误")
	ErrInvalidPending     = errors.New("验证会话已过期，请重新输入密码登录")
	ErrPendingTooManyFail = errors.New("验证码错误次数过多，请重新输入密码登录")
	ErrSessionNotFound    = errors.New("会话不存在")
	ErrTOTPNotEnabled     = errors.New("尚未启用 2FA")
)

type AdminRecord struct {
	Username           string   `json:"username"`
	PasswordHash       string   `json:"password_hash"`
	TOTPEnabled        bool     `json:"totp_enabled"`
	TOTPSecret         string   `json:"totp_secret,omitempty"`
	LastTOTPStep       int64    `json:"last_totp_step,omitempty"`
	RecoveryCodeHashes []string `json:"recovery_code_hashes,omitempty"`
	CreatedAt          string   `json:"created_at"`
	UpdatedAt          string   `json:"updated_at"`
}

type SessionRecord struct {
	ID         string `json:"id"`
	TokenHash  string `json:"token_hash"`
	Username   string `json:"username"`
	RememberMe bool   `json:"remember_me"`
	IP         string `json:"ip"`
	UserAgent  string `json:"user_agent"`
	CreatedAt  string `json:"created_at"`
	LastSeenAt string `json:"last_seen_at"`
	ExpiresAt  string `json:"expires_at"`
}

type SessionView struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	RememberMe bool   `json:"remember_me"`
	IP         string `json:"ip"`
	UserAgent  string `json:"user_agent"`
	CreatedAt  string `json:"created_at"`
	LastSeenAt string `json:"last_seen_at"`
	ExpiresAt  string `json:"expires_at"`
	Current    bool   `json:"current"`
}

type AuditEvent struct {
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Event     string `json:"event"`
	Username  string `json:"username,omitempty"`
	IP        string `json:"ip,omitempty"`
	UserAgent string `json:"user_agent,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

type PendingStage string

const (
	PendingStageSetupTOTP  PendingStage = "setup_totp"
	PendingStageVerifyTOTP PendingStage = "verify_totp"
)

type pendingChallenge struct {
	TokenHash      string
	Stage          PendingStage
	Username       string
	RememberMe     bool
	IP             string
	UserAgent      string
	PendingSecret  string
	FailedAttempts int
	ExpiresAt      time.Time
}

type PendingInfo struct {
	Stage      PendingStage
	Username   string
	RememberMe bool
}

type rebindChallenge struct {
	SessionID string
	Secret    string
	ExpiresAt time.Time
}

type Store struct {
	dataDir string

	mu               sync.RWMutex
	admin            *AdminRecord
	sessions         map[string]*SessionRecord // key: session ID
	tokenIndex       map[string]string         // key: tokenHash -> session ID
	pending          map[string]*pendingChallenge
	rebind           map[string]*rebindChallenge // key: session ID
	audit            []AuditEvent
	lastSessionFlush time.Time
	authModTime      int64
	sessionsModTime  int64
	nowFunc          func() time.Time
}

func NewStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create auth data dir: %w", err)
	}
	s := &Store{
		dataDir:    dataDir,
		sessions:   make(map[string]*SessionRecord),
		tokenIndex: make(map[string]string),
		pending:    make(map[string]*pendingChallenge),
		rebind:     make(map[string]*rebindChallenge),
		audit:      make([]AuditEvent, 0),
		nowFunc:    time.Now,
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) authPath() string     { return filepath.Join(s.dataDir, "auth.json") }
func (s *Store) sessionsPath() string { return filepath.Join(s.dataDir, "sessions.json") }
func (s *Store) auditPath() string    { return filepath.Join(s.dataDir, "auth_audit.json") }

func (s *Store) load() error {
	if raw, err := os.ReadFile(s.authPath()); err == nil && len(raw) > 0 {
		var rec AdminRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return fmt.Errorf("parse auth.json: %w", err)
		}
		if rec.Username != "" && rec.PasswordHash != "" {
			s.admin = &rec
		}
	} else if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read auth.json: %w", err)
	}

	if raw, err := os.ReadFile(s.sessionsPath()); err == nil && len(raw) > 0 {
		var list []*SessionRecord
		if err := json.Unmarshal(raw, &list); err == nil {
			now := s.nowFunc()
			for _, rec := range list {
				if rec == nil || rec.ID == "" || rec.TokenHash == "" {
					continue
				}
				if s.isSessionExpired(rec, now) {
					continue
				}
				s.sessions[rec.ID] = rec
				s.tokenIndex[rec.TokenHash] = rec.ID
			}
		}
	}

	if raw, err := os.ReadFile(s.auditPath()); err == nil && len(raw) > 0 {
		var list []AuditEvent
		if err := json.Unmarshal(raw, &list); err == nil {
			if len(list) > MaxAuditEvents {
				list = list[len(list)-MaxAuditEvents:]
			}
			s.audit = list
		}
	}

	if info, err := os.Stat(s.authPath()); err == nil {
		s.authModTime = info.ModTime().UnixNano()
	}
	if info, err := os.Stat(s.sessionsPath()); err == nil {
		s.sessionsModTime = info.ModTime().UnixNano()
	}
	return nil
}

// syncFromDiskIfChangedLocked reloads auth.json / sessions.json if modified externally (e.g. via CLI).
func (s *Store) syncFromDiskIfChangedLocked() {
	if info, err := os.Stat(s.authPath()); err == nil {
		mt := info.ModTime().UnixNano()
		if mt != s.authModTime {
			if raw, rerr := os.ReadFile(s.authPath()); rerr == nil && len(raw) > 0 {
				var rec AdminRecord
				if json.Unmarshal(raw, &rec) == nil && rec.Username != "" && rec.PasswordHash != "" {
					s.admin = &rec
					s.authModTime = mt
				}
			}
		}
	}
	if info, err := os.Stat(s.sessionsPath()); err == nil {
		mt := info.ModTime().UnixNano()
		if mt != s.sessionsModTime {
			if raw, rerr := os.ReadFile(s.sessionsPath()); rerr == nil {
				var list []*SessionRecord
				if json.Unmarshal(raw, &list) == nil {
					now := s.nowFunc()
					s.sessions = make(map[string]*SessionRecord)
					s.tokenIndex = make(map[string]string)
					for _, rec := range list {
						if rec == nil || rec.ID == "" || rec.TokenHash == "" || s.isSessionExpired(rec, now) {
							continue
						}
						s.sessions[rec.ID] = rec
						s.tokenIndex[rec.TokenHash] = rec.ID
					}
					s.sessionsModTime = mt
				}
			}
		}
	}
}

func writeJSONAtomic(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".hostlens-auth-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *Store) saveAdminLocked() error {
	if s.admin == nil {
		return nil
	}
	if err := writeJSONAtomic(s.authPath(), s.admin); err != nil {
		return err
	}
	if info, err := os.Stat(s.authPath()); err == nil {
		s.authModTime = info.ModTime().UnixNano()
	}
	return nil
}

func (s *Store) saveSessionsLocked() error {
	list := make([]*SessionRecord, 0, len(s.sessions))
	for _, rec := range s.sessions {
		list = append(list, rec)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt > list[j].CreatedAt
	})
	s.lastSessionFlush = s.nowFunc()
	if err := writeJSONAtomic(s.sessionsPath(), list); err != nil {
		return err
	}
	if info, err := os.Stat(s.sessionsPath()); err == nil {
		s.sessionsModTime = info.ModTime().UnixNano()
	}
	return nil
}

func (s *Store) saveAuditLocked() error {
	return writeJSONAtomic(s.auditPath(), s.audit)
}

func (s *Store) appendAuditLocked(event, username, ip, ua, detail string) {
	ev := AuditEvent{
		ID:        randomHex(8),
		Timestamp: s.nowFunc().Format(time.RFC3339),
		Event:     event,
		Username:  username,
		IP:        ip,
		UserAgent: truncateUA(ua),
		Detail:    detail,
	}
	s.audit = append(s.audit, ev)
	if len(s.audit) > MaxAuditEvents {
		s.audit = s.audit[len(s.audit)-MaxAuditEvents:]
	}
	_ = s.saveAuditLocked()
}

func (s *Store) RecordAudit(event, username, ip, ua, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if username == "" && s.admin != nil {
		username = s.admin.Username
	}
	s.appendAuditLocked(event, username, ip, ua, detail)
}

func (s *Store) IsInitialized() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncFromDiskIfChangedLocked()
	return s.admin != nil && s.admin.Username != "" && s.admin.PasswordHash != ""
}

func (s *Store) StatusInfo() (initialized bool, username string, totpEnabled bool, remainingRecovery int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncFromDiskIfChangedLocked()
	if s.admin == nil {
		return false, "", false, 0
	}
	return true, s.admin.Username, s.admin.TOTPEnabled, len(s.admin.RecoveryCodeHashes)
}

// InitAdmin initializes the single admin account (used by CLI `hostlens auth init`).
func (s *Store) InitAdmin(username, password string, force bool) error {
	u, err := ValidateUsername(username)
	if err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.admin != nil && !force {
		return ErrAlreadyInitialized
	}
	now := s.nowFunc().Format(time.RFC3339)
	s.admin = &AdminRecord{
		Username:     u,
		PasswordHash: hash,
		TOTPEnabled:  false,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	s.clearAllSessionsLocked()
	if err := s.saveAdminLocked(); err != nil {
		return err
	}
	_ = s.saveSessionsLocked()
	s.appendAuditLocked("cli_init", u, "cli", "hostlens-cli", "通过 CLI 初始化管理员账号")
	return nil
}

// ResetPasswordCLI resets the admin password via CLI and revokes all active sessions.
func (s *Store) ResetPasswordCLI(newPassword string) error {
	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.admin == nil {
		return ErrNotInitialized
	}
	s.admin.PasswordHash = hash
	s.admin.UpdatedAt = s.nowFunc().Format(time.RFC3339)
	s.clearAllSessionsLocked()
	if err := s.saveAdminLocked(); err != nil {
		return err
	}
	_ = s.saveSessionsLocked()
	s.appendAuditLocked("cli_reset_password", s.admin.Username, "cli", "hostlens-cli", "通过 CLI 重置密码并注销全部会话")
	return nil
}

// Reset2FACLI clears TOTP and recovery codes via CLI and revokes all active sessions.
func (s *Store) Reset2FACLI() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.admin == nil {
		return ErrNotInitialized
	}
	s.admin.TOTPEnabled = false
	s.admin.TOTPSecret = ""
	s.admin.LastTOTPStep = 0
	s.admin.RecoveryCodeHashes = nil
	s.admin.UpdatedAt = s.nowFunc().Format(time.RFC3339)
	s.clearAllSessionsLocked()
	if err := s.saveAdminLocked(); err != nil {
		return err
	}
	_ = s.saveSessionsLocked()
	s.appendAuditLocked("cli_reset_2fa", s.admin.Username, "cli", "hostlens-cli", "通过 CLI 重置 2FA 并注销全部会话（下次登录需重新绑定）")
	return nil
}

// RevokeAllSessionsCLI revokes every active session via CLI.
func (s *Store) RevokeAllSessionsCLI() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	n := len(s.sessions)
	s.clearAllSessionsLocked()
	if err := s.saveSessionsLocked(); err != nil {
		return 0, err
	}
	user := ""
	if s.admin != nil {
		user = s.admin.Username
	}
	s.appendAuditLocked("cli_revoke_sessions", user, "cli", "hostlens-cli", fmt.Sprintf("通过 CLI 注销全部 %d 个活跃会话", n))
	return n, nil
}

func (s *Store) clearAllSessionsLocked() {
	s.sessions = make(map[string]*SessionRecord)
	s.tokenIndex = make(map[string]string)
	s.pending = make(map[string]*pendingChallenge)
	s.rebind = make(map[string]*rebindChallenge)
}

// VerifyLoginPassword verifies username and password, returning whether TOTP is already enabled.
func (s *Store) VerifyLoginPassword(username, password string) (totpEnabled bool, err error) {
	s.mu.Lock()
	s.syncFromDiskIfChangedLocked()
	admin := s.admin
	s.mu.Unlock()

	if admin == nil {
		return false, ErrNotInitialized
	}
	userMatch := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(username)), []byte(admin.Username)) == 1
	passMatch := VerifyPasswordHash(password, admin.PasswordHash)
	if !userMatch || !passMatch {
		return false, ErrInvalidCredentials
	}
	return admin.TOTPEnabled, nil
}

// CreatePending creates a short-lived pending 2FA challenge after password verification.
func (s *Store) CreatePending(stage PendingStage, rememberMe bool, ip, ua string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.admin == nil {
		return "", ErrNotInitialized
	}
	s.sweepPendingLocked()

	rawToken := "hlp_" + randomHex(24)
	hash := hashToken(rawToken)
	s.pending[hash] = &pendingChallenge{
		TokenHash:  hash,
		Stage:      stage,
		Username:   s.admin.Username,
		RememberMe: rememberMe,
		IP:         ip,
		UserAgent:  truncateUA(ua),
		ExpiresAt:  s.nowFunc().Add(PendingTTL),
	}
	return rawToken, nil
}

func (s *Store) GetPending(rawToken string) (PendingInfo, bool) {
	if rawToken == "" {
		return PendingInfo{}, false
	}
	hash := hashToken(rawToken)
	s.mu.RLock()
	defer s.mu.RUnlock()

	p, ok := s.pending[hash]
	if !ok || !s.nowFunc().Before(p.ExpiresAt) {
		return PendingInfo{}, false
	}
	return PendingInfo{
		Stage:      p.Stage,
		Username:   p.Username,
		RememberMe: p.RememberMe,
	}, true
}

func (s *Store) DeletePending(rawToken string) {
	if rawToken == "" {
		return
	}
	hash := hashToken(rawToken)
	s.mu.Lock()
	delete(s.pending, hash)
	s.mu.Unlock()
}

func (s *Store) sweepPendingLocked() {
	now := s.nowFunc()
	for k, p := range s.pending {
		if !now.Before(p.ExpiresAt) {
			delete(s.pending, k)
		}
	}
	for k, r := range s.rebind {
		if !now.Before(r.ExpiresAt) {
			delete(s.rebind, k)
		}
	}
}

// PreparePendingTOTPSetup generates (or reuses) a TOTP secret for an active setup_totp challenge.
func (s *Store) PreparePendingTOTPSetup(rawPendingToken string) (secret, otpauthURI, username string, err error) {
	if rawPendingToken == "" {
		return "", "", "", ErrInvalidPending
	}
	hash := hashToken(rawPendingToken)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.admin == nil {
		return "", "", "", ErrNotInitialized
	}
	p, ok := s.pending[hash]
	if !ok || !s.nowFunc().Before(p.ExpiresAt) || p.Stage != PendingStageSetupTOTP {
		delete(s.pending, hash)
		return "", "", "", ErrInvalidPending
	}
	if p.PendingSecret == "" {
		sec, gerr := GenerateTOTPSecret()
		if gerr != nil {
			return "", "", "", gerr
		}
		p.PendingSecret = sec
	}
	return p.PendingSecret, BuildOTPAuthURI(p.Username, p.PendingSecret), p.Username, nil
}

// CompleteTOTPSetup verifies the first TOTP code, enables 2FA, generates recovery codes,
// and upgrades the pending challenge into a full session.
func (s *Store) CompleteTOTPSetup(rawPendingToken, code, ip, ua string) (sessionToken string, sess SessionView, recoveryCodes []string, err error) {
	if rawPendingToken == "" {
		return "", SessionView{}, nil, ErrInvalidPending
	}
	hash := hashToken(rawPendingToken)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.admin == nil {
		return "", SessionView{}, nil, ErrNotInitialized
	}
	now := s.nowFunc()
	p, ok := s.pending[hash]
	if !ok || !now.Before(p.ExpiresAt) || p.Stage != PendingStageSetupTOTP || p.PendingSecret == "" {
		delete(s.pending, hash)
		return "", SessionView{}, nil, ErrInvalidPending
	}

	step, valid := VerifyTOTPCode(p.PendingSecret, code, now, 0)
	if !valid {
		p.FailedAttempts++
		s.appendAuditLocked("totp_failed", p.Username, ip, ua, "首次绑定 2FA 验证码错误")
		if p.FailedAttempts >= PendingMaxFailures {
			delete(s.pending, hash)
			return "", SessionView{}, nil, ErrPendingTooManyFail
		}
		return "", SessionView{}, nil, ErrInvalidTOTP
	}

	plainCodes, hashedCodes, gerr := GenerateRecoveryCodes(recoveryCodeCount)
	if gerr != nil {
		return "", SessionView{}, nil, gerr
	}

	s.admin.TOTPEnabled = true
	s.admin.TOTPSecret = p.PendingSecret
	s.admin.LastTOTPStep = step
	s.admin.RecoveryCodeHashes = hashedCodes
	s.admin.UpdatedAt = now.Format(time.RFC3339)
	if err := s.saveAdminLocked(); err != nil {
		return "", SessionView{}, nil, err
	}

	delete(s.pending, hash)
	rawSess, view, serr := s.createSessionLocked(p.Username, p.RememberMe, ip, ua)
	if serr != nil {
		return "", SessionView{}, nil, serr
	}
	s.appendAuditLocked("totp_bound", p.Username, ip, ua, "完成首次 2FA 绑定并登录")
	return rawSess, view, plainCodes, nil
}

// CompleteTOTPVerify verifies a 6-digit TOTP code or one-time recovery code and creates a full session.
func (s *Store) CompleteTOTPVerify(rawPendingToken, codeOrRecovery, ip, ua string) (sessionToken string, sess SessionView, usedRecovery bool, remainingRecovery int, err error) {
	if rawPendingToken == "" {
		return "", SessionView{}, false, 0, ErrInvalidPending
	}
	hash := hashToken(rawPendingToken)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.admin == nil {
		return "", SessionView{}, false, 0, ErrNotInitialized
	}
	now := s.nowFunc()
	p, ok := s.pending[hash]
	if !ok || !now.Before(p.ExpiresAt) || p.Stage != PendingStageVerifyTOTP {
		delete(s.pending, hash)
		return "", SessionView{}, false, 0, ErrInvalidPending
	}

	if step, valid := VerifyTOTPCode(s.admin.TOTPSecret, codeOrRecovery, now, s.admin.LastTOTPStep); valid {
		s.admin.LastTOTPStep = step
		_ = s.saveAdminLocked()
		delete(s.pending, hash)
		rawSess, view, serr := s.createSessionLocked(p.Username, p.RememberMe, ip, ua)
		if serr != nil {
			return "", SessionView{}, false, 0, serr
		}
		detail := "密码 + TOTP 登录成功"
		if p.RememberMe {
			detail += "（记住设备 30 天）"
		}
		s.appendAuditLocked("login_success", p.Username, ip, ua, detail)
		return rawSess, view, false, len(s.admin.RecoveryCodeHashes), nil
	}

	// Fallback: check one-time recovery codes
	if s.consumeRecoveryCodeLocked(codeOrRecovery) {
		s.admin.UpdatedAt = now.Format(time.RFC3339)
		_ = s.saveAdminLocked()
		delete(s.pending, hash)
		rawSess, view, serr := s.createSessionLocked(p.Username, p.RememberMe, ip, ua)
		if serr != nil {
			return "", SessionView{}, false, 0, serr
		}
		rem := len(s.admin.RecoveryCodeHashes)
		s.appendAuditLocked("recovery_code_used", p.Username, ip, ua, fmt.Sprintf("使用一次性恢复码登录成功（剩余 %d 个）", rem))
		return rawSess, view, true, rem, nil
	}

	p.FailedAttempts++
	s.appendAuditLocked("totp_failed", p.Username, ip, ua, "2FA 动态口令或恢复码验证失败")
	if p.FailedAttempts >= PendingMaxFailures {
		delete(s.pending, hash)
		return "", SessionView{}, false, 0, ErrPendingTooManyFail
	}
	return "", SessionView{}, false, 0, ErrInvalidTOTP
}

func (s *Store) consumeRecoveryCodeLocked(raw string) bool {
	if s.admin == nil || len(s.admin.RecoveryCodeHashes) == 0 {
		return false
	}
	norm := NormalizeRecoveryCode(raw)
	if len(norm) != 8 {
		return false
	}
	target := []byte(HashRecoveryCode(norm))
	for i, h := range s.admin.RecoveryCodeHashes {
		if subtle.ConstantTimeCompare([]byte(h), target) == 1 {
			s.admin.RecoveryCodeHashes = append(s.admin.RecoveryCodeHashes[:i], s.admin.RecoveryCodeHashes[i+1:]...)
			return true
		}
	}
	return false
}

func (s *Store) createSessionLocked(username string, rememberMe bool, ip, ua string) (string, SessionView, error) {
	now := s.nowFunc()
	ttl := SessionTTLShort
	if rememberMe {
		ttl = SessionTTLRemember
	}
	rawToken := "hls_" + randomHex(32)
	tokHash := hashToken(rawToken)
	rec := &SessionRecord{
		ID:         randomHex(12),
		TokenHash:  tokHash,
		Username:   username,
		RememberMe: rememberMe,
		IP:         ip,
		UserAgent:  truncateUA(ua),
		CreatedAt:  now.Format(time.RFC3339),
		LastSeenAt: now.Format(time.RFC3339),
		ExpiresAt:  now.Add(ttl).Format(time.RFC3339),
	}
	s.sessions[rec.ID] = rec
	s.tokenIndex[tokHash] = rec.ID
	s.pruneExpiredSessionsLocked(now)
	if err := s.saveSessionsLocked(); err != nil {
		return "", SessionView{}, err
	}
	return rawToken, sessionToView(rec, rec.ID), nil
}

func (s *Store) isSessionExpired(rec *SessionRecord, now time.Time) bool {
	exp, err := time.Parse(time.RFC3339, rec.ExpiresAt)
	if err != nil || !now.Before(exp) {
		return true
	}
	lastSeen, err := time.Parse(time.RFC3339, rec.LastSeenAt)
	if err != nil {
		return true
	}
	idleLimit := SessionIdleShort
	if rec.RememberMe {
		idleLimit = SessionIdleLong
	}
	if now.Sub(lastSeen) > idleLimit {
		return true
	}
	return false
}

func (s *Store) pruneExpiredSessionsLocked(now time.Time) bool {
	removed := false
	for id, rec := range s.sessions {
		if s.isSessionExpired(rec, now) {
			delete(s.tokenIndex, rec.TokenHash)
			delete(s.sessions, id)
			removed = true
		}
	}
	return removed
}

// ValidateSession validates a raw session cookie token and updates LastSeenAt.
func (s *Store) ValidateSession(rawToken string) (SessionView, bool) {
	if rawToken == "" {
		return SessionView{}, false
	}
	tokHash := hashToken(rawToken)
	now := s.nowFunc()

	s.mu.Lock()
	defer s.mu.Unlock()

	s.syncFromDiskIfChangedLocked()
	if s.admin == nil {
		return SessionView{}, false
	}
	id, ok := s.tokenIndex[tokHash]
	if !ok {
		return SessionView{}, false
	}
	rec, ok := s.sessions[id]
	if !ok {
		delete(s.tokenIndex, tokHash)
		return SessionView{}, false
	}
	if s.isSessionExpired(rec, now) {
		delete(s.tokenIndex, tokHash)
		delete(s.sessions, id)
		_ = s.saveSessionsLocked()
		return SessionView{}, false
	}

	rec.LastSeenAt = now.Format(time.RFC3339)
	if now.Sub(s.lastSessionFlush) >= sessionTouchFlushFreq {
		s.pruneExpiredSessionsLocked(now)
		_ = s.saveSessionsLocked()
	}
	return sessionToView(rec, rec.ID), true
}

func (s *Store) ListSessions(currentSessionID string) []SessionView {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.syncFromDiskIfChangedLocked()
	now := s.nowFunc()
	if s.pruneExpiredSessionsLocked(now) {
		_ = s.saveSessionsLocked()
	}
	views := make([]SessionView, 0, len(s.sessions))
	for _, rec := range s.sessions {
		views = append(views, sessionToView(rec, currentSessionID))
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Current != views[j].Current {
			return views[i].Current
		}
		return views[i].LastSeenAt > views[j].LastSeenAt
	})
	return views
}

func (s *Store) RevokeSession(sessionID, ip, ua string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	delete(s.tokenIndex, rec.TokenHash)
	delete(s.sessions, sessionID)
	delete(s.rebind, sessionID)
	if err := s.saveSessionsLocked(); err != nil {
		return err
	}
	s.appendAuditLocked("session_revoked", rec.Username, ip, ua, fmt.Sprintf("踢出设备会话 %s (%s)", sessionID[:min(8, len(sessionID))], rec.IP))
	return nil
}

func (s *Store) RevokeOtherSessions(currentSessionID, ip, ua string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	removed := 0
	for id, rec := range s.sessions {
		if id == currentSessionID {
			continue
		}
		delete(s.tokenIndex, rec.TokenHash)
		delete(s.sessions, id)
		delete(s.rebind, id)
		removed++
	}
	if err := s.saveSessionsLocked(); err != nil {
		return 0, err
	}
	user := ""
	if s.admin != nil {
		user = s.admin.Username
	}
	s.appendAuditLocked("session_revoked", user, ip, ua, fmt.Sprintf("一键注销其他 %d 个设备会话", removed))
	return removed, nil
}

func (s *Store) LogoutByToken(rawToken, ip, ua string) {
	if rawToken == "" {
		return
	}
	tokHash := hashToken(rawToken)
	s.mu.Lock()
	defer s.mu.Unlock()

	id, ok := s.tokenIndex[tokHash]
	if !ok {
		return
	}
	rec := s.sessions[id]
	delete(s.tokenIndex, tokHash)
	delete(s.sessions, id)
	delete(s.rebind, id)
	_ = s.saveSessionsLocked()
	user := ""
	if rec != nil {
		user = rec.Username
	}
	s.appendAuditLocked("logout", user, ip, ua, "主动退出登录")
}

// ChangePassword requires currentPassword (+ TOTP code if 2FA is enabled), updates the hash,
// and revokes all other active sessions.
func (s *Store) ChangePassword(currentPassword, totpCode, newPassword, currentSessionID, ip, ua string) error {
	if err := ValidatePasswordPolicy(newPassword); err != nil {
		return err
	}
	newHash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.admin == nil {
		return ErrNotInitialized
	}
	if !VerifyPasswordHash(currentPassword, s.admin.PasswordHash) {
		s.appendAuditLocked("password_change_failed", s.admin.Username, ip, ua, "修改密码时当前密码校验失败")
		return errors.New("当前密码错误")
	}
	now := s.nowFunc()
	if s.admin.TOTPEnabled {
		step, ok := VerifyTOTPCode(s.admin.TOTPSecret, totpCode, now, s.admin.LastTOTPStep)
		if !ok {
			s.appendAuditLocked("password_change_failed", s.admin.Username, ip, ua, "修改密码时 2FA 验证码错误")
			return ErrInvalidTOTP
		}
		s.admin.LastTOTPStep = step
	}

	s.admin.PasswordHash = newHash
	s.admin.UpdatedAt = now.Format(time.RFC3339)
	if err := s.saveAdminLocked(); err != nil {
		return err
	}

	for id, rec := range s.sessions {
		if id == currentSessionID {
			continue
		}
		delete(s.tokenIndex, rec.TokenHash)
		delete(s.sessions, id)
		delete(s.rebind, id)
	}
	_ = s.saveSessionsLocked()
	s.appendAuditLocked("password_changed", s.admin.Username, ip, ua, "修改管理员密码并注销其他设备会话")
	return nil
}

// RegenerateRecoveryCodes requires current password + TOTP code and replaces all recovery codes.
func (s *Store) RegenerateRecoveryCodes(currentPassword, totpCode, ip, ua string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.admin == nil {
		return nil, ErrNotInitialized
	}
	if !s.admin.TOTPEnabled {
		return nil, ErrTOTPNotEnabled
	}
	if !VerifyPasswordHash(currentPassword, s.admin.PasswordHash) {
		return nil, errors.New("当前密码错误")
	}
	now := s.nowFunc()
	step, ok := VerifyTOTPCode(s.admin.TOTPSecret, totpCode, now, s.admin.LastTOTPStep)
	if !ok {
		return nil, ErrInvalidTOTP
	}
	plainCodes, hashedCodes, err := GenerateRecoveryCodes(recoveryCodeCount)
	if err != nil {
		return nil, err
	}
	s.admin.LastTOTPStep = step
	s.admin.RecoveryCodeHashes = hashedCodes
	s.admin.UpdatedAt = now.Format(time.RFC3339)
	if err := s.saveAdminLocked(); err != nil {
		return nil, err
	}
	s.appendAuditLocked("recovery_codes_regenerated", s.admin.Username, ip, ua, "重新生成一次性恢复码（旧恢复码已全部作废）")
	return plainCodes, nil
}

// BeginRebindTOTP verifies current password + current TOTP, then creates a temporary new TOTP secret for rebinding.
func (s *Store) BeginRebindTOTP(sessionID, currentPassword, currentTOTPCode, ip, ua string) (secret, otpauthURI string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.admin == nil {
		return "", "", ErrNotInitialized
	}
	if !VerifyPasswordHash(currentPassword, s.admin.PasswordHash) {
		return "", "", errors.New("当前密码错误")
	}
	now := s.nowFunc()
	if s.admin.TOTPEnabled {
		step, ok := VerifyTOTPCode(s.admin.TOTPSecret, currentTOTPCode, now, s.admin.LastTOTPStep)
		if !ok {
			return "", "", ErrInvalidTOTP
		}
		s.admin.LastTOTPStep = step
		_ = s.saveAdminLocked()
	}

	sec, gerr := GenerateTOTPSecret()
	if gerr != nil {
		return "", "", gerr
	}
	s.sweepPendingLocked()
	s.rebind[sessionID] = &rebindChallenge{
		SessionID: sessionID,
		Secret:    sec,
		ExpiresAt: now.Add(PendingTTL),
	}
	return sec, BuildOTPAuthURI(s.admin.Username, sec), nil
}

// ConfirmRebindTOTP verifies a 6-digit code from the new TOTP secret, replaces the secret & recovery codes,
// and revokes all other sessions.
func (s *Store) ConfirmRebindTOTP(sessionID, newCode, ip, ua string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.admin == nil {
		return nil, ErrNotInitialized
	}
	now := s.nowFunc()
	ch, ok := s.rebind[sessionID]
	if !ok || !now.Before(ch.ExpiresAt) {
		delete(s.rebind, sessionID)
		return nil, errors.New("更换 2FA 会话已过期，请重新验证当前密码")
	}
	step, valid := VerifyTOTPCode(ch.Secret, newCode, now, 0)
	if !valid {
		return nil, errors.New("新认证器动态验证码错误，请确认已扫码并重试")
	}
	plainCodes, hashedCodes, err := GenerateRecoveryCodes(recoveryCodeCount)
	if err != nil {
		return nil, err
	}

	s.admin.TOTPEnabled = true
	s.admin.TOTPSecret = ch.Secret
	s.admin.LastTOTPStep = step
	s.admin.RecoveryCodeHashes = hashedCodes
	s.admin.UpdatedAt = now.Format(time.RFC3339)
	delete(s.rebind, sessionID)
	if err := s.saveAdminLocked(); err != nil {
		return nil, err
	}

	for id, rec := range s.sessions {
		if id == sessionID {
			continue
		}
		delete(s.tokenIndex, rec.TokenHash)
		delete(s.sessions, id)
		delete(s.rebind, id)
	}
	_ = s.saveSessionsLocked()
	s.appendAuditLocked("totp_reset", s.admin.Username, ip, ua, "更换 2FA 密钥并注销其他设备会话")
	return plainCodes, nil
}

func (s *Store) ListAuditEvents(limit int) []AuditEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()

	n := len(s.audit)
	if limit <= 0 || limit > n {
		limit = n
	}
	out := make([]AuditEvent, 0, limit)
	for i := n - 1; i >= n-limit; i-- {
		out = append(out, s.audit[i])
	}
	return out
}

func sessionToView(rec *SessionRecord, currentID string) SessionView {
	return SessionView{
		ID:         rec.ID,
		Username:   rec.Username,
		RememberMe: rec.RememberMe,
		IP:         rec.IP,
		UserAgent:  rec.UserAgent,
		CreatedAt:  rec.CreatedAt,
		LastSeenAt: rec.LastSeenAt,
		ExpiresAt:  rec.ExpiresAt,
		Current:    rec.ID == currentID,
	}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func truncateUA(ua string) string {
	ua = strings.TrimSpace(ua)
	if len(ua) > 256 {
		return ua[:256]
	}
	return ua
}

// StepUp accepts only an unused TOTP from the currently authenticated user.
func (s *Store) StepUp(id, code string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowFunc()
	rec := s.sessions[id]
	if rec == nil || s.isSessionExpired(rec, now) || s.admin == nil || s.admin.TOTPSecret == "" {
		return false
	}
	step, ok := VerifyTOTPCode(s.admin.TOTPSecret, code, now, s.admin.LastTOTPStep)
	if !ok {
		return false
	}
	s.admin.LastTOTPStep = step
	return s.saveAdminLocked() == nil
}

func (s *Store) SessionActive(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec := s.sessions[id]
	return rec != nil && !s.isSessionExpired(rec, s.nowFunc())
}
