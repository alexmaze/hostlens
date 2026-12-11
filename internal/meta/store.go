package meta

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const keySep = "::"

type Link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type ProjectMeta struct {
	Note      string   `json:"note"`
	Tags      []string `json:"tags"`
	Links     []Link   `json:"links"`
	UpdatedAt string   `json:"updated_at,omitempty"`
}

type Store struct {
	path           string
	defaultNodeID  string
	mu             sync.RWMutex
	data           map[string]ProjectMeta
}

func NewStore(path string, defaultNodeID ...string) (*Store, error) {
	defID := "local"
	if len(defaultNodeID) > 0 && defaultNodeID[0] != "" {
		defID = defaultNodeID[0]
	}
	s := &Store{
		path:          path,
		defaultNodeID: defID,
		data:          make(map[string]ProjectMeta),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func ScopedKey(nodeID, projectID string) string {
	return nodeID + keySep + projectID
}

func (s *Store) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	var m map[string]ProjectMeta
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	if m == nil {
		return nil
	}

	// Migrate legacy unscoped keys (without "::") to defaultNodeID
	migrated := make(map[string]ProjectMeta, len(m))
	for k, v := range m {
		if strings.Contains(k, keySep) {
			migrated[k] = v
		} else {
			scoped := ScopedKey(s.defaultNodeID, k)
			if _, exists := m[scoped]; !exists {
				migrated[scoped] = v
			}
		}
	}
	s.data = migrated
	return nil
}

// All returns all entries for the default node (backward compatible for single-node collector).
func (s *Store) All() map[string]ProjectMeta {
	return s.AllForNode(s.defaultNodeID)
}

// AllForNode returns a map of projectID -> ProjectMeta for the given node.
func (s *Store) AllForNode(nodeID string) map[string]ProjectMeta {
	s.mu.RLock()
	defer s.mu.RUnlock()

	prefix := nodeID + keySep
	out := make(map[string]ProjectMeta)
	for k, v := range s.data {
		if strings.HasPrefix(k, prefix) {
			out[strings.TrimPrefix(k, prefix)] = v
		}
	}
	return out
}

func (s *Store) Get(key string) ProjectMeta {
	return s.GetForNode(s.defaultNodeID, key)
}

func (s *Store) GetForNode(nodeID, projectID string) ProjectMeta {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data[ScopedKey(nodeID, projectID)]
}

func (s *Store) Set(key string, pm ProjectMeta) (ProjectMeta, error) {
	return s.SetForNode(s.defaultNodeID, key, pm)
}

func (s *Store) SetForNode(nodeID, projectID string, pm ProjectMeta) (ProjectMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if pm.Tags == nil {
		pm.Tags = []string{}
	}
	if pm.Links == nil {
		pm.Links = []Link{}
	}
	pm.UpdatedAt = time.Now().Format(time.RFC3339)
	s.data[ScopedKey(nodeID, projectID)] = pm

	return pm, s.saveLocked()
}

// DeleteNode removes all metadata entries belonging to a deleted node.
func (s *Store) DeleteNode(nodeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	prefix := nodeID + keySep
	changed := false
	for k := range s.data {
		if strings.HasPrefix(k, prefix) {
			delete(s.data, k)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
