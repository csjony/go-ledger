// True in the recorded copy on GitHub Pages, which plays back answers instead of polling the server.
const RECORDED = document.documentElement.dataset.recorded === '1';
const uptime = (sec) => { const m = Math.floor(sec / 60); return m < 1 ? 'under a minute' : m < 120 ? `${m} min` : m < 2880 ? `${Math.floor(m / 60)} h` : `${Math.floor(m / 1440)} days`; };
// The ledger's operator console. Plain JavaScript on top of the JSON API, no build step.
const $ = (id) => document.getElementById(id);
const S = { accounts: [], customers: [], eventTypes: [], demo: false, sandbox: '' };
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
const fmt = (cents, cur = 'EUR') => new Intl.NumberFormat('en-IE', { style: 'currency', currency: cur }).format(cents / 100);
// Whole units in full weight, the cents smaller, as banking apps print money.
const money = (cents, cur = 'EUR') => {
  const parts = new Intl.NumberFormat('en-IE', { style: 'currency', currency: cur }).formatToParts(cents / 100);
  let out = ''; let frac = false;
  for (const p of parts) {
    if (p.type === 'decimal') { frac = true; out += '<small class="cents">.'; continue; }
    out += frac && p.type === 'fraction' ? `${esc(p.value)}</small>` : esc(p.value);
  }
  return `<span class="money" aria-label="${esc(fmt(cents, cur))}">${out}</span>`;
};
const short = (cents, cur = 'EUR') => new Intl.NumberFormat('en-IE', { style: 'currency', currency: cur, notation: 'compact', maximumFractionDigits: 1 }).format(cents / 100);
const when = (s) => new Date(s).toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
const day = (s) => new Date(s).toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'short' });
const clock = (s) => new Date(s).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
const ago = (s) => {
  const sec = Math.round((Date.now() - new Date(s)) / 1000);
  if (sec < 60) return `${Math.max(sec, 0)}s ago`;
  if (sec < 3600) return `${Math.round(sec / 60)} min ago`;
  if (sec < 86400) return `${Math.round(sec / 3600)} h ago`;
  return when(s);
};
const inSecs = (s) => { const sec = Math.round((new Date(s) - Date.now()) / 1000); return sec <= 0 ? 'now' : sec < 90 ? `in ${sec}s` : `in ${Math.round(sec / 60)} min`; };
const acc = (id) => S.accounts.find((a) => a.id === id);
const newKey = (prefix = 'ui_') => `${prefix}${crypto.randomUUID().slice(0, 18)}`;
const reasons = { insufficient_funds: 'Insufficient funds', account_frozen: 'Account frozen' };
const icon = (n, cls = '') => `<svg class="icon ${cls}" aria-hidden="true"><use href="#i-${n}"/></svg>`;

// Initials on a colour picked from the name, so the same party always looks the same.
const hues = ['#0d6b4e', '#1d4ed8', '#7c3aed', '#b45309', '#be123c', '#0e7490', '#4d7c0f', '#9d174d', '#334155', '#a16207'];
function avatar(name, { square = false } = {}) {
  const n = String(name || '?').replace(/ · .*$/, '').replace(/\(.*?\)/g, '');
  const ini = n.split(/[^\p{L}\p{N}]+/u).filter(Boolean).slice(0, 2).map((w) => w[0]).join('').toUpperCase();
  let h = 0; for (const c of n) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return `<span class="avatar ${square ? 'sq' : ''}" style="background:${hues[h % hues.length]}" aria-hidden="true">${esc(ini || '?')}</span>`;
}
const partyName = (s) => String(s || '').replace(/ · .*$/, '');
const partyAcct = (s) => (String(s || '').match(/ · (.*)$/) || [])[1] || 'platform account';

async function call(path, { method = 'GET', body, key, raw } = {}) {
  const headers = {};
  if (body !== undefined && !raw) headers['Content-Type'] = 'application/json';
  if (key) headers['Idempotency-Key'] = key;
  if (S.key) headers.Authorization = `Bearer ${S.key}`;
  const r = await fetch(path, { method, headers, body: raw ?? (body === undefined ? undefined : JSON.stringify(body)) });
  const text = await r.text();
  let data = {};
  try { data = text ? JSON.parse(text) : {}; } catch { data = { text }; }
  return { status: r.status, ok: r.ok, replayed: r.headers.get('Idempotent-Replayed') === 'true', data };
}
async function get(path) {
  const r = await call(path);
  if (!r.ok) throw new Error(r.data.error || `The server answered HTTP ${r.status}`);
  return r.data;
}

function toast(msg) {
  const t = $('toast');
  t.innerHTML = `${icon('circle-check')}<span>${esc(msg)}</span>`; t.hidden = false;
  clearTimeout(toast.t);
  toast.t = setTimeout(() => { t.hidden = true; }, 2800);
}

function modal(title, html, onOk, okLabel = 'Save') {
  const dlg = $('modal'), form = $('modal-form');
  $('modal-title').textContent = title;
  $('modal-body').innerHTML = html;
  $('modal-result').innerHTML = '';
  $('modal-error').textContent = '';
  $('modal-ok').textContent = okLabel;
  $('modal-ok').hidden = !onOk;
  form.onsubmit = async (e) => {
    if (e.submitter?.value === 'cancel') return;
    e.preventDefault();
    const btn = $('modal-ok'); btn.disabled = true;
    try { if ((await onOk(new FormData(form))) !== false) dlg.close(); } catch (err) { $('modal-error').textContent = err.message; } finally { btn.disabled = false; }
  };
  dlg.showModal();
}

// The drawer is a modal dialog: focus moves in, Tab stays inside, Escape closes, focus goes back.
let drawerReturn = null;
function drawer(title, html) {
  const d = $('drawer');
  if (d.hidden) drawerReturn = document.activeElement;
  $('drawer-title').textContent = title;
  $('drawer-body').innerHTML = html;
  d.hidden = false;
  $('drawer-close').focus();
}
function closeDrawer() {
  if ($('drawer').hidden) return;
  $('drawer').hidden = true;
  if (drawerReturn && document.contains(drawerReturn)) drawerReturn.focus();
}
$('drawer-close').onclick = closeDrawer;
$('drawer').onclick = (e) => { if (e.target.id === 'drawer') closeDrawer(); };
document.addEventListener('keydown', (e) => {
  if ($('drawer').hidden) return;
  if (e.key === 'Escape') { closeDrawer(); return; }
  if (e.key !== 'Tab') return;
  const f = [...$('drawer').querySelectorAll('button, a[href], input, select, textarea, summary, [tabindex="0"]')].filter((x) => !x.disabled && x.offsetParent);
  if (!f.length) return;
  if (e.shiftKey && document.activeElement === f[0]) { e.preventDefault(); f.at(-1).focus(); }
  else if (!e.shiftKey && document.activeElement === f.at(-1)) { e.preventDefault(); f[0].focus(); }
});

// Rows and list items that open something are reachable and usable from the keyboard.
function activate(root, sel, fn) {
  root.querySelectorAll(sel).forEach((el) => {
    el.tabIndex = 0;
    el.onclick = (e) => { if (!e.target.closest('a, button')) fn(el); };
    el.onkeydown = (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); fn(el); } };
  });
}

const statusBadge = (t) => {
  if (t.status === 'declined') return `<span class="badge declined" title="${esc(reasons[t.decline_reason] || t.decline_reason)}">${icon('circle-x')}Declined</span>`;
  if (t.reverses_id) return `<span class="badge reversal">${icon('undo-2')}Refund</span>`;
  if (t.reversed_by_id) return `<span class="badge reversed">${icon('undo-2')}Refunded</span>`;
  return `<span class="badge posted">${icon('check')}Posted</span>`;
};
const amount = (t) => `<span class="amount ${t.status === 'declined' ? 'void' : ''}">${money(t.amount, t.currency)}</span>`;

// ---------- states ----------
// Placeholder rows shaped like the transfer table, so the page doesn't jump when it loads.
const skeletonRows = (rows = 8) => `<div class="sk-table" aria-hidden="true">${Array.from({ length: rows }, (_, i) => `<div class="sk-row"><span class="sk sk-av"></span><span class="sk-lines"><span class="sk" style="width:${46 - (i % 3) * 8}%"></span><span class="sk" style="width:${28 + (i % 2) * 8}%"></span></span><span class="sk sk-pill"></span><span class="sk sk-amt"></span></div>`).join('')}</div><span class="vh" role="status">Loading transfers</span>`;
const skeleton = (rows = 6) => `<div class="panel"><div class="panel-body" style="display:grid;gap:14px">${Array.from({ length: rows }, (_, i) => `<span class="sk" style="height:18px;width:${88 - (i % 3) * 14}%"></span>`).join('')}</div></div>`;
const empty = (title, text, ic = 'inbox') => `<div class="state">${icon(ic)}<b>${esc(title)}</b><span>${esc(text)}</span></div>`;
function failed(el, err, retry) {
  el.innerHTML = `<div class="panel"><div class="state err">${icon('triangle-alert')}<b>This page couldn't load</b><span>${esc(err.message)}</span><button class="btn" type="button" id="retry-view">${icon('refresh-cw', 'sm')}Try again</button></div></div>`;
  $('retry-view').onclick = retry;
}

