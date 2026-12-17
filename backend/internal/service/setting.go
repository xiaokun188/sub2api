package service

import "time"

const SettingKeyAdminAccountUpstreamAPIs = "admin_account_upstream_apis"

type Setting struct {
	ID        int64
	Key       string
	Value     string
	UpdatedAt time.Time
}

type AdminAccountUpstreamAPI struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
}
