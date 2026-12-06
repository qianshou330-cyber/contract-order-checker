(() => {
  const state = {
    status: null,
    config: null,
    report: null,
    vaReport: null,
    allMembers: [],
    activeGroupFilter: 'all',
    vaGroupFilter: 'unauthorized',
    memberFilter: 'all',
    lastPopupVersion: 0,
    logExpanded: true,
    analyzeTimer: null,
    vaAnalyzeTimer: null
  };

  const $ = (id) => document.getElementById(id);

  function localTodayStr() {
    const d = new Date();
    const y = d.getFullYear();
    const m = String(d.getMonth() + 1).padStart(2, '0');
    const day = String(d.getDate()).padStart(2, '0');
    return `${y}-${m}-${day}`;
  }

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
      case 'scraping_last_month':
      case 'scraping_value_added': return { label: '翻页采集中', cls: 'working' };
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

    $('btnStartLogin').classList.toggle('hidden', snap.stage !== 'waiting_login');

    // Regular dataset summary strip
    const ds = snap.dataset_summary;
    if (snap.has_dataset && ds) {
      $('datasetStrip').classList.remove('hidden');
      $('dsTime').textContent = ds.scraped_at || '-';
      $('dsThisValid').textContent = `${ds.this_month_valid_rows} 笔`;
      $('dsThisMeta').textContent = `(${ds.this_month_pages}页 / 原始${ds.this_month_raw_rows}条)`;
      $('dsLastValid').textContent = `${ds.last_month_valid_rows} 笔`;
      $('dsLastMeta').textContent = `(${ds.last_month_pages}页 / 原始${ds.last_month_raw_rows}条)`;
      $('dsTotalValid').textContent = `${ds.total_valid_rows} 笔`;
      $('dsUniqueMembers').textContent = `(独立会员 ${ds.unique_members} 人)`;
      $('dsExcludedProd').textContent = `${ds.excluded_product_rows} 笔`;
      $('dsExcludedNames').textContent = ds.excluded_products_found && ds.excluded_products_found.length
        ? `[${ds.excluded_products_found.join('/')}]` : '';
      $('dsExcludedTime').textContent = `${ds.excluded_time_rows} 笔`;
    } else {
      $('datasetStrip').classList.add('hidden');
    }

    // Value-added summary strip
    const vas = snap.value_added_summary;
    if (vas) {
      $('vaTabCount').textContent = String(vas.unique_members || 0);
      $('vaSlot2005').textContent = `${vas.slot_2005_orders} 笔 / ${vas.slot_2005_amount}`;
      $('vaSlot2105').textContent = `${vas.slot_2105_orders} 笔 / ${vas.slot_2105_amount}`;
      $('vaTotalMatched').textContent = `${vas.unique_members} 人 · ${vas.matched_orders} 笔 · ${vas.total_amount_text}`;
    }

    // Logs
    const logList = $('logList');
    logList.innerHTML = (snap.logs || []).map(l =>
      `<div class="log-entry"><span class="log-time">[${escapeHtml(l.time)}]</span><span class="log-${escapeHtml(l.level)}">${escapeHtml(l.message)}</span></div>`
    ).join('');
    logList.scrollTop = logList.scrollHeight;

    // Auto-focus appropriate tab & paste box when a fresh scrape completes
    if (snap.popup_version && snap.popup_version > state.lastPopupVersion) {
      state.lastPopupVersion = snap.popup_version;
      setLogExpanded(false);
      loadAllMembers();
      try { window.focus(); } catch (_) {}

      if (snap.active_tab_hint === 'valueAdded') {
        if (vas && vas.target_date) {
          $('vaDateInput').value = vas.target_date;
          renderVaDateBadge(vas.date_info);
        }
        switchTab('valueAdded');
        setTimeout(() => {
          $('vaWhitelistTextarea').focus();
          runVaAudit();
        }, 150);
        showToast('💎 当天增值订单采集完成！请粘贴白名单核查偷跟人群');
      } else {
        switchTab('checker');
        setTimeout(() => {
          const ta = $('pasteTextarea');
          ta.focus();
          if (ta.value.trim()) runAnalyze();
          if (snap.has_raw_rows) runVaAudit();
        }, 150);
        showToast('🎉 采集完成！请直接 Ctrl+V 粘贴会员账号核对');
      }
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
    $('tabValueAdded').classList.toggle('hidden', name !== 'valueAdded');
    $('tabAllMembers').classList.toggle('hidden', name !== 'allMembers');
    if (name === 'allMembers') {
      renderAllMembers();
    } else if (name === 'valueAdded' && state.status && state.status.has_raw_rows && !state.vaReport) {
      runVaAudit();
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

  // ----- Tab 1: Regular Monthly Overlap Analysis -----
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
      showToast('请先等待常规本月+上月采集完成后再分析');
      return;
    }
    try {
      const rep = await api('/api/analyze', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          raw_input: raw,
          max_allowed: parseInt($('inputMaxAllowed').value, 10) || 10,
          smart_extract: $('chkSmartExtract').checked,
          sort_mode: $('selectSortMode').value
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

    $('pasteMeta').textContent = `唯一账号 ${rep.total_input_unique} 个（输入 ${rep.total_input_raw} 条）`;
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

    $('resultContainer').innerHTML = visibleGroups.map(g => {
      const rowsHtml = g.items.map(item => {
        const lineText = fmt === 'detail' ? item.detail_line : item.simple_line;
        const chipCls = 'chip-' + item.group;
        const noteHtml = item.note ? `<span class="note-tag">${escapeHtml(item.note)}</span>` : '';
        const monthHtml = item.total_count > 0
          ? `<span class="month-chip">本月 ${item.this_month_count} ｜ 上月 ${item.last_month_count}</span>` : '';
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
  }

  function formatGroupCopy(key) {
    if (!state.report) return '';
    const fmt = currentCopyFormat();
    const list = state.report[key] || [];
    return list.map(it => fmt === 'detail' ? it.detail_line : it.simple_line).join('\n');
  }

  // ----- Tab 2: Value-Added Order Stealer Audit -----
  function renderVaDateBadge(info) {
    const el = $('vaDateBadge');
    if (!info) return;
    el.textContent = (info.eligible ? '✅ ' : '⚠ ') + info.summary_text;
    el.className = 'va-date-badge ' + (info.eligible ? 'eligible' : 'ineligible');
  }

  async function refreshVaDateCheck() {
    const dt = $('vaDateInput').value || localTodayStr();
    try {
      const info = await api(`/api/value-added/date-check?date=${encodeURIComponent(dt)}`);
      renderVaDateBadge(info);
    } catch (_) {}
  }

  function updateVaPasteMeta() {
    const raw = $('vaWhitelistTextarea').value.trim();
    const lines = raw ? raw.split(/\r?\n/).filter(l => l.trim().length > 0).length : 0;
    $('vaPasteMeta').textContent = `当前白名单 ${lines} 行`;
  }

  async function runVaAudit() {
    updateVaPasteMeta();
    if (!state.status || !state.status.has_raw_rows) {
      return;
    }
    const targetDate = $('vaDateInput').value || localTodayStr();
    const allowNonHoliday = $('chkVaAllowNonHoliday').checked;
    try {
      const rep = await api('/api/value-added/audit', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          raw_whitelist: $('vaWhitelistTextarea').value,
          target_date: targetDate,
          allow_non_holiday: allowNonHoliday,
          smart_extract: $('chkVaSmartExtract').checked,
          sort_by: $('selectVaSort').value
        })
      });
      state.vaReport = rep;
      renderVaReport(rep);
    } catch (err) {
      showToast('增值订单核查失败: ' + err.message);
    }
  }

  function renderVaReport(rep) {
    if (!rep) return;
    renderVaDateBadge(rep.date_info);
    $('vaPasteMeta').textContent = `白名单 ${rep.whitelist_unique_count} 人（输入 ${rep.whitelist_input_raw} 条）`;
    $('vaTabCount').textContent = String(rep.unauthorized_count);

    const dupEl = $('vaDupWarning');
    if (rep.whitelist_duplicates && rep.whitelist_duplicates.length > 0) {
      const items = rep.whitelist_duplicates.map(d => `${d.account}(×${d.times})`).join('、');
      dupEl.textContent = `⚠ 白名单中检测到 ${rep.whitelist_duplicates.length} 个重复手机号（已自动去重）：${items}`;
      dupEl.classList.remove('hidden');
    } else {
      dupEl.classList.add('hidden');
    }

    $('vaStealerCount').textContent = `${rep.unauthorized_count} 人`;
    $('vaStealerOrders').textContent = `${rep.unauthorized_order_count} 笔`;
    $('vaStealerAmount').textContent = rep.unauthorized_amount_text || '0.00';

    $('vaNumStealers').textContent = String(rep.unauthorized.length);
    $('vaNumAuthorized').textContent = String(rep.authorized.length);
    $('vaNumUnused').textContent = String(rep.whitelist_unused.length);

    $('vaTotalMatched').textContent = `${rep.total_matched_members} 人 · ${rep.total_matched_orders} 笔 · ${rep.total_matched_amount_text}`;

    const container = $('vaResultContainer');
    if (!rep.date_info.eligible && !$('chkVaAllowNonHoliday').checked) {
      container.innerHTML = `
        <div class="empty-state">
          <div class="empty-icon">📅</div>
          <div class="empty-title">${escapeHtml(rep.date_info.summary_text)}</div>
          <div class="empty-desc">增值订单默认仅统计周六、周日及中国法定节假日。如需强制核查工作日测试数据，请勾选上方「允许查非节假日」。</div>
        </div>`;
      return;
    }

    if (state.vaGroupFilter === 'unauthorized') {
      if (rep.unauthorized.length === 0) {
        container.innerHTML = `
          <div class="empty-state">
            <div class="empty-icon">🛡️</div>
            <div class="empty-title">太棒了！当天未发现偷跟增值订单的会员</div>
            <div class="empty-desc">当天命中的 ${rep.total_matched_members} 位下单会员均在你的合规白名单中（或当天暂无 20:05/21:05 订单）。</div>
          </div>`;
        return;
      }
      const rowsHtml = rep.unauthorized.map(m => {
        const slotParts = [];
        if (m.slot_2005_count > 0) slotParts.push(`20:05: ${m.slot_2005_count}笔 (${m.slot_2005_amount.toFixed(2)})`);
        if (m.slot_2105_count > 0) slotParts.push(`21:05: ${m.slot_2105_count}笔 (${m.slot_2105_amount.toFixed(2)})`);
        return `
          <div class="result-row">
            <div class="row-main">
              <span class="formatted-line">${escapeHtml(m.account)}</span>
              <span class="amount-pill amount-stealer">偷跟金额：${escapeHtml(m.total_amount_text)}</span>
              <span class="status-chip chip-over">${m.order_count} 笔</span>
              <span class="month-chip">${escapeHtml(slotParts.join(' ｜ '))}</span>
            </div>
            <div>
              <button class="btn btn-xs btn-ghost btn-va-detail" data-acc="${escapeHtml(m.account)}" data-kind="unauthorized">查看 ${m.order_count} 笔明细</button>
            </div>
          </div>`;
      }).join('');
      container.innerHTML = `
        <div class="group-block group-over">
          <div class="group-head">
            <span>🚨 偷跟增值订单人群（不在白名单）— 共 ${rep.unauthorized.length} 人 · 总偷跟金额 ${escapeHtml(rep.unauthorized_amount_text)}</span>
          </div>
          <div>${rowsHtml}</div>
        </div>`;
      return;
    }

    if (state.vaGroupFilter === 'authorized') {
      if (rep.authorized.length === 0) {
        container.innerHTML = `<div class="empty-state"><div class="empty-title">暂无白名单合规已跟记录</div></div>`;
        return;
      }
      const rowsHtml = rep.authorized.map(m => {
        const noteHtml = m.note ? `<span class="note-tag">${escapeHtml(m.note)}</span>` : '';
        return `
          <div class="result-row">
            <div class="row-main">
              <span class="formatted-line">${escapeHtml(m.account)}</span>
              ${noteHtml}
              <span class="amount-pill amount-ok">跟单金额：${escapeHtml(m.total_amount_text)}</span>
              <span class="status-chip chip-full">${m.order_count} 笔</span>
            </div>
            <div>
              <button class="btn btn-xs btn-ghost btn-va-detail" data-acc="${escapeHtml(m.account)}" data-kind="authorized">查看明细</button>
            </div>
          </div>`;
      }).join('');
      container.innerHTML = `
        <div class="group-block group-full">
          <div class="group-head"><span>✅ 白名单合规已跟 — 共 ${rep.authorized.length} 人</span></div>
          <div>${rowsHtml}</div>
        </div>`;
      return;
    }

    if (rep.whitelist_unused.length === 0) {
      container.innerHTML = `<div class="empty-state"><div class="empty-title">白名单成员今天已全部下单（或尚未粘贴白名单）</div></div>`;
      return;
    }
    const unusedHtml = rep.whitelist_unused.map(u => `
      <div class="result-row">
        <div class="row-main">
          <span class="formatted-line">${escapeHtml(u.Account)}</span>
          ${u.Note ? `<span class="note-tag">${escapeHtml(u.Note)}</span>` : ''}
          <span class="status-chip chip-zero">今天 20:05/21:05 未下单</span>
        </div>
      </div>`).join('');
    container.innerHTML = `
      <div class="group-block group-zero">
        <div class="group-head"><span>⚪ 白名单有资格但未下单 — 共 ${rep.whitelist_unused.length} 人</span></div>
        <div>${unusedHtml}</div>
      </div>`;
  }

  function openVaDetailModal(account, kind) {
    if (!state.vaReport) return;
    const list = kind === 'authorized' ? state.vaReport.authorized : state.vaReport.unauthorized;
    const m = list.find(x => x.account === account);
    if (!m) return;

    const label = kind === 'authorized' ? '合规增值订单明细' : '🚨 偷跟增值订单明细';
    $('detailModalTitle').textContent = `${label} — ${account}`;
    $('detailModalSummary').textContent = `${account} ｜ 日期：${state.vaReport.target_date} ｜ 共 ${m.order_count} 笔 ｜ 合计交易金额：${m.total_amount_text}`;
    $('detailCol2Head').textContent = '场次';
    $('detailCol5Head').textContent = '交易金额';
    $('detailModalTbody').innerHTML = (m.orders || []).map((o, idx) => `
      <tr>
        <td>${idx + 1}</td>
        <td><span class="status-chip chip-over">${escapeHtml(o.slot_minute)}</span></td>
        <td><strong>${escapeHtml(o.product)}</strong></td>
        <td style="font-family:Consolas,monospace;">${escapeHtml(o.end_time)}</td>
        <td style="font-family:Consolas,monospace;font-weight:700;color:#dc2626;">${escapeHtml(o.amount_text)}</td>
      </tr>
    `).join('');
    $('detailModal').classList.remove('hidden');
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
    $('detailCol2Head').textContent = '所属月份';
    $('detailCol5Head').textContent = '页码';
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
    $('cfgTopMenu').value = c.top_menu_text || '';
    $('cfgSideMenu').value = c.side_menu_text || '';
    $('cfgRefreshBtn').value = c.refresh_button_text || '';
    $('cfgThisMonthBtn').value = c.this_month_button_text || '';
    $('cfgLastMonthBtn').value = c.last_month_button_text || '';
    $('cfgTargetTimes').value = (c.target_end_times || []).join(', ');
    $('cfgExcludedProducts').value = (c.excluded_products || []).join(', ');
    $('cfgVaEndMinutes').value = (c.value_added_end_minutes || ['20:05', '21:05']).join(', ');
    $('cfgCustomHolidays').value = (c.custom_holidays || []).join(', ');
    $('cfgDefaultMax').value = c.default_max_count || 10;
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
      scrape_mode: 'pagination',
      top_menu_text: $('cfgTopMenu').value.trim(),
      side_menu_text: $('cfgSideMenu').value.trim(),
      refresh_button_text: $('cfgRefreshBtn').value.trim(),
      this_month_button_text: $('cfgThisMonthBtn').value.trim(),
      last_month_button_text: $('cfgLastMonthBtn').value.trim(),
      target_end_times: $('cfgTargetTimes').value.split(/[,，\s]+/).filter(Boolean),
      excluded_products: $('cfgExcludedProducts').value.split(/[,，\s]+/).filter(Boolean),
      value_added_end_minutes: $('cfgVaEndMinutes').value.split(/[,，\s]+/).filter(Boolean),
      custom_holidays: $('cfgCustomHolidays').value.split(/[,，\s]+/).filter(Boolean),
      default_max_count: parseInt($('cfgDefaultMax').value, 10) || 10,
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
      refreshVaDateCheck();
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
    for (const f of fileList) fd.append('files', f);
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
      a.download = `会员跟单核对结果_${localTodayStr()}.csv`;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
      showToast('✅ 已导出 Excel 兼容 CSV 文件');
    } catch (err) {
      showToast(err.message);
    }
  }

  async function exportVaCSV() {
    if (!state.vaReport) {
      showToast('请先采集当天增值订单后再导出');
      return;
    }
    try {
      const res = await fetch('/api/value-added/export.csv', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          raw_whitelist: $('vaWhitelistTextarea').value,
          target_date: $('vaDateInput').value || localTodayStr(),
          allow_non_holiday: $('chkVaAllowNonHoliday').checked,
          smart_extract: $('chkVaSmartExtract').checked,
          sort_by: $('selectVaSort').value
        })
      });
      if (!res.ok) throw new Error('导出失败');
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `增值订单偷跟核查_${state.vaReport.target_date}.csv`;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
      showToast('✅ 已导出偷跟核查 Excel (CSV)');
    } catch (err) {
      showToast(err.message);
    }
  }

  async function triggerValueAddedScrape(fromCurrentPage) {
    const targetDate = $('vaDateInput').value || localTodayStr();
    try {
      await api('/api/action/scrape-value-added', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ from_current_page: !!fromCurrentPage, target_date: targetDate })
      });
      switchTab('valueAdded');
      showToast(`💎 正在极速翻页采集 ${targetDate} 当天增值订单...`);
    } catch (e) {
      showToast(e.message);
    }
  }

  function bindEvents() {
    $('btnToggleLog').addEventListener('click', () => setLogExpanded(!state.logExpanded));

    $('btnStartLogin').addEventListener('click', async () => {
      try {
        await api('/api/action/start-after-login', { method: 'POST' });
        showToast('已开始常规翻页采集...');
      } catch (e) { showToast(e.message); }
    });

    $('btnScrapeValueAdded').addEventListener('click', () => triggerValueAddedScrape(false));
    $('btnVaScrapeFull').addEventListener('click', () => triggerValueAddedScrape(false));
    $('btnVaScrapeCurrent').addEventListener('click', () => triggerValueAddedScrape(true));

    $('btnScrapeCurrent').addEventListener('click', async () => {
      try {
        await api('/api/action/scrape-current-page', { method: 'POST' });
        showToast('正在从当前页面直接翻页采集本月与上月...');
      } catch (e) { showToast(e.message); }
    });

    $('btnRescrape').addEventListener('click', async () => {
      try {
        await api('/api/action/rescrape', { method: 'POST' });
        showToast('正在重新翻页采集本月与上月订单...');
      } catch (e) { showToast(e.message); }
    });

    $('btnImportExcel').addEventListener('click', () => $('importFileInput').click());
    $('importFileInput').addEventListener('change', (e) => handleImportFiles(e.target.files));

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
        if (st.state === 'up_to_date') showToast(`✅ ${st.message}`);
        else if (st.state === 'available') showToast(`✨ ${st.message}`);
      } catch (e) {
        showToast('检查更新失败: ' + e.message);
      }
    });

    $('btnApplyUpdate').addEventListener('click', async () => {
      try {
        await api('/api/update/apply', { method: 'POST' });
        showToast('开始下载并校验新版程序...');
      } catch (e) { showToast('更新启动失败: ' + e.message); }
    });
    $('btnDismissUpdate').addEventListener('click', () => $('updateBanner').classList.add('hidden'));

    $('btnSettings').addEventListener('click', openSettingsModal);
    $('btnSaveSettings').addEventListener('click', saveSettings);
    $('btnDiagnostics').addEventListener('click', openDiagnostics);
    $('btnCopyDiag').addEventListener('click', () => copyText($('diagOutput').textContent, '诊断报告'));

    document.querySelectorAll('.tab-btn').forEach(btn => {
      btn.addEventListener('click', () => switchTab(btn.dataset.tab));
    });

    // Tab 1 regular paste & live auto-analysis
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

    document.querySelectorAll('#tabChecker .kpi-card').forEach(card => {
      card.addEventListener('click', () => {
        document.querySelectorAll('#tabChecker .kpi-card').forEach(c => c.classList.remove('active-filter'));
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

    // Tab 2 Value-Added Stealer Audit events
    const scheduleVaAudit = () => {
      updateVaPasteMeta();
      clearTimeout(state.vaAnalyzeTimer);
      state.vaAnalyzeTimer = setTimeout(() => {
        if (state.status && state.status.has_raw_rows) runVaAudit();
      }, 150);
    };
    $('vaDateInput').addEventListener('change', () => {
      refreshVaDateCheck();
      scheduleVaAudit();
    });
    $('chkVaAllowNonHoliday').addEventListener('change', scheduleVaAudit);
    $('vaWhitelistTextarea').addEventListener('input', scheduleVaAudit);
    $('chkVaSmartExtract').addEventListener('change', scheduleVaAudit);
    $('selectVaSort').addEventListener('change', scheduleVaAudit);
    $('btnRunVaAudit').addEventListener('click', runVaAudit);
    $('btnVaClear').addEventListener('click', () => {
      $('vaWhitelistTextarea').value = '';
      updateVaPasteMeta();
      if (state.status && state.status.has_raw_rows) runVaAudit();
      $('vaWhitelistTextarea').focus();
    });

    document.querySelectorAll('#tabValueAdded .kpi-card').forEach(card => {
      card.addEventListener('click', () => {
        document.querySelectorAll('#tabValueAdded .kpi-card').forEach(c => c.classList.remove('active-filter'));
        card.classList.add('active-filter');
        state.vaGroupFilter = card.dataset.vagroup;
        renderVaReport(state.vaReport);
      });
    });

    $('btnVaCopySimple').addEventListener('click', () => copyText(state.vaReport && state.vaReport.copy_stealers_simple, '偷跟名单（账号+金额）'));
    $('btnVaCopyAccounts').addEventListener('click', () => copyText(state.vaReport && state.vaReport.copy_stealers_accounts, '偷跟账号列表'));
    $('btnVaCopyDetail').addEventListener('click', () => copyText(state.vaReport && state.vaReport.copy_stealers_detail, '偷跟详细名单'));
    $('btnVaExportCSV').addEventListener('click', exportVaCSV);

    // Delegated clicks
    document.body.addEventListener('click', (e) => {
      const vaDetailBtn = e.target.closest('.btn-va-detail');
      if (vaDetailBtn) {
        openVaDetailModal(vaDetailBtn.dataset.acc, vaDetailBtn.dataset.kind);
        return;
      }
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

    // Tab 3 all members filters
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
      try { renderStatus(JSON.parse(ev.data)); } catch (_) {}
    };
    es.addEventListener('update', (ev) => {
      try { renderUpdateStatus(JSON.parse(ev.data)); } catch (_) {}
    });
  }

  async function init() {
    $('vaDateInput').value = localTodayStr();
    bindEvents();
    await loadConfig();
    refreshVaDateCheck();
    try {
      const v = await api('/api/version');
      if (v && v.version) {
        $('versionBadge').textContent = 'v' + v.version.replace(/^v/i, '');
      }
    } catch (_) {}
    try {
      const snap = await api('/api/status');
      renderStatus(snap);
      if (snap.has_dataset) loadAllMembers();
    } catch (_) {}
    try {
      const ust = await api('/api/update/status');
      renderUpdateStatus(ust);
    } catch (_) {}
    connectSSE();
  }

  init();
})();
