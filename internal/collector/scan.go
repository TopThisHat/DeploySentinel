package collector

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/flowcontrol"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// Defaults for scan throttling. 1 req/sec is intentionally conservative —
// scan runs from laptops against shared clusters, and a small cluster's
// apiserver should never be nudged into a noisy-neighbor problem by our
// tool. Operators who know what they're doing can raise it.
const (
	DefaultScanQPS         = 1.0
	DefaultScanBurst       = 2
	DefaultScanConcurrency = 4
)

// ScanOptions configures CollectScan and CollectScanAllNamespaces.
type ScanOptions struct {
	QPS         float32
	Burst       int
	Concurrency int
}

// WithDefaults fills in zero-valued fields with the package defaults.
// Returned by value so callers can chain it inline.
func (o ScanOptions) WithDefaults() ScanOptions {
	if o.QPS <= 0 {
		o.QPS = DefaultScanQPS
	}
	if o.Burst <= 0 {
		o.Burst = DefaultScanBurst
	}
	if o.Concurrency <= 0 {
		o.Concurrency = DefaultScanConcurrency
	}
	return o
}

// CollectScan gathers all supported resource kinds in a single namespace
// and produces findings for the unhealthy ones. Failures to list a single
// kind do not abort the scan — they are recorded as CollectionErrors and
// the scan continues with the remaining kinds.
func (c *Collector) CollectScan(ctx context.Context, namespace string, opts ScanOptions) (*model.ScanState, error) {
	opts = opts.WithDefaults()
	scan := &model.ScanState{
		Timestamp:  time.Now(),
		Namespaces: []string{namespace},
		State: &model.ClusterState{
			Namespace:  namespace,
			TargetKind: "Scan",
			TargetName: namespace,
			Timestamp:  time.Now(),
		},
	}
	if err := c.collectScanNamespace(ctx, namespace, scan, opts); err != nil {
		return nil, err
	}
	scan.Findings = computeFindings(scan.State)
	sortFindings(scan.Findings)
	return scan, nil
}

// CollectScanAllNamespaces lists namespaces and scans each one, applying
// the shared rate limit across the full run. Namespaces that return
// Forbidden are skipped with a clear CollectionError rather than aborting
// the scan — this is the common outcome when the caller has restricted
// RBAC and only owns some namespaces.
func (c *Collector) CollectScanAllNamespaces(ctx context.Context, opts ScanOptions) (*model.ScanState, error) {
	opts = opts.WithDefaults()
	scan := &model.ScanState{
		Timestamp: time.Now(),
		State: &model.ClusterState{
			TargetKind: "Scan",
			TargetName: "all-namespaces",
			Timestamp:  time.Now(),
		},
	}

	limiter := flowcontrol.NewTokenBucketRateLimiter(opts.QPS, opts.Burst)
	nsCtx, nsCancel := c.callCtx(ctx)
	limiter.Accept()
	nsList, err := c.client.CoreV1().Namespaces().List(nsCtx, metav1.ListOptions{})
	nsCancel()
	if err != nil {
		return nil, fmt.Errorf("list namespaces: %w", err)
	}

	for i := range nsList.Items {
		ns := nsList.Items[i].Name
		scan.Namespaces = append(scan.Namespaces, ns)
		if err := c.collectScanNamespaceWithLimiter(ctx, ns, scan, limiter); err != nil {
			if isForbidden(err) {
				scan.RecordErr(fmt.Sprintf("namespace %s", ns), fmt.Errorf("forbidden (insufficient RBAC), skipping"))
				continue
			}
			scan.RecordErr(fmt.Sprintf("namespace %s", ns), err)
		}
	}

	scan.Findings = computeFindings(scan.State)
	sortFindings(scan.Findings)
	return scan, nil
}

// collectScanNamespace runs the per-namespace collection with a fresh
// limiter. Used for single-namespace scans.
func (c *Collector) collectScanNamespace(ctx context.Context, namespace string, scan *model.ScanState, opts ScanOptions) error {
	limiter := flowcontrol.NewTokenBucketRateLimiter(opts.QPS, opts.Burst)
	return c.collectScanNamespaceWithLimiter(ctx, namespace, scan, limiter)
}

