package analyzer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// openAIRecordingHandler captures the last request it received and responds
// with a canned JSON body. Used across tests to verify both request shape
// and response parsing without a real API.
type openAIRecordingHandler struct {
	lastAuth  string
	lastPath  string
	lastBody  []byte
	statusOut int
	bodyOut   string
}

func (h *openAIRecordingHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.lastPath = r.URL.Path
	// Preserve the first non-empty header from the common auth candidates.
	for _, name := range []string{"Authorization", "Api-Key", "X-Api-Key"} {
		if v := r.Header.Get(name); v != "" {
			h.lastAuth = name + ": " + v
			break
		}
	}
	h.lastBody, _ = io.ReadAll(r.Body)

	status := h.statusOut
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, h.bodyOut)
}

func newStubServer(h *openAIRecordingHandler) *httptest.Server {
	return httptest.NewServer(h)
}

func validDiagnosisJSON() string {
	return `{
		"choices": [{
			"message": {
				"role": "assistant",
				"content": "{\"root_cause\":\"Container OOMKilled\",\"severity\":\"critical\",\"evidence_chain\":[\"exit code 137\"],\"remediation_steps\":[{\"description\":\"raise memory limit\",\"command\":\"kubectl set resources ...\"}],\"prevention\":[\"set alerts\"]}"
			}
		}]
	}`
}

// ---------------------------------------------------------------------------
// Config / construction
// ---------------------------------------------------------------------------

func TestNewOpenAIAnalyzer_AppliesDefaults(t *testing.T) {
	a := NewOpenAIAnalyzer(OpenAIConfig{APIKey: "k"})
	if a.cfg.BaseURL != defaultOpenAIBaseURL {
		t.Errorf("default base URL = %q, want %q", a.cfg.BaseURL, defaultOpenAIBaseURL)
	}
	if a.cfg.AuthHeader != "Authorization" {
		t.Errorf("default auth header = %q", a.cfg.AuthHeader)
	}
	if a.cfg.Model == "" {
		t.Error("default model should be non-empty")
	}
	if a.client == nil {
		t.Error("default HTTP client should be set")
	}
}

func TestNewOpenAIAnalyzer_NormalizesTrailingSlash(t *testing.T) {
	a := NewOpenAIAnalyzer(OpenAIConfig{APIKey: "k", BaseURL: "https://example.test/v1/"})
	if strings.HasSuffix(a.cfg.BaseURL, "/") {
		t.Errorf("trailing slash should be trimmed, got %q", a.cfg.BaseURL)
	}
}

// ---------------------------------------------------------------------------
// End-to-end diagnose via httptest
// ---------------------------------------------------------------------------

func TestOpenAIAnalyzer_Diagnose_HappyPath(t *testing.T) {
	h := &openAIRecordingHandler{bodyOut: validDiagnosisJSON()}
	srv := newStubServer(h)
	defer srv.Close()

	a := NewOpenAIAnalyzer(OpenAIConfig{
		APIKey:     "sk-test-key",
		Model:      "gpt-4o-mini",
		BaseURL:    srv.URL,
		AuthPrefix: "Bearer ", // mirrors the CLI default from config
	})

	d, err := a.Diagnose(context.Background(), &model.ClusterState{TargetKind: "Pod", TargetName: "p", Namespace: "n"}, "")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if d.RootCause != "Container OOMKilled" {
		t.Errorf("root cause = %q", d.RootCause)
	}
	if d.Severity != model.SeverityCritical {
		t.Errorf("severity = %q", d.Severity)
	}
	if len(d.RemediationSteps) == 0 {
		t.Error("expected remediation steps")
	}
	// Endpoint correctness: must hit /chat/completions.
	if h.lastPath != "/chat/completions" {
		t.Errorf("path = %q, want /chat/completions", h.lastPath)
	}
	// Auth header should carry the default Bearer prefix.
	if !strings.HasPrefix(h.lastAuth, "Authorization: Bearer sk-test-key") {
		t.Errorf("auth header incorrect: %q", h.lastAuth)
	}
	// Request body should contain the model.
	var req openAIRequest
	if err := json.Unmarshal(h.lastBody, &req); err != nil {
		t.Fatalf("request body not valid JSON: %v", err)
	}
	if req.Model != "gpt-4o-mini" {
		t.Errorf("model in request = %q", req.Model)
	}
	if req.ResponseFormat == nil || req.ResponseFormat.Type != "json_object" {
		t.Error("expected response_format=json_object")
	}
	if len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[1].Role != "user" {
		t.Errorf("unexpected messages: %+v", req.Messages)
	}
}

