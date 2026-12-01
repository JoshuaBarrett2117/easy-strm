package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"easy-strm/internal/domain"

	"github.com/google/uuid"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	_ "golang.org/x/image/webp"
)

// SaveAIConfig 保存 AI 封面供应商配置，API Key 留空时保持原值。
func (s *EmbyManagementService) SaveAIConfig(provider, baseURL, apiKey, model string) error {
	if provider != "openai" && provider != "compatible" {
		return fmt.Errorf("不支持的 AI 供应商")
	}
	if provider == "openai" && strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.openai.com/v1"
	}
	for key, value := range map[string]string{"emby_cover_ai_provider": provider, "emby_cover_ai_base_url": strings.TrimRight(baseURL, "/"), "emby_cover_ai_model": model} {
		if err := s.configs.Upsert(key, value); err != nil {
			return err
		}
	}
	if strings.TrimSpace(apiKey) != "" && !strings.Contains(apiKey, "********") {
		return s.configs.Upsert("emby_cover_ai_api_key", strings.TrimSpace(apiKey))
	}
	return nil
}

// GetAIConfig 返回脱敏后的 AI 封面配置。
func (s *EmbyManagementService) GetAIConfig() map[string]string {
	result := map[string]string{"provider": "openai", "base_url": "https://api.openai.com/v1", "model": "gpt-image-1", "api_key_mask": ""}
	for key, outputKey := range map[string]string{"emby_cover_ai_provider": "provider", "emby_cover_ai_base_url": "base_url", "emby_cover_ai_model": "model"} {
		if config, _ := s.configs.GetByKey(key); config != nil && config.ConfigVal != "" {
			result[outputKey] = config.ConfigVal
		}
	}
	if config, _ := s.configs.GetByKey("emby_cover_ai_api_key"); config != nil {
		result["api_key_mask"] = maskSecret(config.ConfigVal)
	}
	return result
}

// UploadLibraryCover 上传并回读媒体库主封面。
func (s *EmbyManagementService) UploadLibraryCover(serverID int, libraryID, contentType string, data []byte) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	if !isSupportedImage(contentType) {
		return "", fmt.Errorf("仅支持 JPG、PNG 或 WebP 图片")
	}
	metadata := taskMetadata(server, "upload_cover", libraryID)
	return s.runShortTask(domain.TaskTypeEmbyCover, "上传 Emby 媒体库封面", metadata, func() error { return s.uploadImage(server, libraryID, contentType, data) })
}

// GenerateCollageCover 生成海报拼图预览，确认后再上传。
func (s *EmbyManagementService) GenerateCollageCover(serverID int, libraryID, libraryName string) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	return s.startCoverGeneration(server, libraryID, libraryName, "collage", func(taskID string) ([]byte, string, error) { return s.buildCollage(server, libraryID, libraryName) })
}

// GenerateAICover 调用配置的图片接口生成封面预览。
func (s *EmbyManagementService) GenerateAICover(serverID int, libraryID, libraryName, description string) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	return s.startCoverGeneration(server, libraryID, libraryName, "ai", func(taskID string) ([]byte, string, error) { return s.generateAIImage(libraryName, description) })
}

func (s *EmbyManagementService) startCoverGeneration(server *domain.EmbyServer, libraryID, libraryName, mode string, generate func(string) ([]byte, string, error)) (string, error) {
	taskID := "emby-cover-" + uuid.NewString()
	metadata := taskMetadata(server, mode+"_cover", libraryID)
	metadata["library_name"] = libraryName
	metadata["steps"] = buildEmbySteps("读取媒体库及素材", "生成封面", "保存临时预览", "等待用户确认", "上传至 Emby", "回读封面确认生效")
	if err := s.tasks.Create(taskID, string(domain.TaskTypeEmbyCover), "生成 Emby 媒体库封面"); err != nil {
		return "", err
	}
	_ = s.tasks.UpdateMetadata(taskID, metadata)
	go func() {
		_ = s.tasks.UpdateStatus(taskID, domain.TaskStatusRunning)
		updateEmbyTaskStep(s.tasks, taskID, metadata, 0, "running", "正在读取素材", 5)
		data, contentType, err := generate(taskID)
		if err != nil {
			s.failEmbyTask(taskID, metadata, 1, err)
			return
		}
		updateEmbyTaskStep(s.tasks, taskID, metadata, 1, "success", "封面生成完成", 45)
		path, err := s.savePreview(taskID, data)
		if err != nil {
			s.failEmbyTask(taskID, metadata, 2, err)
			return
		}
		metadata["preview_path"] = path
		metadata["preview_url"] = "/emby/cover-previews/" + taskID
		metadata["content_type"] = contentType
		metadata["awaiting_confirmation"] = true
		metadata["current_step"] = "等待用户确认"
		updateEmbyTaskStep(s.tasks, taskID, metadata, 2, "success", "预览已保存", 50)
		updateEmbyTaskStep(s.tasks, taskID, metadata, 3, "pending", "等待用户确认应用", 50)
		_ = s.tasks.UpdateStatus(taskID, domain.TaskStatusPending)
	}()
	return taskID, nil
}

