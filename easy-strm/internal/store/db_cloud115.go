package store

import (
	"database/sql"
	pkglogger "easy-strm/internal/pkg/logger"
	"fmt"
)

func GetCloud115ByID(id int) (*Cloud115, error) {
	return getCloud115ByID(db, id)
}

// GetCloud115ByIDForPlayback 同 GetCloud115ByID，走播放专用连接池（查询本身不变，不增加往返）。
func GetCloud115ByIDForPlayback(id int) (*Cloud115, error) {
	return getCloud115ByID(PlaybackDB(), id)
}

func getCloud115ByID(database *sql.DB, id int) (*Cloud115, error) {
	pkglogger.Debug("Getting cloud_115 by ID: %d", id)
	cloud115 := &Cloud115{}
	err := database.QueryRow(`SELECT id, name, cookie, COALESCE(cookie_source, ''), refresh_token, access_token, expires_in,
		COALESCE(transfer_account_id, 0), COALESCE(transfer_directory, ''),
		COALESCE(account_type, 'resource'), COALESCE(quota_used, 0), COALESCE(priority, 5),
		COALESCE(status, 'active'), cooling_start_time,
		COALESCE(transfer_method, ''),
		COALESCE(alist_url, ''), COALESCE(alist_token, ''),
		create_time, update_time FROM t_cloud_115 WHERE id = $1`, id).Scan(
		&cloud115.ID, &cloud115.Name, &cloud115.Cookie, &cloud115.CookieSource, &cloud115.RefreshToken,
		&cloud115.AccessToken, &cloud115.ExpiresIn, &cloud115.TransferAccountID,
		&cloud115.TransferDirectory, &cloud115.AccountType, &cloud115.QuotaUsed,
		&cloud115.Priority, &cloud115.Status, &cloud115.CoolingStartTime,
		&cloud115.TransferMethod, &cloud115.AlistUrl, &cloud115.AlistToken,
		&cloud115.CreateTime, &cloud115.UpdateTime)
	if err != nil {
		pkglogger.Error("Failed to get cloud_115 by ID %d: %v", id, err)
		return nil, err
	}
	pkglogger.Debug("Found cloud_115 by ID %d", id)
	return cloud115, nil
}

// GetCloud115ByName 根据名称获取115云账号

func GetCloud115ByName(name string) (*Cloud115, error) {
	pkglogger.Debug("Getting cloud_115 by name")
	cloud115 := &Cloud115{}
	err := db.QueryRow(`SELECT id, name, cookie, COALESCE(cookie_source, ''), refresh_token, access_token, expires_in,
		COALESCE(transfer_account_id, 0), COALESCE(transfer_directory, ''),
		COALESCE(account_type, 'resource'), COALESCE(quota_used, 0), COALESCE(priority, 5),
		COALESCE(status, 'active'), cooling_start_time,
		COALESCE(transfer_method, ''),
		COALESCE(alist_url, ''), COALESCE(alist_token, ''),
		create_time, update_time FROM t_cloud_115 WHERE name = $1`, name).Scan(
		&cloud115.ID, &cloud115.Name, &cloud115.Cookie, &cloud115.CookieSource, &cloud115.RefreshToken,
		&cloud115.AccessToken, &cloud115.ExpiresIn, &cloud115.TransferAccountID,
		&cloud115.TransferDirectory, &cloud115.AccountType, &cloud115.QuotaUsed,
		&cloud115.Priority, &cloud115.Status, &cloud115.CoolingStartTime,
		&cloud115.TransferMethod, &cloud115.AlistUrl, &cloud115.AlistToken,
		&cloud115.CreateTime, &cloud115.UpdateTime)
	if err != nil {
		pkglogger.Debug("Cloud_115 not found by name")
		return nil, err
	}
	pkglogger.Debug("Found cloud_115: ID %d", cloud115.ID)
	return cloud115, nil
}

// GetAllCloud115 获取所有115云账号

