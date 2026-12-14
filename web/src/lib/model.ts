// Shapes of the server's JSON (internal/study/web). Times are Unix milliseconds.

export interface Provider {
  name: string;
  label: string;
  default_model: string;
  /** An AI CLI on the user's computer (the desktop app only): no API key, turned on in the settings. */
  local?: boolean;
}

/** An AI CLI on this computer as it reports itself (internal/desktop/localcli). */
export interface LocalCli {
  name: string;
  label: string;
  installed: boolean;
  version?: string;
  login: {
    state: 'signed_in' | 'signed_out' | 'unknown';
    method?: 'subscription' | 'api_key' | 'other';
  };
  /** The CLI's own sign-in command, to type in a terminal. */
  login_command: string;
}

export interface Config {
  providers: Provider[];
  google_login: boolean;
  /** True only when the server is a dev build; the page then offers the test login. */
  dev_login: boolean;
  /** True when the page runs in the desktop app, against its own local backend. */
  desktop: boolean;
  upload_mb: number;
  /** The largest text or transcript file. */
  text_mb: number;
  pdf_pages: number;
  /** How many files one drop may hold. */
  inbox_files: number;
  materials_per_job: number;
  /** A class transcript: the largest file, and how many PDFs it may be paired with. */
  transcript_mb: number;
  transcript_materials: number;
}

export interface Account {
  id: number;
  email: string;
  csrf: string;
}

/** A stored API key as the server describes it. The key itself never comes back. */
export interface StoredKey {
  provider: string;
  model: string;
  last4: string;
  updated_at: number;
  /** The address of the OpenAI-compatible provider ('custom'). */
  base_url?: string;
  /** When the provider last answered the key (its model list); 0 when it never did. */
  checked_at: number;
  /** Why the provider last refused the key: 'auth', 'billing', 'permission' or 'model_not_found'. */
  problem?: string;
  /** The model reads pictures, so a question may carry a region cut out of a page. */
  images: boolean;
}

/** The models a provider offers to a key, the recommended one first. */
export interface ModelList {
  models: { id: string; name?: string }[];
  /** The provider's default model when the list has it. */
  recommended?: string;
}

export type TermSeason = '1' | 'summer' | '2' | 'winter';

export interface Course {
  id: number;
  name: string;
  created_at: number;
  materials: number;
  /** The course's semester (lib/semester.ts); 0 and '' for none. */
  term_year: number;
  term_season: TermSeason | '';
  /** What set it; "estimate": nothing yet, it is the semester the course was made in. Nothing automatic changes "user". */
  term_by: 'user' | 'everytime' | 'lms' | 'syllabus' | 'estimate';
}

export interface Material {
  id: number;
  name: string;
  kind: 'pdf' | 'text';
  size: number;
  pages: number;
  text_pages: number;
  chars: number;
  created_at: number;
  /** What the student says the file is. */
  category: MaterialCategory;
  /** "user" when the student placed it in its course or week by hand; automatic sorting leaves it alone. */
  course_by: '' | 'user';
  week_by: '' | 'user';
  /** The course's assignment, exam or project it goes with (0: none); "user" when the student said so. */
  event_id: number;
  event_by: '' | 'user';
  /**
   * An HWP document or a presentation and its PDF: "pending" (converted soon; text with pages until then), "done" (kind
   * "pdf", shown as it looks), "failed" (text with pages, pdf_reason says why); "" for the other materials.
   */
  pdf_state: '' | 'pending' | 'done' | 'failed';
  pdf_reason?: string;
}

export type MaterialCategory = 'lecture' | 'transcript' | 'syllabus' | 'other';

/**
 * Whether a material has pages: a PDF, or an HWP document or a presentation, which is kept as its text in pages
 * (kind "text"; a slide is a page). Lecture notes, transcripts and the lecture screen go by pages; a plain text file
 * has none.
 */
export function paged(material: Pick<Material, 'pages'>): boolean {
  return material.pages > 0;
}

/**
 * What kind of document a material is, in a word: PDF, 한글, PPTX or 텍스트. An HWP document or a presentation shown as
 * its PDF is still what it was uploaded as.
 */
export function documentType(material: Pick<Material, 'kind' | 'pages' | 'name' | 'pdf_state'>): string {
  if (material.kind === 'pdf' && material.pdf_state !== 'done') return 'PDF';
  if (material.pages === 0) return '텍스트';
  return material.name.toLowerCase().endsWith('.pptx') ? 'PPTX' : '한글';
}

/** What deleting a material deletes with it. */
export interface MaterialDependents {
  notes: number;
  transcripts: number;
  chats: number;
}

/** A change of the ⋯ menu; a field left out stays as it is. Week 0 is no week. */
export interface MaterialEdit {
  name?: string;
  category?: MaterialCategory;
  course_id?: number;
  week?: number;
  /** The course's assignment, exam or project it goes with; 0 none. */
  event_id?: number;
}

/** Where "자동 정리" would put a material. locked: placed by hand. estimated: no week table, read off the file. */
export interface Proposal {
  material_id: number;
  name: string;
  from_course: number;
  from_week: number;
  to_course: number;
  to_week: number;
  reason: string;
  confidence: number;
  locked: boolean;
  estimated: boolean;
  /** The course's assignment, exam or project it would go with (course and week stay); 0 for a move. */
  to_event: number;
  event_title: string;
}

