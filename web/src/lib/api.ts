// Requests to the server that served this page (same origin, /api/...).
import { splitLines } from './chat.ts';
import type {
  Account,
  Applied,
  Block,
  ChatDetail,
  ChatEvent,
  ChatRef,
  ChatSession,
  DraftAttachment,
  Config,
  Course,
  CourseEvent,
  CourseHomeDetail,
  CourseImportance,
  Importance,
  ImportanceResult,
  DriveStatus,
  LinkProposal,
  LmsAccount,
  LmsConnect,
  LmsRun,
  LmsStatus,
  Inbox,
  InboxChoice,
  InboxResult,
  InboxUpload,
  Job,
  LectureNote,
  LocalCli,
  Material,
  MaterialDependents,
  MaterialEdit,
  NoticeApplied,
  Organizing,
  PastAttempt,
  PastExam,
  PastExamDetail,
  PastMeta,
  PastOverview,
  PastQuestion,
  PastQuestionEdit,
  PastResult,
  PastRun,
  PastRunRequest,
  PastSitting,
  PastWrongItem,
  PredictRequest,
  Planner,
  PlannerSettings,
  ReadingPlace,
  PlanProposal,
  TranscriptLinks,
  MaterialDetail,
  Memory,
  MemoryChange,
  MemoryInput,
  ModelList,
  MemoryList,
  Remarks,
  StoredKey,
  Syllabus,
  SyllabusImport,
  Timetable,
  TimetableApplied,
  TimetableCourse,
  Transcript,
  TranscriptEstimate,
  TranscriptGuess,
  WidgetToken,
} from './model.ts';
import type { Term } from './semester.ts';

/** A request the server refused. `code` is the server's stable reason; the page words it (messages.ts). */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  /** Seconds the server asked to wait before asking again (a 429's Retry-After); 0 when it did not say. */
  readonly retryAfter: number;

  constructor(status: number, code: string, retryAfter = 0) {
    super(`request failed: ${status} ${code}`);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.retryAfter = retryAfter;
  }
}

// The CSRF token of the session, from /api/auth/me. State-changing requests carry it in a header,
// which a page on another site cannot set.
let csrf = '';

export function setCsrfToken(token: string): void {
  csrf = token;
}

/** How much of the start of a transcript its week is guessed from; the server reads no more (study.GuessBytes). */
const GUESS_BYTES = 256 * 1024;

/** Dispatched on window when a request is answered 401: the page should show the sign-in screen. */
export const SIGNED_OUT_EVENT = 'study:signed-out';

/** `keepalive`: the request outlives the page, for what is sent as the page is left. */
async function send<T>(
  method: string,
  path: string,
  body?: BodyInit,
  contentType?: string,
  keepalive = false,
): Promise<T> {
  const headers: Record<string, string> = {};
  if (contentType) headers['Content-Type'] = contentType;
  if (method !== 'GET' && csrf) headers['X-CSRF-Token'] = csrf;
  let response: Response;
  try {
    response = await fetch(path, { method, headers, body, credentials: 'same-origin', keepalive });
  } catch {
    throw new ApiError(0, 'network');
  }
  if (response.status === 204) return undefined as T;
  let data: unknown;
  try {
    data = await response.json();
  } catch {
    data = undefined;
  }
  if (!response.ok) {
    const code =
      typeof data === 'object' && data !== null && 'code' in data && typeof data.code === 'string'
        ? data.code
        : 'unknown';
    // A session that ended (expired, signed out elsewhere) shows up as a 401 on whatever was asked next.
    if (response.status === 401 && path !== '/api/auth/me') {
      globalThis.window?.dispatchEvent(new Event(SIGNED_OUT_EVENT));
    }
    throw new ApiError(response.status, code);
  }
  return data as T;
}

function json<T>(method: string, path: string, body: unknown): Promise<T> {
  return send<T>(method, path, JSON.stringify(body), 'application/json');
}

