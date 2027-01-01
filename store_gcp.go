package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"cloud.google.com/go/firestore"
	"cloud.google.com/go/storage"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// GCPMapStore persists map images in Google Cloud Storage and metadata in Firestore.
type GCPMapStore struct {
	projectID  string
	bucketName string
	prefix     string
	collection string
	fsClient   *firestore.Client
	gcsClient  *storage.Client
}

func NewGCPMapStore(ctx context.Context, cfg Config) (*GCPMapStore, error) {
	if cfg.GCPProject == "" || cfg.GCSBucket == "" {
		return nil, fmt.Errorf("GCP mode requires GCP_PROJECT and GCS_BUCKET")
	}
	dbID := cfg.FirestoreDatabase
	if dbID == "" {
		dbID = "(default)"
	}
	fsClient, err := firestore.NewClientWithDatabase(ctx, cfg.GCPProject, dbID)
	if err != nil {
		return nil, fmt.Errorf("create firestore client (db=%s): %w", dbID, err)
	}
	gcsClient, err := storage.NewClient(ctx)
	if err != nil {
		fsClient.Close()
		return nil, fmt.Errorf("create storage client: %w", err)
	}
	return &GCPMapStore{
		projectID:  cfg.GCPProject,
		bucketName: cfg.GCSBucket,
		prefix:     strings.Trim(cfg.GCSPrefix, "/"),
		collection: cfg.FirestoreCollection,
		fsClient:   fsClient,
		gcsClient:  gcsClient,
	}, nil
}

func (g *GCPMapStore) Mode() string { return "gcp" }

func (g *GCPMapStore) Close() {
	if g.fsClient != nil {
		_ = g.fsClient.Close()
	}
	if g.gcsClient != nil {
		_ = g.gcsClient.Close()
	}
}

func (g *GCPMapStore) ListMaps(ctx context.Context) ([]FantasyMap, error) {
	iter := g.fsClient.Collection(g.collection).Documents(ctx)
	defer iter.Stop()

	var maps []FantasyMap
	for {
		snap, err := iter.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("iterate firestore collection: %w", err)
		}
		m := docToFantasyMap(snap.Ref.ID, snap.Data())
		if m.GcsURI == "" {
			continue
		}
		maps = append(maps, m)
	}

	sort.Slice(maps, func(i, j int) bool {
		return maps[i].CreatedAt.After(maps[j].CreatedAt)
	})
	return maps, nil
}

func (g *GCPMapStore) GetMap(ctx context.Context, id string) (*FantasyMap, error) {
	snap, err := g.fsClient.Collection(g.collection).Doc(id).Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, ErrMapNotFound
		}
		return nil, err
	}
	m := docToFantasyMap(snap.Ref.ID, snap.Data())
	return &m, nil
}

func (g *GCPMapStore) GetImageBytes(ctx context.Context, id string) ([]byte, string, error) {
	m, err := g.GetMap(ctx, id)
	if err != nil {
		return nil, "", err
	}
	bucketName, objPath, err := parseGCSURI(m.GcsURI)
	if err != nil {
		return nil, "", err
	}
	reader, err := g.gcsClient.Bucket(bucketName).Object(objPath).NewReader(ctx)
	if err != nil {
		return nil, "", err
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, "", err
	}
	contentType := reader.Attrs.ContentType
	if contentType == "" {
		contentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(objPath)))
	}
	if contentType == "" {
		contentType = "image/jpeg"
	}
	return data, contentType, nil
}

func (g *GCPMapStore) SaveMap(ctx context.Context, m FantasyMap, imgBytes []byte) (*FantasyMap, error) {
	if m.ID == "" {
		m.ID = GetDocumentID(imgBytes)
	}
	m.Filename = sanitizeFilename(m.Filename)
	if m.Filename == "" {
		m.Filename = m.ID + ".jpg"
	}
	if m.Title == "" {
		m.Title = humanTitleFromFilename(m.Filename)
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}

	objName := m.Filename
	if g.prefix != "" {
		objName = g.prefix + "/" + m.Filename
	}

	w := g.gcsClient.Bucket(g.bucketName).Object(objName).NewWriter(ctx)
	w.ContentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(m.Filename)))
	if w.ContentType == "" {
		w.ContentType = "image/jpeg"
	}
	if _, err := w.Write(imgBytes); err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("upload to GCS: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("finalize GCS upload: %w", err)
	}

	m.GcsURI = fmt.Sprintf("gs://%s/%s", g.bucketName, objName)
	m.ImageURL = fmt.Sprintf("/api/maps/%s/image", m.ID)

	docData := map[string]any{
		"uid":             m.ID,
		"filename":        m.Filename,
		"title":           m.Title,
		"gcs_uri":         m.GcsURI,
		"gcsURI":          m.GcsURI,
		"source":          m.Source,
		"backend":         m.Backend,
		"userID":          m.UserID,
		"vtt":             m.VTT,
		"predictedBBoxes": m.PredictedBBoxes,
		"is_usable":       true,
		"createdAt":       m.CreatedAt,
	}

	if _, err := g.fsClient.Collection(g.collection).Doc(m.ID).Set(ctx, docData); err != nil {
		return nil, fmt.Errorf("upsert firestore document: %w", err)
	}
	return &m, nil
}

