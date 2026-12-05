// Package licet 是 licet 授權與發佈服務的 Go 用戶端：啟用、離線驗證授權憑證、檢查與套用更新。
package licet

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// 簽章格式：base64url(payload) + "." + base64url(signature)，簽的是 payload 原始位元組。
// payload 是 JSON，含 typ 與 kid；授權憑證與版本資訊共用這個格式。

const (
	TypeCertificate = "licet-cert"
	TypeRelease     = "licet-release"
)

var (
	ErrBadEnvelope  = errors.New("簽章資料格式錯誤")
	ErrUnknownKey   = errors.New("簽章金鑰不在信任清單中")
	ErrBadSignature = errors.New("簽章驗證失敗")
)

var b64 = base64.RawURLEncoding

// KeyID 回傳公鑰的識別碼：公鑰 SHA-256 前 8 bytes 的 hex。
func KeyID(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return hex.EncodeToString(h[:8])
}

// KeySet 是信任的公鑰，以 kid 為索引。
type KeySet map[string]ed25519.PublicKey

// ParseKeys 解析公鑰清單，每一項是 base64（標準編碼）的 Ed25519 公鑰，可帶 "kid:" 前綴；
// 帶前綴時檢查 kid 是否與公鑰相符，避免設定貼錯。
func ParseKeys(list []string) (KeySet, error) {
	keys := KeySet{}
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		kid, raw, hasKid := strings.Cut(item, ":")
		if !hasKid {
			raw, kid = kid, ""
		}
		b, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(b) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("公鑰格式錯誤：%q", item)
		}
		pub := ed25519.PublicKey(b)
		if kid != "" && kid != KeyID(pub) {
			return nil, fmt.Errorf("公鑰 %q 的 kid 不符，應為 %s", item, KeyID(pub))
		}
		keys[KeyID(pub)] = pub
	}
	return keys, nil
}

// FormatKey 把公鑰轉成 "kid:base64" 字串，供設定檔與 SDK 使用。
func FormatKey(pub ed25519.PublicKey) string {
	return KeyID(pub) + ":" + base64.StdEncoding.EncodeToString(pub)
}

// Sign 簽署 payload，回傳簽章格式字串。payload 必須含有與 priv 對應的 kid。
func Sign(priv ed25519.PrivateKey, payload []byte) string {
	return b64.EncodeToString(payload) + "." + b64.EncodeToString(ed25519.Sign(priv, payload))
}

// Open 驗證簽章並回傳 payload；typ 必須相符，kid 必須在 keys 中。
func Open(envelope string, keys KeySet, typ string) ([]byte, error) {
	p, s, ok := strings.Cut(strings.TrimSpace(envelope), ".")
	if !ok {
		return nil, ErrBadEnvelope
	}
	payload, err := b64.DecodeString(p)
	if err != nil {
		return nil, ErrBadEnvelope
	}
	sig, err := b64.DecodeString(s)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, ErrBadEnvelope
	}
	var head struct {
		Typ string `json:"typ"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(payload, &head); err != nil {
		return nil, ErrBadEnvelope
	}
	pub, ok := keys[head.Kid]
	if !ok {
		return nil, ErrUnknownKey
	}
	if !ed25519.Verify(pub, payload, sig) {
		return nil, ErrBadSignature
	}
	if head.Typ != typ {
		return nil, fmt.Errorf("%w：類型應為 %s", ErrBadEnvelope, typ)
	}
	return payload, nil
}