/**
 * Posts body and hands each line of the JSON-lines answer to onEvent as it arrives. A refusal before the stream starts
 * throws ApiError like any request; a stream that breaks off ends with an `error` event.
 */
async function stream(path: string, body: unknown, onEvent: (event: ChatEvent) => void): Promise<void> {
  let response: Response;
  try {
    response = await fetch(path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf },
      body: JSON.stringify(body),
      credentials: 'same-origin',
    });
  } catch {
    throw new ApiError(0, 'network');
  }
  if (!response.ok || !response.body) {
    let code = 'unknown';
    try {
      const data: unknown = await response.json();
      if (typeof data === 'object' && data !== null && 'code' in data && typeof data.code === 'string')
        code = data.code;
    } catch {
      // The status says enough.
    }
    if (response.status === 401) globalThis.window?.dispatchEvent(new Event(SIGNED_OUT_EVENT));
    throw new ApiError(response.status, code);
  }
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
  let rest = '';
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      const [lines, unfinished] = splitLines(rest + value);
      rest = unfinished;
      for (const line of lines) onEvent(JSON.parse(line) as ChatEvent);
    }
  } catch {
    onEvent({ type: 'error', code: 'network' });
  }
}

/** How an upload goes, as it goes: the bytes that have left the browser, and once all of them have, the server reads it. */
export interface UploadProgress {
  onProgress?: (sent: number, total: number) => void;
  onSent?: () => void;
}

/**
 * Posts a form and reports how much of it has left the browser; fetch cannot report that, so this is an
 * XMLHttpRequest.
 */
function postForm<T>(path: string, form: FormData, progress: UploadProgress = {}): Promise<T> {
  const { promise, resolve, reject } = Promise.withResolvers<T>();
  const request = new XMLHttpRequest();
  request.open('POST', path);
  request.withCredentials = true;
  if (csrf) request.setRequestHeader('X-CSRF-Token', csrf);
  request.upload.onprogress = (event) => {
    if (event.lengthComputable) progress.onProgress?.(event.loaded, event.total);
  };
  request.upload.onload = () => progress.onSent?.();
  request.onerror = () => reject(new ApiError(0, 'network'));
  request.onload = () => {
    let data: unknown;
    try {
      data = JSON.parse(request.responseText);
    } catch {
      data = undefined;
    }
    if (request.status >= 200 && request.status < 300) {
      resolve(data as T);
      return;
    }
    const code =
      typeof data === 'object' && data !== null && 'code' in data && typeof data.code === 'string'
        ? data.code
        : 'unknown';
    if (request.status === 401) globalThis.window?.dispatchEvent(new Event(SIGNED_OUT_EVENT));
    reject(new ApiError(request.status, code, Number(request.getResponseHeader('Retry-After')) || 0));
  };
  request.send(form);
  return promise;
}

/**
 * Sends one dropped file to wait for sorting. onSent runs once the whole file has left the browser, when the server
 * starts reading it. courseId (0: none) is the course it was dropped on; modified is the file's own time,
 * "YYYY-MM-DDTHH:MM" in the student's time zone.
 */
function uploadInbox(file: File, courseId: number, modified: string, onSent: () => void): Promise<InboxUpload> {
  const form = new FormData();
  // The fields before the file: the server reads them first and streams the file to disk.
  if (courseId) form.append('course_id', String(courseId));
  if (modified) form.append('modified', modified);
  form.append('file', file);
  return postForm<InboxUpload>('/api/inbox', form, { onSent });
}

/** The form of a past exam's file: the fields the server reads first, then the file. */
function pastForm(meta: PastMeta | null, file: File): FormData {
  const form = new FormData();
  if (meta) {
    form.append('name', meta.name);
    form.append('year', String(meta.year));
    form.append('term', meta.term);
    form.append('kind', meta.kind);
    form.append('credit', meta.credit);
  }
  form.append('file', file);
  return form;
}