/**
 * Which PDFs "자동 정리" would have a transcript cover: those of the week its clues point at, in the order of the week's
 * row. locked: its PDFs were picked by hand. estimated: the clues are weak.
 */
export interface TranscriptProposal {
  transcript_id: number;
  name: string;
  course_id: number;
  from_materials: { id: number; name: string; week: number }[];
  week: number;
  material_ids: number[];
  reason: string;
  confidence: number;
  locked: boolean;
  estimated: boolean;
}

export interface Organizing {
  proposals: Proposal[];
  transcripts: TranscriptProposal[];
  courses: InboxCourse[];
  /** When the sorting that can be undone ran; 0: none. */
  undo_at: number;
}

export type JobStatus = 'queued' | 'running' | 'done' | 'failed';

export interface JobResult {
  title: string;
  /** Present when one job is read; a list leaves it out. */
  notes_md?: string;
  /** What a syllabus job read; present when one job is read. */
  syllabus?: Syllabus;
  model: string;
  parts: number;
  input_tokens: number;
  output_tokens: number;
}

export interface Job {
  id: number;
  kind: string;
  course_id: number;
  provider: string;
  material_ids: number[];
  /** The upload a syllabus job reads. */
  import_id?: number;
  status: JobStatus;
  error?: { code: string; message: string };
  result?: JobResult;
  created_at: number;
  started_at: number;
  finished_at: number;
}

export interface CourseDetail extends Course {
  material_list: Material[];
  /** Class transcripts of every material of the course. */
  transcripts: Transcript[];
  jobs: Job[];
}

/** The desktop app's Google Drive copy (internal/desktop). */
export interface DriveStatus {
  /** False when the app was built without a Google OAuth client. */
  configured: boolean;
  connected: boolean;
  /** A sign-in is waiting for the browser. */
  connecting: boolean;
  syncing: boolean;
  synced_at: number;
  outcome?: 'unchanged' | 'uploaded' | 'downloaded' | 'kept_local' | 'kept_remote';
  /** Code of the last failure; gone after the next success. */
  problem?: string;
}

/** The connection to the student's school LMS (internal/study/lms.go). */
export interface LmsStatus {
  /** The server can keep LMS sessions (it has a master key). */
  available: boolean;
  connected: boolean;
  name?: string;
  url?: string;
  kind?: 'ilos' | 'canvas' | 'recipe';
  signed_in: boolean;
  /** The account is kept (sealed) so the server signs in again by itself. */
  auto_login: boolean;
  /** A recipe learned by an AI reads this LMS. */
  recipe: boolean;
  busy: '' | 'scan' | 'sync' | 'learn';
  /** Progress of the busy work: courses, or learning rounds. */
  done: number;
  total: number;
  /** Code of the last failure; gone after the next success. */
  problem?: string;
  /** -1 every day, else 0 (Sunday) to 6. */
  sync_weekday: number;
  /** "HH:MM" in time_zone. */
  sync_time: string;
  time_zone: string;
  synced_at: number;
  /** When the server syncs by itself next (ms); 0 when it will not. */
  next_sync_at: number;
  /** A learning run that stopped part way; the next one goes on from it. */
  learning?: { rounds: number; pages: number; input_tokens: number; output_tokens: number };
  /** What a recipe just learned found when it was tried. */
  learned?: { courses: number; files: number; course: string };
  courses: LmsCourse[];
  deadlines: LmsItem[];
  notices: LmsItem[];
  links: LmsItem[];
  captions: LmsItem[];
}

/** A run of the LMS's read (internal/study/store/lms_log.go): a scan, a sync or a learning run, and its steps. */
export interface LmsRun {
  id: number;
  kind: 'scan' | 'sync' | 'learn';
  started_at: number;
  /** 0 while it runs. */
  ended_at: number;
  /** Code of the failure that ended it. */
  problem?: string;
  lines: LmsRunLine[];
}

/** A step of a run: a code, a count and a code of detail (a reason), of a course (its LMS name) or of the run. */
export interface LmsRunLine {
  at: number;
  course?: string;
  step: string;
  n?: number;
  detail?: string;
}

/** A school account for one sign-in. */
export interface LmsAccount {
  username: string;
  password: string;
  remember: boolean;
}

export interface LmsConnect extends LmsAccount {
  name: string;
  url: string;
  kind: string;
  /** A Canvas access token, instead of an account. */
  token: string;
}

export interface LmsCourse {
  id: string;
  name: string;
  code?: string;
  professor?: string;
  selected: boolean;
  /** The Mentora course: -1 a new one, 0 matched at the next sync (suggested: the match, 0 a new course). */
  course_id: number;
  suggested: number;
  files: number;
  imported: number;
  /** Why the course's last read failed (a code); the other courses went on. */
  problem?: string;
}

export interface LmsItem {
  id: number;
  /** The LMS course's name. */
  course: string;
  title: string;
  kind?: string;
  /** 'YYYY-MM-DD HH:MM' */
  at?: string;
  /** Why a file stayed a link to the LMS. */
  reason?: string;
  url?: string;
  course_id?: number;
}

export interface WidgetToken {
  id: number;
  name: string;
  last4: string;
  created_at: number;
  last_used_at: number;
  /** Only in the answer to the request that created the token. */
  token?: string;
}