// collectScanNamespaceWithLimiter drives the per-kind collection through
// a shared limiter. Bounded to a small worker pool so the concurrency
// knob is meaningful even when the limiter is the real bottleneck.
func (c *Collector) collectScanNamespaceWithLimiter(ctx context.Context, namespace string, scan *model.ScanState, limiter flowcontrol.RateLimiter) error {
	tasks := []scanTask{
		{kind: "deployments", fn: func(ctx context.Context) error {
			list, err := c.client.AppsV1().Deployments(namespace).List(callCtxOrTODO(ctx), metav1.ListOptions{})
			if err != nil {
				return err
			}
			// Deployments don't get separate findings here; they are the
			// original diagnose entrypoint. But include them in state so
			// patterns that key off Deployment still fire.
			if len(list.Items) > 0 && scan.State.Deployment == nil {
				scan.State.Deployment = &list.Items[0]
			}
			return nil
		}},
		{kind: "statefulsets", fn: func(ctx context.Context) error {
			items, err := c.collectStatefulSets(ctx, namespace)
			if err != nil {
				return err
			}
			scan.State.StatefulSets = append(scan.State.StatefulSets, items...)
			return nil
		}},
		{kind: "daemonsets", fn: func(ctx context.Context) error {
			items, err := c.collectDaemonSets(ctx, namespace)
			if err != nil {
				return err
			}
			scan.State.DaemonSets = append(scan.State.DaemonSets, items...)
			return nil
		}},
		{kind: "jobs", fn: func(ctx context.Context) error {
			items, err := c.collectJobs(ctx, namespace)
			if err != nil {
				return err
			}
			scan.State.Jobs = append(scan.State.Jobs, items...)
			return nil
		}},
		{kind: "cronjobs", fn: func(ctx context.Context) error {
			items, err := c.collectCronJobs(ctx, namespace)
			if err != nil {
				return err
			}
			scan.State.CronJobs = append(scan.State.CronJobs, items...)
			return nil
		}},
		{kind: "ingresses", fn: func(ctx context.Context) error {
			items, err := c.collectIngresses(ctx, namespace)
			if err != nil {
				return err
			}
			scan.State.Ingresses = append(scan.State.Ingresses, items...)
			return nil
		}},
		{kind: "endpoints", fn: func(ctx context.Context) error {
			items, err := c.collectEndpoints(ctx, namespace)
			if err != nil {
				return err
			}
			scan.State.Endpoints = append(scan.State.Endpoints, items...)
			return nil
		}},
		{kind: "pvcs", fn: func(ctx context.Context) error {
			items, err := c.collectPVCs(ctx, namespace)
			if err != nil {
				return err
			}
			scan.State.PVCs = append(scan.State.PVCs, items...)
			return nil
		}},
		{kind: "pods", fn: func(ctx context.Context) error {
			pods, err := c.client.CoreV1().Pods(namespace).List(callCtxOrTODO(ctx), metav1.ListOptions{})
			if err != nil {
				return err
			}
			// For scan mode we only keep pods that look unhealthy — full log
			// collection per-pod would dwarf the rate budget on big clusters.
			for i := range pods.Items {
				p := &pods.Items[i]
				if podLooksUnhealthy(p) {
					scan.State.Pods = append(scan.State.Pods, model.PodInfo{Pod: p})
				}
			}
			return nil
		}},
		{kind: "events", fn: func(ctx context.Context) error {
			events, err := c.collectEvents(ctx, namespace)
			if err != nil {
				return err
			}
			scan.State.Events = append(scan.State.Events, events...)
			return nil
		}},
	}

	// Nodes are cluster-scoped so only request them once per run when a DS
	// is present. We lazily fetch after listing, not here, because
	// daemonset correlation is cheap without nodes and the extra call is
	// wasted on DS-free namespaces.
	runTasks(ctx, tasks, limiter, scan, maxScanConcurrency())

	// Opportunistic nodes fetch — only if we saw at least one DaemonSet
	// and haven't collected nodes yet in this scan.
	if len(scan.State.DaemonSets) > 0 && len(scan.State.Nodes) == 0 {
		limiter.Accept()
		nodes, err := c.collectNodes(ctx)
		if err != nil {
			scan.RecordErr("nodes", err)
		} else {
			scan.State.Nodes = nodes
		}
	}

	return nil
}

