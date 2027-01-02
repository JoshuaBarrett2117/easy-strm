package service

import (
	"context"
	"crypto/sha256"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/pgtest"
	"easy-strm/internal/pkg/strmsign"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var (
	signKeyA = []byte("service-test-key-A-0123456789abcdef")
	signKeyB = []byte("service-test-key-B-0123456789abcdef")
)

func useSignKey(t *testing.T, current, previous []byte, enforce bool) {
	t.Helper()
	strmsign.Configure(current, previous, enforce)
	t.Cleanup(func() { strmsign.Configure(nil, nil, false) })
}

// verifySignedDirectLink 解析 STRM 内容并按播放端的方式校验签名。
func verifySignedDirectLink(t *testing.T, content string) {
	t.Helper()
	parsed, err := url.Parse(strings.TrimSpace(content))
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	if q.Get("sig") == "" || strmsign.VerifyDirectLink(q.Get("pickcode"), q.Get("path"), q.Get("cloud115_id"), q.Get("sig")) != strmsign.Valid {
		t.Fatalf("签名无效: %q", content)
	}
}

// TestBehaviorBackfillHonorsSignedContent 回填认定归属时忽略签名：旧密钥签过的全量文件、签过名的旧版 SHA1 文件都登记为本账号；
// 之后移动按新路径、当前密钥重签。
func TestBehaviorBackfillHonorsSignedContent(t *testing.T) {
	useSignKey(t, signKeyA, nil, false)
	service, session, remote, rootPath := arriveFixture(t)
	dir := filepath.Join(rootPath, "国产剧", "某剧 (2026)")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := Cloud115StrmFile{Dir: filepath.Join("国产剧", "某剧 (2026)"), Filename: "Ep1.mkv", Sha1: "/影视资源/国产剧/某剧 (2026)/Ep1.mkv", Account: 2}
	oldSigned := PlanCloud115Strm(rootPath, "http://es:8082", "", "/影视资源", file)
	if !strings.Contains(oldSigned.Content, "&sig=") {
		t.Fatalf("全量计划未签名: %q", oldSigned.Content)
	}
	if err := os.WriteFile(oldSigned.Path, []byte(oldSigned.Content), 0o644); err != nil {
		t.Fatal(err)
	}
	// 旧版 SHA1 地址，同样被旧密钥签过名。
	legacy, ok := strmsign.Resign("http://es:8082/direct-link?path=" + strings.Repeat("a", 40) + "&cloud115_id=2\n")
	if !ok {
		t.Fatal("旧版地址未识别")
	}
	legacyPath := filepath.Join(dir, "Ep2.strm")
	if err := os.WriteFile(legacyPath, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	listing := remote.listings["120"]
	listing.Nodes = append(listing.Nodes, BehaviorNode{ID: "902", ParentID: "120", Name: "Ep2.mkv", SHA1: strings.Repeat("A", 40)})
	listing.Count = len(listing.Nodes)
	remote.listings["120"] = listing
	remote.listings["100"] = BehaviorListing{Nodes: []BehaviorNode{{ID: "110", ParentID: "100", Name: "国产剧", IsDir: true}}, Count: 1}

	// 轮换：当前密钥 B，A 仍可接受；计划内容按 B 签名，与磁盘上的 A 签名不同。
	useSignKey(t, signKeyB, signKeyA, false)
	planned := PlanCloud115Strm(rootPath, "http://es:8082", "", "/影视资源", file)
	if planned.Content == oldSigned.Content {
		t.Fatal("轮换后签名应不同")
	}
	entries := []BehaviorBackfillEntry{
		{Path: planned.Path, Dir: "国产剧/某剧 (2026)", Filename: "Ep1.mkv", Content: planned.Content},
		{Path: legacyPath, Dir: "国产剧/某剧 (2026)", Filename: "Ep2.mkv", Content: PlanCloud115Strm(rootPath, "http://es:8082", "", "/影视资源", Cloud115StrmFile{Dir: file.Dir, Filename: "Ep2.mkv", Sha1: "/影视资源/国产剧/某剧 (2026)/Ep2.mkv", Account: 2}).Content},
	}
	stats, err := service.Backfill(context.Background(), 1, entries)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Unowned != 0 {
		t.Fatalf("签名内容被判为未归属: %+v", stats)
	}
	if item := session.index["900"]; item == nil || !item.Owned || item.ContentHash != behaviorHash(oldSigned.Content) {
		t.Fatalf("Ep1 回填不正确: %+v", item)
	}
	if item := session.index["902"]; item == nil || !item.Owned || !strings.EqualFold(item.SHA1, strings.Repeat("a", 40)) {
		t.Fatalf("签名的旧版 SHA1 文件回填不正确: %+v", item)
	}
	// 改名：新内容按新路径、当前密钥 B 签名，且能通过校验。
	remote.listings["120"] = BehaviorListing{Ancestors: remote.listings["120"].Ancestors, Nodes: []BehaviorNode{{ID: "900", ParentID: "120", Name: "S01E01.mkv"}}, Count: 1}
	runEvents(t, service, remote, domain.BehaviorEvent{ID: 30, Type: 24, FileID: "900", ParentID: "120", Name: "S01E01.mkv"})
	data, err := os.ReadFile(filepath.Join(dir, "S01E01.strm"))
	if err != nil {
		t.Fatalf("改名未跟随: %v", err)
	}
	if want := BuildCloud115StrmContent("http://es:8082", "/影视资源/国产剧/某剧 (2026)/S01E01.mkv", "", 2); string(data) != want {
		t.Fatalf("改名后内容 %q，期望 %q", data, want)
	}
	useSignKey(t, signKeyB, nil, true) // 只认 B
	verifySignedDirectLink(t, string(data))
}

// TestStrmResignPostgres 一次性重签：直链、分享、增量索引三类登记文件改写为带签名内容并同步指纹；
// 非本服务内容、缺失文件不动；进行中的移动内容一并重签；再次运行全部“无变化”。
// 隔离 PG：ESTRM_MIGRATE_PG_BIN=/usr/lib/postgresql/17/bin TMPDIR=/tmp go test ./internal/service -run StrmResign
func TestStrmResignPostgres(t *testing.T) {
	database := pgtest.Start(t)
	useSignKey(t, signKeyA, nil, false)
	root := t.TempDir()
	sum := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	direct := filepath.Join(root, "a", "直链.strm")
	share := filepath.Join(root, "b", "分享.strm")
	indexed := filepath.Join(root, "c", "增量.strm")
	foreign := filepath.Join(root, "d", "外部.strm")
	missing := filepath.Join(root, "e", "缺失.strm")
	const shareID = "56c94081-7619-4824-9e6f-ea13141599e1"
	contents := map[string]string{
		direct:  "http://es:8082/direct-link?path=%2F%E5%BD%B1%E8%A7%86%2Fa.mkv&cloud115_id=2\n",
		share:   "http://es:8082/share-strm/" + shareID + "\n",
		indexed: "http://es:8082/direct-link?path=" + strings.Repeat("b", 40) + "&cloud115_id=2\n",
		foreign: "http://other.example/video.mkv\n",
	}
	for p, c := range contents {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pending := "http://es:8082/direct-link?path=%2Fx%2Fmoved.mkv&cloud115_id=2\n"
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO t_cloud_115(id,name) VALUES (2,'主号')`, nil},
		{`INSERT INTO t_strm_config(id,cloud115_id,net_disk_path,local_path,cron) VALUES (1,2,'/影视',$1,'')`, []any{root}},
		{`INSERT INTO t_strm_file(strm_config_id,file_name,file_path,local_strm_path) VALUES (1,'a.mkv','/影视/a.mkv',$1),(1,'x.mkv','/影视/x.mkv',$2),(1,'y.mkv','/影视/y.mkv',$3)`, []any{direct, foreign, missing}},
		{`INSERT INTO t_strm_export_state(owner_key,export_key,output_path,content_fingerprint,share_strm_id) VALUES ('share:default','k1',$1,$2,$3)`, []any{share, sum(share + "\x00" + contents[share]), shareID}},
		{`INSERT INTO t_strm_file_index(cloud115_id,file_id,parent_id,strm_path,owned,content_hash,sha1) VALUES (2,'f1','p',$1,true,$2,$3)`, []any{indexed, sum(contents[indexed]), strings.Repeat("b", 40)}},
		{`INSERT INTO t_strm_file_index(cloud115_id,file_id,parent_id,strm_path,owned,pending_path,pending_content) VALUES (2,'f2','p',$1,true,'/x/moved.strm',$2)`, []any{filepath.Join(root, "c", "移动中.strm"), pending}},
	} {
		if _, err := database.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	configs := &memorySignConfig{values: map[string]string{}}
	svc := NewStrmSignService(configs, dao.NewStrmResignDAO(database), nil)
	run := func() StrmResignStatus {
		t.Helper()
		if _, err := svc.StartResign(StrmResignOptions{}); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if st := svc.Status().Resign; st != nil && !st.Running {
				return *st
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("重签超时")
		return StrmResignStatus{}
	}
	st := run()
	if st.Total != 6 || st.Rewritten != 3 || st.NotPlayback != 1 || st.Missing != 2 || st.Failed != 0 || st.Pending != 1 {
		t.Fatalf("首次重签 %+v", st)
	}
	read := func(p string) string {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	useSignKey(t, signKeyA, nil, true)
	verifySignedDirectLink(t, read(direct))
	verifySignedDirectLink(t, read(indexed))
	shareContent := read(share)
	shareURL, _ := url.Parse(strings.TrimSpace(shareContent))
	if strmsign.VerifyShare(shareID, shareURL.Query().Get("sig")) != strmsign.Valid || strmsign.Strip(shareContent) != contents[share] {
		t.Fatalf("分享 STRM 重签错误: %q", shareContent)
	}
	if read(foreign) != contents[foreign] {
		t.Fatal("外部内容被改写")
	}
	var exportFP, indexHash, pendingNow string
	if err := database.QueryRow(`SELECT content_fingerprint FROM t_strm_export_state WHERE export_key='k1'`).Scan(&exportFP); err != nil {
		t.Fatal(err)
	}
	if exportFP != sum(share+"\x00"+shareContent) {
		t.Fatal("分享指纹未同步")
	}
	if err := database.QueryRow(`SELECT content_hash FROM t_strm_file_index WHERE file_id='f1'`).Scan(&indexHash); err != nil {
		t.Fatal(err)
	}
	if indexHash != behaviorHash(read(indexed)) {
		t.Fatal("增量索引指纹未同步")
	}
	if err := database.QueryRow(`SELECT pending_content FROM t_strm_file_index WHERE file_id='f2'`).Scan(&pendingNow); err != nil {
		t.Fatal(err)
	}
	verifySignedDirectLink(t, pendingNow)
	if st = run(); st.Rewritten != 0 || st.Unchanged != 3 || st.Pending != 0 {
		t.Fatalf("再次重签应无变化 %+v", st)
	}
	// 签名未启用时拒绝重签与强制。
	strmsign.Configure(nil, nil, false)
	if _, err := svc.StartResign(StrmResignOptions{}); err == nil {
		t.Fatal("未启用签名时应拒绝重签")
	}
	if err := svc.SetEnforce(true); err == nil {
		t.Fatal("未启用签名时应拒绝强制")
	}
}

// TestInitStrmSigningGeneratesAndReloadsKey 首次启动生成密钥并持久化；再次启动沿用同一密钥；强制开关随配置载入。
func TestInitStrmSigningGeneratesAndReloadsKey(t *testing.T) {
	t.Cleanup(func() { strmsign.Configure(nil, nil, false) })
	configs := &memorySignConfig{values: map[string]string{}}
	if err := InitStrmSigning(configs); err != nil {
		t.Fatal(err)
	}
	key := configs.values[StrmSignKeyKey]
	if len(key) != 64 || !strmsign.Enabled() || strmsign.Enforced() {
		t.Fatalf("首次启动: key=%d enabled=%v", len(key), strmsign.Enabled())
	}
	sig := strmsign.ShareSig("id")
	configs.values[StrmSignEnforceKey] = "true"
	if err := InitStrmSigning(configs); err != nil {
		t.Fatal(err)
	}
	if configs.values[StrmSignKeyKey] != key || strmsign.ShareSig("id") != sig || !strmsign.Enforced() {
		t.Fatal("再次启动应沿用密钥并载入强制开关")
	}
}

type memorySignConfig struct{ values map[string]string }

func (m *memorySignConfig) GetByKey(key string) (*domain.SystemConfig, error) {
	v, ok := m.values[key]
	if !ok {
		return nil, nil
	}
	return &domain.SystemConfig{ConfigKey: key, ConfigVal: v}, nil
}

func (m *memorySignConfig) Upsert(key, val string) error { m.values[key] = val; return nil }

func (m *memorySignConfig) InsertIfAbsent(key, val string) (bool, error) {
	if _, ok := m.values[key]; ok {
		return false, nil
	}
	m.values[key] = val
	return true, nil
}
