# Fantasy Maps Web

A deployable Go web application for browsing tabletop battlemaps with predicted gridlines overlaid, parsing uploaded images for gridlines, and downloading VTT-ready map files (`.vtt.json` and Universal VTT `.dd2vtt`).

## Features

- **Browse Images**: Displays all stored map images with interactive predicted gridlines overlaid on an HTML5 canvas, search filtering, grid/bbox toggle, and live cell-size/offset nudging.
- **Download VTT File**: Downloads either Fantasy Maps VTT JSON (`.vtt.json`) or Universal VTT (`.dd2vtt` for FoundryVTT / Roll20 / Owlbear Rodeo) with any fine-tuned grid adjustments applied.
- **Parse Image**: Drag-and-drop upload that analyzes an image for gridlines (using Vertex AI, the local Apple Silicon Hugging Face DETR/RT-DETR inference server, or the built-in Go grid detector), previews the detected grid immediately, and saves it to storage.
- **Manual Grid Labeling & Training Data Export**: Draw a `1x1`–`4x4` calibration box or drag the grid origin directly on any map canvas, choose `cell` or `vline`/`hline` annotations, and click **Include Image in Training Data** to generate and store a Vertex AI JSONL / Firestore training document (`POST /api/maps/{id}/training-data`, `GET /api/training-data?download=jsonl`).

## Running Locally

```bash
# Default local mode (serves ./output, uses built-in gridline detector)
go run .

# Point at FantasyMaps/images and the Apple Silicon offline HF DETR server
LOCAL_DATA_DIR=../../FantasyMaps/images \
OFFLINE_PREDICT_URL=http://127.0.0.1:8081/predict \
go run .
```

Open `http://127.0.0.1:8080`.

## Deploying to Google Cloud Run (with Firebase Auth)

```bash
gcloud run deploy fantasy-maps-web \
  --source . \
  --region us-central1 \
  --min-instances 0 \
  --max-instances 2 \
  --memory 512Mi \
  --allow-unauthenticated \
  --set-env-vars "STORAGE_MODE=gcp,GCP_PROJECT=YOUR_PROJECT_ID,GCS_BUCKET=YOUR_BUCKET,FIRESTORE_COLLECTION=FantasyMaps,PREDICTOR_MODE=builtin,AUTH_MODE=all,ALLOWED_EMAILS=you@example.com,FIREBASE_API_KEY=YOUR_API_KEY,FIREBASE_AUTH_DOMAIN=YOUR_PROJECT.firebaseapp.com,FIREBASE_PROJECT_ID=YOUR_PROJECT_ID,FIREBASE_APP_ID=YOUR_APP_ID"
```

## Configuration (Environment Variables)

| Variable | Default | Description |
|---|---|---|
| `PORT` | `8080` | HTTP port |
| `BIND_ADDR` | `127.0.0.1` (`0.0.0.0` on Cloud Run) | Bind interface |
| `STORAGE_MODE` | `auto` (`gcp` if `GCP_PROJECT`+`GCS_BUCKET` set, else `local`) | `local` or `gcp` |
| `LOCAL_DATA_DIR` | `./output` | Directory of maps in local mode |
| `PREDICTOR_MODE` | `auto` | `builtin`, `http`, or `vertex` |
| `OFFLINE_PREDICT_URL` | *(empty)* | URL of local HF DETR/RT-DETR server (e.g. `http://127.0.0.1:8081/predict`) |
| `GCP_PROJECT` | *(empty)* | Google Cloud Project ID |
| `GCP_REGION` | `us-central1` | Vertex AI region |
| `GCS_BUCKET` | *(empty)* | Cloud Storage bucket name |
| `GCS_PREFIX` | `UserSubmitted` | Prefix for uploaded images in GCS |
| `FIRESTORE_COLLECTION` | `FantasyMaps` | Firestore collection name |
| `VERTEX_ENDPOINT_ID` | *(empty)* | Vertex AI Endpoint ID |
| `AUTH_MODE` | `auto` (`writes` if Firebase configured, else `off`) | `off`, `writes` (public browse, auth for upload/training), or `all` (full login gate) |
| `READ_ONLY` | `false` | When `true`, disables `POST /api/parse` and `POST /api/maps/{id}/training-data` (`403`) for non-admin users |
| `WRITE_ALLOWED_EMAILS` | *(empty)* | Comma-separated verified admin emails allowed to parse images & add training data even when `READ_ONLY=true` |
| `ALLOWED_EMAILS` | *(empty — any verified Google user)* | Comma-separated allowlist of authorized email addresses |
| `FIREBASE_API_KEY`, `FIREBASE_AUTH_DOMAIN`, `FIREBASE_PROJECT_ID`, `FIREBASE_APP_ID` | *(empty)* | Firebase Web App config (enables Google Sign-In & server-side RS256 token verification) |
