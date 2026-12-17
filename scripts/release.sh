#!/usr/bin/env bash
# Build the image on Cloud Build, then point the GitOps repo at the new tag.
# Argo CD picks up the commit and rolls the Deployments.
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
IMAGE="${REGION}-docker.pkg.dev/${PROJECT_ID}/grpc-mesh/greeter"

gcloud builds submit --project "$PROJECT_ID" --region "$REGION" \
  --config cloudbuild.yaml --substitutions "_REGION=${REGION},SHORT_SHA=${TAG}" .

VALUES="$GITOPS_DIR/charts/greeter/values.yaml"
# Only the image block's repository/tag lines are rewritten.
sed -i.bak -E "/^image:/,/^[^ ]/ { s#^(  repository: ).*#\1${IMAGE}#; s#^(  tag: ).*#\1${TAG}#; }" "$VALUES" && rm "$VALUES.bak"
helm lint "$GITOPS_DIR/charts/greeter" >/dev/null
git -C "$GITOPS_DIR" add charts/greeter/values.yaml
git -C "$GITOPS_DIR" commit -m "greeter: deploy ${TAG}"
git -C "$GITOPS_DIR" push
