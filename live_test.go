package douyin

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveResolve hits the real Douyin site. It only runs when both
// DOUYIN_LIVE_TEST=1 and DOUYIN_LIVE_TEST_URL=<share link> are set.
func TestLiveResolve(t *testing.T) {
	link := os.Getenv("DOUYIN_LIVE_TEST_URL")
	if os.Getenv("DOUYIN_LIVE_TEST") == "" || link == "" {
		t.Skip("set DOUYIN_LIVE_TEST=1 and DOUYIN_LIVE_TEST_URL to run the live test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info, err := New(Options{Logf: t.Logf}).Resolve(ctx, link)
	if err != nil {
		t.Fatal(err)
	}
	if info.MP4URL == "" && len(info.Images) == 0 {
		t.Fatalf("no media: %+v", info)
	}
	t.Logf("title=%q author=%q mp4=%q size=%d images=%d", info.Title, info.AuthorName, info.MP4URL, info.PlaySize, len(info.Images))
}
