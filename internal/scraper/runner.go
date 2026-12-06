package scraper

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"contract-order-checker/internal/analyzer"
	"contract-order-checker/internal/cdp"
	"contract-order-checker/internal/config"
	"contract-order-checker/internal/parser"
)

// Stage identifies the current automation step for UI display.
type Stage string

const (
	StageIdle               Stage = "idle"
	StageLaunching          Stage = "launching"
	StageWaitingLogin       Stage = "waiting_login"
	StageLoggedInReady      Stage = "logged_in_ready"
	StageNavigating         Stage = "navigating"
	StageScrapingThisMonth  Stage = "scraping_this_month"
	StageScrapingLastMonth  Stage = "scraping_last_month"
	StageScrapingValueAdded Stage = "scraping_value_added"
	StageCompleted          Stage = "completed"
	StageError              Stage = "error"
)

// StatusSnapshot is sent to the desktop UI via SSE / REST.
type StatusSnapshot struct {
	Stage             Stage                     `json:"stage"`
	Message           string                    `json:"message"`
	ProgressText      string                    `json:"progress_text"`
	BrowserConnected  bool                      `json:"browser_connected"`
	PopupVersion      int                       `json:"popup_version"`
	ActiveTabHint     string                    `json:"active_tab_hint,omitempty"` // "checker" | "valueAdded"
	LastError         string                    `json:"last_error,omitempty"`
	Logs              []LogEntry                `json:"logs"`
	HasDataset        bool                      `json:"has_dataset"`
	HasRawRows        bool                      `json:"has_raw_rows"`
	DatasetSummary    *DatasetSummaryPayload    `json:"dataset_summary,omitempty"`
	ValueAddedSummary *ValueAddedSummaryPayload `json:"value_added_summary,omitempty"`
}

// DatasetSummaryPayload provides lightweight stats for regular monthly follow-count checking.
type DatasetSummaryPayload struct {
	ScrapedAt             string   `json:"scraped_at"`
	ThisMonthSource       string   `json:"this_month_source"`
	LastMonthSource       string   `json:"last_month_source"`
	ThisMonthPages        int      `json:"this_month_pages"`
	LastMonthPages        int      `json:"last_month_pages"`
	ThisMonthRawRows      int      `json:"this_month_raw_rows"`
	LastMonthRawRows      int      `json:"last_month_raw_rows"`
	TotalRawRows          int      `json:"total_raw_rows"`
	ExcludedProductRows   int      `json:"excluded_product_rows"`
	ExcludedProductsFound []string `json:"excluded_products_found"`
	ExcludedTimeRows      int      `json:"excluded_time_rows"`
	ThisMonthValidRows    int      `json:"this_month_valid_rows"`
	LastMonthValidRows    int      `json:"last_month_valid_rows"`
	TotalValidRows        int      `json:"total_valid_rows"`
	UniqueMembers         int      `json:"unique_members"`
	ValidProductsFound    []string `json:"valid_products_found"`
}

// ValueAddedSummaryPayload summarizes today's (or selected date's) 20:05 & 21:05 value-added orders.
type ValueAddedSummaryPayload struct {
	ScrapedAt       string                   `json:"scraped_at"`
	TargetDate      string                   `json:"target_date"`
	DateInfo        analyzer.DateHolidayInfo `json:"date_info"`
	PagesScraped    int                      `json:"pages_scraped"`
	TodayRowsCount  int                      `json:"today_rows_count"`
	MatchedOrders   int                      `json:"matched_orders"`
	UniqueMembers   int                      `json:"unique_members"`
	TotalAmountText string                   `json:"total_amount_text"`
	Slot2005Orders  int                      `json:"slot_2005_orders"`
	Slot2005Amount  string                   `json:"slot_2005_amount"`
	Slot2105Orders  int                      `json:"slot_2105_orders"`
	Slot2105Amount  string                   `json:"slot_2105_amount"`
}

// ImportedFile represents a locally uploaded Excel/CSV report for direct analysis.
type ImportedFile struct {
	Name string
	Data []byte
}

// LogEntry is a timestamped step log line displayed in the UI.
type LogEntry struct {
	Time    string `json:"time"`
	Level   string `json:"level"` // "info" | "ok" | "warn" | "error"
	Message string `json:"message"`
}

type clickResult struct {
	Clicked     bool   `json:"clicked"`
	MatchedText string `json:"matchedText"`
	Tag         string `json:"tag"`
	Cls         string `json:"cls"`
	Score       int    `json:"score"`
	Reason      string `json:"reason"`
}

type loginCheckResult struct {
	VisibleFrame     bool   `json:"visibleFrame"`
	LoggedIn         bool   `json:"loggedIn"`
	HasPasswordInput bool   `json:"hasPasswordInput"`
	FoundTop         bool   `json:"foundTop"`
	FoundSide        bool   `json:"foundSide"`
	URL              string `json:"url"`
}

type paginationInfo struct {
	CurrentPage int  `json:"currentPage"`
	TotalPages  int  `json:"totalPages"`
	TotalItems  int  `json:"totalItems"`
	HasNext     bool `json:"hasNext"`
	HasPrev     bool `json:"hasPrev"`
	Found       bool `json:"found"`
}

type tableExtractResult struct {
	FoundTable      bool           `json:"foundTable"`
	Framework       string         `json:"framework"`
	Headers         []string       `json:"headers"`
	ColMap          map[string]int `json:"colMap"`
	Rows            []extractedRow `json:"rows"`
	PageFingerprint string         `json:"pageFingerprint"`
	Pagination      paginationInfo `json:"pagination"`
	Reason          string         `json:"reason"`
}

