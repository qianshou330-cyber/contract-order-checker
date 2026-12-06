package scraper

import (
	"encoding/json"
	"fmt"

	"contract-order-checker/internal/config"
)

// sharedJSUtils provides frame visibility, element visibility, and realistic click helpers.
const sharedJSUtils = `
function isFrameVisible() {
  try {
    let w = window;
    while (w && w !== w.top) {
      const fe = w.frameElement;
      if (!fe) break;
      const st = w.parent.getComputedStyle(fe);
      if (st.display === 'none' || st.visibility === 'hidden' || parseFloat(st.opacity) === 0) return false;
      const r = fe.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) return false;
      w = w.parent;
    }
    return true;
  } catch (e) {
    return true;
  }
}

function isElVisible(el) {
  if (!el || el.nodeType !== 1) return false;
  const st = window.getComputedStyle(el);
  if (st.display === 'none' || st.visibility === 'hidden' || parseFloat(st.opacity) === 0) return false;
  const r = el.getBoundingClientRect();
  return r.width > 0 && r.height > 0;
}

function normText(s) {
  return (s || '').replace(/\s+/g, '').trim();
}

function isDisabledEl(el) {
  if (!el) return true;
  if (el.disabled === true) return true;
  const aria = el.getAttribute('aria-disabled');
  if (aria === 'true') return true;
  const cls = (el.className || '').toString();
  if (/\b(is-disabled|disabled|layui-disabled|ant-pagination-disabled)\b/.test(cls)) return true;
  const p = el.parentElement;
  if (p) {
    const pcls = (p.className || '').toString();
    if (/\b(is-disabled|disabled|layui-disabled|ant-pagination-disabled)\b/.test(pcls)) return true;
  }
  return false;
}

function fireClick(el) {
  try { el.scrollIntoView({ block: 'center', inline: 'center' }); } catch (e) {}
  const r = el.getBoundingClientRect();
  const cx = r.left + r.width / 2;
  const cy = r.top + r.height / 2;
  const opts = { bubbles: true, cancelable: true, view: window, clientX: cx, clientY: cy };
  try { el.dispatchEvent(new PointerEvent('pointerdown', opts)); } catch (e) {}
  try { el.dispatchEvent(new MouseEvent('mousedown', opts)); } catch (e) {}
  try { el.dispatchEvent(new PointerEvent('pointerup', opts)); } catch (e) {}
  try { el.dispatchEvent(new MouseEvent('mouseup', opts)); } catch (e) {}
  try { el.click(); } catch (e) {
    try { el.dispatchEvent(new MouseEvent('click', opts)); } catch (_) {}
  }
}
`

func buildDetectLoginScript(topMenu, sideMenu string) string {
	tm, _ := json.Marshal(topMenu)
	sm, _ := json.Marshal(sideMenu)
	return fmt.Sprintf(`(() => {
%s
  if (!isFrameVisible()) return { visibleFrame: false, loggedIn: false };
  const topTarget = normText(%s);
  const sideTarget = normText(%s);
  const pwdInputs = Array.from(document.querySelectorAll('input[type="password"]')).filter(isElVisible);
  const hasPasswordInput = pwdInputs.length > 0;
  let foundTop = false;
  let foundSide = false;
  const nodes = document.querySelectorAll('li, a, button, span, div, [role="menuitem"]');
  for (const el of nodes) {
    if (!isElVisible(el)) continue;
    const t = normText(el.textContent);
    if (!t || t.length > 30) continue;
    if (topTarget && t === topTarget) foundTop = true;
    if (sideTarget && t === sideTarget) foundSide = true;
    if (foundTop || foundSide) break;
  }
  const loggedIn = !hasPasswordInput && (foundTop || foundSide);
  return {
    visibleFrame: true,
    loggedIn,
    hasPasswordInput,
    foundTop,
    foundSide,
    url: location.href,
    title: document.title || ''
  };
})()`, sharedJSUtils, string(tm), string(sm))
}

