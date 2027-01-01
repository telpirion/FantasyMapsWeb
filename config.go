package main

import (
	"os"
	"strings"
)

// Config holds runtime configuration loaded from environment variables.
type Config struct {
	BindAddr            string
	Port                string
	StorageMode         string // "auto", "local", "gcp"
	PredictorMode       string // "auto", "builtin", "http", "vertex"
	LocalDataDir        string
	GCPProject          string
	GCPRegion           string
	GCSBucket           string
	GCSPrefix           string
	FirestoreDatabase   string
	FirestoreCollection string
	VertexEndpointID    string
	OfflinePredictURL   string
	AuthMode            string // "auto", "off", "writes", "all"
	ReadOnly            bool   // When true, disables writes unless user is in WriteAllowedEmails
	AllowedEmails       []string
	WriteAllowedEmails  []string
	FirebaseAPIKey      string
	FirebaseAuthDomain  string
	FirebaseProjectID   string
	FirebaseAppID       string
}

func LoadConfig() Config {
	port := envOrDefault("PORT", "8080")
	defaultBind := "127.0.0.1"
	if os.Getenv("K_SERVICE") != "" || os.Getenv("CLOUD_RUN") == "1" {
		defaultBind = "0.0.0.0"
	}

	project := firstNonEmpty(os.Getenv("GCP_PROJECT"), os.Getenv("PROJECT_ID"), os.Getenv("GOOGLE_CLOUD_PROJECT"))

	cfg := Config{
		BindAddr:            envOrDefault("BIND_ADDR", defaultBind),
		Port:                port,
		StorageMode:         strings.ToLower(envOrDefault("STORAGE_MODE", "auto")),
		PredictorMode:       strings.ToLower(envOrDefault("PREDICTOR_MODE", "auto")),
		LocalDataDir:        envOrDefault("LOCAL_DATA_DIR", "./output"),
		GCPProject:          project,
		GCPRegion:           envOrDefault("GCP_REGION", "us-central1"),
		GCSBucket:           envOrDefault("GCS_BUCKET", os.Getenv("BUCKET_NAME")),
		GCSPrefix:           envOrDefault("GCS_PREFIX", "UserSubmitted"),
		FirestoreDatabase:   firstNonEmpty(os.Getenv("FIRESTORE_DATABASE"), os.Getenv("FIRESTORE_DB"), "(default)"),
		FirestoreCollection: envOrDefault("FIRESTORE_COLLECTION", "FantasyMaps"),
		VertexEndpointID:    os.Getenv("VERTEX_ENDPOINT_ID"),
		OfflinePredictURL:   strings.TrimSpace(os.Getenv("OFFLINE_PREDICT_URL")),
		AuthMode:            strings.ToLower(envOrDefault("AUTH_MODE", "auto")),
		ReadOnly:            parseBoolEnv("READ_ONLY"),
		AllowedEmails:       parseCSVLower(os.Getenv("ALLOWED_EMAILS")),
		WriteAllowedEmails:  parseCSVLower(os.Getenv("WRITE_ALLOWED_EMAILS")),
		FirebaseAPIKey:      os.Getenv("FIREBASE_API_KEY"),
		FirebaseAuthDomain:  os.Getenv("FIREBASE_AUTH_DOMAIN"),
		FirebaseProjectID:   firstNonEmpty(os.Getenv("FIREBASE_PROJECT_ID"), project),
		FirebaseAppID:       os.Getenv("FIREBASE_APP_ID"),
	}

	if cfg.StorageMode == "auto" {
		if cfg.GCPProject != "" && cfg.GCSBucket != "" {
			cfg.StorageMode = "gcp"
		} else {
			cfg.StorageMode = "local"
		}
	}

	if cfg.PredictorMode == "auto" {
		switch {
		case cfg.OfflinePredictURL != "":
			cfg.PredictorMode = "http"
		case cfg.GCPProject != "" && cfg.VertexEndpointID != "":
			cfg.PredictorMode = "vertex"
		default:
			cfg.PredictorMode = "builtin"
		}
	}

	if cfg.AuthMode == "auto" {
		if cfg.FirebaseEnabled() {
			cfg.AuthMode = "writes"
		} else {
			cfg.AuthMode = "off"
		}
	}

	return cfg
}

func (c Config) ListenAddr() string {
	return c.BindAddr + ":" + c.Port
}

func (c Config) FirebaseEnabled() bool {
	return strings.TrimSpace(c.FirebaseAPIKey) != "" && strings.TrimSpace(c.FirebaseProjectID) != ""
}

func (c Config) AuthRequired() bool {
	return c.AuthMode == "writes" || c.AuthMode == "all"
}

func parseCSVLower(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.ToLower(strings.TrimSpace(p)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseBoolEnv(key string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	return v == "true" || v == "1" || v == "yes"
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
