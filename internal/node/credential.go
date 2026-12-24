package node

import (
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"time"
)

const EnrollmentTTL = 5 * time.Minute

var ErrCredential = errors.New("credential invalid or expired")

func (n *NodeRecord) issueEnrollment() string {
	code := "hle_" + randomHex(32)
	n.EnrollmentHash = hashToken(code)
	n.EnrollmentExpires = time.Now().Add(EnrollmentTTL).Unix()
	return code
}

// Changes to credentials are committed to disk before publishing them to callers.
func (s *Store) commitCredential(n *NodeRecord, updated NodeRecord) error {
	old := *n
	*n = updated
	if err := s.saveNodesLocked(); err != nil {
		*n = old
		return err
	}
	return nil
}

func (s *Store) IssueEnrollment(id string, revoke bool) (string, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.nodes[id]
	if n == nil {
		return "", 0, ErrNotFound
	}
	if n.IsLocal {
		return "", 0, ErrIsLocal
	}
	if n.TokenHash != "" && !revoke {
		return "", 0, ErrConflict
	}
	updated := *n
	updated.TokenHash = ""
	updated.RotatedAt = ""
	code := updated.issueEnrollment()
	return code, updated.EnrollmentExpires, s.commitCredential(n, updated)
}

func (s *Store) setCredential(n *NodeRecord, digest string) error {
	raw, err := hex.DecodeString(digest)
	if err != nil || len(raw) != 32 || hex.EncodeToString(raw) != digest {
		return ErrCredential
	}
	for _, other := range s.nodes {
		if other.TokenHash == digest {
			return ErrCredential
		}
	}
	updated := *n
	updated.TokenHash = digest
	updated.EnrollmentHash = ""
	updated.EnrollmentExpires = 0
	updated.RotatedAt = time.Now().UTC().Format(time.RFC3339)
	return s.commitCredential(n, updated)
}

func (s *Store) Enroll(code, digest string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	target := []byte(hashToken(code))
	for _, n := range s.nodes {
		if n.IsLocal || n.TokenHash != "" || n.EnrollmentExpires <= time.Now().Unix() {
			continue
		}
		if subtle.ConstantTimeCompare(target, []byte(n.EnrollmentHash)) == 1 {
			return n.ID, s.setCredential(n, digest)
		}
	}
	return "", ErrCredential
}

func (s *Store) CommitRotation(id, old, digest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.nodes[id]
	if n == nil || n.IsLocal || old == "" || n.TokenHash != old {
		return ErrCredential
	}
	return s.setCredential(n, digest)
}
