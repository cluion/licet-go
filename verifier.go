package licet

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const serverKeyPrefix = "lct_srv_"

// MaxStatusDevices 是 Verifier.Status 一次最多能查的裝置數
const MaxStatusDevices = 500

// VerifierConfig 是產品伺服器的設定
// Key 是 licet 後台產品頁產生的伺服器金鑰，只能放在伺服器端
type VerifierConfig struct {
	Server     string // 授權服務網址，例如 https://licet.cluion.com
	Key        string // 伺服器金鑰（lct_srv_ 開頭）
	HTTPClient *http.Client
}

// Verifier 讓產品伺服器確認裝置：註冊時用 Verify 驗證裝置證明，之後定期用 Status 檢查裝置是否被停用
type Verifier struct {
	server, key string
	hc          *http.Client
}

// NewVerifier 檢查設定並建立 Verifier
func NewVerifier(cfg VerifierConfig) (*Verifier, error) {
	server, err := parseServer(cfg.Server)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(cfg.Key, serverKeyPrefix) {
		return nil, errors.New("licet：Key 必須是伺服器金鑰（lct_srv_ 開頭）")
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{}
	}
	return &Verifier{server: server, key: cfg.Key, hc: hc}, nil
}

// Verify 驗證裝置交來的一次性證明（見 Client.Proof），成功後證明即作廢
// 證明無效或過期時回傳 Code 為 invalid_proof 的 *Error，裝置或授權不能用時 Code 是原因
func (v *Verifier) Verify(ctx context.Context, proof string) (*Verified, error) {
	var res Verified
	if err := postJSON(ctx, v.hc, v.server+"/v1/verify", v.key, map[string]string{"proof": proof}, &res); err != nil {
		return nil, err
	}
	if res.Device.ID == "" || res.License.ID == "" {
		return nil, errors.New("licet：回應缺少裝置或授權")
	}
	return &res, nil
}

// Status 查詢裝置目前能不能使用（以 Device.ID 查），一次最多 MaxStatusDevices 台
// 不屬於這個產品或不存在的裝置回傳 Code 為 not_found
func (v *Verifier) Status(ctx context.Context, ids []string) (map[string]DeviceStatus, error) {
	if len(ids) == 0 {
		return map[string]DeviceStatus{}, nil
	}
	if len(ids) > MaxStatusDevices {
		return nil, fmt.Errorf("licet：一次最多查詢 %d 台裝置", MaxStatusDevices)
	}
	var res struct {
		Devices map[string]DeviceStatus `json:"devices"`
	}
	if err := postJSON(ctx, v.hc, v.server+"/v1/devices/status", v.key, map[string][]string{"devices": ids}, &res); err != nil {
		return nil, err
	}
	if res.Devices == nil {
		return nil, errors.New("licet：回應缺少裝置狀態")
	}
	return res.Devices, nil
}
