package licet

import (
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
	"runtime"
	"time"
)

// Release 是驗證過簽章的新版本資訊。
type Release struct {
	Manifest
	Channel string
}

// Platform 回傳目前程式的平台名稱，例如 linux-amd64。
func Platform() string { return runtime.GOOS + "-" + runtime.GOARCH }

// CheckUpdate 查詢元件在通道（stable 或 beta）的最新版；只有比 current 新時才回傳，否則回傳 nil。
// 版本資訊用 ReleaseKeys 驗證，伺服器被入侵也無法推送假版本或舊版本。
func (c *Client) CheckUpdate(ctx context.Context, component, channel, current string) (*Release, error) {
	if len(c.releaseKeys) == 0 {
		return nil, errors.New("licet：未設定 ReleaseKeys，無法檢查更新")
	}
	if !slugRe.MatchString(component) {
		return nil, fmt.Errorf("licet：元件名稱格式錯誤：%q", component)
	}
	if !ValidVersion(current) {
		return nil, fmt.Errorf("licet：目前版本 %q 不是 SemVer", current)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	u := fmt.Sprintf("%s/v1/products/%s/%s/latest?channel=%s", c.cfg.Server, c.cfg.Product, component, url.QueryEscape(channel))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Version  string `json:"version"`
		Channel  string `json:"channel"`
		Envelope string `json:"envelope"`
	}
	err = c.do(req, "", &res)
	var le *Error
	if errors.As(err, &le) && le.Code == "no_release" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	payload, err := Open(res.Envelope, c.releaseKeys, TypeRelease)
	if err != nil {
		return nil, fmt.Errorf("licet：版本資訊簽章無效：%w", err)
	}
	var m Manifest
	if err := json.Unmarshal(payload, &m); err != nil {
		return nil, fmt.Errorf("licet：版本資訊格式錯誤：%w", err)
	}
	if m.Product != c.cfg.Product || m.Component != component || m.Version != res.Version {
		return nil, errors.New("licet：版本資訊與查詢的元件不符")
	}
	newer, err := CompareVersions(m.Version, current)
	if err != nil {
		return nil, err
	}
	if newer <= 0 {
		return nil, nil
	}
	return &Release{Manifest: m, Channel: res.Channel}, nil
}

// Download 下載這個平台的安裝包到 dst，並比對大小與 SHA256。需要授權的產品會帶上裝置 token。
func (c *Client) Download(ctx context.Context, rel *Release, platform, dst string) error {
	f, ok := rel.Files[platform]
	if !ok {
		return fmt.Errorf("licet：版本 %s 沒有 %s 的安裝包", rel.Version, platform)
	}
	var token string
	if st, err := c.loadState(); err == nil {
		token = st.Token
	}
	u := fmt.Sprintf("%s/v1/products/%s/%s/%s/%s", c.cfg.Server, rel.Product, rel.Component, rel.Version, platform)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("%w：%v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return decode(resp, nil)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("licet：建立下載檔失敗：%w", err)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(resp.Body, f.Size+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && (n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA256) {
		err = errors.New("licet：下載的檔案與版本資訊不符")
	}
	if err != nil {
		os.Remove(dst)
		return fmt.Errorf("licet：下載失敗：%w", err)
	}
	return nil
}

// ApplyUpdate 下載目前平台的安裝包（必須是執行檔本身）並取代 exePath；舊檔改名為 exePath+".old"。
// 執行中的程式在 Windows 不能刪除但可以改名，所以用改名取代。套用後由呼叫端重新啟動程式。
func (c *Client) ApplyUpdate(ctx context.Context, rel *Release, exePath string) error {
	tmp := filepath.Join(filepath.Dir(exePath), "."+filepath.Base(exePath)+".new")
	if err := c.Download(ctx, rel, Platform(), tmp); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("licet：設定執行權限失敗：%w", err)
	}
	old := exePath + ".old"
	if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
		os.Remove(tmp)
		return fmt.Errorf("licet：清除舊版失敗：%w", err)
	}
	if err := os.Rename(exePath, old); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("licet：備份目前版本失敗：%w", err)
	}
	if err := os.Rename(tmp, exePath); err != nil {
		if rerr := os.Rename(old, exePath); rerr != nil {
			return fmt.Errorf("licet：套用新版失敗（%v），且還原失敗：%w", err, rerr)
		}
		return fmt.Errorf("licet：套用新版失敗：%w", err)
	}
	return nil
}
