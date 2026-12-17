package main

import (
	"context"
	"os"
	"testing"
)

func TestStoreMapRecordIntegration(t *testing.T) {
	if os.Getenv("RUN_INTEGRATION_TESTS") != "1" {
		t.Skip("set RUN_INTEGRATION_TESTS=1 with GCP credentials to run Firestore integration tests")
	}

	buf, err := os.ReadFile("testdata/test_map.jpg")
	if err != nil {
		t.Fatalf("read test resource: %v", err)
	}

	cfg := loadConfig()
	f := FantasyMap{
		Filename:        "my-faked-file.jpg",
		Source:          "User-Submitted",
		GcsURI:          "gs://some-bucket/my-faked-file.jpg",
		PredictedBBoxes: "{}",
		ComputedBBoxes:  "{}",
		UserID:          "integration-test@example.com",
	}

	imageID, err := StoreMapRecord(context.Background(), cfg, buf, &f)
	if err != nil {
		t.Fatalf("StoreMapRecord failed: %v", err)
	}
	t.Logf("stored document ID: %s", imageID)
}