// Course information and the planner (internal/study/store/planner.go). Dates are 'YYYY-MM-DD' in the
// student's own calendar, '' when unknown; class times are 'HH:MM'; plan times are minutes after midnight.

/** How much a course matters to the student: the planner's share of time for it (default 3). */
export type Importance = 1 | 2 | 3 | 4 | 5;

export interface Grade {
  name: string;
  weight: number;
}

export interface Meeting {
  /** 0 is Sunday. */
  weekday: number;
  start: string;
  end: string;
  place: string;
}

export interface CourseInfo {
  /** The course number with its section (학수번호), by which a timetable imported again recognizes the course. */
  code: string;
  professor: string;
  overview: string;
  textbook: string;
  importance: Importance;
  grading: Grade[];
  meetings: Meeting[];
}

export interface Week {
  week: number;
  date: string;
  topic: string;
  question: string;
  material_ids: number[];
}

export type EventKind = 'exam' | 'assignment' | 'quiz' | 'other';

export interface CourseEvent {
  /** 0 for an event not saved yet. */
  id: number;
  course_id: number;
  kind: EventKind;
  title: string;
  date: string;
  time: string;
  scope_from: number;
  scope_to: number;
  scope_text: string;
  /** The student's estimate for an assignment; 0 for the default. */
  minutes: number;
  /** The room; how it is taken (오픈북, 계산기, 온라인, ...); its percent of the grade, 0 when not known. */
  place: string;
  format: string;
  weight: number;
  /** The LMS notice the values came from (set by the server): its address, title and 'YYYY-MM-DD HH:MM'. */
  source_url: string;
  source_title: string;
  source_at: string;
  /** The student changed its values by hand, or added it by hand: a notice then only proposes (set by the server). */
  edited: boolean;
  /** When it was added (Unix ms; set by the server). */
  created_at: number;
}

/**
 * An exam, quiz, presentation or deadline an LMS notice announces, waiting for the student to apply it to the course's
 * event (`event_id`; 0 for a new one) or dismiss it. `recommend`: take the notice's values; `why` says why or why not.
 */
export interface NoticeExam {
  id: number;
  course_id: number;
  event_id: number;
  notice_title: string;
  notice_url: string;
  /** 'YYYY-MM-DD HH:MM', '' when unknown. */
  posted: string;
  kind: EventKind;
  title: string;
  date: string;
  time: string;
  place: string;
  scope_from: number;
  scope_to: number;
  scope_text: string;
  format: string;
  weight: number;
  /** Read by rules without a model: an estimate. */
  estimated: boolean;
  status: string;
  created_at: number;
  recommend: boolean;
  why: 'new' | 'newer' | 'older' | 'edited';
}

/** What applying a notice's exam did: the event as saved, and the plan made again. */
export interface NoticeApplied {
  event: CourseEvent;
  replan: ImportanceResult;
}

/** Everything about a course at once: an extraction, the confirm screen, the editor. */
export interface Syllabus extends CourseInfo {
  weeks: Week[];
  events: CourseEvent[];
}

/** A date a syllabus uploaded again gives differently, waiting for the student. */
export interface DateChange {
  id: number;
  course_id: number;
  event_id: number;
  week: number;
  title: string;
  old_date: string;
  old_time: string;
  new_date: string;
  new_time: string;
  source: string;
  status: string;
  created_at: number;
}

/** The checks on the course's home: materials studied, exams and assignments over. */
export interface Marks {
  materials: number[];
  events: number[];
}

export type PlaceView = 'pdf' | 'note' | 'split';

/** Where the student last read a material, kept on the server so it follows them to another device. */
export interface ReadingPlace {
  material_id: number;
  /** PDF page, from 1, and how far down it the top of the screen is (0 to 1). */
  page: number;
  within: number;
  /** Paragraph of the note; block -1 before the note was read. */
  block: number;
  paragraph: number;
  view: PlaceView;
  updated_at: number;
}

export interface CourseHomeDetail extends CourseDetail {
  info: CourseInfo;
  weeks: Week[];
  events: CourseEvent[];
  changes: DateChange[];
  marks: Marks;
  /** The course's newest reading place, for "이어서 공부하기"; null before any reading. */
  last_place: ReadingPlace | null;
  /** Online lectures of the course's weeks in the school LMS: only their titles are read, never their pages. */
  lms_videos: LmsVideo[];
  /** What the LMS's notices announce that waits for the student. */
  notice_exams: NoticeExam[];
  /** What the school LMS says of the events that came from its deadlines. */
  task_lms: TaskLms[];
}

/** An event that came from an LMS deadline: what the LMS shows of the submission, and where it is opened. */
export interface TaskLms {
  event_id: number;
  state: '' | 'submitted' | 'missing';
  url: string;
}

/** A lecture note of the course a class transcript may cover: a material with pages. */
export interface LinkNote {
  id: number;
  name: string;
  /** The first week of the table that lists it; 0 for none. */
  week: number;
  pages: number;
}

/** The pages of one lecture note a transcript's paragraphs are on. */
export interface LinkedNote {
  id: number;
  name: string;
  week: number;
  /** 0 when none of its paragraphs is on a page of this note yet. */
  from: number;
  to: number;
}

/** Which notes the automatic linking would have a transcript cover, and why; sure: the words matched clearly. */
export interface LinkProposal {
  material_ids: number[];
  reason: string;
  sure: boolean;
  /** What chose the notes: the transcript's words, or a model the student asked. */
  by: 'words' | 'model';
}

