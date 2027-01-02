// Plays back answers recorded from the real server (see .github/scripts/record.mjs), so this copy
// of the console opens at once on GitHub Pages. Reading works as on the live server; anything that
// would change data explains that it needs the live server and offers the link.
(() => {
  const here = document.currentScript;
  // The answers were recorded at one moment; run the page's clock from that moment, so times the app
  // works out itself ("happening now", "on now", "office time") agree with the recorded data.
  const at = Date.parse(here?.dataset.at || '');
  if (at) {
    // It stops while nobody is here: two quiet minutes after the last touch or key it waits, so a tab left open
    // over lunch or overnight doesn't ask for an hour or a day that was never recorded.
    const RealDate = Date;
    const QUIET = 2 * 60_000;
    const opened = RealDate.now();
    let last = opened, paused = 0;
    const now = () => at + Math.min(RealDate.now(), last + QUIET) - opened - paused;
    const here = () => { const t = RealDate.now(); paused += Math.max(0, t - last - QUIET); last = t; };
    for (const e of ['pointerdown', 'pointermove', 'keydown', 'wheel', 'touchstart', 'focus']) addEventListener(e, here, { capture: true, passive: true });
    class CopyDate extends RealDate {
      constructor(...a) { if (a.length) super(...a); else super(now()); }
      static now() { return now(); }
    }
    window.Date = CopyDate;
  }
  // Lets the app word things for a copy (no "live" feed, no uptime) where it wants to.
  document.documentElement.dataset.recorded = '1';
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

  // The same small string hash as the recorder (djb2) over the Authorization header, so each demo person gets their own answers.
  const hash = (t) => { let h = 5381; for (let i = 0; i < t.length; i++) h = ((h << 5) + h + t.charCodeAt(i)) >>> 0; return h.toString(36); };
  const authOf = (input, init) => {
    const h = init.headers ?? (typeof input === 'object' ? input.headers : undefined);
    const v = !h ? null : h instanceof Headers ? h.get('authorization') : Array.isArray(h) ? (h.find(([k]) => k.toLowerCase() === 'authorization') ?? [])[1] : Object.entries(h).find(([k]) => k.toLowerCase() === 'authorization')?.[1];
    return v ? `#${hash(v)}` : '';
  };
  window.fetch = async (input, init = {}) => {
    const url = new URL(typeof input === 'string' ? input : input.url, location.href);
    const method = (init.method || (typeof input === 'object' && input.method) || 'GET').toUpperCase();
    if (url.origin !== location.origin || staticFile(url.pathname)) return realFetch(input, init);
    const { answers } = await data;
    if (method === 'GET') {
      const who = authOf(input, init);
      const key = url.pathname + url.search;
      // A query the recording didn't make falls back to the same path only when no date is asked for,
      // so another day never shows today's data.
      const dated = /\d{4}-\d{2}-\d{2}|year=|month=/.test(url.search);
      const hit = answers[key + who] ?? answers[key] ?? (dated ? undefined : Object.entries(answers).find(([k]) => k.split(/[?#]/)[0] === url.pathname && k.endsWith(who))?.[1]);
      if (hit) return new Response(hit.body, { status: hit.status, headers: { 'content-type': hit.type } });
      // A sign-in left over from an earlier visit (or the live server) isn't one the recording knows: answer as the
      // server does for a session that has ended, so the app quietly returns to its start.
      if (who && !Object.keys(answers).some((k) => k.endsWith(who)) && Object.keys(answers).some((k) => k.split('#')[0].split('?')[0] === url.pathname)) {
        const m = 'That session isn\'t in the recorded copy; sign in again.';
        return json(401, { error: m, message: m, detail: m, title: m });
      }
      note(dated ? 'That day or search wasn\'t part of the recording. The live server answers any.' : 'This view wasn\'t part of the recording. The live server shows it.');
      { const m = 'This view isn\'t in the recorded copy; the live server shows it.'; return json(404, { error: m, message: m, detail: m, title: m }); }
    }
    const who = authOf(input, init);
    const body = init.body ?? '';
    const sent = typeof body === 'string' ? `~${hash(body)}` : '';
    const k = `${method} ${url.pathname}${url.search}`;
    const posted = answers[k + sent + who] ?? answers[k + sent] ?? answers[k + who] ?? answers[k] ?? Object.entries(answers).find(([x]) => x.split('~')[0] === k)?.[1];
    if (posted) return new Response(posted.body, { status: posted.status, headers: { 'content-type': posted.type } });
    note('This is a recorded copy, so changes aren\'t saved here. The live server takes them; it can take up to a minute to wake if nobody has used it for a while.');
    { const m = 'Changes need the live server; this is a recorded copy.'; return json(409, { error: m, message: m, detail: m, title: m }); }
  };

  // A small, closable label so nobody mistakes the copy for the live server.
  // The app's own demo banner may describe the live server (live traffic, resets); say what this copy is instead.
  const bannerSel = here?.dataset.banner, bannerText = here?.dataset.bannerText;
  // A link to a page of the server that this copy doesn't have (API docs, a health page) opens it on the live server.
  const home = new URL('./', location.href).pathname;
  addEventListener('click', (e) => {
    const a = e.target instanceof Element && e.target.closest('a[href]');
    if (!a || !live || a.target === '_blank') return;
    const to = new URL(a.getAttribute('href'), location.href);
    if (to.origin !== location.origin || to.pathname.startsWith(home)) return;
    e.preventDefault();
    window.open(new URL(to.pathname.slice(1) + to.search, live).href, '_blank', 'noopener');
  }, true);
  // The app's own demo banner says this is a recorded copy, with the date and a link to the live server, so
  // nothing floats over the page. Apps without a banner get a small label in the corner instead. Apps that draw
  // their banner later (Angular, Vue) are watched until it appears.
  const banner = () => (bannerSel && document.querySelector(bannerSel)) || null;
  function mark(b, when) {
    if (b.dataset.rec) return;
    b.dataset.rec = '1';
    const t = [...b.childNodes].find((n) => n.nodeType === 3 && n.textContent.trim());
    if (bannerText) { if (t) t.textContent = bannerText + ' '; else b.prepend(bannerText + ' '); }
    const first = [...b.childNodes].find((n) => n.nodeType === 3 && n.textContent.trim());
    const span = Object.assign(document.createElement('span'), { className: 'rec-when', textContent: `Recorded ${when}. ` });
    first ? first.after(span) : b.append(span);
    if (live) span.after(Object.assign(document.createElement('a'), { href: live, target: '_blank', rel: 'noopener', textContent: 'Open the live server ↗', className: 'rec-live' }));
    const more = span.nextSibling && span.nextSibling.nextSibling;
    if (live && more && (more.nodeType === 1 || more.textContent.trim())) span.nextSibling.after(' · ');
  }
  addEventListener('DOMContentLoaded', () => data.then((d) => {
    const when = new Date(d.recorded_at).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' });
    if (bannerSel) {
      const b = banner();
      if (b) return mark(b, when);
      const mo = new MutationObserver(() => { const x = banner(); if (x) { mark(x, when); } });
      mo.observe(document.body, { childList: true, subtree: true });
      setTimeout(() => { mo.disconnect(); if (!banner()) corner(when); }, 8000);
      return;
    }
    corner(when);
  }));
  function corner(when) {
    const tag = document.createElement('div');
    tag.id = 'rec-tag';
    tag.innerHTML = `<span>Recorded copy · ${when}</span>`;
    if (live) tag.append(Object.assign(document.createElement('a'), { href: live, target: '_blank', rel: 'noopener', textContent: 'Live server ↗' }));
    document.body.append(tag);
  }
  // The app's own loading note warns that the free server may take a minute to wake. A copy needs no server,
  // so that sentence is dropped wherever it appears while the page starts.
  const quiet = (root) => {
    const w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    for (let n = w.nextNode(); n; n = w.nextNode()) if (/sleeps when nobody visits/.test(n.textContent)) n.textContent = '';
  };
  const qo = new MutationObserver((list) => list.forEach((m) => m.addedNodes.forEach((n) => n.nodeType === 1 && quiet(n))));
  quiet(document.documentElement);
  addEventListener('DOMContentLoaded', () => quiet(document.body));
  qo.observe(document.documentElement, { childList: true, subtree: true });
  setTimeout(() => qo.disconnect(), 10000);
  const css = document.createElement('style');
  css.textContent = `#rec-tag{position:fixed;right:12px;bottom:12px;z-index:9999;display:flex;gap:10px;align-items:center;background:#111827;color:#f3f4f6;font:500 12.5px/1.4 system-ui,sans-serif;padding:7px 12px;border-radius:999px;box-shadow:0 4px 14px rgb(0 0 0 / .2)}#rec-tag a{color:#93c5fd}
#rec-note{position:fixed;left:50%;bottom:58px;transform:translateX(-50%);z-index:10000;max-width:min(520px,calc(100vw - 24px));background:#fff;color:#111827;border:1px solid #d1d5db;border-radius:12px;padding:12px 14px;box-shadow:0 12px 30px rgb(0 0 0 / .18);font:14px/1.45 system-ui,sans-serif;display:flex;flex-wrap:wrap;gap:8px 14px;align-items:center}#rec-note p{margin:0;flex:1 1 100%}#rec-note a{color:#1d4ed8;font-weight:600}#rec-note .rec-x{margin-left:auto;font:inherit;background:none;border:1px solid #d1d5db;border-radius:8px;padding:3px 10px;cursor:pointer}`;
  document.head.append(css);
})();