func GetAllCloud115(sortField, sortOrder string) ([]*Cloud115, error) {
	pkglogger.Debug("Getting all cloud_115 accounts with sort: %s %s", sortField, sortOrder)

	if sortField == "" {
		sortField = "id"
	}
	if sortOrder == "" {
		sortOrder = "asc"
	}

	query := fmt.Sprintf(`SELECT id, name, cookie, COALESCE(cookie_source, ''), refresh_token, access_token, expires_in,
		COALESCE(transfer_account_id, 0), COALESCE(transfer_directory, ''),
		COALESCE(account_type, 'resource'), COALESCE(quota_used, 0), COALESCE(priority, 5),
		COALESCE(status, 'active'), cooling_start_time,
		COALESCE(transfer_method, ''),
		COALESCE(alist_url, ''), COALESCE(alist_token, ''),
		create_time, update_time FROM t_cloud_115 ORDER BY %s %s`, sortField, sortOrder)
	rows, err := db.Query(query)
	if err != nil {
		pkglogger.Error("Failed to get all cloud_115 accounts: %v", err)
		return nil, err
	}
	defer rows.Close()

	var cloud115List []*Cloud115
	for rows.Next() {
		cloud115 := &Cloud115{}
		err := rows.Scan(&cloud115.ID, &cloud115.Name, &cloud115.Cookie, &cloud115.CookieSource, &cloud115.RefreshToken,
			&cloud115.AccessToken, &cloud115.ExpiresIn, &cloud115.TransferAccountID,
			&cloud115.TransferDirectory, &cloud115.AccountType, &cloud115.QuotaUsed,
			&cloud115.Priority, &cloud115.Status, &cloud115.CoolingStartTime,
			&cloud115.TransferMethod, &cloud115.AlistUrl, &cloud115.AlistToken,
			&cloud115.CreateTime, &cloud115.UpdateTime)
		if err != nil {
			pkglogger.Error("Failed to scan cloud_115 row: %v", err)
			return nil, err
		}
		cloud115List = append(cloud115List, cloud115)
	}

	if err = rows.Err(); err != nil {
		pkglogger.Error("Error iterating cloud_115 rows: %v", err)
		return nil, err
	}

	pkglogger.Debug("Found %d cloud_115 accounts", len(cloud115List))
	return cloud115List, nil
}

// CreateCloud115 创建115云账号

func CreateCloud115(name, cookie, cookieSource, refreshToken, accessToken string, expiresIn, transferAccountID int, transferDirectory string, accountType string, priority int, transferMethod string, alistUrl string, alistToken string) (*Cloud115, error) {
	pkglogger.Debug("Creating new cloud_115 account")
	if accountType == "" {
		accountType = "resource"
	}
	if priority == 0 {
		priority = 5
	}
	if transferMethod == "" {
		transferMethod = "115driver"
	}
	cloud115 := &Cloud115{}
	err := db.QueryRow(
		`INSERT INTO t_cloud_115 (name, cookie, cookie_source, refresh_token, access_token, expires_in, transfer_account_id, transfer_directory, account_type, priority, status, transfer_method, alist_url, alist_token)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'active', $11, $12, $13)
		RETURNING id, name, cookie, COALESCE(cookie_source, ''), refresh_token, access_token, expires_in,
		COALESCE(transfer_account_id, 0), COALESCE(transfer_directory, ''),
		COALESCE(account_type, 'resource'), COALESCE(quota_used, 0), COALESCE(priority, 5),
		COALESCE(status, 'active'), cooling_start_time, COALESCE(transfer_method, ''),
		COALESCE(alist_url, ''), COALESCE(alist_token, ''),
		create_time, update_time`,
		name, cookie, cookieSource, refreshToken, accessToken, expiresIn, transferAccountID, transferDirectory, accountType, priority, transferMethod, alistUrl, alistToken,
	).Scan(&cloud115.ID, &cloud115.Name, &cloud115.Cookie, &cloud115.CookieSource, &cloud115.RefreshToken, &cloud115.AccessToken, &cloud115.ExpiresIn, &cloud115.TransferAccountID, &cloud115.TransferDirectory, &cloud115.AccountType, &cloud115.QuotaUsed, &cloud115.Priority, &cloud115.Status, &cloud115.CoolingStartTime, &cloud115.TransferMethod, &cloud115.AlistUrl, &cloud115.AlistToken, &cloud115.CreateTime, &cloud115.UpdateTime)
	if err != nil {
		pkglogger.Error("Failed to create cloud_115 account: error_type=%T", err)
		return nil, err
	}
	pkglogger.Info("Created new cloud_115 account (ID: %d)", cloud115.ID)
	return cloud115, nil
}