type extractedRow struct {
	Account string `json:"account"`
	Product string `json:"product"`
	EndTime string `json:"end_time"`
	Amount  string `json:"amount"`
	OrderID string `json:"order_id"`
}

type pageSizeResult struct {
	Changed  bool   `json:"changed"`
	Selected string `json:"selected"`
	Size     int    `json:"size"`
	Current  string `json:"current"`
	Reason   string `json:"reason"`
}

// Runner orchestrates browser login waiting, menu navigation, pure-pagination scraping,
// regular monthly order counting, and today-only value-added stealer auditing.
type Runner struct {
	mu              sync.RWMutex
	cfg             config.Config
	client          *cdp.Client
	stage           Stage
	message         string
	progressText    string
	lastError       string
	logs            []LogEntry
	dataset         analyzer.ScrapeDataset
	hasDataset      bool
	rawRows         []analyzer.RawOrderRow
	rawScrapedAt    time.Time
	vaTargetDate    string
	vaPagesScraped  int
	thisMonthSource string
	lastMonthSource string
	activeTabHint   string
	popupVersion    int
	scraping        bool

	onUpdate   func(StatusSnapshot)
	onLoggedIn func()
	onComplete func()
}

// NewRunner constructs a Runner with initial configuration and callbacks.
func NewRunner(cfg config.Config, onUpdate func(StatusSnapshot), onComplete func()) *Runner {
	cfg.Normalize()
	return &Runner{
		cfg:          cfg,
		stage:        StageIdle,
		message:      "等待启动浏览器...",
		vaTargetDate: time.Now().Format("2006-01-02"),
		logs:         make([]LogEntry, 0, 64),
		onUpdate:     onUpdate,
		onComplete:   onComplete,
	}
}

// SetOnLoggedIn registers an optional callback invoked once manual login succeeds and enters StageLoggedInReady.
func (r *Runner) SetOnLoggedIn(fn func()) {
	r.mu.Lock()
	r.onLoggedIn = fn
	r.mu.Unlock()
}

// UpdateConfig replaces the active rules configuration.
func (r *Runner) UpdateConfig(cfg config.Config) {
	cfg.Normalize()
	r.mu.Lock()
	r.cfg = cfg
	r.mu.Unlock()
}

// Config returns a copy of the current configuration.
func (r *Runner) Config() config.Config {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

// AttachClient binds a live CDP client to the runner.
func (r *Runner) AttachClient(c *cdp.Client) {
	r.mu.Lock()
	r.client = c
	r.mu.Unlock()
	r.emitUpdate()
}

// Dataset returns the latest scraped and aggregated regular dataset.
func (r *Runner) Dataset() (analyzer.ScrapeDataset, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.dataset, r.hasDataset
}

// ValueAddedDataset computes the value-added order dataset for targetDate from cached raw rows.
func (r *Runner) ValueAddedDataset(targetDate string, allowNonHoliday bool) (analyzer.ValueAddedDataset, bool) {
	r.mu.RLock()
	rows := r.rawRows
	cfg := r.cfg
	defDate := r.vaTargetDate
	r.mu.RUnlock()

	if len(rows) == 0 {
		return analyzer.ValueAddedDataset{}, false
	}
	if strings.TrimSpace(targetDate) == "" {
		targetDate = defDate
	}
	return analyzer.FilterValueAddedOrders(rows, targetDate, cfg, allowNonHoliday), true
}

// Snapshot returns the current status snapshot for the UI.
func (r *Runner) Snapshot() StatusSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.snapshotLocked()
}

func (r *Runner) snapshotLocked() StatusSnapshot {
	logsCopy := make([]LogEntry, len(r.logs))
	copy(logsCopy, r.logs)
	snap := StatusSnapshot{
		Stage:            r.stage,
		Message:          r.message,
		ProgressText:     r.progressText,
		BrowserConnected: r.client != nil,
		PopupVersion:     r.popupVersion,
		ActiveTabHint:    r.activeTabHint,
		LastError:        r.lastError,
		Logs:             logsCopy,
		HasDataset:       r.hasDataset,
		HasRawRows:       len(r.rawRows) > 0,
	}
	if r.hasDataset {
		snap.DatasetSummary = &DatasetSummaryPayload{
			ScrapedAt:             r.dataset.ScrapedAt.Format("2006-01-02 15:04:05"),
			ThisMonthSource:       r.thisMonthSource,
			LastMonthSource:       r.lastMonthSource,
			ThisMonthPages:        r.dataset.ThisMonthPages,
			LastMonthPages:        r.dataset.LastMonthPages,
			ThisMonthRawRows:      r.dataset.ThisMonthRawRows,
			LastMonthRawRows:      r.dataset.LastMonthRawRows,
			TotalRawRows:          r.dataset.TotalRawRows,
			ExcludedProductRows:   r.dataset.ExcludedProductRows,
			ExcludedProductsFound: r.dataset.ExcludedProductsFound,
			ExcludedTimeRows:      r.dataset.ExcludedTimeRows,
			ThisMonthValidRows:    r.dataset.ThisMonthValidRows,
			LastMonthValidRows:    r.dataset.LastMonthValidRows,
			TotalValidRows:        r.dataset.TotalValidRows,
			UniqueMembers:         r.dataset.UniqueMembers,
			ValidProductsFound:    r.dataset.ValidProductsFound,
		}
	}
	if len(r.rawRows) > 0 {
		targetDate := r.vaTargetDate
		if targetDate == "" {
			targetDate = time.Now().Format("2006-01-02")
		}
		va := analyzer.FilterValueAddedOrders(r.rawRows, targetDate, r.cfg, false)
		scrapedStr := r.rawScrapedAt.Format("2006-01-02 15:04:05")
		if r.rawScrapedAt.IsZero() {
			scrapedStr = time.Now().Format("2006-01-02 15:04:05")
		}
		snap.ValueAddedSummary = &ValueAddedSummaryPayload{
			ScrapedAt:       scrapedStr,
			TargetDate:      va.TargetDate,
			DateInfo:        va.DateInfo,
			PagesScraped:    r.vaPagesScraped,
			TodayRowsCount:  va.TodayRowsCount,
			MatchedOrders:   va.MatchedOrders,
			UniqueMembers:   va.UniqueMembers,
			TotalAmountText: va.TotalAmountText,
			Slot2005Orders:  va.Slot2005Orders,
			Slot2005Amount:  analyzer.FormatAmount(va.Slot2005Amount),
			Slot2105Orders:  va.Slot2105Orders,
			Slot2105Amount:  analyzer.FormatAmount(va.Slot2105Amount),
		}
	}
	return snap
}

