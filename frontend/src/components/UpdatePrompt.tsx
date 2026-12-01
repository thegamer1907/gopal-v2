import {useEffect, useState} from 'react';
import {Download} from 'lucide-react';
import {CheckForUpdate, DownloadAndInstallUpdate} from '../../wailsjs/go/main/App';
import {updater} from '../../wailsjs/go/models';
import {makeLaunchCheck, runInstall} from '@/lib/updatePrompt';
import {Button} from '@/components/ui/button';
import {
    AlertDialog,
    AlertDialogContent,
    AlertDialogDescription,
    AlertDialogFooter,
    AlertDialogHeader,
    AlertDialogTitle,
} from '@/components/ui/alert-dialog';

// Launch update prompt (issue #6): once per app launch, silently run the same check as
// Settings → Updates. Only when a newer release exists, show its version and notes with
// Download & Install (the Settings install flow) and Remind me later (just closes; nothing
// stored, so it shows again next launch). Up to date / offline / errors show nothing.
// Module-level so the check runs once even though StrictMode mounts effects twice.
const launchCheck = makeLaunchCheck(() => CheckForUpdate());

export function UpdatePrompt() {
    const [info, setInfo] = useState<updater.Info | null>(null);
    const [open, setOpen] = useState(false);
    const [installing, setInstalling] = useState(false);
    const [status, setStatus] = useState('');
    const [error, setError] = useState('');

    useEffect(() => {
        let alive = true;
        launchCheck().then((found) => {
            if (alive && found) {
                setInfo(found);
                setOpen(true);
            }
        });
        return () => {
            alive = false;
        };
    }, []);

    if (!info) return null;

    return (
        <AlertDialog open={open} onOpenChange={(o) => !installing && setOpen(o)}>
            <AlertDialogContent data-testid="update-prompt">
                <AlertDialogHeader>
                    <AlertDialogTitle>Update available: {info.latestVersion}</AlertDialogTitle>
                    <AlertDialogDescription>
                        A new version of the app is ready to install (you have {info.currentVersion}).
                    </AlertDialogDescription>
                </AlertDialogHeader>
                {info.releaseNotes && (
                    <p
                        data-testid="update-prompt-notes"
                        className="max-h-60 overflow-y-auto whitespace-pre-line rounded-md border bg-muted/40 p-3 text-sm text-muted-foreground"
                    >
                        {info.releaseNotes}
                    </p>
                )}
                {status && <p className="text-sm text-emerald-600">{status}</p>}
                {error && <p className="text-sm text-destructive">{error}</p>}
                <AlertDialogFooter>
                    <Button variant="outline" disabled={installing} onClick={() => setOpen(false)}>
                        Remind me later
                    </Button>
                    <Button
                        disabled={installing}
                        onClick={() => runInstall(info, DownloadAndInstallUpdate, {setStatus, setError, setInstalling})}
                    >
                        <Download className="size-4"/>
                        {installing ? 'Installing…' : 'Download & Install'}
                    </Button>
                </AlertDialogFooter>
            </AlertDialogContent>
        </AlertDialog>
    );
}
