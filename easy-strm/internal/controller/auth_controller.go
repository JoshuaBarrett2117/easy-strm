package controller

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"

	"github.com/gin-gonic/gin"
)

// UserInfo 用户信息（用于回调注入时传递用户数据）
type UserInfo struct {
	ID         int
	Name       string
	Password   string
	Role       string
	CreateTime time.Time
	UpdateTime time.Time
}

type AuthController struct {
	authService      *service.AuthService
	globalAPIService *service.GlobalAPIService

	// --- 回调依赖：main 包全局函数通过依赖注入解耦 ---
	// NOTE: 以下函数属于 main 包，无法在 controller 层直接引用，
	// 因此通过回调模式注入，与 CronController/LogController 保持一致

	// getUserByName: 根据用户名获取用户（main.GetUserByName）
	getUserByName func(name string) (*UserInfo, error)
	// getUserByID: 根据ID获取用户（main.GetUserByID）
	getUserByID func(id int) (*UserInfo, error)
	// getAPIKeyUser: 全局 API Key 代表的用户（第一个管理员）
	getAPIKeyUser func() (*UserInfo, error)
	// verifyPassword: 验证密码（main.VerifyPassword）
	verifyPassword func(hashedPassword, password string) error
	// generateToken: 生成JWT token（main.GenerateToken）
	generateToken func(userID int, secret string) (string, error)
	// setToken: 将token存储到Redis（main.SetToken）
	setToken func(userID int, token string) error
	// getToken: 从Redis获取token（main.GetToken）
	getToken func(userID int) (string, error)
	// jwtSecret: JWT密钥（来自 config.JWTSecret）
	jwtSecret string
	// verifyTokenAndReturnUserID: 验证token并返回userID（main.VerifyToken 的包装）
	verifyTokenAndReturnUserID func(tokenString string, secret string) (int, error)
}

// SetGlobalAPIService 注入全局 API Key 校验服务。
func (c *AuthController) SetGlobalAPIService(s *service.GlobalAPIService) { c.globalAPIService = s }

func NewAuthController(authService *service.AuthService) *AuthController {
	return &AuthController{
		authService: authService,
	}
}

// --- 回调注入方法 ---

func (c *AuthController) SetGetUserByName(fn func(name string) (*UserInfo, error)) {
	c.getUserByName = fn
}

func (c *AuthController) SetGetUserByID(fn func(id int) (*UserInfo, error)) {
	c.getUserByID = fn
}

// SetGetAPIKeyUser 注入全局 API Key 所代表的用户（按角色取第一个管理员）。
func (c *AuthController) SetGetAPIKeyUser(fn func() (*UserInfo, error)) {
	c.getAPIKeyUser = fn
}

func (c *AuthController) SetVerifyPassword(fn func(hashedPassword, password string) error) {
	c.verifyPassword = fn
}

func (c *AuthController) SetGenerateToken(fn func(userID int, secret string) (string, error)) {
	c.generateToken = fn
}

func (c *AuthController) SetSetToken(fn func(userID int, token string) error) {
	c.setToken = fn
}

func (c *AuthController) SetGetToken(fn func(userID int) (string, error)) {
	c.getToken = fn
}

func (c *AuthController) SetJWTSecret(secret string) {
	c.jwtSecret = secret
}

// --- 路由处理器方法 ---

