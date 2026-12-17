package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	maxUploadBytes = 10 << 20 // 10 MiB hard cap per uploaded map image
)

var allowedImageTypes = map[string][]string{
	"image/jpeg": {".jpg", ".jpeg"},
	"image/png":  {".png"},
	"image/gif":  {".gif"},
}

type firebaseWebConfig struct {
	APIKey            string `json:"apiKey"`
	AuthDomain        string `json:"authDomain"`
	ProjectID         string `json:"projectId"`
	StorageBucket     string `json:"storageBucket"`
	MessagingSenderID string `json:"messagingSenderId"`
	AppID             string `json:"appId"`
}

type appConfig struct {
	Addr                  string
	ProjectID             string
	GCSBucket             string
	GCSFolder             string
	FirestoreCollection   string
	VertexEndpoint        string
	VertexAPIEndpoint     string
	PredictionFunctionURL string
	Firebase              firebaseWebConfig
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func loadConfig() appConfig {
	addr := strings.TrimSpace(os.Getenv("ADDR"))
	if addr == "" {
		if port := strings.TrimSpace(os.Getenv("PORT")); port != "" {
			addr = "127.0.0.1:" + port
		} else {
			addr = "127.0.0.1:8080"
		}
	}

	return appConfig{
		Addr:                  addr,
		ProjectID:             strings.TrimSpace(os.Getenv("PROJECT_ID")),
		GCSBucket:             strings.TrimSpace(os.Getenv("GCS_BUCKET")),
		GCSFolder:             envOrDefault("GCS_FOLDER", "UserSubmitted"),
		FirestoreCollection:   envOrDefault("FIRESTORE_COLLECTION", "FantasyMaps"),
		VertexEndpoint:        strings.TrimSpace(os.Getenv("VERTEX_ENDPOINT")),
		VertexAPIEndpoint:     envOrDefault("VERTEX_API_ENDPOINT", "us-central1-aiplatform.googleapis.com:443"),
		PredictionFunctionURL: strings.TrimSpace(os.Getenv("PREDICTION_FUNCTION_URL")),
		Firebase: firebaseWebConfig{
			APIKey:            strings.TrimSpace(os.Getenv("FIREBASE_API_KEY")),
			AuthDomain:        strings.TrimSpace(os.Getenv("FIREBASE_AUTH_DOMAIN")),
			ProjectID:         strings.TrimSpace(os.Getenv("FIREBASE_PROJECT_ID")),
			StorageBucket:     strings.TrimSpace(os.Getenv("FIREBASE_STORAGE_BUCKET")),
			MessagingSenderID: strings.TrimSpace(os.Getenv("FIREBASE_MESSAGING_SENDER_ID")),
			AppID:             strings.TrimSpace(os.Getenv("FIREBASE_APP_ID")),
		},
	}
}

func securityHeaders() gin.HandlerFunc {
	// TODO(security): Add a strict Content-Security-Policy once the legacy
	// FirebaseUI 6.0 / Bulma 0.9 CDN assets are bundled locally or upgraded.
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		c.Next()
	}
}

// sanitizeDisplayName strips directory components (both POSIX and Windows
// separators) so user-supplied filenames cannot traverse paths or leak paths.
func sanitizeDisplayName(raw string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	base := filepath.Base(normalized)
	if base == "." || base == "/" || base == ".." || base == "" {
		return "map"
	}
	return base
}

// validateImageUpload confirms the uploaded file is non-empty, matches an
// allow-listed extension, and passes magic-byte sniffing via DetectContentType.
func validateImageUpload(filename string, data []byte) (contentType string, ext string, err error) {
	if len(data) == 0 {
		return "", "", fmt.Errorf("uploaded file is empty")
	}
	if len(data) > maxUploadBytes {
		return "", "", fmt.Errorf("uploaded file exceeds %d bytes", maxUploadBytes)
	}

	ext = strings.ToLower(filepath.Ext(sanitizeDisplayName(filename)))
	detected := http.DetectContentType(data)
	allowedExts, ok := allowedImageTypes[detected]
	if !ok {
		return "", "", fmt.Errorf("unsupported image type")
	}
	for _, candidate := range allowedExts {
		if ext == candidate {
			return detected, ext, nil
		}
	}
	return "", "", fmt.Errorf("file extension does not match image contents")
}

