package analyzer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

type ClaudeAnalyzer struct {
	client *anthropic.Client
	model  string
	retry  RetryConfig
}

func NewClaudeAnalyzer(apiKey, model string) *ClaudeAnalyzer {
	client := anthropic.NewClient(
		option.WithAPIKey(apiKey),
	)
	if model == "" {
		model = "claude-sonnet-4-20250514"
	}
	return &ClaudeAnalyzer{
		client: &client,
		model:  model,
	}
}

// WithRetry overrides the default retry policy. Useful for tests.
func (a *ClaudeAnalyzer) WithRetry(cfg RetryConfig) *ClaudeAnalyzer {
	a.retry = cfg
	return a
}

type diagnosisResponse struct {
	RootCause        string              `json:"root_cause"`
	Severity         string              `json:"severity"`
	EvidenceChain    []string            `json:"evidence_chain"`
	RemediationSteps []remediationStepJS `json:"remediation_steps"`
	Prevention       []string            `json:"prevention"`
}

type remediationStepJS struct {
	Description string `json:"description"`
	Command     string `json:"command"`
}

func (a *ClaudeAnalyzer) Diagnose(ctx context.Context, state *model.ClusterState, patternContext string) (*model.Diagnosis, error) {
	prompt := buildDiagnosticPrompt(state, patternContext)

	var resp *anthropic.Message
	err := retry(ctx, a.retry, func() error {
		r, rerr := a.client.Messages.New(ctx, anthropic.MessageNewParams{
			Model:     a.model,
			MaxTokens: 4096,
			System: []anthropic.TextBlockParam{
				{Text: systemPrompt},
			},
			Messages: []anthropic.MessageParam{
				anthropic.NewUserMessage(
					anthropic.NewTextBlock(prompt),
				),
			},
		})
		if rerr != nil {
			return rerr
		}
		resp = r
		return nil
	})
	if err != nil {
		return nil, &ClaudeUnavailableError{Err: err}
	}

	if len(resp.Content) == 0 {
		return nil, fmt.Errorf("empty response from Claude")
	}

	var responseText string
	for i := range resp.Content {
		if resp.Content[i].Type == "text" {
			responseText = resp.Content[i].Text
			break
		}
	}

	if responseText == "" {
		return nil, fmt.Errorf("no text content in Claude response")
	}

	var diagResp diagnosisResponse
	if err := json.Unmarshal([]byte(responseText), &diagResp); err != nil {
		slog.Warn("claude response was not valid JSON; returning raw text", "error", err)
		return &model.Diagnosis{ //nolint:nilerr // fallback: return raw text when Claude doesn't produce valid JSON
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

// ClaudeUnavailableError wraps an underlying API error after all retry
// attempts have been exhausted. Callers can detect this with errors.As and
// fall back to a pattern-only diagnosis.
type ClaudeUnavailableError struct {
	Err error
}

func (e *ClaudeUnavailableError) Error() string {
	return fmt.Sprintf("claude API unavailable after retries: %v", e.Err)
}

func (e *ClaudeUnavailableError) Unwrap() error { return e.Err }

// IsClaudeUnavailable reports whether err is (or wraps) a ClaudeUnavailableError.
func IsClaudeUnavailable(err error) bool {
	var unavail *ClaudeUnavailableError
	return errors.As(err, &unavail)
}

func parseSeverity(s string) model.Severity {
	switch s {
	case "critical":
		return model.SeverityCritical
	case "high":
		return model.SeverityHigh
	case "medium":
		return model.SeverityMedium
	case "low":
		return model.SeverityLow
	default:
		return model.SeverityMedium
	}
}
