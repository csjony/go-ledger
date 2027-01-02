// Walks the finished copy the way a visitor does, before it is published: every page in the menu has to open from the
// recording, straight away and again in a tab that was left open for 14 hours. Usage: node copy-check.mjs <site> <repo>
import { readFileSync, statSync } from 'node:fs';
import { createServer } from 'node:http';
import { extname, join, normalize } from 'node:path';
import { chromium } from 'playwright';

const [site, repo] = process.argv.slice(2);
const TYPES = { '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript', '.css': 'text/css', '.json': 'application/json', '.svg': 'image/svg+xml', '.png': 'image/png', '.woff2': 'font/woff2' };
const server = createServer((req, res) => {
  let file = join(site, normalize(decodeURIComponent(new URL(req.url, 'http://x').pathname)).replace(`/${repo}`, ''));
  try {
    if (statSync(file).isDirectory()) file = join(file, 'index.html');
    const body = readFileSync(file);
    res.writeHead(200, { 'content-type': TYPES[extname(file)] ?? 'application/octet-stream' }).end(body);
  } catch { res.writeHead(404).end(); }
}).listen(0);
const root = `http://localhost:${server.address().port}/${repo}/app/`;
const plan = JSON.parse(readFileSync('.github/record-plan.json', 'utf8'));
const people = (plan.sessions ?? [plan]).map((s) => s.start?.[0]?.click ?? null);

const browser = await chromium.launch();
const bad = [];
let pages = 0;
for (const hours of [0, 14]) {
  for (const person of people) {
    const page = await (await browser.newContext({ viewport: { width: 1440, height: 900 }, timezoneId: 'Europe/London' })).newPage();
    page.on('pageerror', (e) => bad.push(`${hours} h: ${e.message}`));
    await page.clock.install({ time: Date.now() });
    await page.goto(root);
    await page.waitForTimeout(2000);
    // The first page is a sign-in with people to pick, or the app itself, already open.
    const pick = person && page.locator(person).first();
    if (pick && await pick.isVisible()) { await pick.click(); await page.waitForTimeout(1200); } else if (person !== people[0]) { await page.context().close(); continue; }
    if (hours) await page.clock.fastForward(hours * 3_600_000);
    const links = await page.evaluate(() => [...new Set([...document.querySelectorAll('nav a[href], aside a[href], header a[href], .nav a[href], .side a[href]')]
      .filter((a) => a.offsetParent && a.origin === location.origin && a.pathname.startsWith(new URL('./', document.baseURI).pathname) && !a.target).map((a) => a.getAttribute('href')))].filter((h) => h !== '#'));
    if (links.length < 4) bad.push(`${hours} h: only ${links.length} pages in the menu`);
    for (const href of links) {
      await page.locator(`a[href="${href}"]:visible`).first().click();
      await page.waitForTimeout(700);
      pages++;
      const note = page.locator('#rec-note p');
      if (await note.count()) { bad.push(`${hours} h, ${href}: ${await note.innerText()}`); await page.locator('#rec-note .rec-x').click(); }
    }
    await page.context().close();
  }
}

// The front page on a desktop and a phone: no picture out of proportion, nothing wider than the screen.
for (const width of [1440, 390]) {
  const page = await (await browser.newContext({ viewport: { width, height: 900 } })).newPage();
  await page.goto(root.replace(/app\/$/, ''));
  const faults = await page.evaluate(async () => {
    for (const img of document.images) img.loading = 'eager';
    await Promise.all([...document.images].map((img) => img.decode().catch(() => {})));
    const squashed = [...document.images].filter((img) => {
      const { width, height } = img.getBoundingClientRect();
      return !img.naturalWidth || Math.abs(width / height / (img.naturalWidth / img.naturalHeight) - 1) > 0.03;
    });
    const wide = document.documentElement.scrollWidth - innerWidth;
    return [...squashed.map((img) => `${img.getAttribute('src')} is missing or out of proportion`), ...(wide > 0 ? [`${wide}px too wide`] : [])];
  });
  bad.push(...faults.map((f) => `front page at ${width}px: ${f}`));
}
await browser.close();
server.close();
if (bad.length) { console.error([...new Set(bad)].join('\n')); process.exit(1); }
console.log(`The copy opens all ${pages} pages, also in a tab left open for 14 hours`);
