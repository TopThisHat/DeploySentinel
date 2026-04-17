package cli

import (
	"testing"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func TestExitCodeForSeverity(t *testing.T) {
	cases := []struct {
		in   model.Severity
		want int
	}{
		{model.SeverityCritical, ExitProblem},
		{model.SeverityHigh, ExitProblem},
		{model.SeverityMedium, ExitOK},
		{model.SeverityLow, ExitOK},
		{model.Severity(""), ExitOK},
		{model.Severity("unknown"), ExitOK},
	}
	for _, tc := range cases {
		t.Run(string(tc.in), func(t *testing.T) {
			if got := ExitCodeForSeverity(tc.in); got != tc.want {
				t.Errorf("ExitCodeForSeverity(%q) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

func TestExitError_Unwrap(t *testing.T) {
	inner := &exitError{code: ExitExecErr}
	if inner.ExitCode() != ExitExecErr {
		t.Errorf("ExitCode() = %d, want %d", inner.ExitCode(), ExitExecErr)
	}
	if inner.Error() != "" {
		t.Errorf("Error() with nil err should be empty, got %q", inner.Error())
	}
}
