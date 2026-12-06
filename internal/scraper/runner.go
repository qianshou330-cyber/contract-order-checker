package scraper

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	StageIdle              Stage = "idle"
	StageLaunching         Stage = "launching"
	StageWaitingLogin      Stage = "waiting_login"
	StageNavigating        Stage = "navigating"
	StageScrapingThisMonth Stage = "scraping_this_month"
	StageScrapingLastMonth Stage = "scraping_last_month"
	StageCompleted         Stage = "completed"
	StageError             Stage = "error"
)

// StatusSnapshot is sent to the desktop UI via SSE / REST.
type StatusSnapshot struct {
	Stage             Stage                   `json:"stage"`
	Message           string                  `json:"message"`
	ProgressText      string                  `json:"progress_text"`
	BrowserConnected  bool                    `json:"browser_connected"`
	PopupVersion      int                     `json:"popup_version"`
	LastError         string                  `json:"last_error,omitempty"`
	Logs              []LogEntry              `json:"logs"`
	HasDataset        bool                    `json:"has_dataset"`
	DatasetSummary    *DatasetSummaryPayload  `json:"dataset_summary,omitempty"`
}

// DatasetSummaryPayload provides lightweight dataset stats without dumping all raw orders in status polls.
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
	FoundTable      bool               `json:"foundTable"`
	Framework       string             `json:"framework"`
	Headers         []string           `json:"headers"`
	ColMap          map[string]int     `json:"colMap"`
	Rows            []extractedRow     `json:"rows"`
	PageFingerprint string             `json:"pageFingerprint"`
	Pagination      paginationInfo     `json:"pagination"`
	Reason          string             `json:"reason"`
}

type extractedRow struct {
	Account string `json:"account"`
	Product string `json:"product"`
	EndTime string `json:"end_time"`
	OrderID string `json:"order_id"`
}

type pageSizeResult struct {
	Changed  bool   `json:"changed"`
	Selected string `json:"selected"`
	Size     int    `json:"size"`
	Current  string `json:"current"`
	Reason   string `json:"reason"`
}

// Runner orchestrates browser login waiting, menu navigation, export/pagination scraping, and aggregation.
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
	thisMonthSource string
	lastMonthSource string
	popupVersion    int
	scraping        bool

	onUpdate   func(StatusSnapshot)
	onComplete func()
}

// NewRunner constructs a Runner with initial configuration and callbacks.
func NewRunner(cfg config.Config, onUpdate func(StatusSnapshot), onComplete func()) *Runner {
	cfg.Normalize()
	return &Runner{
		cfg:        cfg,
		stage:      StageIdle,
		message:    "等待启动浏览器...",
		logs:       make([]LogEntry, 0, 64),
		onUpdate:   onUpdate,
		onComplete: onComplete,
	}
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

// Dataset returns the latest scraped and aggregated dataset.
func (r *Runner) Dataset() (analyzer.ScrapeDataset, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.dataset, r.hasDataset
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
		LastError:        r.lastError,
		Logs:             logsCopy,
		HasDataset:       r.hasDataset,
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
		return nil, errors.New("尚未连接到浏览器，请先等待浏览器打开或点击「重新打开后台」")
	}
	return c, nil
}

