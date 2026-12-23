---
title: Freemium destinations
description: "How gitlab-sync mirrors repositories to GitLab Free destinations without pull mirroring, and how to cache clones between runs."
weight: 30
---

Pull mirroring requires GitLab Premium. When the destination instance is not premium - or when `--destination-force-freemium` is passed to deliberately avoid pull mirrors on a premium/ultimate instance - gitlab-sync clones each source repository and pushes it to the destination itself. In that mode:

- The destination token needs to be able to push over HTTP; an `api` scoped token is enough.
- No mirror setting is written on the destination projects, and any pull mirror left over from a previous premium run is turned off first (GitLab keeps pull-mirrored repositories read-only, which would otherwise reject the push).
- Every ref is force-pushed, and the destination branches and tags the source no longer has are deleted, so the destination repository ends up an exact copy of the source one. The branch the destination `HEAD` points at is never deleted (a git server refuses that); when the source renames its default branch, the old one disappears on the next run, once the default branch has been moved through the API.
- Set `prune_destination_refs` to `false` in the [mirror mapping]({{< relref "mapping" >}}) to keep the destination branches and tags the source does not hold (branches created on the destination only, or deleted at the source) instead of deleting them. The refs the source holds are still force-pushed, so a destination branch sharing its name with a source branch is still overwritten, and a default branch renamed at the source leaves the old one behind on the destination.
- The refs GitLab owns itself (`refs/merge-requests`, `refs/pipelines`, `refs/keep-around`, ...) are left untouched on the destination.
- Unless `mirror_trigger_builds` is enabled, the push asks the destination GitLab not to run CI for the branches and tags the synchronization updates, through the `ci.skip`, `ci.no_pipeline` and `integrations.skip_ci` push options (like `git push -o ci.skip -o ci.no_pipeline -o integrations.skip_ci`):
  - `ci.skip` works on every GitLab version, but GitLab still records one **skipped** pipeline per updated ref when the project has a CI configuration. No job runs.
  - `ci.no_pipeline` keeps that pipeline from being created at all, like a pull mirror with `mirror_trigger_builds: false`. It needs GitLab 18.11+ with the `ci_no_pipeline_push_option` feature flag enabled on the destination instance; older versions ignore it.
  - `integrations.skip_ci` keeps CI integrations such as Jenkins from being triggered.

  Pipeline execution policies can still enforce their own jobs, as GitLab ignores these options for them unless the policy allows it.
- Before copying a repository, gitlab-sync lists the refs of both sides (one small request each, like `git ls-remote`). When the destination already holds every source branch, tag and other pushable ref at the same commit, and would lose nothing to the push, nothing is cloned, fetched or pushed. A repository that did not change since the previous run therefore costs two ref listings, whatever its size. The run summary counts these repositories in `gitUpToDate`.
- Only the refs a push carries are downloaded: the refs GitLab owns itself on the source (`refs/merge-requests`, `refs/pipelines`, `refs/keep-around`, ...) and the objects only they reach are never cloned.
- Repositories are cloned into a temporary directory, so the container needs a writable `/tmp` (provided by the published image). Set `--cache-dir` to keep them instead.

## Protected branches

GitLab refuses a push that rewrites the history of a protected branch, or deletes one, whatever the rights of the token. It then refuses the whole push: the other branches and the tags are not updated either. This happens when the history of a branch was rewritten at the source, when someone committed to the destination, or when the source dropped a branch that the destination protects.

With `--overwrite-protected-branches` (`GITLAB_SYNC_OVERWRITE_PROTECTED_BRANCHES=true`), gitlab-sync handles these branches itself:

- **Overwritten branches:** *Allowed to force push* is turned on for the protection rule of the branch, and off again once the push is over, even when it failed. Nothing else in the rule changes, and rules that already allow force pushes are left alone. A wildcard rule (`release/*`) is open for all its branches in the meantime.
- **Deleted branches:** they are deleted through the API once GitLab accepted the push. One whose name conflicts with a new branch (`release` and `release/1`) is deleted right before the push instead, and stays deleted if GitLab then refuses the push. Their protection rule stays. None is deleted with `prune_destination_refs: false`.

A push that only adds commits to protected branches changes no rule.

- The destination token needs the Maintainer role on the project, and must be allowed to push to the branch: a rule set to *No one* still refuses the push.
- An interrupted run (`Ctrl+C`, `SIGTERM`, `SIGHUP`) restores the rules before it stops. A run that is killed (`SIGKILL`, a second signal) cannot: turn *Allowed to force push* off by hand, later runs take it for the setting of the rule.
- A rule that could not be restored is reported as a blocking error naming the project and the rule.

## Git engines

The clones, fetches and pushes run with one of two engines, chosen with `--git-engine` (`GITLAB_SYNC_GIT_ENGINE`):

