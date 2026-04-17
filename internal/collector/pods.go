package collector

import (
	"context"
	"fmt"
	"io"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func (c *Collector) collectPodDetails(ctx context.Context, namespace string, pods *corev1.PodList, state *model.ClusterState) []model.PodInfo {
	podInfos := make([]model.PodInfo, 0, len(pods.Items))
	for i := range pods.Items {
		pod := &pods.Items[i]
		logs, err := c.collectPodLogs(ctx, namespace, pod.Name, pod)
		if err != nil {
			logs = map[string]string{"error": fmt.Sprintf("failed to collect logs: %v", err)}
			if state != nil {
				state.RecordErr(fmt.Sprintf("collect logs for pod %s", pod.Name), err)
			}
		}
		podInfos = append(podInfos, model.PodInfo{
			Pod:  pod,
			Logs: logs,
		})
	}
	return podInfos
}

func (c *Collector) collectPodLogs(ctx context.Context, namespace, podName string, pod *corev1.Pod) (map[string]string, error) {
	logs := make(map[string]string)

	containers := make([]corev1.Container, 0, len(pod.Spec.InitContainers)+len(pod.Spec.Containers))
	containers = append(containers, pod.Spec.InitContainers...)
	containers = append(containers, pod.Spec.Containers...)
	for i := range containers {
		container := &containers[i]
		logCtx, logCancel := c.callCtx(ctx)
		log, err := getContainerLog(logCtx, c.client, namespace, podName, container.Name, c.logLines, false)
		logCancel()
		if err != nil {
			logs[container.Name] = fmt.Sprintf("[error fetching logs: %v]", err)
			continue
		}
		logs[container.Name] = log

		for j := range pod.Status.ContainerStatuses {
			cs := &pod.Status.ContainerStatuses[j]
			if cs.Name == container.Name && cs.RestartCount > 0 {
				prevCtx, prevCancel := c.callCtx(ctx)
				prevLog, perr := getContainerLog(prevCtx, c.client, namespace, podName, container.Name, c.logLines, true)
				prevCancel()
				if perr == nil && prevLog != "" {
					logs[container.Name+"-previous"] = prevLog
				}
				break
			}
		}
	}

	return logs, nil
}

func getContainerLog(ctx context.Context, client kubernetes.Interface, namespace, pod, container string, lines int64, previous bool) (string, error) {
	opts := &corev1.PodLogOptions{
		Container: container,
		TailLines: &lines,
		Previous:  previous,
	}

	req := client.CoreV1().Pods(namespace).GetLogs(pod, opts)
	stream, err := req.Stream(ctx)
	if err != nil {
		return "", err
	}
	defer stream.Close()

	var sb strings.Builder
	_, err = io.Copy(&sb, stream)
	if err != nil {
		return "", err
	}
	return sb.String(), nil
}
