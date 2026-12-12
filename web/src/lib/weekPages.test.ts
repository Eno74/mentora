import { describe, expect, it } from 'vitest';
import { barBox, blocksInPages, moveEdge, pageAt, rangeLine } from './weekPages.ts';

describe('rangeLine', () => {
  it('says the pages and what they went by', () => {
    expect(rangeLine({ from: 12, to: 30, basis: 'transcript', reason: '3주차 녹취 기준' })).toBe(
      'p.12–30 (3주차 녹취 기준)',
    );
    expect(rangeLine({ from: 5, to: 5, basis: 'user', reason: '' })).toBe('p.5 (손으로 정함)');
    expect(rangeLine({ from: 1, to: 4, basis: 'even', reason: '' })).toBe('p.1–4 (추정)');
  });
});

describe('dragging an edge', () => {
  it('reads the page under the pointer, kept within the file', () => {
    expect(pageAt(0, 200, 40)).toBe(1);
    expect(pageAt(99, 200, 40)).toBe(20);
    expect(pageAt(250, 200, 40)).toBe(40);
    expect(pageAt(-5, 200, 40)).toBe(1);
  });

  it('never lets a week lose its last page', () => {
    expect(moveEdge({ from: 10, to: 20 }, 'from', 25)).toEqual({ from: 20, to: 20 });
    expect(moveEdge({ from: 10, to: 20 }, 'to', 3)).toEqual({ from: 10, to: 10 });
    expect(moveEdge({ from: 10, to: 20 }, 'to', 31)).toEqual({ from: 10, to: 31 });
  });

  it('draws pages as a share of the bar', () => {
    expect(barBox(11, 20, 40)).toEqual({ left: 25, width: 25 });
  });
});

describe('blocksInPages', () => {
  const blocks = [
    { from: 1, to: 2 },
    { from: 3, to: 5 },
    { from: 6, to: 6 },
    { from: 7, to: 9 },
  ];
  it('keeps the blocks written from the week’s pages, those over an edge too, with how many come before', () => {
    expect(blocksInPages(blocks, 4, 7)).toEqual({ blocks: [blocks[1], blocks[2], blocks[3]], offset: 1 });
  });
  it('gives the whole note back as it is', () => {
    expect(blocksInPages(blocks, 1, Number.POSITIVE_INFINITY).blocks).toBe(blocks);
  });
  it('gives nothing when no block is of those pages', () => {
    expect(blocksInPages(blocks, 20, 30)).toEqual({ blocks: [], offset: 0 });
  });
});
