package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func generateTestFirebaseCertServer(t *testing.T, kid string) (*rsa.PrivateKey, *httptest.Server) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test-firebase-signer"},
		NotBefore:    time.Now().Add(-1 * time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create self-signed cert: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_ = json.NewEncoder(w).Encode(map[string]string{kid: string(certPEM)})
	}))
	t.Cleanup(srv.Close)
	return priv, srv
}

func signTestJWT(t *testing.T, priv *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdrBytes, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": kid, "typ": "JWT"})
	payBytes, _ := json.Marshal(claims)
	hEnc := base64.RawURLEncoding.EncodeToString(hdrBytes)
	pEnc := base64.RawURLEncoding.EncodeToString(payBytes)
	signingInput := hEnc + "." + pEnc
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestFirebaseVerifierAndAuthMiddleware(t *testing.T) {
	const projectID = "test-fantasy-project"
	const kid = "test-key-1"

	priv, certSrv := generateTestFirebaseCertServer(t, kid)

	now := time.Now().Unix()
	validToken := signTestJWT(t, priv, kid, map[string]any{
		"aud":            projectID,
		"iss":            "https://securetoken.google.com/" + projectID,
		"sub":            "uid-123",
		"email":          "dm@example.com",
		"email_verified": true,
		"name":           "Dungeon Master",
		"iat":            now - 10,
		"auth_time":      now - 10,
		"exp":            now + 3600,
	})
	unauthorizedEmailToken := signTestJWT(t, priv, kid, map[string]any{
		"aud":            projectID,
		"iss":            "https://securetoken.google.com/" + projectID,
		"sub":            "uid-999",
		"email":          "stranger@example.com",
		"email_verified": true,
		"iat":            now - 10,
		"auth_time":      now - 10,
		"exp":            now + 3600,
	})
	expiredToken := signTestJWT(t, priv, kid, map[string]any{
		"aud":            projectID,
		"iss":            "https://securetoken.google.com/" + projectID,
		"sub":            "uid-123",
		"email":          "dm@example.com",
		"email_verified": true,
		"iat":            now - 7200,
		"auth_time":      now - 7200,
		"exp":            now - 3600,
	})

	verifier := NewFirebaseVerifier(projectID, []string{"dm@example.com"})
	verifier.certsURL = certSrv.URL

	// Valid token passes
	user, err := verifier.VerifyIDToken(t.Context(), validToken)
	if err != nil {
		t.Fatalf("expected valid token to succeed, got %v", err)
	}
	if user.UID != "uid-123" || user.Email != "dm@example.com" {
		t.Errorf("unexpected user claims: %+v", user)
	}

	// Non-allowlisted email rejected
	if _, err := verifier.VerifyIDToken(t.Context(), unauthorizedEmailToken); err == nil {
		t.Errorf("expected non-allowlisted email to fail")
	}

	// Expired token rejected
	if _, err := verifier.VerifyIDToken(t.Context(), expiredToken); err == nil {
		t.Errorf("expected expired token to fail")
	}

	// End-to-end middleware check in AUTH_MODE="writes"
	tmpDir := t.TempDir()
	seedBytes := makeSyntheticGridJPEG(t, 10, 10, 40)
	if err := os.WriteFile(filepath.Join(tmpDir, "arena.10x10.jpg"), seedBytes, 0o644); err != nil {
		t.Fatalf("write seed map: %v", err)
	}

	cfg := Config{
		StorageMode:       "local",
		PredictorMode:     "builtin",
		LocalDataDir:      tmpDir,
		AuthMode:          "writes",
		FirebaseAPIKey:    "fake-api-key",
		FirebaseProjectID: projectID,
		AllowedEmails:     []string{"dm@example.com"},
	}
	predictor := NewGridPredictor(cfg)
	store, err := NewLocalMapStore(tmpDir, predictor)
	if err != nil {
		t.Fatalf("NewLocalMapStore: %v", err)
	}
	app := NewApp(cfg, store, predictor)
	app.verifier.certsURL = certSrv.URL
	handler := app.Routes()

	// Public read (GET /api/maps) allowed in AUTH_MODE=writes
	readRec := httptest.NewRecorder()
	handler.ServeHTTP(readRec, httptest.NewRequest(http.MethodGet, "/api/maps", nil))
	if readRec.Code != http.StatusOK {
		t.Fatalf("expected GET /api/maps=200 in writes mode, got %d", readRec.Code)
	}

	maps, _ := store.ListMaps(t.Context())
	mapID := maps[0].ID

	// Unauthenticated write (POST /training-data) blocked with 401
	unauthReq := httptest.NewRequest(http.MethodPost, "/api/maps/"+mapID+"/training-data", strings.NewReader(`{"vtt":{"cellWidth":40,"cellHeight":40}}`))
	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated write, got %d", unauthRec.Code)
	}

	// Authenticated write with valid token succeeds
	authReq := httptest.NewRequest(http.MethodPost, "/api/maps/"+mapID+"/training-data", strings.NewReader(`{"vtt":{"cellWidth":40,"cellHeight":40}}`))
	authReq.Header.Set("Authorization", "Bearer "+validToken)
	authRec := httptest.NewRecorder()
	handler.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for authenticated write, got %d body=%s", authRec.Code, authRec.Body.String())
	}

	// Switch to AUTH_MODE="all" and verify reads also require token
	app.cfg.AuthMode = "all"
	gatedRec := httptest.NewRecorder()
	handler.ServeHTTP(gatedRec, httptest.NewRequest(http.MethodGet, "/api/maps", nil))
	if gatedRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated read in AUTH_MODE=all, got %d", gatedRec.Code)
	}

	gatedOKReq := httptest.NewRequest(http.MethodGet, "/api/maps", nil)
	gatedOKReq.Header.Set("Authorization", "Bearer "+validToken)
	gatedOKRec := httptest.NewRecorder()
	handler.ServeHTTP(gatedOKRec, gatedOKReq)
	if gatedOKRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for authenticated read in AUTH_MODE=all, got %d", gatedOKRec.Code)
	}

	// Enable ReadOnly mode: non-admin authenticated writes return 403 Forbidden
	app.cfg.ReadOnly = true
	app.cfg.WriteAllowedEmails = nil
	roTrainReq := httptest.NewRequest(http.MethodPost, "/api/maps/"+mapID+"/training-data", strings.NewReader(`{"vtt":{"cellWidth":40,"cellHeight":40}}`))
	roTrainReq.Header.Set("Authorization", "Bearer "+validToken)
	roTrainRec := httptest.NewRecorder()
	handler.ServeHTTP(roTrainRec, roTrainReq)
	if roTrainRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin training-data write in READ_ONLY mode, got %d", roTrainRec.Code)
	}

	roParseReq := httptest.NewRequest(http.MethodPost, "/api/parse", nil)
	roParseReq.Header.Set("Authorization", "Bearer "+validToken)
	roParseRec := httptest.NewRecorder()
	handler.ServeHTTP(roParseRec, roParseReq)
	if roParseRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin parse write in READ_ONLY mode, got %d", roParseRec.Code)
	}

	// Admin email in WRITE_ALLOWED_EMAILS CAN write even when READ_ONLY=true
	app.cfg.WriteAllowedEmails = []string{"dm@example.com"}
	meReq := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+validToken)
	meRec := httptest.NewRecorder()
	handler.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK || !strings.Contains(meRec.Body.String(), `"canWrite":true`) {
		t.Fatalf("expected /api/me canWrite=true for admin email, got %d %s", meRec.Code, meRec.Body.String())
	}

	adminTrainReq := httptest.NewRequest(http.MethodPost, "/api/maps/"+mapID+"/training-data", strings.NewReader(`{"vtt":{"cellWidth":40,"cellHeight":40}}`))
	adminTrainReq.Header.Set("Authorization", "Bearer "+validToken)
	adminTrainRec := httptest.NewRecorder()
	handler.ServeHTTP(adminTrainRec, adminTrainReq)
	if adminTrainRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin training-data write in READ_ONLY mode, got %d body=%s", adminTrainRec.Code, adminTrainRec.Body.String())
	}
}
