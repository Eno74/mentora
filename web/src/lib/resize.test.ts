import { describe, expect, it } from 'vitest';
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
  PANE_MIN,
  panesFit,
  paneWidths,
  SPLIT_DEFAULT,
  SPLIT_RATIO_KEY,
  saveShare,
  splitAt,
} from './resize.ts';

function memory() {
  const map = new Map<string, string>();
  return {
    getItem: (key: string) => map.get(key) ?? null,
    setItem: (key: string, value: string) => void map.set(key, value),
    removeItem: (key: string) => void map.delete(key),
    map,
  };
}

describe('PDF and note widths', () => {
  it('never drags a column below its least width', () => {
    // A 1200 room, less the bar, between the two; the bar dragged far to either side stops at 360.
    const left = clampSplit(1200, splitAt(1200, 10));
    const right = clampSplit(1200, splitAt(1200, 1190));
    expect(paneWidths(1200, left)[0]).toBeCloseTo(PANE_MIN);
    expect(paneWidths(1200, right)[1]).toBeCloseTo(PANE_MIN);
    expect(panesFit(1200, left) && panesFit(1200, right)).toBe(true);
  });

  it('puts the middle of the bar where it is dragged to', () => {
    const share = splitAt(1216, 700);
    expect(paneWidths(1216, share)[0]).toBeCloseTo(700 - BAR_WIDTH / 2);
  });

  it('keeps the dragged proportion when the room changes, as far as the least widths allow', () => {
    const share = splitAt(1600, 600);
    expect(clampSplit(1400, share)).toBeCloseTo(share);
    // In a narrower room the PDF would fall below its least width: it keeps 360.
    expect(paneWidths(960, clampSplit(960, share))[0]).toBeCloseTo(PANE_MIN);
    expect(panesFit(960, share)).toBe(false);
  });

  it('falls back to halves where two columns do not fit', () => {
    expect(panesFit(700, 0.5)).toBe(false);
    expect(clampSplit(700, 0.2)).toBe(SPLIT_DEFAULT);
  });
});

describe('chat panel width', () => {
  it('is 440 until dragged, docked from a 1400 window', () => {
    expect(chatWidth(1400, null)).toBe(CHAT_DEFAULT);
    expect(chatDocks(1400, chatWidth(1400, null))).toBe(true);
    expect(chatDocks(1399, chatWidth(1399, null))).toBe(false);
  });

  it('docks by the width it really has', () => {
    // Dragged to 320: the lecture keeps 960 beside it from a 1280 window.
    expect(chatDocks(1280, 320)).toBe(true);
    expect(chatDocks(1279, 320)).toBe(false);
  });

  it('is dragged between its least width and half the window, never taking the lecture below 960', () => {
    expect(clampChat(1600, 100)).toBe(CHAT_MIN);
    expect(clampChat(1600, 900)).toBe(640);
    expect(clampChat(2400, 1500)).toBe(1200);
    expect(chatDocks(1600, clampChat(1600, 900))).toBe(true);
  });

  it('keeps its share of the window when the window changes', () => {
    const share = 600 / 1800;
    expect(chatWidth(1800, share)).toBe(600);
    expect(chatWidth(2400, share)).toBe(800);
    // Not below its least width, not above half the window.
    expect(chatWidth(900, share)).toBe(CHAT_MIN);
    expect(chatWidth(1000, 0.9)).toBe(500);
  });
});

describe('kept widths', () => {
  it('are remembered and read back', () => {
    const store = memory();
    saveShare(SPLIT_RATIO_KEY, 0.375, store);
    saveShare(CHAT_KEY, 0.3, store);
    expect(loadShare(SPLIT_RATIO_KEY, store)).toBe(0.375);
    expect(loadShare(CHAT_KEY, store)).toBe(0.3);
  });

  it('are forgotten on a reset, back to the defaults', () => {
    const store = memory();
    saveShare(CHAT_KEY, 0.3, store);
    saveShare(CHAT_KEY, null, store);
    expect(store.map.has(CHAT_KEY)).toBe(false);
    expect(loadShare(CHAT_KEY, store)).toBeNull();
    expect(chatWidth(1600, loadShare(CHAT_KEY, store))).toBe(CHAT_DEFAULT);
  });

  it('ignore what is not a share', () => {
    const store = memory();
    for (const kept of ['', 'abc', '0', '1', '-0.2', '3']) {
      store.setItem(SPLIT_RATIO_KEY, kept);
      expect(loadShare(SPLIT_RATIO_KEY, store)).toBeNull();
    }
  });
});
