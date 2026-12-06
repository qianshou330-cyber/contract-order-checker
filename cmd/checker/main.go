package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"contract-order-checker/internal/browser"
	"contract-order-checker/internal/cdp"
	"contract-order-checker/internal/config"
	"contract-order-checker/internal/scraper"
	"contract-order-checker/internal/server"
	"contract-order-checker/internal/updater"
	"contract-order-checker/internal/version"
)

const appWindowTitle = "期货跟单核对助手"

type appController struct {
	mu           sync.Mutex
	exePath      string
	cfgPath      string
	browserPath  string
	runner       *scraper.Runner
	srv          *server.Server
	targetInst   *browser.Instance
	cdpClient    *cdp.Client
	waitCancel   context.CancelFunc
	scrapeCancel context.CancelFunc
	rootCtx      context.Context
	rootCancel   context.CancelFunc

	updateMu     sync.Mutex
	updateStatus updater.UpdateStatus
	updating     bool
}

func (a *appController) getUpdateStatus() updater.UpdateStatus {
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	return a.updateStatus
}

func (a *appController) setUpdateStatus(st updater.UpdateStatus) {
	st.CurrentVersion = version.Version
	a.updateMu.Lock()
	a.updateStatus = st
	a.updateMu.Unlock()
	if a.srv != nil {
		a.srv.BroadcastUpdate(st)
	}
}

func (a *appController) checkUpdate(silent bool) (updater.UpdateStatus, error) {
	cfg := a.runner.Config()
	a.setUpdateStatus(updater.UpdateStatus{
		State:   "checking",
		Message: "正在检查 GitHub 最新版本...",
	})

	info, err := updater.CheckLatest(a.rootCtx, version.Version, cfg.UpdateRepo, cfg.UpdateMirrors, updater.DefaultOptions())
	if err != nil {
		st := updater.UpdateStatus{
			State:   "idle",
			Message: "",
		}
		if !silent {
			st.State = "error"
			st.Error = err.Error()
			st.Message = "检查更新失败：" + err.Error()
		}
		a.setUpdateStatus(st)
		return a.getUpdateStatus(), err
	}

	if info.HasUpdate {
		a.setUpdateStatus(updater.UpdateStatus{
			State:   "available",
			Message: fmt.Sprintf("发现新版本 v%s（当前 v%s），可一键在线更新！", info.LatestVersion, info.CurrentVersion),
			Info:    &info,
		})
	} else {
		st := updater.UpdateStatus{
			State:   "up_to_date",
			Message: fmt.Sprintf("当前已是最新版本（v%s）", version.Version),
			Info:    &info,
		}
		if silent {
			st.State = "idle"
			st.Message = ""
		}
		a.setUpdateStatus(st)
	}
	return a.getUpdateStatus(), nil
}

func (a *appController) applyUpdate() error {
	a.updateMu.Lock()
	if a.updating {
		a.updateMu.Unlock()
		return errors.New("正在下载更新中，请稍候...")
	}
	info := a.updateStatus.Info
	if info == nil || !info.HasUpdate {
		a.updateMu.Unlock()
		return errors.New("当前没有可安装的新版本，请先点击检查更新")
	}
	infoCopy := *info
	a.updating = true
	a.updateMu.Unlock()

	cfg := a.runner.Config()
	go func() {
		defer func() {
			a.updateMu.Lock()
			a.updating = false
			a.updateMu.Unlock()
		}()

		a.setUpdateStatus(updater.UpdateStatus{
			State:   "downloading",
			Message: fmt.Sprintf("正在下载 v%s 更新包...", infoCopy.LatestVersion),
			Info:    &infoCopy,
		})

		applyRes, err := updater.DownloadAndApply(
			a.rootCtx,
			a.exePath,
			infoCopy,
			cfg.UpdateMirrors,
			updater.DefaultOptions(),
			func(downloaded, total int64) {
				pct := 0
				if total > 0 {
					pct = int(downloaded * 100 / total)
					if pct > 100 {
						pct = 100
					}
				}
				a.setUpdateStatus(updater.UpdateStatus{
					State:           "downloading",
					Message:         fmt.Sprintf("正在下载 v%s 更新包（%d%%）...", infoCopy.LatestVersion, pct),
					ProgressPct:     pct,
					DownloadedBytes: downloaded,
					TotalBytes:      total,
					Info:            &infoCopy,
				})
			},
		)
		if err != nil {
			a.setUpdateStatus(updater.UpdateStatus{
				State:   "error",
				Error:   err.Error(),
				Message: "在线更新失败：" + err.Error(),
				Info:    &infoCopy,
			})
			return
		}

		if applyRes.Mode == "helper_handoff" {
			a.setUpdateStatus(updater.UpdateStatus{
				State:       "restarting",
				Message:     fmt.Sprintf("v%s 校验通过（检测到目录占用，已切换安全退出替换模式），正在自动替换并重启新版...", infoCopy.LatestVersion),
				ProgressPct: 100,
				Info:        &infoCopy,
			})
			time.Sleep(450 * time.Millisecond)
			if err := updater.LaunchApplyHelper(applyRes.StagedPath, a.exePath, os.Getpid()); err != nil {
				a.setUpdateStatus(updater.UpdateStatus{
					State:   "error",
					Error:   err.Error(),
					Message: "启动更新接力程序失败：" + err.Error(),
					Info:    &infoCopy,
				})
				return
			}
			time.Sleep(250 * time.Millisecond)
			a.rootCancel()
			return
		}

		a.setUpdateStatus(updater.UpdateStatus{
			State:       "restarting",
			Message:     fmt.Sprintf("v%s 校验通过并替换完成，正在自动重启新版程序...", infoCopy.LatestVersion),
			ProgressPct: 100,
			Info:        &infoCopy,
		})

		time.Sleep(600 * time.Millisecond)
		if err := updater.RelaunchSelf(a.exePath); err != nil {
			a.setUpdateStatus(updater.UpdateStatus{
				State:   "error",
				Error:   err.Error(),
				Message: "更新文件已替换，请手动重新双击打开软件：" + err.Error(),
				Info:    &infoCopy,
			})
			return
		}
		time.Sleep(500 * time.Millisecond)
		a.rootCancel()
	}()
	return nil
}