// Login 登录处理器
// Route: POST /login, POST /auth/login
// 保持与原 auth.go 内联处理器一致的响应格式
func (c *AuthController) Login(ctx *gin.Context) {
	var loginData struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}

	if err := ctx.ShouldBindJSON(&loginData); err != nil {
		logger.WithContext(ctx.Request.Context(), "auth").Log(logger.WARN, "登录请求格式无效，原始内容已省略", nil, nil)
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if c.getUserByName == nil || c.verifyPassword == nil || c.generateToken == nil || c.setToken == nil {
		logger.Error("AuthController[Login] 回调依赖未注入")
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}

	// 验证用户名
	user, err := c.getUserByName(loginData.Name)
	if err != nil {
		logger.WithContext(ctx.Request.Context(), "auth").Log(logger.WARN, "登录账号未找到", nil, nil)
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid username or password"})
		return
	}
	logger.WithContext(ctx.Request.Context(), "auth").Log(logger.DEBUG, "登录账号已找到", nil, nil)

	// 验证密码
	err = c.verifyPassword(user.Password, loginData.Password)
	if err != nil {
		logger.WithContext(ctx.Request.Context(), "auth").Log(logger.WARN, "登录密码错误", nil, nil)
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid username or password"})
		return
	}

	// 生成JWT token
	token, err := c.generateToken(user.ID, c.jwtSecret)
	if err != nil {
		logger.Errorf("AuthController[Login] 生成token失败 user %d: %v", user.ID, err)
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate token"})
		return
	}

	// 将token存储到Redis
	err = c.setToken(user.ID, token)
	if err != nil {
		logger.Errorf("AuthController[Login] 存储token失败 user %d: %v", user.ID, err)
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to store token"})
		return
	}

	logger.WithContext(ctx.Request.Context(), "auth").Log(logger.INFO, "登录成功", logger.Fields{"user_id": user.ID}, nil)
	ctx.JSON(http.StatusOK, gin.H{
		"message": "Login successful",
		"token":   token,
		"user_id": user.ID,
		"name":    user.Name,
		"role":    domain.NormalizeRole(user.Role),
	})
}

// GetUserInfo 获取用户信息
// Route: GET /user/info
func (c *AuthController) GetUserInfo(ctx *gin.Context) {
	userID, exists := ctx.Get("userID")
	if !exists {
		logger.Error("AuthController[GetUserInfo] 无法从上下文获取userID")
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get user info"})
		return
	}

	if c.getUserByID == nil {
		logger.Error("AuthController[GetUserInfo] 回调依赖未注入")
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}

	// 根据用户ID获取用户信息
	user, err := c.getUserByID(userID.(int))
	if err != nil {
		logger.Errorf("AuthController[GetUserInfo] 获取用户失败 ID %d: %v", userID, err)
		ctx.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	logger.Debugf("AuthController[GetUserInfo] 获取用户信息成功 ID %d", userID)
	ctx.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"id":          user.ID,
			"name":        user.Name,
			"role":        domain.NormalizeRole(user.Role),
			"create_time": user.CreateTime.Format("2006-01-02 15:04:05"),
			"update_time": user.UpdateTime.Format("2006-01-02 15:04:05"),
		},
	})
}

// JWTMiddleware 认证中间件：请求携带全局 API Key 时走 API Key 认证，否则走 JWT 认证。
func (c *AuthController) JWTMiddleware() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		if apiKey := c.requestAPIKey(ctx); apiKey != "" {
			c.authenticateAPIKey(ctx, apiKey)
			return
		}
		c.authenticateJWT(ctx)
	}
}

// requestAPIKey 仅在启用了全局 API 服务时读取请求中的 API Key。
func (c *AuthController) requestAPIKey(ctx *gin.Context) string {
	if c.globalAPIService == nil {
		return ""
	}
	return extractAPIKey(ctx.GetHeader("X-API-Key"), ctx.GetHeader("Authorization"))
}

func (c *AuthController) authenticateAPIKey(ctx *gin.Context, apiKey string) {
	valid, err := c.globalAPIService.ValidateAPIKeyContext(ctx.Request.Context(), apiKey)
	if err != nil {
		abortUnauthorized(ctx, "API key validation failed")
		return
	}
	if !valid {
		abortUnauthorized(ctx, "Invalid API key")
		return
	}
	user, err := c.apiKeyUser()
	if err != nil || user == nil {
		abortUnauthorized(ctx, "API key user unavailable")
		return
	}
	ctx.Set("userID", user.ID)
	ctx.Set("authType", "api_key")
	ctx.Next()
}