// ---------- chart ----------
// A round axis top and step: 1, 2, 2.5 or 5 times a power of ten.
function niceAxis(v, ticks = 4) {
  const raw = Math.max(v, 1) / ticks, p = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * p).find((x) => x >= raw);
  return { max: step * ticks, step };
}
// Bars for posted volume, a line for declines. Drawn at the container's real size, redrawn on resize,
// with a tooltip on hover and arrow-key steps through the days for keyboard and screen-reader users.
function volumeChart(box, days) {
  let active = days.length - 1;
  const live = box.querySelector('.chart-live');
  const draw = () => {
    const W = Math.max(280, box.clientWidth), H = Math.max(200, box.clientHeight);
    const L = 58, R = 8, T = 12, B = 26, BAND = 46;
    const { max, step } = niceAxis(Math.max(...days.map((d) => d.volume)));
    const maxN = Math.max(1, ...days.map((d) => d.declined));
    const base = H - B - BAND;
    const slot = (W - L - R) / days.length, bw = Math.min(34, slot * 0.62);
    const y = (v) => base - ((base - T) * v) / max;
    let out = '';
    for (let v = 0; v <= max + 1e-9; v += step) out += `<line class="grid-line" x1="${L}" x2="${W - R}" y1="${y(v)}" y2="${y(v)}"/><text x="${L - 8}" y="${y(v) + 4}" text-anchor="end">${short(v)}</text>`;
    // Declines get their own band under the bars, on their own count scale.
    const bandTop = base + 14, bandH = BAND - 20;
    out += `<text class="band-label" x="${L - 8}" y="${bandTop + bandH - 2}" text-anchor="end">Declines</text><line class="grid-line" x1="${L}" x2="${W - R}" y1="${bandTop + bandH}" y2="${bandTop + bandH}"/>`;
    const every = W < 520 ? 3 : 2;
    days.forEach((d, i) => {
      const x = L + slot * i + slot / 2;
      const on = i === active ? ' on' : '';
      out += `<rect class="bar${on}" data-i="${i}" x="${x - bw / 2}" y="${y(d.volume)}" width="${bw}" height="${Math.max(1, base - y(d.volume))}" rx="4"/>`;
      if (d.declined) { const h = Math.max(3, (bandH * d.declined) / maxN); out += `<rect class="dec${on}" data-i="${i}" x="${x - bw / 4}" y="${bandTop + bandH - h}" width="${bw / 2}" height="${h}" rx="2"/>`; }
      out += `<rect data-i="${i}" x="${L + slot * i}" y="${T}" width="${slot}" height="${H - B - T}" fill="transparent"/>`;
      if ((days.length - 1 - i) % every === 0) out += `<text x="${x}" y="${H - 6}" text-anchor="middle">${new Date(d.day).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })}</text>`;
    });
    box.querySelector('svg').setAttribute('viewBox', `0 0 ${W} ${H}`);
    box.querySelector('svg').innerHTML = out;
    box.dataset.slot = slot; box.dataset.l = L;
    return { x: (i) => L + slot * i + slot / 2, y: (i) => y(days[i].volume) };
  };
  let geo = draw();
  const tip = box.querySelector('.tip');
  const show = (i, announce) => {
    active = i;
    box.querySelectorAll('rect.bar, rect.dec').forEach((r) => r.classList.toggle('on', Number(r.dataset.i) === i));
    const d = days[i];
    tip.innerHTML = `<b>${fmt(d.volume)}</b> <span>${day(d.day)}</span><br><span>${d.posted} posted · ${d.declined} declined</span>`;
    tip.style.left = `${geo.x(i)}px`; tip.style.top = `${geo.y(i)}px`; tip.hidden = false;
    if (announce) live.textContent = `${day(d.day)}: ${fmt(d.volume)} posted in ${d.posted} transfers, ${d.declined} declined.`;
  };
  box.onmousemove = (e) => { const i = e.target.dataset?.i; if (i !== undefined) show(Number(i)); };
  box.onmouseleave = () => { tip.hidden = true; };
  box.onkeydown = (e) => {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return;
    e.preventDefault();
    const i = e.key === 'Home' ? 0 : e.key === 'End' ? days.length - 1 : Math.min(days.length - 1, Math.max(0, active + (e.key === 'ArrowLeft' ? -1 : 1)));
    show(i, true);
  };
  box.onfocus = () => show(active, true);
  box.onblur = () => { tip.hidden = true; };
  const ro = new ResizeObserver(() => { geo = draw(); if (!tip.hidden) show(active); });
  ro.observe(box);
  return () => ro.disconnect();
}

// ---------- shared bits ----------
function transferTable(list) {
  if (!list.length) return empty('No transfers match', 'Try another status, account or search.', 'search');
  const byDay = [];
  for (const t of list) {
    const d = new Date(t.created_at).toDateString();
    if (!byDay.length || byDay.at(-1).d !== d) byDay.push({ d, at: t.created_at, rows: [] });
    byDay.at(-1).rows.push(t);
  }
  const dayHead = (g) => {
    const posted = {}; let declined = 0;
    for (const t of g.rows) { if (t.status === 'declined') declined++; else posted[t.currency] = (posted[t.currency] || 0) + t.amount; }
    const sums = Object.entries(posted).map(([cur, v]) => fmt(v, cur)).join(' + ') || 'nothing';
    return `<tr class="day-row"><th colspan="5" scope="rowgroup"><span class="d">${day(g.at)}</span><span class="d-sum">${g.rows.length} ${g.rows.length === 1 ? 'transfer' : 'transfers'} · ${sums} posted${declined ? ` · ${declined} declined` : ''}</span></th></tr>`;
  };
  const row = (t) => `<tr class="row" data-transfer="${t.id}" aria-label="Transfer ${t.id}: ${esc(t.from_name)} to ${esc(t.to_name)}, ${fmt(t.amount, t.currency)}, ${t.status}">
      <td class="c-main"><div class="party">${avatar(t.from_name)}<div class="who"><b>${esc(partyName(t.from_name))} <span class="muted" style="display:inline">→</span> ${esc(partyName(t.to_name))}</b><span>${esc(partyAcct(t.from_name))} to ${esc(partyAcct(t.to_name))}</span></div></div></td>
      <td class="c-hide small">${esc(t.description)}</td>
      <td class="c-side">${statusBadge(t)}</td>
      <td class="c-meta nowrap small muted">${new Date(t.created_at).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })}</td>
      <td class="c-amt num">${amount(t)}</td></tr>`;
  return `<table class="stack-sm grouped"><thead><tr><th>Parties</th><th>Description</th><th>Status</th><th>Time</th><th class="num">Amount</th></tr></thead>
    ${byDay.map((g) => `<tbody>${dayHead(g)}${g.rows.map(row).join('')}</tbody>`).join('')}</table>`;
}
function bindTransfers(el) { activate(el, '[data-transfer]', (r) => openTransfer(Number(r.dataset.transfer))); }

