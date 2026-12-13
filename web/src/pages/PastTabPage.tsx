import {
  type CSSProperties,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { api } from '../lib/api.ts';
import { ChatPanel } from '../lib/ChatPanel.tsx';
import { MAX_DRAFTS, refHref, refLabel, refTitle } from '../lib/chat.ts';
import { loadChatDraft, saveChatDraft, saveChatSession, useChatDraft } from '../lib/chatDraft.ts';
import { loadLook, saveSplit, type View } from '../lib/lecture.ts';
import { LectureTools } from '../lib/LectureTools.tsx';
import { MaterialTabs, pastTabName } from '../lib/MaterialTabs.tsx';
import type { MenuItem } from '../lib/Menu.tsx';
import { failureText, problemText } from '../lib/messages.ts';
import { predictPlanText } from '../lib/PastPredict.tsx';
import { usePastProvider } from '../lib/ProviderPick.tsx';
import type {
  ChatRef,
  Config,
  DraftAttachment,
  MaterialDetail,
  PastExam,
  PastExamDetail,
  PastFile,
  PastRegion,
  PastSitting,
  StoredKey,
} from '../lib/model.ts';
import { Notes } from '../lib/Notes.tsx';
import { pageCount, questionKindText, tutorQuote } from '../lib/pastExams.ts';
import { followQuestion, loadPastTab, savePastTab, textPieces, withDraft } from '../lib/pastTab.ts';
import { drawPastPage } from '../lib/PastSource.tsx';
import { PdfView, type Region, type RegionMark } from '../lib/PdfView.tsx';
import { PdfZoom } from '../lib/PdfZoom.tsx';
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
  saveShare,
  splitAt,
} from '../lib/resize.ts';
import { PanelBody, type PanelTab, type PanelTabInfo, SidePanel } from '../lib/SidePanel.tsx';
import { Splitter } from '../lib/Splitter.tsx';
import { Glyph, LectureCourse, ShellCourse, SidebarFold } from '../lib/shell.tsx';
import { loadZoom, saveZoom, type Zoom, zoomScale } from '../lib/zoom.ts';
import { firstUnanswered, Sitting, tutorTarget, useQuestionRefs } from './PastSolvePage.tsx';

/** Room of the tab below which the original and the questions are tabs of their own, as a lecture's sides are. */
const SPLIT_MIN_WIDTH = 960;
/** Steps of the arrow keys on a bar, in pixels (with Shift: the big step). */
const KEY_STEP = 24;
const KEY_STEP_BIG = 96;
/** How long the tab's state rests before it is kept. */
const SAVE_MS = 400;
/** The original's share of the two sides, and whether the panel (문항 · AI 튜터) is closed, for every past exam. */
const SPLIT_KEY = 'mentora.past.splitRatio';
const PANEL_CLOSED_KEY = 'mentora.past.panelClosed';
const PANEL_TAB_KEY = 'mentora.past.panelTab';
/** The side open as a tab where they are not side by side. */
const VIEW_KEY = 'mentora.past.view';
/** How often a set of expected questions being written is looked at. */
const WRITING_POLL_MS = 2000;

const windowWidth = () => document.documentElement.clientWidth;

/**
 * A past exam open as a tab of the study screen, among the course's materials: its original on the left (the PDF with
 * the lecture's viewer, its pictures, or the Markdown of a text) and its questions answered on the right, side by side
 * with the bar between them as a lecture's original and note are, or as tabs where there is no room. Going to a
 * question brings the original to where the question is. The panel at the right edge lists the questions and has the
 * AI tutor, asked about a question with it quoted. Where the sitting is (the question on screen, the answers being
 * written, how far each side is scrolled) is kept while another tab is on screen.
 */
