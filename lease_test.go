package licet

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestHold(t *testing.T) {
	leaseRenewEvery = 10 * time.Millisecond
	t.Cleanup(func() { leaseRenewEvery = 5 * time.Minute })
	tests := []struct {
		name      string
		first     int           // 第一次取得租約的狀態碼
		expiresIn time.Duration // 第一次回傳的租約效期
		later     int           // 之後續約的狀態碼
		laterCode string
		wantHold  string // Hold 應回傳的錯誤代碼
		wantLost  string // Lost 應收到的錯誤代碼，unavailable 表示 ErrUnavailable，空字串表示不失效
	}{
		{"續約成功不失效", 200, 15 * time.Minute, 200, "", "", ""},
		{"暫時連不上但租約未到期就繼續", 200, 15 * time.Minute, 503, "", "", ""},
		{"連不上直到租約到期", 200, -time.Second, 503, "", "", "unavailable"},
		{"裝置被停用", 200, 15 * time.Minute, 401, "device_revoked", "", "device_revoked"},
		{"同時使用額滿", 409, 0, 0, "", "concurrency_exhausted", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var posts, deletes atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					deletes.Add(1)
					w.WriteHeader(http.StatusNoContent)
					return
				}
				status, code := tt.later, tt.laterCode
				if posts.Add(1) == 1 {
					status, code = tt.first, "concurrency_exhausted"
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				if status == 200 {
					json.NewEncoder(w).Encode(map[string]time.Time{"expires_at": time.Now().Add(tt.expiresIn)})
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": code}})
			}))
			defer srv.Close()
			a := newFakeAuthority(t)
			c := a.client(time.Now())
			c.cfg.Server = srv.URL
			if err := c.saveState(state{Token: "lct_d_test"}); err != nil {
				t.Fatal(err)
			}

			l, err := c.Hold(context.Background())
			if tt.wantHold != "" {
				if code(err) != tt.wantHold {
					t.Fatalf("Hold() = %v，想要 %q", err, tt.wantHold)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-l.Lost():
				got := code(err)
				if errors.Is(err, ErrUnavailable) {
					got = "unavailable"
				}
				if got != tt.wantLost {
					t.Fatalf("Lost() = %v，想要 %q", err, tt.wantLost)
				}
			case <-time.After(200 * time.Millisecond):
				if tt.wantLost != "" {
					t.Fatalf("應收到失效通知 %q", tt.wantLost)
				}
				if posts.Load() < 3 {
					t.Fatalf("應在背景持續續約，只送了 %d 次", posts.Load())
				}
			}
			if err := l.Release(context.Background()); err != nil {
				t.Fatal(err)
			}
			if deletes.Load() != 1 {
				t.Fatal("Release 應歸還租約")
			}
		})
	}
}
