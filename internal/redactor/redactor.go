// Package redactor scrubs sensitive strings out of text that is about to leave
// the user's machine — container logs, event messages, and env var values in
// particular. The MVP policy (per CEO directive) is aggressive redaction:
// prefer dropping a diagnostic signal over leaking a secret.
package redactor

import (
	"fmt"
	"regexp"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

const replacement = "[REDACTED]"

// DefaultPatterns is the baseline regex set applied when the user has not
// overridden redaction.patterns in config. They intentionally over-match.
var DefaultPatterns = []string{
	// key=value / key: value where the value looks sensitive
	`(?i)(password|passwd|secret|token|api[_-]?key|auth|access[_-]?key|private[_-]?key)\s*[=:]\s*\S+`,
	// connection strings with credentials
	`(?i)(mongodb|postgres(?:ql)?|mysql|redis|amqp|rediss|kafka)://\S+`,
	// bearer / basic auth headers
	`(?i)bearer\s+[A-Za-z0-9\-_.=]+`,
	`(?i)basic\s+[A-Za-z0-9+/=]+`,
	// AWS access key IDs
	`\bAKIA[0-9A-Z]{16}\b`,
	// GitHub / Slack / generic long token formats
	`\bghp_[A-Za-z0-9]{20,}\b`,
	`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`,
	// JWT-looking strings (3 base64url segments separated by dots)
	`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b`,
	// long base64 blobs (likely credentials / keys)
	`\b[A-Za-z0-9+/]{40,}={0,2}\b`,
	// private key PEM bodies
	`-----BEGIN [A-Z ]+PRIVATE KEY-----[\s\S]+?-----END [A-Z ]+PRIVATE KEY-----`,
	// email addresses
	`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`,
	// IPv4 addresses (skip 0.0.0.0 and 127.0.0.1 would be nice but we default aggressive)
	`\b(?:\d{1,3}\.){3}\d{1,3}\b`,
	// IPv6 addresses (simplified)
	`\b(?:[0-9a-fA-F]{1,4}:){2,7}[0-9a-fA-F]{1,4}\b`,
	// quoted secrets inside JSON / YAML values
	`(?i)"(password|token|secret|api[_-]?key|auth)"\s*:\s*"[^"]+"`,
}

// Redactor applies a set of compiled regexes to text, replacing matches with
// a fixed sentinel. Safe for concurrent reads once constructed.
type Redactor struct {
	enabled  bool
	patterns []*regexp.Regexp
}

// New compiles the supplied patterns. Empty patterns list means "use the
// defaults". If enabled is false the returned Redactor is a no-op but the
// patterns still compile (so callers catch config errors early).
func New(enabled bool, patterns []string) (*Redactor, error) {
	if len(patterns) == 0 {
		patterns = DefaultPatterns
	}
	compiled := make([]*regexp.Regexp, 0, len(patterns))
	for _, p := range patterns {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("compile redaction pattern %q: %w", p, err)
		}
		compiled = append(compiled, re)
	}
	return &Redactor{enabled: enabled, patterns: compiled}, nil
}

// NewDisabled returns a Redactor that never rewrites input. Useful when the
// caller wants to thread a value unconditionally.
func NewDisabled() *Redactor {
	return &Redactor{enabled: false}
}

// Enabled reports whether this Redactor will actually rewrite input.
func (r *Redactor) Enabled() bool {
	return r != nil && r.enabled
}

// Redact returns s with every match of every pattern replaced by [REDACTED].
// If the Redactor is disabled or nil, s is returned unchanged.
func (r *Redactor) Redact(s string) string {
	if !r.Enabled() || s == "" {
		return s
	}
	out := s
	for _, re := range r.patterns {
		out = re.ReplaceAllString(out, replacement)
	}
	return out
}

// RedactState applies redaction in place to everything in state that could
// carry user secrets: container logs, event messages, and env var values
// inlined on pod specs. The pod specs themselves are modified (we rewrite
// the Env slice rather than mutating the original *corev1.EnvVar values) so
// the downstream prompt builder sees already-scrubbed content.
func (r *Redactor) RedactState(state *model.ClusterState) {
	if !r.Enabled() || state == nil {
		return
	}

	for i := range state.Pods {
		p := &state.Pods[i]
		for name, log := range p.Logs {
			p.Logs[name] = r.Redact(log)
		}
		if p.Pod != nil {
			redactContainers(r, p.Pod.Spec.InitContainers)
			redactContainers(r, p.Pod.Spec.Containers)
		}
	}

	for i := range state.Events {
		state.Events[i].Message = r.Redact(state.Events[i].Message)
	}
}

func redactContainers(r *Redactor, containers []corev1.Container) {
	for i := range containers {
		c := &containers[i]
		for j := range c.Env {
			if c.Env[j].Value == "" {
				continue
			}
			// If the name looks like a secret (PASSWORD, TOKEN, etc.), wholesale
			// redact the value — env var values are low-signal for diagnosis
			// and high-signal for secret leakage.
			if looksLikeSecretName(c.Env[j].Name) {
				c.Env[j].Value = replacement
				continue
			}
			c.Env[j].Value = r.Redact(c.Env[j].Value)
		}
	}
}

func looksLikeSecretName(name string) bool {
	up := strings.ToUpper(name)
	for _, needle := range []string{"PASSWORD", "PASSWD", "SECRET", "TOKEN", "KEY", "AUTH", "CREDENTIAL", "PRIVATE"} {
		if strings.Contains(up, needle) {
			return true
		}
	}
	return false
}
