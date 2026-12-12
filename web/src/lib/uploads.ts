// Files dropped in all at once, from anywhere in the app. Each is sent on its own to wait for sorting
// (/api/inbox); nothing reaches a course before the student applies it on the inbox page.
import { ApiError } from './api.ts';
import type { Config, InboxUpload } from './model.ts';

export type UploadState = 'waiting' | 'uploading' | 'reading' | 'done' | 'skipped' | 'failed';

export interface UploadEntry {
  key: number;
  file: File;
  /** The course the file was dropped on; 0: none. */
  courseId: number;
  state: UploadState;
  /** Why it failed or was skipped; its code is the server's reason (messages.ts). */
  problem?: ApiError;
  result?: InboxUpload;
}

/** Reasons that sending the same file again cannot change. */
const FINAL = [
  'too_many_files',
  'audio_not_supported',
  'office_file',
  'hwp_password',
  'hwp_distribution',
  'hwp_old',
  'office_password',
  'ppt_old',
  'too_large',
  'unsupported_type',
  'no_text',
  'unreadable',
  'too_many_pages',
  'too_much_text',
  'not_utf8',
  'transcript_empty',
  'duplicate',
];

/** Whether a failed file may be sent again. */
export function retryable(entry: UploadEntry): boolean {
  return entry.state === 'failed' && !FINAL.includes(entry.problem?.code ?? '');
}

export type Limits = Pick<Config, 'upload_mb' | 'text_mb' | 'transcript_mb' | 'inbox_files'>;

const AUDIO = ['mp3', 'm4a', 'wav', 'aac', 'ogg', 'oga', 'opus', 'flac', 'wma', 'amr', '3gp', 'webm', 'mp4', 'mov'];
const OFFICE = ['doc', 'docx', 'key', 'xls', 'xlsx', 'odp', 'odt'];
/** A transcript may be longer than a text material. */
const TRANSCRIPT = ['txt', 'srt', 'vtt'];
/** Files a folder holds that nobody means to upload. */
const SYSTEM_FILES = ['thumbs.db', 'desktop.ini'];

function extension(name: string): string {
  const dot = name.lastIndexOf('.');
  return dot < 0 ? '' : name.slice(dot + 1).toLowerCase();
}

/**
 * Why a file is refused before it is sent, as the server's reason code, or '' when it may go. The server checks the
 * same and more (the content, not only the name); this only spares a long upload that would be refused.
 */
export function refusal(file: Pick<File, 'name' | 'size' | 'type'>, limits: Limits): string {
  const ext = extension(file.name);
  if (AUDIO.includes(ext) || file.type.startsWith('audio/') || file.type.startsWith('video/')) {
    return 'audio_not_supported';
  }
  if (OFFICE.includes(ext)) return 'office_file';
  if (ext === 'ppt') return 'ppt_old';
  const mb = TRANSCRIPT.includes(ext) ? limits.transcript_mb : ext === 'md' ? limits.text_mb : limits.upload_mb;
  if (file.size > mb * 1024 * 1024) return 'too_large';
  return '';
}

/** Hidden and system files in a dropped folder, which are left out. */
export function ignored(name: string): boolean {
  return name.startsWith('.') || SYSTEM_FILES.includes(name.toLowerCase());
}

