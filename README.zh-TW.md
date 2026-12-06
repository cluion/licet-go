# licet-go

[licet](https://licet.cluion.com) 授權與發佈服務的 Go 用戶端：裝置啟用、離線驗證授權、產品伺服器確認裝置、同時上線數限制、經過簽章的自動更新與發佈工具。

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

// 安裝時啟用一次（或 licet.LicenseKey(key)、c.StartLogin）
lic, err := c.Activate(ctx, licet.EnrollCode(code), hostname)

// 啟動時與每天呼叫一次：離線驗證，需要時更新憑證
lic, err = c.Check(ctx)

// 檢查並套用更新，套用後由程式自行重新啟動
rel, err := c.CheckUpdate(ctx, "app", "stable", version)
err = c.ApplyUpdate(ctx, rel, exePath)
```

完整的命令列範例見 [`examples/demo`](examples/demo)。

## 授權

| 函式 | 用途 |
|---|---|
| `Activate` | 用授權碼（`LicenseKey`）或一次性啟用碼（`EnrollCode`）啟用這台機器 |
| `StartLogin` / `Login.Wait` | 在瀏覽器確認後啟用，不必輸入授權碼 |
| `Check` | 確認授權，憑證簽發超過 1 天才連線更新；連不上時沿用仍有效的憑證 |
| `Current` | 只做離線驗證，不連線 |
| `Refresh` | 立即更新憑證，並回報平台與版本 |
| `Deactivate` | 停用這台機器並釋出席次 |
| `Proof` | 取得一次性裝置證明，交給產品自己的伺服器（見「產品伺服器」） |
| `NewOfflineRequest` / `ImportOffline` | 離線啟用（見「離線啟用」） |
| `Hold` | 取得同時上線的租約（見「同時上線數」） |
| `License.Has` | 判斷授權是否包含某個功能 |

憑證效期 30 天、不超過授權到期日。只要每天呼叫 `Check`，連不上服務時最多還能用 30 天。

錯誤分三類：

- `licet.ErrNotActivated`：這台機器尚未啟用。
- `*licet.Error`：授權被拒絕，看 `Code` 判斷，例如 `license_expired`、`seats_exhausted`、`device_revoked`。
- `licet.ErrUnavailable`：暫時連不上服務，繼續使用現有憑證。

時鐘被往回調（早於憑證簽發時間，或早於上次使用的時間）時回傳 `Code` 為 `clock_invalid`。時間校正後連上網，`Check` 會自動恢復。

## 產品伺服器

產品有自己的伺服器時，用 licet 確認裝置，不必自己管理啟用碼。

1. 裝置啟用後呼叫 `Proof`，把一次性證明交給產品伺服器。
2. 產品伺服器用 `Verifier.Verify` 驗證，確認後發自己的 token 給裝置。之後裝置只跟產品伺服器溝通，licet 停機不影響。
3. 在 licet 後台的產品頁設定「通知網址」。裝置停用或授權修改時，licet 會 POST `{"product":"…","devices":["dev_…"]}` 到這個網址；產品伺服器收到後用 `Verifier.Status` 查這些裝置，停用的就作廢自己的 token。
4. 另外定期（例如每小時）用 `Verifier.Status` 全部同步一次，補上漏掉的通知與到期的授權。

```go
// 裝置端
proof, err := c.Proof(ctx)

// 產品伺服器：金鑰在 licet 後台的產品頁建立，只能放在伺服器端
v, err := licet.NewVerifier(licet.VerifierConfig{Server: "https://licet.cluion.com", Key: os.Getenv("LICET_SERVER_KEY")})
got, err := v.Verify(ctx, proof) // got.Device.ID、got.Device.Name、got.License
st, err := v.Status(ctx, deviceIDs) // st[id].Active，不能用時 st[id].Code 是原因
```

- 證明 5 分鐘內有效，只能用一次。裝置的 licet token 不會交給產品伺服器。
- `Status` 一次最多查 `licet.MaxStatusDevices`（500）台。不屬於這個產品的裝置回傳 `not_found`。
- 通知不帶簽章，任何人都能偽造，只能當作「該查一下了」的觸發，實際狀態一律用 `Status` 確認。回應 2xx 才算收到，失敗時 licet 在 10 秒、1 分鐘後各重試一次。

## 首次安裝

licet 客戶網頁「新增裝置」會把產品的安裝指令範本換成實際值後顯示。範本可用 `{{server}}`、`{{product}}`、`{{code}}`，並可另外設定 Windows 版。

需要授權才能下載的產品，安裝指令可以帶啟用碼下載最新版，下載不會用掉啟用碼：

```bash
curl -fsSL -H "X-Licet-Enroll-Code: {{code}}" -o app {{server}}/v1/products/{{product}}/cli/latest/linux-amd64
```

之後再用同一個啟用碼呼叫 `Activate`。網址可加 `?channel=beta` 取得測試版。

## 離線啟用

給完全無法連網的電腦使用：

1. 離線電腦呼叫 `NewOfflineRequest(name)` 產生請求文字。
2. 能上網的人在 licet 客戶網頁的授權頁貼上請求，換得回應文字。
3. 離線電腦呼叫 `ImportOffline(response)` 匯入。

- 離線憑證最長 1 年，不超過授權到期日。到期前要重做一次。
- 在網頁停用裝置不會傳到離線的電腦，要等憑證到期才失效。
- 這台電腦之後如果連上網，`Check` 會改發一般的 30 天憑證。

## 同時上線數

授權設定了同時上線數時，程式啟動後取得租約，結束前歸還：

```go
lease, err := c.Hold(ctx) // 額滿時 Code 為 concurrency_exhausted
if err != nil {
	return err
}
defer lease.Release(context.Background())
go func() {
	err := <-lease.Lost() // 裝置被停用，或連不上直到租約到期
	// 提示使用者並結束程式
}()
```

- 租約效期 15 分鐘，`Hold` 會在背景每 5 分鐘續約。
- 程式沒有歸還就結束時，租約最晚 15 分鐘後釋出。
- 授權沒有同時上線限制時 `Hold` 一律成功，所以可以固定呼叫。

## 更新

| 函式 | 用途 |
|---|---|
| `CheckUpdate` | 查詢通道（`stable` 或 `beta`）的最新版，只在比目前版本新時回傳 |
| `Download` | 下載指定平台的檔案並核對大小與 SHA-256 |
| `ApplyUpdate` | 替換執行中的執行檔，舊檔保留為 `<執行檔>.old` |
| `Platform` | 目前平台名稱，例如 `linux-amd64` |

## 發佈

CI 用 `licet-release` 簽署版本資訊並上傳安裝包：

```bash
go install github.com/cluion/licet-go/cmd/licet-release@latest
```

```bash
licet-release sign -key release.key -product app -component cli -version 1.2.3 -out release.envelope linux-amd64=dist/app-linux-amd64
```

```bash
LICET_CI_TOKEN=<CI token> licet-release publish -server https://licet.cluion.com -envelope release.envelope -channel beta linux-amd64=dist/app-linux-amd64
```

發佈私鑰只放在 CI。CI token 在 licet 後台的元件頁建立。

## 安全模型

- 授權憑證由服務簽署，版本資訊由發佈者簽署，兩者都使用 Ed25519，並以內嵌在程式中的公鑰驗證。
- 程式裡只放公鑰。服務被入侵也無法偽造憑證、推送假版本或降回舊版本。
- 機器識別碼送出前會先做 SHA-256。
- 伺服器金鑰與 CI token 只能放在伺服器或 CI，不能放進發給使用者的程式。

## 授權條款

[MIT](LICENSE)