func (g *GCPMapStore) SaveTrainingDocument(ctx context.Context, doc TrainingDocument, updatedMap FantasyMap) (*FantasyMap, error) {
	if doc.ImageGcsURI == "" {
		doc.ImageGcsURI = updatedMap.GcsURI
	}

	// Update Firestore map document so Vertex AI training_pipeline.py picks it up directly.
	updateData := map[string]any{
		"uid":                updatedMap.ID,
		"filename":           updatedMap.Filename,
		"title":              updatedMap.Title,
		"gcs_uri":            updatedMap.GcsURI,
		"gcsURI":             updatedMap.GcsURI,
		"source":             "TrainingData",
		"is_usable":          true,
		"manuallyLabeled":    true,
		"includedInTraining": true,
		"needs_sharding":     doc.NeedsSharding,
		"annotationMode":     doc.AnnotationMode,
		"width":              updatedMap.VTT.ImageWidth,
		"height":             updatedMap.VTT.ImageHeight,
		"columns":            updatedMap.VTT.Columns,
		"rows":               updatedMap.VTT.Rows,
		"cell_width":         updatedMap.VTT.CellWidth,
		"cell_height":        updatedMap.VTT.CellHeight,
		"cell_offset_x":      updatedMap.VTT.CellOffsetX,
		"cell_offset_y":      updatedMap.VTT.CellOffsetY,
		"vtt":                updatedMap.VTT,
		"bboxes":             doc.BoundingBoxAnnotations,
		"trainingBBoxCount":  len(doc.BoundingBoxAnnotations),
		"trainingUpdatedAt":  doc.IncludedAt,
	}
	if _, err := g.fsClient.Collection(g.collection).Doc(updatedMap.ID).Set(ctx, updateData, firestore.MergeAll); err != nil {
		return nil, fmt.Errorf("update firestore training record: %w", err)
	}

	// Persist individual training document JSON to GCS under TrainingData/documents/<id>.json
	docBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	docObj := fmt.Sprintf("TrainingData/documents/%s.json", doc.ID)
	w := g.gcsClient.Bucket(g.bucketName).Object(docObj).NewWriter(ctx)
	w.ContentType = "application/json"
	if _, err := w.Write(docBytes); err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("write GCS training doc: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("close GCS training doc: %w", err)
	}

	// Rebuild TrainingData/manual_training_manifest.jsonl from all included training records
	allDocs, err := g.ListTrainingDocuments(ctx)
	if err == nil && len(allDocs) > 0 {
		var lines []string
		for _, d := range allDocs {
			if rowBytes, mErr := json.Marshal(d.VertexRow()); mErr == nil {
				lines = append(lines, string(rowBytes))
			}
		}
		mw := g.gcsClient.Bucket(g.bucketName).Object("TrainingData/manual_training_manifest.jsonl").NewWriter(ctx)
		mw.ContentType = "application/jsonl"
		_, _ = mw.Write([]byte(strings.Join(lines, "\n") + "\n"))
		_ = mw.Close()
	}

	updatedMap.ImageURL = fmt.Sprintf("/api/maps/%s/image", updatedMap.ID)
	return &updatedMap, nil
}

