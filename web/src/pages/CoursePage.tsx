import { useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { today } from '../lib/dates.ts';
import { problemText } from '../lib/messages.ts';
import { type ChatSession, type Config, type PlanItem, paged } from '../lib/model.ts';
import { Glyph } from '../lib/shell.tsx';
import { AddDialog, type AddTab } from './AddDialog.tsx';
import { CourseLoading, CourseNav, useCourseDetail } from './CourseFrame.tsx';
import { CourseAside, CourseBoard, CourseHero, CourseTasks, recentEntries } from './CourseHome.tsx';

/** How many of the course's lectures the right column asks for their conversations. */
const CHAT_MATERIALS = 12;

/** A course's home: its hero, menu, syllabus and alerts, the weeks, and today's plan and what is new beside them. */
export function CoursePage({ id, config }: { id: number; config: Config }) {
  const { course, keys, error, setError, refresh } = useCourseDetail(id);
  const [adding, setAdding] = useState<AddTab | null>(null);
  const [plan, setPlan] = useState<PlanItem[] | null>(null);
  const [examMentions, setExamMentions] = useState(0);
  const [suggestions, setSuggestions] = useState(0);
  const [chats, setChats] = useState<ChatSession[]>([]);

  const loadPlan = useCallback(async () => {
    const day = today();
    try {
      const planner = await api.planner(day, day, day);
      setPlan(planner.items.filter((i) => i.course_id === id && i.date === day));
    } catch {
      setPlan([]);
    }
  }, [id]);

  useEffect(() => {
    void loadPlan();
    api.remarks(id).then(
      (r) => setExamMentions(r.exam.length),
      () => {},
    );
    api.memories(id).then(
      (list) => setSuggestions(list.suggestions.filter((s) => s.course_id === id).length),
      () => {},
    );
  }, [id, loadPlan]);

  // The conversations of the newest lectures; one request per lecture, so only so many.
  const pdfs = (course?.material_list ?? [])
    .filter(paged)
    .slice(-CHAT_MATERIALS)
    .map((m) => m.id)
    .join(',');
  useEffect(() => {
    if (!pdfs) return;
    let cancelled = false;
    Promise.all(pdfs.split(',').map((m) => api.chats(Number(m)).catch(() => []))).then((lists) => {
      if (!cancelled) setChats(lists.flat());
    });
    return () => {
      cancelled = true;
    };
  }, [pdfs]);

  if (!course) return <CourseLoading error={error} />;

  const providerLabel = (name: string) => config.providers.find((p) => p.name === name)?.label ?? name;
  const toggle = async (item: PlanItem) => {
    try {
      await api.setDone(item.id, !item.done);
      await loadPlan();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  return (
    <>
      <p className="crumb">
        <a href="#/">과목</a>
      </p>
      <CourseHero course={course} />
      <CourseTasks course={course} refresh={refresh} />
      <CourseNav id={id} current="home">
        <button type="button" className="button button-primary add-button" onClick={() => setAdding('many')}>
          <Glyph name="plus" />
          <span className="add-label">추가</span>
        </button>
      </CourseNav>
      {error && <p className="error">{error}</p>}
      <div className="course-columns">
        <div className="course-main">
          <CourseBoard course={course} examMentions={examMentions} refresh={refresh} onAdd={setAdding} />
        </div>
        <aside className="course-aside">
          <CourseAside
            courseId={id}
            plan={plan}
            recent={recentEntries(course, suggestions, chats, Date.now())}
            onToggle={toggle}
          />
        </aside>
      </div>
      {adding && (
        <AddDialog
          course={course}
          keys={keys}
          config={config}
          providerLabel={providerLabel}
          tab={adding}
          refresh={refresh}
          onClose={() => setAdding(null)}
        />
      )}
    </>
  );
}
