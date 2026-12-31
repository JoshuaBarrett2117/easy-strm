package cloud115

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	pkglogger "easy-strm/internal/pkg/logger"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	cipher "github.com/SheltonZhu/115driver/pkg/crypto/ec115"
	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/deadblue/elevengo"
)

const (
	appVerWeb     = "27.0.5.7"
	appVerAndroid = "30.1.0"
	md5Salt       = "Qclm8MGWUv59TnrR0XPg"
)

// generateToken 计算上传 token

func generateToken(fileID, fileSize, userID, timeStamp, signKey, signVal, appVer string) string {
	userIDMd5 := md5.Sum([]byte(userID))
	tokenMd5 := md5.Sum([]byte(md5Salt + fileID + fileSize + signKey + signVal + userID + timeStamp + hex.EncodeToString(userIDMd5[:]) + appVer))
	return hex.EncodeToString(tokenMd5[:])
}

// driverCache 用于缓存每个115账号的driver实例，避免并发问题

func (c *Client) RapidTransferFile(sourcePickCode string, sourceCloud115ID int, sourceCookie string, targetDirID string, targetCloud115ID int, targetCookie string, fileName string) (newPickCode string, err error) {
	pkglogger.Info("=== Rapid Transfer Start ===")
	pkglogger.Info("Source account ID: %d, Target account ID: %d", sourceCloud115ID, targetCloud115ID)
	pkglogger.Info("Target directory: %s", targetDirID)

	// 1. 获取源文件信息（包括SHA1）
	sourceFile, err := c.GetFileInfo(sourcePickCode, sourceCloud115ID, sourceCookie)
	if err != nil {
		return "", fmt.Errorf("get source file info failed: %v", err)
	}
	return c.rapidTransferFile(sourceFile, sourceCloud115ID, targetDirID, targetCloud115ID, targetCookie, fileName)
}

