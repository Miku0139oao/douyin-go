package douyin

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var routerDataRe = regexp.MustCompile(`window\._ROUTER_DATA\s*=\s*({.*?})\s*</script>`)

var metaTitleRe = regexp.MustCompile(`<meta[^>]+property="og:title"[^>]+content="([^"]+)"`)

var playAddrRe = regexp.MustCompile(`"play_addr"\s*:\s*\{[^}]*"url_list"\s*:\s*\["((?:[^"\\]|\\.)*)"\]`)

var playwmRe = regexp.MustCompile(`https?://[^\s"'<>]*playwm[^\s"'<>]*`)

// awemeIDRe extracts the post ID from /video/, /note/ and /slides/ paths,
// with or without the /share/ prefix.
var awemeIDRe = regexp.MustCompile(`/(?:share/)?(?:video|note|slides)/(\d{10,})`)

// followRedirect follows up to 5 redirects of a share link without reading
// bodies, and stops as soon as the URL carries a post ID.
func (r *Resolver) followRedirect(ctx context.Context, shortURL string) (string, error) {
	current := strings.TrimSpace(shortURL)
	if !r.isPublicHTTPURL(current) {
		return "", ErrUnsafeURL
	}
	client := r.newHTTPClient(5*time.Second, false)
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	for hop := 0; hop < 5; hop++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, current, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", browserUA)
		req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,zh-TW;q=0.8")
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		location := strings.TrimSpace(resp.Header.Get("Location"))
		resp.Body.Close()
		if location == "" || resp.StatusCode < 300 || resp.StatusCode >= 400 {
			return current, nil
		}
		resolved, err := resp.Request.URL.Parse(location)
		if err != nil {
			return "", err
		}
		next := resolved.String()
		if !r.isPublicHTTPURL(next) {
			return "", ErrUnsafeURL
		}
		current = next
		if canonicalizePageURL(current) != current && awemeIDRe.MatchString(current) {
			return current, nil
		}
	}
	return current, nil
}

// extractFromPage fetches a share page and extracts media from the embedded
// router data, the legacy play_addr markup, or — as a last resort — the web
// detail API. A WAF challenge is solved and the page fetched once more.
func (r *Resolver) extractFromPage(ctx context.Context, pageURL string) (mp4URL, title, coverURL, avatarURL, authorName string, images []string, err error) {
	if !r.isPublicHTTPURL(pageURL) {
		return "", "", "", "", "", nil, ErrUnsafeURL
	}
	client := r.newHTTPClient(r.opts.HTTPTimeout, true)

	html, err := fetchHTML(ctx, client, pageURL)
	if err != nil {
		return "", "", "", "", "", nil, err
	}
	if isWAFChallenge(html) {
		if cookie, ok := solveWAFChallenge(html); ok {
			applyWAFCookie(r.jar, pageURL, cookie)
			html, err = fetchHTML(ctx, client, pageURL)
			if err != nil {
				return "", "", "", "", "", nil, err
			}
		}
	}

	mp4URL, title, coverURL, avatarURL, authorName, images = parseRouterMedia(html, r.opts.MaxPlaySize)
	if title == "" {
		if m := metaTitleRe.FindStringSubmatch(html); len(m) > 1 {
			title = htmlUnescape(m[1])
		}
	}
	if mp4URL == "" {
		mp4URL = playURLFromHTML(html)
	}
	if mp4URL != "" || len(images) > 0 {
		return mp4URL, title, coverURL, avatarURL, authorName, images, nil
	}
	if id := awemeIDFromURL(pageURL); id != "" {
		r.ensureTtwid(ctx, client)
		if jmp4, jtitle, jcover, javatar, jauthor, jimgs, _ := r.fetchItemJSON(ctx, client, pageURL, id); jmp4 != "" || len(jimgs) > 0 {
			if jtitle == "" {
				jtitle = title
			}
			return jmp4, jtitle, jcover, javatar, jauthor, jimgs, nil
		}
	}
	return "", title, coverURL, avatarURL, authorName, images, ErrVideoNotFound
}

func fetchHTML(ctx context.Context, client *http.Client, pageURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,zh-TW;q=0.8")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 5*1024*1024))
	if err != nil {
		return "", err
	}
	return string(bodyBytes), nil
}

