package licet

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
)

// 離線啟用：離線電腦產生請求文字，交給能上網的人在 licet 網頁換得回應文字，再匯入離線電腦

const (
	offlineRequestPrefix  = "licet-request."
	offlineResponsePrefix = "licet-response."
	maxOfflineText        = 16 << 10
)

// OfflineRequest 是離線啟用的請求，由離線電腦產生，不含機密
type OfflineRequest struct {
	Product  string `json:"product"`
	Name     string `json:"name"`
	Machine  string `json:"machine"`
	Platform string `json:"platform"`
	Version  string `json:"version"`
}

// OfflineResponse 是離線啟用的回應，含裝置 token 與授權憑證，只能交給提出請求的那台電腦
type OfflineResponse struct {
	Token       string `json:"token"`
	Certificate string `json:"certificate"`
}

// Encode 把請求轉成可以複製貼上的一行文字
func (r OfflineRequest) Encode() string { return encodeOffline(offlineRequestPrefix, r) }

// Encode 把回應轉成可以複製貼上的一行文字
func (r OfflineResponse) Encode() string { return encodeOffline(offlineResponsePrefix, r) }

// ParseOfflineRequest 解析離線啟用請求文字，貼上時被換行或夾帶空白也能解析
func ParseOfflineRequest(s string) (OfflineRequest, error) {
	var r OfflineRequest
	if err := decodeOffline(offlineRequestPrefix, s, &r); err != nil {
		return r, errors.New("licet：離線啟用請求格式錯誤，請確認完整複製")
	}
	return r, nil
}

// ParseOfflineResponse 解析離線啟用回應文字，貼上時被換行或夾帶空白也能解析
func ParseOfflineResponse(s string) (OfflineResponse, error) {
	var r OfflineResponse
	if err := decodeOffline(offlineResponsePrefix, s, &r); err != nil || r.Token == "" || r.Certificate == "" {
		return r, errors.New("licet：離線啟用回應格式錯誤，請確認完整複製")
	}
	return r, nil
}

func encodeOffline(prefix string, v any) string {
	b, _ := json.Marshal(v) // 只有字串欄位，不會失敗
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeOffline(prefix, s string, v any) error {
	s = strings.Join(strings.Fields(s), "")
	payload, ok := strings.CutPrefix(s, prefix)
	if !ok || len(payload) > maxOfflineText {
		return errors.New("前綴或長度不符")
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// NewOfflineRequest 產生這台電腦的離線啟用請求文字，name 是裝置名稱
func (c *Client) NewOfflineRequest(name string) string {
	return OfflineRequest{Product: c.cfg.Product, Name: name, Machine: c.machine,
		Platform: runtime.GOOS + "-" + runtime.GOARCH, Version: c.cfg.Version}.Encode()
}

// ImportOffline 匯入 licet 網頁產生的離線啟用回應，確認憑證屬於這台電腦後儲存
// 離線憑證到期前要重做一次交換，期間在網頁停用裝置不會傳到這台電腦
func (c *Client) ImportOffline(text string) (*License, error) {
	res, err := ParseOfflineResponse(text)
	if err != nil {
		return nil, err
	}
	return c.store(activation{Token: res.Token, Certificate: res.Certificate})
}