func (c *Client) rapidTransferFile(sourceFile *driver.File, sourceCloud115ID int, targetDirID string, targetCloud115ID int, targetCookie string, fileName string) (newPickCode string, err error) {
	if sourceFile.Sha1 == "" {
		return "", fmt.Errorf("source file has no SHA1, cannot rapid transfer")
	}
	// 确保 SHA1 为小写
	sourceFile.Sha1 = strings.ToLower(sourceFile.Sha1)

	// 如果没有指定文件名，使用源文件名
	if fileName == "" {
		fileName = sourceFile.Name
	}

	pkglogger.Info("Source file info: name=%s, sha1=%s, size=%d", sourceFile.Name, sourceFile.Sha1, sourceFile.Size)

	// 2. 获取目标账号的driver
	targetDriver, err := getOrCreateDriver(targetCloud115ID, targetCookie)
	if err != nil {
		return "", err
	}

	// 3. 确保目标目录存在
	if targetDirID == "" {
		targetDirID = "0"
	}

	// 4. 获取目标账号的上传信息（包括UserId和UserKey）
	err = targetDriver.GetUploadInfo()
	if err != nil {
		pkglogger.Error("Failed to get target account upload info: %v", err)
		return "", fmt.Errorf("get upload info failed: %v", err)
	}

	pkglogger.Debug("Target account upload info loaded for UserID=%d", targetDriver.UserID)

	// 5. 使用OpenList的方法执行秒传（使用ECDH加密）
	pkglogger.Debug("Attempting rapid transfer using initupload API with ECDH encryption")

	// 创建ECDH加密器
	ecdhCipher, err := cipher.NewEcdhCipher()
	if err != nil {
		return "", fmt.Errorf("create ecdh cipher failed: %v", err)
	}

	var (
		target      = "U_1_" + targetDirID
		result      = driver.UploadInitResp{}
		fileSizeStr = strconv.FormatInt(sourceFile.Size, 10)
	)

	userID := strconv.FormatInt(targetDriver.UserID, 10)

	// 尝试不同的 appid 配置。115 的签名校验有时对客户端类型绑定很严
	configs := []struct {
		AppID      string
		AppVersion string
	}{
		{"0", appVerWeb},     // Web/Browser
		{"1", appVerAndroid}, // Android
	}

	var lastErr error
	for _, cfg := range configs {
		pkglogger.Debug("Attempting rapid transfer with AppID=%s, AppVersion=%s", cfg.AppID, cfg.AppVersion)

		form := url.Values{}
		form.Set("appid", cfg.AppID)
		form.Set("appversion", cfg.AppVersion)
		form.Set("userid", userID)
		form.Set("filename", fileName)
		form.Set("filesize", fileSizeStr)
		form.Set("fileid", sourceFile.Sha1)
		form.Set("target", target)
		form.Set("topupload", "true")

		signKey, signVal := "", ""

		// 重试机制：115 接口有签名超时机制（bug），有时正确的签名也会返回 sig invalid。
		// 解决方案：检测到 sig invalid 时，延迟 1.5 秒后使用新的时间戳重新请求，最多重试 3 次。
		maxSigRetries := 3
		sigRetryCount := 0

		for {
			t := driver.NowMilli()

			// sig 签名需要与 t 时间戳匹配，必须在每次重试时一起重新计算
			innerData := userID + sourceFile.Sha1 + target + cfg.AppID
			innerHash := sha1.Sum([]byte(innerData))
			innerHashHex := hex.EncodeToString(innerHash[:])

			sigStr := targetDriver.Userkey + innerHashHex + t.String()
			sigHash := sha1.Sum([]byte(sigStr))
			sig := strings.ToUpper(hex.EncodeToString(sigHash[:]))
			form.Set("sig", sig)

			encodedToken, err := ecdhCipher.EncodeToken(t.ToInt64())
			if err != nil {
				return "", fmt.Errorf("encode token failed: %v", err)
			}

			// 使用正确的 appversion 计算 token
			token := generateToken(sourceFile.Sha1, fileSizeStr, userID, t.String(), signKey, signVal, cfg.AppVersion)
			form.Set("t", t.String())
			form.Set("token", token)

			if signKey != "" && signVal != "" {
				form.Set("sign_key", signKey)
				form.Set("sign_val", signVal)
			}

			formEncoded := form.Encode()
			pkglogger.Debug("Attempt %d: submitting rapid transfer request", sigRetryCount+1)

			encrypted, err := ecdhCipher.Encrypt([]byte(formEncoded))
			if err != nil {
				return "", fmt.Errorf("encrypt request failed: %v", err)
			}

			params := map[string]string{"k_ec": encodedToken}
			req := targetDriver.NewRequest().
				SetQueryParams(params).
				SetBody(encrypted).
				SetHeaderVerbatim("Content-Type", "application/x-www-form-urlencoded").
				SetDoNotParseResponse(true)

			// 根据 appid 动态调整 UA
			if cfg.AppID == "1" {
				req.SetHeader("User-Agent", driver.UA115Disk)
			} else {
				req.SetHeader("User-Agent", driver.UA115Browser)
			}

			resp, err := req.Post(driver.ApiUploadInit)
			if err != nil {
				lastErr = fmt.Errorf("request failed: %v", err)
				break
			}
			data := resp.RawBody()
			bodyBytes, _ := io.ReadAll(data)
			data.Close()

			decrypted, err := ecdhCipher.Decrypt(bodyBytes)
			if err != nil {
				lastErr = fmt.Errorf("decrypt response failed: %v", err)
				break
			}
			pkglogger.Info("=== Rapid Transfer Response ===")
			pkglogger.Info("Source account ID: %d, Target account ID: %d", sourceCloud115ID, targetCloud115ID)
			pkglogger.Info("File SHA1: %s", sourceFile.Sha1)

			result = driver.UploadInitResp{}
			if err = driver.CheckErr(json.Unmarshal(decrypted, &result), &result, resp); err != nil {
				// 如果是 sig invalid，并且还没达到最大重试次数，则 sleep 后重试
				if strings.Contains(err.Error(), "sig invalid") {
					lastErr = err
					sigRetryCount++
					if sigRetryCount < maxSigRetries {
						pkglogger.Warn("Encountered 'sig invalid' from 115 API, sleeping 1.5s and retrying (attempt %d/%d)...", sigRetryCount, maxSigRetries)
						time.Sleep(1500 * time.Millisecond)
						continue // 继续下一次循环重新计算时间和请求
					} else {
						pkglogger.Error("Max sig invalid retries reached for AppID %s.", cfg.AppID)
						break // 跳出当前配置的循环，尝试下一个 cfg
					}
				}
				return "", fmt.Errorf("parse response failed: %v", err)
			}

			pkglogger.Info("Response parsed - Status: %d, ErrorCode: %d", result.Status, result.ErrorCode)

			if result.Status == 7 {
				// 需要文件内容校验，跨账号场景无法满足
				return "", fmt.Errorf("server requires file content verification (status=7), cross-account transfer not supported")
			}

			if result.Status == 2 {
				pkglogger.Info("Rapid transfer successful with AppID=%s", cfg.AppID)
				return result.PickCode, nil
			}

			// 其他状态直接报错
			return "", fmt.Errorf("rapid transfer failed with status: %d, errorcode: %d", result.Status, result.ErrorCode)
		}

		// 如果不是 sig invalid，说明配置可能对，但有其他问题，直接返回
		if lastErr != nil && !strings.Contains(lastErr.Error(), "sig invalid") {
			return "", lastErr
		}
	}

	return "", fmt.Errorf("all rapid transfer attempts failed: %v", lastErr)
}

