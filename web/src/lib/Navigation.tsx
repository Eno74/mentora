import { useState } from 'react';
import type { Account, Course, CourseHomeDetail, Material } from './model.ts';
import type { Route } from './route.ts';
import { groupByTerm, openGroups, termLabel, termOf } from './semester.ts';
import { today } from './dates.ts';
import { Glyph, type GlyphName, LogoMark } from './shell.tsx';
import { applyTheme, loadTheme, nextTheme, THEME_LABEL, type Theme } from './theme.ts';

/** A course's mark on the rail: the first two letters of its name, past any bracket or number. */
export function courseInitials(name: string): string {
  const letters = name.replace(/[([{].*?[)\]}]/g, '').replace(/[^\p{L}]/gu, '');
  return (letters || name).slice(0, 2).toUpperCase();
}

/**
 * The thin rail at the window's left edge: home on top, then the courses as round marks, the way a chat app lists
 * its servers. The courses are those of this semester (and the one open, if it is of another).
 */
export function Rail({ courses, courseId }: { courses: Course[] | null; courseId: number }) {
  const groups = groupByTerm(courses ?? []);
  const open = openGroups(groups, termOf(today()), {});
  const shown = groups.filter((g) => open.has(g.key) || g.courses.some((c) => c.id === courseId));
  return (
    <nav className="rail" aria-label="과목">
      <a
        className="rail-item rail-home"
        href="#/"
        aria-label="홈"
        title="홈"
        aria-current={courseId === 0 ? 'page' : undefined}
      >
        <LogoMark />
      </a>
      {shown.map((group) => (
        <div className="rail-group" key={group.key} title={termLabel(group.term)}>
          <span className="rail-sep" aria-hidden="true" />
          {group.courses.map((c) => (
            <a
              key={c.id}
              className="rail-item"
              href={`#/courses/${c.id}`}
              aria-label={c.name}
              title={c.name}
              aria-current={c.id === courseId ? 'page' : undefined}
            >
              {courseInitials(c.name)}
            </a>
          ))}
        </div>
      ))}
    </nav>
  );
}

interface Channel {
  href: string;
  label: string;
  glyph: GlyphName;
  current: boolean;
}

function ChannelLink({ channel }: { channel: Channel }) {
  return (
    <a className="channel" href={channel.href} aria-current={channel.current ? 'page' : undefined}>
      <Glyph name={channel.glyph} size={18} />
      <span className="channel-label">{channel.label}</span>
    </a>
  );
}

/** A group of channels under a small heading; a week's group folds. */
function Category({ label, channels, folds = false }: { label: string; channels: Channel[]; folds?: boolean }) {
  // A folded week still shows the material open in it.
  const [open, setOpen] = useState(true);
  const shown = open ? channels : channels.filter((c) => c.current);
  return (
    <section className="category">
      {folds ? (
        <button type="button" className="category-head" aria-expanded={open} onClick={() => setOpen(!open)}>
          <Glyph name="chevron" size={12} />
          <span>{label}</span>
        </button>
      ) : (
        <h2 className="category-head">{label}</h2>
      )}
      {shown.map((c) => (
        <ChannelLink key={c.href} channel={c} />
      ))}
    </section>
  );
}

const PLANNER: Route['page'][] = ['planner', 'replan'];

/** The app's own places, listed beside the rail when no course is open. */
function HomeChannels({ route }: { route: Route }) {
  const at = (...pages: Route['page'][]) => pages.includes(route.page);
  return (
    <>
      <Category
        label="공부"
        channels={[
          { href: '#/', label: '과목', glyph: 'home', current: at('courses', 'timetable', 'organize', 'job') },
          { href: '#/inbox', label: '올린 파일', glyph: 'inbox', current: at('inbox') },
        ]}
      />
      <Category
        label="플래너"
        channels={[
          { href: '#/planner', label: '오늘', glyph: 'today', current: at(...PLANNER) },
          { href: '#/calendar', label: '캘린더', glyph: 'calendar', current: at('calendar') },
          { href: '#/planner/time', label: '시간·중요도', glyph: 'clock', current: at('time') },
        ]}
      />
      <Category
        label="앱"
        channels={[{ href: '#/settings', label: '설정', glyph: 'settings', current: at('settings') }]}
      />
    </>
  );
}

const COURSE_VIEWS: [Route['page'][], string, string, GlyphName][] = [
  [['course', 'course-edit', 'course-import'], '', '홈', 'hash'],
  [['course-exam', 'course-notices', 'past-exam', 'past-run', 'past-wrong', 'past-tab'], '/exam', '시험 대비', 'exam'],
  [['remarks'], '/remarks', '녹취 모아보기', 'transcript'],
  [['course-progress'], '/progress', '녹취 연결', 'mic'],
  [['course-memory'], '/memory', '메모리', 'memory'],
  [['course-settings'], '/settings', '설정', 'settings'],
];

