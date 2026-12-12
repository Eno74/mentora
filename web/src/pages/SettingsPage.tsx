import { type FormEvent, useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { MemorySection } from '../lib/Memory.tsx';
import { dateTime, problemText } from '../lib/messages.ts';
import type { Config, StoredKey, WidgetToken } from '../lib/model.ts';
import { DriveSection } from './DriveSection.tsx';
import { LlmApiSection } from './LlmApiSection.tsx';
import { LmsSection } from './LmsSection.tsx';
import { LocalCliSection } from './LocalCliSection.tsx';

export function SettingsPage({ config }: { config: Config }) {
  const [keys, setKeys] = useState<StoredKey[] | null>(null);
  const [tokens, setTokens] = useState<WidgetToken[] | null>(null);
  const [error, setError] = useState('');

  const refresh = useCallback(async () => {
    try {
      // The desktop app has no widget tokens: nothing outside the PC can reach it.
      const [keyList, tokenList] = await Promise.all([api.keys(), config.desktop ? [] : api.tokens()]);
      setKeys(keyList);
      setTokens(tokenList);
      setError('');
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [config.desktop]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const apiProviders = config.providers.filter((p) => !p.local);
  const localProviders = config.providers.filter((p) => p.local);
  return (
    <>
      <h1>설정</h1>
      {error && <p className="error">{error}</p>}
      <LlmApiSection providers={apiProviders} keys={keys} desktop={config.desktop} onChanged={refresh} />
      <MemorySection />
      {config.desktop && localProviders.length > 0 && keys !== null && (
        <LocalCliSection providers={localProviders} keys={keys} onChanged={refresh} />
      )}
      {!config.desktop && keys !== null && <LmsSection config={config} keys={keys} />}
      {config.desktop && <DriveSection />}
      {!config.desktop && (
        <section className="card">
          <h2>위젯 토큰</h2>
          <p className="muted">
            대시보드 같은 다른 프로그램이 내 최근 노트 제목을 읽어 갈 때 쓰는 토큰입니다. 읽기만 되고, 노트 본문이나
            키에는 닿지 않습니다.
          </p>
          {tokens === null ? <p className="muted">불러오는 중…</p> : <Tokens tokens={tokens} onChanged={refresh} />}
        </section>
      )}
    </>
  );
}

function Tokens({ tokens, onChanged }: { tokens: WidgetToken[]; onChanged: () => Promise<void> }) {
  const [name, setName] = useState('');
  const [created, setCreated] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const create = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      const token = await api.createToken(name);
      setCreated(token.token ?? '');
      setName('');
      await onChanged();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (token: WidgetToken) => {
    if (!window.confirm(`토큰 "${token.name}"을(를) 폐기할까요? 이 토큰을 쓰던 곳은 더 읽을 수 없게 됩니다.`)) return;
    try {
      await api.deleteToken(token.id);
      await onChanged();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  return (
    <>
      {created && (
        <div className="notice">
          <p>새 토큰입니다. 지금만 볼 수 있으니 바로 복사해 두세요.</p>
          <code className="secret">{created}</code>
        </div>
      )}
      <ul className="list">
        {tokens.map((token) => (
          <li key={token.id} className="row">
            <span>
              <span className="row-title">{token.name}</span>
              <span className="muted">
                끝 4자리 {token.last4} · 만든 날 {dateTime(token.created_at)} ·{' '}
                {token.last_used_at ? `마지막 사용 ${dateTime(token.last_used_at)}` : '아직 쓰지 않음'}
              </span>
            </span>
            <button type="button" className="button button-danger" onClick={() => revoke(token)}>
              폐기
            </button>
          </li>
        ))}
      </ul>
      <form className="inline-form" onSubmit={create}>
        <label className="field">
          <span>새 토큰 이름</span>
          <input name="token-name" required maxLength={60} value={name} onChange={(e) => setName(e.target.value)} />
        </label>
        <button type="submit" className="button" disabled={busy}>
          토큰 만들기
        </button>
      </form>
      {error && <p className="error">{error}</p>}
    </>
  );
}
