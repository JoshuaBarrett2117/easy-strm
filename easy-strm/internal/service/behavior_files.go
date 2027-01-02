package service

import (
	"context"
	"crypto/sha256"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/strmsign"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/uuid"
)

func behaviorHash(content string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(content))) }

// strmContentPath 从STRM内容行解析播放地址中的 path 参数，解析失败返回空串。
func strmContentPath(content string) string {
	line := strings.TrimSpace(content)
	if line == "" {
		return ""
	}
	parsed, err := url.Parse(line)
	if err != nil {
		return ""
	}
	return parsed.Query().Get("path")
}

// behaviorMovedContent 目录移动时，沿用已验证播放地址里的视频扩展名和全量生成器的地址格式。
func behaviorMovedContent(oldContent, cloudPath, relative string) string {
	oldCloudPath := strmContentPath(oldContent)
	if !behaviorVideo(oldCloudPath) {
		return ""
	}
	base := strings.TrimSuffix(filepath.ToSlash(relative), ".strm")
	newCloudPath := path.Join(cloudPath, base+path.Ext(oldCloudPath))
	line := strings.TrimSpace(oldContent)
	parsed, err := url.Parse(line)
	if err != nil {
		return oldContent
	}
	// 只替换 path 参数、保持其余参数原顺序，使移动后的内容与全量/增量生成格式逐字一致（便于之后识别归属）。
	parts := []string{}
	for _, part := range strings.Split(parsed.RawQuery, "&") {
		if part != "" {
			parts = append(parts, part)
		}
	}
	replaced := false
	for index, part := range parts {
		if part == "path" || strings.HasPrefix(part, "path=") {
			parts[index] = "path=" + url.QueryEscape(newCloudPath)
			replaced = true
		}
	}
	if !replaced {
		parts = append([]string{"path=" + url.QueryEscape(newCloudPath)}, parts...)
	}
	parsed.RawQuery = strings.Join(parts, "&")
	// path 变了，签名必须按新路径重算（旧 sig 参数由 Resign 去掉）。
	resigned, _ := strmsign.Resign(parsed.String() + "\n")
	return resigned
}

func behaviorWithin(root, target string) bool {
	relative, err := filepath.Rel(root, target)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}

func (run *behaviorRun) safePath(target string, file bool) (*behaviorScope, string, error) {
	normalized, err := NormalizeStrmOutputPath(target)
	if err != nil || normalized != target {
		return nil, "", fmt.Errorf("索引路径不安全或经过符号链接")
	}
	for _, root := range run.roots {
		if !behaviorWithin(root.LocalPath, target) {
			continue
		}
		relative, _ := filepath.Rel(root.LocalPath, target)
		if file && (relative == "." || filepath.Ext(target) != ".strm") {
			return nil, "", fmt.Errorf("拒绝操作非STRM文件")
		}
		return &root, relative, nil
	}
	return nil, "", fmt.Errorf("索引路径位于配置输出根目录之外")
}

func (run *behaviorRun) read(target string) (string, bool, error) {
	root, relative, err := run.safePath(target, true)
	if err != nil {
		return "", false, err
	}
	directory, err := os.OpenRoot(root.LocalPath)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer directory.Close()
	return readBehaviorFile(directory, relative)
}

func readBehaviorFile(directory *os.Root, relative string) (string, bool, error) {
	file, err := directory.Open(relative)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1024*1024 {
		return "", false, fmt.Errorf("索引STRM不是普通小文件")
	}
	data, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
	if len(data) > 1024*1024 {
		return "", false, fmt.Errorf("STRM超过大小限制")
	}
	return string(data), true, err
}

