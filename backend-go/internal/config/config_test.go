package config_test

import (
	"os"
	"testing"

	"reviewpedia-backend/internal/config"
)

func TestConfig_Validation(t *testing.T) {
	// Preserve existing env to restore after test
	origMongo := os.Getenv("MONGODB_URI")
	origJWT := os.Getenv("JWT_SECRET")
	origPort := os.Getenv("PORT")
	defer func() {
		if origMongo != "" {
			_ = os.Setenv("MONGODB_URI", origMongo)
		} else {
			_ = os.Unsetenv("MONGODB_URI")
		}
		if origJWT != "" {
			_ = os.Setenv("JWT_SECRET", origJWT)
		} else {
			_ = os.Unsetenv("JWT_SECRET")
		}
		if origPort != "" {
			_ = os.Setenv("PORT", origPort)
		} else {
			_ = os.Unsetenv("PORT")
		}
	}()

	_ = os.Unsetenv("MONGODB_URI")
	_ = os.Unsetenv("JWT_SECRET")
	_ = os.Unsetenv("PORT")

	// Test missing MONGODB_URI and JWT_SECRET
	_, err := config.Load()
	if err == nil {
		t.Fatal("expected error when MONGODB_URI and JWT_SECRET are missing, got nil")
	}

	// Set MONGODB_URI only, missing JWT_SECRET
	_ = os.Setenv("MONGODB_URI", "mongodb://localhost:27017/reviewpedia")
	_, err = config.Load()
	if err == nil {
		t.Fatal("expected error when JWT_SECRET is missing, got nil")
	}

	// Set JWT_SECRET as well, now should succeed
	_ = os.Setenv("JWT_SECRET", "supersecretjwtkey123")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("expected config to load successfully, got: %v", err)
	}

	// Check default port
	if cfg.Port != "3001" {
		t.Errorf("expected default Port to be 3001, got %s", cfg.Port)
	}

	if cfg.MongoURI != "mongodb://localhost:27017/reviewpedia" {
		t.Errorf("expected MongoURI to match env, got %s", cfg.MongoURI)
	}

	if cfg.JWTSecret != "supersecretjwtkey123" {
		t.Errorf("expected JWTSecret to match env, got %s", cfg.JWTSecret)
	}

	// Test custom PORT and FRONTEND_URL
	_ = os.Setenv("PORT", "8080")
	_ = os.Setenv("FRONTEND_URL", "https://staging.reviewpedia.co.in")
	cfg, err = config.Load()
	if err != nil {
		t.Fatalf("expected config to load with custom port, got: %v", err)
	}
	if cfg.Port != "8080" {
		t.Errorf("expected Port to be 8080, got %s", cfg.Port)
	}
	if cfg.FrontendURL != "https://staging.reviewpedia.co.in" {
		t.Errorf("expected FrontendURL to match env, got %s", cfg.FrontendURL)
	}
}