export interface AskBody {
  text: string;
  provider: string;
  /** The page on screen. */
  page: number;
  attachments: DraftAttachment[];
  /** "과목 전체 참고": excerpts of the course's other materials go with the question too. */
  course: boolean;
}

export const api = {
  config: () => send<Config>('GET', '/api/config'),
  me: () => send<Account>('GET', '/api/auth/me'),
  logout: () => send<void>('POST', '/api/auth/logout'),
  devLogin: (email: string) => json<void>('POST', '/api/dev/login', { email }),

  keys: () => send<StoredKey[]>('GET', '/api/keys'),
  /** With an empty key, only the model of the stored key changes. */
  saveKey: (provider: string, key: string, model: string, baseUrl?: string) =>
    json<StoredKey>('PUT', `/api/keys/${encodeURIComponent(provider)}`, { key, model, base_url: baseUrl }),
  /** The models the key may use: the key about to be saved, or the stored one when key is empty. */
  models: (provider: string, key: string, baseUrl?: string) =>
    json<ModelList>('POST', `/api/keys/${encodeURIComponent(provider)}/models`, { key, base_url: baseUrl }),
  deleteKey: (provider: string) => send<void>('DELETE', `/api/keys/${encodeURIComponent(provider)}`),

  courses: () => send<Course[]>('GET', '/api/courses'),
  /** `importance`: 1 to 5; left out, the default. `term`: the semester the student chose (null: none); left out, the semester it is made in until something finds its own. */
  createCourse: (name: string, importance?: Importance, term?: Term | null) =>
    json<Course>('POST', '/api/courses', { name, importance, term: term === null ? { year: 0, season: '' } : term }),
  /** Puts the course in the semester the student chose (null: none); nothing automatic changes it after. */
  setCourseTerm: (id: number, term: Term | null) =>
    json<void>('PUT', `/api/courses/${id}/term`, term ?? { year: 0, season: '' }),
  course: (id: number) => send<CourseHomeDetail>('GET', `/api/courses/${id}`),
  deleteCourse: (id: number) => send<void>('DELETE', `/api/courses/${id}`),

  uploadMaterial: (courseId: number, file: File) => {
    const form = new FormData();
    form.append('file', file);
    // The browser sets the multipart boundary itself.
    return send<Material>('POST', `/api/courses/${courseId}/materials`, form);
  },
  deleteMaterial: (id: number) => send<void>('DELETE', `/api/materials/${id}`),
  /** The ⋯ menu: a course or week set here is the student's own, which automatic sorting leaves alone. */
  editMaterial: (id: number, edit: MaterialEdit) => json<Material>('PATCH', `/api/materials/${id}`, edit),
  materialDependents: (id: number) => send<MaterialDependents>('GET', `/api/materials/${id}/dependents`),
  /** Where the materials of a course (or, without one, every material) belong, without a model. */
  organize: (courseId?: number) => send<Organizing>('GET', `/api/organize${courseId ? `?course=${courseId}` : ''}`),
  /** Moves materials and has transcripts cover other PDFs; a transcript linked anew is placed again by its words. */
  applyOrganize: (
    /** `event_id`: the course's assignment or exam it goes with; left out, it keeps what it goes with. */
    moves: { material_id: number; course_id: number; week: number; event_id?: number }[],
    transcripts: { transcript_id: number; material_ids: number[] }[],
  ) => json<void>('POST', '/api/organize/apply', { moves, transcripts }),
  undoOrganize: () => send<{ restored: number }>('POST', '/api/organize/undo'),
  material: (id: number) => send<MaterialDetail>('GET', `/api/materials/${id}`),
  convertMaterial: (id: number) => send<Material>('POST', `/api/materials/${id}/convert`),
  /** The original PDF, as bytes for the page's own viewer. */
  materialFile: async (id: number): Promise<ArrayBuffer> => {
    let response: Response;
    try {
      response = await fetch(`/api/materials/${id}/file`, { credentials: 'same-origin' });
    } catch {
      throw new ApiError(0, 'network');
    }
    if (!response.ok) throw new ApiError(response.status, response.status === 404 ? 'not_found' : 'unknown');
    return response.arrayBuffer();
  },
  startNote: (materialId: number, provider: string) =>
    json<LectureNote>('POST', `/api/materials/${materialId}/notes`, { provider }),
  resumeNote: (noteId: number, provider: string) =>
    json<LectureNote>('POST', `/api/notes/${noteId}/resume`, { provider }),
  /** Writes a failed page of a note again, then goes on with the rest of the note when it is unfinished. */
  retryNotePage: (noteId: number, page: number, provider: string) =>
    json<LectureNote>('POST', `/api/notes/${noteId}/retry`, { provider, page }),
  note: (id: number) => send<LectureNote>('GET', `/api/notes/${id}`),
  /** Keeps where the student is in the material; `keepalive` while the page is being left. */
  savePlace: (materialId: number, place: Omit<ReadingPlace, 'material_id' | 'updated_at'>, keepalive = false) =>
    send<void>('PUT', `/api/materials/${materialId}/place`, JSON.stringify(place), 'application/json', keepalive),

  /**
   * A transcript of a class that went through `materialIds` (PDFs, at least one) in that order. modified is the file's
   * own time, "YYYY-MM-DDTHH:MM"; auto says the PDFs are those the guess of its week chose, not picked by hand.
   */
  uploadTranscript: (materialIds: number[], file: File, modified = '', auto = false, week = 0) => {
    const [first, ...rest] = materialIds;
    const form = new FormData();
    for (const id of rest) form.append('material', String(id));
    if (modified) form.append('modified', modified);
    if (auto) form.append('auto', '1');
    if (week > 0) form.append('week', String(week));
    form.append('file', file);
    return send<Transcript>('POST', `/api/materials/${first}/transcripts`, form);
  },
  /**
   * The week of the course a transcript about to be uploaded seems to be of, read from its name, its time and its
   * start; with a provider the model is asked when the rules are unsure.
   */
  guessTranscript: (courseId: number, file: File, modified: string, provider = '') => {
    const form = new FormData();
    if (modified) form.append('modified', modified);
    if (provider) form.append('provider', provider);
    form.append('file', file.slice(0, GUESS_BYTES), file.name);
    return send<TranscriptGuess>('POST', `/api/courses/${courseId}/transcripts/guess`, form);
  },
  transcript: (id: number) => send<Transcript>('GET', `/api/transcripts/${id}`),
  /** What placing the open paragraphs with the provider is expected to take. */
  estimateTranscript: (id: number, provider: string) =>
    send<TranscriptEstimate>('GET', `/api/transcripts/${id}/estimate?provider=${encodeURIComponent(provider)}`),
  /** Starts the model on the paragraphs still open, or goes on after a failed or cancelled run. */
  placeTranscript: (id: number, provider: string) =>
    json<Transcript>('POST', `/api/transcripts/${id}/place`, { provider }),
  deleteTranscript: (id: number) => send<void>('DELETE', `/api/transcripts/${id}`),
  /** Which lecture notes each transcript of the course covers, and what linking by the words would choose. */
  transcriptLinks: (courseId: number) => send<TranscriptLinks>('GET', `/api/courses/${courseId}/transcript-links`),
  /** Links every transcript not linked by hand to the notes its words clearly cover. */
  relinkTranscripts: (courseId: number) =>
    send<TranscriptLinks>('POST', `/api/courses/${courseId}/transcript-links/relink`),
  /** The notes the student chose for a transcript, in order; or, with auto, linking by its words again. */
  setTranscriptNotes: (id: number, choice: { material_ids: number[] } | { auto: true }) =>
    json<TranscriptLinks>('PUT', `/api/transcripts/${id}/notes`, choice),
  /** Which notes the provider's model would have a transcript cover when its words do not tell: a proposal. */
  askTranscriptNotes: (id: number, provider: string) =>
    json<LinkProposal>('POST', `/api/transcripts/${id}/notes/ask`, { provider }),
  /** Has every transcript of the course with paragraphs left placed by the provider's model, one after another. */
  placeTranscripts: (courseId: number, provider: string) =>
    json<{ waiting: number }>('POST', `/api/courses/${courseId}/transcripts/place`, { provider }),
  /** Takes the course's transcripts out of the wait to be placed; the one being placed goes on. */
  stopPlacing: (courseId: number) => send<void>('DELETE', `/api/courses/${courseId}/transcripts/place`),
  remarks: (courseId: number) => send<Remarks>('GET', `/api/courses/${courseId}/remarks`),

  uploadInbox,
  inbox: () => send<Inbox>('GET', '/api/inbox'),
  /** Records the student's correction and answers the whole inbox again: one choice can move others. */
  setInboxChoice: (id: number, choice: InboxChoice) => json<Inbox>('PUT', `/api/inbox/${id}/choice`, choice),
  discardInbox: (id: number) => send<void>('DELETE', `/api/inbox/${id}`),
  /** A syllabus among ids is read with provider's key, as if uploaded to its course. */
  applyInbox: (ids: number[], provider: string, today: string) =>
    json<{ results: InboxResult[] }>('POST', '/api/inbox/apply', { ids, provider, today }),
  /** Asks the model about the files the rules could not place, in one job. */
  sortInbox: (provider: string) => json<Job>('POST', '/api/inbox/sort', { provider }),

  /** The memories of a course, or those for every course, with the AI's latest changes to them. */
  memories: (courseId?: number) => send<MemoryList>('GET', `/api/memories${courseId ? `?course=${courseId}` : ''}`),
  addMemory: (memory: MemoryInput) => json<Memory>('POST', '/api/memories', memory),
  updateMemory: (id: number, memory: MemoryInput) => json<Memory>('PUT', `/api/memories/${id}`, memory),
  deleteMemory: (id: number) => send<void>('DELETE', `/api/memories/${id}`),
  /** Turns the AI's keeping of the memory on or off; a request in a chat to remember or forget is done either way. */
  setMemoryAuto: (auto: boolean) => json<{ auto: boolean }>('PUT', '/api/memory-settings', { auto }),
  /** What the AI changed of the memory from one conversation. */
  chatMemory: (sessionId: number) => send<MemoryChange[]>('GET', `/api/chats/${sessionId}/memory`),

  saveCourseInfo: (id: number, syllabus: Syllabus) => json<void>('PUT', `/api/courses/${id}/info`, syllabus),
  /** Records the importance of courses; with a plan saved, the plan is made again at once (undoable once). */
  setImportance: (courses: CourseImportance[], today: string, now: number, keepalive = false) =>
    send<ImportanceResult>(
      'POST',
      '/api/planner/importance',
      JSON.stringify({ courses, today, now }),
      'application/json',
      keepalive,
    ),
  /** Puts back the importance and the plan from before the last importance change. */
  undoImportance: () => send<void>('POST', '/api/planner/importance/undo'),
  applySyllabus: (id: number, syllabus: Syllabus, source: string) =>
    json<Applied>('POST', `/api/courses/${id}/syllabus`, { syllabus, source }),
  uploadImport: (courseId: number, file: File) => {
    const form = new FormData();
    form.append('file', file);
    return send<SyllabusImport>('POST', `/api/courses/${courseId}/imports`, form);
  },
  startExtract: (courseId: number, importId: number, provider: string, today: string) =>
    json<Job>('POST', `/api/courses/${courseId}/imports/${importId}/extract`, { provider, today }),
  markStudied: (materialId: number, done: boolean) =>
    json<void>('POST', `/api/materials/${materialId}/studied`, { done }),
  markEventDone: (eventId: number, done: boolean) => json<void>('POST', `/api/events/${eventId}/done`, { done }),
  /** Puts the values the student chose for a notice's exam in its event (or a new one); a saved plan is made again. */
  applyNoticeExam: (id: number, event: CourseEvent, today: string, now: number) =>
    json<NoticeApplied>('POST', `/api/notice-exams/${id}/apply`, { event, today, now }),
  dismissNoticeExam: (id: number) => send<void>('POST', `/api/notice-exams/${id}/dismiss`),
  acceptChange: (id: number) => send<void>('POST', `/api/changes/${id}/accept`),
  rejectChange: (id: number) => send<void>('POST', `/api/changes/${id}/reject`),
  everytimeTimetable: (link: string) => json<Timetable>('POST', '/api/timetables/everytime', { link }),
  /** `year` and `semester` are the timetable's, as Everytime gave them: the courses go in that semester. */
  applyTimetable: (courses: TimetableCourse[], year: number, semester: string) =>
    json<TimetableApplied>('POST', '/api/timetables/apply', { courses, year, semester }),

  planner: (from: string, to: string, today: string) =>
    send<Planner>('GET', `/api/planner?from=${from}&to=${to}&today=${today}`),
  saveTime: (settings: PlannerSettings, blocks: Block[]) =>
    json<void>('PUT', '/api/planner/time', { settings, blocks }),
  proposePlan: (today: string, now: number) => json<PlanProposal>('POST', '/api/planner/propose', { today, now }),
  applyPlan: (today: string, now: number) => json<PlanProposal>('POST', '/api/planner/apply', { today, now }),
  setDone: (itemId: number, done: boolean) => json<void>('POST', `/api/plan-items/${itemId}/done`, { done }),

  startSummary: (courseId: number, provider: string, materialIds: number[]) =>
    json<Job>('POST', `/api/courses/${courseId}/jobs`, { kind: 'summary', provider, material_ids: materialIds }),
  job: (id: number) => send<Job>('GET', `/api/jobs/${id}`),
  cancelJob: (id: number) => send<void>('POST', `/api/jobs/${id}/cancel`),

  /** The session tree of a material, the session talked in last first. */
  chats: (materialId: number) => send<ChatSession[]>('GET', `/api/materials/${materialId}/chats`),
  createChat: (materialId: number, page: number) =>
    json<ChatSession>('POST', `/api/materials/${materialId}/chats`, { page }),
  chat: (id: number) => send<ChatDetail>('GET', `/api/chats/${id}`),
  updateChat: (id: number, change: { title?: string; collapsed?: boolean }) =>
    json<ChatSession>('PATCH', `/api/chats/${id}`, change),
  deleteChat: (id: number) => send<void>('DELETE', `/api/chats/${id}`),
  branchChat: (id: number, messageId: number) =>
    json<ChatSession>('POST', `/api/chats/${id}/branch`, { message_id: messageId }),
  stopChat: (id: number) => send<void>('POST', `/api/chats/${id}/stop`),
  /**
   * Asks the last question of a session again in a new session beside the old answer, rewritten when `text` is given.
   * The new session has the question unanswered; retryChat answers it.
   */
  reaskChat: (id: number, messageId: number, text?: string) =>
    json<ChatSession>('POST', `/api/chats/${id}/reask`, { message_id: messageId, text }),
  ask: (id: number, body: AskBody, onEvent: (event: ChatEvent) => void) =>
    stream(`/api/chats/${id}/messages`, body, onEvent),
  /** Answers the last question again, after its answer failed. */
  retryChat: (id: number, provider: string, page: number, course: boolean, onEvent: (event: ChatEvent) => void) =>
    stream(`/api/chats/${id}/retry`, { provider, page, course }, onEvent),
  attachmentUrl: (id: number) => `/api/chat-attachments/${id}`,

  /** The past exams of a course with how the student stands with them. */
  pastExams: (courseId: number) => send<PastOverview>('GET', `/api/courses/${courseId}/past-exams`),
  /** Makes a past exam from one file: a document, a text, or the first picture of its pages. */
  uploadPastExam: (courseId: number, meta: PastMeta, file: File, progress?: UploadProgress) =>
    postForm<PastExam>(`/api/courses/${courseId}/past-exams`, pastForm(meta, file), progress),
  /** Adds a picture of a further page to a past exam of pictures. */
  addPastPicture: (examId: number, file: File, progress?: UploadProgress) =>
    postForm<PastExam>(`/api/past-exams/${examId}/files`, pastForm(null, file), progress),
  /** Makes a past exam from text typed or pasted in. */
  pastePastExam: (courseId: number, meta: PastMeta, text: string) =>
    json<PastExam>('POST', `/api/courses/${courseId}/past-exams/text`, { ...meta, text }),
  /**
   * Has a set of expected questions for the coming exam written with the student's key: it waits in the same line as
   * the reading of past exams, and is written on the server with the page open or not.
   */
  predictPastExam: (courseId: number, request: PredictRequest) =>
    json<PastExam>('POST', `/api/courses/${courseId}/past-predict`, request),
  pastExam: (id: number) => send<PastExamDetail>('GET', `/api/past-exams/${id}`),
  savePastExam: (id: number, meta: PastMeta) => json<PastExam>('PATCH', `/api/past-exams/${id}`, meta),
  deletePastExam: (id: number) => send<void>('DELETE', `/api/past-exams/${id}`),
  /**
   * Has the questions of a past exam read with the student's key: it waits in the student's line (`waiting`) until the
   * server starts it, a few at a time, whether or not the page is open. With a question, that one alone is read again,
   * in its place.
   */
  extractPastExam: (id: number, provider: string, questionId = 0) =>
    json<PastExam>('POST', `/api/past-exams/${id}/extract`, { provider, question_id: questionId }),
  /** Takes a past exam out of the line, or cancels the reading of its questions under way. */
  stopPastExtract: (id: number) => send<PastExam>('DELETE', `/api/past-exams/${id}/extract`),
  /** The PDF or the picture of a past exam, as bytes for the page to draw. */
  pastExamFile: async (examId: number, fileId: number): Promise<ArrayBuffer> => {
    let response: Response;
    try {
      response = await fetch(`/api/past-exams/${examId}/files/${fileId}`, { credentials: 'same-origin' });
    } catch {
      throw new ApiError(0, 'network');
    }
    if (!response.ok) throw new ApiError(response.status, response.status === 404 ? 'not_found' : 'unknown');
    return response.arrayBuffer();
  },
  addPastQuestion: (examId: number, question: PastQuestionEdit) =>
    json<PastQuestion>('POST', `/api/past-exams/${examId}/questions`, question),
  savePastQuestion: (id: number, question: PastQuestionEdit) =>
    json<PastQuestion>('PUT', `/api/past-questions/${id}`, question),
  deletePastQuestion: (id: number) => send<void>('DELETE', `/api/past-questions/${id}`),
  /** The pages of the course's materials a question is about. */
  pastRefs: (questionId: number) => send<{ refs: ChatRef[] }>('GET', `/api/past-questions/${questionId}/refs`),
  startPastRun: (courseId: number, request: PastRunRequest) =>
    json<PastRun>('POST', `/api/courses/${courseId}/past-runs`, request),
  pastRun: (id: number) => send<PastSitting>('GET', `/api/past-runs/${id}`),
  /**
   * Answers a question in a sitting: marked at once by comparing, else by a model with `provider`'s key. `model` asks
   * for a model's marking of an answer that could be compared.
   */
  answerPast: (questionId: number, answer: { run_id: number; answer: string; provider?: string; model?: boolean }) =>
    json<{ attempt: PastAttempt; question: PastQuestion }>(
      'POST',
      `/api/past-questions/${questionId}/attempts`,
      answer,
    ),
  /** Changes the mark of an answer to the student's own. */
  remarkPast: (attemptId: number, result: PastResult) =>
    json<PastAttempt>('PATCH', `/api/past-attempts/${attemptId}`, { result }),
  /**
   * Has the model that marked an answer (else the one of `provider`, for an answer marked by comparing) look again at
   * its marking: it changes it or keeps it and says why.
   */
  appealPast: (attemptId: number, appeal: { reason: string; provider?: string }) =>
    json<{ attempt: PastAttempt; question: PastQuestion }>('POST', `/api/past-attempts/${attemptId}/appeals`, appeal),
  /** The questions last answered wrong or partly right (items), and those right only after that (retried). */
  pastWrong: (courseId: number) =>
    send<{ items: PastWrongItem[]; retried: PastWrongItem[] }>('GET', `/api/courses/${courseId}/past-wrong`),

  tokens: () => send<WidgetToken[]>('GET', '/api/tokens'),
  createToken: (name: string) => json<WidgetToken>('POST', '/api/tokens', { name }),
  deleteToken: (id: number) => send<void>('DELETE', `/api/tokens/${id}`),

  // The desktop app only.
  driveStatus: () => send<DriveStatus>('GET', '/api/desktop/drive'),
  connectDrive: () => send<{ auth_url: string }>('POST', '/api/desktop/drive/connect'),
  syncDrive: () => send<DriveStatus>('POST', '/api/desktop/drive/sync'),
  disconnectDrive: () => send<{ revoked: boolean }>('POST', '/api/desktop/drive/disconnect'),
  lms: () => send<LmsStatus>('GET', '/api/lms'),
  lmsRuns: () => send<{ runs: LmsRun[] }>('GET', '/api/lms/runs'),
  /** The account goes to the server for one sign-in; it is kept (sealed) only with remember. */
  connectLms: (connect: LmsConnect) => json<LmsStatus>('POST', '/api/lms/connect', connect),
  lmsLogin: (account: LmsAccount) => json<LmsStatus>('POST', '/api/lms/login', account),
  lmsCancel: () => send<LmsStatus>('POST', '/api/lms/cancel'),
  lmsScan: () => send<LmsStatus>('POST', '/api/lms/scan'),
  lmsSync: () => send<LmsStatus>('POST', '/api/lms/sync'),
  lmsCourses: (courses: { id: string; selected: boolean; course_id: number }[]) =>
    json<LmsStatus>('PUT', '/api/lms/courses', { courses }),
  lmsLearn: (provider: string) => json<LmsStatus>('POST', '/api/lms/learn', { provider }),
  /** weekday -1 is every day, else 0 (Sunday) to 6; time is "HH:MM" in timeZone. */
  lmsSettings: (weekday: number, time: string, timeZone: string) =>
    json<LmsStatus>('PUT', '/api/lms/settings', { sync_weekday: weekday, sync_time: time, time_zone: timeZone }),
  lmsDecideDeadline: (id: number, accept: boolean) =>
    json<LmsStatus>('POST', `/api/lms/deadlines/${id}/decide`, { accept }),
  lmsCaptionTranscript: (id: number, materialId: number) =>
    json<LmsStatus>('POST', `/api/lms/captions/${id}/transcript`, { material_id: materialId }),
  disconnectLms: () => send<LmsStatus>('POST', '/api/lms/disconnect'),
  localClis: () => send<LocalCli[]>('GET', '/api/desktop/cli'),
  /** Opens the CLI's own sign-in in a terminal window; opened is false where no window can be opened. */
  openCliLogin: (name: string) =>
    send<{ opened: boolean }>('POST', `/api/desktop/cli/${encodeURIComponent(name)}/login`),
};
