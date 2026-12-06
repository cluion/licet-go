package licet

import (
	"strings"
	"testing"
)

func TestOfflineText(t *testing.T) {
	req := OfflineRequest{Product: "app", Name: "工廠電腦", Machine: strings.Repeat("a", 64), Platform: "linux-amd64", Version: "1.0.0"}
	text := req.Encode()
	wrapped := "  " + text[:20] + "\n" + text[20:] + "\r\n"
	tests := []struct {
		name string
		in   string
		ok   bool
	}{
		{"原樣", text, true},
		{"貼上時被換行或夾帶空白", wrapped, true},
		{"缺了一段", text[:len(text)-5], false},
		{"貼成回應文字", OfflineResponse{Token: "t", Certificate: "c"}.Encode(), false},
		{"空字串", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseOfflineRequest(tt.in)
			if (err == nil) != tt.ok {
				t.Fatalf("ParseOfflineRequest() err = %v，想要成功 = %v", err, tt.ok)
			}
			if tt.ok && got != req {
				t.Fatalf("解析結果不對：%+v", got)
			}
		})
	}
	if _, err := ParseOfflineResponse(OfflineResponse{Token: "t"}.Encode()); err == nil {
		t.Fatal("缺少憑證的回應應拒絕")
	}
}