func (a *appController) launchAndAttachTarget() error {
	a.mu.Lock()
	if a.waitCancel != nil {
		a.waitCancel()
		a.waitCancel = nil
	}
	if a.cdpClient != nil {
		_ = a.cdpClient.Close()
		a.cdpClient = nil
	}
	cfg := a.runner.Config()
	bp := a.browserPath
	if cfg.BrowserPath != "" {
		if loc, err := browser.Locate(cfg.BrowserPath); err == nil {
			bp = loc
			a.browserPath = loc
		}
	}
	a.mu.Unlock()

	if strings.TrimSpace(cfg.TargetURL) == "" {
		a.runner.SetNotice("首次运行请先点击右上角「⚙ 规则设置」填写后台网址并保存（或直接点「📂 导入 Excel」本地核对）")
		return nil
	}
	if bp == "" {
		return fmt.Errorf("未找到可用的 Edge 或 Chrome 浏览器")
	}

	profileDir := filepath.Join(browser.DefaultProfileBase(), "target-profile")
	inst, err := browser.LaunchTargetBrowser(bp, cfg.TargetURL, profileDir, false)
	if err != nil {
		return err
	}

	a.mu.Lock()
	a.targetInst = inst
	a.mu.Unlock()

	preferHost := ""
	if u, err := url.Parse(cfg.TargetURL); err == nil && u.Host != "" {
		preferHost = u.Host
	}

	attachCtx, cancel := context.WithTimeout(a.rootCtx, 25*time.Second)
	defer cancel()

	target, err := cdp.WaitForPageTarget(attachCtx, inst.DebugPort, preferHost)
	if err != nil {
		return fmt.Errorf("连接浏览器调试端口失败: %w", err)
	}
	client, err := cdp.Connect(attachCtx, target.WebSocketDebuggerURL)
	if err != nil {
		return fmt.Errorf("建立浏览器控制通道失败: %w", err)
	}

	a.mu.Lock()
	a.cdpClient = client
	waitCtx, wCancel := context.WithCancel(a.rootCtx)
	a.waitCancel = wCancel
	a.mu.Unlock()

	a.runner.AttachClient(client)
	go func() {
		_ = a.runner.WaitForLoginAndRun(waitCtx)
	}()
	return nil
}

func (a *appController) triggerScrape(fromCurrentPage bool) error {
	a.mu.Lock()
	if a.waitCancel != nil {
		a.waitCancel()
		a.waitCancel = nil
	}
	if a.scrapeCancel != nil {
		a.scrapeCancel()
		a.scrapeCancel = nil
	}
	sCtx, sCancel := context.WithCancel(a.rootCtx)
	a.scrapeCancel = sCancel
	a.mu.Unlock()

	go func() {
		_ = a.runner.RunScrape(sCtx, fromCurrentPage)
	}()
	return nil
}

func (a *appController) triggerValueAddedScrape(fromCurrentPage bool, targetDate string) error {
	a.mu.Lock()
	if a.waitCancel != nil {
		a.waitCancel()
		a.waitCancel = nil
	}
	if a.scrapeCancel != nil {
		a.scrapeCancel()
		a.scrapeCancel = nil
	}
	sCtx, sCancel := context.WithCancel(a.rootCtx)
	a.scrapeCancel = sCancel
	a.mu.Unlock()

	go func() {
		_ = a.runner.RunScrapeTodayValueAdded(sCtx, fromCurrentPage, targetDate)
	}()
	return nil
}

func (a *appController) popupCheckerWindow() {
	if browser.BringWindowByTitleToFront(appWindowTitle) {
		return
	}
	a.mu.Lock()
	bp := a.browserPath
	srvURL := ""
	if a.srv != nil {
		srvURL = a.srv.URL()
	}
	a.mu.Unlock()
	if bp != "" && srvURL != "" {
		uiProfile := filepath.Join(browser.DefaultProfileBase(), "ui-profile")
		_, _ = browser.LaunchAppWindow(bp, srvURL, uiProfile)
	}
}

