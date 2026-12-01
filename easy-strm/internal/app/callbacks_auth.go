package app

import (
	"easy-strm/internal/controller"
	"easy-strm/internal/domain"
	"easy-strm/internal/store"

	"github.com/gin-gonic/gin"
)

// injectAuthCallbacks 注入 JWT 中间件与 /user/info 需要的用户、令牌读取回调。
func injectAuthCallbacks(authController *controller.AuthController) {
	authController.SetVerifyTokenAndReturnUserID(func(tokenString string, secret string) (int, error) {
		claims, err := VerifyToken(tokenString, secret)
		if err != nil {
			return 0, err
		}
		return claims.UserID, nil
	})
	authController.SetGetUserByName(func(name string) (*controller.UserInfo, error) {
		user, err := store.GetUserByName(name)
		if err != nil || user == nil {
			return nil, err
		}
		return &controller.UserInfo{ID: user.ID, Name: user.Name, Password: user.Password, Role: user.Role, CreateTime: user.CreateTime, UpdateTime: user.UpdateTime}, nil
	})
	authController.SetGetAPIKeyUser(func() (*controller.UserInfo, error) {
		user, err := store.GetFirstAdminUser()
		if err != nil {
			return nil, err
		}
		return &controller.UserInfo{ID: user.ID, Name: user.Name, Role: user.Role}, nil
	})
	authController.SetGetToken(func(userID int) (string, error) {
		return store.GetToken(userID)
	})
	authController.SetGetUserByID(func(id int) (*controller.UserInfo, error) {
		user, err := store.GetUserByID(id)
		if err != nil {
			return nil, err
		}
		return &controller.UserInfo{
			ID:         user.ID,
			Name:       user.Name,
			Password:   user.Password,
			Role:       user.Role,
			CreateTime: user.CreateTime,
			UpdateTime: user.UpdateTime,
		}, nil
	})
}

// currentUserIsAdmin 返回当前登录用户名及是否为管理员（系统日志页使用）。
func currentUserIsAdmin(ctx *gin.Context) (string, bool) {
	userID, exists := ctx.Get("userID")
	if !exists {
		return "", false
	}
	id, ok := userID.(int)
	if !ok {
		return "", false
	}
	user, err := store.GetUserByID(id)
	if err != nil {
		return "", false
	}
	return user.Name, user.Role == domain.RoleAdmin
}
