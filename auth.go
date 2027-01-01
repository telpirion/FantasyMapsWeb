package main

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const defaultFirebaseCertsURL = "https://www.googleapis.com/robot/v1/metadata/x509/securetoken@system.gserviceaccount.com"

var maxAgeRe = regexp.MustCompile(`max-age=(\d+)`)

// AuthUser represents a verified Firebase user extracted from an ID token.
type AuthUser struct {
	UID           string
	Email         string
	EmailVerified bool
	Name          string
}

type authContextKey struct{}

func withAuthUser(ctx context.Context, user *AuthUser) context.Context {
	return context.WithValue(ctx, authContextKey{}, user)
}

func authUserFromContext(ctx context.Context) *AuthUser {
	if u, ok := ctx.Value(authContextKey{}).(*AuthUser); ok {
		return u
	}
	return nil
}

// FirebaseVerifier validates Firebase Auth RS256 ID tokens against Google's
// published X.509 certificates without requiring GCP service account credentials.
type FirebaseVerifier struct {
	projectID     string
	certsURL      string
	allowedEmails map[string]struct{}
	httpClient    *http.Client
	nowFunc       func() time.Time

	mu        sync.RWMutex
	certs     map[string]*rsa.PublicKey
	expiresAt time.Time
}

func NewFirebaseVerifier(projectID string, allowedEmails []string) *FirebaseVerifier {
	allowed := make(map[string]struct{}, len(allowedEmails))
	for _, e := range allowedEmails {
		if s := strings.ToLower(strings.TrimSpace(e)); s != "" {
			allowed[s] = struct{}{}
		}
	}
	return &FirebaseVerifier{
		projectID:     strings.TrimSpace(projectID),
		certsURL:      defaultFirebaseCertsURL,
		allowedEmails: allowed,
		httpClient:    &http.Client{Timeout: 10 * time.Second},
		nowFunc:       time.Now,
		certs:         make(map[string]*rsa.PublicKey),
	}
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type firebaseClaims struct {
	Aud           string `json:"aud"`
	Iss           string `json:"iss"`
	Sub           string `json:"sub"`
	UserID        string `json:"user_id"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	Exp           int64  `json:"exp"`
	Iat           int64  `json:"iat"`
	AuthTime      int64  `json:"auth_time"`
}

// VerifyIDToken cryptographically verifies a Firebase ID token and checks claims.
func (v *FirebaseVerifier) VerifyIDToken(ctx context.Context, rawToken string) (*AuthUser, error) {
	if v.projectID == "" {
		return nil, errors.New("firebase project ID not configured")
	}
	parts := strings.Split(strings.TrimSpace(rawToken), ".")
	if len(parts) != 3 {
		return nil, errors.New("invalid JWT format")
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("decode jwt header: %w", err)
	}
	var hdr jwtHeader
	if err := json.Unmarshal(headerBytes, &hdr); err != nil {
		return nil, fmt.Errorf("parse jwt header: %w", err)
	}
	if hdr.Alg != "RS256" || hdr.Kid == "" {
		return nil, fmt.Errorf("unsupported jwt alg=%q or missing kid", hdr.Alg)
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("decode jwt payload: %w", err)
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("decode jwt signature: %w", err)
	}

	pubKey, err := v.getPublicKey(ctx, hdr.Kid)
	if err != nil {
		return nil, err
	}

	signingInput := parts[0] + "." + parts[1]
	digest := sha256.Sum256([]byte(signingInput))
	if err := rsa.VerifyPKCS1v15(pubKey, crypto.SHA256, digest[:], sigBytes); err != nil {
		return nil, fmt.Errorf("invalid token signature: %w", err)
	}

	var claims firebaseClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, fmt.Errorf("parse jwt claims: %w", err)
	}

	now := v.nowFunc().Unix()
	const clockSkew = 60

	if claims.Exp <= now-clockSkew {
		return nil, errors.New("token has expired")
	}
	if claims.Iat > now+clockSkew {
		return nil, errors.New("token issued in the future")
	}
	if claims.AuthTime > now+clockSkew {
		return nil, errors.New("token auth_time is in the future")
	}
	if claims.Aud != v.projectID {
		return nil, fmt.Errorf("unexpected token audience %q", claims.Aud)
	}
	expectedIssuer := "https://securetoken.google.com/" + v.projectID
	if claims.Iss != expectedIssuer {
		return nil, fmt.Errorf("unexpected token issuer %q", claims.Iss)
	}
	uid := claims.Sub
	if uid == "" {
		uid = claims.UserID
	}
	if uid == "" {
		return nil, errors.New("token missing subject uid")
	}

	emailLower := strings.ToLower(strings.TrimSpace(claims.Email))
	if len(v.allowedEmails) > 0 {
		if !claims.EmailVerified {
			return nil, errors.New("verified email required for allowlisted access")
		}
		if _, ok := v.allowedEmails[emailLower]; !ok {
			return nil, fmt.Errorf("email %q is not authorized", emailLower)
		}
	}

	return &AuthUser{
		UID:           uid,
		Email:         emailLower,
		EmailVerified: claims.EmailVerified,
		Name:          claims.Name,
	}, nil
}

func (v *FirebaseVerifier) getPublicKey(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.RLock()
	if time.Now().Before(v.expiresAt) {
		if key, ok := v.certs[kid]; ok {
			v.mu.RUnlock()
			return key, nil
		}
	}
	v.mu.RUnlock()

	if err := v.refreshCerts(ctx); err != nil {
		return nil, err
	}

	v.mu.RLock()
	defer v.mu.RUnlock()
	key, ok := v.certs[kid]
	if !ok {
		return nil, fmt.Errorf("signing key %q not found", kid)
	}
	return key, nil
}

func (v *FirebaseVerifier) refreshCerts(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.certsURL, nil)
	if err != nil {
		return err
	}
	resp, err := v.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("fetch firebase public certs: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("firebase certs endpoint returned %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	var pemMap map[string]string
	if err := json.Unmarshal(body, &pemMap); err != nil {
		return fmt.Errorf("decode firebase certs JSON: %w", err)
	}

	parsed := make(map[string]*rsa.PublicKey, len(pemMap))
	for kid, pemStr := range pemMap {
		block, _ := pem.Decode([]byte(pemStr))
		if block == nil {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			continue
		}
		if rsaKey, ok := cert.PublicKey.(*rsa.PublicKey); ok {
			parsed[kid] = rsaKey
		}
	}
	if len(parsed) == 0 {
		return errors.New("no valid RSA certificates returned by firebase")
	}

	ttl := 1 * time.Hour
	if cc := resp.Header.Get("Cache-Control"); cc != "" {
		if m := maxAgeRe.FindStringSubmatch(cc); len(m) == 2 {
			if secs, err := strconv.Atoi(m[1]); err == nil && secs > 0 {
				ttl = time.Duration(secs) * time.Second
			}
		}
	}

	v.mu.Lock()
	v.certs = parsed
	v.expiresAt = time.Now().Add(ttl)
	v.mu.Unlock()
	return nil
}

func extractBearerToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	// Also allow ?token=... for <img src="/api/maps/{id}/image?token=..."> and <a download> in AUTH_MODE=all
	if qTok := strings.TrimSpace(r.URL.Query().Get("token")); qTok != "" {
		return qTok
	}
	return ""
}
