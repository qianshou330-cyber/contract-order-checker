package test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"contract-order-checker/internal/analyzer"
	"contract-order-checker/internal/browser"
	"contract-order-checker/internal/cdp"
	"contract-order-checker/internal/config"
	"contract-order-checker/internal/scraper"
	"contract-order-checker/test/mockserver"
)

func TestE2E_RuoYiElementUI_ExportExcelMode(t *testing.T) {
	bp, err := browser.Locate("")
	if err != nil {
		t.Skipf("no chrome/edge found for E2E test: %v", err)
	}

	srv := mockserver.NewRuoYiElementUIServer()
	defer srv.Close()

	cfg := config.Default()
	cfg.TargetURL = srv.URL + "/index"
	cfg.ScrapeMode = "export_first"
	cfg.PageWaitMs = 200
	cfg.ExportTimeoutSec = 15

	profileDir := filepath.Join(t.TempDir(), "ruoyi-export-profile")
	inst, err := browser.LaunchTargetBrowser(bp, cfg.TargetURL, profileDir, true)
	if err != nil {
		t.Fatalf("LaunchTargetBrowser: %v", err)
	}
	defer func() {
		inst.Kill()
		time.Sleep(250 * time.Millisecond)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	target, err := cdp.WaitForPageTarget(ctx, inst.DebugPort, "127.0.0.1")
	if err != nil {
		t.Fatalf("WaitForPageTarget: %v", err)
	}
	client, err := cdp.Connect(ctx, target.WebSocketDebuggerURL)
	if err != nil {
		t.Fatalf("cdp.Connect: %v", err)
	}
	defer func() {
		_, _ = client.Call(context.Background(), "Browser.close", nil)
		_ = client.Close()
	}()

	completed := make(chan struct{}, 1)
	runner := scraper.NewRunner(cfg, nil, func() {
		completed <- struct{}{}
	})
	runner.AttachClient(client)

	errCh := make(chan error, 1)
	go func() {
		errCh <- runner.WaitForLoginAndRun(ctx)
	}()

	// Simulate manual user login
	time.Sleep(1500 * time.Millisecond)
	var loginClicked bool
	if err := client.EvalJSON(ctx, 0, `(() => { const b = document.getElementById('loginBtn'); if (b) { b.click(); return true; } return false; })()`, &loginClicked); err != nil || !loginClicked {
		t.Fatalf("simulate login failed: err=%v clicked=%v", err, loginClicked)
	}

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("ExportExcelMode failed: %v", err)
		}
	case <-ctx.Done():
		t.Fatalf("timed out: %+v", runner.Snapshot())
	}

	select {
	case <-completed:
	case <-time.After(2 * time.Second):
		t.Fatalf("onComplete callback not fired")
	}

	snap := runner.Snapshot()
	if snap.DatasetSummary == nil || snap.DatasetSummary.ThisMonthSource != "导出文件" || snap.DatasetSummary.LastMonthSource != "导出文件" {
		t.Fatalf("expected both months scraped via 导出文件, got summary=%+v logs=%+v", snap.DatasetSummary, snap.Logs)
	}

	ds, ok := runner.Dataset()
	if !ok {
		t.Fatalf("expected dataset")
	}
	if ds.TotalRawRows != 34 || ds.ExcludedProductRows != 4 || ds.ExcludedTimeRows != 2 || ds.TotalValidRows != 28 {
		t.Fatalf("unexpected export-mode counts: raw=%d exProd=%d exTime=%d valid=%d",
			ds.TotalRawRows, ds.ExcludedProductRows, ds.ExcludedTimeRows, ds.TotalValidRows)
	}

	pasted := "13800138001\n13800138002\n13800138003\n13800138004"
	rep := analyzer.AnalyzePastedAccounts(pasted, ds, 10, true, "group_desc")
	if len(rep.Over) != 1 || rep.Over[0].SimpleLine != "13800138001，可跟10，已跟11" {
		t.Fatalf("unexpected over group: %+v", rep.Over)
	}
	if len(rep.Full) != 1 || rep.Full[0].SimpleLine != "13800138002，可跟10，已跟10" {
		t.Fatalf("unexpected full group: %+v", rep.Full)
	}
	if len(rep.Under) != 1 || rep.Under[0].SimpleLine != "13800138003，可跟10，已跟7" {
		t.Fatalf("unexpected under group: %+v", rep.Under)
	}
	if len(rep.Zero) != 1 || rep.Zero[0].SimpleLine != "13800138004，可跟10，已跟0" {
		t.Fatalf("unexpected zero group: %+v", rep.Zero)
	}
}

