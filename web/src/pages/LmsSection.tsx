import { type FormEvent, type ReactNode, useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { knownSchools, lmsCounts, lmsHealth, lmsHost, scheduleText, weekdays, whenText } from '../lib/lms.ts';
import { Menu, type MenuItem } from '../lib/Menu.tsx';
import { dateTime, lmsProblemText, lmsReasonText, modelText, problemText } from '../lib/messages.ts';
import {
  type Config,
  type Course,
  type LmsAccount,
  type LmsCourse,
  type LmsItem,
  type LmsStatus,
  type Material,
  paged,
  type StoredKey,
} from '../lib/model.ts';
import { Dialog } from '../lib/popup.tsx';
import { LmsSyncLog } from './LmsSyncLog.tsx';

/** How often the status is read while a read or a learning run is under way. */
const POLL_MS = 1500;

const kindLabels: Record<string, string> = {
  ilos: 'ILOS·ASTRA (자이닉스 e-Class)',
  canvas: 'Canvas',
  recipe: 'AI가 배운 읽는 방법',
};

const deadlineKinds: Record<string, string> = { assignment: '과제', exam: '시험', quiz: '퀴즈', other: '일정' };

/**
 * Runs an LMS action and takes the status it returns. A failure goes to `onError` (the section's line by default, a
 * dialog's own when it runs from one); the result says whether the action went through.
 */
type Act = (action: () => Promise<LmsStatus | undefined>, onError?: (text: string) => void) => Promise<boolean>;

/** The popup open over the section. */
type Opened = 'connect' | 'courses' | 'schedule' | 'login';

/**
 * The connection to the student's school LMS. Not connected, it is one button that opens the steps of connecting;
 * connected, a card of its state (signed in or not, the last and the next sync, what came in) with the sync button,
 * and a ⋯ menu for the rest. The server signs in once, keeps the session (and the account only when asked to)
 * encrypted, reads without writing anything, and takes files into courses.
 */
export function LmsSection({ config, keys }: { config: Config; keys: StoredKey[] }) {
  const [status, setStatus] = useState<LmsStatus | null>(null);
  const [courses, setCourses] = useState<Course[]>([]);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [opened, setOpened] = useState<Opened | null>(null);

  const refresh = useCallback(async () => {
    try {
      const [st, list] = await Promise.all([api.lms(), api.courses()]);
      setStatus(st);
      setCourses(list);
    } catch (failure) {
      setError(problemText(failure));
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const working = status !== null && status.busy !== '';
  useEffect(() => {
    if (!working) return;
    const timer = window.setInterval(() => void refresh(), POLL_MS);
    return () => window.clearInterval(timer);
  }, [working, refresh]);

  const act: Act = async (action, onError = setError) => {
    setBusy(true);
    onError('');
    let ok = false;
    try {
      const next = await action();
      if (next) setStatus(next);
      ok = true;
    } catch (failure) {
      onError(problemText(failure));
    } finally {
      setBusy(false);
      await refresh();
    }
    return ok;
  };

  const connectable = status?.available === true && !status.connected;
  const close = () => setOpened(null);

  return (
    <section className="card" aria-labelledby="lms-title">
      <div className="title-row">
        <h2 id="lms-title">학교 LMS</h2>
        {connectable && (
          <button type="button" className="button button-primary" onClick={() => setOpened('connect')}>
            학교 LMS 연결
          </button>
        )}
      </div>
      <p className="muted">
        학교 LMS(e-Class 등)의 강의 자료를 과목별로 가져오고, 과제·시험 마감과 공지를 알려 줍니다. LMS에서는 읽기만 하고
        글쓰기·제출·삭제·출석 기록은 하지 않습니다.
      </p>
      {error && <p className="error">{error}</p>}
      {status === null ? (
        <p className="muted">불러오는 중…</p>
      ) : !status.available ? (
        <p className="muted">이 서버에서는 학교 LMS 연결을 쓸 수 없습니다.</p>
      ) : !status.connected ? (
        opened !== 'connect' && (
          <>
            <p className="notice">
              아직 연결한 학교가 없습니다. '학교 LMS 연결'에서 학교를 고르고 학교 계정으로 로그인한 뒤, 가져올 과목과
              자동 동기화 일정을 정하세요.
            </p>
            <PrivacyNote />
          </>
        )
      ) : (
        <Connected status={status} config={config} keys={keys} disabled={busy} act={act} onOpen={setOpened} />
      )}

      {opened === 'connect' && status !== null && (
        <ConnectDialog status={status} courses={courses} disabled={busy} act={act} onClose={close} />
      )}
      {opened === 'courses' && status?.connected && (
        <ActionDialog title="과목 고르기" act={act} onClose={close}>
          {(dialogAct) => (
            <CourseChoices
              status={status}
              courses={courses}
              disabled={busy || working}
              act={dialogAct}
              doneLabel="저장"
              onDone={close}
            />
          )}
        </ActionDialog>
      )}
      {opened === 'schedule' && status?.connected && (
        <ActionDialog title="자동 동기화 일정" act={act} onClose={close}>
          {(dialogAct) => (
            <ScheduleForm status={status} disabled={busy} act={dialogAct} doneLabel="저장" onDone={close} />
          )}
        </ActionDialog>
      )}
      {opened === 'login' && status?.connected && (
        <ActionDialog title={status.signed_in ? '자동 다시 로그인' : '다시 로그인'} act={act} onClose={close}>
          {(dialogAct) => <LoginForm status={status} disabled={busy || working} act={dialogAct} onDone={close} />}
        </ActionDialog>
      )}
    </section>
  );
}

/** A dialog of the connected LMS's settings that shows the failure of its own action inside it. */
function ActionDialog({
  title,
  act,
  onClose,
  children,
}: {
  title: string;
  act: Act;
  onClose: () => void;
  children: (act: Act) => ReactNode;
}) {
  const [error, setError] = useState('');
  return (
    <Dialog title={title} className="sheet-dialog lms-dialog" onClose={onClose}>
      {children((action) => act(action, setError))}
      {error && <p className="error">{error}</p>}
    </Dialog>
  );
}

/** What is kept, and how to remove it: shown where the account is typed. */
function PrivacyNote() {
  return (
    <details className="muted">
      <summary>무엇을 저장하나요?</summary>
      <ul>
        <li>
          학교 아이디·비밀번호는 Mentora 서버가 학교 LMS에 로그인할 때 한 번만 쓰고 버립니다. 로그에도, AI에게도 넘기지
          않습니다.
        </li>
        <li>
          저장하는 것은 로그인 뒤 학교가 준 세션(쿠키)뿐이며, 사용자마다 다른 키로 암호화합니다. 세션이 끝나면 다시
          로그인해 달라고 표시합니다.
        </li>
        <li>
          “자동으로 다시 로그인”을 켜면 아이디·비밀번호도 같은 방식으로 암호화해 두고, 세션이 끝났을 때만 씁니다. 끄려면
          다시 로그인하면서 체크를 풀면 됩니다.
        </li>
        <li>가져온 강의 자료·마감·공지는 내 Mentora 계정에만 보입니다.</li>
        <li>
          “연결 해제”를 누르면 세션·저장한 비밀번호·읽는 방법(레시피)을 바로 지웁니다. 이미 가져온 자료는 남습니다.
        </li>
      </ul>
    </details>
  );
}

/** The school account fields, for connecting and for signing in again. */
function AccountFields({ account, onChange }: { account: LmsAccount; onChange: (next: LmsAccount) => void }) {
  return (
    <>
      <label className="field">
        <span>학교 아이디 (학번)</span>
        <input
          required
          name="lms-username"
          value={account.username}
          onChange={(e) => onChange({ ...account, username: e.target.value })}
          autoComplete="off"
          spellCheck={false}
        />
      </label>
      <label className="field">
        <span>비밀번호</span>
        <input
          type="password"
          name="lms-password"
          required
          value={account.password}
          onChange={(e) => onChange({ ...account, password: e.target.value })}
          autoComplete="off"
        />
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={account.remember}
          onChange={(e) => onChange({ ...account, remember: e.target.checked })}
        />
        <span>세션이 끝나면 자동으로 다시 로그인 (아이디·비밀번호를 암호화해 저장)</span>
      </label>
    </>
  );
}

const emptyAccount: LmsAccount = { username: '', password: '', remember: false };

const CONNECT_STEPS = ['학교', '로그인', '과목', '일정'] as const;

/**
 * Connecting in steps: the school (a known one, or its address), the sign-in, then, once the server has read the
 * student's courses, the courses to sync and when. On a phone it is a sheet from the bottom.
 */
function ConnectDialog({
  status,
  courses,
  disabled,
  act,
  onClose,
}: {
  status: LmsStatus;
  courses: Course[];
  disabled: boolean;
  act: Act;
  onClose: () => void;
}) {
  const [step, setStep] = useState<1 | 2 | 3 | 4>(status.connected ? 3 : 1);
  const [name, setName] = useState('');
  const [url, setUrl] = useState('');
  const [kind, setKind] = useState('');
  const [token, setToken] = useState('');
  const [account, setAccount] = useState<LmsAccount>(emptyAccount);
  const [error, setError] = useState('');
  const canvas = kind === 'canvas';
  const needsRecipe = status.kind === 'recipe' && !status.recipe;
  // Typed in and not sent yet; after connecting, what the dialog changes is saved as it goes.
  const dirty = !status.connected && (url !== '' || token !== '' || account.username !== '' || account.password !== '');

  const pick = (school: (typeof knownSchools)[number]) => {
    setName(school.name);
    setUrl(school.url);
    setKind(school.kind);
    setError('');
    setStep(2);
  };

  const submitSchool = (event: FormEvent) => {
    event.preventDefault();
    setError('');
    setStep(2);
  };

  const submitLogin = async (event: FormEvent) => {
    event.preventDefault();
    const sent = { name, url, kind, token: canvas ? token : '', ...(canvas ? emptyAccount : account) };
    // The password and the token leave the page's memory as soon as they are sent.
    setToken('');
    setAccount({ ...account, password: '' });
    if (await act(() => api.connectLms(sent), setError)) setStep(3);
  };

  return (
    <Dialog title="학교 LMS 연결" className="sheet-dialog lms-dialog" dirty={dirty} onClose={onClose}>
      <ol className="steps" aria-label="단계">
        {CONNECT_STEPS.map((label, i) => (
          <li
            key={label}
            aria-current={step === i + 1 ? 'step' : undefined}
            className={step > i + 1 ? 'step-done' : ''}
          >
            <span className="step-number">{i + 1}</span> {label}
          </li>
        ))}
      </ol>

      {step === 1 && (
        <form className="lms-form" onSubmit={submitSchool}>
          <div className="service-grid">
            {knownSchools.map((school) => (
              <button key={school.url} type="button" className="service-option" onClick={() => pick(school)}>
                <span className="key-mark" aria-hidden="true">
                  {school.name.slice(0, 1)}
                </span>
                <span>
                  <span className="row-title">{school.name}</span>
                  <span className="muted">{lmsHost(school.url)} · 확인된 학교</span>
                </span>
              </button>
            ))}
          </div>
          <p className="muted lms-or">목록에 없으면 학교 LMS 주소를 넣으세요.</p>
          <label className="field">
            <span>LMS 주소</span>
            <input
              type="url"
              name="lms-url"
              required
              inputMode="url"
              value={url}
              onChange={(e) => setUrl(e.target.value)}
              placeholder="https://eclass.example.ac.kr"
              autoComplete="off"
              spellCheck={false}
            />
            <span className="muted help">학교 LMS에 로그인하는 화면의 주소를 그대로 붙여 넣어도 됩니다.</span>
          </label>
          <label className="field">
            <span>학교 이름 (보이는 이름, 비워 두면 주소로)</span>
            <input value={name} name="lms-name" onChange={(e) => setName(e.target.value)} autoComplete="off" />
          </label>
          <label className="field">
            <span>LMS 종류</span>
            <select value={kind} onChange={(e) => setKind(e.target.value)}>
              <option value="">주소로 알아내기</option>
              <option value="ilos">ILOS·ASTRA (자이닉스 e-Class)</option>
              <option value="canvas">Canvas</option>
              <option value="other">그 밖의 LMS (AI가 읽는 방법을 배움)</option>
            </select>
          </label>
          <div className="actions dialog-actions">
            <button type="submit" className="button button-primary" disabled={url.trim() === ''}>
              다음: 로그인
            </button>
          </div>
        </form>
      )}

      {step === 2 && (
        <form className="lms-form" onSubmit={submitLogin}>
          <p className="lms-school">
            <span className="row-title">{name || lmsHost(url)}</span>
            <span className="muted">{lmsHost(url)}</span>
          </p>
          {canvas ? (
            <label className="field">
              <span>액세스 토큰 (Canvas 계정 설정 → 새 액세스 토큰)</span>
              <input
                type="password"
                name="lms-token"
                required
                value={token}
                onChange={(e) => setToken(e.target.value)}
                autoComplete="off"
                spellCheck={false}
              />
            </label>
          ) : (
            <AccountFields account={account} onChange={setAccount} />
          )}
          <PrivacyNote />
          {error && <p className="error">{error}</p>}
          <div className="actions dialog-actions">
            <button type="button" className="button" disabled={disabled} onClick={() => setStep(1)}>
              이전
            </button>
            <button type="submit" className="button button-primary" disabled={disabled}>
              {disabled ? '로그인하는 중…' : '연결하고 로그인'}
            </button>
          </div>
        </form>
      )}

      {step === 3 &&
        (status.busy === 'scan' ? (
          <div className="lms-form">
            <ScanProgress status={status} />
            <p className="muted">학교 LMS에서 수강 과목을 읽고 있습니다. 끝나면 가져올 과목을 고릅니다.</p>
          </div>
        ) : needsRecipe ? (
          <div className="lms-form">
            <p className="notice">
              연결했습니다. 이 LMS는 처음 보는 종류라 AI가 읽는 방법을 먼저 배워야 합니다. 창을 닫고 카드 아래 'AI로
              읽는 방법 배우기'에서 시작하세요.
            </p>
            <div className="actions dialog-actions">
              <button type="button" className="button button-primary" onClick={onClose}>
                닫기
              </button>
            </div>
          </div>
        ) : status.courses.length === 0 ? (
          <div className="lms-form">
            <p className={status.problem ? 'error' : 'notice'}>
              {status.problem
                ? lmsProblemText(status.problem)
                : '불러온 과목이 없습니다. 학기가 시작돼 수강 과목이 생기면 다음 동기화에 나타납니다.'}
            </p>
            <div className="actions dialog-actions">
              <button type="button" className="button button-primary" onClick={() => setStep(4)}>
                다음: 일정
              </button>
            </div>
          </div>
        ) : (
          <CourseChoices
            status={status}
            courses={courses}
            disabled={disabled}
            act={(action) => act(action, setError)}
            doneLabel="다음: 일정"
            onDone={() => setStep(4)}
          />
        ))}

      {step === 4 && (
        <ScheduleForm
          status={status}
          disabled={disabled}
          act={(action) => act(action, setError)}
          doneLabel="완료"
          onBack={() => setStep(3)}
          onDone={onClose}
        />
      )}
      {step > 2 && error && <p className="error">{error}</p>}
    </Dialog>
  );
}

/** Signing in again: when the session ended, or to turn the automatic sign-in on or off. */
function LoginForm({
  status,
  disabled,
  act,
  onDone,
}: {
  status: LmsStatus;
  disabled: boolean;
  act: Act;
  onDone: () => void;
}) {
  const [account, setAccount] = useState<LmsAccount>({ ...emptyAccount, remember: status.auto_login });
  if (status.kind === 'canvas') {
    return (
      <p className="notice">액세스 토큰이 더 이상 통하지 않습니다. 연결을 해제한 뒤 새 토큰으로 다시 연결하세요.</p>
    );
  }
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    const sent = account;
    setAccount({ ...account, password: '' });
    if (await act(() => api.lmsLogin(sent))) onDone();
  };
  return (
    <form className="lms-form" onSubmit={submit}>
      <p className="muted">
        {status.signed_in
          ? `자동 다시 로그인이 지금 ${status.auto_login ? '켜져' : '꺼져'} 있습니다. 바꾸려면 학교 계정으로 한 번 더 로그인하면서 아래 체크를 바꾸세요.`
          : '학교 세션이 끝났습니다. 다시 로그인하면 이어서 가져옵니다.'}
      </p>
      <AccountFields account={account} onChange={setAccount} />
      <div className="actions dialog-actions">
        <button type="submit" className="button button-primary" disabled={disabled}>
          {disabled ? '로그인하는 중…' : '로그인'}
        </button>
      </div>
    </form>
  );
}

function progressText(status: LmsStatus): string {
  const count = status.total > 0 ? ` (${status.done}/${status.total})` : '';
  switch (status.busy) {
    case 'scan':
      return `수강 과목과 자료를 불러오는 중…${count}`;
    case 'sync':
      return `새 자료를 가져오는 중…${count}`;
    case 'learn':
      return `AI가 LMS를 둘러보며 읽는 방법을 배우는 중… 라운드${count}`;
  }
  return '';
}

/** A bar of the run under way, with what it is doing. */
function ScanProgress({ status }: { status: LmsStatus }) {
  return (
    <div className="lms-progress" role="status">
      <progress max={status.total || undefined} value={status.total ? status.done : undefined} />
      <span className="muted">{progressText(status)}</span>
    </div>
  );
}

function Connected({
  status,
  config,
  keys,
  disabled,
  act,
  onOpen,
}: {
  status: LmsStatus;
  config: Config;
  keys: StoredKey[];
  disabled: boolean;
  act: Act;
  onOpen: (opened: Opened) => void;
}) {
  const working = status.busy !== '';
  const needsRecipe = status.kind === 'recipe' && !status.recipe;
  const offerLearning =
    status.signed_in && (needsRecipe || status.problem === 'lms_changed' || status.problem === 'lms_no_recipe');
  const canSync = status.signed_in && !needsRecipe;
  const health = lmsHealth(status);
  const counts = lmsCounts(status);

  const disconnect = () => {
    if (
      !window.confirm(
        '학교 LMS 연결을 해제할까요? 로그인 세션, 저장한 비밀번호, 읽는 방법을 바로 지웁니다. 가져온 자료는 그대로 남습니다.',
      )
    )
      return;
    void act(api.disconnectLms);
  };

  const menu: MenuItem[] = [];
  if (status.courses.length > 0) menu.push({ label: '과목 고르기', onSelect: () => onOpen('courses') });
  menu.push({ label: '일정 바꾸기', onSelect: () => onOpen('schedule') });
  if (status.kind !== 'canvas') {
    menu.push({ label: status.signed_in ? '자동 다시 로그인' : '다시 로그인', onSelect: () => onOpen('login') });
  }
  if (canSync && !working) menu.push({ label: '과목 다시 불러오기', onSelect: () => void act(api.lmsScan) });
  menu.push({ label: '연결 해제', onSelect: disconnect, danger: true });

  return (
    <>
      <div className="lms-card">
        <div className="lms-head">
          <span className="key-mark" aria-hidden="true">
            {(status.name ?? '').slice(0, 1)}
          </span>
          <span className="key-main">
            <span className="row-title">
              {status.name} <span className={`badge badge-${health.tone}`}>{health.label}</span>
            </span>
            <span className="muted">
              {lmsHost(status.url)} · {kindLabels[status.kind ?? ''] ?? ''}
            </span>
          </span>
          <Menu label="학교 LMS 메뉴" items={menu} />
        </div>

        <dl className="lms-facts">
          <div>
            <dt>마지막 동기화</dt>
            <dd title={status.synced_at ? dateTime(status.synced_at) : undefined}>
              {status.synced_at ? whenText(status.synced_at) : '아직 없음'}
            </dd>
          </div>
          <div>
            <dt>다음 동기화</dt>
            <dd title={status.next_sync_at ? dateTime(status.next_sync_at) : undefined}>
              {status.next_sync_at ? whenText(status.next_sync_at) : '멈춤'}
              <span className="lms-fact-note">자동 {scheduleText(status)}</span>
            </dd>
          </div>
          <div>
            <dt>가져온 것</dt>
            <dd>
              파일 {counts.files} · 마감 {counts.deadlines} · 공지 {counts.notices}
              <span className="lms-fact-note">동기화하는 과목 {counts.courses}개</span>
            </dd>
          </div>
        </dl>

        {!working && !status.signed_in && (
          <div className="notice lms-alert">
            <span>
              {status.kind === 'canvas'
                ? '액세스 토큰이 더 이상 통하지 않습니다. 연결을 해제한 뒤 새 토큰으로 다시 연결하세요.'
                : '학교 로그인이 끝나 동기화를 멈췄습니다. 다시 로그인하면 이어서 가져옵니다.'}
            </span>
            {status.kind !== 'canvas' && (
              <button type="button" className="button button-primary" onClick={() => onOpen('login')}>
                다시 로그인
              </button>
            )}
          </div>
        )}
        {!working && status.signed_in && status.problem && <p className="error">{lmsProblemText(status.problem)}</p>}
        {!working && status.learned && (
          <p className="notice">
            읽는 방법을 배웠습니다. 과목 {status.learned.courses}개를 찾았고, {status.learned.course} 과목에서 자료{' '}
            {status.learned.files}개를 찾았습니다. 이후 동기화는 AI 없이 이 방법으로 합니다.
          </p>
        )}

        {working ? (
          <div className="lms-run">
            <ScanProgress status={status} />
            <button type="button" className="button" disabled={disabled} onClick={() => act(api.lmsCancel)}>
              취소
            </button>
          </div>
        ) : (
          canSync && (
            <div className="lms-run">
              <button
                type="button"
                className="button button-primary lms-sync"
                disabled={disabled}
                onClick={() => act(api.lmsSync)}
              >
                지금 동기화
              </button>
            </div>
          )
        )}
      </div>

      {offerLearning && !working && (
        <LearnForm status={status} config={config} keys={keys} disabled={disabled} act={act} />
      )}
      {status.deadlines.length > 0 && <Deadlines items={status.deadlines} disabled={disabled} act={act} />}
      {status.captions.length > 0 && <Captions items={status.captions} disabled={disabled} act={act} />}
      {status.notices.length > 0 && (
        <details className="lms-more">
          <summary>최근 공지 {status.notices.length}개</summary>
          <ul className="list">
            {status.notices.map((n) => (
              <li key={n.id} className="row">
                <span>
                  <span className="row-title">{n.title}</span>
                  <span className="muted">
                    {n.course}
                    {n.at ? ` · ${n.at.slice(0, 10)}` : ''}
                  </span>
                </span>
                {n.url && (
                  <a className="button button-quiet" href={n.url} target="_blank" rel="noreferrer">
                    LMS에서 보기
                  </a>
                )}
              </li>
            ))}
          </ul>
        </details>
      )}
      {status.links.length > 0 && (
        <details className="lms-more">
          <summary>가져오지 않은 파일 {status.links.length}개</summary>
          <p className="muted">PDF·한글·PPTX·텍스트가 아니거나 열람만 되는 파일은 LMS 링크로만 남깁니다.</p>
          <ul className="list">
            {status.links.map((f) => (
              <li key={f.id} className="row">
                <span>
                  <span className="row-title">{f.title}</span>
                  <span className="muted">
                    {f.course} · {lmsReasonText(f.reason)}
                  </span>
                </span>
                {f.url && (
                  <a className="button button-quiet" href={f.url} target="_blank" rel="noreferrer">
                    LMS에서 열기
                  </a>
                )}
              </li>
            ))}
          </ul>
        </details>
      )}
      <LmsSyncLog busy={status.busy} />
    </>
  );
}

function LearnForm({
  status,
  config,
  keys,
  disabled,
  act,
}: {
  status: LmsStatus;
  config: Config;
  keys: StoredKey[];
  disabled: boolean;
  act: Act;
}) {
  const [provider, setProvider] = useState(keys[0]?.provider ?? '');

  const submit = (event: FormEvent) => {
    event.preventDefault();
    void act(() => api.lmsLearn(provider));
  };

  return (
    <form className="key-form" onSubmit={submit}>
      <h3>AI로 읽는 방법 배우기</h3>
      <p className="muted">
        고른 AI가 로그인된 LMS를 둘러보고 과목 목록과 자료가 있는 곳, 읽는 방법을 정리합니다. 한 번 배우면 이후 동기화는
        AI 없이 그 방법대로 합니다. AI는 학교 LMS 주소의 페이지를 읽기만 할 수 있고(다른 사이트, 글쓰기·제출· 삭제·수강
        변경은 앱이 막습니다), 둘러본 페이지의 내용은 고른 AI 제공자에게 보내집니다. 사용량이 듭니다.
      </p>
      {status.learning && (
        <p className="muted">
          지난번 시도가 {status.learning.rounds}라운드, 페이지 {status.learning.pages}개까지 읽고 멈췄습니다. 이어서
          합니다. (지금까지 토큰{' '}
          {(status.learning.input_tokens + status.learning.output_tokens).toLocaleString('ko-KR')})
        </p>
      )}
      {keys.length === 0 ? (
        <p className="notice">저장된 API 키나 켠 로컬 AI CLI가 없습니다. 위에서 먼저 설정하세요.</p>
      ) : (
        <div className="inline-form">
          <label className="field">
            <span>AI</span>
            <select value={provider} onChange={(e) => setProvider(e.target.value)}>
              {keys.map((key) => (
                <option key={key.provider} value={key.provider}>
                  {config.providers.find((p) => p.name === key.provider)?.label ?? key.provider} ·{' '}
                  {modelText(key.model)}
                </option>
              ))}
            </select>
          </label>
          <button type="submit" className="button button-primary" disabled={disabled || provider === ''}>
            {status.learning ? '이어서 배우기' : '배우기 시작'}
          </button>
        </div>
      )}
    </form>
  );
}

/** The value of a course's link select: 'auto', 'new' or a Mentora course id. */
function linkValue(c: LmsCourse): string {
  if (c.course_id === -1) return 'new';
  if (c.course_id > 0) return String(c.course_id);
  return 'auto';
}

/** The courses to sync and the Mentora course each goes to; saved, then `onDone`. */
function CourseChoices({
  status,
  courses,
  disabled,
  act,
  doneLabel,
  onDone,
}: {
  status: LmsStatus;
  courses: Course[];
  disabled: boolean;
  act: Act;
  doneLabel: string;
  onDone: () => void;
}) {
  const [choices, setChoices] = useState<Record<string, { selected: boolean; link: string }>>({});
  useEffect(() => {
    setChoices(Object.fromEntries(status.courses.map((c) => [c.id, { selected: c.selected, link: linkValue(c) }])));
  }, [status.courses]);
  const changed = status.courses.some((c) => {
    const choice = choices[c.id];
    return choice !== undefined && (choice.selected !== c.selected || choice.link !== linkValue(c));
  });

  const save = async (event: FormEvent) => {
    event.preventDefault();
    const saved =
      !changed ||
      (await act(() =>
        api.lmsCourses(
          status.courses.map((c) => {
            const choice = choices[c.id] ?? { selected: c.selected, link: linkValue(c) };
            const course_id = choice.link === 'auto' ? 0 : choice.link === 'new' ? -1 : Number(choice.link);
            return { id: c.id, selected: choice.selected, course_id };
          }),
        ),
      ));
    if (saved) onDone();
  };

  return (
    <form className="lms-form" onSubmit={save}>
      <p className="muted">
        고른 과목의 새 자료를 자동 동기화 일정에 가져옵니다. 같은 학수번호나 이름의 Mentora 과목이 있으면 그 과목에
        넣고, 없으면 새 과목을 만듭니다.
      </p>
      <div className="lms-courses">
        {status.courses.map((c) => {
          const choice = choices[c.id] ?? { selected: c.selected, link: linkValue(c) };
          const set = (next: Partial<typeof choice>) => setChoices({ ...choices, [c.id]: { ...choice, ...next } });
          return (
            <div key={c.id} className="lms-course">
              <label className="check">
                <input
                  type="checkbox"
                  checked={choice.selected}
                  disabled={disabled}
                  onChange={(e) => set({ selected: e.target.checked })}
                />
                <span className="lms-course-text">
                  <span className="row-title">{c.name}</span>
                  <span className="muted">
                    {[c.code, c.professor].filter(Boolean).join(' · ')}
                    {c.code || c.professor ? ' · ' : ''}
                    자료 {c.files}개{c.imported > 0 ? ` (가져옴 ${c.imported})` : ''}
                  </span>
                  {c.problem && <span className="error">이 과목은 건너뛰었습니다: {lmsProblemText(c.problem)}</span>}
                </span>
              </label>
              <label className="field">
                <span>넣을 Mentora 과목</span>
                <select value={choice.link} disabled={disabled} onChange={(e) => set({ link: e.target.value })}>
                  <option value="auto">
                    {c.suggested > 0
                      ? `자동: ${courses.find((course) => course.id === c.suggested)?.name ?? ''}`
                      : '자동: 새 과목 만들기'}
                  </option>
                  {courses.map((course) => (
                    <option key={course.id} value={String(course.id)}>
                      {course.name}
                    </option>
                  ))}
                  <option value="new">새 과목 만들기</option>
                </select>
              </label>
            </div>
          );
        })}
      </div>
      <div className="actions dialog-actions">
        <button type="submit" className="button button-primary" disabled={disabled}>
          {doneLabel}
        </button>
      </div>
    </form>
  );
}

function Deadlines({ items, disabled, act }: { items: LmsItem[]; disabled: boolean; act: Act }) {
  return (
    <>
      <h3>새 마감·시험</h3>
      <p className="muted">
        플래너에 넣을 것만 고르세요. 이미 넣은 마감의 날짜가 바뀌면 과목 화면에 변경 제안으로 뜹니다.
      </p>
      <ul className="list">
        {items.map((d) => (
          <li key={d.id} className="row">
            <span>
              <span className="row-title">
                {deadlineKinds[d.kind ?? ''] ?? '일정'} · {d.title}
              </span>
              <span className="muted">
                {d.course} · {d.at}
              </span>
            </span>
            <span className="actions">
              <button
                type="button"
                className="button button-primary"
                disabled={disabled}
                onClick={() => act(() => api.lmsDecideDeadline(d.id, true))}
              >
                플래너에 추가
              </button>
              <button
                type="button"
                className="button button-quiet"
                disabled={disabled}
                onClick={() => act(() => api.lmsDecideDeadline(d.id, false))}
              >
                무시
              </button>
            </span>
          </li>
        ))}
      </ul>
    </>
  );
}

function Captions({ items, disabled, act }: { items: LmsItem[]; disabled: boolean; act: Act }) {
  return (
    <>
      <h3>강의 자막</h3>
      <p className="muted">어느 강의 PDF의 녹취인지 고르면 쪽마다 교수님 말씀으로 붙입니다.</p>
      {items.map((c) => (
        <CaptionRow key={c.id} item={c} disabled={disabled} act={act} />
      ))}
    </>
  );
}

function CaptionRow({ item, disabled, act }: { item: LmsItem; disabled: boolean; act: Act }) {
  const [pdfs, setPdfs] = useState<Material[]>([]);
  const [material, setMaterial] = useState('');
  useEffect(() => {
    if (!item.course_id || item.course_id <= 0) return;
    void api
      .course(item.course_id)
      .then((course) => setPdfs(course.material_list.filter(paged)))
      .catch(() => setPdfs([]));
  }, [item.course_id]);
  return (
    <div className="key-form">
      <p>
        <span className="row-title">{item.title}</span>
        <span className="muted">{item.course}</span>
      </p>
      <div className="inline-form">
        <label className="field">
          <span>강의 PDF</span>
          <select
            value={material}
            disabled={disabled || pdfs.length === 0}
            onChange={(e) => setMaterial(e.target.value)}
          >
            <option value="">{pdfs.length === 0 ? '이 과목에 PDF 자료가 없음' : 'PDF 고르기'}</option>
            {pdfs.map((m) => (
              <option key={m.id} value={String(m.id)}>
                {m.name}
              </option>
            ))}
          </select>
        </label>
        <button
          type="button"
          className="button"
          disabled={disabled || material === ''}
          onClick={() => act(() => api.lmsCaptionTranscript(item.id, Number(material)))}
        >
          녹취로 붙이기
        </button>
      </div>
    </div>
  );
}

/** When the server reads by itself; saved, then `onDone`. */
function ScheduleForm({
  status,
  disabled,
  act,
  doneLabel,
  onBack,
  onDone,
}: {
  status: LmsStatus;
  disabled: boolean;
  act: Act;
  doneLabel: string;
  onBack?: () => void;
  onDone: () => void;
}) {
  const [weekday, setWeekday] = useState(String(status.sync_weekday));
  const [time, setTime] = useState(status.sync_time);
  const [zone, setZone] = useState(status.time_zone);
  useEffect(() => {
    setWeekday(String(status.sync_weekday));
    setTime(status.sync_time);
    setZone(status.time_zone);
  }, [status.sync_weekday, status.sync_time, status.time_zone]);
  const here = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const zones = [...new Set([status.time_zone, 'Asia/Seoul', here].filter(Boolean))];
  const unchanged = Number(weekday) === status.sync_weekday && time === status.sync_time && zone === status.time_zone;
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (unchanged || (await act(() => api.lmsSettings(Number(weekday), time, zone)))) onDone();
  };
  return (
    <form className="lms-form" onSubmit={submit}>
      <div className="inline-form">
        <label className="field">
          <span>자동 동기화</span>
          <select value={weekday} onChange={(e) => setWeekday(e.target.value)}>
            <option value="-1">매일</option>
            {weekdays.map((name, i) => (
              <option key={name} value={String(i)}>
                매주 {name}요일
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          <span>시각</span>
          <input type="time" required value={time} onChange={(e) => setTime(e.target.value)} />
        </label>
        <label className="field">
          <span>시간대</span>
          <select value={zone} onChange={(e) => setZone(e.target.value)}>
            {zones.map((z) => (
              <option key={z} value={z}>
                {z}
              </option>
            ))}
          </select>
        </label>
      </div>
      <p className="muted">
        {status.next_sync_at
          ? `다음 자동 동기화: ${dateTime(status.next_sync_at)} 무렵 (정한 시각에서 몇 분 안에 시작합니다)`
          : '로그인돼 있고 동기화할 과목을 고르면 이 일정대로 가져옵니다.'}
      </p>
      <div className="actions dialog-actions">
        {onBack && (
          <button type="button" className="button" disabled={disabled} onClick={onBack}>
            이전
          </button>
        )}
        <button type="submit" className="button button-primary" disabled={disabled}>
          {doneLabel}
        </button>
      </div>
    </form>
  );
}
