import { describe, expect, it } from 'vitest';
import { beforeText, changeLine, changesByMessage, evidenceHref } from './memoryLabels.ts';
import type { MemoryChange } from './model.ts';

const change = (id: number, message: number, over: Partial<MemoryChange> = {}): MemoryChange => ({
  id,
  course_id: 3,
  memory_id: id,
  action: 'add',
  kind: 'concept',
  concept: '포인터',
  level: 'confused',
  text: '이중 포인터를 헷갈려 함',
  before: '',
  before_level: '',
  source: 'chat',
  session_id: 7,
  message_id: message,
  created_at: id,
  ...over,
});

describe('memory changes in a conversation', () => {
  it('go under the message they came from, in order; one of no message under none', () => {
    const marks = changesByMessage([change(1, 20), change(2, 0), change(3, 20), change(4, 22)]);
    expect([...marks.keys()]).toEqual([20, 22]);
    expect(marks.get(20)?.map((c) => c.id)).toEqual([1, 3]);
  });

  it('read as what was done to what', () => {
    expect(changeLine(change(1, 20))).toBe("추가 · 개념 이해 '포인터' · 헷갈림: 이중 포인터를 헷갈려 함");
    expect(changeLine(change(2, 20, { action: 'delete', kind: 'style', concept: '', level: '', text: '표로 설명' }))).toBe(
      '지움 · 설명 방식: 표로 설명',
    );
  });

  it('say what an update replaced, only as far as it changed', () => {
    const update = (before: string, before_level: MemoryChange['before_level']) =>
      beforeText(change(1, 20, { action: 'update', before, before_level }));
    expect(update('처음 봄', 'unknown')).toBe('모름 · 처음 봄');
    expect(update('이중 포인터를 헷갈려 함', 'unknown')).toBe('모름');
    expect(update('처음 봄', 'confused')).toBe('처음 봄');
    expect(beforeText(change(1, 20, { before: '처음 봄', before_level: 'unknown' }))).toBe('');
  });
});

describe('evidence', () => {
  it('opens the conversation at the page it was started on, or the past exam', () => {
    expect(evidenceHref({ kind: 'chat', id: 7, material: 12, page: 3, label: '', at: 0 })).toBe('#/materials/12/3');
    expect(evidenceHref({ kind: 'chat', id: 7, material: 12, label: '', at: 0 })).toBe('#/materials/12');
    expect(evidenceHref({ kind: 'exam', id: 40, exam: 5, label: '', at: 0 })).toBe('#/past/5');
    expect(evidenceHref({ kind: 'chat', id: 7, label: '', at: 0 })).toBe('');
  });
});
