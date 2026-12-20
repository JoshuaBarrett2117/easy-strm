package controller

import (
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
)

// shareTreeError 把目录树业务错误映射为 HTTP 状态；数据库细节只写日志。
func shareTreeError(x *gin.Context, action string, err error) {
	switch {
	case errors.Is(err, service.ErrShareTreeInvalid):
		ErrorResp(x, 400, err.Error())
	case errors.Is(err, service.ErrShareTreeNotFound):
		ErrorResp(x, 404, err.Error())
	default:
		logger.Errorf("ShareRecordController[%s] %v", action, err)
		ErrorResp(x, 500, "读取分享目录失败")
	}
}

// ShareTree 按目录懒加载分享内容：GET /media/share-records/:id/tree?path=&offset=&limit=
func (c *ShareRecordController) ShareTree(x *gin.Context) {
	id, e1 := strconv.Atoi(x.Param("id"))
	offset, e2 := strconv.Atoi(x.DefaultQuery("offset", "0"))
	limit, e3 := strconv.Atoi(x.DefaultQuery("limit", strconv.Itoa(domain.ShareTreeDefaultFileLimit)))
	if e1 != nil || e2 != nil || e3 != nil || id < 1 {
		ErrorResp(x, 400, "目录参数无效")
		return
	}
	result, err := c.s.ListShareTree(x.Request.Context(), domain.ShareTreeQuery{ShareID: id, Path: x.Query("path"), Offset: offset, Limit: limit})
	if err != nil {
		shareTreeError(x, "ShareTree", err)
		return
	}
	SuccessResp(x, result)
}

// RevealShareTree 返回定位文件（file_id）或目录（path）需要展开的目录链：GET /media/share-records/:id/tree/reveal
func (c *ShareRecordController) RevealShareTree(x *gin.Context) {
	id, e1 := strconv.Atoi(x.Param("id"))
	fileID, e2 := strconv.Atoi(x.DefaultQuery("file_id", "0"))
	if e1 != nil || e2 != nil || id < 1 || fileID < 0 {
		ErrorResp(x, 400, "定位参数无效")
		return
	}
	result, err := c.s.RevealShareTree(x.Request.Context(), id, fileID, x.Query("path"))
	if err != nil {
		shareTreeError(x, "RevealShareTree", err)
		return
	}
	SuccessResp(x, result)
}
