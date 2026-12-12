package store

import (
	"database/sql"

	"llmgate/internal/models"
)

const gatewayTokenCols = `id, name, token_hash, token_enc, enabled, expires_at, last_used_at, created_at`

func scanGatewayToken(row interface{ Scan(...any) error }) (*models.GatewayToken, error) {
	t := &models.GatewayToken{}
	err := row.Scan(&t.ID, &t.Name, &t.TokenHash, &t.TokenEnc, &t.Enabled,
		&t.ExpiresAt, &t.LastUsedAt, &t.CreatedAt)
	if err != nil {
		return nil, err
	}
	return t, nil
}

// ListGatewayTokens 返回全部网关令牌（管理端展示）。
func ListGatewayTokens(db *sql.DB) ([]*models.GatewayToken, error) {
	rows, err := db.Query(`SELECT ` + gatewayTokenCols + ` FROM gateway_tokens ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*models.GatewayToken, 0)
	for rows.Next() {
		t, err := scanGatewayToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetGatewayToken 按 id 获取令牌。
func GetGatewayToken(db *sql.DB, id int64) (*models.GatewayToken, error) {
	row := db.QueryRow(`SELECT `+gatewayTokenCols+` FROM gateway_tokens WHERE id=?`, id)
	t, err := scanGatewayToken(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return t, err
}

// GetGatewayTokenByHash 按令牌哈希查找启用且未过期的令牌（网关鉴权）。
func GetGatewayTokenByHash(db *sql.DB, hash string) (*models.GatewayToken, error) {
	row := db.QueryRow(`SELECT `+gatewayTokenCols+` FROM gateway_tokens
		WHERE token_hash=? AND enabled=1 AND (expires_at=0 OR expires_at > ?)`, hash, models.Now())
	t, err := scanGatewayToken(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return t, err
}

// CreateGatewayToken 插入令牌并返回新 id。
func CreateGatewayToken(db *sql.DB, t *models.GatewayToken) (int64, error) {
	res, err := db.Exec(`
		INSERT INTO gateway_tokens (name, token_hash, token_enc, enabled, expires_at, last_used_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.Name, t.TokenHash, t.TokenEnc, t.Enabled, t.ExpiresAt, t.LastUsedAt, models.Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateGatewayToken 更新令牌名称/启用状态/过期时间。
func UpdateGatewayToken(db *sql.DB, t *models.GatewayToken) error {
	_, err := db.Exec(`UPDATE gateway_tokens SET name=?, enabled=?, expires_at=? WHERE id=?`,
		t.Name, t.Enabled, t.ExpiresAt, t.ID)
	return err
}

// SetGatewayTokenSecret 轮换令牌哈希与加密明文。
func SetGatewayTokenSecret(db *sql.DB, id int64, hash, encrypted string) error {
	_, err := db.Exec(`UPDATE gateway_tokens SET token_hash=?, token_enc=? WHERE id=?`, hash, encrypted, id)
	return err
}

// DeleteGatewayToken 删除令牌。
func DeleteGatewayToken(db *sql.DB, id int64) error {
	_, err := db.Exec(`DELETE FROM gateway_tokens WHERE id=?`, id)
	return err
}

// TouchGatewayToken 更新令牌最近使用时间。
func TouchGatewayToken(db *sql.DB, id int64) error {
	_, err := db.Exec(`UPDATE gateway_tokens SET last_used_at=? WHERE id=?`, models.Now(), id)
	return err
}
