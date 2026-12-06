package licet

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

// leaseRenewEvery 是續約間隔，伺服器的租約效期是 15 分鐘
var leaseRenewEvery = 5 * time.Minute

// Lease 是同時上線的租約，由 Hold 取得並在背景續約
type Lease struct {
	c      *Client
	token  string
	cancel context.CancelFunc
	done   chan struct{}
	lost   chan error

	mu      sync.Mutex
	expires time.Time
}

// Hold 取得同時上線的租約並在背景每 5 分鐘續約，授權沒有同時上線限制時也會成功
// 同時使用的裝置額滿時回傳 Code 為 concurrency_exhausted 的 *Error
// 暫時連不上時會繼續重試，租約到期前都不算失效
func (c *Client) Hold(ctx context.Context) (*Lease, error) {
	st, err := c.loadState()
	if err != nil {
		return nil, err
	}
	expires, err := c.checkout(ctx, st.Token)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	l := &Lease{c: c, token: st.Token, cancel: cancel, done: make(chan struct{}), lost: make(chan error, 1), expires: expires}
	go l.renew(ctx)
	return l, nil
}

func (c *Client) checkout(ctx context.Context, token string) (time.Time, error) {
	var res struct {
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := c.post(ctx, "/v1/leases", token, nil, &res); err != nil {
		return time.Time{}, err
	}
	return res.ExpiresAt, nil
}

func (l *Lease) renew(ctx context.Context) {
	defer close(l.done)
	t := time.NewTicker(leaseRenewEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		exp, err := l.c.checkout(ctx, l.token)
		switch {
		case err == nil:
			l.mu.Lock()
			l.expires = exp
			l.mu.Unlock()
			continue
		case ctx.Err() != nil:
			return
		case errors.Is(err, ErrUnavailable) && l.c.now().Before(l.ExpiresAt()):
			continue
		}
		l.lost <- err
		return
	}
}

// ExpiresAt 是租約目前的到期時間
func (l *Lease) ExpiresAt() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.expires
}

// Lost 在租約失效時收到原因，例如裝置被停用、授權暫停，或連不上直到租約到期，之後不再續約
func (l *Lease) Lost() <-chan error { return l.lost }

// Release 停止續約並歸還租約，讓其他裝置可以使用，程式結束前呼叫
func (l *Lease) Release(ctx context.Context) error {
	l.cancel()
	<-l.done
	return requestJSON(ctx, l.c.hc, http.MethodDelete, l.c.cfg.Server+"/v1/leases", l.token, nil, nil)
}
