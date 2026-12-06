package licet

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// 錯誤分三類：尚未啟用（ErrNotActivated）、授權失效（*Error）、暫時連不上（ErrUnavailable，繼續使用現有憑證）。
var (
	ErrNotActivated = errors.New("licet：尚未啟用")
	ErrUnavailable  = errors.New("licet：暫時連不上授權服務")
)

// Error 是授權服務明確拒絕的原因，Code 給程式判斷（例如 license_expired、seats_exhausted、device_revoked）。
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message + "（" + e.Code + "）" }

// Config 是用戶端設定。CertKeys、ReleaseKeys 是 "kid:base64" 公鑰，內嵌在產品程式中。
type Config struct {
	Server      string   // 授權服務網址，例如 https://licet.cluion.com
	Product     string   // 產品 slug
	CertKeys    []string // 授權憑證公鑰
	ReleaseKeys []string // 發佈公鑰（只有檢查更新需要）
	StateDir    string   // 存放 token 與憑證的目錄
	Version     string   // 目前程式版本，回報給服務（選填）
	MachineID   string   // 覆寫機器識別碼（選填，預設讀作業系統的機器 ID）
	HTTPClient  *http.Client
}

// Client 是 licet 用戶端。
type Client struct {
	cfg         Config
	certKeys    KeySet
	releaseKeys KeySet
	machine     string
	hc          *http.Client
	now         func() time.Time
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// parseServer 檢查授權服務網址並去掉結尾的斜線
func parseServer(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", fmt.Errorf("licet：Server 必須是完整網址：%q", s)
	}
	return strings.TrimRight(s, "/"), nil
}

// New 檢查設定並建立用戶端。
func New(cfg Config) (*Client, error) {
	server, err := parseServer(cfg.Server)
	if err != nil {
		return nil, err
	}
	cfg.Server = server
	if !slugRe.MatchString(cfg.Product) {
		return nil, fmt.Errorf("licet：Product 格式錯誤：%q", cfg.Product)
	}
	if cfg.StateDir == "" {
		return nil, errors.New("licet：未設定 StateDir")
	}
	certKeys, err := ParseKeys(cfg.CertKeys)
	if err != nil {
		return nil, fmt.Errorf("licet：CertKeys：%w", err)
	}
	if len(certKeys) == 0 {
		return nil, errors.New("licet：未設定 CertKeys")
	}
	releaseKeys, err := ParseKeys(cfg.ReleaseKeys)
	if err != nil {
		return nil, fmt.Errorf("licet：ReleaseKeys：%w", err)
	}
	id := cfg.MachineID
	if id == "" {
		if id, err = MachineID(); err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256([]byte(id))
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{}
	}
	return &Client{cfg: cfg, certKeys: certKeys, releaseKeys: releaseKeys, machine: hex.EncodeToString(sum[:]), hc: hc, now: time.Now}, nil
}

// License 是驗證過的授權憑證。ExpiresAt 是憑證效期（離線可用到這時候），LicenseExpiresAt 才是授權本身的到期日。
type License struct {
	Certificate
}

// Has 回報授權是否包含某個功能。
func (l *License) Has(feature string) bool {
	for _, f := range l.Features {
		if f == feature {
			return true
		}
	}
	return false
}

type state struct {
	Token       string    `json:"token"`
	Certificate string    `json:"certificate"`
	Seen        time.Time `json:"seen,omitzero"` // 上次看到的時間，用來發現時鐘被往回調
}

const (
	clockSkew    = 5 * time.Minute // 容許的時鐘誤差
	seenInterval = time.Hour       // 上次看到的時間至少隔這麼久才寫回
	refreshAfter = 24 * time.Hour  // Check 在憑證簽發超過這麼久後連線更新
)

var errClock = &Error{Code: "clock_invalid", Message: "電腦時間不正確，請校正後再試"}

func (c *Client) statePath() string {
	return filepath.Join(c.cfg.StateDir, "licet-"+c.cfg.Product+".json")
}

func (c *Client) loadState() (state, error) {
	var st state
	b, err := os.ReadFile(c.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return st, ErrNotActivated
	}
	if err != nil {
		return st, fmt.Errorf("licet：讀取狀態檔失敗：%w", err)
	}
	if err := json.Unmarshal(b, &st); err != nil || st.Token == "" {
		return st, ErrNotActivated
	}
	return st, nil
}

