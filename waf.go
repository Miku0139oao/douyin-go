package douyin

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var wafCSRe = regexp.MustCompile(`cs="([A-Za-z0-9+/=]+)"`)

// canonicalizePageURL turns any Douyin post URL into the canonical share page
// (https://www.iesdouyin.com/share/<video|note>/<id>/) and strips tracking
// query parameters. /slides/ posts are served through the note route, which
// returns the same image post with its images inside window._ROUTER_DATA.
func canonicalizePageURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	if !strings.Contains(host, "douyin.com") && !strings.Contains(host, "iesdouyin.com") {
		return raw
	}
	path := u.Path
	kind := "video"
	switch {
	case strings.Contains(path, "/note/"):
		kind = "note"
	case strings.Contains(path, "/slides/"):
		// iesdouyin's slides route currently serves a client-rendered shell
		// with no _ROUTER_DATA; the note route returns the same image post
		// with its images in loaderData["note_(id)/page"].
		kind = "note"
	}
	id := ""
	if m := awemeIDRe.FindStringSubmatch(path); len(m) == 2 {
		id = m[1]
	}
	if id == "" {
		u.RawQuery = ""
		u.Fragment = ""
		return u.String()
	}
	return "https://www.iesdouyin.com/share/" + kind + "/" + id + "/"
}

// isWAFChallenge reports whether html is Douyin's JavaScript proof-of-work
// challenge page (window.WAFJS with a base64 "cs" payload).
func isWAFChallenge(html string) bool {
	return strings.Contains(html, "Please wait") && strings.Contains(html, "waf_js") && wafCSRe.MatchString(html)
}

// solveWAFChallenge solves the challenge found in html: the payload holds a
// prefix (a) and sha256(prefix + nonce) (c); the smallest nonce < 1,000,000
// whose hash matches is written back as "d", base64-encoded, into the
// _wafchallengeid cookie.
func solveWAFChallenge(html string) (*http.Cookie, bool) {
	m := wafCSRe.FindStringSubmatch(html)
	if len(m) < 2 {
		return nil, false
	}
	payload, err := decodePaddedBase64(m[1])
	if err != nil {
		return nil, false
	}
	var raw map[string]any
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, false
	}
	v, _ := raw["v"].(map[string]any)
	if v == nil {
		return nil, false
	}
	a, _ := v["a"].(string)
	c, _ := v["c"].(string)
	prefix, err := decodePaddedBase64(a)
	if err != nil {
		return nil, false
	}
	expectRaw, err := decodePaddedBase64(c)
	if err != nil {
		return nil, false
	}
	expect := hex.EncodeToString(expectRaw)
	nonce := -1
	for i := 0; i < 1_000_000; i++ {
		sum := sha256.Sum256(append(prefix, []byte(strconv.Itoa(i))...))
		if hex.EncodeToString(sum[:]) == expect {
			nonce = i
			break
		}
	}
	if nonce < 0 {
		return nil, false
	}
	raw["d"] = base64.StdEncoding.EncodeToString([]byte(strconv.Itoa(nonce)))
	packed, err := json.Marshal(raw)
	if err != nil {
		return nil, false
	}
	return &http.Cookie{
		Name:  "_wafchallengeid",
		Value: base64.StdEncoding.EncodeToString(packed),
		Path:  "/",
	}, true
}

func applyWAFCookie(jar http.CookieJar, pageURL string, cookie *http.Cookie) {
	if jar == nil || cookie == nil {
		return
	}
	u, err := url.Parse(pageURL)
	if err != nil {
		return
	}
	jar.SetCookies(u, []*http.Cookie{cookie})
}

func decodePaddedBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("douyin: empty base64 payload")
	}
	if m := len(s) % 4; m != 0 {
		s += strings.Repeat("=", 4-m)
	}
	return base64.StdEncoding.DecodeString(s)
}
