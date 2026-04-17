package renderer

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

var (
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("15")).
			Background(lipgloss.Color("62")).
			Padding(0, 1)

	sectionStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("12")).
			MarginTop(1)

	severityCritical = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("15")).
				Background(lipgloss.Color("196"))

	severityHigh = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("208"))

	severityMedium = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("226"))

	severityLow = lipgloss.NewStyle().
			Foreground(lipgloss.Color("82"))

	evidenceStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("250")).
			PaddingLeft(2)

	commandStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("114")).
			PaddingLeft(4)

	successStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("82"))

	dimStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("245"))
)

func severityStyle(s model.Severity) lipgloss.Style {
	switch s {
	case model.SeverityCritical:
		return severityCritical
	case model.SeverityHigh:
		return severityHigh
	case model.SeverityMedium:
		return severityMedium
	case model.SeverityLow:
		return severityLow
	default:
		return severityMedium
	}
}

func severityIcon(s model.Severity) string {
	switch s {
	case model.SeverityCritical:
		return "!!!"
	case model.SeverityHigh:
		return "!!"
	case model.SeverityMedium:
		return "!"
	case model.SeverityLow:
		return "~"
	default:
		return "?"
	}
}

// Exported for use outside renderer
var (
	SuccessStyle = successStyle
	DimStyle     = dimStyle
)
