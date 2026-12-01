// Demo screenshots of the running app, for gopal-bot to send the client (bot/docs/DESIGN.md §8.5).
//
// Expects the app running in dev mode (`wails dev`) on a seeded database (go run ./cmd/seed),
// so APP_URL serves the real UI with real Go bindings. No AI involved: it opens screens
// and follows the plan's steps (from plan.mjs).
//
//   APP_URL  default http://localhost:34115
//   OUT      output folder, default demo-out
//   PLAN     plan.json from plan.mjs (default: every screen, no steps)
//   LABEL    "before" (main) or "after" (the PR; default). Shots go to OUT/<LABEL>/.
//
// Shots from a demo script (plan source "script", demos/README.md) run the screen's
// show(page, expect) before the screenshot: on "after" a failure fails the run (the demo
// wouldn't show the change); on "before" (main, without the change) it's expected and the
// picture shows where it stopped. The "after" run also runs every other demo script
// (plan.regression) as UI regression tests, and fails on the plan's problems (e.g. a bot
// PR without a demo script) after writing the manifest.
//
// After the "after" run, OUT/manifest.json pairs the shots:
//   {source, notes, shots: [{route, title, steps, before: "before/01-….png" | null, after: "after/01-….png"}]}
// Exits non-zero if the app never becomes ready or throws on a screen of the "after" run.
import {chromium} from 'playwright';
import {expect} from '@playwright/test';
import {pathToFileURL} from 'node:url';
import {basename} from 'node:path';
import {mkdir, readFile, writeFile} from 'node:fs/promises';
import {existsSync} from 'node:fs';
import {join} from 'node:path';
import {ALL_SCREENS} from './plan.mjs';

const APP_URL = process.env.APP_URL || 'http://localhost:34115';
const OUT = process.env.OUT || 'demo-out';
const LABEL = process.env.LABEL || 'after';

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function loadPlan() {
    if (process.env.PLAN) return JSON.parse(await readFile(process.env.PLAN, 'utf8'));
    return {source: 'all', notes: [], shots: ALL_SCREENS.map(([route, title]) => ({route, title, steps: [], source: 'all'}))};
}

// The page talks to Go through window.go bindings. Right after startup a page can load
// before the backend answers and then sit on "Loading…", so wait until a bound call
// actually returns before shooting anything.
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

async function settle(page) {
    await page.waitForFunction(() => !document.body.innerText.includes('Loading…'), null, {timeout: 20_000});
    await sleep(400);
}

// field picks a text box by placeholder; type fills the picked box (or, with none picked,
// the screen's first text box: list screens have an add form above the search box, so
// Claude should name the box with field when there's more than one).
async function runStep(page, step, picked) {
    if (step.action === 'click') {
        await page.getByText(step.text, {exact: true}).first().click({timeout: 5000});
    } else if (step.action === 'field') {
        const box = page.locator(`input[placeholder^="${step.text.replace(/["\\]/g, '\\$&')}"]:visible, textarea[placeholder^="${step.text.replace(/["\\]/g, '\\$&')}"]:visible`).first();
        await box.click({timeout: 5000});
        picked.box = box;
    } else if (step.action === 'type') {
        const box = picked.box || page.locator('input:visible:not([type=checkbox]):not([type=radio]), textarea:visible').first();
        await box.fill(step.text, {timeout: 5000});
    } else if (step.action === 'key') {
        await page.keyboard.press(step.text);
    }
}

const SHOW_TIMEOUT = 30_000;
const scriptCache = new Map();

async function screensOf(path) {
    if (!scriptCache.has(path)) scriptCache.set(path, (await import(pathToFileURL(path).href)).screens || []);
    return scriptCache.get(path);
}

// open re-renders a route from scratch: an unmatched route renders nothing, then the real
// one (hash changes don't reload the page, so the backend link stays up).
async function open(page, route) {
    await page.evaluate(() => (window.location.hash = '#/__demo_blank'));
    await sleep(100);
    await page.evaluate((r) => (window.location.hash = '#' + r), route);
    await settle(page);
}

async function runShow(page, screen) {
    let timer;
    const timeout = new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error(`show() took longer than ${SHOW_TIMEOUT / 1000}s`)), SHOW_TIMEOUT);
    });
    try {
        await Promise.race([screen.show(page, expect), timeout]);
    } finally {
        clearTimeout(timer);
    }
    await sleep(300); // let the last change paint
}

