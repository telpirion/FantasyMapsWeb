package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeSyntheticGridJPEG(t *testing.T, cols, rows, cellPx int) []byte {
	t.Helper()
	w, h := cols*cellPx, rows*cellPx
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 225, G: 215, B: 195, A: 255}
	line := color.RGBA{R: 25, G: 25, B: 25, A: 255}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, bg)
		}
	}
	for c := 0; c <= cols; c++ {
		x0 := c * cellPx
		if x0 >= w {
			x0 = w - 1
		}
		for dx := -1; dx <= 1; dx++ {
			x := x0 + dx
			if x >= 0 && x < w {
				for y := 0; y < h; y++ {
					img.Set(x, y, line)
				}
			}
		}
	}
	for r := 0; r <= rows; r++ {
		y0 := r * cellPx
		if y0 >= h {
			y0 = h - 1
		}
		for dy := -1; dy <= 1; dy++ {
			y := y0 + dy
			if y >= 0 && y < h {
				for x := 0; x < w; x++ {
					img.Set(x, y, line)
				}
			}
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatalf("encode synthetic jpeg: %v", err)
	}
	return buf.Bytes()
}

func TestBuiltinGridDetector(t *testing.T) {
	raw := makeSyntheticGridJPEG(t, 10, 8, 48)
	res, err := DetectGridBuiltin(raw, "unlabeled_map.jpg")
	if err != nil {
		t.Fatalf("DetectGridBuiltin failed: %v", err)
	}
	if res.VTT.ImageWidth != 480 || res.VTT.ImageHeight != 384 {
		t.Fatalf("unexpected image dimensions: %+v", res.VTT)
	}
	if res.VTT.CellWidth < 46 || res.VTT.CellWidth > 50 {
		t.Errorf("expected cellWidth ~48, got %d", res.VTT.CellWidth)
	}
	if res.VTT.CellHeight < 46 || res.VTT.CellHeight > 50 {
		t.Errorf("expected cellHeight ~48, got %d", res.VTT.CellHeight)
	}
	if len(res.Boxes) == 0 {
		t.Errorf("expected predicted boxes to be populated")
	}
}

func TestFilenameDimsHintAndSwapCorrection(t *testing.T) {
	// Swapped 80x25 on 1600x5120 should auto-correct to 25x80
	cols, rows, ok := parseDimsHint("ancient_forest.80x25.jpg", 1600, 5120)
	if !ok {
		t.Fatalf("expected dims hint to parse")
	}
	if cols != 25 || rows != 80 {
		t.Errorf("expected swapped dims (25, 80), got (%d, %d)", cols, rows)
	}
}

