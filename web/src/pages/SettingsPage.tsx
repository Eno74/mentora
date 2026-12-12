import { type FormEvent, useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { MemorySection } from '../lib/Memory.tsx';
import { dateTime, problemText } from '../lib/messages.ts';
import type { Config, Provider, StoredKey, WidgetToken } from '../lib/model.ts';
import { DriveSection } from './DriveSection.tsx';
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
      <section className="card">
        <h2>LLM API 키</h2>
        <p className="muted">
          {config.desktop
            ? '요약은 여기 저장한 내 키로 이 PC에서 제공자를 바로 호출합니다. 키는 Windows 자격 증명 관리자에 저장하고, 저장한 뒤에는 끝 4자리만 보여 줍니다.'
            : '요약은 여기 저장한 내 키로 제공자를 호출합니다. 키는 암호화해 저장하고, 저장한 뒤에는 끝 4자리만 보여 줍니다.'}{' '}
          다시 꺼내 볼 수 없으니 바꾸려면 새 키를 저장하세요.
        </p>
        {keys === null ? (
          <p className="muted">불러오는 중…</p>
        ) : (
          apiProviders.map((provider) => (
            <KeyForm
              key={provider.name}
              provider={provider}
              stored={keys.find((k) => k.provider === provider.name)}
              onChanged={refresh}
            />
          ))
        )}
      </section>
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

function KeyForm({
  provider,
  stored,
  onChanged,
}: {
  provider: Provider;
  stored: StoredKey | undefined;
  onChanged: () => Promise<void>;
}) {
  const [key, setKey] = useState('');
  const [model, setModel] = useState(stored?.model ?? '');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      const saved = await api.saveKey(provider.name, key, model);
      // The key leaves the page's memory as soon as the server has it.
      setKey('');
      setModel(saved.model);
      await onChanged();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!window.confirm(`${provider.label} 키를 지울까요?`)) return;
    try {
      await api.deleteKey(provider.name);
      await onChanged();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  return (
    <form className="key-form" onSubmit={save}>
      <h3>{provider.label}</h3>
      <p className="muted">
        {stored
          ? `저장됨 · 끝 4자리 ${stored.last4} · 모델 ${stored.model} · ${dateTime(stored.updated_at)}`
          : '저장된 키 없음'}
      </p>
      <label className="field">
        <span>{stored ? '새 키로 바꾸기' : 'API 키'}</span>
        <input
          type="password"
          name={`key-${provider.name}`}
          required
          autoComplete="off"
          spellCheck={false}
          value={key}
          onChange={(e) => setKey(e.target.value)}
        />
      </label>
      <label className="field">
        <span>모델 ID</span>
        <input
          name={`model-${provider.name}`}
          placeholder={provider.default_model}
          autoComplete="off"
          spellCheck={false}
          value={model}
          onChange={(e) => setModel(e.target.value)}
        />
      </label>
      {error && <p className="error">{error}</p>}
      <div className="actions">
        <button type="submit" className="button button-primary" disabled={busy}>
          {stored ? '키 바꾸기' : '키 저장'}
        </button>
        {stored && (
          <button type="button" className="button button-danger" onClick={remove}>
            키 지우기
          </button>
        )}
      </div>
    </form>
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
