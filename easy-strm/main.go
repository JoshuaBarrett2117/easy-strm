package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"easy-strm/internal/dao"
	pkglogger "easy-strm/internal/pkg/logger"

	"github.com/gin-gonic/gin"
)

// CORSMiddleware 处理跨域请求的中间件
func CORSMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, accept, origin, Cache-Control, X-Requested-With, X-Request-Id, X-Trace-Id, traceparent")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS, GET, PUT, DELETE")
		c.Writer.Header().Set("Access-Control-Max-Age", "86400")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}

		c.Next()
	}
}

// JSON gin.Context的JSON响应辅助函数，禁用Unicode转义
func JSON(c *gin.Context, code int, obj interface{}) {
	c.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	c.Writer.WriteHeader(code)
	encoder := json.NewEncoder(c.Writer)
	encoder.SetEscapeHTML(false)
	encoder.Encode(obj)
}

func main() {
	// 初始化Windows控制台UTF-8编码
	initWindowsConsole()

	// 加载配置
	config := LoadConfig()

	InitLogger(config)
	gin.SetMode(gin.ReleaseMode)
	gin.DefaultWriter = pkglogger.Writer("gin")
	gin.DefaultErrorWriter = pkglogger.Writer("gin")
	r := gin.New()
	r.Use(requestLoggingMiddleware(), safeRecoveryMiddleware())

	// 添加CORS中间件
	r.Use(CORSMiddleware())

	// 初始化日志系统
	pkglogger.WithContext(nil, "startup").Log(pkglogger.INFO, "配置加载完成", pkglogger.Fields{"event": "startup"}, nil)

	// 创建115 open客户端
	client := NewClient(config)
	Info("Created 115 open client")

	// 初始化数据库连接
	err := InitDB(config)
	if err != nil {
		Error("Failed to initialize database: error_type=%T", err)
		return
	}
	Info("Database connected successfully")

	// 初始化Redis连接
	err = InitRedis(config)
	if err != nil {
		Error("Failed to initialize Redis: %v", err)
		return
	}
	Info("Redis connected successfully")

	// 迁移旧的Redis key到新格式
	MigrateRedisKeys()

	// 确保除了admin用户存在
	if err := SeedAdmin(); err != nil {
		Error("Failed to seed admin user: %v", err)
	}

	// 初始化 DAO 层（在所有路由设置之前）
	dao.Init(getDBInstance(), getRedisClientInstance())
	dao.InitDAO(getDBInstance())
	// 任务体系：终态任务归档到 t_task_history；全进程共用一个 TaskService。
	dao.InitTaskHistory(getDBInstance())
	tasks := initSharedTaskService()
	go tasks.ArchiveTerminalTasks(true) // 补写升级前 Redis 中已结束的任务
	maintenanceCtx, stopMaintenance := context.WithCancel(context.Background())
	defer stopMaintenance()
	tasks.StartHistoryMaintenance(maintenanceCtx, taskHistoryRetentionDays)

	// 初始化cron调度器
	if err := InitCronScheduler(); err != nil {
		Error("Failed to initialize cron scheduler: %v", err)
		return
	}

	// 健康检查：无需鉴权，供 Docker healthcheck / 反向代理探测 PostgreSQL 与 Redis
	healthz := newHealthzHandler(defaultHealthChecks())
	r.GET(healthzPath, healthz)
	r.HEAD(healthzPath, healthz)

	// 设置认证相关路由（登录等）
	SetupAuthRoutes(r, config, client)

	// 设置需要认证的路由（所有业务API）
	embyProxyService := SetupAuthProtectedRoutes(r, config, client)
	defer embyProxyService.Close()

	// 业务处理器全部注册后再装载，避免任务未注册或调度引擎未启动。
	if err := LoadCronTasksFromDB(); err != nil {
		Error("定时任务装载异常，请检查任务配置及数据库: %v", err)
	}
	defer StopScheduler()

	// 使用RouterSetup注册需要认证的路由（包含正确的transfer实现和所有业务API）
	// rs := router.NewRouterSetup(r)
	// rs.InitDAO(GetDB(), GetRedisClient())
	// authService, _, _, _ := rs.InitServices(config.JWTSecret)
	// rs.SetupRoutes(authService)

	// 启动服务器
	logServerLifecycle("startup", nil)
	server := &http.Server{Addr: ":8082", Handler: r, ReadHeaderTimeout: 15 * time.Second, ErrorLog: log.New(pkglogger.Writer("http_server"), "", 0)}
	shutdownSignal, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignal()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-shutdownSignal.Done()
		embyProxyService.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			logServerLifecycle("shutdown_error", err)
		}
		logServerLifecycle("shutdown", nil)
	}()
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logServerLifecycle("startup_error", err)
	}
	if shutdownSignal.Err() != nil {
		<-shutdownDone
	}
}

// 需要在 db.go 或 redis.go 中实现这些函数
// 由于 router 包需要 interface{} 类型，需要提供适配
