// Plays back answers recorded from the real server (see .github/scripts/record.mjs), so this copy
// of the console opens at once on GitHub Pages. Reading works as on the live server; anything that
// would change data explains that it needs the live server and offers the link.
(() => {
  const here = document.currentScript;
  const live = here?.dataset.live || '';
  const label = here?.dataset.label || 'the live app';
  const data = fetch(new URL('recorded.json', here.src).href).then((r) => r.json());
  const realFetch = window.fetch.bind(window);
  const staticFile = (p) => /\.(css|js|mjs|woff2?|png|svg|jpg|ico|map|wasm)$/.test(p) || p.endsWith('/recorded.json');
  const json = (status, body) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } });

  function note(text) {
    let el = document.getElementById('rec-note');
    if (!el) {
      el = document.createElement('div');
      el.id = 'rec-note';
      el.setAttribute('role', 'status');
      document.body.append(el);
    }
    el.innerHTML = '';
    const p = document.createElement('p');
    p.textContent = text;
    el.append(p);
    if (live) {
      const a = Object.assign(document.createElement('a'), { href: live, target: '_blank', rel: 'noopener', textContent: `Open ${label}` });
      el.append(a);
    }
    const x = Object.assign(document.createElement('button'), { type: 'button', textContent: 'Close', className: 'rec-x' });
    x.onclick = () => el.remove();
    el.append(x);
  }

  window.fetch = async (input, init = {}) => {
    const url = new URL(typeof input === 'string' ? input : input.url, location.href);
    const method = (init.method || (typeof input === 'object' && input.method) || 'GET').toUpperCase();
    if (url.origin !== location.origin || staticFile(url.pathname)) return realFetch(input, init);
    const { answers } = await data;
    if (method === 'GET') {
      const key = url.pathname + url.search;
      const hit = answers[key] ?? Object.entries(answers).find(([k]) => k.split('?')[0] === url.pathname)?.[1];
      if (hit) return new Response(hit.body, { status: hit.status, headers: { 'content-type': hit.type } });
      note('This view wasn\'t part of the recording. The live server shows it.');
      return json(404, { error: 'not in the recording', message: 'This view is not in the recorded copy. Open the live app to see it.' });
    }
    note('This is a recorded copy, so changes aren\'t saved here. The live server takes them; it can take up to a minute to wake if nobody has used it for a while.');
    return json(409, { error: 'recorded copy', message: 'This recorded copy only reads. Open the live app to make changes.' });
  };

  // A small, closable label so nobody mistakes the copy for the live server.
  // The app's own demo banner may describe the live server (live traffic, resets); say what this copy is instead.
  const bannerSel = here?.dataset.banner, bannerText = here?.dataset.bannerText;
  addEventListener('DOMContentLoaded', () => {
    const b = bannerSel && bannerText && document.querySelector(bannerSel);
    if (!b) return;
    const t = [...b.childNodes].find((n) => n.nodeType === 3 && n.textContent.trim());
    if (t) t.textContent = bannerText + ' '; else b.prepend(bannerText + ' ');
  });
  addEventListener('DOMContentLoaded', () => data.then((d) => {
    const tag = document.createElement('div');
    tag.id = 'rec-tag';
    const when = new Date(d.recorded_at).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' });
    tag.innerHTML = `<span>Recorded copy · ${when}</span>`;
    if (live) tag.append(Object.assign(document.createElement('a'), { href: live, target: '_blank', rel: 'noopener', textContent: 'Live server ↗' }));
    document.body.append(tag);
  }));
  const css = document.createElement('style');
  css.textContent = `#rec-tag{position:fixed;left:12px;bottom:12px;z-index:9999;display:flex;gap:10px;align-items:center;background:#111827;color:#f3f4f6;font:500 12.5px/1.4 system-ui,sans-serif;padding:7px 12px;border-radius:999px;box-shadow:0 4px 14px rgb(0 0 0 / .2)}#rec-tag a{color:#93c5fd}
#rec-note{position:fixed;left:50%;bottom:58px;transform:translateX(-50%);z-index:10000;max-width:min(520px,calc(100vw - 24px));background:#fff;color:#111827;border:1px solid #d1d5db;border-radius:12px;padding:12px 14px;box-shadow:0 12px 30px rgb(0 0 0 / .18);font:14px/1.45 system-ui,sans-serif;display:flex;flex-wrap:wrap;gap:8px 14px;align-items:center}#rec-note p{margin:0;flex:1 1 100%}#rec-note a{color:#1d4ed8;font-weight:600}#rec-note .rec-x{margin-left:auto;font:inherit;background:none;border:1px solid #d1d5db;border-radius:8px;padding:3px 10px;cursor:pointer}`;
  document.head.append(css);
})();
