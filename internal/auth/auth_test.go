package auth

import (
	"testing"
	"time"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("SuperSecret!2026")
	if err != nil {
		t.Fatalf("HashPassword error: %v", err)
	}
	if !VerifyPasswordHash("SuperSecret!2026", hash) {
		t.Fatal("expected password to verify")
	}
	if VerifyPasswordHash("WrongPass!2026", hash) {
		t.Fatal("expected wrong password to fail")
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected short password to be rejected")
	}
}

func TestTOTPVerifyAndReplayProtection(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	now := time.Unix(1700000010, 0)
	step := now.Unix() / totpPeriodSeconds
	code, err := GenerateTOTPCode(secret, step)
	if err != nil {
		t.Fatalf("GenerateTOTPCode: %v", err)
	}

	gotStep, ok := VerifyTOTPCode(secret, code, now, 0)
	if !ok || gotStep != step {
		t.Fatalf("expected valid TOTP at step %d, got ok=%v step=%d", step, ok, gotStep)
	}

	// Replaying same step must be rejected
	if _, ok := VerifyTOTPCode(secret, code, now, gotStep); ok {
		t.Fatal("expected replay of same TOTP step to be rejected")
	}

	// Next step succeeds
	nextTime := now.Add(30 * time.Second)
	nextCode, _ := GenerateTOTPCode(secret, step+1)
	if s2, ok := VerifyTOTPCode(secret, nextCode, nextTime, gotStep); !ok || s2 != step+1 {
		t.Fatalf("expected next step to succeed, got ok=%v step=%d", ok, s2)
	}
}

func TestStoreFullLifecycleAndPersistence(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	st.nowFunc = func() time.Time { return now }

	if st.IsInitialized() {
		t.Fatal("expected uninitialized store")
	}

	if err := st.InitAdmin("admin", "StrongPass123!", false); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	if !st.IsInitialized() {
		t.Fatal("expected initialized store")
	}

	// First login: TOTP not enabled yet
	totpEnabled, err := st.VerifyLoginPassword("admin", "StrongPass123!")
	if err != nil || totpEnabled {
		t.Fatalf("VerifyLoginPassword got totpEnabled=%v err=%v", totpEnabled, err)
	}

	pending, err := st.CreatePending(PendingStageSetupTOTP, true, "1.2.3.4", "TestUA")
	if err != nil {
		t.Fatalf("CreatePending: %v", err)
	}
	secret, uri, _, err := st.PreparePendingTOTPSetup(pending)
	if err != nil || secret == "" || uri == "" {
		t.Fatalf("PreparePendingTOTPSetup failed: err=%v", err)
	}

	code, _ := GenerateTOTPCode(secret, now.Unix()/30)
	sessTok, sess, recoveryCodes, err := st.CompleteTOTPSetup(pending, code, "1.2.3.4", "TestUA")
	if err != nil {
		t.Fatalf("CompleteTOTPSetup: %v", err)
	}
	if len(recoveryCodes) != 10 {
		t.Fatalf("expected 10 recovery codes, got %d", len(recoveryCodes))
	}

	// Reload from disk (simulates Hub restart)
	st2, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore reload: %v", err)
	}
	st2.nowFunc = func() time.Time { return now.Add(time.Hour) }

	v, ok := st2.ValidateSession(sessTok)
	if !ok || v.ID != sess.ID {
		t.Fatalf("expected persisted session to remain valid after reload")
	}

	// Login with one-time recovery code
	p2, err := st2.CreatePending(PendingStageVerifyTOTP, false, "5.6.7.8", "UA2")
	if err != nil {
		t.Fatalf("CreatePending 2: %v", err)
	}
	_, _, usedRec, rem, err := st2.CompleteTOTPVerify(p2, recoveryCodes[0], "5.6.7.8", "UA2")
	if err != nil || !usedRec || rem != 9 {
		t.Fatalf("expected recovery code login to succeed with 9 remaining, got err=%v used=%v rem=%d", err, usedRec, rem)
	}

	// Reusing the same recovery code must fail
	p3, _ := st2.CreatePending(PendingStageVerifyTOTP, false, "5.6.7.8", "UA2")
	if _, _, _, _, err := st2.CompleteTOTPVerify(p3, recoveryCodes[0], "5.6.7.8", "UA2"); err == nil {
		t.Fatal("expected reused recovery code to fail")
	}

	// CLI reset-2fa revokes all sessions and clears TOTP
	if err := st2.Reset2FACLI(); err != nil {
		t.Fatalf("Reset2FACLI: %v", err)
	}
	if _, ok := st2.ValidateSession(sessTok); ok {
		t.Fatal("expected old session to be revoked after Reset2FACLI")
	}
	_, _, totpOn, remAfter := st2.StatusInfo()
	if totpOn || remAfter != 0 {
		t.Fatalf("expected TOTP cleared after Reset2FACLI, got totp=%v rem=%d", totpOn, remAfter)
	}
}
