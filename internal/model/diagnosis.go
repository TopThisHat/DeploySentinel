package model

type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	SeverityMedium   Severity = "medium"
	SeverityLow      Severity = "low"
)

type Diagnosis struct {
	RootCause        string
	Severity         Severity
	EvidenceChain    []string
	RemediationSteps []RemediationStep
	Prevention       []string
	PatternMatches   []string
}

type RemediationStep struct {
	Description string
	Command     string // kubectl command if applicable
}
