package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var ErrMapNotFound = errors.New("map not found")

// MapStore manages map image bytes, metadata, and manually labeled training documents.
type MapStore interface {
	ListMaps(ctx context.Context) ([]FantasyMap, error)
	GetMap(ctx context.Context, id string) (*FantasyMap, error)
	GetImageBytes(ctx context.Context, id string) ([]byte, string, error)
	SaveMap(ctx context.Context, m FantasyMap, imgBytes []byte) (*FantasyMap, error)
	SaveTrainingDocument(ctx context.Context, doc TrainingDocument, updatedMap FantasyMap) (*FantasyMap, error)
	GetTrainingDocument(ctx context.Context, id string) (*TrainingDocument, error)
	ListTrainingDocuments(ctx context.Context) ([]TrainingDocument, error)
	Mode() string
}

// LocalMapStore stores map images and JSON metadata sidecars on the local filesystem.
type LocalMapStore struct {
	dir           string
	predictor     GridPredictor
	mu            sync.RWMutex
	mapsByID      map[string]FantasyMap
	pathByID      map[string]string
	trainingByID  map[string]TrainingDocument
}

func NewLocalMapStore(dir string, predictor GridPredictor) (*LocalMapStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create local data dir %s: %w", dir, err)
	}
	store := &LocalMapStore{
		dir:          dir,
		predictor:    predictor,
		mapsByID:     make(map[string]FantasyMap),
		pathByID:     make(map[string]string),
		trainingByID: make(map[string]TrainingDocument),
	}
	store.loadExistingTrainingDocs()
	if err := store.scanDir(context.Background()); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *LocalMapStore) loadExistingTrainingDocs() {
	docsPath := filepath.Join(s.dir, "training_documents.json")
	raw, err := os.ReadFile(docsPath)
	if err != nil {
		return
	}
	var docs []TrainingDocument
	if json.Unmarshal(raw, &docs) == nil {
		for _, d := range docs {
			if d.ID != "" {
				s.trainingByID[d.ID] = d
			}
		}
	}
}

func (s *LocalMapStore) Mode() string { return "local" }

func (s *LocalMapStore) scanDir(ctx context.Context) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".gif" {
			continue
		}

		fullPath := filepath.Join(s.dir, entry.Name())
		raw, err := os.ReadFile(fullPath)
		if err != nil || len(raw) == 0 {
			continue
		}

		id := GetDocumentID(raw)
		if _, exists := s.mapsByID[id]; exists {
			continue
		}

		metaPath := fullPath + ".meta.json"
		var rec FantasyMap
		if metaBytes, err := os.ReadFile(metaPath); err == nil && json.Unmarshal(metaBytes, &rec) == nil && rec.ID != "" {
			rec.ImageURL = fmt.Sprintf("/api/maps/%s/image", rec.ID)
			s.mapsByID[rec.ID] = rec
			s.pathByID[rec.ID] = fullPath
			continue
		}

		// Compute initial predicted gridlines for pre-existing local maps.
		pred, err := s.predictor.Predict(ctx, raw, entry.Name())
		if err != nil {
			continue
		}
		info, _ := entry.Info()
		created := time.Now().UTC()
		if info != nil {
			created = info.ModTime().UTC()
		}

		rec = FantasyMap{
			ID:              id,
			Filename:        entry.Name(),
			Title:           humanTitleFromFilename(entry.Name()),
			ImageURL:        fmt.Sprintf("/api/maps/%s/image", id),
			Source:          "LocalStorage",
			Backend:         pred.Backend,
			VTT:             pred.VTT,
			PredictedBBoxes: pred.Boxes,
			CreatedAt:       created,
		}
		s.mapsByID[id] = rec
		s.pathByID[id] = fullPath
	}

	return nil
}

func (s *LocalMapStore) ListMaps(ctx context.Context) ([]FantasyMap, error) {
	if err := s.scanDir(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]FantasyMap, 0, len(s.mapsByID))
	for _, m := range s.mapsByID {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].Filename < out[j].Filename
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (s *LocalMapStore) GetMap(_ context.Context, id string) (*FantasyMap, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.mapsByID[id]
	if !ok {
		return nil, ErrMapNotFound
	}
	copyM := m
	return &copyM, nil
}

