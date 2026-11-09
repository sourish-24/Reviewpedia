package utils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Metadata represents Open Graph, Twitter Card, and standard HTML link preview metadata.
type Metadata struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Image       string `json:"image"`
	SiteName    string `json:"siteName"`
}

// MaxMetadataReadBytes limits the HTML payload to 1 MB to prevent memory exhaustion.
const MaxMetadataReadBytes = 1024 * 1024 // 1 MB

var (
	whitespaceRegex = regexp.MustCompile(`\s+`)

	// Reserved and documentation IP subnets to block for SSRF defense
	blockedCIDRs = []*net.IPNet{
		mustParseCIDR("0.0.0.0/8"),
		mustParseCIDR("10.0.0.0/8"),
		mustParseCIDR("100.64.0.0/10"), // Carrier-grade NAT
		mustParseCIDR("127.0.0.0/8"),    // Loopback
		mustParseCIDR("169.254.0.0/16"), // Link-local / Cloud metadata (e.g. AWS/GCP 169.254.169.254)
		mustParseCIDR("172.16.0.0/12"),  // Private
		mustParseCIDR("192.0.0.0/24"),   // IETF protocol assignments
		mustParseCIDR("192.0.2.0/24"),   // TEST-NET-1
		mustParseCIDR("192.168.0.0/16"), // Private
		mustParseCIDR("198.18.0.0/15"),  // Benchmarking
		mustParseCIDR("198.51.100.0/24"),// TEST-NET-2
		mustParseCIDR("203.0.113.0/24"), // TEST-NET-3
		mustParseCIDR("224.0.0.0/4"),    // Multicast
		mustParseCIDR("240.0.0.0/4"),    // Reserved
		mustParseCIDR("255.255.255.255/32"), // Broadcast
		// IPv6 subnets
		mustParseCIDR("::/128"),         // Unspecified
		mustParseCIDR("::1/128"),       // Loopback
		mustParseCIDR("fc00::/7"),      // Unique local address
		mustParseCIDR("fe80::/10"),     // Link-local unicast
		mustParseCIDR("ff00::/8"),      // Multicast
		mustParseCIDR("2001:db8::/32"), // Documentation
	}
)

func mustParseCIDR(s string) *net.IPNet {
	_, ipNet, err := net.ParseCIDR(s)
	if err != nil {
		panic(fmt.Sprintf("invalid CIDR %s: %v", s, err))
	}
	return ipNet
}

// IsBlockedIP verifies whether an IP is private, loopback, link-local, multicast, or reserved.
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}

	// Unwrap IPv4-mapped IPv6 addresses (e.g. ::ffff:127.0.0.1)
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}

	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}

	for _, cidr := range blockedCIDRs {
		if cidr.Contains(ip) {
			return true
		}
	}

	return false
}

// IsBlockedHost checks if a hostname or domain name is a loopback or internal address.
func IsBlockedHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return true
	}

	// Strip port if present
	if hostOnly, _, err := net.SplitHostPort(h); err == nil {
		h = hostOnly
	}

	h = strings.TrimSuffix(h, ".")

	if h == "localhost" || strings.HasSuffix(h, ".localhost") ||
		strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return true
	}

	// If the host is a raw IP literal
	if ip := net.ParseIP(h); ip != nil {
		return IsBlockedIP(ip)
	}

	return false
}

// createSSRFSafeTransport builds an http.Transport with custom DNS resolution that drops
// connection attempts to private, loopback, or reserved IP ranges.
func createSSRFSafeTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	return &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}

			if IsBlockedHost(host) {
				return nil, fmt.Errorf("SSRF defense: blocked host '%s'", host)
			}

			ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
			if err != nil {
				return nil, fmt.Errorf("DNS lookup error for '%s': %w", host, err)
			}

			if len(ips) == 0 {
				return nil, fmt.Errorf("no IP addresses resolved for '%s'", host)
			}

			var dialIP net.IP
			for _, ip := range ips {
				if IsBlockedIP(ip) {
					return nil, fmt.Errorf("SSRF defense: blocked IP '%s' resolved for '%s'", ip.String(), host)
				}
				if dialIP == nil {
					dialIP = ip
				}
			}

			dialAddr := net.JoinHostPort(dialIP.String(), port)
			return dialer.DialContext(ctx, network, dialAddr)
		},
		MaxIdleConns:        50,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 5 * time.Second,
	}
}

// createSSRFSafeClient returns an http.Client with a 10s timeout and safe transport.
func createSSRFSafeClient() *http.Client {
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: createSSRFSafeTransport(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if req.URL == nil {
				return errors.New("redirect URL is nil")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("unsupported redirect scheme: %s", req.URL.Scheme)
			}
			if IsBlockedHost(req.URL.Hostname()) {
				return fmt.Errorf("SSRF defense: redirect target blocked '%s'", req.URL.Hostname())
			}
			return nil
		},
	}
}

// Fetch fetches Open Graph, Twitter Card, or standard HTML metadata for a given URL.
// It applies strict SSRF defenses, a 10-second timeout, a WhatsApp User-Agent header,
// and bounds response reading to 1 MB.
func Fetch(urlStr string) (*Metadata, error) {
	return FetchMetadata(urlStr)
}

// FetchMetadata is an alias for Fetch.
func FetchMetadata(urlStr string) (*Metadata, error) {
	client := createSSRFSafeClient()
	return FetchWithClient(urlStr, client)
}

