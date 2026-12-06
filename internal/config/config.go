package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// DefaultUpdateRepo is the public GitHub repository hosting token-free online updates.
const DefaultUpdateRepo = "qianshou330-cyber/contract-order-checker"

// Config holds all customizable automation, filtering, value-added audit, and online-update rules.
// NOTE: TargetURL intentionally defaults to empty in the public codebase so no private host
// is ever hardcoded; users configure it once in config.json (preserved across online updates).
type Config struct {
	TargetURL            string   `json:"target_url"`
	ScrapeMode           string   `json:"scrape_mode"` // "pagination" (pure pagination; auto-migrated from legacy "export_first")
	AutoScrapeAfterLogin bool     `json:"auto_scrape_after_login"`
	TopMenuText          string   `json:"top_menu_text"`
	SideMenuText         string   `json:"side_menu_text"`
	RefreshButtonText    string   `json:"refresh_button_text"`
	ThisMonthButtonText  string   `json:"this_month_button_text"`
	LastMonthButtonText  string   `json:"last_month_button_text"`
	TodayButtonTexts     []string `json:"today_button_texts"`
	TargetEndTimes       []string `json:"target_end_times"`
	ExcludedProducts     []string `json:"excluded_products"`
	DefaultMaxCount      int      `json:"default_max_count"`
	AutoMaximizePageSize bool     `json:"auto_maximize_page_size"`
	MaxPagesPerMonth     int      `json:"max_pages_per_month"`
	PageWaitMs           int      `json:"page_wait_ms"`
	BrowserPath          string   `json:"browser_path"`
	AccountColumns       []string `json:"account_columns"`
	ProductColumns       []string `json:"product_columns"`
	EndTimeColumns       []string `json:"end_time_columns"`
	AmountColumns        []string `json:"amount_columns"`
	OrderIDColumns       []string `json:"order_id_columns"`
	ValueAddedEndMinutes []string `json:"value_added_end_minutes"`
	CustomHolidays       []string `json:"custom_holidays"`
	UpdateRepo           string   `json:"update_repo"`
	AutoCheckUpdate      bool     `json:"auto_check_update"`
	UpdateMirrors        []string `json:"update_mirrors"`
}

// Default returns the default sanitized configuration for RuoYi-Vue / ElementUI and general admin backends.
func Default() Config {
	return Config{
		TargetURL:            "",
		ScrapeMode:           "pagination",
		AutoScrapeAfterLogin: false,
		TopMenuText:          "秒级合约管理",
		SideMenuText:         "期货产品订单结算",
		RefreshButtonText:    "刷新",
		ThisMonthButtonText:  "本月",
		LastMonthButtonText:  "上月",
		TodayButtonTexts:     []string{"今日", "今天", "当日", "当天"},
		TargetEndTimes:       []string{"13:10:15", "19:10:15"},
		ExcludedProducts:     []string{"BTC", "ETH", "DOGE"},
		DefaultMaxCount:      10,
		AutoMaximizePageSize: true,
		MaxPagesPerMonth:     2000,
		PageWaitMs:           500,
		BrowserPath:          "",
		AccountColumns:       []string{"会员账号", "用户账号", "账号", "手机号", "会员手机", "用户名", "会员"},
		ProductColumns:       []string{"产品名称", "产品", "品种", "交易品种", "合约名称", "合约", "币种", "商品名称"},
		EndTimeColumns:       []string{"结束时间", "结算时间", "平仓时间", "到期时间"},
		AmountColumns:        []string{"交易金额", "下单金额", "交易额", "金额"},
		OrderIDColumns:       []string{"订单号", "订单编号", "订单ID", "单号", "流水号"},
		ValueAddedEndMinutes: []string{"20:05", "21:05"},
		CustomHolidays:       []string{},
		UpdateRepo:           DefaultUpdateRepo,
		AutoCheckUpdate:      true,
		UpdateMirrors:        []string{"", "https://ghfast.top/", "https://gh-proxy.com/"},
	}
}

// Normalize fills any missing or invalid fields with sensible defaults and migrates legacy export_first to pagination.
func (c *Config) Normalize() {
	def := Default()
	c.TargetURL = strings.TrimSpace(c.TargetURL)
	// Always use pure pagination in v2.2+ (no automated Export button clicks)
	c.ScrapeMode = "pagination"

	if strings.TrimSpace(c.TopMenuText) == "" {
		c.TopMenuText = def.TopMenuText
	}
	if strings.TrimSpace(c.SideMenuText) == "" {
		c.SideMenuText = def.SideMenuText
	}
	if strings.TrimSpace(c.RefreshButtonText) == "" {
		c.RefreshButtonText = def.RefreshButtonText
	}
	if strings.TrimSpace(c.ThisMonthButtonText) == "" {
		c.ThisMonthButtonText = def.ThisMonthButtonText
	}
	if strings.TrimSpace(c.LastMonthButtonText) == "" {
		c.LastMonthButtonText = def.LastMonthButtonText
	}
	c.TodayButtonTexts = cleanStringSlice(c.TodayButtonTexts)
	if len(c.TodayButtonTexts) == 0 {
		c.TodayButtonTexts = def.TodayButtonTexts
	}
	c.TargetEndTimes = cleanStringSlice(c.TargetEndTimes)
	if len(c.TargetEndTimes) == 0 {
		c.TargetEndTimes = def.TargetEndTimes
	}
	c.ExcludedProducts = cleanStringSlice(c.ExcludedProducts)
	if c.DefaultMaxCount <= 0 {
		c.DefaultMaxCount = def.DefaultMaxCount
	}
	if c.MaxPagesPerMonth <= 0 {
		c.MaxPagesPerMonth = def.MaxPagesPerMonth
	}
	if c.PageWaitMs < 100 {
		c.PageWaitMs = def.PageWaitMs
	}
	if len(c.AccountColumns) == 0 {
		c.AccountColumns = def.AccountColumns
	}
	if len(c.ProductColumns) == 0 {
		c.ProductColumns = def.ProductColumns
	}
	if len(c.EndTimeColumns) == 0 {
		c.EndTimeColumns = def.EndTimeColumns
	}
	if len(c.AmountColumns) == 0 {
		c.AmountColumns = def.AmountColumns
	}
	if len(c.OrderIDColumns) == 0 {
		c.OrderIDColumns = def.OrderIDColumns
	}
	c.ValueAddedEndMinutes = cleanStringSlice(c.ValueAddedEndMinutes)
	if len(c.ValueAddedEndMinutes) == 0 {
		c.ValueAddedEndMinutes = def.ValueAddedEndMinutes
	}
	c.CustomHolidays = cleanStringSlice(c.CustomHolidays)
	c.UpdateRepo = strings.TrimSpace(c.UpdateRepo)
	if c.UpdateRepo == "" {
		c.UpdateRepo = def.UpdateRepo
	}
	if len(c.UpdateMirrors) == 0 {
		c.UpdateMirrors = def.UpdateMirrors
	}
}

func cleanStringSlice(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool)
	for _, s := range items {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// DefaultConfigPath resolves config.json next to the running executable.
func DefaultConfigPath() string {
	exe, err := os.Executable()
	if err == nil && exe != "" {
		dir := filepath.Dir(exe)
		return filepath.Join(dir, "config.json")
	}
	return "config.json"
}

// Load reads config from disk or writes defaults if it does not yet exist.
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			_ = Save(path, cfg)
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default(), err
	}
	cfg.Normalize()
	return cfg, nil
}

// Save writes formatted JSON config to path.
func Save(path string, cfg Config) error {
	cfg.Normalize()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	return os.WriteFile(path, data, 0o644)
}
