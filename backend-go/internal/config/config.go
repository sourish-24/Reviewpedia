package config

import (
	"errors"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// Config holds the application configuration loaded from environment variables and .env files.
type Config struct {
	Port                string
	MongoURI            string
	DBName              string
	JWTSecret           string
	CloudinaryCloudName string
	CloudinaryAPIKey    string
	CloudinaryAPISecret string
	ResendAPIKey        string
	ResendFromEmail     string
	GeminiAPIKey        string
	TavilyAPIKey        string
	GinMode             string
	FrontendURL         string
}

// Load loads configuration from environment variables and optionally from .env files.
// Returns an error if required variables (MONGODB_URI, JWT_SECRET) are missing.
func Load() (*Config, error) {
	// Attempt to load .env from several common candidate paths; ignore failure if not present
	candidatePaths := []string{".env", "backend/.env", "../.env", "../backend/.env", "../../backend/.env"}
	for _, path := range candidatePaths {
		if _, err := os.Stat(path); err == nil {
			_ = godotenv.Load(path)
			break
		}
	}

	mongoURI := strings.TrimSpace(os.Getenv("MONGODB_URI"))
	if mongoURI == "" {
		return nil, errors.New("MONGODB_URI environment variable is required")
	}

	jwtSecret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if jwtSecret == "" {
		return nil, errors.New("JWT_SECRET environment variable is required")
	}

	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "3001"
	}

	dbName := strings.TrimSpace(os.Getenv("DB_NAME"))
	if dbName == "" {
		// Mongoose connects to "test" by default when the MongoDB URI has no database name path
		dbName = "test"
	}

	resendFrom := strings.TrimSpace(os.Getenv("RESEND_FROM_EMAIL"))
	if resendFrom == "" {
		resendFrom = "onboarding@resend.dev"
	}

	ginMode := strings.TrimSpace(os.Getenv("GIN_MODE"))
	if ginMode == "" {
		ginMode = "debug"
	}

	cfg := &Config{
		Port:                port,
		MongoURI:            mongoURI,
		DBName:              dbName,
		JWTSecret:           jwtSecret,
		CloudinaryCloudName: strings.TrimSpace(os.Getenv("CLOUDINARY_CLOUD_NAME")),
		CloudinaryAPIKey:    strings.TrimSpace(os.Getenv("CLOUDINARY_API_KEY")),
		CloudinaryAPISecret: strings.TrimSpace(os.Getenv("CLOUDINARY_API_SECRET")),
		ResendAPIKey:        strings.TrimSpace(os.Getenv("RESEND_API_KEY")),
		ResendFromEmail:     resendFrom,
		GeminiAPIKey:        strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		TavilyAPIKey:        strings.TrimSpace(os.Getenv("TAVILY_API_KEY")),
		GinMode:             ginMode,
		FrontendURL:         strings.TrimSpace(os.Getenv("FRONTEND_URL")),
	}

	return cfg, nil
}
