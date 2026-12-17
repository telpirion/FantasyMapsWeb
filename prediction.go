package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	aiplatform "cloud.google.com/go/aiplatform/apiv1"
	"google.golang.org/api/option"
	aiplatformpb "google.golang.org/genproto/googleapis/cloud/aiplatform/v1"
	instancepb "google.golang.org/genproto/googleapis/cloud/aiplatform/v1/schema/predict/instance"
	paramspb "google.golang.org/genproto/googleapis/cloud/aiplatform/v1/schema/predict/params"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
)

const maxPredictionResponseBytes = 2 << 20 // 2 MiB

// GetOnlinePrediction calls a configured Vertex AI object-detection endpoint.
func GetOnlinePrediction(ctx context.Context, cfg appConfig, fileBytes []byte, fantasyMap *FantasyMap) (string, error) {
	if cfg.VertexEndpoint == "" {
		return "", fmt.Errorf("VERTEX_ENDPOINT environment variable is required")
	}

	client, err := aiplatform.NewPredictionClient(ctx, option.WithEndpoint(cfg.VertexAPIEndpoint))
	if err != nil {
		return "", fmt.Errorf("create prediction client: %w", err)
	}
	defer client.Close()

	imageData := base64.StdEncoding.EncodeToString(fileBytes)
	instanceJSON, err := protojson.Marshal(&instancepb.ImageObjectDetectionPredictionInstance{
		Content: imageData,
	})
	if err != nil {
		return "", fmt.Errorf("marshal prediction instance: %w", err)
	}

	var instanceMap map[string]interface{}
	if err := json.Unmarshal(instanceJSON, &instanceMap); err != nil {
		return "", fmt.Errorf("unmarshal prediction instance: %w", err)
	}
	instance, err := structpb.NewValue(instanceMap)
	if err != nil {
		return "", fmt.Errorf("build prediction instance value: %w", err)
	}

	paramsJSON, err := protojson.Marshal(&paramspb.ImageObjectDetectionPredictionParams{
		ConfidenceThreshold: 0.5,
		MaxPredictions:      5,
	})
	if err != nil {
		return "", fmt.Errorf("marshal prediction params: %w", err)
	}

	var paramsMap map[string]interface{}
	if err := json.Unmarshal(paramsJSON, &paramsMap); err != nil {
		return "", fmt.Errorf("unmarshal prediction params: %w", err)
	}
	parameters, err := structpb.NewValue(paramsMap)
	if err != nil {
		return "", fmt.Errorf("build prediction params value: %w", err)
	}

	resp, err := client.Predict(ctx, &aiplatformpb.PredictRequest{
		Endpoint:   cfg.VertexEndpoint,
		Parameters: parameters,
		Instances:  []*structpb.Value{instance},
	})
	if err != nil {
		return "", fmt.Errorf("vertex ai predict: %w", err)
	}

	out, err := protojson.Marshal(resp)
	if err != nil {
		return "", fmt.Errorf("marshal prediction response: %w", err)
	}
	fantasyMap.PredictedBBoxes = string(out)
	return string(out), nil
}

// GetPredictionFromFunction sends a base64-encoded image to the configured
// HTTPS prediction endpoint and stores the JSON response on fantasyMap.
func GetPredictionFromFunction(ctx context.Context, cfg appConfig, fileBytes []byte, fantasyMap *FantasyMap) (string, error) {
	if cfg.PredictionFunctionURL == "" {
		return "", fmt.Errorf("PREDICTION_FUNCTION_URL environment variable is required")
	}
	parsed, err := url.Parse(cfg.PredictionFunctionURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return "", fmt.Errorf("PREDICTION_FUNCTION_URL must be a valid https URL")
	}

	postBody, err := json.Marshal(map[string]string{
		"content": base64.StdEncoding.EncodeToString(fileBytes),
	})
	if err != nil {
		return "", fmt.Errorf("marshal prediction request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, parsed.String(), bytes.NewReader(postBody))
	if err != nil {
		return "", fmt.Errorf("build prediction request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	client := &http.Client{Timeout: 30 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("send prediction request: %w", err)
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("prediction service returned status %d", res.StatusCode)
	}

	predictions, err := io.ReadAll(io.LimitReader(res.Body, maxPredictionResponseBytes))
	if err != nil {
		return "", fmt.Errorf("read prediction response: %w", err)
	}

	fantasyMap.PredictedBBoxes = string(predictions)
	return string(predictions), nil
}