// zone: "top" | "sidebar" | "main"
func buildSmartClickScript(targetText, zone string, allowRefreshIcon bool) string {
	tt, _ := json.Marshal(targetText)
	zn, _ := json.Marshal(zone)
	return fmt.Sprintf(`(() => {
%s
  if (!isFrameVisible()) return { clicked: false, reason: 'hidden_frame' };
  const target = normText(%s);
  const zone = %s;
  const allowRefreshIcon = %v;

  function inSelector(el, sel) {
    try { return !!(el.closest && el.closest(sel)); } catch (e) { return false; }
  }

  function findClickableAncestor(el) {
    const clickable = el.closest('button, a, li.el-menu-item, li.ant-menu-item, .el-submenu__title, .el-sub-menu__title, .el-radio-button, .el-tabs__item, label, [role="button"], [role="menuitem"], [role="tab"]');
    if (clickable && isElVisible(clickable) && normText(clickable.textContent).length <= target.length + 12) {
      return clickable;
    }
    return el;
  }

  const candidates = [];
  const all = document.querySelectorAll('button, a, li, span, div, label, [role="button"], [role="menuitem"], [role="tab"]');
  for (const el of all) {
    if (!isElVisible(el)) continue;
    // Never confuse TagsView chips with sidebar menu or toolbar buttons
    if (inSelector(el, '.tags-view-container, .tags-view-wrapper, .tags-view-item')) continue;

    const txt = normText(el.textContent);
    const titleAttr = normText(el.getAttribute('title') || el.getAttribute('aria-label') || '');
    let score = 0;

    if (txt === target) {
      score += 120;
    } else if (titleAttr === target) {
      score += 110;
    } else if (target && txt.includes(target) && txt.length <= target.length + 4) {
      score += 50;
    } else {
      continue;
    }

    const clickTarget = findClickableAncestor(el);
    if (isDisabledEl(clickTarget)) continue;
    const rect = clickTarget.getBoundingClientRect();

    // Prefer leaf-ish text nodes so giant wrapper divs don't win
    if (el.children.length === 0) score += 20;
    if (/^(BUTTON|A|LI|LABEL)$/.test(clickTarget.tagName)) score += 15;

    if (zone === 'top') {
      if (inSelector(clickTarget, '.sidebar-container, aside, .el-aside')) score -= 80;
      if (inSelector(clickTarget, '.topmenu-container, .navbar, header, .el-header, .el-menu--horizontal')) score += 60;
      if (rect.top < 110) score += 40;
    } else if (zone === 'sidebar') {
      if (inSelector(clickTarget, '.topmenu-container, .navbar, header, .el-menu--horizontal')) score -= 80;
      if (inSelector(clickTarget, '.sidebar-container, aside, .el-aside, .el-menu--vertical, .layui-side')) score += 70;
      if (rect.left < 300) score += 35;
    } else if (zone === 'main') {
      if (inSelector(clickTarget, '.sidebar-container, .navbar, header, .topmenu-container')) score -= 90;
      if (inSelector(clickTarget, '.app-main, main, .el-main, .app-container, .el-form, .el-row')) score += 40;
    }

    candidates.push({ el: clickTarget, score, text: normText(clickTarget.textContent), tag: clickTarget.tagName, cls: (clickTarget.className || '').toString() });
  }

  // Fallback for RuoYi <right-toolbar> icon-only refresh button
  if (candidates.length === 0 && allowRefreshIcon) {
    const iconBtns = document.querySelectorAll('.top-right-btn button, .right-toolbar button, .app-main button.is-circle, button');
    for (const btn of iconBtns) {
      if (!isElVisible(btn) || isDisabledEl(btn)) continue;
      if (inSelector(btn, '.sidebar-container, .navbar, .tags-view-container')) continue;
      const t = normText(btn.textContent);
      if (t === '重置' || t === '搜索' || t === '导出' || t === '修改') continue;
      const hasRefreshIcon = !!(btn.querySelector('.el-icon-refresh, .el-icon-refresh-right, [class*="refresh"], svg'));
      const title = normText(btn.getAttribute('title') || btn.getAttribute('aria-label') || '');
      const inRightToolbar = inSelector(btn, '.top-right-btn, .right-toolbar');
      if (title === '刷新' || (hasRefreshIcon && inRightToolbar)) {
        candidates.push({ el: btn, score: title === '刷新' ? 95 : 80, text: title || 'icon-refresh', tag: btn.tagName, cls: (btn.className || '').toString() });
      }
    }
  }

  if (candidates.length === 0) {
    return { clicked: false, reason: 'not_found' };
  }
  candidates.sort((a, b) => b.score - a.score);
  const best = candidates[0];
  fireClick(best.el);
  return {
    clicked: true,
    matchedText: best.text,
    tag: best.tag,
    cls: best.cls,
    score: best.score
  };
})()`, sharedJSUtils, string(tt), string(zn), allowRefreshIcon)
}

