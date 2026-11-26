package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/m1k1o/neko/server/internal/api"
	"github.com/m1k1o/neko/server/internal/config"
	"github.com/m1k1o/neko/server/internal/member"
	"github.com/m1k1o/neko/server/internal/session"
	"github.com/m1k1o/neko/server/pkg/types"
)

func newBatchTestManager(t *testing.T) (*HttpManagerCtx, string) {
	t.Helper()

	memberConfig := &config.Member{Provider: "noauth"}
	sessionManager := session.New(&config.Session{})
	_, token, err := sessionManager.Create("user-1", types.MemberProfile{CanLogin: true, IsAdmin: true})
	if err != nil {
		t.Fatal(err)
	}
	apiManager := api.New(sessionManager, member.New(sessionManager, memberConfig), nil, nil, memberConfig, &config.Server{})
	manager := New(testWebSocketManager{}, apiManager, &config.Server{}, memberConfig)
	return manager, token
}

func TestBatchRequiresAuthentication(t *testing.T) {
	manager, _ := newBatchTestManager(t)

	body := bytes.NewBufferString(`[{"path":"/api/stats","method":"GET"}]`)
	req := httptest.NewRequest(http.MethodPost, "/api/batch", body)
	rec := httptest.NewRecorder()
	manager.router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/batch status = %d, want 401", rec.Code)
	}
}

func TestBatchBlocksExcludedAndTraversalPaths(t *testing.T) {
	manager, token := newBatchTestManager(t)

	payload := []BatchRequest{
		{Path: "/api/batch?x=1", Method: http.MethodPost, Body: json.RawMessage(`[]`)},
		{Path: "/api/ws?token=abc", Method: http.MethodGet},
		{Path: "/api/login", Method: http.MethodPost},
		{Path: "/api/../health", Method: http.MethodGet},
		{Path: "/health", Method: http.MethodGet},
		{Path: "/api/stats", Method: http.MethodGet},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/batch", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	manager.router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var responses []BatchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &responses); err != nil {
		t.Fatalf("failed to decode batch responses: %v", err)
	}
	if len(responses) != len(payload) {
		t.Fatalf("got %d responses, want %d", len(responses), len(payload))
	}

	for i := 0; i < 5; i++ {
		if responses[i].Status != http.StatusBadRequest {
			t.Errorf("response[%d] (%s) status = %d, want 400", i, responses[i].Path, responses[i].Status)
		}
	}
	if responses[5].Status != http.StatusOK {
		t.Errorf("response[5] (/api/stats) status = %d, want 200", responses[5].Status)
	}
}

func TestBatchEnforcesMaxRequests(t *testing.T) {
	manager, token := newBatchTestManager(t)

	payload := make([]BatchRequest, maxBatchRequests+1)
	for i := range payload {
		payload[i] = BatchRequest{Path: "/api/stats", Method: http.MethodGet}
	}
	raw, _ := json.Marshal(payload)

	req := httptest.NewRequest(http.MethodPost, "/api/batch", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	manager.router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized batch status = %d, want 400", rec.Code)
	}
}

func TestRedactRequestURI(t *testing.T) {
	got := redactRequestURI("/api/ws?token=supersecret&foo=bar&pwd=123")
	if bytes.Contains([]byte(got), []byte("supersecret")) || bytes.Contains([]byte(got), []byte("123")) {
		t.Fatalf("sensitive query parameter leaked in %q", got)
	}
	if !bytes.Contains([]byte(got), []byte("foo=bar")) {
		t.Fatalf("non-sensitive parameter missing in %q", got)
	}
}
