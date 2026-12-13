import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, api, SIGNED_OUT_EVENT, setCsrfToken } from './lib/api.ts';
import type { Account, Config, Course, CourseHomeDetail } from './lib/model.ts';
import { Channels, Rail } from './lib/Navigation.tsx';
import { parseRoute, type Route } from './lib/route.ts';
import { Glyph, LectureCourse, LogoMark, ShellCourse, SidebarFold } from './lib/shell.tsx';
import { ImportanceNotice } from './lib/ImportanceNotice.tsx';
import { UndoDeletes } from './lib/MaterialMenu.tsx';
import { DropOverlay, UploadPanel } from './lib/Uploads.tsx';
import { CourseEditPage, CourseImportPage } from './pages/CourseInfoPages.tsx';
import { CoursePage } from './pages/CoursePage.tsx';
import { CoursesPage } from './pages/CoursesPage.tsx';
import { CourseExamPage, CourseMemoryPage, CourseSettingsPage } from './pages/CourseSubPages.tsx';
import { InboxPage } from './pages/InboxPage.tsx';
import { OrganizePage } from './pages/OrganizePage.tsx';
import { TranscriptLinksPage } from './pages/TranscriptLinksPage.tsx';
import { JobPage } from './pages/JobPage.tsx';
import { CalendarPage, PlannerPage, ReplanPage, TimePage } from './pages/PlannerPages.tsx';
import { LecturePage } from './pages/LecturePage.tsx';
import { CourseNoticesPage } from './pages/NoticeExamsPage.tsx';
import { PastExamPage } from './pages/PastExamReviewPage.tsx';
import { PastRunPage, PastWrongPage } from './pages/PastSolvePage.tsx';
import { PastTabPage } from './pages/PastTabPage.tsx';
import { SettingsPage } from './pages/SettingsPage.tsx';
import { SignInPage } from './pages/SignInPage.tsx';
import { TimetableImportPage } from './pages/TimetableImportPage.tsx';
import { RemarksPage } from './pages/Transcripts.tsx';

