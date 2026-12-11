import { useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { dateTime, driveOutcomeText, driveProblemText, problemText } from '../lib/messages.ts';
import type { DriveStatus } from '../lib/model.ts';

/** How often the status is read while a sign-in or a sync is under way. */
const POLL_MS = 1500;

/**
 * The desktop app's optional Google Drive copy. Signing in happens in the system browser; the app
 * sees only that it is connected. The app can reach only the files it made itself (drive.file).
 */
export function DriveSection() {
  const [status, setStatus] = useState<DriveStatus | null>(null);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);

  const refresh = useCallback(async () => {
    try {
      setStatus(await api.driveStatus());
    } catch (failure) {
      setError(problemText(failure));
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const waiting = status !== null && (status.connecting || status.syncing);
  useEffect(() => {
    if (!waiting) return;
    const timer = window.setInterval(() => void refresh(), POLL_MS);
    return () => window.clearInterval(timer);
  }, [waiting, refresh]);

  const act = async (action: () => Promise<void>) => {
    setBusy(true);
    setError('');
    setNotice('');
    try {
      await action();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
      await refresh();
    }
  };

  const connect = () =>
    act(async () => {
      const { auth_url } = await api.connectDrive();
      // The app opens this in the system browser; Google refuses sign-in inside an app's own window.
      window.open(auth_url, '_blank', 'noopener');
    });

  const sync = () =>
    act(async () => {
      setStatus(await api.syncDrive());
    });

  const disconnect = () => {
    if (!window.confirm('Google 드라이브 연결을 끊을까요? 드라이브에 올린 파일은 그대로 남습니다.')) return;
    return act(async () => {
      const { revoked } = await api.disconnectDrive();
      if (!revoked) {
        setNotice(
          '연결은 끊었지만 Google에 알리지 못했습니다. myaccount.google.com/permissions 에서 Mentora를 직접 삭제할 수 있습니다.',
        );
      }
    });
  };

  return (
    <section className="card">
      <h2>Google 드라이브</h2>
      <p className="muted">
        연결하면 과목, 자료, 노트를 내 드라이브의 Mentora 폴더에 올리고, 다른 PC에서 받아올 수 있습니다. 앱은 자기가
        만든 파일에만 접근합니다. API 키는 올리지 않습니다.
      </p>
      {status === null ? (
        <p className="muted">불러오는 중…</p>
      ) : !status.configured ? (
        <p className="muted">이 앱 빌드에는 Google 드라이브 연결이 설정되어 있지 않습니다.</p>
      ) : (
        <>
          <p>
            {status.connected ? '연결됨' : '연결 안 됨'}
            {status.synced_at ? ` · 마지막 동기화 ${dateTime(status.synced_at)}` : ''}
          </p>
          {status.connecting && <p className="muted">브라우저에서 Google 계정을 고르고 드라이브 접근을 허용하세요.</p>}
          {status.syncing && <p className="muted">동기화하는 중…</p>}
          {!waiting && status.outcome && <p className="muted">{driveOutcomeText(status.outcome)}</p>}
          {!waiting && status.problem && <p className="error">{driveProblemText(status.problem)}</p>}
          {notice && <p className="notice">{notice}</p>}
          {error && <p className="error">{error}</p>}
          <div className="actions">
            {status.connected ? (
              <>
                <button type="button" className="button button-primary" disabled={busy || waiting} onClick={sync}>
                  지금 동기화
                </button>
                <button type="button" className="button button-danger" disabled={busy || waiting} onClick={disconnect}>
                  연결 끊기
                </button>
              </>
            ) : (
              <button type="button" className="button button-primary" disabled={busy} onClick={connect}>
                {status.connecting ? '다시 연결' : 'Google 드라이브 연결'}
              </button>
            )}
          </div>
        </>
      )}
    </section>
  );
}
