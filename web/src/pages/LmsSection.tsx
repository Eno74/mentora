import { type FormEvent, useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { dateTime, lmsProblemText, lmsReasonText, modelText, problemText } from '../lib/messages.ts';
import type { Config, Course, LmsAccount, LmsCourse, LmsItem, LmsStatus, Material, StoredKey } from '../lib/model.ts';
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
 * The connection to the student's school LMS. The student types the school account here; the server signs in once,
 * keeps the session (and the account only when asked to) encrypted, reads without writing anything, and takes files
 * into courses.
 */
export function LmsSection({ config, keys }: { config: Config; keys: StoredKey[] }) {
  const [status, setStatus] = useState<LmsStatus | null>(null);
  const [courses, setCourses] = useState<Course[]>([]);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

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

  const act = async (action: () => Promise<LmsStatus | undefined>) => {
    setBusy(true);
    setError('');
    try {
      const next = await action();
      if (next) setStatus(next);
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
      await refresh();
    }
  };

  return (
    <section className="card">
      <h2>학교 LMS</h2>
      <p className="muted">
        학교 LMS(e-Class 등)에 올라온 강의 자료를 과목별로 가져오고, 과제·시험 마감과 공지를 알려 줍니다. LMS에서는
        읽기만 하고 글쓰기·제출·삭제·출석 기록은 하지 않습니다.
      </p>
      <PrivacyNote />
      {error && <p className="error">{error}</p>}
      {status === null ? (
        <p className="muted">불러오는 중…</p>
      ) : !status.available ? (
        <p className="muted">이 서버에서는 학교 LMS 연결을 쓸 수 없습니다.</p>
      ) : !status.connected ? (
        <ConnectForm disabled={busy} onConnect={(connect) => act(() => api.connectLms(connect))} />
      ) : (
        <Connected status={status} config={config} keys={keys} courses={courses} disabled={busy} act={act} />
      )}
    </section>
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

function ConnectForm({
  disabled,
  onConnect,
}: {
  disabled: boolean;
  onConnect: (connect: Parameters<typeof api.connectLms>[0]) => Promise<void>;
}) {
  const [name, setName] = useState('');
  const [url, setUrl] = useState('');
  const [kind, setKind] = useState('');
  const [token, setToken] = useState('');
  const [account, setAccount] = useState<LmsAccount>(emptyAccount);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const canvas = kind === 'canvas';
    void onConnect({
      name,
      url,
      kind,
      token: canvas ? token : '',
      ...(canvas ? emptyAccount : account),
    });
    setToken('');
    setAccount({ ...account, password: '' });
  };

  return (
    <form className="key-form" onSubmit={submit}>
      <label className="field">
        <span>학교 이름</span>
        <input
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="서울과학기술대학교"
          autoComplete="off"
        />
      </label>
      <label className="field">
        <span>LMS 주소</span>
        <input
          type="url"
          required
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          placeholder="https://eclass.seoultech.ac.kr/ilos/main/main_form.acl"
          autoComplete="off"
          spellCheck={false}
        />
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
      {kind === 'canvas' ? (
        <label className="field">
          <span>액세스 토큰 (Canvas 계정 설정 → 새 액세스 토큰)</span>
          <input
            type="password"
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
      <div className="actions">
        <button type="submit" className="button button-primary" disabled={disabled}>
          연결하고 로그인
        </button>
      </div>
    </form>
  );
}

/** Signing in again, when the session ended. */
function LoginForm({
  status,
  disabled,
  act,
}: {
  status: LmsStatus;
  disabled: boolean;
  act: (action: () => Promise<LmsStatus | undefined>) => Promise<void>;
}) {
  const [account, setAccount] = useState<LmsAccount>({ ...emptyAccount, remember: status.auto_login });
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const sent = account;
    setAccount({ ...account, password: '' });
    void act(() => api.lmsLogin(sent));
  };
  return (
    <form className="key-form" onSubmit={submit}>
      <p className="muted">학교 세션이 끝났습니다. 다시 로그인하면 이어서 가져옵니다.</p>
      <AccountFields account={account} onChange={setAccount} />
      <div className="actions">
        <button type="submit" className="button button-primary" disabled={disabled}>
          다시 로그인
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

function Connected({
  status,
  config,
  keys,
  courses,
  disabled,
  act,
}: {
  status: LmsStatus;
  config: Config;
  keys: StoredKey[];
  courses: Course[];
  disabled: boolean;
  act: (action: () => Promise<LmsStatus | undefined>) => Promise<void>;
}) {
  const working = status.busy !== '';
  const needsRecipe = status.kind === 'recipe' && !status.recipe;
  const offerLearning =
    status.signed_in && (needsRecipe || status.problem === 'lms_changed' || status.problem === 'lms_no_recipe');

  const disconnect = () => {
    if (
      !window.confirm(
        '학교 LMS 연결을 해제할까요? 로그인 세션, 저장한 비밀번호, 읽는 방법을 바로 지웁니다. 가져온 자료는 그대로 남습니다.',
      )
    )
      return;
    return act(api.disconnectLms);
  };

  return (
    <>
      <p>
        {status.name} · {kindLabels[status.kind ?? ''] ?? ''} · {status.signed_in ? '로그인됨' : '로그인 필요'}
        {status.synced_at ? ` · 마지막 동기화 ${dateTime(status.synced_at)}` : ''}
      </p>
      <p className="muted">{status.url}</p>
      {working && <p className="muted">{progressText(status)}</p>}
      {!working && status.problem && <p className="error">{lmsProblemText(status.problem)}</p>}
      {!working && status.learned && (
        <p className="notice">
          읽는 방법을 배웠습니다. 과목 {status.learned.courses}개를 찾았고, {status.learned.course} 과목에서 자료{' '}
          {status.learned.files}개를 찾았습니다. 이후 동기화는 AI 없이 이 방법으로 합니다.
        </p>
      )}
      <div className="actions">
        {working && (
          <button type="button" className="button" disabled={disabled} onClick={() => act(api.lmsCancel)}>
            취소
          </button>
        )}
        {!working && status.signed_in && !needsRecipe && (
          <>
            <button
              type="button"
              className="button button-primary"
              disabled={disabled}
              onClick={() => act(api.lmsSync)}
            >
              지금 동기화
            </button>
            <button type="button" className="button" disabled={disabled} onClick={() => act(api.lmsScan)}>
              과목 다시 불러오기
            </button>
          </>
        )}
        <button type="button" className="button button-danger" disabled={disabled} onClick={disconnect}>
          연결 해제
        </button>
      </div>

      {!working && !status.signed_in && status.kind !== 'canvas' && (
        <LoginForm status={status} disabled={disabled} act={act} />
      )}
      {!working && !status.signed_in && status.kind === 'canvas' && (
        <p className="muted">액세스 토큰이 더 이상 통하지 않습니다. 연결을 해제한 뒤 새 토큰으로 다시 연결하세요.</p>
      )}
      {offerLearning && !working && (
        <LearnForm status={status} config={config} keys={keys} disabled={disabled} act={act} />
      )}

      {status.courses.length > 0 && (
        <CourseChoices status={status} courses={courses} disabled={disabled || working} act={act} />
      )}
      {status.deadlines.length > 0 && <Deadlines items={status.deadlines} disabled={disabled} act={act} />}
      {status.captions.length > 0 && <Captions items={status.captions} disabled={disabled} act={act} />}
      {status.notices.length > 0 && (
        <>
          <h3>최근 공지</h3>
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
        </>
      )}
      {status.links.length > 0 && (
        <>
          <h3>가져오지 않은 파일</h3>
          <p className="muted">PDF·텍스트가 아니거나 열람만 되는 파일은 LMS 링크로만 남깁니다.</p>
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
        </>
      )}
      <ScheduleForm status={status} disabled={disabled} act={act} />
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
  act: (action: () => Promise<LmsStatus | undefined>) => Promise<void>;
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

function CourseChoices({
  status,
  courses,
  disabled,
  act,
}: {
  status: LmsStatus;
  courses: Course[];
  disabled: boolean;
  act: (action: () => Promise<LmsStatus | undefined>) => Promise<void>;
}) {
  const [choices, setChoices] = useState<Record<string, { selected: boolean; link: string }>>({});
  useEffect(() => {
    setChoices(Object.fromEntries(status.courses.map((c) => [c.id, { selected: c.selected, link: linkValue(c) }])));
  }, [status.courses]);
  const changed = status.courses.some((c) => {
    const choice = choices[c.id];
    return choice !== undefined && (choice.selected !== c.selected || choice.link !== linkValue(c));
  });

  const save = () =>
    act(() =>
      api.lmsCourses(
        status.courses.map((c) => {
          const choice = choices[c.id] ?? { selected: c.selected, link: linkValue(c) };
          const course_id = choice.link === 'auto' ? 0 : choice.link === 'new' ? -1 : Number(choice.link);
          return { id: c.id, selected: choice.selected, course_id };
        }),
      ),
    );

  return (
    <>
      <h3>동기화할 과목</h3>
      <p className="muted">
        고른 과목의 새 자료를 서버가 정한 일정(아래, 기본 매일 오전 6시)에 가져옵니다. 같은 학수번호나 이름의 Mentora
        과목이 있으면 그 과목에 넣고, 없으면 새 과목을 만듭니다.
      </p>
      {status.courses.map((c) => {
        const choice = choices[c.id] ?? { selected: c.selected, link: linkValue(c) };
        const set = (next: Partial<typeof choice>) => setChoices({ ...choices, [c.id]: { ...choice, ...next } });
        return (
          <div key={c.id} className="key-form">
            <label className="check">
              <input
                type="checkbox"
                checked={choice.selected}
                disabled={disabled}
                onChange={(e) => set({ selected: e.target.checked })}
              />
              <span>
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
      <div className="actions">
        <button type="button" className="button button-primary" disabled={disabled || !changed} onClick={save}>
          과목 선택 저장
        </button>
      </div>
    </>
  );
}

function Deadlines({
  items,
  disabled,
  act,
}: {
  items: LmsItem[];
  disabled: boolean;
  act: (action: () => Promise<LmsStatus | undefined>) => Promise<void>;
}) {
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

function Captions({
  items,
  disabled,
  act,
}: {
  items: LmsItem[];
  disabled: boolean;
  act: (action: () => Promise<LmsStatus | undefined>) => Promise<void>;
}) {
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

function CaptionRow({
  item,
  disabled,
  act,
}: {
  item: LmsItem;
  disabled: boolean;
  act: (action: () => Promise<LmsStatus | undefined>) => Promise<void>;
}) {
  const [pdfs, setPdfs] = useState<Material[]>([]);
  const [material, setMaterial] = useState('');
  useEffect(() => {
    if (!item.course_id || item.course_id <= 0) return;
    void api
      .course(item.course_id)
      .then((course) => setPdfs(course.material_list.filter((m) => m.kind === 'pdf')))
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

const weekdays = ['일', '월', '화', '수', '목', '금', '토'];

function ScheduleForm({
  status,
  disabled,
  act,
}: {
  status: LmsStatus;
  disabled: boolean;
  act: (action: () => Promise<LmsStatus | undefined>) => Promise<void>;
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
  const submit = (event: FormEvent) => {
    event.preventDefault();
    void act(() => api.lmsSettings(Number(weekday), time, zone));
  };
  return (
    <form className="inline-form" onSubmit={submit}>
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
      <button type="submit" className="button" disabled={disabled || unchanged}>
        일정 저장
      </button>
      <p className="muted">
        {status.next_sync_at
          ? `다음 자동 동기화: ${dateTime(status.next_sync_at)} 무렵 (학생마다 정한 시각에서 몇 분 안에 시작합니다)`
          : '로그인돼 있고 동기화할 과목을 고르면 이 일정대로 가져옵니다.'}
      </p>
    </form>
  );
}
