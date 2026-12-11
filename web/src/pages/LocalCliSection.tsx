import { type FormEvent, useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { problemText } from '../lib/messages.ts';
import type { LocalCli, Provider, StoredKey } from '../lib/model.ts';

/**
 * The desktop app's AI CLIs on this computer. The user installs a CLI and signs in to it in the CLI's
 * own window; the app only asks the CLI whether it is signed in, and runs it when a job starts.
 */
export function LocalCliSection({
  providers,
  keys,
  onChanged,
}: {
  providers: Provider[];
  keys: StoredKey[];
  onChanged: () => Promise<void>;
}) {
  const [clis, setClis] = useState<LocalCli[] | null>(null);
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState('');

  const check = useCallback(async () => {
    setChecking(true);
    try {
      setClis(await api.localClis());
      setError('');
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setChecking(false);
    }
  }, []);

  useEffect(() => {
    void check();
  }, [check]);

  return (
    <section className="card">
      <h2>로컬 AI CLI</h2>
      <p className="muted">
        이 PC에 설치한 AI CLI(Claude Code, Codex CLI, Antigravity CLI)를 내 구독으로 로그인해 두면, 노트와 강의계획서
        읽기를 API 키 대신 그 CLI로 실행할 수 있습니다. 로그인은 CLI의 창에서 직접 하고, Mentora는 로그인 정보를 읽거나
        저장하지 않습니다. 작업마다 CLI를 한 번 실행하며, 사용량은 내 플랜에서 나갑니다. CLI에는 작업 폴더의 그림 읽기만
        허용하고 명령 실행, 웹, MCP는 끕니다.
      </p>
      {error && <p className="error">{error}</p>}
      {clis === null ? (
        <p className="muted">확인하는 중…</p>
      ) : (
        providers.map((provider) => (
          <CliForm
            key={provider.name}
            provider={provider}
            cli={clis.find((c) => c.name === provider.name)}
            stored={keys.find((k) => k.provider === provider.name)}
            onChanged={onChanged}
          />
        ))
      )}
      <div className="actions">
        <button type="button" className="button" disabled={checking} onClick={() => void check()}>
          {checking ? '확인하는 중…' : '다시 확인'}
        </button>
      </div>
    </section>
  );
}

function loginText(cli: LocalCli): string {
  switch (cli.login.state) {
    case 'signed_in':
      if (cli.login.method === 'subscription') return '로그인됨 (구독)';
      if (cli.login.method === 'api_key') return '로그인됨 (API 키)';
      return '로그인됨';
    case 'signed_out':
      return '로그인 필요';
    default:
      return '로그인 상태를 확인하지 못함';
  }
}

function CliForm({
  provider,
  cli,
  stored,
  onChanged,
}: {
  provider: Provider;
  cli: LocalCli | undefined;
  stored: StoredKey | undefined;
  onChanged: () => Promise<void>;
}) {
  const [model, setModel] = useState(stored && stored.model !== provider.default_model ? stored.model : '');
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);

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
    }
  };

  const save = (event: FormEvent) => {
    event.preventDefault();
    return act(async () => {
      await api.saveKey(provider.name, '', model);
      await onChanged();
    });
  };

  const turnOff = () =>
    act(async () => {
      await api.deleteKey(provider.name);
      await onChanged();
    });

  const login = () =>
    act(async () => {
      const { opened } = await api.openCliLogin(provider.name);
      setNotice(
        opened
          ? '새 창에서 로그인을 마친 뒤 창을 닫고 "다시 확인"을 누르세요.'
          : `터미널에서 ${cli?.login_command ?? ''} 를 실행해 로그인한 뒤 "다시 확인"을 누르세요.`,
      );
    });

  const installed = cli?.installed ?? false;
  return (
    <form className="key-form" onSubmit={save}>
      <h3>{provider.label}</h3>
      <p className="muted">
        {installed
          ? `설치됨${cli?.version ? ` · ${cli.version}` : ''} · ${cli ? loginText(cli) : ''}`
          : '설치되어 있지 않음 (찾지 못함)'}
        {stored ? ' · Mentora에서 켜짐' : ''}
      </p>
      {installed && cli?.login.state !== 'signed_in' && (
        <p className="muted">
          로그인 창을 열거나, 터미널에서 <code>{cli?.login_command}</code> 를 실행해 내 계정으로 로그인하세요.
        </p>
      )}
      <label className="field">
        <span>모델 (비우면 CLI 기본 모델)</span>
        <input
          name={`model-${provider.name}`}
          placeholder="CLI 기본 모델"
          autoComplete="off"
          spellCheck={false}
          value={model}
          onChange={(e) => setModel(e.target.value)}
        />
      </label>
      {notice && <p className="notice">{notice}</p>}
      {error && <p className="error">{error}</p>}
      <div className="actions">
        {(installed || stored) && (
          <button type="submit" className="button button-primary" disabled={busy}>
            {stored ? '모델 바꾸기' : 'Mentora에서 쓰기'}
          </button>
        )}
        {installed && (
          <button type="button" className="button" disabled={busy} onClick={() => void login()}>
            로그인 창 열기
          </button>
        )}
        {stored && (
          <button type="button" className="button button-danger" disabled={busy} onClick={() => void turnOff()}>
            끄기
          </button>
        )}
      </div>
    </form>
  );
}
