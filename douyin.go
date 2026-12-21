// Package douyin resolves Douyin (抖音) share links into playable video URLs,
// image-post galleries and post metadata.
//
// Resolve follows v.douyin.com short-link redirects, parses the share page's
// embedded data (window._ROUTER_DATA and legacy play_addr markup), solves the
// page's JavaScript proof-of-work WAF challenge when one is served, and falls
// back to the web detail API signed with a_bogus. Outbound requests are
// restricted to public HTTP(S) addresses (SSRF guard), and an HTTP proxy can
// be used for Douyin API and CDN hosts.
//
// Basic usage:
//
//	info, err := douyin.Resolve(ctx, "https://v.douyin.com/iRNBho6/")
//	if err != nil {
//		log.Fatal(err)
//	}
//	fmt.Println(info.Title, info.MP4URL)
//
// Or with a reusable Resolver:
//
//	r := douyin.New(douyin.Options{
//		MaxPlaySize: 25 << 20, // prefer a stream under 25 MiB
//		Logf:        log.Printf,
//	})
//	info, err := r.Resolve(ctx, rawURL)
package douyin

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ErrVideoNotFound is returned when a page or API response contains neither
// a playable video URL nor image-post images.
var ErrVideoNotFound = errors.New("douyin: video not found in page")

// ErrUnsafeURL is returned when a URL is not a public HTTP(S) address
// (non-HTTP scheme, localhost, private / loopback / link-local IP, ...).
var ErrUnsafeURL = errors.New("douyin: blocked non-public URL")

// Info is the parsed result of a Douyin post (video, note or slides).
type Info struct {
	// MP4URL is the unwatermarked ("/play/") video URL. Empty for image posts.
	MP4URL string
	// Title is the post description (desc).
	Title string
	// CoverURL is the video cover image URL.
	CoverURL string
	// AvatarURL is the author's avatar image URL.
	AvatarURL string
	// AuthorName is the author's nickname.
	AuthorName string
	// WebPageURL is the canonical share page URL
	// (https://www.iesdouyin.com/share/<video|note>/<id>/).
	WebPageURL string
	// PlaySize is the video size in bytes when known, 0 otherwise.
	PlaySize int64
	// Images holds image URLs for an image post (圖文 / slides).
	Images []string
	// IsImagePost reports whether the post is an image gallery rather than a video.
	IsImagePost bool
}

// Options configures a Resolver. The zero value picks the defaults.
type Options struct {
	// ProxyURL routes requests to Douyin API and CDN hosts through an HTTP(S)
	// proxy ("http://host:port"). Short-link redirects (v.douyin.com) and
	// live.douyin.com always connect directly. When empty, the DOUYIN_HTTP_PROXY
	// environment variable is read for every request.
	ProxyURL string

	// MaxPlaySize is the preferred upper bound on the video size in bytes.
	// The resolver picks the highest-quality stream not exceeding it and falls
	// back to the smallest stream when every stream exceeds it.
	// Zero means no bound: the highest-quality stream wins.
	MaxPlaySize int64

	// HTTPTimeout bounds each page / API request. Default 8s.
	HTTPTimeout time.Duration

	// DownloadTimeout bounds a whole Download call. Default 45s.
	DownloadTimeout time.Duration

	// CacheTTL is how long resolve results are cached. Default 15 minutes;
	// a negative value disables caching.
	CacheTTL time.Duration

	// CacheSize is the maximum number of cached results. Default 256.
	CacheSize int

	// Logf receives debug logs (short URL -> page URL, size fallbacks).
	// Nil disables logging.
	Logf func(format string, args ...any)
}

// Resolver resolves Douyin links and keeps cookies, caches and connection
// state. A Resolver is safe for concurrent use by multiple goroutines.
type Resolver struct {
	opts Options
	jar  http.CookieJar

	proxy    *url.URL
	proxySet bool

	ttwidMu sync.Mutex
	ttwidAt time.Time

	cacheMu sync.Mutex
	cache   map[string]cacheItem

	ipMu    sync.Mutex
	ipCache map[string]ipCacheEntry

	lookupIP func(host string) ([]net.IP, error)
}

