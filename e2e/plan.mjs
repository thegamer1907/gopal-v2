// Decides which screens the demo shows for a PR (bot/docs/DESIGN.md §8.5):
//
//   0. The PR's demo script, e2e/demos/issue-<N>.mjs for the issue it closes (see
//      demos/README.md): screens with a show(page, expect) that reaches the change and
//      checks it. Every other script in demos/ runs as a regression test. A bot PR that
//      changes the app without one is reported (missingScript) and CI fails on it.
//   1. Claude's block in the PR body (older PRs; superseded by scripts):
//        <!-- demo
//        /purchase-bills
//        /purchase-bills click:"ST/26-27/101"
//        /items type:"Rusk" key:"Enter"
//        -->
//      One screen per line: a route, then optional steps, in order:
//        click:"visible text"         click it
//        field:"placeholder start"    pick the text box whose placeholder starts with this
//        type:"text"                  type into the picked box (else the first text box)
//        key:"Enter"                  press a key
//   2. A cross-check from the changed files: a changed page maps to its routes (from
//      App.tsx); a changed lib/component maps to the pages that import it. Screens found
//      here but missing from Claude's block are added.
//   3. If neither yields anything (no block, Go-only change), every screen.
//
// CLI: node plan.mjs --body-file BODY --changed-file CHANGED --src ../frontend/src > plan.json
import {readFileSync, readdirSync, statSync, existsSync} from 'node:fs';
import {join, relative, dirname, resolve} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';

export const ALL_SCREENS = [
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
const TITLES = new Map(ALL_SCREENS);
export const MAX_SHOTS = 8;
const ACTIONS = new Set(['click', 'field', 'type', 'key']);

export function titleOf(route) {
    return TITLES.get(route) || route;
}

// parseDemoBlock reads Claude's <!-- demo … --> block. Returns {shots, notes}; shots is
// null when there's no block at all.
export function parseDemoBlock(body) {
    const m = /<!--\s*demo\b([\s\S]*?)-->/.exec(body || '');
    if (!m) return {shots: null, notes: []};
    const shots = [];
    const notes = [];
    for (const raw of m[1].split('\n')) {
        const line = raw.trim();
        if (!line || line.startsWith('#')) continue;
        const route = line.split(/\s+/)[0];
        if (!/^\/[\w\-/]*$/.test(route) || route.includes(':')) {
            notes.push(`ignored demo line (bad route): ${line}`);
            continue;
        }
        const steps = [];
        const rest = line.slice(route.length);
        const re = /(\w+):"((?:[^"\\]|\\.)*)"/g;
        let s;
        let consumed = '';
        while ((s = re.exec(rest))) {
            consumed += s[0];
            const action = s[1];
            const text = s[2].replace(/\\(.)/g, '$1');
            if (!ACTIONS.has(action)) {
                notes.push(`ignored step ${action}:"${text}" on ${route} (use click, field, type or key)`);
                continue;
            }
            steps.push({action, text});
        }
        const leftover = rest.replace(re, '').trim();
        if (leftover) notes.push(`ignored text on ${route}: ${leftover}`);
        shots.push({route, title: titleOf(route), steps, source: 'claude'});
    }
    return {shots, notes};
}

// routesFromApp maps page component files to the routes that render them, from App.tsx
// (<Route path="/x" element={<Page/>}/> and import {Page} from '@/pages/Page').
// Routes with parameters (:id) can't be opened without data and are skipped.
export function routesFromApp(appSource) {
    const fileOf = new Map(); // component → 'pages/X'
    for (const m of appSource.matchAll(/import\s*\{([^}]+)\}\s*from\s*['"]@\/(pages\/[\w/]+)['"]/g)) {
        for (const name of m[1].split(',').map((x) => x.trim()).filter(Boolean)) fileOf.set(name, m[2]);
    }
    const routes = new Map(); // 'pages/X' → [routes]
    for (const m of appSource.matchAll(/<Route\s+path="([^"]+)"\s+element=\{<(\w+)/g)) {
        const [, path, comp] = m;
        if (path.includes(':')) continue;
        const file = fileOf.get(comp);
        if (!file) continue;
        routes.set(file, [...(routes.get(file) || []), path]);
    }
    return routes;
}