func (s *LocalMapStore) GetImageBytes(_ context.Context, id string) ([]byte, string, error) {
	s.mu.RLock()
	path, ok := s.pathByID[id]
	s.mu.RUnlock()
	if !ok {
		return nil, "", ErrMapNotFound
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if contentType == "" {
		contentType = "image/jpeg"
	}
	return data, contentType, nil
}

func (s *LocalMapStore) SaveMap(_ context.Context, m FantasyMap, imgBytes []byte) (*FantasyMap, error) {
	if m.ID == "" {
		m.ID = GetDocumentID(imgBytes)
	}
	safeName := sanitizeFilename(m.Filename)
	if safeName == "" {
		safeName = m.ID + ".jpg"
	}
	m.Filename = safeName
	if m.Title == "" {
		m.Title = humanTitleFromFilename(safeName)
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}
	m.ImageURL = fmt.Sprintf("/api/maps/%s/image", m.ID)

	imgPath := filepath.Join(s.dir, safeName)
	if existingPath, ok := s.getPathByID(m.ID); ok {
		imgPath = existingPath
	} else {
		if err := os.WriteFile(imgPath, imgBytes, 0o644); err != nil {
			return nil, fmt.Errorf("write image file: %w", err)
		}
	}

	metaBytes, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(imgPath+".meta.json", metaBytes, 0o644); err != nil {
		return nil, fmt.Errorf("write metadata sidecar: %w", err)
	}

	s.mu.Lock()
	s.mapsByID[m.ID] = m
	s.pathByID[m.ID] = imgPath
	s.mu.Unlock()

	copyM := m
	return &copyM, nil
}

func (s *LocalMapStore) SaveTrainingDocument(_ context.Context, doc TrainingDocument, updatedMap FantasyMap) (*FantasyMap, error) {
	s.mu.Lock()
	imgPath, ok := s.pathByID[updatedMap.ID]
	if !ok {
		s.mu.Unlock()
		return nil, ErrMapNotFound
	}
	if doc.ImageGcsURI == "" {
		doc.ImageGcsURI = imgPath
	}

	updatedMap.ImageURL = fmt.Sprintf("/api/maps/%s/image", updatedMap.ID)
	s.mapsByID[updatedMap.ID] = updatedMap
	s.trainingByID[doc.ID] = doc

	allDocs := make([]TrainingDocument, 0, len(s.trainingByID))
	for _, d := range s.trainingByID {
		allDocs = append(allDocs, d)
	}
	s.mu.Unlock()

	sort.Slice(allDocs, func(i, j int) bool {
		return allDocs[i].IncludedAt.After(allDocs[j].IncludedAt)
	})

	// Update map sidecar metadata
	metaBytes, err := json.MarshalIndent(updatedMap, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(imgPath+".meta.json", metaBytes, 0o644); err != nil {
		return nil, fmt.Errorf("write updated map metadata: %w", err)
	}

	// Persist full training documents JSON
	docsBytes, err := json.MarshalIndent(allDocs, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(s.dir, "training_documents.json"), docsBytes, 0o644); err != nil {
		return nil, fmt.Errorf("write training_documents.json: %w", err)
	}

	// Persist Vertex AI compatible JSONL manifest
	var jsonlLines []string
	for _, d := range allDocs {
		rowBytes, err := json.Marshal(d.VertexRow())
		if err != nil {
			return nil, err
		}
		jsonlLines = append(jsonlLines, string(rowBytes))
	}
	jsonlContent := strings.Join(jsonlLines, "\n")
	if jsonlContent != "" {
		jsonlContent += "\n"
	}
	if err := os.WriteFile(filepath.Join(s.dir, "training_manifest.jsonl"), []byte(jsonlContent), 0o644); err != nil {
		return nil, fmt.Errorf("write training_manifest.jsonl: %w", err)
	}

	copyM := updatedMap
	return &copyM, nil
}

func (s *LocalMapStore) GetTrainingDocument(_ context.Context, id string) (*TrainingDocument, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.trainingByID[id]
	if !ok {
		return nil, ErrMapNotFound
	}
	copyD := d
	return &copyD, nil
}

func (s *LocalMapStore) ListTrainingDocuments(_ context.Context) ([]TrainingDocument, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TrainingDocument, 0, len(s.trainingByID))
	for _, d := range s.trainingByID {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].IncludedAt.After(out[j].IncludedAt)
	})
	return out, nil
}

func (s *LocalMapStore) getPathByID(id string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.pathByID[id]
	return p, ok
}

func sanitizeFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "." || base == "/" || base == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == '-' || r == '[' || r == ']' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func humanTitleFromFilename(name string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(filepath.Base(name), ext)
	stem = strings.ReplaceAll(stem, "_", " ")
	stem = strings.ReplaceAll(stem, "-", " ")
	return strings.TrimSpace(stem)
}