// ApplyGeneratedCover 将任务预览应用到 Emby，并继续更新原任务。
func (s *EmbyManagementService) ApplyGeneratedCover(serverID int, libraryID, taskID string) error {
	server, err := s.requireServer(serverID)
	if err != nil {
		return err
	}
	task, err := s.tasks.Get(taskID)
	if err != nil || task == nil {
		return fmt.Errorf("封面生成任务不存在")
	}
	metadata, _ := task["metadata"].(map[string]interface{})
	if metadata == nil || metadata["awaiting_confirmation"] != true {
		return fmt.Errorf("该任务没有待确认的封面")
	}
	data, err := os.ReadFile(fmt.Sprint(metadata["preview_path"]))
	if err != nil {
		return fmt.Errorf("读取封面预览失败: %w", err)
	}
	_ = s.tasks.UpdateStatus(taskID, domain.TaskStatusRunning)
	metadata["awaiting_confirmation"] = false
	updateEmbyTaskStep(s.tasks, taskID, metadata, 3, "success", "用户已确认应用", 55)
	if err = s.uploadImage(server, libraryID, fmt.Sprint(metadata["content_type"]), data); err != nil {
		s.failEmbyTask(taskID, metadata, 4, err)
		return err
	}
	updateEmbyTaskStep(s.tasks, taskID, metadata, 4, "success", "封面已上传至 Emby", 90)
	updateEmbyTaskStep(s.tasks, taskID, metadata, 5, "success", "Emby 已接受并保存主封面", 100)
	metadata["conclusion"] = "媒体库封面已生效"
	_ = s.tasks.UpdateMetadata(taskID, metadata)
	_ = s.tasks.UpdateStatus(taskID, domain.TaskStatusSuccess)
	_ = os.Remove(fmt.Sprint(metadata["preview_path"]))
	return nil
}

// GetCoverPreview 返回有效期内的封面预览。
func (s *EmbyManagementService) GetCoverPreview(taskID string) ([]byte, string, error) {
	task, err := s.tasks.Get(taskID)
	if err != nil || task == nil {
		return nil, "", fmt.Errorf("预览不存在")
	}
	metadata, _ := task["metadata"].(map[string]interface{})
	path := fmt.Sprint(metadata["preview_path"])
	if path == "" {
		return nil, "", fmt.Errorf("预览不存在")
	}
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) > embyPreviewTTL {
		return nil, "", fmt.Errorf("预览已过期")
	}
	data, err := os.ReadFile(path)
	return data, fmt.Sprint(metadata["content_type"]), err
}

