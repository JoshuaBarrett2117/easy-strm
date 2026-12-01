package service

import (
	"bytes"
	"fmt"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"strings"

	"easy-strm/internal/domain"

	_ "golang.org/x/image/webp"
)

// CheckServerConnection 检查指定实例连接。
func (s *EmbyManagementService) CheckServerConnection(id int) (*EmbySystemInfo, error) {
	server, err := s.requireServer(id)
	if err != nil {
		return nil, err
	}
	var info EmbySystemInfo
	if err = s.requestJSON(server, http.MethodGet, "/emby/System/Info", nil, nil, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// ListUsers 获取 Emby 用户列表。
func (s *EmbyManagementService) ListUsers(serverID int) ([]domain.EmbyUser, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return nil, err
	}
	users := make([]domain.EmbyUser, 0)
	if err = s.requestJSON(server, http.MethodGet, "/emby/Users", nil, nil, &users); err != nil {
		return nil, err
	}
	return users, nil
}

// CreateUser 新增用户并记录任务。
func (s *EmbyManagementService) CreateUser(serverID int, name, password string) (string, domain.EmbyUser, error) {
	var created domain.EmbyUser
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", created, err
	}
	if strings.TrimSpace(name) == "" {
		return "", created, fmt.Errorf("用户名不能为空")
	}
	taskID, err := s.runShortTask(domain.TaskTypeEmbyUser, "新增 Emby 用户", taskMetadata(server, "create_user", name), func() error {
		if requestErr := s.requestJSON(server, http.MethodPost, "/emby/Users/New", nil, map[string]string{"Name": strings.TrimSpace(name)}, &created); requestErr != nil {
			return requestErr
		}
		if password != "" {
			return s.setUserPassword(server, created.ID, password, false)
		}
		return nil
	})
	return taskID, created, err
}

// UpdateUser 更新用户名和常用权限。
func (s *EmbyManagementService) UpdateUser(serverID int, userID, name string, policy *domain.EmbyUserPolicy) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	return s.runShortTask(domain.TaskTypeEmbyUser, "修改 Emby 用户", taskMetadata(server, "update_user", userID), func() error {
		var normalized domain.EmbyUserPolicy
		if policy != nil {
			var policyErr error
			normalized, policyErr = s.normalizeUserPolicy(server, *policy)
			if policyErr != nil {
				return policyErr
			}
		}
		var user map[string]interface{}
		if requestErr := s.requestJSON(server, http.MethodGet, "/emby/Users/"+url.PathEscape(userID), nil, nil, &user); requestErr != nil {
			return requestErr
		}
		if strings.TrimSpace(name) != "" {
			user["Name"] = strings.TrimSpace(name)
			if requestErr := s.requestJSON(server, http.MethodPost, "/emby/Users/"+url.PathEscape(userID), nil, user, nil); requestErr != nil {
				return requestErr
			}
		}
		if policy != nil {
			return s.saveUserPolicy(server, userID, user, normalized)
		}
		return nil
	})
}

// SetUserPassword 设置或重置用户密码。
func (s *EmbyManagementService) SetUserPassword(serverID int, userID, password string, reset bool) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	return s.runShortTask(domain.TaskTypeEmbyUser, "修改 Emby 用户密码", taskMetadata(server, "set_password", userID), func() error { return s.setUserPassword(server, userID, password, reset) })
}

func (s *EmbyManagementService) setUserPassword(server *domain.EmbyServer, userID, password string, reset bool) error {
	return s.requestJSON(server, http.MethodPost, "/emby/Users/"+url.PathEscape(userID)+"/Password", nil, map[string]interface{}{"Id": userID, "NewPw": password, "ResetPassword": reset}, nil)
}

// DeleteUser 删除 Emby 用户。
func (s *EmbyManagementService) DeleteUser(serverID int, userID string) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	return s.runShortTask(domain.TaskTypeEmbyUser, "删除 Emby 用户", taskMetadata(server, "delete_user", userID), func() error {
		return s.requestJSON(server, http.MethodDelete, "/emby/Users/"+url.PathEscape(userID), nil, nil, nil)
	})
}

// UploadUserAvatar 更新 Emby 用户头像并记录任务。
func (s *EmbyManagementService) UploadUserAvatar(serverID int, userID, contentType string, data []byte) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	if !isSupportedImage(contentType) {
		return "", fmt.Errorf("仅支持 JPG、PNG 或 WebP 图片")
	}
	return s.runShortTask(domain.TaskTypeEmbyUser, "修改 Emby 用户头像", taskMetadata(server, "upload_user_avatar", userID), func() error {
		resp, requestErr := s.doServerRequest(server, http.MethodPost, "/emby/Users/"+url.PathEscape(userID)+"/Images/Primary", nil, bytes.NewReader(data), contentType)
		if requestErr != nil {
			return requestErr
		}
		resp.Body.Close()
		return nil
	})
}

// GetUserAvatar 读取 Emby 用户头像，避免前端直接访问 Emby 或接触 API Key。
func (s *EmbyManagementService) GetUserAvatar(serverID int, userID string) ([]byte, string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return nil, "", err
	}
	resp, err := s.doServerRequest(server, http.MethodGet, "/emby/Users/"+url.PathEscape(userID)+"/Images/Primary", url.Values{"maxWidth": {"160"}}, nil, "")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, "", err
	}
	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	return data, contentType, nil
}