async function openTransfer(id) {
  const t = await get(`/transfers/${id}`);
  const fromA = acc(t.from_account_id), toA = acc(t.to_account_id);
  const debit = t.entries.filter((e) => e.amount < 0), credit = t.entries.filter((e) => e.amount > 0);
  const line = (e) => `<div class="party" style="margin-top:6px">${avatar(acc(e.account_id)?.name, { square: true })}<div class="who"><b class="small">${esc(acc(e.account_id)?.name ?? `#${e.account_id}`)}</b><span class="amount ${e.amount < 0 ? 'neg' : 'pos'}">${e.amount < 0 ? '−' : '+'}${fmt(Math.abs(e.amount), t.currency)}</span></div></div>`;
  drawer(`Transfer #${t.id}`, `<div>${statusBadge(t)}</div>
    <h2 class="figure receipt-amount ${t.status === 'declined' ? 'muted' : ''}">${fmt(t.amount, t.currency)}</h2>
    <div class="flow">${esc(t.from_name)} ${icon('arrow-right')} ${esc(t.to_name)}</div>
    ${t.status === 'declined' ? `<div class="result bad">${icon('circle-x')}<div>Declined: ${esc(reasons[t.decline_reason] || t.decline_reason)}. A declined transfer is kept for the record but moves no money.</div></div>` : ''}
    <h3>Double entry</h3>
    ${t.entries.length ? `<div class="tacct"><div><div class="h">Debit</div>${debit.map(line).join('')}</div><div><div class="h">Credit</div>${credit.map(line).join('')}</div>
      <div class="sum"><span class="muted">Entries sum to</span><b class="amount">${fmt(t.entries.reduce((s, e) => s + e.amount, 0), t.currency)}</b></div></div>`
      : '<p class="muted">No entries.</p>'}
    <h3>Details</h3>
    <dl class="kvs left"><dt>Description</dt><dd>${esc(t.description) || '–'}</dd>
      <dt>Idempotency key</dt><dd><code>${esc(t.idempotency_key)}</code></dd>
      <dt>Created</dt><dd>${new Date(t.created_at).toLocaleString('en-GB')}</dd>
      ${t.reverses_id ? `<dt>Refund of</dt><dd><a href="#" data-open="${t.reverses_id}">Transfer #${t.reverses_id}</a></dd>` : ''}
      ${t.reversed_by_id ? `<dt>Refunded by</dt><dd><a href="#" data-open="${t.reversed_by_id}">Transfer #${t.reversed_by_id}</a></dd>` : ''}</dl>
    <h3>Events</h3>
    <ul class="timeline">${t.events.map((e) => `<li class="${e.type === 'transfer.declined' ? 'bad' : ''}"><b class="mono">${esc(e.type)}</b><br><span>Event #${e.id} at ${clock(e.created_at)}</span></li>`).join('')}</ul>
    ${t.status === 'posted' && !t.reverses_id && !t.reversed_by_id ? `<h3>Refund</h3><p class="muted small" style="margin:0 0 12px">Moves the money back from ${esc(toA?.name)} to ${esc(fromA?.name)}, once. If ${esc(toA?.name)} has already spent it, the refund is declined.</p><button class="btn danger" id="refund" type="button">${icon('undo-2', 'sm')}Refund ${fmt(t.amount, t.currency)}</button>` : ''}
    <div id="refund-result" aria-live="polite"></div>`);
  $('drawer-body').querySelectorAll('[data-open]').forEach((a) => { a.onclick = (e) => { e.preventDefault(); openTransfer(Number(a.dataset.open)); }; });
  const btn = $('refund');
  if (btn) btn.onclick = async () => {
    btn.disabled = true;
    const r = await call(`/transfers/${t.id}/reverse`, { method: 'POST', key: `refund_${t.id}` });
    if (r.status === 201) { toast(`Refunded as transfer #${r.data.id}`); await refreshAccounts(); openTransfer(t.id); render(); }
    else { $('refund-result').innerHTML = `<div class="result bad">${icon('circle-x')}<div>${esc(r.data.error)}<small>HTTP ${r.status}</small></div></div>`; btn.disabled = false; }
  };
}

async function newTransferModal(preset = {}) {
  const opts = S.accounts.map((a) => `<option value="${a.id}">${esc(a.name)} · ${fmt(a.balance, a.currency)}</option>`).join('');
  let last = null;
  modal('New transfer', `<div class="form-grid">
    <label class="lbl">From <select name="from">${opts}</select></label>
    <label class="lbl">To <select name="to">${opts}</select></label>
    <label class="lbl">Amount <input name="amount" type="number" min="0.01" step="0.01" required inputmode="decimal" value="${preset.amount ?? '12.50'}"></label>
    <label class="lbl">Description <input name="description" maxlength="200" value="${esc(preset.description ?? 'Card payment')}"></label>
    <label class="lbl span2">Idempotency-Key <input name="key" class="mono" required value="${newKey()}"></label></div>
    <p class="hint">Sending the same key again returns the first result instead of moving money twice. Try it: send, then press the button again.</p>`,
  async (fd) => {
    const from = acc(Number(fd.get('from')));
    const key = fd.get('key');
    const body = { from_account_id: from.id, to_account_id: Number(fd.get('to')), amount: Math.round(Number(fd.get('amount')) * 100), currency: from.currency, description: fd.get('description') };
    const same = last && last.key === key;
    const r = await call('/transfers', { method: 'POST', body, key });
    last = { key };
    const box = $('modal-result');
    if (r.status === 201) box.innerHTML = `<div class="result ok">${icon('circle-check')}<div>Posted as transfer #${r.data.id}.<small>HTTP 201 Created</small></div></div>`;
    else if (r.replayed && r.status === 200) box.innerHTML = `<div class="result ok">${icon('shield-check')}<div>Same key, so nothing moved twice: the server returned transfer #${r.data.id} again.<small>HTTP 200 · Idempotent-Replayed: true</small></div></div>`;
    else if (r.status === 402) box.innerHTML = `<div class="result bad">${icon('circle-x')}<div>Declined: ${esc(reasons[r.data.decline_reason] || r.data.error)}. Stored as transfer #${r.data.transfer.id}${r.replayed ? ' (replayed)' : ''}.<small>HTTP 402</small></div></div>`;
    else box.innerHTML = `<div class="result bad">${icon('triangle-alert')}<div>Refused: ${esc(r.data.error)}<small>HTTP ${r.status}</small></div></div>`;
    $('modal-ok').textContent = same || r.status !== 201 ? 'Send' : 'Send again with the same key';
    await refreshAccounts();
    return false;
  }, 'Send');
  const form = $('modal-form');
  form.from.value = preset.from ?? S.accounts.find((a) => a.customer_name === 'Ana Weber')?.id ?? S.accounts[0]?.id;
  form.to.value = preset.to ?? S.accounts.find((a) => a.customer_name === 'Café Lumen')?.id ?? S.accounts[1]?.id;
  form.addEventListener('input', (e) => { if (e.target.name !== 'key' && last) { form.key.value = newKey(); last = null; $('modal-ok').textContent = 'Send'; } });
}

// ---------- views ----------
const views = {};
const titles = { home: 'Overview', transfers: 'Transfers', customers: 'Customers', accounts: 'Accounts', webhooks: 'Webhooks', reconcile: 'Reconciliation', events: 'Events', developers: 'Developers' };
const subs = {
  home: 'Money moved, what was declined, and whether the books and the webhooks are healthy.',
  transfers: 'Every movement of money, newest first. Open one to see its double entry and events.',
  customers: 'People and businesses with wallets on the platform.',
  accounts: 'Every account and its balance. Across a currency they always sum to zero.',
  webhooks: 'Endpoints that hear about transfers, and every delivery attempt with its retries.',
  reconcile: 'Compare a bank statement with the ledger, line by line.',
  events: 'The outbox: one event per change, written in the same transaction as the change.',
  developers: 'Try the guarantees yourself: concurrency, idempotency and the books check.',
};
let timer = null, cleanup = null;
function every(ms, f) { clearInterval(timer); timer = setInterval(() => { if (!document.hidden && $('drawer').hidden && !$('modal').open) f(); }, ms); }
function setHead(title, sub = '', crumb = '') { $('view-title').textContent = title; $('view-sub').textContent = sub; $('view-crumb').innerHTML = crumb; }

