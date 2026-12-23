---
title: Usage
description: "Every gitlab-sync command line argument and environment variable, with a complete example of mirroring two GitLab instances."
weight: 20
---

The CLI requires no dependencies and can be run directly. It is available as a single binary executable.

The mirroring configuration can be passed by either command line arguments or environment variables.
If mandatory arguments are not provided, the program will prompt for them, unless `--no-prompt` is set.

{{< callout type="info" >}}
The full `--help` output of the CLI is available in the [CLI reference]({{< relref "cli-reference" >}}).
{{< /callout >}}

## Arguments

| Argument | Environment Variable equivalent | Mandatory | Description |
| ---------- | ------------------------------- | ----------- | ------------- |
| `--help` or `-h` | N/A | No | Show help message and exit |
| `--version` | N/A | No | Show version information and exit |
| `--verbose` or `-v` | N/A | No | Enable verbose output |
| `--no-prompt` or `-n` | `NO_PROMPT` | No | Never prompt for missing values, fail instead (any non-empty value of the environment variable enables it) |
| `--dry-run` | N/A | No | Perform a dry run without making any changes |
| `--source-url` | `SOURCE_GITLAB_URL` | Yes | URL of the source GitLab instance |
| `--source-token` | `SOURCE_GITLAB_TOKEN` | No | Access token for the source GitLab instance |
| `--source-big` | `SOURCE_GITLAB_BIG` | No | Only used when the source GraphQL API cannot answer (see [how groups and projects are found](#how-groups-and-projects-are-found)): read the mapped groups and projects one by one instead of listing every project of the source instance (default: false, any non-empty value of the environment variable enables it) |
| `--destination-url` | `DESTINATION_GITLAB_URL` | Yes | URL of the destination GitLab instance |
| `--destination-force-freemium` or `-f` | N/A | No | Force the destination GitLab to be treated as a non-premium instance (default: false) |
| `--destination-force-premium` or `-p` | N/A | No | Force the destination GitLab to be treated as a premium instance (default: false) |
| `--destination-token` | `DESTINATION_GITLAB_TOKEN` | Yes | Access token for the destination GitLab instance |
| `--destination-big` | `DESTINATION_GITLAB_BIG` | No | Only used when the destination GraphQL API cannot answer (see [how groups and projects are found](#how-groups-and-projects-are-found)): read the mapped groups and projects one by one instead of listing every project of the destination instance (default: false, any non-empty value of the environment variable enables it) |
| `--mirror-mapping` | `MIRROR_MAPPING` | Yes | Path to a JSON file containing the [mirror mapping]({{< relref "mapping" >}}) |
| `--retry` or `-r` | N/A | No | Number of retries for failed GitLab API requests (default: 3, `-1` for no limit) |
| `--api-concurrency` | `GITLAB_SYNC_API_CONCURRENCY` | No | Maximum number of GitLab API requests in flight at once, per instance (default: `16`, `0` or less: unbounded). When the source and destination URLs point to the same instance, both share this one bound. Lower it if the instances answer `429 Too Many Requests` |
| `--git-concurrency` | `GITLAB_SYNC_GIT_CONCURRENCY` | No | Maximum number of git clones and pushes running at once (freemium mirroring only, default: `4`, `0` or less: unbounded). Each clone needs disk space and memory, and loads the source instance. A git transfer silent for 10 minutes is dropped, so a hung server cannot hold a slot forever |
| `--log-file` | `GITLAB_SYNC_LOG_FILE` | No | Path to a log file for output logs (default: `none`, only outputs logs to stderr) |
| `--cache-dir` | `GITLAB_SYNC_CACHE_DIR` | No | Directory keeping the cloned repositories between runs, to avoid cloning them again (freemium mirroring only, default: `none`, caching disabled). See [caching]({{< relref "freemium#caching-the-cloned-repositories" >}}) |
| `--cache-max-age` | `GITLAB_SYNC_CACHE_MAX_AGE` | No | Delete the cached repositories that have not been synchronized for that long (Go duration, `0` keeps them forever, default: `168h`, 7 days) |
| `--git-engine` | `GITLAB_SYNC_GIT_ENGINE` | No | What clones, fetches and pushes the repositories (freemium mirroring only): `native` (the `git` executable, 2.32 or later), `go-git` (embedded) or `auto` (native when a recent enough `git` is in `PATH`, default: `auto`). See [git engines]({{< relref "freemium#git-engines" >}}) |
| `--import-new-repositories` | `GITLAB_SYNC_IMPORT_NEW_REPOSITORIES` | No | Have the destination import the repository of each project it creates straight from the source, instead of copying it through gitlab-sync (freemium mirroring only, default: `false`). The source token is stored on the destination while the import runs. See [server-side imports]({{< relref "freemium#server-side-imports-of-new-projects" >}}) |
| `--overwrite-protected-branches` | `GITLAB_SYNC_OVERWRITE_PROTECTED_BRANCHES` | No | Allow force pushes on the protected destination branches whose history changed at the source, only while pushing, and delete the protected ones the source no longer has (freemium mirroring only, default: `false`). See [protected branches]({{< relref "freemium#protected-branches" >}}) |
| `--user-agent` | `GITLAB_SYNC_USER_AGENT` | No | User-Agent sent with every GitLab API and git (clone, fetch, push) request (default: `gitlab-sync/<version>`) |
| `--exit-success-on-non-blocking` | `GITLAB_SYNC_EXIT_SUCCESS_ON_NON_BLOCKING` | No | Exit with code `0` when only non-blocking errors occurred (default: false, the environment variable accepts `true`/`false`/`1`/`0`). Blocking errors still exit `1` |

## How groups and projects are found

gitlab-sync asks the GraphQL API of each instance for what the mirror mapping is about, and
nothing else: one request per page of 100 projects or subgroups of each mapped group, and one
request per 50 mapped projects. The size of the instance does not matter. The issue titles
and release tags of the mapped projects that mirror them are read the same way, 50 projects
per request, so a project whose issues and releases are all on the destination already costs
no request for them.

When the GraphQL API cannot answer (it is turned off, or the GitLab version is too old for a
query), gitlab-sync logs a warning and lists the groups and projects through the REST API:
every project and group of the instance, or, with `--source-big` / `--destination-big`, the
mapped ones one by one.

On a destination that can hold pull mirrors (a Premium or Ultimate license, or
`--destination-force-premium`), the pull mirror settings of the projects are not part of the
GraphQL API: they are read through the REST API, one request per 100 projects of each mapped
destination group.

## Exit codes

| Code | Meaning |
| ---- | ------- |
| `0` | Success |
| `1` | At least one blocking error occurred |
| `2` | Only non-blocking errors (warnings) occurred |

Non-blocking errors are always logged at `WARN` as they happen. With `--exit-success-on-non-blocking`, code `2` becomes `0` and the final summary says so (`exit code forced to 0`).

### Kubernetes CronJob

Any non-zero exit marks the pod as failed, so a CronJob with `restartPolicy: OnFailure` retries the whole mirror on mere warnings. Opt in to exit `0` for those:

```yaml
apiVersion: batch/v1
kind: CronJob
metadata:
  name: gitlab-sync
spec:
  schedule: "0 * * * *"
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: OnFailure
          containers:
            - name: gitlab-sync
              image: ghcr.io/boxboxjason/gitlab-sync:latest
              env:
                - name: GITLAB_SYNC_EXIT_SUCCESS_ON_NON_BLOCKING
                  value: "true"
```

## Run summary

Every run ends with a `Run summary` log line (`INFO`) telling what it cost:

| Field | Meaning |
| ----- | ------- |
| `duration` | Time from the connection to the instances to the end of the run |
| `sourceAPIRequests`, `destinationAPIRequests` | REST API requests sent to each instance, retries included (release asset downloads are not API requests and are not counted) |
| `sourceGraphQLRequests`, `destinationGraphQLRequests` | GraphQL API requests sent to each instance, retries included |
| `gitClones`, `gitFetches`, `gitPushes` | Git transfers started, failed ones included (freemium mirroring only). The byte counts below tell what actually went over the wire |
| `gitUpToDate` | Repositories not transferred because the destination already held every source ref (freemium mirroring only) |
| `gitBytesReceived`, `gitBytesSent` | Bytes the git connections carried, on the wire. With the native git engine, the size of the packs git reports instead, so the ref listings are not counted |

Compare it between two runs, or two versions, to see what a change costs. The [metrics](../metrics/) give the same figures over time.

## Example

```bash
gitlab-sync \
  --source-url https://gitlab.example.com \
  --source-token <source_gitlab_token> \
  --destination-url https://mycompany.example.com \
  --destination-token <destination_gitlab_token> \
  --mirror-mapping /path/to/mirror.json
```

Add `--dry-run` to see what would change without writing anything to the destination.
