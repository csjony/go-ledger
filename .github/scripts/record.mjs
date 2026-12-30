// Records what the console's own pages ask the server for, so a copy of the console can run on
// GitHub Pages without the server: it opens each page like a visitor, keeps every GET answer
// from the same origin, and writes them to one JSON file that demo/recorded.js plays back.
// Usage: node record.mjs <server-url> <out.json> <plan.json>
// The plan lists the pages to open and, on each, rows or buttons to click (drawers, tabs) so the details they load
// are recorded too: {"pages": [{"url": "#/x", "click": "tr[data-id]", "max": 6}]}. "then" clicks after each click
// (to undo it), "repeat" clicks the first match again and again (a next-day button), "after" clicks once at the end,
// "back" reopens the page after each click, and "sessions" repeats a plan, for example once per demo person.
import { readFileSync, writeFileSync } from 'node:fs';
import { chromium } from 'playwright';

const [base, out, planFile] = process.argv.slice(2);
const plan = JSON.parse(readFileSync(planFile, 'utf8'));
const origin = new URL(base).origin;
const answers = {};
const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const page = await ctx.newPage();
const pending = [];
page.on('response', (res) => pending.push(take(res)));
async function take(res) {
  const req = res.request();
  const u = new URL(req.url());
  if (u.origin !== origin || !['fetch', 'xhr'].includes(req.resourceType())) return;
  // GETs are kept; a POST only when the plan lists it, such as the demo's one-click sign-in.
  const m = req.method();
  if (m !== 'GET' && !(plan.posts ?? []).includes(u.pathname)) return;
  try {
    const body = await res.text();
    // Answers differ per signed-in person, so the key carries a short hash of the Authorization header.
    const auth = req.headers()['authorization'];
    // A POST's answer depends on what was sent (which demo person signs in), so its key carries the body's hash too.
    const sent = m === 'GET' ? '' : `~${hash(req.postData() ?? '')}`;
    answers[(m === 'GET' ? '' : `${m} `) + u.pathname + u.search + sent + (auth ? `#${hash(auth)}` : '')] = { status: res.status(), type: res.headers()['content-type'] ?? 'application/json', body };
  } catch { /* a response the page dropped */ }
}
// The same small string hash as demo/recorded.js (djb2), so playback finds each person's answers.
const hash = (t) => { let h = 5381; for (let i = 0; i < t.length; i++) h = ((h << 5) + h + t.charCodeAt(i)) >>> 0; return h.toString(36); };
const settle = () => page.waitForLoadState('networkidle').catch(() => {}).then(() => page.waitForTimeout(400));
// A plan is one visit or several ("sessions"), for example one per demo person.
for (const visit of plan.sessions ?? [plan]) {
  const startUrl = visit.url ? new URL(visit.url, base).href : base;
  await page.goto(startUrl); await page.evaluate(() => { localStorage.clear(); sessionStorage.clear(); }); await settle();
  await page.goto(startUrl); await settle();
  for (const st of visit.start ?? []) { await page.locator(st.click).first().click(); await settle(); }
  for (const p of visit.pages) {
    const opened = await page.goto(new URL(p.url, base).href); await settle();
    if (opened && opened.status() >= 400) throw new Error(`${p.url} answered ${opened.status()}, so it can't be recorded`);
    if (!p.click) continue;
    const n = p.repeat ? (p.max ?? 5) : Math.min(p.max ?? 5, await page.locator(p.click).count());
    for (let i = 0; i < n; i++) {
      await page.locator(p.click).nth(p.repeat ? 0 : i).click({ timeout: 3000 }).catch(() => {});
      await settle();
      if (p.then) { await page.locator(p.then).first().click({ timeout: 3000 }).catch(() => {}); await settle(); }
      if (p.back) { await page.goto(new URL(p.url, base).href); await settle(); } else if (!p.repeat) { await page.keyboard.press('Escape'); await page.waitForTimeout(200); }
    }
    if (p.after) { await page.locator(p.after).first().click({ timeout: 3000 }).catch(() => {}); await settle(); }
  }
}
// Let the last page's answers finish arriving before saving.
await page.waitForTimeout(1500);
await Promise.allSettled(pending);
writeFileSync(out, JSON.stringify({ recorded_at: new Date().toISOString(), answers }));
console.log(`Recorded ${Object.keys(answers).length} answers -> ${out}`);
await browser.close();