func (s *EmbyManagementService) buildCollage(server *domain.EmbyServer, libraryID, title string) ([]byte, string, error) {
	query := url.Values{"ParentId": {libraryID}, "Recursive": {"true"}, "ImageTypes": {"Primary"}, "Limit": {"6"}, "SortBy": {"DateCreated"}, "SortOrder": {"Descending"}}
	var response struct {
		Items []struct {
			ID string `json:"Id"`
		} `json:"Items"`
	}
	if err := s.requestJSON(server, http.MethodGet, "/emby/Items", query, nil, &response); err != nil {
		return nil, "", err
	}
	images := make([]image.Image, 0, 6)
	for _, item := range response.Items {
		resp, err := s.doServerRequest(server, http.MethodGet, "/emby/Items/"+url.PathEscape(item.ID)+"/Images/Primary", url.Values{"maxWidth": {"600"}}, nil, "")
		if err != nil {
			continue
		}
		img, _, decodeErr := image.Decode(resp.Body)
		resp.Body.Close()
		if decodeErr == nil {
			images = append(images, img)
		}
	}
	canvas := image.NewRGBA(image.Rect(0, 0, 1200, 1800))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.RGBA{20, 28, 45, 255}}, image.Point{}, draw.Src)
	for i := 0; i < 6; i++ {
		x := (i % 2) * 600
		y := (i / 2) * 600
		target := image.Rect(x, y, x+600, y+600)
		if i < len(images) {
			drawCover(canvas, target, images[i])
		} else {
			shade := uint8(45 + i*12)
			draw.Draw(canvas, target, &image.Uniform{C: color.RGBA{shade, 70, 100, 255}}, image.Point{}, draw.Src)
		}
	}
	draw.Draw(canvas, image.Rect(0, 1540, 1200, 1800), &image.Uniform{C: color.RGBA{5, 10, 20, 210}}, image.Point{}, draw.Over)
	d := &font.Drawer{Dst: canvas, Src: image.White, Face: loadCoverFont(), Dot: fixed.P(54, 1670)}
	d.DrawString(strings.TrimSpace(title))
	var output bytes.Buffer
	if err := jpeg.Encode(&output, canvas, &jpeg.Options{Quality: 90}); err != nil {
		return nil, "", err
	}
	return output.Bytes(), "image/jpeg", nil
}

func loadCoverFont() font.Face {
	paths := []string{`C:\Windows\Fonts\msyh.ttc`, "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc", "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		parsed, err := opentype.Parse(data)
		if err != nil {
			continue
		}
		face, err := opentype.NewFace(parsed, &opentype.FaceOptions{Size: 48, DPI: 72, Hinting: font.HintingFull})
		if err == nil {
			return face
		}
	}
	return basicfont.Face7x13
}

func drawCover(dst draw.Image, target image.Rectangle, src image.Image) {
	b := src.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 {
		return
	}
	for y := target.Min.Y; y < target.Max.Y; y++ {
		for x := target.Min.X; x < target.Max.X; x++ {
			sx := b.Min.X + (x-target.Min.X)*b.Dx()/target.Dx()
			sy := b.Min.Y + (y-target.Min.Y)*b.Dy()/target.Dy()
			dst.Set(x, y, src.At(sx, sy))
		}
	}
}

func (s *EmbyManagementService) generateAIImage(libraryName, description string) ([]byte, string, error) {
	config := s.GetAIConfig()
	secret, _ := s.configs.GetByKey("emby_cover_ai_api_key")
	if secret == nil || strings.TrimSpace(secret.ConfigVal) == "" {
		return nil, "", fmt.Errorf("AI 图片 API Key 未配置")
	}
	prompt := fmt.Sprintf("为名为《%s》的媒体库制作一张电影海报风格的方形封面，无品牌标识，构图清晰。%s", libraryName, description)
	body, _ := json.Marshal(map[string]interface{}{"model": config["model"], "prompt": prompt, "size": "1024x1024", "n": 1})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(config["base_url"], "/")+"/images/generations", bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+secret.ConfigVal)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("调用 AI 图片接口失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, "", fmt.Errorf("AI 图片接口返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var result struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
			URL     string `json:"url"`
		} `json:"data"`
	}
	if err = json.NewDecoder(resp.Body).Decode(&result); err != nil || len(result.Data) == 0 {
		return nil, "", fmt.Errorf("AI 图片接口未返回图片")
	}
	if result.Data[0].B64JSON != "" {
		data, decodeErr := base64.StdEncoding.DecodeString(result.Data[0].B64JSON)
		return data, http.DetectContentType(data), decodeErr
	}
	if result.Data[0].URL == "" {
		return nil, "", fmt.Errorf("AI 图片接口未返回可用图片")
	}
	imageResp, err := s.httpClient.Get(result.Data[0].URL)
	if err != nil {
		return nil, "", err
	}
	defer imageResp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(imageResp.Body, 20<<20))
	return data, http.DetectContentType(data), err
}

func (s *EmbyManagementService) uploadImage(server *domain.EmbyServer, libraryID, contentType string, data []byte) error {
	resp, err := s.doServerRequest(server, http.MethodPost, "/emby/Items/"+url.PathEscape(libraryID)+"/Images/Primary", nil, bytes.NewReader(data), contentType)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}

func (s *EmbyManagementService) savePreview(taskID string, data []byte) (string, error) {
	if err := os.MkdirAll(s.previewDir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(s.previewDir, taskID+".image")
	return path, os.WriteFile(path, data, 0o600)
}
