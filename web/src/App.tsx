import { useCallback, useEffect, useState } from 'react';
import { ApiError, api, SIGNED_OUT_EVENT, setCsrfToken } from './lib/api.ts';
import type { Account, Config } from './lib/model.ts';
import { parseRoute } from './lib/route.ts';
import { CourseEditPage, CourseImportPage } from './pages/CourseInfoPages.tsx';
import { CoursePage } from './pages/CoursePage.tsx';
import { CoursesPage } from './pages/CoursesPage.tsx';
import { JobPage } from './pages/JobPage.tsx';
import { CalendarPage, PlannerPage, ReplanPage, TimePage } from './pages/PlannerPages.tsx';
import { LecturePage } from './pages/LecturePage.tsx';
import { SettingsPage } from './pages/SettingsPage.tsx';
import { SignInPage } from './pages/SignInPage.tsx';
import { TimetableImportPage } from './pages/TimetableImportPage.tsx';
import { RemarksPage } from './pages/Transcripts.tsx';

export default function App() {
  const [config, setConfig] = useState<Config | null>(null);
  // undefined: not known yet. null: signed out.
  const [account, setAccount] = useState<Account | null | undefined>(undefined);
  const [unreachable, setUnreachable] = useState(false);
  const [route, setRoute] = useState(() => parseRoute(window.location.hash));

  const loadAccount = useCallback(async () => {
    try {
      const me = await api.me();
      setCsrfToken(me.csrf);
      setAccount(me);
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) {
        setCsrfToken('');
        setAccount(null);
      } else {
        setUnreachable(true);
      }
    }
  }, []);

  useEffect(() => {
    api.config().then(setConfig, () => setUnreachable(true));
    void loadAccount();
  }, [loadAccount]);

  useEffect(() => {
    const onHash = () => setRoute(parseRoute(window.location.hash));
    // Any request answered 401 means the session ended (expired, or signed out in another tab).
    const onSignedOut = () => {
      setCsrfToken('');
      setAccount(null);
    };
    window.addEventListener('hashchange', onHash);
    window.addEventListener(SIGNED_OUT_EVENT, onSignedOut);
    return () => {
      window.removeEventListener('hashchange', onHash);
      window.removeEventListener(SIGNED_OUT_EVENT, onSignedOut);
    };
  }, []);

  const signOut = async () => {
    try {
      await api.logout();
    } finally {
      // The next person to sign in on this browser starts at the course list, not at an address of this account.
      window.location.hash = '#/';
      setCsrfToken('');
      setAccount(null);
    }
  };

  if (unreachable) {
    return (
      <main className="page">
        <p className="error">서버에 연결하지 못했습니다. 잠시 뒤 새로 고쳐 주세요.</p>
      </main>
    );
  }
  if (config === null || account === undefined) {
    return (
      <main className="page">
        <p className="muted">불러오는 중…</p>
      </main>
    );
  }
  if (account === null) {
    if (config.desktop) {
      // The app opens its window with a session; without one, only a restart makes a new one.
      return (
        <main className="page">
          <p className="error">앱의 세션이 끝났습니다. Mentora를 닫았다가 다시 실행해 주세요.</p>
        </main>
      );
    }
    return <SignInPage config={config} onSignedIn={loadAccount} />;
  }

  return (
    <>
      <header className="bar">
        <a className="brand" href="#/">
          Mentora
        </a>
        <nav aria-label="주 내비게이션">
          <a
            href="#/"
            aria-current={
              ['courses', 'course', 'course-edit', 'course-import', 'timetable', 'material', 'remarks'].includes(
                route.page,
              )
                ? 'page'
                : undefined
            }
          >
            내 과목
          </a>
          <a
            href="#/planner"
            aria-current={['planner', 'replan', 'calendar', 'time'].includes(route.page) ? 'page' : undefined}
          >
            플래너
          </a>
          <a href="#/settings" aria-current={route.page === 'settings' ? 'page' : undefined}>
            설정
          </a>
        </nav>
        {!config.desktop && (
          <>
            <span className="account" title={account.email}>
              {account.email}
            </span>
            <button type="button" className="button button-quiet" onClick={signOut}>
              로그아웃
            </button>
          </>
        )}
      </header>
      <main data-page={route.page} className={route.page === 'material' ? 'page page-wide' : 'page'}>
        {route.page === 'courses' && <CoursesPage />}
        {route.page === 'course' && <CoursePage key={route.id} id={route.id} config={config} />}
        {route.page === 'course-edit' && <CourseEditPage key={route.id} id={route.id} />}
        {route.page === 'course-import' && (
          <CourseImportPage key={`${route.id}-${route.job}`} id={route.id} jobId={route.job} />
        )}
        {route.page === 'job' && <JobPage key={route.id} id={route.id} />}
        {route.page === 'timetable' && <TimetableImportPage />}
        {route.page === 'planner' && <PlannerPage />}
        {route.page === 'replan' && <ReplanPage />}
        {route.page === 'calendar' && <CalendarPage />}
        {route.page === 'time' && <TimePage />}
        {route.page === 'material' && <LecturePage key={route.id} id={route.id} at={route.at} config={config} />}
        {route.page === 'remarks' && <RemarksPage key={route.id} id={route.id} />}
        {route.page === 'settings' && <SettingsPage config={config} />}
        {route.page === 'missing' && (
          <p className="muted">
            없는 주소입니다. <a href="#/">과목 목록으로</a>
          </p>
        )}
      </main>
    </>
  );
}
