package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"strings"

	"cloud.google.com/go/storage"
)

// SaveImageToStorage uploads validated image bytes under a generated object key.
func SaveImageToStorage(
	ctx context.Context,
	cfg appConfig,
	fileBytes []byte,
	contentType string,
	fantasyMap *FantasyMap,
	objectFilename string,
) error {
	if cfg.GCSBucket == "" {
		return fmt.Errorf("GCS_BUCKET environment variable is required")
	}

	cleanName := path.Base(strings.ReplaceAll(objectFilename, "\\", "/"))
	if cleanName == "." || cleanName == "/" || cleanName == ".." {
		return fmt.Errorf("invalid object filename")
	}
	folder := strings.Trim(path.Clean("/"+cfg.GCSFolder), "/")
	objectName := path.Join(folder, cleanName)

	client, err := storage.NewClient(ctx)
	if err != nil {
		return fmt.Errorf("create storage client: %w", err)
	}
	defer client.Close()

	writer := client.Bucket(cfg.GCSBucket).Object(objectName).NewWriter(ctx)
	writer.ContentType = contentType
	writer.ContentDisposition = "attachment"

	if _, err := io.Copy(writer, bytes.NewReader(fileBytes)); err != nil {
		_ = writer.Close()
		return fmt.Errorf("write image to cloud storage: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("close cloud storage writer: %w", err)
	}

	fantasyMap.GcsURI = fmt.Sprintf("gs://%s/%s", cfg.GCSBucket, objectName)
	return nil
}
