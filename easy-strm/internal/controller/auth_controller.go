package controller

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"easy-strm/internal/pkg/password"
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
	// updatePassword: 保存新的口令存储值（bcrypt）；登录时旧 MD5 升级、修改密码共用。
	updatePassword func(userID int, hashed string) error
	// issueToken: 修改密码后为当前用户签发并登记新 token。
	issueToken func(userID int) (string, error)
	// sessionEpoch / setSessionEpoch: 修改密码的时间点，早于它签发的 token 一律失效。
	sessionEpoch    func(userID int) int64
	setSessionEpoch func(userID int, at int64) error
}

// SetPasswordSession 注入修改密码所需的新 token 签发与“旧 token 失效时间点”读写。
func (c *AuthController) SetPasswordSession(issue func(userID int) (string, error), epoch func(userID int) int64, setEpoch func(userID int, at int64) error) {
	c.issueToken, c.sessionEpoch, c.setSessionEpoch = issue, epoch, setEpoch
}

// SetUpdatePassword 注入口令存储值的写入（store.UpdateUserPassword）。
func (c *AuthController) SetUpdatePassword(fn func(userID int, hashed string) error) {
	c.updatePassword = fn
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

	c.upgradeLegacyPassword(ctx, user, loginData.Password)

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
		// 仍是初始口令时前端强制弹出修改密码。
		"must_change_password": password.IsDefault(loginData.Password),
	})
}

// upgradeLegacyPassword 旧版 MD5 存储在收到明文登录成功后升级为 bcrypt；失败只记日志，不影响本次登录。
func (c *AuthController) upgradeLegacyPassword(ctx *gin.Context, user *UserInfo, input string) {
	if c.updatePassword == nil || password.IsBcrypt(user.Password) {
		return
	}
	if _, upgrade := password.Check(user.Password, input); !upgrade {
		return
	}
	hashed, err := password.Hash(input)
	if err == nil {
		err = c.updatePassword(user.ID, hashed)
	}
	if err != nil {
		logger.WithContext(ctx.Request.Context(), "auth").Log(logger.WARN, "旧口令升级为 bcrypt 失败", logger.Fields{"user_id": user.ID}, err)
		return
	}
	logger.WithContext(ctx.Request.Context(), "auth").Log(logger.INFO, "旧口令已升级为 bcrypt", logger.Fields{"user_id": user.ID}, nil)
}

// ChangePassword 修改当前登录用户的密码：校验旧密码，存 bcrypt，并签发新 token（旧 token 随即失效）。
// Route: PUT /user/password
func (c *AuthController) ChangePassword(ctx *gin.Context) {
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil || req.OldPassword == "" || req.NewPassword == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "请填写旧密码和新密码"})
		return
	}
	if authType, _ := ctx.Get("authType"); authType == "api_key" {
		ctx.JSON(http.StatusForbidden, gin.H{"error": "请登录后修改密码"})
		return
	}
	if c.getUserByID == nil || c.verifyPassword == nil || c.updatePassword == nil || c.issueToken == nil || c.setSessionEpoch == nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		return
	}
	userID, _ := ctx.Get("userID")
	id, _ := userID.(int)
	user, err := c.getUserByID(id)
	if err != nil || user == nil {
		ctx.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	log := logger.WithContext(ctx.Request.Context(), "auth")
	if err = c.verifyPassword(user.Password, req.OldPassword); err != nil {
		log.Log(logger.WARN, "修改密码：旧密码错误", logger.Fields{"user_id": id}, nil)
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "旧密码错误"})
		return
	}
	if err = password.Validate(req.NewPassword); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.NewPassword == req.OldPassword {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "新密码不能与旧密码相同"})
		return
	}
	hashed, err := password.Hash(req.NewPassword)
	if err == nil {
		err = c.updatePassword(id, hashed)
	}
	if err != nil {
		log.Log(logger.ERROR, "修改密码失败", logger.Fields{"user_id": id}, err)
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "修改密码失败"})
		return
	}
	// 先记录失效时间点（秒），再签发新 token：新 token 的 iat 不早于它，旧 token 全部失效。
	if err = c.setSessionEpoch(id, time.Now().Unix()); err != nil {
		log.Log(logger.WARN, "记录旧 token 失效时间失败", logger.Fields{"user_id": id}, err)
	}
	token, err := c.issueToken(id)
	if err != nil {
		log.Log(logger.ERROR, "修改密码后签发新 token 失败", logger.Fields{"user_id": id}, err)
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "密码已修改，请重新登录"})
		return
	}
	log.Log(logger.INFO, "密码已修改", logger.Fields{"user_id": id}, nil)
	ctx.JSON(http.StatusOK, gin.H{"message": "密码已修改", "token": token})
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
		if c.sessionEpoch != nil && claims.IssuedAt != nil {
			if epoch := c.sessionEpoch(int(claims.UserID)); epoch > 0 && claims.IssuedAt.Unix() < epoch {
				return 0, "Invalid token"
			}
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
