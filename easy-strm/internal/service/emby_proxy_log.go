package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

type embyProxyFailure struct {
	stage          string
	reason         string
	message        string
	detail         string
	mediaSourceID  string
	status         int
	upstreamStatus int
	blocked        bool
	cause          error
}

func newEmbyProxyFailure(stage, reason, message string, upstreamStatus int, err error) *embyProxyFailure {
	return &embyProxyFailure{stage: stage, reason: reason, message: message, detail: embyProxyErrorDetail(err), status: http.StatusBadGateway, upstreamStatus: upstreamStatus, blocked: true, cause: err}
}

type embyProxyRequestLogKey struct{}

type embyProxyRequestLog struct {
	started  time.Time
	incoming *http.Request
	playback embyProxyPlaybackRequest
}

func beginEmbyProxyRequest(r *http.Request, w http.ResponseWriter, playback embyProxyPlaybackRequest) (*http.Request, error) {
	ctx, err := logger.HTTPContext(r)
	if err != nil {
		logger.WithContext(r.Context(), "emby_proxy").Log(logger.ERROR, "请求标识随机源不可用", nil, err)
		return nil, err
	}
	w.Header().Set("X-Request-ID", logger.RequestID(ctx))
	ctx = context.WithValue(ctx, embyProxyRequestLogKey{}, embyProxyRequestLog{started: time.Now(), incoming: r, playback: playback})
	return r.WithContext(ctx), nil
}

func writeEmbyProxyFailure(server *domain.EmbyServer, w http.ResponseWriter, r *http.Request, failure *embyProxyFailure) {
	logEmbyProxyFailure(server, r, failure)
	applyProxyCORS(w.Header(), r)
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(failure.status)
		return
	}
	http.Error(w, failure.message, failure.status)
}

func logEmbyProxyFailure(server *domain.EmbyServer, r *http.Request, failure *embyProxyFailure) {
	info, _ := r.Context().Value(embyProxyRequestLogKey{}).(embyProxyRequestLog)
	incoming := r
	elapsed := int64(0)
	if info.incoming != nil {
		incoming = info.incoming
		elapsed = time.Since(info.started).Milliseconds()
	}
	sourceID := failure.mediaSourceID
	if sourceID == "" {
		sourceID = embyQuery(incoming.URL.Query(), "MediaSourceId")
	}
	level := embyProxyFailureLevel(failure)
	if embyProxyClientGone(r, failure.cause) {
		// 客户端主动断开（切集、拖动、关闭播放器）不是故障，记 DEBUG。
		level = logger.DEBUG
	}
	logger.WithContext(r.Context(), "emby_proxy").Log(level, failure.message, logger.Fields{
		"event": "failed", "server_id": server.ID, "proxy_port": server.ProxyPort, "item_id": info.playback.itemID, "media_source_id": sourceID,
		"method": incoming.Method, "stage": failure.stage, "reason": failure.reason, "status": failure.status,
		"upstream_status": failure.upstreamStatus, "duration_ms": elapsed, "fallback_blocked": failure.blocked, "detail": failure.detail,
	}, nil)
}

// embyProxyFailureLevel 普通反代透传时上游 Emby 自身返回的错误（未拦截播放、原样回给客户端）
// 以及解析并发限流属于外部可恢复情况，记 WARN；播放链路被拦截等影响播放的失败仍记 ERROR。
func embyProxyFailureLevel(failure *embyProxyFailure) logger.Level {
	if failure.reason == "resolution_busy" {
		return logger.WARN
	}
	if failure.stage == "proxy" && failure.reason == "upstream_http_error" && !failure.blocked {
		return logger.WARN
	}
	return logger.ERROR
}

// embyProxyClientGone 客户端已断开：请求上下文已结束，且错误是取消或写客户端时的断管/连接重置。
func embyProxyClientGone(r *http.Request, err error) bool {
	if err == nil || r == nil || r.Context().Err() == nil {
		return false
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
}

func embyProxyErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	return logger.SanitizeText(embyProxyErrorCategory(err) + ": " + err.Error())
}

func embyProxyErrorCategory(err error) string {
	var urlError *url.Error
	if errors.As(err, &urlError) {
		err = urlError.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "上游请求超时"
	}
	if errors.Is(err, context.Canceled) {
		return "请求已取消"
	}
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return "上游连接超时"
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "上游响应提前结束"
	}
	var syntaxError *json.SyntaxError
	if errors.As(err, &syntaxError) {
		return fmt.Sprintf("JSON 语法错误，字节位置=%d", syntaxError.Offset)
	}
	var typeError *json.UnmarshalTypeError
	if errors.As(err, &typeError) {
		return "JSON 字段类型错误"
	}
	var operationError *net.OpError
	if errors.As(err, &operationError) {
		return fmt.Sprintf("网络操作失败（%s/%s）", operationError.Op, operationError.Net)
	}
	return fmt.Sprintf("错误类型 %T", err)
}