func buildIsLoadingScript() string {
	return fmt.Sprintf(`(() => {
%s
  if (!isFrameVisible()) return false;
  const masks = document.querySelectorAll('.el-loading-mask, .layui-layer-loading, .ant-spin-spinning, .vxe-loading');
  for (const m of masks) {
    if (isElVisible(m)) return true;
  }
  return false;
})()`, sharedJSUtils)
}

func buildMaximizePageSizeScript() string {
	return fmt.Sprintf(`(async () => {
%s
  if (!isFrameVisible()) return { changed: false, reason: 'hidden_frame' };
  const sleep = (ms) => new Promise(r => setTimeout(r, ms));

  // ElementUI / Element Plus .el-pagination__sizes
  const sizeWrap = document.querySelector('.el-pagination__sizes .el-select, .el-pagination__sizes');
  if (sizeWrap && isElVisible(sizeWrap)) {
    const input = sizeWrap.querySelector('input');
    const curText = input ? (input.value || '') : (sizeWrap.textContent || '');
    const curMatch = curText.match(/(\d+)/);
    const curNum = curMatch ? parseInt(curMatch[1], 10) : 0;
    if (curNum >= 100) {
      return { changed: false, current: curText, reason: 'already_large' };
    }
    const trigger = sizeWrap.querySelector('.el-input, input, .el-select__wrapper') || sizeWrap;
    fireClick(trigger);
    await sleep(300);

    const dropdowns = Array.from(document.querySelectorAll('.el-select-dropdown, .el-popper')).filter(isElVisible);
    let bestOpt = null;
    let bestNum = curNum;
    for (const dd of dropdowns) {
      const opts = dd.querySelectorAll('.el-select-dropdown__item, li');
      for (const opt of opts) {
        if (!isElVisible(opt) || isDisabledEl(opt)) continue;
        const txt = (opt.textContent || '').trim();
        if (!/条\/页|\/\s*page|\d+/.test(txt)) continue;
        const m = txt.match(/(\d+)/);
        if (!m) continue;
        const num = parseInt(m[1], 10);
        if (num > bestNum && num <= 500) {
          bestNum = num;
          bestOpt = { el: opt, text: txt, num };
        }
      }
    }
    if (bestOpt) {
      fireClick(bestOpt.el);
      return { changed: true, selected: bestOpt.text, size: bestOpt.num };
    }
    // Close dropdown if nothing selected
    try { document.body.click(); } catch (e) {}
    return { changed: false, current: curText, reason: 'no_larger_option' };
  }

  // Layui select inside .layui-laypage-limits
  const layuiSel = document.querySelector('.layui-laypage-limits select');
  if (layuiSel && isElVisible(layuiSel)) {
    let bestVal = '';
    let bestNum = parseInt(layuiSel.value || '0', 10) || 0;
    for (const opt of Array.from(layuiSel.options || [])) {
      const n = parseInt(opt.value || opt.text || '0', 10) || 0;
      if (n > bestNum && n <= 500) {
        bestNum = n;
        bestVal = opt.value;
      }
    }
    if (bestVal) {
      layuiSel.value = bestVal;
      layuiSel.dispatchEvent(new Event('change', { bubbles: true }));
      return { changed: true, selected: bestVal, size: bestNum };
    }
  }

  return { changed: false, reason: 'no_size_selector' };
})()`, sharedJSUtils)
}

