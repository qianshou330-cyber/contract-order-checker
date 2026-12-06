package mockserver

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
)

type mockOrder struct {
	Acc        string
	Prod       string
	End        string
	Scientific bool
	SerialDate bool
}

func thisMonthOrders() []mockOrder {
	rows := []mockOrder{
		// 13800138001: 6 valid (incl. 2 at identical 13:10:15 slot + scientific notation & serial date coverage)
		{Acc: "13800138001", Prod: "XAU", End: "2026-12-05 13:10:15", Scientific: true},
		{Acc: "13800138001", Prod: "USOIL", End: "2026-12-05 13:10:15"},
		{Acc: "13800138001", Prod: "XAG", End: "2026-12-04 19:10:15", SerialDate: true},
		{Acc: "13800138001", Prod: "GBPUSD", End: "2026-12-03 13:10:15"},
		{Acc: "13800138001", Prod: "EURUSD", End: "2026-12-02 19:10:15"},
		{Acc: "13800138001", Prod: "XAU", End: "2026-12-01 13:10:15"},
		// Excluded rows for 13800138001
		{Acc: "13800138001", Prod: "BTC", End: "2026-12-05 19:10:15"},
		{Acc: "13800138001", Prod: "ETH/USDT", End: "2026-12-05 13:10:15"},
		{Acc: "13800138001", Prod: "XAU", End: "2026-12-05 13:10:14"},
	}
	// 13800138002: 6 valid this month
	for i := 1; i <= 6; i++ {
		t := "19:10:15"
		if i%2 == 1 {
			t = "13:10:15"
		}
		rows = append(rows, mockOrder{Acc: "13800138002", Prod: "XAU", End: fmt.Sprintf("2026-12-0%d %s", i, t)})
	}
	// 13800138003: 4 valid this month
	for i := 1; i <= 4; i++ {
		rows = append(rows, mockOrder{Acc: "13800138003", Prod: "XAG", End: fmt.Sprintf("2026-12-0%d 19:10:15", i)})
	}
	// 13800138004: only excluded rows (DOGE + wrong second)
	rows = append(rows,
		mockOrder{Acc: "13800138004", Prod: "DOGE", End: "2026-12-05 19:10:15"},
		mockOrder{Acc: "13800138004", Prod: "XAU", End: "2026-12-05 19:10:16"},
	)
	return rows
}

func lastMonthOrders() []mockOrder {
	var rows []mockOrder
	// 13800138001: 5 valid last month -> total 11
	for i := 10; i < 15; i++ {
		rows = append(rows, mockOrder{Acc: "13800138001", Prod: "XAU", End: fmt.Sprintf("2026-11-%d 13:10:15", i)})
	}
	// 13800138002: 4 valid last month -> total 10
	for i := 10; i < 14; i++ {
		rows = append(rows, mockOrder{Acc: "13800138002", Prod: "USOIL", End: fmt.Sprintf("2026-11-%d 19:10:15", i)})
	}
	// 13800138003: 3 valid last month -> total 7
	for i := 20; i < 23; i++ {
		rows = append(rows, mockOrder{Acc: "13800138003", Prod: "XAU", End: fmt.Sprintf("2026-11-%d 13:10:15", i)})
	}
	// Excluded last month
	rows = append(rows, mockOrder{Acc: "13800138004", Prod: "btc", End: "2026-11-18 13:10:15"})
	return rows
}

