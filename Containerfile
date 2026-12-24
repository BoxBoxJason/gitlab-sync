FROM docker.io/golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build

WORKDIR /app

COPY . .

ENV GO111MODULE=on \
    CGO_ENABLED=0

RUN apk add --no-cache make git && \
  make build

FROM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e

# git runs the clones, fetches and pushes of freemium mirroring (--git-engine
# auto picks it up), about ten times faster than the embedded go-git on a big
# repository. ca-certificates lets gitlab-sync and git talk to HTTPS instances.
#
# Alpine provides the writable /tmp the clones land in when the destination is
# not premium (or --destination-force-freemium is used). /cache is the mount
# point for the volume of --cache-dir (GITLAB_SYNC_CACHE_DIR), which keeps the
# clones between runs.
RUN apk add --no-cache ca-certificates git \
    && addgroup -S gitlab-sync \
    && adduser -S gitlab-sync -G gitlab-sync \
    && mkdir -p /cache \
    && chmod 1777 /cache

USER gitlab-sync

COPY --from=build /app/bin/gitlab-sync /usr/local/bin/gitlab-sync

ENTRYPOINT [ "/usr/local/bin/gitlab-sync" ]
