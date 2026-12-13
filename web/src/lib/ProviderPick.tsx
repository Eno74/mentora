import { useState } from 'react';
import { modelText } from './messages.ts';
import type { StoredKey } from './model.ts';

const PROVIDER_KEY = 'mentora.past.provider';

/** The provider whose key reads, writes and marks past exams: the one picked last, else the first with a key. */
export function usePastProvider(keys: StoredKey[]): [string, (provider: string) => void] {
  const [picked, setPicked] = useState(() => localStorage.getItem(PROVIDER_KEY) ?? '');
  const provider = keys.some((k) => k.provider === picked) ? picked : (keys[0]?.provider ?? '');
  const pick = (name: string) => {
    localStorage.setItem(PROVIDER_KEY, name);
    setPicked(name);
  };
  return [provider, pick];
}

export function ProviderPick({
  keys,
  value,
  providerLabel,
  onChange,
  label = '제공자',
}: {
  keys: StoredKey[];
  value: string;
  providerLabel: (name: string) => string;
  onChange: (name: string) => void;
  label?: string;
}) {
  return (
    <label className="field past-provider">
      <span>{label}</span>
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        {keys.map((key) => (
          <option key={key.provider} value={key.provider}>
            {providerLabel(key.provider)} · {modelText(key.model)}
          </option>
        ))}
      </select>
    </label>
  );
}