/**
 * A class transcript of the course and the lecture notes it covers, in the order the class went through them. by:
 * 'user' when the student chose the notes, which linking again leaves alone. proposal: what linking would choose, when
 * it differs from the notes now.
 */
export interface TranscriptLink {
  id: number;
  name: string;
  week: number;
  by: '' | 'user';
  /** The words do not tell which notes it covers: a model may be asked. */
  unsure: boolean;
  status: Transcript['status'];
  paragraphs: number;
  pending: number;
  notes: LinkedNote[];
  proposal: LinkProposal | null;
}

/** The screen checking which lecture notes each class transcript of a course went with. */
export interface TranscriptLinks {
  weeks: InboxWeek[];
  notes: LinkNote[];
  transcripts: TranscriptLink[];
}

export interface LmsVideo {
  week: number;
  title: string;
}

export interface SyllabusImport {
  id: number;
  name: string;
  kind: 'pdf' | 'text' | 'image';
  created_at: number;
}

export interface Applied {
  events_added: number;
  weeks_added: number;
  proposed: number;
}

/** A course of the student's that a timetable subject with the same course number would update. */
export interface TimetableMatch {
  id: number;
  name: string;
  meetings: Meeting[];
}

export interface TimetableSubject {
  name: string;
  code: string;
  professor: string;
  meetings: Meeting[];
  match: TimetableMatch | null;
}

/** A timetable shared from Everytime, read but not stored. `year` is 0 and `semester` '' when not given. */
export interface Timetable {
  year: number;
  semester: string;
  subjects: TimetableSubject[];
}

/** A confirmed subject: a new course when `course_id` is 0, else the course it updates. */
export interface TimetableCourse {
  course_id: number;
  name: string;
  code: string;
  professor: string;
  meetings: Meeting[];
}

export interface TimetableApplied {
  created: number;
  updated: number;
}

export type BlockKind = 'sleep' | 'work' | 'other';

export interface Block {
  id: number;
  label: string;
  kind: BlockKind;
  /** Bit 0 Sunday ... bit 6 Saturday. */
  days: number;
  start: number;
  /** Before start: the block runs past midnight. */
  end: number;
}

export interface PlannerSettings {
  day_start: number;
  day_end: number;
  daily_max: number;
}

export interface PlanItem {
  id: number;
  course_id: number;
  event_id: number;
  task: string;
  kind: 'study' | 'assignment';
  title: string;
  date: string;
  start: number;
  end: number;
  done: boolean;
}

export interface Unplaced {
  course_id: number;
  event_id: number;
  title: string;
  minutes: number;
  due: string;
}

export interface PlannerCourse {
  id: number;
  name: string;
  importance: Importance;
  meetings: Meeting[];
}

export interface Planner {
  settings: PlannerSettings;
  blocks: Block[];
  courses: PlannerCourse[];
  events: CourseEvent[];
  items: PlanItem[];
  state: { built_on: string; unplaced: Unplaced[]; missed: number };
  /** What the LMS's notices announce that waits for the student, of every course. */
  notice_exams: NoticeExam[];
}

/**
 * One course's share of a plan, in minutes of work not done yet: what its importance asks for, what the new plan
 * gives it (less when time is short) and what the saved plan gave it.
 */
export interface PlanCourse {
  course_id: number;
  importance: Importance;
  wanted: number;
  planned: number;
  saved: number;
}

/** A course's importance as sent to the planner. */
export interface CourseImportance {
  course_id: number;
  importance: Importance;
}

/** One course's minutes of work not done yet in the plan before and after an importance change. */
export interface ImportanceShift {
  course_id: number;
  name: string;
  before: number;
  after: number;
}

/** What an importance change did: whether the plan was made again, and the courses whose minutes moved. */
export interface ImportanceResult {
  replanned: boolean;
  courses: ImportanceShift[];
}

/** A plan made from today on: before it is saved (propose) or as saved (apply). */
export interface PlanProposal {
  today: string;
  items: PlanItem[];
  missed: PlanItem[];
  unplaced: Unplaced[];
  courses: PlanCourse[];
}

/** One block of a lecture note: the note of original pages `from` to `to`. */
export interface NoteBlock {
  from: number;
  to: number;
  markdown: string;
  /** Why these pages are left out of the note; then markdown is empty. */
  skipped?: string;
  /** The page could not be written (the model's answer was too long even for it alone); it can be tried again. */
  failed?: boolean;
  /**
   * What the block is in a note of a story and pages (format 3): the story, the last page to review, or what its page is
   * to the lecture. Background and meta pages are shown folded.
   */
  tag?: NoteTag;
}

export type NoteTag = 'story' | 'closing' | 'core' | 'support' | 'background' | 'meta';

/** One version of the lecture note of a PDF material. */
export interface LectureNote {
  id: number;
  material_id: number;
  version: number;
  job_id: number;
  status: JobStatus;
  error?: { code: string; message: string };
  title: string;
  pages: number;
  /** Pages 1 to pages_done are written; a resumed job goes on from there. */
  pages_done: number;
  provider: string;
  model: string;
  input_tokens: number;
  output_tokens: number;
  created_at: number;
  finished_at: number;
  /** Present when one note is read. */
  blocks?: NoteBlock[];
}