// scanTask is one unit of work sent to the scan worker pool.
type scanTask struct {
	kind string
	fn   func(ctx context.Context) error
}

// runTasks executes tasks with bounded concurrency through limiter. Errors
// are recorded on scan (not returned) so a single failing kind never
// aborts the rest of the scan.
func runTasks(ctx context.Context, tasks []scanTask, limiter flowcontrol.RateLimiter, scan *model.ScanState, maxConcurrent int) {
	sem := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, t := range tasks {
		wg.Add(1)
		sem <- struct{}{}
		go func(t scanTask) {
			defer wg.Done()
			defer func() { <-sem }()
			limiter.Accept()
			if err := t.fn(ctx); err != nil {
				mu.Lock()
				scan.RecordErr(t.kind, err)
				mu.Unlock()
			}
		}(t)
	}
	wg.Wait()
}

// maxScanConcurrency reads the global knob. Kept as a function so tests
// can bypass it without plumbing ScanOptions through every call site.
func maxScanConcurrency() int {
	return DefaultScanConcurrency
}

// callCtxOrTODO is used by scan tasks that don't have direct access to
// the collector's callCtx helper. Callers should prefer passing the
// method-bound helper where possible; this is a safe default that still
// honors the parent context.
func callCtxOrTODO(ctx context.Context) context.Context {
	if ctx == nil {
		return context.TODO()
	}
	return ctx
}

// computeFindings runs every kind's unhealthy predicate and returns the
// aggregated findings slice. The order is defined by sortFindings.
func computeFindings(state *model.ClusterState) []model.ResourceFinding {
	var findings []model.ResourceFinding
	findings = append(findings, statefulSetFindings(state)...)
	findings = append(findings, daemonSetFindings(state)...)
	findings = append(findings, jobFindings(state)...)
	findings = append(findings, cronJobFindings(state)...)
	findings = append(findings, ingressFindings(state)...)
	findings = append(findings, pvcFindings(state)...)
	findings = append(findings, podFindings(state)...)
	return findings
}

// sortFindings orders by severity (critical > error > warning > info)
// then by kind priority (StatefulSet/Deployment > DaemonSet > Job > Ingress > PVC > Pod)
// then by namespace, then name. The result is fully deterministic.
func sortFindings(findings []model.ResourceFinding) {
	sort.SliceStable(findings, func(i, j int) bool {
		ri := model.SeverityRank(findings[i].Severity)
		rj := model.SeverityRank(findings[j].Severity)
		if ri != rj {
			return ri > rj
		}
		ki := kindPriority(findings[i].Ref.Kind)
		kj := kindPriority(findings[j].Ref.Kind)
		if ki != kj {
			return ki > kj
		}
		if findings[i].Ref.Namespace != findings[j].Ref.Namespace {
			return findings[i].Ref.Namespace < findings[j].Ref.Namespace
		}
		return findings[i].Ref.Name < findings[j].Ref.Name
	})
}

func kindPriority(kind string) int {
	switch kind {
	case "StatefulSet", "Deployment":
		return 7
	case "DaemonSet":
		return 6
	case "Job":
		return 5
	case "CronJob":
		return 4
	case "Ingress":
		return 3
	case "PersistentVolumeClaim":
		return 2
	case "Pod":
		return 1
	default:
		return 0
	}
}