func TestE2E_RuoYiElementUI_ExportPartialFallback(t *testing.T) {
	bp, err := browser.Locate("")
	if err != nil {
		t.Skipf("no chrome/edge found for E2E test: %v", err)
	}

	srv := mockserver.NewRuoYiElementUIServer()
	defer srv.Close()

	cfg := config.Default()
	cfg.TargetURL = srv.URL + "/index?partial_export=1"
	cfg.ScrapeMode = "export_first"
	cfg.AutoMaximizePageSize = false
	cfg.PageWaitMs = 200
	cfg.ExportTimeoutSec = 15

	profileDir := filepath.Join(t.TempDir(), "ruoyi-fallback-profile")
	inst, err := browser.LaunchTargetBrowser(bp, cfg.TargetURL, profileDir, true)
	if err != nil {
		t.Fatalf("LaunchTargetBrowser: %v", err)
	}
	defer func() {
		inst.Kill()
		time.Sleep(250 * time.Millisecond)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	target, err := cdp.WaitForPageTarget(ctx, inst.DebugPort, "127.0.0.1")
	if err != nil {
		t.Fatalf("WaitForPageTarget: %v", err)
	}
	client, err := cdp.Connect(ctx, target.WebSocketDebuggerURL)
	if err != nil {
		t.Fatalf("cdp.Connect: %v", err)
	}
	defer func() {
		_, _ = client.Call(context.Background(), "Browser.close", nil)
		_ = client.Close()
	}()

	// Log in immediately
	time.Sleep(500 * time.Millisecond)
	_ = client.EvalJSON(ctx, 0, `document.getElementById('loginBtn').click()`, nil)
	time.Sleep(300 * time.Millisecond)

	runner := scraper.NewRunner(cfg, nil, nil)
	runner.AttachClient(client)
	if err := runner.RunScrape(ctx, false); err != nil {
		t.Fatalf("RunScrape with partial export fallback failed: %v", err)
	}

	snap := runner.Snapshot()
	if snap.DatasetSummary == nil || snap.DatasetSummary.ThisMonthSource != "翻页抓取" || snap.DatasetSummary.LastMonthSource != "翻页抓取" {
		t.Fatalf("expected automatic fallback to 翻页抓取 on partial export, got %+v", snap.DatasetSummary)
	}

	ds, _ := runner.Dataset()
	if ds.TotalValidRows != 28 {
		t.Fatalf("expected full 28 valid rows after fallback pagination, got %d", ds.TotalValidRows)
	}
}

func TestE2E_RuoYiElementUI_MultiPageAndLogin(t *testing.T) {
	bp, err := browser.Locate("")
	if err != nil {
		t.Skipf("no chrome/edge found for E2E test: %v", err)
	}

	srv := mockserver.NewRuoYiElementUIServer()
	defer srv.Close()

	cfg := config.Default()
	cfg.TargetURL = srv.URL + "/index"
	cfg.ScrapeMode = "pagination"
	cfg.AutoMaximizePageSize = false // Force multi-page traversal (5/page -> 5 pages this month, 3 pages last month)
	cfg.PageWaitMs = 200

	profileDir := filepath.Join(t.TempDir(), "ruoyi-profile")
	inst, err := browser.LaunchTargetBrowser(bp, cfg.TargetURL, profileDir, true)
	if err != nil {
		t.Fatalf("LaunchTargetBrowser: %v", err)
	}
	defer func() {
		inst.Kill()
		time.Sleep(250 * time.Millisecond)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	target, err := cdp.WaitForPageTarget(ctx, inst.DebugPort, "127.0.0.1")
	if err != nil {
		t.Fatalf("WaitForPageTarget: %v", err)
	}
	client, err := cdp.Connect(ctx, target.WebSocketDebuggerURL)
	if err != nil {
		t.Fatalf("cdp.Connect: %v", err)
	}
	defer func() {
		_, _ = client.Call(context.Background(), "Browser.close", nil)
		_ = client.Close()
	}()

	completed := make(chan struct{}, 1)
	runner := scraper.NewRunner(cfg, nil, func() {
		completed <- struct{}{}
	})
	runner.AttachClient(client)

	errCh := make(chan error, 1)
	go func() {
		errCh <- runner.WaitForLoginAndRun(ctx)
	}()

	time.Sleep(1500 * time.Millisecond)
	var loginClicked bool
	if err := client.EvalJSON(ctx, 0, `(() => { const b = document.getElementById('loginBtn'); if (b) { b.click(); return true; } return false; })()`, &loginClicked); err != nil || !loginClicked {
		t.Fatalf("simulate manual login failed: err=%v clicked=%v", err, loginClicked)
	}

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("WaitForLoginAndRun failed: %v", err)
		}
	case <-ctx.Done():
		t.Fatalf("timed out waiting for E2E scrape: %+v", runner.Snapshot())
	}

	select {
	case <-completed:
	case <-time.After(2 * time.Second):
		t.Fatalf("onComplete popup callback was not invoked")
	}

	var wrongTagsClick bool
	_ = client.EvalJSON(ctx, 0, `!!window.__wrongTagsClick`, &wrongTagsClick)
	if wrongTagsClick {
		t.Fatalf("scraper clicked decoy TagsView chip instead of left sidebar menu!")
	}

	ds, ok := runner.Dataset()
	if !ok {
		t.Fatalf("expected dataset to be populated")
	}
	if ds.ThisMonthPages != 5 || ds.LastMonthPages != 3 || ds.TotalValidRows != 28 {
		t.Fatalf("unexpected pagination counts: thisPages=%d lastPages=%d valid=%d", ds.ThisMonthPages, ds.LastMonthPages, ds.TotalValidRows)
	}

	// Test AutoMaximizePageSize = true path in pagination mode
	cfg.AutoMaximizePageSize = true
	runner.UpdateConfig(cfg)
	if err := runner.RunScrape(ctx, true); err != nil {
		t.Fatalf("second scrape with AutoMaximizePageSize=true failed: %v", err)
	}
	dsFast, _ := runner.Dataset()
	if dsFast.ThisMonthPages != 1 || dsFast.LastMonthPages != 1 || dsFast.TotalValidRows != 28 {
		t.Fatalf("unexpected fast pagination results: this=%d last=%d valid=%d", dsFast.ThisMonthPages, dsFast.LastMonthPages, dsFast.TotalValidRows)
	}
}

