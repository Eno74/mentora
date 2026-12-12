import { type FormEvent, useEffect, useRef, useState } from 'react';
import { ApiError, api } from '../lib/api.ts';
import {
  CUSTOM,
  filterModels,
  hostOf,
  initialModel,
  keyPages,
  keyStatus,
  keyStepProblems,
  serviceName,
} from '../lib/llmApi.ts';
import { Menu } from '../lib/Menu.tsx';
import { dateTime, problemText } from '../lib/messages.ts';
import type { ModelList, Provider, StoredKey } from '../lib/model.ts';

/** What the dialog is opened for: a new service, or another key or model for a stored one. */
type Opened = { mode: 'add' } | { mode: 'key' | 'model'; provider: string };

/**
 * The LLM APIs the user's work runs on: one row per stored key (service, the key's last four characters, the model,
 * its state), and the dialog that adds one.
 */
export function LlmApiSection({
  providers,
  keys,
  desktop,
  onChanged,
}: {
  /** The API providers the server knows (not the local CLIs). */
  providers: Provider[];
  keys: StoredKey[] | null;
  desktop: boolean;
  onChanged: () => Promise<void>;
}) {
  const [opened, setOpened] = useState<Opened | null>(null);
  const [error, setError] = useState('');
  // In the order of the services, as the dialog lists them.
  const rows = providers.flatMap((provider) => {
    const key = keys?.find((k) => k.provider === provider.name);
    return key ? [{ key, provider }] : [];
  });

  const remove = async (provider: Provider) => {
    if (
      !window.confirm(`${serviceName(provider)} 키를 지울까요? 이 키로 하던 작업은 다른 키를 고르기 전까지 멈춥니다.`)
    )
      return;
    try {
      await api.deleteKey(provider.name);
      setError('');
      await onChanged();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  return (
    <section className="card" aria-labelledby="llm-api-title">
      <div className="title-row">
        <h2 id="llm-api-title">LLM API</h2>
        <button type="button" className="button button-primary" onClick={() => setOpened({ mode: 'add' })}>
          LLM API 넣기
        </button>
      </div>
      <p className="muted">
        노트·대화·녹취 정리는 여기 넣은 내 키로 서비스를 부릅니다. 키는{' '}
        {desktop ? 'Windows 자격 증명 관리자에' : '암호화해'} 저장하고, 저장한 뒤에는 끝 4자리만 보여 줍니다.
      </p>
      {error && <p className="error">{error}</p>}
      {keys === null ? (
        <p className="muted">불러오는 중…</p>
      ) : rows.length === 0 ? (
        <p className="notice">아직 넣은 LLM API가 없습니다. 'LLM API 넣기'로 서비스와 키를 넣고 모델을 고르세요.</p>
      ) : (
        <ul className="list key-list">
          {rows.map(({ key, provider }) => (
            <KeyRow
              key={key.provider}
              stored={key}
              provider={provider}
              onModel={() => setOpened({ mode: 'model', provider: provider.name })}
              onKey={() => setOpened({ mode: 'key', provider: provider.name })}
              onRemove={() => void remove(provider)}
            />
          ))}
        </ul>
      )}
      {opened && (
        <LlmApiDialog
          opened={opened}
          providers={providers}
          keys={keys ?? []}
          onSaved={onChanged}
          onClose={() => setOpened(null)}
        />
      )}
    </section>
  );
}

function KeyRow({
  stored,
  provider,
  onModel,
  onKey,
  onRemove,
}: {
  stored: StoredKey;
  provider: Provider;
  onModel: () => void;
  onKey: () => void;
  onRemove: () => void;
}) {
  const status = keyStatus(stored);
  const name = serviceName(provider);
  return (
    <li className="row key-row">
      <span className="key-mark" aria-hidden="true">
        {provider.label.slice(0, 1)}
      </span>
      <span className="key-main">
        <span className="row-title">
          {name} <span className={`badge badge-${status.tone}`}>{status.label}</span>
        </span>
        <span className="muted">
          키 ••••{stored.last4} · 모델 <code className="model-id">{stored.model}</code>
          {stored.base_url ? ` · ${hostOf(stored.base_url)}` : ''}
        </span>
        <span className="muted">
          {stored.checked_at > 0 ? `마지막 확인 ${dateTime(stored.checked_at)}` : `저장 ${dateTime(stored.updated_at)}`}
        </span>
        {status.hint && <span className={`key-hint key-hint-${status.tone}`}>{status.hint}</span>}
      </span>
      <Menu
        label={`${name} 메뉴`}
        items={[
          { label: '모델 바꾸기', onSelect: onModel },
          { label: '키 바꾸기', onSelect: onKey },
          { label: '삭제', onSelect: onRemove, danger: true },
        ]}
      />
    </li>
  );
}

const STEPS = ['서비스', '키', '모델'] as const;

/**
 * Adding an LLM API in three steps: the service, its key (and address), a model from the list the service gives for
 * that key. Opened for a stored key, it starts at the key (another key) or the model (another model, listed with the
 * stored key). On a phone it is a sheet from the bottom.
 */
function LlmApiDialog({
  opened,
  providers,
  keys,
  onSaved,
  onClose,
}: {
  opened: Opened;
  providers: Provider[];
  keys: StoredKey[];
  onSaved: () => Promise<void>;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const preset = opened.mode === 'add' ? undefined : providers.find((p) => p.name === opened.provider);
  const [provider, setProvider] = useState<Provider | undefined>(preset);
  const [step, setStep] = useState<1 | 2 | 3>(opened.mode === 'add' ? 1 : opened.mode === 'key' ? 2 : 3);
  const stored = keys.find((k) => k.provider === provider?.name);
  const [key, setKey] = useState('');
  const [baseUrl, setBaseUrl] = useState(stored?.base_url ?? '');
  const [list, setList] = useState<ModelList | null>(null);
  const [listNote, setListNote] = useState('');
  const [model, setModel] = useState('');
  const [manual, setManual] = useState(false);
  const [query, setQuery] = useState('');
  const changingModel = opened.mode === 'model';
  const [busy, setBusy] = useState(changingModel);
  const [error, setError] = useState('');

  useEffect(() => {
    dialog.current?.showModal();
  }, []);

  // Another model for a stored key: the list comes from the stored key.
  // biome-ignore lint/correctness/useExhaustiveDependencies: once, for the key the dialog was opened for
  useEffect(() => {
    if (changingModel) void loadModels('', undefined);
  }, []);

  const custom = provider?.name === CUSTOM;

  async function loadModels(withKey: string, address: string | undefined) {
    if (!provider) return;
    setBusy(true);
    setError('');
    setListNote('');
    try {
      const loaded = await api.models(provider.name, withKey, address);
      setList(loaded);
      setModel(initialModel(loaded, stored?.model));
      setManual(loaded.models.length === 0);
      if (loaded.models.length === 0) setListNote('서비스가 보여 준 모델이 없습니다. 모델 ID를 직접 입력하세요.');
      setQuery('');
      setStep(3);
    } catch (failure) {
      const code = failure instanceof ApiError ? failure.code : '';
      if (keyStepProblems[code] && !changingModel) {
        setError(problemText(failure));
        setStep(2);
      } else {
        // No list: the model is typed in.
        setList(null);
        setModel(stored?.model ?? provider.default_model);
        setManual(true);
        setListNote(problemText(failure));
        setStep(3);
      }
    } finally {
      setBusy(false);
    }
  }

  const choose = (next: Provider) => {
    setProvider(next);
    setKey('');
    setBaseUrl(keys.find((k) => k.provider === next.name)?.base_url ?? '');
    setList(null);
    setError('');
    setStep(2);
  };

  const submitKey = (event: FormEvent) => {
    event.preventDefault();
    void loadModels(key, custom ? baseUrl : undefined);
  };

  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!provider) return;
    setBusy(true);
    setError('');
    try {
      await api.saveKey(
        provider.name,
        changingModel ? '' : key,
        model.trim(),
        custom && !changingModel ? baseUrl : undefined,
      );
      // The key leaves the page's memory as soon as the server has it.
      setKey('');
      await onSaved();
      dialog.current?.close();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  const title =
    opened.mode === 'add'
      ? 'LLM API 넣기'
      : `${opened.mode === 'key' ? '키 바꾸기' : '모델 바꾸기'} · ${provider ? serviceName(provider) : ''}`;
  const shown = list ? filterModels(list.models, query) : [];

  return (
    <dialog ref={dialog} className="sheet-dialog llm-dialog" aria-labelledby="llm-dialog-title" onClose={onClose}>
      <div className="add-head">
        <h2 id="llm-dialog-title">{title}</h2>
        <button type="button" className="button button-quiet" onClick={() => dialog.current?.close()}>
          닫기
        </button>
      </div>
      {opened.mode === 'add' && (
        <ol className="steps" aria-label="단계">
          {STEPS.map((label, i) => (
            <li
              key={label}
              aria-current={step === i + 1 ? 'step' : undefined}
              className={step > i + 1 ? 'step-done' : ''}
            >
              <span className="step-number">{i + 1}</span> {label}
            </li>
          ))}
        </ol>
      )}

      {step === 1 && (
        <div className="service-grid">
          {providers.map((p) => {
            const has = keys.some((k) => k.provider === p.name);
            return (
              <button key={p.name} type="button" className="service-option" onClick={() => choose(p)}>
                <span className="key-mark" aria-hidden="true">
                  {p.label.slice(0, 1)}
                </span>
                <span>
                  <span className="row-title">{serviceName(p)}</span>
                  <span className="muted">
                    {has
                      ? '넣은 키가 있습니다. 고르면 새 키로 바꿉니다.'
                      : p.name === CUSTOM
                        ? 'vLLM·Together 같은 OpenAI 호환 서비스의 주소를 직접 넣습니다.'
                        : `추천 모델 ${p.default_model}`}
                  </span>
                </span>
              </button>
            );
          })}
        </div>
      )}

      {step === 2 && provider && (
        <form className="llm-form" onSubmit={submitKey}>
          {custom && (
            <label className="field">
              <span>API 주소</span>
              <input
                type="url"
                name="base-url"
                required
                inputMode="url"
                placeholder="https://api.example.com/v1"
                autoComplete="off"
                spellCheck={false}
                value={baseUrl}
                onChange={(e) => setBaseUrl(e.target.value)}
              />
              <span className="muted help">/chat/completions 앞까지의 주소입니다. https 공개 주소만 됩니다.</span>
            </label>
          )}
          <label className="field">
            <span>{serviceName(provider)} API 키</span>
            <input
              type="password"
              name="api-key"
              required
              autoComplete="off"
              spellCheck={false}
              autoFocus
              value={key}
              onChange={(e) => setKey(e.target.value)}
            />
            {keyPages[provider.name] && (
              <span className="muted help">
                키는{' '}
                <a href={keyPages[provider.name]} target="_blank" rel="noreferrer">
                  {hostOf(keyPages[provider.name])}
                </a>
                에서 만듭니다. 넣은 키로 서비스에 모델 목록을 물어 키가 맞는지 바로 확인합니다.
              </span>
            )}
          </label>
          {error && <p className="error">{error}</p>}
          <div className="actions dialog-actions">
            {opened.mode === 'add' && (
              <button type="button" className="button" onClick={() => setStep(1)} disabled={busy}>
                이전
              </button>
            )}
            <button type="submit" className="button button-primary" disabled={busy || key.trim() === ''}>
              {busy ? '확인하는 중…' : '다음: 모델 고르기'}
            </button>
          </div>
        </form>
      )}

      {step === 3 && provider && (
        <form className="llm-form" onSubmit={save}>
          {busy && list === null && !manual ? (
            <p className="muted">모델 목록을 불러오는 중…</p>
          ) : (
            <>
              {listNote && <p className="notice">{listNote}</p>}
              {list && list.models.length > 0 && !manual && (
                <>
                  {list.models.length > 8 && (
                    <label className="field">
                      <span>모델 찾기</span>
                      <input
                        type="search"
                        name="model-search"
                        placeholder="예: flash, sonnet"
                        value={query}
                        onChange={(e) => setQuery(e.target.value)}
                      />
                    </label>
                  )}
                  <fieldset className="model-list">
                    <legend className="muted">
                      모델 {list.models.length}개 · 고른 모델은 노트·대화·녹취 정리에 씁니다
                    </legend>
                    {shown.map((m) => (
                      <label key={m.id} className="model-option">
                        <input
                          type="radio"
                          name="model"
                          value={m.id}
                          checked={model === m.id}
                          onChange={() => setModel(m.id)}
                        />
                        <span className="model-text">
                          <code className="model-id">{m.id}</code>
                          {m.name && m.name !== m.id && <span className="muted">{m.name}</span>}
                        </span>
                        {m.id === list.recommended && <span className="badge badge-ok">추천</span>}
                        {m.id === stored?.model && changingModel && <span className="badge">지금</span>}
                      </label>
                    ))}
                    {shown.length === 0 && <p className="muted">"{query}"에 맞는 모델이 없습니다.</p>}
                  </fieldset>
                </>
              )}
              {manual ? (
                <label className="field">
                  <span>모델 ID</span>
                  <input
                    name="model-id"
                    required
                    autoComplete="off"
                    spellCheck={false}
                    placeholder={provider.default_model || '예: llama-5-70b'}
                    value={model}
                    onChange={(e) => setModel(e.target.value)}
                  />
                </label>
              ) : (
                <button type="button" className="button button-quiet link-button" onClick={() => setManual(true)}>
                  목록에 없는 모델 직접 입력
                </button>
              )}
              {error && <p className="error">{error}</p>}
              <div className="actions dialog-actions">
                {!changingModel && (
                  <button type="button" className="button" onClick={() => setStep(2)} disabled={busy}>
                    이전
                  </button>
                )}
                <button type="submit" className="button button-primary" disabled={busy || model.trim() === ''}>
                  {busy ? '저장하는 중…' : '저장'}
                </button>
              </div>
            </>
          )}
        </form>
      )}
    </dialog>
  );
}
