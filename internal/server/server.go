package server

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"sync"
	"time"

	"contract-order-checker/internal/analyzer"
	"contract-order-checker/internal/config"
	"contract-order-checker/internal/scraper"
	"contract-order-checker/internal/updater"
	"contract-order-checker/internal/version"
)

//go:embed web/*
var webFS embed.FS

// ActionHooks connects HTTP API endpoints to top-level lifecycle actions in main.
type ActionHooks struct {
	StartAfterLogin   func() error
	ScrapeCurrentPage func() error
	Rescrape          func() error
	ScrapeValueAdded  func(fromCurrentPage bool, targetDate string) error
	ReopenBrowser     func() error
	OnConfigSaved     func(cfg config.Config)
	GetUpdateStatus   func() updater.UpdateStatus
	CheckUpdate       func() (updater.UpdateStatus, error)
	ApplyUpdate       func() error
	ConfigPath        string
}

type sseEvent struct {
	Event string
	Data  []byte
}

// Server hosts the local desktop UI and REST/SSE APIs on 127.0.0.1.
type Server struct {
	runner   *scraper.Runner
	hooks    ActionHooks
	httpSrv  *http.Server
	listener net.Listener
	port     int

	sseMu      sync.Mutex
	sseClients map[chan sseEvent]struct{}
}

// New creates a local HTTP server bound to an available port on 127.0.0.1.
func New(runner *scraper.Runner, hooks ActionHooks) (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port

	s := &Server{
		runner:     runner,
		hooks:      hooks,
		listener:   ln,
		port:       port,
		sseClients: make(map[chan sseEvent]struct{}),
	}

	mux := http.NewServeMux()
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	mux.Handle("/", http.FileServer(http.FS(sub)))
	mux.HandleFunc("/api/version", s.handleVersion)
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/events", s.handleSSE)
	mux.HandleFunc("/api/action/start-after-login", s.handleStartAfterLogin)
	mux.HandleFunc("/api/action/scrape-current-page", s.handleScrapeCurrentPage)
	mux.HandleFunc("/api/action/rescrape", s.handleRescrape)
	mux.HandleFunc("/api/action/scrape-value-added", s.handleScrapeValueAdded)
	mux.HandleFunc("/api/action/reopen-browser", s.handleReopenBrowser)
	mux.HandleFunc("/api/update/status", s.handleUpdateStatus)
	mux.HandleFunc("/api/update/check", s.handleUpdateCheck)
	mux.HandleFunc("/api/update/apply", s.handleUpdateApply)
	mux.HandleFunc("/api/import-files", s.handleImportFiles)
	mux.HandleFunc("/api/analyze", s.handleAnalyze)
	mux.HandleFunc("/api/export.csv", s.handleExportCSV)
	mux.HandleFunc("/api/value-added/date-check", s.handleValueAddedDateCheck)
	mux.HandleFunc("/api/value-added/audit", s.handleValueAddedAudit)
	mux.HandleFunc("/api/value-added/export.csv", s.handleValueAddedExportCSV)
	mux.HandleFunc("/api/members", s.handleMembers)
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/diagnostics", s.handleDiagnostics)

	s.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	return s, nil
}

// URL returns the local HTTP base URL of the server.
func (s *Server) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.port)
}

// Start begins serving HTTP requests in a background goroutine.
func (s *Server) Start() {
	go func() {
		_ = s.httpSrv.Serve(s.listener)
	}()
}

// Shutdown gracefully stops the HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpSrv.Shutdown(ctx)
}

// BroadcastStatus pushes the latest scrape status snapshot to all connected SSE UI clients.
func (s *Server) BroadcastStatus(snap scraper.StatusSnapshot) {
	data, err := json.Marshal(snap)
	if err != nil {
		return
	}
	s.broadcast(sseEvent{Event: "", Data: data})
}