// New creates a Resolver. The zero Options value picks the defaults.
func New(opts Options) *Resolver {
	if opts.HTTPTimeout <= 0 {
		opts.HTTPTimeout = 8 * time.Second
	}
	if opts.DownloadTimeout <= 0 {
		opts.DownloadTimeout = 45 * time.Second
	}
	if opts.CacheTTL == 0 {
		opts.CacheTTL = defaultCacheTTL
	}
	if opts.CacheSize <= 0 {
		opts.CacheSize = defaultCacheSize
	}
	jar, _ := cookiejar.New(nil)
	r := &Resolver{
		opts:     opts,
		jar:      jar,
		cache:    map[string]cacheItem{},
		ipCache:  map[string]ipCacheEntry{},
		lookupIP: net.LookupIP,
	}
	if strings.TrimSpace(opts.ProxyURL) != "" {
		r.proxySet = true
		if u, err := parseProxyURL(opts.ProxyURL); err == nil {
			r.proxy = u
		}
	}
	return r
}

var defaultResolver = New(Options{})

// Resolve resolves a Douyin share link with the default resolver.
// Use New to customize options.
func Resolve(ctx context.Context, rawURL string) (*Info, error) {
	return defaultResolver.Resolve(ctx, rawURL)
}

// Warmup warms the default resolver's ttwid session.
func Warmup(ctx context.Context) {
	defaultResolver.Warmup(ctx)
}

// Download downloads media with the default resolver.
func Download(ctx context.Context, mediaURL string, limit int64) (string, []byte, error) {
	return defaultResolver.Download(ctx, mediaURL, limit)
}

// Warmup pre-fetches the live.douyin.com ttwid cookie so later API requests
// are less likely to be rejected. It is safe to call in a goroutine.
func (r *Resolver) Warmup(ctx context.Context) {
	r.ensureTtwid(ctx, nil)
}

// Resolve resolves a Douyin share link — a v.douyin.com short link or a
// www.douyin.com / www.iesdouyin.com /video/, /note/ or /slides/ URL — into
// the video URL (or image list) and post metadata.
//
// The share page and the web detail API are queried concurrently; whichever
// returns usable media first wins. Successful results are cached for CacheTTL.
func (r *Resolver) Resolve(ctx context.Context, rawURL string) (*Info, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, ErrVideoNotFound
	}
	if cached := r.loadCache(rawURL); cached != nil {
		return cached, nil
	}
	longURL, err := r.followRedirect(ctx, rawURL)
	if err != nil {
		return nil, fmt.Errorf("douyin: follow redirect: %w", err)
	}
	pageURL := canonicalizePageURL(longURL)
	r.logf("短網址 %s → 長網址 %s", rawURL, pageURL)

	id := awemeIDFromURL(pageURL)
	if id == "" {
		id = awemeIDFromURL(longURL)
	}
	cacheKeys := []string{rawURL, pageURL}
	if id != "" {
		cacheKeys = append(cacheKeys, "id:"+id)
	}
	if cached := r.loadCache(cacheKeys[1:]...); cached != nil {
		r.storeCache(cached, rawURL)
		return cached, nil
	}

	type found struct {
		info *Info
		err  error
	}
	results := make(chan found, 2)
	go func() {
		if id == "" {
			results <- found{err: ErrVideoNotFound}
			return
		}
		go r.ensureTtwid(context.WithoutCancel(ctx), nil)
		client := r.newHTTPClient(r.opts.HTTPTimeout, true)
		mp4URL, title, coverURL, avatarURL, authorName, images, playSize := r.fetchItemJSON(ctx, client, pageURL, id)
		info := r.infoFromParts(pageURL, mp4URL, title, coverURL, avatarURL, authorName, images, playSize)
		if info == nil {
			results <- found{err: ErrVideoNotFound}
			return
		}
		results <- found{info: info}
	}()
	go func() {
		mp4URL, title, coverURL, avatarURL, authorName, images, err := r.extractFromPage(ctx, pageURL)
		if err != nil {
			results <- found{err: err}
			return
		}
		info := r.infoFromParts(pageURL, mp4URL, title, coverURL, avatarURL, authorName, images, 0)
		if info == nil {
			results <- found{err: ErrVideoNotFound}
			return
		}
		results <- found{info: info}
	}()

	var lastErr error
	for i := 0; i < 2; i++ {
		res := <-results
		if res.info != nil {
			r.storeCache(res.info, cacheKeys...)
			return res.info, nil
		}
		if res.err != nil {
			lastErr = res.err
		}
	}
	if lastErr == nil {
		lastErr = ErrVideoNotFound
	}
	return nil, lastErr
}

