// Shapes of the server's JSON (internal/study/web). Times are Unix milliseconds.

export interface Provider {
  name: string;
  label: string;
  default_model: string;
}

export interface Config {
  providers: Provider[];
  google_login: boolean;
  /** True only when the server is a dev build; the page then offers the test login. */
  dev_login: boolean;
  /** True when the page runs in the desktop app, against its own local backend. */
  desktop: boolean;
  upload_mb: number;
  pdf_pages: number;
  materials_per_job: number;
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
}

export interface Course {
  id: number;
  name: string;
  created_at: number;
  materials: number;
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
}

export type JobStatus = 'queued' | 'running' | 'done' | 'failed';

export interface JobResult {
  title: string;
  /** Present when one job is read; a list leaves it out. */
  notes_md?: string;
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
  status: JobStatus;
  error?: { code: string; message: string };
  result?: JobResult;
  created_at: number;
  started_at: number;
  finished_at: number;
}

export interface CourseDetail extends Course {
  material_list: Material[];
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

export interface WidgetToken {
  id: number;
  name: string;
  last4: string;
  created_at: number;
  last_used_at: number;
  /** Only in the answer to the request that created the token. */
  token?: string;
}
