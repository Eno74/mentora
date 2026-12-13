import {
  type CSSProperties,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useReducer,
  useRef,
  useState,
} from 'react';
import { api } from '../lib/api.ts';
import { askButtonAt, type Box, boxOnScreen } from '../lib/ask.ts';
import { ChatPanel } from '../lib/ChatPanel.tsx';
import { CHAT_CLOSED_KEY, PANEL_TAB_KEY, tutorOpenAsked, tutorOpened, useChatDraft } from '../lib/chatDraft.ts';
import { MAX_DRAFTS, MAX_QUOTE } from '../lib/chat.ts';
import {
  blockAtLine,
  blocksOfPage,
  initialLecture,
  type LectureAction,
  type LectureState,
  lectureReducer,
  loadLook,
  type NotePlace,
  openingView,
  pageLabel,
  readingLine,
  saveSplit,
  saveView,
  scrollsPane,
  type View,
} from '../lib/lecture.ts';
import { LectureTools, NoteEditButton } from '../lib/LectureTools.tsx';
import { MaterialTabs } from '../lib/MaterialTabs.tsx';
import type { MenuItem } from '../lib/Menu.tsx';
import { dateTime, failureText, modelText, pdfReasonText, problemText, statusText } from '../lib/messages.ts';
import {
  type Config,
  type DraftAttachment,
  documentType,
  type LectureNote,
  type MaterialDetail,
  type NoteBlock,
  type NoteTag,
  type PlaceView,
  paged,
  type StoredKey,
  type Transcript,
} from '../lib/model.ts';
import { Notes } from '../lib/Notes.tsx';
import { PdfView, type Region, type RegionMark } from '../lib/PdfView.tsx';
import { NoteZoom, PdfZoom } from '../lib/PdfZoom.tsx';
import { Dialog } from '../lib/popup.tsx';
import { RemarkList, type ShownRemark } from '../lib/Remarks.tsx';
import {
  BAR_WIDTH,
  CHAT_DEFAULT,
  CHAT_KEY,
  CHAT_MIN,
  chatDocks,
  chatWidth,
  clampChat,
  clampSplit,
  loadShare,
  SPLIT_DEFAULT,
  SPLIT_RATIO_KEY,
  saveShare,
  splitAt,
} from '../lib/resize.ts';
import { PanelBody, type PanelTab, type PanelTabInfo, SidePanel } from '../lib/SidePanel.tsx';
import { Splitter } from '../lib/Splitter.tsx';
import { useTextPick } from '../lib/textPick.ts';
import { Glyph, LectureCourse, ShellCourse, SidebarFold } from '../lib/shell.tsx';
import { classPages, classPagesText, isPlacing, kindCounts, remarksOfPages } from '../lib/transcript.ts';
import {
  loadNoteScale,
  loadZoom,
  saveNoteScale,
  saveZoom,
  stepNoteScale,
  stepZoom,
  type Zoom,
  zoomScale,
} from '../lib/zoom.ts';
import { MaterialTranscripts } from './Transcripts.tsx';

const POLL_MS = 2000;
/**
 * The room of the lecture is the window less the sidebar (folded away on the lecture unless the student opens it) and
 * less the chat panel docked beside it, at the width it really has. Below SPLIT_MIN_WIDTH of room the PDF and the
 * note are tabs; from it on they can be side by side: from a window of 960 with the chat closed or as a sheet, and
 * with the chat docked from 960 plus its width. The chat docks while it leaves the lecture CONTENT_MIN of the window
 * (see resize.ts); the bars between the columns change their widths, each keeping its least width.
 */
const SPLIT_MIN_WIDTH = 960;
/** How long the reader has to stay put before the reading place is sent. */
const PLACE_SAVE_MS = 3000;
/** Steps of the arrow keys on a bar, in pixels (with Shift: the big step). */
const KEY_STEP = 24;
const KEY_STEP_BIG = 96;

/**
 * A selection or a cut-out region that can be asked about. Its "질문하기" button stays beside it, also while it is
 * scrolled, until it is asked about, Esc is pressed, the pointer goes down anywhere else, or something else is picked.
 */
interface Ask {
  attachment: DraftAttachment;
  /** The selected text (a copy of the selection's range, which the browser may change). */
  range?: Range;
  /** The region cut out, marked on its page meanwhile. */
  mark?: RegionMark;
}

const windowWidth = () => document.documentElement.clientWidth;

const noBlocks: NoteBlock[] = [];

/** The professor's words of pages `from` to `to` of the material, for a list; the transcript is named when there are several. */
function pageRemarks(transcripts: readonly Transcript[], materialId: number, from: number, to: number): ShownRemark[] {
  return remarksOfPages(transcripts, materialId, from, to).map((r) => ({
    ...r,
    id: `${r.transcriptId}:${r.seq}`,
    where: transcripts.length > 1 ? r.transcript : undefined,
    week: r.week,
  }));
}

/**
 * Why an HWP document or a presentation is shown as its text and not as it looks (its PDF), with a way to try again
 * after a failure.
 */
