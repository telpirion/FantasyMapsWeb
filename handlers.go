package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const maxUploadBytes = 25 << 20 // 25 MiB

// App bundles handlers and dependencies for the Fantasy Maps web server.
type App struct {
	cfg       Config
	store     MapStore
	predictor GridPredictor
	verifier  *FirebaseVerifier
}

func NewApp(cfg Config, store MapStore, predictor GridPredictor) *App {
	var verifier *FirebaseVerifier
	if cfg.AuthRequired() && cfg.FirebaseProjectID != "" {
		verifier = NewFirebaseVerifier(cfg.FirebaseProjectID, cfg.AllowedEmails)
	}
	return &App{
		cfg:       cfg,
		store:     store,
		predictor: predictor,
		verifier:  verifier,
	}
}

func (a *App) requireAuth(mode string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.cfg.AuthMode == "off" || a.verifier == nil {
			next(w, r)
			return
		}
		if mode == "read" && a.cfg.AuthMode != "all" {
			next(w, r)
			return
		}

		token := extractBearerToken(r)
		if token == "" {
			writeJSONError(w, http.StatusUnauthorized, "authentication required: please sign in with Google")
			return
		}
		user, err := a.verifier.VerifyIDToken(r.Context(), token)
		if err != nil {
			writeJSONError(w, http.StatusUnauthorized, "invalid or unauthorized session: "+err.Error())
			return
		}
		next(w, r.WithContext(withAuthUser(r.Context(), user)))
	}
}

func (a *App) canUserWrite(user *AuthUser) bool {
	if !a.cfg.ReadOnly {
		return true
	}
	if user == nil || !user.EmailVerified || user.Email == "" {
		return false
	}
	emailLower := strings.ToLower(strings.TrimSpace(user.Email))
	for _, allowed := range a.cfg.WriteAllowedEmails {
		if emailLower == allowed {
			return true
		}
	}
	return false
}

func (a *App) requireWritable(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.canUserWrite(authUserFromContext(r.Context())) {
			writeJSONError(
				w,
				http.StatusForbidden,
				"parsing new images and adding training data are restricted to authorized admins on this hosted deployment",
			)
			return
		}
		next(w, r)
	}
}

func (a *App) Routes() http.Handler {
	mux := http.NewServeMux()

	// Static assets
	mux.Handle("/styles/", http.StripPrefix("/styles/", http.FileServer(http.Dir("./styles"))))
	mux.Handle("/scripts/", http.StripPrefix("/scripts/", http.FileServer(http.Dir("./scripts"))))
	mux.Handle("/images/", http.StripPrefix("/images/", http.FileServer(http.Dir("./images"))))

	// Pages
	mux.HandleFunc("GET /{$}", a.serveHTML("./html/index.html"))
	mux.HandleFunc("GET /browse", a.serveHTML("./html/index.html"))
	mux.HandleFunc("GET /parse", a.serveHTML("./html/index.html"))
	mux.HandleFunc("GET /submit-map", a.serveHTML("./html/index.html"))
	mux.HandleFunc("GET /terms-of-service", a.serveHTML("./html/terms-of-service.html"))
	mux.HandleFunc("GET /privacy-policy", a.serveHTML("./html/privacy-policy.html"))

	// Health & config (always public so Cloud Run probes and the Firebase login screen can boot)
	mux.HandleFunc("GET /healthz", a.handleHealthz)
	mux.HandleFunc("GET /api/config", a.handleConfig)
	mux.HandleFunc("GET /api/me", a.requireAuth("write", a.handleMe))

	// Feature 1: Browse images with predicted gridlines
	mux.HandleFunc("GET /api/maps", a.requireAuth("read", a.handleListMaps))
	mux.HandleFunc("GET /api/maps/{id}", a.requireAuth("read", a.handleGetMap))
	mux.HandleFunc("GET /api/maps/{id}/image", a.requireAuth("read", a.handleGetMapImage))

	// Feature 2: Download VTT representation (JSON or .dd2vtt)
	mux.HandleFunc("GET /api/maps/{id}/vtt", a.requireAuth("read", a.handleDownloadVTT))

	// Feature 3: Parse uploaded image for gridlines
	mux.HandleFunc("POST /api/parse", a.requireAuth("write", a.requireWritable(a.handleParseImage)))
	mux.HandleFunc("POST /submit-map", a.requireAuth("write", a.requireWritable(a.handleParseImage)))

	// Feature 4: Manual gridline labeling -> training data document
	mux.HandleFunc("POST /api/maps/{id}/training-data", a.requireAuth("write", a.requireWritable(a.handleIncludeInTrainingData)))
	mux.HandleFunc("GET /api/maps/{id}/training-data", a.requireAuth("read", a.handleDownloadMapTrainingDoc))
	mux.HandleFunc("GET /api/training-data", a.requireAuth("read", a.handleListOrDownloadTrainingData))

	return loggingMiddleware(mux)
}

