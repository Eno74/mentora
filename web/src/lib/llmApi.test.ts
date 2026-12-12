import { describe, expect, it } from 'vitest';
import { filterModels, initialModel, keyStatus } from './llmApi.ts';
import type { StoredKey } from './model.ts';

const key = (over: Partial<StoredKey>): StoredKey => ({
  provider: 'deepseek',
  model: 'deepseek-flash',
  last4: 'abcd',
  updated_at: 1,
  checked_at: 0,
  images: false,
  ...over,
});

describe('keyStatus', () => {
  it('names a refusal before anything else, and says what to do about it', () => {
    expect(keyStatus(key({ checked_at: 5, problem: 'auth' }))).toMatchObject({ label: '키 오류', tone: 'error' });
    expect(keyStatus(key({ problem: 'model_not_found' })).hint).toContain('모델을 바꾸세요');
  });

  it('tells a key the provider answered from one saved before keys were checked', () => {
    expect(keyStatus(key({ checked_at: 5 }))).toEqual({ label: '정상', tone: 'ok' });
    expect(keyStatus(key({}))).toEqual({ label: '확인 전', tone: 'muted' });
  });
});

describe('model choice', () => {
  const list = {
    models: [{ id: 'deepseek-flash' }, { id: 'deepseek-v4-pro', name: 'DeepSeek V4 Pro' }, { id: 'other' }],
    recommended: 'deepseek-flash',
  };

  it('finds models by every word of the query, in ID or name', () => {
    expect(filterModels(list.models, 'v4 PRO').map((m) => m.id)).toEqual(['deepseek-v4-pro']);
    expect(filterModels(list.models, '  ')).toHaveLength(3);
    expect(filterModels(list.models, 'deepseek nothing')).toEqual([]);
  });

  it('starts from the stored model when the list has it, else the recommended one', () => {
    expect(initialModel(list, 'deepseek-v4-pro')).toBe('deepseek-v4-pro');
    expect(initialModel(list, 'gone-model')).toBe('deepseek-flash');
    expect(initialModel({ models: [{ id: 'a' }] }, undefined)).toBe('a');
    expect(initialModel({ models: [] }, undefined)).toBe('');
  });
});