/** A material with its course, the versions of its lecture note (newest first) and its class transcripts. */
export interface MaterialDetail extends Material {
  course_id: number;
  course_name: string;
  notes: LectureNote[];
  transcripts: Transcript[];
  /** Where the student left it; null before any reading. */
  place: ReadingPlace | null;
  /** The text of each page of an HWP document, which has no PDF to show; absent for the others. */
  page_texts?: string[];
}

/** What a paragraph of a class transcript is to the material: it explains the page, or says what is not in the material. */
export type RemarkKind = 'explain' | 'extra';

/** How a paragraph's page and kind were found; 'pending' is a guess waiting for the model. */
export type Decided = 'text' | 'order' | 'model' | 'pending';

/** A paragraph of a class transcript, placed on a page of one of its PDFs. Times are milliseconds, -1 without. */
export interface TranscriptParagraph {
  seq: number;
  start: number;
  end: number;
  text: string;
  /** The PDF it was said at, and the page of that PDF. */
  material_id: number;
  page: number;
  kind: RemarkKind;
  decided: Decided;
}

/** A class transcript paired with PDF materials. Only its paragraphs are kept, with the roll call taken out. */
export interface Transcript {
  id: number;
  /** The PDFs the class went through, in order. */
  materials: { id: number; name: string }[];
  name: string;
  format: 'srt' | 'vtt' | 'txt';
  /** Roll-call stretches taken out, distinct names in them, and names masked elsewhere. */
  roll_calls: number;
  names: number;
  masked: number;
  paragraphs: number;
  /** Paragraphs the text and the order left open, for the model. */
  pending: number;
  /** Of those, the ones the model could not place (its answer was too long even for one); a new run tries them again. */
  failed: number;
  job_id: number;
  /** 'ready': nothing started yet; 'waiting': its turn to be placed (transcripts placed one after another) has not come. */
  status: JobStatus | 'ready' | 'waiting';
  /** The week of the class, 0 when not known. */
  week: number;
  error?: { code: string; message: string };
  provider: string;
  model: string;
  input_tokens: number;
  output_tokens: number;
  created_at: number;
  finished_at: number;
  /** Present when one transcript is read. */
  items?: TranscriptParagraph[];
}

/** A paragraph of one of the course's transcripts, with where it was said. */
export interface Remark extends TranscriptParagraph {
  transcript_id: number;
  transcript_name: string;
  material_name: string;
}

/** What placing a transcript's open paragraphs is expected to take, before it starts: estimated tokens of runs that succeed at once. */
export interface TranscriptEstimate {
  paragraphs: number;
  runs: number;
  input_tokens: number;
  output_tokens: number;
}

/** What a course's transcripts say that its materials do not, with the course's memories about the exam. */
export interface Remarks {
  course_id: number;
  course_name: string;
  /** The course's memories about the exam that are on, its own and those for every course. */
  memories: Memory[];
  extra: Remark[];
}

/** One conversation of the AI chat. The sessions of a material are one tree. */
export interface ChatSession {
  id: number;
  course_id: number;
  material_id: number;
  /** The page on screen when it was started; a branch has that of the session it goes on from. */
  start_page: number;
  title: string;
  named: boolean;
  /** The session above it in the tree; 0 at a root. */
  parent_id: number;
  /** The answer of another session it goes on from; 0 for a new conversation. */
  branch_message_id: number;
  collapsed: boolean;
  messages: number;
  created_at: number;
  updated_at: number;
}

/**
 * Where an attachment was taken from: 'chat' is text quoted from the conversation (a reply), 'exam' a past exam
 * question the student asks about.
 */
export type ChatSource = 'pdf' | 'note' | 'transcript' | 'chat' | 'exam';

export interface ChatAttachment {
  id: number;
  kind: 'text' | 'image';
  source: ChatSource;
  /** Page of the original; 0 for a transcript and the conversation. */
  page: number;
  text?: string;
  media_type?: string;
}

export interface ChatMessage {
  id: number;
  session_id: number;
  role: 'user' | 'assistant';
  text: string;
  page: number;
  status: 'done' | 'stopped' | 'failed';
  /** A failed answer: the reason code. */
  error?: string;
  /** The pages the model was given with the question. */
  read_pages: number[];
  /** The pages the answer cites, every one of them among read_pages. */
  cites: number[];
  /** Excerpts of the course's other materials the model was given ("과목 전체 참고"). */
  refs: ChatRef[];
  /** The excerpts the answer cites ([#12 p.3]), every one of them among refs, in the order first cited. */
  ref_cites: ChatRef[];
  model?: string;
  created_at: number;
  attachments: ChatAttachment[];
}

/**
 * An excerpt given with a question: a page of another material of the course (its text, its note or a transcript),
 * or a question of the course's past exams (`exam`).
 */
export interface ChatRef {
  /** 0 for a past exam question. */
  material_id: number;
  /** The material's name when it was given; of a past exam question, "2024 2학기 기말 3번". */
  name: string;
  /** 0: a part of a text file, which has no pages. */
  page: number;
  source: 'material' | 'note' | 'transcript' | 'exam';
  /** The past exam question of an excerpt of source `exam`. */
  exam_id?: number;
  question_id?: number;
}

/** A session with its conversation: what it inherits from the session it branched from, and its own. */
export interface ChatDetail {
  session: ChatSession;
  inherited: ChatMessage[];
  messages: ChatMessage[];
  /** What the AI changed of the memory from this conversation. */
  memory: MemoryChange[];
}