// saveState 以暫存檔加改名寫入，權限 600。
func (c *Client) saveState(st state) error {
	if err := os.MkdirAll(c.cfg.StateDir, 0o700); err != nil {
		return fmt.Errorf("licet：建立狀態目錄失敗：%w", err)
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(c.cfg.StateDir, ".licet-*")
	if err != nil {
		return fmt.Errorf("licet：寫入狀態檔失敗：%w", err)
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(b); err != nil {
		f.Close()
		return fmt.Errorf("licet：寫入狀態檔失敗：%w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("licet：寫入狀態檔失敗：%w", err)
	}
	if err := os.Rename(f.Name(), c.statePath()); err != nil {
		return fmt.Errorf("licet：寫入狀態檔失敗：%w", err)
	}
	return nil
}

func (c *Client) clearState() error {
	if err := os.Remove(c.statePath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("licet：刪除狀態檔失敗：%w", err)
	}
	return nil
}

// verify 驗證憑證：簽章、產品、這台機器、效期。
func (c *Client) verify(envelope string) (*License, error) {
	invalid := &Error{Code: "invalid_certificate", Message: "授權憑證無效，請重新啟用"}
	payload, err := Open(envelope, c.certKeys, TypeCertificate)
	if err != nil {
		return nil, invalid
	}
	var l License
	if err := json.Unmarshal(payload, &l.Certificate); err != nil || l.Product != c.cfg.Product {
		return nil, invalid
	}
	if l.Machine != c.machine {
		return nil, &Error{Code: "machine_mismatch", Message: "授權憑證不屬於這台機器，請重新啟用"}
	}
	if l.IssuedAt.After(c.now().Add(clockSkew)) {
		return nil, errClock
	}
	if !c.now().Before(l.ExpiresAt) {
		return nil, &Error{Code: "certificate_expired", Message: "授權憑證已過期，請連上網路更新"}
	}
	return &l, nil
}

// Current 離線驗證已存的憑證。
func (c *Client) Current() (*License, error) {
	st, err := c.loadState()
	if err != nil {
		return nil, err
	}
	if st.Certificate == "" {
		return nil, &Error{Code: "certificate_missing", Message: "授權已失效，請連上網路更新"}
	}
	l, err := c.verify(st.Certificate)
	if err != nil {
		return nil, err
	}
	now := c.now()
	if now.Before(st.Seen.Add(-clockSkew)) {
		return nil, errClock
	}
	if now.Sub(st.Seen) >= seenInterval {
		st.Seen = now
		if err := c.saveState(st); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// Check 確認授權，需要時連線更新憑證，產品在啟動時與每天呼叫一次即可
// 憑證簽發不到 1 天時直接使用，不連線
// 連不上授權服務時，只要現有憑證仍有效就照常回傳，憑證已失效則回傳原本的原因
func (c *Client) Check(ctx context.Context) (*License, error) {
	l, err := c.Current()
	if err == nil && c.now().Sub(l.IssuedAt) < refreshAfter {
		return l, nil
	}
	if errors.Is(err, ErrNotActivated) {
		return nil, err
	}
	fresh, rerr := c.Refresh(ctx)
	switch {
	case rerr == nil:
		return fresh, nil
	case errors.Is(rerr, ErrUnavailable) && err == nil:
		return l, nil
	case errors.Is(rerr, ErrUnavailable):
		return nil, err
	}
	return nil, rerr
}

// Credential 是啟用用的憑據：LicenseKey 或 EnrollCode。
type Credential struct{ key, code string }

// LicenseKey 用授權碼啟用。
func LicenseKey(key string) Credential { return Credential{key: key} }

// EnrollCode 用客戶網頁產生的一次性啟用碼啟用。
func EnrollCode(code string) Credential { return Credential{code: code} }

type activation struct {
	Token       string `json:"token"`
	Certificate string `json:"certificate"`
}

func (c *Client) deviceInfo(name string) map[string]string {
	return map[string]string{
		"product": c.cfg.Product, "name": name, "machine": c.machine,
		"platform": runtime.GOOS + "-" + runtime.GOARCH, "version": c.cfg.Version,
	}
}

// Activate 啟用這台機器。name 是裝置名稱；用啟用碼時以網頁上填的名稱為準。
func (c *Client) Activate(ctx context.Context, cred Credential, name string) (*License, error) {
	body := c.deviceInfo(name)
	if cred.key != "" {
		body["license_key"] = cred.key
	} else {
		body["code"] = cred.code
	}
	var res activation
	if err := c.post(ctx, "/v1/activate", "", body, &res); err != nil {
		return nil, err
	}
	return c.store(res)
}

// store 驗證並儲存啟用結果。
func (c *Client) store(res activation) (*License, error) {
	l, err := c.verify(res.Certificate)
	if err != nil {
		return nil, err
	}
	if err := c.saveState(state{Token: res.Token, Certificate: res.Certificate, Seen: l.IssuedAt}); err != nil {
		return nil, err
	}
	return l, nil
}

// Refresh 向服務換發憑證。連不上時回傳 ErrUnavailable 並保留舊憑證；
// 授權被停用、暫停或到期時刪除憑證（token 保留，恢復後可再更新）；裝置被停用時清除全部狀態。
func (c *Client) Refresh(ctx context.Context) (*License, error) {
	st, err := c.loadState()
	if err != nil {
		return nil, err
	}
	var res struct {
		Certificate string `json:"certificate"`
	}
	err = c.post(ctx, "/v1/refresh", st.Token, map[string]string{"platform": runtime.GOOS + "-" + runtime.GOARCH, "version": c.cfg.Version}, &res)
	var le *Error
	switch {
	case errors.As(err, &le) && le.Code == "device_revoked":
		if cerr := c.clearState(); cerr != nil {
			return nil, cerr
		}
		return nil, err
	case errors.As(err, &le) && le.Status == http.StatusForbidden:
		if serr := c.saveState(state{Token: st.Token}); serr != nil {
			return nil, serr
		}
		return nil, err
	case err != nil:
		return nil, err
	}
	return c.store(activation{Token: st.Token, Certificate: res.Certificate})
}

// Deactivate 停用這台機器並釋出席次。
func (c *Client) Deactivate(ctx context.Context) error {
	st, err := c.loadState()
	if err != nil {
		return err
	}
	err = c.post(ctx, "/v1/deactivate", st.Token, nil, nil)
	var le *Error
	if err != nil && !(errors.As(err, &le) && le.Code == "device_revoked") {
		return err
	}
	return c.clearState()
}

// Proof 取得一次性的裝置證明，5 分鐘內有效
// 把證明交給產品自己的伺服器，由伺服器用 Verifier.Verify 確認這台裝置
func (c *Client) Proof(ctx context.Context) (string, error) {
	st, err := c.loadState()
	if err != nil {
		return "", err
	}
	var res struct {
		Proof string `json:"proof"`
	}
	if err := c.post(ctx, "/v1/proofs", st.Token, nil, &res); err != nil {
		return "", err
	}
	if res.Proof == "" {
		return "", errors.New("licet：回應缺少裝置證明")
	}
	return res.Proof, nil
}

// Login 是一個「App 綁定帳號」請求：請使用者開啟 URL（或到 VerificationURI 輸入 UserCode）並確認。
type Login struct {
	UserCode        string
	URL             string // 已帶短碼的網址
	VerificationURI string
	ExpiresAt       time.Time
	c               *Client
	deviceCode      string
	interval        time.Duration
}

// StartLogin 開始綁定帳號。
func (c *Client) StartLogin(ctx context.Context, name string) (*Login, error) {
	var res struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ExpiresIn               int    `json:"expires_in"`
		Interval                int    `json:"interval"`
	}
	if err := c.post(ctx, "/v1/login/start", "", c.deviceInfo(name), &res); err != nil {
		return nil, err
	}
	return &Login{
		UserCode: res.UserCode, URL: res.VerificationURIComplete, VerificationURI: res.VerificationURI,
		ExpiresAt: c.now().Add(time.Duration(res.ExpiresIn) * time.Second),
		c:         c, deviceCode: res.DeviceCode, interval: time.Duration(max(res.Interval, 1)) * time.Second,
	}, nil
}

// Wait 等使用者在網頁上確認，完成後啟用這台機器。暫時連不上時會繼續等，直到短碼過期或 ctx 結束。
func (l *Login) Wait(ctx context.Context) (*License, error) {
	t := time.NewTicker(l.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-t.C:
		}
		var res activation
		err := l.c.post(ctx, "/v1/login/poll", "", map[string]string{"device_code": l.deviceCode}, &res)
		var le *Error
		switch {
		case err == nil:
			return l.c.store(res)
		case errors.As(err, &le) && le.Code == "authorization_pending":
		case errors.Is(err, ErrUnavailable) && l.c.now().Before(l.ExpiresAt):
		default:
			return nil, err
		}
	}
}

// post 送 JSON 請求；token 不為空時帶裝置 token。
func (c *Client) post(ctx context.Context, path, token string, body, out any) error {
	return postJSON(ctx, c.hc, c.cfg.Server+path, token, body, out)
}

func (c *Client) do(req *http.Request, token string, out any) error {
	return doRequest(c.hc, req, token, out)
}

// postJSON 送 JSON 請求並解析回應，最多等 30 秒
func postJSON(ctx context.Context, hc *http.Client, url, token string, body, out any) error {
	return requestJSON(ctx, hc, http.MethodPost, url, token, body, out)
}

func requestJSON(ctx context.Context, hc *http.Client, method, url, token string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return doRequest(hc, req, token, out)
}

func doRequest(hc *http.Client, req *http.Request, token string, out any) error {
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		if ctxErr := req.Context().Err(); ctxErr != nil && errors.Is(ctxErr, context.Canceled) {
			return ctxErr
		}
		return fmt.Errorf("%w：%v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	return decode(resp, out)
}

// decode 讀取回應：2xx 解析到 out；429 與 5xx 視為暫時連不上；其他 4xx 轉成 *Error。
func decode(resp *http.Response, out any) error {
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("%w：%v", ErrUnavailable, err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out == nil || resp.StatusCode == http.StatusNoContent {
			return nil
		}
		if err := json.Unmarshal(b, out); err != nil {
			return fmt.Errorf("licet：回應格式錯誤：%w", err)
		}
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return fmt.Errorf("%w：伺服器回應 %s", ErrUnavailable, resp.Status)
	}
	var e struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if json.Unmarshal(b, &e) != nil || e.Error.Code == "" {
		return &Error{Status: resp.StatusCode, Code: "http_" + fmt.Sprint(resp.StatusCode), Message: "授權服務回應 " + resp.Status}
	}
	return &Error{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
}
