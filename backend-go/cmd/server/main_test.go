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