// publish 新建时用硬链接防止抢占，迁移时只原子替换刚刚复验过的旧内容。
func (run *behaviorRun) publish(target, content, previous string) error {
	root, relative, err := run.safePath(target, true)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(root.LocalPath, 0755); err != nil {
		return err
	}
	directory, err := os.OpenRoot(root.LocalPath)
	if err != nil {
		return err
	}
	defer directory.Close()
	if err = directory.MkdirAll(filepath.Dir(relative), 0755); err != nil {
		return err
	}
	if _, _, err = run.safePath(target, true); err != nil {
		return err
	}
	temporary := filepath.Join(filepath.Dir(relative), ".behavior-"+uuid.NewString())
	file, err := directory.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer directory.Remove(temporary)
	_, writeErr := io.WriteString(file, content)
	err = errors.Join(writeErr, file.Sync(), file.Close())
	if err != nil {
		return err
	}
	if previous == "" {
		return directory.Link(temporary, relative)
	}
	if _, _, err = run.safePath(target, true); err != nil {
		return err
	}
	current, exists, err := readBehaviorFile(directory, relative)
	if err != nil {
		return err
	}
	if !exists || current != previous {
		return fmt.Errorf("替换前STRM内容已变化，保留原文件")
	}
	return directory.Rename(temporary, relative)
}

func (run *behaviorRun) unlink(item domain.BehaviorIndex) error {
	root, relative, err := run.safePath(item.Path, true)
	if err != nil {
		return err
	}
	content, exists, err := run.read(item.Path)
	if err != nil || !exists {
		return err
	}
	if !item.Owned || item.ContentHash == "" || behaviorHash(content) != item.ContentHash {
		return fmt.Errorf("文件归属或指纹不匹配，保留原文件")
	}
	directory, err := os.OpenRoot(root.LocalPath)
	if err != nil {
		return err
	}
	defer directory.Close()
	err = directory.Remove(relative)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		RemoveStrmSubtitles(item.Path)
		return nil
	}
	return err
}

func (run *behaviorRun) write(ctx context.Context, node BehaviorNode, root behaviorScope, relative string) error {
	target := filepath.Join(root.LocalPath, strings.TrimSuffix(relative, filepath.Ext(relative))+".strm")
	if _, _, err := run.safePath(target, true); err != nil {
		return err
	}
	old, err := run.store.Get(ctx, node.ID)
	if err != nil {
		return err
	}
	if old != nil && (old.IsDir || old.CloudID != run.account || old.FileID != node.ID) {
		return fmt.Errorf("文件身份与索引冲突")
	}
	if old != nil && old.Path != target {
		return run.moveFile(ctx, *old, target, node)
	}
	content, exists, err := run.read(target)
	if err != nil {
		return err
	}
	if exists && old != nil {
		return run.syncIndexed(ctx, *old, content, target, node)
	}
	cloudPath := path.Join(root.CloudPath, filepath.ToSlash(relative))
	item := domain.BehaviorIndex{CloudID: run.account, FileID: node.ID, ParentID: node.ParentID, Path: target, Size: node.Size, SHA1: node.SHA1}
	if exists {
		// 无索引的已有文件只认领，不覆盖。
		if sha1, ours := run.recognizeContent(content, cloudPath, node.SHA1); ours {
			item.SHA1, item.Owned, item.ContentHash = sha1, true, behaviorHash(content)
		}
		if err = run.store.Put(ctx, item); err != nil {
			return err
		}
		run.stats.Skipped++
		return nil
	}
	content = BuildCloud115StrmContent(run.service.serverURL(), cloudPath, node.SHA1, run.account)
	item.Owned, item.ContentHash = true, behaviorHash(content)
	if err = run.store.Put(ctx, item); err != nil {
		return err
	}
	if err = run.publish(target, content, ""); err != nil {
		return err
	}
	run.stats.Generated++
	run.changed[target] = true
	EnqueueStrmSubtitles(SubtitleJob{ConfigID: run.config, Account: run.account, CloudDir: path.Dir(cloudPath), Video: path.Base(cloudPath), StrmPath: target, Source: "behavior"})
	return nil
}

