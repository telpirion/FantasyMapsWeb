package main

import (
	"context"
	"os"
	"testing"
)

func TestSaveImageToStorageIntegration(t *testing.T) {
	if os.Getenv("RUN_INTEGRATION_TESTS") != "1" {
		t.Skip("set RUN_INTEGRATION_TESTS=1 with GCS_BUCKET to run Cloud Storage integration tests")
	}

	fileBytes, err := os.ReadFile("testdata/test_map.jpg")
	if err != nil {
		t.Fatalf("read test resource: %v", err)
	}

	cfg := loadConfig()
	f := FantasyMap{
		Filename: "my-test-file.jpg",
		Source:   "User-Submitted",
	}

	if err := SaveImageToStorage(context.Background(), cfg, fileBytes, "image/jpeg", &f, "my-test-file.jpg"); err != nil {
		t.Fatalf("SaveImageToStorage failed: %v", err)
	}
	if f.GcsURI == "" {
		t.Error("expected GcsURI to be populated")
	}
}
