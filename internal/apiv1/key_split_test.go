package apiv1

import (
	"fmt"
	"net/http"
	"testing"

	"llmgate/internal/store"
)

// createChannelWithKeys 建一个渠道并按给定 keys JSON 数组录入 Key，返回渠道 ID。
func createChannelWithKeys(t *testing.T, r http.Handler, tok, keysJSON string) int64 {
	t.Helper()
	w := do(r, http.MethodPost, basePath+"/channels",
		fmt.Sprintf(`{"name":"c","base_url":"http://x","keys":%s}`, keysJSON), tok, "")
	if w.Code != http.StatusOK {
		t.Fatalf("create channel = %d, body=%s", w.Code, w.Body.String())
	}
	var created struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	decodeBody(t, w, &created)
	return created.Data.ID
}

func fetchKeyViews(t *testing.T, r http.Handler, tok string, chID int64) []keyView {
	t.Helper()
	var kl struct {
		Data []keyView `json:"data"`
	}
	decodeBody(t, do(r, http.MethodGet, fmt.Sprintf("%s/channels/%d/keys", basePath, chID), "", tok, ""), &kl)
	return kl.Data
}

func revealSecret(t *testing.T, r http.Handler, tok string, keyID int64) keySecretView {
	t.Helper()
	w := do(r, http.MethodGet, fmt.Sprintf("%s/channels/keys/%d/secret", basePath, keyID), "", tok, "")
	if w.Code != http.StatusOK {
		t.Fatalf("reveal = %d, body=%s", w.Code, w.Body.String())
	}
	var s struct {
		Data keySecretView `json:"data"`
	}
	decodeBody(t, w, &s)
	return s.Data
}

// TestKeyAddAKSKForms 覆盖新增 Key 的三种录入形态：显式 ak+sk、仅 sk、旧版合并 key。
func TestKeyAddAKSKForms(t *testing.T) {
	a := newApp(t)
	r := newRouter(a, nil)
	tok := testAdminToken

	chID := createChannelWithKeys(t, r, tok,
		`[{"name":"pair","ak":"AK123","sk":"SK456"},{"name":"skonly","sk":"sk-only"},{"name":"legacy","key":"LAK:Lsk"}]`)
	keys := fetchKeyViews(t, r, tok, chID)
	if len(keys) != 3 {
		t.Fatalf("keys = %+v", keys)
	}
	byName := map[string]keyView{}
	for _, k := range keys {
		byName[k.Name] = k
	}
	if k := byName["pair"]; !k.HasAK || k.AKMasked == "" || k.KeyTail != "K456" {
		t.Fatalf("pair key view = %+v", k)
	}
	if k := byName["skonly"]; k.HasAK || k.AKMasked != "" || k.KeyTail != "only" {
		t.Fatalf("sk-only key view = %+v", k)
	}
	if k := byName["legacy"]; !k.HasAK {
		t.Fatalf("legacy key view = %+v", k)
	}

	pair := revealSecret(t, r, tok, byName["pair"].ID)
	if pair.AK != "AK123" || pair.SK != "SK456" || pair.Key != "AK123:SK456" {
		t.Fatalf("pair secret = %+v", pair)
	}
	only := revealSecret(t, r, tok, byName["skonly"].ID)
	if only.AK != "" || only.SK != "sk-only" || only.Key != "sk-only" {
		t.Fatalf("sk-only secret = %+v", only)
	}
	legacy := revealSecret(t, r, tok, byName["legacy"].ID)
	if legacy.AK != "LAK" || legacy.SK != "Lsk" || legacy.Key != "LAK:Lsk" {
		t.Fatalf("legacy input split = %+v", legacy)
	}
}

// TestBulkImportBothForms 覆盖批量导入的 name=sk 与 name=AK:SK 两种写法。
func TestBulkImportBothForms(t *testing.T) {
	a := newApp(t)
	r := newRouter(a, nil)
	tok := testAdminToken

	chID := createChannelWithKeys(t, r, tok, `[]`)
	plainSK := "bulk-plain-sk"
	pairAK, pairSK := "BulkAK", "BulkSK"
	body := fmt.Sprintf(`{"keys":[%q,%q]}`, plainSK, pairAK+":"+pairSK)
	w := do(r, http.MethodPost, fmt.Sprintf("%s/channels/%d/keys", basePath, chID), body, tok, "")
	if w.Code != http.StatusOK {
		t.Fatalf("bulk add = %d, body=%s", w.Code, w.Body.String())
	}
	keys := fetchKeyViews(t, r, tok, chID)
	if len(keys) != 2 {
		t.Fatalf("keys = %+v", keys)
	}
	plain := revealSecret(t, r, tok, keys[0].ID)
	if plain.AK != "" || plain.SK != plainSK {
		t.Fatalf("plain bulk secret = %+v", plain)
	}
	pair := revealSecret(t, r, tok, keys[1].ID)
	if pair.AK != pairAK || pair.SK != pairSK {
		t.Fatalf("pair bulk secret = %+v", pair)
	}
}