// recognizeContent 逐字校验服务地址、账号、参数和换行。仅旧版哈希地址返回非空 SHA1。
func (run *behaviorRun) recognizeContent(content, cloudPath, sha1 string) (string, bool) {
	// 签名不参与归属判断：签名前后、换过密钥的同一播放入口都算本账号内容。
	server := run.service.serverURL()
	content = strmsign.Strip(content)
	if behaviorVideo(cloudPath) {
		if content == strmsign.Strip(BuildCloud115StrmContent(server, cloudPath, "", run.account)) {
			return "", true
		}
		// 全量生成器保留服务地址末尾的斜杠。
		planned := PlanCloud115Strm("", server, "", path.Dir(cloudPath), Cloud115StrmFile{Filename: path.Base(cloudPath), Sha1: cloudPath, Account: run.account})
		if content == strmsign.Strip(planned.Content) {
			return "", true
		}
	}
	actual := run.legacySHA1(content, server)
	if actual == "" || !strings.EqualFold(actual, sha1) {
		return "", false
	}
	return sha1, true
}

// 只接受旧版生成器的完整单行格式，避免宽松的 URL 解析忽略多余参数或行尾内容。
func (run *behaviorRun) legacySHA1(content, server string) string {
	actual, ok := strings.CutPrefix(content, strings.TrimRight(server, "/")+"/direct-link?path=")
	if !ok || run.account <= 0 {
		return ""
	}
	actual, ok = strings.CutSuffix(actual, fmt.Sprintf("&cloud115_id=%d\n", run.account))
	if !ok || len(actual) != 40 {
		return ""
	}
	if _, err := hex.DecodeString(actual); err != nil {
		return ""
	}
	return actual
}

// list 带本轮缓存的目录枚举：同一批次内多条事件常落在同一目录（整理会连续产生建目录/改名/移动），
// 本轮只读 115、不改动网盘，缓存结果与逐次读取等价，可显著减少 1 次/秒限流下的请求数。
func (run *behaviorRun) list(ctx context.Context, cid string, offset int) (BehaviorListing, error) {
	key := fmt.Sprintf("%s@%d", cid, offset)
	if cached, ok := run.listings[key]; ok {
		return cached, nil
	}
	listing, err := run.service.remote.List(ctx, run.cookie, cid, offset)
	if err != nil {
		return listing, err
	}
	if run.listings == nil {
		run.listings = map[string]BehaviorListing{}
	}
	run.listings[key] = listing
	return listing, nil
}

// findChild 在父目录（分页）中找出指定身份的子项；返回 false 表示该子项已不在此目录（之后又被移走或删除）。
func (run *behaviorRun) findChild(ctx context.Context, parentID, fileID string) (BehaviorNode, bool, error) {
	for offset := 0; ; {
		listing, err := run.list(ctx, parentID, offset)
		if err != nil {
			return BehaviorNode{}, false, err
		}
		for _, child := range listing.Nodes {
			if child.ID == fileID {
				return child, true, nil
			}
		}
		offset += len(listing.Nodes)
		if offset >= listing.Count {
			return BehaviorNode{}, false, nil
		}
		if len(listing.Nodes) == 0 {
			return BehaviorNode{}, false, fmt.Errorf("父目录分页未前进")
		}
		if err = run.budget(ctx); err != nil {
			return BehaviorNode{}, false, err
		}
	}
}

// arrive 处理没有旧索引的移动/改名事件：等同于“新到达”。目标不在本配置子树内直接跳过；
// 在子树内则取回真实子项（确定文件/目录、SHA1、大小）后走 generate：文件写 STRM，目录逐级登记并递归生成。
// 目标处已有 STRM 时只登记不覆盖（见 write）。
func (run *behaviorRun) arrive(ctx context.Context, event domain.BehaviorEvent) error {
	probe := BehaviorNode{ID: event.FileID, ParentID: event.ParentID, Name: event.Name}
	root, _, _, err := run.locate(ctx, probe)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		run.skip(ctx, event, "移入事件目标目录解析失败，显式跳过")
		return nil
	}
	if root == nil {
		run.skip(ctx, event, "事件不在配置目录子树内")
		return nil
	}
	node, found, err := run.findChild(ctx, event.ParentID, event.FileID)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		run.skip(ctx, event, "移入事件目标目录读取失败，显式跳过")
		return nil
	}
	if !found {
		run.skip(ctx, event, "移入对象已不在目标目录（之后又被移动或删除）")
		return nil
	}
	behaviorDebug(ctx, "无旧索引的移动/改名按新到达处理", event)
	return run.generate(ctx, node, event, map[string]bool{}, 0)
}

