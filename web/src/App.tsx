import { useCallback, useEffect, useState } from 'react';
import { ApiError, api, SIGNED_OUT_EVENT, setCsrfToken } from './lib/api.ts';
import type { Account, Config } from './lib/model.ts';
import { parseRoute, type Route } from './lib/route.ts';
import {
  CoursesIcon,
  InboxIcon,
  LogoMark,
  PanelIcon,
  PlannerIcon,
  SettingsIcon,
  SidebarFold,
  SidebarSlot,
} from './lib/shell.tsx';
import { ImportanceNotice } from './lib/ImportanceNotice.tsx';
import { UndoDeletes } from './lib/MaterialMenu.tsx';
import { DropOverlay, UploadPanel } from './lib/Uploads.tsx';
import { CourseEditPage, CourseImportPage } from './pages/CourseInfoPages.tsx';
import { CoursePage } from './pages/CoursePage.tsx';
import { CoursesPage } from './pages/CoursesPage.tsx';
import { CourseExamPage, CourseMemoryPage, CourseSettingsPage } from './pages/CourseSubPages.tsx';
import { InboxPage } from './pages/InboxPage.tsx';
import { OrganizePage } from './pages/OrganizePage.tsx';
import { ProgressPage } from './pages/ProgressPage.tsx';
import { JobPage } from './pages/JobPage.tsx';
import { CalendarPage, PlannerPage, ReplanPage, TimePage } from './pages/PlannerPages.tsx';
import { LecturePage } from './pages/LecturePage.tsx';
import { CourseNoticesPage } from './pages/NoticeExamsPage.tsx';
import { SettingsPage } from './pages/SettingsPage.tsx';
import { SignInPage } from './pages/SignInPage.tsx';
import { TimetableImportPage } from './pages/TimetableImportPage.tsx';
import { RemarksPage } from './pages/Transcripts.tsx';

const COURSE_PAGES: Route['page'][] = [
  'courses',
  'course',
  'course-edit',
  'course-import',
  'timetable',
  'job',
  'material',
  'remarks',
  'course-exam',
  'course-notices',
  'course-memory',
  'course-settings',
  'course-progress',
  'organize',
];
const PLANNER_PAGES: Route['page'][] = ['planner', 'replan', 'calendar', 'time'];
/** Pages laid out in two columns on a wide screen get more room than a form. */
const BROAD_PAGES: Route['page'][] = [
  'courses',
  'course',
  'planner',
  'calendar',
  'replan',
  'inbox',
  'organize',
  'course-progress',
];
/** A course's own pages: files dropped on them are taken as that course's. */
const COURSE_ID_PAGES: Route['page'][] = [
  'course',
  'course-exam',
  'course-notices',
  'course-memory',
  'course-settings',
  'course-progress',
  'remarks',
];

export default function App() {
  const [config, setConfig] = useState<Config | null>(null);
  // undefined: not known yet. null: signed out.
  const [account, setAccount] = useState<Account | null | undefined>(undefined);
  const [unreachable, setUnreachable] = useState(false);
  const [route, setRoute] = useState(() => parseRoute(window.location.hash));
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  // The lecture opens with the sidebar folded away; it stays open once opened, until the next address.
  const [sideOpen, setSideOpen] = useState(false);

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
    const onHash = () => {
      setRoute(parseRoute(window.location.hash));
      setSideOpen(false);
    };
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

  const lecture = route.page === 'material';
  const folded = lecture && !sideOpen;
  const pageClass =
    route.page === 'material' ? 'page page-wide' : BROAD_PAGES.includes(route.page) ? 'page page-broad' : 'page';

  return (
    <div className={folded ? 'app side-folded' : 'app'}>
      {/* A sidebar on a wide screen, a bar over the page on a narrow one. */}
      <header className="sidebar">
        <a className="brand" href="#/">
          <LogoMark />
          Mentora
        </a>
        <nav className="side-nav" aria-label="메뉴">
          <a href="#/" aria-current={COURSE_PAGES.includes(route.page) ? 'page' : undefined}>
            <CoursesIcon />
            <span>과목</span>
          </a>
          <a href="#/inbox" aria-current={route.page === 'inbox' ? 'page' : undefined}>
            <InboxIcon />
            <span>올린 파일</span>
          </a>
          <a href="#/planner" aria-current={PLANNER_PAGES.includes(route.page) ? 'page' : undefined}>
            <PlannerIcon />
            <span>플래너</span>
          </a>
          <a href="#/settings" aria-current={route.page === 'settings' ? 'page' : undefined}>
            <SettingsIcon />
            <span>설정</span>
          </a>
        </nav>
        {lecture && (
          <button type="button" className="button button-quiet side-fold" onClick={() => setSideOpen(false)}>
            <PanelIcon />
            사이드바 접기
          </button>
        )}
        <div className="side-slot" ref={setSlot} />
        {!config.desktop && (
          <div className="side-account">
            <span className="account" title={account.email}>
              {account.email}
            </span>
            <button type="button" className="button button-quiet" onClick={signOut}>
              로그아웃
            </button>
          </div>
        )}
      </header>
      <SidebarSlot.Provider value={slot}>
        <SidebarFold.Provider value={lecture ? { folded, open: () => setSideOpen(true) } : null}>
          <main className={pageClass}>
            {route.page === 'courses' && <CoursesPage config={config} />}
            {route.page === 'inbox' && <InboxPage config={config} />}
            {route.page === 'organize' && <OrganizePage key={route.id ?? 0} courseId={route.id} />}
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
            {route.page === 'material' && (
              <LecturePage
                key={`${route.id}-${route.week ?? 0}`}
                id={route.id}
                at={route.at}
                week={route.week}
                config={config}
              />
            )}
            {route.page === 'course-progress' && <ProgressPage key={route.id} id={route.id} config={config} />}
            {route.page === 'remarks' && <RemarksPage key={route.id} id={route.id} config={config} />}
            {route.page === 'course-exam' && <CourseExamPage key={route.id} id={route.id} />}
            {route.page === 'course-notices' && <CourseNoticesPage key={route.id} id={route.id} />}
            {route.page === 'course-memory' && <CourseMemoryPage key={route.id} id={route.id} />}
            {route.page === 'course-settings' && <CourseSettingsPage key={route.id} id={route.id} config={config} />}
            {route.page === 'settings' && <SettingsPage config={config} />}
            {route.page === 'missing' && (
              <p className="muted">
                없는 주소입니다. <a href="#/">과목 목록으로</a>
              </p>
            )}
          </main>
        </SidebarFold.Provider>
      </SidebarSlot.Provider>
      {/* Files dropped on a course's page are taken as that course's. */}
      <DropOverlay
        config={config}
        courseId={COURSE_ID_PAGES.includes(route.page) && 'id' in route ? (route.id ?? 0) : 0}
      />
      <UploadPanel onInbox={route.page === 'inbox'} />
      <UndoDeletes />
      <ImportanceNotice />
    </div>
  );
}
