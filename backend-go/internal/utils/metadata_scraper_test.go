package utils_test

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"reviewpedia-backend/internal/utils"
)

func TestIsBlockedIP(t *testing.T) {
	blockedCases := []string{
		"127.0.0.1",
		"127.0.0.2",
		"::1",
		"10.0.0.1",
		"10.255.255.255",
		"172.16.0.1",
		"172.31.255.255",
		"192.168.1.1",
		"192.168.0.254",
		"169.254.169.254", // AWS/GCP metadata service
		"169.254.1.1",
		"0.0.0.0",
		"::",
		"100.64.0.1", // Carrier-grade NAT
		"192.0.2.1",  // Documentation TEST-NET-1
		"198.51.100.1",
		"203.0.113.1",
		"224.0.0.1",   // Multicast
		"240.0.0.1",   // Reserved
		"255.255.255.255",
		"::ffff:127.0.0.1", // IPv4-mapped IPv6 loopback
		"::ffff:10.0.0.1",   // IPv4-mapped IPv6 private
		"::ffff:169.254.169.254",
	}

	for _, ipStr := range blockedCases {
		ip := net.ParseIP(ipStr)
		if ip == nil {
			t.Fatalf("failed to parse IP: %s", ipStr)
		}
		if !utils.IsBlockedIP(ip) {
			t.Errorf("expected IP %s to be blocked, but it was not", ipStr)
		}
	}

	allowedCases := []string{
		"8.8.8.8",
		"1.1.1.1",
		"142.250.190.46", // Google
		"104.244.42.1",   // Twitter
		"2607:f8b0:4005:805::200e",
	}

	for _, ipStr := range allowedCases {
		ip := net.ParseIP(ipStr)
		if ip == nil {
			t.Fatalf("failed to parse IP: %s", ipStr)
		}
		if utils.IsBlockedIP(ip) {
			t.Errorf("expected IP %s to be allowed, but it was blocked", ipStr)
		}
	}
}

func TestIsBlockedHost(t *testing.T) {
	blockedHosts := []string{
		"localhost",
		"localhost.",
		"sub.localhost",
		"127.0.0.1",
		"::1",
		"169.254.169.254",
		"app.local",
		"service.internal",
	}

	for _, h := range blockedHosts {
		if !utils.IsBlockedHost(h) {
			t.Errorf("expected host %s to be blocked, but it was not", h)
		}
	}

	allowedHosts := []string{
		"google.com",
		"amazon.in",
		"flipkart.com",
		"github.com",
	}

	for _, h := range allowedHosts {
		if utils.IsBlockedHost(h) {
			t.Errorf("expected host %s to be allowed, but it was blocked", h)
		}
	}
}

func TestExtractMetadata_OpenGraph(t *testing.T) {
	htmlContent := `
	<!DOCTYPE html>
	<html>
	<head>
		<meta property="og:title" content="boAt Rockerz 450 Bluetooth Headphone" />
		<meta property="og:description" content="Up to 15 hours playtime, 40mm dynamic drivers, padded ear cushions." />
		<meta property="og:image" content="https://images.example.com/boat-450.jpg" />
		<meta property="og:site_name" content="boAt Lifestyle" />
		<title>boAt Rockerz 450 - Buy Online</title>
	</head>
	<body>
		<h1>Product Page</h1>
	</body>
	</html>
	`

	meta, err := utils.ExtractMetadata(strings.NewReader(htmlContent), "https://www.boat-lifestyle.com/products/rockerz-450")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if meta.Title != "boAt Rockerz 450 Bluetooth Headphone" {
		t.Errorf("expected title 'boAt Rockerz 450 Bluetooth Headphone', got '%s'", meta.Title)
	}
	if meta.Description != "Up to 15 hours playtime, 40mm dynamic drivers, padded ear cushions." {
		t.Errorf("expected description 'Up to 15 hours playtime...', got '%s'", meta.Description)
	}
	if meta.Image != "https://images.example.com/boat-450.jpg" {
		t.Errorf("expected image 'https://images.example.com/boat-450.jpg', got '%s'", meta.Image)
	}
	if meta.SiteName != "boAt Lifestyle" {
		t.Errorf("expected siteName 'boAt Lifestyle', got '%s'", meta.SiteName)
	}
	if meta.URL != "https://www.boat-lifestyle.com/products/rockerz-450" {
		t.Errorf("expected URL 'https://www.boat-lifestyle.com/products/rockerz-450', got '%s'", meta.URL)
	}
}

func TestExtractMetadata_TwitterCardFallback(t *testing.T) {
	htmlContent := `
	<!DOCTYPE html>
	<html>
	<head>
		<meta name="twitter:title" content="Sony WH-1000XM5" />
		<meta name="twitter:description" content="Industry Leading Noise Canceling Wireless Headphones." />
		<meta name="twitter:image" content="/images/sony-xm5.png" />
		<title>Sony Headphone</title>
	</head>
	<body>
		<p>Sony Store</p>
	</body>
	</html>
	`

	meta, err := utils.ExtractMetadata(strings.NewReader(htmlContent), "https://electronics.sony.com/audio/headphones")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if meta.Title != "Sony WH-1000XM5" {
		t.Errorf("expected title 'Sony WH-1000XM5', got '%s'", meta.Title)
	}
	if meta.Description != "Industry Leading Noise Canceling Wireless Headphones." {
		t.Errorf("expected description 'Industry Leading Noise Canceling Wireless Headphones.', got '%s'", meta.Description)
	}
	// Relative image must be resolved to absolute URL
	if meta.Image != "https://electronics.sony.com/images/sony-xm5.png" {
		t.Errorf("expected resolved image 'https://electronics.sony.com/images/sony-xm5.png', got '%s'", meta.Image)
	}
	// Fallback siteName from hostname
	if meta.SiteName != "electronics.sony.com" {
		t.Errorf("expected siteName 'electronics.sony.com', got '%s'", meta.SiteName)
	}
}