func (run *behaviorRun) inScope(target string) bool {
	for _, root := range run.roots {
		if behaviorWithin(root.LocalPath, target) {
			return true
		}
	}
	return false
}

func (run *behaviorRun) recoverPending(ctx context.Context) error {
	items, err := run.store.Pending(ctx)
	if err != nil {
		return err
	}
	for _, item := range items {
		if err = run.budget(ctx); err != nil {
			return err
		}
		// 索引按账号共享，只恢复属于当前配置子树的待完成移动，避免误动其他配置的进度。
		if !run.inScope(item.Path) && !run.inScope(item.PendingPath) {
			continue
		}
		if err = run.finishMove(ctx, item); err != nil {
			return err
		}
	}
	return nil
}

// indexedVideoExt 用索引位置校验路径格式。只有已核实的旧哈希地址才会返回空扩展名和 true。
func (run *behaviorRun) indexedVideoExt(target, content, sha1 string) (string, bool) {
	root, relative, err := run.safePath(target, true)
	if err != nil {
		return "", false
	}
	ext := path.Ext(strmContentPath(content))
	cloudPath := path.Join(root.CloudPath, strings.TrimSuffix(filepath.ToSlash(relative), ".strm")+ext)
	_, ours := run.recognizeContent(content, cloudPath, sha1)
	return ext, ours
}

// 遗留哈希地址没有扩展名。目录移动和旧日志恢复时，必须能按身份确认目标视频。
func (run *behaviorRun) findMoveVideo(ctx context.Context, item domain.BehaviorIndex) (BehaviorNode, error) {
	node, found, err := run.findChild(ctx, item.ParentID, item.FileID)
	if err != nil {
		return BehaviorNode{}, err
	}
	if !found || node.IsDir || node.ParentID != item.ParentID || node.Name == "" {
		return BehaviorNode{}, fmt.Errorf("无法确认文件 %s 的目标视频名，保留索引供重试", item.FileID)
	}
	return node, nil
}

func (run *behaviorRun) movedVideoContent(root *behaviorScope, relative, name string) (string, error) {
	if !safeBehaviorName(name) || !behaviorVideo(name) ||
		strings.TrimSuffix(name, path.Ext(name)) != strings.TrimSuffix(filepath.Base(relative), ".strm") {
		return "", fmt.Errorf("目标视频名与STRM路径不匹配，保留索引供重试")
	}
	cloudPath := path.Join(root.CloudPath, path.Dir(filepath.ToSlash(relative)), name)
	return BuildCloud115StrmContent(run.service.serverURL(), cloudPath, "", run.account), nil
}

func (run *behaviorRun) moveFile(ctx context.Context, item domain.BehaviorIndex, target string, node BehaviorNode) error {
	if item.CloudID != run.account || item.FileID != node.ID || item.IsDir {
		return fmt.Errorf("移动源身份与索引冲突")
	}
	if !item.Owned && item.Path != target {
		run.skip(ctx, domain.BehaviorEvent{FileID: item.FileID}, "历史未归属STRM不能移动")
		return nil
	}
	content, exists, err := run.read(item.Path)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("移动源STRM不存在")
	}
	return run.syncIndexed(ctx, item, content, target, node)
}

