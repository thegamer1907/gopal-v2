import {test} from 'node:test';
import assert from 'node:assert/strict';
import {fileURLToPath} from 'node:url';
import {dirname, join} from 'node:path';
import {parseDemoBlock, routesFromApp, screensForFiles, plan, loadSrc, ALL_SCREENS, MAX_SHOTS} from './plan.mjs';

const APP = `
import {Dashboard} from '@/pages/Dashboard';
import {SavedBills} from '@/pages/SavedBills';
import {AddPurchaseBill} from '@/pages/AddPurchaseBill';
import {Items} from '@/pages/Items';
<Route path="/" element={<Dashboard/>}/>
<Route path="/purchase-bills/new" element={<AddPurchaseBill/>}/>
<Route path="/purchase-bills/:id/edit" element={<AddPurchaseBill/>}/>
<Route path="/purchase-bills" element={<SavedBills/>}/>
<Route path="/items" element={<Items/>}/>
`;
const FILES = new Map([
    ['App', APP],
    ['pages/SavedBills', `import {filterBills} from '@/lib/savedBills';`],
    ['pages/AddPurchaseBill', `import {calcLine} from '@/lib/purchaseBill';`],
    ['pages/Items', `import {fmt} from '@/lib/purchaseBill';`],
    ['lib/savedBills', `import {parseDate} from './date';`],
    ['lib/purchaseBill', ``],
    ['lib/date', ``],
]);

test('parses the demo block with steps', () => {
    const body = `Closes #4
<!-- demo
/purchase-bills
/purchase-bills click:"ST/26-27/101"
# a comment
/items field:"Search item" type:"Rusk" key:"Enter"
/orders/:id
/items wiggle:"x" stray words
-->`;
    const {shots, notes} = parseDemoBlock(body);
    assert.deepEqual(shots.map((s) => [s.route, s.steps]), [
        ['/purchase-bills', []],
        ['/purchase-bills', [{action: 'click', text: 'ST/26-27/101'}]],
        ['/items', [{action: 'field', text: 'Search item'}, {action: 'type', text: 'Rusk'}, {action: 'key', text: 'Enter'}]],
        ['/items', []],
    ]);
    assert.equal(shots[0].title, 'View/Edit Bills');
    assert.equal(notes.length, 3); // bad route, unknown action, stray text
    assert.equal(parseDemoBlock('no block here').shots, null);
    assert.deepEqual(parseDemoBlock('<!-- demo\n-->').shots, []);
});

test('quotes inside step text', () => {
    const {shots} = parseDemoBlock('<!-- demo\n/items click:"5\\" pipe"\n-->');
    assert.equal(shots[0].steps[0].text, '5" pipe');
});

test('maps pages to their routes, skipping parameter routes', () => {
    const r = routesFromApp(APP);
    assert.deepEqual(r.get('pages/AddPurchaseBill'), ['/purchase-bills/new']);
    assert.deepEqual(r.get('pages/SavedBills'), ['/purchase-bills']);
});

test('changed files map to screens through imports', () => {
    assert.deepEqual(screensForFiles(['frontend/src/pages/SavedBills.tsx'], FILES, APP), ['/purchase-bills']);
    // lib/date ← lib/savedBills ← pages/SavedBills
    assert.deepEqual(screensForFiles(['frontend/src/lib/date.ts'], FILES, APP), ['/purchase-bills']);
    assert.deepEqual(
        screensForFiles(['frontend/src/lib/purchaseBill.ts'], FILES, APP).sort(),
        ['/items', '/purchase-bills/new'],
    );
    assert.deepEqual(screensForFiles(['internal/db/items.go', 'docs/UI.md', 'frontend/src/lib/date.test.ts'], FILES, APP), []);
});

test('plan: Claude first, files cross-check, fallback to all', () => {
    const body = '<!-- demo\n/purchase-bills click:"X"\n-->';
    const both = plan({body, changed: ['frontend/src/pages/Items.tsx'], files: FILES, appSource: APP});
    assert.equal(both.source, 'claude+files');
    assert.deepEqual(both.shots.map((s) => [s.route, s.source]), [['/purchase-bills', 'claude'], ['/items', 'files']]);
    assert.match(both.notes.join(), /added from changed files/);

    const filesOnly = plan({body: 'Closes #1', changed: ['frontend/src/pages/Items.tsx'], files: FILES, appSource: APP});
    assert.equal(filesOnly.source, 'files');
    assert.match(filesOnly.notes.join(), /no <!-- demo --> block/);

    const goOnly = plan({body: 'Closes #1', changed: ['internal/db/items.go'], files: FILES, appSource: APP});
    assert.equal(goOnly.source, 'all');
    assert.equal(goOnly.shots.length, ALL_SCREENS.length);

    // Claude's screens already cover the changed page: nothing added.
    const covered = plan({body: '<!-- demo\n/items\n-->', changed: ['frontend/src/pages/Items.tsx'], files: FILES, appSource: APP});
    assert.equal(covered.source, 'claude');
    assert.equal(covered.shots.length, 1);
});

