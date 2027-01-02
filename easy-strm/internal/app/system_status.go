package app

import (
	"context"
	"strings"
	"time"

	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/pkg/strmsign"
	"easy-strm/internal/store"
)

// systemAccountStatus 侧栏展示的 115 账号状态（不含 Cookie）。
type systemAccountStatus struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	AccountType string `json:"account_type"`
	Status      string `json:"status"`
	HasCookie   bool   `json:"has_cookie"`
	OK          bool   `json:"ok"`
}

// systemStatusResponse 侧栏状态卡数据：ok（全部正常）/ degraded（账号异常）/ error（PG 或 Redis 不可用）。
type systemStatusResponse struct {
	Status   string                      `json:"status"`
	Checks   map[string]dependencyStatus `json:"checks"`
	Accounts []systemAccountStatus       `json:"accounts"`
	StrmSign map[string]bool             `json:"strm_sign"`
	Checked  time.Time                   `json:"checked_at"`
}

// collectSystemStatus 探测 PG、Redis 并读取 115 账号状态；只在管理界面轮询，不在播放路径上。
func collectSystemStatus(ctx context.Context) interface{} {
	response := systemStatusResponse{Status: "ok", Checks: map[string]dependencyStatus{}, Checked: time.Now()}
	for name, check := range defaultHealthChecks() {
		started := time.Now()
		result := dependencyStatus{Status: "ok"}
		if err := check(ctx); err != nil {
			result.Status, result.Error = "error", pkglogger.SanitizeText(err.Error())
			response.Status = "error"
		}
		result.LatencyMS = time.Since(started).Milliseconds()
		response.Checks[name] = result
	}
	if response.Checks["postgres"].Status == "ok" {
		accounts, err := store.GetAllCloud115("", "")
		if err != nil {
			response.Checks["cloud115"] = dependencyStatus{Status: "error", Error: pkglogger.SanitizeText(err.Error())}
			response.Status = "error"
		}
		for _, account := range accounts {
			item := systemAccountStatus{ID: account.ID, Name: account.Name, AccountType: account.AccountType, Status: account.Status, HasCookie: strings.TrimSpace(account.Cookie) != ""}
			item.OK = item.HasCookie && (item.Status == "" || item.Status == "active")
			if !item.OK && response.Status == "ok" {
				response.Status = "degraded"
			}
			response.Accounts = append(response.Accounts, item)
		}
	}
	response.StrmSign = map[string]bool{"enabled": strmsign.Enabled(), "enforce": strmsign.Enforced()}
	return response
}