// importersOf builds, for every module under src, the set of modules importing it
// (keys like 'lib/savedBills', 'pages/SavedBills').
export function importGraph(files) {
    const importers = new Map();
    for (const [mod, source] of files) {
        for (const m of source.matchAll(/from\s*['"](@\/|\.{1,2}\/)([^'"]+)['"]/g)) {
            let target;
            if (m[1] === '@/') target = m[2];
            else target = relative('.', join(dirname(mod), m[1] + m[2]));
            target = target.replace(/\.(tsx?|jsx?)$/, '');
            if (!importers.has(target)) importers.set(target, new Set());
            importers.get(target).add(mod);
        }
    }
    return importers;
}

// screensForFiles maps changed repo paths to routes. Only frontend/src files map; the
// rest (Go, docs) map to nothing. Returns [] when nothing maps.
export function screensForFiles(changed, files, appSource) {
    const routes = routesFromApp(appSource);
    const importers = importGraph(files);
    const out = new Set();
    const seen = new Set();
    // Walk up the importers from each changed module; a page ends the walk (App imports
    // every page, but a page change doesn't change the rest of the app).
    const visit = (mod) => {
        if (seen.has(mod)) return;
        seen.add(mod);
        if (routes.has(mod)) {
            routes.get(mod).forEach((r) => out.add(r));
            return;
        }
        for (const up of importers.get(mod) || []) {
            if (up !== 'App') visit(up);
        }
    };
    for (const path of changed) {
        const m = /^frontend\/src\/(.+)\.(tsx?|jsx?)$/.exec(path);
        if (!m || /\.test$/.test(m[1])) continue;
        // The shell (App, the nav bar) shows on every screen: the Dashboard represents it.
        if (m[1] === 'App' || m[1] === 'components/TopNav') out.add('/');
        visit(m[1]);
    }
    return [...out];
}

// plan combines the sources (see the top of this file).
export function plan({body, changed, files, appSource}) {
    const {shots: claude, notes} = parseDemoBlock(body);
    const mapped = screensForFiles(changed || [], files || new Map(), appSource || '');
    let shots = claude ? [...claude] : [];
    let source = claude && claude.length ? 'claude' : '';
    const covered = new Set(shots.map((s) => s.route));
    const extra = mapped.filter((r) => !covered.has(r));
    if (extra.length) {
        if (claude && claude.length) notes.push(`added from changed files (not in Claude's demo block): ${extra.join(', ')}`);
        shots.push(...extra.map((route) => ({route, title: titleOf(route), steps: [], source: 'files'})));
        source = source ? 'claude+files' : 'files';
    }
    if (!claude) notes.push('no <!-- demo --> block in the PR body');
    if (shots.length === 0) {
        shots = ALL_SCREENS.map(([route, title]) => ({route, title, steps: [], source: 'all'}));
        source = 'all';
        notes.push('nothing specific to show: showing every screen');
    }
    if (shots.length > MAX_SHOTS && source !== 'all') {
        notes.push(`only the first ${MAX_SHOTS} of ${shots.length} screens are shown`);
        shots = shots.slice(0, MAX_SHOTS);
    }
    return {source, shots, notes};
}

// loadSrc reads every .ts/.tsx under dir into Map(module → source).
export function loadSrc(dir) {
    const files = new Map();
    const walk = (d) => {
        for (const name of readdirSync(d)) {
            const p = join(d, name);
            if (statSync(p).isDirectory()) walk(p);
            else if (/\.(tsx?|jsx?)$/.test(name) && !/\.test\./.test(name)) {
                files.set(relative(dir, p).replace(/\.(tsx?|jsx?)$/, ''), readFileSync(p, 'utf8'));
            }
        }
    };
    walk(dir);
    return files;
}

export const MAX_SCRIPT_SCREENS = 4;

// issueFromBody is the issue a PR closes ("Closes #12"), or 0.
export function issueFromBody(body) {
    const m = /\b(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?)\s*:?\s+#(\d+)\b/i.exec(body || '');
    return m ? Number(m[1]) : 0;
}

