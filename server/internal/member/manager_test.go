package member

import (
	"sync"
	"testing"

	"github.com/m1k1o/neko/server/internal/config"
	"github.com/m1k1o/neko/server/internal/member/object"
	"github.com/m1k1o/neko/server/internal/session"
	"github.com/m1k1o/neko/server/pkg/types"
)

func TestNewPanicsOnUnknownProvider(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic on unknown member provider, got nil")
		}
	}()

	sessions := session.New(&config.Session{})
	New(sessions, &config.Member{Provider: "multi-user-typo"})
}

func TestConcurrentLoginAndCRUDRaceSafe(t *testing.T) {
	sessions := session.New(&config.Session{})
	cfg := &config.Member{
		Provider: "object",
		Object: object.Config{
			Users: []object.User{
				{Username: "alice", Password: "secret", Profile: types.MemberProfile{Name: "Alice", CanLogin: true}},
			},
		},
	}
	m := New(sessions, cfg)
	if err := m.Connect(); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _, _ = m.Login("alice", "secret")
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = m.UpdateProfile("alice", types.MemberProfile{Name: "Alice", CanLogin: true})
			}
		}()
	}
	wg.Wait()
}
