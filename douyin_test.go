package douyin

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strconv"
	"testing"
)

func TestTrustedPublicHostAllowsDouyinWithoutDNS(t *testing.T) {
	if !isTrustedPublicHost("www.douyin.com") || !isTrustedPublicHost("v26-web.douyinvod.com") {
		t.Fatal("expected douyin CDN hosts to be trusted")
	}
	if isTrustedPublicHost("evil.example.com") || isTrustedPublicHost("127.0.0.1") {
		t.Fatal("untrusted hosts must still go through SSRF checks")
	}
	r := New(Options{})
	if !r.isPublicHTTPURL("https://www.iesdouyin.com/share/video/1/") {
		t.Fatal("trusted douyin share URL should skip DNS")
	}
}

func TestResolveCacheRoundTrip(t *testing.T) {
	r := New(Options{})
	info := &Info{MP4URL: "https://v.example.com/a.mp4", Title: "hi", Images: []string{"https://p.example.com/1.jpg"}}
	r.storeCache(info, "https://v.douyin.com/abc/", "id:123")
	got := r.loadCache("https://v.douyin.com/abc")
	if got == nil || got.Title != "hi" || got.MP4URL != info.MP4URL {
		t.Fatalf("cache miss: %+v", got)
	}
	got.Title = "mutated"
	got.Images[0] = "mutated"
	again := r.loadCache("id:123")
	if again == nil || again.Title != "hi" || again.Images[0] != "https://p.example.com/1.jpg" {
		t.Fatalf("cache should clone: %+v", again)
	}
}

func TestResolveCacheDisabledWithNegativeTTL(t *testing.T) {
	r := New(Options{CacheTTL: -1})
	r.storeCache(&Info{Title: "hi"}, "https://v.douyin.com/abc/")
	if got := r.loadCache("https://v.douyin.com/abc"); got != nil {
		t.Fatalf("cache should be disabled, got %+v", got)
	}
}

func TestInfoFromPartsDropsPrivateMedia(t *testing.T) {
	r := New(Options{})
	info := r.infoFromParts("https://www.iesdouyin.com/share/video/1/", "http://127.0.0.1/x.mp4", "t", "http://10.0.0.1/c.jpg", "http://192.168.0.5/avatar.jpg", "a", []string{"http://192.168.0.5/i.jpg"}, 0)
	if info != nil {
		t.Fatalf("private media should be dropped, got %+v", info)
	}
}

func TestInfoFromPartsMarksImagePost(t *testing.T) {
	r := New(Options{})
	info := r.infoFromParts("https://www.iesdouyin.com/share/note/1/", "", "t", "", "", "a", []string{"https://p.example.douyinpic.com/1.webp"}, 0)
	if info == nil || !info.IsImagePost || len(info.Images) != 1 {
		t.Fatalf("info = %+v, want image post with 1 image", info)
	}
}

func TestIsPublicHTTPURLRejectsPrivateAndNonHTTP(t *testing.T) {
	r := New(Options{})
	for _, raw := range []string{
		"http://127.0.0.1/",
		"http://169.254.169.254/latest/meta-data",
		"http://10.0.0.1/",
		"http://192.168.1.1/",
		"http://[::1]/",
		"http://localhost/",
		"file:///etc/passwd",
		"ftp://example.com/file",
		"",
		"not-a-url",
	} {
		if r.isPublicHTTPURL(raw) {
			t.Fatalf("isPublicHTTPURL(%q) = true, want false", raw)
		}
	}
	if !r.isPublicHTTPURL("https://1.1.1.1/path") {
		t.Fatal("public IPv4 HTTPS URL should be allowed")
	}
}