function PdfStateNotice({ material, refresh }: { material: MaterialDetail; refresh: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState('');
  if (material.kind !== 'text' || (material.pdf_state !== 'pending' && material.pdf_state !== 'failed')) return null;
  if (material.pdf_state === 'pending') {
    return <p className="notice">원래 모양(PDF)으로 바꾸는 중입니다. 다 되면 원문이 원래 모양으로 보입니다.</p>;
  }
  const retry = async () => {
    setBusy(true);
    setProblem('');
    try {
      await api.convertMaterial(material.id);
      await refresh();
    } catch (failure) {
      setProblem(problemText(failure));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="notice">
      <p>원래 모양(PDF)으로 바꾸지 못해 글자만 보여 줍니다. {pdfReasonText(material.pdf_reason)}.</p>
      <button type="button" className="button" disabled={busy} onClick={retry}>
        {busy ? '바꾸는 중…' : '다시 바꿔 보기'}
      </button>
      {problem && <p className="error">{problem}</p>}
    </div>
  );
}

/**
 * A lecture: the original PDF and its note, as tabs or side by side, kept at the same place. Tab switches between
 * them (Shift+Tab still moves the focus); a page label in the note opens that page of the PDF. Beside them a panel of
 * tabs: the note's pages (요약), the AI tutor, and what the professor said at the page on screen with the class
 * transcripts (녹취). `at` opens a page of the PDF (#/materials/7/12).
 */
export function LecturePage({ id, config, at }: { id: number; config: Config; at?: number }) {
  const [material, setMaterial] = useState<MaterialDetail | null>(null);
  const [transcripts, setTranscripts] = useState<Transcript[]>([]);
  const [note, setNote] = useState<LectureNote | null>(null);
  const [noteId, setNoteId] = useState<number | null>(null);
  const [keys, setKeys] = useState<StoredKey[]>([]);
  const [provider, setProvider] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  // How lectures are shown, the same for every material (see LectureLook): read once as this one opens.
  const [look] = useState(loadLook);
  const [splitWanted, setSplitWanted] = useState(look.split);
  const [wide, setWide] = useState(false);
  const area = useRef<HTMLDivElement>(null);
  const pdfSide = useRef<HTMLElement>(null);
  const noteSide = useRef<HTMLElement>(null);
  const notePane = useRef<HTMLDivElement>(null);
  const layout = useRef<HTMLDivElement>(null);
  const [view, setView] = useState(windowWidth);
  // The chat's share of the window and the PDF's share of the two columns, as dragged (null: never dragged).
  const [chatShare, setChatShare] = useState(() => loadShare(CHAT_KEY));
  const [splitShare, setSplitShare] = useState(() => loadShare(SPLIT_RATIO_KEY) ?? SPLIT_DEFAULT);
  // A bar is being dragged: the PDF is drawn again once it ends. The dragged width is kept here until then.
  const [resizing, setResizing] = useState(false);
  const dragged = useRef(0);
  const chatPx = chatWidth(view, chatShare);
  const sheet = !chatDocks(view, chatPx);
  const [docked, setDocked] = useState(() => localStorage.getItem(CHAT_CLOSED_KEY) !== '1');
  // A past exam question sent here to be asked about opens the tutor, also where it is a sheet.
  const [sheetOpen, setSheetOpen] = useState(() => tutorOpenAsked(id));
  useEffect(() => tutorOpened(id), [id]);
  const [panelTab, setPanelTab] = useState<PanelTab>(() => {
    const kept = localStorage.getItem(PANEL_TAB_KEY);
    return kept === 'summary' || kept === 'transcripts' ? kept : 'tutor';
  });
  // The question being written to the tutor and its attachments, of this material: kept here and in sessionStorage,
  // as the panel is gone while folded and mounts again when it turns into a sheet or back.
  const [chatDraft, setChatDraft] = useChatDraft(id);
  const drafts = chatDraft.attachments;
  const [askFocus, setAskFocus] = useState(0);
  const [pending, setPending] = useState<Ask | null>(null);
  const picked = useRef(pending);
  picked.current = pending;
  const [regionMode, setRegionMode] = useState(false);
  // The PDF's zoom, kept for the material (null: as wide as its pane), and the scale that fits the pane.
  const [zoom, setZoom] = useState(() => loadZoom(id));
  const [fit, setFit] = useState<number | null>(null);
  const keepZoom = useCallback(
    (next: Zoom) => {
      setZoom(next);
      saveZoom(id, next);
    },
    [id],
  );
  // The PDF's first page at its own size (its width at a zoom of 1), once read: the note's pages are as wide as the
  // PDF's pages are shown.
  const [pageBase, setPageBase] = useState(0);
  // The size of the note's text, kept for the material.
  const [noteScale, setNoteScale] = useState(() => loadNoteScale(id));
  const keepNoteScale = useCallback(
    (next: number) => {
      setNoteScale(next);
      saveNoteScale(id, next);
    },
    [id],
  );
  const [noteMenu, setNoteMenu] = useState(false);
  // Something scrolled: the "질문하기" button is placed again beside what it asks about.
  const [, scrolled] = useReducer((n: number) => n + 1, 0);
  const chatOpen = sheet ? sheetOpen : docked;
  const fold = useContext(SidebarFold);
  const shellCourse = useContext(LectureCourse);
  const setShellCourse = useContext(ShellCourse);

  const blocks = note?.blocks ?? noBlocks;
  // The folded pages (background, meta) of the note on screen that the reader opened.
  const [unfolded, setUnfolded] = useState<{ note: number; blocks: ReadonlySet<number> }>(noUnfolded);
  const opened = note && unfolded.note === note.id ? unfolded.blocks : noUnfolded.blocks;
  const toggleFold = (index: number) => {
    if (!note) return;
    const next = new Set(opened);
    if (!next.delete(index)) next.add(index);
    setUnfolded({ note: note.id, blocks: next });
  };
  const split = wide && splitWanted;
  const [state, dispatch] = useReducer(
    (s: LectureState, a: LectureAction) => lectureReducer(blocks, split, s, a),
    look.view,
    initialLecture,
  );

  const loadMaterial = useCallback(async () => {
    try {
      const m = await api.material(id);
      setMaterial(m);
      setNoteId((current) => current ?? m.notes.find((n) => n.status === 'done')?.id ?? m.notes[0]?.id ?? null);
      setError('');
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [id]);

  // The app lists the lecture's course beside it.
  const courseId = material?.course_id ?? 0;
  useEffect(() => {
    if (courseId !== 0) setShellCourse(courseId);
  }, [courseId, setShellCourse]);

  // An HWP document or a presentation being converted turns into its PDF here when that is done.
  const converting = material?.pdf_state === 'pending' && material.kind === 'text';
  useEffect(() => {
    if (!converting) return;
    const timer = window.setInterval(() => void loadMaterial(), 5000);
    return () => window.clearInterval(timer);
  }, [converting, loadMaterial]);

  const loadNote = useCallback(async () => {
    if (noteId === null) return;
    try {
      setNote(await api.note(noteId));
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [noteId]);

  useEffect(() => {
    void loadMaterial();
    api.keys().then(
      (list) => {
        setKeys(list);
        setProvider((current) => current || (list[0]?.provider ?? ''));
      },
      () => {},
    );
  }, [loadMaterial]);

  useEffect(() => {
    void loadNote();
  }, [loadNote]);

  // The paragraphs of every transcript, read again only when one was added, removed or placed further.
  const transcriptState = material?.transcripts.map((t) => `${t.id}:${t.status}:${t.pending}`).join(',') ?? '';
  // biome-ignore lint/correctness/useExhaustiveDependencies: transcriptState is what says the list changed
  useEffect(() => {
    if (!material) return;
    let cancelled = false;
    Promise.all(material.transcripts.map((t) => api.transcript(t.id))).then(
      (list) => {
        if (!cancelled) setTranscripts(list);
      },
      (failure) => {
        if (!cancelled) setError(problemText(failure));
      },
    );
    return () => {
      cancelled = true;
    };
  }, [transcriptState]);

  // While a transcript is being placed, ask again; its paragraphs are read again as they are placed.
  const placing = material?.transcripts.some(isPlacing) ?? false;
  useEffect(() => {
    if (!placing) return;
    const timer = window.setInterval(() => void loadMaterial(), POLL_MS);
    return () => window.clearInterval(timer);
  }, [placing, loadMaterial]);

  // While the note is being written, ask again; finished parts show up as they are saved.
  const active = note?.status === 'queued' || note?.status === 'running';
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => {
      void loadNote();
      void loadMaterial();
    }, POLL_MS);
    return () => window.clearInterval(timer);
  }, [active, loadNote, loadMaterial]);

  // The lecture area decides between tabs and side by side by its own width. It exists once the material is loaded.
  const loaded = material !== null;

  // Side by side the note follows the PDF as the PDF is scrolled or a page is opened; it is brought to the PDF's page
  // also as it is read in (after the material, so after the PDF went to the page asked for), as it is written further,
  // and as the sides come side by side. Only while the PDF leads: a reader who moved the note leads with it.
  const noteBlocks = blocks.length;
  useEffect(() => {
    if (split && noteBlocks > 0) dispatch({ type: 'follow' });
  }, [split, noteBlocks]);

  // An address with a page (a source in the tutor's answer, the course's collection of remarks) opens that page of the
  // PDF; side by side the note goes along, once it is read.
  useEffect(() => {
    if (loaded && at !== undefined) dispatch({ type: 'open-page', page: at });
  }, [loaded, at]);

  // Without one, the lecture opens where it was left (kept on the server, so on any device): once the material and
  // its note are read, the PDF goes back to its page and how far down it, the note to its paragraph. It opens on the
  // side kept for every lecture, or the PDF if it has no note.
  const restored = useRef(false);
  // The PDF's position as last scrolled: the page at the top of its pane and how far down it.
  const pdfTop = useRef({ page: 1, within: 0 });
  const noteReady = noteId === null || note !== null;
  useEffect(() => {
    if (!material || !noteReady || restored.current) return;
    restored.current = true;
    if (at !== undefined) return;
    const view = openingView(look, material.notes.length > 0);
    const kept = material.place;
    if (!kept) {
      dispatch({ type: 'lead', view });
      return;
    }
    pdfTop.current = { page: kept.page, within: kept.within };
    dispatch({
      type: 'restore',
      page: kept.page,
      within: kept.within,
      place: kept.block >= 0 ? { block: kept.block, paragraph: kept.paragraph } : null,
      view,
    });
  }, [material, noteReady, at, look]);

  // The side kept for every lecture is chosen by the tabs and Tab (see switchTo), and by turning side by side off on
  // the side that leads; not by a page label or a link opening the PDF. A material without a note keeps nothing.
  const hasNote = (material?.notes.length ?? 0) > 0;

  // The place is kept a few seconds after the reader stops, and at once as the page is hidden or left.
  const reading = useRef({ page: 1, within: 0, block: -1, paragraph: 0, view: 'pdf' as PlaceView });
  reading.current = {
    page: material?.kind === 'pdf' ? pdfTop.current.page : state.page,
    within: material?.kind === 'pdf' ? pdfTop.current.within : 0,
    block: state.place?.block ?? -1,
    paragraph: state.place?.paragraph ?? 0,
    view: split ? 'split' : state.view,
  };
  const unsaved = useRef(false);
  const saveTimer = useRef(0);
  const flush = useCallback(
    (leaving: boolean) => {
      window.clearTimeout(saveTimer.current);
      if (!unsaved.current) return;
      unsaved.current = false;
      api.savePlace(id, reading.current, leaving).catch(() => {
        // A place not kept only means the lecture opens a little further back next time.
      });
    },
    [id],
  );
  const keepPlace = useCallback(() => {
    if (!restored.current) return;
    unsaved.current = true;
    window.clearTimeout(saveTimer.current);
    saveTimer.current = window.setTimeout(() => flush(false), PLACE_SAVE_MS);
  }, [flush]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: a change of any of these is a new place
  useEffect(keepPlace, [state.page, state.place, state.view, split, keepPlace]);
  useEffect(() => {
    const onHide = () => {
      if (document.visibilityState === 'hidden') flush(true);
    };
    const onLeave = () => flush(true);
    document.addEventListener('visibilitychange', onHide);
    window.addEventListener('pagehide', onLeave);
    return () => {
      document.removeEventListener('visibilitychange', onHide);
      window.removeEventListener('pagehide', onLeave);
      // Another screen of the app: the lecture is left.
      flush(true);
    };
  }, [flush]);
  useLayoutEffect(() => {
    const el = area.current;
    if (!loaded || !el) return;
    const main = el.closest('main');
    if (!main) return;
    const measure = () => {
      const docked = main.querySelector<HTMLElement>('.chat-panel:not(.chat-sheet)');
      setWide(main.clientWidth - (docked?.offsetWidth ?? 0) >= SPLIT_MIN_WIDTH);
    };
    const observer = new ResizeObserver(measure);
    // The page follows the window and the sidebar; the lecture area follows the chat panel opening and closing.
    observer.observe(main);
    observer.observe(el);
    return () => observer.disconnect();
  }, [loaded]);

  // The tools sit in the head line of the side on screen (the PDF's when both are); as tabs they move with the view,
  // and the control that moved them keeps the focus in their new place.
  const refocus = useRef<string | null>(null);
  const keepToolFocus = useCallback(() => {
    const el = document.activeElement;
    refocus.current = el instanceof HTMLElement && el.closest('.lecture-tools') ? (el.dataset.tool ?? null) : null;
  }, []);
  useLayoutEffect(() => {
    const name = refocus.current;
    refocus.current = null;
    if (!name) return;
    const el = layout.current?.querySelector<HTMLElement>(`.lecture-tools [data-tool="${name}"]`);
    if (el && el !== document.activeElement) el.focus();
  });

  const switchTo = useCallback(
    (to: View) => {
      if (!split) keepToolFocus();
      dispatch({ type: 'switch', to });
      if (hasNote) saveView(to);
      if (split) (to === 'pdf' ? pdfSide : noteSide).current?.focus({ preventScroll: true });
    },
    [split, hasNote, keepToolFocus],
  );

  // The shortcut. Shift+Tab is left alone, so the focus can still be moved by keyboard; so is Tab in a text field and
  // in the side panel's content, where Tab walks its controls (the session tree's nodes, the answers' buttons).
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Tab' || event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) return;
      const target = event.target as HTMLElement | null;
      if (target?.closest('input, textarea, select, [contenteditable="true"], .panel-body')) return;
      event.preventDefault();
      switchTo(state.view === 'pdf' ? 'note' : 'pdf');
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [state.view, switchTo]);

  // Ctrl (⌘) with + and − size the side that leads a step (the PDF's zoom, the note's text), and with 0 set it back
  // (the PDF fitted to its pane, the note's text at 100%), instead of the browser zooming the whole page.
  const sizing: View | null =
    state.view === 'note' && note !== null
      ? 'note'
      : material?.kind === 'pdf' && (split || state.view === 'pdf')
        ? 'pdf'
        : null;
  useEffect(() => {
    if (!sizing) return;
    const onKey = (event: KeyboardEvent) => {
      if (!(event.ctrlKey || event.metaKey) || event.altKey) return;
      const key = event.code === 'NumpadAdd' ? '+' : event.code === 'NumpadSubtract' ? '-' : event.key;
      const direction = key === '+' || key === '=' ? 1 : key === '-' || key === '_' ? -1 : 0;
      const reset = key === '0' || event.code === 'Numpad0';
      if (direction === 0 && !reset) return;
      event.preventDefault();
      if (sizing === 'note') {
        const next = reset ? 1 : stepNoteScale(noteScale, direction === 1 ? 1 : -1);
        if (next !== undefined) keepNoteScale(next);
        return;
      }
      const scale = zoomScale(zoom, fit);
      const next = reset ? null : stepZoom(scale, direction === 1 ? 1 : -1, fit);
      if (next !== undefined) keepZoom(next);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [sizing, zoom, fit, keepZoom, noteScale, keepNoteScale]);

  useEffect(() => {
    const onResize = () => setView(windowWidth());
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);

  // Text selected in the lecture can be asked about (see textPick.ts); selecting nothing of it lets go of picked text
  // but not of a region cut out.
  useTextPick(layout, (pick) => setPending(pick ?? ((p) => (p?.attachment.kind === 'text' ? null : p))));
  useEffect(() => {
    // The pointer going down anywhere but on the button lets go of what was picked; a drag that picks something new
    // picks it when the pointer is released (above, or the region's own handler).
    const onPress = (event: Event) => {
      if ((event.target as Element | null)?.closest?.('.ask-button')) return;
      setPending(null);
    };
    // Esc lets go of what was picked, and of region mode.
    const onEscape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      if (picked.current?.range) window.getSelection()?.removeAllRanges();
      setPending(null);
      setRegionMode(false);
    };
    document.addEventListener('pointerdown', onPress, true);
    document.addEventListener('keydown', onEscape);
    return () => {
      document.removeEventListener('pointerdown', onPress, true);
      document.removeEventListener('keydown', onEscape);
    };
  }, []);

  // While something is picked, its button follows it as the panes or the page scroll.
  useEffect(() => {
    if (!pending) return;
    document.addEventListener('scroll', scrolled, { capture: true, passive: true });
    return () => document.removeEventListener('scroll', scrolled, { capture: true });
  }, [pending]);

  // Bring the note to the paragraph the state points at.
  // biome-ignore lint/correctness/useExhaustiveDependencies: moves only when asked to
  useEffect(() => {
    if (!scrollsPane(state, 'note') || !state.place) return;
    showInNote(notePane.current, state.place);
  }, [state.scroll]);

  // When the note changes width (a bar dragged, the window resized), its text flows anew; the paragraph at the top
  // stays at the top.
  const place = useRef(state.place);
  place.current = state.place;
  useEffect(() => {
    const box = notePane.current;
    if (!loaded || !box) return;
    let width = box.clientWidth;
    const observer = new ResizeObserver(() => {
      if (box.clientWidth === width) return;
      width = box.clientWidth;
      if (width > 0 && place.current) showInNote(box, place.current);
    });
    observer.observe(box);
    return () => observer.disconnect();
  }, [loaded]);

  // The note's pages are as wide as the PDF's are shown at a zoom (as wide as the pane while it is fitted, and for a
  // material with no PDF). When they change width, or the note's text its size, the paragraph at the top stays there.
  const pageWidth = material?.kind === 'pdf' && zoom !== null && pageBase > 0 ? Math.round(pageBase * zoom) : null;
  // biome-ignore lint/correctness/useExhaustiveDependencies: moves only when these change
  useLayoutEffect(() => {
    if (place.current) showInNote(notePane.current, place.current);
  }, [noteScale, pageWidth]);

  // The paragraph at the top of the note pane (a block's first paragraph starts at the block, with its page label),
  // and the block on the reading line, which the PDF follows.
  const onNoteScroll = () => {
    const box = notePane.current;
    if (!box || blocks.length === 0) return;
    const line = box.scrollTop + 8;
    const elements = [...box.querySelectorAll<HTMLElement>('[data-block]')];
    const tops = elements.map((el) => offsetIn(box, el));
    let place: NotePlace = { block: 0, paragraph: 0 };
    elements.forEach((block, i) => {
      if ((tops[i] ?? line + 1) > line) return;
      const index = Number(block.dataset.block);
      place = { block: index, paragraph: 0 };
      paragraphs(box, index).forEach((p, paragraph) => {
        if (paragraph > 0 && offsetIn(box, p) <= line) place = { block: index, paragraph };
      });
    });
    const at = blockAtLine(tops, readingLine(box.scrollTop, box.clientHeight, box.scrollHeight));
    const reading = Number(elements[at]?.dataset.block ?? 0);
    dispatch({ type: 'note-scrolled', place, reading });
  };

  // Back to the course, and the course's materials open as tabs. While another tab of the course is read, the row
  // stays as it was (the app knows the course already), so switching tabs does not make it blink.
  const tabsCourse = material?.course_id ?? (shellCourse?.material_list.some((m) => m.id === id) ? shellCourse.id : 0);
  const crumb = (panelButton: ReactNode) => (
    <div className="lecture-crumb">
      {fold?.folded && (
        <button
          type="button"
          className="icon-button side-unfold"
          aria-label="사이드바 펼치기"
          title="사이드바 펼치기"
          onClick={fold.open}
        >
          <Glyph name="panelLeft" />
        </button>
      )}
      {tabsCourse !== 0 && (
        <a
          className="lecture-back"
          href={`#/courses/${tabsCourse}`}
          title={`${material?.course_name ?? shellCourse?.name ?? ''} 홈으로`}
        >
          <Glyph name="back" size={16} />
          <span className="lecture-back-name">{material?.course_name ?? shellCourse?.name}</span>
        </a>
      )}
      {tabsCourse !== 0 && (
        <MaterialTabs
          key={tabsCourse}
          courseId={tabsCourse}
          current={{ kind: 'material', id }}
          currentName={material?.name ?? ''}
          course={shellCourse}
        />
      )}
      {panelButton}
    </div>
  );
  const layoutClass = chatOpen && !sheet ? 'lecture-layout chat-docked' : 'lecture-layout';
  const layoutStyle = { '--chat-w': `${chatPx}px` } as CSSProperties;

  if (material === null) {
    return (
      <div className={layoutClass} ref={layout} style={layoutStyle}>
        <div className="lecture-main">
          {crumb(null)}
          {error ? (
            <p className="error">
              {error} <a href="#/">과목 목록으로</a>
            </p>
          ) : (
            <p className="muted">불러오는 중…</p>
          )}
        </div>
      </div>
    );
  }

  const providerLabel = (name: string) => config.providers.find((p) => p.name === name)?.label ?? name;
  const act = async (work: () => Promise<LectureNote>) => {
    setBusy(true);
    setError('');
    try {
      const n = await work();
      setNoteId(n.id);
      setNote(n);
      await loadMaterial();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };
  const cancel = async () => {
    if (!note) return;
    try {
      await api.cancelJob(note.job_id);
      await loadNote();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  const setChatOpen = (open: boolean) => {
    if (sheet) {
      setSheetOpen(open);
      return;
    }
    setDocked(open);
    localStorage.setItem(CHAT_CLOSED_KEY, open ? '0' : '1');
  };
  const openTab = (tab: PanelTab) => {
    setPanelTab(tab);
    localStorage.setItem(PANEL_TAB_KEY, tab);
    setChatOpen(true);
  };
  const attachDraft = (draft: DraftAttachment) =>
    setChatDraft((d) => ({ ...d, attachments: [...d.attachments, draft].slice(-MAX_DRAFTS) }));
  const askTutor = () => {
    openTab('tutor');
    setAskFocus((n) => n + 1);
  };
  const ask = () => {
    if (!pending) return;
    attachDraft(pending.attachment);
    setPending(null);
    window.getSelection()?.removeAllRanges();
    askTutor();
  };
  const onRegion = (region: Region) => {
    setRegionMode(false);
    setPending({
      attachment: { kind: 'image', source: 'pdf', page: region.page, media_type: region.mediaType, data: region.data },
      mark: { page: region.page, box: region.box },
    });
  };
  // Where the "질문하기" (or, for the conversation, "답글") button goes, beside the selection or the region; nowhere
  // while that is out of sight.
  const askAt = (() => {
    if (!pending) return null;
    let target: Box | null = null;
    let from: Element | null = null;
    if (pending.range) {
      target = pending.range.getBoundingClientRect();
      const start = pending.range.startContainer;
      from = start instanceof Element ? start : start.parentElement;
    } else if (pending.mark) {
      from = pdfSide.current?.querySelector(`[data-page="${pending.mark.page}"]`) ?? null;
      if (from) target = boxOnScreen(from.getBoundingClientRect(), pending.mark.box);
    }
    if (!target) return null;
    const pane = from?.closest('.pdf-pane, .note-pane, .chat-log')?.getBoundingClientRect() ?? null;
    return askButtonAt(target, pane, { width: document.documentElement.clientWidth, height: window.innerHeight });
  })();

  const onPage = blocksOfPage(blocks, state.page);
  const onPageRemarks = pageRemarks(transcripts, id, state.page, state.page);

  // What the + under the chat's box attaches: a region cut from the PDF, the page's note, an HWP or PPTX page's text.
  const pageNote = onPage.flatMap((i) => blocks[i]?.markdown || []).join('\n\n');
  const pageText = material.kind !== 'pdf' && paged(material) ? (material.page_texts?.[state.page - 1] ?? '') : '';
  const attach: MenuItem[] = [];
  if (material.kind === 'pdf') {
    attach.push({
      label: regionMode ? '영역 선택 끄기' : '원문에서 영역 잘라 붙이기',
      onSelect: () => {
        // The sheet covers the PDF: it gives way while the region is dragged, and "질문하기" opens it again.
        if (sheet && !regionMode) setChatOpen(false);
        setRegionMode(!regionMode);
      },
    });
  }
  if (pageText.trim() !== '') {
    attach.push({
      label: `원문 ${state.page}쪽 글 붙이기`,
      onSelect: () =>
        attachDraft({ kind: 'text', source: 'pdf', page: state.page, text: pageText.slice(0, MAX_QUOTE) }),
    });
  }
  if (pageNote !== '') {
    attach.push({
      label: `노트 ${state.page}쪽 붙이기`,
      onSelect: () =>
        attachDraft({ kind: 'text', source: 'note', page: state.page, text: pageNote.slice(0, MAX_QUOTE) }),
    });
  }
  // "N쪽 질문": the tutor, with the page's text (an HWP or PPTX page) or else its note attached, once.
  const askPage = () => {
    const page = state.page;
    const quote: DraftAttachment | null =
      pageText.trim() !== ''
        ? { kind: 'text', source: 'pdf', page, text: pageText.slice(0, MAX_QUOTE) }
        : pageNote !== ''
          ? { kind: 'text', source: 'note', page, text: pageNote.slice(0, MAX_QUOTE) }
          : null;
    if (quote && !drafts.some((d) => d.kind === 'text' && d.source === quote.source && d.page === page)) {
      attachDraft(quote);
    }
    askTutor();
  };

  // Which pages of the note each class went through, by its transcript: information only, the note stays whole.
  const classProgress = classPagesText(classPages(transcripts, id));
  const panelTabs: PanelTabInfo[] = [
    { id: 'summary', label: '요약', glyph: 'list' },
    { id: 'tutor', label: 'AI 튜터', glyph: 'chat' },
  ];
  if (paged(material)) panelTabs.push({ id: 'transcripts', label: '녹취', glyph: 'mic' });
  const tab = panelTabs.some((t) => t.id === panelTab) ? panelTab : 'tutor';
  const showPdf = split || state.view === 'pdf';
  // An HWP document has no PDF: its pages are shown as their text.
  const original = material.kind === 'pdf' ? '원문 PDF' : '원문';
  const showNote = split || state.view === 'note';
  const toolsIn: View = showPdf ? 'pdf' : 'note';

  // The bar between the PDF and the note. While it is dragged the columns are set here directly, not re-rendered.
  const areaWidth = area.current?.clientWidth ?? 0;
  const pdfShare = clampSplit(areaWidth, splitShare);
  const leastShare = clampSplit(areaWidth, 0);
  const setColumns = (share: number) => area.current?.style.setProperty('--split', String(share));
  const keepSplit = (share: number | null) => {
    setColumns(share ?? SPLIT_DEFAULT);
    setSplitShare(share ?? SPLIT_DEFAULT);
    saveShare(SPLIT_RATIO_KEY, share);
  };
  const splitBar = (
    <Splitter
      label="원문과 노트 폭 조절"
      controls="lecture-pdf"
      className="splitter-split"
      value={Math.round(pdfShare * 100)}
      min={Math.round(leastShare * 100)}
      max={Math.round((1 - leastShare) * 100)}
      valueText={`원문 ${Math.round(pdfShare * 100)}% · 노트 ${100 - Math.round(pdfShare * 100)}%`}
      onStart={() => {
        dragged.current = pdfShare;
        setResizing(true);
      }}
      onMove={(x) => {
        const box = area.current?.getBoundingClientRect();
        if (!box) return;
        dragged.current = splitAt(box.width, x - box.left);
        setColumns(dragged.current);
      }}
      onEnd={() => {
        keepSplit(dragged.current);
        setResizing(false);
      }}
      onStep={(direction, big) => {
        const width = area.current?.clientWidth ?? areaWidth;
        const step = (big ? KEY_STEP_BIG : KEY_STEP) / Math.max(1, width - BAR_WIDTH);
        keepSplit(clampSplit(width, clampSplit(width, splitShare) + direction * step));
      }}
      onReset={() => keepSplit(null)}
    />
  );

  // The bar between the lecture and the docked chat; dragging it to the left widens the chat. The chat's width is
  // --chat-w on the layout: the panel, the bar beside it and the room the lecture leaves for them follow it.
  const chatPanel = () => layout.current?.querySelector<HTMLElement>('.chat-panel');
  const setChatColumn = (width: number) => layout.current?.style.setProperty('--chat-w', `${width}px`);
  const keepChat = (width: number | null) => {
    setChatColumn(width ?? CHAT_DEFAULT);
    const share = width === null ? null : width / view;
    setChatShare(share);
    saveShare(CHAT_KEY, share);
  };
  const chatMax = clampChat(view, Number.POSITIVE_INFINITY);
  const chatBar = (
    <Splitter
      label="대화 패널 폭 조절"
      controls="chat-panel"
      className="splitter-chat"
      value={chatPx}
      min={CHAT_MIN}
      max={chatMax}
      valueText={`대화 패널 ${chatPx}px`}
      onStart={() => {
        dragged.current = chatPx;
        setResizing(true);
      }}
      onMove={(x) => {
        const panel = chatPanel();
        if (!panel) return;
        dragged.current = clampChat(view, panel.getBoundingClientRect().right - x - BAR_WIDTH / 2);
        setChatColumn(dragged.current);
      }}
      onEnd={() => {
        keepChat(dragged.current);
        setResizing(false);
      }}
      onStep={(direction, big) => keepChat(clampChat(view, chatPx - direction * (big ? KEY_STEP_BIG : KEY_STEP)))}
      onReset={() => keepChat(null)}
    />
  );

  // The note's versions, how it is written and the buttons that start, resume or cancel it: under the head line before
  // the first note, and after it in the dialog of the edit button, which an action started from it closes.
  const noteDetails = (close: () => void) => {
    const then = (action: () => void) => () => {
      close();
      action();
    };
    return (
      <NoteDetails
        material={material}
        note={note}
        keys={keys}
        provider={provider}
        busy={busy}
        providerLabel={providerLabel}
        onProvider={setProvider}
        onChoose={setNoteId}
        onStart={then(() => void act(() => api.startNote(material.id, provider)))}
        onResume={then(() => note && void act(() => api.resumeNote(note.id, provider)))}
        onCancel={then(() => void cancel())}
      />
    );
  };

  // The note's size and edit button; and its head line's words: its version, how far it is written, and the material.
  const noteSize = note !== null && <NoteZoom scale={noteScale} onScale={keepNoteScale} />;
  const noteEdit = note !== null && material.notes.length > 0 && <NoteEditButton onOpen={() => setNoteMenu(true)} />;
  const noteName = [
    note && `${note.version}판`,
    note && active && `${statusText(note.status)} ${note.pages_done}/${note.pages}쪽`,
    note?.status === 'failed' && statusText(note.status),
    material.name,
    classProgress && `수업 진도: ${classProgress}`,
  ]
    .filter(Boolean)
    .join(' · ');

  // The views, the page, the side's size, and asking about the page: in the head line of the side on screen. A narrow
  // side keeps the controls and folds their words away (the tabs already switch, the Tab key too).
  const tools = (
    <LectureTools
      side={toolsIn}
      view={state.view}
      isPdf={material.kind === 'pdf'}
      original={original}
      split={wide ? splitWanted : null}
      page={state.page}
      pages={material.pages}
      size={
        toolsIn === 'note' ? noteSize : material.kind === 'pdf' && <PdfZoom zoom={zoom} fit={fit} onZoom={keepZoom} />
      }
      regionMode={regionMode}
      edit={noteEdit}
      onSwitch={switchTo}
      onSplit={(on) => {
        keepToolFocus();
        setSplitWanted(on);
        saveSplit(on);
        if (!on && hasNote) saveView(state.view);
      }}
      onPage={(page) => dispatch({ type: 'open-page', page })}
      onRegion={() => setRegionMode((on) => !on)}
      onAsk={askPage}
    />
  );

  return (
    <div className={layoutClass} ref={layout} style={layoutStyle}>
      <div className="lecture-main">
        {crumb(
          // At the right end, across from the sidebar's button; where the panel docks, on the very spot of the panel's
          // own fold button. Hidden, not removed, while the panel is open: closing it gives the focus back here.
          <button
            type="button"
            className={sheet ? 'icon-button panel-unfold' : 'icon-button panel-unfold panel-unfold-docks'}
            hidden={chatOpen}
            aria-label="패널 열기"
            title="패널 열기 (요약 · AI 튜터 · 녹취)"
            onClick={() => setChatOpen(true)}
          >
            <Glyph name="panelRight" />
          </button>,
        )}
        {error && <p className="error">{error}</p>}

        <div
          className={split ? 'lecture lecture-split-view' : 'lecture'}
          ref={area}
          style={{ '--split': splitShare } as CSSProperties}
        >
          <section
            id="lecture-pdf"
            className="card lecture-side lecture-pdf"
            hidden={!showPdf}
            aria-label={original}
            ref={pdfSide}
            tabIndex={-1}
            onPointerDown={() => dispatch({ type: 'lead', view: 'pdf' })}
            onWheel={() => dispatch({ type: 'lead', view: 'pdf' })}
            onFocus={() => dispatch({ type: 'lead', view: 'pdf' })}
          >
            <div className="lecture-side-top">
              <div className="lecture-side-head">
                <h2>{original}</h2>
                <span className="muted lecture-side-name">
                  {regionMode ? '질문할 부분을 끌어서 고르세요.' : material.name}
                </span>
                {toolsIn === 'pdf' && tools}
              </div>
            </div>
            <div className="lecture-side-body">
              <PdfStateNotice material={material} refresh={loadMaterial} />
              {material.kind === 'pdf' ? (
                <PdfView
                  materialId={material.id}
                  pages={material.pages}
                  page={state.page}
                  within={state.scroll?.within ?? 0}
                  scroll={scrollsPane(state, 'pdf') ? (state.scroll?.seq ?? 0) : 0}
                  onPage={(page, top) => {
                    pdfTop.current = top;
                    dispatch({ type: 'pdf-scrolled', page });
                    keepPlace();
                  }}
                  regionMode={regionMode}
                  onRegion={onRegion}
                  mark={pending?.mark}
                  hold={resizing}
                  zoom={zoom}
                  onZoom={keepZoom}
                  onFit={setFit}
                  onBase={setPageBase}
                />
              ) : paged(material) ? (
                <>
                  <div className="page-text" data-ask-source="pdf" data-ask-page={state.page}>
                    {material.page_texts?.[state.page - 1] ||
                      (documentType(material) === 'PPTX'
                        ? '이 슬라이드에는 글자가 없습니다. 그림만 있는 슬라이드입니다.'
                        : '이 쪽에는 글이 없습니다.')}
                  </div>
                  <div className="actions">
                    <button
                      type="button"
                      className="button button-quiet"
                      disabled={state.page <= 1}
                      onClick={() => dispatch({ type: 'open-page', page: state.page - 1 })}
                    >
                      이전 쪽
                    </button>
                    <button
                      type="button"
                      className="button button-quiet"
                      disabled={state.page >= material.pages}
                      onClick={() => dispatch({ type: 'open-page', page: state.page + 1 })}
                    >
                      다음 쪽
                    </button>
                  </div>
                </>
              ) : (
                <p className="muted">텍스트 자료에는 원문 PDF가 없습니다.</p>
              )}
            </div>
          </section>
          {split && splitBar}

          <section
            className="card lecture-side lecture-note"
            hidden={!showNote}
            aria-label="정리 노트"
            ref={noteSide}
            tabIndex={-1}
            onPointerDown={() => dispatch({ type: 'lead', view: 'note' })}
            onWheel={() => dispatch({ type: 'lead', view: 'note' })}
            onFocus={() => dispatch({ type: 'lead', view: 'note' })}
          >
            <div className="lecture-side-top">
              <div className="lecture-side-head">
                <h2>정리 노트</h2>
                <span className="muted lecture-side-name" title={noteName}>
                  {noteName}
                </span>
                {toolsIn === 'note' ? (
                  tools
                ) : (
                  // Side by side the tools are the PDF's: the note keeps its own size and edit button.
                  <div className="lecture-tools note-tools">
                    {noteSize}
                    {noteEdit}
                  </div>
                )}
              </div>
            </div>
            <div className="lecture-side-body">
              {(material.notes.length === 0 || !note) && (
                // Before the first note there is nothing to fold away: the start button and what it does stay in sight.
                <div className="note-controls">{noteDetails(() => {})}</div>
              )}
              {note && blocks.length === 0 && (
                // A note with no page yet says so where its pages will be, under the head line.
                <p className="muted note-empty" role="status">
                  {active
                    ? `정리 노트를 만드는 중입니다 (${note.pages_done}/${note.pages}쪽). 정리된 쪽부터 여기에 나타납니다.`
                    : '정리된 쪽이 없습니다. 머리 줄의 연필 버튼(노트 수정)에서 이어 만들거나 다시 만들 수 있습니다.'}
                </p>
              )}
              <div
                className="note-pane"
                ref={notePane}
                onScroll={onNoteScroll}
                style={
                  {
                    '--note-scale': noteScale,
                    '--page-w': pageWidth === null ? undefined : `${pageWidth}px`,
                  } as CSSProperties
                }
              >
                {blocks.map((block, index) => (
                  <div
                    // Blocks of a note never change order; a note is replaced as a whole.
                    // biome-ignore lint/suspicious/noArrayIndexKey: see above
                    key={index}
                    className={onPage.includes(index) ? 'note-block note-block-current' : 'note-block'}
                    data-block={index}
                    data-ask-source="note"
                    data-ask-page={block.from}
                  >
                    <button
                      type="button"
                      className="button button-quiet note-page"
                      onClick={() => dispatch({ type: 'open-page', page: block.from, inNote: true })}
                    >
                      원문 {pageLabel(block)}
                    </button>
                    {block.tag && tagLabels[block.tag] && (
                      <span className={`note-tag note-tag-${block.tag}`}>{tagLabels[block.tag]}</span>
                    )}
                    {foldable(block.tag) && (
                      <button
                        type="button"
                        className="button button-quiet note-unfold"
                        aria-expanded={opened.has(index)}
                        onClick={() => toggleFold(index)}
                      >
                        {opened.has(index) ? '접기' : '펼치기'}
                      </button>
                    )}
                    {foldable(block.tag) && !opened.has(index) ? (
                      <p className="note-folded">{blockLabel(block)}</p>
                    ) : block.failed ? (
                      <div className="note-failed">
                        <p className="error">
                          모델의 답이 한 번에 쓸 수 있는 길이를 넘어, 이 쪽을 문단으로 나눠서도 정리하지 못했습니다.
                        </p>
                        {note && keys.length > 0 && (
                          <button
                            type="button"
                            className="button"
                            disabled={busy || active}
                            onClick={() => act(() => api.retryNotePage(note.id, block.from, provider))}
                          >
                            {block.from}쪽 다시 시도
                          </button>
                        )}
                      </div>
                    ) : block.skipped ? (
                      <p className="muted">생략: {block.skipped}</p>
                    ) : (
                      <Notes
                        markdown={block.markdown}
                        onPage={(page) =>
                          // A step of the story opens its part of the note; any other chip the page of the original.
                          dispatch(
                            block.tag === 'story'
                              ? { type: 'open-part', page }
                              : { type: 'open-page', page, inNote: true },
                          )
                        }
                      />
                    )}
                    {!(foldable(block.tag) && !opened.has(index)) && (
                      <BlockRemarks remarks={pageRemarks(transcripts, id, block.from, block.to)} />
                    )}
                  </div>
                ))}
              </div>
            </div>
          </section>
        </div>
      </div>

      {noteMenu && note && (
        // Nothing in it is typed: a pick applies at once, so closing never asks.
        <Dialog title="정리 노트" className="material-menu note-menu" onClose={() => setNoteMenu(false)}>
          {noteDetails(() => setNoteMenu(false))}
        </Dialog>
      )}

      {askAt && (
        <button
          type="button"
          className="button button-primary ask-button"
          style={askAt}
          // Over the sheet it asks about, which a press on it must not close.
          data-over-popups
          // Pressing the button must not clear the selection it asks about.
          onPointerDown={(e) => e.preventDefault()}
          onClick={ask}
        >
          {pending?.attachment.source === 'chat' ? '답글' : '질문하기 ↗'}
        </button>
      )}

      {chatOpen && !sheet && chatBar}
      {chatOpen && (
        <SidePanel tabs={panelTabs} tab={tab} onTab={openTab} sheet={sheet} onClose={() => setChatOpen(false)}>
          <PanelBody id="summary" open={tab === 'summary'}>
            <PageSummary
              material={material}
              title={note?.title || material.name}
              blocks={blocks}
              hasNote={note !== null}
              page={state.page}
              onOpen={(page) => dispatch({ type: 'open-page', page })}
            />
          </PanelBody>
          <ChatPanel
            material={material}
            page={state.page}
            keys={keys}
            providerLabel={providerLabel}
            isLocal={(name) => config.providers.some((p) => p.name === name && p.local)}
            text={chatDraft.text}
            onText={(text) => setChatDraft((d) => ({ ...d, text }))}
            drafts={drafts}
            onDrafts={(attachments) => setChatDraft((d) => ({ ...d, attachments }))}
            focus={askFocus}
            onOpenPage={(page) => dispatch({ type: 'open-page', page })}
            open={tab === 'tutor'}
            attach={attach}
          />
          {paged(material) && (
            <PanelBody id="transcripts" open={tab === 'transcripts'}>
              <section className="panel-section" aria-label="교수님 말씀">
                <h2>교수님 말씀 · {state.page}쪽</h2>
                {transcripts.length === 0 ? (
                  <p className="muted">이 강의의 수업 녹취를 올리면 쪽마다 교수님이 하신 말이 붙습니다.</p>
                ) : onPageRemarks.length === 0 ? (
                  <p className="muted">이 쪽에 붙은 말이 없습니다.</p>
                ) : (
                  <RemarkList remarks={onPageRemarks} />
                )}
              </section>
              <section className="panel-section" aria-label="수업 녹취">
                <h2>수업 녹취</h2>
                <MaterialTranscripts
                  materialId={material.id}
                  config={config}
                  transcripts={material.transcripts}
                  keys={keys}
                  provider={provider}
                  providerLabel={providerLabel}
                  onProvider={setProvider}
                  refresh={loadMaterial}
                />
              </section>
            </PanelBody>
          )}
        </SidePanel>
      )}
    </div>
  );
}

const noUnfolded = { note: 0, blocks: new Set<number>() as ReadonlySet<number> };

/** What a page is to the lecture, in a note of a story and pages: shown beside the block's pages. */
const tagLabels: Partial<Record<NoteTag, string>> = {
  core: '핵심',
  support: '보조',
  background: '배경',
  meta: '안내',
};

/** Whether pages of the tag are shown folded, by their title alone, until the reader opens them. */
function foldable(tag: NoteTag | undefined): boolean {
  return tag === 'background' || tag === 'meta';
}

/** The first heading of a note block (or its first line), as a short label for its pages in the page list. */
function blockLabel(block: NoteBlock): string {
  if (block.skipped || block.failed) return '';
  const lines = block.markdown.split('\n').map((line) => line.trim());
  const line = lines.find((l) => /^#{1,6}\s/.test(l)) ?? lines.find((l) => l !== '') ?? '';
  return line
    .replace(/^#{1,6}\s+|^[-*>]\s+/, '')
    .replace(/[*_`]/g, '')
    .trim();
}

/**
 * The panel's summary: the note's title and every page of the lecture with what its note is about; the one on screen
 * is marked, and a press opens a page.
 */
function PageSummary({
  material,
  title,
  blocks,
  hasNote,
  page,
  onOpen,
}: {
  material: MaterialDetail;
  title: string;
  blocks: readonly NoteBlock[];
  hasNote: boolean;
  page: number;
  onOpen: (page: number) => void;
}) {
  const list = useRef<HTMLOListElement>(null);
  const labels = new Map<number, string>();
  for (const block of blocks) {
    if (!labels.has(block.from)) labels.set(block.from, blockLabel(block));
  }
  // Keep the page on screen in view as the reader moves through the lecture.
  // biome-ignore lint/correctness/useExhaustiveDependencies: moves when the page changes
  useEffect(() => {
    list.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest' });
  }, [page]);

  return (
    <div className="page-summary">
      <h2 className="page-summary-title">{title}</h2>
      {!hasNote && (
        <p className="muted">
          정리 노트가 아직 없습니다. 가운데 "정리 노트" 탭에서 만들면 쪽마다 무엇을 다루는지 여기에 보입니다.
        </p>
      )}
      {material.pages > 0 && (
        <nav className="page-index" aria-label="쪽별 정리">
          <h3 className="panel-label">쪽별 정리</h3>
          <ol ref={list}>
            {Array.from({ length: material.pages }, (_, i) => i + 1).map((p) => (
              <li key={p}>
                <button type="button" aria-current={p === page ? 'page' : undefined} onClick={() => onOpen(p)}>
                  <span className="page-index-number">{p}</span>
                  <span className="page-index-label">{labels.get(p) || `${p}쪽`}</span>
                </button>
              </li>
            ))}
          </ol>
        </nav>
      )}
    </div>
  );
}

/** The professor's words at the pages of a note block, folded under the block. */
function BlockRemarks({ remarks }: { remarks: ShownRemark[] }) {
  if (remarks.length === 0) return null;
  return (
    <details className="remarks">
      <summary className="muted">교수님 말씀 · {kindCounts(remarks)}</summary>
      <RemarkList remarks={remarks} />
    </details>
  );
}

/** The top-level elements of a block's rendered note: its paragraphs, headings, lists and tables. */
function paragraphs(box: HTMLElement | null, block: number): HTMLElement[] {
  const notes = box?.querySelector(`[data-block="${block}"] .notes`);
  return notes ? Array.from(notes.children as HTMLCollectionOf<HTMLElement>) : [];
}

function blockElement(box: HTMLElement | null, block: number): HTMLElement | null {
  return box?.querySelector<HTMLElement>(`[data-block="${block}"]`) ?? null;
}

/** Scrolls the note so that `place` is at its top; a block's first paragraph is shown with its page label above it. */
function showInNote(box: HTMLElement | null, place: NotePlace): void {
  const target =
    (place.paragraph > 0 && paragraphs(box, place.block)[place.paragraph]) || blockElement(box, place.block);
  if (box && target) box.scrollTop = offsetIn(box, target);
}

/** Where an element sits in a scrolling box, in the box's scroll coordinates. */
function offsetIn(box: HTMLElement, el: HTMLElement): number {
  return el.getBoundingClientRect().top - box.getBoundingClientRect().top + box.scrollTop;
}

function NoteDetails({
  material,
  note,
  keys,
  provider,
  busy,
  providerLabel,
  onProvider,
  onChoose,
  onStart,
  onResume,
  onCancel,
}: {
  material: MaterialDetail;
  note: LectureNote | null;
  keys: StoredKey[];
  provider: string;
  busy: boolean;
  providerLabel: (name: string) => string;
  onProvider: (name: string) => void;
  onChoose: (id: number) => void;
  onStart: () => void;
  onResume: () => void;
  onCancel: () => void;
}) {
  const active = note?.status === 'queued' || note?.status === 'running';
  const failedPages = note?.blocks?.filter((b) => b.failed).length ?? 0;
  return (
    <>
      {material.notes.length > 0 && (
        <label className="field">
          <span>판</span>
          <select value={note?.id ?? ''} onChange={(e) => onChoose(Number(e.target.value))}>
            {material.notes.map((n) => (
              <option key={n.id} value={n.id}>
                {n.version}판 · {statusText(n.status)} · {dateTime(n.created_at)}
              </option>
            ))}
          </select>
        </label>
      )}
      {note && (
        <p className="muted">
          <span className={`badge badge-${note.status}`}>{statusText(note.status)}</span> {note.pages_done} /{' '}
          {note.pages}쪽 작성{failedPages > 0 && ` · 정리하지 못한 쪽 ${failedPages}개`}
          {note.model && ` · ${note.model}`}
          {note.input_tokens + note.output_tokens > 0 &&
            ` · 토큰 ${(note.input_tokens + note.output_tokens).toLocaleString('ko-KR')}개`}
        </p>
      )}
      {note?.status === 'failed' && (
        <p className="error">
          {failureText({ error: note.error })} {note.pages_done}쪽까지는 저장돼 있어 이어서 만들 수 있습니다.
        </p>
      )}
      {note?.status === 'done' && note.error && (
        <p className="error">쪽을 다시 쓰지 못했습니다. {failureText({ error: note.error })}</p>
      )}
      {!paged(material) ? null : keys.length === 0 ? (
        <p className="notice">
          저장된 API 키가 없습니다. <a href="#/settings">설정에서 키 저장하기</a>
        </p>
      ) : (
        <div className="inline-form">
          <label className="field">
            <span>제공자</span>
            <select value={provider} onChange={(e) => onProvider(e.target.value)}>
              {keys.map((key) => (
                <option key={key.provider} value={key.provider}>
                  {providerLabel(key.provider)} · {modelText(key.model)}
                </option>
              ))}
            </select>
          </label>
          {active ? (
            <button type="button" className="button" onClick={onCancel}>
              취소
            </button>
          ) : (
            <>
              {note?.status === 'failed' && (
                <button type="button" className="button button-primary" disabled={busy} onClick={onResume}>
                  {note.pages_done + 1}쪽부터 이어서 만들기
                </button>
              )}
              <button type="button" className="button" disabled={busy} onClick={onStart}>
                {material.notes.length === 0 ? '노트 만들기' : '새 판 만들기'}
              </button>
            </>
          )}
        </div>
      )}
      {material.notes.length === 0 && material.kind === 'pdf' && (
        <p className="muted">
          모든 쪽을 빠짐없이 옮기고, 가려진 빈칸은 원문에서 되살리고, 볼드는 원본 볼드만 남긴 노트를 만듭니다. 쪽마다
          모델을 부르므로 시작 버튼을 눌러야 만들어집니다.
        </p>
      )}
      {material.notes.length === 0 && material.kind !== 'pdf' && paged(material) && (
        <p className="muted">
          {documentType(material) === 'PPTX'
            ? '슬라이드 한 장이 한 쪽이고, 발표자 노트도 그 쪽에 들어갑니다.'
            : '한글 문서의 쪽은 한글이 저장한 쪽 나눔을 따르고, 없으면 문단을 묶어 나눕니다.'}{' '}
          모든 쪽을 빠짐없이 옮긴 노트를 만듭니다. 쪽마다 모델을 부르므로 시작 버튼을 눌러야 만들어집니다.
        </p>
      )}
    </>
  );
}
