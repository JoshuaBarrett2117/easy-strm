package app

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	pkglogger "easy-strm/internal/pkg/logger"

	"github.com/gin-gonic/gin"
)

// ListenAddr 是后端 HTTP 监听地址（Nginx 反代到这里）。
const ListenAddr = ":8082"

// NewRouter 创建 gin 引擎：请求日志、panic 恢复、CORS，以及无需鉴权的 /healthz（供 Docker healthcheck 探测 PostgreSQL 与 Redis）。
func NewRouter() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	gin.DefaultWriter = pkglogger.Writer("gin")
	gin.DefaultErrorWriter = pkglogger.Writer("gin")
	r := gin.New()
	r.Use(requestLoggingMiddleware(), safeRecoveryMiddleware())
	r.Use(CORSMiddleware())
	healthz := newHealthzHandler(defaultHealthChecks())
	r.GET(healthzPath, healthz)
	r.HEAD(healthzPath, healthz)
	return r
}

// Serve 监听 ListenAddr 直到收到 SIGINT/SIGTERM；退出前先执行 beforeShutdown（关闭 Emby 反代等），再在 10 秒内优雅关闭。
func Serve(handler http.Handler, beforeShutdown func()) {
	logServerLifecycle("startup", nil)
	server := &http.Server{Addr: ListenAddr, Handler: handler, ReadHeaderTimeout: 15 * time.Second, ErrorLog: log.New(pkglogger.Writer("http_server"), "", 0)}
	shutdownSignal, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignal()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-shutdownSignal.Done()
		if beforeShutdown != nil {
			beforeShutdown()
		}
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