func parseInternalUpdateArgs(args []string) (applyTarget string, waitPID int, cleanupTemp string) {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--apply-update-target":
			if i+1 < len(args) {
				applyTarget = args[i+1]
				i++
			}
		case "--wait-pid":
			if i+1 < len(args) {
				waitPID, _ = strconv.Atoi(args[i+1])
				i++
			}
		case "--cleanup-temp":
			if i+1 < len(args) {
				cleanupTemp = args[i+1]
				i++
			}
		}
	}
	return
}

func main() {
	exePath, _ := os.Executable()
	applyTarget, waitPID, cleanupTemp := parseInternalUpdateArgs(os.Args[1:])
	if applyTarget != "" {
		if err := updater.RunApplyUpdateHelper(exePath, applyTarget, waitPID); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	sigCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	rootCtx, rootCancel := context.WithCancel(sigCtx)
	defer rootCancel()

	updater.CleanupOldBinary(exePath, cleanupTemp)

	cfgPath := config.DefaultConfigPath()
	cfg, _ := config.Load(cfgPath)

	browserPath, locateErr := browser.Locate(cfg.BrowserPath)

	ctrl := &appController{
		exePath:      exePath,
		cfgPath:      cfgPath,
		browserPath:  browserPath,
		rootCtx:      rootCtx,
		rootCancel:   rootCancel,
		updateStatus: updater.UpdateStatus{State: "idle", CurrentVersion: version.Version},
	}

	var srv *server.Server
	runner := scraper.NewRunner(
		cfg,
		func(snap scraper.StatusSnapshot) {
			if srv != nil {
				srv.BroadcastStatus(snap)
			}
		},
		func() {
			ctrl.popupCheckerWindow()
		},
	)
	runner.SetOnLoggedIn(func() {
		ctrl.popupCheckerWindow()
	})
	ctrl.runner = runner

	var err error
	srv, err = server.New(runner, server.ActionHooks{
		StartAfterLogin: func() error {
			return ctrl.triggerScrape(false)
		},
		ScrapeCurrentPage: func() error {
			return ctrl.triggerScrape(true)
		},
		Rescrape: func() error {
			return ctrl.triggerScrape(false)
		},
		ScrapeValueAdded: func(fromCurrentPage bool, targetDate string) error {
			return ctrl.triggerValueAddedScrape(fromCurrentPage, targetDate)
		},
		ReopenBrowser: func() error {
			return ctrl.launchAndAttachTarget()
		},
		OnConfigSaved: func(newCfg config.Config) {
			ctrl.mu.Lock()
			hasClient := ctrl.cdpClient != nil
			ctrl.mu.Unlock()
			if !hasClient && strings.TrimSpace(newCfg.TargetURL) != "" {
				if err := ctrl.launchAndAttachTarget(); err != nil {
					runner.ReportError(fmt.Errorf("打开后台浏览器失败：%w", err))
				}
			}
		},
		GetUpdateStatus: func() updater.UpdateStatus {
			return ctrl.getUpdateStatus()
		},
		CheckUpdate: func() (updater.UpdateStatus, error) {
			return ctrl.checkUpdate(false)
		},
		ApplyUpdate: func() error {
			return ctrl.applyUpdate()
		},
		ConfigPath: cfgPath,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "启动本地界面服务失败: %v\n", err)
		os.Exit(1)
	}
	ctrl.srv = srv
	srv.Start()

	if locateErr != nil {
		fmt.Fprintf(os.Stderr, "%v\n", locateErr)
		os.Exit(1)
	}

	// 1. Launch standalone desktop control/checker app window
	uiProfile := filepath.Join(browser.DefaultProfileBase(), "ui-profile")
	uiStartTime := time.Now()
	uiCmd, uiErr := browser.LaunchAppWindow(browserPath, srv.URL(), uiProfile)

	// 2. Launch target admin browser if TargetURL is configured (otherwise show friendly first-run prompt)
	go func() {
		time.Sleep(400 * time.Millisecond)
		if err := ctrl.launchAndAttachTarget(); err != nil {
			runner.ReportError(fmt.Errorf("打开后台浏览器失败：%w（可点右上角「规则设置」检查浏览器路径或点「打开后台」重试）", err))
		}
	}()

	// 3. Background silent update check 2 seconds after startup
	if cfg.AutoCheckUpdate {
		go func() {
			select {
			case <-time.After(2 * time.Second):
				_, _ = ctrl.checkUpdate(true)
			case <-rootCtx.Done():
			}
		}()
	}

	// Exit cleanly when the standalone UI window is closed by the user
	uiExited := make(chan struct{})
	if uiErr == nil && uiCmd != nil {
		go func() {
			_ = uiCmd.Wait()
			if time.Since(uiStartTime) > 3*time.Second {
				close(uiExited)
			}
		}()
	}

	select {
	case <-rootCtx.Done():
	case <-uiExited:
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	if ctrl.cdpClient != nil {
		_ = ctrl.cdpClient.Close()
	}
}
