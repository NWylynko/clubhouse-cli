#!/usr/bin/env bash
# Fails when the ADM release that dev-image/Dockerfile builds on is 10 or more days old, or when
# its age can't be read. Needs gh, signed in or with GH_TOKEN.
set -euo pipefail
cd "$(dirname "$0")/.."

max_days=10
release=$(sed -nE 's|^ARG BASE=ghcr\.io/nwylynko/agentic-dev-machines/adm-code:(sha-[0-9a-f]+)@sha256:[0-9a-f]{64}$|\1|p' dev-image/Dockerfile)
[ -n "$release" ] || { echo "::error::dev-image/Dockerfile: BASE doesn't name an adm-code release by tag and digest"; exit 1; }
days=$(gh api "repos/nwylynko/agentic-dev-machines/releases/tags/$release" \
  --jq '(now - (.published_at | fromdate)) / 86400 | floor') && [[ "$days" =~ ^[0-9]+$ ]] \
  || { echo "::error::Can't tell how old $release is: it isn't a published ADM release, or GitHub didn't answer"; exit 1; }
echo "The dev image is built on ADM $release, which is $days days old."
if [ "$days" -ge "$max_days" ]; then
  echo "::error::That is too old. Move BASE in dev-image/Dockerfile to the ADM release the cluster runs (AGENTS.md, \"The dev image\")."
  exit 1
fi
