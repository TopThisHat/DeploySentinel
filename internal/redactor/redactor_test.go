package redactor

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func TestRedactor_DefaultPatterns(t *testing.T) {
	r, err := New(true, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	cases := []struct {
		name  string
		input string
		// substrings that MUST be gone after redaction
		mustRemove []string
	}{
		{
			name:       "password kv",
			input:      "connecting with password=hunter2-super-secret",
			mustRemove: []string{"hunter2-super-secret"},
		},
		{
			name:       "postgres dsn",
			input:      "DATABASE_URL=postgres://user:pass@db.internal:5432/app",
			mustRemove: []string{"user:pass", "db.internal"},
		},
		{
			name:       "bearer token",
			input:      "Authorization: Bearer sk-abcDEF123456789",
			mustRemove: []string{"sk-abcDEF123456789"},
		},
		{
			name:       "aws access key",
			input:      "AWS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE rotating",
			mustRemove: []string{"AKIAIOSFODNN7EXAMPLE"},
		},
		{
			name:       "github token",
			input:      "token=ghp_abcdefghijklmnopqrstuvwxyz0123",
			mustRemove: []string{"ghp_abcdefghijklmnopqrstuvwxyz0123"},
		},
		{
			name:       "slack token",
			input:      "hook xoxb-12345-67890-abcdefgXYZ",
			mustRemove: []string{"xoxb-12345-67890-abcdefgXYZ"},
		},
		{
			name:       "jwt",
			input:      "id=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NSJ9.c2lnbmVkQmxvYg",
			mustRemove: []string{"eyJhbGciOiJIUzI1NiJ9"},
		},
		{
			name:       "long base64",
			input:      "dump=QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVowMTIzNDU2Nzg5Kyt=",
			mustRemove: []string{"QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVowMTIzNDU2Nzg5Kyt="},
		},
		{
			name:       "email",
			input:      "alert for oncall@example.com",
			mustRemove: []string{"oncall@example.com"},
		},
		{
			name:       "ipv4",
			input:      "connection refused to 10.0.1.23",
			mustRemove: []string{"10.0.1.23"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := r.Redact(tc.input)
			for _, s := range tc.mustRemove {
				if strings.Contains(got, s) {
					t.Errorf("expected %q to be redacted but still present in: %s", s, got)
				}
			}
			if !strings.Contains(got, replacement) {
				t.Errorf("expected replacement token %q in output: %s", replacement, got)
			}
		})
	}
}

func TestRedactor_NegativeCases(t *testing.T) {
	r, err := New(true, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Benign strings we should NOT redact.
	benign := []string{
		"",
		"pod my-app-7d6f5b7b8-x2k4p started successfully",
		"readiness probe failed with 503",
		"applied 3 replicas",
	}
	for _, s := range benign {
		got := r.Redact(s)
		if got != s {
			t.Errorf("benign input unexpectedly redacted.\ninput:  %q\nresult: %q", s, got)
		}
	}
}

func TestRedactor_Disabled(t *testing.T) {
	r, err := New(false, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	in := "password=hunter2"
	if got := r.Redact(in); got != in {
		t.Errorf("disabled Redactor modified input: got %q, want %q", got, in)
	}

	if NewDisabled().Redact(in) != in {
		t.Error("NewDisabled() must be a no-op")
	}
}

func TestRedactor_InvalidPatternRejected(t *testing.T) {
	if _, err := New(true, []string{"[invalid("}); err == nil {
		t.Error("expected error for invalid regex")
	}
}

func TestRedactor_CustomPatterns(t *testing.T) {
	r, err := New(true, []string{`(?i)customer-\d+`})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	in := "error for CUSTOMER-42 and customer-999"
	got := r.Redact(in)
	if strings.Contains(got, "CUSTOMER-42") || strings.Contains(got, "customer-999") {
		t.Errorf("custom pattern did not redact: %q", got)
	}
}

func TestRedactState_LogsEventsEnv(t *testing.T) {
	r, err := New(true, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	state := &model.ClusterState{
		Pods: []model.PodInfo{
			{
				Pod: &corev1.Pod{
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{
							Name: "app",
							Env: []corev1.EnvVar{
								{Name: "DB_PASSWORD", Value: "hunter2"},
								{Name: "LOG_LEVEL", Value: "debug"},
								{Name: "DATABASE_URL", Value: "postgres://u:p@h/db"},
							},
						}},
					},
				},
				Logs: map[string]string{
					"app": "connecting with password=abc123 to 10.0.0.5",
				},
			},
		},
		Events: []model.EventInfo{
			{Message: "Failed to pull image using token=ghp_secretvalueabcdefghij0123"},
		},
	}

	r.RedactState(state)

	log := state.Pods[0].Logs["app"]
	if strings.Contains(log, "abc123") || strings.Contains(log, "10.0.0.5") {
		t.Errorf("log not redacted: %q", log)
	}

	env := state.Pods[0].Pod.Spec.Containers[0].Env
	if env[0].Value != replacement {
		t.Errorf("DB_PASSWORD value should be wholesale redacted, got %q", env[0].Value)
	}
	if env[1].Value != "debug" {
		t.Errorf("LOG_LEVEL should be untouched, got %q", env[1].Value)
	}
	if strings.Contains(env[2].Value, "u:p@h") {
		t.Errorf("DATABASE_URL dsn not redacted: %q", env[2].Value)
	}

	if strings.Contains(state.Events[0].Message, "ghp_secretvalue") {
		t.Errorf("event message not redacted: %q", state.Events[0].Message)
	}
}

func TestRedactState_NilSafe(t *testing.T) {
	r, _ := New(true, nil)
	r.RedactState(nil) // must not panic

	disabled := NewDisabled()
	disabled.RedactState(&model.ClusterState{}) // must not panic
}
