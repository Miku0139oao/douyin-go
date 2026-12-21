package douyin

import (
	"encoding/hex"
	"testing"
)

func TestSM3ABC(t *testing.T) {
	got := hex.EncodeToString(sm3Sum([]byte("abc")))
	const want = "66c7f0f462eeedd9d1f2d46bdc10e4e24167c4875cf2f7a2297da02b8f4ba8e0"
	if got != want {
		t.Fatalf("sm3(abc) = %s, want %s", got, want)
	}
	got = hex.EncodeToString(sm3Sum(nil))
	const wantEmpty = "1ab21d8355cfa17f8e61194831e81a8f22bec8c728fefb747ed035eb5082aa2b"
	if got != wantEmpty {
		t.Fatalf("sm3(empty) = %s, want %s", got, wantEmpty)
	}
}

func TestGenerateABogusMatchesPython(t *testing.T) {
	got := generateABogus("device_platform=webapp&aid=6383&aweme_id=7668470846721856889", "GET", 1700000000000, 1700000000005, 1.5, 2.5, 3.5)
	const want = "Df8hQD8DDDDpDf6D56KLfY3q6R8VYmQI0SVkMD2flaDOqL39HMYh9exoIBGvXY8jwG/-IeEjy4hbT3ohrQ2y0Hwf9W0L/25ksDSkKl5Q5xSSs1X9eghgJ04qmkt5SMx2RvB-rOXmqhZHKRbp09oHmhK4b1dzFgf3qJLzSf=="
	if got != want {
		t.Fatalf("a_bogus =\n%s\nwant\n%s", got, want)
	}
}

func TestGenerateABogusNonEmpty(t *testing.T) {
	if got := GenerateABogus("aweme_id=123"); got == "" {
		t.Fatal("GenerateABogus returned empty string")
	}
}
