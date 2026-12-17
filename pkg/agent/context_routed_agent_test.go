package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	runtimeevents "github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
)

// routedAgentFixture is an AgentLoop with a default agent ("main") and a
// routed agent ("support"), plus a session key bound to "support" the way
// session allocation binds one: opaque key + scope metadata naming the owner.
type routedAgentFixture struct {
	al           *AgentLoop
	defaultAgent *AgentInstance
	routedAgent  *AgentInstance
	sessionKey   string
}

func newRoutedAgentFixture(t *testing.T) *routedAgentFixture {
	t.Helper()

	workspace := t.TempDir()
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Workspace:                 filepath.Join(workspace, "default"),
				ModelName:                 "test-model",
				MaxTokens:                 4096,
				MaxToolIterations:         10,
				ContextWindow:             8000,
				SummarizeMessageThreshold: 2,
				SummarizeTokenPercent:     75,
			},
			List: []config.AgentConfig{
				{
					ID:        "main",
					Default:   true,
					Workspace: filepath.Join(workspace, "main"),
				},
				{
					ID:        "support",
					Workspace: filepath.Join(workspace, "support"),
				},
			},
			Dispatch: &config.DispatchConfig{
				Rules: []config.DispatchRule{
					{
						Name:  "support-dingtalk",
						Agent: "support",
						When: config.DispatchSelector{
							Channel: "dingtalk",
						},
					},
				},
			},
		},
		Session: config.SessionConfig{
			Dimensions: []string{"chat"},
		},
	}

	al := newCMTestAgentLoop(cfg)

	defaultAgent := al.registry.GetDefaultAgent()
	if defaultAgent == nil {
		t.Fatal("expected default agent")
	}
	routed, ok := al.registry.GetAgent("support")
	if !ok || routed == nil {
		t.Fatal("expected support agent")
	}

	metaStore, ok := routed.Sessions.(session.MetadataAwareSessionStore)
	if !ok {
		t.Fatal("support session store does not support metadata")
	}
	alias := "agent:support:dingtalk:chat:c001"
	key := session.BuildOpaqueSessionKey(alias)
	scope := &session.SessionScope{
		Version:    session.ScopeVersionV1,
		AgentID:    "support",
		Channel:    "dingtalk",
		Account:    "default",
		Dimensions: []string{"chat"},
		Values: map[string]string{
			"chat": "chat:c001",
		},
	}
	metaStore.EnsureSessionMetadata(key, scope, []string{alias})

	if got := al.agentForSession(key); got == nil || got.ID != "support" {
		t.Fatalf("agentForSession(%q) did not resolve to the support agent", key)
	}

	return &routedAgentFixture{
		al:           al,
		defaultAgent: defaultAgent,
		routedAgent:  routed,
		sessionKey:   key,
	}
}

// TestLegacyAssemble_RoutedAgent verifies that Assemble reads history from the
// store of the agent that owns the session, not always from the default agent.
// Regression test for #3301: routed agents received empty history every turn.
func TestLegacyAssemble_RoutedAgent(t *testing.T) {
	f := newRoutedAgentFixture(t)

	history := []providers.Message{
		{Role: "user", Content: "hello support"},
		{Role: "assistant", Content: "hi from support"},
	}
	f.routedAgent.Sessions.SetHistory(f.sessionKey, history)

	resp, err := f.al.contextManager.Assemble(context.Background(), &AssembleRequest{
		SessionKey: f.sessionKey,
		Budget:     8000,
		MaxTokens:  4096,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.History) != len(history) {
		t.Fatalf("expected %d messages from the routed agent's store, got %d", len(history), len(resp.History))
	}
	for i, msg := range resp.History {
		if msg.Content != history[i].Content || msg.Role != history[i].Role {
			t.Fatalf("message %d mismatch: want %+v, got %+v", i, history[i], msg)
		}
	}
}

// TestLegacyCompact_Summarize_RoutedAgent verifies that proactive
// summarization runs against the owning agent's session store.
// Regression test for #3301: routed agents never summarized.
func TestLegacyCompact_Summarize_RoutedAgent(t *testing.T) {
	f := newRoutedAgentFixture(t)

	history := []providers.Message{
		{Role: "user", Content: "q1"},
		{Role: "assistant", Content: "a1"},
		{Role: "user", Content: "q2"},
		{Role: "assistant", Content: "a2"},
		{Role: "user", Content: "q3"},
		{Role: "assistant", Content: "a3"},
	}
	f.routedAgent.Sessions.SetHistory(f.sessionKey, history)

	runtimeCh, closeRuntimeEvents := subscribeRuntimeEventsForTest(
		t,
		f.al,
		16,
		runtimeevents.KindAgentSessionSummarize,
	)
	defer closeRuntimeEvents()

	err := f.al.contextManager.Compact(context.Background(), &CompactRequest{
		SessionKey: f.sessionKey,
		Reason:     ContextCompressReasonSummarize,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	waitForRuntimeEvent(t, runtimeCh, 5*time.Second, func(evt runtimeevents.Event) bool {
		return evt.Kind == runtimeevents.KindAgentSessionSummarize
	})

	newHistory := f.routedAgent.Sessions.GetHistory(f.sessionKey)
	if len(newHistory) >= len(history) {
		t.Fatalf("expected summarization to reduce the routed agent's history from %d messages, got %d", len(history), len(newHistory))
	}
}

// TestLegacyCompact_Overflow_RoutedAgent verifies that emergency compression
// runs against the owning agent's session store.
// Regression test for #3301: routed agents never compressed.
func TestLegacyCompact_Overflow_RoutedAgent(t *testing.T) {
	f := newRoutedAgentFixture(t)

	history := []providers.Message{
		{Role: "user", Content: "msg 1"},
		{Role: "assistant", Content: "resp 1"},
		{Role: "user", Content: "msg 2"},
		{Role: "assistant", Content: "resp 2"},
		{Role: "user", Content: "msg 3"},
	}
	f.routedAgent.Sessions.SetHistory(f.sessionKey, history)

	err := f.al.contextManager.Compact(context.Background(), &CompactRequest{
		SessionKey: f.sessionKey,
		Reason:     ContextCompressReasonRetry,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	newHistory := f.routedAgent.Sessions.GetHistory(f.sessionKey)
	if len(newHistory) >= len(history) {
		t.Fatalf("expected compressed history on the routed agent, got %d messages (was %d)", len(newHistory), len(history))
	}

	summary := f.routedAgent.Sessions.GetSummary(f.sessionKey)
	if !strings.Contains(summary, "Emergency compression") {
		t.Fatalf("expected compression note in the routed agent's summary, got %q", summary)
	}
}
