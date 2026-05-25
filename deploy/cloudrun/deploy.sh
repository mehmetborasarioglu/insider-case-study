#!/usr/bin/env bash
# Build the image with Cloud Build, push to Artifact Registry, deploy to
# Cloud Run. Requires `gcloud auth login` and ./setup.sh having been run.
set -euo pipefail

: "${PROJECT_ID:?set PROJECT_ID}"
: "${DATABASE_URL:?set DATABASE_URL (Postgres connection string for the prod DB, e.g. Neon)}"
REGION="${REGION:-us-central1}"
SERVICE="${SERVICE:-insider-api}"
REPO="${REPO:-insider}"
PREDICTOR_PAIR="${PREDICTOR_PAIR:-dixoncoles-montecarlo}"

TAG="$(git rev-parse --short HEAD 2>/dev/null || date -u +%Y%m%d-%H%M%S)"
IMAGE="${REGION}-docker.pkg.dev/${PROJECT_ID}/${REPO}/api:${TAG}"

echo "Building and pushing image: ${IMAGE}"
gcloud builds submit \
  --config cloudbuild.yaml \
  --substitutions "_IMAGE=${IMAGE}" \
  --project "$PROJECT_ID" \
  .

echo "Deploying to Cloud Run service: ${SERVICE}"
gcloud run deploy "$SERVICE" \
  --image="$IMAGE" \
  --project="$PROJECT_ID" \
  --region="$REGION" \
  --platform=managed \
  --allow-unauthenticated \
  --port=8080 \
  --min-instances=0 \
  --max-instances=1 \
  --memory=256Mi \
  --cpu=1 \
  --timeout=60s \
  --set-env-vars="DATABASE_URL=${DATABASE_URL},PREDICTOR_PAIR=${PREDICTOR_PAIR}"

URL="$(gcloud run services describe "$SERVICE" --region="$REGION" --format='value(status.url)')"
echo
echo "Deployed: ${URL}"
echo "Try:  curl ${URL}/health"
