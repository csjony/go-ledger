// The ledger's operator console. Plain JavaScript on top of the JSON API, no build step.
const $ = (id) => document.getElementById(id);
const S = { accounts: [], customers: [], eventTypes: [], demo: false, sandbox: '' };
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
const fmt = (cents, cur = 'EUR') => new Intl.NumberFormat('en-IE', { style: 'currency', currency: cur }).format(cents / 100);
const short = (cents, cur = 'EUR') => new Intl.NumberFormat('en-IE', { style: 'currency', currency: cur, notation: 'compact', maximumFractionDigits: 1 }).format(cents / 100);
const when = (s) => new Date(s).toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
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
const newKey = () => `ui_${crypto.randomUUID().slice(0, 18)}`;
const reasons = { insufficient_funds: 'Insufficient funds', account_frozen: 'Account frozen' };

async function call(path, { method = 'GET', body, key, raw } = {}) {
  const headers = {};
  if (body !== undefined && !raw) headers['Content-Type'] = 'application/json';
  if (key) headers['Idempotency-Key'] = key;
  const r = await fetch(path, { method, headers, body: raw ?? (body === undefined ? undefined : JSON.stringify(body)) });
  const text = await r.text();
  let data = {};
  try { data = text ? JSON.parse(text) : {}; } catch { data = { text }; }
  return { status: r.status, ok: r.ok, replayed: r.headers.get('Idempotent-Replayed') === 'true', data };
}
async function get(path) {
  const r = await call(path);
  if (!r.ok) throw new Error(r.data.error || `HTTP ${r.status}`);
  return r.data;
}

function toast(msg) {
  const t = $('toast');
  t.textContent = msg; t.hidden = false;
  clearTimeout(toast.t);
  toast.t = setTimeout(() => { t.hidden = true; }, 2600);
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
    try { if ((await onOk(new FormData(form))) !== false) dlg.close(); } catch (err) { $('modal-error').textContent = err.message; }
  };
  dlg.showModal();
}

function drawer(html) { $('drawer-body').innerHTML = html; $('drawer').hidden = false; }
$('drawer-close').onclick = () => { $('drawer').hidden = true; };
$('drawer').onclick = (e) => { if (e.target.id === 'drawer') $('drawer').hidden = true; };
document.addEventListener('keydown', (e) => { if (e.key === 'Escape') $('drawer').hidden = true; });

const statusBadge = (t) => {
  if (t.status === 'declined') return `<span class="badge declined" title="${esc(reasons[t.decline_reason] || t.decline_reason)}">declined</span>`;
  if (t.reverses_id) return '<span class="badge reversal">refund</span>';
  if (t.reversed_by_id) return '<span class="badge reversed">refunded</span>';
  return '<span class="badge posted">posted</span>';
};

// ---------- charts ----------
function niceMax(v) { if (v <= 0) return 1; const p = 10 ** Math.floor(Math.log10(v)); return Math.ceil(v / p / 0.5) * 0.5 * p; }
function volumeChart(days) {
  const W = 760, H = 230, L = 56, T = 10, B = 26;
  const max = niceMax(Math.max(...days.map((d) => d.volume)));
  const maxN = Math.max(1, ...days.map((d) => d.declined));
  const slot = (W - L - 8) / days.length, bw = Math.min(26, slot * 0.6);
  const y = (v) => H - B - ((H - B - T) * v) / max;
  let out = '';
  for (let i = 0; i <= 4; i++) {
    const v = (max / 4) * i;
    out += `<line class="grid-line" x1="${L}" x2="${W - 8}" y1="${y(v)}" y2="${y(v)}"/><text x="${L - 6}" y="${y(v) + 4}" text-anchor="end">${short(v)}</text>`;
  }
  const pts = [];
  days.forEach((d, i) => {
    const x = L + slot * i + slot / 2;
    const label = new Date(d.day).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' });
    out += `<rect x="${x - bw / 2}" y="${y(d.volume)}" width="${bw}" height="${H - B - y(d.volume)}" rx="3" fill="#818cf8"><title>${label}: ${fmt(d.volume)} in ${d.posted} transfers, ${d.declined} declined</title></rect>`;
    if (i % 2 === days.length % 2) out += `<text x="${x}" y="${H - 8}" text-anchor="middle">${label}</text>`;
    pts.push(`${x},${H - B - ((H - B - T) * 0.35 * d.declined) / maxN}`);
  });
  out += `<polyline points="${pts.join(' ')}" fill="none" stroke="#ef4444" stroke-width="2" stroke-dasharray="4 3"/>`;
  return `<svg class="chart" viewBox="0 0 ${W} ${H}" role="img" aria-label="Volume per day">${out}</svg>
    <div class="legend"><span><i style="background:#818cf8"></i>Posted volume (EUR)</span><span><i style="background:#ef4444"></i>Declines (relative)</span></div>`;
}

// ---------- shared bits ----------
function transferRows(list, { click = true } = {}) {
  return list.map((t) => `<tr class="${click ? 'click' : ''}" data-transfer="${t.id}">
    <td class="muted nowrap">${when(t.created_at)}</td>
    <td><div class="flow"><span>${esc(t.from_name)}</span><span class="arrow">→</span><span>${esc(t.to_name)}</span></div><div class="muted small">${esc(t.description)}</div></td>
    <td>${statusBadge(t)}</td>
    <td class="num ${t.status === 'declined' ? 'muted' : ''}">${fmt(t.amount, t.currency)}</td></tr>`).join('');
}
function bindTransferClicks(el) {
  el.querySelectorAll('[data-transfer]').forEach((tr) => { tr.onclick = () => openTransfer(Number(tr.dataset.transfer)); });
}