// parseRouterMedia reads window._ROUTER_DATA of a share page and returns the
// playable video URL, description, cover, avatar, author nickname and images.
// maxBytes is the preferred video size bound (see Options.MaxPlaySize).
func parseRouterMedia(html string, maxBytes int64) (mp4URL, title, coverURL, avatarURL, authorName string, images []string) {
	m := routerDataRe.FindStringSubmatch(html)
	if len(m) < 2 {
		return "", "", "", "", "", nil
	}

	jsonStr := m[1]
	var routerData map[string]interface{}
	if err := json.Unmarshal([]byte(jsonStr), &routerData); err != nil {
		return "", "", "", "", "", nil
	}

	loaderData, ok := routerData["loaderData"].(map[string]interface{})
	if !ok {
		return "", "", "", "", "", nil
	}

	var videoPage map[string]interface{}
	for _, key := range []string{"video_(id)/page", "note_(id)/page", "slides_(id)/page", "video_layout", "video_page", "note_page", "slides_page"} {
		if vp, ok := loaderData[key].(map[string]interface{}); ok {
			videoPage = vp
			break
		}
	}
	if videoPage == nil {
		return "", "", "", "", "", nil
	}

	videoInfoRes, ok := videoPage["videoInfoRes"].(map[string]interface{})
	if !ok {
		return "", "", "", "", "", nil
	}

	itemList, ok := videoInfoRes["item_list"].([]interface{})
	if !ok || len(itemList) == 0 {
		return "", "", "", "", "", nil
	}

	item, ok := itemList[0].(map[string]interface{})
	if !ok {
		return "", "", "", "", "", nil
	}

	if desc, ok := item["desc"].(string); ok {
		title = desc
	}

	if video, ok := item["video"].(map[string]interface{}); ok {
		mp4URL, _ = playURLFromVideoMap(video, maxBytes)
		if cover, ok := video["cover"].(map[string]interface{}); ok {
			if u := firstURLFrom(cover); u != "" {
				coverURL = u
			}
		}
	}

	if author, ok := item["author"].(map[string]interface{}); ok {
		if nickname, ok := author["nickname"].(string); ok {
			authorName = nickname
		}
		avatarKeys := []string{"avatar_thumb", "avatar_medium", "avatar"}
		for _, key := range avatarKeys {
			if avatar, ok := author[key].(map[string]interface{}); ok {
				if u := firstURLFrom(avatar); u != "" {
					avatarURL = u
					break
				}
			}
		}
	}

	if imagesList, ok := item["images"].([]interface{}); ok && len(imagesList) > 0 {
		for _, img := range imagesList {
			if imgMap, ok := img.(map[string]interface{}); ok {
				images = appendURL(images, firstURLFrom(imgMap))
			}
		}
	}

	if len(images) == 0 {
		if bitrates, ok := item["img_bitrate"].([]interface{}); ok {
			for _, bitrate := range bitrates {
				bitrateMap, ok := bitrate.(map[string]interface{})
				if !ok {
					continue
				}
				if bitrateImages, ok := bitrateMap["images"].([]interface{}); ok {
					for _, img := range bitrateImages {
						if imgMap, ok := img.(map[string]interface{}); ok {
							images = appendURL(images, firstURLFrom(imgMap))
						}
					}
				}
				if len(images) > 0 {
					break
				}
			}
		}
	}

	if len(images) == 0 {
		if imageInfos, ok := item["image_infos"].([]interface{}); ok {
			for _, info := range imageInfos {
				infoMap, ok := info.(map[string]interface{})
				if !ok {
					continue
				}
				for _, key := range []string{"display_image", "label_large", "label_thumb", "download_url"} {
					if imgMap, ok := infoMap[key].(map[string]interface{}); ok {
						images = appendURL(images, firstURLFrom(imgMap))
						break
					}
				}
			}
		}
	}

	return mp4URL, title, coverURL, avatarURL, authorName, images
}

func playURLFromHTML(html string) string {
	if m := playAddrRe.FindStringSubmatch(html); len(m) > 1 {
		return firstPlayableURL(unescapeUnicode(m[1]))
	}
	if m := playwmRe.FindString(html); m != "" {
		return firstPlayableURL(unescapeUnicode(m))
	}
	return ""
}

