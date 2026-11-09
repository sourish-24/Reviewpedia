package services

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"reviewpedia-backend/internal/models"
)

// MaxMediaLimit is the maximum total upload storage allowed per user (128 MB).
const MaxMediaLimit int64 = 128 * 1024 * 1024

// CloudinaryFolder is the root folder name used for Reviewpedia media uploads.
const CloudinaryFolder = "reviewpedia"

// CheckQuota verifies that the user's total media storage does not exceed 128 MB.
func CheckQuota(currentUsage int64, additionalBytes int64) error {
	if currentUsage+additionalBytes > MaxMediaLimit {
		return errors.New("Storage limit reached! You have reached the 128 MB media upload limit. Please delete some reviews or chat media to free up space.")
	}
	return nil
}

// ExtractPublicID extracts the Cloudinary public_id (e.g. "reviewpedia/sample" or "reviewpedia_chat/sample") from a Cloudinary URL.
// Returns an empty string if the URL is not a Cloudinary URL.
func ExtractPublicID(rawURL string) string {
	if !strings.Contains(rawURL, "cloudinary.com") {
		return ""
	}

	// Look for known folder prefixes
	for _, folder := range []string{"reviewpedia_chat", CloudinaryFolder} {
		idx := strings.Index(rawURL, folder+"/")
		if idx != -1 {
			sub := rawURL[idx:]
			// Remove query params if any
			if qIdx := strings.Index(sub, "?"); qIdx != -1 {
				sub = sub[:qIdx]
			}
			// Strip file extension
			ext := path.Ext(sub)
			return strings.TrimSuffix(sub, ext)
		}
	}

	// Fallback to legacy split logic: folder/filename_no_ext
	parts := strings.Split(rawURL, "/")
	if len(parts) < 2 {
		return ""
	}
	lastPart := parts[len(parts)-1]
	if qIdx := strings.Index(lastPart, "?"); qIdx != -1 {
		lastPart = lastPart[:qIdx]
	}
	filename := strings.TrimSuffix(lastPart, path.Ext(lastPart))
	folder := parts[len(parts)-2]
	return fmt.Sprintf("%s/%s", folder, filename)
}

// GenerateCloudinarySignature generates a SHA-1 hex signature for Cloudinary API requests.
func GenerateCloudinarySignature(params map[string]string, secret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var sb strings.Builder
	for i, k := range keys {
		if i > 0 {
			sb.WriteString("&")
		}
		sb.WriteString(k)
		sb.WriteString("=")
		sb.WriteString(params[k])
	}
	sb.WriteString(secret)

	h := sha1.New()
	h.Write([]byte(sb.String()))
	return hex.EncodeToString(h.Sum(nil))
}

// MediaService handles direct HTTP multipart uploads and batch deletions to Cloudinary.
type MediaService struct {
	cloudName string
	apiKey    string
	apiSecret string
	baseURL   string
	client    *http.Client
}

// NewMediaService creates a new MediaService instance.
func NewMediaService(cloudName, apiKey, apiSecret string) *MediaService {
	baseURL := ""
	if cloudName != "" {
		baseURL = fmt.Sprintf("https://api.cloudinary.com/v1_1/%s", cloudName)
	}
	return &MediaService{
		cloudName: cloudName,
		apiKey:    apiKey,
		apiSecret: apiSecret,
		baseURL:   baseURL,
		client:    &http.Client{Timeout: 60 * time.Second},
	}
}

// SetBaseURL overrides the base URL (primarily used in tests with httptest.Server).
func (s *MediaService) SetBaseURL(url string) {
	s.baseURL = url
}

// Upload uploads a file (image or video) directly to Cloudinary using multipart/form-data into the default folder.
func (s *MediaService) Upload(ctx context.Context, filename string, data []byte, contentType string) (models.MediaItem, error) {
	return s.UploadToFolder(ctx, CloudinaryFolder, filename, data, contentType)
}