// UpdateCloud115 更新115云账号

func UpdateCloud115(id int, name, cookie, cookieSource, refreshToken, accessToken string, expiresIn, transferAccountID int, transferDirectory string, accountType string, priority int, status string, transferMethod string, alistUrl string, alistToken string) (*Cloud115, error) {
	pkglogger.Debug("Updating cloud_115 account with ID: %d", id)
	cloud115 := &Cloud115{}
	err := db.QueryRow(
		`UPDATE t_cloud_115 SET name = $1, cookie = $2, cookie_source = $3, refresh_token = $4, access_token = $5, expires_in = $6, transfer_account_id = $7, transfer_directory = $8, account_type = $9, priority = $10, status = $11, transfer_method = $12, alist_url = $13, alist_token = $14 WHERE id = $15
		RETURNING id, name, cookie, COALESCE(cookie_source, ''), refresh_token, access_token, expires_in,
		COALESCE(transfer_account_id, 0), COALESCE(transfer_directory, ''),
		COALESCE(account_type, 'resource'), COALESCE(quota_used, 0), COALESCE(priority, 5),
		COALESCE(status, 'active'), cooling_start_time, COALESCE(transfer_method, ''),
		COALESCE(alist_url, ''), COALESCE(alist_token, ''),
		create_time, update_time`,
		name, cookie, cookieSource, refreshToken, accessToken, expiresIn, transferAccountID, transferDirectory, accountType, priority, status, transferMethod, alistUrl, alistToken, id,
	).Scan(&cloud115.ID, &cloud115.Name, &cloud115.Cookie, &cloud115.CookieSource, &cloud115.RefreshToken, &cloud115.AccessToken, &cloud115.ExpiresIn, &cloud115.TransferAccountID, &cloud115.TransferDirectory, &cloud115.AccountType, &cloud115.QuotaUsed, &cloud115.Priority, &cloud115.Status, &cloud115.CoolingStartTime, &cloud115.TransferMethod, &cloud115.AlistUrl, &cloud115.AlistToken, &cloud115.CreateTime, &cloud115.UpdateTime)
	if err != nil {
		pkglogger.Error("Failed to update cloud_115 account with ID %d: %v", id, err)
		return nil, err
	}
	pkglogger.Info("Updated cloud_115 account (ID: %d)", cloud115.ID)
	return cloud115, nil
}

// DeleteCloud115 删除115云账号

func DeleteCloud115(id int) error {
	pkglogger.Debug("Deleting cloud_115 account with ID: %d", id)
	result, err := db.Exec("DELETE FROM t_cloud_115 WHERE id = $1", id)
	if err != nil {
		pkglogger.Error("Failed to delete cloud_115 account with ID %d: %v", id, err)
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		pkglogger.Error("Failed to get rows affected for delete operation: %v", err)
		return err
	}

	if rowsAffected == 0 {
		pkglogger.Debug("No cloud_115 account found with ID %d for deletion", id)
		return fmt.Errorf("no cloud_115 account found with ID %d", id)
	}

	pkglogger.Info("Deleted cloud_115 account with ID: %d", id)
	return nil
}
