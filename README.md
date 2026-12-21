# douyin-go

純 Go 的抖音（Douyin）連結解析套件：給它一則分享連結，拿回無水印影片網址、圖文／幻燈片圖片清單與貼文資訊。不需要瀏覽器、不需要 API key，零外部相依。

[![Go Reference](https://pkg.go.dev/badge/github.com/Miku0139oao/douyin-go.svg)](https://pkg.go.dev/github.com/Miku0139oao/douyin-go)

## 特色

- 追蹤 `v.douyin.com` 短連結轉址，正規化為 `www.iesdouyin.com/share/...` 分享頁
- 解析分享頁的 `window._ROUTER_DATA`（影片、圖文 `note`、幻燈片 `slides`），也支援舊式 `play_addr` 標記與 `og:title`
- 遇到抖音的 WAF JavaScript PoW 挑戰（`_wafchallengeid`）會自動求解並重試
- 分享頁拿不到時退回網頁版 detail API，查詢字串以 `a_bogus` 簽章（SM3 + RC4）
- SSRF 防護：只連公開 HTTP(S) 位址，私網、loopback、link-local、CGNAT 等一律封鎖，重新導向也檢查
- 可設定 HTTP proxy（只套用在抖音 API／CDN 主機，短連結轉址直連）；預設讀取 `DOUYIN_HTTP_PROXY`
- 解析結果快取（TTL + LRU 淘汰）、`ttwid` cookie 自動預熱
- 可下載媒體（影片、封面、圖片），自動帶上 CDN 需要的 User-Agent 與 Referer

## 安裝

```sh
go get github.com/Miku0139oao/douyin-go
```

需要 Go 1.22 以上。

## 快速開始

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/Miku0139oao/douyin-go"
)

func main() {
	info, err := douyin.Resolve(context.Background(), "https://v.douyin.com/iRNBho6/")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(info.Title, info.AuthorName)
	if info.IsImagePost {
		for _, img := range info.Images {
			fmt.Println("image:", img)
		}
	} else {
		fmt.Println("mp4:", info.MP4URL)
	}
}
```

### 自訂 Resolver

```go
r := douyin.New(douyin.Options{
	ProxyURL:    "http://127.0.0.1:7890", // 或設環境變數 DOUYIN_HTTP_PROXY
	MaxPlaySize: 25 << 20,                // 偏好 25 MiB 以內的串流
	Logf:        log.Printf,
})

go r.Warmup(context.Background()) // 先拿 ttwid，之後 API 請求較穩

info, err := r.Resolve(ctx, "https://v.douyin.com/iRNBho6/")
if err != nil {
	log.Fatal(err)
}

// 下載影片（第二個參數是位元組上限，<= 0 用 DefaultDownloadLimit = 64 MiB）
name, data, err := r.Download(ctx, info.MP4URL, 25<<20)
if err == nil {
	log.Printf("下載 %s（%d bytes）", name, len(data))
}
```

### 從訊息文字抓連結

```go
links := douyin.ExtractLinks("快看這個 https://v.douyin.com/iRNBho6/ 好好笑")
// links == []string{"https://v.douyin.com/iRNBho6/"}
```

`ExtractLinks` 會依出現順序回傳 `v.douyin.com` 短連結，以及 `www.douyin.com`／`www.iesdouyin.com` 的貼文網址（路徑含 `/video/`、`/note/`、`/slides/`），並去除重複與句尾標點。

## API

| 名稱 | 說明 |
| --- | --- |
| `Resolve(ctx, rawURL) (*Info, error)` | 用預設 Resolver 解析連結 |
| `Warmup(ctx)` | 用預設 Resolver 預熱 ttwid |
| `Download(ctx, mediaURL, limit) (name string, data []byte, err error)` | 用預設 Resolver 下載媒體 |
| `New(opts Options) *Resolver` | 建立可重複使用的 Resolver（可併發使用） |
| `(*Resolver).Resolve(ctx, rawURL) (*Info, error)` | 解析連結；分享頁與 API 並行查詢，先成功者勝出，結果會快取 |
| `(*Resolver).Warmup(ctx)` | 取得 `live.douyin.com` 的 ttwid cookie |
| `(*Resolver).Download(ctx, mediaURL, limit)` | 下載媒體，回傳依 Content-Type 猜測的檔名與內容 |
| `ExtractLinks(text) []string` | 從文字中找出抖音連結 |
| `GenerateABogus(query) string` | 計算抖音網頁版 `a_bogus` 簽章參數 |

### `Info`

| 欄位 | 說明 |
| --- | --- |
| `MP4URL` | 無水印（`/play/`）影片網址；圖文貼文為空 |
| `Title` | 貼文描述（desc） |
| `CoverURL` | 影片封面 |
| `AvatarURL` | 作者頭像 |
| `AuthorName` | 作者暱稱 |
| `WebPageURL` | 正規化的分享頁網址 |
| `PlaySize` | 影片大小（bytes，未知時為 0） |
| `Images` | 圖文／幻燈片的圖片網址清單 |
| `IsImagePost` | 是否為圖文貼文 |

### `Options`

| 欄位 | 預設 | 說明 |
| --- | --- | --- |
| `ProxyURL` | `$DOUYIN_HTTP_PROXY` | 抖音 API／CDN 主機走的 HTTP(S) proxy；`v.douyin.com` 與 `live.douyin.com` 永遠直連 |
| `MaxPlaySize` | `0` | 偏好的影片大小上限（bytes）：挑不超過上限中品質最高的串流，全都超過時退回最小串流；`0` 表示不設限、直接挑最高品質 |
| `HTTPTimeout` | `8s` | 每次頁面／API 請求的逾時 |
| `DownloadTimeout` | `45s` | 單次 `Download` 的整體逾時 |
| `CacheTTL` | `15m` | 解析結果快取時間；負值停用快取 |
| `CacheSize` | `256` | 快取條目上限 |
| `Logf` | `nil` | 除錯日誌函式，例如 `log.Printf`；`nil` 表示不輸出 |

### 錯誤

- `douyin.ErrVideoNotFound`：頁面與 API 都找不到可用的影片或圖片
- `douyin.ErrUnsafeURL`：URL 不是公開的 HTTP(S) 位址，被 SSRF 防護擋下

## 備註

- 解析邏輯依據抖音網頁版 2026 年的行為實作，抖音改版時可能需要調整。
- 僅供個人學習與備份自己可存取的內容；請遵守抖音的服務條款與著作權規定，不要用來大量抓取。

## English

`douyin-go` resolves Douyin share links into unwatermarked video URLs, image-post galleries and post metadata, with no browser and no third-party dependencies.

- Follows `v.douyin.com` short-link redirects and parses `window._ROUTER_DATA` from the share page (videos, `note` image posts, `slides`)
- Solves the `_wafchallengeid` proof-of-work WAF challenge when one is served
- Falls back to the web detail API signed with `a_bogus` (SM3 + RC4)
- SSRF-safe HTTP client: only public HTTP(S) addresses are dialed, redirects are re-checked
- Optional HTTP proxy for Douyin API/CDN hosts (`Options.ProxyURL` or `DOUYIN_HTTP_PROXY`)
- Result cache, `ttwid` session warm-up, and a `Download` helper that sends the headers the CDN expects

```go
info, err := douyin.Resolve(ctx, "https://v.douyin.com/iRNBho6/")
```

See the API tables above (Chinese) or the [package documentation](https://pkg.go.dev/github.com/Miku0139oao/douyin-go).

## License

MIT
