#!/usr/bin/env bash
# Break-glass manual deploy to dev. Normally CI does this on every merge to
# main (deploy-dev job in .github/workflows/ci.yaml); use this only when GitHub
# Actions is unavailable. Builds on Cloud Build, then points dev at the tag.
#   scripts/release.sh <project-id> <path-to-utila-gitops-checkout>
set -euo pipefail
PROJECT_ID=${1:?project id}
GITOPS_DIR=${2:?path to utila-gitops checkout}
REGION=${REGION:-us-central1}
# The tag is the commit SHA, so refuse to build from a dirty tree.
if [[ -n "$(git status --porcelain)" ]]; then
  echo "working tree is dirty; commit first so the image tag matches the code" >&2
  exit 1
fi
TAG=$(git rev-parse --short HEAD)

gcloud builds submit --project "$PROJECT_ID" --region "$REGION" \
  --config cloudbuild.yaml --substitutions "_REGION=${REGION},SHORT_SHA=${TAG}" .

VALUES="$GITOPS_DIR/charts/greeter/values-dev.yaml"
# Only the image block's tag line is rewritten.
sed -i.bak -E "/^image:/,/^[^ ]/ s#^(  tag: ).*#\1\"${TAG}\"#" "$VALUES" && rm "$VALUES.bak"
helm lint "$GITOPS_DIR/charts/greeter" -f "$VALUES" >/dev/null
git -C "$GITOPS_DIR" add charts/greeter/values-dev.yaml
git -C "$GITOPS_DIR" commit -m "dev: deploy greeter ${TAG} (manual)"
git -C "$GITOPS_DIR" push
