package licet

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// fakeAuthority 簽發測試憑證，並提供可切換回應的 /v1/refresh
type fakeAuthority struct {
	t       *testing.T
	priv    ed25519.PrivateKey
	pub     ed25519.PublicKey
	srv     *httptest.Server
	status  int // /v1/refresh 回應的狀態碼，0 表示正常換發
	code    string
	hits    atomic.Int32
	machine string
}

func newFakeAuthority(t *testing.T) *fakeAuthority {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("machine-1"))
	a := &fakeAuthority{t: t, priv: priv, pub: pub, machine: hex.EncodeToString(sum[:])}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.hits.Add(1)
		if r.URL.Path != "/v1/refresh" || r.Header.Get("Authorization") != "Bearer lct_d_test" {
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if a.status != 0 {
			w.WriteHeader(a.status)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": a.code, "message": a.code}})
			return
		}
		now := time.Now().UTC().Truncate(time.Second)
		json.NewEncoder(w).Encode(map[string]string{"certificate": a.cert(now, now.Add(30*24*time.Hour))})
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *fakeAuthority) cert(issued, expires time.Time) string {
	a.t.Helper()
	b, err := json.Marshal(Certificate{Typ: TypeCertificate, V: 1, Kid: KeyID(a.pub), License: "lic_1", Product: "app",
		Device: "dev_1", Machine: a.machine, Features: []string{}, IssuedAt: issued, ExpiresAt: expires})
	if err != nil {
		a.t.Fatal(err)
	}
	return Sign(a.priv, b)
}

func (a *fakeAuthority) client(now time.Time) *Client {
	a.t.Helper()
	c, err := New(Config{Server: a.srv.URL, Product: "app", MachineID: "machine-1", StateDir: a.t.TempDir(),
		CertKeys: []string{FormatKey(a.pub)}})
	if err != nil {
		a.t.Fatal(err)
	}
	c.now = func() time.Time { return now }
	return c
}

func code(err error) string {
	var le *Error
	if errors.As(err, &le) {
		return le.Code
	}
	return ""
}

func TestCurrentClock(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		issued time.Time
		seen   time.Time
		want   string
	}{
		{"正常", now.Add(-time.Hour), now.Add(-time.Hour), ""},
		{"容許幾分鐘誤差", now.Add(3 * time.Minute), now.Add(3 * time.Minute), ""},
		{"簽發時間在未來：時鐘被往回調", now.Add(time.Hour), time.Time{}, "clock_invalid"},
		{"比上次看到的時間還早：時鐘被往回調", now.Add(-10 * 24 * time.Hour), now.Add(2 * 24 * time.Hour), "clock_invalid"},
		{"舊狀態檔沒有上次看到的時間", now.Add(-time.Hour), time.Time{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newFakeAuthority(t)
			c := a.client(now)
			if err := c.saveState(state{Token: "lct_d_test", Certificate: a.cert(tt.issued, now.Add(20*24*time.Hour)), Seen: tt.seen}); err != nil {
				t.Fatal(err)
			}
			_, err := c.Current()
			if got := code(err); got != tt.want || (tt.want == "" && err != nil) {
				t.Fatalf("Current() = %v，想要 %q", err, tt.want)
			}
		})
	}
}

func TestCurrentRecordsSeen(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	a := newFakeAuthority(t)
	c := a.client(now)
	if err := c.saveState(state{Token: "lct_d_test", Certificate: a.cert(now.Add(-time.Hour), now.Add(time.Hour*48)), Seen: now.Add(-2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Current(); err != nil {
		t.Fatal(err)
	}
	st, _ := c.loadState()
	if !st.Seen.Equal(now) {
		t.Fatalf("超過 1 小時應寫回上次看到的時間：%v", st.Seen)
	}
	// 之後把時鐘調回 1 天前，即使憑證還在效期內也要拒絕
	c.now = func() time.Time { return now.Add(-24 * time.Hour) }
	if _, err := c.Current(); code(err) != "clock_invalid" {
		t.Fatalf("時鐘往回調應拒絕：%v", err)
	}
}

func TestCheck(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	tests := []struct {
		name     string
		issued   time.Time
		expires  time.Time
		seen     time.Time
		status   int
		code     string
		wantHits int32
		wantErr  string
		wantNew  bool // 拿到新簽發的憑證
	}{
		{"簽發不到 1 天不連線", now.Add(-time.Hour), now.Add(29 * 24 * time.Hour), now, 0, "", 0, "", false},
		{"超過 1 天換發新憑證", now.Add(-2 * 24 * time.Hour), now.Add(28 * 24 * time.Hour), now, 0, "", 1, "", true},
		{"連不上時沿用仍有效的憑證", now.Add(-2 * 24 * time.Hour), now.Add(28 * 24 * time.Hour), now, http.StatusServiceUnavailable, "", 1, "", false},
		{"連不上且憑證已過期", now.Add(-31 * 24 * time.Hour), now.Add(-24 * time.Hour), now, http.StatusServiceUnavailable, "", 1, "certificate_expired", false},
		{"授權被暫停", now.Add(-2 * 24 * time.Hour), now.Add(28 * 24 * time.Hour), now, http.StatusForbidden, "license_suspended", 1, "license_suspended", false},
		{"時鐘被往回調後連線重設", now.Add(-time.Hour), now.Add(29 * 24 * time.Hour), now.Add(48 * time.Hour), 0, "", 1, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newFakeAuthority(t)
			a.status, a.code = tt.status, tt.code
			c := a.client(now)
			if err := c.saveState(state{Token: "lct_d_test", Certificate: a.cert(tt.issued, tt.expires), Seen: tt.seen}); err != nil {
				t.Fatal(err)
			}
			l, err := c.Check(context.Background())
			if a.hits.Load() != tt.wantHits {
				t.Fatalf("連線次數 %d，想要 %d", a.hits.Load(), tt.wantHits)
			}
			if tt.wantErr != "" {
				if code(err) != tt.wantErr {
					t.Fatalf("Check() = %v，想要 %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Check() = %v", err)
			}
			if got := !l.IssuedAt.Equal(tt.issued); got != tt.wantNew {
				t.Fatalf("是否換發新憑證 = %v，想要 %v", got, tt.wantNew)
			}
		})
	}
}
