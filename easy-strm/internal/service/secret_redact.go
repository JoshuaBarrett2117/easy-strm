package service

import "regexp"

// urlSecretParamRE 匹配 URL 查询参数里的密钥（TMDB/Emby 的 api_key 等），值替换为 ***。
var urlSecretParamRE = regexp.MustCompile(`(?i)([?&](?:api_key|apikey|api-key|access_token|token|key)=)[^&\s"'<>]+`)

// redactURLSecrets 隐去错误文本中 URL 携带的密钥，保留路径便于排查；用于会被存库或显示的错误信息。
func redactURLSecrets(text string) string {
	return urlSecretParamRE.ReplaceAllString(text, "${1}***")
}

// redactErr 返回脱敏后的错误文本；err 为 nil 时返回空串。
func redactErr(err error) string {
	if err == nil {
		return ""
	}
	return redactURLSecrets(err.Error())
}