const (
	TransferMethod115Driver = "115driver" // 115driver原生秒传
	TransferMethodGo115     = "go115"     // go115库秒传
	TransferMethodAlist     = "alist"     // alist秒传
)

// RapidTransferByMethod 根据配置选择秒传方式执行跨账号秒传
// sourcePickCode: 源文件的pickcode
// sourceCloud115ID: 源账号ID
// sourceCookie: 源账号Cookie
// targetDirID: 目标目录ID
// targetCloud115ID: 目标账号ID
// targetCookie: 目标账号Cookie
// fileName: 保存的文件名（可选，为空则使用源文件名）
// method: 秒传方式，可选值：115driver, go115, alist
// alistUrl: alist地址（当method为alist时使用）
// alistToken: alist token（当method为alist时使用）
// 返回值: newPickCode - 秒传后文件在目标账号中的新pickcode, error - 错误信息

func (c *Client) RapidTransferByMethod(sourcePickCode string, sourceFilePath string, sourceCloud115ID int, sourceCookie string, targetDirID string, targetCloud115ID int, targetCookie string, fileName string, method string, alistUrl string, alistToken string) (newPickCode string, err error) {
	pkglogger.Info("=== Rapid Transfer By Method ===")
	pkglogger.Info("Transfer method: %s", method)
	pkglogger.Info("Source account ID: %d, Target account ID: %d", sourceCloud115ID, targetCloud115ID)
	pkglogger.Info("Target directory: %s", targetDirID)

	switch method {
	case TransferMethodGo115:
		pkglogger.Info("Using go115 method for rapid transfer")
		return c.rapidTransferGo115(sourcePickCode, sourceCloud115ID, sourceCookie, targetDirID, targetCloud115ID, targetCookie, fileName)
	case TransferMethodAlist:
		pkglogger.Info("Using alist method for rapid transfer")
		return c.rapidTransferAlist(sourcePickCode, sourceFilePath, sourceCloud115ID, sourceCookie, targetDirID, targetCloud115ID, targetCookie, fileName, alistUrl, alistToken)
	default:
		pkglogger.Info("Using default 115driver method for rapid transfer")
		return c.RapidTransferFile(sourcePickCode, sourceCloud115ID, sourceCookie, targetDirID, targetCloud115ID, targetCookie, fileName)
	}
}

// rapidTransferGo115 使用go115方式执行秒传
// go115方式与115driver类似，但是使用不同的签名算法

