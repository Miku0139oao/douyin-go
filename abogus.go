package douyin

import (
	"math/rand"
	"strings"
	"time"
)

// GenerateABogus builds the Douyin web a_bogus signature for a query string.
// Algorithm from JoeanAmier/TikTokDownloader via Evil0ctal (ua_code = Chrome/90).
func GenerateABogus(urlParams string) string {
	return generateABogus(urlParams, "GET", 0, 0, 0, 0, 0)
}

func generateABogus(urlParams, method string, startTime, endTime int64, r1, r2, r3 float64) string {
	ab := newABogus()
	s1 := abString1(r1, r2, r3)
	s2 := ab.string2(urlParams, method, startTime, endTime)
	return abResult(s1+s2, "s4")
}

type aBogus struct {
	uaCode      []int
	browser     string
	browserCode []int
}

var aBogusUACode = []int{
	76, 98, 15, 131, 97, 245, 224, 133, 122, 199, 241, 166, 79, 34, 90, 191,
	128, 126, 122, 98, 66, 11, 14, 40, 49, 110, 110, 173, 67, 96, 138, 252,
}

const aBogusBrowser = "1536|742|1536|864|0|0|0|0|1536|864|1536|864|1536|742|24|24|MacIntel"

var aBogusAlphabet = map[string]string{
	"s4": "Dkdpgh2ZmsQB80/MfvV36XI1R45-WUAlEixNLwoqYTOPuzKFjJnry79HbGcaStCe",
}

func newABogus() *aBogus {
	b := aBogusBrowser
	codes := make([]int, len(b))
	for i, r := range b {
		codes[i] = int(r)
	}
	return &aBogus{uaCode: aBogusUACode, browser: b, browserCode: codes}
}

func abRandomList(a float64, b, c, d, e, f, g int) []int {
	r := a
	if r == 0 {
		r = rand.Float64() * 10000
	}
	v1 := int(r) & 255
	v2 := int(r) >> 8
	return []int{
		v1&b | d,
		v1&c | e,
		v2&b | f,
		v2&c | g,
	}
}

func abFromCharCode(codes []int) string {
	buf := make([]byte, len(codes))
	for i, c := range codes {
		buf[i] = byte(c)
	}
	return string(buf)
}

func abString1(r1, r2, r3 float64) string {
	l1 := abRandomList(r1, 170, 85, 1, 2, 5, 45&170)
	l2 := abRandomList(r2, 170, 85, 1, 0, 0, 0)
	l3 := abRandomList(r3, 170, 85, 1, 0, 5, 0)
	return abFromCharCode(l1) + abFromCharCode(l2) + abFromCharCode(l3)
}

func (ab *aBogus) string2(urlParams, method string, startTime, endTime int64) string {
	a := ab.string2List(urlParams, method, startTime, endTime)
	e := 0
	for _, v := range a {
		e ^= v
	}
	a = append(a, ab.browserCode...)
	a = append(a, e)
	return abRC4(abFromCharCode(a), "y")
}

func (ab *aBogus) string2List(urlParams, method string, startTime, endTime int64) []int {
	if startTime == 0 {
		startTime = time.Now().UnixMilli()
	}
	if endTime == 0 {
		endTime = startTime + int64(4+rand.Intn(5))
	}
	paramsArray := abSM3Twice(urlParams + "cus")
	methodArray := abSM3Twice(method + "cus")
	return []int{
		44,
		int((endTime >> 24) & 255),
		0, 0, 0, 0, 24,
		paramsArray[21],
		methodArray[21],
		0,
		ab.uaCode[23],
		int((endTime >> 16) & 255),
		0, 0, 0, 1, 0, 239,
		paramsArray[22],
		methodArray[22],
		ab.uaCode[24],
		int((endTime >> 8) & 255),
		0, 0, 0, 0,
		int(endTime & 255),
		0, 0, 14,
		int((startTime >> 24) & 255),
		int((startTime >> 16) & 255),
		0,
		int((startTime >> 8) & 255),
		int(startTime & 255),
		3,
		int(endTime / 256 / 256 / 256 / 256),
		1,
		int(startTime / 256 / 256 / 256 / 256),
		1,
		len(ab.browser),
		0, 0, 0,
	}
}

func abSM3ToArray(data []byte) []int {
	sum := sm3Sum(data)
	out := make([]int, len(sum))
	for i, b := range sum {
		out[i] = int(b)
	}
	return out
}

func abSM3Twice(s string) []int {
	first := abSM3ToArray([]byte(s))
	buf := make([]byte, len(first))
	for i, v := range first {
		buf[i] = byte(v)
	}
	return abSM3ToArray(buf)
}

func abRC4(plaintext, key string) string {
	s := make([]int, 256)
	for i := 0; i < 256; i++ {
		s[i] = i
	}
	j := 0
	for i := 0; i < 256; i++ {
		j = (j + s[i] + int(key[i%len(key)])) % 256
		s[i], s[j] = s[j], s[i]
	}
	i := 0
	j = 0
	out := make([]byte, len(plaintext))
	for k := 0; k < len(plaintext); k++ {
		i = (i + 1) % 256
		j = (j + s[i]) % 256
		s[i], s[j] = s[j], s[i]
		t := (s[i] + s[j]) % 256
		out[k] = plaintext[k] ^ byte(s[t])
	}
	return string(out)
}

func abResult(s, alphabetKey string) string {
	alpha := aBogusAlphabet[alphabetKey]
	var r strings.Builder
	for i := 0; i < len(s); i += 3 {
		var n int
		switch {
		case i+2 < len(s):
			n = (int(s[i]) << 16) | (int(s[i+1]) << 8) | int(s[i+2])
		case i+1 < len(s):
			n = (int(s[i]) << 16) | (int(s[i+1]) << 8)
		default:
			n = int(s[i]) << 16
		}
		shifts := []int{18, 12, 6, 0}
		masks := []int{0xFC0000, 0x03F000, 0x0FC0, 0x3F}
		for idx, j := range shifts {
			if j == 6 && i+1 >= len(s) {
				break
			}
			if j == 0 && i+2 >= len(s) {
				break
			}
			r.WriteByte(alpha[(n&masks[idx])>>j])
		}
	}
	pad := (4 - r.Len()%4) % 4
	r.WriteString(strings.Repeat("=", pad))
	return r.String()
}
