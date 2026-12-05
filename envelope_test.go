package licet

import (
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
)

func newKey(t *testing.T) (ed25519.PrivateKey, KeySet) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := ParseKeys([]string{FormatKey(pub)})
	if err != nil {
		t.Fatal(err)
	}
	return priv, keys
}

func TestOpen(t *testing.T) {
	priv, keys := newKey(t)
	_, other := newKey(t)
	kid := KeyID(priv.Public().(ed25519.PublicKey))
	payload := `{"typ":"` + TypeRelease + `","kid":"` + kid + `","version":"1.0.0"}`
	env := Sign(priv, []byte(payload))
	p, s, _ := strings.Cut(env, ".")
	forged := b64.EncodeToString([]byte(strings.Replace(payload, "1.0.0", "9.9.9", 1))) + "." + s

	cases := []struct {
		name string
		env  string
		keys KeySet
		typ  string
		err  error
	}{
		{"正確", env, keys, TypeRelease, nil},
		{"內容被竄改", forged, keys, TypeRelease, ErrBadSignature},
		{"金鑰不在信任清單", env, other, TypeRelease, ErrUnknownKey},
		{"類型不符", env, keys, TypeCertificate, ErrBadEnvelope},
		{"缺少簽章", p, keys, TypeRelease, ErrBadEnvelope},
	}
	for _, tc := range cases {
		got, err := Open(tc.env, tc.keys, tc.typ)
		if !errors.Is(err, tc.err) {
			t.Errorf("%s：錯誤 %v，預期 %v", tc.name, err, tc.err)
		}
		if tc.err == nil && string(got) != payload {
			t.Errorf("%s：payload 不符：%s", tc.name, got)
		}
	}
}

func TestParseKeysRejectsWrongKid(t *testing.T) {
	_, keys := newKey(t)
	for _, pub := range keys {
		raw := strings.SplitN(FormatKey(pub), ":", 2)[1]
		if _, err := ParseKeys([]string{"0000000000000000:" + raw}); err == nil {
			t.Fatal("kid 與公鑰不符應該失敗")
		}
		if _, err := ParseKeys([]string{raw}); err != nil {
			t.Fatalf("不帶 kid 應該可以解析：%v", err)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "0.9.9", 1},
		{"1.0.0", "1.0.0", 0},
		{"1.0.0-beta.2", "1.0.0", -1},
		{"0.10.0", "0.9.0", 1},
	}
	for _, tc := range cases {
		if got, err := CompareVersions(tc.a, tc.b); err != nil || got != tc.want {
			t.Errorf("CompareVersions(%s, %s) = %d, %v；預期 %d", tc.a, tc.b, got, err, tc.want)
		}
	}
	if _, err := CompareVersions("v1.0", "1.0.0"); err == nil {
		t.Error("非 SemVer 應該回傳錯誤")
	}
}