// TestKeyUpdateSeparateAKSK 覆盖分字段更新：只换 SK 保留 AK、只换 AK 保留 SK、显式清空 AK。
func TestKeyUpdateSeparateAKSK(t *testing.T) {
	a := newApp(t)
	r := newRouter(a, nil)
	tok := testAdminToken

	chID := createChannelWithKeys(t, r, tok, `[{"name":"k","ak":"AK1","sk":"SK1"}]`)
	keyID := fetchKeyViews(t, r, tok, chID)[0].ID

	if w := do(r, http.MethodPut, fmt.Sprintf("%s/channels/keys/%d", basePath, keyID), `{"sk":"SK2"}`, tok, ""); w.Code != http.StatusOK {
		t.Fatalf("update sk = %d, body=%s", w.Code, w.Body.String())
	}
	if got := revealSecret(t, r, tok, keyID); got.AK != "AK1" || got.SK != "SK2" {
		t.Fatalf("after sk-only update = %+v", got)
	}

	if w := do(r, http.MethodPut, fmt.Sprintf("%s/channels/keys/%d", basePath, keyID), `{"ak":"AK2"}`, tok, ""); w.Code != http.StatusOK {
		t.Fatalf("update ak = %d, body=%s", w.Code, w.Body.String())
	}
	if got := revealSecret(t, r, tok, keyID); got.AK != "AK2" || got.SK != "SK2" {
		t.Fatalf("after ak-only update = %+v", got)
	}

	if w := do(r, http.MethodPut, fmt.Sprintf("%s/channels/keys/%d", basePath, keyID), `{"ak":""}`, tok, ""); w.Code != http.StatusOK {
		t.Fatalf("clear ak = %d, body=%s", w.Code, w.Body.String())
	}
	if got := revealSecret(t, r, tok, keyID); got.AK != "" || got.SK != "SK2" || got.Key != "SK2" {
		t.Fatalf("after clearing ak = %+v", got)
	}

	// 旧版整体替换字段仍可用，并按首个冒号拆分
	if w := do(r, http.MethodPut, fmt.Sprintf("%s/channels/keys/%d", basePath, keyID), `{"key":"OLD:SK3"}`, tok, ""); w.Code != http.StatusOK {
		t.Fatalf("update legacy key = %d, body=%s", w.Code, w.Body.String())
	}
	if got := revealSecret(t, r, tok, keyID); got.AK != "OLD" || got.SK != "SK3" {
		t.Fatalf("after legacy update = %+v", got)
	}
}

// TestLegacyStoredBlobReadAndBackfill 覆盖历史合并密文：回填前读取正确，回填幂等且不损坏数据。
func TestLegacyStoredBlobReadAndBackfill(t *testing.T) {
	a := newApp(t)
	r := newRouter(a, nil)
	tok := testAdminToken

	chID := createChannelWithKeys(t, r, tok, `[]`)
	keyID := int64(0)
	legacyEnc, err := a.Secret.Encrypt("LegAK:LegSK")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if err := store.AddChannelKeys(a.DB, chID, []store.KeyInput{{Name: "legacy-row", Encrypted: legacyEnc}}); err != nil {
		t.Fatalf("insert key: %v", err)
	}
	keyID = fetchKeyViews(t, r, tok, chID)[0].ID
	// 模拟历史行：合存密文 + secret_split=0
	if _, err := a.DB.Exec(`UPDATE channel_keys SET secret_split=0 WHERE id=?`, keyID); err != nil {
		t.Fatalf("mark legacy: %v", err)
	}

	if got := revealSecret(t, r, tok, keyID); got.AK != "LegAK" || got.SK != "LegSK" {
		t.Fatalf("legacy read fallback = %+v", got)
	}

	n, err := a.BackfillChannelKeySecrets()
	if err != nil || n != 1 {
		t.Fatalf("backfill = %d, %v; want 1 row", n, err)
	}
	if got := revealSecret(t, r, tok, keyID); got.AK != "LegAK" || got.SK != "LegSK" {
		t.Fatalf("after backfill = %+v", got)
	}
	if n, err := a.BackfillChannelKeySecrets(); err != nil || n != 0 {
		t.Fatalf("second backfill = %d, %v; want 0 rows (idempotent)", n, err)
	}
	var split int
	if err := a.DB.QueryRow(`SELECT secret_split FROM channel_keys WHERE id=?`, keyID).Scan(&split); err != nil || split != 1 {
		t.Fatalf("secret_split = %d, %v; want 1", split, err)
	}
}
