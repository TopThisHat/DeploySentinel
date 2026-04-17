package analyzer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// defaultOpenAIBaseURL is the upstream endpoint. For Azure OpenAI, vLLM,
// Ollama, LM Studio, or enterprise gateways the caller overrides this via
// OpenAIConfig.BaseURL.
const defaultOpenAIBaseURL = "https://api.openai.com/v1"

// OpenAIConfig describes how to talk to an OpenAI or OpenAI-compatible API.
// All fields except APIKey have sensible zero-value defaults, so the minimum
// useful construction is `OpenAIConfig{APIKey: "..."}`.
type OpenAIConfig struct {
	// APIKey is sent in the auth header. Empty for providers that don't
	// require authentication (e.g. local Ollama with default settings).
	APIKey string
	// Model identifier passed through in the request body.
	Model string
	// BaseURL overrides api.openai.com. Must not include a trailing slash.
	BaseURL string
	// AuthHeader defaults to "Authorization". Enterprise gateways often use
	// "Api-Key" or "X-API-Key" instead.
	AuthHeader string
	// AuthPrefix defaults to "Bearer " (note the trailing space). Empty
	// string means "send the raw token" — Azure OpenAI and some gateways
	// want the key without a prefix.
	AuthPrefix string
	// HTTPClient lets tests inject a stub. Defaults to a client with a
	// reasonable per-request timeout.
	HTTPClient *http.Client
}

// OpenAIAnalyzer implements the Analyzer interface against any endpoint that
// speaks the OpenAI /v1/chat/completions protocol. That covers real OpenAI,
// Azure OpenAI, Anthropic's OpenAI-compat mode, vLLM, Ollama, LM Studio, and
// most enterprise LLM gateways.
type OpenAIAnalyzer struct {
	cfg    OpenAIConfig
	retry  RetryConfig
	client *http.Client
}

// NewOpenAIAnalyzer applies defaults and returns an analyzer ready to call.
// Invalid configuration (empty base URL that also lacks a default) is not
// possible through this entry point — defaults always produce a usable URL.
func NewOpenAIAnalyzer(cfg OpenAIConfig) *OpenAIAnalyzer {
	if cfg.BaseURL == "" {
		cfg.BaseURL = defaultOpenAIBaseURL
	}
	// Tolerate callers who paste a URL with a trailing slash — normalizing
	// here keeps downstream URL assembly trivial.
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.AuthHeader == "" {
		cfg.AuthHeader = "Authorization"
	}
	if cfg.Model == "" {
		cfg.Model = "gpt-4o-mini"
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	return &OpenAIAnalyzer{cfg: cfg, client: httpClient}
}

// WithRetry overrides the default retry policy. Mirrors ClaudeAnalyzer's API.
func (a *OpenAIAnalyzer) WithRetry(cfg RetryConfig) *OpenAIAnalyzer {
	a.retry = cfg
	return a
}

// ---------------------------------------------------------------------------
// Request / response shapes. Kept minimal — we only need what the prompt
// contract depends on, not the full OpenAI schema surface.
// ---------------------------------------------------------------------------

type openAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIResponseFormat struct {
	Type string `json:"type"`
}

type openAIRequest struct {
	Model          string                `json:"model"`
	Messages       []openAIMessage       `json:"messages"`
	MaxTokens      int                   `json:"max_tokens,omitempty"`
	Temperature    float64               `json:"temperature,omitempty"`
	ResponseFormat *openAIResponseFormat `json:"response_format,omitempty"`
}

type openAIChoice struct {
	Message openAIMessage `json:"message"`
}

type openAIResponse struct {
	Choices []openAIChoice `json:"choices"`
}

// Diagnose runs the prompt through the configured OpenAI-compatible endpoint
// and parses the JSON response into a Diagnosis. Retries are applied around
// the HTTP call; exhaustion surfaces as a ClaudeUnavailableError so callers
// fall back to the pattern-only diagnosis — the name is historical, the
// semantics are "provider unavailable".
func (a *OpenAIAnalyzer) Diagnose(ctx context.Context, state *model.ClusterState, patternContext string) (*model.Diagnosis, error) {
	prompt := buildDiagnosticPrompt(state, patternContext)

	req := openAIRequest{
		Model: a.cfg.Model,
		Messages: []openAIMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: prompt},
		},
		MaxTokens:      4096,
		Temperature:    0.0, // diagnostic work should be deterministic where possible
		ResponseFormat: &openAIResponseFormat{Type: "json_object"},
	}
	body, err := json.Marshal(req)
	if err != nil {
		// Encoding our own request shape cannot fail in practice — surfaced
		// here only for completeness.
		return nil, fmt.Errorf("encode openai request: %w", err)
	}

	var responseText string
	err = retry(ctx, a.retry, func() error {
		text, rerr := a.doRequest(ctx, body)
		if rerr != nil {
			return rerr
		}
		responseText = text
		return nil
	})
	if err != nil {
		return nil, &ClaudeUnavailableError{Err: err}
	}

	if responseText == "" {
		return nil, fmt.Errorf("empty response from openai-compatible endpoint")
	}

	var diagResp diagnosisResponse
	if err := json.Unmarshal([]byte(responseText), &diagResp); err != nil {
		slog.Warn("openai response was not valid JSON; returning raw text", "error", err)
		return &model.Diagnosis{ //nolint:nilerr // same fallback as claude.go
			RootCause: responseText,
			Severity:  model.SeverityMedium,
		}, nil
	}

	diagnosis := &model.Diagnosis{
		RootCause:     diagResp.RootCause,
		Severity:      parseSeverity(diagResp.Severity),
		EvidenceChain: diagResp.EvidenceChain,
		Prevention:    diagResp.Prevention,
	}
	for _, step := range diagResp.RemediationSteps {
		diagnosis.RemediationSteps = append(diagnosis.RemediationSteps, model.RemediationStep{
			Description: step.Description,
			Command:     step.Command,
		})
	}
	return diagnosis, nil
}

// doRequest performs a single POST to /chat/completions and returns the
// assistant message text. Non-2xx responses are turned into errors that
// the retry layer can classify.
func (a *OpenAIAnalyzer) doRequest(ctx context.Context, body []byte) (string, error) {
	url := a.cfg.BaseURL + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if a.cfg.APIKey != "" {
		httpReq.Header.Set(a.cfg.AuthHeader, a.cfg.AuthPrefix+a.cfg.APIKey)
	}

	resp, err := a.client.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Surface the status code in the error message so IsRetryable picks
		// up 408/429/5xx automatically.
		return "", fmt.Errorf("openai request failed: status %d: %s", resp.StatusCode, truncate(string(respBody), 512))
	}

	var parsed openAIResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("parse response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("openai response has no choices")
	}
	return parsed.Choices[0].Message.Content, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