func TestOpenAIAnalyzer_CustomAuthHeaderAndPrefix(t *testing.T) {
	// Enterprise gateway style: custom header name, empty prefix (raw token).
	h := &openAIRecordingHandler{bodyOut: validDiagnosisJSON()}
	srv := newStubServer(h)
	defer srv.Close()

	a := NewOpenAIAnalyzer(OpenAIConfig{
		APIKey:     "raw-token-abc",
		BaseURL:    srv.URL,
		AuthHeader: "Api-Key",
		AuthPrefix: "",
	})
	if _, err := a.Diagnose(context.Background(), &model.ClusterState{}, ""); err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if h.lastAuth != "Api-Key: raw-token-abc" {
		t.Errorf("custom auth header not applied: %q", h.lastAuth)
	}
}

func TestOpenAIAnalyzer_NoAPIKey_SendsNoAuthHeader(t *testing.T) {
	// Local Ollama / LM Studio style: no credentials at all.
	h := &openAIRecordingHandler{bodyOut: validDiagnosisJSON()}
	srv := newStubServer(h)
	defer srv.Close()

	a := NewOpenAIAnalyzer(OpenAIConfig{BaseURL: srv.URL})
	if _, err := a.Diagnose(context.Background(), &model.ClusterState{}, ""); err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if h.lastAuth != "" {
		t.Errorf("expected no auth header when API key is empty, got %q", h.lastAuth)
	}
}

func TestOpenAIAnalyzer_Non2xxSurfacesAsUnavailable(t *testing.T) {
	h := &openAIRecordingHandler{statusOut: 503, bodyOut: `{"error":"service unavailable"}`}
	srv := newStubServer(h)
	defer srv.Close()

	a := NewOpenAIAnalyzer(OpenAIConfig{APIKey: "k", BaseURL: srv.URL}).
		WithRetry(RetryConfig{MaxAttempts: 2, InitialDelay: time.Millisecond, MaxDelay: time.Millisecond})

	_, err := a.Diagnose(context.Background(), &model.ClusterState{}, "")
	if err == nil {
		t.Fatal("expected error from 503 after retries")
	}
	if !IsClaudeUnavailable(err) {
		t.Errorf("expected ClaudeUnavailableError wrapping, got %T: %v", err, err)
	}
}

func TestOpenAIAnalyzer_NonRetryableStatusNotRetried(t *testing.T) {
	h := &openAIRecordingHandler{statusOut: 401, bodyOut: `{"error":"unauthorized"}`}
	srv := newStubServer(h)
	defer srv.Close()

	calls := 0
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return http.DefaultTransport.RoundTrip(r)
	})}
	a := NewOpenAIAnalyzer(OpenAIConfig{APIKey: "k", BaseURL: srv.URL, HTTPClient: client}).
		WithRetry(RetryConfig{MaxAttempts: 5, InitialDelay: time.Millisecond})

	if _, err := a.Diagnose(context.Background(), &model.ClusterState{}, ""); err == nil {
		t.Fatal("expected error from 401")
	}
	if calls != 1 {
		t.Errorf("401 should not retry; calls = %d", calls)
	}
}

