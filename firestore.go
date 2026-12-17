package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	firestore "cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// StoreMapRecord saves a FantasyMap document keyed by the image's SHA-256 hash.
func StoreMapRecord(ctx context.Context, cfg appConfig, fileBytes []byte, fantasyMap *FantasyMap) (string, error) {
	if cfg.ProjectID == "" {
		return "", fmt.Errorf("PROJECT_ID environment variable is required")
	}

	client, err := firestore.NewClient(ctx, cfg.ProjectID)
	if err != nil {
		return "", fmt.Errorf("create firestore client: %w", err)
	}
	defer client.Close()

	documentID := GetDocumentID(fileBytes)
	_, err = client.Collection(cfg.FirestoreCollection).Doc(documentID).Get(ctx)
	if err == nil {
		return documentID, nil
	}
	if status.Code(err) != codes.NotFound {
		return "", fmt.Errorf("check existing document: %w", err)
	}

	_, err = client.Collection(cfg.FirestoreCollection).Doc(documentID).Set(ctx, map[string]interface{}{
		"computedBBoxes":  fantasyMap.ComputedBBoxes,
		"gcsURI":          fantasyMap.GcsURI,
		"filename":        fantasyMap.Filename,
		"predictedBBoxes": fantasyMap.PredictedBBoxes,
		"source":          fantasyMap.Source,
		"userID":          fantasyMap.UserID,
	})
	if err != nil {
		return "", fmt.Errorf("write firestore document: %w", err)
	}

	return documentID, nil
}

// CheckWhetherDocumentExists reports whether a map document already exists.
func CheckWhetherDocumentExists(ctx context.Context, cfg appConfig, documentID string) (bool, error) {
	if cfg.ProjectID == "" {
		return false, fmt.Errorf("PROJECT_ID environment variable is required")
	}

	client, err := firestore.NewClient(ctx, cfg.ProjectID)
	if err != nil {
		return false, fmt.Errorf("create firestore client: %w", err)
	}
	defer client.Close()

	_, err = client.Collection(cfg.FirestoreCollection).Doc(documentID).Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return false, nil
		}
		return false, fmt.Errorf("get firestore document: %w", err)
	}
	return true, nil
}

// GetDocumentID returns the lowercase hex SHA-256 digest of fileBytes.
func GetDocumentID(fileBytes []byte) string {
	sum := sha256.Sum256(fileBytes)
	return hex.EncodeToString(sum[:])
}
