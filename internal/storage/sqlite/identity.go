package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/domain"
)

const userColumns = `id, organization_id, username, display_name, password_hash, role, active, created_at, updated_at`

func (s *Store) CreateOrganization(ctx context.Context, org domain.Organization) (domain.Organization, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO organizations(name, code, created_at) VALUES(?,?,?)`, org.Name, org.Code, formatTime(org.CreatedAt))
	if err != nil {
		return domain.Organization{}, translate(fmt.Errorf("insert organization: %w", err))
	}
	org.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Organization{}, fmt.Errorf("organization id: %w", err)
	}
	return org, nil
}

func (s *Store) CreateUser(ctx context.Context, user domain.User) (domain.User, error) {
	if err := user.Validate(); err != nil {
		return domain.User{}, err
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO users(
        organization_id, username, display_name, password_hash, role, active, created_at, updated_at
    ) VALUES(?,?,?,?,?,?,?,?)`, user.Organization, user.Username, user.DisplayName, user.PasswordHash,
		user.Role, boolInt(user.Active), formatTime(user.CreatedAt), formatTime(user.UpdatedAt))
	if err != nil {
		return domain.User{}, translate(fmt.Errorf("insert user: %w", err))
	}
	user.ID, err = result.LastInsertId()
	if err != nil {
		return domain.User{}, fmt.Errorf("user id: %w", err)
	}
	return user, nil
}

func (s *Store) UserByUsername(ctx context.Context, username string) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE username = ?`, username))
}

func (s *Store) UserByID(ctx context.Context, id int64) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
}

func (s *Store) SetUserActive(ctx context.Context, id int64, active bool, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE users SET active=?, updated_at=? WHERE id=?`, boolInt(active), formatTime(now), id)
	if err != nil {
		return fmt.Errorf("set user active: %w", err)
	}
	return requireChanged(result, domain.ErrNotFound)
}

func (s *Store) CreateSession(ctx context.Context, session domain.Session) (domain.Session, error) {
	return createSession(ctx, s.db, session)
}

func createSession(ctx context.Context, q dbtx, session domain.Session) (domain.Session, error) {
	result, err := q.ExecContext(ctx, `INSERT INTO sessions(user_id, token_hash, expires_at, revoked_at, created_at, last_seen_at)
        VALUES(?,?,?,?,?,?)`, session.UserID, session.TokenHash, formatTime(session.ExpiresAt), nullableTime(session.RevokedAt),
		formatTime(session.CreatedAt), formatTime(session.LastSeen))
	if err != nil {
		return domain.Session{}, translate(fmt.Errorf("insert session: %w", err))
	}
	session.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Session{}, fmt.Errorf("session id: %w", err)
	}
	return session, nil
}

func (s *Store) SessionByHash(ctx context.Context, hash string) (domain.Session, domain.User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT
        s.id, s.user_id, s.token_hash, s.expires_at, s.revoked_at, s.created_at, s.last_seen_at,
        u.id, u.organization_id, u.username, u.display_name, u.password_hash, u.role, u.active, u.created_at, u.updated_at
        FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ?`, hash)
	var session domain.Session
	var user domain.User
	var expires, sessionCreated, lastSeen string
	var revoked sql.NullString
	var role, userCreated, userUpdated string
	var active int
	err := row.Scan(&session.ID, &session.UserID, &session.TokenHash, &expires, &revoked, &sessionCreated, &lastSeen,
		&user.ID, &user.Organization, &user.Username, &user.DisplayName, &user.PasswordHash, &role, &active, &userCreated, &userUpdated)
	if err != nil {
		return domain.Session{}, domain.User{}, translate(err)
	}
	if session.ExpiresAt, err = parseTime(expires); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if session.RevokedAt, err = parseNullableTime(revoked); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if session.CreatedAt, err = parseTime(sessionCreated); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if session.LastSeen, err = parseTime(lastSeen); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	user.Role = domain.Role(role)
	user.Active = active == 1
	if user.CreatedAt, err = parseTime(userCreated); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if user.UpdatedAt, err = parseTime(userUpdated); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	return session, user, nil
}

func (s *Store) TouchSession(ctx context.Context, id int64, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id = ? AND revoked_at IS NULL AND expires_at > ?`,
		formatTime(now), id, formatTime(now))
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return requireChanged(result, domain.ErrExpired)
}

func (s *Store) RevokeUserSession(ctx context.Context, userID int64, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE sessions SET revoked_at = ? WHERE id = (
		SELECT id FROM sessions WHERE user_id = ? AND revoked_at IS NULL ORDER BY created_at, id LIMIT 1
	)`, formatTime(now), userID)
	if err != nil {
		return fmt.Errorf("revoke user session: %w", err)
	}
	return requireChanged(result, domain.ErrNotFound)
}

func (s *Store) RevokeSession(ctx context.Context, id int64, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE sessions SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, formatTime(now), id)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return requireChanged(result, domain.ErrNotFound)
}

func (s *Store) RevokeExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE sessions SET revoked_at = ? WHERE revoked_at IS NULL AND expires_at <= ?`, formatTime(now), formatTime(now))
	if err != nil {
		return 0, fmt.Errorf("revoke expired sessions: %w", err)
	}
	return result.RowsAffected()
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