async function openTransfer(id) {
  const t = await get(`/transfers/${id}`);
  const fromA = acc(t.from_account_id), toA = acc(t.to_account_id);
  drawer(`<p class="muted small">Transfer #${t.id}</p><h2 style="font-size:24px">${fmt(t.amount, t.currency)} ${statusBadge(t)}</h2>
    <p>${esc(t.from_name)} → ${esc(t.to_name)}</p>
    <dl class="kv"><dt>Description</dt><dd>${esc(t.description) || '–'}</dd>
      <dt>Idempotency key</dt><dd><code>${esc(t.idempotency_key)}</code></dd>
      <dt>Created</dt><dd>${new Date(t.created_at).toLocaleString('en-GB')}</dd>
      ${t.status === 'declined' ? `<dt>Declined because</dt><dd>${esc(reasons[t.decline_reason] || t.decline_reason)}</dd>` : ''}
      ${t.reverses_id ? `<dt>Refund of</dt><dd><a href="#" data-open="${t.reverses_id}">transfer #${t.reverses_id}</a></dd>` : ''}
      ${t.reversed_by_id ? `<dt>Refunded by</dt><dd><a href="#" data-open="${t.reversed_by_id}">transfer #${t.reversed_by_id}</a></dd>` : ''}</dl>
    <h3 style="font-size:14px;margin-bottom:6px">Entries</h3>
    ${t.entries.length ? `<table><thead><tr><th>Account</th><th class="num">Debit</th><th class="num">Credit</th></tr></thead><tbody>
      ${t.entries.map((e) => `<tr><td>${esc(acc(e.account_id)?.name ?? `#${e.account_id}`)}</td><td class="num neg">${e.amount < 0 ? fmt(-e.amount, t.currency) : ''}</td><td class="num pos">${e.amount > 0 ? fmt(e.amount, t.currency) : ''}</td></tr>`).join('')}
      <tr><td class="muted">Sum</td><td colspan="2" class="num"><b>${fmt(t.entries.reduce((s, e) => s + e.amount, 0), t.currency)}</b></td></tr></tbody></table>`
      : '<p class="muted">No entries: a declined transfer moves no money.</p>'}
    <h3 style="font-size:14px;margin:18px 0 6px">Events</h3>
    <ul class="timeline">${t.events.map((e) => `<li class="${e.type === 'transfer.declined' ? 'bad' : 'ok'}"><div><b>${esc(e.type)}</b> <span class="muted small">event #${e.id} · ${clock(e.created_at)}</span></div></li>`).join('')}</ul>
    ${t.status === 'posted' && !t.reverses_id && !t.reversed_by_id ? `<p style="margin-top:20px"><button class="btn danger" id="refund" type="button">Refund ${fmt(t.amount, t.currency)}</button></p><p class="muted small">Moves the money back from ${esc(toA?.name)} to ${esc(fromA?.name)}, once. If ${esc(toA?.name)} has spent it, the refund is declined.</p>` : ''}
    <div id="refund-result"></div>`);
  $('drawer-body').querySelectorAll('[data-open]').forEach((a) => { a.onclick = (e) => { e.preventDefault(); openTransfer(Number(a.dataset.open)); }; });
  const btn = $('refund');
  if (btn) btn.onclick = async () => {
    btn.disabled = true;
    const r = await call(`/transfers/${t.id}/reverse`, { method: 'POST', key: `refund_${t.id}` });
    if (r.status === 201) { toast(`Refunded as transfer #${r.data.id}`); await refreshAccounts(); openTransfer(t.id); render(); }
    else $('refund-result').innerHTML = `<div class="result bad">${esc(r.data.error)} (HTTP ${r.status})</div>`;
  };
}

