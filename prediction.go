package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"log"
	"net/http"
	"time"

	aiplatform "cloud.google.com/go/aiplatform/apiv1"
	"cloud.google.com/go/aiplatform/apiv1/aiplatformpb"
	"google.golang.org/api/option"
	"google.golang.org/protobuf/types/known/structpb"
)

// GridPredictor abstracts gridline detection across Vertex AI, offline HTTP
// (Apple Silicon HF DETR/RT-DETR server), and the built-in Go detector.
type GridPredictor interface {
	Predict(ctx context.Context, imageBytes []byte, filename string) (PredictionResult, error)
	Name() string
}

// NewGridPredictor instantiates the configured GridPredictor backend.
func NewGridPredictor(cfg Config) GridPredictor {
	switch cfg.PredictorMode {
	case "http":
		return &HTTPPredictor{
			URL:      cfg.OfflinePredictURL,
			Client:   &http.Client{Timeout: 45 * time.Second},
			Fallback: &BuiltinPredictor{},
		}
	case "vertex":
		return &VertexPredictor{
			ProjectID:  cfg.GCPProject,
			Region:     cfg.GCPRegion,
			EndpointID: cfg.VertexEndpointID,
			Fallback:   &BuiltinPredictor{},
		}
	default:
		return &BuiltinPredictor{}
	}
}

// BuiltinPredictor runs the pure-Go periodic gridline detector.
type BuiltinPredictor struct{}

func (b *BuiltinPredictor) Name() string { return "builtin" }

func (b *BuiltinPredictor) Predict(_ context.Context, imageBytes []byte, filename string) (PredictionResult, error) {
	return DetectGridBuiltin(imageBytes, filename)
}

// HTTPPredictor calls an external HTTP inference endpoint (such as the local
// Apple Silicon Hugging Face DETR/RT-DETR server in FantasyMaps/offline_trainer).
type HTTPPredictor struct {
	URL      string
	Client   *http.Client
	Fallback GridPredictor
}

func (h *HTTPPredictor) Name() string { return "http" }

type httpPredictResponse struct {
	Backend      string      `json:"backend"`
	BBoxes       [][]float64 `json:"bboxes"`
	Confidences  []float64   `json:"confidences"`
	DisplayNames []string    `json:"displayNames"`
	VTT          VTTMetadata `json:"vtt"`
}

