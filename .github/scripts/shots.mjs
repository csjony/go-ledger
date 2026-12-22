// Drives the web app and saves the screenshots.
// Usage: node shots.mjs <app-url> <out-dir>
import { chromium } from 'playwright';

const [base, out] = process.argv.slice(2);
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1280, height: 920 }, deviceScaleFactor: 2 });
const errors = [];
page.on('pageerror', (e) => errors.push(e.message));

await page.goto(base);
await page.locator('#accounts tbody tr').nth(6).waitFor();
await page.locator('#entries tbody tr').first().waitFor();

// Send a transfer, then send the very same request again: it is not applied twice.
await page.getByRole('button', { name: 'Send', exact: true }).click();
await page.locator('#result.ok').waitFor();
await page.getByRole('button', { name: 'Send the same request again' }).click();
await page.getByText('Idempotent-Replayed').waitFor();
await page.screenshot({ path: `${out}/retry.png` });

// More than Ben has: refused, and nothing moves.
await page.locator('#tx-from').selectOption({ label: "Ben's wallet (EUR)" });
await page.locator('#tx-to').selectOption({ label: 'Café Lumen (EUR)' });
await page.getByLabel('Amount').fill('99999');
await page.getByRole('button', { name: 'Send', exact: true }).click();
await page.locator('#result.bad').waitFor();
await page.screenshot({ path: `${out}/refused.png` });

await page.getByRole('button', { name: 'Run 40 transfers at once' }).click();
await page.locator('#race-result.ok').waitFor();
await page.getByRole('button', { name: 'Check the books' }).click();
await page.locator('#books.ok').waitFor();
await page.screenshot({ path: `${out}/stress.png`, fullPage: true });

await browser.close();
if (errors.length) {
  console.error(errors.join('\n'));
  process.exit(1);
}
