// The words and choices of the LLM API settings: what a stored key's state is called, and how a model list is searched.
import type { ModelList, Provider, StoredKey } from './model.ts';

/** The OpenAI-compatible provider: any service at an address the user gives. */
export const CUSTOM = 'custom';

export type KeyTone = 'ok' | 'warn' | 'error' | 'muted';

export interface KeyStatus {
  label: string;
  tone: KeyTone;
  /** What to do about it, when something is wrong. */
  hint?: string;
}

/** A stored key's state: refused (and why), answered by the provider, or not checked since it was saved. */
export function keyStatus(key: StoredKey): KeyStatus {
  switch (key.problem) {
    case 'auth':
      return { label: '키 오류', tone: 'error', hint: '서비스가 이 키를 받지 않습니다. ⋯에서 키를 바꾸세요.' };
    case 'billing':
      return {
        label: '잔액 부족',
        tone: 'warn',
        hint: '계정에 잔액이나 사용 한도가 없습니다. 서비스에서 결제를 확인하세요.',
      };
    case 'permission':
      return {
        label: '모델 권한 없음',
        tone: 'warn',
        hint: '이 키로는 고른 모델을 쓸 수 없습니다. ⋯에서 모델을 바꾸세요.',
      };
    case 'model_not_found':
      return { label: '모델 없음', tone: 'warn', hint: '서비스가 이 모델 ID를 모릅니다. ⋯에서 모델을 바꾸세요.' };
  }
  return key.checked_at > 0 ? { label: '정상', tone: 'ok' } : { label: '확인 전', tone: 'muted' };
}

/** The name a service goes by in the settings. */
export function serviceName(provider: Pick<Provider, 'name' | 'label'>): string {
  return provider.name === CUSTOM ? 'OpenAI 호환 (주소 직접)' : provider.label;
}

/** Where each service hands out API keys. */
export const keyPages: Record<string, string> = {
  deepseek: 'https://platform.deepseek.com/api_keys',
  anthropic: 'https://console.anthropic.com/settings/keys',
  openai: 'https://platform.openai.com/api-keys',
  google: 'https://aistudio.google.com/apikey',
  openrouter: 'https://openrouter.ai/keys',
};

/** The host of an address, for a line that has no room for the whole of it. */
export function hostOf(baseUrl: string | undefined): string {
  if (!baseUrl) return '';
  try {
    return new URL(baseUrl).host;
  } catch {
    return baseUrl;
  }
}

/** The models whose ID or name contains every word of query, in the list's order. */
export function filterModels(models: ModelList['models'], query: string): ModelList['models'] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return models;
  return models.filter((m) => {
    const text = `${m.id} ${m.name ?? ''}`.toLowerCase();
    return words.every((w) => text.includes(w));
  });
}

/**
 * The model to select first: the stored one when the list has it (changing a model starts from the current one), else
 * the recommended one, else the first.
 */
export function initialModel(list: ModelList, stored: string | undefined): string {
  if (stored && list.models.some((m) => m.id === stored)) return stored;
  return list.recommended ?? list.models[0]?.id ?? '';
}

/** Refusals of a model list that are about what was typed: the dialog stays on the key step to fix it. */
export const keyStepProblems: Record<string, true> = {
  invalid_key: true,
  key_rejected: true,
  key_billing: true,
  invalid_base_url: true,
  base_url_private: true,
  provider_busy: true,
  rate_limited: true,
  network: true,
};
