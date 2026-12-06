(() => {
  const state = {
    status: null,
    config: null,
    report: null,
    allMembers: [],
    activeGroupFilter: 'all',
    memberFilter: 'all',
    lastPopupVersion: 0,
    logExpanded: true,
    analyzeTimer: null
  };

  const $ = (id) => document.getElementById(id);

  function showToast(msg) {
    const t = $('toast');
    t.textContent = msg;
    t.classList.remove('hidden');
    clearTimeout(showToast._timer);
    showToast._timer = setTimeout(() => t.classList.add('hidden'), 2800);
  }

  function escapeHtml(s) {
    return String(s || '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  async function api(url, opts = {}) {
    const res = await fetch(url, opts);
    if (!res.ok) {
      let msg = `HTTP ${res.status}`;
      try {
        const j = await res.json();
        if (j.error) msg = j.error;
      } catch (_) {}
      throw new Error(msg);
    }
    return res.json();
  }

  async function copyText(text, label) {
    if (!text) {
      showToast('当前没有可复制的内容');
      return;
    }
    try {
      await navigator.clipboard.writeText(text);
      showToast(`✅ 已复制${label || '内容'}到剪贴板`);
    } catch (_) {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
      showToast(`✅ 已复制${label || '内容'}到剪贴板`);
    }
  }

  function currentCopyFormat() {
    const checked = document.querySelector('input[name="copyFmt"]:checked');
    return checked ? checked.value : 'simple';
  }

  function stageMeta(stage) {
    switch (stage) {
      case 'waiting_login': return { label: '等待登录', cls: 'waiting' };
      case 'launching':
      case 'navigating':
      case 'scraping_this_month':
      case 'scraping_last_month': return { label: '自动采集中', cls: 'working' };
      case 'completed': return { label: '采集完成', cls: 'done' };
      case 'error': return { label: '需要处理', cls: 'error' };
      default: return { label: '就绪', cls: '' };
    }
  }

  function renderStatus(snap) {
    state.status = snap;
    const meta = stageMeta(snap.stage);

    $('statusDot').className = 'status-dot ' + meta.cls;
    const badge = $('statusStageBadge');
    badge.className = 'status-badge ' + meta.cls;
    badge.textContent = meta.label;
    $('statusMsg').textContent = snap.message || '';
    $('progressPill').textContent = snap.progress_text || '';

    // Highlight start-after-login button when waiting for login
    $('btnStartLogin').classList.toggle('hidden', snap.stage !== 'waiting_login');

    // Dataset summary strip
    const ds = snap.dataset_summary;
    if (snap.has_dataset && ds) {
      $('datasetStrip').classList.remove('hidden');
      $('dsTime').textContent = ds.scraped_at || '-';
      $('dsThisValid').textContent = `${ds.this_month_valid_rows} 笔`;
      const thisSrc = ds.this_month_source ? `${ds.this_month_source} / ` : '';
      const lastSrc = ds.last_month_source ? `${ds.last_month_source} / ` : '';
      $('dsThisMeta').textContent = `(${thisSrc}原始${ds.this_month_raw_rows}条)`;
      $('dsLastValid').textContent = `${ds.last_month_valid_rows} 笔`;
      $('dsLastMeta').textContent = `(${lastSrc}原始${ds.last_month_raw_rows}条)`;
      $('dsTotalValid').textContent = `${ds.total_valid_rows} 笔`;
      $('dsUniqueMembers').textContent = `(独立会员 ${ds.unique_members} 人)`;
      $('dsExcludedProd').textContent = `${ds.excluded_product_rows} 笔`;
      $('dsExcludedNames').textContent = ds.excluded_products_found && ds.excluded_products_found.length
        ? `[${ds.excluded_products_found.join('/')}]` : '';
      $('dsExcludedTime').textContent = `${ds.excluded_time_rows} 笔`;
    } else {
      $('datasetStrip').classList.add('hidden');
    }

    // Logs
    const logList = $('logList');
    logList.innerHTML = (snap.logs || []).map(l =>
      `<div class="log-entry"><span class="log-time">[${escapeHtml(l.time)}]</span><span class="log-${escapeHtml(l.level)}">${escapeHtml(l.message)}</span></div>`
    ).join('');
    logList.scrollTop = logList.scrollHeight;

    // Auto-focus paste box when a fresh scrape completes!
    if (snap.popup_version && snap.popup_version > state.lastPopupVersion) {
      state.lastPopupVersion = snap.popup_version;
      setLogExpanded(false);
      switchTab('checker');
      loadAllMembers();
      try { window.focus(); } catch (_) {}
      setTimeout(() => {
        const ta = $('pasteTextarea');
        ta.focus();
        if (ta.value.trim()) {
          runAnalyze();
        }
      }, 150);
      showToast('🎉 采集完成！请直接 Ctrl+V 粘贴会员账号核对');
    }
  }

  function setLogExpanded(expanded) {
    state.logExpanded = expanded;
    $('logPanel').classList.toggle('hidden', !expanded);
    $('btnToggleLog').textContent = expanded ? '收起日志 ▴' : '展开日志 ▾';
  }

  function switchTab(name) {
    document.querySelectorAll('.tab-btn').forEach(b => b.classList.toggle('active', b.dataset.tab === name));
    $('tabChecker').classList.toggle('hidden', name !== 'checker');
    $('tabAllMembers').classList.toggle('hidden', name !== 'allMembers');
    if (name === 'allMembers') {
      renderAllMembers();
    }
  }

  async function loadConfig() {
    try {
      const cfg = await api('/api/config');
      state.config = cfg;
      $('inputMaxAllowed').value = cfg.default_max_count || 10;
    } catch (_) {}
  }

  async function loadAllMembers() {
    try {
      const data = await api('/api/members');
      state.allMembers = data.members || [];
      $('allMembersCount').textContent = String(state.allMembers.length);
      renderAllMembers();
    } catch (_) {}
  }

  function updatePasteMeta() {
    const raw = $('pasteTextarea').value.trim();
    const lines = raw ? raw.split(/\r?\n/).filter(l => l.trim().length > 0).length : 0;
    $('pasteMeta').textContent = `当前文本 ${lines} 行`;
  }

  async function runAnalyze() {
    updatePasteMeta();
    const raw = $('pasteTextarea').value;
    if (!raw.trim()) {
      state.report = null;
      renderReport(null);
      return;
    }
    if (!state.status || !state.status.has_dataset) {
      showToast('请先等待订单采集完成后再分析');
      return;
    }
    const maxAllowed = parseInt($('inputMaxAllowed').value, 10) || 10;
    const smartExtract = $('chkSmartExtract').checked;
    const sortMode = $('selectSortMode').value;

    try {
      const rep = await api('/api/analyze', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          raw_input: raw,
          max_allowed: maxAllowed,
          smart_extract: smartExtract,
          sort_mode: sortMode
        })
      });
      state.report = rep;
      renderReport(rep);
    } catch (err) {
      showToast('分析失败: ' + err.message);
    }
  }

  function renderReport(rep) {
    const dupEl = $('dupWarning');
    if (!rep) {
      dupEl.classList.add('hidden');
      $('numAll').textContent = '0';
      $('numOver').textContent = '0';
      $('numFull').textContent = '0';
      $('numUnder').textContent = '0';
      $('numZero').textContent = '0';
      $('resultContainer').innerHTML = `
        <div class="empty-state">
          <div class="empty-icon">📋</div>
          <div class="empty-title">在左侧粘贴会员账号即可秒出重叠分析</div>
          <div class="empty-desc">将自动按「超标(&gt;上限) / 已跟满 / 未跟满 / 未跟过(0次)」分组输出，例如：13800138001，可跟10，已跟7</div>
        </div>`;
      return;
    }

    $('pasteMeta').textContent = `有效唯一账号 ${rep.total_input_unique} 个（共输入 ${rep.total_input_raw} 条）`;

    if (rep.duplicates && rep.duplicates.length > 0) {
      const items = rep.duplicates.map(d => `${d.account}(×${d.times})`).join('、');
      dupEl.textContent = `⚠ 粘贴名单中检测到 ${rep.duplicates.length} 个重复账号（已自动去重核对）：${items}`;
      dupEl.classList.remove('hidden');
    } else {
      dupEl.classList.add('hidden');
    }

    $('numAll').textContent = String(rep.total_input_unique);
    $('numOver').textContent = String(rep.over.length);
    $('numFull').textContent = String(rep.full.length);
    $('numUnder').textContent = String(rep.under.length);
    $('numZero').textContent = String(rep.zero.length);

    const fmt = currentCopyFormat();
    const groups = [
      { key: 'over', cls: 'group-over', title: `🔴 超出上限（>${rep.max_allowed}次）`, items: rep.over },
      { key: 'full', cls: 'group-full', title: `🟢 已跟满（=${rep.max_allowed}次）`, items: rep.full },
      { key: 'under', cls: 'group-under', title: `🟡 未跟满（1~${rep.max_allowed - 1}次）`, items: rep.under },
      { key: 'zero', cls: 'group-zero', title: `⚪ 未查到记录（0次）`, items: rep.zero }
    ];

    const visibleGroups = groups.filter(g =>
      (state.activeGroupFilter === 'all' || state.activeGroupFilter === g.key) && g.items.length > 0
    );

    if (visibleGroups.length === 0) {
      $('resultContainer').innerHTML = `<div class="empty-state"><div class="empty-title">该分组下暂无账号</div></div>`;
      return;
    }

    const html = visibleGroups.map(g => {
      const rowsHtml = g.items.map(item => {
        const lineText = fmt === 'detail' ? item.detail_line : item.simple_line;
        const chipCls = 'chip-' + item.group;
        const noteHtml = item.note ? `<span class="note-tag">${escapeHtml(item.note)}</span>` : '';
        const monthHtml = item.total_count > 0
          ? `<span class="month-chip">本月 ${item.this_month_count} ｜ 上月 ${item.last_month_count}</span>`
          : '';
        const detailBtn = item.total_count > 0
          ? `<button class="btn btn-xs btn-ghost btn-detail" data-acc="${escapeHtml(item.account)}">查看 ${item.total_count} 笔明细</button>`
          : `<span class="text-muted" style="font-size:12px;">无匹配订单</span>`;
        return `
          <div class="result-row">
            <div class="row-main">
              <span class="formatted-line">${escapeHtml(lineText)}</span>
              ${noteHtml}
              <span class="status-chip ${chipCls}">${escapeHtml(item.status_text)}</span>
              ${monthHtml}
            </div>
            <div>${detailBtn}</div>
          </div>`;
      }).join('');

      return `
        <div class="group-block ${g.cls}">
          <div class="group-head">
            <span>${g.title} — 共 ${g.items.length} 人</span>
            <button class="btn btn-xs btn-ghost btn-copy-group" data-gkey="${g.key}">复制本组</button>
          </div>
          <div>${rowsHtml}</div>
        </div>`;
    }).join('');

    $('resultContainer').innerHTML = html;
  }

  function formatGroupCopy(key) {
    if (!state.report) return '';
    const fmt = currentCopyFormat();
    const list = state.report[key] || [];
    return list.map(it => fmt === 'detail' ? it.detail_line : it.simple_line).join('\n');
  }

  function openDetailModal(account) {
    let orders = [];
    let thisC = 0, lastC = 0, totalC = 0;

    if (state.report) {
      const hit = state.report.all_ordered.find(x => x.account === account);
      if (hit) {
        orders = hit.orders || [];
        thisC = hit.this_month_count;
        lastC = hit.last_month_count;
        totalC = hit.total_count;
      }
    }
    if (orders.length === 0 && state.allMembers.length > 0) {
      const m = state.allMembers.find(x => x.account === account);
      if (m) {
        orders = m.orders || [];
        thisC = m.this_month_count;
        lastC = m.last_month_count;
        totalC = m.total_count;
      }
    }

    const maxAllowed = parseInt($('inputMaxAllowed').value, 10) || 10;
    $('detailModalTitle').textContent = `会员 ${account} 的有效跟单明细`;
    $('detailModalSummary').textContent = `${account}，可跟${maxAllowed}，已跟${totalC}（本月 ${thisC} 笔 + 上月 ${lastC} 笔）`;
    $('detailModalTbody').innerHTML = orders.map((o, idx) => `
      <tr>
        <td>${idx + 1}</td>
        <td>${escapeHtml(o.month_label)}</td>
        <td><strong>${escapeHtml(o.product)}</strong></td>
        <td style="font-family:Consolas,monospace;">${escapeHtml(o.end_time)}</td>
        <td>第 ${o.page_num} 页</td>
      </tr>
    `).join('');
    $('detailModal').classList.remove('hidden');
  }

  function renderAllMembers() {
    const maxAllowed = parseInt($('inputMaxAllowed').value, 10) || 10;
    const kw = ($('memberSearchInput').value || '').trim().toLowerCase();
    const filtered = state.allMembers.filter(m => {
      if (kw && !m.account.toLowerCase().includes(kw)) return false;
      if (state.memberFilter === 'over') return m.total_count > maxAllowed;
      if (state.memberFilter === 'full') return m.total_count === maxAllowed;
      if (state.memberFilter === 'under') return m.total_count < maxAllowed;
      return true;
    });

    if (filtered.length === 0) {
      $('allMembersTbody').innerHTML = `<tr><td colspan="8" style="text-align:center;padding:24px;color:#64748b;">暂无匹配的会员记录</td></tr>`;
      return;
    }

    $('allMembersTbody').innerHTML = filtered.map((m, idx) => {
      let chip = `<span class="status-chip chip-under">少跟${maxAllowed - m.total_count}次</span>`;
      if (m.total_count > maxAllowed) {
        chip = `<span class="status-chip chip-over">超出${m.total_count - maxAllowed}次</span>`;
      } else if (m.total_count === maxAllowed) {
        chip = `<span class="status-chip chip-full">已跟满</span>`;
      }
      const line = `${m.account}，可跟${maxAllowed}，已跟${m.total_count}`;
      return `
        <tr>
          <td>${idx + 1}</td>
          <td style="font-family:Consolas,monospace;font-weight:700;">${escapeHtml(m.account)}</td>
          <td>${chip}</td>
          <td>${m.this_month_count}</td>
          <td>${m.last_month_count}</td>
          <td><strong>${m.total_count}</strong></td>
          <td style="font-family:Consolas,monospace;">${escapeHtml(line)}</td>
          <td><button class="btn btn-xs btn-ghost btn-detail" data-acc="${escapeHtml(m.account)}">明细</button></td>
        </tr>`;
    }).join('');
  }

  function openSettingsModal() {
    const c = state.config || {};
    $('cfgTargetURL').value = c.target_url || '';
    $('cfgScrapeMode').value = c.scrape_mode || 'export_first';
    $('cfgExportBtn').value = c.export_button_text || '导出';
    $('cfgTopMenu').value = c.top_menu_text || '';
    $('cfgSideMenu').value = c.side_menu_text || '';
    $('cfgRefreshBtn').value = c.refresh_button_text || '';
    $('cfgThisMonthBtn').value = c.this_month_button_text || '';
    $('cfgLastMonthBtn').value = c.last_month_button_text || '';
    $('cfgTargetTimes').value = (c.target_end_times || []).join(', ');
    $('cfgExcludedProducts').value = (c.excluded_products || []).join(', ');
    $('cfgDefaultMax').value = c.default_max_count || 10;
    $('cfgExportTimeoutSec').value = c.export_timeout_sec || 60;
    $('cfgPageWaitMs').value = c.page_wait_ms || 500;
    $('cfgAutoMaxPageSize').checked = !!c.auto_maximize_page_size;
    $('cfgUpdateRepo').value = c.update_repo || '';
    $('cfgAutoCheckUpdate').checked = c.auto_check_update !== false;
    $('cfgBrowserPath').value = c.browser_path || '';
    $('settingsModal').classList.remove('hidden');
  }

  async function saveSettings() {
    const next = Object.assign({}, state.config || {}, {
      target_url: $('cfgTargetURL').value.trim(),
      scrape_mode: $('cfgScrapeMode').value,
      export_button_text: $('cfgExportBtn').value.trim() || '导出',
      top_menu_text: $('cfgTopMenu').value.trim(),
      side_menu_text: $('cfgSideMenu').value.trim(),
      refresh_button_text: $('cfgRefreshBtn').value.trim(),
      this_month_button_text: $('cfgThisMonthBtn').value.trim(),
      last_month_button_text: $('cfgLastMonthBtn').value.trim(),
      target_end_times: $('cfgTargetTimes').value.split(/[,，\s]+/).filter(Boolean),
      excluded_products: $('cfgExcludedProducts').value.split(/[,，\s]+/).filter(Boolean),
      default_max_count: parseInt($('cfgDefaultMax').value, 10) || 10,
      export_timeout_sec: parseInt($('cfgExportTimeoutSec').value, 10) || 60,
      page_wait_ms: parseInt($('cfgPageWaitMs').value, 10) || 500,
      auto_maximize_page_size: $('cfgAutoMaxPageSize').checked,
      update_repo: $('cfgUpdateRepo').value.trim(),
      auto_check_update: $('cfgAutoCheckUpdate').checked,
      browser_path: $('cfgBrowserPath').value.trim()
    });
    try {
      const saved = await api('/api/config', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(next)
      });
      state.config = saved;
      $('inputMaxAllowed').value = saved.default_max_count;
      $('settingsModal').classList.add('hidden');
      showToast('✅ 规则配置已保存（下次采集立即生效）');
    } catch (err) {
      showToast('保存失败: ' + err.message);
    }
  }

  function renderUpdateStatus(st) {
    if (!st) return;
    if (st.current_version) {
      $('versionBadge').textContent = 'v' + st.current_version.replace(/^v/i, '');
    }
    const banner = $('updateBanner');
    const progWrap = $('updateProgressWrap');
    const applyBtn = $('btnApplyUpdate');
    const dismissBtn = $('btnDismissUpdate');

    if (st.state === 'available' || st.state === 'downloading' || st.state === 'applying' || st.state === 'restarting') {
      banner.classList.remove('hidden');
      $('updateTitle').textContent = st.message || '✨ 发现新版本';
      $('updateNotes').textContent = (st.info && st.info.notes) ? st.info.notes.trim() : '';

      if (st.state === 'available') {
        progWrap.classList.add('hidden');
        applyBtn.disabled = false;
        applyBtn.textContent = '🚀 一键在线更新并重启';
        dismissBtn.classList.remove('hidden');
      } else if (st.state === 'downloading' || st.state === 'applying') {
        progWrap.classList.remove('hidden');
        const pct = st.progress_pct || 0;
        $('updateProgressFill').style.width = `${pct}%`;
        const mbDl = ((st.downloaded_bytes || 0) / (1024 * 1024)).toFixed(1);
        const mbTot = st.total_bytes > 0 ? ` / ${(st.total_bytes / (1024 * 1024)).toFixed(1)} MB` : ' MB';
        $('updateProgressLabel').textContent = `${pct}% (${mbDl}${mbTot})`;
        applyBtn.disabled = true;
        applyBtn.textContent = '正在下载校验...';
        dismissBtn.classList.add('hidden');
      } else if (st.state === 'restarting') {
        progWrap.classList.remove('hidden');
        $('updateProgressFill').style.width = '100%';
        $('updateProgressLabel').textContent = '100% 重启中';
        applyBtn.disabled = true;
        applyBtn.textContent = '正在重启新版...';
        dismissBtn.classList.add('hidden');
      }
      return;
    }

    if (st.state === 'error' && st.message) {
      banner.classList.remove('hidden');
      progWrap.classList.add('hidden');
      $('updateTitle').textContent = '⚠ ' + st.message;
      $('updateNotes').textContent = '';
      applyBtn.disabled = !(st.info && st.info.has_update);
      applyBtn.textContent = '重试更新';
      dismissBtn.classList.remove('hidden');
      return;
    }

    if (st.state === 'idle' || st.state === 'up_to_date') {
      banner.classList.add('hidden');
    }
  }

  async function handleImportFiles(fileList) {
    if (!fileList || fileList.length === 0) return;
    const fd = new FormData();
    for (const f of fileList) {
      fd.append('files', f);
    }
    showToast(`正在解析 ${fileList.length} 个本地表格文件...`);
    try {
      const res = await fetch('/api/import-files', { method: 'POST', body: fd });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
      showToast(`✅ 本地导入成功！共解析 ${data.total_raw_rows} 笔，有效 ${data.total_valid_rows} 笔`);
    } catch (err) {
      showToast('导入失败: ' + err.message);
    } finally {
      $('importFileInput').value = '';
    }
  }

  async function openDiagnostics() {
    $('diagOutput').textContent = '正在扫描当前打开的后台页面结构（已自动打码敏感数字）...';
    $('diagModal').classList.remove('hidden');
    try {
      const data = await api('/api/diagnostics');
      $('diagOutput').textContent = JSON.stringify(data, null, 2);
    } catch (err) {
      $('diagOutput').textContent = '诊断失败: ' + err.message;
    }
  }

  async function exportCSV() {
    const raw = $('pasteTextarea').value;
    if (!raw.trim() || !state.report) {
      showToast('请先粘贴账号并生成核对结果后再导出');
      return;
    }
    try {
      const res = await fetch('/api/export.csv', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          raw_input: raw,
          max_allowed: parseInt($('inputMaxAllowed').value, 10) || 10,
          smart_extract: $('chkSmartExtract').checked,
          sort_mode: $('selectSortMode').value
        })
      });
      if (!res.ok) throw new Error('导出失败');
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `会员跟单核对结果_${new Date().toISOString().slice(0, 10)}.csv`;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
      showToast('✅ 已导出 Excel 兼容 CSV 文件');
    } catch (err) {
      showToast(err.message);
    }
  }

  function bindEvents() {
    $('btnToggleLog').addEventListener('click', () => setLogExpanded(!state.logExpanded));

    $('btnStartLogin').addEventListener('click', async () => {
      try {
        await api('/api/action/start-after-login', { method: 'POST' });
        showToast('已开始自动采集...');
      } catch (e) { showToast(e.message); }
    });

    $('btnScrapeCurrent').addEventListener('click', async () => {
      try {
        await api('/api/action/scrape-current-page', { method: 'POST' });
        showToast('正在从当前页面直接采集本月与上月...');
      } catch (e) { showToast(e.message); }
    });

    $('btnRescrape').addEventListener('click', async () => {
      try {
        await api('/api/action/rescrape', { method: 'POST' });
        showToast('正在重新采集本月与上月订单...');
      } catch (e) { showToast(e.message); }
    });

    $('btnImportExcel').addEventListener('click', () => {
      $('importFileInput').click();
    });
    $('importFileInput').addEventListener('change', (e) => {
      handleImportFiles(e.target.files);
    });

    $('btnReopenBrowser').addEventListener('click', async () => {
      try {
        await api('/api/action/reopen-browser', { method: 'POST' });
        showToast('正在重新打开后台浏览器...');
      } catch (e) { showToast(e.message); }
    });

    $('btnCheckUpdate').addEventListener('click', async () => {
      showToast('正在检查 GitHub 最新版本...');
      try {
        const st = await api('/api/update/check', { method: 'POST' });
        renderUpdateStatus(st);
        if (st.state === 'up_to_date') {
          showToast(`✅ ${st.message}`);
        } else if (st.state === 'available') {
          showToast(`✨ ${st.message}`);
        }
      } catch (e) {
        showToast('检查更新失败: ' + e.message);
      }
    });

    $('btnApplyUpdate').addEventListener('click', async () => {
      try {
        await api('/api/update/apply', { method: 'POST' });
        showToast('开始下载并校验新版程序...');
      } catch (e) {
        showToast('更新启动失败: ' + e.message);
      }
    });

    $('btnDismissUpdate').addEventListener('click', () => {
      $('updateBanner').classList.add('hidden');
    });

    $('btnSettings').addEventListener('click', openSettingsModal);
    $('btnSaveSettings').addEventListener('click', saveSettings);
    $('btnDiagnostics').addEventListener('click', openDiagnostics);
    $('btnCopyDiag').addEventListener('click', () => copyText($('diagOutput').textContent, '诊断报告'));

    document.querySelectorAll('.tab-btn').forEach(btn => {
      btn.addEventListener('click', () => switchTab(btn.dataset.tab));
    });

    // Paste & live auto-analysis
    const scheduleAnalyze = () => {
      updatePasteMeta();
      clearTimeout(state.analyzeTimer);
      state.analyzeTimer = setTimeout(() => {
        if (state.status && state.status.has_dataset) runAnalyze();
      }, 150);
    };
    $('pasteTextarea').addEventListener('input', scheduleAnalyze);
    $('inputMaxAllowed').addEventListener('input', () => {
      scheduleAnalyze();
      renderAllMembers();
    });
    $('chkSmartExtract').addEventListener('change', scheduleAnalyze);
    $('selectSortMode').addEventListener('change', scheduleAnalyze);
    $('btnRunAnalyze').addEventListener('click', runAnalyze);
    $('btnClearPaste').addEventListener('click', () => {
      $('pasteTextarea').value = '';
      state.report = null;
      renderReport(null);
      updatePasteMeta();
      $('pasteTextarea').focus();
    });

    // KPI filter clicks
    document.querySelectorAll('.kpi-card').forEach(card => {
      card.addEventListener('click', () => {
        document.querySelectorAll('.kpi-card').forEach(c => c.classList.remove('active-filter'));
        card.classList.add('active-filter');
        state.activeGroupFilter = card.dataset.group;
        renderReport(state.report);
      });
    });

    document.querySelectorAll('input[name="copyFmt"]').forEach(r => {
      r.addEventListener('change', () => renderReport(state.report));
    });

    $('btnCopyAll').addEventListener('click', () => {
      if (!state.report) return showToast('请先粘贴账号进行分析');
      const txt = currentCopyFormat() === 'detail' ? state.report.copy_all_detail : state.report.copy_all_simple;
      copyText(txt, '全部核对结果');
    });
    $('btnCopyOver').addEventListener('click', () => copyText(formatGroupCopy('over'), '超标账号'));
    $('btnCopyFull').addEventListener('click', () => copyText(formatGroupCopy('full'), '已跟满账号'));
    $('btnCopyUnder').addEventListener('click', () => copyText(formatGroupCopy('under'), '未跟满账号'));
    $('btnExportCSV').addEventListener('click', exportCSV);

    // Delegated clicks for group copy and order details
    document.body.addEventListener('click', (e) => {
      const detailBtn = e.target.closest('.btn-detail');
      if (detailBtn) {
        openDetailModal(detailBtn.dataset.acc);
        return;
      }
      const groupCopyBtn = e.target.closest('.btn-copy-group');
      if (groupCopyBtn) {
        copyText(formatGroupCopy(groupCopyBtn.dataset.gkey), '本组结果');
        return;
      }
      const closeBtn = e.target.closest('[data-close]');
      if (closeBtn) {
        $(closeBtn.dataset.close).classList.add('hidden');
        return;
      }
      if (e.target.classList.contains('modal-backdrop')) {
        e.target.parentElement.classList.add('hidden');
      }
    });

    // Tab 2 filters
    $('memberSearchInput').addEventListener('input', renderAllMembers);
    document.querySelectorAll('.pill-btn').forEach(btn => {
      btn.addEventListener('click', () => {
        document.querySelectorAll('.pill-btn').forEach(b => b.classList.remove('active'));
        btn.classList.add('active');
        state.memberFilter = btn.dataset.mfilter;
        renderAllMembers();
      });
    });
  }

  function connectSSE() {
    const es = new EventSource('/api/events');
    es.onmessage = (ev) => {
      try {
        const snap = JSON.parse(ev.data);
        renderStatus(snap);
      } catch (_) {}
    };
    es.addEventListener('update', (ev) => {
      try {
        const st = JSON.parse(ev.data);
        renderUpdateStatus(st);
      } catch (_) {}
    });
    es.onerror = () => {
      // Browser EventSource automatically reconnects
    };
  }

  async function init() {
    bindEvents();
    await loadConfig();
    try {
      const v = await api('/api/version');
      if (v && v.version) {
        $('versionBadge').textContent = 'v' + v.version.replace(/^v/i, '');
      }
    } catch (_) {}
    try {
      const snap = await api('/api/status');
      renderStatus(snap);
      if (snap.has_dataset) {
        loadAllMembers();
      }
    } catch (_) {}
    try {
      const ust = await api('/api/update/status');
      renderUpdateStatus(ust);
    } catch (_) {}
    connectSSE();
  }

  init();
})();
