package main

import (
	"context"
	"os"
	"testing"
)

func TestGetOnlinePredictionIntegration(t *testing.T) {
	if os.Getenv("RUN_INTEGRATION_TESTS") != "1" {
		t.Skip("set RUN_INTEGRATION_TESTS=1 with VERTEX_ENDPOINT to run Vertex AI integration tests")
	}

	buf, err := os.ReadFile("testdata/test_map.jpg")
	if err != nil {
		t.Fatalf("read test resource: %v", err)
	}

	cfg := loadConfig()
	f := FantasyMap{
		Filename: "my-faked-file.jpg",
		Source:   "User-Submitted",
	}

	if _, err := GetOnlinePrediction(context.Background(), cfg, buf, &f); err != nil {
		t.Fatalf("GetOnlinePrediction failed: %v", err)
	}
}
