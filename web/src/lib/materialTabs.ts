// What a course has open as tabs on the study screen, like a browser's tabs: its materials and its past exams, which
// are open, in what order, and which was on screen, kept per course in localStorage. The address still says the one on
// screen (#/materials/7, #/past/5).

type Store = Pick<Storage, 'getItem' | 'setItem'>;

/** What a tab shows: a material of the course (its lecture) or one of its past exams (to answer beside the original). */
export type TabKind = 'material' | 'past';

/** A tab as the address names it. */
export interface TabRef {
  kind: TabKind;
  id: number;
}

/** An open tab; its name is kept so the tabs show at once, before the course is read again. */
export interface OpenTab extends TabRef {
  name: string;
}

export interface OpenTabs {
  tabs: OpenTab[];
  /** The tab on screen (tabKey); '' for none. */
  active: string;
}

/** A tab's key among the course's tabs: "m7" for material 7, "p5" for past exam 5. */
export function tabKey(tab: TabRef): string {
  return `${tab.kind === 'past' ? 'p' : 'm'}${tab.id}`;
}

/** Where a tab's page is. */
export function tabHref(tab: TabRef): string {
  return tab.kind === 'past' ? `#/past/${tab.id}` : `#/materials/${tab.id}`;
}

const NONE: OpenTabs = { tabs: [], active: '' };
const storeKey = (courseId: number) => `mentora.lecture.tabs.${courseId}`;

const validId = (id: unknown): id is number => typeof id === 'number' && Number.isInteger(id) && id > 0;

/**
 * The tabs kept for a course. Tabs kept before past exams could be open have no kind and were materials, and their
 * `active` was the material's id.
 */
export function loadTabs(courseId: number, store: Store = localStorage): OpenTabs {
  const kept = store.getItem(storeKey(courseId));
  if (kept === null) return NONE;
  try {
    const value = JSON.parse(kept) as { tabs?: unknown; active?: unknown };
    const seen = new Set<string>();
    const tabs = (Array.isArray(value.tabs) ? value.tabs : []).flatMap((t: Partial<OpenTab> | null): OpenTab[] => {
      if (!validId(t?.id)) return [];
      const kind: TabKind = t.kind === 'past' ? 'past' : 'material';
      if (t.kind !== undefined && t.kind !== 'past' && t.kind !== 'material') return [];
      const key = tabKey({ kind, id: t.id });
      if (seen.has(key)) return [];
      seen.add(key);
      return [{ kind, id: t.id, name: typeof t.name === 'string' ? t.name : '' }];
    });
    const active =
      typeof value.active === 'string'
        ? value.active
        : validId(value.active)
          ? tabKey({ kind: 'material', id: value.active })
          : '';
    return { tabs, active: seen.has(active) ? active : '' };
  } catch {
    return NONE;
  }
}

export function saveTabs(courseId: number, open: OpenTabs, store: Store = localStorage): void {
  try {
    store.setItem(storeKey(courseId), JSON.stringify(open));
  } catch {
    // Storage full or blocked: the tabs are only not remembered for the next visit.
  }
}

/** Shows a tab: in its place if open (its name brought up to date), else a new tab at the end. */
export function showTab(open: OpenTabs, tab: OpenTab): OpenTabs {
  const key = tabKey(tab);
  const at = open.tabs.findIndex((t) => tabKey(t) === key);
  if (at < 0) return { tabs: [...open.tabs, { kind: tab.kind, id: tab.id, name: tab.name }], active: key };
  const kept = open.tabs[at];
  if (kept === undefined || kept.name === tab.name || tab.name === '') {
    return open.active === key ? open : { ...open, active: key };
  }
  const tabs = open.tabs.slice();
  tabs[at] = { ...kept, name: tab.name };
  return { tabs, active: key };
}

/**
 * Closes a tab. Closing the one on screen shows its neighbour, the tab to its right or else the one to its left;
 * `active` '' means the last tab was closed.
 */
export function closeTab(open: OpenTabs, key: string): OpenTabs {
  const at = open.tabs.findIndex((t) => tabKey(t) === key);
  if (at < 0) return open;
  const tabs = open.tabs.filter((t) => tabKey(t) !== key);
  if (open.active !== key) return { tabs, active: open.active };
  const next = tabs[at] ?? tabs[at - 1];
  return { tabs, active: next ? tabKey(next) : '' };
}

/** Moves the tab `key` to stand where `to` stands (dragged onto it), the others moving aside. */
export function moveTab(open: OpenTabs, key: string, to: string): OpenTabs {
  const from = open.tabs.findIndex((t) => tabKey(t) === key);
  const target = open.tabs.findIndex((t) => tabKey(t) === to);
  if (from < 0 || target < 0 || from === target) return open;
  const tabs = open.tabs.slice();
  const [tab] = tabs.splice(from, 1);
  if (tab === undefined) return open;
  tabs.splice(target, 0, tab);
  return { ...open, tabs };
}

/** The names of what the course has now, by kind; a kind not read yet is null, and its tabs are left as they are. */
export interface CourseNames {
  material: ReadonlyMap<number, string> | null;
  past: ReadonlyMap<number, string> | null;
}

/**
 * The tabs of what is still in the course, with their names as the course has them now: a material or past exam
 * deleted (or moved to another course) goes. `keep` stays whatever the lists say (the tab on screen, which may be newer
 * than the list).
 */
export function keepTabs(open: OpenTabs, names: CourseNames, keep: string): OpenTabs {
  let changed = false;
  const tabs = open.tabs.flatMap((t) => {
    const list = names[t.kind];
    if (list === null) return [t];
    const name = list.get(t.id);
    if (name === undefined) {
      if (tabKey(t) === keep) return [t];
      changed = true;
      return [];
    }
    if (name === t.name) return [t];
    changed = true;
    return [{ ...t, name }];
  });
  if (!changed) return open;
  return { tabs, active: tabs.some((t) => tabKey(t) === open.active) ? open.active : '' };
}