func (a *App) serveHTML(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeFile(w, r, path)
	}
}

func (a *App) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "ok",
		"storageMode":   a.store.Mode(),
		"predictorMode": a.predictor.Name(),
	})
}

func (a *App) handleConfig(w http.ResponseWriter, _ *http.Request) {
	resp := map[string]any{
		"storageMode":     a.store.Mode(),
		"predictorMode":   a.predictor.Name(),
		"authMode":        a.cfg.AuthMode,
		"readOnly":        a.cfg.ReadOnly,
		"firebaseEnabled": a.cfg.FirebaseEnabled(),
	}
	if a.cfg.FirebaseEnabled() {
		resp["firebase"] = map[string]string{
			"apiKey":     a.cfg.FirebaseAPIKey,
			"authDomain": a.cfg.FirebaseAuthDomain,
			"projectId":  a.cfg.FirebaseProjectID,
			"appId":      a.cfg.FirebaseAppID,
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *App) handleMe(w http.ResponseWriter, r *http.Request) {
	user := authUserFromContext(r.Context())
	if user == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": false,
			"canWrite":      !a.cfg.ReadOnly,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"uid":           user.UID,
		"email":         user.Email,
		"name":          user.Name,
		"canWrite":      a.canUserWrite(user),
	})
}

func (a *App) handleListMaps(w http.ResponseWriter, r *http.Request) {
	maps, err := a.store.ListMaps(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to list maps: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count": len(maps),
		"maps":  maps,
	})
}

