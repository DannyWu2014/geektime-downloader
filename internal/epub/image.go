package epub

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/nicoxiang/geektime-downloader/internal/geektime"
)

// ImageFetcher fetches image bytes and optional Content-Type for a given URL.
type ImageFetcher func(ctx context.Context, imgURL string) (data []byte, contentType string, err error)

var defaultHTTPClient = &http.Client{
	Timeout: 20 * time.Second,
}

// DefaultImageFetcher downloads an image using standard HTTP GET with Geektime headers.
func DefaultImageFetcher(ctx context.Context, imgURL string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imgURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set(geektime.Origin, geektime.DefaultBaseURL)
	req.Header.Set(geektime.UserAgent, geektime.DefaultUserAgent)

	resp, err := defaultHTTPClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("unexpected status code %d for image %s", resp.StatusCode, imgURL)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	return data, resp.Header.Get("Content-Type"), nil
}

// detectImageMediaType resolves a canonical MIME type and file extension for image bytes.
func detectImageMediaType(imgURL string, headerContentType string, data []byte) (mediaType string, ext string) {
	if headerContentType != "" {
		if mt, _, err := mime.ParseMediaType(headerContentType); err == nil {
			if e, ok := imageExtForMIME(mt); ok {
				return mt, e
			}
		}
	}

	if len(data) > 0 {
		detected := http.DetectContentType(data)
		if mt, _, err := mime.ParseMediaType(detected); err == nil {
			if e, ok := imageExtForMIME(mt); ok {
				return mt, e
			}
		}
	}

	if parsed, err := url.Parse(imgURL); err == nil {
		urlExt := strings.ToLower(path.Ext(parsed.Path))
		switch urlExt {
		case ".jpg", ".jpeg":
			return "image/jpeg", ".jpg"
		case ".png":
			return "image/png", ".png"
		case ".gif":
			return "image/gif", ".gif"
		case ".webp":
			return "image/webp", ".webp"
		case ".svg":
			return "image/svg+xml", ".svg"
		}
	}

	return "image/jpeg", ".jpg"
}

func imageExtForMIME(mt string) (string, bool) {
	switch strings.ToLower(mt) {
	case "image/jpeg", "image/jpg":
		return ".jpg", true
	case "image/png":
		return ".png", true
	case "image/gif":
		return ".gif", true
	case "image/webp":
		return ".webp", true
	case "image/svg+xml":
		return ".svg", true
	default:
		return "", false
	}
}
