package app

import (
	"easy-strm/internal/cloud115"
	"easy-strm/internal/controller"
	"easy-strm/internal/dao"
	"easy-strm/internal/store"
	"fmt"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/gin-gonic/gin"
)

// injectCloud115Callbacks 注入 115 账号管理、扫码登录、文件列表与直链等控制器回调。
func injectCloud115Callbacks(cloud115Controller *controller.Cloud115Controller, client *cloud115.Client, cloud115DAO *dao.Cloud115DAO) {
	cloud115Controller.SetGetAllCloud115(func(sortField, sortOrder string) ([]*controller.Cloud115AccountBrief, error) {
		list, err := store.GetAllCloud115(sortField, sortOrder)
		if err != nil {
			return nil, err
		}
		result := make([]*controller.Cloud115AccountBrief, len(list))
		for i, acc := range list {
			result[i] = convertCloud115ToBrief(acc)
		}
		return result, nil
	})
	cloud115Controller.SetGetCloud115ByID(func(id int) (*controller.Cloud115AccountBrief, error) {
		cloud115, err := store.GetCloud115ByID(id)
		if err != nil {
			return nil, err
		}
		return convertCloud115ToBrief(cloud115), nil
	})
	cloud115Controller.SetCreateCloud115(func(name, cookie, cookieSource, refreshToken, accessToken string, expiresIn, transferAccountID int, transferDirectory string, accountType string, priority int, transferMethod string, alistUrl string, alistToken string) (*controller.Cloud115AccountBrief, error) {
		acc, err := store.CreateCloud115(name, cookie, cookieSource, refreshToken, accessToken, expiresIn, transferAccountID, transferDirectory, accountType, priority, transferMethod, alistUrl, alistToken)
		if err != nil {
			return nil, err
		}
		return convertCloud115ToBrief(acc), nil
	})
	cloud115Controller.SetUpdateCloud115(func(id int, name, cookie, cookieSource, refreshToken, accessToken string, expiresIn, transferAccountID int, transferDirectory string, accountType string, priority int, status string, transferMethod string, alistUrl string, alistToken string) (*controller.Cloud115AccountBrief, error) {
		acc, err := store.UpdateCloud115(id, name, cookie, cookieSource, refreshToken, accessToken, expiresIn, transferAccountID, transferDirectory, accountType, priority, status, transferMethod, alistUrl, alistToken)
		if err != nil {
			return nil, err
		}
		return convertCloud115ToBrief(acc), nil
	})
	cloud115Controller.SetDeleteCloud115(func(id int) error {
		return store.DeleteCloud115(id)
	})
	cloud115Controller.SetGetQRCode(func() (interface{}, error) {
		qrCodeResp, err := client.GetQRCode()
		if err != nil {
			return nil, err
		}
		// 返回与原 auth.go 内联处理器一致的格式
		return gin.H{
			"state":   true,
			"code":    0,
			"message": "success",
			"data": gin.H{
				"uid":    qrCodeResp.UID,
				"time":   qrCodeResp.Time,
				"qrcode": qrCodeResp.QrcodeContent,
				"sign":   qrCodeResp.Sign,
			},
			"error": "",
			"errno": 0,
		}, nil
	})
	cloud115Controller.SetCheckLoginStatus(func(session interface{}) (interface{}, error) {
		s := session.(map[string]string)
		timeVal := int64(0)
		fmt.Sscanf(s["time"], "%d", &timeVal)
		qrSession := &driver.QRCodeSession{
			UID:           s["uid"],
			Time:          timeVal,
			Sign:          s["sign"],
			QrcodeContent: "",
		}
		statusResp, err := client.CheckLoginStatus(qrSession)
		if err != nil {
			return nil, err
		}
		return gin.H{
			"state":   true,
			"code":    0,
			"message": "success",
			"data": gin.H{
				"status":  statusResp.Status,
				"msg":     statusResp.Msg,
				"version": statusResp.Version,
			},
		}, nil
	})
	cloud115Controller.SetQRCodeLogin(func(session interface{}, name string, cloudID int) (interface{}, error) {
		s := session.(map[string]interface{})
		qrSession := &driver.QRCodeSession{
			UID:           s["uid"].(string),
			Time:          s["time"].(int64),
			Sign:          s["sign"].(string),
			QrcodeContent: "",
		}
		cred, err := client.QRCodeLogin(qrSession)
		if err != nil {
			return nil, err
		}
		cookie := cred.Cookie()
		_, err = saveCloud115CookieLogin(name, cloudID, cookie, cloud115CookieSourceLabel("web"))
		if err != nil {
			return nil, err
		}
		return gin.H{
			"message": "115 account created successfully",
			"cookie":  cookie,
		}, nil
	})
	cloud115Controller.SetQRCodeLoginWithApp(func(session interface{}, app, name string, cloudID int) (interface{}, error) {
		s := session.(map[string]interface{})
		qrSession := &driver.QRCodeSession{
			UID:           s["uid"].(string),
			Time:          s["time"].(int64),
			Sign:          s["sign"].(string),
			QrcodeContent: "",
		}
		cred, err := client.QRCodeLoginWithApp(qrSession, driver.LoginApp(app))
		if err != nil {
			return nil, err
		}
		cookie := cred.Cookie()
		_, err = saveCloud115CookieLogin(name, cloudID, cookie, cloud115CookieSourceLabel(app))
		if err != nil {
			return nil, err
		}
		return gin.H{
			"message": "115 account created successfully",
			"cookie":  cookie,
		}, nil
	})
	cloud115Controller.SetGetOpenAPIQRCode(func() (interface{}, error) {
		session, err := client.GetOpenAPIQRCode()
		if err != nil {
			return nil, err
		}
		return gin.H{
			"state":   true,
			"code":    0,
			"message": "success",
			"data": gin.H{
				"qrcode_url": session.QRCodeUrl,
				"state":      session.State,
			},
		}, nil
	})
	cloud115Controller.SetCheckOpenAPILoginStatus(func(state string) (interface{}, error) {
		status, err := client.CheckOpenAPILoginStatus(state)
		if err != nil {
			return nil, err
		}
		return gin.H{
			"state":   true,
			"code":    0,
			"message": "success",
			"data":    gin.H{"status": status},
		}, nil
	})
	cloud115Controller.SetConfirmOpenAPILogin(func(state string) (interface{}, error) {
		token, err := client.ConfirmOpenAPILogin(state)
		if err != nil {
			return nil, err
		}
		name := "115账号"
		_, err = store.CreateCloud115(name, "", "", token.RefreshToken, token.AccessToken, token.ExpiresIn, 0, "", "resource", 5, "115driver", "", "")
		if err != nil {
			return nil, err
		}
		return gin.H{
			"message":       "115 account created successfully",
			"access_token":  token.AccessToken,
			"refresh_token": token.RefreshToken,
		}, nil
	})
	cloud115Controller.SetGetFileList(func(cid, showDir, offset, limit int, cloud115ID int, cookie string) (interface{}, error) {
		return client.GetFileList(cid, showDir, offset, limit, cloud115ID, cookie)
	})
	cloud115Controller.SetGetFileDirectLink(func(uid int, pickCode string, cloud115ID int, cookie string, userAgent string) (interface{}, error) {
		directLink, err := client.GetFileDirectLink(uid, pickCode, cloud115ID, cookie, userAgent)
		if err != nil {
			return nil, err
		}
		headers := make(map[string]string)
		for key, values := range directLink.Header {
			if len(values) > 0 {
				headers[key] = values[0]
			}
		}
		return gin.H{
			"state":   true,
			"code":    0,
			"message": "success",
			"data": gin.H{
				"url":      directLink.Url.Url,
				"size":     directLink.FileSize,
				"name":     directLink.FileName,
				"pickcode": directLink.PickCode,
				"headers":  headers,
			},
		}, nil
	})
	cloud115Controller.SetExportDirectoryTree(func(fileIds, target, cookie string) (interface{}, error) {
		return client.ExportDirectoryTree115(fileIds, target, cookie)
	})
	cloud115Controller.SetGetExportDirectoryTreeStatus(func(exportId, cookie string) (interface{}, error) {
		return client.GetExportDirectoryTreeStatus(exportId, cookie)
	})
	cloud115Controller.SetTestAccountCookie(func(cloud115ID int, cookie string) (interface{}, error) {
		// 获取账号信息
		account, err := cloud115DAO.GetByID(cloud115ID)
		if err != nil {
			return nil, fmt.Errorf("获取账号信息失败: %v", err)
		}
		fileList, err := client.GetFileList(0, 1, 0, 20, cloud115ID, cookie)
		if err != nil {
			return nil, err
		}
		return gin.H{
			"state": true,
			"data": gin.H{
				"id":         cloud115ID,
				"name":       account.Name,
				"file_count": fileList.Count,
			},
			"message": "账号测试成功",
		}, nil
	})
}
