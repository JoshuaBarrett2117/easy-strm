package main

import (
	"easy-strm/internal/domain"
	"fmt"
)

// SeedAdmin 确保默认管理员存在，且库中至少有一个管理员角色。
func SeedAdmin() error {
	const adminName = "admin"
	// MD5 hash of "admin"
	const adminPasswordMD5 = "21232f297a57a5a743894a0e4a801fc3"

	user, err := GetUserByName(adminName)
	if err == nil && user != nil {
		Debug("Admin user '%s' already exists.", adminName)
		return ensureAdminRole(adminName)
	}

	Info("Admin user not found. Creating default admin user...")
	if _, err = CreateUser(adminName, adminPasswordMD5, domain.RoleAdmin); err != nil {
		return fmt.Errorf("failed to create admin user: %v", err)
	}
	Info("Admin user '%s' created successfully.", adminName)
	return nil
}