views.home = async (el, actions) => {
  actions.innerHTML = `<button class="btn primary" id="nt" type="button">${icon('plus', 'sm')}New transfer</button>`;
  $('nt').onclick = () => newTransferModal();
  const seen = new Set();
  let first = true;
  const draw = async () => {
    const [{ ledger: s, runtime: rt }, recent, { endpoints }] = await Promise.all([get('/stats'), get('/transfers?limit=8&tests=hide'), get('/webhooks/endpoints')]);
    const tried = s.posted_24h + s.declined_24h;
    const rate = tried ? (s.posted_24h / tried) * 100 : 100;
    const wh = s.webhooks;
    const eurDays = s.days.filter((d) => d.currency === 'EUR');
    const vol14 = eurDays.reduce((a, d) => a + d.volume, 0);
    const declines = Object.entries(s.declines_7d).map(([k, v]) => `${v} ${(reasons[k] || k).toLowerCase()}`).join(', ') || 'none';
    const okChecks = [['Every transfer\'s entries sum to zero', s.books_balance], ['Every cached balance equals its entries', s.books_balance], ['Declined transfers moved no money', s.books_balance]];
    const latencyPct = Math.min(100, (rt.p95_ms / 250) * 100);
    const feed = recent.transfers.map((t) => `<li data-transfer="${t.id}" class="${!first && !seen.has(t.id) ? 'fresh' : ''}" aria-label="Transfer ${t.id}: ${esc(t.from_name)} to ${esc(t.to_name)}, ${fmt(t.amount, t.currency)}, ${t.status}">
        ${avatar(t.from_name)}<div class="what"><b>${esc(partyName(t.from_name))} → ${esc(partyName(t.to_name))}</b><span>${esc(t.description)}</span></div>
        <span class="st">${statusBadge(t)}</span><div style="text-align:right">${amount(t)}<div class="when">${ago(t.created_at)}</div></div></li>`).join('');
    recent.transfers.forEach((t) => seen.add(t.id));
    first = false;
    if (!el.querySelector('#hero')) {
      el.innerHTML = `<section class="panel hero" id="hero" aria-labelledby="vol-h">
          <div class="hero-chart"><div class="hero-top"><div><div class="eyebrow" id="vol-h">Posted volume, last 24 hours</div><div class="figure big" id="h-vol"></div><div class="big-sub" id="h-vol-sub"></div></div>
            <div class="legend" aria-hidden="true"><span><i style="background:var(--green-3)"></i>Posted per day (EUR)</span><span><i style="background:#e8a39c"></i>Declines per day</span></div></div>
            <div class="chart-wrap" tabindex="0" role="group" aria-label="Posted volume per day for the last 14 days. Use the left and right arrow keys to read each day."><svg class="chart" aria-hidden="true"></svg><div class="tip" hidden></div><div class="vh chart-live" aria-live="polite"></div></div></div>
          <div class="metrics">
            <div class="metric"><div class="eyebrow">Approval rate, 24 h</div><span class="figure" id="m-rate"></span><div class="meter" aria-hidden="true"><i id="m-rate-bar"></i><i class="bad" id="m-rate-bad"></i></div><p id="m-rate-sub"></p></div>
            <div class="metric"><div class="eyebrow">Webhooks delivered, 24 h</div><span class="figure" id="m-wh"></span><p id="m-wh-sub"></p></div>
            <div class="metric"><div class="eyebrow">API latency, p95</div><span class="figure" id="m-lat"></span><div class="meter" aria-hidden="true" title="Out of 250 ms"><i id="m-lat-bar"></i></div><p id="m-lat-sub"></p></div>
          </div></section>
        <div class="grid cols-main mt">
          <section class="panel" aria-labelledby="feed-h"><div class="panel-head"><h2 id="feed-h">${RECORDED ? 'Latest transfers' : '<span class="status ok" style="border:0;padding:0;color:var(--ink)"><span class="dot"></span></span>Live transfers'}</h2><a href="#/transfers" class="small">See all transfers</a></div>
            <ul class="feed" id="feed" style="margin-top:14px"></ul></section>
          <div class="stack">
            <section class="panel" aria-labelledby="books-h"><div class="panel-head"><h2 id="books-h">${icon('shield-check')}Books</h2><span class="note">checked on every refresh</span></div><div class="panel-body"><ul class="checks" id="checks"></ul><dl class="kvs" style="margin-top:16px"><dt>Refunds, last 7 days</dt><dd id="k-ref"></dd></dl><p class="muted small" id="k-dec" style="margin:8px 0 0"></p></div></section>
            <section class="panel" aria-labelledby="hooks-h"><div class="panel-head"><h2 id="hooks-h">${icon('webhook')}Webhook endpoints</h2><a href="#/webhooks" class="small">Open</a></div><div class="panel-body" id="hooks"></div></section>
            <section class="panel" aria-labelledby="svc-h"><div class="panel-head"><h2 id="svc-h">${icon('activity')}Service</h2><span class="note">this process's own metrics</span></div><div class="panel-body"><dl class="kvs" id="svc"></dl></div></section>
          </div></div>`;
      cleanup = volumeChart(el.querySelector('.chart-wrap'), eurDays);
    }
    $('h-vol').innerHTML = money(s.volume_24h.EUR ?? 0);
    $('h-vol-sub').innerHTML = `${s.posted_24h} transfers posted${s.volume_24h.USD ? `, plus ${fmt(s.volume_24h.USD, 'USD')}` : ''} · ${fmt(vol14)} over 14 days${s.tests_24h ? ` · <a href="#/transfers" id="show-tests">${s.tests_24h} stress-test transfers</a> left out` : ''}`;
    const st = $('show-tests'); if (st) st.onclick = () => { tx.tests = true; };
    $('m-rate').textContent = `${rate.toFixed(1)}%`;
    $('m-rate-bar').style.width = `${rate}%`; $('m-rate-bad').style.width = `${100 - rate}%`;
    $('m-rate-sub').textContent = `${s.posted_24h} posted, ${s.declined_24h} declined`;
    $('m-wh').textContent = String(wh.succeeded_24h);
    $('m-wh-sub').textContent = `${wh.retried_24h} retried, ${wh.pending} waiting${S.demo ? ' (one demo endpoint is down on purpose)' : ''}`;
    $('m-lat').textContent = `${rt.p95_ms} ms`;
    $('m-lat-bar').style.width = `${latencyPct}%`;
    $('m-lat-sub').textContent = `p50 ${rt.p50_ms} ms over ${rt.requests} requests`;
    $('feed').innerHTML = feed || `<li style="cursor:default">${empty('No transfers yet', 'New transfers appear here as they post.')}</li>`;
    $('checks').innerHTML = okChecks.map(([t, ok]) => `<li>${icon(ok ? 'circle-check' : 'circle-x', ok ? 'ok' : 'bad')}<span>${t}</span></li>`).join('');
    $('k-ref').textContent = s.reversed_7d;
    $('k-dec').textContent = `Declines in the last 7 days: ${declines}.`;
    $('hooks').innerHTML = endpoints.map((e) => { const tot = e.succeeded_24h + e.failed_24h + e.pending || 1; return `<div class="hook-row"><div class="line"><b style="font-weight:500">${esc(e.description || 'Endpoint')}</b><span class="small ${e.failed_24h > e.succeeded_24h ? 'neg' : 'muted'}">${e.succeeded_24h} ok · ${e.failed_24h} failed</span></div><div class="split" style="margin-top:8px" aria-hidden="true"><i style="width:${(e.succeeded_24h / tot) * 100}%;background:var(--green)"></i><i style="width:${(e.failed_24h / tot) * 100}%;background:var(--red)"></i><i style="width:${(e.pending / tot) * 100}%;background:#d08a19"></i></div></div>`; }).join('') || '<p class="muted small" style="margin:0">No endpoints yet.</p>';
    $('svc').innerHTML = RECORDED ? `<dt>Latency p50 / p95 / p99</dt><dd>${rt.p50_ms} / ${rt.p95_ms} / ${rt.p99_ms} ms</dd><dt>Server errors (5xx)</dt><dd>${rt.errors_5xx}</dd><dt>Measured</dt><dd>on the live server while this copy was recorded</dd>` : `<dt>Uptime</dt><dd>${uptime(rt.uptime_seconds)}</dd><dt>Latency p50 / p95 / p99</dt><dd>${rt.p50_ms} / ${rt.p95_ms} / ${rt.p99_ms} ms</dd><dt>Server errors (5xx)</dt><dd>${rt.errors_5xx}</dd><dt>Webhook attempts</dt><dd>${rt.webhooks.succeeded ?? 0} ok · ${rt.webhooks.failed_attempt ?? 0} failed</dd>`;
    bindTransfers($('feed'));
    setBooks(s.books_balance);
  };
  await draw();
  every(5000, draw);
};

