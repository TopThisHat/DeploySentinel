package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestVersionCommand(t *testing.T) {
	Version = "1.2.3"
	Commit = "abc1234"
	Date = "2025-01-01T00:00:00Z"

	cmd := NewRootCommand()
	buf := new(bytes.Buffer)
	cmd.SetOut(buf)
	cmd.SetArgs([]string{"version"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("version command failed: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "1.2.3") {
		t.Errorf("output missing version, got: %s", output)
	}
	if !strings.Contains(output, "abc1234") {
		t.Errorf("output missing commit, got: %s", output)
	}
}