// BuildMockXLSX produces a real OOXML .xlsx file simulating RuoYi's ExcelUtil export.
func BuildMockXLSX(orders []mockOrder) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(content))
	}

	add("[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
</Types>`)
	add("xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets><sheet name="期货产品订单结算" sheetId="1" r:id="rId1"/></sheets>
</workbook>`)
	add("xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
</Relationships>`)
	add("xl/styles.xml", `<?xml version="1.0" encoding="UTF-8"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <numFmts count="1"><numFmt numFmtId="164" formatCode="yyyy-mm-dd hh:mm:ss"/></numFmts>
  <cellXfs count="2"><xf numFmtId="0"/><xf numFmtId="164"/></cellXfs>
</styleSheet>`)

	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	// Row 1 banner, Row 2 actual headers (testing multi-row header detection!)
	sb.WriteString(`<row r="1"><c r="A1" t="inlineStr"><is><t>期货产品订单结算数据</t></is></c></row>`)
	sb.WriteString(`<row r="2">` +
		`<c r="A2" t="inlineStr"><is><t>代理线</t></is></c>` +
		`<c r="B2" t="inlineStr"><is><t>会员账号</t></is></c>` +
		`<c r="C2" t="inlineStr"><is><t>产品名称</t></is></c>` +
		`<c r="D2" t="inlineStr"><is><t>实际买入时间</t></is></c>` +
		`<c r="E2" t="inlineStr"><is><t>买入时间</t></is></c>` +
		`<c r="F2" t="inlineStr"><is><t>结束时间</t></is></c>` +
		`</row>`)

	for i, o := range orders {
		r := i + 3
		sb.WriteString(fmt.Sprintf(`<row r="%d">`, r))
		sb.WriteString(fmt.Sprintf(`<c r="A%d" t="inlineStr"><is><t>代理A线</t></is></c>`, r))
		if o.Scientific && o.Acc == "13800138001" {
			sb.WriteString(fmt.Sprintf(`<c r="B%d"><v>1.3800138001E10</v></c>`, r))
		} else {
			sb.WriteString(fmt.Sprintf(`<c r="B%d" t="inlineStr"><is><t>%s</t></is></c>`, r, o.Acc))
		}
		sb.WriteString(fmt.Sprintf(`<c r="C%d" t="inlineStr"><is><t>%s</t></is></c>`, r, o.Prod))
		sb.WriteString(fmt.Sprintf(`<c r="D%d" t="inlineStr"><is><t>2026-12-05 18:00:00</t></is></c>`, r))
		sb.WriteString(fmt.Sprintf(`<c r="E%d" t="inlineStr"><is><t>2026-12-05 19:10:00</t></is></c>`, r))
		if o.SerialDate && o.End == "2026-12-04 19:10:15" {
			// 2026-12-04 19:10:15 -> days 46360 + 69015/86400
			sb.WriteString(fmt.Sprintf(`<c r="F%d" s="1"><v>%.16f</v></c>`, r, 46360.0+69015.0/86400.0))
		} else {
			sb.WriteString(fmt.Sprintf(`<c r="F%d" t="inlineStr"><is><t>%s</t></is></c>`, r, o.End))
		}
		sb.WriteString(`</row>`)
	}
	sb.WriteString(`</sheetData></worksheet>`)
	add("xl/worksheets/sheet1.xml", sb.String())
	_ = zw.Close()
	return buf.Bytes()
}

// NewRuoYiElementUIServer starts a mock admin backend faithfully replicating 模拟合约管理系统 (RuoYi-Vue + ElementUI),
// complete with login page, TopNav, Left Sidebar, decoy TagsView chip, split header/body el-table, decoy el-table__fixed,
// loading overlay, multi-page pagination, AND real .xlsx export with RuoYi .el-message-box confirmation dialog.
func NewRuoYiElementUIServer() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/index", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, ruoyiHTML)
	})
	mux.HandleFunc("/api/export", func(w http.ResponseWriter, r *http.Request) {
		month := r.URL.Query().Get("month")
		partial := r.URL.Query().Get("partial") == "1"
		var rows []mockOrder
		if month == "last" {
			rows = lastMonthOrders()
		} else {
			rows = thisMonthOrders()
		}
		if partial && len(rows) > 5 {
			rows = rows[:5] // Simulate broken backend exporting only current page (5 rows)
		}
		xlsx := BuildMockXLSX(rows)
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="orders_%s.xlsx"`, month))
		_, _ = w.Write(xlsx)
	})
	return httptest.NewServer(mux)
}

// NewLayuiIframeServer starts a mock admin backend using Layui nested iframes (including a hidden decoy tab iframe
// and a fixed-column duplicate DOM) to verify multi-frame visibility and Layui pagination.
func NewLayuiIframeServer() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/index", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, layuiHostHTML)
	})
	mux.HandleFunc("/orders-frame", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, layuiOrdersFrameHTML)
	})
	mux.HandleFunc("/decoy-frame", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, layuiDecoyFrameHTML)
	})
	return httptest.NewServer(mux)
}

const ruoyiHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8" />
<title>模拟合约管理系统</title>
<style>
  body { margin: 0; font-family: sans-serif; display: flex; min-height: 100vh; }
  .hidden { display: none !important; }
  #loginView { margin: auto; padding: 30px; border: 1px solid #ccc; }
  #appView { display: flex; width: 100%; }
  .sidebar-container { width: 210px; background: #304156; color: #fff; padding: 12px; }
  .sidebar-container .el-menu-item { padding: 10px; cursor: pointer; list-style: none; }
  .main-wrap { flex: 1; display: flex; flex-direction: column; }
  .navbar { height: 50px; border-bottom: 1px solid #e6e6e6; display: flex; align-items: center; padding: 0 16px; }
  .el-menu--horizontal { display: flex; list-style: none; gap: 16px; margin: 0; padding: 0; }
  .el-menu--horizontal .el-menu-item { cursor: pointer; padding: 8px 12px; }
  .tags-view-container { padding: 6px 16px; border-bottom: 1px solid #eee; display: flex; gap: 8px; }
  .tags-view-item { background: #409eff; color: #fff; padding: 3px 8px; font-size: 12px; }
  .app-main { padding: 16px; position: relative; }
  .toolbar { display: flex; gap: 8px; margin-bottom: 12px; align-items: center; }
  .el-table { position: relative; border: 1px solid #ebeef5; }
  .el-table table { width: 100%; border-collapse: collapse; }
  .el-table th, .el-table td { border: 1px solid #ebeef5; padding: 6px 8px; font-size: 13px; }
  .el-table__fixed { position: absolute; top: 0; left: 0; width: 180px; background: #fff; overflow: hidden; }
  .el-loading-mask { position: absolute; inset: 0; background: rgba(255,255,255,0.7); display: flex; align-items: center; justify-content: center; }
  .el-pagination { display: flex; align-items: center; gap: 8px; margin-top: 12px; }
  .el-pager { display: flex; list-style: none; gap: 4px; padding: 0; margin: 0; }
  .el-pager li { padding: 4px 8px; border: 1px solid #dcdfe6; cursor: pointer; }
  .el-pager li.active { background: #409eff; color: #fff; }
  .el-select-dropdown { position: fixed; bottom: 50px; left: 300px; background: #fff; border: 1px solid #ccc; padding: 4px; z-index: 999; }
  .el-select-dropdown__item { padding: 4px 10px; cursor: pointer; }
  .el-message-box__wrapper { position: fixed; inset: 0; background: rgba(0,0,0,0.4); display: flex; align-items: center; justify-content: center; z-index: 2000; }
  .el-message-box { background: #fff; padding: 18px; border-radius: 6px; width: 380px; }
  .el-message-box__btns { display: flex; justify-content: flex-end; gap: 8px; margin-top: 14px; }
</style>
</head>
<body>
  <div id="loginView">
    <h3>模拟合约管理系统 登录</h3>
    <input id="loginUser" type="text" placeholder="账号" />
    <input id="loginPass" type="password" placeholder="密码" />
    <button id="loginBtn" onclick="doLogin()">登录</button>
  </div>

  <div id="appView" class="hidden">
    <aside class="sidebar-container">
      <div style="font-weight:bold;margin-bottom:14px;">模拟合约管理系统</div>
      <ul id="sideMenu" class="el-menu el-menu--vertical" style="padding:0;"></ul>
    </aside>
    <div class="main-wrap">
      <header class="navbar">
        <div class="topmenu-container">
          <ul class="el-menu el-menu--horizontal">
            <li class="el-menu-item" onclick="selectTop('sys')">系统管理</li>
            <li class="el-menu-item" onclick="selectTop('user')">用户会员</li>
            <li class="el-menu-item" onclick="selectTop('contract')">秒级合约管理</li>
            <li class="el-menu-item" onclick="selectTop('trend')">走势管理</li>
          </ul>
        </div>
      </header>
      <div class="tags-view-container">
        <span class="tags-view-item">首页</span>
        <span class="tags-view-item" onclick="window.__wrongTagsClick=true">期货产品订单结算 ×</span>
      </div>
      <main class="app-main">
        <div id="homeHint">欢迎使用首页</div>
        <div id="ordersPage" class="hidden">
          <div class="toolbar">
            <button class="el-button el-button--primary">搜索</button>
            <button class="el-button">重置</button>
            <button class="el-button el-button--warning is-plain" onclick="openExportConfirm()"><span>导出</span></button>
            <button class="el-button" onclick="refreshData()">刷新</button>
            <button class="el-button" onclick="switchMonth('this')">本月</button>
            <button class="el-button" onclick="switchMonth('last')">上月</button>
            <div class="top-right-btn" style="margin-left:auto;">
              <button class="el-button is-circle" title="刷新" onclick="refreshData()"><i class="el-icon-refresh"></i></button>
            </div>
          </div>

          <div class="el-table">
            <div class="el-table__header-wrapper">
              <table>
                <thead>
                  <tr>
                    <th></th><th>代理线</th><th>会员账号</th><th>产品名称</th><th>交易方向</th>
                    <th>周期</th><th>杠杆</th><th>实际买入时间</th><th>买入时间</th><th>结束时间</th>
                    <th>交易金额</th><th class="gutter"></th>
                  </tr>
                </thead>
              </table>
            </div>
            <div class="el-table__body-wrapper">
              <table>
                <tbody id="tableBody"></tbody>
              </table>
            </div>
            <!-- Decoy fixed clone table that MUST be ignored to avoid double counting -->
            <div class="el-table__fixed">
              <table>
                <tbody id="fixedDecoyBody"></tbody>
              </table>
            </div>
          </div>

          <div class="el-pagination">
            <span class="el-pagination__total" id="pgTotal">共 0 条</span>
            <div class="el-pagination__sizes">
              <div class="el-select">
                <div class="el-input" onclick="toggleSizeDropdown()"><input id="sizeInput" readonly value="5条/页" /></div>
              </div>
            </div>
            <button class="btn-prev" id="btnPrev" onclick="goPage(state.page - 1)">&lt;</button>
            <ul class="el-pager" id="pagerList"></ul>
            <button class="btn-next" id="btnNext" onclick="goPage(state.page + 1)">&gt;</button>
          </div>

          <div class="el-select-dropdown hidden" id="sizeDropdown">
            <div class="el-select-dropdown__item" onclick="setPageSize(5)">5条/页</div>
            <div class="el-select-dropdown__item" onclick="setPageSize(10)">10条/页</div>
            <div class="el-select-dropdown__item" onclick="setPageSize(50)">50条/页</div>
          </div>
        </div>
        <div class="el-loading-mask hidden" id="loadingMask">加载中...</div>
      </main>
    </div>
  </div>

  <!-- RuoYi-Vue standard export confirmation MessageBox -->
  <div id="exportConfirmBox" class="el-message-box__wrapper hidden">
    <div class="el-message-box">
      <div>是否确认导出所有期货产品订单结算数据项？</div>
      <div class="el-message-box__btns">
        <button class="el-button" onclick="closeExportConfirm()">取消</button>
        <button class="el-button el-button--primary" onclick="confirmAndDownloadExport()">确定</button>
      </div>
    </div>
  </div>

<script>
const THIS_MONTH_ROWS = [];
THIS_MONTH_ROWS.push({ acc: '1380013\n8001', prod: 'XAU', end: '2026-12-05 13:10:15' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'USOIL', end: '2026-12-05 13:10:15' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'XAG', end: '2026-12-04 19:10:15' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'GBPUSD', end: '2026-12-03 13:10:15' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'EURUSD', end: '2026-12-02 19:10:15' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'XAU', end: '2026-12-01 13:10:15' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'BTC', end: '2026-12-05 19:10:15' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'ETH/USDT', end: '2026-12-05 13:10:15' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'XAU', end: '2026-12-05 13:10:14' });
for (let i = 1; i <= 6; i++) {
  THIS_MONTH_ROWS.push({ acc: '1380013\n8002', prod: 'XAU', end: '2026-12-0' + i + (i % 2 ? ' 13:10:15' : ' 19:10:15') });
}
for (let i = 1; i <= 4; i++) {
  THIS_MONTH_ROWS.push({ acc: '13800138003', prod: 'XAG', end: '2026-12-0' + i + ' 19:10:15' });
}
THIS_MONTH_ROWS.push({ acc: '13800138004', prod: 'DOGE', end: '2026-12-05 19:10:15' });
THIS_MONTH_ROWS.push({ acc: '13800138004', prod: 'XAU', end: '2026-12-05 19:10:16' });

const LAST_MONTH_ROWS = [];
for (let i = 10; i < 15; i++) {
  LAST_MONTH_ROWS.push({ acc: '13800138001', prod: 'XAU', end: '2026-11-' + i + ' 13:10:15' });
}
for (let i = 10; i < 14; i++) {
  LAST_MONTH_ROWS.push({ acc: '13800138002', prod: 'USOIL', end: '2026-11-' + i + ' 19:10:15' });
}
for (let i = 20; i < 23; i++) {
  LAST_MONTH_ROWS.push({ acc: '13800138003', prod: 'XAU', end: '2026-11-' + i + ' 13:10:15' });
}
LAST_MONTH_ROWS.push({ acc: '13800138004', prod: 'btc', end: '2026-11-18 13:10:15' });

const state = { month: 'this', page: 1, pageSize: 5 };

function doLogin() {
  document.getElementById('loginView').classList.add('hidden');
  document.getElementById('appView').classList.remove('hidden');
}

function selectTop(key) {
  const sm = document.getElementById('sideMenu');
  if (key === 'contract') {
    sm.innerHTML = '<li class="el-menu-item">期货产品配置</li>' +
      '<li class="el-menu-item" onclick="openOrders()">期货产品订单结算</li>' +
      '<li class="el-menu-item">期货产品真实数据</li>';
  } else {
    sm.innerHTML = '<li class="el-menu-item">其他菜单</li>';
  }
}

function openOrders() {
  document.getElementById('homeHint').classList.add('hidden');
  document.getElementById('ordersPage').classList.remove('hidden');
  renderWithLoading();
}

function refreshData() {
  renderWithLoading();
}

function openExportConfirm() {
  document.getElementById('exportConfirmBox').classList.remove('hidden');
}

function closeExportConfirm() {
  document.getElementById('exportConfirmBox').classList.add('hidden');
}

async function confirmAndDownloadExport() {
  closeExportConfirm();
  const mask = document.getElementById('loadingMask');
  mask.classList.remove('hidden');
  const params = new URLSearchParams(window.location.search);
  const partial = params.get('partial_export') === '1' ? '1' : '0';
  const resp = await fetch('/api/export?month=' + state.month + '&partial=' + partial);
  const blob = await resp.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = 'orders_' + state.month + '.xlsx';
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  setTimeout(() => {
    URL.revokeObjectURL(url);
    mask.classList.add('hidden');
  }, 120);
}

// Deliberately DO NOT reset state.page when switching month to test runner's auto-reset-to-page-1 logic!
function switchMonth(m) {
  state.month = m;
  renderWithLoading();
}

function toggleSizeDropdown() {
  document.getElementById('sizeDropdown').classList.toggle('hidden');
}

function setPageSize(sz) {
  state.pageSize = sz;
  state.page = 1;
  document.getElementById('sizeInput').value = sz + '条/页';
  document.getElementById('sizeDropdown').classList.add('hidden');
  renderWithLoading();
}

function goPage(p) {
  const rows = state.month === 'this' ? THIS_MONTH_ROWS : LAST_MONTH_ROWS;
  const maxP = Math.max(1, Math.ceil(rows.length / state.pageSize));
  if (p < 1 || p > maxP) return;
  state.page = p;
  renderWithLoading();
}

function renderWithLoading() {
  const mask = document.getElementById('loadingMask');
  mask.classList.remove('hidden');
  setTimeout(() => {
    renderTable();
    mask.classList.add('hidden');
  }, 120);
}

function renderTable() {
  const all = state.month === 'this' ? THIS_MONTH_ROWS : LAST_MONTH_ROWS;
  const totalPages = Math.max(1, Math.ceil(all.length / state.pageSize));
  const curPage = Math.min(state.page, totalPages);
  state.page = curPage;
  const start = (curPage - 1) * state.pageSize;
  const slice = all.slice(start, start + state.pageSize);

  const html = slice.map(r =>
    '<tr class="el-table__row">' +
    '<td><input type="checkbox"/></td><td>代理A线</td><td>' + r.acc + '</td><td>' + r.prod + '</td>' +
    '<td>卖空</td><td>15</td><td>1</td><td>2026-12-05 18:00:00</td><td>2026-12-05 19:10:00</td>' +
    '<td>' + r.end + '</td><td>1000</td></tr>'
  ).join('');
  document.getElementById('tableBody').innerHTML = html;
  document.getElementById('fixedDecoyBody').innerHTML = html;

  document.getElementById('pgTotal').textContent = '共 ' + all.length + ' 条';
  const pager = document.getElementById('pagerList');
  let pHtml = '';
  for (let i = 1; i <= totalPages; i++) {
    pHtml += '<li class="number ' + (i === curPage ? 'active' : '') + '" onclick="goPage(' + i + ')">' + i + '</li>';
  }
  pager.innerHTML = pHtml;
  document.getElementById('btnPrev').disabled = curPage <= 1;
  document.getElementById('btnNext').disabled = curPage >= totalPages;
}
</script>
</body>
</html>
`

const layuiHostHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head><meta charset="UTF-8"><title>Layui 后台模拟</title></head>
<body>
  <div class="navbar">
    <a href="javascript:void(0)" onclick="document.getElementById('side').style.display='block'">秒级合约管理</a>
  </div>
  <div id="side" class="layui-side" style="display:none;">
    <a href="javascript:void(0)" onclick="openTab()">期货产品订单结算</a>
  </div>
  <!-- Hidden decoy iframe that must be skipped -->
  <iframe id="decoyFrame" src="/decoy-frame" style="display:none;width:800px;height:400px;"></iframe>
  <iframe id="ordersFrame" src="about:blank" style="display:none;width:1000px;height:600px;"></iframe>
  <script>
    function openTab() {
      const f = document.getElementById('ordersFrame');
      f.style.display = 'block';
      f.src = '/orders-frame';
    }
  </script>
</body>
</html>
`

const layuiDecoyFrameHTML = `<!DOCTYPE html>
<html><body>
  <div class="layui-table-view">
    <div class="layui-table-header"><table><thead><tr><th>会员账号</th><th>产品名称</th><th>结束时间</th></tr></thead></table></div>
    <div class="layui-table-body layui-table-main"><table><tbody>
      <tr><td>99999999999</td><td>XAU</td><td>2026-12-05 13:10:15</td></tr>
    </tbody></table></div>
  </div>
</body></html>
`

const layuiOrdersFrameHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head><meta charset="UTF-8"><title>订单结算Frame</title></head>
<body>
  <div>
    <button onclick="render()">刷新</button>
    <button onclick="switchMonth('this')">本月</button>
    <button onclick="switchMonth('last')">上月</button>
  </div>
  <div class="layui-table-view">
    <div class="layui-table-header">
      <table><thead><tr><th>会员账号</th><th>产品名称</th><th>结束时间</th></tr></thead></table>
    </div>
    <div class="layui-table-body layui-table-main">
      <table><tbody id="tb"></tbody></table>
    </div>
    <div class="layui-table-fixed">
      <table><tbody id="tbFixed"></tbody></table>
    </div>
  </div>
  <div class="layui-laypage" id="pg"></div>
  <script>
    const data = {
      this: [
        { a: '13800138005', p: 'XAU', t: '2026-12-01 13:10:15' },
        { a: '13800138005', p: 'BTC', t: '2026-12-01 13:10:15' },
        { a: '13800138005', p: 'XAG', t: '2026-12-02 19:10:15' }
      ],
      last: [
        { a: '13800138005', p: 'USOIL', t: '2026-11-15 19:10:15' },
        { a: '13800138005', p: 'ETH', t: '2026-11-16 19:10:15' }
      ]
    };
    let month = 'this', page = 1, pageSize = 2;
    function switchMonth(m) { month = m; page = 1; render(); }
    function go(p) { page = p; render(); }
    function render() {
      const list = data[month];
      const pages = Math.ceil(list.length / pageSize);
      const slice = list.slice((page - 1) * pageSize, page * pageSize);
      const html = slice.map(r => '<tr><td>' + r.a + '</td><td>' + r.p + '</td><td>' + r.t + '</td></tr>').join('');
      document.getElementById('tb').innerHTML = html;
      document.getElementById('tbFixed').innerHTML = html;
      document.getElementById('pg').innerHTML =
        '<span class="layui-laypage-count">共 ' + list.length + ' 条</span>' +
        '<span class="layui-laypage-curr"><em>' + page + '</em></span>' +
        '<a href="javascript:;" data-page="1" onclick="go(1)">1</a>' +
        '<a href="javascript:;" class="layui-laypage-next ' + (page >= pages ? 'layui-disabled' : '') + '" onclick="if(' + (page < pages) + ')go(' + (page + 1) + ')">下一页</a>';
    }
    render();
  </script>
</body>
</html>
`
