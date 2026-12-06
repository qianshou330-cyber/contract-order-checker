package mockserver

import (
	"fmt"
	"net/http"
	"net/http/httptest"
)

// NewRuoYiElementUIServer starts a mock admin backend faithfully replicating RuoYi-Vue + ElementUI:
// login page, TopNav, Left Sidebar, decoy TagsView chip, split header/body el-table with 交易金额 column,
// decoy el-table__fixed, loading overlay, multi-page pagination, wrapped account numbers,
// regular 13:10:15 / 19:10:15 orders, AND weekend (2026-12-05) 20:05 / 21:05 value-added orders (all products).
func NewRuoYiElementUIServer() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/index", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, ruoyiHTML)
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
            <!-- Decoy Export button (no permission): v2.2+ MUST NEVER click this! -->
            <button class="el-button el-button--warning is-plain" onclick="window.__exportClicked=true"><span>导出</span></button>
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
                    <th>交易金额</th><th>开仓金额</th><th>平仓金额</th><th class="gutter"></th>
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

<script>
// Sorted newest date first (matching real admin backend!):
// Page 1 & 2 (2026-12-05 Saturday): includes 4 value-added orders (20:05 & 21:05, incl. BTC/ETH/DOGE/XAU) + 2026-12-05 regular orders
// Page 3..6 (2026-12-04 .. 2026-12-01): older dates -> Date Early-Stop should stop right on Page 3/4!
const THIS_MONTH_ROWS = [];

// === 2026-12-05 (Saturday) Value-Added Orders (20:05 & 21:05, ALL products included!) ===
THIS_MONTH_ROWS.push({ acc: '13800138008', prod: 'XAU',  end: '2026-12-05 21:05:15', amt: '42502.53' }); // Stealer #1
THIS_MONTH_ROWS.push({ acc: '13800138009', prod: 'DOGE', end: '2026-12-05 21:05:59', amt: '18555.63' }); // Stealer #2 (part 2)
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'BTC',  end: '2026-12-05 20:05:15', amt: '15,191.12' }); // Authorized whitelist
THIS_MONTH_ROWS.push({ acc: '1380013\n8009', prod: 'ETH', end: '2026-12-05 20:05:00', amt: '1888' });    // Stealer #2 (part 1)

// === 2026-12-05 Regular Orders (13:10:15 / 19:10:15) + Excluded on 2026-12-05 ===
THIS_MONTH_ROWS.push({ acc: '1380013\n8001', prod: 'XAU', end: '2026-12-05 13:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'USOIL', end: '2026-12-05 13:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'BTC', end: '2026-12-05 19:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'ETH/USDT', end: '2026-12-05 13:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'XAU', end: '2026-12-05 13:10:14', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138004', prod: 'DOGE', end: '2026-12-05 19:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138004', prod: 'XAU', end: '2026-12-05 19:10:16', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '1380013\n8002', prod: 'XAU', end: '2026-12-05 13:10:15', amt: '1000' });

// === Older dates (2026-12-04 .. 2026-12-01) -> strictly < 2026-12-05 ===
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'XAG', end: '2026-12-04 19:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138006', prod: 'BTC', end: '2026-12-04 20:05:15', amt: '9999' }); // Previous day 20:05 -> must NOT be counted for 2026-12-05!
THIS_MONTH_ROWS.push({ acc: '1380013\n8002', prod: 'XAU', end: '2026-12-04 19:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138003', prod: 'XAG', end: '2026-12-04 19:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'GBPUSD', end: '2026-12-03 13:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '1380013\n8002', prod: 'XAU', end: '2026-12-03 13:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138003', prod: 'XAG', end: '2026-12-03 19:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'EURUSD', end: '2026-12-02 19:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '1380013\n8002', prod: 'XAU', end: '2026-12-02 19:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138003', prod: 'XAG', end: '2026-12-02 19:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138001', prod: 'XAU', end: '2026-12-01 13:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '1380013\n8002', prod: 'XAU', end: '2026-12-01 13:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '1380013\n8002', prod: 'XAU', end: '2026-12-01 19:10:15', amt: '1000' });
THIS_MONTH_ROWS.push({ acc: '13800138003', prod: 'XAG', end: '2026-12-01 19:10:15', amt: '1000' });

const LAST_MONTH_ROWS = [];
for (let i = 10; i < 15; i++) {
  LAST_MONTH_ROWS.push({ acc: '13800138001', prod: 'XAU', end: '2026-11-' + i + ' 13:10:15', amt: '1000' });
}
for (let i = 10; i < 14; i++) {
  LAST_MONTH_ROWS.push({ acc: '13800138002', prod: 'USOIL', end: '2026-11-' + i + ' 19:10:15', amt: '1000' });
}
for (let i = 20; i < 23; i++) {
  LAST_MONTH_ROWS.push({ acc: '13800138003', prod: 'XAU', end: '2026-11-' + i + ' 13:10:15', amt: '1000' });
}
LAST_MONTH_ROWS.push({ acc: '13800138004', prod: 'btc', end: '2026-11-18 13:10:15', amt: '1000' });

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
    '<td>' + r.end + '</td><td>' + r.amt + '</td><td>43736.87</td><td>43417.00</td></tr>'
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
    <div class="layui-table-header"><table><thead><tr><th>会员账号</th><th>产品名称</th><th>结束时间</th><th>交易金额</th></tr></thead></table></div>
    <div class="layui-table-body layui-table-main"><table><tbody>
      <tr><td>99999999999</td><td>XAU</td><td>2026-12-05 13:10:15</td><td>5000</td></tr>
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
      <table><thead><tr><th>会员账号</th><th>产品名称</th><th>结束时间</th><th>交易金额</th></tr></thead></table>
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
        { a: '13800138005', p: 'XAU', t: '2026-12-01 13:10:15', m: '1000' },
        { a: '13800138005', p: 'BTC', t: '2026-12-01 13:10:15', m: '1000' },
        { a: '13800138005', p: 'XAG', t: '2026-12-02 19:10:15', m: '1000' }
      ],
      last: [
        { a: '13800138005', p: 'USOIL', t: '2026-11-15 19:10:15', m: '1000' },
        { a: '13800138005', p: 'ETH', t: '2026-11-16 19:10:15', m: '1000' }
      ]
    };
    let month = 'this', page = 1, pageSize = 2;
    function switchMonth(m) { month = m; page = 1; render(); }
    function go(p) { page = p; render(); }
    function render() {
      const list = data[month];
      const pages = Math.ceil(list.length / pageSize);
      const slice = list.slice((page - 1) * pageSize, page * pageSize);
      const html = slice.map(r => '<tr><td>' + r.a + '</td><td>' + r.p + '</td><td>' + r.t + '</td><td>' + r.m + '</td></tr>').join('');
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
