package analyzer

import (
	"encoding/json"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

const systemPrompt = `You are a Kubernetes diagnostic expert. Your job is to analyze cluster state and provide accurate, actionable root cause analysis for deployment failures.

You will receive cluster state data including pod specs, container statuses, events, and logs. Analyze all evidence to determine the root cause of the issue.

Respond with a JSON object in this exact structure:
{
  "root_cause": "Single sentence describing the root cause",
  "severity": "critical|high|medium|low",
  "evidence_chain": ["Evidence point 1", "Evidence point 2", ...],
  "remediation_steps": [
    {"description": "What to do", "command": "kubectl command if applicable"},
    ...
  ],
  "prevention": ["How to prevent this in the future", ...]
}

Rules:
- Be specific and reference actual resource names, error messages, and values from the data
- Order evidence chronologically when possible
- Provide kubectl commands in remediation steps when applicable
- Severity: critical = service down, high = degraded, medium = warning, low = informational
- Keep root_cause to a single clear sentence
- Do NOT include any text outside the JSON object`

// BuildPromptForDryRun exposes the prompt builder so the CLI can print the
// exact payload that would be sent to Claude. It intentionally has the same
// behavior as the internal builder — this is the authoritative source.
func BuildPromptForDryRun(state *model.ClusterState, patternContext string) string {
	return buildDiagnosticPrompt(state, patternContext)
}

func buildDiagnosticPrompt(state *model.ClusterState, patternContext string) string {
	var sb strings.Builder

	sb.WriteString("## Target Resource\n")
	fmt.Fprintf(&sb, "Kind: %s\nName: %s\nNamespace: %s\n\n", state.TargetKind, state.TargetName, state.Namespace)

	if state.Deployment != nil {
		fmt.Fprintf(&sb, "Replicas: desired=%d", *state.Deployment.Spec.Replicas)
		fmt.Fprintf(&sb, " ready=%d", state.Deployment.Status.ReadyReplicas)
		fmt.Fprintf(&sb, " available=%d", state.Deployment.Status.AvailableReplicas)
		fmt.Fprintf(&sb, " unavailable=%d\n", state.Deployment.Status.UnavailableReplicas)

		for _, cond := range state.Deployment.Status.Conditions {
			fmt.Fprintf(&sb, "Condition: %s=%s reason=%s message=%s\n",
				cond.Type, cond.Status, cond.Reason, cond.Message)
		}
		sb.WriteString("\n")
	}

	sb.WriteString("## Pod Statuses\n")
	for _, pod := range state.Pods {
		if pod.Pod == nil {
			continue
		}
		p := pod.Pod
		fmt.Fprintf(&sb, "### Pod: %s (phase: %s)\n", p.Name, p.Status.Phase)

		for _, cond := range p.Status.Conditions {
			fmt.Fprintf(&sb, "  Condition: %s=%s reason=%s\n", cond.Type, cond.Status, cond.Reason)
		}

		allStatuses := make([]corev1.ContainerStatus, 0, len(p.Status.InitContainerStatuses)+len(p.Status.ContainerStatuses))
		allStatuses = append(allStatuses, p.Status.InitContainerStatuses...)
		allStatuses = append(allStatuses, p.Status.ContainerStatuses...)
		for i := range allStatuses {
			cs := &allStatuses[i]
			fmt.Fprintf(&sb, "  Container: %s (restarts: %d)\n", cs.Name, cs.RestartCount)
			if cs.State.Waiting != nil {
				fmt.Fprintf(&sb, "    State: Waiting (reason: %s, message: %s)\n", cs.State.Waiting.Reason, cs.State.Waiting.Message)
			}
			if cs.State.Running != nil {
				fmt.Fprintf(&sb, "    State: Running (since: %s)\n", cs.State.Running.StartedAt.Time)
			}
			if cs.State.Terminated != nil {
				fmt.Fprintf(&sb, "    State: Terminated (reason: %s, exitCode: %d, message: %s)\n",
					cs.State.Terminated.Reason, cs.State.Terminated.ExitCode, cs.State.Terminated.Message)
			}
			if cs.LastTerminationState.Terminated != nil {
				lt := cs.LastTerminationState.Terminated
				fmt.Fprintf(&sb, "    Last Termination: reason=%s exitCode=%d\n", lt.Reason, lt.ExitCode)
			}
		}

		for i := range p.Spec.Containers {
			c := &p.Spec.Containers[i]
			fmt.Fprintf(&sb, "  Spec: %s image=%s\n", c.Name, c.Image)
			if c.Resources.Limits != nil {
				limitJSON, _ := json.Marshal(c.Resources.Limits)
				fmt.Fprintf(&sb, "    Limits: %s\n", string(limitJSON))
			}
			if c.Resources.Requests != nil {
				reqJSON, _ := json.Marshal(c.Resources.Requests)
				fmt.Fprintf(&sb, "    Requests: %s\n", string(reqJSON))
			}
		}
		sb.WriteString("\n")
	}

	sb.WriteString("## Recent Events\n")
	for _, event := range state.Events {
		fmt.Fprintf(&sb, "[%s] %s %s: %s (count: %d, last: %s)\n",
			event.Type, event.Object, event.Reason, event.Message, event.Count, event.LastSeen.Format("15:04:05"))
	}
	sb.WriteString("\n")

	sb.WriteString("## Container Logs\n")
	for _, pod := range state.Pods {
		for container, log := range pod.Logs {
			fmt.Fprintf(&sb, "### %s/%s\n```\n%s\n```\n\n", pod.Pod.Name, container, truncateLog(log, 3000))
		}
	}

	if len(state.Services) > 0 {
		sb.WriteString("## Related Services\n")
		for _, svc := range state.Services {
			fmt.Fprintf(&sb, "- %s (type: %s, ports: %s)\n", svc.Name, svc.Type, strings.Join(svc.Ports, ", "))
		}
		sb.WriteString("\n")
	}

	if patternContext != "" {
		sb.WriteString("## Known Pattern Matches\n")
		sb.WriteString(patternContext)
		sb.WriteString("\n")
	}

	return sb.String()
}

func truncateLog(log string, maxLen int) string {
	if len(log) <= maxLen {
		return log
	}
	return "...[truncated]...\n" + log[len(log)-maxLen:]
}