func buildExtractTableScript(cfg config.Config) string {
	colCfg, _ := json.Marshal(map[string]interface{}{
		"account": cfg.AccountColumns,
		"product": cfg.ProductColumns,
		"endTime": cfg.EndTimeColumns,
		"orderId": cfg.OrderIDColumns,
	})

	return fmt.Sprintf(`(() => {
%s
  if (!isFrameVisible()) return { foundTable: false, reason: 'hidden_frame' };
  const colCfg = %s;

  function cleanCell(el) {
    return (el && el.textContent ? el.textContent : '').replace(/\s+/g, ' ').trim();
  }
  function cleanAccountCell(el) {
    return (el && el.textContent ? el.textContent : '').replace(/[\s\u200b\ufeff]+/g, '').trim();
  }
  function cleanHeader(el) {
    return (el && el.textContent ? el.textContent : '').replace(/\s+/g, '').trim();
  }

  function extractFromContainer() {
    // 1. ElementUI / Element Plus (.el-table) - explicitly avoid .el-table__fixed duplicates!
    const elTables = Array.from(document.querySelectorAll('.el-table')).filter(isElVisible);
    if (elTables.length > 0) {
      elTables.sort((a, b) => (b.offsetWidth * b.offsetHeight) - (a.offsetWidth * a.offsetHeight));
      const tbl = elTables[0];
      const headerThs = Array.from(tbl.querySelectorAll('.el-table__header-wrapper table thead tr:last-child th, .el-table__header-wrapper table thead tr th'))
        .filter(th => !th.classList.contains('gutter') && !th.closest('.el-table__fixed, .el-table__fixed-right'));
      // If multi-row thead existed, take the row with the most columns
      const headerRows = Array.from(tbl.querySelectorAll('.el-table__header-wrapper table thead tr'));
      let ths = headerThs;
      if (headerRows.length > 0) {
        headerRows.sort((a, b) => b.querySelectorAll('th').length - a.querySelectorAll('th').length);
        ths = Array.from(headerRows[0].querySelectorAll('th')).filter(th => !th.classList.contains('gutter'));
      }
      const bodyRows = Array.from(tbl.querySelectorAll('.el-table__body-wrapper table tbody tr'))
        .filter(tr => !tr.closest('.el-table__fixed, .el-table__fixed-right') && !tr.classList.contains('el-table__empty-block'));
      return { framework: 'element-ui', headers: ths.map(cleanHeader), bodyRows };
    }

    // 2. Layui (.layui-table-view) - explicitly read .layui-table-main, ignore .layui-table-fixed!
    const layuiViews = Array.from(document.querySelectorAll('.layui-table-view')).filter(isElVisible);
    if (layuiViews.length > 0) {
      layuiViews.sort((a, b) => (b.offsetWidth * b.offsetHeight) - (a.offsetWidth * a.offsetHeight));
      const v = layuiViews[0];
      const ths = Array.from(v.querySelectorAll('.layui-table-header table thead tr:first-child th'))
        .filter(th => !th.classList.contains('layui-table-patch'));
      const bodyRows = Array.from(v.querySelectorAll('.layui-table-body.layui-table-main table tbody tr'));
      return { framework: 'layui', headers: ths.map(cleanHeader), bodyRows };
    }

    // 3. Ant Design (.ant-table)
    const antTables = Array.from(document.querySelectorAll('.ant-table')).filter(isElVisible);
    if (antTables.length > 0) {
      antTables.sort((a, b) => (b.offsetWidth * b.offsetHeight) - (a.offsetWidth * a.offsetHeight));
      const t = antTables[0];
      const ths = Array.from(t.querySelectorAll('.ant-table-thead tr:last-child th'));
      const bodyRows = Array.from(t.querySelectorAll('.ant-table-tbody tr'))
        .filter(tr => !tr.classList.contains('ant-table-measure-row') && !tr.classList.contains('ant-table-placeholder'));
      return { framework: 'ant-design', headers: ths.map(cleanHeader), bodyRows };
    }

    // 4. Bootstrap Table / FastAdmin (.fixed-table-container)
    const bsTables = Array.from(document.querySelectorAll('.fixed-table-container')).filter(isElVisible);
    if (bsTables.length > 0) {
      const t = bsTables[0];
      let ths = Array.from(t.querySelectorAll('.fixed-table-header table thead tr:first-child th'));
      if (ths.length === 0) ths = Array.from(t.querySelectorAll('.fixed-table-body table thead tr:first-child th'));
      const bodyRows = Array.from(t.querySelectorAll('.fixed-table-body table tbody tr'))
        .filter(tr => !tr.classList.contains('no-records-found'));
      return { framework: 'bootstrap-table', headers: ths.map(cleanHeader), bodyRows };
    }

    // 5. Generic visible <table>
    const tables = Array.from(document.querySelectorAll('table')).filter(t => isElVisible(t) && t.querySelectorAll('th, td').length > 4);
    if (tables.length > 0) {
      tables.sort((a, b) => (b.offsetWidth * b.offsetHeight) - (a.offsetWidth * a.offsetHeight));
      const t = tables[0];
      const ths = Array.from(t.querySelectorAll('thead tr:last-child th'));
      const bodyRows = Array.from(t.querySelectorAll('tbody tr'));
      return { framework: 'generic', headers: ths.map(cleanHeader), bodyRows };
    }
    return null;
  }

  function mapColumns(headers, bodyRows) {
    const findCol = (keywords, forbiddenSubstrs) => {
      // Pass 1: exact match in keyword priority order
      for (const kw of keywords) {
        const k = normText(kw);
        for (let i = 0; i < headers.length; i++) {
          if (headers[i] === k) return i;
        }
      }
      // Pass 2: substring match respecting forbidden substrings
      for (const kw of keywords) {
        const k = normText(kw);
        for (let i = 0; i < headers.length; i++) {
          const h = headers[i];
          if (!h || !h.includes(k)) continue;
          if (forbiddenSubstrs && forbiddenSubstrs.some(f => h.includes(f))) continue;
          return i;
        }
      }
      return -1;
    };

    const colMap = {
      account: findCol(colCfg.account, ['代理', '团队长', '推荐']),
      product: findCol(colCfg.product, ['ID', 'id', '编号']),
      endTime: findCol(colCfg.endTime, ['买入', '创建', '下单']),
      orderId: findCol(colCfg.orderId, ['产品', '会员', '用户'])
    };

    // Pass 3: content-based heuristic fallback if any core column wasn't found by header
    if ((colMap.account < 0 || colMap.endTime < 0) && bodyRows.length > 0) {
      const sample = bodyRows.slice(0, 5).map(tr => Array.from(tr.querySelectorAll('td')));
      const numCols = sample.reduce((m, r) => Math.max(m, r.length), 0);
      if (colMap.account < 0) {
        for (let c = 0; c < numCols; c++) {
          let hits = 0;
          for (const r of sample) {
            if (r[c] && /^1[3-9]\d{9}$/.test(cleanAccountCell(r[c]))) hits++;
          }
          if (hits >= Math.ceil(sample.length / 2)) { colMap.account = c; break; }
        }
      }
      if (colMap.endTime < 0) {
        // Scan from right to left so 结束时间 beats 买入时间
        for (let c = numCols - 1; c >= 0; c--) {
          let hits = 0;
          for (const r of sample) {
            if (r[c] && /\d{4}[-/]\d{2}[-/]\d{2}\s+\d{2}:\d{2}:\d{2}/.test(cleanCell(r[c]))) hits++;
          }
          if (hits >= Math.ceil(sample.length / 2)) { colMap.endTime = c; break; }
        }
      }
    }
    return colMap;
  }

  function readPagination() {
    const pg = { currentPage: 1, totalPages: 0, totalItems: 0, hasNext: false, hasPrev: false, found: false };

    // ElementUI / Element Plus
    const elPg = document.querySelector('.el-pagination');
    if (elPg && isElVisible(elPg)) {
      pg.found = true;
      const active = elPg.querySelector('.el-pager li.active, .el-pager li.is-active');
      if (active) pg.currentPage = parseInt((active.textContent || '1').trim(), 10) || 1;
      const nums = Array.from(elPg.querySelectorAll('.el-pager li.number'))
        .map(li => parseInt((li.textContent || '0').trim(), 10) || 0)
        .filter(n => n > 0);
      if (nums.length > 0) pg.totalPages = Math.max(...nums);
      const totalEl = elPg.querySelector('.el-pagination__total');
      if (totalEl) {
        const m = (totalEl.textContent || '').match(/(\d+)/);
        if (m) pg.totalItems = parseInt(m[1], 10);
      }
      const nextBtn = elPg.querySelector('button.btn-next');
      const prevBtn = elPg.querySelector('button.btn-prev');
      pg.hasNext = !!(nextBtn && isElVisible(nextBtn) && !isDisabledEl(nextBtn));
      pg.hasPrev = !!(prevBtn && isElVisible(prevBtn) && !isDisabledEl(prevBtn));
      return pg;
    }

    // Layui
    const layPg = document.querySelector('.layui-laypage');
    if (layPg && isElVisible(layPg)) {
      pg.found = true;
      const cur = layPg.querySelector('.layui-laypage-curr em:last-child, .layui-laypage-curr');
      if (cur) pg.currentPage = parseInt((cur.textContent || '1').trim(), 10) || 1;
      const cnt = layPg.querySelector('.layui-laypage-count');
      if (cnt) {
        const m = (cnt.textContent || '').match(/(\d+)/);
        if (m) pg.totalItems = parseInt(m[1], 10);
      }
      const nextBtn = layPg.querySelector('a.layui-laypage-next');
      const prevBtn = layPg.querySelector('a.layui-laypage-prev');
      pg.hasNext = !!(nextBtn && isElVisible(nextBtn) && !isDisabledEl(nextBtn));
      pg.hasPrev = !!(prevBtn && isElVisible(prevBtn) && !isDisabledEl(prevBtn));
      return pg;
    }

    // Ant Design
    const antPg = document.querySelector('.ant-pagination');
    if (antPg && isElVisible(antPg)) {
      pg.found = true;
      const cur = antPg.querySelector('.ant-pagination-item-active');
      if (cur) pg.currentPage = parseInt((cur.textContent || '1').trim(), 10) || 1;
      const nextBtn = antPg.querySelector('li.ant-pagination-next button, li.ant-pagination-next');
      pg.hasNext = !!(nextBtn && isElVisible(nextBtn) && !isDisabledEl(nextBtn));
      return pg;
    }

    // Bootstrap Table / Generic
    const nextGeneric = Array.from(document.querySelectorAll('.pagination li.page-next a, a, button'))
      .find(el => isElVisible(el) && !isDisabledEl(el) && /^(下一页|›|»)$/.test(normText(el.textContent)));
    if (nextGeneric) {
      pg.found = true;
      pg.hasNext = true;
    }
    return pg;
  }

  const tbl = extractFromContainer();
  if (!tbl) {
    return { foundTable: false, reason: 'no_table', pagination: readPagination() };
  }

  const colMap = mapColumns(tbl.headers, tbl.bodyRows);
  const rows = [];
  const fpParts = [];

  for (const tr of tbl.bodyRows) {
    const tds = Array.from(tr.querySelectorAll('td'));
    if (tds.length === 0) continue;
    // Skip "暂无数据" single-cell rows
    if (tds.length === 1 && /暂无|No data|无数据/i.test(tds[0].textContent || '')) continue;

    const acc = colMap.account >= 0 && tds[colMap.account] ? cleanAccountCell(tds[colMap.account]) : '';
    const prod = colMap.product >= 0 && tds[colMap.product] ? cleanCell(tds[colMap.product]) : '';
    const endT = colMap.endTime >= 0 && tds[colMap.endTime] ? cleanCell(tds[colMap.endTime]) : '';
    const oid = colMap.orderId >= 0 && tds[colMap.orderId] ? cleanCell(tds[colMap.orderId]) : '';
    if (!acc && !prod && !endT) continue;

    rows.push({ account: acc, product: prod, end_time: endT, order_id: oid });
    fpParts.push(oid + '|' + acc + '|' + prod + '|' + endT);
  }

  const pg = readPagination();
  const fp = rows.length + '#' + (fpParts[0] || '') + '#' + (fpParts[Math.floor(fpParts.length / 2)] || '') + '#' + (fpParts[fpParts.length - 1] || '');

  return {
    foundTable: true,
    framework: tbl.framework,
    headers: tbl.headers,
    colMap,
    rows,
    pageFingerprint: fp,
    pagination: pg
  };
})()`, sharedJSUtils, string(colCfg))
}

