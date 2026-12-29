// Records what the console's own pages ask the server for, so a copy of the console can run on
// GitHub Pages without the server: it opens each page like a visitor, keeps every GET answer
// from the same origin, and writes them to one JSON file that demo/recorded.js plays back.
// Usage: node record.mjs <server-url> <out.json> <plan.json>
// The plan lists the pages to open and, on each, rows or buttons to click (drawers, tabs) so the
// details they load are recorded too: {"pages": [{"url": "#/x", "click": "tr[data-id]", "max": 6}]}
import { readFileSync, writeFileSync } from 'node:fs';
import { chromium } from 'playwright';

const [base, out, planFile] = process.argv.slice(2);
const plan = JSON.parse(readFileSync(planFile, 'utf8'));
const origin = new URL(base).origin;
const answers = {};
const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const page = await ctx.newPage();
page.on('response', async (res) => {
  const req = res.request();
  const u = new URL(req.url());
  if (u.origin !== origin || req.method() !== 'GET' || !['fetch', 'xhr'].includes(req.resourceType())) return;
  try {
    const body = await res.text();
    answers[u.pathname + u.search] = { status: res.status(), type: res.headers()['content-type'] ?? 'application/json', body };
  } catch { /* a response the page dropped */ }
});
const settle = () => page.waitForLoadState('networkidle').catch(() => {}).then(() => page.waitForTimeout(400));
for (const step of plan.before ?? []) await page.evaluate(step);
await page.goto(base); await settle();
for (const p of plan.pages) {
  await page.goto(new URL(p.url, base).href); await settle();
  if (!p.click) continue;
  const n = Math.min(p.max ?? 5, await page.locator(p.click).count());
  for (let i = 0; i < n; i++) {
    await page.locator(p.click).nth(i).click({ timeout: 3000 }).catch(() => {});
    await settle();
    if (p.back) { await page.goto(new URL(p.url, base).href); await settle(); } else { await page.keyboard.press('Escape'); await page.waitForTimeout(200); }
  }
}
writeFileSync(out, JSON.stringify({ recorded_at: new Date().toISOString(), answers }));
console.log(`Recorded ${Object.keys(answers).length} answers -> ${out}`);
await browser.close();
