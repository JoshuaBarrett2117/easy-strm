package password

import "testing"

func TestLegacyMD5AcceptsPlainAndUpgrades(t *testing.T) {
	stored := LegacyHash("secret1")
	if ok, up := Check(stored, "secret1"); !ok || !up {
		t.Fatalf("明文应通过并升级: %v %v", ok, up)
	}
	if ok, up := Check(stored, LegacyHash("secret1")); !ok || up {
		t.Fatalf("旧页面提交的 MD5 应通过但不升级: %v %v", ok, up)
	}
	if ok, _ := Check(stored, "wrong"); ok {
		t.Fatal("错误口令应拒绝")
	}
}

func TestBcrypt(t *testing.T) {
	stored, err := Hash("secret1")
	if err != nil || !IsBcrypt(stored) {
		t.Fatal(err)
	}
	if ok, up := Check(stored, "secret1"); !ok || up {
		t.Fatal("bcrypt 明文应通过且不再升级")
	}
	if ok, _ := Check(stored, LegacyHash("secret1")); ok {
		t.Fatal("bcrypt 存储不接受 MD5 值")
	}
}

func TestValidateAndDefault(t *testing.T) {
	if Validate("12345") == nil || Validate("admin") == nil || Validate("abcdef") != nil {
		t.Fatal("新口令校验不符合预期")
	}
	if !IsDefault("admin") || !IsDefault(LegacyHash("admin")) || IsDefault("admin1") {
		t.Fatal("初始口令识别不符合预期")
	}
}