const tx = { status: '', q: '', account_id: '', tests: false, before: 0, stack: [] };
views.transfers = async (el, actions) => {
  actions.innerHTML = `<button class="btn primary" id="nt" type="button">${icon('plus', 'sm')}New transfer</button>`;
  $('nt').onclick = () => newTransferModal();
  const seg = [['', 'All'], ['posted', 'Posted'], ['declined', 'Declined']];
  el.innerHTML = `<section class="panel"><form class="toolbar" id="f" role="search">
    <div class="seg" role="group" aria-label="Status">${seg.map(([v, l]) => `<button type="button" data-st="${v}" aria-pressed="${tx.status === v}">${l}</button>`).join('')}</div>
    <div class="field" style="flex:1 1 240px"><svg class="icon sm" aria-hidden="true"><use href="#i-search"/></svg><input type="search" name="q" aria-label="Search by description or idempotency key" placeholder="Search description or key" value="${esc(tx.q)}"></div>
    <select name="account_id" aria-label="Account" style="flex:0 1 260px"><option value="">All accounts</option>${S.accounts.map((a) => `<option value="${a.id}" ${String(a.id) === String(tx.account_id) ? 'selected' : ''}>${esc(a.name)}</option>`).join('')}</select>
    <label class="check"><input type="checkbox" name="tests" ${tx.tests ? 'checked' : ''}> Show stress tests</label></form>
    <div id="list">${skeletonRows(8)}</div></section>`;
  let t;
  const reload = () => { tx.before = 0; tx.stack = []; load(); };
  $('f').oninput = () => { clearTimeout(t); t = setTimeout(() => { tx.q = $('f').q.value; tx.account_id = $('f').account_id.value; tx.tests = $('f').tests.checked; reload(); }, 250); };
  $('f').onsubmit = (e) => e.preventDefault();
  $('f').querySelectorAll('[data-st]').forEach((b) => { b.onclick = () => { tx.status = b.dataset.st; $('f').querySelectorAll('[data-st]').forEach((x) => x.setAttribute('aria-pressed', x === b)); reload(); }; });
  const load = async () => {
    const p = new URLSearchParams({ limit: 25 });
    for (const k of ['q', 'status', 'account_id']) if (tx[k]) p.set(k, tx[k]);
    if (tx.before) p.set('before', tx.before);
    if (!tx.tests) p.set('tests', 'hide');
    const box = $('list');
    let data;
    try { data = await get(`/transfers?${p}`); } catch (err) { if (box) failed(box, err, load); return; }
    if (!$('list')) return;
    box.innerHTML = `${transferTable(data.transfers)}
      <div class="pager"><span>Page ${tx.stack.length + 1}. Keyset pagination: each page asks for ids below the last one shown.${tx.tests ? '' : ' Stress-test transfers are hidden.'}</span><span class="actions"><button class="btn sm" id="newer" type="button" ${tx.stack.length ? '' : 'disabled'}>${icon('chevron-left', 'sm')}Newer</button><button class="btn sm" id="older" type="button" ${data.transfers.length === 25 ? '' : 'disabled'}>Older${icon('chevron-right', 'sm')}</button></span></div>`;
    bindTransfers(box);
    $('older').onclick = () => { tx.stack.push(tx.before); tx.before = data.next_before; load(); };
    $('newer').onclick = () => { tx.before = tx.stack.pop() || 0; load(); };
  };
  await load();
};

views.customers = async (el, actions, arg) => {
  if (arg) return customerDetail(el, actions, Number(arg));
  actions.innerHTML = `<button class="btn primary" id="nc" type="button">${icon('plus', 'sm')}Add customer</button>`;
  $('nc').onclick = () => modal('Add a customer', `<div class="form-grid"><label class="lbl span2">Name <input name="name" required maxlength="100" autocomplete="off"></label>
    <label class="lbl">Kind <select name="kind"><option value="business">Business</option><option value="person">Person</option></select></label>
    <label class="lbl">Country code <input name="country" maxlength="2" value="DE" pattern="[A-Z]{2}" title="Two capital letters, like DE"></label>
    <label class="lbl">Email <input name="email" type="email" autocomplete="off"></label><label class="lbl">Wallet currency <select name="currency"><option>EUR</option><option>USD</option></select></label></div>`,
  async (fd) => {
    const r = await call('/customers', { method: 'POST', body: { name: fd.get('name'), kind: fd.get('kind'), country: fd.get('country'), email: fd.get('email') } });
    if (!r.ok) throw new Error(r.data.error);
    const a = await call('/accounts', { method: 'POST', body: { name: `${r.data.name} · main`, currency: fd.get('currency'), customer_id: r.data.id } });
    if (!a.ok) throw new Error(a.data.error);
    await refreshAccounts();
    location.hash = `#/customers/${r.data.id}`;
  }, 'Add customer');
  const data = await get('/customers');
  const top = Math.max(1, ...data.customers.flatMap((c) => Object.values(c.balances)));
  el.innerHTML = `<section class="panel">${data.customers.length ? `<table class="stack-sm"><thead><tr><th>Customer</th><th>Kind</th><th>Country</th><th>Accounts</th><th class="num">Balance</th></tr></thead><tbody>
    ${data.customers.map((c) => `<tr class="row" data-c="${c.id}" aria-label="${esc(c.name)}"><td class="c-main"><div class="party">${avatar(c.name, { square: c.kind === 'business' })}<div class="who"><b>${esc(c.name)} ${c.frozen ? `<span class="badge frozen">${icon('snowflake')}Frozen</span>` : ''}</b><span>${esc(c.email)}</span></div></div></td>
      <td class="c-meta">${c.kind === 'business' ? 'Business' : 'Person'}</td><td class="c-hide">${c.country}</td><td class="c-hide">${c.accounts}</td>
      <td class="c-amt num">${Object.entries(c.balances).map(([cur, v]) => `<span class="amount">${fmt(v, cur)}</span><span class="bal-bar" aria-hidden="true"><i style="width:${Math.max(2, (v / top) * 100)}%"></i></span>`).join('') || '–'}</td></tr>`).join('')}</tbody></table>` : empty('No customers yet', 'Add one to give them a wallet.')}</section>`;
  activate(el, '[data-c]', (r) => { location.hash = `#/customers/${r.dataset.c}`; });
};

async function customerDetail(el, actions, id) {
  const d = await get(`/customers/${id}`);
  setHead(d.customer.name, `${d.customer.kind === 'business' ? 'Business' : 'Person'} in ${d.customer.country} · customer since ${day(d.customer.created_at)}`, `<a class="crumb" href="#/customers">${icon('chevron-left', 'sm')}Customers</a>`);
  el.innerHTML = `<div class="grid cols-main"><section class="panel"><div class="panel-head"><h2>${icon('wallet')}Accounts</h2></div>
      ${d.accounts.length ? `<table class="flush"><tbody>${d.accounts.map((a) => `<tr><td><b>${esc(a.name)}</b><div class="muted small">${a.currency} · opened ${day(a.created_at)}</div></td><td class="num"><span class="figure" style="font-size:20px">${fmt(a.balance, a.currency)}</span></td>
        <td class="num">${a.frozen ? `<span class="badge frozen">${icon('snowflake')}Frozen</span> ` : ''}<button class="btn sm" data-freeze="${a.id}" data-to="${!a.frozen}" type="button">${icon(a.frozen ? 'play' : 'snowflake', 'sm')}${a.frozen ? 'Unfreeze' : 'Freeze'}</button></td></tr>`).join('')}</tbody></table>` : empty('No accounts', 'This customer has no wallet yet.')}</section>
    <section class="panel"><div class="panel-head"><h2>Profile</h2></div><div class="panel-body"><dl class="kvs left"><dt>Kind</dt><dd>${d.customer.kind === 'business' ? 'Business' : 'Person'}</dd><dt>Country</dt><dd>${d.customer.country}</dd><dt>Email</dt><dd>${esc(d.customer.email) || '–'}</dd><dt>Since</dt><dd>${when(d.customer.created_at)}</dd><dt>Customer id</dt><dd class="mono">${d.customer.id}</dd></dl>
      <p class="hint">Freezing an account declines every transfer in or out of it, and the decline is kept on record.</p></div></section></div>
    <section class="panel mt"><div class="panel-head"><h2>Recent transfers</h2></div><div style="margin-top:12px">${transferTable(d.transfers)}</div></section>`;
  bindTransfers(el);
  el.querySelectorAll('[data-freeze]').forEach((b) => {
    b.onclick = async () => {
      b.disabled = true;
      const r = await call(`/accounts/${b.dataset.freeze}`, { method: 'PATCH', body: { frozen: b.dataset.to === 'true' } });
      toast(r.data.frozen ? 'Frozen: transfers in and out are now declined' : 'Unfrozen');
      await refreshAccounts(); render();
    };
  });
}

views.accounts = async (el, actions, arg) => {
  await refreshAccounts();
  if (arg) return accountDetail(el, actions, Number(arg));
  const total = (cur) => S.accounts.filter((a) => a.currency === cur).reduce((s, a) => s + a.balance, 0);
  el.innerHTML = `<section class="panel"><table class="stack-sm"><thead><tr><th>Account</th><th>Owner</th><th>Rules</th><th class="num">Balance</th></tr></thead><tbody>
    ${S.accounts.map((a) => `<tr class="row" data-a="${a.id}" aria-label="${esc(a.name)}"><td class="c-main"><div class="party">${avatar(a.customer_name || a.name, { square: !a.customer_name })}<div class="who"><b>${esc(a.name)}</b><span class="mono">#${a.id} · ${a.currency}</span></div></div></td>
      <td class="c-hide">${esc(a.customer_name) || '<span class="muted">Platform</span>'}</td>
      <td class="c-side">${a.allow_overdraft ? '<span class="badge">May go negative</span>' : ''} ${a.frozen ? `<span class="badge frozen">${icon('snowflake')}Frozen</span>` : ''}</td><td class="c-amt num"><span class="amount ${a.balance < 0 ? 'neg' : ''}">${fmt(a.balance, a.currency)}</span></td></tr>`).join('')}
    <tr class="sum-row"><td class="c-main" colspan="3"><b>Sum per currency</b><div class="muted small">Always zero: money only moves between accounts, it is never made.</div></td><td class="c-amt num"><b class="amount">${fmt(total('EUR'))}</b><br><b class="amount">${fmt(total('USD'), 'USD')}</b></td></tr></tbody></table></section>`;
  activate(el, '[data-a]', (r) => { location.hash = `#/accounts/${r.dataset.a}`; });
};

