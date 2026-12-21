package douyin

import (
	"reflect"
	"testing"
)

func TestExtractLinks(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{
			name: "short link in Chinese text",
			text: "快看這個 https://v.douyin.com/iRNBho6/ 好好笑",
			want: []string{"https://v.douyin.com/iRNBho6/"},
		},
		{
			name: "trailing punctuation is trimmed",
			text: "分享 https://v.douyin.com/vCyGOdZnwE8/，還有 (https://v.douyin.com/abc-1_2)",
			want: []string{"https://v.douyin.com/vCyGOdZnwE8/", "https://v.douyin.com/abc-1_2"},
		},
		{
			name: "full post urls",
			text: "https://www.douyin.com/video/7668470846721856889 https://www.iesdouyin.com/share/slides/7656732579399910833/?region=CN",
			want: []string{"https://www.douyin.com/video/7668470846721856889", "https://www.iesdouyin.com/share/slides/7656732579399910833/?region=CN"},
		},
		{
			name: "deduplicated",
			text: "https://v.douyin.com/abc/ https://v.douyin.com/abc/",
			want: []string{"https://v.douyin.com/abc/"},
		},
		{
			name: "non-douyin links ignored",
			text: "https://example.com/video/7668470846721856889 https://v.douyin.com/ https://www.douyin.com/discover?modal_id=1",
			want: nil,
		},
		{
			name: "no links",
			text: "沒有連結",
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractLinks(tc.text)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ExtractLinks(%q) = %#v, want %#v", tc.text, got, tc.want)
			}
		})
	}
}
