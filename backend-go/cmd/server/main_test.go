package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestMaskURI(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "MongoDB URI with credentials",
			input:    "mongodb+srv://adminUser:superSecretPass123@cluster0.mongodb.net/reviewpedia?retryWrites=true&w=majority",
			expected: "mongodb+srv://adminUser:xxxxx@cluster0.mongodb.net/reviewpedia?retryWrites=true&w=majority",
		},
		{
			name:     "MongoDB URI without credentials",
			input:    "mongodb://localhost:27017/reviewpedia",
			expected: "mongodb://localhost:27017/reviewpedia",
		},
		{
			name:     "Standard HTTP URL with auth",
			input:    "http://user:password@example.com/api",
			expected: "http://user:xxxxx@example.com/api",
		},
		{
			name:     "Malformed URI fallback",
			input:    "cache_object:some-long-string-identifier-here",
			expected: "cache...here",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := maskURI(tt.input)
			if strings.Contains(result, "superSecretPass123") || strings.Contains(result, "password") {
				t.Fatalf("maskURI leaked secret credentials in result: %s", result)
			}
			if result != tt.expected {
				t.Errorf("maskURI() = %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestHealthCheckRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	healthHandler := func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":   "ok",
			"database": "connected",
		})
	}
	router.GET("/health", healthHandler)
	router.GET("/api/health", healthHandler)

	endpoints := []string{"/health", "/api/health"}
	for _, ep := range endpoints {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodGet, ep, nil)
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Endpoint %s returned status %d, want 200", ep, w.Code)
		}
		if !strings.Contains(w.Body.String(), `"status":"ok"`) {
			t.Fatalf("Endpoint %s response %s does not contain 'ok'", ep, w.Body.String())
		}
	}
}

func TestIsAllowedOrigin(t *testing.T) {
	tests := []struct {
		name        string
		origin      string
		frontendURL string
		allowed     bool
	}{
		{"Localhost port 5173", "http://localhost:5173", "", true},
		{"Localhost port 3000", "http://localhost:3000", "", true},
		{"Localhost without port", "http://localhost", "", true},
		{"127.0.0.1 port 8080", "http://127.0.0.1:8080", "", true},
		{"Apex domain reviewpedia.co.in", "https://reviewpedia.co.in", "", true},
		{"Subdomain www.reviewpedia.co.in", "https://www.reviewpedia.co.in", "", true},
		{"Subdomain dev.reviewpedia.co.in", "https://dev.reviewpedia.co.in", "", true},
		{"Vercel preview app", "https://reviewpedia-app.vercel.app", "", true},
		{"Configured custom FrontendURL match", "https://my-custom-domain.com", "https://my-custom-domain.com", true},
		{"Configured custom FrontendURL with trailing slash", "https://my-custom-domain.com", "https://my-custom-domain.com/", true},

		// Rejected origins
		{"Empty origin", "", "", false},
		{"Untrusted evil domain", "https://evil.com", "", false},
		{"Phishing reviewpedia domain", "https://evil-reviewpedia.co.in.fake.com", "", false},
		{"Suffix attack on vercel.app", "https://evilvercel.app", "", false},
		{"Suffix attack on reviewpedia.co.in", "https://fakereviewpedia.co.in", "", false},
		{"Random IP address", "http://192.168.1.100:3000", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isAllowedOrigin(tt.origin, tt.frontendURL)
			if got != tt.allowed {
				t.Errorf("isAllowedOrigin(%q, %q) = %v, want %v", tt.origin, tt.frontendURL, got, tt.allowed)
			}
		})
	}
}

func TestCORSMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	frontendURL := "https://custom-staging.com"
	router.Use(func(c *gin.Context) {
		origin := c.Request.Header.Get("Origin")
		if origin != "" && isAllowedOrigin(origin, frontendURL) {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, accept, origin, Cache-Control, X-Requested-With")
			c.Header("Access-Control-Allow-Methods", "POST, OPTIONS, GET, PUT, PATCH, DELETE")
		}

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	})

	router.GET("/test", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	// 1. Allowed Origin
	req, _ := http.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Errorf("expected Access-Control-Allow-Origin to be reflected for localhost, got %q", w.Header().Get("Access-Control-Allow-Origin"))
	}
	if w.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Errorf("expected Access-Control-Allow-Credentials 'true', got %q", w.Header().Get("Access-Control-Allow-Credentials"))
	}

	// 2. Untrusted Origin
	reqUntrusted, _ := http.NewRequest(http.MethodGet, "/test", nil)
	reqUntrusted.Header.Set("Origin", "https://malicious-site.com")
	wUntrusted := httptest.NewRecorder()
	router.ServeHTTP(wUntrusted, reqUntrusted)

	if wUntrusted.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("expected Access-Control-Allow-Origin to be empty for malicious site, got %q", wUntrusted.Header().Get("Access-Control-Allow-Origin"))
	}
	if wUntrusted.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("expected Access-Control-Allow-Credentials to be empty for malicious site, got %q", wUntrusted.Header().Get("Access-Control-Allow-Credentials"))
	}

	// 3. OPTIONS preflight with allowed origin
	reqOptions, _ := http.NewRequest(http.MethodOptions, "/test", nil)
	reqOptions.Header.Set("Origin", "https://reviewpedia.co.in")
	wOptions := httptest.NewRecorder()
	router.ServeHTTP(wOptions, reqOptions)

	if wOptions.Code != http.StatusNoContent {
		t.Errorf("expected status 204 No Content for OPTIONS, got %d", wOptions.Code)
	}
	if wOptions.Header().Get("Access-Control-Allow-Origin") != "https://reviewpedia.co.in" {
		t.Errorf("expected Access-Control-Allow-Origin for OPTIONS, got %q", wOptions.Header().Get("Access-Control-Allow-Origin"))
	}
}
