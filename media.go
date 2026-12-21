package douyin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// DefaultDownloadLimit is the byte limit Download applies when limit <= 0.
const DefaultDownloadLimit = 64 << 20

// Download fetches Douyin media (video, cover or images) with the page
// User-Agent and Referer needed by the CDN, so Info.MP4URL, Info.CoverURL and
// Info.Images can be saved directly.
//
// limit is the maximum number of bytes to read; values <= 0 use
// DefaultDownloadLimit. The returned name is a file name guessed from the
// Content-Type (douyin.mp4, cover.jpg, cover.png, cover.webp, cover.gif, ...).
// Only public HTTP(S) URLs are fetched.
func (r *Resolver) Download(ctx context.Context, mediaURL string, limit int64) (name string, data []byte, err error) {
	if !r.isPublicHTTPURL(mediaURL) {
		return "", nil, ErrUnsafeURL
	}
	if limit <= 0 {
		limit = DefaultDownloadLimit
	}
	client := r.newHTTPClient(r.opts.DownloadTimeout, false)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, mediaURL, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", apiUA)
	req.Header.Set("Referer", "https://www.douyin.com/")
	req.Header.Set("Accept", "*/*")
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", nil, fmt.Errorf("douyin: download: http %d", resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return "", nil, fmt.Errorf("douyin: file too large: %d", resp.ContentLength)
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return "", nil, err
	}
	if int64(len(data)) > limit {
		return "", nil, fmt.Errorf("douyin: file too large: %d", len(data))
	}
	name = "douyin.bin"
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	switch {
	case strings.Contains(ct, "mp4") || strings.Contains(ct, "video"):
		name = "douyin.mp4"
	case strings.Contains(ct, "jpeg"), strings.Contains(ct, "jpg"):
		name = "cover.jpg"
	case strings.Contains(ct, "png"):
		name = "cover.png"
	case strings.Contains(ct, "webp"):
		name = "cover.webp"
	case strings.Contains(ct, "gif"):
		name = "cover.gif"
	case strings.Contains(ct, "image"):
		name = "cover.jpg"
	}
	return name, data, nil
}
