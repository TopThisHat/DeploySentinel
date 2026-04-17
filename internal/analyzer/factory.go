package analyzer

import (
	"context"
	"fmt"
	"strings"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// Provider is the narrow contract shared by every LLM backend. The cli
// package's Analyzer interface is a drop-in alias of this — anything that
// satisfies Provider satisfies Analyzer.
type Provider interface {
	Diagnose(ctx context.Context, state *model.ClusterState, patternContext string) (*model.Diagnosis, error)
}

// ProviderSelection is the configuration view of which LLM provider to use.
// Adding a new provider = adding a case in NewFromSelection plus a concrete
// analyzer type.
type ProviderSelection struct {
	// Name selects the provider family. Case-insensitive. "" defaults to claude.
	Name string
	// APIKey is the credential passed in the provider-specific auth header.
	APIKey string
	// Model identifier. Provider-specific default applied when empty.
	Model string
	// BaseURL overrides the provider's default endpoint (required when
	// Name == "openai-compatible", optional for "openai").
	BaseURL string
	// AuthHeader + AuthPrefix customize how the API key is transmitted.
	// Only meaningful for HTTP-based providers (OpenAI / OpenAI-compatible).
	AuthHeader string
	AuthPrefix string
}

// NewFromSelection builds the concrete analyzer matching sel.Name. Returns
// an error for unknown providers or obviously invalid configurations so the
// CLI can fail fast with a useful message.
func NewFromSelection(sel ProviderSelection) (Provider, error) {
	name := strings.ToLower(strings.TrimSpace(sel.Name))
	if name == "" {
		name = "claude"
	}
	switch name {
	case "claude", "anthropic":
		if sel.APIKey == "" {
			return nil, fmt.Errorf("claude provider requires an API key")
		}
		return NewClaudeAnalyzer(sel.APIKey, sel.Model), nil

	case "openai":
		if sel.APIKey == "" {
			return nil, fmt.Errorf("openai provider requires an API key")
		}
		return NewOpenAIAnalyzer(OpenAIConfig{
			APIKey:     sel.APIKey,
			Model:      sel.Model,
			BaseURL:    sel.BaseURL, // empty → defaults to api.openai.com/v1
			AuthHeader: sel.AuthHeader,
			AuthPrefix: sel.AuthPrefix,
		}), nil

	case "openai-compatible", "openai_compatible", "compatible":
		// Enterprise / self-hosted: base URL is required so we don't
		// silently fall back to api.openai.com with their credentials.
		if sel.BaseURL == "" {
			return nil, fmt.Errorf("openai-compatible provider requires --base-url")
		}
		return NewOpenAIAnalyzer(OpenAIConfig{
			APIKey:     sel.APIKey, // may legitimately be empty for unauth'd local endpoints
			Model:      sel.Model,
			BaseURL:    sel.BaseURL,
			AuthHeader: sel.AuthHeader,
			AuthPrefix: sel.AuthPrefix,
		}), nil

	default:
		return nil, fmt.Errorf("unknown provider %q (supported: claude, openai, openai-compatible)", sel.Name)
	}
}

// compile-time: both concrete analyzers satisfy Provider.
var (
	_ Provider = (*ClaudeAnalyzer)(nil)
	_ Provider = (*OpenAIAnalyzer)(nil)
)