// podFindings covers the pod-level unhealthy cases that are visible in a
// scan context (Pending for too long, CrashLoopBackOff, ImagePull errors).
// Deep diagnosis still runs via the diagnose subcommand; this is just
// "something is obviously wrong" detection for prioritization.
func podFindings(state *model.ClusterState) []model.ResourceFinding {
	var out []model.ResourceFinding
	for _, pi := range state.Pods {
		p := pi.Pod
		if p == nil {
			continue
		}
		if finding, ok := diagnoseScanPod(p); ok {
			out = append(out, finding)
		}
	}
	return out
}

func diagnoseScanPod(p *corev1.Pod) (model.ResourceFinding, bool) {
	ref := model.ResourceRef{Kind: "Pod", Namespace: p.Namespace, Name: p.Name}
	switch p.Status.Phase {
	case corev1.PodFailed:
		return model.ResourceFinding{
			Ref:      ref,
			Severity: model.SeverityErrorStr,
			Reason:   "pod_failed",
			Summary:  fmt.Sprintf("pod failed: %s", p.Status.Reason),
		}, true
	case corev1.PodPending:
		if reason := podPendingReason(p); reason != "" {
			return model.ResourceFinding{
				Ref:      ref,
				Severity: model.SeverityWarningStr,
				Reason:   "pod_pending",
				Summary:  reason,
			}, true
		}
	}
	for _, cs := range p.Status.ContainerStatuses {
		if cs.State.Waiting != nil {
			r := cs.State.Waiting.Reason
			if r == "CrashLoopBackOff" || r == "ImagePullBackOff" || r == "ErrImagePull" || r == "CreateContainerConfigError" {
				return model.ResourceFinding{
					Ref:      ref,
					Severity: model.SeverityErrorStr,
					Reason:   "container_waiting_" + r,
					Summary:  fmt.Sprintf("container %s waiting: %s", cs.Name, r),
				}, true
			}
		}
	}
	// Crashlooping pods cycle through Waiting/Terminated/Running, so a
	// point-in-time snapshot can land in Running between restarts and miss
	// the Waiting check above. RestartCount is monotonic and survives the
	// race; a high count plus a non-zero last-termination is an unambiguous
	// crashloop signal regardless of current state. The threshold mirrors
	// the knowledge/patterns "frequent restart" pattern.
	const crashloopRestartThreshold = 3
	for _, cs := range p.Status.ContainerStatuses {
		if cs.RestartCount < crashloopRestartThreshold {
			continue
		}
		term := cs.LastTerminationState.Terminated
		if term == nil || term.ExitCode == 0 {
			continue
		}
		return model.ResourceFinding{
			Ref:      ref,
			Severity: model.SeverityErrorStr,
			Reason:   "container_restarting",
			Summary: fmt.Sprintf("container %s has %d restarts (last exit %d: %s)",
				cs.Name, cs.RestartCount, term.ExitCode, term.Reason),
		}, true
	}
	return model.ResourceFinding{}, false
}

func podLooksUnhealthy(p *corev1.Pod) bool {
	if p.Status.Phase == corev1.PodFailed || p.Status.Phase == corev1.PodPending {
		return true
	}
	for _, cs := range p.Status.ContainerStatuses {
		if cs.State.Waiting != nil {
			r := cs.State.Waiting.Reason
			if r == "CrashLoopBackOff" || r == "ImagePullBackOff" || r == "ErrImagePull" || r == "CreateContainerConfigError" {
				return true
			}
		}
		// Crashlooping pods are often momentarily Running between restarts.
		// Keep them so diagnoseScanPod's restart-count check can flag them.
		if cs.RestartCount >= 3 && cs.LastTerminationState.Terminated != nil &&
			cs.LastTerminationState.Terminated.ExitCode != 0 {
			return true
		}
	}
	return false
}

func podPendingReason(p *corev1.Pod) string {
	for _, cond := range p.Status.Conditions {
		if cond.Type == corev1.PodScheduled && cond.Status == corev1.ConditionFalse {
			if cond.Message != "" {
				return cond.Message
			}
			return "scheduling blocked"
		}
	}
	return ""
}

func isForbidden(err error) bool {
	return err != nil && apierrors.IsForbidden(err)
}