func (g *GCPMapStore) GetTrainingDocument(ctx context.Context, id string) (*TrainingDocument, error) {
	docObj := fmt.Sprintf("TrainingData/documents/%s.json", id)
	reader, err := g.gcsClient.Bucket(g.bucketName).Object(docObj).NewReader(ctx)
	if err != nil {
		return nil, ErrMapNotFound
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	var doc TrainingDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

func (g *GCPMapStore) ListTrainingDocuments(ctx context.Context) ([]TrainingDocument, error) {
	iter := g.fsClient.Collection(g.collection).Where("includedInTraining", "==", true).Documents(ctx)
	defer iter.Stop()

	var docs []TrainingDocument
	for {
		snap, err := iter.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, err
		}
		m := docToFantasyMap(snap.Ref.ID, snap.Data())
		mode := m.AnnotationMode
		if mode == "" {
			mode = "cell"
		}
		anns, needsShard := BuildTrainingAnnotations(m.VTT, mode, false)
		incAt := m.CreatedAt
		if m.TrainingUpdatedAt != nil {
			incAt = *m.TrainingUpdatedAt
		}
		docs = append(docs, TrainingDocument{
			ID:                     m.ID,
			Filename:               m.Filename,
			ImageGcsURI:            m.GcsURI,
			AnnotationMode:         mode,
			NeedsSharding:          needsShard,
			VTT:                    m.VTT,
			BoundingBoxAnnotations: anns,
			IncludedAt:             incAt,
		})
	}
	sort.Slice(docs, func(i, j int) bool {
		return docs[i].IncludedAt.After(docs[j].IncludedAt)
	})
	return docs, nil
}

func parseGCSURI(uri string) (string, string, error) {
	if !strings.HasPrefix(uri, "gs://") {
		return "", "", fmt.Errorf("invalid gcs uri %q", uri)
	}
	rest := strings.TrimPrefix(uri, "gs://")
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("invalid gcs uri %q", uri)
	}
	return parts[0], parts[1], nil
}

func docToFantasyMap(id string, data map[string]any) FantasyMap {
	m := FantasyMap{
		ID:       id,
		ImageURL: fmt.Sprintf("/api/maps/%s/image", id),
		Filename: firstString(data, "filename", "Filename"),
		Title:    firstString(data, "title", "Title"),
		GcsURI:   firstString(data, "gcs_uri", "gcsURI", "URI"),
		Source:   firstString(data, "source", "Source"),
		Backend:  firstString(data, "backend"),
		UserID:   firstString(data, "userID"),
	}
	if m.Title == "" && m.Filename != "" {
		m.Title = humanTitleFromFilename(m.Filename)
	}
	if ts, ok := data["createdAt"].(time.Time); ok {
		m.CreatedAt = ts
	}
	if b, ok := data["includedInTraining"].(bool); ok {
		m.IncludedInTraining = b
	}
	if b, ok := data["manuallyLabeled"].(bool); ok {
		m.ManuallyLabeled = b
	}
	if b, ok := data["needs_sharding"].(bool); ok {
		m.NeedsSharding = b
	}
	m.AnnotationMode = firstString(data, "annotationMode")
	if n, ok := data["trainingBBoxCount"].(int64); ok {
		m.TrainingBBoxCount = int(n)
	}
	if ts, ok := data["trainingUpdatedAt"].(time.Time); ok {
		t := ts
		m.TrainingUpdatedAt = &t
	}

	if vttRaw, ok := data["vtt"]; ok {
		m.VTT = decodeVTTMap(vttRaw)
	} else if vttRaw, ok := data["VTT"]; ok {
		m.VTT = decodeVTTMap(vttRaw)
	}

	if boxesRaw, ok := data["predictedBBoxes"]; ok {
		m.PredictedBBoxes = decodeBoxes(boxesRaw)
	} else if boxesRaw, ok := data["bboxes"]; ok {
		m.PredictedBBoxes = decodeBoxes(boxesRaw)
	}

	return m
}

func decodeVTTMap(raw any) VTTMetadata {
	b, err := json.Marshal(raw)
	if err != nil {
		return VTTMetadata{}
	}
	var vtt VTTMetadata
	_ = json.Unmarshal(b, &vtt)
	if vtt.CellOffsetX == 0 || vtt.CellOffsetY == 0 {
		var alt map[string]any
		if json.Unmarshal(b, &alt) == nil {
			if v, ok := alt["cellsOffsetX"].(float64); ok && vtt.CellOffsetX == 0 {
				vtt.CellOffsetX = int(v)
			}
			if v, ok := alt["cellsOffsetY"].(float64); ok && vtt.CellOffsetY == 0 {
				vtt.CellOffsetY = int(v)
			}
		}
	}
	if vtt.Columns == 0 && vtt.CellWidth > 0 && vtt.ImageWidth > 0 {
		vtt.Columns = maxInt(1, vtt.ImageWidth/vtt.CellWidth)
	}
	if vtt.Rows == 0 && vtt.CellHeight > 0 && vtt.ImageHeight > 0 {
		vtt.Rows = maxInt(1, vtt.ImageHeight/vtt.CellHeight)
	}
	return vtt
}

func decodeBoxes(raw any) []PredictedBox {
	if s, ok := raw.(string); ok {
		var boxes []PredictedBox
		if json.Unmarshal([]byte(s), &boxes) == nil {
			return boxes
		}
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var boxes []PredictedBox
	_ = json.Unmarshal(b, &boxes)
	return boxes
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