// A screen may export cleanup(page) to undo what show left behind (e.g. a faked binding
// or an open dialog), since every screen and regression script shares this one page. It
// runs after the screenshot, whether show passed or not; its own failures are ignored.
async function runCleanup(page, screen) {
    if (!screen?.cleanup) return;
    try {
        await screen.cleanup(page);
    } catch (e) {
        console.log(`cleanup "${screen.name}" failed: ${firstLine(e)}`);
    }
}

const firstLine = (e) => String(e?.message || e).split('\n').filter(Boolean)[0];

async function main() {
    const plan = await loadPlan();
    const dir = join(OUT, LABEL);
    await mkdir(dir, {recursive: true});
    const browser = await chromium.launch();
    const page = await browser.newPage({viewport: {width: 1440, height: 900}, deviceScaleFactor: 1});
    const errors = [];
    page.on('pageerror', (e) => {
        // Wails' dev-mode browser bridge throws its own harmless errors in a plain
        // browser; only the app's errors count.
        if ((e.stack || '').includes('/wails/ipc.js')) return;
        errors.push(`app error: ${String(e)}`);
    });

    await waitForBackend(page);
    const notes = [];
    const shots = [];
    for (let i = 0; i < plan.shots.length; i++) {
        const shot = plan.shots[i];
        let ok = true;
        let screen = null;
        try {
            await open(page, shot.route);
            if (shot.script) {
                screen = (await screensOf(shot.script))[shot.index];
                await runShow(page, screen);
            } else {
                const picked = {};
                for (const step of shot.steps) {
                    await runStep(page, step, picked);
                    await settle(page);
                }
            }
        } catch (e) {
            ok = false;
            const msg = `${LABEL} "${shot.title}": ${firstLine(e)}`;
            if (shot.script && LABEL === 'after') {
                errors.push(`demo script failed: ${msg}`);
            } else if (!shot.script) {
                notes.push(msg);
            } // a script stopping on main is the expected "before"
        }
        const name = shot.route.replace(/\//g, '-').replace(/^-|-$/g, '') || 'dashboard';
        const file = `${LABEL}/${String(i + 1).padStart(2, '0')}-${name}.png`;
        await page.screenshot({path: join(OUT, file), fullPage: true});
        await runCleanup(page, screen);
        shots.push({route: shot.route, file, ok});
        console.log(`${LABEL}: shot "${shot.title}" → ${file}${ok ? '' : ' (stopped early)'}`);
    }

    if (LABEL === 'after') {
        for (const script of plan.regression || []) {
            let screens;
            try {
                screens = await screensOf(script);
            } catch (e) {
                errors.push(`regression ${basename(script)}: doesn't load: ${firstLine(e)}`);
                continue;
            }
            for (const screen of screens) {
                try {
                    await open(page, screen.route);
                    await runShow(page, screen);
                    console.log(`regression ok: ${basename(script)} "${screen.name}"`);
                } catch (e) {
                    errors.push(`regression ${basename(script)} "${screen.name}": ${firstLine(e)}`);
                    const shot = join(OUT, 'regression-failures', `${basename(script, '.mjs')}-${screen.name.replace(/\W+/g, '-')}.png`);
                    await mkdir(join(OUT, 'regression-failures'), {recursive: true});
                    await page.screenshot({path: shot, fullPage: true});
                }
                await runCleanup(page, screen);
            }
        }
    }
    await writeFile(join(OUT, `${LABEL}.json`), JSON.stringify({shots, notes}, null, 2) + '\n');
    await browser.close();

    if (LABEL === 'after') {
        const before = existsSync(join(OUT, 'before.json')) ? JSON.parse(await readFile(join(OUT, 'before.json'), 'utf8')) : null;
        const manifest = {
            source: plan.source,
            notes: [...(plan.notes || []), ...(before?.notes || []), ...notes],
            shots: plan.shots.map((s, i) => ({
                route: s.route,
                title: s.title,
                steps: s.steps,
                source: s.source,
                before: before?.shots[i]?.file || null,
                after: shots[i].file,
            })),
        };
        await writeFile(join(OUT, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n');
        const problems = [...(plan.problems || []), ...errors];
        if (problems.length) {
            console.error('\nDEMO FAILED:\n- ' + problems.join('\n- '));
            process.exit(1);
        }
    }
}

main().catch((e) => {
    console.error(e);
    process.exit(1);
});