func newPostSubmitMapsHandler(cfg appConfig) gin.HandlerFunc {
	// TODO(security): Before deploying this prototype publicly, require and
	// verify a server-side Firebase ID token, add CSRF protection if using
	// cookie-backed sessions, apply per-IP/user rate limiting, and consider
	// async malware scanning for uploaded images.
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUploadBytes+1<<20)

		fileHeader, err := c.FormFile("file-upload")
		if err != nil {
			log.Printf("submit-map: missing or invalid upload: %v", err)
			c.String(http.StatusBadRequest, "Please upload a valid JPG, PNG, or GIF image.")
			return
		}
		if fileHeader.Size > maxUploadBytes {
			c.String(http.StatusRequestEntityTooLarge, "Image must be 10 MiB or smaller.")
			return
		}

		displayName := sanitizeDisplayName(c.PostForm("file-name"))
		if displayName == "map" {
			displayName = sanitizeDisplayName(fileHeader.Filename)
		}

		file, err := fileHeader.Open()
		if err != nil {
			log.Printf("submit-map: open upload: %v", err)
			c.String(http.StatusBadRequest, "Could not read uploaded image.")
			return
		}
		defer file.Close()

		buf, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
		if err != nil {
			log.Printf("submit-map: read upload: %v", err)
			c.String(http.StatusBadRequest, "Could not read uploaded image.")
			return
		}

		contentType, ext, err := validateImageUpload(fileHeader.Filename, buf)
		if err != nil {
			c.String(http.StatusBadRequest, "Unsupported file: %s.", err.Error())
			return
		}

		ctx := c.Request.Context()
		documentID := GetDocumentID(buf)
		objectFilename := documentID + ext

		exists, err := CheckWhetherDocumentExists(ctx, cfg, documentID)
		if err != nil {
			log.Printf("submit-map: firestore lookup failed: %v", err)
			c.String(http.StatusInternalServerError, "Unable to check existing maps right now.")
			return
		}
		if exists {
			c.String(http.StatusOK, "This map is already in the database.")
			return
		}

		record := FantasyMap{
			DocumentID: documentID,
			Filename:   displayName,
			Source:     "User-Submitted",
		}

		if err := SaveImageToStorage(ctx, cfg, buf, contentType, &record, objectFilename); err != nil {
			log.Printf("submit-map: storage upload failed: %v", err)
			c.String(http.StatusInternalServerError, "Unable to save map image right now.")
			return
		}

		if _, err := GetPredictionFromFunction(ctx, cfg, buf, &record); err != nil {
			log.Printf("submit-map: prediction failed: %v", err)
			c.String(http.StatusBadGateway, "Unable to run grid prediction right now.")
			return
		}

		if _, err := StoreMapRecord(ctx, cfg, buf, &record); err != nil {
			log.Printf("submit-map: firestore write failed: %v", err)
			c.String(http.StatusInternalServerError, "Unable to save map metadata right now.")
			return
		}

		log.Printf("submit-map: stored map document %s", documentID)
		c.JSON(http.StatusOK, gin.H{
			"status":      "uploaded",
			"documentId":  documentID,
			"filename":    displayName,
			"predictions": record.PredictedBBoxes,
		})
	}
}

func newRouter(cfg appConfig, templateGlob string) *gin.Engine {
	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery(), securityHeaders())
	router.MaxMultipartMemory = 8 << 20
	if err := router.SetTrustedProxies(nil); err != nil {
		log.Printf("warning: SetTrustedProxies: %v", err)
	}

	router.Static("/styles", "./styles")
	router.Static("/scripts", "./scripts")
	router.Static("/images", "./images")
	if templateGlob != "" {
		router.LoadHTMLGlob(templateGlob)
	}

	router.GET("/config.json", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, cfg.Firebase)
	})

	router.GET("/terms-of-service", func(c *gin.Context) {
		c.HTML(http.StatusOK, "terms-of-service.html", gin.H{})
	})
	router.GET("/privacy-policy", func(c *gin.Context) {
		c.HTML(http.StatusOK, "privacy-policy.html", gin.H{})
	})
	router.GET("/submit-map", func(c *gin.Context) {
		c.HTML(http.StatusOK, "submit-map.html", gin.H{})
	})
	router.POST("/submit-map", newPostSubmitMapsHandler(cfg))
	router.GET("/", func(c *gin.Context) {
		c.HTML(http.StatusOK, "index.html", gin.H{})
	})

	return router
}

func main() {
	cfg := loadConfig()
	router := newRouter(cfg, "html/*")

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
	}

	log.Printf("FantasyMapsWeb listening on http://%s", cfg.Addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server exited: %v", err)
	}
}