// BroadcastUpdate pushes the latest auto-updater status/progress to all connected SSE UI clients.
func (s *Server) BroadcastUpdate(st updater.UpdateStatus) {
	data, err := json.Marshal(st)
	if err != nil {
		return
	}
	s.broadcast(sseEvent{Event: "update", Data: data})
}

func (s *Server) broadcast(ev sseEvent) {
	s.sseMu.Lock()
	defer s.sseMu.Unlock()
	for ch := range s.sseClients {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"version":     version.Version,
		"update_repo": s.runner.Config().UpdateRepo,
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.runner.Snapshot())
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan sseEvent, 24)
	s.sseMu.Lock()
	s.sseClients[ch] = struct{}{}
	s.sseMu.Unlock()
	defer func() {
		s.sseMu.Lock()
		delete(s.sseClients, ch)
		s.sseMu.Unlock()
	}()

	if initData, err := json.Marshal(s.runner.Snapshot()); err == nil {
		_, _ = fmt.Fprintf(w, "data: %s\n\n", initData)
		flusher.Flush()
	}
	if s.hooks.GetUpdateStatus != nil {
		if uData, err := json.Marshal(s.hooks.GetUpdateStatus()); err == nil {
			_, _ = fmt.Fprintf(w, "event: update\ndata: %s\n\n", uData)
			flusher.Flush()
		}
	}

	keepalive := time.NewTicker(20 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			if ev.Event != "" {
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Event, ev.Data)
			} else {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", ev.Data)
			}
			flusher.Flush()
		case <-keepalive.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if s.hooks.GetUpdateStatus == nil {
		writeJSON(w, http.StatusOK, updater.UpdateStatus{State: "idle", CurrentVersion: version.Version})
		return
	}
	writeJSON(w, http.StatusOK, s.hooks.GetUpdateStatus())
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.hooks.CheckUpdate == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "更新模块未启用"})
		return
	}
	st, err := s.hooks.CheckUpdate()
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error(), "status": st})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.hooks.ApplyUpdate == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "更新模块未启用"})
		return
	}
	if err := s.hooks.ApplyUpdate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleStartAfterLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.hooks.StartAfterLogin == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "action unavailable"})
		return
	}
	if err := s.hooks.StartAfterLogin(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleScrapeCurrentPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.hooks.ScrapeCurrentPage == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "action unavailable"})
		return
	}
	if err := s.hooks.ScrapeCurrentPage(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRescrape(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.hooks.Rescrape == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "action unavailable"})
		return
	}
	if err := s.hooks.Rescrape(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleScrapeValueAdded(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.hooks.ScrapeValueAdded == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "action unavailable"})
		return
	}
	var req struct {
		FromCurrentPage bool   `json:"from_current_page"`
		TargetDate      string `json:"target_date"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if err := s.hooks.ScrapeValueAdded(req.FromCurrentPage, req.TargetDate); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleValueAddedDateCheck(w http.ResponseWriter, r *http.Request) {
	dateStr := r.URL.Query().Get("date")
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	}
	info := analyzer.CheckValueAddedDate(dateStr, s.runner.Config().CustomHolidays)
	writeJSON(w, http.StatusOK, info)
}

type valueAddedAuditRequest struct {
	RawWhitelist    string `json:"raw_whitelist"`
	TargetDate      string `json:"target_date"`
	AllowNonHoliday bool   `json:"allow_non_holiday"`
	SmartExtract    bool   `json:"smart_extract"`
	SortBy          string `json:"sort_by"` // "amount_desc" | "count_desc"
}

func (s *Server) handleValueAddedAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req valueAddedAuditRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数解析失败: " + err.Error()})
		return
	}
	ds, ok := s.runner.ValueAddedDataset(req.TargetDate, req.AllowNonHoliday)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "尚未采集订单数据，请先点击「💎 采集当天增值订单」或完成常规采集"})
		return
	}
	rep := analyzer.AuditValueAddedWhitelist(req.RawWhitelist, ds, req.SmartExtract, req.SortBy)
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleValueAddedExportCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req valueAddedAuditRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ds, ok := s.runner.ValueAddedDataset(req.TargetDate, req.AllowNonHoliday)
	if !ok {
		http.Error(w, "no value-added dataset available", http.StatusBadRequest)
		return
	}
	rep := analyzer.AuditValueAddedWhitelist(req.RawWhitelist, ds, req.SmartExtract, req.SortBy)
	data, err := analyzer.ExportValueAddedCSV(rep)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	filename := fmt.Sprintf("value_added_stealers_%s.csv", rep.TargetDate)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	_, _ = w.Write(data)
}

func (s *Server) handleReopenBrowser(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.hooks.ReopenBrowser == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "action unavailable"})
		return
	}
	if err := s.hooks.ReopenBrowser(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleImportFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取上传文件失败: " + err.Error()})
		return
	}
	fhs := r.MultipartForm.File["files"]
	if len(fhs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "未收到任何文件"})
		return
	}
	imported := make([]scraper.ImportedFile, 0, len(fhs))
	for _, fh := range fhs {
		f, err := fh.Open()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "打开文件失败: " + err.Error()})
			return
		}
		data, rErr := io.ReadAll(f)
		f.Close()
		if rErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取文件内容失败: " + rErr.Error()})
			return
		}
		imported = append(imported, scraper.ImportedFile{
			Name: fh.Filename,
			Data: data,
		})
	}
	ds, err := s.runner.ImportLocalFiles(imported)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":               true,
		"total_raw_rows":   ds.TotalRawRows,
		"total_valid_rows": ds.TotalValidRows,
		"unique_members":   ds.UniqueMembers,
	})
}

type analyzeRequest struct {
	RawInput     string `json:"raw_input"`
	MaxAllowed   int    `json:"max_allowed"`
	SmartExtract bool   `json:"smart_extract"`
	SortMode     string `json:"sort_mode"`
}

func (s *Server) handleAnalyze(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req analyzeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数解析失败: " + err.Error()})
		return
	}
	ds, ok := s.runner.Dataset()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "尚未完成订单数据采集，请先完成登录并等待自动采集结束"})
		return
	}
	if req.MaxAllowed <= 0 {
		req.MaxAllowed = s.runner.Config().DefaultMaxCount
	}
	rep := analyzer.AnalyzePastedAccounts(req.RawInput, ds, req.MaxAllowed, req.SmartExtract, req.SortMode)
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req analyzeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ds, ok := s.runner.Dataset()
	if !ok {
		http.Error(w, "no dataset available", http.StatusBadRequest)
		return
	}
	if req.MaxAllowed <= 0 {
		req.MaxAllowed = s.runner.Config().DefaultMaxCount
	}
	rep := analyzer.AnalyzePastedAccounts(req.RawInput, ds, req.MaxAllowed, req.SmartExtract, req.SortMode)
	data, err := analyzer.ExportCSV(rep)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	filename := fmt.Sprintf("member_check_%s.csv", time.Now().Format("20060102_150405"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	_, _ = w.Write(data)
}

func (s *Server) handleMembers(w http.ResponseWriter, r *http.Request) {
	ds, ok := s.runner.Dataset()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"has_dataset": false,
			"members":     []interface{}{},
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"has_dataset": true,
		"scraped_at":  ds.ScrapedAt.Format("2006-01-02 15:04:05"),
		"members":     ds.RankedMembers,
	})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.runner.Config())
	case http.MethodPut, http.MethodPost:
		var cfg config.Config
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		cfg.Normalize()
		s.runner.UpdateConfig(cfg)
		if s.hooks.ConfigPath != "" {
			if err := config.Save(s.hooks.ConfigPath, cfg); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存配置失败: " + err.Error()})
				return
			}
		}
		if s.hooks.OnConfigSaved != nil {
			go s.hooks.OnConfigSaved(cfg)
		}
		writeJSON(w, http.StatusOK, cfg)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	diag, err := s.runner.CollectDiagnostics(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, diag)
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