func (c *Client) rapidTransferGo115(sourcePickCode string, sourceCloud115ID int, sourceCookie string, targetDirID string, targetCloud115ID int, targetCookie string, fileName string) (newPickCode string, err error) {
	pkglogger.Info("=== Go115 Rapid Transfer Start ===")
	pkglogger.Info("Source account ID: %d, Target account ID: %d", sourceCloud115ID, targetCloud115ID)
	pkglogger.Info("Target directory: %s", targetDirID)

	// 1. 获取源文件信息（包括SHA1）
	sourceFile, err := c.GetFileInfo(sourcePickCode, sourceCloud115ID, sourceCookie)
	if err != nil {
		return "", fmt.Errorf("get source file info failed: %v", err)
	}

	if sourceFile.Sha1 == "" {
		return "", fmt.Errorf("source file has no SHA1, cannot rapid transfer")
	}
	// 确保 SHA1 为小写
	sourceFile.Sha1 = strings.ToLower(sourceFile.Sha1)

	// 如果没有指定文件名，使用源文件名
	if fileName == "" {
		fileName = sourceFile.Name
	}

	pkglogger.Info("Source file info: name=%s, sha1=%s, size=%d", sourceFile.Name, sourceFile.Sha1, sourceFile.Size)

	// 2. 获取目标账号的driver
	targetDriver, err := getOrCreateDriver(targetCloud115ID, targetCookie)
	if err != nil {
		return "", err
	}

	// 3. 确保目标目录存在
	if targetDirID == "" {
		targetDirID = "0"
	}

	// 4. 获取目标账号的上传信息
	err = targetDriver.GetUploadInfo()
	if err != nil {
		pkglogger.Error("Failed to get target account upload info: %v", err)
		return "", fmt.Errorf("get upload info failed: %v", err)
	}

	pkglogger.Debug("Target account upload info loaded for UserID=%d", targetDriver.UserID)

	// 5. Go115秒传实现：使用简化版签名算法
	// 115driver使用的签名算法有时会导致sig invalid，go115使用不同的签名策略

	// 创建ECDH加密器
	ecdhCipher, err := cipher.NewEcdhCipher()
	if err != nil {
		return "", fmt.Errorf("create ecdh cipher failed: %v", err)
	}

	var (
		target      = "U_1_" + targetDirID
		result      = driver.UploadInitResp{}
		fileSizeStr = strconv.FormatInt(sourceFile.Size, 10)
	)

	userID := strconv.FormatInt(targetDriver.UserID, 10)

	// 尝试不同的 appid 配置
	configs := []struct {
		AppID      string
		AppVersion string
	}{
		{"0", appVerWeb},     // Web/Browser
		{"1", appVerAndroid}, // Android
	}

	var lastErr error
	for _, cfg := range configs {
		pkglogger.Debug("Attempting Go115 rapid transfer with AppID=%s, AppVersion=%s", cfg.AppID, cfg.AppVersion)

		form := url.Values{}
		form.Set("appid", cfg.AppID)
		form.Set("appversion", cfg.AppVersion)
		form.Set("userid", userID)
		form.Set("filename", fileName)
		form.Set("filesize", fileSizeStr)
		form.Set("fileid", sourceFile.Sha1)
		form.Set("target", target)
		form.Set("topupload", "true")

		// Go115使用简化签名：直接使用userkey+SHA1+target+时间戳
		maxSigRetries := 3
		sigRetryCount := 0

		for {
			t := driver.NowMilli()

			// Go115简化签名算法
			innerData := userID + sourceFile.Sha1 + target + cfg.AppID
			innerHash := sha1.Sum([]byte(innerData))
			innerHashHex := hex.EncodeToString(innerHash[:])

			// 使用userkey直接计算签名
			sigStr := targetDriver.Userkey + innerHashHex + t.String()
			sigHash := sha1.Sum([]byte(sigStr))
			sig := strings.ToUpper(hex.EncodeToString(sigHash[:]))
			form.Set("sig", sig)

			encodedToken, err := ecdhCipher.EncodeToken(t.ToInt64())
			if err != nil {
				return "", fmt.Errorf("encode token failed: %v", err)
			}

			// 生成token
			token := generateToken(sourceFile.Sha1, fileSizeStr, userID, t.String(), "", "", cfg.AppVersion)
			form.Set("t", t.String())
			form.Set("token", token)

			formEncoded := form.Encode()
			pkglogger.Debug("Go115 attempt %d: submitting rapid transfer request", sigRetryCount+1)

			encrypted, err := ecdhCipher.Encrypt([]byte(formEncoded))
			if err != nil {
				return "", fmt.Errorf("encrypt request failed: %v", err)
			}

			params := map[string]string{"k_ec": encodedToken}
			req := targetDriver.NewRequest().
				SetQueryParams(params).
				SetBody(encrypted).
				SetHeaderVerbatim("Content-Type", "application/x-www-form-urlencoded").
				SetDoNotParseResponse(true)

			// 根据 appid 动态调整 UA
			if cfg.AppID == "1" {
				req.SetHeader("User-Agent", driver.UA115Disk)
			} else {
				req.SetHeader("User-Agent", driver.UA115Browser)
			}

			resp, err := req.Post(driver.ApiUploadInit)
			if err != nil {
				lastErr = fmt.Errorf("request failed: %v", err)
				break
			}
			data := resp.RawBody()
			bodyBytes, _ := io.ReadAll(data)
			data.Close()

			decrypted, err := ecdhCipher.Decrypt(bodyBytes)
			if err != nil {
				lastErr = fmt.Errorf("decrypt response failed: %v", err)
				break
			}
			pkglogger.Info("=== Go115 Rapid Transfer Response ===")

			result = driver.UploadInitResp{}
			if err = driver.CheckErr(json.Unmarshal(decrypted, &result), &result, resp); err != nil {
				if strings.Contains(err.Error(), "sig invalid") {
					lastErr = err
					sigRetryCount++
					if sigRetryCount < maxSigRetries {
						pkglogger.Warn("Encountered 'sig invalid' from 115 API, sleeping 1.5s and retrying (attempt %d/%d)...", sigRetryCount, maxSigRetries)
						time.Sleep(1500 * time.Millisecond)
						continue
					} else {
						pkglogger.Error("Max sig invalid retries reached for AppID %s.", cfg.AppID)
						break
					}
				}
				return "", fmt.Errorf("parse response failed: %v", err)
			}

			pkglogger.Info("Response parsed - Status: %d, ErrorCode: %d", result.Status, result.ErrorCode)

			if result.Status == 7 {
				return "", fmt.Errorf("server requires file content verification (status=7), cross-account transfer not supported")
			}

			if result.Status == 2 {
				pkglogger.Info("Go115 rapid transfer successful")
				return result.PickCode, nil
			}

			return "", fmt.Errorf("rapid transfer failed with status: %d, errorcode: %d", result.Status, result.ErrorCode)
		}

		if lastErr != nil && !strings.Contains(lastErr.Error(), "sig invalid") {
			return "", lastErr
		}
	}

	return "", fmt.Errorf("all Go115 rapid transfer attempts failed: %v", lastErr)
}

