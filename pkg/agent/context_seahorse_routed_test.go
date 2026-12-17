//go:build !mipsle && !netbsd && !(freebsd && arm)

package agent

import (
	"context"
	"testing"

	"github.com/sipeed/picoclaw/pkg/providers"
)

// TestSeahorseBootstrap_RoutedAgent verifies that the seahorse context manager
// constructor bootstraps the session stores of ALL registered agents, not only
// the default one. Routed agents keep their own JSONL stores, so their
// pre-existing sessions must be reconciled into the seahorse DB at startup.
func TestSeahorseBootstrap_RoutedAgent(t *testing.T) {
	f := newRoutedAgentFixture(t)

	// Pre-existing history in both stores, as it would exist on startup
	// before the seahorse manager is constructed.
	f.defaultAgent.Sessions.SetHistory("agent:main:dingtalk:chat:c001", []providers.Message{
		{Role: "user", Content: "hello main"},
	})
	f.routedAgent.Sessions.SetHistory(f.sessionKey, []providers.Message{
		{Role: "user", Content: "hello support"},
	})

	mgr, err := newSeahorseContextManager(nil, f.al)
	if err != nil {
		t.Fatalf("newSeahorseContextManager: %v", err)
	}
	shCM, ok := mgr.(*seahorseContextManager)
	if !ok {
		t.Fatalf("expected *seahorseContextManager, got %T", mgr)
	}

	ctx := context.Background()
	store := shCM.engine.GetRetrieval().Store()
	for _, tc := range []struct {
		name        string
		sessionKey  string
		wantContent string
	}{
		{name: "default agent session", sessionKey: "agent:main:dingtalk:chat:c001", wantContent: "hello main"},
		{name: "routed agent session", sessionKey: f.sessionKey, wantContent: "hello support"},
	} {
		conv, err := store.GetOrCreateConversation(ctx, tc.sessionKey)
		if err != nil {
			t.Fatalf("%s: GetOrCreateConversation: %v", tc.name, err)
		}
		stored, err := store.GetMessages(ctx, conv.ConversationID, 20, 0)
		if err != nil {
			t.Fatalf("%s: GetMessages: %v", tc.name, err)
		}
		found := false
		for _, msg := range stored {
			if msg.Content == tc.wantContent {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s: expected bootstrapped message %q in seahorse DB, got %d messages", tc.name, tc.wantContent, len(stored))
		}
	}
}