/** Pages laid out in two columns on a wide screen get more room than a form. */
const BROAD_PAGES: Route['page'][] = ['courses', 'course', 'planner', 'calendar', 'replan', 'inbox', 'organize'];
/** A course's own pages: files dropped on them are taken as that course's. */
const COURSE_ID_PAGES: Route['page'][] = [
  'course',
  'course-exam',
  'course-notices',
  'past-exam',
  'past-run',
  'past-wrong',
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
  // The lecture opens with the channel list folded away; it stays open once opened, until the next address.
  const [sideOpen, setSideOpen] = useState(false);
  // On a phone the rail and the channels are a drawer over the page.
  const [drawer, setDrawer] = useState(false);
  const [courses, setCourses] = useState<Course[] | null>(null);
  // The course of the lecture on screen, which its address does not say.
  const [lectureCourse, setLectureCourse] = useState(0);
  const [course, setCourse] = useState<CourseHomeDetail | null>(null);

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
      setDrawer(false);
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

  const courseId = COURSE_ID_PAGES.includes(route.page) && 'id' in route ? (route.id ?? 0) : 0;
  // The study screen: a material's lecture or a past exam, open as tabs of the course.
  const study = route.page === 'material' || route.page === 'past-tab';
  const shownCourse = study ? lectureCourse : courseId;
  const signedIn = account !== null && account !== undefined;

  // The rail's courses: read once signed in, and again on coming to or leaving the course list, where courses are
  // added and removed.
  const onList = route.page === 'courses';
  // biome-ignore lint/correctness/useExhaustiveDependencies: onList is when to read again
  useEffect(() => {
    if (signedIn) api.courses().then(setCourses, () => {});
  }, [signedIn, onList]);

  // The open course's channels: its pages and its materials by week; read again on another of its pages, as a
  // material added or removed on one shows in the list.
  // biome-ignore lint/correctness/useExhaustiveDependencies: route.page is when to read again
  useEffect(() => {
    if (!signedIn || shownCourse === 0) return;
    let current = true;
    api.course(shownCourse).then(
      (detail) => {
        if (current) setCourse(detail);
      },
      () => {},
    );
    return () => {
      current = false;
    };
  }, [signedIn, shownCourse, route.page]);

  // On the lecture, the channel list opened slides over it (the lecture keeps its width) until Esc, a press beside
  // it, or the fold button in its head closes it.
  const overlay = study && sideOpen;
  const closeNav = useCallback(() => {
    setDrawer(false);
    setSideOpen(false);
  }, []);

  // Esc closes the drawer and the list over the lecture.
  useEffect(() => {
    if (!drawer && !overlay) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') closeNav();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [drawer, overlay, closeNav]);

  // The list over the lecture takes the focus as it opens and gives it back to the button that opens it as it closes
  // (unless it was left for something else).
  const wasOverlay = useRef(false);
  useEffect(() => {
    const nav = document.getElementById('app-nav');
    if (overlay) {
      nav?.querySelector<HTMLElement>('.channels-head .icon-button')?.focus();
    } else if (wasOverlay.current) {
      const at = document.activeElement;
      if (at === null || at === document.body || nav?.contains(at)) {
        document.querySelector<HTMLElement>('.side-unfold')?.focus();
      }
    }
    wasOverlay.current = overlay;
  }, [overlay]);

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

  const lecture = study;
  const folded = lecture && !sideOpen;
  const pageClass = study ? 'page page-wide' : BROAD_PAGES.includes(route.page) ? 'page page-broad' : 'page';
  const openCourse = shownCourse !== 0 && course?.id === shownCourse ? course : null;
  const courseName = openCourse?.name ?? courses?.find((c) => c.id === shownCourse)?.name ?? '';
  const appClass = ['app', lecture && 'side-overlay', folded && 'side-folded', drawer && 'drawer-open']
    .filter(Boolean)
    .join(' ');

  return (
    <div className={appClass}>
      {/* A phone: a bar over the page whose button opens the rail and the channels as a drawer. */}
      <header className="topbar">
        <button
          type="button"
          className="icon-button"
          aria-label="메뉴 열기"
          aria-expanded={drawer}
          aria-controls="app-nav"
          onClick={() => setDrawer(true)}
        >
          <Glyph name="menu" size={22} />
        </button>
        <a className="brand" href="#/">
          <LogoMark />
          <span className="topbar-title">{courseName || 'Mentora'}</span>
        </a>
      </header>
      {(drawer || overlay) && (
        <button type="button" className="nav-backdrop" aria-label="메뉴 닫기" onClick={closeNav} />
      )}
      {/* A wide screen: the rail of courses and the open course's channels beside the page. */}
      <div className="app-nav" id="app-nav">
        <Rail courses={courses} courseId={shownCourse} />
        <Channels
          route={route}
          courseId={shownCourse}
          course={openCourse}
          courseName={courseName}
          account={account}
          desktop={config.desktop}
          onSignOut={signOut}
          onFold={lecture ? () => setSideOpen(false) : undefined}
        />
      </div>
      <ShellCourse.Provider value={setLectureCourse}>
        <SidebarFold.Provider value={lecture ? { folded, open: () => setSideOpen(true) } : null}>
          <LectureCourse.Provider value={lecture ? openCourse : null}>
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
              {route.page === 'material' && <LecturePage key={route.id} id={route.id} at={route.at} config={config} />}
              {route.page === 'past-tab' && (
                <PastTabPage
                  key={route.id}
                  examId={route.id}
                  runId={route.run}
                  questionId={route.question}
                  config={config}
                />
              )}
              {route.page === 'remarks' && <RemarksPage key={route.id} id={route.id} config={config} />}
              {route.page === 'course-exam' && <CourseExamPage key={route.id} id={route.id} config={config} />}
              {route.page === 'past-exam' && (
                <PastExamPage key={route.exam} id={route.id} examId={route.exam} providers={config.providers} />
              )}
              {route.page === 'past-run' && (
                <PastRunPage key={route.run} id={route.id} runId={route.run} providers={config.providers} />
              )}
              {route.page === 'past-wrong' && <PastWrongPage key={route.id} id={route.id} />}
              {route.page === 'course-notices' && <CourseNoticesPage key={route.id} id={route.id} />}
              {route.page === 'course-memory' && <CourseMemoryPage key={route.id} id={route.id} />}
              {route.page === 'course-settings' && <CourseSettingsPage key={route.id} id={route.id} config={config} />}
              {route.page === 'course-progress' && <TranscriptLinksPage key={route.id} id={route.id} config={config} />}
              {route.page === 'settings' && <SettingsPage config={config} />}
              {route.page === 'missing' && (
                <p className="muted">
                  없는 주소입니다. <a href="#/">과목 목록으로</a>
                </p>
              )}
            </main>
          </LectureCourse.Provider>
        </SidebarFold.Provider>
      </ShellCourse.Provider>
      {/* Files dropped on a course's page are taken as that course's. */}
      <DropOverlay config={config} courseId={courseId} />
      <UploadPanel onInbox={route.page === 'inbox'} />
      <UndoDeletes />
      <ImportanceNotice />
    </div>
  );
}