// syncIndexed 统一处理同步、同路径事件和移动。SHA1 是身份元数据，地址格式以磁盘内容为准。
func (run *behaviorRun) syncIndexed(ctx context.Context, item domain.BehaviorIndex, content, target string, node BehaviorNode) error {
	root, relative, err := run.safePath(target, true)
	if err != nil {
		return err
	}
	item.ParentID = node.ParentID
	if node.Name == "" && run.legacySHA1(strmsign.Strip(content), run.service.serverURL()) != "" {
		node, err = run.findMoveVideo(ctx, item)
		if err != nil {
			return err
		}
	}
	// 未归属行只允许在原路径由当前节点认领，不能用该行自带的 SHA1 证明归属。
	if !item.Owned || node.SHA1 != "" {
		item.SHA1 = node.SHA1
	}
	ext, ours := run.indexedVideoExt(item.Path, content, item.SHA1)
	// 只有严格匹配的旧哈希，或目标已经是期望路径（替换后登记失败），才能修复过期指纹。
	sameVideo := ext != "" && item.Path == target && (node.Name == "" || path.Ext(node.Name) == ext)
	fingerprint := behaviorHash(content)
	if !ours || (ext != "" && !sameVideo && (!item.Owned || fingerprint != item.ContentHash)) {
		run.skip(ctx, domain.BehaviorEvent{FileID: item.FileID}, "已索引文件被外部修改，保留原文件")
		return nil
	}
	item.Owned, item.ContentHash = true, fingerprint
	if sameVideo {
		run.stats.Skipped++
		return run.store.Put(ctx, item)
	}
	var desired string
	if node.Name != "" {
		desired, err = run.movedVideoContent(root, relative, node.Name)
		if err != nil {
			return err
		}
	} else {
		desired = behaviorMovedContent(content, root.CloudPath, relative)
		if desired == "" {
			return fmt.Errorf("无法确认原视频扩展名，保留索引供重试")
		}
	}
	if item.Path == target {
		if err = run.publish(target, desired, content); err != nil {
			return err
		}
		run.stats.Generated++
		run.changed[target] = true
		item.ContentHash = behaviorHash(desired)
		return run.store.Put(ctx, item)
	}
	if _, exists, readErr := run.read(target); readErr != nil {
		return readErr
	} else if exists {
		return fmt.Errorf("目标路径已存在，拒绝覆盖")
	}
	item.PendingPath = target
	item.PendingContent = desired
	if err = run.store.Put(ctx, item); err != nil {
		return err
	}
	return run.finishMove(ctx, item)
}

func (run *behaviorRun) finishMove(ctx context.Context, item domain.BehaviorIndex) error {
	if !item.Owned || item.CloudID != run.account || item.IsDir || item.PendingPath == "" || item.PendingPath == item.Path || item.PendingContent == "" {
		return fmt.Errorf("移动日志无效，保留索引")
	}
	if _, _, err := run.safePath(item.Path, true); err != nil {
		return err
	}
	root, relative, err := run.safePath(item.PendingPath, true)
	if err != nil {
		return err
	}
	pending := item.PendingContent
	ext, ours := run.indexedVideoExt(item.PendingPath, pending, item.SHA1)
	if !ours {
		return fmt.Errorf("移动日志内容与索引不匹配")
	}
	if ext == "" {
		node, err := run.findMoveVideo(ctx, item)
		if err != nil {
			return err
		}
		if node.SHA1 != "" && !strings.EqualFold(node.SHA1, item.SHA1) {
			return fmt.Errorf("移动日志与目标视频SHA1不匹配")
		}
		item.PendingContent, err = run.movedVideoContent(root, relative, node.Name)
		if err != nil {
			return err
		}
	}
	old, oldExists, err := run.read(item.Path)
	if err != nil {
		return err
	}
	if oldExists {
		ext, ours := run.indexedVideoExt(item.Path, old, item.SHA1)
		if !ours || (ext != "" && behaviorHash(old) != item.ContentHash) {
			return fmt.Errorf("移动源文件指纹不匹配")
		}
		item.ContentHash = behaviorHash(old)
	}
	current, newExists, err := run.read(item.PendingPath)
	if err != nil {
		return err
	}
	if newExists && current != item.PendingContent && current != pending {
		return fmt.Errorf("移动目标冲突，拒绝覆盖")
	}
	if !oldExists && !newExists {
		return fmt.Errorf("移动源和目标均不存在")
	}
	if !newExists || current != item.PendingContent {
		if err = run.publish(item.PendingPath, item.PendingContent, current); err != nil {
			return err
		}
	}
	if oldExists {
		MoveStrmSubtitles(item.Path, item.PendingPath)
		if err = run.unlink(item); err != nil {
			return err
		}
	}
	run.changed[item.Path] = true
	run.changed[item.PendingPath] = true
	item.Path = item.PendingPath
	item.ContentHash = behaviorHash(item.PendingContent)
	item.PendingPath = ""
	item.PendingContent = ""
	return run.store.Put(ctx, item)
}

