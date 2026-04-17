# DeploySentinel

**AI-powered Kubernetes diagnostic tool.** Point it at a failing Deployment or
Pod, and it collects the relevant cluster state, redacts secrets, matches known
failure patterns, and asks Claude for a root-cause analysis you can act on.

---

## Why

Kubernetes failures are hard to triage: the signal is spread across
`kubectl describe`, pod logs, events, services, and sometimes another
namespace. DeploySentinel does that correlation for you and produces a single
human-readable (or JSON) verdict, with exit codes suitable for CI.

## Features

- **One-command diagnosis** — `deploysentinel diagnose deployment/my-app`
- **Cluster-wide scan** — `deploysentinel scan` finds unhealthy resources across pods, deployments, statefulsets, daemonsets, jobs, ingresses, and PVCs
- **Real root causes** — correlates Events, Pod status, logs, and Services
- **Secret-safe** — configurable redactor runs before anything leaves the cluster
- **CI-friendly** — `--format json`, deterministic exit codes, `--dry-run`
- **Pattern library** — fast-path detection for common failures (ImagePullBackOff, CrashLoopBackOff, OOMKilled, etc.) before the LLM call
- **Multi-provider LLM** — Claude (default), OpenAI, or any OpenAI-compatible endpoint
- **Read-only RBAC** — ships with a minimal ClusterRole

## Install

### Homebrew

```sh
brew install deploysentinel/tap/deploysentinel
```

### curl | sh

```sh
curl -fsSL https://raw.githubusercontent.com/deploysentinel/deploysentinel/main/scripts/install.sh | sh
```

Honors `VERSION=vX.Y.Z` and `INSTALL_DIR=$HOME/.local/bin`.

### Docker

```sh
docker pull ghcr.io/deploysentinel/deploysentinel:latest

docker run --rm \
  -v "$HOME/.kube:/home/nonroot/.kube:ro" \
  -e DEPLOYSENTINEL_API_KEY \
  ghcr.io/deploysentinel/deploysentinel:latest \
  diagnose deployment/my-app -n production
```

### From source

```sh
git clone https://github.com/deploysentinel/deploysentinel
cd deploysentinel
make install
```

Requires Go 1.25+.

## Quickstart

```sh
export DEPLOYSENTINEL_API_KEY=sk-ant-...

deploysentinel diagnose deployment/my-app -n production
```

Want to see what we'd send to Claude without calling the API?

```sh
deploysentinel diagnose deployment/my-app --dry-run
```

Machine-readable output for CI:

```sh
deploysentinel diagnose deployment/my-app --format json
```

Scan a whole namespace (or the whole cluster) for unhealthy resources:

```sh
deploysentinel scan -n production
deploysentinel scan --all-namespaces --format json
```

`scan` does not call the LLM — it surfaces unhealthy targets so you can pipe
them into `diagnose` for AI analysis.

Use a non-Anthropic provider (OpenAI or any OpenAI-compatible endpoint):

```sh
deploysentinel diagnose deployment/my-app \
  --provider openai \
  --model gpt-4o

deploysentinel diagnose deployment/my-app \
  --provider openai-compatible \
  --base-url https://my-llm.example.com/v1 \
  --model my-model
```

## Exit codes

| Code | Meaning                                                          |
| ---- | ---------------------------------------------------------------- |
| `0`  | No problem worth flagging (healthy, low/medium severity)         |
| `1`  | User-actionable problem found (critical or high severity)        |
| `2`  | Execution failure (collection error, API error, invalid args)    |

Medium severity maps to `0` deliberately — the tool won't break CI on
probable-but-unconfirmed warnings. Post-process the JSON output for stricter
policies.

## Configuration

All flags can be set via environment variables prefixed with `DEPLOYSENTINEL_`
(underscores instead of dashes) or in a config file.