test('plan caps the number of screens', () => {
    const lines = Array.from({length: 12}, () => '/items').join('\n');
    const p = plan({body: `<!-- demo\n${lines}\n-->`, changed: [], files: FILES, appSource: APP});
    assert.equal(p.shots.length, MAX_SHOTS);
    assert.match(p.notes.join(), /only the first/);
});

// Against the real app source: every route the planner knows must exist in App.tsx,
// and a change to the real SavedBills page must map to /purchase-bills.
test('real App.tsx: known screens exist and pages map', () => {
    const here = dirname(fileURLToPath(import.meta.url));
    const files = loadSrc(join(here, '..', 'frontend', 'src'));
    const app = files.get('App');
    const routes = new Set([...routesFromApp(app).values()].flat());
    for (const [route] of ALL_SCREENS) assert.ok(routes.has(route), `${route} is not a route in App.tsx`);
    assert.deepEqual(screensForFiles(['frontend/src/pages/SavedBills.tsx'], files, app), ['/purchase-bills']);
    assert.ok(screensForFiles(['frontend/src/lib/savedBills.ts'], files, app).includes('/purchase-bills'));
});

import {mkdtempSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {issueFromBody, planForPR, loadScript} from './plan.mjs';

function demosDir(files) {
    const dir = mkdtempSync(join(tmpdir(), 'demos-'));
    for (const [name, body] of Object.entries(files)) writeFileSync(join(dir, name), body);
    return dir;
}

const GOOD = `export const screens = [{name: 'Add Order: low rate', route: '/orders/new', async show(page, expect) {}}];`;

test('issueFromBody', () => {
    assert.equal(issueFromBody('Closes #4\nmore'), 4);
    assert.equal(issueFromBody('fixes: #12'), 12);
    assert.equal(issueFromBody('see #4'), 0);
});

test('a PR with its demo script uses it; other scripts become regression checks', async () => {
    const dir = demosDir({'issue-4.mjs': GOOD, 'example.mjs': GOOD, 'issue-1.mjs': GOOD, 'README.md': 'x'});
    const p = await planForPR({body: 'Closes #4', changed: ['frontend/src/pages/Items.tsx'], files: FILES, appSource: APP, demosDir: dir, botPR: true});
    assert.equal(p.source, 'script');
    assert.deepEqual(p.shots.map((s) => [s.route, s.title, s.index]), [['/orders/new', 'Add Order: low rate', 0]]);
    assert.deepEqual(p.regression.map((f) => f.split('/').pop()), ['example.mjs', 'issue-1.mjs']);
    assert.match(p.notes.join(), /also touch \(not shown\): \/items/);
    assert.deepEqual(p.problems, []);
});

test('a bot PR that changes the app without a script is a problem', async () => {
    const dir = demosDir({'example.mjs': GOOD});
    const p = await planForPR({body: 'Closes #9', changed: ['frontend/src/pages/Items.tsx'], files: FILES, appSource: APP, demosDir: dir, botPR: true});
    assert.match(p.problems.join(), /add e2e\/demos\/issue-9\.mjs/);
    assert.equal(p.source, 'files'); // still shows something
    // Not a bot PR, or no app change: no problem.
    const human = await planForPR({body: 'Closes #9', changed: ['frontend/src/pages/Items.tsx'], files: FILES, appSource: APP, demosDir: dir, botPR: false});
    assert.deepEqual(human.problems, []);
    const docs = await planForPR({body: 'Closes #9', changed: ['docs/UI.md', 'frontend/src/lib/x.test.ts'], files: FILES, appSource: APP, demosDir: dir, botPR: true});
    assert.deepEqual(docs.problems, []);
});

test('broken scripts are reported', async () => {
    const dir = demosDir({
        'issue-5.mjs': `export const screens = [{name: 'x', route: '/orders/:id', async show() {}}, {route: '/items'}];`,
        'issue-6.mjs': `this is not javascript`,
        'issue-7.mjs': `export const screens = [];`,
    });
    let p = await planForPR({body: 'Closes #5', changed: [], files: FILES, appSource: APP, demosDir: dir, botPR: true});
    assert.match(p.problems.join(), /route must be a plain route/);
    assert.match(p.problems.join(), /needs a name/);
    p = await planForPR({body: 'Closes #6', changed: [], files: FILES, appSource: APP, demosDir: dir, botPR: true});
    assert.match(p.problems.join(), /doesn't load/);
    const {problems} = await loadScript(join(dir, 'issue-7.mjs'));
    assert.match(problems.join(), /exports no screens/);
});

test('the shipped example script is valid', async () => {
    const here = dirname(fileURLToPath(import.meta.url));
    const {screens, problems} = await loadScript(join(here, 'demos', 'example.mjs'));
    assert.deepEqual(problems, []);
    assert.ok(screens.length >= 1);
});