async function accountDetail(el, actions, id) {
  const a = acc(id);
  if (!a) throw new Error(`There is no account #${id}.`);
  setHead(a.name, `${esc(a.customer_name) || 'Platform account'} · ${a.currency} · ${a.allow_overdraft ? 'may go negative' : 'never below zero'}${a.frozen ? ' · frozen' : ''}`, `<a class="crumb" href="#/accounts">${icon('chevron-left', 'sm')}Accounts</a>`);
  const data = await get(`/accounts/${id}/entries?limit=40`);
  let running = a.balance;
  const rows = data.entries.map((e) => { const r = `<tr class="row" data-transfer="${e.transfer_id}" aria-label="Transfer ${e.transfer_id}"><td class="c-meta nowrap">${when(e.created_at)}</td><td class="c-main mono">Transfer #${e.transfer_id}</td><td class="c-amt num"><span class="amount ${e.amount < 0 ? 'neg' : 'pos'}">${e.amount < 0 ? '−' : '+'}${fmt(Math.abs(e.amount), a.currency)}</span></td><td class="c-side num muted">${fmt(running, a.currency)}</td></tr>`; running -= e.amount; return r; }).join('');
  el.innerHTML = `<div class="grid cols-4"><section class="panel"><div class="panel-body"><div class="eyebrow">Balance</div><div class="figure big">${fmt(a.balance, a.currency)}</div></div></section></div>
    <section class="panel mt"><div class="panel-head"><h2>Entries</h2><span class="note">newest first, with the balance after each</span></div><div style="margin-top:12px">${rows ? `<table class="stack-sm"><thead><tr><th>When</th><th>Transfer</th><th class="num">Amount</th><th class="num">Balance after</th></tr></thead><tbody>${rows}</tbody></table>` : empty('No entries yet', 'Entries appear when money moves in or out.')}</div></section>`;
  bindTransfers(el);
}

views.webhooks = async (el, actions) => {
  actions.innerHTML = `<button class="btn primary" id="ne" type="button">${icon('plus', 'sm')}Add endpoint</button>`;
  $('ne').onclick = () => {
    const checks = S.eventTypes.map((t) => `<label style="display:flex;gap:8px;align-items:center;font-size:14px"><input type="checkbox" name="ev" value="${t}" ${t.startsWith('transfer') ? 'checked' : ''} style="width:auto;min-height:0"> <code>${t}</code></label>`).join('');
    const urlField = S.demo
      ? `<label class="lbl span2">Endpoint <select name="url"><option value="${S.sandbox}ok">Sandbox receiver: always answers 200</option><option value="${S.sandbox}flaky">Sandbox receiver: fails the first try of every other event</option><option value="${S.sandbox}down">Sandbox receiver: always answers 503</option></select></label><p class="hint span2" style="margin:0">The public demo only calls its own sandbox receiver, so nobody can point it at another server.</p>`
      : '<label class="lbl span2">URL <input name="url" type="url" required placeholder="https://example.com/webhooks/ledger"></label>';
    modal('Add a webhook endpoint', `<div class="form-grid">${urlField}<label class="lbl span2">Description <input name="description" maxlength="100" placeholder="For example, Fulfilment service"></label><fieldset class="span2" style="border:0;padding:0;margin:0;display:grid;gap:6px"><legend class="lbl" style="margin-bottom:6px">Events</legend>${checks}</fieldset></div>`,
      async (fd) => {
        const r = await call('/webhooks/endpoints', { method: 'POST', body: { url: fd.get('url'), description: fd.get('description'), events: fd.getAll('ev') } });
        if (!r.ok) throw new Error(r.data.error);
        toast('Endpoint added'); render();
      }, 'Add endpoint');
  };
  const draw = async () => {
    const [{ endpoints }, { deliveries }, { received }] = await Promise.all([get('/webhooks/endpoints'), get('/webhooks/deliveries?limit=25'), get('/sandbox/receiver/log')]);
    el.innerHTML = `<div class="grid" style="grid-template-columns:repeat(auto-fit,minmax(300px,1fr))">${endpoints.map((e) => {
      const tot = e.succeeded_24h + e.failed_24h + e.pending || 1;
      return `<section class="panel endpoint" aria-label="${esc(e.description || 'Endpoint')}">
        <div style="display:flex;justify-content:space-between;gap:8px;align-items:center"><b>${esc(e.description || 'Endpoint')}</b><span class="badge ${e.active ? 'active' : ''}">${icon(e.active ? 'zap' : 'pause')}${e.active ? 'Active' : 'Paused'}</span></div>
        <span class="url">${esc(e.url)}</span>
        <div class="events">${e.events.map((x) => `<span>${x === '*' ? 'all events' : esc(x)}</span>`).join('')}</div>
        <div class="split" role="img" aria-label="${e.succeeded_24h} delivered, ${e.failed_24h} failed, ${e.pending} pending"><i style="width:${(e.succeeded_24h / tot) * 100}%;background:var(--green)"></i><i style="width:${(e.failed_24h / tot) * 100}%;background:var(--red)"></i><i style="width:${(e.pending / tot) * 100}%;background:#d08a19"></i></div>
        <div class="endpoint-stats"><span class="pos">${e.succeeded_24h} delivered</span><span class="neg">${e.failed_24h} failed</span><span style="color:var(--amber)">${e.pending} pending</span></div>
        <details><summary>Signing secret</summary><code>${esc(e.secret)}</code></details>
        <div class="actions"><button class="btn sm" data-toggle="${e.id}" data-to="${!e.active}" type="button">${icon(e.active ? 'pause' : 'play', 'sm')}${e.active ? 'Pause' : 'Resume'}</button><button class="btn sm ghost danger" data-del="${e.id}" type="button">${icon('trash-2', 'sm')}Delete</button></div></section>`;
    }).join('') || `<section class="panel">${empty('No endpoints', 'Add one to start receiving events.', 'webhook')}</section>`}</div>
      <div class="grid cols-main mt"><section class="panel"><div class="panel-head"><h2>Deliveries</h2><span class="note">retries after 10 s, 30 s, 2, 10 and 30 min, then gives up</span></div>
        <div style="margin-top:12px">${deliveries.length ? `<table class="stack-sm"><thead><tr><th>Event</th><th>Endpoint</th><th>Status</th><th>Tries</th><th>Last answer</th></tr></thead><tbody>
        ${deliveries.map((d) => `<tr class="row" data-d="${d.id}" aria-label="Delivery ${d.id}, ${esc(d.event_type)}, ${d.status}"><td class="c-main"><b class="mono small">${esc(d.event_type)}</b><div class="muted small">Event #${d.event_id} · ${ago(d.created_at)}</div></td><td class="c-meta small">${esc(endpoints.find((e) => e.id === d.endpoint_id)?.description || d.endpoint_url)}</td>
          <td class="c-amt"><span class="badge ${d.status}">${icon(d.status === 'succeeded' ? 'check' : d.status === 'pending' ? 'clock' : 'circle-x')}${d.status[0].toUpperCase() + d.status.slice(1)}</span>${d.status === 'pending' && d.next_attempt_at ? `<div class="muted small">next ${inSecs(d.next_attempt_at)}</div>` : ''}</td><td class="c-hide">${d.attempts}</td>
          <td class="c-side small mono">${d.last_status_code ? `HTTP ${d.last_status_code}` : esc(d.last_error) || '–'}</td></tr>`).join('')}</tbody></table>` : empty('No deliveries yet', 'They appear as soon as money moves.')}</div></section>
      <section class="panel"><div class="panel-head"><h2>Sandbox receiver</h2><span class="note">what arrived</span></div><div class="panel-body">
        ${received.slice(0, 12).map((r) => `<div class="hook-row"><div class="line"><b class="mono small">${esc(r.event_type || '?')}</b><span class="badge ${r.status < 300 ? 'ok' : 'bad'}">${r.status}</span></div><div class="muted small">#${r.event_id} to /${esc(r.mode)} at ${clock(r.at)} · signature ${r.signature_valid ? 'valid' : 'invalid'}</div></div>`).join('') || empty('Nothing yet', 'Deliveries to the sandbox show up here.')}</div></section></div>`;
    el.querySelectorAll('[data-toggle]').forEach((b) => { b.onclick = async () => { b.disabled = true; const r = await call(`/webhooks/endpoints/${b.dataset.toggle}`, { method: 'PATCH', body: { active: b.dataset.to === 'true' } }); if (r.ok) draw(); else b.disabled = false; }; });
    el.querySelectorAll('[data-del]').forEach((b) => { b.onclick = async () => { b.disabled = true; const r = await call(`/webhooks/endpoints/${b.dataset.del}`, { method: 'DELETE' }); if (r.ok) { toast('Endpoint deleted'); draw(); } else b.disabled = false; }; });
    activate(el, '[data-d]', (r) => openDelivery(Number(r.dataset.d)));
  };
  await draw();
  every(3000, draw);
};