func buildPaginationClickScript(action string) string {
	act, _ := json.Marshal(action)
	return fmt.Sprintf(`(() => {
%s
  if (!isFrameVisible()) return { clicked: false, reason: 'hidden_frame' };
  const action = %s;

  if (action === 'next') {
    const selectors = [
      '.el-pagination button.btn-next',
      '.layui-laypage a.layui-laypage-next',
      '.ant-pagination li.ant-pagination-next button',
      '.ant-pagination li.ant-pagination-next',
      '.pagination li.page-next a'
    ];
    for (const sel of selectors) {
      const btn = document.querySelector(sel);
      if (btn && isElVisible(btn) && !isDisabledEl(btn)) {
        fireClick(btn);
        return { clicked: true, selector: sel };
      }
    }
    const generic = Array.from(document.querySelectorAll('button, a')).find(el =>
      isElVisible(el) && !isDisabledEl(el) && /^(下一页|›|»)$/.test(normText(el.textContent))
    );
    if (generic) {
      fireClick(generic);
      return { clicked: true, selector: 'generic_next' };
    }
    return { clicked: false, reason: 'no_enabled_next' };
  }

  if (action === 'first') {
    // ElementUI page 1
    const elFirst = Array.from(document.querySelectorAll('.el-pagination .el-pager li.number'))
      .find(li => normText(li.textContent) === '1');
    if (elFirst && isElVisible(elFirst)) {
      if (elFirst.classList.contains('active') || elFirst.classList.contains('is-active')) {
        return { clicked: false, reason: 'already_first' };
      }
      fireClick(elFirst);
      return { clicked: true, selector: 'el_page_1' };
    }
    // Layui page 1
    const layFirst = document.querySelector('.layui-laypage a[data-page="1"]');
    if (layFirst && isElVisible(layFirst)) {
      fireClick(layFirst);
      return { clicked: true, selector: 'layui_page_1' };
    }
    // AntD page 1
    const antFirst = document.querySelector('.ant-pagination li.ant-pagination-item-1');
    if (antFirst && isElVisible(antFirst) && !antFirst.classList.contains('ant-pagination-item-active')) {
      fireClick(antFirst);
      return { clicked: true, selector: 'ant_page_1' };
    }
    return { clicked: false, reason: 'already_or_missing_first' };
  }

  return { clicked: false, reason: 'unknown_action' };
})()`, sharedJSUtils, string(act))
}