func (r *Runner) setState(stage Stage, msg, progress string) {
	r.mu.Lock()
	r.stage = stage
	r.message = msg
	r.progressText = progress
	if stage != StageError {
		r.lastError = ""
	}
	snap := r.snapshotLocked()
	r.mu.Unlock()
	if r.onUpdate != nil {
		r.onUpdate(snap)
	}
}

func (r *Runner) addLog(level, msg string) {
	r.mu.Lock()
	r.logs = append(r.logs, LogEntry{
		Time:    time.Now().Format("15:04:05"),
		Level:   level,
		Message: msg,
	})
	if len(r.logs) > 120 {
		r.logs = r.logs[len(r.logs)-120:]
	}
	snap := r.snapshotLocked()
	r.mu.Unlock()
	if r.onUpdate != nil {
		r.onUpdate(snap)
	}
}

func (r *Runner) emitUpdate() {
	if r.onUpdate != nil {
		r.onUpdate(r.Snapshot())
	}
}

func (r *Runner) getClient() (*cdp.Client, error) {
	r.mu.RLock()
	c := r.client
	r.mu.RUnlock()
	if c == nil {
		return nil, errors.New("尚未连接到浏览器，请先等待浏览器打开或点击「打开后台」")
	}
	return c, nil
}

// WaitForLoginAndRun polls until manual login completes (detecting "秒级合约管理").
// By default (AutoScrapeAfterLogin == false), it enters StageLoggedInReady and waits for the user
// to click "💎 采集当天增值订单" or "📋 采集本月+上月" manually instead of auto-scraping monthly orders.
func (r *Runner) WaitForLoginAndRun(ctx context.Context) error {
	cfg := r.Config()
	r.setState(StageWaitingLogin, "请在打开的浏览器中人工登录后台，登录成功后请按需点击上方「💎 采集当天增值订单」或「📋 采集本月+上月」...", "等待人工登录")
	r.addLog("info", fmt.Sprintf("已打开后台 %s，等待人工完成登录...", cfg.TargetURL))

	ticker := time.NewTicker(1200 * time.Millisecond)
	defer ticker.Stop()

	for {
		c, err := r.getClient()
		if err == nil {
			latestCfg := r.Config()
			if r.checkLoggedIn(ctx, c, latestCfg) {
				if !latestCfg.AutoScrapeAfterLogin {
					r.setState(StageLoggedInReady, "已检测到后台登录成功！请点击上方「💎 采集当天增值订单」或「📋 采集本月+上月」按需开始自动采集。", "等待选择采集任务")
					r.addLog("ok", "✅ 已检测到人工登录成功（已进入待命状态，未自动采集本月/上月数据，请按需点击上方采集按钮）")
					r.mu.RLock()
					cb := r.onLoggedIn
					r.mu.RUnlock()
					if cb != nil {
						cb()
					}
					return nil
				}
				r.addLog("ok", "已检测到人工登录成功（已开启登录后自动采集），1 秒后开始翻页采集本月+上月...")
				select {
				case <-time.After(1 * time.Second):
				case <-ctx.Done():
					return ctx.Err()
				}
				return r.RunScrape(ctx, false)
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (r *Runner) checkLoggedIn(ctx context.Context, c *cdp.Client, cfg config.Config) bool {
	script := buildDetectLoginScript(cfg.TopMenuText, cfg.SideMenuText)
	contexts := r.evalContextIDs(c)
	for _, cid := range contexts {
		evalCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		var res loginCheckResult
		err := c.EvalJSON(evalCtx, cid, script, &res)
		cancel()
		if err == nil && res.VisibleFrame && res.LoggedIn {
			return true
		}
	}
	return false
}

func (r *Runner) checkOnLoginPage(ctx context.Context, c *cdp.Client, cfg config.Config) bool {
	script := buildDetectLoginScript(cfg.TopMenuText, cfg.SideMenuText)
	contexts := r.evalContextIDs(c)
	hasPwd := false
	for _, cid := range contexts {
		evalCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		var res loginCheckResult
		err := c.EvalJSON(evalCtx, cid, script, &res)
		cancel()
		if err != nil || !res.VisibleFrame {
			continue
		}
		if res.LoggedIn {
			return false
		}
		if res.HasPasswordInput {
			hasPwd = true
		}
	}
	return hasPwd
}

// navigateAndRefresh navigates to 期货产品订单结算 (unless fromCurrentPage) and clicks 刷新.
func (r *Runner) navigateAndRefresh(ctx context.Context, c *cdp.Client, cfg config.Config, fromCurrentPage bool) error {
	if !fromCurrentPage {
		if r.checkOnLoginPage(ctx, c, cfg) {
			return errors.New("检测到后台尚未完成登录，请先在打开的浏览器中人工登录，再点击采集按钮")
		}
		r.setState(StageNavigating, fmt.Sprintf("正在点击顶部「%s」...", cfg.TopMenuText), "步骤 1")
		if err := r.clickWithRetry(ctx, c, cfg.TopMenuText, "top", false, 15*time.Second); err != nil {
			return fmt.Errorf("未找到顶部菜单「%s」：%w（可手动点进列表页后使用「从当前页采集」）", cfg.TopMenuText, err)
		}
		r.addLog("ok", fmt.Sprintf("已点击顶部菜单「%s」", cfg.TopMenuText))
		sleepCtx(ctx, 900*time.Millisecond)

		r.setState(StageNavigating, fmt.Sprintf("正在点击左侧「%s」...", cfg.SideMenuText), "步骤 2")
		if err := r.clickWithRetry(ctx, c, cfg.SideMenuText, "sidebar", false, 15*time.Second); err != nil {
			return fmt.Errorf("未找到左侧菜单「%s」：%w（可手动点进列表页后使用「从当前页采集」）", cfg.SideMenuText, err)
		}
		r.addLog("ok", fmt.Sprintf("已点击左侧菜单「%s」", cfg.SideMenuText))
		sleepCtx(ctx, 1200*time.Millisecond)
		r.waitNotLoading(ctx, c, 12*time.Second)
	} else {
		r.setState(StageNavigating, "从当前页面直接开始采集...", "步骤 2")
		r.addLog("info", "已跳过菜单导航，直接从当前页面开始采集")
	}

	if err := r.waitForTable(ctx, c, cfg, 15*time.Second); err != nil {
		return fmt.Errorf("未检测到订单结算表格：%w", err)
	}

	r.setState(StageNavigating, fmt.Sprintf("正在点击「%s」按钮...", cfg.RefreshButtonText), "步骤 3")
	if err := r.clickWithRetry(ctx, c, cfg.RefreshButtonText, "main", true, 5*time.Second); err != nil {
		r.addLog("warn", fmt.Sprintf("未找到独立「%s」按钮（%v），直接继续切换日期筛选", cfg.RefreshButtonText, err))
	} else {
		r.addLog("ok", fmt.Sprintf("已点击「%s」按钮", cfg.RefreshButtonText))
		sleepCtx(ctx, time.Duration(cfg.PageWaitMs)*time.Millisecond)
		r.waitNotLoading(ctx, c, 12*time.Second)
	}

	if cfg.AutoMaximizePageSize {
		r.tryMaximizePageSize(ctx, c, cfg)
	}
	return nil
}

// RunScrape executes the full pure-pagination workflow for regular 本月 + 上月 checking.
func (r *Runner) RunScrape(ctx context.Context, fromCurrentPage bool) error {
	r.mu.Lock()
	if r.scraping {
		r.mu.Unlock()
		return errors.New("当前正在采集中，请等待本次采集完成")
	}
	r.scraping = true
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.scraping = false
		r.mu.Unlock()
	}()

	c, err := r.getClient()
	if err != nil {
		r.fail(err)
		return err
	}
	cfg := r.Config()

	if err := r.navigateAndRefresh(ctx, c, cfg, fromCurrentPage); err != nil {
		r.fail(err)
		return err
	}

	// Step 4: Click 本月 and paginate ALL pages
	r.setState(StageScrapingThisMonth, fmt.Sprintf("正在翻页采集「%s」全部订单...", cfg.ThisMonthButtonText), "步骤 4/5")
	thisRows, thisPages, err := r.scrapeMonthPagination(ctx, c, cfg, cfg.ThisMonthButtonText, StageScrapingThisMonth, "")
	if err != nil {
		r.fail(fmt.Errorf("采集「%s」失败：%w", cfg.ThisMonthButtonText, err))
		return err
	}
	r.addLog("ok", fmt.Sprintf("「%s」翻页采集完成：共 %d 页，原始订单 %d 条", cfg.ThisMonthButtonText, thisPages, len(thisRows)))

	// Step 5: Click 上月 and paginate ALL pages
	r.setState(StageScrapingLastMonth, fmt.Sprintf("正在翻页采集「%s」全部订单...", cfg.LastMonthButtonText), "步骤 5/5")
	lastRows, lastPages, err := r.scrapeMonthPagination(ctx, c, cfg, cfg.LastMonthButtonText, StageScrapingLastMonth, "")
	if err != nil {
		r.fail(fmt.Errorf("采集「%s」失败：%w", cfg.LastMonthButtonText, err))
		return err
	}
	r.addLog("ok", fmt.Sprintf("「%s」翻页采集完成：共 %d 页，原始订单 %d 条", cfg.LastMonthButtonText, lastPages, len(lastRows)))

	allRaw := make([]analyzer.RawOrderRow, 0, len(thisRows)+len(lastRows))
	allRaw = append(allRaw, thisRows...)
	allRaw = append(allRaw, lastRows...)

	r.finalizeDataset(allRaw, cfg, thisPages, lastPages, "翻页抓取", "翻页抓取")
	return nil
}

// RunScrapeTodayValueAdded performs a fast, pure-pagination scrape focused ONLY on targetDate (default: today)
// for the Value-Added Order (20:05 & 21:05) stealer audit, using Today button or Date Early-Stop on 本月.
func (r *Runner) RunScrapeTodayValueAdded(ctx context.Context, fromCurrentPage bool, targetDate string) error {
	r.mu.Lock()
	if r.scraping {
		r.mu.Unlock()
		return errors.New("当前正在采集中，请等待本次采集完成")
	}
	r.scraping = true
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.scraping = false
		r.mu.Unlock()
	}()

	c, err := r.getClient()
	if err != nil {
		r.fail(err)
		return err
	}
	cfg := r.Config()

	targetDate = strings.TrimSpace(targetDate)
	if targetDate == "" {
		targetDate = time.Now().Format("2006-01-02")
	} else if d := analyzer.ExtractDatePart(targetDate); d != "" {
		targetDate = d
	}

	dateInfo := analyzer.CheckValueAddedDate(targetDate, cfg.CustomHolidays)
	r.addLog("info", fmt.Sprintf("💎 开始采集当天增值订单（目标日期：%s）", dateInfo.SummaryText))

	if err := r.navigateAndRefresh(ctx, c, cfg, fromCurrentPage); err != nil {
		r.fail(err)
		return err
	}

	// Fast path 1: try clicking a "今日/今天/当日" shortcut button if one exists on the page
	todayBtnMatched := ""
	beforeTbl, _ := r.extractBestTable(ctx, c, cfg)
	beforeFP := beforeTbl.PageFingerprint
	for _, btnText := range cfg.TodayButtonTexts {
		if err := r.clickWithRetry(ctx, c, btnText, "main", false, 900*time.Millisecond); err == nil {
			todayBtnMatched = btnText
			r.addLog("ok", fmt.Sprintf("已点击页面快捷按钮「%s」，仅抓取当天分页...", btnText))
			r.waitForTableRefresh(ctx, c, cfg, beforeFP, 3500*time.Millisecond)
			r.waitNotLoading(ctx, c, 15*time.Second)
			break
		}
	}

	var rows []analyzer.RawOrderRow
	var pages int
	if todayBtnMatched != "" {
		rows, pages, err = r.paginateCurrentTable(ctx, c, cfg, todayBtnMatched, StageScrapingValueAdded, targetDate)
	} else {
		r.addLog("info", fmt.Sprintf("页面未发现独立「今日」按钮，切换「%s」并启用日期早停（仅翻到 %s 当天即停）...", cfg.ThisMonthButtonText, targetDate))
		rows, pages, err = r.scrapeMonthPagination(ctx, c, cfg, cfg.ThisMonthButtonText, StageScrapingValueAdded, targetDate)
	}
	if err != nil {
		r.fail(fmt.Errorf("采集当天增值订单失败：%w", err))
		return err
	}

	now := time.Now()
	va := analyzer.FilterValueAddedOrders(rows, targetDate, cfg, false)

	r.mu.Lock()
	r.rawRows = rows
	r.rawScrapedAt = now
	r.vaTargetDate = targetDate
	r.vaPagesScraped = pages
	r.activeTabHint = "valueAdded"
	r.popupVersion++
	r.stage = StageCompleted
	r.lastError = ""
	if !dateInfo.Eligible {
		r.message = fmt.Sprintf("已完成 %s 当天扫描（%d 页/%d 条），注意当天为%s（非周末/节假日），如需强制核查可在增值页勾选「允许查非节假日」。",
			targetDate, pages, len(rows), dateInfo.WeekdayName)
	} else {
		r.message = fmt.Sprintf("💎 增值订单采集完成！%s 共命中 20:05/21:05 订单 %d 笔（%d 人，总交易金额 %s），请粘贴白名单核查偷跟！",
			dateInfo.SummaryText, va.MatchedOrders, va.UniqueMembers, va.TotalAmountText)
	}
	r.progressText = fmt.Sprintf("增值订单 %d 笔（%d 人 · 金额 %s）", va.MatchedOrders, va.UniqueMembers, va.TotalAmountText)
	snap := r.snapshotLocked()
	r.mu.Unlock()

	r.addLog("ok", fmt.Sprintf("💎 当天增值订单采集完毕：共翻 %d 页，当天订单 %d 条，命中 20:05/21:05 共 %d 笔（%d 人，交易金额 %s）",
		pages, va.TodayRowsCount, va.MatchedOrders, va.UniqueMembers, va.TotalAmountText))

	if r.onUpdate != nil {
		r.onUpdate(snap)
	}
	if r.onComplete != nil {
		r.onComplete()
	}
	return nil
}

func (r *Runner) finalizeDataset(allRaw []analyzer.RawOrderRow, cfg config.Config, thisPages, lastPages int, thisSource, lastSource string) analyzer.ScrapeDataset {
	ds := analyzer.FilterAndAggregate(allRaw, cfg, thisPages, lastPages)

	r.mu.Lock()
	r.dataset = ds
	r.hasDataset = true
	r.rawRows = allRaw
	r.rawScrapedAt = ds.ScrapedAt
	r.vaTargetDate = time.Now().Format("2006-01-02")
	r.vaPagesScraped = thisPages
	r.thisMonthSource = thisSource
	r.lastMonthSource = lastSource
	r.activeTabHint = "checker"
	r.popupVersion++
	r.stage = StageCompleted
	r.lastError = ""
	r.message = fmt.Sprintf("采集与统计完成！合并有效订单 %d 笔（涉及 %d 位会员），已排除 BTC/ETH/DOGE 共 %d 笔，请粘贴账号核对。",
		ds.TotalValidRows, ds.UniqueMembers, ds.ExcludedProductRows)
	r.progressText = fmt.Sprintf("本月 %d 笔 + 上月 %d 笔 = 有效 %d 笔", ds.ThisMonthValidRows, ds.LastMonthValidRows, ds.TotalValidRows)
	snap := r.snapshotLocked()
	r.mu.Unlock()

	r.addLog("ok", fmt.Sprintf("统计完成：总抓 %d 笔 -> 排除产品 %d 笔 -> 排除非目标时间 %d 笔 -> 有效 %d 笔（%d 位会员）",
		ds.TotalRawRows, ds.ExcludedProductRows, ds.ExcludedTimeRows, ds.TotalValidRows, ds.UniqueMembers))

	if r.onUpdate != nil {
		r.onUpdate(snap)
	}
	if r.onComplete != nil {
		r.onComplete()
	}
	return ds
}

// ImportLocalFiles parses locally uploaded .xlsx/.csv files directly without using the browser.
func (r *Runner) ImportLocalFiles(files []ImportedFile) (analyzer.ScrapeDataset, error) {
	if len(files) == 0 {
		return analyzer.ScrapeDataset{}, errors.New("请选择至少一个 .xlsx 或 .csv 导出文件")
	}
	cfg := r.Config()
	var allRaw []analyzer.RawOrderRow

	unlabeledRows := make([]analyzer.RawOrderRow, 0)
	for _, f := range files {
		label := ""
		if strings.Contains(f.Name, cfg.LastMonthButtonText) || strings.Contains(f.Name, "上月") {
			label = cfg.LastMonthButtonText
		} else if strings.Contains(f.Name, cfg.ThisMonthButtonText) || strings.Contains(f.Name, "本月") {
			label = cfg.ThisMonthButtonText
		}

		res, err := parser.ParseSpreadsheetBytes(f.Data, f.Name, label, cfg)
		if err != nil {
			return analyzer.ScrapeDataset{}, fmt.Errorf("解析文件「%s」失败：%w", f.Name, err)
		}
		r.addLog("ok", fmt.Sprintf("📂 已导入本地文件「%s」（%s），共 %d 条原始订单", f.Name, res.Format, len(res.Rows)))
		if label == "" {
			unlabeledRows = append(unlabeledRows, res.Rows...)
		} else {
			allRaw = append(allRaw, res.Rows...)
		}
	}

	if len(unlabeledRows) > 0 {
		maxYM := ""
		for _, row := range unlabeledRows {
			ym := extractYearMonth(row.EndTime)
			if ym > maxYM {
				maxYM = ym
			}
		}
		if maxYM == "" {
			maxYM = time.Now().Format("2006-01")
		}
		for i := range unlabeledRows {
			ym := extractYearMonth(unlabeledRows[i].EndTime)
			if ym != "" && ym < maxYM {
				unlabeledRows[i].MonthLabel = cfg.LastMonthButtonText
			} else {
				unlabeledRows[i].MonthLabel = cfg.ThisMonthButtonText
			}
		}
		allRaw = append(allRaw, unlabeledRows...)
	}

	ds := r.finalizeDataset(allRaw, cfg, len(files), len(files), "本地导入", "本地导入")
	return ds, nil
}

func extractYearMonth(dt string) string {
	s := strings.TrimSpace(dt)
	s = strings.ReplaceAll(s, "/", "-")
	if len(s) >= 7 && s[4] == '-' {
		return s[:7]
	}
	return ""
}

// scrapeMonthPagination clicks monthLabel and paginates through pages.
// When stopBeforeDate (YYYY-MM-DD) is non-empty, pagination stops early as soon as an entire page is strictly older.
func (r *Runner) scrapeMonthPagination(ctx context.Context, c *cdp.Client, cfg config.Config, monthLabel string, stage Stage, stopBeforeDate string) ([]analyzer.RawOrderRow, int, error) {
	beforeTbl, _ := r.extractBestTable(ctx, c, cfg)
	beforeFP := beforeTbl.PageFingerprint

	if err := r.clickWithRetry(ctx, c, monthLabel, "main", false, 10*time.Second); err != nil {
		return nil, 0, fmt.Errorf("未找到「%s」按钮：%w", monthLabel, err)
	}
	r.addLog("info", fmt.Sprintf("已点击「%s」，等待列表数据加载...", monthLabel))

	r.waitForTableRefresh(ctx, c, cfg, beforeFP, 3500*time.Millisecond)
	r.waitNotLoading(ctx, c, 15*time.Second)

	return r.paginateCurrentTable(ctx, c, cfg, monthLabel, stage, stopBeforeDate)
}

func (r *Runner) paginateCurrentTable(ctx context.Context, c *cdp.Client, cfg config.Config, label string, stage Stage, stopBeforeDate string) ([]analyzer.RawOrderRow, int, error) {
	if cfg.AutoMaximizePageSize {
		r.tryMaximizePageSize(ctx, c, cfg)
	}

	tbl, err := r.extractBestTable(ctx, c, cfg)
	if err != nil {
		return nil, 0, err
	}

	// Ensure we start from Page 1 (important when switching from 本月 page N to 上月!)
	if tbl.Pagination.CurrentPage > 1 {
		r.addLog("info", fmt.Sprintf("「%s」当前停留在第 %d 页，正在自动回到第 1 页...", label, tbl.Pagination.CurrentPage))
		prevFP := tbl.PageFingerprint
		if clicked := r.clickPagination(ctx, c, "first"); clicked {
			r.waitForPageChange(ctx, c, cfg, tbl.Pagination.CurrentPage, prevFP, 10*time.Second)
		}
	}

	var allRows []analyzer.RawOrderRow
	pagesScraped := 0
	lastFP := ""
	lastPageNum := 0

	for pageIter := 1; pageIter <= cfg.MaxPagesPerMonth; pageIter++ {
		if ctx.Err() != nil {
			return nil, pagesScraped, ctx.Err()
		}
		r.waitNotLoading(ctx, c, 15*time.Second)

		tbl, err := r.extractBestTable(ctx, c, cfg)
		if err != nil {
			return nil, pagesScraped, err
		}

		curPage := tbl.Pagination.CurrentPage
		if curPage <= 0 {
			curPage = pageIter
		}
		if pageIter == 1 {
			r.addLog("info", fmt.Sprintf("识别表格框架=%s，表头列映射=%v，总条数=%d",
				tbl.Framework, tbl.ColMap, tbl.Pagination.TotalItems))
		}

		if pageIter > 1 && tbl.PageFingerprint == lastFP && curPage == lastPageNum {
			r.addLog("warn", fmt.Sprintf("「%s」第 %d 页内容未变化，停止翻页防止重复", label, curPage))
			break
		}

		pagesScraped++
		lastFP = tbl.PageFingerprint
		lastPageNum = curPage

		hasTargetOrNewer := false
		hasOlderDate := false

		for _, row := range tbl.Rows {
			allRows = append(allRows, analyzer.RawOrderRow{
				MonthLabel: label,
				PageNum:    curPage,
				OrderID:    row.OrderID,
				Account:    row.Account,
				Product:    row.Product,
				EndTime:    row.EndTime,
				Amount:     row.Amount,
			})
			if stopBeforeDate != "" {
				if d := analyzer.ExtractDatePart(row.EndTime); d != "" {
					if d >= stopBeforeDate {
						hasTargetOrNewer = true
					} else {
						hasOlderDate = true
					}
				}
			}
		}

		totalHint := ""
		if tbl.Pagination.TotalPages > 0 {
			totalHint = fmt.Sprintf(" / %d", tbl.Pagination.TotalPages)
		}
		prog := fmt.Sprintf("【%s】第 %d%s 页（累计抓 %d 条）", label, curPage, totalHint, len(allRows))
		r.setState(stage, fmt.Sprintf("正在翻页采集「%s」数据...", label), prog)

		// Date Early-Stop: if every dated row on this page is strictly earlier than targetDate, stop immediately!
		if stopBeforeDate != "" && hasOlderDate && !hasTargetOrNewer {
			r.addLog("ok", fmt.Sprintf("⚡ 第 %d 页整页订单均早于 %s，触发日期早停（跳过后续历史页）！", curPage, stopBeforeDate))
			break
		}

		if !tbl.Pagination.HasNext {
			break
		}
		if tbl.Pagination.TotalPages > 0 && curPage >= tbl.Pagination.TotalPages {
			break
		}
		if len(tbl.Rows) == 0 {
			break
		}

		if !r.clickPagination(ctx, c, "next") {
			break
		}
		changed := r.waitForPageChange(ctx, c, cfg, curPage, lastFP, 12*time.Second)
		if !changed {
			r.addLog("warn", fmt.Sprintf("「%s」点击下一页后内容未更新，视为已到末页", label))
			break
		}
	}

	return allRows, pagesScraped, nil
}

func (r *Runner) tryMaximizePageSize(ctx context.Context, c *cdp.Client, cfg config.Config) {
	script := buildMaximizePageSizeScript()
	for _, cid := range r.evalContextIDs(c) {
		evalCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var res pageSizeResult
		err := c.EvalJSON(evalCtx, cid, script, &res)
		cancel()
		if err == nil && res.Changed {
			r.addLog("ok", fmt.Sprintf("已自动切换每页条数为「%s」以加速翻页抓取", res.Selected))
			sleepCtx(ctx, time.Duration(cfg.PageWaitMs)*time.Millisecond)
			r.waitNotLoading(ctx, c, 12*time.Second)
			return
		}
	}
}

func (r *Runner) clickWithRetry(ctx context.Context, c *cdp.Client, text, zone string, allowRefreshIcon bool, timeout time.Duration) error {
	script := buildSmartClickScript(text, zone, allowRefreshIcon)
	deadline := time.Now().Add(timeout)

	for {
		for _, cid := range r.evalContextIDs(c) {
			evalCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			var res clickResult
			err := c.EvalJSON(evalCtx, cid, script, &res)
			cancel()
			if err == nil && res.Clicked {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("超过 %v 未找到可点击元素「%s」", timeout.Round(time.Second), text)
		}
		if !sleepCtx(ctx, 350*time.Millisecond) {
			return ctx.Err()
		}
	}
}

func (r *Runner) clickPagination(ctx context.Context, c *cdp.Client, action string) bool {
	script := buildPaginationClickScript(action)
	for _, cid := range r.evalContextIDs(c) {
		evalCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		var res clickResult
		err := c.EvalJSON(evalCtx, cid, script, &res)
		cancel()
		if err == nil && res.Clicked {
			return true
		}
	}
	return false
}

func (r *Runner) waitForTable(ctx context.Context, c *cdp.Client, cfg config.Config, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := r.extractBestTable(ctx, c, cfg); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("等待表格渲染超时")
		}
		if !sleepCtx(ctx, 400*time.Millisecond) {
			return ctx.Err()
		}
	}
}

func (r *Runner) extractBestTable(ctx context.Context, c *cdp.Client, cfg config.Config) (tableExtractResult, error) {
	script := buildExtractTableScript(cfg)
	var best tableExtractResult
	found := false

	for _, cid := range r.evalContextIDs(c) {
		evalCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var res tableExtractResult
		err := c.EvalJSON(evalCtx, cid, script, &res)
		cancel()
		if err != nil || !res.FoundTable {
			continue
		}
		if !found || scoreTable(res) > scoreTable(best) {
			best = res
			found = true
		}
	}
	if !found {
		return tableExtractResult{}, errors.New("当前可见页面中未找到订单数据表格")
	}
	return best, nil
}

func scoreTable(t tableExtractResult) int {
	score := len(t.Rows)
	if t.ColMap["account"] >= 0 {
		score += 50
	}
	if t.ColMap["product"] >= 0 {
		score += 50
	}
	if t.ColMap["endTime"] >= 0 {
		score += 50
	}
	if t.ColMap["amount"] >= 0 {
		score += 20
	}
	return score
}

func (r *Runner) waitNotLoading(ctx context.Context, c *cdp.Client, timeout time.Duration) {
	script := buildIsLoadingScript()
	deadline := time.Now().Add(timeout)
	for {
		loading := false
		for _, cid := range r.evalContextIDs(c) {
			evalCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			var isL bool
			err := c.EvalJSON(evalCtx, cid, script, &isL)
			cancel()
			if err == nil && isL {
				loading = true
				break
			}
		}
		if !loading || time.Now().After(deadline) {
			return
		}
		if !sleepCtx(ctx, 200*time.Millisecond) {
			return
		}
	}
}

func (r *Runner) waitForTableRefresh(ctx context.Context, c *cdp.Client, cfg config.Config, prevFP string, maxWait time.Duration) {
	sleepCtx(ctx, time.Duration(cfg.PageWaitMs)*time.Millisecond)
	r.waitNotLoading(ctx, c, 12*time.Second)

	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		tbl, err := r.extractBestTable(ctx, c, cfg)
		if err == nil && tbl.PageFingerprint != prevFP {
			sleepCtx(ctx, 250*time.Millisecond)
			return
		}
		if !sleepCtx(ctx, 250*time.Millisecond) {
			return
		}
	}
}

