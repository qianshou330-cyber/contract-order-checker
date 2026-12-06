package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"2.1.0", "2.1.0", 0},
		{"v2.2.0", "2.1.9", 1},
		{"2.10.0", "2.2.0", 1},
		{"2.1.0", "2.1.0-dev", 1},
		{"2.1.0-dev", "2.1.0", -1},
		{"1.9.9", "2.0.0", -1},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckDownloadVerifyAndAtomicSwap(t *testing.T) {
	fakeNewExe := append([]byte("MZ"), []byte("FAKE_NEW_WINDOWS_BINARY_PAYLOAD_v2.2.0")...)
	sum := sha256.Sum256(fakeNewExe)
	goodSHA := hex.EncodeToString(sum[:])

	var srvURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/bad/latest.json", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "mirror down", http.StatusBadGateway)
	})
	mux.HandleFunc("/good/latest.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Manifest{
			Version:      "2.2.0",
			PublishedAt:  "2026-12-06T04:00:00Z",
			Notes:        "新增极速导出与在线更新",
			AssetName:    "contract-order-checker-win64.exe",
			SHA256:       goodSHA,
			DownloadURLs: []string{srvURL + "/tampered.exe", srvURL + "/good.exe"},
		})
	})
	mux.HandleFunc("/tampered.exe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("MZ_CORRUPTED_OR_TAMPERED_DATA"))
	})
	mux.HandleFunc("/good.exe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(fakeNewExe)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL

	// 1. CheckLatest should automatically skip failing first mirror and read second mirror
	opts := Options{
		HTTPClient:      srv.Client(),
		ManifestURLs:    []string{srvURL + "/bad/latest.json", srvURL + "/good/latest.json"},
		VerifyPEHeader:  true,
		SkipAPIFallback: true,
	}
	info, err := CheckLatest(context.Background(), "2.1.0", "owner/repo", nil, opts)
	if err != nil {
		t.Fatalf("CheckLatest failed: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "2.2.0" || info.SHA256 != goodSHA {
		t.Fatalf("unexpected UpdateInfo: %+v", info)
	}

	// 2. DownloadAndApply should reject tampered first URL via SHA-256 and succeed on second URL
	tmpDir := t.TempDir()
	exePath := filepath.Join(tmpDir, "checker.exe")
	if err := os.WriteFile(exePath, []byte("MZ_OLD_BINARY_v2.1.0"), 0o755); err != nil {
		t.Fatalf("write old exe: %v", err)
	}

	var progressCalls int
	err = DownloadAndApply(context.Background(), exePath, info, nil, opts, func(dl, total int64) {
		progressCalls++
	})
	if err != nil {
		t.Fatalf("DownloadAndApply failed: %v", err)
	}
	if progressCalls == 0 {
		t.Fatalf("expected progress callback invocations")
	}

	// Verify swapped binary matches fakeNewExe and old binary was preserved as .old
	gotNew, err := os.ReadFile(exePath)
	if err != nil || string(gotNew) != string(fakeNewExe) {
		t.Fatalf("new exe content mismatch: err=%v got=%q", err, string(gotNew))
	}
	gotOld, err := os.ReadFile(exePath + ".old")
	if err != nil || !strings.Contains(string(gotOld), "OLD_BINARY") {
		t.Fatalf("old exe backup mismatch: err=%v got=%q", err, string(gotOld))
	}

	// 3. Reject when ALL download URLs have mismatched SHA-256 (must NOT overwrite original!)
	badInfo := info
	badInfo.DownloadURLs = []string{srvURL + "/tampered.exe"}
	if err := DownloadAndApply(context.Background(), exePath, badInfo, nil, opts, nil); err == nil {
		t.Fatalf("expected SHA-256 mismatch error")
	}
	stillGood, _ := os.ReadFile(exePath)
	if string(stillGood) != string(fakeNewExe) {
		t.Fatalf("original exe was corrupted after failed SHA-256 check!")
	}
}