func buildConfirmExportDialogScript() string {
	return fmt.Sprintf(`(() => {
%s
  if (!isFrameVisible()) return { clicked: false, reason: 'hidden_frame' };

  // ElementUI / Element Plus MessageBox (standard RuoYi-Vue export confirmation popup)
  const elBoxes = Array.from(document.querySelectorAll('.el-message-box__wrapper, .el-message-box, .el-dialog__wrapper')).filter(isElVisible);
  for (const box of elBoxes) {
    const primary = box.querySelector('.el-message-box__btns button.el-button--primary, .el-dialog__footer button.el-button--primary');
    if (primary && isElVisible(primary) && !isDisabledEl(primary)) {
      fireClick(primary);
      return { clicked: true, matchedText: normText(primary.textContent), selector: 'el-message-box-primary' };
    }
    const confirmBtn = Array.from(box.querySelectorAll('button')).find(b =>
      isElVisible(b) && !isDisabledEl(b) && /^(确定|确认|是|继续|导出)$/.test(normText(b.textContent))
    );
    if (confirmBtn) {
      fireClick(confirmBtn);
      return { clicked: true, matchedText: normText(confirmBtn.textContent), selector: 'el-message-box-text' };
    }
  }

  // Layui layer confirm dialog
  const layBtns = Array.from(document.querySelectorAll('.layui-layer-dialog .layui-layer-btn0, .layui-layer-btn .layui-layer-btn0')).filter(isElVisible);
  if (layBtns.length > 0) {
    fireClick(layBtns[0]);
    return { clicked: true, matchedText: normText(layBtns[0].textContent), selector: 'layui-layer-btn0' };
  }

  // Ant Design confirm modal
  const antBtns = Array.from(document.querySelectorAll('.ant-modal-confirm-btns button.ant-btn-primary')).filter(isElVisible);
  if (antBtns.length > 0 && !isDisabledEl(antBtns[0])) {
    fireClick(antBtns[0]);
    return { clicked: true, matchedText: normText(antBtns[0].textContent), selector: 'ant-modal-confirm' };
  }

  return { clicked: false, reason: 'no_confirm_dialog' };
})()`, sharedJSUtils)
}

