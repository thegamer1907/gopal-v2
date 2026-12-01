// Demo for issue #6: auto-check for updates on launch with an install prompt.
//
// The demo app is a "dev" build, which never sees a newer release, so this fakes one:
// an init script swaps window.go.main.App.CheckForUpdate for a stub (while a
// sessionStorage flag is set), and the page is reloaded so the app "launches" again.
// cleanup() clears the flag and reloads, so later scripts see the real binding and no
// dialog.
const FLAG = 'demo-fake-update';

async function installFake(page) {
    if (page.__demoFakeUpdate) return;
    page.__demoFakeUpdate = true;
    await page.addInitScript((flag) => {
        if (sessionStorage.getItem(flag) !== '1') return;
        const fake = () =>
            Promise.resolve({
                currentVersion: 'v0.15.2',
                latestVersion: 'v0.16.0',
                available: true,
                downloadUrl: 'https://example.invalid/gopal-v2.exe',
                checksumHex: '',
                releaseNotes: 'Updates are now checked when the app opens.\nOther small fixes.',
                releaseUrl: '',
            });
        // Wails fills window.go.main.App in place; pin CheckForUpdate so its
        // assignment can't replace the stub, whether window.go exists yet or is
        // replaced later.
        const pin = (go) => {
            if (!go || typeof go !== 'object') return go;
            go.main = go.main || {};
            go.main.App = go.main.App || {};
            Object.defineProperty(go.main.App, 'CheckForUpdate', {get: () => fake, set() {}, configurable: true});
            return go;
        };
        let current = pin({});
        Object.defineProperty(window, 'go', {
            get: () => current,
            set: (v) => {
                current = pin(v);
            },
            configurable: true,
        });
    }, FLAG);
}

async function reloadAndWait(page) {
    await page.reload({waitUntil: 'load'});
    // Wait until the backend answers again (as demo.mjs does at startup).
    const deadline = Date.now() + 60_000;
    while (Date.now() < deadline) {
        const ok = await page
            .evaluate(() =>
                Promise.race([
                    window.go?.main?.App?.ListCompanies?.().then((x) => Array.isArray(x)),
                    new Promise((r) => setTimeout(() => r(false), 5000)),
                ]),
            )
            .catch(() => false);
        if (ok) return;
        await new Promise((r) => setTimeout(r, 1000));
    }
    throw new Error('backend not answering after reload');
}

export const screens = [
    {
        name: 'Update prompt on launch',
        route: '/',
        async show(page, expect) {
            await installFake(page);
            await page.evaluate((flag) => sessionStorage.setItem(flag, '1'), FLAG);
            await page.reload({waitUntil: 'load'});
            await expect(page.getByTestId('update-prompt')).toBeVisible({timeout: 15_000});
            await expect(page.getByText('Update available: v0.16.0')).toBeVisible();
            await expect(page.getByTestId('update-prompt-notes')).toContainText('Updates are now checked');
            await expect(page.getByRole('button', {name: 'Download & Install'})).toBeVisible();
            await expect(page.getByRole('button', {name: 'Remind me later'})).toBeVisible();
        },
        async cleanup(page) {
            await page.evaluate((flag) => sessionStorage.removeItem(flag), FLAG);
            await reloadAndWait(page);
        },
    },
];
