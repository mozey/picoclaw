package routing

import (
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
)

func chatPrefixConfig(rules []config.DispatchRule) *config.Config {
	cfg := testConfig([]config.AgentConfig{
		{ID: "main", Default: true},
		{ID: "alpha"},
		{ID: "beta"},
	})
	cfg.Agents.Dispatch = &config.DispatchConfig{Rules: rules}
	return cfg
}

// resolveChat routes a pico direct chat whose ChatID follows the
// "<domainRef>:<threadID>" session-id convention, producing the dispatch view
// chat string "direct:pico:<chatID>".
func resolveChat(cfg *config.Config, chatID string) ResolvedRoute {
	r := NewRouteResolver(cfg)
	return r.ResolveRoute(bus.InboundContext{
		Channel:  "pico",
		ChatType: "direct",
		ChatID:   chatID,
		SenderID: "pico-user",
	})
}

func TestResolveRoute_ChatPrefix(t *testing.T) {
	cfg := chatPrefixConfig([]config.DispatchRule{
		{
			Name:  "alpha-domain",
			Agent: "alpha",
			When:  config.DispatchSelector{ChatPrefix: "direct:pico:d-alpha:"},
		},
	})

	for _, chatID := range []string{"pico:d-alpha:t-123", "pico:d-alpha:t-456"} {
		if route := resolveChat(cfg, chatID); route.AgentID != "alpha" {
			t.Errorf("chat %q: AgentID = %q, want alpha", chatID, route.AgentID)
		}
	}
	for _, chatID := range []string{"pico:d-beta:t-1", "pico:main"} {
		if route := resolveChat(cfg, chatID); route.AgentID != "main" {
			t.Errorf("chat %q: AgentID = %q, want default main", chatID, route.AgentID)
		}
	}
}

func TestResolveRoute_ChatPrefix_Normalized(t *testing.T) {
	cfg := chatPrefixConfig([]config.DispatchRule{
		{
			Name:  "alpha-domain",
			Agent: "alpha",
			When:  config.DispatchSelector{ChatPrefix: "  DIRECT:Pico:D-Alpha: "},
		},
	})

	if route := resolveChat(cfg, "pico:d-alpha:t-1"); route.AgentID != "alpha" {
		t.Errorf("AgentID = %q, want alpha (prefix must be trimmed and lowercased)", route.AgentID)
	}
}

func TestResolveRoute_ChatPrefix_ExactChatTakesPrecedence(t *testing.T) {
	cfg := chatPrefixConfig([]config.DispatchRule{
		{
			Name:  "exact-thread",
			Agent: "beta",
			When:  config.DispatchSelector{Chat: "direct:pico:d-alpha:t-123"},
		},
		{
			Name:  "alpha-domain",
			Agent: "alpha",
			When:  config.DispatchSelector{ChatPrefix: "direct:pico:d-alpha:"},
		},
	})

	if route := resolveChat(cfg, "pico:d-alpha:t-123"); route.AgentID != "beta" {
		t.Errorf("exact chat rule must win when it appears first: AgentID = %q, want beta", route.AgentID)
	}
	if route := resolveChat(cfg, "pico:d-alpha:t-456"); route.AgentID != "alpha" {
		t.Errorf("prefix rule must match the remaining threads: AgentID = %q, want alpha", route.AgentID)
	}
}

func TestSelectorHasAnyConstraint_ChatPrefix(t *testing.T) {
	if !selectorHasAnyConstraint(config.DispatchSelector{ChatPrefix: "direct:pico:"}) {
		t.Fatal("a chat_prefix-only selector must count as a constraint, otherwise the rule is skipped")
	}
}