func TestOpenAIAnalyzer_EmptyChoicesIsError(t *testing.T) {
	h := &openAIRecordingHandler{bodyOut: `{"choices": []}`}
	srv := newStubServer(h)
	defer srv.Close()

	a := NewOpenAIAnalyzer(OpenAIConfig{APIKey: "k", BaseURL: srv.URL}).
		WithRetry(RetryConfig{MaxAttempts: 1, InitialDelay: time.Millisecond})
	if _, err := a.Diagnose(context.Background(), &model.ClusterState{}, ""); err == nil {
		t.Error("expected error for empty choices")
	}
}

func TestOpenAIAnalyzer_NonJSONAssistantContentFallsBackToRawText(t *testing.T) {
	// If the model disregards the response_format and returns prose, we
	// surface it as a medium-severity diagnosis rather than erroring out.
	h := &openAIRecordingHandler{bodyOut: `{"choices":[{"message":{"role":"assistant","content":"The pod appears to be OOMKilled but I'm not 100% sure."}}]}`}
	srv := newStubServer(h)
	defer srv.Close()

	a := NewOpenAIAnalyzer(OpenAIConfig{APIKey: "k", BaseURL: srv.URL})
	d, err := a.Diagnose(context.Background(), &model.ClusterState{}, "")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if d.Severity != model.SeverityMedium {
		t.Errorf("fallback severity = %q, want medium", d.Severity)
	}
	if !strings.Contains(d.RootCause, "OOMKilled") {
		t.Errorf("fallback root cause missing the response text: %q", d.RootCause)
	}
}

// ---------------------------------------------------------------------------
// Factory
// ---------------------------------------------------------------------------

func TestNewFromSelection(t *testing.T) {
	cases := []struct {
		name     string
		sel      ProviderSelection
		wantErr  bool
		wantKind string
	}{
		{
			name:     "default claude",
			sel:      ProviderSelection{Name: "", APIKey: "k"},
			wantKind: "*analyzer.ClaudeAnalyzer",
		},
		{
			name:     "claude with alias anthropic",
			sel:      ProviderSelection{Name: "Anthropic", APIKey: "k"},
			wantKind: "*analyzer.ClaudeAnalyzer",
		},
		{
			name:    "claude no key errors",
			sel:     ProviderSelection{Name: "claude"},
			wantErr: true,
		},
		{
			name:     "openai with key",
			sel:      ProviderSelection{Name: "openai", APIKey: "sk-..."},
			wantKind: "*analyzer.OpenAIAnalyzer",
		},
		{
			name:    "openai no key errors",
			sel:     ProviderSelection{Name: "openai"},
			wantErr: true,
		},
		{
			name:     "openai-compatible with base URL",
			sel:      ProviderSelection{Name: "openai-compatible", BaseURL: "http://local:8000/v1"},
			wantKind: "*analyzer.OpenAIAnalyzer",
		},
		{
			name:    "openai-compatible without base URL errors",
			sel:     ProviderSelection{Name: "openai-compatible", APIKey: "k"},
			wantErr: true,
		},
		{
			name:    "unknown provider errors",
			sel:     ProviderSelection{Name: "bedrock", APIKey: "k"},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := NewFromSelection(tc.sel)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %+v, got provider %T", tc.sel, p)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := typeName(p); got != tc.wantKind {
				t.Errorf("wrong concrete type: got %s, want %s", got, tc.wantKind)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func typeName(v any) string {
	switch v.(type) {
	case *ClaudeAnalyzer:
		return "*analyzer.ClaudeAnalyzer"
	case *OpenAIAnalyzer:
		return "*analyzer.OpenAIAnalyzer"
	default:
		return "unknown"
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("hi", 10); got != "hi" {
		t.Errorf("short input modified: %q", got)
	}
	long := strings.Repeat("x", 20)
	got := truncate(long, 5)
	if got != "xxxxx…" {
		t.Errorf("truncate(20 x, 5) = %q", got)
	}
}