func TestParseRouterMediaReadsImagesFromImgBitrate(t *testing.T) {
	html := `<script>window._ROUTER_DATA = {"loaderData":{"note_(id)\u002Fpage":{"videoInfoRes":{"item_list":[{"desc":"note title","images":null,"img_bitrate":[{"name":"gear_480p","images":[{"url_list":["https:\u002F\u002Fp.example.com\u002Ffirst.webp"]},{"url_list":["https:\u002F\u002Fp.example.com\u002Fsecond.webp"]}]}],"author":{"nickname":"author","avatar_thumb":{"url_list":["https:\u002F\u002Fp.example.com\u002Favatar.webp"]}}}]}}}}</script>`

	_, title, _, avatarURL, authorName, images := parseRouterMedia(html, 0)

	if title != "note title" {
		t.Fatalf("title = %q, want note title", title)
	}
	if avatarURL != "https://p.example.com/avatar.webp" || authorName != "author" {
		t.Fatalf("author = %q avatar = %q, want parsed author metadata", authorName, avatarURL)
	}
	if len(images) != 2 {
		t.Fatalf("len(images) = %d, want 2", len(images))
	}
	if images[0] != "https://p.example.com/first.webp" || images[1] != "https://p.example.com/second.webp" {
		t.Fatalf("images = %#v, want decoded img_bitrate urls", images)
	}
}

func TestParseRouterMediaReadsSlidesPageImages(t *testing.T) {
	html := `<script>window._ROUTER_DATA = {"loaderData":{"slides_(id)\u002Fpage":{"videoInfoRes":{"item_list":[{"desc":"slides title","image_infos":[{"display_image":{"url_list":["https:\u002F\u002Fp.example.com\u002Fslide-a.webp"]}},{"label_large":{"url_list":["https:\u002F\u002Fp.example.com\u002Fslide-b.webp"]}}]}]}}}}</script>`

	_, title, _, _, _, images := parseRouterMedia(html, 0)

	if title != "slides title" {
		t.Fatalf("title = %q, want slides title", title)
	}
	if len(images) != 2 {
		t.Fatalf("len(images) = %d, want 2", len(images))
	}
	if images[0] != "https://p.example.com/slide-a.webp" || images[1] != "https://p.example.com/slide-b.webp" {
		t.Fatalf("images = %#v, want decoded image_infos urls", images)
	}
}

func TestWithABogusAppendsToken(t *testing.T) {
	got := withABogus("item_ids=1")
	if len(got) <= len("item_ids=1&a_bogus=") || got[:len("item_ids=1&a_bogus=")] != "item_ids=1&a_bogus=" {
		t.Fatalf("with = %q", got)
	}
}

func TestPlayURLFromVideoMapPrefersSmallEnoughBitrate(t *testing.T) {
	video := map[string]interface{}{
		"bit_rate": []interface{}{
			map[string]interface{}{"play_addr": map[string]interface{}{"url_list": []interface{}{"https://v.example.com/big.mp4"}, "data_size": float64(40 * 1024 * 1024)}},
			map[string]interface{}{"play_addr": map[string]interface{}{"url_list": []interface{}{"https://v.example.com/ok.mp4"}, "data_size": float64(8 * 1024 * 1024)}},
		},
	}
	u, size := playURLFromVideoMap(video, 25*1024*1024)
	if u != "https://v.example.com/ok.mp4" || size != 8*1024*1024 {
		t.Fatalf("got %s %d", u, size)
	}
}

func TestPlayURLFromVideoMapFallsBackToSmallest(t *testing.T) {
	video := map[string]interface{}{
		"bit_rate": []interface{}{
			map[string]interface{}{"play_addr": map[string]interface{}{"url_list": []interface{}{"https://v.example.com/huge.mp4"}, "data_size": float64(90 * 1024 * 1024)}},
			map[string]interface{}{"play_addr": map[string]interface{}{"url_list": []interface{}{"https://v.example.com/medium.mp4"}, "data_size": float64(40 * 1024 * 1024)}},
		},
	}
	u, size := playURLFromVideoMap(video, 25*1024*1024)
	if u != "https://v.example.com/medium.mp4" || size != 40*1024*1024 {
		t.Fatalf("got %s %d", u, size)
	}
}

func TestPlayURLFromVideoMapNoLimitPicksLargest(t *testing.T) {
	video := map[string]interface{}{
		"bit_rate": []interface{}{
			map[string]interface{}{"play_addr": map[string]interface{}{"url_list": []interface{}{"https://v.example.com/small.mp4"}, "data_size": float64(4 * 1024 * 1024)}},
			map[string]interface{}{"play_addr": map[string]interface{}{"url_list": []interface{}{"https://v.example.com/big.mp4"}, "data_size": float64(40 * 1024 * 1024)}},
		},
	}
	u, size := playURLFromVideoMap(video, 0)
	if u != "https://v.example.com/big.mp4" || size != 40*1024*1024 {
		t.Fatalf("got %s %d", u, size)
	}
}

