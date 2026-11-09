package services_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
)

func TestExtractPublicID(t *testing.T) {
	tests := []struct {
		url      string
		expected string
	}{
		{
			url:      "https://res.cloudinary.com/demo/image/upload/reviewpedia/sample.jpg",
			expected: "reviewpedia/sample",
		},
		{
			url:      "https://res.cloudinary.com/demo/image/upload/v1612345678/reviewpedia/my_photo.png",
			expected: "reviewpedia/my_photo",
		},
		{
			url:      "https://res.cloudinary.com/demo/video/upload/reviewpedia/clip.mp4",
			expected: "reviewpedia/clip",
		},
		{
			url:      "https://res.cloudinary.com/demo/image/upload/v1700000000/reviewpedia_chat/chat_img.jpg",
			expected: "reviewpedia_chat/chat_img",
		},
		{
			url:      "https://example.com/external/image.jpg",
			expected: "",
		},
	}

	for _, tt := range tests {
		got := services.ExtractPublicID(tt.url)
		if got != tt.expected {
			t.Errorf("ExtractPublicID(%q) = %q, expected %q", tt.url, got, tt.expected)
		}
	}
}

func TestCheckQuota(t *testing.T) {
	// Under quota
	err := services.CheckQuota(50*1024*1024, 10*1024*1024)
	if err != nil {
		t.Errorf("expected no error under quota, got: %v", err)
	}

	// Exactly at limit
	err = services.CheckQuota(100*1024*1024, 28*1024*1024)
	if err != nil {
		t.Errorf("expected no error at exact limit, got: %v", err)
	}

	// Exceeds 128 MB limit
	err = services.CheckQuota(120*1024*1024, 10*1024*1024)
	if err == nil {
		t.Fatal("expected quota exceeded error, got nil")
	}
	if !strings.Contains(err.Error(), "128 MB") {
		t.Errorf("expected error message to mention 128 MB, got: %v", err)
	}
}

func TestMediaService_Upload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/upload") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		_ = r.ParseMultipartForm(10 << 20)
		folder := r.FormValue("folder")
		if folder != "reviewpedia" {
			http.Error(w, "invalid folder", http.StatusBadRequest)
			return
		}

		resp := map[string]interface{}{
			"secure_url":    "https://res.cloudinary.com/demo/image/upload/reviewpedia/test1234.jpg",
			"bytes":         2048,
			"resource_type": "image",
			"public_id":     "reviewpedia/test1234",
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	svc := services.NewMediaService("demo", "key123", "secret456")
	svc.SetBaseURL(server.URL)

	item, err := svc.Upload(context.Background(), "test.jpg", []byte("fake image data"), "image/jpeg")
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}

	if item.URL != "https://res.cloudinary.com/demo/image/upload/reviewpedia/test1234.jpg" {
		t.Errorf("unexpected URL: %s", item.URL)
	}
	if item.Type != "image" {
		t.Errorf("unexpected Type: %s", item.Type)
	}
	if item.Size != 2048 {
		t.Errorf("unexpected Size: %d", item.Size)
	}
}

func TestMediaService_ParallelDelete(t *testing.T) {
	var deleteCount int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/destroy") {
			atomic.AddInt32(&deleteCount, 1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result": "ok"}`))
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	svc := services.NewMediaService("demo", "key123", "secret456")
	svc.SetBaseURL(server.URL)

	items := []models.MediaItem{
		{Type: "image", URL: "https://res.cloudinary.com/demo/image/upload/reviewpedia/pic1.jpg", Size: 100},
		{Type: "image", URL: "https://res.cloudinary.com/demo/image/upload/reviewpedia/pic2.jpg", Size: 200},
		{Type: "video", URL: "https://res.cloudinary.com/demo/video/upload/reviewpedia/vid1.mp4", Size: 300},
	}

	svc.DeleteMediaParallel(context.Background(), items)

	if atomic.LoadInt32(&deleteCount) != 3 {
		t.Fatalf("expected 3 parallel deletions, got %d", atomic.LoadInt32(&deleteCount))
	}
}
