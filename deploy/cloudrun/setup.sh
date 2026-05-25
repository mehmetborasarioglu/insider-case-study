#!/usr/bin/env bash
# One-time GCP prerequisites for the Cloud Run deploy. Idempotent: re-running
# is a no-op once the APIs are enabled and the Artifact Registry repo exists.
set -euo pipefail

: "${PROJECT_ID:?set PROJECT_ID (e.g. export PROJECT_ID=my-gcp-project)}"
REGION="${REGION:-us-central1}"
REPO="${REPO:-insider}"

gcloud config set project "$PROJECT_ID"

echo "Enabling required APIs..."
gcloud services enable \
  run.googleapis.com \
  artifactregistry.googleapis.com \
  cloudbuild.googleapis.com

echo "Ensuring Artifact Registry repo '${REPO}' exists in ${REGION}..."
gcloud artifacts repositories create "$REPO" \
  --repository-format=docker \
  --location="$REGION" \
  --description="Insider case study images" \
  2>/dev/null || echo "  (already exists)"

echo "Setup complete."
echo "  Project: ${PROJECT_ID}"
echo "  Region:  ${REGION}"
echo "  Repo:    ${REPO}"
echo
echo "Next: export DATABASE_URL=... and run ./deploy/cloudrun/deploy.sh"