// RapidTransferFileByMetadata 使用文件列表已有元数据执行115跨账号秒传。
func (c *Client) RapidTransferFileByMetadata(sourceFileID, sourcePickCode, sourceSHA1 string, sourceSize int64, sourceCloud115ID int, sourceCookie string, targetDirID string, targetCloud115ID int, targetCookie string, fileName string) (newPickCode string, err error) {
	if sourcePickCode == "" || sourceSHA1 == "" || sourceSize <= 0 {
		return "", fmt.Errorf("源文件秒传元数据不完整")
	}
	if fileName == "" {
		return "", fmt.Errorf("源文件名不能为空")
	}

	sourceAgent := elevengo.New()
	if err := sourceAgent.CredentialImport(parseCookieToCredential(sourceCookie)); err != nil {
		return "", fmt.Errorf("import source credential failed: %v", err)
	}
	targetAgent := elevengo.New()
	if err := targetAgent.CredentialImport(parseCookieToCredential(targetCookie)); err != nil {
		return "", fmt.Errorf("import target credential failed: %v", err)
	}
	if targetDirID == "" {
		targetDirID = "0"
	}

	ticket := &elevengo.ImportTicket{
		FileName: fileName,
		FileSize: sourceSize,
		FileSha1: strings.ToUpper(sourceSHA1),
	}
	// 元数据已齐全时直接用源 pickcode，省掉一次 FileGet（ImportCreateTicket 只是读元数据）。
	signPickCode := sourcePickCode
	if sourceFileID != "" && (fileName == "" || sourceSHA1 == "") {
		pick, ticketErr := sourceAgent.ImportCreateTicket(sourceFileID, ticket)
		if ticketErr != nil {
			return "", fmt.Errorf("创建源文件票据失败: %v", ticketErr)
		}
		if pick != "" {
			signPickCode = pick
		}
	}

	var importMs, signMs, recheckMs int64
	step := time.Now()
	if err = targetAgent.Import(targetDirID, ticket); err != nil {
		importMs = time.Since(step).Milliseconds()
		if needCheck, ok := err.(*elevengo.ErrImportNeedCheck); ok {
			step = time.Now()
			signValue, signErr := calculateSignValue(sourceAgent, signPickCode, needCheck.SignRange)
			signMs = time.Since(step).Milliseconds()
			if signErr != nil {
				return "", fmt.Errorf("计算秒传签名失败: %v", signErr)
			}
			ticket.SignKey, ticket.SignValue = needCheck.SignKey, signValue
			step = time.Now()
			err = targetAgent.Import(targetDirID, ticket)
			recheckMs = time.Since(step).Milliseconds()
			if err != nil {
				return "", fmt.Errorf("秒传签名校验失败: %v", err)
			}
		} else {
			return "", fmt.Errorf("秒传失败: %v", err)
		}
	} else {
		importMs = time.Since(step).Milliseconds()
	}

	step = time.Now()
	pick, pages := findImportedFile(targetAgent, targetDirID, fileName, sourceSHA1)
	pkglogger.WithContext(context.Background(), "rapid_transfer").Log(pkglogger.INFO, "秒传分步耗时", pkglogger.Fields{
		"import_ms": importMs, "sign_ms": signMs, "recheck_ms": recheckMs,
		"lookup_ms": time.Since(step).Milliseconds(), "lookup_pages": pages, "found": pick != "",
	}, nil)
	if pick != "" {
		return pick, nil
	}
	return signPickCode, nil
}

