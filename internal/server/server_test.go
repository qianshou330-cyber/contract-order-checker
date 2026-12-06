package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"contract-order-checker/internal/config"
	"contract-order-checker/internal/scraper"
)

func TestServerEndpointsAndEmbeddedUI(t *testing.T) {
	cfg := config.Default()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	runner := scraper.NewRunner(cfg, nil, nil)

	srv, err := New(runner, ActionHooks{ConfigPath: cfgPath})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	srv.Start()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	// 1. Embedded HTML UI served on /
	resp, err := http.Get(srv.URL() + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "期货跟单核对助手") {
		t.Fatalf("unexpected UI response: status=%d", resp.StatusCode)
	}

	// 2. GET & PUT /api/config persists to disk
	cfg.DefaultMaxCount = 12
	payload, _ := json.Marshal(cfg)
	req, _ := http.NewRequest(http.MethodPut, srv.URL()+"/api/config", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT /api/config: %v", err)
	}
	putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/config status=%d", putResp.StatusCode)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil || loaded.DefaultMaxCount != 12 {
		t.Fatalf("expected persisted DefaultMaxCount=12, got %+v err=%v", loaded, err)
	}

	// 3. GET /api/status
	stResp, err := http.Get(srv.URL() + "/api/status")
	if err != nil {
		t.Fatalf("GET /api/status: %v", err)
	}
	stResp.Body.Close()
	if stResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/status status=%d", stResp.StatusCode)
	}

	// 4. POST /api/import-files directly imports a local spreadsheet (with 交易金额)
	var mBuf bytes.Buffer
	mw := multipart.NewWriter(&mBuf)
	fw, _ := mw.CreateFormFile("files", "本月订单.csv")
	_, _ = fw.Write([]byte("会员账号,产品名称,结束时间,交易金额\n13800138001,XAU,2026-12-05 13:10:15,1000\n13800138001,BTC,2026-12-05 20:05:15,5000\n13800138009,ETH,2026-12-05 21:05:30,18888.50\n"))
	mw.Close()

	impResp, err := http.Post(srv.URL()+"/api/import-files", mw.FormDataContentType(), &mBuf)
	if err != nil {
		t.Fatalf("POST /api/import-files: %v", err)
	}
	impBody, _ := io.ReadAll(impResp.Body)
	impResp.Body.Close()
	if impResp.StatusCode != http.StatusOK || !strings.Contains(string(impBody), `"total_valid_rows":1`) {
		t.Fatalf("unexpected import response: status=%d body=%s", impResp.StatusCode, string(impBody))
	}

	// 5. GET /api/value-added/date-check & POST /api/value-added/audit
	dcResp, err := http.Get(srv.URL() + "/api/value-added/date-check?date=2026-12-05")
	if err != nil {
		t.Fatalf("GET /api/value-added/date-check: %v", err)
	}
	dcBody, _ := io.ReadAll(dcResp.Body)
	dcResp.Body.Close()
	if dcResp.StatusCode != http.StatusOK || !strings.Contains(string(dcBody), `"eligible":true`) {
		t.Fatalf("unexpected date-check response: %s", string(dcBody))
	}

	auditPayload := `{"raw_whitelist":"13800138001","target_date":"2026-12-05","allow_non_holiday":false,"smart_extract":true,"sort_by":"amount_desc"}`
	audResp, err := http.Post(srv.URL()+"/api/value-added/audit", "application/json", strings.NewReader(auditPayload))
	if err != nil {
		t.Fatalf("POST /api/value-added/audit: %v", err)
	}
	audBody, _ := io.ReadAll(audResp.Body)
	audResp.Body.Close()
	if audResp.StatusCode != http.StatusOK || !strings.Contains(string(audBody), `"unauthorized_count":1`) || !strings.Contains(string(audBody), `"18888.50"`) {
		t.Fatalf("unexpected audit response: status=%d body=%s", audResp.StatusCode, string(audBody))
	}
}
