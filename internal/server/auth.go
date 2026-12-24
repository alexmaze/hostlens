package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"hostlens/internal/auth"
)

const (
	sessionCookieName = "hostlens_session"
	pendingCookieName = "hostlens_pending"
	accountLimitKey   = "admin"
)

type authContextKey struct{}

func sessionFromContext(ctx context.Context) (auth.SessionView, bool) {
	v, ok := ctx.Value(authContextKey{}).(auth.SessionView)
	return v, ok
}

func (s *Server) clientIP(r *http.Request) string {
	return clientIPWithProxies(r, s.trustedProxies)
}

func (s *Server) isSecureRequest(r *http.Request) bool {
	return isSecureRequestWithProxies(r, s.trustedProxies)
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, rawToken string, rememberMe bool) {
	maxAge := int(auth.SessionTTLShort.Seconds())
	if rememberMe {
		maxAge = int(auth.SessionTTLRemember.Seconds())
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    rawToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
}

func (s *Server) setPendingCookie(w http.ResponseWriter, r *http.Request, rawToken string) {
	http.SetCookie(w, &http.Cookie{
		Name:     pendingCookieName,
		Value:    rawToken,
		Path:     "/api/auth",
		HttpOnly: true,
		Secure:   s.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(auth.PendingTTL.Seconds()),
	})
}

func (s *Server) clearPendingCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     pendingCookieName,
		Value:    "",
		Path:     "/api/auth",
		HttpOnly: true,
		Secure:   s.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
}

func readCookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(c.Value)
}

func writeAuthError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{
		"error": msg,
		"code":  code,
	})
}

func (s *Server) checkCSRF(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}

	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" {
		if sfs != "same-origin" && sfs != "none" {
			return false
		}
	}

	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}

	if s.cfg != nil && s.cfg.PublicURL != "" {
		pu, err := url.Parse(s.cfg.PublicURL)
		return err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, pu.Host)
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if s.trustedProxies != nil && s.trustedProxies.IsTrustedRemote(r.RemoteAddr) {
		if fwdHost := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); fwdHost != "" {
			if strings.EqualFold(u.Host, fwdHost) {
				return true
			}
		}
	}

	return false
}