func TestBrowseParseAndDownloadVTTAPI(t *testing.T) {
	tmpDir := t.TempDir()
	seedBytes := makeSyntheticGridJPEG(t, 12, 10, 40)
	if err := os.WriteFile(filepath.Join(tmpDir, "tavern_floor.12x10.jpg"), seedBytes, 0o644); err != nil {
		t.Fatalf("seed map write: %v", err)
	}

	cfg := Config{StorageMode: "local", PredictorMode: "builtin", LocalDataDir: tmpDir}
	predictor := NewGridPredictor(cfg)
	store, err := NewLocalMapStore(tmpDir, predictor)
	if err != nil {
		t.Fatalf("NewLocalMapStore failed: %v", err)
	}
	handler := NewApp(cfg, store, predictor).Routes()

	// 1. Browse Images: GET /api/maps
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/maps", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/maps status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Count int          `json:"count"`
		Maps  []FantasyMap `json:"maps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if listResp.Count != 1 {
		t.Fatalf("expected 1 seeded map, got %d", listResp.Count)
	}
	firstMap := listResp.Maps[0]
	if firstMap.VTT.CellWidth != 40 || firstMap.VTT.Columns != 12 || firstMap.VTT.Rows != 10 {
		t.Errorf("unexpected VTT on seeded map: %+v", firstMap.VTT)
	}

	// 2. Download VTT JSON: GET /api/maps/{id}/vtt
	vttReq := httptest.NewRequest(http.MethodGet, "/api/maps/"+firstMap.ID+"/vtt?cellOffsetX=5", nil)
	vttRec := httptest.NewRecorder()
	handler.ServeHTTP(vttRec, vttReq)
	if vttRec.Code != http.StatusOK {
		t.Fatalf("GET /vtt status=%d body=%s", vttRec.Code, vttRec.Body.String())
	}
	if cd := vttRec.Header().Get("Content-Disposition"); !strings.Contains(cd, ".vtt.json") {
		t.Errorf("expected attachment filename .vtt.json, got %q", cd)
	}
	var vttDoc map[string]any
	if err := json.Unmarshal(vttRec.Body.Bytes(), &vttDoc); err != nil {
		t.Fatalf("decode vtt json: %v", err)
	}
	if int(vttDoc["cellOffsetX"].(float64)) != 5 {
		t.Errorf("expected cellOffsetX override=5, got %v", vttDoc["cellOffsetX"])
	}

	// 3. Download Universal VTT (.dd2vtt): GET /api/maps/{id}/vtt?format=dd2vtt
	uvttReq := httptest.NewRequest(http.MethodGet, "/api/maps/"+firstMap.ID+"/vtt?format=dd2vtt", nil)
	uvttRec := httptest.NewRecorder()
	handler.ServeHTTP(uvttRec, uvttReq)
	if uvttRec.Code != http.StatusOK {
		t.Fatalf("GET /vtt?format=dd2vtt status=%d", uvttRec.Code)
	}
	if cd := uvttRec.Header().Get("Content-Disposition"); !strings.Contains(cd, ".dd2vtt") {
		t.Errorf("expected attachment filename .dd2vtt, got %q", cd)
	}
	var uvtt UniversalVTT
	if err := json.Unmarshal(uvttRec.Body.Bytes(), &uvtt); err != nil {
		t.Fatalf("decode dd2vtt: %v", err)
	}
	if uvtt.Resolution.PixelsPerGrid != 40 || uvtt.Image == "" {
		t.Errorf("unexpected dd2vtt payload: ppg=%d hasImage=%v", uvtt.Resolution.PixelsPerGrid, uvtt.Image != "")
	}

	// 4. Parse Image: POST /api/parse
	uploadBytes := makeSyntheticGridJPEG(t, 8, 8, 52)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "uploaded_crypt.jpg")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = part.Write(uploadBytes)
	_ = mw.Close()

	parseReq := httptest.NewRequest(http.MethodPost, "/api/parse", &body)
	parseReq.Header.Set("Content-Type", mw.FormDataContentType())
	parseRec := httptest.NewRecorder()
	handler.ServeHTTP(parseRec, parseReq)
	if parseRec.Code != http.StatusOK {
		t.Fatalf("POST /api/parse status=%d body=%s", parseRec.Code, parseRec.Body.String())
	}

	var parseResp struct {
		Map FantasyMap `json:"map"`
	}
	if err := json.Unmarshal(parseRec.Body.Bytes(), &parseResp); err != nil {
		t.Fatalf("decode parse response: %v", err)
	}
	if parseResp.Map.ID == "" || parseResp.Map.VTT.CellWidth < 50 || parseResp.Map.VTT.CellWidth > 54 {
		t.Errorf("unexpected parsed map result: %+v", parseResp.Map.VTT)
	}

	// Confirm the newly parsed image is now browsable and its image bytes are served
	imgRec := httptest.NewRecorder()
	handler.ServeHTTP(imgRec, httptest.NewRequest(http.MethodGet, "/api/maps/"+parseResp.Map.ID+"/image", nil))
	if imgRec.Code != http.StatusOK || len(imgRec.Body.Bytes()) == 0 {
		t.Fatalf("expected stored image bytes for parsed map, got status=%d len=%d", imgRec.Code, imgRec.Body.Len())
	}
}

func TestHTTPPredictorIntegration(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"backend":      "hf-detr (mps)",
			"bboxes":       [][]float64{{0.1, 0.2, 0.1, 0.2}},
			"confidences":  []float64{0.91},
			"displayNames": []string{"cell"},
			"vtt": map[string]any{
				"imageWidth":  500,
				"imageHeight": 500,
				"cellWidth":   50,
				"cellHeight":  50,
				"cellOffsetX": 0,
				"cellOffsetY": 0,
				"columns":     10,
				"rows":        10,
			},
		})
	}))
	defer mockServer.Close()

	pred := &HTTPPredictor{URL: mockServer.URL}
	raw := makeSyntheticGridJPEG(t, 10, 10, 50)
	res, err := pred.Predict(t.Context(), raw, "mock.jpg")
	if err != nil {
		t.Fatalf("HTTPPredictor failed: %v", err)
	}
	if res.Backend != "hf-detr (mps)" || res.VTT.CellWidth != 50 || len(res.Boxes) != 1 {
		t.Errorf("unexpected HTTPPredictor result: %+v", res)
	}
}

func TestManualGridLabelingToTrainingDocument(t *testing.T) {
	tmpDir := t.TempDir()
	seedBytes := makeSyntheticGridJPEG(t, 12, 10, 40)
	if err := os.WriteFile(filepath.Join(tmpDir, "crypt_hall.jpg"), seedBytes, 0o644); err != nil {
		t.Fatalf("seed map write: %v", err)
	}

	cfg := Config{StorageMode: "local", PredictorMode: "builtin", LocalDataDir: tmpDir}
	predictor := NewGridPredictor(cfg)
	store, err := NewLocalMapStore(tmpDir, predictor)
	if err != nil {
		t.Fatalf("NewLocalMapStore failed: %v", err)
	}
	handler := NewApp(cfg, store, predictor).Routes()

	maps, err := store.ListMaps(t.Context())
	if err != nil || len(maps) != 1 {
		t.Fatalf("expected 1 map, got %d (err=%v)", len(maps), err)
	}
	mapID := maps[0].ID

	// Manually label gridlines and include in training data (cell mode)
	body := `{"vtt":{"cellWidth":40,"cellHeight":40,"cellOffsetX":2,"cellOffsetY":3},"annotationMode":"cell","includeEdges":false}`
	req := httptest.NewRequest(http.MethodPost, "/api/maps/"+mapID+"/training-data", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /training-data status=%d body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Map              FantasyMap        `json:"map"`
		TrainingDocument TrainingDocument  `json:"trainingDocument"`
		VertexRow        VertexTrainingRow `json:"vertexJsonlRow"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode training-data response: %v", err)
	}
	if !resp.Map.IncludedInTraining || !resp.Map.ManuallyLabeled {
		t.Errorf("expected map flagged as includedInTraining & manuallyLabeled, got %+v", resp.Map)
	}
	// 12x10 without outer edges = 10x8 = 80 cell annotations
	if len(resp.TrainingDocument.BoundingBoxAnnotations) != 80 {
		t.Errorf("expected 80 cell bboxes, got %d", len(resp.TrainingDocument.BoundingBoxAnnotations))
	}
	if resp.TrainingDocument.NeedsSharding {
		t.Errorf("expected needsSharding=false for 12x10 grid")
	}

	// Verify local manifest file was persisted cleanly as valid JSONL
	manifestBytes, err := os.ReadFile(filepath.Join(tmpDir, "training_manifest.jsonl"))
	if err != nil {
		t.Fatalf("read training_manifest.jsonl: %v", err)
	}
	var row VertexTrainingRow
	if err := json.Unmarshal(bytes.TrimSpace(manifestBytes), &row); err != nil {
		t.Fatalf("manifest JSONL invalid: %v", err)
	}
	if len(row.BoundingBoxAnnotations) != 80 {
		t.Errorf("expected 80 boxes in JSONL manifest, got %d", len(row.BoundingBoxAnnotations))
	}

	// Download single map training JSONL via GET /api/maps/{id}/training-data
	dlRec := httptest.NewRecorder()
	handler.ServeHTTP(dlRec, httptest.NewRequest(http.MethodGet, "/api/maps/"+mapID+"/training-data", nil))
	if dlRec.Code != http.StatusOK {
		t.Fatalf("GET single training doc status=%d", dlRec.Code)
	}
	if cd := dlRec.Header().Get("Content-Disposition"); !strings.Contains(cd, ".training.jsonl") {
		t.Errorf("expected .training.jsonl attachment, got %q", cd)
	}

	// Download full combined JSONL manifest via GET /api/training-data?download=jsonl
	allRec := httptest.NewRecorder()
	handler.ServeHTTP(allRec, httptest.NewRequest(http.MethodGet, "/api/training-data?download=jsonl", nil))
	if allRec.Code != http.StatusOK || !strings.Contains(allRec.Body.String(), `"boundingBoxAnnotations"`) {
		t.Fatalf("GET combined training manifest failed: status=%d", allRec.Code)
	}

	// Verify lines mode annotations and sharding detection on large maps
	lineAnns, _ := BuildTrainingAnnotations(VTTMetadata{
		ImageWidth: 400, ImageHeight: 300, CellWidth: 40, CellHeight: 50, Columns: 10, Rows: 6,
	}, "lines", false)
	// 9 vlines + 5 hlines = 14
	if len(lineAnns) != 14 {
		t.Errorf("expected 14 line annotations (9 vline + 5 hline), got %d", len(lineAnns))
	}
	_, bigNeedsShard := BuildTrainingAnnotations(VTTMetadata{
		ImageWidth: 3000, ImageHeight: 3000, CellWidth: 100, CellHeight: 100, Columns: 30, Rows: 30,
	}, "cell", false)
	if !bigNeedsShard {
		t.Errorf("expected needsSharding=true for 30x30 (900 cells) map")
	}
}
