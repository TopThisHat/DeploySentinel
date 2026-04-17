package cli

import "github.com/deploysentinel/deploysentinel/internal/model"

// Exit code contract (see DEP-10 acceptance criteria):
//
//	0 — no problem worth flagging (healthy, low severity, or not applicable)
//	1 — diagnosis found a user-actionable problem (critical or high)
//	2 — execution failure (collection error, API error, invalid args)
//
// Medium severity maps to 0 deliberately — the tool should not break CI on
// probable-but-unconfirmed warnings. Callers can still post-process the JSON
// output if they want a stricter policy.
const (
	ExitOK      = 0
	ExitProblem = 1
	ExitExecErr = 2
)

// ExitCodeForSeverity translates a diagnosis severity to the contractual
// exit code. Unknown/empty severity is treated as OK.
func ExitCodeForSeverity(s model.Severity) int {
	switch s {
	case model.SeverityCritical, model.SeverityHigh:
		return ExitProblem
	default:
		return ExitOK
	}
}
