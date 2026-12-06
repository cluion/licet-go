// Package release 是 licet 的發佈 CLI：產生並簽署版本資訊，再把版本資訊與安裝包上傳到 licet
package release

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	sdk "github.com/cluion/licet-go"
)

const releaseUsage = `用法：
  licet-release sign -key 發佈私鑰檔 -product 產品 -component 元件 -version 版本 [-notes 說明] [-out 檔案] 平台=檔案 …
      產生並簽署版本資訊（預設輸出到畫面）。例：linux-amd64=dist/app-linux-amd64.tar.gz
  licet-release publish -server 網址 -envelope 版本資訊檔 [-channel beta|stable] 平台=檔案 …
      上傳版本資訊與安裝包；CI token 從環境變數 LICET_CI_TOKEN 讀取
（licet 服務的執行檔用 licet release sign／publish，參數相同）`

// 與 licet 伺服器端的驗證規則一致
var (
	slugPattern     = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	fileNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,199}$`)
	sha256Pattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Run 執行子指令 sign 或 publish，args 不含程式名稱
func Run(args []string) error {
	if len(args) == 0 {
		return errors.New(releaseUsage)
	}
	switch args[0] {
	case "sign":
		return runSign(args[1:])
	case "publish":
		return runPublish(args[1:])
	default:
		return errors.New(releaseUsage)
	}
}

// parsePlatformFiles 解析「平台=檔案路徑」參數
func parsePlatformFiles(args []string) (map[string]string, error) {
	if len(args) == 0 {
		return nil, errors.New("至少要有一個「平台=檔案」")
	}
	files := map[string]string{}
	for _, a := range args {
		platform, path, ok := strings.Cut(a, "=")
		if !ok || !slugPattern.MatchString(platform) || path == "" {
			return nil, fmt.Errorf("參數 %q 應為「平台=檔案」，平台只能用小寫英數字與連字號", a)
		}
		if _, dup := files[platform]; dup {
			return nil, fmt.Errorf("平台 %s 重複", platform)
		}
		files[platform] = path
	}
	return files, nil
}

// readPrivateKey 讀取私鑰檔：內容是 Ed25519 seed 的 base64（一行）
func readPrivateKey(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("私鑰檔格式錯誤")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func fileDigest(path string) (sdk.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return sdk.File{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return sdk.File{}, fmt.Errorf("讀取 %s 失敗：%w", path, err)
	}
	return sdk.File{Name: filepath.Base(path), SHA256: hex.EncodeToString(h.Sum(nil)), Size: n}, nil
}

func validateManifest(m sdk.Manifest) error {
	if !sdk.ValidVersion(m.Version) {
		return fmt.Errorf("版本號 %q 不是 SemVer（例如 0.1.5）", m.Version)
	}
	if m.PublishedAt.IsZero() {
		return errors.New("缺少 published_at")
	}
	if len(m.Files) == 0 {
		return errors.New("版本資訊沒有任何安裝包")
	}
	for platform, f := range m.Files {
		if !slugPattern.MatchString(platform) {
			return fmt.Errorf("平台名稱 %q 只能用小寫英數字與連字號", platform)
		}
		if !fileNamePattern.MatchString(f.Name) {
			return fmt.Errorf("檔名 %q 不合法", f.Name)
		}
		if !sha256Pattern.MatchString(f.SHA256) || f.Size <= 0 {
			return fmt.Errorf("平台 %s 的 sha256 或 size 錯誤", platform)
		}
	}
	return nil
}

func runSign(args []string) error {
	fs := flag.NewFlagSet("release sign", flag.ContinueOnError)
	keyFile := fs.String("key", os.Getenv("LICET_RELEASE_KEY_FILE"), "發佈私鑰檔（預設讀 LICET_RELEASE_KEY_FILE）")
	product := fs.String("product", "", "產品 slug")
	component := fs.String("component", "", "元件 slug")
	version := fs.String("version", "", "版本號（SemVer，不帶 v）")
	notes := fs.String("notes", "", "版本說明（文字或網址）")
	out := fs.String("out", "", "輸出檔案（預設輸出到畫面）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *keyFile == "" || *product == "" || *component == "" || *version == "" {
		return errors.New(releaseUsage)
	}
	paths, err := parsePlatformFiles(fs.Args())
	if err != nil {
		return err
	}
	key, err := readPrivateKey(*keyFile)
	if err != nil {
		return fmt.Errorf("讀取發佈私鑰失敗：%w", err)
	}
	m := sdk.Manifest{
		Typ: sdk.TypeRelease, V: 1, Kid: sdk.KeyID(key.Public().(ed25519.PublicKey)),
		Product: *product, Component: *component, Version: strings.TrimPrefix(*version, "v"),
		PublishedAt: time.Now().UTC().Truncate(time.Second), Notes: *notes, Files: map[string]sdk.File{},
	}
	for platform, path := range paths {
		if m.Files[platform], err = fileDigest(path); err != nil {
			return err
		}
	}
	if err := validateManifest(m); err != nil {
		return err
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	envelope := sdk.Sign(key, payload) + "\n"
	if *out == "" {
		fmt.Print(envelope)
		return nil
	}
	return os.WriteFile(*out, []byte(envelope), 0o644)
}

func runPublish(args []string) error {
	fs := flag.NewFlagSet("release publish", flag.ContinueOnError)
	server := fs.String("server", os.Getenv("LICET_SERVER"), "licet 網址（預設讀 LICET_SERVER）")
	envelopeFile := fs.String("envelope", "", "sign 產生的版本資訊檔")
	channel := fs.String("channel", "beta", "通道：beta 或 stable")
	if err := fs.Parse(args); err != nil {
		return err
	}
	token := os.Getenv("LICET_CI_TOKEN")
	if *server == "" || *envelopeFile == "" || token == "" {
		return errors.New(releaseUsage + "\n（需要 -server、-envelope 與環境變數 LICET_CI_TOKEN）")
	}
	paths, err := parsePlatformFiles(fs.Args())
	if err != nil {
		return err
	}
	envelope, err := os.ReadFile(*envelopeFile)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	res, err := upload(ctx, strings.TrimRight(*server, "/"), token, string(envelope), *channel, paths)
	if err != nil {
		return err
	}
	fmt.Printf("已發佈 %s（通道 %s）\n", res.Version, res.Channel)
	return nil
}

type publishResult struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Channel string `json:"channel"`
}

// upload 以串流方式上傳 multipart，檔案不必整個讀進記憶體
func upload(ctx context.Context, server, token, envelope, channel string, paths map[string]string) (publishResult, error) {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		pw.CloseWithError(writeParts(mw, envelope, channel, paths))
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/v1/releases", pr)
	if err != nil {
		return publishResult{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return publishResult{}, fmt.Errorf("上傳失敗：%w", err)
	}
	defer resp.Body.Close()
	var res publishResult
	if err := decodeAPIResponse(resp, &res); err != nil {
		return publishResult{}, err
	}
	return res, nil
}

func writeParts(mw *multipart.Writer, envelope, channel string, paths map[string]string) error {
	if err := mw.WriteField("envelope", envelope); err != nil {
		return err
	}
	if err := mw.WriteField("channel", channel); err != nil {
		return err
	}
	for platform, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		part, err := mw.CreateFormFile("file."+platform, filepath.Base(path))
		if err == nil {
			_, err = io.Copy(part, f)
		}
		f.Close()
		if err != nil {
			return err
		}
	}
	return mw.Close()
}

// decodeAPIResponse 讀取 licet 的 JSON 回應；非 2xx 時回傳伺服器的錯誤訊息
func decodeAPIResponse(resp *http.Response, v any) error {
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
			return fmt.Errorf("%s（%s）", e.Error.Message, e.Error.Code)
		}
		return fmt.Errorf("伺服器回應 %s", resp.Status)
	}
	return json.Unmarshal(body, v)
}