func (h *HTTPPredictor) Predict(ctx context.Context, imageBytes []byte, filename string) (PredictionResult, error) {
	payload, err := json.Marshal(map[string]any{
		"content": base64.StdEncoding.EncodeToString(imageBytes),
	})
	if err != nil {
		return PredictionResult{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL, bytes.NewReader(payload))
	if err != nil {
		return PredictionResult{}, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	client := h.Client
	if client == nil {
		client = &http.Client{Timeout: 45 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		if h.Fallback != nil {
			log.Printf("HTTP predictor (%s) unreachable (%v); falling back to builtin detector", h.URL, err)
			return h.Fallback.Predict(ctx, imageBytes, filename)
		}
		return PredictionResult{}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return PredictionResult{}, err
	}
	if resp.StatusCode >= 400 {
		if h.Fallback != nil {
			log.Printf("HTTP predictor returned %d; falling back to builtin detector", resp.StatusCode)
			return h.Fallback.Predict(ctx, imageBytes, filename)
		}
		return PredictionResult{}, fmt.Errorf("predictor status %d: %s", resp.StatusCode, string(body))
	}

	var parsed httpPredictResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return PredictionResult{}, fmt.Errorf("decode predictor response: %w", err)
	}

	boxes := make([]PredictedBox, 0, len(parsed.BBoxes))
	for i, b := range parsed.BBoxes {
		if len(b) < 4 {
			continue
		}
		conf := 0.5
		if i < len(parsed.Confidences) {
			conf = parsed.Confidences[i]
		}
		label := "cell"
		if i < len(parsed.DisplayNames) && parsed.DisplayNames[i] != "" {
			label = parsed.DisplayNames[i]
		}
		boxes = append(boxes, PredictedBox{
			XMin:        b[0],
			XMax:        b[1],
			YMin:        b[2],
			YMax:        b[3],
			Confidence:  conf,
			DisplayName: label,
		})
	}

	vtt := parsed.VTT
	if vtt.ImageWidth == 0 || vtt.CellWidth == 0 {
		if cfg, _, decErr := image.DecodeConfig(bytes.NewReader(imageBytes)); decErr == nil {
			vtt = EstimateVTTFromBoxes(cfg.Width, cfg.Height, boxes, filename)
		}
	} else {
		vtt.Path = filename
	}

	backend := parsed.Backend
	if backend == "" {
		backend = "http-offline-model"
	}

	return PredictionResult{
		Backend: backend,
		Boxes:   boxes,
		VTT:     vtt,
	}, nil
}

// VertexPredictor calls a deployed Google Cloud Vertex AI online prediction endpoint.
type VertexPredictor struct {
	ProjectID  string
	Region     string
	EndpointID string
	Fallback   GridPredictor
}

func (v *VertexPredictor) Name() string { return "vertex" }

func (v *VertexPredictor) Predict(ctx context.Context, imageBytes []byte, filename string) (PredictionResult, error) {
	if v.ProjectID == "" || v.EndpointID == "" {
		if v.Fallback != nil {
			return v.Fallback.Predict(ctx, imageBytes, filename)
		}
		return PredictionResult{}, fmt.Errorf("vertex predictor missing GCP_PROJECT or VERTEX_ENDPOINT_ID")
	}

	imgCfg, _, err := image.DecodeConfig(bytes.NewReader(imageBytes))
	if err != nil {
		return PredictionResult{}, fmt.Errorf("decode image config: %w", err)
	}

	payloadBytes, err := ensureUnderVertexLimit(imageBytes, 1_100_000)
	if err != nil {
		return PredictionResult{}, err
	}

	apiEndpoint := fmt.Sprintf("%s-aiplatform.googleapis.com:443", v.Region)
	client, err := aiplatform.NewPredictionClient(ctx, option.WithEndpoint(apiEndpoint))
	if err != nil {
		if v.Fallback != nil {
			log.Printf("Vertex client init failed (%v); falling back to builtin detector", err)
			return v.Fallback.Predict(ctx, imageBytes, filename)
		}
		return PredictionResult{}, err
	}
	defer client.Close()

	instance, err := structpb.NewValue(map[string]any{
		"content":  base64.StdEncoding.EncodeToString(payloadBytes),
		"mimeType": "image/jpeg",
	})
	if err != nil {
		return PredictionResult{}, err
	}
	params, err := structpb.NewValue(map[string]any{
		"confidenceThreshold": 0.4,
		"maxPredictions":      50,
	})
	if err != nil {
		return PredictionResult{}, err
	}

	endpointPath := fmt.Sprintf("projects/%s/locations/%s/endpoints/%s", v.ProjectID, v.Region, v.EndpointID)
	resp, err := client.Predict(ctx, &aiplatformpb.PredictRequest{
		Endpoint:   endpointPath,
		Instances:  []*structpb.Value{instance},
		Parameters: params,
	})
	if err != nil {
		if v.Fallback != nil {
			log.Printf("Vertex predict failed (%v); falling back to builtin detector", err)
			return v.Fallback.Predict(ctx, imageBytes, filename)
		}
		return PredictionResult{}, err
	}

	var boxes []PredictedBox
	if len(resp.GetPredictions()) > 0 {
		predMap := resp.GetPredictions()[0].AsInterface()
		if m, ok := predMap.(map[string]any); ok {
			rawBoxes, _ := m["bboxes"].([]any)
			rawConfs, _ := m["confidences"].([]any)
			rawNames, _ := m["displayNames"].([]any)
			for i, rb := range rawBoxes {
				coords, ok := rb.([]any)
				if !ok || len(coords) < 4 {
					continue
				}
				conf := 0.5
				if i < len(rawConfs) {
					if c, ok := rawConfs[i].(float64); ok {
						conf = c
					}
				}
				name := "cell"
				if i < len(rawNames) {
					if s, ok := rawNames[i].(string); ok && s != "" {
						name = s
					}
				}
				boxes = append(boxes, PredictedBox{
					XMin:        toFloat(coords[0]),
					XMax:        toFloat(coords[1]),
					YMin:        toFloat(coords[2]),
					YMax:        toFloat(coords[3]),
					Confidence:  conf,
					DisplayName: name,
				})
			}
		}
	}

	if len(boxes) == 0 && v.Fallback != nil {
		return v.Fallback.Predict(ctx, imageBytes, filename)
	}

	vtt := EstimateVTTFromBoxes(imgCfg.Width, imgCfg.Height, boxes, filename)
	return PredictionResult{
		Backend: "vertex-ai",
		Boxes:   boxes,
		VTT:     vtt,
	}, nil
}

func ensureUnderVertexLimit(raw []byte, maxBytes int) ([]byte, error) {
	if len(raw) <= maxBytes {
		return raw, nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	for _, quality := range []int{80, 65, 50} {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
			return nil, err
		}
		if buf.Len() <= maxBytes || quality == 50 {
			return buf.Bytes(), nil
		}
	}
	return raw, nil
}

func toFloat(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}
