import { clipWords, describeClipSize } from './words';

describe('describeClipSize', () => {
  it('says plans’ sizes in words, as the website does', () => {
    const cases: [number, string][] = [
      [4, 'about 600 words (around 1 page)'],
      [16, 'about 2,500 words (around 5 pages)'],
      [32, 'about 5,000 words (around 10 pages)'],
      [512, 'about 80,000 words (around 150 pages)'],
      [1024, 'about 150,000 words (a whole novel)'],
      [2048, 'about 300,000 words (several novels)'],
    ];
    for (const [kb, want] of cases) expect(describeClipSize(kb * 1024), `${kb} KB`).toBe(want);
    expect(clipWords(16 * 1024)).toBe('about 2,500 words');
  });
});