// infoFromParts builds an Info, dropping media URLs that are not public HTTP(S).
// It returns nil when no usable media remains.
func (r *Resolver) infoFromParts(pageURL, mp4URL, title, coverURL, avatarURL, authorName string, images []string, playSize int64) *Info {
	mp4URL = r.publicHTTPURLOrEmpty(mp4URL)
	coverURL = r.publicHTTPURLOrEmpty(coverURL)
	avatarURL = r.publicHTTPURLOrEmpty(avatarURL)
	images = r.filterPublicHTTPURLs(images)
	if mp4URL == "" && len(images) == 0 {
		return nil
	}
	return &Info{
		MP4URL:      mp4URL,
		Title:       title,
		CoverURL:    coverURL,
		AvatarURL:   avatarURL,
		AuthorName:  authorName,
		WebPageURL:  pageURL,
		PlaySize:    playSize,
		Images:      images,
		IsImagePost: len(images) > 0 && mp4URL == "",
	}
}

func (r *Resolver) logf(format string, args ...any) {
	if r.opts.Logf != nil {
		r.opts.Logf(format, args...)
	}
}

// ----- resolve cache -----

const (
	defaultCacheTTL  = 15 * time.Minute
	defaultCacheSize = 256
)

type cacheItem struct {
	info Info
	at   time.Time
}

func cloneInfo(info *Info) *Info {
	if info == nil {
		return nil
	}
	out := *info
	if info.Images != nil {
		out.Images = append([]string(nil), info.Images...)
	}
	return &out
}

func cacheKey(raw string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(raw), "/"))
}

func (r *Resolver) loadCache(keys ...string) *Info {
	if r.opts.CacheTTL < 0 {
		return nil
	}
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	now := time.Now()
	for _, key := range keys {
		key = cacheKey(key)
		if key == "" {
			continue
		}
		item, ok := r.cache[key]
		if !ok {
			continue
		}
		if now.Sub(item.at) > r.opts.CacheTTL {
			delete(r.cache, key)
			continue
		}
		return cloneInfo(&item.info)
	}
	return nil
}

func (r *Resolver) storeCache(info *Info, keys ...string) {
	if info == nil || r.opts.CacheTTL < 0 {
		return
	}
	cloned := cloneInfo(info)
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	if len(r.cache) >= r.opts.CacheSize {
		oldestKey := ""
		var oldest time.Time
		for k, v := range r.cache {
			if oldestKey == "" || v.at.Before(oldest) {
				oldestKey = k
				oldest = v.at
			}
		}
		if oldestKey != "" {
			delete(r.cache, oldestKey)
		}
	}
	now := time.Now()
	for _, key := range keys {
		key = cacheKey(key)
		if key == "" {
			continue
		}
		r.cache[key] = cacheItem{info: *cloned, at: now}
	}
}

// resetCaches clears the resolve cache and the DNS cache. Used by tests.
func (r *Resolver) resetCaches() {
	r.cacheMu.Lock()
	r.cache = map[string]cacheItem{}
	r.cacheMu.Unlock()
	r.ipMu.Lock()
	r.ipCache = map[string]ipCacheEntry{}
	r.ipMu.Unlock()
}
