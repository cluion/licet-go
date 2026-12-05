// demo 示範產品如何使用 licet SDK。設定用環境變數：
//
//	LICET_SERVER、LICET_PRODUCT、LICET_CERT_KEYS、LICET_RELEASE_KEYS（逗號分隔的 "kid:base64" 公鑰）
//
// 用法：demo status | activate 授權碼 | link | refresh | update | deactivate
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cluion/licet-go"
)

const version = "0.1.0"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("用法：demo status | activate 授權碼或啟用碼 | link | refresh | update | deactivate")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	c, err := licet.New(licet.Config{
		Server:      os.Getenv("LICET_SERVER"),
		Product:     os.Getenv("LICET_PRODUCT"),
		CertKeys:    strings.Split(os.Getenv("LICET_CERT_KEYS"), ","),
		ReleaseKeys: strings.Split(os.Getenv("LICET_RELEASE_KEYS"), ","),
		StateDir:    dir + "/licet-demo",
		Version:     version,
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	host, _ := os.Hostname()

	var lic *licet.License
	switch args[0] {
	case "status":
		lic, err = c.Current()
	case "activate":
		if len(args) != 2 {
			return errors.New("用法：demo activate 授權碼或啟用碼")
		}
		cred := licet.EnrollCode(args[1]) // 網頁「新增裝置」產生的一次性啟用碼
		if strings.HasPrefix(args[1], "LCT-") {
			cred = licet.LicenseKey(args[1])
		}
		lic, err = c.Activate(ctx, cred, host)
	case "link":
		login, lerr := c.StartLogin(ctx, host)
		if lerr != nil {
			return lerr
		}
		fmt.Printf("請在瀏覽器開啟 %s\n（或到 %s 輸入 %s）\n", login.URL, login.VerificationURI, login.UserCode)
		lic, err = login.Wait(ctx)
	case "refresh":
		lic, err = c.Refresh(ctx)
	case "update":
		return update(ctx, c)
	case "deactivate":
		if err := c.Deactivate(ctx); err != nil {
			return err
		}
		fmt.Println("已停用這台機器")
		return nil
	default:
		return fmt.Errorf("不認得的指令 %q", args[0])
	}
	var le *licet.Error
	switch {
	case errors.Is(err, licet.ErrNotActivated):
		return errors.New("尚未啟用：demo activate 授權碼或啟用碼，或 demo link 綁定帳號")
	case errors.Is(err, licet.ErrUnavailable):
		return fmt.Errorf("暫時連不上授權服務，繼續使用現有授權：%w", err)
	case errors.As(err, &le):
		return fmt.Errorf("授權無法使用：%s", le.Message)
	case err != nil:
		return err
	}
	fmt.Printf("%s %s（%s）\n裝置 %s，憑證到 %s\n", lic.ProductName, lic.Edition, lic.Customer, lic.Device, lic.ExpiresAt.Local().Format(time.DateTime))
	if lic.LicenseExpiresAt != nil {
		fmt.Printf("授權到期：%s\n", lic.LicenseExpiresAt.Local().Format(time.DateOnly))
	}
	return nil
}

func update(ctx context.Context, c *licet.Client) error {
	rel, err := c.CheckUpdate(ctx, "app", "stable", version)
	if err != nil {
		return err
	}
	if rel == nil {
		fmt.Println("已是最新版", version)
		return nil
	}
	fmt.Printf("新版 %s：%s\n", rel.Version, rel.Notes)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := c.ApplyUpdate(ctx, rel, exe); err != nil {
		return err
	}
	fmt.Println("已更新，請重新啟動")
	return nil
}