func TestParseRouterMediaRespectsMaxBytes(t *testing.T) {
	html := `<script>window._ROUTER_DATA = {"loaderData":{"video_(id)/page":{"videoInfoRes":{"item_list":[{"desc":"hello","video":{"bit_rate":[{"play_addr":{"url_list":["https:\u002F\u002Fv.example.com\u002Fbig.mp4"],"data_size":40000000}},{"play_addr":{"url_list":["https:\u002F\u002Fv.example.com\u002Fsmall.mp4"],"data_size":8000000}}]}}]}}}}</script>`

	mp4, _, _, _, _, _ := parseRouterMedia(html, 25<<20)
	if mp4 != "https://v.example.com/small.mp4" {
		t.Fatalf("mp4 = %q, want small stream", mp4)
	}
	mp4, _, _, _, _, _ = parseRouterMedia(html, 0)
	if mp4 != "https://v.example.com/big.mp4" {
		t.Fatalf("mp4 = %q, want largest stream without a bound", mp4)
	}
}

func TestParseItemJSONReadsPlayAddr(t *testing.T) {
	body := []byte(`{"item_list":[{"desc":"hi","video":{"play_addr":{"url_list":["https://v.example.com/playwm/a"]},"cover":{"url_list":["https://p.example.com/c.webp"]}},"author":{"nickname":"n"}}]}`)
	mp4, title, cover, _, author, _, _ := parseItemJSON(body, 0)
	if title != "hi" || author != "n" {
		t.Fatalf("title/author = %q %q", title, author)
	}
	if mp4 != "https://v.example.com/play/a" {
		t.Fatalf("mp4 = %q", mp4)
	}
	if cover != "https://p.example.com/c.webp" {
		t.Fatalf("cover = %q", cover)
	}
}

func TestHostNeedsProxySkipsShortLinkAndLive(t *testing.T) {
	if hostNeedsProxy("v.douyin.com") || hostNeedsProxy("live.douyin.com") {
		t.Fatal("short link and live cookie host should be direct")
	}
	if !hostNeedsProxy("www.douyin.com") || !hostNeedsProxy("v26-web.douyinvod.com") {
		t.Fatal("API and CDN hosts should use proxy")
	}
}

func TestIsLoopbackProxyDial(t *testing.T) {
	proxy, err := url.Parse("http://127.0.0.1:17890")
	if err != nil {
		t.Fatal(err)
	}
	if !isLoopbackProxyDial("127.0.0.1", proxy) {
		t.Fatal("127.0.0.1 proxy dial should be allowed")
	}
	if isLoopbackProxyDial("1.1.1.1", proxy) {
		t.Fatal("public IP should not be treated as proxy dial")
	}
	if isLoopbackProxyDial("127.0.0.1", nil) {
		t.Fatal("loopback without proxy config should not bypass SSRF")
	}
}

func TestCanonicalizePageURLStripsTrackingQuery(t *testing.T) {
	raw := "https://www.iesdouyin.com/share/video/7668470846721856889/?from_ssr=1&did=abc&iid=def"
	got := canonicalizePageURL(raw)
	want := "https://www.iesdouyin.com/share/video/7668470846721856889/"
	if got != want {
		t.Fatalf("canonicalize = %q, want %q", got, want)
	}
	if got := canonicalizePageURL("https://www.douyin.com/video/7668470846721856889"); got != want {
		t.Fatalf("www.douyin.com canonicalize = %q, want %q", got, want)
	}
}

func TestCanonicalizeSlidesUsesNotePage(t *testing.T) {
	got := canonicalizePageURL("https://www.iesdouyin.com/share/slides/7656732579399910833/?region=CN&mid=7562381317225483059")
	want := "https://www.iesdouyin.com/share/note/7656732579399910833/"
	if got != want {
		t.Fatalf("canonicalize slides = %q, want %q", got, want)
	}
	if got := canonicalizePageURL("https://www.douyin.com/slides/7656732579399910833"); got != want {
		t.Fatalf("www slides canonicalize = %q, want %q", got, want)
	}
}

