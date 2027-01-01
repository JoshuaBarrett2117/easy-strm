package controller

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/gin-gonic/gin"
)

var errDirectLinkSHA1Account = errors.New("cloud115_id 必须为正整数")

// SetDirectLinkSHA1 注入本地唯一反查和取得源账号后的文件核验回调。
func (c *DirectLinkController) SetDirectLinkSHA1(
	lookup func(context.Context, string, int) (domain.DirectLinkSHA1Source, error),
	verify func(context.Context, domain.DirectLinkSHA1Source, string, string) (*driver.File, error),
) {
	c.lookupSHA1 = lookup
	c.verifySHA1File = verify
}

// 解析失败、空值和重复参数均不能扩大为跨账号查询。账号列是 PostgreSQL integer。
func directLinkSHA1Account(rawQuery string) (int, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return 0, errDirectLinkSHA1Account
	}
	values := query["cloud115_id"]
	if len(values) == 0 {
		return 0, nil
	}
	id, err := strconv.ParseUint(values[0], 10, 31)
	if err != nil || id == 0 || len(values) != 1 {
		return 0, errDirectLinkSHA1Account
	}
	return int(id), nil
}

func (c *DirectLinkController) resolveDirectLinkSHA1(ctx *gin.Context, digest string) (*Cloud115AccountBrief, directLinkFile, error) {
	var file directLinkFile
	scope, err := directLinkSHA1Account(ctx.Request.URL.RawQuery)
	if err != nil {
		return nil, file, err
	}
	if c.lookupSHA1 == nil {
		return nil, file, errors.New("未配置 SHA1 反查")
	}
	reqCtx := ctx.Request.Context()
	source, err := c.lookupSHA1(reqCtx, digest, scope)
	if err != nil {
		return nil, file, err
	}
	if source.Cloud115ID <= 0 || scope != 0 && source.Cloud115ID != scope {
		return nil, file, domain.ErrDirectLinkSHA1NotFound
	}
	account, err := c.getCloud115ByID(source.Cloud115ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, file, err
	}
	if account == nil || account.ID != source.Cloud115ID || err != nil {
		return nil, file, domain.ErrDirectLinkSHA1NotFound
	}
	file.path, file.pickcode = source.FilePath, source.PickCode
	if source.FileID != "" {
		if c.verifySHA1File == nil {
			return nil, file, errors.New("未配置 115 文件核验")
		}
		file.verified, err = c.verifySHA1File(reqCtx, source, digest, account.Cookie)
		if err != nil {
			return nil, file, err
		}
		file.pickcode = file.verified.PickCode
	}
	return account, file, nil
}

// 公开接口只记录固定的错误分类，数据库及 115 返回的原文可能包含敏感信息。
func writeDirectLinkSHA1Error(ctx *gin.Context, err error) {
	status, level, message := http.StatusInternalServerError, logger.ERROR, "SHA1 索引或账号查询失败"
	switch {
	case errors.Is(err, errDirectLinkSHA1Account):
		status, level, message = http.StatusBadRequest, logger.WARN, errDirectLinkSHA1Account.Error()
	case errors.Is(err, domain.ErrDirectLinkSHA1NotFound):
		status, level, message = http.StatusNotFound, logger.WARN, domain.ErrDirectLinkSHA1NotFound.Error()
	case errors.Is(err, domain.ErrDirectLinkSHA1Ambiguous):
		status, level, message = http.StatusNotFound, logger.WARN, domain.ErrDirectLinkSHA1Ambiguous.Error()
	case errors.Is(err, domain.ErrDirectLinkSHA1Upstream):
		status, message = http.StatusBadGateway, domain.ErrDirectLinkSHA1Upstream.Error()
	}
	logger.WithContext(ctx.Request.Context(), "directlink").Log(level, message, logger.Fields{"event": "sha1_lookup"}, nil)
	ctx.JSON(status, gin.H{"error": message})
}