func (run *behaviorRun) remove(ctx context.Context, id string, event domain.BehaviorEvent) error {
	items, err := run.store.Tree(ctx, id)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		run.skip(ctx, event, "删除事件缺少索引，禁止扫描或猜测本地路径")
		return nil
	}
	sort.Slice(items, func(first, second int) bool { return len(items[first].Path) > len(items[second].Path) })
	for _, item := range items {
		if err = run.budget(ctx); err != nil {
			return err
		}
		if _, _, safeErr := run.safePath(item.Path, !item.IsDir); safeErr != nil {
			run.skip(ctx, event, "索引路径不安全或已超出配置，保留文件和索引")
			continue
		}
		if !item.IsDir {
			if !item.Owned {
				run.skip(ctx, event, "未登记写入归属的历史STRM，保留文件和索引")
				continue
			}
			if err = run.unlink(item); err != nil {
				return err
			}
			run.changed[item.Path] = true
		}
		if err = run.store.Delete(ctx, item.FileID); err != nil {
			return err
		}
	}
	return nil
}

func (run *behaviorRun) relocate(ctx context.Context, event domain.BehaviorEvent) error {
	item, err := run.store.Get(ctx, event.FileID)
	if err != nil {
		return err
	}
	if item == nil {
		// 整理（从未整理目录移入）等“外部移入”没有旧索引：按新到达处理，而不是跳过。
		return run.arrive(ctx, event)
	}
	if _, _, err = run.safePath(item.Path, !item.IsDir); err != nil {
		run.skip(ctx, event, "旧索引已超出配置或不安全，保留文件")
		return nil
	}
	node := BehaviorNode{ID: event.FileID, ParentID: event.ParentID, Name: event.Name, SHA1: event.SHA1, IsDir: item.IsDir}
	root, ancestors, relative, err := run.locate(ctx, node)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		run.skip(ctx, event, "目标目录解析失败，不能当作移出范围删除")
		return nil
	}
	if root == nil {
		behaviorLog(ctx, "文件移出配置子树，仅删除已归属且有索引的STRM", event)
		return run.remove(ctx, event.FileID, event)
	}
	for position, ancestor := range ancestors {
		parts := []string{root.LocalPath}
		for _, child := range ancestors[1 : position+1] {
			parts = append(parts, child.Name)
		}
		if err = run.rememberDirectory(ctx, domain.BehaviorIndex{CloudID: run.account, FileID: ancestor.ID, ParentID: ancestor.ParentID, Path: filepath.Join(parts...), IsDir: true}); err != nil {
			return err
		}
	}
	target := filepath.Join(root.LocalPath, relative)
	if !item.IsDir {
		target = strings.TrimSuffix(target, filepath.Ext(target)) + ".strm"
		return run.moveFile(ctx, *item, target, node)
	}
	if _, _, err = run.safePath(target, false); err != nil {
		return err
	}
	if target != item.Path && behaviorWithin(item.Path, target) {
		return fmt.Errorf("拒绝将目录移动到自身子目录")
	}
	items, err := run.store.Tree(ctx, event.FileID)
	if err != nil {
		return err
	}
	sort.Slice(items, func(first, second int) bool { return len(items[first].Path) > len(items[second].Path) })
	for _, child := range items {
		if err = run.budget(ctx); err != nil {
			return err
		}
		if child.FileID == item.FileID {
			continue
		}
		if !behaviorWithin(item.Path, child.Path) {
			if behaviorWithin(target, child.Path) {
				continue
			}
			return fmt.Errorf("目录子项索引前缀不一致")
		}
		if !child.IsDir && !child.Owned {
			run.skip(ctx, event, "目录内未归属STRM保留在原位")
			continue
		}
		suffix, _ := filepath.Rel(item.Path, child.Path)
		newPath := filepath.Join(target, suffix)
		if child.IsDir {
			child.Path = newPath
			err = run.store.Put(ctx, child)
		} else {
			err = run.moveFile(ctx, child, newPath, BehaviorNode{ID: child.FileID, ParentID: child.ParentID})
		}
		if err != nil {
			return err
		}
	}
	item.Path = target
	item.ParentID = event.ParentID
	return run.store.Put(ctx, *item)
}