func TestParseRouterMediaReadsNoteImagesWithMusicPlayAddr(t *testing.T) {
	html := `<script>window._ROUTER_DATA = {"loaderData":{"note_(id)/page":{"videoInfoRes":{"item_list":[{"desc":"note title","images":[{"url_list":["https://p.example.douyinpic.com/one.webp"]},{"url_list":["https://p.example.douyinpic.com/two.webp"]}],"video":{"play_addr":{"url_list":["https://aweme.snssdk.com/aweme/v1/playwm/?video_id=https://lf26-music-east.douyinstatic.com/obj/a.mp3&ratio=720p&line=0"]}},"author":{"nickname":"author"}}]}}}}</script>`

	mp4, title, _, _, _, images := parseRouterMedia(html, 0)
	if title != "note title" {
		t.Fatalf("title = %q, want note title", title)
	}
	if mp4 != "" {
		t.Fatalf("mp4 = %q, want empty for an image post whose video field is the music track", mp4)
	}
	if len(images) != 2 || images[0] != "https://p.example.douyinpic.com/one.webp" || images[1] != "https://p.example.douyinpic.com/two.webp" {
		t.Fatalf("images = %#v, want both note images", images)
	}
	r := New(Options{})
	info := r.infoFromParts("https://www.iesdouyin.com/share/note/7656732579399910833/", mp4, title, "", "", "author", images, 0)
	if info == nil || !info.IsImagePost || len(info.Images) != 2 {
		t.Fatalf("info = %+v, want an image post with 2 images", info)
	}
}

func TestParseRouterMediaReadsPlayAddr(t *testing.T) {
	html := `<script>window._ROUTER_DATA = {"loaderData":{"video_(id)/page":{"videoInfoRes":{"item_list":[{"desc":"hello","video":{"play_addr":{"url_list":["https:\u002F\u002Fv.example.com\u002Fplaywm\u002Fclip"]},"cover":{"url_list":["https:\u002F\u002Fp.example.com\u002Fcover.webp"]}}}]}}}}</script>`

	mp4, title, cover, _, _, images := parseRouterMedia(html, 0)
	if title != "hello" {
		t.Fatalf("title = %q", title)
	}
	if mp4 != "https://v.example.com/play/clip" {
		t.Fatalf("mp4 = %q, want unwatermarked play url", mp4)
	}
	if cover != "https://p.example.com/cover.webp" {
		t.Fatalf("cover = %q", cover)
	}
	if len(images) != 0 {
		t.Fatalf("images = %#v", images)
	}
}

func TestSolveWAFChallenge(t *testing.T) {
	prefix := []byte("dy-waf-prefix")
	nonce := 42
	sum := sha256.Sum256(append(prefix, []byte(strconv.Itoa(nonce))...))
	raw := map[string]any{
		"v": map[string]any{
			"a": base64.StdEncoding.EncodeToString(prefix),
			"b": 1,
			"c": base64.StdEncoding.EncodeToString(sum[:]),
		},
		"s": "sig",
	}
	cs, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	html := `Please wait...<script nonce="argus-csp-token">window.WAFJS('init',{bid:'waf_js'});var cs="` + base64.StdEncoding.EncodeToString(cs) + `"</script>`
	if !isWAFChallenge(html) {
		t.Fatal("expected challenge html")
	}
	cookie, ok := solveWAFChallenge(html)
	if !ok || cookie == nil || cookie.Name != "_wafchallengeid" {
		t.Fatalf("cookie ok=%v %#v", ok, cookie)
	}
	payload, err := decodePaddedBase64(cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	var solved map[string]any
	if err := json.Unmarshal(payload, &solved); err != nil {
		t.Fatal(err)
	}
	if solved["d"] != base64.StdEncoding.EncodeToString([]byte(strconv.Itoa(nonce))) {
		t.Fatalf("solved d = %#v", solved["d"])
	}
}
