package store

import (
	"database/sql"
	"easy-strm/internal/domain"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/pkg/password"
	"errors"
	"fmt"
)

const userColumns = "id, name, password, role, create_time, update_time"

func scanUser(row interface{ Scan(...interface{}) error }) (*User, error) {
	user := &User{}
	if err := row.Scan(&user.ID, &user.Name, &user.Password, &user.Role, &user.CreateTime, &user.UpdateTime); err != nil {
		return nil, err
	}
	user.Role = domain.NormalizeRole(user.Role)
	return user, nil
}

// GetUserByID 根据ID获取用户
func GetUserByID(id int) (*User, error) {
	user, err := scanUser(db.QueryRow("SELECT "+userColumns+" FROM t_user WHERE id = $1", id))
	if err != nil {
		pkglogger.Error("Failed to get user by ID %d: %v", id, err)
		return nil, err
	}
	return user, nil
}

// GetUserByName 根据用户名获取用户
func GetUserByName(name string) (*User, error) {
	pkglogger.Debug("Getting user by name")
	user, err := scanUser(db.QueryRow("SELECT "+userColumns+" FROM t_user WHERE name = $1", name))
	if err != nil {
		pkglogger.Debug("User not found by name")
		return nil, err
	}
	return user, nil
}

// GetFirstAdminUser 返回 ID 最小的管理员；全局 API Key 以该用户身份访问。
func GetFirstAdminUser() (*User, error) {
	return scanUser(db.QueryRow("SELECT "+userColumns+" FROM t_user WHERE role = $1 ORDER BY id LIMIT 1", domain.RoleAdmin))
}

// GetUserRole 只读角色，供管理接口中间件使用。
func GetUserRole(id int) (string, error) {
	var role string
	if err := db.QueryRow("SELECT role FROM t_user WHERE id = $1", id).Scan(&role); err != nil {
		return "", err
	}
	return domain.NormalizeRole(role), nil
}

// CreateUser 创建新用户，password 为已生成的存储值（bcrypt 或旧版 MD5）。
func CreateUser(name, password, role string) (*User, error) {
	pkglogger.Debug("Creating new user")
	user, err := scanUser(db.QueryRow("INSERT INTO t_user (name, password, role) VALUES ($1, $2, $3) RETURNING "+userColumns, name, password, domain.NormalizeRole(role)))
	if err != nil {
		pkglogger.Error("Failed to create user: error_type=%T", err)
		return nil, err
	}
	pkglogger.Info("Created new user (ID: %d, role: %s)", user.ID, user.Role)
	return user, nil
}

// ensureAdminRole 库里没有任何管理员时，把名为 admin 的用户恢复为管理员，避免管理接口全部锁死。
func ensureAdminRole(name string) error {
	if _, err := GetFirstAdminUser(); err == nil {
		return nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	result, err := db.Exec("UPDATE t_user SET role = $1 WHERE name = $2", domain.RoleAdmin, name)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n > 0 {
		pkglogger.Warn("没有任何管理员账号，已将用户 %s 恢复为管理员", name)
	}
	return nil
}

// VerifyPassword 校验口令：bcrypt 存储比对明文；旧版 MD5 存储兼容明文与旧页面提交的 MD5。
func VerifyPassword(hashedPassword, input string) error {
	if ok, _ := password.Check(hashedPassword, input); !ok {
		pkglogger.Debug("Password verification failed")
		return fmt.Errorf("invalid password")
	}
	return nil
}

// UpdateUserPassword 保存新的口令存储值（bcrypt）。
func UpdateUserPassword(id int, hashed string) error {
	result, err := db.Exec("UPDATE t_user SET password = $1, update_time = CURRENT_TIMESTAMP WHERE id = $2", hashed, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