func awemeIDFromURL(pageURL string) string {
	m := awemeIDRe.FindStringSubmatch(pageURL)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

// unescapeUnicode decodes \uXXXX escapes in s.
func unescapeUnicode(s string) string {
	var result strings.Builder
	i := 0
	for i < len(s) {
		if i+5 < len(s) && s[i] == '\\' && s[i+1] == 'u' {
			hex := s[i+2 : i+6]
			var r rune
			for _, c := range hex {
				r <<= 4
				switch {
				case c >= '0' && c <= '9':
					r |= rune(c - '0')
				case c >= 'a' && c <= 'f':
					r |= rune(c-'a') + 10
				case c >= 'A' && c <= 'F':
					r |= rune(c-'A') + 10
				}
			}
			result.WriteRune(r)
			i += 6
			continue
		}
		result.WriteByte(s[i])
		i++
	}
	return result.String()
}

func htmlUnescape(s string) string {
	s = strings.ReplaceAll(s, "&amp;", "&")
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")
	s = strings.ReplaceAll(s, "&quot;", "\"")
	s = strings.ReplaceAll(s, "&#39;", "'")
	s = strings.ReplaceAll(s, "&#x2F;", "/")
	return s
}

// ----- shared helpers used by the page and API parsers -----

// playURLFromVideoMap picks a playable URL from a video object. Candidates
// come from bit_rate[].play_addr and play_addr / play_addr_h264 / download_addr.
//
// With maxBytes > 0 it returns the largest candidate not exceeding maxBytes,
// falling back to the smallest candidate when every stream is bigger. With
// maxBytes <= 0 the largest candidate with a known size wins.
func playURLFromVideoMap(video map[string]interface{}, maxBytes int64) (string, int64) {
	type cand struct {
		url  string
		size int64
	}
	var cands []cand
	add := func(obj map[string]interface{}) {
		u := firstPlayableURL(firstURLFrom(obj))
		if u == "" {
			return
		}
		cands = append(cands, cand{url: u, size: jsonInt64(obj["data_size"])})
	}
	if brs, ok := video["bit_rate"].([]interface{}); ok {
		for _, bitrate := range brs {
			br, ok := bitrate.(map[string]interface{})
			if !ok {
				continue
			}
			if play, ok := br["play_addr"].(map[string]interface{}); ok {
				add(play)
			}
		}
	}
	for _, key := range []string{"play_addr", "play_addr_h264", "download_addr"} {
		if obj, ok := video[key].(map[string]interface{}); ok {
			add(obj)
		}
	}
	if len(cands) == 0 {
		return "", 0
	}
	if maxBytes <= 0 {
		maxBytes = math.MaxInt64
	}
	var best cand
	for _, c := range cands {
		if c.size > 0 && c.size <= maxBytes && c.size >= best.size {
			best = c
		}
	}
	if best.url != "" {
		return best.url, best.size
	}
	best = cands[0]
	for _, c := range cands[1:] {
		if c.size > 0 && (best.size == 0 || c.size < best.size) {
			best = c
		}
	}
	return best.url, best.size
}

func jsonInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	case string:
		i, _ := strconv.ParseInt(n, 10, 64)
		return i
	}
	return 0
}

// firstPlayableURL upgrades a watermark play URL to the clean "/play/" form
// and drops audio-only (music) tracks.
func firstPlayableURL(raw string) string {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), "/playwm/", "/play/")
	if raw == "" || strings.Contains(raw, ".mp3") {
		return ""
	}
	return raw
}

func firstURLFrom(obj map[string]interface{}) string {
	urlList, ok := obj["url_list"].([]interface{})
	if !ok || len(urlList) == 0 {
		return ""
	}
	for _, raw := range urlList {
		if u, ok := raw.(string); ok && strings.TrimSpace(u) != "" {
			return strings.TrimSpace(u)
		}
	}
	return ""
}

func appendURL(urls []string, url string) []string {
	url = strings.TrimSpace(url)
	if url == "" {
		return urls
	}
	for _, existing := range urls {
		if existing == url {
			return urls
		}
	}
	return append(urls, url)
}

func withABogus(rawQuery string) string {
	rawQuery = strings.TrimSpace(rawQuery)
	if rawQuery == "" {
		return rawQuery
	}
	ab := GenerateABogus(rawQuery)
	if ab == "" {
		return rawQuery
	}
	return rawQuery + "&a_bogus=" + url.QueryEscape(ab)
}
