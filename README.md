# FantasyMapsWeb

Prototype Go/Gin web frontend for **Fantasy Maps**, a machine-learning experiment that detects gridlines on virtual-tabletop gaming maps. It lets a user upload a JPG, PNG, or GIF map, stores it in Google Cloud Storage, requests bounding-box predictions from a Vertex AI / Cloud Functions endpoint, and records metadata in Firestore.

> **Origin:** Extracted from [`telpirion/GoPractice`](https://github.com/telpirion/GoPractice) (`FantasyWeb/`, originally commit `7e07004`) along with the `testdata/index-1.json` and `testdata/index-2.json` map index fixtures.

## Status

This is an archived prototype kept as a standalone repo alongside `FantasyMaps`, `fantasy-maps-lib`, and `FantasyMapsML`. Before deploying it publicly again, please finish the items in **Before deploying** below.

## Configuration

Copy `.env.example` to `.env` (gitignored) and export the values you need. Google Cloud clients rely on Application Default Credentials (`gcloud auth application-default login` locally or a service account in Cloud Run).

- `ADDR`: Listen address (defaults to `127.0.0.1:8080`).
- `PROJECT_ID`, `GCS_BUCKET`, `GCS_FOLDER`, `FIRESTORE_COLLECTION`: Storage and Firestore targets.
- `PREDICTION_FUNCTION_URL` (HTTPS): Cloud Function endpoint used by `POST /submit-map`.
- `VERTEX_ENDPOINT`, `VERTEX_API_ENDPOINT`: Optional direct Vertex AI endpoint used by `GetOnlinePrediction`.
- `FIREBASE_*`: Public Firebase web config served to the browser at `GET /config.json`. When unset, the landing page displays a plain message instead of initializing FirebaseUI.

## Build and test

```bash
make vet
make test
make build
make run
```

Live Firestore, Cloud Storage, and Vertex AI tests skip automatically unless `RUN_INTEGRATION_TESTS=1` is set with valid credentials.

## What changed during extraction

- Switched `package fantasymapsweb` to `package main` and renamed `fantasymapsweb.go` to `main.go` so `go build .` produces a runnable binary.
- Replaced hardcoded Firebase web config, Cloud Function URL, Vertex endpoint, bucket name, and `os.Setenv` stubs with environment variables.
- Removed local disk writes under `./output/<filename>` (fixing a path traversal bug) and named Cloud Storage objects using the image's SHA-256 hex digest plus a validated extension.
- Added upload validation (10 MiB cap, extension allow-list, and `http.DetectContentType` magic-byte check), replaced `crypto/sha1` with `crypto/sha256`, replaced deprecated `io/ioutil`, added HTTP timeouts, and added default security headers (`nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy`, `Permissions-Policy`).
- Added offline unit tests in `main_test.go` and moved sample images/index JSON files into `testdata/`.

## Before deploying

1. **Verify Firebase ID tokens on the server:** `POST /submit-map` does not yet verify the caller's Firebase ID token server-side (sign-in only runs in the browser). Add auth middleware, CSRF protection if using cookie sessions, and rate limiting.
2. **Upgrade legacy dependencies:** `go.mod` still pins the original 2022 Go 1.17 / Gin `v1.7.7` / `cloud.google.com/go/*` versions. Update `go.mod` and run `go mod tidy` + vulnerability checks before shipping.
3. **Harden frontend CDN assets:** Bundle FirebaseUI and Bulma locally or add SRI hashes, then add a strict `Content-Security-Policy` header in `securityHeaders()`.
4. **Replace placeholder legal pages:** Update `html/privacy-policy.html` and `html/terms-of-service.html`.
5. **Audit `testdata/samples/`:** Confirm you have redistribution rights for the three sample battlemap images in `testdata/samples/` before pushing to a public repository.

## License

MIT -- see [LICENSE](LICENSE).