async function newTransferModal(preset = {}) {
  const opts = S.accounts.map((a) => `<option value="${a.id}">${esc(a.name)} · ${fmt(a.balance, a.currency)}</option>`).join('');
  let last = null;
  modal('New transfer', `<div class="form-grid">
    <label>From <select name="from">${opts}</select></label>
    <label>To <select name="to">${opts}</select></label>
    <label>Amount <input name="amount" type="number" min="0.01" step="0.01" required value="${preset.amount ?? '12.50'}"></label>
    <label>Description <input name="description" maxlength="200" value="${esc(preset.description ?? 'Card payment')}"></label>
    <label class="span2">Idempotency-Key <input name="key" class="mono" required value="${newKey()}"></label></div>
    <p class="muted small">Sending the same key again returns the first result instead of moving money twice. Try it: send, then press Send again.</p>`,
  async (fd) => {
    const from = acc(Number(fd.get('from')));
    const key = fd.get('key');
    const body = { from_account_id: from.id, to_account_id: Number(fd.get('to')), amount: Math.round(Number(fd.get('amount')) * 100), currency: from.currency, description: fd.get('description') };
    const same = last && last.key === key;
    const r = await call('/transfers', { method: 'POST', body, key });
    last = { key };
    const box = $('modal-result');
    if (r.status === 201) box.innerHTML = `<div class="result ok">Posted as transfer #${r.data.id}. <span class="small">HTTP 201</span></div>`;
    else if (r.replayed && r.status === 200) box.innerHTML = `<div class="result ok">Same key, so nothing moved twice: the server returned transfer #${r.data.id} again. <span class="small">HTTP 200, Idempotent-Replayed: true</span></div>`;
    else if (r.status === 402) box.innerHTML = `<div class="result bad">Declined: ${esc(reasons[r.data.decline_reason] || r.data.error)}. Stored as transfer #${r.data.transfer.id}${r.replayed ? ' (replayed)' : ''}. <span class="small">HTTP 402</span></div>`;
    else box.innerHTML = `<div class="result bad">Refused: ${esc(r.data.error)} <span class="small">HTTP ${r.status}</span></div>`;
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
const titles = { home: 'Home', transfers: 'Transfers', customers: 'Customers', accounts: 'Accounts', webhooks: 'Webhooks', reconcile: 'Reconciliation', events: 'Events', developers: 'Developers' };
let timer = null;
function every(ms, f) { clearInterval(timer); timer = setInterval(() => { if (!document.hidden && $('drawer').hidden && !$('modal').open) f(); }, ms); }

views.home = async (el, actions) => {
  actions.innerHTML = '<button class="btn primary" id="nt" type="button">New transfer</button>';
  $('nt').onclick = () => newTransferModal();
  const draw = async () => {
    const [{ ledger: s, runtime: rt }, recent] = await Promise.all([get('/stats'), get('/transfers?limit=8')]);
    const tried = s.posted_24h + s.declined_24h;
    const wh = s.webhooks, whTotal = wh.succeeded_24h + wh.failed_24h;
    const eurDays = s.days.filter((d) => d.currency === 'EUR');
    el.innerHTML = `<div class="grid g5">
      <div class="card kpi"><span>Volume, last 24 h</span><b>${fmt(s.volume_24h.EUR ?? 0)}</b><em>${s.volume_24h.USD ? `and ${fmt(s.volume_24h.USD, 'USD')}` : 'EUR'}</em></div>
      <div class="card kpi"><span>Transfers, last 24 h</span><b>${s.posted_24h}</b><em>${s.declined_24h} declined</em></div>
      <div class="card kpi"><span>Approval rate</span><b>${tried ? ((s.posted_24h / tried) * 100).toFixed(1) : '100'}%</b><em>${Object.entries(s.declines_7d).map(([k, v]) => `${v} ${(reasons[k] || k).toLowerCase()}`).join(', ') || 'no declines'} in 7 days</em></div>
      <div class="card kpi"><span>Webhooks delivered</span><b>${whTotal ? ((wh.succeeded_24h / whTotal) * 100).toFixed(0) : '–'}%</b><em>${wh.pending} pending, ${wh.retried_24h} needed a retry</em></div>
      <div class="card kpi"><span>API latency</span><b>${rt.p95_ms} ms</b><em>p95 · p50 ${rt.p50_ms} ms · ${rt.requests} requests</em></div></div>
    <div class="grid g3 mt">
      <div class="card"><h2>Volume per day <small>last 14 days</small></h2>${volumeChart(eurDays)}</div>
      <div class="card"><h2><span class="live">Live</span><a href="#/transfers" class="small">All transfers</a></h2><table><tbody>${recent.transfers.map((t) => `<tr class="click" data-transfer="${t.id}"><td><div class="small">${esc(t.description)}</div><div class="muted small">${ago(t.created_at)}</div></td><td>${statusBadge(t)}</td><td class="num">${fmt(t.amount, t.currency)}</td></tr>`).join('')}</tbody></table></div></div>
    <div class="grid g2 mt">
      <div class="card"><h2>Books <small>checked on every refresh</small></h2>
        <div class="list-item"><span>Every transfer's entries sum to zero</span><span class="badge ${s.books_balance ? 'ok' : 'bad'}">${s.books_balance ? 'yes' : 'no'}</span></div>
        <div class="list-item"><span>Every cached balance equals its entries</span><span class="badge ${s.books_balance ? 'ok' : 'bad'}">${s.books_balance ? 'yes' : 'no'}</span></div>
        <div class="list-item"><span>Declined transfers moved no money</span><span class="badge ${s.books_balance ? 'ok' : 'bad'}">${s.books_balance ? 'yes' : 'no'}</span></div>
        <div class="list-item"><span>Refunds in the last 7 days</span><b>${s.reversed_7d}</b></div></div>
      <div class="card"><h2>Service <small>from this process's own metrics</small></h2>
        <div class="list-item"><span>Uptime</span><b>${Math.floor(rt.uptime_seconds / 60)} min</b></div>
        <div class="list-item"><span>Latency p50 / p95 / p99</span><b>${rt.p50_ms} / ${rt.p95_ms} / ${rt.p99_ms} ms</b></div>
        <div class="list-item"><span>Server errors (5xx)</span><b>${rt.errors_5xx}</b></div>
        <div class="list-item"><span>Webhook attempts this run</span><b>${(rt.webhooks.succeeded ?? 0)} ok, ${(rt.webhooks.failed_attempt ?? 0)} failed</b></div></div></div>`;
    bindTransferClicks(el);
    setBooks(s.books_balance);
  };
  await draw();
  every(5000, draw);
};

const tx = { status: '', q: '', account_id: '', before: 0, stack: [] };
views.transfers = async (el, actions) => {
  actions.innerHTML = '<button class="btn primary" id="nt" type="button">New transfer</button>';
  $('nt').onclick = () => newTransferModal();
  el.innerHTML = `<div class="card"><form class="filters" id="f">
    <label>Search <input type="search" name="q" placeholder="Description or key" value="${esc(tx.q)}"></label>
    <label>Status <select name="status"><option value="">Any</option><option ${tx.status === 'posted' ? 'selected' : ''}>posted</option><option ${tx.status === 'declined' ? 'selected' : ''}>declined</option></select></label>
    <label>Account <select name="account_id"><option value="">Any account</option>${S.accounts.map((a) => `<option value="${a.id}" ${String(a.id) === String(tx.account_id) ? 'selected' : ''}>${esc(a.name)}</option>`).join('')}</select></label></form>
    <div id="list" class="skeleton">Loading…</div></div>`;
  let t;
  $('f').oninput = () => { clearTimeout(t); t = setTimeout(() => { Object.assign(tx, Object.fromEntries(new FormData($('f'))), { before: 0, stack: [] }); load(); }, 250); };
  $('f').onsubmit = (e) => e.preventDefault();
  const load = async () => {
    const p = new URLSearchParams({ limit: 25 });
    for (const k of ['q', 'status', 'account_id']) if (tx[k]) p.set(k, tx[k]);
    if (tx.before) p.set('before', tx.before);
    const data = await get(`/transfers?${p}`);
    const box = $('list');
    if (!box) return;
    box.className = '';
    box.innerHTML = `<table><thead><tr><th>When</th><th>From → to</th><th>Status</th><th class="num">Amount</th></tr></thead><tbody>${transferRows(data.transfers) || '<tr><td colspan="4" class="empty">Nothing matches.</td></tr>'}</tbody></table>
      <div class="pager"><span>Keyset pagination: each page asks for ids below the last one shown.</span><span><button class="btn sm" id="newer" type="button" ${tx.stack.length ? '' : 'disabled'}>Newer</button> <button class="btn sm" id="older" type="button" ${data.transfers.length === 25 ? '' : 'disabled'}>Older</button></span></div>`;
    bindTransferClicks(box);
    $('older').onclick = () => { tx.stack.push(tx.before); tx.before = data.next_before; load(); };
    $('newer').onclick = () => { tx.before = tx.stack.pop() || 0; load(); };
  };
  await load();
};

views.customers = async (el, actions, arg) => {
  if (arg) return customerDetail(el, actions, Number(arg));
  actions.innerHTML = '<button class="btn primary" id="nc" type="button">Add customer</button>';
  $('nc').onclick = () => modal('Add a customer', `<div class="form-grid"><label class="span2">Name <input name="name" required maxlength="100"></label>
    <label>Kind <select name="kind"><option value="business">Business</option><option value="person">Person</option></select></label>
    <label>Country <input name="country" maxlength="2" value="DE" pattern="[A-Z]{2}"></label>
    <label>Email <input name="email" type="email"></label><label>Wallet currency <select name="currency"><option>EUR</option><option>USD</option></select></label></div>`,
  async (fd) => {
    const r = await call('/customers', { method: 'POST', body: { name: fd.get('name'), kind: fd.get('kind'), country: fd.get('country'), email: fd.get('email') } });
    if (!r.ok) throw new Error(r.data.error);
    const a = await call('/accounts', { method: 'POST', body: { name: `${r.data.name} · main`, currency: fd.get('currency'), customer_id: r.data.id } });
    if (!a.ok) throw new Error(a.data.error);
    await refreshAccounts();
    location.hash = `#/customers/${r.data.id}`;
  }, 'Add');
  const data = await get('/customers');
  el.innerHTML = `<div class="card"><table><thead><tr><th>Customer</th><th>Kind</th><th>Country</th><th>Accounts</th><th class="num">Balance</th><th></th></tr></thead><tbody>
    ${data.customers.map((c) => `<tr class="click" data-c="${c.id}"><td><b>${esc(c.name)}</b><div class="muted small">${esc(c.email)}</div></td><td>${c.kind}</td><td>${c.country}</td><td>${c.accounts}</td>
      <td class="num">${Object.entries(c.balances).map(([cur, v]) => fmt(v, cur)).join('<br>') || '–'}</td><td>${c.frozen ? '<span class="badge frozen">frozen</span>' : ''}</td></tr>`).join('')}</tbody></table></div>`;
  el.querySelectorAll('[data-c]').forEach((r) => { r.onclick = () => { location.hash = `#/customers/${r.dataset.c}`; }; });
};

async function customerDetail(el, actions, id) {
  const d = await get(`/customers/${id}`);
  $('view-title').textContent = d.customer.name;
  actions.innerHTML = '<a class="btn" href="#/customers">All customers</a>';
  el.innerHTML = `<div class="grid g3"><div class="card"><h2>Accounts</h2><table><tbody>${d.accounts.map((a) => `<tr><td><b>${esc(a.name)}</b><div class="muted small">${a.currency} · opened ${when(a.created_at)}</div></td><td class="num"><b>${fmt(a.balance, a.currency)}</b></td>
      <td class="num">${a.frozen ? '<span class="badge frozen">frozen</span>' : ''} <button class="btn sm" data-freeze="${a.id}" data-to="${!a.frozen}" type="button">${a.frozen ? 'Unfreeze' : 'Freeze'}</button></td></tr>`).join('') || '<tr><td class="empty">No accounts.</td></tr>'}</tbody></table></div>
    <div class="card"><h2>Profile</h2><dl class="kv" style="margin:0"><dt>Kind</dt><dd>${d.customer.kind}</dd><dt>Country</dt><dd>${d.customer.country}</dd><dt>Email</dt><dd>${esc(d.customer.email) || '–'}</dd><dt>Customer since</dt><dd>${when(d.customer.created_at)}</dd><dt>Customer id</dt><dd>${d.customer.id}</dd></dl></div></div>
    <div class="card mt"><h2>Recent transfers</h2><table><tbody>${transferRows(d.transfers) || '<tr><td class="empty">None yet.</td></tr>'}</tbody></table></div>`;
  bindTransferClicks(el);
  el.querySelectorAll('[data-freeze]').forEach((b) => {
    b.onclick = async () => {
      const r = await call(`/accounts/${b.dataset.freeze}`, { method: 'PATCH', body: { frozen: b.dataset.to === 'true' } });
      toast(r.data.frozen ? 'Frozen: transfers in and out are declined' : 'Unfrozen');
      await refreshAccounts(); render();
    };
  });
}

views.accounts = async (el, actions, arg) => {
  await refreshAccounts();
  if (arg) return accountDetail(el, actions, Number(arg));
  actions.innerHTML = '';
  const total = (cur) => S.accounts.filter((a) => a.currency === cur).reduce((s, a) => s + a.balance, 0);
  el.innerHTML = `<div class="card"><table><thead><tr><th>#</th><th>Account</th><th>Owner</th><th>Rules</th><th class="num">Balance</th></tr></thead><tbody>
    ${S.accounts.map((a) => `<tr class="click" data-a="${a.id}"><td class="muted">${a.id}</td><td><b>${esc(a.name)}</b></td><td>${esc(a.customer_name) || '<span class="muted">Platform</span>'}</td>
      <td>${a.allow_overdraft ? '<span class="badge">can go negative</span>' : ''} ${a.frozen ? '<span class="badge frozen">frozen</span>' : ''}</td><td class="num ${a.balance < 0 ? 'neg' : ''}">${fmt(a.balance, a.currency)}</td></tr>`).join('')}
    <tr><td></td><td colspan="3" class="muted">Sum per currency (always zero: money only moves, it isn't made)</td><td class="num"><b>${fmt(total('EUR'))}</b><br><b>${fmt(total('USD'), 'USD')}</b></td></tr></tbody></table></div>`;
  el.querySelectorAll('[data-a]').forEach((r) => { r.onclick = () => { location.hash = `#/accounts/${r.dataset.a}`; }; });
};

async function accountDetail(el, actions, id) {
  const a = acc(id);
  $('view-title').textContent = a.name;
  actions.innerHTML = '<a class="btn" href="#/accounts">All accounts</a>';
  const data = await get(`/accounts/${id}/entries?limit=40`);
  let running = a.balance;
  const rows = data.entries.map((e) => { const r = `<tr class="click" data-transfer="${e.transfer_id}"><td class="muted nowrap">${when(e.created_at)}</td><td>Transfer #${e.transfer_id}</td><td class="num neg">${e.amount < 0 ? fmt(-e.amount, a.currency) : ''}</td><td class="num pos">${e.amount > 0 ? fmt(e.amount, a.currency) : ''}</td><td class="num">${fmt(running, a.currency)}</td></tr>`; running -= e.amount; return r; }).join('');
  el.innerHTML = `<div class="grid g4"><div class="card kpi"><span>Balance</span><b>${fmt(a.balance, a.currency)}</b><em>${a.allow_overdraft ? 'may go negative' : 'never below zero'}</em></div>
    <div class="card kpi"><span>Owner</span><b style="font-size:18px">${esc(a.customer_name) || 'Platform'}</b><em>${a.frozen ? 'frozen' : 'active'}</em></div></div>
    <div class="card mt"><h2>Entries <small>newest first, with the balance after each</small></h2><table><thead><tr><th>When</th><th>Transfer</th><th class="num">Debit</th><th class="num">Credit</th><th class="num">Balance</th></tr></thead><tbody>${rows || '<tr><td class="empty" colspan="5">No entries.</td></tr>'}</tbody></table></div>`;
  bindTransferClicks(el);
}

views.webhooks = async (el, actions) => {
  actions.innerHTML = '<button class="btn primary" id="ne" type="button">Add endpoint</button>';
  $('ne').onclick = () => {
    const checks = S.eventTypes.map((t) => `<label style="display:flex;gap:6px;align-items:center;font-weight:500"><input type="checkbox" name="ev" value="${t}" ${t.startsWith('transfer') ? 'checked' : ''}> ${t}</label>`).join('');
    const urlField = S.demo
      ? `<label class="span2">Endpoint <select name="url"><option value="${S.sandbox}ok">Sandbox receiver: always answers 200</option><option value="${S.sandbox}flaky">Sandbox receiver: fails the first try of every other event</option><option value="${S.sandbox}down">Sandbox receiver: always answers 503</option></select></label><p class="muted small span2">The public demo only calls its own sandbox receiver, so nobody can point it at another server.</p>`
      : '<label class="span2">URL <input name="url" type="url" required placeholder="https://example.com/webhooks/ledger"></label>';
    modal('Add a webhook endpoint', `<div class="form-grid">${urlField}<label class="span2">Description <input name="description" maxlength="100" placeholder="e.g. Fulfilment service"></label><div class="span2" style="display:grid;gap:4px">${checks}</div></div>`,
      async (fd) => {
        const r = await call('/webhooks/endpoints', { method: 'POST', body: { url: fd.get('url'), description: fd.get('description'), events: fd.getAll('ev') } });
        if (!r.ok) throw new Error(r.data.error);
        toast('Endpoint added'); render();
      }, 'Add endpoint');
  };
  const draw = async () => {
    const [{ endpoints }, { deliveries }, { received }] = await Promise.all([get('/webhooks/endpoints'), get('/webhooks/deliveries?limit=25'), get('/sandbox/receiver/log')]);
    el.innerHTML = `<div class="grid" style="grid-template-columns:repeat(auto-fill,minmax(280px,1fr))">${endpoints.map((e) => `<div class="card endpoint">
        <div style="display:flex;justify-content:space-between;gap:8px"><b>${esc(e.description || 'Endpoint')}</b><span class="badge ${e.active ? 'ok' : ''}">${e.active ? 'active' : 'paused'}</span></div>
        <span class="url">${esc(e.url)}</span>
        <span class="muted small">${e.events.join(', ')}</span>
        <div class="stat-row"><span class="pos">${e.succeeded_24h} delivered</span><span class="neg">${e.failed_24h} failed</span><span>${e.pending} pending</span></div>
        <details><summary class="small muted">Signing secret</summary><code class="small">${esc(e.secret)}</code></details>
        <div class="actions"><button class="btn sm" data-toggle="${e.id}" data-to="${!e.active}" type="button">${e.active ? 'Pause' : 'Resume'}</button><button class="btn sm ghost danger" data-del="${e.id}" type="button">Delete</button></div></div>`).join('')}</div>
      <div class="grid g3 mt"><div class="card"><h2><span class="live">Deliveries</span><small>retries after 10 s, 30 s, 2, 10 and 30 min, then give up</small></h2>
        <table><thead><tr><th>Event</th><th>Endpoint</th><th>Status</th><th>Attempts</th><th>Last answer</th></tr></thead><tbody>
        ${deliveries.map((d) => `<tr class="click" data-d="${d.id}"><td><b class="small">${esc(d.event_type)}</b><div class="muted small">event #${d.event_id} · ${ago(d.created_at)}</div></td><td class="small">${esc(endpoints.find((e) => e.id === d.endpoint_id)?.description || d.endpoint_url)}</td>
          <td><span class="badge ${d.status}">${d.status}</span>${d.status === 'pending' && d.next_attempt_at ? `<div class="muted small">next ${inSecs(d.next_attempt_at)}</div>` : ''}</td><td>${d.attempts}</td>
          <td class="small">${d.last_status_code ? `HTTP ${d.last_status_code}` : esc(d.last_error) || '–'}</td></tr>`).join('') || '<tr><td colspan="5" class="empty">No deliveries yet.</td></tr>'}</tbody></table></div>
      <div class="card"><h2>Sandbox receiver <small>what arrived</small></h2>
        ${received.slice(0, 12).map((r) => `<div class="list-item"><div><b class="small">${esc(r.event_type || '?')}</b> <span class="muted small">#${r.event_id} → ${esc(r.mode)}</span><div class="muted small">${clock(r.at)} · signature ${r.signature_valid ? 'valid ✓' : 'invalid ✗'}</div></div><span class="badge ${r.status < 300 ? 'ok' : 'bad'}">${r.status}</span></div>`).join('') || '<p class="empty">Nothing yet.</p>'}</div></div>`;
    el.querySelectorAll('[data-toggle]').forEach((b) => { b.onclick = async () => { await call(`/webhooks/endpoints/${b.dataset.toggle}`, { method: 'PATCH', body: { active: b.dataset.to === 'true' } }); draw(); }; });
    el.querySelectorAll('[data-del]').forEach((b) => { b.onclick = async () => { await call(`/webhooks/endpoints/${b.dataset.del}`, { method: 'DELETE' }); toast('Endpoint deleted'); draw(); }; });
    el.querySelectorAll('[data-d]').forEach((r) => { r.onclick = () => openDelivery(Number(r.dataset.d)); });
  };
  await draw();
  every(3000, draw);
};

async function openDelivery(id) {
  const d = await get(`/webhooks/deliveries/${id}`);
  drawer(`<p class="muted small">Delivery #${d.id}</p><h2 style="font-size:20px">${esc(d.event_type)} <span class="badge ${d.status}">${d.status}</span></h2>
    <dl class="kv"><dt>Endpoint</dt><dd><code>${esc(d.endpoint_url)}</code></dd><dt>Event</dt><dd>#${d.event_id}</dd><dt>Attempts</dt><dd>${d.attempts}</dd>
    ${d.next_attempt_at ? `<dt>Next attempt</dt><dd>${inSecs(d.next_attempt_at)}</dd>` : ''}${d.delivered_at ? `<dt>Delivered</dt><dd>${new Date(d.delivered_at).toLocaleString('en-GB')}</dd>` : ''}</dl>
    <h3 style="font-size:14px;margin-bottom:8px">Attempts</h3>
    <ul class="timeline">${(d.history || []).map((a) => `<li class="${a.status_code >= 200 && a.status_code < 300 ? 'ok' : 'bad'}"><div><b>${a.status_code ? `HTTP ${a.status_code}` : esc(a.error)}</b> <span class="muted small">${clock(a.at)} · ${a.duration_ms} ms</span></div></li>`).join('') || '<li>Not tried yet.</li>'}</ul>
    <h3 style="font-size:14px;margin:18px 0 8px">Payload <span class="muted small">signed with HMAC-SHA256 in the Ledger-Signature header</span></h3>
    <pre>${esc(JSON.stringify(d.payload, null, 2))}</pre>
    <p style="margin-top:16px"><button class="btn" id="retry" type="button">Send again now</button></p>`);
  $('retry').onclick = async () => { await call(`/webhooks/deliveries/${id}/retry`, { method: 'POST' }); toast('Queued: the worker sends it within a second'); setTimeout(() => openDelivery(id), 1500); };
}

views.reconcile = async (el) => {
  const bankId = S.accounts.find((a) => a.name.startsWith('Settlement'))?.id ?? S.accounts[0]?.id;
  el.innerHTML = `<div class="grid g3"><div class="card"><h2>Bank statement</h2>
      <div class="filters"><label>Account <select id="r-acc">${S.accounts.map((a) => `<option value="${a.id}" ${a.id === bankId ? 'selected' : ''}>${esc(a.name)}</option>`).join('')}</select></label>
      <button class="btn" id="r-sample" type="button">Load a sample statement</button><button class="btn primary" id="r-go" type="button">Reconcile</button></div>
      <textarea id="r-csv" rows="9" placeholder="date,reference,amount&#10;2026-12-01,pay_k2m9x3,-12.50"></textarea></div>
    <div class="card"><h2>How matching works</h2><div class="list-item"><span>Each statement line is matched to a posted transfer by its reference, which is the transfer's idempotency key.</span></div>
      <div class="list-item"><span>Amounts are compared from the account's side: money in is positive.</span></div>
      <div class="list-item"><span>The sample statement comes from the bank account's last week, with a bank fee, a payout still in transit and one amount off by a euro.</span></div></div></div>
    <div id="r-out" class="mt"></div>`;
  $('r-sample').onclick = async () => { const r = await fetch(`/sandbox/statement.csv?account_id=${$('r-acc').value}`); $('r-csv').value = await r.text(); };
  $('r-go').onclick = async () => {
    const r = await call(`/reconciliations?account_id=${$('r-acc').value}`, { method: 'POST', raw: $('r-csv').value });
    if (!r.ok) { $('r-out').innerHTML = `<div class="result bad">${esc(r.data.error)}</div>`; return; }
    const rep = r.data, c = rep.counts, cur = rep.currency;
    $('r-out').innerHTML = `<div class="grid g5"><div class="card kpi"><span>Matched</span><b class="pos">${c.matched ?? 0}</b></div><div class="card kpi"><span>Amount differs</span><b class="neg">${c.amount_mismatch ?? 0}</b></div>
      <div class="card kpi"><span>Only on the statement</span><b>${c.missing_in_ledger ?? 0}</b></div><div class="card kpi"><span>Only in the ledger</span><b>${c.missing_in_statement ?? 0}</b></div>
      <div class="card kpi"><span>Difference</span><b class="${rep.difference ? 'neg' : 'pos'}">${fmt(rep.difference, cur)}</b><em>statement ${fmt(rep.statement_total, cur)}, ledger ${fmt(rep.ledger_total, cur)}</em></div></div>
      <div class="card mt"><table><thead><tr><th>Date</th><th>Reference</th><th>Status</th><th class="num">Statement</th><th class="num">Ledger</th><th></th></tr></thead><tbody>
      ${rep.rows.map((x) => `<tr><td class="nowrap">${x.date ? x.date.slice(0, 10) : ''}</td><td><code>${esc(x.reference)}</code><div class="muted small">${esc(x.description)}</div></td><td><span class="badge ${x.status}">${x.status.replaceAll('_', ' ')}</span></td>
        <td class="num">${x.statement_amount == null ? '–' : fmt(x.statement_amount, cur)}</td><td class="num">${x.ledger_amount == null ? '–' : fmt(x.ledger_amount, cur)}</td><td>${x.transfer_id ? `<button class="btn sm" data-open="${x.transfer_id}" type="button">#${x.transfer_id}</button>` : ''}</td></tr>`).join('')}</tbody></table></div>`;
    $('r-out').querySelectorAll('[data-open]').forEach((b) => { b.onclick = () => openTransfer(Number(b.dataset.open)); });
  };
};

views.events = async (el) => {
  el.innerHTML = `<div class="card"><div class="filters"><label>Type <select id="ev-type"><option value="">All events</option>${S.eventTypes.map((t) => `<option>${t}</option>`).join('')}</select></label></div><div id="ev"></div></div>`;
  const draw = async () => {
    const { events } = await get(`/events?limit=40${$('ev-type')?.value ? `&type=${$('ev-type').value}` : ''}`);
    if (!$('ev')) return;
    $('ev').innerHTML = `<table><thead><tr><th>#</th><th>Type</th><th>Subject</th><th>When</th><th>Data</th></tr></thead><tbody>${events.map((e) => `<tr><td class="muted">${e.id}</td><td><b class="small">${esc(e.type)}</b></td><td class="small">${e.type.startsWith('transfer') ? `<a href="#" data-open="${e.subject_id}">transfer #${e.subject_id}</a>` : `account #${e.subject_id}`}</td><td class="nowrap small">${ago(e.created_at)}</td><td><details><summary class="small muted">JSON</summary><pre>${esc(JSON.stringify(e.data, null, 2))}</pre></details></td></tr>`).join('')}</tbody></table>
      <p class="muted small">Events are written in the same database transaction as the change they describe (the outbox pattern), so a webhook never announces money that didn't move.</p>`;
    $('ev').querySelectorAll('[data-open]').forEach((a) => { a.onclick = (ev) => { ev.preventDefault(); openTransfer(Number(a.dataset.open)); }; });
  };
  $('ev-type').onchange = draw;
  await draw();
};

views.developers = async (el) => {
  const eur = S.accounts.filter((a) => a.currency === 'EUR' && !a.allow_overdraft && !a.frozen && a.customer_name);
  el.innerHTML = `<div class="grid g2"><div class="card"><h2>Stress test</h2><p class="muted">Fires 40 transfers at once between two wallets, half each way, then checks the books. Row locks taken in a fixed order mean no deadlocks and no lost updates.</p>
      <div class="filters"><label>Between <select id="s-a">${eur.map((a) => `<option value="${a.id}">${esc(a.name)}</option>`).join('')}</select></label><label>and <select id="s-b">${eur.map((a, i) => `<option value="${a.id}" ${i === 1 ? 'selected' : ''}>${esc(a.name)}</option>`).join('')}</select></label>
      <button class="btn primary" id="race" type="button">Run 40 transfers at once</button></div><div id="race-out"></div></div>
    <div class="card"><h2>Check the books</h2><p class="muted">Runs <code>GET /healthz?deep=1</code>: every transfer's entries sum to zero, declined transfers have none, and each cached balance equals the sum of its entries.</p>
      <button class="btn" id="books" type="button">Check the books</button><div id="books-out"></div></div></div>
    <div class="grid g2 mt"><div class="card"><h2>API</h2><table><tbody>${[
      ['POST', '/transfers', 'Move money (Idempotency-Key header required)'], ['POST', '/transfers/{id}/reverse', 'Refund a transfer once'], ['GET', '/transfers', 'Filter, search, keyset pages'],
      ['GET', '/customers/{id}', 'A customer with accounts and transfers'], ['PATCH', '/accounts/{id}', 'Freeze or unfreeze'], ['GET', '/accounts/{id}/entries', 'The account\'s ledger lines'],
      ['POST', '/webhooks/endpoints', 'Subscribe to events'], ['POST', '/webhooks/deliveries/{id}/retry', 'Send a delivery again'], ['POST', '/reconciliations', 'Compare a bank CSV with the ledger'],
      ['GET', '/stats', 'Numbers for this console'], ['GET', '/metrics', 'Prometheus metrics'], ['GET', '/healthz?deep=1', 'Check the books']].map(([m, p, w]) => `<tr><td><span class="badge">${m}</span></td><td><code>${p}</code></td><td class="small muted">${w}</td></tr>`).join('')}</tbody></table></div>
    <div class="card"><h2>Prometheus metrics <small><a href="/metrics">/metrics</a></small></h2><pre id="prom">Loading…</pre></div></div>`;
  fetch('/metrics').then((r) => r.text()).then((t) => { $('prom').textContent = t.split('\n').filter((l) => !l.includes('_bucket') || l.includes('route="POST /transfers"')).slice(0, 60).join('\n'); });
  $('race').onclick = async () => {
    const a = Number($('s-a').value), b = Number($('s-b').value);
    if (a === b) { $('race-out').innerHTML = '<div class="result bad">Pick two different wallets.</div>'; return; }
    const before = (acc(a)?.balance ?? 0) + (acc(b)?.balance ?? 0);
    const reqs = Array.from({ length: 40 }, (_, i) => call('/transfers', { method: 'POST', key: newKey(), body: { from_account_id: i % 2 ? a : b, to_account_id: i % 2 ? b : a, amount: 137, currency: 'EUR', description: 'Stress test' } }));
    const res = await Promise.all(reqs);
    await refreshAccounts();
    const after = acc(a).balance + acc(b).balance;
    const counts = res.reduce((m, r) => ({ ...m, [r.status]: (m[r.status] || 0) + 1 }), {});
    $('race-out').innerHTML = `<div class="result ${after === before ? 'ok' : 'bad'}">${counts[201] || 0} posted, ${counts[402] || 0} declined, ${Object.entries(counts).filter(([k]) => !['201', '402'].includes(k)).map(([k, v]) => `${v} × HTTP ${k}`).join(', ') || 'no errors'}. The two wallets held ${fmt(before)} together before and ${fmt(after)} after.</div>`;
  };
  $('books').onclick = async () => {
    const r = await call('/healthz?deep=1');
    $('books-out').innerHTML = `<div class="result ${r.ok ? 'ok' : 'bad'}">${r.ok ? 'The books balance.' : esc(r.data.status)} <span class="small">HTTP ${r.status}</span></div>`;
  };
};

// ---------- routing ----------
function setBooks(ok) { const p = $('books-pill'); p.className = `pill ${ok ? 'ok' : 'bad'}`; p.textContent = ok ? 'Books balance' : 'Books do not balance'; }
async function refreshAccounts() { S.accounts = (await get('/accounts')).accounts; }

async function render() {
  const [, view = 'home', arg] = location.hash.match(/^#\/(\w+)(?:\/(\w+))?/) || [];
  if (!views[view]) { location.hash = '#/home'; return; }
  clearInterval(timer);
  $('toast').hidden = true;
  document.querySelectorAll('#nav a').forEach((a) => a.classList.toggle('active', a.dataset.view === view));
  $('view-title').textContent = titles[view];
  const el = $('view'), actions = $('view-actions');
  actions.innerHTML = '';
  el.innerHTML = '<p class="skeleton">Loading…</p>';
  try { await views[view](el, actions, arg); } catch (err) { el.innerHTML = `<p class="error">${esc(err.message)}</p>`; }
}

async function start() {
  const cfg = await get('/config');
  S.demo = cfg.demo; S.eventTypes = cfg.event_types; S.sandbox = cfg.sandbox_receiver;
  $('demo-banner').hidden = !cfg.demo;
  await refreshAccounts();
  call('/healthz?deep=1').then((r) => setBooks(r.ok));
  window.addEventListener('hashchange', render);
  render();
}
start();
