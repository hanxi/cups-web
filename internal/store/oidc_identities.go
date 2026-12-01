package store

import (
	"context"
	"database/sql"
)

// GetUserByOIDCIdentity 按 (issuer, subject) 查找已绑定的本地用户。
// 未绑定时返回 sql.ErrNoRows。
func GetUserByOIDCIdentity(ctx context.Context, tx *sql.Tx, issuer, subject string) (User, error) {
	row := tx.QueryRowContext(ctx, `SELECT
		u.id, u.username, u.password_hash, u.role, u.protected, u.contact_name, u.phone, u.email,
		u.created_at, u.updated_at
		FROM users u
		JOIN oidc_identities i ON i.user_id = u.id
		WHERE i.issuer = ? AND i.subject = ?`, issuer, subject)
	return scanUser(row)
}

// LinkOIDCIdentity 把 (issuer, subject) 绑定到本地用户。
func LinkOIDCIdentity(ctx context.Context, tx *sql.Tx, userID int64, issuer, subject string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO oidc_identities
		(user_id, issuer, subject, created_at) VALUES (?, ?, ?, ?)`,
		userID, issuer, subject, nowUTC())
	return err
}