/** An attachment of a question not sent yet. */
export interface DraftAttachment {
  kind: 'text' | 'image';
  source: ChatSource;
  page: number;
  text?: string;
  media_type?: string;
  /** A picture, base64 without the data: prefix. */
  data?: string;
}

/**
 * What a memory is about. For every course: who the student is (profile), how they like explanations (style), how and
 * when they study (habit). For one course: how well a concept is understood (concept), what they keep getting wrong
 * (mistake), how the exam is set (exam). For either: how lecture notes are written (note_rule), anything else (other).
 */
export type MemoryKind = 'profile' | 'style' | 'habit' | 'concept' | 'mistake' | 'exam' | 'note_rule' | 'other';

/** How well a concept is understood: 앎, 헷갈림, 모름. */
export type MemoryLevel = 'known' | 'confused' | 'unknown';

/**
 * Where a memory came from: the student wrote it, or the AI took it from a conversation, from marked past exam
 * answers, from a transcript or from a lecture note job.
 */
export type MemorySource = 'user' | 'chat' | 'exam' | 'transcript' | 'note';

/** What showed a memory: a conversation with the tutor (id: the session) or an answer to a past exam question (id: the question). */
export interface MemoryRef {
  kind: 'chat' | 'exam';
  id: number;
  /** A conversation's material, and the page it was started on. */
  material?: number;
  page?: number;
  /** A question's past exam. */
  exam?: number;
  label: string;
  at: number;
}

/** One short sentence the models are given about the student, for every course (course_id 0) or for one. */
export interface Memory {
  id: number;
  course_id: number;
  kind: MemoryKind;
  /** A concept or a mistake: what it is about. */
  concept: string;
  /** A concept: how well it is understood. */
  level: MemoryLevel | '';
  text: string;
  evidence: MemoryRef[];
  source: MemorySource;
  /** The AI may not change or delete it. */
  locked: boolean;
  /** Off: kept, but given to no model. */
  enabled: boolean;
  created_at: number;
  updated_at: number;
}

/** A change the AI made to the memory. */
export interface MemoryChange {
  id: number;
  course_id: number;
  memory_id: number;
  action: 'add' | 'update' | 'delete';
  kind: MemoryKind;
  concept: string;
  level: MemoryLevel | '';
  /** After the change; of a deletion, what was deleted. */
  text: string;
  /** What an update replaced: the text and the level it had. */
  before: string;
  before_level: MemoryLevel | '';
  source: Exclude<MemorySource, 'user'>;
  /** The conversation it came from and the message it is shown under; 0 when it came from elsewhere. */
  session_id: number;
  message_id: number;
  created_at: number;
}

export interface MemoryList {
  memories: Memory[];
  /** The AI keeps the memory by itself. */
  auto: boolean;
  /** The AI's latest changes, newest first. */
  recent: MemoryChange[];
}

/** A memory as the page sends it. */
export interface MemoryInput {
  course_id: number;
  kind: MemoryKind;
  concept: string;
  level: MemoryLevel | '';
  text: string;
  enabled: boolean;
  locked: boolean;
}

/** What a dropped file is: lecture material, a class transcript, a syllabus or a timetable picture. */
export type InboxKind = 'material' | 'transcript' | 'syllabus' | 'timetable';

/** Who settled a value of a waiting upload: the student, the rules, a model, or nobody yet (''). */
export type InboxBy = 'user' | 'rule' | 'model' | '';

/** A dropped file as the server received it. */
export interface InboxUpload {
  id: number;
  name: string;
  format: string;
  kind: InboxKind;
}

/**
 * A dropped file waiting to be applied, with where it seems to go. A course, week or material of 0 is not known;
 * `confidence` runs from 0 to 1 and the list comes least sure first.
 */
export interface InboxItem {
  id: number;
  name: string;
  format: 'pdf' | 'hwp' | 'pptx' | 'text' | 'srt' | 'vtt' | 'image';
  size: number;
  pages: number;
  /** The kinds the file may be, for the student to choose from. */
  kinds: InboxKind[];
  kind: InboxKind;
  kind_by: InboxBy;
  course_id: number;
  course_by: InboxBy;
  week: number;
  week_by: InboxBy;
  /** Why a transcript's week (or suggested_week) was guessed. */
  week_reason: string;
  /** The week a transcript's weak clues point at: shown as an estimate, not chosen; 0 when none. */
  suggested_week: number;
  /**
   * A transcript's lecture PDFs in the order the class went through them: materials of the course, then files waiting
   * here that will be ones (pair_item_ids).
   */
  material_ids: number[];
  pair_item_ids: number[];
  material_by: InboxBy;
  reason: string;
  confidence: number;
  /** The course has no week table yet. */
  no_week_table: boolean;
  /** When a transcript was recorded, "YYYY-MM-DD HH:MM" or a date. */
  taken_at: string;
  created_at: number;
}

export interface InboxWeek {
  week: number;
  date: string;
  topic: string;
}

export interface InboxCourse {
  id: number;
  name: string;
  weeks: InboxWeek[];
  /** The week table comes from a syllabus waiting here, not yet read for real. */
  from_syllabus: boolean;
  /** The course's PDFs a transcript may go with. */
  materials: { id: number; name: string; week: number }[];
}

