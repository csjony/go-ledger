// Drives the operator console and saves the screenshots for the demo page.
// Usage: node shots.mjs <app-url> <out-dir>
import { chromium } from 'playwright';

const [base, out] = process.argv.slice(2);
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 940 }, deviceScaleFactor: 2 });
const errors = [];
page.on('pageerror', (e) => errors.push(e.message));
page.on('response', (r) => { if (r.status() >= 500) errors.push(`${r.status()} ${r.url()}`); });
const shot = async (name, full = false) => { await page.waitForTimeout(500); await page.screenshot({ path: `${out}/${name}.png`, fullPage: full }); };
const go = async (hash, ready) => { await page.goto(`${base}${hash}`); await page.locator(ready).first().waitFor(); };

// Give the webhook worker a few seconds to deliver and retry today's events.
await page.waitForTimeout(12000);

await go('#/home', '.chart rect');
await shot('home', true);

await go('#/transfers', '#list tbody tr');
await shot('transfers');
// Open a transfer that was later refunded.
await page.evaluate(async () => {
  const { transfers } = await fetch('/transfers?q=Reversal&limit=1').then((r) => r.json());
  openTransfer(transfers[0].reverses_id); // eslint-disable-line no-undef
});
await page.locator('#drawer-body h2').waitFor();
await shot('transfer');
await page.locator('#drawer-close').click();

// Send a transfer, then the same request again: it is not applied twice.
await page.getByRole('button', { name: 'New transfer' }).click();
await page.getByRole('button', { name: 'Send', exact: true }).click();
await page.locator('#modal-result .result.ok').waitFor();
await page.getByRole('button', { name: 'Send again with the same key' }).click();
await page.getByText('Idempotent-Replayed').waitFor();
await shot('idempotency');
await page.getByRole('button', { name: 'Close' }).click();

await go('#/customers/10', '[data-freeze]');
await shot('customer');

await go('#/webhooks', '[data-d]');
await shot('webhooks', true);
await page.locator('[data-d]', { hasText: 'HTTP 503' }).first().click();
await page.locator('#drawer-body pre').waitFor();
await shot('delivery');
await page.locator('#drawer-close').click();

await go('#/reconcile', '#r-sample');
await page.locator('#r-sample').click();
await page.waitForFunction(() => document.getElementById('r-csv').value.length > 40);
await page.locator('#r-go').click();
await page.locator('#r-out table').waitFor();
await shot('reconcile', true);

await go('#/developers', '#race');
await page.locator('#race').click();
await page.locator('#race-out .result').waitFor();
await page.locator('#books').click();
await page.locator('#books-out .result.ok').waitFor();
await shot('developers');

await browser.close();
if (errors.length) {
  console.error(errors.join('\n'));
  process.exit(1);
}