var errAPIKeyUserUnavailable = errors.New("api key user lookup not configured")

// apiKeyUser 返回 API Key 代表的用户：优先使用注入的查询，否则回退到 admin 用户。
func (c *AuthController) apiKeyUser() (*UserInfo, error) {
	switch {
	case c.getAPIKeyUser != nil:
		return c.getAPIKeyUser()
	case c.getUserByName != nil:
		return c.getUserByName("admin")
	default:
		return nil, errAPIKeyUserUnavailable
	}
}

func (c *AuthController) authenticateJWT(ctx *gin.Context) {
	authHeader := ctx.GetHeader("Authorization")
	if authHeader == "" {
		abortUnauthorized(ctx, "Authorization header is required")
		return
	}
	tokenString := bearerToken(authHeader)

	userID, message := c.verifySessionToken(tokenString)
	if message != "" {
		abortUnauthorized(ctx, message)
		return
	}
	ctx.Set("userID", userID)
	ctx.Next()
}

const bearerPrefix = "Bearer "

// bearerToken 去掉 "Bearer " 前缀；没有前缀时整个头部即为 token。
func bearerToken(authHeader string) string {
	if len(authHeader) > len(bearerPrefix) && strings.HasPrefix(authHeader, bearerPrefix) {
		return authHeader[len(bearerPrefix):]
	}
	return authHeader
}

// hasSessionStore 表示是否注入了“JWT 解析 + Redis 会话校验”所需的全部回调。
func (c *AuthController) hasSessionStore() bool {
	return c.generateToken != nil && c.getToken != nil && c.verifyTokenAndReturnUserID != nil
}

// verifySessionToken 校验 token，成功返回用户 ID，失败返回对外错误信息。
// 注入了会话回调时要求 token 与 Redis 中保存的一致；否则回退到 service 层签名校验。
func (c *AuthController) verifySessionToken(tokenString string) (int, string) {
	if !c.hasSessionStore() {
		claims, err := c.authService.VerifyToken(tokenString)
		if err != nil {
			return 0, "Invalid token"
		}
		return int(claims.UserID), ""
	}

	userID, err := c.verifyTokenAndReturnUserID(tokenString, c.jwtSecret)
	if err != nil {
		return 0, "Invalid token"
	}
	storedToken, err := c.getToken(userID)
	if err != nil {
		logger.Errorf("AuthController[JWTMiddleware] 从Redis获取token失败: %v", err)
		return 0, "Failed to validate token"
	}
	if storedToken != tokenString {
		return 0, "Invalid token"
	}
	return userID, ""
}

func abortUnauthorized(ctx *gin.Context, message string) {
	ctx.JSON(http.StatusUnauthorized, gin.H{"error": message})
	ctx.Abort()
}

// SetVerifyTokenAndReturnUserID 注入验证token并返回userID的回调
func (c *AuthController) SetVerifyTokenAndReturnUserID(fn func(tokenString string, secret string) (int, error)) {
	c.verifyTokenAndReturnUserID = fn
}

// --- 通用响应辅助函数 ---

type Response struct {
	State   bool        `json:"state"`
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data"`
	Error   string      `json:"error"`
	Errno   int         `json:"errno"`
}

func SuccessResp(ctx *gin.Context, data interface{}) {
	ctx.JSON(http.StatusOK, Response{
		State:   true,
		Code:    0,
		Message: "success",
		Data:    data,
		Error:   "",
		Errno:   0,
	})
}

func ErrorResp(ctx *gin.Context, httpStatus int, errMsg string) {
	ctx.JSON(httpStatus, gin.H{"error": errMsg})
}

func InfoResp(ctx *gin.Context, httpStatus int, message string, data interface{}) {
	ctx.JSON(httpStatus, Response{
		State:   true,
		Code:    0,
		Message: message,
		Data:    data,
		Error:   "",
		Errno:   0,
	})
}
