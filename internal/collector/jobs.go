package collector

import (
	"context"
	"fmt"

	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// collectJobs lists all Jobs in namespace.
func (c *Collector) collectJobs(ctx context.Context, namespace string) ([]*batchv1.Job, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	list, err := c.client.BatchV1().Jobs(namespace).List(callCtx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	out := make([]*batchv1.Job, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, &list.Items[i])
	}
	return out, nil
}

// collectCronJobs lists all CronJobs in namespace.
func (c *Collector) collectCronJobs(ctx context.Context, namespace string) ([]*batchv1.CronJob, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	list, err := c.client.BatchV1().CronJobs(namespace).List(callCtx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list cronjobs: %w", err)
	}
	out := make([]*batchv1.CronJob, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, &list.Items[i])
	}
	return out, nil
}

func jobFindings(state *model.ClusterState) []model.ResourceFinding {
	if len(state.Jobs) == 0 {
		return nil
	}
	var out []model.ResourceFinding
	for _, j := range state.Jobs {
		if j == nil {
			continue
		}
		if finding, ok := diagnoseJob(j); ok {
			out = append(out, finding)
		}
	}
	return out
}

func diagnoseJob(j *batchv1.Job) (model.ResourceFinding, bool) {
	ref := model.ResourceRef{Kind: "Job", Namespace: j.Namespace, Name: j.Name}

	// Explicit failure condition beats heuristic counting.
	for _, cond := range j.Status.Conditions {
		if cond.Type == batchv1.JobFailed && cond.Status == "True" {
			reason := "job_failed"
			summary := cond.Message
			if summary == "" {
				summary = fmt.Sprintf("Failed (reason: %s)", cond.Reason)
			}
			switch cond.Reason {
			case "BackoffLimitExceeded":
				reason = "job_backoff_limit_exceeded"
			case "DeadlineExceeded":
				reason = "job_deadline_exceeded"
			}
			return model.ResourceFinding{
				Ref:      ref,
				Severity: model.SeverityErrorStr,
				Reason:   reason,
				Summary:  summary,
			}, true
		}
	}

	// Non-terminal but clearly sick: enough retries that we're close to the
	// backoff ceiling. Default backoffLimit in K8s is 6.
	backoffLimit := int32(6)
	if j.Spec.BackoffLimit != nil {
		backoffLimit = *j.Spec.BackoffLimit
	}
	if backoffLimit > 0 && j.Status.Failed >= backoffLimit {
		return model.ResourceFinding{
			Ref:      ref,
			Severity: model.SeverityErrorStr,
			Reason:   "job_backoff_limit_exceeded",
			Summary:  fmt.Sprintf("%d failures against backoffLimit=%d", j.Status.Failed, backoffLimit),
		}, true
	}

	// Still running but trending badly — surface as warning so operators see
	// it before the hard failure.
	if j.Status.Failed > 0 && j.Status.Succeeded == 0 && j.Status.Active > 0 {
		return model.ResourceFinding{
			Ref:      ref,
			Severity: model.SeverityWarningStr,
			Reason:   "job_retrying",
			Summary:  fmt.Sprintf("%d failed pods, %d active", j.Status.Failed, j.Status.Active),
		}, true
	}

	return model.ResourceFinding{}, false
}

func cronJobFindings(state *model.ClusterState) []model.ResourceFinding {
	if len(state.CronJobs) == 0 {
		return nil
	}
	var out []model.ResourceFinding
	for _, cj := range state.CronJobs {
		if cj == nil {
			continue
		}
		if finding, ok := diagnoseCronJob(cj); ok {
			out = append(out, finding)
		}
	}
	return out
}

func diagnoseCronJob(cj *batchv1.CronJob) (model.ResourceFinding, bool) {
	ref := model.ResourceRef{Kind: "CronJob", Namespace: cj.Namespace, Name: cj.Name}

	if cj.Spec.Suspend != nil && *cj.Spec.Suspend {
		return model.ResourceFinding{
			Ref:      ref,
			Severity: model.SeverityWarningStr,
			Reason:   "cronjob_suspended",
			Summary:  "schedule is suspended",
		}, true
	}

	if cj.Status.LastScheduleTime == nil && cj.Status.LastSuccessfulTime == nil {
		// Freshly-created cron with no runs yet is not a finding — avoid
		// false positives by requiring at least one attempted run.
		return model.ResourceFinding{}, false
	}

	if cj.Status.LastSuccessfulTime == nil && cj.Status.LastScheduleTime != nil {
		return model.ResourceFinding{
			Ref:      ref,
			Severity: model.SeverityErrorStr,
			Reason:   "cronjob_never_succeeded",
			Summary:  "has scheduled runs but no successful completion",
		}, true
	}
	return model.ResourceFinding{}, false
}
