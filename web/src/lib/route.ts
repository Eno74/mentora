// The page is addressed by the URL fragment (#/courses/3), so the server only ever serves index.html at "/".

export type Route =
  | { page: 'courses' }
  | { page: 'course'; id: number }
  | { page: 'course-edit'; id: number }
  | { page: 'course-import'; id: number; job: number }
  | { page: 'timetable' }
  | { page: 'job'; id: number }
  /** `at`: the page of the PDF to open, from #/materials/7/12. */
  | { page: 'material'; id: number; at?: number }
  | { page: 'remarks'; id: number }
  /** The course's exams with their scope, and its exam memories. */
  | { page: 'course-exam'; id: number }
  /** What the LMS's notices announce about the course's exams, to apply or dismiss. */
  | { page: 'course-notices'; id: number }
  /** A past exam of the course: its questions, to check and correct. */
  | { page: 'past-exam'; id: number; exam: number }
  /** A sitting: past exam questions answered one by one. */
  | { page: 'past-run'; id: number; run: number }
  /**
   * A past exam open as a tab of the study screen, answered beside its original; from #/past/5, or #/past/5/21 for its
   * sitting 21, or #/past/5/q/12 open at its question 12.
   */
  | { page: 'past-tab'; id: number; run?: number; question?: number }
  /** The past exam questions of the course last answered wrong. */
  | { page: 'past-wrong'; id: number }
  | { page: 'course-memory'; id: number }
  /** The course's importance, its materials and notes, and the danger zone. */
  | { page: 'course-settings'; id: number }
  /** Which lecture notes each class transcript of the course went with, to check and correct. */
  | { page: 'course-progress'; id: number }
  | { page: 'planner' }
  | { page: 'replan' }
  | { page: 'calendar' }
  | { page: 'time' }
  | { page: 'settings' }
  /** Dropped files waiting to be confirmed and applied. */
  | { page: 'inbox' }
  /** "자동 정리" of the materials already uploaded: of one course, or with no id of every course. */
  | { page: 'organize'; id?: number }
  | { page: 'missing' };

const ID = /^[1-9]\d{0,15}$/;

/** Reads a location hash such as "#/jobs/12". Anything that is not a known address is 'missing'. */
export function parseRoute(hash: string): Route {
  const parts = hash.replace(/^#\/?/, '').split('/').filter(Boolean);
  const [head, rawId, ...rest] = parts;
  if (head === undefined) return { page: 'courses' };
  if (rawId === undefined) {
    if (head === 'settings') return { page: 'settings' };
    if (head === 'inbox') return { page: 'inbox' };
    if (head === 'organize') return { page: 'organize' };
    if (head === 'planner') return { page: 'planner' };
    if (head === 'calendar') return { page: 'calendar' };
    if (head === 'timetable') return { page: 'timetable' };
  }
  if (head === 'planner' && parts.length === 2) {
    if (rawId === 'replan') return { page: 'replan' };
    if (rawId === 'time') return { page: 'time' };
  }
  if (head === 'organize' && rawId !== undefined && ID.test(rawId) && rest.length === 0) {
    return { page: 'organize', id: Number(rawId) };
  }
  if (head === 'materials' && rawId !== undefined && ID.test(rawId)) {
    if (rest.length === 0) return { page: 'material', id: Number(rawId) };
    const [at] = rest;
    if (rest.length === 1 && at !== undefined && /^[1-9]\d{0,4}$/.test(at)) {
      return { page: 'material', id: Number(rawId), at: Number(at) };
    }
  }
  if (head === 'past' && rawId !== undefined && ID.test(rawId)) {
    if (rest.length === 0) return { page: 'past-tab', id: Number(rawId) };
    const [run] = rest;
    if (rest.length === 1 && run !== undefined && ID.test(run))
      return { page: 'past-tab', id: Number(rawId), run: Number(run) };
    // A question of it, from a citation: #/past/5/q/12.
    const [, question] = rest;
    if (rest.length === 2 && run === 'q' && question !== undefined && ID.test(question))
      return { page: 'past-tab', id: Number(rawId), question: Number(question) };
  }
  if ((head === 'courses' || head === 'jobs') && rawId !== undefined && ID.test(rawId)) {
    const id = Number(rawId);
    if (rest.length === 0) return { page: head === 'courses' ? 'course' : 'job', id };
    if (head === 'courses' && rest.length === 1 && rest[0] === 'edit') return { page: 'course-edit', id };
    if (head === 'courses' && rest.length === 1 && rest[0] === 'remarks') return { page: 'remarks', id };
    if (head === 'courses' && rest.length === 1 && rest[0] === 'exam') return { page: 'course-exam', id };
    if (head === 'courses' && rest.length === 1 && rest[0] === 'notices') return { page: 'course-notices', id };
    if (head === 'courses' && rest.length === 1 && rest[0] === 'memory') return { page: 'course-memory', id };
    if (head === 'courses' && rest.length === 1 && rest[0] === 'settings') return { page: 'course-settings', id };
    if (head === 'courses' && rest.length === 1 && rest[0] === 'progress') return { page: 'course-progress', id };
    if (head === 'courses' && rest.length === 1 && rest[0] === 'past-wrong') return { page: 'past-wrong', id };
    const [sub, job] = rest;
    if (head === 'courses' && rest.length === 2 && sub === 'import' && job !== undefined && ID.test(job)) {
      return { page: 'course-import', id, job: Number(job) };
    }
    if (head === 'courses' && rest.length === 2 && sub === 'past' && job !== undefined && ID.test(job)) {
      return { page: 'past-exam', id, exam: Number(job) };
    }
    if (head === 'courses' && rest.length === 2 && sub === 'solve' && job !== undefined && ID.test(job)) {
      return { page: 'past-run', id, run: Number(job) };
    }
  }
  return { page: 'missing' };
}