func TestExtractMetadata_StandardHTMLFallback(t *testing.T) {
	htmlContent := `
	<!DOCTYPE html>
	<html>
	<head>
		<title>   Minimalist Ceramic Mug - Artisan Craft   </title>
		<meta name="description" content="   Handcrafted ceramic coffee mug with matte glaze finish.   " />
		<link rel="image_src" href="https://crafts.com/mug.webp" />
	</head>
	<body>
		<p>Hello World</p>
	</body>
	</html>
	`

	meta, err := utils.ExtractMetadata(strings.NewReader(htmlContent), "https://www.crafts.com/items/ceramic-mug")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if meta.Title != "Minimalist Ceramic Mug - Artisan Craft" {
		t.Errorf("expected trimmed title, got '%s'", meta.Title)
	}
	if meta.Description != "Handcrafted ceramic coffee mug with matte glaze finish." {
		t.Errorf("expected trimmed description, got '%s'", meta.Description)
	}
	if meta.Image != "https://crafts.com/mug.webp" {
		t.Errorf("expected image, got '%s'", meta.Image)
	}
	// www. stripped from hostname
	if meta.SiteName != "crafts.com" {
		t.Errorf("expected siteName 'crafts.com', got '%s'", meta.SiteName)
	}
}

func TestExtractMetadata_WhitespaceCleaning(t *testing.T) {
	htmlContent := `
	<!DOCTYPE html>
	<html>
	<head>
		<title>Line 1\n\n\t  Line   2\r\n   Line 3   </title>
		<meta name="description" content="First\n\nparagraph.\t\tSecond   paragraph." />
	</head>
	<body></body>
	</html>
	`

	meta, err := utils.ExtractMetadata(strings.NewReader(htmlContent), "https://example.com/test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if meta.Title != "Line 1 Line 2 Line 3" {
		t.Errorf("expected collapsed whitespace title, got '%s'", meta.Title)
	}
	if meta.Description != "First paragraph. Second paragraph." {
		t.Errorf("expected collapsed whitespace description, got '%s'", meta.Description)
	}
}

func TestExtractMetadata_SizeLimit(t *testing.T) {
	// Create an HTML payload larger than 1 MB
	prefix := `<!DOCTYPE html><html><head><title>Large Page</title><meta property="og:description" content="Description" />`
	padding := strings.Repeat("<!-- padding comment line -->\n", 40000) // ~1.2 MB
	suffix := `<meta property="og:site_name" content="BigSite" /></head><body>Big content</body></html>`

	fullHTML := prefix + padding + suffix
	meta, err := utils.ExtractMetadata(bytes.NewReader([]byte(fullHTML)), "https://bigsite.com/large")
	if err != nil {
		t.Fatalf("unexpected error on large HTML: %v", err)
	}

	if meta.Title != "Large Page" {
		t.Errorf("expected title 'Large Page', got '%s'", meta.Title)
	}
}

func TestFetch_SSRFBlocked(t *testing.T) {
	// Trying to fetch loopback or private IP directly via Fetch should fail with SSRF error
	testURLs := []string{
		"http://127.0.0.1:8080/admin",
		"http://localhost:3000/api",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/status",
		"http://192.168.1.1/router",
		"://invalid-url",
		"",
	}

	for _, u := range testURLs {
		meta, err := utils.Fetch(u)
		if err == nil {
			t.Errorf("expected SSRF or URL validation error for %s, but got metadata: %+v", u, meta)
		}
	}
}

func TestFetchWithClient_Success(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify headers
		if r.Header.Get("User-Agent") != "WhatsApp/2.21.12.21 A" {
			t.Errorf("expected WhatsApp user agent, got: %s", r.Header.Get("User-Agent"))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `
			<!DOCTYPE html>
			<html>
			<head>
				<meta property="og:title" content="Test Server Title" />
				<meta property="og:description" content="Test Server Description" />
				<meta property="og:image" content="/images/logo.png" />
				<meta property="og:site_name" content="Test Server" />
			</head>
			<body>OK</body>
			</html>
		`)
	}))
	defer ts.Close()

	// ts.Client() connects to 127.0.0.1 for the test server
	meta, err := utils.FetchWithClient(ts.URL, ts.Client())
	if err != nil {
		t.Fatalf("FetchWithClient failed: %v", err)
	}

	if meta.Title != "Test Server Title" {
		t.Errorf("expected 'Test Server Title', got '%s'", meta.Title)
	}
	if meta.Description != "Test Server Description" {
		t.Errorf("expected 'Test Server Description', got '%s'", meta.Description)
	}
	expectedImg := ts.URL + "/images/logo.png"
	if meta.Image != expectedImg {
		t.Errorf("expected image '%s', got '%s'", expectedImg, meta.Image)
	}
}