// loadScript imports a demo script and checks its shape. Returns {screens, problems}.
export async function loadScript(path) {
    const problems = [];
    let mod;
    try {
        mod = await import(pathToFileURL(resolve(path)).href);
    } catch (e) {
        return {screens: [], problems: [`${path} doesn't load: ${String(e).split('\n')[0]}`]};
    }
    const list = Array.isArray(mod.screens) ? mod.screens : [];
    if (list.length === 0) problems.push(`${path} exports no screens`);
    if (list.length > MAX_SCRIPT_SCREENS) problems.push(`${path} has ${list.length} screens (at most ${MAX_SCRIPT_SCREENS})`);
    const screens = [];
    list.slice(0, MAX_SCRIPT_SCREENS).forEach((s, i) => {
        if (!s || typeof s.name !== 'string' || !s.name.trim()) problems.push(`${path} screen ${i + 1}: needs a name`);
        else if (typeof s.route !== 'string' || !/^\/[\w\-/]*$/.test(s.route)) problems.push(`${path} "${s.name}": route must be a plain route like /orders/new`);
        else if (typeof s.show !== 'function') problems.push(`${path} "${s.name}": needs an async show(page, expect)`);
        else screens.push({route: s.route, title: s.name.trim(), steps: [], source: 'script', script: resolve(path), index: i});
    });
    return {screens, problems};
}

// planForPR is the full decision for one PR (async: scripts are imported).
export async function planForPR({body, changed, files, appSource, demosDir, botPR}) {
    const issue = issueFromBody(body);
    const scripts = existsSync(demosDir) ? readdirSync(demosDir).filter((f) => f.endsWith('.mjs')).sort() : [];
    const own = issue ? `issue-${issue}.mjs` : '';
    const regression = scripts.filter((f) => f !== own).map((f) => resolve(demosDir, f));
    const appChanged = (changed || []).some((p) => p.startsWith('frontend/src/') && !/\.test\.[jt]sx?$/.test(p));

    if (own && scripts.includes(own)) {
        const {screens, problems} = await loadScript(join(demosDir, own));
        if (screens.length && !problems.length) {
            const mapped = screensForFiles(changed || [], files || new Map(), appSource || '');
            const notes = [];
            const shown = new Set(screens.map((s) => s.route));
            const unshown = mapped.filter((r) => !shown.has(r));
            if (unshown.length) notes.push(`changed files also touch (not shown): ${unshown.join(', ')}`);
            return {source: 'script', script: resolve(demosDir, own), shots: screens, notes, regression, problems: []};
        }
        return {...plan({body, changed, files, appSource}), regression, problems};
    }
    const result = {...plan({body, changed, files, appSource}), regression, problems: []};
    if (botPR && issue && appChanged) {
        result.problems.push(`this PR changes the app but has no demo script: add e2e/demos/${own} (see e2e/demos/README.md)`);
    }
    return result;
}

function arg(name) {
    const i = process.argv.indexOf(name);
    return i > 0 ? process.argv[i + 1] : undefined;
}

if (import.meta.url === pathToFileURL(resolve(process.argv[1] || '')).href) {
    const here = dirname(fileURLToPath(import.meta.url));
    const src = arg('--src') || join(here, '..', 'frontend', 'src');
    const demosDir = arg('--demos') || join(here, 'demos');
    const files = loadSrc(src);
    let result;
    if (arg('--script')) {
        // A single script, for running a demo locally.
        const {screens, problems} = await loadScript(arg('--script'));
        result = {source: 'script', script: resolve(arg('--script')), shots: screens, notes: [], regression: [], problems};
    } else if (arg('--body-file') || arg('--changed-file')) {
        const body = arg('--body-file') ? readFileSync(arg('--body-file'), 'utf8') : '';
        const changed = arg('--changed-file')
            ? readFileSync(arg('--changed-file'), 'utf8').split('\n').map((x) => x.trim()).filter(Boolean)
            : [];
        result = await planForPR({body, changed, files, appSource: files.get('App') || '', demosDir, botPR: process.env.BOT_PR === 'true'});
    } else {
        const scripts = existsSync(demosDir) ? readdirSync(demosDir).filter((f) => f.endsWith('.mjs')) : [];
        result = {
            source: 'all',
            shots: ALL_SCREENS.map(([route, title]) => ({route, title, steps: [], source: 'all'})),
            notes: ['not a pull request: every screen'],
            regression: scripts.map((f) => resolve(demosDir, f)),
            problems: [],
        };
    }
    process.stdout.write(JSON.stringify(result, null, 2) + '\n');
}