/** The materials of a course by week, those in no week last; class transcripts are listed on their own pages. */
export function materialsByWeek(course: CourseHomeDetail): { label: string; materials: Material[] }[] {
  const byId = new Map(course.material_list.filter((m) => m.category !== 'transcript').map((m) => [m.id, m]));
  const groups: { label: string; materials: Material[] }[] = [];
  for (const week of course.weeks) {
    const materials = week.material_ids.flatMap((id) => {
      const m = byId.get(id);
      if (!m) return [];
      byId.delete(id);
      return [m];
    });
    if (materials.length > 0) {
      groups.push({ label: week.topic ? `${week.week}주차 · ${week.topic}` : `${week.week}주차`, materials });
    }
  }
  if (byId.size > 0) groups.push({ label: groups.length > 0 ? '그 밖의 자료' : '자료', materials: [...byId.values()] });
  return groups;
}

/** A course's channels: its own pages, then its materials by week. */
function CourseChannels({ course, route }: { course: CourseHomeDetail; route: Route }) {
  const lecture = route.page === 'material' ? route.id : 0;
  return (
    <>
      <Category
        label="과목"
        channels={COURSE_VIEWS.map(([pages, path, label, glyph]) => ({
          href: `#/courses/${course.id}${path}`,
          label,
          glyph,
          current: pages.includes(route.page),
        }))}
      />
      {materialsByWeek(course).map((group) => (
        <Category
          key={group.label}
          label={group.label}
          folds
          channels={group.materials.map((m) => ({
            href: `#/materials/${m.id}`,
            label: m.name,
            glyph: 'file',
            current: m.id === lecture,
          }))}
        />
      ))}
    </>
  );
}

const THEME_GLYPH: Record<Theme, GlyphName> = { system: 'monitor', light: 'sun', dark: 'moon' };

/** The bottom of the channel list: who is signed in, and the settings, the theme and signing out. */
function UserPanel({ account, desktop, onSignOut }: { account: Account; desktop: boolean; onSignOut: () => void }) {
  const [theme, setTheme] = useState(loadTheme);
  const change = () => {
    const next = nextTheme(theme);
    applyTheme(next, document.documentElement, localStorage);
    setTheme(next);
  };
  return (
    <div className="user-panel">
      {!desktop && (
        <span className="user-who" title={account.email}>
          <span className="avatar" aria-hidden="true">
            {account.email.slice(0, 1).toUpperCase()}
          </span>
          <span className="account">{account.email}</span>
        </span>
      )}
      <span className="user-actions">
        <a className="icon-button" href="#/settings" aria-label="설정" title="설정">
          <Glyph name="settings" />
        </a>
        <button
          type="button"
          className="icon-button"
          aria-label={`${THEME_LABEL[theme]} (눌러서 바꾸기)`}
          title={`${THEME_LABEL[theme]} (눌러서 바꾸기)`}
          onClick={change}
        >
          <Glyph name={THEME_GLYPH[theme]} />
        </button>
        {!desktop && (
          <button type="button" className="icon-button" aria-label="로그아웃" title="로그아웃" onClick={onSignOut}>
            <Glyph name="logout" />
          </button>
        )}
      </span>
    </div>
  );
}

/**
 * The column beside the rail: the open course's channels (or the app's places), and the user panel at the bottom. On
 * the lecture it can be folded away.
 */
export function Channels({
  route,
  courseId,
  course,
  courseName,
  account,
  desktop,
  onSignOut,
  onFold,
}: {
  route: Route;
  /** The open course; 0 on the app's own pages. */
  courseId: number;
  /** The open course, once read. */
  course: CourseHomeDetail | null;
  courseName: string;
  account: Account;
  desktop: boolean;
  onSignOut: () => void;
  /** Folds the list away (on the lecture). */
  onFold?: () => void;
}) {
  const inCourse = courseId !== 0;
  return (
    <div className="channels">
      <header className="channels-head">
        <strong className="channels-title">{inCourse ? courseName : 'Mentora'}</strong>
        {onFold && (
          <button
            type="button"
            className="icon-button"
            aria-label="사이드바 접기"
            title="사이드바 접기"
            onClick={onFold}
          >
            <Glyph name="panelLeft" />
          </button>
        )}
      </header>
      <nav className="channels-list" aria-label={inCourse ? '과목 메뉴와 자료' : '메뉴'}>
        {course ? <CourseChannels course={course} route={route} /> : !inCourse && <HomeChannels route={route} />}
      </nav>
      <UserPanel account={account} desktop={desktop} onSignOut={onSignOut} />
    </div>
  );
}
