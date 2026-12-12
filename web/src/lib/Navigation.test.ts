import { describe, expect, it } from 'vitest';
import type { CourseHomeDetail, Material } from './model.ts';
import { courseInitials, materialsByWeek } from './Navigation.tsx';

const material = (id: number, category: Material['category'] = 'lecture') =>
  ({ id, name: `m${id}`, category }) as Material;
const week = (n: number, topic: string, ids: number[]) => ({
  week: n,
  date: '',
  topic,
  question: '',
  material_ids: ids,
});

describe('materialsByWeek', () => {
  it('lists each week with materials once, those in no week last, and leaves class transcripts out', () => {
    const course = {
      material_list: [material(1), material(2), material(3), material(4, 'transcript'), material(5, 'syllabus')],
      weeks: [week(1, '', []), week(6, '표본분포', [1]), week(7, '', [2, 4, 1])],
    } as unknown as CourseHomeDetail;
    expect(materialsByWeek(course).map((g) => [g.label, g.materials.map((m) => m.id)])).toEqual([
      ['6주차 · 표본분포', [1]],
      ['7주차', [2]],
      ['그 밖의 자료', [3, 5]],
    ]);
  });
});

describe('courseInitials', () => {
  it('takes two letters of the name, past brackets and numbers', () => {
    expect(courseInitials('기초통계학')).toBe('기초');
    expect(courseInitials('(2학기) 경제학원론')).toBe('경제');
    expect(courseInitials('data structures')).toBe('DA');
  });
});
