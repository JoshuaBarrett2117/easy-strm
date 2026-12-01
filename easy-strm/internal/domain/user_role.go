package domain

// 用户角色。迁移 00008 起 t_user.role 只允许这两个值（CHECK 约束）。
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// NormalizeRole 把未知或空角色视为普通用户，避免脏数据被误判为管理员。
func NormalizeRole(role string) string {
	if role == RoleAdmin {
		return RoleAdmin
	}
	return RoleUser
}
