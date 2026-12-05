package licet

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
)

var (
	macUUIDRe = regexp.MustCompile(`"IOPlatformUUID"\s*=\s*"([^"]+)"`)
	winGUIDRe = regexp.MustCompile(`MachineGuid\s+REG_SZ\s+(\S+)`)
)

// MachineID 讀取作業系統的機器識別碼（原始值；送給服務前會先做 SHA-256）。
// Linux：/etc/machine-id；macOS：IOPlatformUUID；Windows：登錄檔 MachineGuid。
func MachineID() (string, error) {
	var id string
	switch runtime.GOOS {
	case "linux":
		for _, p := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
			if b, err := os.ReadFile(p); err == nil {
				id = strings.TrimSpace(string(b))
				break
			}
		}
	case "darwin":
		out, err := exec.Command("ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
		if err != nil {
			return "", fmt.Errorf("licet：讀取機器識別碼失敗：%w", err)
		}
		if m := macUUIDRe.FindSubmatch(out); m != nil {
			id = string(m[1])
		}
	case "windows":
		out, err := exec.Command("reg", "query", `HKLM\SOFTWARE\Microsoft\Cryptography`, "/v", "MachineGuid").Output()
		if err != nil {
			return "", fmt.Errorf("licet：讀取機器識別碼失敗：%w", err)
		}
		if m := winGUIDRe.FindSubmatch(out); m != nil {
			id = string(m[1])
		}
	}
	if id == "" {
		return "", errors.New("licet：讀不到機器識別碼，請在 Config.MachineID 指定")
	}
	return id, nil
}
