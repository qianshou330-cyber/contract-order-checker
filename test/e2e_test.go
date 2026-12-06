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

func TestE2E_RuoYiElementUI_ValueAddedTodayStealers(t *testing.T) {
	bp, err := browser.Locate("")
	if err != nil {
		t.Skipf("no chrome/edge found for E2E test: %v", err)
	}

	srv := mockserver.NewRuoYiElementUIServer()
	defer srv.Close()

	cfg := config.Default()
	cfg.TargetURL = srv.URL + "/index"
	cfg.AutoMaximizePageSize = false // 5 rows/page -> 6 pages total; 2026-12-05 rows end on page 3, page 4 is strictly older -> early stop!
	cfg.PageWaitMs = 200

	profileDir := filepath.Join(t.TempDir(), "ruoyi-va-profile")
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

	// Simulate login first
	time.Sleep(500 * time.Millisecond)
	_ = client.EvalJSON(ctx, 0, `document.getElementById('loginBtn').click()`, nil)
	time.Sleep(300 * time.Millisecond)

	completed := make(chan struct{}, 1)
	runner := scraper.NewRunner(cfg, nil, func() {
		completed <- struct{}{}
	})
	runner.AttachClient(client)

	// Scrape ONLY Saturday 2026-12-05 value-added orders
	if err := runner.RunScrapeTodayValueAdded(ctx, false, "2026-12-05"); err != nil {
		t.Fatalf("RunScrapeTodayValueAdded failed: %v", err)
	}

	select {
	case <-completed:
	case <-time.After(2 * time.Second):
		t.Fatalf("onComplete callback not invoked")
	}

	// Verify Export button was NEVER clicked!
	var exportClicked bool
	_ = client.EvalJSON(ctx, 0, `!!window.__exportClicked`, &exportClicked)
	if exportClicked {
		t.Fatalf("scraper clicked unauthorized Export button!")
	}

	snap := runner.Snapshot()
	if snap.ActiveTabHint != "valueAdded" {
		t.Fatalf("expected ActiveTabHint=valueAdded, got %q", snap.ActiveTabHint)
	}
	if snap.ValueAddedSummary == nil {
		t.Fatalf("expected ValueAddedSummary")
	}
	// Total pages is 6 (26 rows @ 5/page); 2026-12-05 ends on page 3, page 4 is all <= 2026-12-04 -> early stop at page 4 (< 6)!
	if snap.ValueAddedSummary.PagesScraped >= 6 {
		t.Fatalf("expected Date Early-Stop before scanning all 6 pages, got %d pages", snap.ValueAddedSummary.PagesScraped)
	}

	vaDS, ok := runner.ValueAddedDataset("2026-12-05", false)
	if !ok {
		t.Fatalf("expected ValueAddedDataset")
	}
	if vaDS.MatchedOrders != 4 || vaDS.UniqueMembers != 3 || vaDS.TotalAmountText != "78137.28" {
		t.Fatalf("unexpected value-added dataset: orders=%d members=%d amount=%s",
			vaDS.MatchedOrders, vaDS.UniqueMembers, vaDS.TotalAmountText)
	}

	// Paste eligible whitelist (13800138001 ordered BTC 15191.12; 13800138002 did not order)
	rep := analyzer.AuditValueAddedWhitelist("13800138001\n13800138002\n", vaDS, true, "amount_desc")
	if rep.UnauthorizedCount != 2 || rep.UnauthorizedOrderCount != 3 || rep.UnauthorizedAmountText != "62946.16" {
		t.Fatalf("unexpected stealer audit summary: count=%d orders=%d amount=%s",
			rep.UnauthorizedCount, rep.UnauthorizedOrderCount, rep.UnauthorizedAmountText)
	}
	if rep.Unauthorized[0].Account != "13800138008" || rep.Unauthorized[0].TotalAmountText != "42502.53" {
		t.Fatalf("unexpected top stealer: %+v", rep.Unauthorized[0])
	}
	if rep.Unauthorized[1].Account != "13800138009" || rep.Unauthorized[1].TotalAmountText != "20443.63" || rep.Unauthorized[1].OrderCount != 2 {
		t.Fatalf("unexpected second stealer: %+v", rep.Unauthorized[1])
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
	cfg.AutoMaximizePageSize = false // 26 rows @ 5/page = 6 pages this month, 13 rows = 3 pages last month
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

	// Verify neither TagsView decoy nor Export button was clicked
	var wrongTagsClick, exportClicked bool
	_ = client.EvalJSON(ctx, 0, `!!window.__wrongTagsClick`, &wrongTagsClick)
	_ = client.EvalJSON(ctx, 0, `!!window.__exportClicked`, &exportClicked)
	if wrongTagsClick {
		t.Fatalf("scraper clicked decoy TagsView chip instead of left sidebar menu!")
	}
	if exportClicked {
		t.Fatalf("scraper clicked unauthorized Export button!")
	}

	ds, ok := runner.Dataset()
	if !ok {
		t.Fatalf("expected dataset to be populated")
	}
	if ds.ThisMonthPages != 6 || ds.LastMonthPages != 3 || ds.TotalValidRows != 28 {
		t.Fatalf("unexpected pagination counts: thisPages=%d lastPages=%d valid=%d", ds.ThisMonthPages, ds.LastMonthPages, ds.TotalValidRows)
	}

	// Verify ValueAddedDataset is ALSO instantly available from cached raw rows!
	vaDS, vaOK := runner.ValueAddedDataset("2026-12-05", false)
	if !vaOK || vaDS.MatchedOrders != 4 || vaDS.TotalAmountText != "78137.28" {
		t.Fatalf("expected cached value-added dataset from regular scrape, got ok=%v orders=%d amt=%s", vaOK, vaDS.MatchedOrders, vaDS.TotalAmountText)
	}

	// Also verify AutoMaximizePageSize = true boosts pagination to 1 page per month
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