func (a *App) handleGetMap(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m, err := a.store.GetMap(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrMapNotFound) {
			writeJSONError(w, http.StatusNotFound, "map not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (a *App) handleGetMapImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	data, contentType, err := a.store.GetImageBytes(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrMapNotFound) {
			writeJSONError(w, http.StatusNotFound, "map image not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(data)
}

func (a *App) handleDownloadVTT(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m, err := a.store.GetMap(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrMapNotFound) {
			writeJSONError(w, http.StatusNotFound, "map not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Allow optional fine-tuned grid overrides from the UI inspector.
	applyVTTOverrides(r, &m.VTT)

	baseStem := strings.TrimSuffix(filepath.Base(m.Filename), filepath.Ext(m.Filename))
	if baseStem == "" {
		baseStem = m.ID
	}

	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "dd2vtt" || format == "uvtt" {
		imgBytes, _, err := a.store.GetImageBytes(r.Context(), id)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "failed to load map image for dd2vtt: "+err.Error())
			return
		}
		uvtt := BuildUniversalVTT(*m, imgBytes)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.dd2vtt"`, baseStem))
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(uvtt)
		return
	}

	// Default: FantasyMaps VTT JSON format
	vttDoc := map[string]any{
		"id":           m.ID,
		"filename":     m.Filename,
		"imageWidth":   m.VTT.ImageWidth,
		"imageHeight":  m.VTT.ImageHeight,
		"cellWidth":    m.VTT.CellWidth,
		"cellHeight":   m.VTT.CellHeight,
		"cellOffsetX":  m.VTT.CellOffsetX,
		"cellOffsetY":  m.VTT.CellOffsetY,
		"cellsOffsetX": m.VTT.CellOffsetX,
		"cellsOffsetY": m.VTT.CellOffsetY,
		"columns":      m.VTT.Columns,
		"rows":         m.VTT.Rows,
		"gcsUri":       m.GcsURI,
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.vtt.json"`, baseStem))
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(vttDoc)
}

func (a *App) handleParseImage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error())
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		file, header, err = r.FormFile("file-upload")
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "missing uploaded image file ('file' or 'file-upload')")
			return
		}
	}
	defer file.Close()

	imgBytes, err := io.ReadAll(file)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to read uploaded file: "+err.Error())
		return
	}
	if len(imgBytes) == 0 {
		writeJSONError(w, http.StatusBadRequest, "uploaded image file is empty")
		return
	}

	filename := strings.TrimSpace(r.FormValue("file-name"))
	if filename == "" {
		filename = header.Filename
	}
	filename = sanitizeFilename(filename)
	if filename == "" {
		filename = fmt.Sprintf("map_%d.jpg", time.Now().Unix())
	}

	pred, err := a.predictor.Predict(r.Context(), imgBytes, filename)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "gridline detection failed: "+err.Error())
		return
	}

	userID := strings.TrimSpace(r.FormValue("user-id"))
	if user := authUserFromContext(r.Context()); user != nil && user.Email != "" {
		userID = user.Email
	}

	docID := GetDocumentID(imgBytes)
	record := FantasyMap{
		ID:              docID,
		Filename:        filename,
		Title:           humanTitleFromFilename(filename),
		Source:          "User-Submitted",
		Backend:         pred.Backend,
		UserID:          userID,
		VTT:             pred.VTT,
		PredictedBBoxes: pred.Boxes,
		CreatedAt:       time.Now().UTC(),
	}

	saveParam := strings.ToLower(strings.TrimSpace(r.FormValue("save")))
	if saveParam == "" || saveParam == "true" || saveParam == "1" {
		saved, err := a.store.SaveMap(r.Context(), record, imgBytes)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "failed to store map: "+err.Error())
			return
		}
		record = *saved
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"map": record,
	})
}

type includeTrainingRequest struct {
	VTT            VTTMetadata `json:"vtt"`
	AnnotationMode string      `json:"annotationMode"`
	IncludeEdges   bool        `json:"includeEdges"`
}

func (a *App) handleIncludeInTrainingData(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m, err := a.store.GetMap(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrMapNotFound) {
			writeJSONError(w, http.StatusNotFound, "map not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var req includeTrainingRequest
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "invalid JSON payload: "+err.Error())
			return
		}
	}

	vtt := m.VTT
	if req.VTT.CellWidth > 0 {
		vtt.CellWidth = req.VTT.CellWidth
	}
	if req.VTT.CellHeight > 0 {
		vtt.CellHeight = req.VTT.CellHeight
	}
	if req.VTT.CellOffsetX >= 0 {
		vtt.CellOffsetX = req.VTT.CellOffsetX
	}
	if req.VTT.CellOffsetY >= 0 {
		vtt.CellOffsetY = req.VTT.CellOffsetY
	}
	if vtt.CellWidth < 4 || vtt.CellHeight < 4 {
		writeJSONError(w, http.StatusBadRequest, "cellWidth and cellHeight must be at least 4 pixels")
		return
	}

	vtt.Columns = maxInt(1, int(math.Round(float64(vtt.ImageWidth-vtt.CellOffsetX)/float64(vtt.CellWidth))))
	vtt.Rows = maxInt(1, int(math.Round(float64(vtt.ImageHeight-vtt.CellOffsetY)/float64(vtt.CellHeight))))

	mode := strings.ToLower(strings.TrimSpace(req.AnnotationMode))
	if mode != "lines" {
		mode = "cell"
	}

	anns, needsSharding := BuildTrainingAnnotations(vtt, mode, req.IncludeEdges)
	if len(anns) == 0 {
		writeJSONError(w, http.StatusBadRequest, "grid dimensions produced 0 bounding boxes; adjust cell size or enable includeEdges")
		return
	}

	now := time.Now().UTC()
	doc := TrainingDocument{
		ID:                     m.ID,
		Filename:               m.Filename,
		ImageGcsURI:            m.GcsURI,
		AnnotationMode:         mode,
		NeedsSharding:          needsSharding,
		VTT:                    vtt,
		BoundingBoxAnnotations: anns,
		IncludedAt:             now,
	}

	m.VTT = vtt
	m.Source = "TrainingData"
	m.IncludedInTraining = true
	m.ManuallyLabeled = true
	m.NeedsSharding = needsSharding
	m.AnnotationMode = mode
	m.TrainingBBoxCount = len(anns)
	m.TrainingUpdatedAt = &now
	m.PredictedBBoxes = synthesizeBoxesFromVTT(vtt, 1.0)

	savedMap, err := a.store.SaveTrainingDocument(r.Context(), doc, *m)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to save training document: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"map":              savedMap,
		"trainingDocument": doc,
		"vertexJsonlRow":   doc.VertexRow(),
	})
}