/** A file's time as the server takes it: "YYYY-MM-DDTHH:MM" in the student's own time zone. */
export function fileTime(ms: number): string {
  if (!ms) return '';
  const d = new Date(ms);
  const two = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}T${two(d.getHours())}:${two(d.getMinutes())}`;
}

/** How deep into a dropped folder files are looked for, and how many are taken at most. */
const MAX_DEPTH = 6;
const MAX_FOUND = 500;

function fileOf(entry: FileSystemFileEntry): Promise<File> {
  const { promise, resolve, reject } = Promise.withResolvers<File>();
  entry.file(resolve, reject);
  return promise;
}

function readBatch(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
  const { promise, resolve, reject } = Promise.withResolvers<FileSystemEntry[]>();
  reader.readEntries(resolve, reject);
  return promise;
}

async function walk(entry: FileSystemEntry, depth: number, out: File[]): Promise<void> {
  if (out.length >= MAX_FOUND || ignored(entry.name)) return;
  if (entry.isFile) {
    out.push(await fileOf(entry as FileSystemFileEntry));
    return;
  }
  if (!entry.isDirectory || depth >= MAX_DEPTH) return;
  const reader = (entry as FileSystemDirectoryEntry).createReader();
  // A directory is read in batches until an empty one.
  for (;;) {
    const batch = await readBatch(reader);
    if (batch.length === 0) return;
    for (const child of batch) await walk(child, depth + 1, out);
  }
}

/** The files of a drop, with the files inside any dropped folder. */
export async function droppedFiles(data: DataTransfer): Promise<File[]> {
  // The entries must be taken before the first await: the drop's data is gone after the event.
  const entries: FileSystemEntry[] = [];
  const loose: File[] = [];
  for (const item of Array.from(data.items)) {
    if (item.kind !== 'file') continue;
    const entry = item.webkitGetAsEntry?.();
    if (entry) {
      entries.push(entry);
      continue;
    }
    const file = item.getAsFile();
    if (file) loose.push(file);
  }
  if (entries.length === 0 && loose.length === 0) return Array.from(data.files);
  const out = [...loose];
  for (const entry of entries) {
    try {
      await walk(entry, 0, out);
    } catch {
      // An entry that cannot be read (moved meanwhile, no permission) is left out.
    }
  }
  return out;
}

/** Whether a drag carries files (not text or a link from the page). */
export function carriesFiles(data: DataTransfer | null): boolean {
  return data?.types.includes('Files') ?? false;
}

type Sender = (file: File, courseId: number, modified: string, onSent: () => void) => Promise<InboxUpload>;

/**
 * The files being sent, a few at a time, in the order they were dropped. The page reads it with
 * useSyncExternalStore: every change replaces `entries`.
 */
export class UploadQueue {
  entries: readonly UploadEntry[] = [];
  /** How many files have arrived, so a page showing the inbox knows to read it again. */
  arrived = 0;
  private next = 1;
  private running = 0;
  private readonly listeners = new Set<() => void>();

  constructor(
    private readonly send: Sender,
    private readonly parallel = 2,
  ) {}

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  snapshot = (): readonly UploadEntry[] => this.entries;

  private update(key: number, patch: Partial<UploadEntry>): void {
    this.entries = this.entries.map((e) => (e.key === key ? { ...e, ...patch } : e));
    for (const listener of this.listeners) listener();
  }

  /**
   * Queues the files of one drop. Files over the per-drop limit, and files refused by name or size, fail at once with
   * their reason; the others go one after another.
   */
  add(files: readonly File[], courseId: number, limits: Limits): void {
    const added = files.map((file, i): UploadEntry => {
      const code = i >= limits.inbox_files ? 'too_many_files' : refusal(file, limits);
      const entry: UploadEntry = { key: this.next++, file, courseId, state: 'waiting' };
      return code ? { ...entry, state: 'failed', problem: new ApiError(0, code) } : entry;
    });
    if (added.length === 0) return;
    this.entries = [...this.entries, ...added];
    for (const listener of this.listeners) listener();
    this.pump();
  }

  /** Sends a failed file again, unless the reason it failed would not change. */
  retry(key: number): void {
    const entry = this.entries.find((e) => e.key === key);
    if (!entry || !retryable(entry)) return;
    this.update(key, { state: 'waiting', problem: undefined });
    this.pump();
  }

  /** Takes the finished files (arrived, skipped, failed) off the list. */
  clearFinished(): void {
    this.entries = this.entries.filter(
      (e) => e.state === 'waiting' || e.state === 'uploading' || e.state === 'reading',
    );
    for (const listener of this.listeners) listener();
  }

  private pump(): void {
    while (this.running < this.parallel) {
      const entry = this.entries.find((e) => e.state === 'waiting');
      if (!entry) return;
      this.running++;
      this.update(entry.key, { state: 'uploading' });
      void this.run(entry);
    }
  }

  private async run(entry: UploadEntry): Promise<void> {
    try {
      const result = await this.send(entry.file, entry.courseId, fileTime(entry.file.lastModified), () =>
        this.update(entry.key, { state: 'reading' }),
      );
      this.arrived++;
      this.update(entry.key, { state: 'done', result });
    } catch (failure) {
      const problem = failure instanceof ApiError ? failure : new ApiError(0, 'unknown');
      this.update(entry.key, { state: problem.code === 'duplicate' ? 'skipped' : 'failed', problem });
    } finally {
      this.running--;
      this.pump();
    }
  }
}