func buildDiagnosticsScript(cfg config.Config) string {
	tblScript := buildExtractTableScript(cfg)
	return fmt.Sprintf(`(() => {
%s
  if (!isFrameVisible()) return { visibleFrame: false };
  const maskDigits = (s) => (s || '').replace(/\d{7,}/g, m => m.slice(0, 3) + '****' + m.slice(-2));
  const buttons = [];
  const seen = new Set();
  for (const el of document.querySelectorAll('button, a, li.el-menu-item, .el-radio-button, [role="menuitem"], [role="button"]')) {
    if (!isElVisible(el)) continue;
    const text = maskDigits((el.textContent || '').replace(/\s+/g, ' ').trim()).slice(0, 40);
    const title = (el.getAttribute('title') || el.getAttribute('aria-label') || '').trim();
    const cls = (el.className || '').toString().slice(0, 80);
    const r = el.getBoundingClientRect();
    const key = el.tagName + '|' + text + '|' + title + '|' + Math.round(r.left) + '|' + Math.round(r.top);
    if (seen.has(key)) continue;
    seen.add(key);
    if (buttons.length < 80) {
      buttons.push({ tag: el.tagName, text, title, cls, x: Math.round(r.left), y: Math.round(r.top) });
    }
  }
  const tableInfo = %s;
  return {
    visibleFrame: true,
    url: location.href,
    title: document.title || '',
    buttons,
    table: {
      found: !!tableInfo.foundTable,
      framework: tableInfo.framework || '',
      headers: tableInfo.headers || [],
      colMap: tableInfo.colMap || {},
      rowCount: tableInfo.rows ? tableInfo.rows.length : 0,
      pagination: tableInfo.pagination || {}
    }
  };
})()`, sharedJSUtils, tblScript)
}
