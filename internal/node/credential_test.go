package node

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestEnrollmentIsAtomicAndRevocable(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec, code, err := s.Create(CreateNodeReq{Name: "one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.FindByToken(code); ok {
		t.Fatal("enrollment can authenticate")
	}
	var winners atomic.Int32
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			if id, err := s.Enroll(code, hashToken("secret")); err == nil && id == rec.ID {
				winners.Add(1)
			}
		})
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatalf("winners: %d", winners.Load())
	}
	saved, err := os.ReadFile(filepath.Join(dir, "nodes.json"))
	if err != nil || strings.Contains(string(saved), code) || strings.Contains(string(saved), "secret") {
		t.Fatal("persistence")
	}
	s, err = NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Enroll(code, hashToken("different")); !errors.Is(err, ErrCredential) {
		t.Fatal("replay")
	}
	if _, _, err = s.IssueEnrollment(rec.ID, false); !errors.Is(err, ErrConflict) {
		t.Fatal("bypassed revoke")
	}
	if err = s.CommitRotation(rec.ID, hashToken("secret"), hashToken("next")); err != nil {
		t.Fatal(err)
	}
	if err = s.CommitRotation(rec.ID, hashToken("secret"), hashToken("race")); err == nil {
		t.Fatal("stale rotation")
	}
	if _, ok := s.FindByToken("secret"); ok {
		t.Fatal("old credential live")
	}
	if _, ok := s.FindByToken("next"); !ok {
		t.Fatal("rotation failed")
	}
	code, _, err = s.IssueEnrollment(rec.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.FindByToken("next"); ok {
		t.Fatal("revoked credential live")
	}
	s.nodes[rec.ID].EnrollmentExpires = 1
	if _, err = s.Enroll(code, hashToken("other")); err == nil {
		t.Fatal("accepted expired")
	}
	code, _, err = s.IssueEnrollment(rec.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(dir, "nodes.json.tmp"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Enroll(code, hashToken("uncommitted")); err == nil {
		t.Fatal("failed persistence accepted")
	}
	if _, ok := s.FindByToken("uncommitted"); ok {
		t.Fatal("disk rollback failed")
	}
}
