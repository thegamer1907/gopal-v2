import {describe, expect, it, vi} from 'vitest';
import {INSTALL_STATUS, makeLaunchCheck, runInstall, type UpdateInfoLike} from '@/lib/updatePrompt';

const newer: UpdateInfoLike = {available: true, latestVersion: 'v9.9.9', downloadUrl: 'https://x/app.exe', checksumHex: 'ab'};

describe('makeLaunchCheck', () => {
    it('returns the release when a newer version exists', async () => {
        expect(await makeLaunchCheck(async () => newer)()).toBe(newer);
    });
    it('returns null when already up to date', async () => {
        expect(await makeLaunchCheck(async () => ({...newer, available: false}))()).toBeNull();
    });
    it('returns null when the check fails (offline, GitHub error)', async () => {
        expect(await makeLaunchCheck(async () => Promise.reject(new Error('offline')))()).toBeNull();
        expect(
            await makeLaunchCheck(() => {
                throw new Error('sync throw');
            })(),
        ).toBeNull();
    });
    it('checks only once however many times it is asked', async () => {
        const check = vi.fn(async () => newer);
        const once = makeLaunchCheck(check);
        await Promise.all([once(), once()]);
        await once();
        expect(check).toHaveBeenCalledTimes(1);
    });
});

describe('runInstall', () => {
    function callbacks() {
        return {setStatus: vi.fn(), setError: vi.fn(), setInstalling: vi.fn()};
    }
    it('shows the install status line and passes the URL and checksum', async () => {
        const cb = callbacks();
        const install = vi.fn(async () => {});
        await runInstall(newer, install, cb);
        expect(install).toHaveBeenCalledWith('https://x/app.exe', 'ab');
        expect(cb.setStatus).toHaveBeenCalledWith(INSTALL_STATUS);
        expect(cb.setStatus).not.toHaveBeenCalledWith('');
        expect(cb.setInstalling.mock.calls).toEqual([[true], [false]]);
    });
    it('on failure clears the status and shows the error', async () => {
        const cb = callbacks();
        await runInstall(newer, async () => Promise.reject('updates are only supported on Windows builds'), cb);
        expect(cb.setStatus.mock.calls).toEqual([[INSTALL_STATUS], ['']]);
        expect(cb.setError).toHaveBeenLastCalledWith('updates are only supported on Windows builds');
        expect(cb.setInstalling).toHaveBeenLastCalledWith(false);
    });
});
