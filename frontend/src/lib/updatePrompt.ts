// Update check + install logic shared by Settings → Updates and the launch update
// prompt (components/UpdatePrompt.tsx, issue #6). See docs/UI.md.

// The subset of updater.Info (wailsjs models) this logic reads.
export interface UpdateInfoLike {
    available: boolean;
    latestVersion: string;
    downloadUrl: string;
    checksumHex: string;
}

// The status line shown while an update downloads, verifies and relaunches.
export const INSTALL_STATUS = 'Downloading and installing the update — the app will restart automatically…';

// makeLaunchCheck wraps the update check so it runs at most once, however often the
// result is asked for (React StrictMode mounts effects twice in dev). The result is the
// release info only when a newer version exists; up to date, offline or any error gives
// null, so the launch check stays silent.
export function makeLaunchCheck<T extends UpdateInfoLike>(check: () => Promise<T>): () => Promise<T | null> {
    let result: Promise<T | null> | null = null;
    return () => {
        if (!result) {
            result = Promise.resolve()
                .then(check)
                .then((info) => (info && info.available ? info : null))
                .catch(() => null);
        }
        return result;
    };
}

export interface InstallCallbacks {
    setStatus: (s: string) => void;
    setError: (s: string) => void;
    setInstalling: (b: boolean) => void;
}

// runInstall is the Download & Install flow: show the status line, download/verify/
// relaunch via `install`, and on failure clear the status and show the error instead.
export async function runInstall(
    info: UpdateInfoLike,
    install: (downloadUrl: string, checksumHex: string) => Promise<void>,
    cb: InstallCallbacks,
): Promise<void> {
    cb.setError('');
    cb.setStatus(INSTALL_STATUS);
    cb.setInstalling(true);
    try {
        await install(info.downloadUrl, info.checksumHex);
    } catch (e: any) {
        cb.setStatus('');
        cb.setError(String(e));
    } finally {
        cb.setInstalling(false);
    }
}
