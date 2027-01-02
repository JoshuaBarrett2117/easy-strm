// Package password 负责登录口令的存储格式：新口令存 bcrypt；兼容旧版存储的无盐 MD5（登录或改密成功后升级为 bcrypt）。
package password

import (
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// DefaultPassword 是种子管理员的初始口令；仍在使用时登录后要求修改。
const DefaultPassword = "admin"

// MinLength 新口令最短长度（字符）。
const MinLength = 6

// cost bcrypt 代价；单人内部工具，登录与改密都很少，取库默认值。
const cost = bcrypt.DefaultCost

// md5Hex 旧版前端提交、旧版库里存储的口令格式。
func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// LegacyHash 返回旧版 MD5 存储格式（仅供种子数据与测试使用）。
func LegacyHash(plain string) string { return md5Hex(plain) }

// IsBcrypt 判断存储值是否已是 bcrypt。
func IsBcrypt(stored string) bool { return strings.HasPrefix(stored, "$2") }

// Hash 生成 bcrypt 存储值。
func Hash(plain string) (string, error) {
	out, err := bcrypt.GenerateFromPassword([]byte(plain), cost)
	return string(out), err
}

// Check 校验口令。返回是否通过，以及是否应把存储值升级为 bcrypt（仅当收到的是明文且库里还是 MD5）。
// 兼容：库里是 MD5 时，接受明文（md5(明文) 相等）和旧页面直接提交的 MD5 值。
func Check(stored, input string) (ok bool, upgrade bool) {
	if input == "" || stored == "" {
		return false, false
	}
	if IsBcrypt(stored) {
		return bcrypt.CompareHashAndPassword([]byte(stored), []byte(input)) == nil, false
	}
	legacy := strings.ToLower(stored)
	if subtle.ConstantTimeCompare([]byte(md5Hex(input)), []byte(legacy)) == 1 {
		return true, true
	}
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(input)), []byte(legacy)) == 1 {
		return true, false
	}
	return false, false
}

// IsDefault 判断本次通过校验的输入是否为初始口令（明文或旧页面提交的 MD5）。
func IsDefault(input string) bool {
	return input == DefaultPassword || strings.EqualFold(input, md5Hex(DefaultPassword))
}

// Validate 校验新口令：长度、不得为初始口令、bcrypt 的 72 字节上限。
func Validate(plain string) error {
	switch {
	case utf8.RuneCountInString(plain) < MinLength:
		return errors.New("新密码至少 6 位")
	case len(plain) > 72:
		return errors.New("新密码过长（最多 72 字节）")
	case plain == DefaultPassword:
		return errors.New("新密码不能是初始密码")
	}
	return nil
}