export interface Inbox {
  items: InboxItem[];
  courses: InboxCourse[];
  /** The latest sorting job. */
  job: Job | null;
}

/** The student's correction: '' kind, 0 course, week -1 and null PDFs leave that to the guess; week 0 is no week. */
export interface InboxChoice {
  kind: InboxKind | '';
  course_id: number;
  week: number;
  material_ids: number[] | null;
}

/**
 * The week a transcript about to be uploaded seems to be of, and the PDFs of that week in the order of its row.
 * estimated: the clues are too weak to choose the PDFs for the student.
 */
export interface TranscriptGuess {
  week: number;
  confidence: number;
  estimated: boolean;
  by: 'rule' | 'model';
  /** What chose the notes: the words, a model, or nothing (the notes of the week). */
  notes_by: '' | 'words' | 'model';
  reason: string;
  material_ids: number[];
  taken_at: string;
}

/** What applying one upload did, or why it did not (code). */
export interface InboxResult {
  id: number;
  ok: boolean;
  code?: string;
  kind: InboxKind;
  course_id: number;
  material_id?: number;
  transcript_id?: number;
  /** The syllabus reading a syllabus or timetable picture started. */
  job_id?: number;
}

/** One line of an answer's stream. */
export type ChatEvent =
  | { type: 'question'; message: ChatMessage }
  /** What the question changed of the memory (it asked to remember or forget something); it comes before the answer. */
  | { type: 'memory'; memory: MemoryChange[] }
  | { type: 'text'; text: string }
  | { type: 'answer'; message: ChatMessage }
  /** The session, titled after its first answer; it comes a moment after the answer, which is complete without it. */
  | { type: 'title'; session: ChatSession }
  | { type: 'error'; code: string };

/** The kind of a past exam: 중간, 기말, 퀴즈 or another. */
export type PastKind = 'midterm' | 'final' | 'quiz' | 'other';

/** The kind of a past exam question, which decides how an answer to it is given and marked. */
export type PastQuestionKind = 'choice' | 'ox' | 'short' | 'blank' | 'essay' | 'code_output' | 'code';

/** A source of a past exam: a PDF, a picture of a page, or a text. */
export interface PastFile {
  id: number;
  name: string;
  kind: 'pdf' | 'image' | 'text';
  media_type?: string;
  pages: number;
  size: number;
}

/** The job that reads, or last read, the questions of a past exam. */
export interface PastJob {
  id: number;
  status: JobStatus;
  error?: { code: string; message: string };
  /** The question it reads again alone; 0: the whole set. */
  question_id: number;
  /** What a finished one found and took. */
  questions: number;
  model?: string;
  input_tokens: number;
  output_tokens: number;
}

/** One set of past exam questions of a course. */
export interface PastExam {
  id: number;
  course_id: number;
  name: string;
  /** How the set is called beside its questions: "2023 2학기 중간". */
  label: string;
  /** 0: not said. */
  year: number;
  /** '1', 'summer', '2', 'winter', or '' for none. */
  term: string;
  kind: PastKind;
  /** 'upload' (files), 'paste' (text typed or pasted in) or 'generated'. */
  origin: 'upload' | 'paste' | 'generated';
  /** Where the student says it is from: "에타", "직접 정리". */
  credit: string;
  created_at: number;
  files: PastFile[];
  /** The set can only be read by a model that reads pictures. */
  pictures: boolean;
  /**
   * Its place in the student's line of sets whose questions are to be read, 1 for the next; 0 when it does not wait.
   * The server starts the reading of the sets in the line a few at a time, with or without the page open.
   */
  waiting: number;
  /** The question it waits to read again alone; 0: the whole set. */
  wait_question: number;
  /** Its questions, and those of them by the last answer the student gave to each. */
  questions: number;
  answered: number;
  correct: number;
  wrong: number;
  job: PastJob | null;
  /** What the student asked of a generated set ("예상 문제"); absent for one uploaded or pasted. */
  plan?: PredictPlan;
}

/** The kinds of question the mix of a generated set is picked by. */
export type PredictGroup = 'choice' | 'ox' | 'short' | 'essay' | 'code';

export type PredictDifficulty = 'easy' | 'similar' | 'hard';

/** What the student asked of a generated set. */
export interface PredictPlan {
  weeks: number[];
  material_ids: number[];
  count: number;
  /** How many questions of each kind; `follow_past`: as the course's past exams have them. */
  mix: Partial<Record<PredictGroup, number>>;
  follow_past: boolean;
  difficulty: PredictDifficulty;
  /** More questions on the concepts the student's memory says they know poorly. */
  weak: boolean;
}

/** A generated set as the student asks for it: `mix` is the share of each kind, none to follow the past exams. */
export interface PredictRequest {
  provider: string;
  kind: PastKind;
  weeks: number[];
  material_ids: number[];
  count: number;
  mix?: Partial<Record<PredictGroup, number>>;
  difficulty: PredictDifficulty;
  weak: boolean;
}

/** A past question a written one is most like, as it was called when it was written. */
export interface PastSimilar {
  exam_id: number;
  question_id: number;
  /** Of its set: "2023 2학기 기말". */
  label: string;
  number: string;
}

/** Where a question is on a page of its source: fractions of the page's width and height from its top left. */
export interface PastRegion {
  page: number;
  x: number;
  y: number;
  w: number;
  h: number;
}