| Engine | What runs the transfers |
| ------ | ----------------------- |
| `native` | The `git` executable found in `PATH`, 2.32 or later. gitlab-sync fails to start without one. |
| `go-git` | [go-git](https://github.com/go-git/go-git), built into gitlab-sync. |
| `auto` (default) | `native` when a recent enough `git` is in `PATH`, `go-git` otherwise. |

Both produce the same repositories. The native engine is about ten times faster on a big repository: go-git compresses and decompresses the packs in Go on a single core, while `git` uses every core and zlib. The ref listings and the choice of what to transfer stay with go-git whatever the engine.

The native engine runs `git` isolated from the machine:

- the system and user git configurations, credential helpers and prompts are all ignored;
- the inherited `GIT_*` variables are dropped;
- the token is passed to `git` through its environment (`GIT_CONFIG_*`) as an HTTP header, never on its command line, which other users of the machine could read;
- the User-Agent, and the 10-minute limit on a stalled transfer, are the same as with go-git.

The published image ships `git`, so it uses the native engine.

## Server-side imports of new projects

By default, the repository of a new project is cloned by gitlab-sync and pushed to the destination: every byte crosses the machine running gitlab-sync twice. With `--import-new-repositories` (`GITLAB_SYNC_IMPORT_NEW_REPOSITORIES=true`), the destination creates the project by [importing the repository by URL](https://docs.gitlab.com/user/project/import/repo_by_url/) straight from the source instead. That pays off when the two instances are closer to each other than to gitlab-sync, for example two instances in the same data center mirrored from a CI runner elsewhere. It also brings the Git LFS objects of the repository along, which a push does not.

gitlab-sync waits for each import, up to 30 minutes, then carries on as usual: the next runs compare and push the changes like for any other project.

- **The source token is handed to the destination.** It is part of the import URL. GitLab keeps it, encrypted, while the import runs and deletes it when the import finishes or fails, but an administrator of the destination could read it in the meantime. Only use this option when the destination is trusted with read access to the source.
- The destination must have the *Repository by URL* import source enabled (*Admin area > Settings > General > Import and export settings*), and must reach the source. If the source is on its local network, *Allow requests to the local network from webhooks and integrations* must be on too.
- When the destination refuses the import (import source disabled, source unreachable or blocked, invalid token), the project is created empty and its repository is copied by gitlab-sync, as without the option.
- When an import fails after it started, gitlab-sync deletes the project it just created and creates it again without import. Deleting it first marks it for deletion, which frees its path, then removes it for good. If the permanent removal is refused, the marked project stays in the destination trash until the end of its retention period. If the project cannot be deleted at all (the token user is not an Owner of it), it is kept and its repository is copied by gitlab-sync.
- An import still running after 30 minutes is left alone, and reported. The runs that follow leave the repository alone as long as the import runs.
- Empty source repositories are never imported: there is nothing to import.

Only the creation of a project uses an import. Pull mirroring does the same on every run, but it requires GitLab Premium. Push mirrors on the source would need the destination credentials stored on the source, and a source token with Maintainer access. Neither is done.

## Caching the cloned repositories

Without a cache, every run that has something to copy downloads the full history of the
repository again, which gets expensive on a schedule for repositories that change often.
`--cache-dir` points gitlab-sync at a directory where it keeps the bare clones between runs:

```bash
gitlab-sync \
  --source-url https://gitlab.example.com \
  --source-token <source_gitlab_token> \
  --destination-url https://mycompany.example.com \
  --destination-token <destination_gitlab_token> \
  --mirror-mapping /path/to/mirror.json \
  --destination-force-freemium \
  --cache-dir /var/cache/gitlab-sync
```

- Each repository lands at a location derived from its source URL, so a run always
  reuses the clone it produced last time:

  ```text
  /var/cache/gitlab-sync/
    gitlab.example.com/
      group/subgroup/repo.git/
      group/other.git/
  ```

- An existing clone is refreshed rather than downloaded again, with a forced and pruning
  fetch: new branches and tags are downloaded, the ones deleted at the source are deleted
  locally, and a rewritten history replaces the one held on disk. Caching therefore never
  changes what ends up on the destination, only how much is transferred to get there.
- A cache entry that cannot be opened or refreshed is thrown away and cloned again, so a
  run interrupted halfway never poisons the following ones.
- Entries are locked while in use, both between the goroutines of one run and between
  concurrent runs (parallel CI jobs sharing a volume, an overlapping cron). The lock is an
  operating system file lock, released as soon as its holder exits: a shared volume must
  support file locks. The empty `.lock` files stay in the cache directory.
- Entries that go unused for longer than `--cache-max-age` are removed at the start of a
  run. Only directories the cache created are removed. A run that finds the destination up to date counts as a use, although it does not
  refresh the entry. Pass `--cache-max-age 0` to keep them forever and manage the directory yourself.
- The option is ignored on a premium destination, which uses pull mirroring and never
  clones anything locally.

With the published image, mount a volume on the cache directory so it survives the container:

```bash
docker run --rm \
  -e SOURCE_GITLAB_URL=<source_gitlab_url> \
  -e SOURCE_GITLAB_TOKEN=<source_gitlab_token> \
  -e DESTINATION_GITLAB_URL=<destination_gitlab_url> \
  -e DESTINATION_GITLAB_TOKEN=<destination_gitlab_token> \
  -e MIRROR_MAPPING=/home/gitlab-sync/mirror.json \
  -e GITLAB_SYNC_CACHE_DIR=/cache \
  -v <my_mapping_json_file>:/home/gitlab-sync/mirror.json:ro,Z \
  -v gitlab-sync-cache:/cache \
  ghcr.io/boxboxjason/gitlab-sync:latest --destination-force-freemium
```
