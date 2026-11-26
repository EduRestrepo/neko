package filetransfer

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/m1k1o/neko/server/pkg/auth"
)

func TestRejectsDotAndTraversalFilenames(t *testing.T) {
	m, sess := newTestManager(t)

	badNames := []string{"", ".", "..", "../secret.txt", "a/b.txt", `a\b.txt`}
	for _, name := range badNames {
		req := httptest.NewRequest(http.MethodGet, "/?filename="+name, nil)
		req = req.WithContext(auth.SetSession(req, sess))
		if err := m.downloadFileHandler(httptest.NewRecorder(), req); err == nil {
			t.Errorf("downloadFileHandler(%q) succeeded, want error", name)
		}

		delReq := httptest.NewRequest(http.MethodDelete, "/?filename="+name, nil)
		delReq = delReq.WithContext(auth.SetSession(delReq, sess))
		if err := m.deleteFileHandler(httptest.NewRecorder(), delReq); err == nil {
			t.Errorf("deleteFileHandler(%q) succeeded, want error", name)
		}
	}

	// RootDir must still exist after DELETE ?filename=.
	if _, err := os.Stat(m.config.RootDir); err != nil {
		t.Fatalf("RootDir was affected: %v", err)
	}
}

func TestDownloadBlocksSymlinkEscape(t *testing.T) {
	m, sess := newTestManager(t)

	outsideDir := t.TempDir()
	secretPath := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("top-secret"), 0600); err != nil {
		t.Fatal(err)
	}

	linkPath := filepath.Join(m.config.RootDir, "escape.txt")
	if err := os.Symlink(secretPath, linkPath); err != nil {
		t.Skipf("symlinks unsupported in this environment: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/?filename=escape.txt", nil)
	req = req.WithContext(auth.SetSession(req, sess))
	rec := httptest.NewRecorder()
	if err := m.downloadFileHandler(rec, req); err == nil {
		t.Fatalf("downloadFileHandler followed symlink outside RootDir (status %d)", rec.Code)
	}
}