// WaitForLoginAndRun polls until manual login completes (detecting "秒级合约管理"), then runs the full workflow.
func (r *Runner) WaitForLoginAndRun(ctx context.Context) error {
	cfg := r.Config()
	r.setState(StageWaitingLogin, "请在打开的浏览器中人工登录后台，登录成功后程序将自动继续...", "等待人工登录")
	r.addLog("info", fmt.Sprintf("已打开后台 %s，等待人工完成登录...", cfg.TargetURL))

	ticker := time.NewTicker(1200 * time.Millisecond)
	defer ticker.Stop()

	for {
		c, err := r.getClient()
		if err == nil {
			if r.checkLoggedIn(ctx, c, cfg) {
				r.addLog("ok", "已检测到人工登录成功，1 秒后自动开始采集...")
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

// RunScrape executes the full automation workflow (or skips top/side menu navigation when fromCurrentPage=true).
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

	if !fromCurrentPage {
		r.setState(StageNavigating, fmt.Sprintf("正在点击顶部「%s」...", cfg.TopMenuText), "步骤 1/5")
		if err := r.clickWithRetry(ctx, c, cfg.TopMenuText, "top", false, 15*time.Second); err != nil {
			r.fail(fmt.Errorf("未找到顶部菜单「%s」：%w（可手动点进列表页后使用「从当前页直接采集」）", cfg.TopMenuText, err))
			return err
		}
		r.addLog("ok", fmt.Sprintf("已点击顶部菜单「%s」", cfg.TopMenuText))
		sleepCtx(ctx, 900*time.Millisecond)

		r.setState(StageNavigating, fmt.Sprintf("正在点击左侧「%s」...", cfg.SideMenuText), "步骤 2/5")
		if err := r.clickWithRetry(ctx, c, cfg.SideMenuText, "sidebar", false, 15*time.Second); err != nil {
			r.fail(fmt.Errorf("未找到左侧菜单「%s」：%w（可手动点进列表页后使用「从当前页直接采集」）", cfg.SideMenuText, err))
			return err
		}
		r.addLog("ok", fmt.Sprintf("已点击左侧菜单「%s」", cfg.SideMenuText))
		sleepCtx(ctx, 1200*time.Millisecond)
		r.waitNotLoading(ctx, c, 12*time.Second)
	} else {
		r.setState(StageNavigating, "从当前页面直接开始采集...", "步骤 2/5")
		r.addLog("info", "已跳过菜单导航，直接从当前页面开始采集")
	}

	// Wait until the order table exists in some visible frame
	if err := r.waitForTable(ctx, c, cfg, 15*time.Second); err != nil {
		r.fail(fmt.Errorf("未检测到订单结算表格：%w", err))
		return err
	}

	// Step 3: Click 刷新
	r.setState(StageNavigating, fmt.Sprintf("正在点击「%s」按钮...", cfg.RefreshButtonText), "步骤 3/5")
	if err := r.clickWithRetry(ctx, c, cfg.RefreshButtonText, "main", true, 5*time.Second); err != nil {
		r.addLog("warn", fmt.Sprintf("未找到独立「%s」按钮（%v），直接继续点击「%s」刷新数据", cfg.RefreshButtonText, err, cfg.ThisMonthButtonText))
	} else {
		r.addLog("ok", fmt.Sprintf("已点击「%s」按钮", cfg.RefreshButtonText))
		sleepCtx(ctx, time.Duration(cfg.PageWaitMs)*time.Millisecond)
		r.waitNotLoading(ctx, c, 12*time.Second)
	}

	// Only maximize page size up front when running in pagination-only mode
	if cfg.ScrapeMode == "pagination" && cfg.AutoMaximizePageSize {
		r.tryMaximizePageSize(ctx, c, cfg)
	}

	// Step 4: Click 本月 and collect (export-first or pagination)
	r.setState(StageScrapingThisMonth, fmt.Sprintf("正在采集「%s」全部订单...", cfg.ThisMonthButtonText), "步骤 4/5")
	thisRows, thisPages, thisSource, err := r.scrapeMonth(ctx, c, cfg, cfg.ThisMonthButtonText, StageScrapingThisMonth)
	if err != nil {
		r.fail(fmt.Errorf("采集「%s」失败：%w", cfg.ThisMonthButtonText, err))
		return err
	}
	r.addLog("ok", fmt.Sprintf("「%s」采集完成（%s）：共 %d 页/批，原始订单 %d 条", cfg.ThisMonthButtonText, thisSource, thisPages, len(thisRows)))

	// Step 5: Click 上月 and collect (export-first or pagination)
	r.setState(StageScrapingLastMonth, fmt.Sprintf("正在采集「%s」全部订单...", cfg.LastMonthButtonText), "步骤 5/5")
	lastRows, lastPages, lastSource, err := r.scrapeMonth(ctx, c, cfg, cfg.LastMonthButtonText, StageScrapingLastMonth)
	if err != nil {
		r.fail(fmt.Errorf("采集「%s」失败：%w", cfg.LastMonthButtonText, err))
		return err
	}
	r.addLog("ok", fmt.Sprintf("「%s」采集完成（%s）：共 %d 页/批，原始订单 %d 条", cfg.LastMonthButtonText, lastSource, lastPages, len(lastRows)))

	allRaw := make([]analyzer.RawOrderRow, 0, len(thisRows)+len(lastRows))
	allRaw = append(allRaw, thisRows...)
	allRaw = append(allRaw, lastRows...)

	r.finalizeDataset(allRaw, cfg, thisPages, lastPages, thisSource, lastSource)
	return nil
}

func (r *Runner) finalizeDataset(allRaw []analyzer.RawOrderRow, cfg config.Config, thisPages, lastPages int, thisSource, lastSource string) analyzer.ScrapeDataset {
	ds := analyzer.FilterAndAggregate(allRaw, cfg, thisPages, lastPages)

	r.mu.Lock()
	r.dataset = ds
	r.hasDataset = true
	r.thisMonthSource = thisSource
	r.lastMonthSource = lastSource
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

	// Track whether filenames explicitly carry 本月/上月 tags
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

	// Infer 本月 / 上月 from order EndTime YYYY-MM when filenames didn't specify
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

func (r *Runner) scrapeMonth(ctx context.Context, c *cdp.Client, cfg config.Config, monthLabel string, stage Stage) ([]analyzer.RawOrderRow, int, string, error) {
	beforeTbl, _ := r.extractBestTable(ctx, c, cfg)
	beforeFP := beforeTbl.PageFingerprint

	if err := r.clickWithRetry(ctx, c, monthLabel, "main", false, 10*time.Second); err != nil {
		return nil, 0, "", fmt.Errorf("未找到「%s」按钮：%w", monthLabel, err)
	}
	r.addLog("info", fmt.Sprintf("已点击「%s」，等待列表数据加载...", monthLabel))

	// Wait for loading transition or table data update (gracefully continues if month was already active)
	r.waitForTableRefresh(ctx, c, cfg, beforeFP, 3500*time.Millisecond)
	r.waitNotLoading(ctx, c, 15*time.Second)

	tbl, err := r.extractBestTable(ctx, c, cfg)
	if err != nil {
		return nil, 0, "", err
	}

	// Fast path: Export-First mode (downloads full .xlsx/.csv via 导出 button in seconds!)
	if cfg.ScrapeMode == "export_first" {
		expRows, expErr := r.tryScrapeMonthByExport(ctx, c, cfg, monthLabel, stage, tbl.Pagination.TotalItems, len(tbl.Rows))
		if expErr == nil {
			return expRows, 1, "导出文件", nil
		}
		r.addLog("warn", fmt.Sprintf("「%s」导出模式未生效（%v），自动降级为逐页翻页抓全...", monthLabel, expErr))
	}

	// Fallback / Pagination mode
	if cfg.AutoMaximizePageSize {
		r.tryMaximizePageSize(ctx, c, cfg)
		if refreshed, rErr := r.extractBestTable(ctx, c, cfg); rErr == nil {
			tbl = refreshed
		}
	}

	// Ensure we start from Page 1 (important when switching from 本月 page N to 上月!)
	if tbl.Pagination.CurrentPage > 1 {
		r.addLog("info", fmt.Sprintf("「%s」当前停留在第 %d 页，正在自动回到第 1 页...", monthLabel, tbl.Pagination.CurrentPage))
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
			return nil, pagesScraped, "翻页抓取", ctx.Err()
		}
		r.waitNotLoading(ctx, c, 15*time.Second)

		tbl, err := r.extractBestTable(ctx, c, cfg)
		if err != nil {
			return nil, pagesScraped, "翻页抓取", err
		}

		curPage := tbl.Pagination.CurrentPage
		if curPage <= 0 {
			curPage = pageIter
		}
		if pageIter == 1 {
			r.addLog("info", fmt.Sprintf("识别表格框架=%s，表头列映射=%v，总条数=%d",
				tbl.Framework, tbl.ColMap, tbl.Pagination.TotalItems))
		}

		// Guard against re-reading the exact same page if pagination stalled
		if pageIter > 1 && tbl.PageFingerprint == lastFP && curPage == lastPageNum {
			r.addLog("warn", fmt.Sprintf("「%s」第 %d 页内容未变化，停止翻页防止重复", monthLabel, curPage))
			break
		}

		pagesScraped++
		lastFP = tbl.PageFingerprint
		lastPageNum = curPage

		for _, row := range tbl.Rows {
			allRows = append(allRows, analyzer.RawOrderRow{
				MonthLabel: monthLabel,
				PageNum:    curPage,
				OrderID:    row.OrderID,
				Account:    row.Account,
				Product:    row.Product,
				EndTime:    row.EndTime,
			})
		}

		totalHint := ""
		if tbl.Pagination.TotalPages > 0 {
			totalHint = fmt.Sprintf(" / %d", tbl.Pagination.TotalPages)
		}
		prog := fmt.Sprintf("【%s】第 %d%s 页（累计抓 %d 条）", monthLabel, curPage, totalHint, len(allRows))
		r.setState(stage, fmt.Sprintf("正在采集「%s」数据...", monthLabel), prog)

		// Stop if no more pages
		if !tbl.Pagination.HasNext {
			break
		}
		if tbl.Pagination.TotalPages > 0 && curPage >= tbl.Pagination.TotalPages {
			break
		}
		if len(tbl.Rows) == 0 {
			break
		}

		// Advance to next page
		if !r.clickPagination(ctx, c, "next") {
			break
		}
		changed := r.waitForPageChange(ctx, c, cfg, curPage, lastFP, 12*time.Second)
		if !changed {
			r.addLog("warn", fmt.Sprintf("「%s」点击下一页后内容未更新，视为已到末页", monthLabel))
			break
		}
	}

	return allRows, pagesScraped, "翻页抓取", nil
}

func (r *Runner) tryScrapeMonthByExport(ctx context.Context, c *cdp.Client, cfg config.Config, monthLabel string, stage Stage, expectedTotal, pageRowCount int) ([]analyzer.RawOrderRow, error) {
	tmpDir, err := os.MkdirTemp("", "order-export-*")
	if err != nil {
		return nil, fmt.Errorf("创建导出临时目录失败: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	if err := c.SetDownloadBehavior(ctx, tmpDir); err != nil {
		return nil, fmt.Errorf("开启静默下载失败: %w", err)
	}

	r.setState(stage, fmt.Sprintf("正在通过「%s」按钮极速下载「%s」全部订单...", cfg.ExportButtonText, monthLabel), fmt.Sprintf("【%s】触发导出中", monthLabel))
	if err := r.clickWithRetry(ctx, c, cfg.ExportButtonText, "main", false, 5*time.Second); err != nil {
		return nil, fmt.Errorf("未找到「%s」按钮: %w", cfg.ExportButtonText, err)
	}
	r.addLog("info", fmt.Sprintf("已点击「%s」按钮，检测确认弹窗并等待「%s」文档下载...", cfg.ExportButtonText, monthLabel))

	// Check up to 1.8s for an optional RuoYi/ElementUI confirm dialog ("是否确认导出...?")
	for i := 0; i < 7; i++ {
		if c.DownloadStarted() {
			break
		}
		if r.clickConfirmExportDialog(ctx, c) {
			r.addLog("ok", "已自动点击导出确认弹窗「确定」")
			break
		}
		if !sleepCtx(ctx, 250*time.Millisecond) {
			return nil, ctx.Err()
		}
	}

	timeout := time.Duration(cfg.ExportTimeoutSec) * time.Second
	filePath, err := c.WaitForDownload(ctx, tmpDir, timeout, func(elapsed time.Duration) {
		r.setState(stage, fmt.Sprintf("正在等待「%s」导出文档下载完成...", monthLabel), fmt.Sprintf("【%s】下载中 %ds", monthLabel, int(elapsed.Seconds())))
	})
	if err != nil {
		return nil, err
	}

	// Ensure any RuoYi full-screen "正在下载数据" overlay clears before next interaction
	r.waitNotLoading(ctx, c, 8*time.Second)

	res, err := parser.ParseSpreadsheetFile(filePath, monthLabel, cfg)
	if err != nil {
		return nil, err
	}

	// Completeness guard: detect backends that only export the currently visible page instead of all pages
	if expectedTotal > 0 && len(res.Rows) == 0 {
		return nil, fmt.Errorf("导出文件无有效数据行（页面显示共 %d 条）", expectedTotal)
	}
	if expectedTotal > pageRowCount && expectedTotal > 0 {
		if (len(res.Rows) < expectedTotal*8/10 && len(res.Rows) <= pageRowCount+2) ||
			(expectedTotal > 50 && len(res.Rows) < expectedTotal/2) {
			return nil, fmt.Errorf("导出文件仅含 %d 条，远少于列表总计 %d 条（疑似仅导出当前页）", len(res.Rows), expectedTotal)
		}
	}

	r.addLog("ok", fmt.Sprintf("⚡「%s」通过导出文档(%s)极速解析完成：共 %d 条原始订单（表头列映射=%v）",
		monthLabel, res.Format, len(res.Rows), res.ColMap))
	return res.Rows, nil
}

func (r *Runner) clickConfirmExportDialog(ctx context.Context, c *cdp.Client) bool {
	script := buildConfirmExportDialogScript()
	for _, cid := range r.evalContextIDs(c) {
		evalCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		var res clickResult
		err := c.EvalJSON(evalCtx, cid, script, &res)
		cancel()
		if err == nil && res.Clicked {
			return true
		}
	}
	return false
}

func (r *Runner) tryMaximizePageSize(ctx context.Context, c *cdp.Client, cfg config.Config) {
	script := buildMaximizePageSizeScript()
	for _, cid := range r.evalContextIDs(c) {
		evalCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var res pageSizeResult
		err := c.EvalJSON(evalCtx, cid, script, &res)
		cancel()
		if err == nil && res.Changed {
			r.addLog("ok", fmt.Sprintf("已自动切换每页条数为「%s」以加速全页抓取", res.Selected))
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
		if !sleepCtx(ctx, 400*time.Millisecond) {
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
	// Brief initial wait so async XHR & loading mask have time to trigger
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