// UploadToFolder uploads a file directly to Cloudinary targeting a specified folder (e.g. "reviewpedia_chat").
func (s *MediaService) UploadToFolder(ctx context.Context, folder, filename string, data []byte, contentType string) (models.MediaItem, error) {
	if folder == "" {
		folder = CloudinaryFolder
	}

	resourceType := "image"
	lowerName := strings.ToLower(filename)
	if strings.HasPrefix(contentType, "video/") ||
		strings.HasSuffix(lowerName, ".mp4") ||
		strings.HasSuffix(lowerName, ".mov") ||
		strings.HasSuffix(lowerName, ".avi") ||
		strings.HasSuffix(lowerName, ".webm") {
		resourceType = "video"
	}

	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	sigParams := map[string]string{
		"folder":    folder,
		"timestamp": timestamp,
	}
	signature := GenerateCloudinarySignature(sigParams, s.apiSecret)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	_ = writer.WriteField("folder", folder)
	_ = writer.WriteField("timestamp", timestamp)
	_ = writer.WriteField("api_key", s.apiKey)
	_ = writer.WriteField("signature", signature)

	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
	if contentType != "" {
		h.Set("Content-Type", contentType)
	} else {
		h.Set("Content-Type", "application/octet-stream")
	}

	part, err := writer.CreatePart(h)
	if err != nil {
		return models.MediaItem{}, fmt.Errorf("failed to create multipart part: %w", err)
	}
	if _, err := part.Write(data); err != nil {
		return models.MediaItem{}, fmt.Errorf("failed to write file body: %w", err)
	}

	if err := writer.Close(); err != nil {
		return models.MediaItem{}, fmt.Errorf("failed to close multipart writer: %w", err)
	}

	endpoint := fmt.Sprintf("%s/%s/upload", s.baseURL, resourceType)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return models.MediaItem{}, fmt.Errorf("failed to construct upload request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := s.client.Do(req)
	if err != nil {
		return models.MediaItem{}, fmt.Errorf("cloudinary upload request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return models.MediaItem{}, fmt.Errorf("failed to read cloudinary response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return models.MediaItem{}, fmt.Errorf("cloudinary upload error (status %d): %s", resp.StatusCode, string(respBytes))
	}

	var parsed struct {
		SecureURL    string `json:"secure_url"`
		URL          string `json:"url"`
		Bytes        int64  `json:"bytes"`
		ResourceType string `json:"resource_type"`
		PublicID     string `json:"public_id"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return models.MediaItem{}, fmt.Errorf("failed to parse cloudinary response JSON: %w", err)
	}

	resultURL := parsed.SecureURL
	if resultURL == "" {
		resultURL = parsed.URL
	}
	size := parsed.Bytes
	if size <= 0 {
		size = int64(len(data))
	}

	resType := resourceType
	if parsed.ResourceType != "" {
		resType = parsed.ResourceType
	}

	return models.MediaItem{
		Type: resType,
		URL:  resultURL,
		Size: size,
	}, nil
}

// Delete destroys an asset on Cloudinary.
func (s *MediaService) Delete(ctx context.Context, publicID string, resourceType string) error {
	if publicID == "" {
		return nil
	}
	if resourceType == "" {
		resourceType = "image"
	}

	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	sigParams := map[string]string{
		"public_id": publicID,
		"timestamp": timestamp,
	}
	signature := GenerateCloudinarySignature(sigParams, s.apiSecret)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("public_id", publicID)
	_ = writer.WriteField("timestamp", timestamp)
	_ = writer.WriteField("api_key", s.apiKey)
	_ = writer.WriteField("signature", signature)
	_ = writer.Close()

	endpoint := fmt.Sprintf("%s/%s/destroy", s.baseURL, resourceType)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}

// DeleteMediaParallel deletes a slice of media items concurrently using goroutines.
func (s *MediaService) DeleteMediaParallel(ctx context.Context, items []models.MediaItem) {
	if len(items) == 0 {
		return
	}

	var wg sync.WaitGroup
	for _, item := range items {
		publicID := ExtractPublicID(item.URL)
		if publicID == "" {
			continue
		}

		wg.Add(1)
		go func(pid, resType string) {
			defer wg.Done()
			_ = s.Delete(ctx, pid, resType)
		}(publicID, item.Type)
	}

	wg.Wait()
}