// targetDirOrdered 记录已设为「按上传时间倒序」的大号转存目录（进程内一次）。
var targetDirOrdered sync.Map

// findImportedFile 在大号转存目录找秒传进来的新文件。目录按上传时间倒序，新文件在第一页，
// 先只看第一页；没找到再整目录翻页兜底。返回 pickcode 与翻过的页数。
func findImportedFile(agent *elevengo.Agent, dirID, fileName, sha1 string) (string, int) {
	if _, done := targetDirOrdered.Load(dirID); !done {
		if err := agent.DirSetOrder(dirID, elevengo.FileOrderByCreateTime, false); err == nil {
			targetDirOrdered.Store(dirID, true)
		} else {
			pkglogger.Debug("设置转存目录排序失败: %v", err)
		}
	}
	match := func(file *elevengo.File) bool {
		return file.Name == fileName && strings.EqualFold(file.Sha1, sha1)
	}
	it, err := agent.FileIterate(dirID)
	if err != nil {
		return "", 0
	}
	for index, file := range it.Items() {
		if index >= firstPageSize {
			break
		}
		if match(file) {
			return file.PickCode, 1
		}
	}
	if it.Count() <= firstPageSize {
		return "", 1
	}
	it, err = agent.FileIterate(dirID)
	if err != nil {
		return "", 1
	}
	pages := 1
	for index, file := range it.Items() {
		pages = 1 + index/firstPageSize
		if match(file) {
			return file.PickCode, 1 + pages
		}
	}
	return "", 1 + pages
}

// firstPageSize 与 elevengo 列目录每页条数一致。
const firstPageSize = 32

// rapidTransferAlist 使用elevengo方式执行跨账号秒传
// 完全按照demo的逻辑实现：先路径遍历查找文件，失败后再使用搜索

func (c *Client) rapidTransferAlist(sourcePickCode string, sourceFilePath string, sourceCloud115ID int, sourceCookie string, targetDirID string, targetCloud115ID int, targetCookie string, fileName string, alistUrl string, alistToken string) (newPickCode string, err error) {
	pkglogger.Info("=== Alist Rapid Transfer Start (using elevengo API) ===")
	pkglogger.Info("Source account ID: %d, Target account ID: %d", sourceCloud115ID, targetCloud115ID)
	pkglogger.Info("Target directory: %s", targetDirID)

	sourceCr := parseCookieToCredential(sourceCookie)
	targetCr := parseCookieToCredential(targetCookie)

	sourceAgent := elevengo.New()
	if err := sourceAgent.CredentialImport(sourceCr); err != nil {
		return "", fmt.Errorf("import source credential failed: %v", err)
	}

	targetAgent := elevengo.New()
	if err := targetAgent.CredentialImport(targetCr); err != nil {
		return "", fmt.Errorf("import target credential failed: %v", err)
	}

	targetFile, err := locateFileByPath(sourceAgent, sourceFilePath)
	if err != nil {
		return "", err
	}
	_ = targetAgent
	if fileName == "" {
		fileName = targetFile.Name
	}
	return c.RapidTransferFileByMetadata(targetFile.FileId, targetFile.PickCode, targetFile.Sha1, targetFile.Size, sourceCloud115ID, sourceCookie, targetDirID, targetCloud115ID, targetCookie, fileName)
}

