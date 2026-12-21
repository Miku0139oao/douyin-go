package douyin

import (
	"net/url"
	"regexp"
	"strings"
)

// urlRe matches ASCII URL characters only, so a link embedded in Chinese
// text ends before the following full-width punctuation or characters.
var urlRe = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)

const trailingURLPunctuation = ".,;:!?)]}，。；：！？、）】》」』’”"

// ExtractLinks finds Douyin links in text, in order of appearance and without
// duplicates: v.douyin.com short share links and www.douyin.com /
// www.iesdouyin.com post URLs (paths containing /video/, /note/ or /slides/).
// Trailing sentence punctuation is trimmed.
func ExtractLinks(text string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, match := range urlRe.FindAllString(text, -1) {
		link := strings.TrimRight(match, trailingURLPunctuation)
		if !isDouyinLink(link) || seen[link] {
			continue
		}
		seen[link] = true
		out = append(out, link)
	}
	return out
}

func isDouyinLink(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "v.douyin.com" {
		return strings.Trim(u.Path, "/") != ""
	}
	for _, suffix := range []string{"douyin.com", "iesdouyin.com"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return awemeIDRe.MatchString(u.Path)
		}
	}
	return false
}
