# licet-go

[licet](https://licet.cluion.com) 授權與發佈服務的 Go 用戶端：裝置啟用、離線驗證授權、經過簽章的自動更新。

[English](README.md)

## 安裝

```bash
go get github.com/cluion/licet-go
```

## 快速開始

```go
import "github.com/cluion/licet-go"

c, err := licet.New(licet.Config{
	Server:      "https://licet.cluion.com",
	Product:     "your-product",
	CertKeys:    []string{"<憑證公鑰 kid:base64>"},
	ReleaseKeys: []string{"<發佈公鑰 kid:base64>"},
	StateDir:    stateDir, // 存放裝置 token 與憑證
	Version:     version,
})

lic, err := c.Current()                                       // 離線驗證
lic, err = c.Activate(ctx, licet.LicenseKey(key), hostname)   // 或 licet.EnrollCode(code)
login, err := c.StartLogin(ctx, hostname)                     // 綁定帳號：顯示 login.URL
lic, err = login.Wait(ctx)
lic, err = c.Refresh(ctx)                                     // 更新憑證（建議每天一次）
rel, err := c.CheckUpdate(ctx, "app", "stable", version)      // 已是最新版時為 nil
err = c.ApplyUpdate(ctx, rel, exePath)                        // 套用後由程式自行重新啟動
```

完整的命令列範例見 [`examples/demo`](examples/demo)。

## 授權

| 函式 | 用途 |
|---|---|
| `Activate` | 用授權碼（`LicenseKey`）或一次性啟用碼（`EnrollCode`）啟用這台機器 |
| `StartLogin` / `Login.Wait` | 在瀏覽器確認後啟用，不必輸入授權碼 |
| `Current` | 離線驗證已存的憑證 |
| `Refresh` | 更新憑證，並回報平台與版本 |
| `Deactivate` | 停用這台機器並釋出席次 |
| `License.Has` | 判斷授權是否包含某個功能 |

錯誤分三類：

- `licet.ErrNotActivated`：這台機器尚未啟用。
- `*licet.Error`：授權被拒絕，看 `Code` 判斷，例如 `license_expired`、`seats_exhausted`。
- `licet.ErrUnavailable`：暫時連不上服務，繼續使用現有憑證。

## 更新

| 函式 | 用途 |
|---|---|
| `CheckUpdate` | 查詢通道（`stable` 或 `beta`）的最新版，只在比目前版本新時回傳 |
| `Download` | 下載指定平台的檔案並核對大小與 SHA-256 |
| `ApplyUpdate` | 替換執行中的執行檔，舊檔保留為 `<執行檔>.old` |
| `Platform` | 目前平台名稱，例如 `linux-amd64` |

## 安全模型

- 授權憑證由服務簽署，版本資訊由發佈者簽署，兩者都使用 Ed25519，並以內嵌在程式中的公鑰驗證。
- 程式裡只放公鑰。服務被入侵也無法偽造憑證、推送假版本或降回舊版本。
- 機器識別碼送出前會先做 SHA-256。

## 授權條款

[MIT](LICENSE)