async function openDelivery(id) {
  const d = await get(`/webhooks/deliveries/${id}`);
  drawer(`Delivery #${d.id}`, `<span class="badge ${d.status}">${d.status[0].toUpperCase() + d.status.slice(1)}</span>
    <h2 class="mono" style="font-size:20px;margin:10px 0 4px">${esc(d.event_type)}</h2><p class="muted small" style="margin:0">Event #${d.event_id} to <code>${esc(d.endpoint_url)}</code></p>
    <h3>Attempts</h3>
    <ul class="timeline">${(d.history || []).map((a) => `<li class="${a.status_code >= 200 && a.status_code < 300 ? '' : 'bad'}"><b class="mono">${a.status_code ? `HTTP ${a.status_code}` : esc(a.error)}</b><br><span>${clock(a.at)} · took ${a.duration_ms} ms</span></li>`).join('') || '<li>Not tried yet.</li>'}</ul>
    <dl class="kvs left" style="margin-top:6px"><dt>Tries</dt><dd>${d.attempts}</dd>${d.next_attempt_at ? `<dt>Next try</dt><dd>${inSecs(d.next_attempt_at)}</dd>` : ''}${d.delivered_at ? `<dt>Delivered</dt><dd>${new Date(d.delivered_at).toLocaleString('en-GB')}</dd>` : ''}</dl>
    <h3>Payload</h3><p class="muted small" style="margin:-4px 0 10px">Signed with HMAC-SHA256 in the Ledger-Signature header.</p>
    <pre tabindex="0" aria-label="Payload">${esc(JSON.stringify(d.payload, null, 2))}</pre>
    <p style="margin-top:18px"><button class="btn" id="retry" type="button">${icon('send', 'sm')}Send again now</button></p>`);
  $('retry').onclick = async () => { $('retry').disabled = true; await call(`/webhooks/deliveries/${id}/retry`, { method: 'POST' }); toast('Queued: the worker sends it within a second'); setTimeout(() => openDelivery(id), 1500); };
}

views.reconcile = async (el) => {
  const bankId = S.accounts.find((a) => a.name.startsWith('Settlement'))?.id ?? S.accounts[0]?.id;
  el.innerHTML = `<div class="grid cols-main"><section class="panel"><div class="panel-head"><h2>${icon('file-up')}Bank statement</h2><span class="note">CSV: date, reference, amount</span></div><div class="panel-body">
      <div class="form-grid"><label class="lbl">Ledger account <select id="r-acc">${S.accounts.map((a) => `<option value="${a.id}" ${a.id === bankId ? 'selected' : ''}>${esc(a.name)}</option>`).join('')}</select></label>
      <div style="display:flex;gap:8px;align-items:flex-end"><button class="btn" id="r-sample" type="button">Load a sample statement</button></div></div>
      <label class="lbl" style="margin-top:14px">Statement lines <textarea id="r-csv" rows="9" placeholder="date,reference,amount&#10;2026-12-01,pay_k2m9x3,-12.50"></textarea></label>
      <div style="margin-top:14px"><button class="btn primary" id="r-go" type="button">${icon('scale', 'sm')}Reconcile</button></div></div></section>
    <section class="panel"><div class="panel-head"><h2>How matching works</h2></div><div class="panel-body"><ul class="checks">
      <li>${icon('check', 'ok')}<span>Each statement line is matched to a posted transfer by its reference, which is the transfer's idempotency key.</span></li>
      <li>${icon('check', 'ok')}<span>Amounts are compared from the account's side: money in is positive.</span></li>
      <li>${icon('check', 'ok')}<span>The sample comes from the bank account's last week, with a bank fee, a payout still in transit and one amount off by a euro.</span></li></ul></div></section></div>
    <div id="r-out" class="mt" aria-live="polite"></div>`;
  $('r-sample').onclick = async () => { const r = await call(`/sandbox/statement.csv?account_id=${$('r-acc').value}`); if (!r.ok) return; $('r-csv').value = r.data.text; $('r-csv').focus(); };
  $('r-go').onclick = async () => {
    const r = await call(`/reconciliations?account_id=${$('r-acc').value}`, { method: 'POST', raw: $('r-csv').value });
    if (!r.ok) { $('r-out').innerHTML = `<div class="result bad">${icon('triangle-alert')}<div>${esc(r.data.error)}</div></div>`; return; }
    const rep = r.data, c = rep.counts, cur = rep.currency;
    const kpi = (label, v, cls = '') => `<section class="panel"><div class="panel-body"><div class="eyebrow">${label}</div><div class="figure ${cls}" style="font-size:26px;margin-top:4px">${v}</div></div></section>`;
    $('r-out').innerHTML = `<div class="grid cols-5">${kpi('Matched', c.matched ?? 0, 'pos')}${kpi('Amount differs', c.amount_mismatch ?? 0, c.amount_mismatch ? 'neg' : '')}${kpi('Only on the statement', c.missing_in_ledger ?? 0)}${kpi('Only in the ledger', c.missing_in_statement ?? 0)}${kpi('Difference', fmt(rep.difference, cur), rep.difference ? 'neg' : 'pos')}</div>
      <p class="muted small">Statement total ${fmt(rep.statement_total, cur)}, ledger total ${fmt(rep.ledger_total, cur)}.</p>
      <section class="panel mt"><table class="stack-sm"><thead><tr><th>Date</th><th>Reference</th><th>Result</th><th class="num">Statement</th><th class="num">Ledger</th><th></th></tr></thead><tbody>
      ${rep.rows.map((x) => `<tr><td class="c-meta nowrap">${x.date ? x.date.slice(0, 10) : ''}</td><td class="c-main"><code>${esc(x.reference)}</code><div class="muted small">${esc(x.description)}</div></td><td class="c-side"><span class="badge ${x.status}">${x.status === 'matched' ? 'Matched' : x.status === 'amount_mismatch' ? 'Amount differs' : x.status === 'missing_in_ledger' ? 'Only on statement' : 'Only in ledger'}</span></td>
        <td class="c-amt num">${x.statement_amount == null ? '–' : fmt(x.statement_amount, cur)}</td><td class="c-hide num">${x.ledger_amount == null ? '–' : fmt(x.ledger_amount, cur)}</td><td class="c-hide">${x.transfer_id ? `<button class="btn sm" data-open="${x.transfer_id}" type="button">Open #${x.transfer_id}</button>` : ''}</td></tr>`).join('')}</tbody></table></section>`;
    $('r-out').querySelectorAll('[data-open]').forEach((b) => { b.onclick = () => openTransfer(Number(b.dataset.open)); });
  };
};

views.events = async (el) => {
  el.innerHTML = `<section class="panel"><div class="toolbar"><label class="lbl" style="flex:0 1 280px">Type <select id="ev-type"><option value="">All events</option>${S.eventTypes.map((t) => `<option>${t}</option>`).join('')}</select></label></div><div id="ev"></div>
    <div class="panel-foot"><span>Events are written in the same database transaction as the change they describe (the outbox pattern), so a webhook never announces money that didn't move.</span></div></section>`;
  const draw = async () => {
    const { events } = await get(`/events?limit=40${$('ev-type')?.value ? `&type=${$('ev-type').value}` : ''}`);
    if (!$('ev')) return;
    $('ev').innerHTML = events.length ? `<table class="stack-sm"><thead><tr><th>#</th><th>Type</th><th>Subject</th><th>When</th><th>Data</th></tr></thead><tbody>${events.map((e) => `<tr><td class="c-hide muted mono">${e.id}</td><td class="c-main"><b class="mono small">${esc(e.type)}</b></td><td class="c-side small">${e.type.startsWith('transfer') ? `<a href="#" data-open="${e.subject_id}">Transfer #${e.subject_id}</a>` : `Account #${e.subject_id}`}</td><td class="c-meta nowrap small">${ago(e.created_at)}</td><td class="c-hide"><details><summary class="small muted">JSON</summary><pre tabindex="0">${esc(JSON.stringify(e.data, null, 2))}</pre></details></td></tr>`).join('')}</tbody></table>` : empty('No events of this type', 'Pick another type.');
    $('ev').querySelectorAll('[data-open]').forEach((a) => { a.onclick = (ev) => { ev.preventDefault(); openTransfer(Number(a.dataset.open)); }; });
  };
  $('ev-type').onchange = draw;
  await draw();
};

