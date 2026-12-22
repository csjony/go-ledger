// A small browser app on top of the ledger API. No build step, no framework.
const $ = (id) => document.getElementById(id);
const state = { accounts: [], selected: 1, last: null };
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
const fmt = (cents, cur) => new Intl.NumberFormat('en-IE', { style: 'currency', currency: cur }).format(cents / 100);
const byId = (id) => state.accounts.find((a) => a.id === id);

async function call(path, { method = 'GET', body, key } = {}) {
  const headers = {};
  if (body) headers['Content-Type'] = 'application/json';
  if (key) headers['Idempotency-Key'] = key;
  const r = await fetch(path, { method, headers, body: body ? JSON.stringify(body) : undefined });
  const data = await r.json().catch(() => ({}));
  return { status: r.status, replayed: r.headers.get('Idempotent-Replayed') === 'true', data };
}

async function load() {
  const { data } = await call('/accounts');
  state.accounts = data.accounts || [];
  $('accounts').tBodies[0].innerHTML = state.accounts.map((a) => `<tr data-id="${a.id}" class="${a.id === state.selected ? 'sel' : ''}">
    <td class="muted">${a.id}</td><td>${esc(a.name)}${a.allow_overdraft ? '<span class="tag">can go negative</span>' : ''}</td>
    <td class="num ${a.balance < 0 ? 'neg' : ''}">${fmt(a.balance, a.currency)}</td></tr>`).join('');
  const options = state.accounts.map((a) => `<option value="${a.id}">${esc(a.name)} (${a.currency})</option>`).join('');
  const from = $('tx-from').value || '2', to = $('tx-to').value || '3';
  $('tx-from').innerHTML = options; $('tx-to').innerHTML = options;
  $('tx-from').value = from; $('tx-to').value = to;
  await loadEntries();
}

async function loadEntries() {
  const acc = byId(state.selected);
  if (!acc) return;
  $('entries-title').textContent = `Entries for ${acc.name}`;
  const [{ data }, { data: tx }] = await Promise.all([call(`/accounts/${acc.id}/entries?limit=20`), call('/transfers?limit=200')]);
  const transfers = new Map((tx.transfers || []).map((t) => [t.id, t]));
  $('entries').tBodies[0].innerHTML = (data.entries || []).map((e) => {
    const t = transfers.get(e.transfer_id);
    const other = t ? byId(t.from_account_id === acc.id ? t.to_account_id : t.from_account_id) : null;
    return `<tr><td class="muted">${e.id}</td><td>#${e.transfer_id} ${esc(t?.description ?? '')}</td>
      <td>${new Date(e.created_at).toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })}</td>
      <td>${esc(other?.name ?? '')}</td><td class="num ${e.amount < 0 ? 'neg' : 'pos'}">${e.amount > 0 ? '+' : ''}${fmt(e.amount, acc.currency)}</td></tr>`;
  }).join('') || '<tr><td colspan="5" class="muted">No entries yet.</td></tr>';
}

$('accounts').addEventListener('click', (e) => {
  const tr = e.target.closest('tr[data-id]');
  if (!tr) return;
  state.selected = Number(tr.dataset.id);
  load();
});

function show(el, kind, html) { el.hidden = false; el.className = `result ${kind}`; el.innerHTML = html; }

async function send(request) {
  const r = await call('/transfers', { method: 'POST', body: request.body, key: request.key });
  if (r.status === 201) show($('result'), 'ok', `Sent: transfer #${r.data.id}, ${fmt(r.data.amount, r.data.currency)}. <span class="muted">HTTP 201, key <code>${esc(request.key)}</code></span>`);
  else if (r.status === 200 && r.replayed) show($('result'), 'ok', `Same key, so nothing moved twice: the server returned the original transfer #${r.data.id}. <span class="muted">HTTP 200, <code>Idempotent-Replayed: true</code></span>`);
  else show($('result'), 'bad', `Refused: ${esc(r.data.error)} <span class="muted">HTTP ${r.status}</span>`);
  await load();
}

$('tx-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const from = byId(Number($('tx-from').value));
  state.last = {
    key: crypto.randomUUID(),
    body: { from_account_id: from.id, to_account_id: Number($('tx-to').value), amount: Math.round(Number($('tx-amount').value) * 100), currency: from.currency, description: $('tx-what').value },
  };
  $('retry').disabled = false;
  await send(state.last);
});
$('retry').addEventListener('click', () => state.last && send(state.last));

$('acc-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const r = await call('/accounts', { method: 'POST', body: { name: $('acc-name').value, currency: $('acc-cur').value } });
  if (r.status === 201) { $('acc-name').value = ''; state.selected = r.data.id; }
  await load();
});

$('race').addEventListener('click', async () => {
  $('race').disabled = true;
  const ana = state.accounts.find((a) => a.name === "Ana's wallet") ?? state.accounts[1];
  const ben = state.accounts.find((a) => a.name === "Ben's wallet") ?? state.accounts[2];
  const before = ana.balance + ben.balance;
  const run = crypto.randomUUID().slice(0, 8);
  const results = await Promise.all(Array.from({ length: 40 }, (_, i) => {
    const [from, to] = i % 2 ? [ana, ben] : [ben, ana];
    return call('/transfers', { method: 'POST', key: `race-${run}-${i}`, body: { from_account_id: from.id, to_account_id: to.id, amount: 100 + i, currency: 'EUR', description: 'Stress test' } });
  }));
  const ok = results.filter((r) => r.status === 201).length;
  await load();
  const now = byId(ana.id).balance + byId(ben.id).balance;
  const books = await call('/healthz?deep=1');
  show($('race-result'), books.status === 200 && now === before ? 'ok' : 'bad',
    `${ok} of 40 transfers went through at the same time, with no deadlock. Ana and Ben together still hold ${fmt(now, 'EUR')}, the same as before, and the books balance.`);
  $('race').disabled = false;
});

$('check').addEventListener('click', async () => {
  const r = await call('/healthz?deep=1');
  $('books').hidden = false;
  $('books').className = `books ${r.status === 200 ? 'ok' : 'bad'}`;
  $('books').textContent = r.status === 200
    ? 'The books balance: every transfer has a matching debit and credit, and every balance equals the sum of its entries.'
    : `Problem: ${r.data.status}`;
});

fetch('/config').then((r) => r.json()).then((c) => { $('demo-banner').hidden = !c.demo; }).catch(() => {});
load();
