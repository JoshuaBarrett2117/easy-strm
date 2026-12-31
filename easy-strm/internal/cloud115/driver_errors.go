package cloud115

import (
	"bytes"
	"encoding/json"
	"strconv"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/go-resty/resty/v2"
)

// keepTypedDriverErrors 让 115driver 在失败响应同时带 errno 与顶层 "error" 字符串时，仍按 errno 返回
// 带类型的错误（如 ErrPasswordIncorrect、ErrLoginTwoStepVerify、ErrOfflineTaskExisted）。
// 115driver master（2026-12）起只要顶层有 "error" 字符串就返回不带类型的 errors.New(msg)，
// 本项目多处依赖 errors.Is 判断错误类别，故把该字段改名为 error_msg：文字仍留在响应体里，CheckErr 回到按 errno 判定。
func keepTypedDriverErrors(d *driver.Pan115Client) *driver.Pan115Client {
	if d == nil || d.Client == nil {
		return d
	}
	d.Client.OnAfterResponse(func(_ *resty.Client, response *resty.Response) error {
		if body := renameErrorFieldWhenErrno(response.Body()); body != nil {
			response.SetBody(body)
		}
		return nil
	})
	return d
}

// renameErrorFieldWhenErrno 返回改写后的响应体；无需改写时返回 nil。
func renameErrorFieldWhenErrno(body []byte) []byte {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' || !bytes.Contains(trimmed, []byte(`"error"`)) {
		return nil
	}
	var data map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	if decoder.Decode(&data) != nil {
		return nil
	}
	var message string
	if raw, ok := data["error"]; !ok || json.Unmarshal(raw, &message) != nil || message == "" {
		return nil
	}
	if !nonZeroCode(data["errno"]) && !nonZeroCode(data["errNo"]) {
		return nil
	}
	data["error_msg"] = data["error"]
	delete(data, "error")
	rewritten, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	return rewritten
}

func nonZeroCode(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		value, err := strconv.ParseInt(number.String(), 10, 64)
		return err == nil && value != 0
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		value, err := strconv.ParseInt(text, 10, 64)
		return err == nil && value != 0
	}
	return false
}