export function PastTabPage({
  examId,
  runId,
  questionId,
  config,
}: {
  examId: number;
  runId?: number;
  /** A question to open at (#/past/5/q/12, a past exam question an AI tutor's answer cites). */
  questionId?: number;
  config: Config;
}) {
  const [detail, setDetail] = useState<PastExamDetail | null>(null);
  const [sitting, setSitting] = useState<PastSitting | null>(null);
  const [error, setError] = useState('');
  const [keys, setKeys] = useState<StoredKey[]>([]);
  const [tab, setTab] = useState(() => loadPastTab(examId));
  const kept = useRef(tab);
  kept.current = tab;
  const fold = useContext(SidebarFold);
  const shellCourse = useContext(LectureCourse);
  const setShellCourse = useContext(ShellCourse);

  // The tab's state is kept as it settles, and as the tab goes (another tab on screen).
  useEffect(() => {
    const timer = window.setTimeout(() => savePastTab(examId, tab), SAVE_MS);
    return () => window.clearTimeout(timer);
  }, [examId, tab]);
  useEffect(() => () => savePastTab(examId, kept.current), [examId]);

  useEffect(() => {
    let live = true;
    api.pastExam(examId).then(
      (d) => {
        if (live) setDetail(d);
      },
      (failure) => {
        if (live) setError(problemText(failure));
      },
    );
    api.keys().then(
      (list) => {
        if (live) setKeys(list);
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [examId]);
  const courseId = detail?.exam.course_id ?? 0;
  useEffect(() => {
    if (courseId !== 0) setShellCourse(courseId);
  }, [courseId, setShellCourse]);
  // A set of expected questions being written is looked at until it has its questions, with the page open or not.
  const writing =
    detail !== null &&
    detail.questions.length === 0 &&
    (detail.exam.waiting > 0 || detail.exam.job?.status === 'queued' || detail.exam.job?.status === 'running');
  useEffect(() => {
    if (!writing) return;
    const timer = window.setInterval(() => {
      api.pastExam(examId).then(setDetail, () => {});
    }, WRITING_POLL_MS);
    return () => window.clearInterval(timer);
  }, [writing, examId]);
  const [provider] = usePastProvider(keys);
  const writeAgain = async () => {
    try {
      await api.extractPastExam(examId, provider);
      setDetail(await api.pastExam(examId));
    } catch (failure) {
      setError(problemText(failure));
    }
  };
  const course = shellCourse?.id === courseId ? shellCourse : null;

  // The sitting: the one the address names (#/past/5/21), else the tab's own, else a new one of the set. One the tab
  // did not have starts at its first question not answered.
  const questionCount = detail?.questions.length ?? 0;
  // biome-ignore lint/correctness/useExhaustiveDependencies: read once the exam is, and for another sitting asked for
  useEffect(() => {
    if (!detail || questionCount === 0) return;
    let live = true;
    const wanted = runId ?? kept.current.run;
    const open = async (): Promise<PastSitting> => {
      if (wanted !== 0) {
        try {
          const s = await api.pastRun(wanted);
          if (s.run.mode === 'set' && s.run.exam_id === examId) return s;
        } catch {
          // Gone, or not the student's: a new one.
        }
      }
      const run = await api.startPastRun(detail.exam.course_id, { mode: 'set', exam_id: examId });
      return api.pastRun(run.id);
    };
    open().then(
      (s) => {
        if (!live) return;
        setSitting(s);
        setTab((t) => {
          if (t.run === s.run.id) return t;
          const next = firstUnanswered(s);
          return { ...t, run: s.run.id, at: Math.max(next, 0), done: next < 0, drafts: {}, solveTop: 0 };
        });
      },
      (failure) => {
        if (live) setError(problemText(failure));
      },
    );
    return () => {
      live = false;
    };
  }, [detail?.exam.id, questionCount, runId]);

  // A new sitting of the set, from its first question.
  const startOver = async () => {
    if (!detail) return;
    try {
      const run = await api.startPastRun(detail.exam.course_id, { mode: 'set', exam_id: examId });
      const s = await api.pastRun(run.id);
      setSitting(s);
      setTab((t) => ({ ...t, run: s.run.id, at: 0, done: false, drafts: {}, solveTop: 0 }));
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  // ---- The layout: the original and the questions, side by side or as tabs, and the panel beside them.
  const area = useRef<HTMLDivElement>(null);
  const layout = useRef<HTMLDivElement>(null);
  const solvePane = useRef<HTMLDivElement>(null);
  const [look] = useState(loadLook);
  const [splitWanted, setSplitWanted] = useState(look.split);
  const [wide, setWide] = useState(false);
  const [view, setView] = useState<View>(() => (localStorage.getItem(VIEW_KEY) === 'pdf' ? 'pdf' : 'note'));
  const [window_, setWindow] = useState(windowWidth);
  const [splitShare, setSplitShare] = useState(() => loadShare(SPLIT_KEY) ?? SPLIT_DEFAULT);
  const [chatShare, setChatShare] = useState(() => loadShare(CHAT_KEY));
  const [resizing, setResizing] = useState(false);
  const dragged = useRef(0);
  const chatPx = chatWidth(window_, chatShare);
  const sheet = !chatDocks(window_, chatPx);
  const [docked, setDocked] = useState(() => localStorage.getItem(PANEL_CLOSED_KEY) === '0');
  const [sheetOpen, setSheetOpen] = useState(false);
  const panelOpen = sheet ? sheetOpen : docked;
  const [panelTab, setPanelTab] = useState<PanelTab>(() =>
    localStorage.getItem(PANEL_TAB_KEY) === 'tutor' ? 'tutor' : 'summary',
  );
  const split = wide && splitWanted;

  useEffect(() => {
    const onResize = () => setWindow(windowWidth());
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);
  const loaded = detail !== null;
  useLayoutEffect(() => {
    const el = area.current;
    if (!loaded || !el) return;
    const main = el.closest('main');
    if (!main) return;
    const measure = () => {
      const panel = main.querySelector<HTMLElement>('.chat-panel:not(.chat-sheet)');
      setWide(main.clientWidth - (panel?.offsetWidth ?? 0) >= SPLIT_MIN_WIDTH);
    };
    const observer = new ResizeObserver(measure);
    observer.observe(main);
    observer.observe(el);
    return () => observer.disconnect();
  }, [loaded]);

  const setPanel = (open: boolean) => {
    if (sheet) {
      setSheetOpen(open);
      return;
    }
    setDocked(open);
    localStorage.setItem(PANEL_CLOSED_KEY, open ? '0' : '1');
  };
  const openPanelTab = (id: PanelTab) => {
    setPanelTab(id);
    localStorage.setItem(PANEL_TAB_KEY, id);
    setPanel(true);
  };

  // ---- The original: where it is, and following the question on screen.
  const [zoom, setZoom] = useState(() => loadZoom(-examId));
  const [fit, setFit] = useState<number | null>(null);
  const keepZoom = useCallback(
    (next: Zoom) => {
      setZoom(next);
      saveZoom(-examId, next);
    },
    [examId],
  );
  // The page to bring the original to and how far down it, with a count that changes each time it is asked.
  const [goal, setGoal] = useState(() => ({ page: tab.page, within: tab.within, seq: 1 }));
  const [shownPage, setShownPage] = useState(tab.page);
  const [regionMode, setRegionMode] = useState(false);

  const questions = sitting?.questions ?? [];
  const at = Math.min(tab.at, Math.max(0, questions.length - 1));
  const question = tab.done ? undefined : questions[at];
  // A figure of the question on screen asked for by its link ("그림: 원문 p.N"): marked in the original until the
  // question changes.
  const [figure, setFigure] = useState<{ question: number; region: PastRegion } | null>(null);
  // The question on screen is brought into the original when it changes (not as the tab opens again: it opens where
  // the student left the original).
  const followed = useRef(0);
  useEffect(() => {
    if (!question) return;
    if (followed.current === 0) {
      followed.current = question.id;
      return;
    }
    if (followed.current === question.id) return;
    followed.current = question.id;
    const to = followQuestion(question.regions);
    if (to) setGoal((g) => ({ ...to, seq: g.seq + 1 }));
  }, [question]);
  // Opened at a question (a citation's chip): the sitting goes to it, and the original follows it.
  const opened = useRef(0);
  useEffect(() => {
    if (!questionId || !sitting || opened.current === questionId) return;
    opened.current = questionId;
    const i = sitting.questions.findIndex((q) => q.id === questionId);
    if (i < 0) return;
    followed.current = -1;
    setTab((t) => ({ ...t, at: i, done: false }));
  }, [sitting, questionId]);

  // The questions' pane goes back to where it was.
  const solveRestored = useRef(false);
  useLayoutEffect(() => {
    if (solveRestored.current || !sitting || !solvePane.current) return;
    solveRestored.current = true;
    solvePane.current.scrollTop = kept.current.solveTop;
  }, [sitting]);

  // ---- The AI tutor: of the material a question is about, with the question quoted.
  const [tutor, setTutor] = useState(0);
  const [tutorMaterial, setTutorMaterial] = useState<MaterialDetail | null>(null);
  const [chatDraft, setChatDraft] = useChatDraft(tutor);
  const [askFocus, setAskFocus] = useState(0);
  useEffect(() => {
    if (tutor === 0) return;
    let live = true;
    setTutorMaterial(null);
    api.material(tutor).then(
      (m) => {
        if (live) setTutorMaterial(m);
      },
      (failure) => {
        if (live) setError(problemText(failure));
      },
    );
    return () => {
      live = false;
    };
  }, [tutor]);
  // Attaches to the question being written to the tutor of a material, which the panel opens on. A question quoted
  // takes the place of one quoted before; another material's tutor starts a new conversation with it.
  const attachTo = (materialId: number, attachment: DraftAttachment) => {
    const add = (attachments: DraftAttachment[]) =>
      [
        ...attachments.filter((a) => attachment.kind !== 'text' || a.source !== 'exam' || a.kind !== 'text'),
        attachment,
      ].slice(-MAX_DRAFTS);
    if (materialId === tutor) {
      setChatDraft((d) => ({ ...d, attachments: add(d.attachments) }));
    } else {
      const draft = loadChatDraft(materialId);
      saveChatDraft(materialId, { text: draft.text, attachments: add(draft.attachments) });
      saveChatSession(materialId, null);
      setTutor(materialId);
    }
    openPanelTab('tutor');
    setAskFocus((n) => n + 1);
  };
  // The question on screen is the tutor's context: quoted in the question being written, with the student's answer as
  // it is written, and another question takes its place. Removed (by ×, or sent), it stays out until the question or
  // the tutor changes. The tutor is that of the material the first question is about, and stays while the questions
  // change, keeping the conversation.
  const lastAttempt = question ? sitting?.attempts.filter((a) => a.question_id === question.id).at(-1) : undefined;
  const refs = useQuestionRefs(question?.id ?? 0, lastAttempt?.refs ?? []);
  const answer = question ? (tab.drafts[question.id] ?? lastAttempt?.answer ?? '') : '';
  useEffect(() => {
    if (tutor !== 0 || !question || !course || refs === null) return;
    const target = tutorTarget(refs, course);
    if (target) setTutor(target.materialId);
  }, [tutor, question, course, refs]);
  const quoted = useRef('');
  // biome-ignore lint/correctness/useExhaustiveDependencies: setChatDraft is new each render; what it sets is read inside
  useEffect(() => {
    if (tutor === 0 || !question || !detail) return;
    const quote = tutorQuote(detail.exam.label, question, answer);
    const isQuestion = (a: DraftAttachment) => a.kind === 'text' && a.source === 'exam';
    const fresh = quoted.current !== `${tutor}/${question.id}`;
    quoted.current = `${tutor}/${question.id}`;
    setChatDraft((d) => {
      const kept = d.attachments.find(isQuestion);
      if (!fresh && (!kept || (kept.kind === 'text' && kept.text === quote.text))) return d;
      return { ...d, attachments: [...d.attachments.filter((a) => !isQuestion(a)), quote].slice(-MAX_DRAFTS) };
    });
  }, [tutor, question, detail, answer]);
  const onRegion = (region: Region) => {
    setRegionMode(false);
    const target = tutor || course?.last_place?.material_id || course?.material_list[0]?.id || 0;
    if (target === 0) {
      setError('과목에 강의자료를 올리면 AI 튜터에 물어볼 수 있습니다.');
      return;
    }
    attachTo(target, { kind: 'image', source: 'exam', page: 0, media_type: region.mediaType, data: region.data });
  };

  const label = detail ? pastTabName(detail.exam, course?.name ?? '') : '';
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
      {courseId !== 0 && (
        <a className="lecture-back" href={`#/courses/${courseId}/exam`} title={`${course?.name ?? ''} 시험 대비로`}>
          <Glyph name="back" size={16} />
          <span className="lecture-back-name">{course?.name}</span>
        </a>
      )}
      {courseId !== 0 && (
        <MaterialTabs
          key={courseId}
          courseId={courseId}
          current={{ kind: 'past', id: examId }}
          currentName={label}
          course={course}
        />
      )}
      {panelButton}
    </div>
  );
  const layoutClass = panelOpen && !sheet ? 'lecture-layout chat-docked' : 'lecture-layout';
  const layoutStyle = { '--chat-w': `${chatPx}px` } as CSSProperties;

  if (!detail) {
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

  const { exam } = detail;
  // A set of expected questions has no original: its questions take the tab.
  const generated = exam.origin === 'generated';
  const pages = pageCount(exam.files);
  const isPdf = exam.files.length > 0 && exam.files.every((f) => f.kind === 'pdf');
  const isText = exam.files.some((f) => f.kind === 'text');
  const showOriginal = !generated && (split || view === 'pdf');
  const showSolve = generated || split || view === 'note';
  const toolsIn: View = showOriginal ? 'pdf' : 'note';
  const switchTo = (to: View) => {
    setView(to);
    localStorage.setItem(VIEW_KEY, to);
  };
  const shownFigure = figure && figure.question === question?.id ? figure.region : null;
  const mark = shownFigure ? regionMark(shownFigure) : question?.regions[0] ? regionMark(question.regions[0]) : null;
  const showFigure = (region: PastRegion) => {
    if (!question) return;
    setFigure({ question: question.id, region });
    setGoal((g) => ({ page: region.page, within: Math.max(0, region.y - 0.03), seq: g.seq + 1 }));
    if (!split) switchTo('pdf');
  };

  const tools = (
    <LectureTools
      side={toolsIn}
      view={split ? 'pdf' : view}
      isPdf={isPdf}
      original="원문"
      second="문제 풀이"
      split={wide ? splitWanted : null}
      page={shownPage}
      pages={isText ? 0 : pages}
      size={toolsIn === 'pdf' && !isText && <PdfZoom zoom={zoom} fit={isPdf ? fit : 1} onZoom={keepZoom} />}
      regionMode={regionMode}
      edit={null}
      onSwitch={switchTo}
      onSplit={(on) => {
        setSplitWanted(on);
        saveSplit(on);
      }}
      onPage={(page) => setGoal((g) => ({ page, within: 0, seq: g.seq + 1 }))}
      onRegion={() => setRegionMode((on) => !on)}
    />
  );

  const areaWidth = area.current?.clientWidth ?? 0;
  const share = clampSplit(areaWidth, splitShare);
  const least = clampSplit(areaWidth, 0);
  const setColumns = (s: number) => area.current?.style.setProperty('--split', String(s));
  const keepSplit = (s: number | null) => {
    setColumns(s ?? SPLIT_DEFAULT);
    setSplitShare(s ?? SPLIT_DEFAULT);
    saveShare(SPLIT_KEY, s);
  };
  const splitBar = (
    <Splitter
      label="원문과 문제 풀이 폭 조절"
      controls="past-original"
      className="splitter-split"
      value={Math.round(share * 100)}
      min={Math.round(least * 100)}
      max={Math.round((1 - least) * 100)}
      valueText={`원문 ${Math.round(share * 100)}% · 문제 풀이 ${100 - Math.round(share * 100)}%`}
      onStart={() => {
        dragged.current = share;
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
  const setChatColumn = (width: number) => layout.current?.style.setProperty('--chat-w', `${width}px`);
  const keepChat = (width: number | null) => {
    setChatColumn(width ?? CHAT_DEFAULT);
    const s = width === null ? null : width / window_;
    setChatShare(s);
    saveShare(CHAT_KEY, s);
  };
  const chatBar = (
    <Splitter
      label="패널 폭 조절"
      controls="chat-panel"
      className="splitter-chat"
      value={chatPx}
      min={CHAT_MIN}
      max={clampChat(window_, Number.POSITIVE_INFINITY)}
      valueText={`패널 ${chatPx}px`}
      onStart={() => {
        dragged.current = chatPx;
        setResizing(true);
      }}
      onMove={(x) => {
        const panel = layout.current?.querySelector<HTMLElement>('.chat-panel');
        if (!panel) return;
        dragged.current = clampChat(window_, panel.getBoundingClientRect().right - x - BAR_WIDTH / 2);
        setChatColumn(dragged.current);
      }}
      onEnd={() => {
        keepChat(dragged.current);
        setResizing(false);
      }}
      onStep={(direction, big) => keepChat(clampChat(window_, chatPx - direction * (big ? KEY_STEP_BIG : KEY_STEP)))}
      onReset={() => keepChat(null)}
    />
  );

  const panelTabs: PanelTabInfo[] = [
    { id: 'summary', label: '문항', glyph: 'list' },
    { id: 'tutor', label: 'AI 튜터', glyph: 'chat' },
  ];
  const attach: MenuItem[] = isPdf
    ? [
        {
          label: regionMode ? '영역 선택 끄기' : '원문에서 영역 잘라 붙이기',
          onSelect: () => setRegionMode(!regionMode),
        },
      ]
    : [];
  const providerLabel = (name: string) => config.providers.find((p) => p.name === name)?.label ?? name;
  const answered = sitting
    ? new Map(sitting.attempts.map((a) => [a.question_id, a.result] as const))
    : new Map<number, string>();

  return (
    <div className={layoutClass} ref={layout} style={layoutStyle}>
      <div className="lecture-main">
        {crumb(
          <button
            type="button"
            className={sheet ? 'icon-button panel-unfold' : 'icon-button panel-unfold panel-unfold-docks'}
            hidden={panelOpen}
            aria-label="패널 열기"
            title="패널 열기 (문항 · AI 튜터)"
            onClick={() => setPanel(true)}
          >
            <Glyph name="panelRight" />
          </button>,
        )}
        {error && <p className="error">{error}</p>}
        <div
          className={split && !generated ? 'lecture lecture-split-view' : 'lecture'}
          ref={area}
          style={{ '--split': splitShare } as CSSProperties}
        >
          <section
            id="past-original"
            className="card lecture-side lecture-pdf"
            hidden={!showOriginal}
            aria-label="원문"
          >
            <div className="lecture-side-top">
              <div className="lecture-side-head">
                <h2>원문</h2>
                <span className="muted lecture-side-name">
                  {regionMode ? 'AI 튜터에 붙일 부분을 끌어서 고르세요.' : exam.name}
                </span>
                {toolsIn === 'pdf' && tools}
              </div>
            </div>
            <div className="lecture-side-body">
              <PastOriginal
                examId={examId}
                files={exam.files}
                text={detail.text}
                goal={goal}
                lines={question ? [question.line_from, question.line_to] : [0, 0]}
                mark={mark}
                regions={question?.regions ?? []}
                zoom={zoom}
                onZoom={keepZoom}
                onFit={setFit}
                hold={resizing}
                regionMode={regionMode}
                onRegion={onRegion}
                onTop={(page, within) => {
                  setShownPage(page);
                  setTab((t) => (t.page === page && t.within === within ? t : { ...t, page, within }));
                }}
              />
            </div>
          </section>
          {split && !generated && splitBar}
          <section className="card lecture-side lecture-note" hidden={!showSolve} aria-label="문제 풀이">
            <div className="lecture-side-top">
              <div className="lecture-side-head">
                <h2>문제 풀이</h2>
                <span className="muted lecture-side-name">
                  {generated && <span className="badge badge-predict">예상</span>} {generated ? exam.name : exam.label}
                </span>
                {toolsIn === 'note' && !generated ? (
                  tools
                ) : (
                  <div className="lecture-tools note-tools">
                    {sitting && (
                      <button
                        type="button"
                        className="button button-quiet"
                        title="이 기출을 처음부터 새로 풉니다 (지금까지의 풀이는 기록에 남음)"
                        onClick={() => void startOver()}
                      >
                        새로 풀기
                      </button>
                    )}
                  </div>
                )}
              </div>
            </div>
            <div className="lecture-side-body">
              <div
                className="note-pane past-tab-solve"
                ref={solvePane}
                onScroll={(e) => {
                  const top = Math.round(e.currentTarget.scrollTop);
                  setTab((t) => (t.solveTop === top ? t : { ...t, solveTop: top }));
                }}
              >
                {questionCount === 0 && generated ? (
                  <PredictProgress exam={exam} canWrite={keys.length > 0} onWriteAgain={() => void writeAgain()} />
                ) : questionCount === 0 ? (
                  <p className="muted">
                    아직 문항이 없습니다. <a href={`#/courses/${courseId}/past/${examId}`}>검토 화면</a>에서 문제를
                    추출하세요.
                  </p>
                ) : !sitting || !course ? (
                  <p className="muted">불러오는 중…</p>
                ) : (
                  <Sitting
                    courseId={courseId}
                    sitting={sitting}
                    onSitting={(update) => setSitting((s) => (s ? update(s) : s))}
                    at={at}
                    onAt={(i) => setTab((t) => ({ ...t, at: i }))}
                    done={tab.done}
                    onDone={(done) => setTab((t) => ({ ...t, done }))}
                    keys={keys}
                    providers={config.providers}
                    course={course}
                    drafts={tab.drafts}
                    onDraft={(id, value) => setTab((t) => withDraft(t, id, value))}
                    beside
                    onFigure={showFigure}
                  />
                )}
              </div>
            </div>
          </section>
        </div>
      </div>

      {panelOpen && !sheet && chatBar}
      {panelOpen && (
        <SidePanel tabs={panelTabs} tab={panelTab} onTab={openPanelTab} sheet={sheet} onClose={() => setPanel(false)}>
          <PanelBody id="summary" open={panelTab === 'summary'}>
            <section className="panel-section" aria-label="문항">
              <h2>
                {exam.label} · 문항 {questions.length}개
              </h2>
              <ol className="past-tab-questions">
                {questions.map((q, i) => {
                  const result = answered.get(q.id);
                  return (
                    <li key={q.id}>
                      <button
                        type="button"
                        className="menu-item"
                        aria-current={!tab.done && i === at ? 'true' : undefined}
                        onClick={() => {
                          setTab((t) => ({ ...t, at: i, done: false }));
                          if (sheet) setPanel(false);
                        }}
                      >
                        <strong>{q.number || q.position}번</strong>
                        <span className="muted">{questionKindText(q.kind)}</span>
                        <span className="past-tab-question-text">{q.body.replace(/\s+/g, ' ').slice(0, 60)}</span>
                        {result && <span className={`badge past-pill-${result}`}>{resultLabel(result)}</span>}
                        {tab.drafts[q.id] && !result && <span className="badge badge-muted">쓰는 중</span>}
                      </button>
                    </li>
                  );
                })}
              </ol>
              {sitting && (
                <button type="button" className="button" onClick={() => void startOver()}>
                  처음부터 새로 풀기
                </button>
              )}
            </section>
          </PanelBody>
          {tutorMaterial === null || tutorMaterial.id !== tutor ? (
            <PanelBody id="tutor" open={panelTab === 'tutor'}>
              <p className="muted panel-section">
                {tutor === 0 && course && course.material_list.length === 0
                  ? '과목에 강의자료를 올리면 지금 문제를 AI 튜터에 물어볼 수 있습니다.'
                  : '불러오는 중…'}
              </p>
            </PanelBody>
          ) : (
            <ChatPanel
              key={tutor}
              material={tutorMaterial}
              page={refs?.find((r) => r.material_id === tutor)?.page || 1}
              keys={keys}
              providerLabel={providerLabel}
              isLocal={(name) => config.providers.some((p) => p.name === name && p.local)}
              text={chatDraft.text}
              onText={(text) => setChatDraft((d) => ({ ...d, text }))}
              drafts={chatDraft.attachments}
              onDrafts={(attachments) => setChatDraft((d) => ({ ...d, attachments }))}
              focus={askFocus}
              onOpenPage={(page) => {
                window.location.hash = `#/materials/${tutorMaterial.id}/${page}`;
              }}
              open={panelTab === 'tutor'}
              attach={attach}
              starters={PAST_STARTERS}
              startNote="지금 보는 문제(와 쓴 답)가 질문에 붙어 있고, 문제를 넘기면 그 문제로 바뀝니다. 원문에서 영역을 잘라 붙일 수도 있습니다."
              strip={refs && refs.length > 0 ? <RelatedMaterials refs={refs} /> : null}
            />
          )}
        </SidePanel>
      )}
    </div>
  );
}

/** Where a set of expected questions is while it has none: waiting, being written, or failed, with "다시 만들기". */
function PredictProgress({
  exam,
  canWrite,
  onWriteAgain,
}: {
  exam: PastExam;
  canWrite: boolean;
  onWriteAgain: () => void;
}) {
  const job = exam.job;
  const failed = exam.waiting === 0 && (job?.status === 'failed' || job?.status === 'done');
  return (
    <div className="card predict-progress" role="status">
      {exam.plan && <p className="muted">{predictPlanText(exam.plan)}</p>}
      {exam.waiting > 0 && <p>예상 문제를 만들 차례를 기다리는 중입니다({exam.waiting}번째).</p>}
      {exam.waiting === 0 && (job?.status === 'queued' || job?.status === 'running') && (
        <p>예상 문제를 만드는 중입니다. 기출과 범위 자료를 읽고 문항마다 근거와 모범 답안을 씁니다.</p>
      )}
      {!failed && <p className="muted">이 탭을 닫거나 다른 페이지로 가도 서버에서 계속 만듭니다.</p>}
      {failed && job?.status === 'failed' && <p className="error">만들기 실패: {failureText(job)}</p>}
      {failed && job?.status === 'done' && <p className="muted">문항을 만들지 못했습니다.</p>}
      {failed && canWrite && (
        <button type="button" className="button button-primary" onClick={onWriteAgain}>
          다시 만들기
        </button>
      )}
    </div>
  );
}

/** What a new conversation of a past exam's tutor offers to start from: about the question, not a page. */
const PAST_STARTERS = ['이 문제 풀이 방향 알려 줘', '이 문제와 관련된 개념 설명해 줘', '비슷한 문제 하나 내 줘'];

/** The pages of the course's materials the question is about: one line under the tutor's head, open to its chips. */
function RelatedMaterials({ refs }: { refs: ChatRef[] }) {
  return (
    <details className="past-related">
      <summary className="past-related-head">
        <Glyph name="file" size={14} />
        관련 수업자료 {refs.length}
      </summary>
      <div className="past-related-chips">
        {refs.map((r) => (
          <a
            key={`${r.material_id}/${r.page}`}
            className="button chat-ref"
            href={refHref(r)}
            target="_blank"
            rel="noopener"
            title={`${refTitle(r)} · 새 탭에서 열기`}
          >
            <span>{refLabel(r)}</span>
          </a>
        ))}
      </div>
    </details>
  );
}

const resultLabel = (result: string) => (result === 'correct' ? '정답' : result === 'partial' ? '부분' : '오답');

/** A question's area as a mark on its page of the original (PdfView). */
function regionMark(r: PastRegion): RegionMark {
  return { page: r.page, box: { x: r.x, y: r.y, width: r.w, height: r.h } };
}

/**
 * The original of a past exam: a PDF in the lecture's viewer, the pictures of its pages one under the other, or the
 * Markdown of a text. It goes to `goal` whenever its count changes, marks the question's area (or its lines), and says
 * where its top is as it is scrolled.
 */
function PastOriginal({
  examId,
  files,
  text,
  goal,
  lines,
  mark,
  regions,
  zoom,
  onZoom,
  onFit,
  hold,
  regionMode,
  onRegion,
  onTop,
}: {
  examId: number;
  files: PastFile[];
  text: string;
  goal: { page: number; within: number; seq: number };
  /** The question's lines of a text (from, to; 0 for none). */
  lines: [number, number];
  mark: RegionMark | null;
  regions: PastRegion[];
  zoom: Zoom;
  onZoom: (zoom: Zoom) => void;
  onFit: (fit: number) => void;
  hold: boolean;
  regionMode: boolean;
  onRegion: (region: Region) => void;
  onTop: (page: number, within: number) => void;
}) {
  const pdf = files.length === 1 && files[0]?.kind === 'pdf' ? files[0] : null;
  const pdfId = pdf?.id ?? 0;
  const load = useMemo(() => () => api.pastExamFile(examId, pdfId), [examId, pdfId]);
  if (pdf) {
    return (
      <PdfView
        materialId={0}
        load={load}
        pages={pdf.pages}
        page={goal.page}
        within={goal.within}
        scroll={goal.seq}
        onPage={(_, top) => onTop(top.page, top.within)}
        regionMode={regionMode}
        onRegion={onRegion}
        mark={mark}
        hold={hold}
        zoom={zoom}
        onZoom={onZoom}
        onFit={onFit}
      />
    );
  }
  if (files.some((f) => f.kind === 'text')) return <TextOriginal text={text} lines={lines} />;
  return (
    <PictureOriginal
      examId={examId}
      files={files}
      goal={goal}
      regions={regions}
      scale={zoomScale(zoom, 1)}
      onTop={onTop}
    />
  );
}

/**
 * The pictures of a past exam's pages, one under the other, as wide as the pane times `scale`, with the question's
 * areas marked on them.
 */
function PictureOriginal({
  examId,
  files,
  goal,
  regions,
  scale,
  onTop,
}: {
  examId: number;
  files: PastFile[];
  goal: { page: number; within: number; seq: number };
  regions: PastRegion[];
  scale: number;
  onTop: (page: number, within: number) => void;
}) {
  const pane = useRef<HTMLDivElement>(null);
  const pages = pageCount(files);
  // Pages drawn so far: each takes its height then, and the pane goes to the page asked for again.
  const [loadedCount, setLoaded] = useState(0);
  const drawn = useCallback(() => setLoaded((n) => n + 1), []);
  // biome-ignore lint/correctness/useExhaustiveDependencies: the goal's count is what asks; pictures read move it again
  useLayoutEffect(() => {
    const box = pane.current;
    const target = box?.querySelector<HTMLElement>(`[data-page="${goal.page}"]`);
    if (box && target) box.scrollTop = target.offsetTop + goal.within * target.offsetHeight;
  }, [goal.seq, loadedCount]);

  return (
    <div
      className="note-pane past-pictures"
      ref={pane}
      onScroll={(e) => {
        const box = e.currentTarget;
        for (const el of box.querySelectorAll<HTMLElement>('[data-page]')) {
          if (el.offsetTop + el.offsetHeight > box.scrollTop) {
            onTop(Number(el.dataset.page), Math.max(0, (box.scrollTop - el.offsetTop) / el.offsetHeight));
            break;
          }
        }
      }}
    >
      {Array.from({ length: pages }, (_, i) => i + 1).map((page) => (
        <figure key={page} className="past-picture" data-page={page} style={{ width: `${scale * 100}%` }}>
          <div className="past-picture-page">
            <PicturePage examId={examId} files={files} page={page} onDrawn={drawn} />
            {regions
              .filter((r) => r.page === page)
              .map((r) => (
                <span
                  key={`${r.x}/${r.y}`}
                  className="pdf-region pdf-region-marked"
                  style={{
                    left: `${r.x * 100}%`,
                    top: `${r.y * 100}%`,
                    width: `${r.w * 100}%`,
                    height: `${r.h * 100}%`,
                  }}
                />
              ))}
          </div>
          <figcaption className="muted">{page}쪽</figcaption>
        </figure>
      ))}
    </div>
  );
}

/**
 * A picture page of a past exam, drawn on a canvas as the areas of its questions are (PastSource.tsx): the page allows
 * no picture from an address of its own making.
 */
function PicturePage({
  examId,
  files,
  page,
  onDrawn,
}: {
  examId: number;
  files: PastFile[];
  page: number;
  onDrawn: () => void;
}) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const [ratio, setRatio] = useState(Math.SQRT2);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    drawPastPage(examId, files, page).then(
      (picture) => {
        const target = canvas.current;
        if (!live || !target) return;
        target.width = picture.width;
        target.height = picture.height;
        target.getContext('2d')?.drawImage(picture, 0, 0);
        setRatio(picture.height / picture.width);
        onDrawn();
      },
      () => {
        if (live) setFailed(true);
      },
    );
    return () => {
      live = false;
    };
  }, [examId, files, page, onDrawn]);
  if (failed) return <p className="error">원문 {page}쪽을 읽지 못했습니다.</p>;
  return <canvas ref={canvas} role="img" aria-label={`원문 ${page}쪽`} style={{ aspectRatio: `1 / ${ratio}` }} />;
}

/** A text past exam as its Markdown, the question's lines marked and brought into view. */
function TextOriginal({ text, lines }: { text: string; lines: [number, number] }) {
  const pane = useRef<HTMLDivElement>(null);
  const pieces = useMemo(() => textPieces(text), [text]);
  const [from, to] = lines;
  useLayoutEffect(() => {
    if (from === 0) return;
    pane.current?.querySelector('.past-text-current')?.scrollIntoView?.({ block: 'start' });
  }, [from]);
  return (
    <div className="note-pane past-text" ref={pane}>
      {pieces.map((p) => (
        <div
          key={p.from}
          className={from > 0 && p.to >= from && p.from <= to ? 'past-text-piece past-text-current' : 'past-text-piece'}
          data-line={p.from}
        >
          <Notes markdown={p.markdown} />
        </div>
      ))}
    </div>
  );
}