| Flag              | Env var                       | Default                          | Purpose                                                                |
| ----------------- | ----------------------------- | -------------------------------- | ---------------------------------------------------------------------- |
| `--api-key`       | `DEPLOYSENTINEL_API_KEY`      | — (required unless `--dry-run`)  | LLM provider API key                                                   |
| `--provider`      | `DEPLOYSENTINEL_PROVIDER`     | `claude`                         | `claude`, `openai`, or `openai-compatible`                             |
| `--model`         | `DEPLOYSENTINEL_MODEL`        | `claude-sonnet-4-20250514`       | Model identifier passed to the provider                                |
| `--base-url`      | `DEPLOYSENTINEL_BASE_URL`     | provider default                 | Override the API base URL (required for `openai-compatible`)           |
| `--auth-header`   | `DEPLOYSENTINEL_AUTH_HEADER`  | `Authorization`                  | HTTP header that carries the API key                                   |
| `--auth-prefix`   | `DEPLOYSENTINEL_AUTH_PREFIX`  | `Bearer `                        | Prefix prepended to the API key (empty for raw tokens)                 |
| `-n, --namespace` | `DEPLOYSENTINEL_NAMESPACE`    | `default`                        | Kubernetes namespace                                                   |
| `--kubeconfig`    | —                             | `$KUBECONFIG` or `~/.kube/config`| Path to kubeconfig                                                     |
| `--log-level`     | `DEPLOYSENTINEL_LOG_LEVEL`    | `info`                           | `debug`, `info`, `warn`, `error`                                       |
| `--format`        | `DEPLOYSENTINEL_FORMAT`       | `terminal`                       | `terminal` or `json`                                                   |
| `--dry-run`       | —                             | `false`                          | Print the redacted payload; skip API call (`diagnose` and `scan`)      |

Config file search path: `./deploysentinel.yaml`, `$HOME/.deploysentinel.yaml`.

## Cluster RBAC

DeploySentinel only needs read access. Apply the bundled ClusterRole:

```sh
kubectl apply -f https://raw.githubusercontent.com/deploysentinel/deploysentinel/main/deploy/rbac.yaml
```

See [`deploy/rbac.yaml`](deploy/rbac.yaml) for the exact verbs. Bind to whatever
identity runs the tool (your user, a CI ServiceAccount, etc.).

## CI integrations

### GitHub Actions

```yaml
- name: Diagnose failing deployment
  if: failure()
  env:
    DEPLOYSENTINEL_API_KEY: ${{ secrets.ANTHROPIC_API_KEY }}
  run: |
    curl -fsSL https://raw.githubusercontent.com/deploysentinel/deploysentinel/main/scripts/install.sh | sh
    deploysentinel diagnose deployment/${{ env.APP }} \
      -n ${{ env.NAMESPACE }} \
      --format json > diagnosis.json || true
- uses: actions/upload-artifact@v4
  if: always()
  with:
    name: deploysentinel-diagnosis
    path: diagnosis.json
```

### GitLab CI

```yaml
diagnose:
  stage: .post
  when: on_failure
  image: ghcr.io/deploysentinel/deploysentinel:latest
  script:
    - deploysentinel diagnose deployment/$APP -n $NAMESPACE --format json
  variables:
    DEPLOYSENTINEL_API_KEY: $ANTHROPIC_API_KEY
```

### ArgoCD PostSync hook

```yaml
apiVersion: batch/v1
kind: Job
metadata:
  generateName: deploysentinel-diagnose-
  annotations:
    argocd.argoproj.io/hook: PostSync
    argocd.argoproj.io/hook-delete-policy: HookSucceeded
spec:
  template:
    spec:
      serviceAccountName: deploysentinel
      restartPolicy: Never
      containers:
        - name: diagnose
          image: ghcr.io/deploysentinel/deploysentinel:latest
          args: ["diagnose", "deployment/my-app", "-n", "production", "--format", "json"]
          env:
            - name: DEPLOYSENTINEL_API_KEY
              valueFrom:
                secretKeyRef:
                  name: deploysentinel
                  key: api-key
```

## Examples

### ImagePullBackOff

```sh
$ deploysentinel diagnose deployment/checkout -n production
Connecting to cluster (kubeconfig: /Users/me/.kube/config)...
Collecting state for deployment/checkout in namespace production...

❯ Root cause
  Image pull failure: ghcr.io/acme/checkout:v2.4.0 returned 401 Unauthorized.
  The regcred imagePullSecret does not exist in the `production` namespace.

❯ Fix
  kubectl -n production create secret docker-registry regcred \
    --docker-server=ghcr.io \
    --docker-username=$GHCR_USER \
    --docker-password=$GHCR_TOKEN
```

### CrashLoopBackOff (JSON)

```sh
$ deploysentinel diagnose deployment/api --format json | jq '.severity, .summary'
"high"
"Application is crashing on startup because DATABASE_URL is unset."
```

## Development

```sh
make check       # fmt + vet + lint + test
make build       # produce ./bin/deploysentinel
make test        # race + coverage
make e2e         # run E2E suite against current $KUBECONFIG
make e2e-kind    # provision a kind cluster, run E2E, tear it down
```

The E2E suite lives under `test/e2e/` (build tag `e2e`). It applies broken
fixtures (image pull, crash loop, PVC, ingress, failing job) to ephemeral
namespaces, runs the binary in `--dry-run` / `scan --format json` modes,
and asserts on the output. See `.github/workflows/e2e.yml` for the CI
runner.

## License

Apache-2.0.