func TestE2E_LayuiNestedIframe_HiddenTabIgnored(t *testing.T) {
	bp, err := browser.Locate("")
	if err != nil {
		t.Skipf("no chrome/edge found for E2E test: %v", err)
	}

	srv := mockserver.NewLayuiIframeServer()
	defer srv.Close()

	cfg := config.Default()
	cfg.TargetURL = srv.URL + "/index"
	cfg.PageWaitMs = 200
	// Keep default export_first to also prove graceful fallback when a backend has no 导出 button!

	profileDir := filepath.Join(t.TempDir(), "layui-profile")
	inst, err := browser.LaunchTargetBrowser(bp, cfg.TargetURL, profileDir, true)
	if err != nil {
		t.Fatalf("LaunchTargetBrowser: %v", err)
	}
	defer func() {
		inst.Kill()
		time.Sleep(250 * time.Millisecond)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()

	target, err := cdp.WaitForPageTarget(ctx, inst.DebugPort, "127.0.0.1")
	if err != nil {
		t.Fatalf("WaitForPageTarget: %v", err)
	}
	client, err := cdp.Connect(ctx, target.WebSocketDebuggerURL)
	if err != nil {
		t.Fatalf("cdp.Connect: %v", err)
	}
	defer func() {
		_, _ = client.Call(context.Background(), "Browser.close", nil)
		_ = client.Close()
	}()

	runner := scraper.NewRunner(cfg, nil, nil)
	runner.AttachClient(client)

	if err := runner.RunScrape(ctx, false); err != nil {
		t.Fatalf("Layui iframe RunScrape failed: %v", err)
	}

	ds, ok := runner.Dataset()
	if !ok {
		t.Fatalf("expected dataset")
	}
	if _, leaked := ds.Members["99999999999"]; leaked {
		t.Fatalf("scraped hidden decoy iframe row 99999999999!")
	}
	ms := ds.Members["13800138005"]
	if ms.TotalCount != 3 || ms.ThisMonthCount != 2 || ms.LastMonthCount != 1 {
		t.Fatalf("unexpected counts in Layui iframe test: %+v", ms)
	}
}
