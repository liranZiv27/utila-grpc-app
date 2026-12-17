#!/usr/bin/env bash
# Build the image on Cloud Build, then point the GitOps repo at the new tag.
# Argo CD picks up the commit and rolls the Deployments.
#   scripts/release.sh <project-id> <path-to-utila-gitops-checkout>
set -euo pipefail
PROJECT_ID=${1:?project id}
GITOPS_DIR=${2:?path to utila-gitops checkout}
REGION=${REGION:-us-central1}
TAG=$(git rev-parse --short HEAD)
IMAGE="${REGION}-docker.pkg.dev/${PROJECT_ID}/grpc-mesh/greeter"

gcloud builds submit --project "$PROJECT_ID" --region "$REGION" \
  --config cloudbuild.yaml --substitutions "_REGION=${REGION},SHORT_SHA=${TAG}" .

cd "$GITOPS_DIR/k8s/greeter"
kubectl kustomize . >/dev/null # sanity check before editing
sed -i.bak -E "s#^(    newName: ).*#\1${IMAGE}#; s#^(    newTag: ).*#\1${TAG}#" kustomization.yaml && rm kustomization.yaml.bak
git -C "$GITOPS_DIR" add k8s/greeter/kustomization.yaml
git -C "$GITOPS_DIR" commit -m "greeter: deploy ${TAG}"
git -C "$GITOPS_DIR" push
