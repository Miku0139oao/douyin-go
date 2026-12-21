package douyin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"time"
)

const ttwidTTL = 6 * time.Hour

// ensureTtwid fetches https://live.douyin.com/ once per ttwidTTL so the shared
// cookie jar holds a fresh ttwid cookie for API requests.
func (r *Resolver) ensureTtwid(ctx context.Context, client *http.Client) {
	r.ttwidMu.Lock()
	defer r.ttwidMu.Unlock()
	if !r.ttwidAt.IsZero() && time.Since(r.ttwidAt) < ttwidTTL {
		return
	}
	if client == nil {
		client = r.newHTTPClient(3*time.Second, true)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://live.douyin.com/", nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", apiUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
	r.ttwidAt = time.Now()
}

// fetchItemJSON queries the web detail API for awemeID, signed with a_bogus.
// It returns zero values when the request or parse fails.
func (r *Resolver) fetchItemJSON(ctx context.Context, client *http.Client, pageURL, awemeID string) (mp4URL, title, coverURL, avatarURL, authorName string, images []string, playSize int64) {
	rawQuery := "device_platform=webapp&aid=6383&channel=channel_pc_web&aweme_id=" + url.QueryEscape(awemeID) + "&pc_client_type=1&version_code=190500&version_name=19.5.0&cookie_enabled=true&browser_language=zh-CN&browser_platform=Win32&browser_name=Chrome&browser_online=true&engine_name=Blink&os_name=Windows&os_version=10&platform=PC&screen_width=1920&screen_height=1080&browser_version=90.0.4430.212&cpu_core_num=8&device_memory=8&msToken="
	endpoint := "https://www.douyin.com/aweme/v1/web/aweme/detail/?" + withABogus(rawQuery)
	body, err := r.fetchJSON(ctx, client, endpoint, "https://www.douyin.com/")
	if err != nil || len(body) == 0 {
		return "", "", "", "", "", nil, 0
	}
	return parseItemJSON(body, r.opts.MaxPlaySize)
}

func (r *Resolver) fetchJSON(ctx context.Context, client *http.Client, rawURL, referer string) ([]byte, error) {
	if !r.isPublicHTTPURL(rawURL) {
		return nil, ErrUnsafeURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", apiUA)
	req.Header.Set("Accept", "application/json,text/plain,*/*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	req.Header.Set("Agw-Js-Conv", "str")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
}

// parseItemJSON parses a web detail API response (item_list, aweme_detail, or
// the same wrapped in "data").
func parseItemJSON(body []byte, maxBytes int64) (mp4URL, title, coverURL, avatarURL, authorName string, images []string, playSize int64) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return "", "", "", "", "", nil, 0
	}
	var item map[string]any
	if list, ok := root["item_list"].([]any); ok && len(list) > 0 {
		item, _ = list[0].(map[string]any)
	}
	if item == nil {
		if detail, ok := root["aweme_detail"].(map[string]any); ok {
			item = detail
		}
	}
	if item == nil {
		if data, ok := root["data"].(map[string]any); ok {
			if list, ok := data["item_list"].([]any); ok && len(list) > 0 {
				item, _ = list[0].(map[string]any)
			}
			if item == nil {
				if detail, ok := data["aweme_detail"].(map[string]any); ok {
					item = detail
				}
			}
		}
	}
	if item == nil {
		return "", "", "", "", "", nil, 0
	}
	if desc, ok := item["desc"].(string); ok {
		title = desc
	}
	if video, ok := item["video"].(map[string]any); ok {
		mp4URL, playSize = playURLFromVideoMap(video, maxBytes)
		if cover, ok := video["cover"].(map[string]any); ok {
			coverURL = firstURLFrom(cover)
		}
	}
	if author, ok := item["author"].(map[string]any); ok {
		if nickname, ok := author["nickname"].(string); ok {
			authorName = nickname
		}
		for _, key := range []string{"avatar_thumb", "avatar_medium", "avatar"} {
			if avatar, ok := author[key].(map[string]any); ok {
				if u := firstURLFrom(avatar); u != "" {
					avatarURL = u
					break
				}
			}
		}
	}
	if imagesList, ok := item["images"].([]any); ok {
		for _, img := range imagesList {
			if imgMap, ok := img.(map[string]any); ok {
				images = appendURL(images, firstURLFrom(imgMap))
			}
		}
	}
	return mp4URL, title, coverURL, avatarURL, authorName, images, playSize
}
