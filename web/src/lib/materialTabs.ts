// The materials of a course open as tabs on the lecture screen, like a browser's tabs: which are open, in what order,
// and which was on screen, kept per course in localStorage. The address still says the one on screen (#/materials/7).

type Store = Pick<Storage, 'getItem' | 'setItem'>;

/** An open material; its name is kept so the tabs show at once, before the course is read again. */
export interface OpenTab {
  id: number;
  name: string;
}

export interface OpenTabs {
  tabs: OpenTab[];
  /** The material on screen; 0 for none. */
  active: number;
}

const NONE: OpenTabs = { tabs: [], active: 0 };
const tabsKey = (courseId: number) => `mentora.lecture.tabs.${courseId}`;

export function loadTabs(courseId: number, store: Store = localStorage): OpenTabs {
  const kept = store.getItem(tabsKey(courseId));
  if (kept === null) return NONE;
  try {
    const value = JSON.parse(kept) as Partial<OpenTabs>;
    const seen = new Set<number>();
    const tabs = (Array.isArray(value.tabs) ? value.tabs : []).flatMap((t: Partial<OpenTab>) => {
      if (typeof t?.id !== 'number' || !Number.isInteger(t.id) || t.id <= 0 || seen.has(t.id)) return [];
      seen.add(t.id);
      return [{ id: t.id, name: typeof t.name === 'string' ? t.name : '' }];
    });
    const active = typeof value.active === 'number' && seen.has(value.active) ? value.active : 0;
    return { tabs, active };
  } catch {
    return NONE;
  }
}

export function saveTabs(courseId: number, open: OpenTabs, store: Store = localStorage): void {
  try {
    store.setItem(tabsKey(courseId), JSON.stringify(open));
  } catch {
    // Storage full or blocked: the tabs are only not remembered for the next visit.
  }
}

/** Shows the material: its tab if open (its name brought up to date), else a new tab at the end. */
export function showTab(open: OpenTabs, id: number, name: string): OpenTabs {
  const at = open.tabs.findIndex((t) => t.id === id);
  if (at < 0) return { tabs: [...open.tabs, { id, name }], active: id };
  const tab = open.tabs[at];
  if (tab === undefined || tab.name === name || name === '') return open.active === id ? open : { ...open, active: id };
  const tabs = open.tabs.slice();
  tabs[at] = { id, name };
  return { tabs, active: id };
}

/**
 * Closes a tab. Closing the one on screen shows its neighbour, the tab to its right or else the one to its left;
 * `active` 0 means the last tab was closed.
 */
export function closeTab(open: OpenTabs, id: number): OpenTabs {
  const at = open.tabs.findIndex((t) => t.id === id);
  if (at < 0) return open;
  const tabs = open.tabs.filter((t) => t.id !== id);
  if (open.active !== id) return { tabs, active: open.active };
  return { tabs, active: (tabs[at] ?? tabs[at - 1])?.id ?? 0 };
}

/** Moves the tab `id` to stand where `to` stands (dragged onto it), the others moving aside. */
export function moveTab(open: OpenTabs, id: number, to: number): OpenTabs {
  const from = open.tabs.findIndex((t) => t.id === id);
  const target = open.tabs.findIndex((t) => t.id === to);
  if (from < 0 || target < 0 || from === target) return open;
  const tabs = open.tabs.slice();
  const [tab] = tabs.splice(from, 1);
  if (tab === undefined) return open;
  tabs.splice(target, 0, tab);
  return { ...open, tabs };
}

/**
 * The tabs of materials still in the course, with their names as the course has them now: a material deleted or moved
 * to another course goes. `keep` stays whatever the list says (the one on screen, which may be newer than the list).
 */
export function keepTabs(open: OpenTabs, names: ReadonlyMap<number, string>, keep: number): OpenTabs {
  let changed = false;
  const tabs = open.tabs.flatMap((t) => {
    const name = names.get(t.id);
    if (name === undefined) {
      if (t.id === keep) return [t];
      changed = true;
      return [];
    }
    if (name === t.name) return [t];
    changed = true;
    return [{ id: t.id, name }];
  });
  if (!changed) return open;
  return { tabs, active: tabs.some((t) => t.id === open.active) ? open.active : 0 };
}
