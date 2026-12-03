/**
 * How much text a plan's clip size holds, in words people understand rather
 * than bytes: "about 2,500 words (around 5 pages)". Round figures, rounded
 * down, so it never promises more than fits: an average English word with its
 * space is about 6 bytes, and a page about 500 words. (The website says the
 * same, from the same rule: server/internal/site/words.go.)
 */
export function describeClipSize(bytes: number): string {
  const words = roundDown(bytes / 6);
  return `about ${words.toLocaleString('en-US')} words (${describePages(roundDown(words / 500))})`;
}

/** Just the words: "about 2,500 words". */
export function clipWords(bytes: number): string {
  return `about ${roundDown(bytes / 6).toLocaleString('en-US')} words`;
}

function describePages(pages: number): string {
  if (pages >= 600) return 'several novels';
  if (pages >= 250) return 'a whole novel';
  if (pages === 1) return 'around 1 page';
  if (pages > 1) return `around ${pages.toLocaleString('en-US')} pages`;
  return 'a few paragraphs';
}

function roundDown(n: number): number {
  if (n < 1) return 0;
  const mag = 10 ** Math.floor(Math.log10(n));
  let best = 0;
  for (const f of [1, 1.5, 2, 2.5, 3, 4, 5, 6, 7.5, 8]) {
    const v = Math.floor(f * mag);
    if (v <= n && v > best) best = v;
  }
  return best;
}