func (r *Runner) waitForPageChange(ctx context.Context, c *cdp.Client, cfg config.Config, prevPage int, prevFP string, timeout time.Duration) bool {
	sleepCtx(ctx, 250*time.Millisecond)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		r.waitNotLoading(ctx, c, 5*time.Second)
		tbl, err := r.extractBestTable(ctx, c, cfg)
		if err == nil {
			if (tbl.Pagination.CurrentPage > 0 && tbl.Pagination.CurrentPage != prevPage) ||
				(tbl.PageFingerprint != "" && tbl.PageFingerprint != prevFP) {
				sleepCtx(ctx, time.Duration(cfg.PageWaitMs/2)*time.Millisecond)
				return true
			}
		}
		if !sleepCtx(ctx, 250*time.Millisecond) {
			return false
		}
	}
	return false
}

// CollectDiagnostics captures sanitized structural info from all visible frames.
func (r *Runner) CollectDiagnostics(ctx context.Context) (interface{}, error) {
	c, err := r.getClient()
	if err != nil {
		return nil, err
	}
	script := buildDiagnosticsScript(r.Config())
	frames := make([]interface{}, 0)
	for _, cid := range r.evalContextIDs(c) {
		evalCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		var out map[string]interface{}
		err := c.EvalJSON(evalCtx, cid, script, &out)
		cancel()
		if err == nil && len(out) > 0 {
			if vis, ok := out["visibleFrame"].(bool); ok && vis {
				out["contextId"] = cid
				frames = append(frames, out)
			}
		}
	}
	return map[string]interface{}{
		"captured_at": time.Now().Format(time.RFC3339),
		"frames":      frames,
	}, nil
}

func (r *Runner) evalContextIDs(c *cdp.Client) []int {
	ecs := c.ActiveDefaultContexts()
	if len(ecs) == 0 {
		return []int{0}
	}
	ids := make([]int, 0, len(ecs))
	for _, ec := range ecs {
		ids = append(ids, ec.ID)
	}
	return ids
}

// SetNotice displays an informational status message (e.g. first-run URL setup prompt).
func (r *Runner) SetNotice(msg string) {
	r.setState(StageIdle, msg, "待配置")
	r.addLog("info", msg)
}

// ReportError publishes a top-level startup or browser error to the UI status banner.
func (r *Runner) ReportError(err error) {
	if err != nil {
		r.fail(err)
	}
}

func (r *Runner) fail(err error) {
	r.mu.Lock()
	r.stage = StageError
	r.lastError = err.Error()
	r.message = "采集遇到问题：" + err.Error()
	snap := r.snapshotLocked()
	r.mu.Unlock()
	r.addLog("error", err.Error())
	if r.onUpdate != nil {
		r.onUpdate(snap)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
