package release

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/cluion/licet-go"
)

// sign → publish 走一次 CI 實際會用的指令，伺服器端以 httptest 檢查收到的內容
func TestSignAndPublish(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	keyFile, pkg, envFile := filepath.Join(dir, "release.key"), filepath.Join(dir, "scry-linux.tar.gz"), filepath.Join(dir, "release.env")
	if err := os.WriteFile(keyFile, []byte(base64.StdEncoding.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pkg, []byte("package bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Run([]string{"sign", "-key", keyFile, "-product", "scry", "-component", "app", "-version", "v2.0.0",
		"-out", envFile, "linux-amd64=" + pkg}); err != nil {
		t.Fatal(err)
	}
	envelope, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := sdk.Open(string(envelope), sdk.KeySet{sdk.KeyID(pub): pub}, sdk.TypeRelease)
	if err != nil {
		t.Fatalf("版本資訊簽章驗證失敗：%v", err)
	}
	var m sdk.Manifest
	if err := json.Unmarshal(payload, &m); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("package bytes"))
	want := sdk.File{Name: "scry-linux.tar.gz", SHA256: hex.EncodeToString(sum[:]), Size: 13}
	if m.Product != "scry" || m.Component != "app" || m.Version != "2.0.0" || m.Files["linux-amd64"] != want {
		t.Fatalf("版本資訊內容不對：%+v", m)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/releases" || r.Header.Get("Authorization") != "Bearer ci-token" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		f, h, err := r.FormFile("file.linux-amd64")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(f)
		if r.FormValue("envelope") != string(envelope) || r.FormValue("channel") != "stable" ||
			h.Filename != "scry-linux.tar.gz" || string(body) != "package bytes" {
			http.Error(w, "unexpected form", http.StatusBadRequest)
			return
		}
		w.Write([]byte(`{"id":"r1","version":"2.0.0","channel":"stable"}`))
	}))
	defer srv.Close()

	t.Setenv("LICET_CI_TOKEN", "ci-token")
	if err := Run([]string{"publish", "-server", srv.URL + "/", "-envelope", envFile, "-channel", "stable", "linux-amd64=" + pkg}); err != nil {
		t.Fatal(err)
	}
}

func TestPublishServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"error":{"code":"version_exists","message":"這個版本已經發佈過"}}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	envFile, pkg := filepath.Join(dir, "release.env"), filepath.Join(dir, "app.tar.gz")
	os.WriteFile(envFile, []byte("x.y\n"), 0o644)
	os.WriteFile(pkg, []byte("pkg"), 0o644)

	t.Setenv("LICET_CI_TOKEN", "ci-token")
	err := Run([]string{"publish", "-server", srv.URL, "-envelope", envFile, "linux-amd64=" + pkg})
	if err == nil || err.Error() != "這個版本已經發佈過（version_exists）" {
		t.Fatalf("應回傳伺服器的錯誤訊息，得到 %v", err)
	}
}

func TestRunUsageErrors(t *testing.T) {
	t.Setenv("LICET_CI_TOKEN", "")
	t.Setenv("LICET_RELEASE_KEY_FILE", "")
	t.Setenv("LICET_SERVER", "")
	for _, args := range [][]string{
		nil,
		{"unknown"},
		{"sign", "-product", "scry"},
		{"publish", "-server", "http://x", "-envelope", "e"},
	} {
		if err := Run(args); err == nil || !strings.HasPrefix(err.Error(), "用法：") {
			t.Errorf("Run(%q) 應回傳用法說明，得到 %v", args, err)
		}
	}
	for _, arg := range []string{"linux-amd64", "Linux=x", "linux-amd64="} {
		if _, err := parsePlatformFiles([]string{arg}); err == nil {
			t.Errorf("parsePlatformFiles(%q) 應失敗", arg)
		}
	}
	if _, err := parsePlatformFiles([]string{"a=x", "a=y"}); err == nil || !strings.Contains(err.Error(), "重複") {
		t.Errorf("重複平台應失敗，得到 %v", err)
	}
}