// parseCookieToCredential 将115 cookie字符串解析为elevengo.Credential

func parseCookieToCredential(cookie string) *elevengo.Credential {
	cr := &elevengo.Credential{}
	pkglogger.Info("Parsing cookie for elevengo: length=%d", len(cookie))

	// 115 cookie格式: UID=xxx; CID=xxx; SEID=xxx; KID=xxx (用分号分隔)
	// 分割每个cookie项
	parts := strings.Split(cookie, ";")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		name := strings.TrimSpace(kv[0])
		value := strings.TrimSpace(kv[1])

		switch name {
		case "UID":
			cr.UID = value
		case "CID":
			cr.CID = value
		case "KID":
			cr.KID = value
		case "SEID":
			cr.SEID = value
		}
	}

	pkglogger.Debug("115 credential parsed")
	return cr
}

// SourceFileMeta 秒传所需的源文件元数据。
type SourceFileMeta struct {
	FileID   string `json:"fid"`
	PickCode string `json:"pick"`
	Sha1     string `json:"sha1"`
	Size     int64  `json:"size"`
	Name     string `json:"name"`
}

// LocateFileByPath 在源账号中按路径逐层定位文件并返回秒传元数据（按 pickcode 查不到时的兜底）。
func (c *Client) LocateFileByPath(sourceFilePath string, sourceCookie string) (*SourceFileMeta, error) {
	agent := elevengo.New()
	if err := agent.CredentialImport(parseCookieToCredential(sourceCookie)); err != nil {
		return nil, fmt.Errorf("import source credential failed: %v", err)
	}
	file, err := locateFileByPath(agent, sourceFilePath)
	if err != nil {
		return nil, err
	}
	return &SourceFileMeta{FileID: file.FileId, PickCode: file.PickCode, Sha1: file.Sha1, Size: file.Size, Name: file.Name}, nil
}

func locateFileByPath(sourceAgent *elevengo.Agent, sourceFilePath string) (*elevengo.File, error) {
	pkglogger.Info("Extracting filename from path: %s", sourceFilePath)
	parts := strings.Split(strings.Trim(sourceFilePath, "/"), "/")
	fileNameFromPath := parts[len(parts)-1]
	pkglogger.Info("Extracted filename: %s", fileNameFromPath)

	pkglogger.Info("Searching file: %s", fileNameFromPath)

	var targetFile *elevengo.File

	dirId := "0"
	for i := 0; i < len(parts)-1; i++ {
		searchName := parts[i]
		pkglogger.Info("第%d层: 搜索目录 '%s'", i, searchName)
		it, err := sourceAgent.FileIterate(dirId)
		if err != nil {
			pkglogger.Info("列出目录 %s 失败: %v", dirId, err)
			break
		}
		found := false
		for _, file := range it.Items() {
			pkglogger.Debug("  [%s] %s (IsDir=%v)", file.FileId, file.Name, file.IsDirectory)
			if file.Name == searchName && file.IsDirectory {
				dirId = file.FileId
				pkglogger.Info("找到目录ID: %s", dirId)
				found = true
				break
			}
		}
		if !found {
			pkglogger.Info("未找到目录: %s", searchName)
			break
		}
	}

	if dirId != "" {
		pkglogger.Info("在目录 %s 中查找文件: %s", dirId, fileNameFromPath)
		it, err := sourceAgent.FileIterate(dirId)
		if err == nil {
			for _, file := range it.Items() {
				if file.Name == fileNameFromPath {
					targetFile = file
					pkglogger.Info("找到文件! SHA1: %s, Size: %d", file.Sha1, file.Size)
					break
				}
			}
		}
	}

	if targetFile == nil {
		pkglogger.Info("通过遍历未找到文件，尝试搜索...")
		it, err := sourceAgent.FileSearch("0", fileNameFromPath)
		if err != nil {
			return nil, fmt.Errorf("搜索文件失败: %v", err)
		}
		for _, f := range it.Items() {
			if f.Name == fileNameFromPath {
				targetFile = f
				pkglogger.Info("通过搜索找到文件! SHA1: %s, Size: %d", f.Sha1, f.Size)
				break
			}
		}
	}

	if targetFile == nil {
		return nil, fmt.Errorf("未找到文件: %s", sourceFilePath)
	}
	return targetFile, nil
}
