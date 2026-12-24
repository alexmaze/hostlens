package collector

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"hostlens/internal/config"
)

func TestDiscoveredFilesExcludePrivateState(t *testing.T) {
	cfg := config.Default()
	cfg.FilePath = filepath.Join(t.TempDir(), "config.yaml")
	dir := t.TempDir()
	normal := filepath.Join(dir, "compose.yaml")
	link := filepath.Join(dir, "linked.yaml")
	for _, path := range []string{cfg.FilePath, normal} {
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(cfg.FilePath, link); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{cfg.FilePath: true, link: true, normal: true}
	for _, path := range []string{cfg.FilePath, link} {
		if _, status, _ := ReadWhitelistedConfigFile(cfg, path, allowed); status != http.StatusForbidden {
			t.Fatal("allowed protected path")
		}
	}
	if _, status, err := ReadWhitelistedConfigFile(cfg, normal, allowed); status != http.StatusOK {
		t.Fatal(err)
	}
}
