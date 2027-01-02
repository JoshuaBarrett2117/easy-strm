package store

import (
	"easy-strm/internal/domain"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/pkg/password"
	"fmt"
)

// SeedAdmin 确保默认管理员存在，且库中至少有一个管理员角色。
func SeedAdmin() error {
	const adminName = "admin"

	user, err := GetUserByName(adminName)
	if err == nil && user != nil {
		pkglogger.Debug("Admin user '%s' already exists.", adminName)
		return ensureAdminRole(adminName)
	}

	pkglogger.Info("Admin user not found. Creating default admin user...")
	hashed, err := password.Hash(password.DefaultPassword)
	if err != nil {
		return fmt.Errorf("failed to hash admin password: %v", err)
	}
	// 初始口令 admin：登录后前端按 must_change_password 要求立即修改。
	if _, err = CreateUser(adminName, hashed, domain.RoleAdmin); err != nil {
		return fmt.Errorf("failed to create admin user: %v", err)
	}
	pkglogger.Info("Admin user '%s' created successfully.", adminName)
	return nil
}
