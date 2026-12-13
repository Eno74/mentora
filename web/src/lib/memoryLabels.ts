import type { MemoryChange, MemoryKind, MemoryLevel, MemoryRef, MemorySource } from './model.ts';

export const KIND_LABELS: Record<MemoryKind, string> = {
  profile: '전공·학년',
  style: '설명 방식',
  habit: '공부 습관·일정',
  concept: '개념 이해',
  mistake: '자주 틀리는 것',
  exam: '출제 경향',
  note_rule: '노트 규칙',
  other: '기타',
};

export const LEVEL_LABELS: Record<MemoryLevel, string> = { known: '앎', confused: '헷갈림', unknown: '모름' };

export const SOURCE_LABELS: Record<MemorySource, string> = {
  user: '직접 씀',
  chat: 'AI 튜터 대화에서',
  exam: '기출 채점에서',
  transcript: '녹취에서',
  note: '노트 작업에서',
};

/** The kinds a memory of a course or for every course can be, in the order its page shows them. */
export function kindsFor(course: boolean): MemoryKind[] {
  return course
    ? ['concept', 'mistake', 'exam', 'note_rule', 'style', 'other']
    : ['profile', 'style', 'habit', 'note_rule', 'other'];
}

/** What a memory is about in a few words: "개념 이해 '포인터' · 헷갈림", "설명 방식". */
export function memorySubject(m: { kind: MemoryKind; concept: string; level: MemoryLevel | '' }): string {
  let out = KIND_LABELS[m.kind];
  if (m.concept) out += ` '${m.concept}'`;
  if (m.level) out += ` · ${LEVEL_LABELS[m.level]}`;
  return out;
}

const ACTIONS: Record<MemoryChange['action'], string> = { add: '추가', update: '고침', delete: '지움' };

/** One change of the AI as a line: "추가 · 개념 이해 '포인터' · 헷갈림: 이중 포인터를 헷갈려 함". */
export function changeLine(c: MemoryChange): string {
  return `${ACTIONS[c.action]} · ${memorySubject(c)}: ${c.text}`;
}

/** What an update replaced, as far as it differs from what it is now: "모름 · 처음 봄", "모름"; "" otherwise. */
export function beforeText(c: MemoryChange): string {
  if (c.action !== 'update') return '';
  const level = c.before_level && c.before_level !== c.level ? LEVEL_LABELS[c.before_level] : '';
  const text = c.before && c.before !== c.text ? c.before : '';
  return [level, text].filter(Boolean).join(' · ');
}

/** The changes shown under each message of a conversation, by the message's id, in order. */
export function changesByMessage(list: MemoryChange[]): Map<number, MemoryChange[]> {
  const out = new Map<number, MemoryChange[]>();
  for (const c of list) {
    if (!c.message_id) continue;
    out.set(c.message_id, [...(out.get(c.message_id) ?? []), c]);
  }
  return out;
}

/** Where a piece of evidence opens: the conversation's material at the page it was started on, or the past exam. */
export function evidenceHref(r: MemoryRef): string {
  if (r.kind === 'exam') return r.exam ? `#/past/${r.exam}` : '';
  if (!r.material) return '';
  return r.page ? `#/materials/${r.material}/${r.page}` : `#/materials/${r.material}`;
}
