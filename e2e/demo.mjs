// Demo screenshots of the running app, for gopal-bot to send the client (bot/docs/DESIGN.md §8.5).
//
// Expects the app running in dev mode (`wails dev`) on a seeded database (go run ./cmd/seed),
// so APP_URL serves the real UI with real Go bindings. No AI involved: it just opens screens.
//
//   APP_URL     default http://localhost:34115
//   OUT         output folder, default demo-out
//   SCREENS     optional comma list of routes to shoot, e.g. "/purchase-bills,/items";
//               default: every list screen
//
// Writes OUT/NN-<name>.png and OUT/manifest.json ([{file, route, title}]); exits non-zero
// if the app never becomes ready or a screen fails to load.
import {chromium} from 'playwright';
import {mkdir, writeFile} from 'node:fs/promises';
import {join} from 'node:path';

const APP_URL = process.env.APP_URL || 'http://localhost:34115';
const OUT = process.env.OUT || 'demo-out';

// Route → human title (the TopNav names the client sees).
const ALL_SCREENS = [
    ['/', 'Dashboard'],
    ['/purchase-bills', 'View/Edit Bills'],
    ['/purchase-bills/new', 'Add Purchase Bill'],
    ['/orders', 'View/Edit Orders'],
    ['/orders/new', 'Add Order'],
    ['/items', 'Items'],
    ['/companies', 'Companies'],
    ['/customers', 'Customers'],
    ['/reports', 'Reports'],
    ['/settings', 'Settings'],
];

function screensToShoot() {
    const want = (process.env.SCREENS || '').split(',').map((s) => s.trim()).filter(Boolean);
    if (want.length === 0) return ALL_SCREENS;
    const known = new Map(ALL_SCREENS);
    return want.map((r) => [r, known.get(r) || r]);
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// The page talks to Go through window.go bindings. Right after startup a page can load
// before the backend answers, and then sits on "Loading…" forever, so wait until a bound
// call actually returns before shooting anything.
async function waitForBackend(page, timeoutMs = 180_000) {
    const deadline = Date.now() + timeoutMs;
    let last = '';
    while (Date.now() < deadline) {
        try {
            await page.goto(APP_URL + '/#/', {waitUntil: 'load', timeout: 30_000});
            const ok = await page.evaluate(() =>
                Promise.race([
                    window.go?.main?.App?.ListCompanies?.().then((x) => Array.isArray(x)),
                    new Promise((r) => setTimeout(() => r(false), 5000)),
                ]),
            );
            if (ok) return;
            last = 'bindings not answering yet';
        } catch (e) {
            last = String(e);
        }
        await sleep(2000);
    }
    throw new Error(`app not ready after ${timeoutMs / 1000}s: ${last}`);
}

async function main() {
    await mkdir(OUT, {recursive: true});
    const browser = await chromium.launch();
    const page = await browser.newPage({viewport: {width: 1440, height: 900}, deviceScaleFactor: 1});
    const errors = [];
    page.on('pageerror', (e) => {
        // Wails' dev-mode browser bridge throws its own harmless errors (e.g. "reading
        // 'nodes'") when opened in a plain browser; only the app's errors count.
        if ((e.stack || '').includes('/wails/ipc.js')) return;
        errors.push(String(e));
    });

    await waitForBackend(page);
    // Reload once more now that the backend is up, so the first screen isn't stuck.
    await page.goto(APP_URL + '/#/', {waitUntil: 'load'});

    const manifest = [];
    const screens = screensToShoot();
    for (let i = 0; i < screens.length; i++) {
        const [route, title] = screens[i];
        // Change the hash (no full reload): React Router renders the screen in place.
        await page.evaluate((r) => (window.location.hash = '#' + r), route);
        // Wait for data: no "Loading…" text left on the page.
        await page
            .waitForFunction(() => !document.body.innerText.includes('Loading…'), null, {timeout: 20_000})
            .catch(() => errors.push(`${route}: still loading after 20s`));
        await sleep(400); // let layout settle
        const file = `${String(i + 1).padStart(2, '0')}-${(route.replace(/\//g, '-').replace(/^-|-$/g, '') || 'dashboard')}.png`;
        await page.screenshot({path: join(OUT, file), fullPage: true});
        manifest.push({file, route, title});
        console.log(`shot ${route} → ${file}`);
    }
    await writeFile(join(OUT, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n');
    await browser.close();
    if (errors.length) {
        console.error('problems:\n' + errors.join('\n'));
        process.exit(1);
    }
}

main().catch((e) => {
    console.error(e);
    process.exit(1);
});