func (s *Server) wrapSecurityAndAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Security response headers
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")

		p := r.URL.Path
		if strings.HasPrefix(p, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}

		// Agent endpoints are authenticated by Bearer token (no cookie CSRF check)
		if strings.HasPrefix(p, "/api/agent/") {
			w.Header().Set("Cache-Control", "no-store")
			if !s.isSecureRequest(r) || r.URL.RawQuery != "" || len(r.Header.Values("Authorization")) != 1 || r.Header.Get("Origin") != "" {
				writeError(w, 401, "需要安全的 Agent 认证")
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if s.cfg.PublicURL != "" && p != "/api/health" && !s.isSecureRequest(r) {
			writeError(w, http.StatusForbidden, "HTTPS required")
			return
		}
		if p == "/api/health" {
			next.ServeHTTP(w, r)
			return
		}

		// Non-API requests serve the embedded SPA (which renders Login / Setup / Uninitialized screens)
		if !strings.HasPrefix(p, "/api/") {
			next.ServeHTTP(w, r)
			return
		}

		// CSRF origin check on all state-changing Web API endpoints
		if !s.checkCSRF(r) {
			writeAuthError(w, http.StatusForbidden, "CSRF_REJECTED", "跨站请求被拒绝（Origin 校验失败）")
			return
		}

		// Auth endpoints handle their own session/pending checks
		if strings.HasPrefix(p, "/api/auth/") && p != "/api/auth/step-up" {
			next.ServeHTTP(w, r)
			return
		}

		if s.disableAuthForTest {
			s.touchViewer()
			next.ServeHTTP(w, r)
			return
		}

		if s.auth == nil || !s.auth.IsInitialized() {
			writeAuthError(w, http.StatusServiceUnavailable, "AUTH_NOT_INITIALIZED",
				"管理员账号尚未初始化，请在服务器终端运行 `hostlens auth init`")
			return
		}

		tok := readCookieValue(r, sessionCookieName)
		sess, ok := s.auth.ValidateSession(tok)
		if !ok {
			writeAuthError(w, http.StatusUnauthorized, "UNAUTHORIZED", "未登录或会话已过期，请重新登录")
			return
		}

		s.touchViewer()
		ctx := context.WithValue(r.Context(), authContextKey{}, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) checkWebRateLimit(w http.ResponseWriter, ip string) bool {
	if allowed, retry := s.webLoginIPLimiter.Allow(ip); !allowed {
		writeRateLimitError(w, retry)
		return false
	}
	if allowed, retry := s.webLoginAcctLimiter.Allow(accountLimitKey); !allowed {
		writeRateLimitError(w, retry)
		return false
	}
	return true
}

func writeRateLimitError(w http.ResponseWriter, retryAfter time.Duration) {
	secs := int(math.Ceil(retryAfter.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeAuthError(w, http.StatusTooManyRequests, "RATE_LIMITED",
		"失败尝试过多，请稍后再试")
}

func (s *Server) recordWebAuthFailure(ip string) {
	s.webLoginIPLimiter.RecordFailure(ip)
	s.webLoginAcctLimiter.RecordFailure(accountLimitKey)
}

func (s *Server) recordWebAuthSuccess(ip string) {
	s.webLoginIPLimiter.RecordSuccess(ip)
	s.webLoginAcctLimiter.RecordSuccess(accountLimitKey)
}

func (s *Server) requireAuthSession(w http.ResponseWriter, r *http.Request) (auth.SessionView, bool) {
	if s.auth == nil || !s.auth.IsInitialized() {
		writeAuthError(w, http.StatusServiceUnavailable, "AUTH_NOT_INITIALIZED",
			"管理员账号尚未初始化，请在服务器终端运行 `hostlens auth init`")
		return auth.SessionView{}, false
	}
	tok := readCookieValue(r, sessionCookieName)
	sess, ok := s.auth.ValidateSession(tok)
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "UNAUTHORIZED", "未登录或会话已过期，请重新登录")
		return auth.SessionView{}, false
	}
	return sess, true
}

// --- /api/auth/* Handlers ---

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"initialized":   false,
			"authenticated": false,
		})
		return
	}
	initialized, _, totpEnabled, remainingRecovery := s.auth.StatusInfo()
	if !initialized {
		writeJSON(w, http.StatusOK, map[string]any{
			"initialized":   false,
			"authenticated": false,
		})
		return
	}

	if tok := readCookieValue(r, sessionCookieName); tok != "" {
		if sess, ok := s.auth.ValidateSession(tok); ok {
			writeJSON(w, http.StatusOK, map[string]any{
				"initialized":              true,
				"authenticated":            true,
				"username":                 sess.Username,
				"session_id":               sess.ID,
				"totp_enabled":             totpEnabled,
				"remaining_recovery_codes": remainingRecovery,
			})
			return
		}
	}

	pendingStage := ""
	pendingUser := ""
	if ptok := readCookieValue(r, pendingCookieName); ptok != "" {
		if pinfo, ok := s.auth.GetPending(ptok); ok {
			pendingStage = string(pinfo.Stage)
			pendingUser = pinfo.Username
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"initialized":   true,
		"authenticated": false,
		"pending_stage": pendingStage,
		"username":      pendingUser,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil || !s.auth.IsInitialized() {
		writeAuthError(w, http.StatusServiceUnavailable, "AUTH_NOT_INITIALIZED",
			"管理员账号尚未初始化，请在服务器终端运行 `hostlens auth init`")
		return
	}

	ip := s.clientIP(r)
	ua := r.UserAgent()
	if !s.checkWebRateLimit(w, ip) {
		return
	}

	var req struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		RememberMe bool   `json:"remember_me"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	totpEnabled, err := s.auth.VerifyLoginPassword(req.Username, req.Password)
	if err != nil {
		s.recordWebAuthFailure(ip)
		s.auth.RecordAudit("login_failed", strings.TrimSpace(req.Username), ip, ua, "用户名或密码错误")
		writeAuthError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "用户名或密码错误")
		return
	}

	s.recordWebAuthSuccess(ip)
	stage := auth.PendingStageSetupTOTP
	if totpEnabled {
		stage = auth.PendingStageVerifyTOTP
	}
	pendingTok, err := s.auth.CreatePending(stage, req.RememberMe, ip, ua)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.setPendingCookie(w, r, pendingTok)
	writeJSON(w, http.StatusOK, map[string]any{
		"next":     string(stage),
		"username": strings.TrimSpace(req.Username),
	})
}

func (s *Server) handleAuthTOTPSetup(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil || !s.auth.IsInitialized() {
		writeAuthError(w, http.StatusServiceUnavailable, "AUTH_NOT_INITIALIZED", "管理员账号尚未初始化")
		return
	}
	ptok := readCookieValue(r, pendingCookieName)
	secret, otpauthURI, username, err := s.auth.PreparePendingTOTPSetup(ptok)
	if err != nil {
		s.clearPendingCookie(w, r)
		writeAuthError(w, http.StatusUnauthorized, "PENDING_EXPIRED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":      secret,
		"otpauth_uri": otpauthURI,
		"username":    username,
	})
}

func (s *Server) handleAuthTOTPConfirm(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil || !s.auth.IsInitialized() {
		writeAuthError(w, http.StatusServiceUnavailable, "AUTH_NOT_INITIALIZED", "管理员账号尚未初始化")
		return
	}
	ip := s.clientIP(r)
	ua := r.UserAgent()
	if !s.checkWebRateLimit(w, ip) {
		return
	}

	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	ptok := readCookieValue(r, pendingCookieName)
	sessTok, sess, recoveryCodes, err := s.auth.CompleteTOTPSetup(ptok, req.Code, ip, ua)
	if err != nil {
		s.recordWebAuthFailure(ip)
		if errors.Is(err, auth.ErrInvalidPending) || errors.Is(err, auth.ErrPendingTooManyFail) {
			s.clearPendingCookie(w, r)
			writeAuthError(w, http.StatusUnauthorized, "PENDING_EXPIRED", err.Error())
			return
		}
		writeAuthError(w, http.StatusUnauthorized, "INVALID_TOTP", err.Error())
		return
	}

	s.recordWebAuthSuccess(ip)
	s.clearPendingCookie(w, r)
	s.setSessionCookie(w, r, sessTok, sess.RememberMe)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                       true,
		"session":                  sess,
		"recovery_codes":           recoveryCodes,
		"remaining_recovery_codes": len(recoveryCodes),
	})
}

func (s *Server) handleAuthVerifyTOTP(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil || !s.auth.IsInitialized() {
		writeAuthError(w, http.StatusServiceUnavailable, "AUTH_NOT_INITIALIZED", "管理员账号尚未初始化")
		return
	}
	ip := s.clientIP(r)
	ua := r.UserAgent()
	if !s.checkWebRateLimit(w, ip) {
		return
	}

	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	ptok := readCookieValue(r, pendingCookieName)
	sessTok, sess, usedRecovery, remRecovery, err := s.auth.CompleteTOTPVerify(ptok, req.Code, ip, ua)
	if err != nil {
		s.recordWebAuthFailure(ip)
		if errors.Is(err, auth.ErrInvalidPending) || errors.Is(err, auth.ErrPendingTooManyFail) {
			s.clearPendingCookie(w, r)
			writeAuthError(w, http.StatusUnauthorized, "PENDING_EXPIRED", err.Error())
			return
		}
		writeAuthError(w, http.StatusUnauthorized, "INVALID_TOTP", err.Error())
		return
	}

	s.recordWebAuthSuccess(ip)
	s.clearPendingCookie(w, r)
	s.setSessionCookie(w, r, sessTok, sess.RememberMe)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                       true,
		"session":                  sess,
		"used_recovery_code":       usedRecovery,
		"remaining_recovery_codes": remRecovery,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil {
		if tok := readCookieValue(r, sessionCookieName); tok != "" {
			s.auth.LogoutByToken(tok, s.clientIP(r), r.UserAgent())
		}
		if ptok := readCookieValue(r, pendingCookieName); ptok != "" {
			s.auth.DeletePending(ptok)
		}
	}
	s.clearSessionCookie(w, r)
	s.clearPendingCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAuthListSessions(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireAuthSession(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions": s.auth.ListSessions(sess.ID),
	})
}

func (s *Server) handleAuthRevokeSession(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireAuthSession(w, r)
	if !ok {
		return
	}
	targetID := r.PathValue("id")
	if err := s.auth.RevokeSession(targetID, s.clientIP(r), r.UserAgent()); err != nil {
		if errors.Is(err, auth.ErrSessionNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if targetID == sess.ID {
		s.clearSessionCookie(w, r)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAuthRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireAuthSession(w, r)
	if !ok {
		return
	}
	count, err := s.auth.RevokeOtherSessions(sess.ID, s.clientIP(r), r.UserAgent())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revoked": count})
}

func (s *Server) handleAuthChangePassword(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireAuthSession(w, r)
	if !ok {
		return
	}
	ip := s.clientIP(r)
	if !s.checkWebRateLimit(w, ip) {
		return
	}

	var req struct {
		CurrentPassword string `json:"current_password"`
		TOTPCode        string `json:"totp_code"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	if err := s.auth.ChangePassword(req.CurrentPassword, req.TOTPCode, req.NewPassword, sess.ID, ip, r.UserAgent()); err != nil {
		s.recordWebAuthFailure(ip)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.steps.clear()
	s.recordWebAuthSuccess(ip)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAuthRegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAuthSession(w, r); !ok {
		return
	}
	ip := s.clientIP(r)
	if !s.checkWebRateLimit(w, ip) {
		return
	}

	var req struct {
		CurrentPassword string `json:"current_password"`
		TOTPCode        string `json:"totp_code"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	codes, err := s.auth.RegenerateRecoveryCodes(req.CurrentPassword, req.TOTPCode, ip, r.UserAgent())
	if err != nil {
		s.recordWebAuthFailure(ip)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordWebAuthSuccess(ip)
	writeJSON(w, http.StatusOK, map[string]any{
		"recovery_codes":           codes,
		"remaining_recovery_codes": len(codes),
	})
}

func (s *Server) handleAuthRebindTOTPStart(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireAuthSession(w, r)
	if !ok {
		return
	}
	ip := s.clientIP(r)
	if !s.checkWebRateLimit(w, ip) {
		return
	}

	var req struct {
		CurrentPassword string `json:"current_password"`
		TOTPCode        string `json:"totp_code"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	secret, otpauthURI, err := s.auth.BeginRebindTOTP(sess.ID, req.CurrentPassword, req.TOTPCode, ip, r.UserAgent())
	if err != nil {
		s.recordWebAuthFailure(ip)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordWebAuthSuccess(ip)
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":      secret,
		"otpauth_uri": otpauthURI,
	})
}

func (s *Server) handleAuthRebindTOTPConfirm(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireAuthSession(w, r)
	if !ok {
		return
	}
	ip := s.clientIP(r)
	if !s.checkWebRateLimit(w, ip) {
		return
	}

	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	codes, err := s.auth.ConfirmRebindTOTP(sess.ID, req.Code, ip, r.UserAgent())
	if err != nil {
		s.recordWebAuthFailure(ip)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.steps.clear()
	s.recordWebAuthSuccess(ip)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                       true,
		"recovery_codes":           codes,
		"remaining_recovery_codes": len(codes),
	})
}

func (s *Server) handleAuthAudit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAuthSession(w, r); !ok {
		return
	}
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"events": s.auth.ListAuditEvents(limit),
	})
}