// FetchWithClient performs the fetch using a provided http.Client. Useful for testing.
func FetchWithClient(urlStr string, client *http.Client) (*Metadata, error) {
	urlStr = strings.TrimSpace(urlStr)
	if urlStr == "" {
		return nil, errors.New("empty URL")
	}

	if !strings.HasPrefix(strings.ToLower(urlStr), "http://") &&
		!strings.HasPrefix(strings.ToLower(urlStr), "https://") {
		urlStr = "https://" + urlStr
	}

	parsedURL, err := url.Parse(urlStr)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}

	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return nil, fmt.Errorf("invalid URL scheme: %s", parsedURL.Scheme)
	}

	req, err := http.NewRequest(http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("User-Agent", "WhatsApp/2.21.12.21 A")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/webp,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch error: %w", err)
	}
	defer resp.Body.Close()

	finalURL := resp.Request.URL.String()
	if finalURL == "" {
		finalURL = urlStr
	}

	limitedReader := io.LimitReader(resp.Body, MaxMetadataReadBytes)
	return ExtractMetadata(limitedReader, finalURL)
}

// ExtractMetadata parses HTML from an io.Reader and extracts Open Graph / Twitter Card / HTML metadata.
func ExtractMetadata(r io.Reader, baseURL string) (*Metadata, error) {
	// Read into a buffer up to MaxMetadataReadBytes
	limitedReader := io.LimitReader(r, MaxMetadataReadBytes)

	doc, err := html.Parse(limitedReader)
	if err != nil {
		return nil, fmt.Errorf("failed to parse HTML: %w", err)
	}

	var (
		ogTitle        string
		twitterTitle   string
		htmlTitle      string
		ogDesc         string
		twitterDesc    string
		metaDesc       string
		ogImage        string
		ogImageSecure  string
		twitterImage   string
		twitterImageSrc string
		linkImageSrc   string
		ogSiteName     string
	)

	var traverse func(*html.Node)
	traverse = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			switch tag {
			case "meta":
				var prop, name, content string
				for _, attr := range n.Attr {
					key := strings.ToLower(attr.Key)
					switch key {
					case "property":
						prop = strings.ToLower(attr.Val)
					case "name":
						name = strings.ToLower(attr.Val)
					case "content":
						content = attr.Val
					}
				}

				switch prop {
				case "og:title":
					if ogTitle == "" {
						ogTitle = content
					}
				case "og:description":
					if ogDesc == "" {
						ogDesc = content
					}
				case "og:image":
					if ogImage == "" {
						ogImage = content
					}
				case "og:image:secure_url":
					if ogImageSecure == "" {
						ogImageSecure = content
					}
				case "og:site_name":
					if ogSiteName == "" {
						ogSiteName = content
					}
				}

				switch name {
				case "twitter:title":
					if twitterTitle == "" {
						twitterTitle = content
					}
				case "twitter:description":
					if twitterDesc == "" {
						twitterDesc = content
					}
				case "twitter:image":
					if twitterImage == "" {
						twitterImage = content
					}
				case "twitter:image:src":
					if twitterImageSrc == "" {
						twitterImageSrc = content
					}
				case "description":
					if metaDesc == "" {
						metaDesc = content
					}
				}

			case "title":
				if htmlTitle == "" {
					var textBuilder strings.Builder
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						if c.Type == html.TextNode {
							textBuilder.WriteString(c.Data)
						}
					}
					htmlTitle = textBuilder.String()
				}

			case "link":
				var rel, href string
				for _, attr := range n.Attr {
					key := strings.ToLower(attr.Key)
					if key == "rel" {
						rel = strings.ToLower(attr.Val)
					} else if key == "href" {
						href = attr.Val
					}
				}
				if rel == "image_src" && linkImageSrc == "" {
					linkImageSrc = href
				}
			}
		}

		for c := n.FirstChild; c != nil; c = c.NextSibling {
			traverse(c)
		}
	}

	traverse(doc)

	// Determine Title: og:title -> twitter:title -> <title>
	title := ogTitle
	if title == "" {
		title = twitterTitle
	}
	if title == "" {
		title = htmlTitle
	}
	title = cleanString(title)

	// Determine Description: og:description -> twitter:description -> meta[description]
	description := ogDesc
	if description == "" {
		description = twitterDesc
	}
	if description == "" {
		description = metaDesc
	}
	description = cleanString(description)

	// Determine Image: og:image -> og:image:secure_url -> twitter:image -> twitter:image:src -> link[image_src]
	image := ogImage
	if image == "" {
		image = ogImageSecure
	}
	if image == "" {
		image = twitterImage
	}
	if image == "" {
		image = twitterImageSrc
	}
	if image == "" {
		image = linkImageSrc
	}
	image = strings.TrimSpace(image)

	// Resolve relative image URLs against baseURL
	if image != "" && !strings.HasPrefix(strings.ToLower(image), "http://") &&
		!strings.HasPrefix(strings.ToLower(image), "https://") {
		if base, err := url.Parse(baseURL); err == nil {
			if rel, err := url.Parse(image); err == nil {
				image = base.ResolveReference(rel).String()
			}
		}
	}

	// Determine SiteName: og:site_name -> host without www.
	siteName := strings.TrimSpace(ogSiteName)
	if siteName == "" || len(siteName) > 50 {
		if base, err := url.Parse(baseURL); err == nil {
			h := base.Hostname()
			h = strings.TrimPrefix(h, "www.")
			siteName = h
		}
	}

	return &Metadata{
		URL:         baseURL,
		Title:       title,
		Description: description,
		Image:       image,
		SiteName:    siteName,
	}, nil
}

func cleanString(s string) string {
	s = strings.ReplaceAll(s, `\r`, " ")
	s = strings.ReplaceAll(s, `\n`, " ")
	s = strings.ReplaceAll(s, `\t`, " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	s = whitespaceRegex.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}
