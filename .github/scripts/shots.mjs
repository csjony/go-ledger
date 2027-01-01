// Drives the operator console, saves the screenshots for the demo page, and runs axe on every view.
// Usage: node shots.mjs <app-url> <out-dir>
import { createRequire } from 'node:module';
import { chromium } from 'playwright';

const axePath = createRequire(import.meta.url).resolve('axe-core/axe.min.js');

const [base, out] = process.argv.slice(2);
const browser = await chromium.launch();
const page = await browser.newPage({ bypassCSP: true, viewport: { width: 1440, height: 940 }, deviceScaleFactor: 2 });
const errors = [];
page.on('pageerror', (e) => errors.push(e.message));
page.on('response', (r) => { if (r.status() >= 500) errors.push(`${r.status()} ${r.url()}`); });
const shot = async (name, full = false) => { await page.waitForTimeout(500); await page.screenshot({ path: `${out}/${name}.png`, fullPage: full }); };
// A picture of just one part of the page, with some of the page around it.
const clipShot = async (name, locator, pad = 48) => {
  await page.waitForTimeout(500);
  const b = await locator.boundingBox();
  // A drawer is as tall as the window; stop the picture where its content ends.
  const body = await locator.locator('#drawer-body').count() ? await locator.locator('#drawer-body').boundingBox() : null;
  if (body) b.height = Math.min(b.height, body.y + body.height - b.y + 8);
  const vp = page.viewportSize();
  const x = Math.max(0, b.x - pad), y = Math.max(0, b.y - pad);
  await page.screenshot({ path: `${out}/${name}.png`, clip: { x, y, width: Math.min(vp.width - x, b.width + pad * 2), height: Math.min(vp.height - y, b.height + pad * 2) } });
};
const go = async (hash, ready) => { await page.goto(`${base}${hash}`); await page.locator(ready).first().waitFor(); };

// Give the webhook worker a few seconds to deliver and retry today's events.
await page.waitForTimeout(12000);

await go('#/home', '.chart rect');
await shot('home', true);
await shot('overview');

await go('#/transfers', '#list tbody tr');
await shot('transfers');
// Open a transfer that was later refunded.
await page.evaluate(async () => {
  const { transfers } = await fetch('/transfers?q=Reversal&limit=1').then((r) => r.json());
  openTransfer(transfers[0].reverses_id); // eslint-disable-line no-undef
});
await page.locator('#drawer-body h2').waitFor();
await shot('transfer');
await clipShot('transfer-detail', page.locator('.drawer-panel'), 0);
await page.locator('#drawer-close').click();

// Send a transfer, then the same request again: it is not applied twice.
await page.getByRole('button', { name: 'New transfer' }).click();
await page.getByRole('button', { name: 'Send', exact: true }).click();
await page.locator('#modal-result .result.ok').waitFor();
await page.getByRole('button', { name: 'Send again with the same key' }).click();
await page.getByText('Idempotent-Replayed').waitFor();
await shot('idempotency');
await clipShot('idempotency-detail', page.locator('#modal'));
await page.getByRole('button', { name: 'Close' }).click();

await go('#/customers/10', '[data-freeze]');
await shot('customer');

await go('#/webhooks', '[data-d]');
await shot('webhooks', true);
await page.locator('[data-d]', { hasText: 'HTTP 503' }).first().click();
await page.locator('#drawer-body pre').waitFor();
await shot('delivery');
await clipShot('delivery-detail', page.locator('.drawer-panel'), 0);
await page.locator('#drawer-close').click();

await go('#/reconcile', '#r-sample');
await page.locator('#r-sample').click();
await page.waitForFunction(() => document.getElementById('r-csv').value.length > 40);
await page.locator('#r-go').click();
await page.locator('#r-out table').waitFor();
await shot('reconcile', true);
await page.evaluate(() => window.scrollTo(0, document.getElementById('r-out').getBoundingClientRect().top + window.scrollY - 260));
await shot('reconcile-view');
await page.evaluate(() => window.scrollTo(0, 0));

await go('#/developers', '#race');
await page.locator('#race').click();
await page.locator('#race-out .result').waitFor();
await page.locator('#books').click();
await page.locator('#books-out .result.ok').waitFor();
await shot('developers');

// A phone-sized picture of the overview.
const phone = await browser.newPage({ bypassCSP: true, viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true });
await phone.goto(`${base}#/home`);
await phone.locator('.chart rect').first().waitFor();
await phone.waitForTimeout(500);
await phone.screenshot({ path: `${out}/phone.png` });

// Accessibility: every view, at desktop and phone width, with no serious or critical axe findings.
for (const pg of [page, phone]) {
  for (const view of ['home', 'transfers', 'customers', 'customers/10', 'accounts', 'webhooks', 'reconcile', 'events', 'developers']) {
    await pg.goto(`${base}#/${view}`);
    await pg.locator('#view[aria-busy="false"]').waitFor();
    await pg.addScriptTag({ path: axePath });
    const found = await pg.evaluate(async () => (await axe.run(document, { runOnly: ['wcag2a', 'wcag2aa'] })).violations // eslint-disable-line no-undef
      .filter((v) => ['serious', 'critical'].includes(v.impact)).map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 3).join(', ')}`));
    if (found.length) errors.push(`axe on #/${view} at ${pg.viewportSize().width}px:\n  ${found.join('\n  ')}`);
  }
}

await browser.close();
if (errors.length) {
  console.error(errors.join('\n'));
  process.exit(1);
}