views.developers = async (el) => {
  const eur = S.accounts.filter((a) => a.currency === 'EUR' && !a.allow_overdraft && !a.frozen && a.customer_name);
  el.innerHTML = `<div class="grid cols-2"><section class="panel"><div class="panel-head"><h2>${icon('zap')}Stress test</h2></div><div class="panel-body"><p class="muted" style="margin-top:0">Fires 40 transfers at once between two wallets, half each way, then compares their total. Row locks taken in a fixed order mean no deadlocks and no lost updates. They are real transfers, marked as tests, so the overview and the transfers list leave them out unless you ask to see them.</p>
      <div class="form-grid"><label class="lbl">Between <select id="s-a">${eur.map((a) => `<option value="${a.id}">${esc(a.name)}</option>`).join('')}</select></label><label class="lbl">and <select id="s-b">${eur.map((a, i) => `<option value="${a.id}" ${i === 1 ? 'selected' : ''}>${esc(a.name)}</option>`).join('')}</select></label></div>
      <div style="margin-top:14px"><button class="btn primary" id="race" type="button">Run 40 transfers at once</button></div><div id="race-out" aria-live="polite"></div></div></section>
    <section class="panel"><div class="panel-head"><h2>${icon('shield-check')}Check the books</h2></div><div class="panel-body"><p class="muted" style="margin-top:0">Runs <code>GET /healthz?deep=1</code>: every transfer's entries sum to zero, declined transfers have none, and each cached balance equals the sum of its entries.</p>
      <button class="btn" id="books" type="button">Check the books</button><div id="books-out" aria-live="polite"></div></div></section></div>
    <div class="grid cols-2 mt"><section class="panel"><div class="panel-head"><h2>API</h2></div><table class="flush stack-sm"><tbody>${[
      ['POST', '/transfers', 'Move money (Idempotency-Key header required)'], ['POST', '/transfers/{id}/reverse', 'Refund a transfer once'], ['GET', '/transfers', 'Filter, search, keyset pages'],
      ['GET', '/customers/{id}', 'A customer with accounts and transfers'], ['PATCH', '/accounts/{id}', 'Freeze or unfreeze'], ['GET', '/accounts/{id}/entries', 'The account\'s ledger lines'],
      ['POST', '/webhooks/endpoints', 'Subscribe to events'], ['POST', '/webhooks/deliveries/{id}/retry', 'Send a delivery again'], ['POST', '/reconciliations', 'Compare a bank CSV with the ledger'],
      ['GET', '/stats', 'Numbers for this console'], ['GET', '/metrics', 'Prometheus metrics'], ['GET', '/healthz?deep=1', 'Check the books']].map(([m, p, w]) => `<tr><td class="c-side"><span class="badge method ${m === 'GET' ? '' : 'posted'}">${m}</span></td><td class="c-main"><code>${p}</code></td><td class="c-meta small muted">${w}</td></tr>`).join('')}</tbody></table></section>
    <section class="panel"><div class="panel-head"><h2>Prometheus metrics</h2><a class="small" href="/metrics">Open /metrics</a></div><div class="panel-body"><pre id="prom" tabindex="0" aria-label="Prometheus metrics">Loading…</pre></div></section></div>`;
  call('/metrics').then((r) => r.data.text || '').then((t) => { if ($('prom')) $('prom').textContent = t.split('\n').filter((l) => !l.includes('_bucket') || l.includes('route="POST /transfers"')).slice(0, 60).join('\n'); });
  $('race').onclick = async () => {
    const a = Number($('s-a').value), b = Number($('s-b').value);
    if (a === b) { $('race-out').innerHTML = `<div class="result bad">${icon('triangle-alert')}<div>Pick two different wallets.</div></div>`; return; }
    $('race').disabled = true;
    const before = (acc(a)?.balance ?? 0) + (acc(b)?.balance ?? 0);
    const reqs = Array.from({ length: 40 }, (_, i) => call('/transfers', { method: 'POST', key: newKey('test_'), body: { from_account_id: i % 2 ? a : b, to_account_id: i % 2 ? b : a, amount: 137, currency: 'EUR', description: 'Stress test' } }));
    const res = await Promise.all(reqs);
    await refreshAccounts();
    const after = acc(a).balance + acc(b).balance;
    const counts = res.reduce((m, r) => ({ ...m, [r.status]: (m[r.status] || 0) + 1 }), {});
    $('race').disabled = false;
    $('race-out').innerHTML = `<div class="result ${after === before ? 'ok' : 'bad'}">${icon(after === before ? 'circle-check' : 'circle-x')}<div>${counts[201] || 0} posted, ${counts[402] || 0} declined, ${Object.entries(counts).filter(([k]) => !['201', '402'].includes(k)).map(([k, v]) => `${v} × HTTP ${k}`).join(', ') || 'no errors'}. The two wallets held ${fmt(before)} together before and ${fmt(after)} after.</div></div>`;
  };
  $('books').onclick = async () => {
    const r = await call('/healthz?deep=1');
    $('books-out').innerHTML = `<div class="result ${r.ok ? 'ok' : 'bad'}">${icon(r.ok ? 'circle-check' : 'circle-x')}<div>${r.ok ? 'The books balance.' : esc(r.data.status)}<small>HTTP ${r.status}</small></div></div>`;
  };
};

// ---------- routing ----------
// On narrow screens the tab row scrolls; fade the edge that has more tabs behind it.
function navFade() {
  const n = $('nav');
  const more = n.scrollWidth - n.clientWidth - n.scrollLeft > 4, back = n.scrollLeft > 4;
  n.classList.toggle('more-right', more); n.classList.toggle('more-left', back);
}
$('nav').addEventListener('scroll', navFade, { passive: true });
addEventListener('resize', navFade);
function setBooks(ok) { const p = $('books-pill'); p.className = `status ${ok ? 'ok' : 'bad'}`; p.querySelector('.txt').textContent = ok ? 'Books balance' : 'Books do not balance'; }
async function refreshAccounts() { S.accounts = (await get('/accounts')).accounts; }

async function render() {
  const [, view = 'home', arg] = location.hash.match(/^#\/(\w+)(?:\/(\w+))?/) || [];
  if (!views[view]) { location.hash = '#/home'; return; }
  clearInterval(timer);
  if (cleanup) { cleanup(); cleanup = null; }
  closeDrawer();
  $('toast').hidden = true;
  document.querySelectorAll('#nav a').forEach((a) => { if (a.dataset.view === view) { a.setAttribute('aria-current', 'page'); a.scrollIntoView({ block: 'nearest', inline: 'nearest' }); } else a.removeAttribute('aria-current'); });
  navFade();
  setHead(titles[view], subs[view]);
  document.title = `${titles[view]} · Ledger console`;
  const el = $('view'), actions = $('view-actions');
  actions.innerHTML = '';
  el.setAttribute('aria-busy', 'true');
  el.innerHTML = skeleton();
  try { await views[view](el, actions, arg); } catch (err) { failed(el, err, render); }
  el.setAttribute('aria-busy', 'false');
}

// Outside the public demo the API wants a key. It's kept for this tab only.
function askForKey(note = '') {
  return new Promise((done) => {
    modal('Open the ledger with an API key', `<p class="sub">Make one on the server with <code>server keys create -name console -scopes read,write,admin</code>. It stays in this tab and is forgotten when you close it.</p>
      <label>API key<input name="key" type="password" autocomplete="off" required placeholder="ledger_…"></label>`, async (f) => {
      S.key = String(f.get('key')).trim();
      const r = await call('/accounts');
      if (r.status === 401 || r.status === 403) { S.key = ''; throw new Error(r.status === 403 ? 'This key can’t read accounts. Use one with the read scope.' : 'The ledger doesn’t know this key.'); }
      sessionStorage.setItem('ledger:key', S.key);
      done();
    }, 'Open');
    $('modal-error').textContent = note;
  });
}

async function start() {
  try {
    const cfg = await get('/config');
    if (cfg.needs_key) {
      S.key = sessionStorage.getItem('ledger:key') || '';
      if (!S.key || (await call('/accounts')).status === 401) { sessionStorage.removeItem('ledger:key'); S.key = ''; await askForKey(); }
    }
    S.demo = cfg.demo; S.eventTypes = cfg.event_types; S.sandbox = cfg.sandbox_receiver;
    $('demo-banner').hidden = !cfg.demo;
    await refreshAccounts();
  } catch (err) { failed($('view'), err, start); return; }
  call('/healthz?deep=1').then((r) => setBooks(r.ok));
  window.addEventListener('hashchange', () => { render(); $('main').focus({ preventScroll: true }); });
  render();
}
start();