/** A question of a past exam. The answer fields are empty until `revealed`: in a sitting, before it is answered. */
export interface PastQuestion {
  id: number;
  exam_id: number;
  position: number;
  number: string;
  kind: PastQuestionKind;
  topic: string;
  points: number;
  /**
   * Markdown: the passage, code and tables. ⟦그림 N⟧ stands where its Nth figure is shown, ⟦(A)⟧ (or ⟦ ⟧) where a box
   * of the exam is to be filled in.
   */
  body: string;
  choices: string[];
  regions: PastRegion[];
  /** The figures it shows by itself, cut out of its source: ⟦그림 1⟧ is the first. */
  figures: PastRegion[];
  /** Its lines of a text source, from 1, inclusive; 0 for none. */
  line_from: number;
  line_to: number;
  /** Of a written ("예상") question: the pages of the course it is based on, and the past questions it is most like. */
  refs: ChatRef[];
  similar: PastSimilar[];
  edited: boolean;
  /** The exam gives an answer. */
  has_answer: boolean;
  /** An answer to it is marked at once by comparing, without a model. */
  instant: boolean;
  revealed: boolean;
  answer: string;
  explanation: string;
  /** A model answer a model wrote because the exam gives none ("추정"). */
  est_answer: string;
}

/** A question in a sitting or among the wrong ones, with the set it is of. */
export interface PastSolveQuestion extends PastQuestion {
  exam_label: string;
  exam_name: string;
  /** How its set came: 'generated' is a set of expected questions ("예상"). */
  exam_origin: PastExam['origin'];
  files: PastFile[];
  /** Its lines of a text source, as they are in it. */
  lines: string;
}

export type PastResult = 'correct' | 'partial' | 'wrong';

/** An answer given to a question in a sitting, as marked. */
export interface PastAttempt {
  id: number;
  run_id: number;
  question_id: number;
  answer: string;
  result: PastResult;
  /** 0 to 100. */
  score: number;
  /** By comparing with the exam's answer, by a model, or by the student. */
  graded_by: 'exact' | 'model' | 'self';
  /** Marked against a model answer a model wrote, not the exam's. */
  estimated: boolean;
  feedback: string;
  model_answer: string;
  refs: ChatRef[];
  /** The provider whose model marked it; an appeal is looked at by that model. */
  provider?: string;
  model?: string;
  input_tokens: number;
  output_tokens: number;
  created_at: number;
  /** The student's appeals of its marking ("이의 제기"), the oldest first. */
  appeals: PastAppeal[];
  /**
   * How a right answer was got, over every answer to its question: at the first try, on try `tries` after answers
   * that were not right, or made right by an appeal; '' when it is not right.
   */
  solved: '' | 'first' | 'retry' | 'appeal';
  tries: number;
}

/** An appeal of a marking: what the student wrote, and what a model made of it. */
export interface PastAppeal {
  id: number;
  /** What the student wrote; '' when nothing. */
  reason: string;
  /** accepted: the marking was changed ("인정"); upheld: it holds ("유지"). */
  outcome: 'accepted' | 'upheld';
  before_result: PastResult;
  before_score: number;
  after_result: PastResult;
  after_score: number;
  /** What the model said of the appeal, citing pages as "(자료명 p.N)". */
  reply: string;
  /** The model answer it corrected, before and after; both '' when it stood. */
  answer_before: string;
  answer_after: string;
  /** The pages of the course's materials the reply cites. */
  refs: ChatRef[];
  model?: string;
  input_tokens: number;
  output_tokens: number;
  created_at: number;
}

/** One sitting: questions asked in an order. */
export interface PastRun {
  id: number;
  course_id: number;
  mode: 'set' | 'mix' | 'wrong';
  exam_id: number;
  title: string;
  questions: number[];
  created_at: number;
  /** Questions answered in it, and those right or partly right by the last answer to each. */
  answered: number;
  correct: number;
  partial: number;
}

/** A course's past exams as its exam page shows them. */
export interface PastOverview {
  exams: PastExam[];
  runs: PastRun[];
  questions: number;
  answered: number;
  correct: number;
  wrong: number;
  topics: string[];
  years: number[];
}

/** A past exam with its questions and their answers; `text` is the text of a text source. */
export interface PastExamDetail {
  exam: PastExam;
  questions: PastQuestion[];
  text: string;
}

export interface PastSitting {
  run: PastRun;
  questions: PastSolveQuestion[];
  attempts: PastAttempt[];
}

export interface PastWrongItem {
  question: PastSolveQuestion;
  attempt: PastAttempt;
}

/** What the student says of a past exam. */
export interface PastMeta {
  name: string;
  year: number;
  term: string;
  kind: PastKind;
  credit: string;
}

/** A question as the student writes or changes it. */
export type PastQuestionEdit = Pick<
  PastQuestion,
  | 'number'
  | 'kind'
  | 'topic'
  | 'points'
  | 'body'
  | 'choices'
  | 'answer'
  | 'explanation'
  | 'regions'
  | 'figures'
  | 'line_from'
  | 'line_to'
>;

/** What a mix of past exam questions, or the wrong ones, is narrowed to. */
export interface PastRunRequest {
  mode: 'set' | 'mix' | 'wrong';
  exam_id?: number;
  exam_ids?: number[];
  years?: number[];
  kinds?: PastKind[];
  topics?: string[];
  types?: PastQuestionKind[];
  limit?: number;
}
