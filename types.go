package licet

import (
	"fmt"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// Certificate 是授權憑證的內容，由授權服務以憑證金鑰簽署。
type Certificate struct {
	Typ              string     `json:"typ"`
	V                int        `json:"v"`
	Kid              string     `json:"kid"`
	License          string     `json:"license"`
	Product          string     `json:"product"`
	ProductName      string     `json:"product_name"`
	Edition          string     `json:"edition"`
	Customer         string     `json:"customer"`
	Device           string     `json:"device"`
	Machine          string     `json:"machine"`
	Features         []string   `json:"features"`
	Beta             bool       `json:"beta"`
	Seats            int        `json:"seats"` // 0 表示無上限
	IssuedAt         time.Time  `json:"issued_at"`
	ExpiresAt        time.Time  `json:"expires_at"`
	LicenseExpiresAt *time.Time `json:"license_expires_at"`
	UpdatesUntil     *time.Time `json:"updates_until"`
}

// Verified 是產品伺服器用裝置證明確認到的裝置與授權
type Verified struct {
	Device  Device      `json:"device"`
	License LicenseInfo `json:"license"`
}

// Device 是啟用過的裝置
type Device struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Platform  string    `json:"platform"`
	Version   string    `json:"version"`
	CreatedAt time.Time `json:"created_at"`
}

// LicenseInfo 是裝置所屬授權的摘要
type LicenseInfo struct {
	ID        string     `json:"id"`
	Customer  string     `json:"customer"`
	Edition   string     `json:"edition"`
	Features  []string   `json:"features"`
	Beta      bool       `json:"beta"`
	Seats     int        `json:"seats"` // 0 表示無上限
	ExpiresAt *time.Time `json:"expires_at"`
}

// DeviceStatus 是裝置目前能不能使用，不能使用時 Code 是原因，例如 device_revoked、license_expired、not_found
type DeviceStatus struct {
	Active bool   `json:"active"`
	Code   string `json:"code,omitempty"`
}

// Manifest 是一個元件版本的版本資訊，由 CI 以發佈金鑰簽署。
type Manifest struct {
	Typ         string          `json:"typ"`
	V           int             `json:"v"`
	Kid         string          `json:"kid"`
	Product     string          `json:"product"`
	Component   string          `json:"component"`
	Version     string          `json:"version"`
	PublishedAt time.Time       `json:"published_at"`
	Notes       string          `json:"notes"`
	Files       map[string]File `json:"files"`
}

// File 是一個平台的安裝包。
type File struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// ValidVersion 回報 v 是否為 SemVer（不帶 v 前綴，例如 0.1.5、1.0.0-beta.2）。
func ValidVersion(v string) bool {
	return v != "" && !strings.HasPrefix(v, "v") && semver.IsValid("v"+v) && strings.Count(strings.SplitN(v, "-", 2)[0], ".") == 2
}

// CompareVersions 比較兩個 SemVer：a<b 回傳 -1、相等 0、a>b 1。
func CompareVersions(a, b string) (int, error) {
	if !ValidVersion(a) || !ValidVersion(b) {
		return 0, fmt.Errorf("版本號格式錯誤：%q、%q", a, b)
	}
	return semver.Compare("v"+a, "v"+b), nil
}