func (a *App) handleDownloadMapTrainingDoc(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	doc, err := a.store.GetTrainingDocument(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrMapNotFound) {
			writeJSONError(w, http.StatusNotFound, "training document not found for this map")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	baseStem := strings.TrimSuffix(filepath.Base(doc.Filename), filepath.Ext(doc.Filename))
	if baseStem == "" {
		baseStem = doc.ID
	}

	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "json" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.training.json"`, baseStem))
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(doc)
		return
	}

	// Default: single-line Vertex AI JSONL row
	w.Header().Set("Content-Type", "application/jsonl; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.training.jsonl"`, baseStem))
	rowBytes, _ := json.Marshal(doc.VertexRow())
	_, _ = w.Write(append(rowBytes, '\n'))
}

func (a *App) handleListOrDownloadTrainingData(w http.ResponseWriter, r *http.Request) {
	docs, err := a.store.ListTrainingDocuments(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to list training documents: "+err.Error())
		return
	}

	download := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("download")))
	if download == "jsonl" {
		w.Header().Set("Content-Type", "application/jsonl; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="fantasy_maps_training_manifest.jsonl"`)
		for _, d := range docs {
			rowBytes, _ := json.Marshal(d.VertexRow())
			_, _ = w.Write(append(rowBytes, '\n'))
		}
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"count":     len(docs),
		"documents": docs,
	})
}

func applyVTTOverrides(r *http.Request, vtt *VTTMetadata) {
	q := r.URL.Query()
	if v, err := strconv.Atoi(q.Get("cellWidth")); err == nil && v >= 4 && v <= 2000 {
		vtt.CellWidth = v
	}
	if v, err := strconv.Atoi(q.Get("cellHeight")); err == nil && v >= 4 && v <= 2000 {
		vtt.CellHeight = v
	}
	if v, err := strconv.Atoi(q.Get("cellOffsetX")); err == nil && v >= 0 && v < 2000 {
		vtt.CellOffsetX = v
	}
	if v, err := strconv.Atoi(q.Get("cellOffsetY")); err == nil && v >= 0 && v < 2000 {
		vtt.CellOffsetY = v
	}
	if vtt.CellWidth > 0 && vtt.ImageWidth > 0 {
		vtt.Columns = maxInt(1, int(math.Round(float64(vtt.ImageWidth-vtt.CellOffsetX)/float64(vtt.CellWidth))))
	}
	if vtt.CellHeight > 0 && vtt.ImageHeight > 0 {
		vtt.Rows = maxInt(1, int(math.Round(float64(vtt.ImageHeight-vtt.CellOffsetY)/float64(vtt.CellHeight))))
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s (%s)", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
	})
}
