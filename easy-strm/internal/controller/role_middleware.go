package controller

import (
	"net/http"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"

	"github.com/gin-gonic/gin"
)

// RoleLookup 按用户 ID 读取角色；返回值经 domain.NormalizeRole 归一。
type RoleLookup func(userID int) (string, error)

// CurrentUserRole 读取当前请求用户的角色并缓存在 gin 上下文（同一请求只查一次）。
func CurrentUserRole(ctx *gin.Context, lookup RoleLookup) (string, bool) {
	if cached, ok := ctx.Get("userRole"); ok {
		if role, valid := cached.(string); valid {
			return role, true
		}
	}
	raw, ok := ctx.Get("userID")
	id, valid := raw.(int)
	if !ok || !valid || lookup == nil {
		return "", false
	}
	role, err := lookup(id)
	if err != nil {
		logger.WithContext(ctx.Request.Context(), "auth").Log(logger.WARN, "读取用户角色失败", logger.Fields{"user_id": id}, err)
		return "", false
	}
	role = domain.NormalizeRole(role)
	ctx.Set("userRole", role)
	return role, true
}

// RequireRole 统一的管理接口鉴权：必须在 JWT 中间件之后使用；角色不符返回 403。
func RequireRole(lookup RoleLookup, role, message string) gin.HandlerFunc {
	if message == "" {
		message = "仅管理员可以执行该操作"
	}
	return func(ctx *gin.Context) {
		current, ok := CurrentUserRole(ctx, lookup)
		if !ok || current != role {
			logger.WithContext(ctx.Request.Context(), "auth").Log(logger.WARN, "管理接口权限不足", logger.Fields{"path": ctx.FullPath(), "role": current}, nil)
			ErrorResp(ctx, http.StatusForbidden, message)
			ctx.Abort()
			return
		}
		ctx.Next()
	}
}
