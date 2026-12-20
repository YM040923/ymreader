export function webtoonOffsets(
  pages: readonly string[],
  ratios: ReadonlyMap<string, number>,
  width: number,
  real: boolean,
): number[] {
  const offsets = [0];
  for (const url of pages) {
    const ratio = real ? ratios.get(url) : 1.5;
    const height = width > 0 && ratio ? Math.max(1, Math.round(width * ratio)) : 1200;
    offsets.push(offsets[offsets.length - 1] + height);
  }
  return offsets;
}

export function webtoonPageAt(offsets: number[], y: number): number {
  let low = 0;
  let high = offsets.length - 1;
  while (low + 1 < high) {
    const mid = Math.floor((low + high) / 2);
    if (offsets[mid] <= y) low = mid;
    else high = mid;
  }
  return low;
}

// Keep the same point of the image at the reading line even when earlier placeholders resize.
export function reflowWebtoon(
  previous: number[],
  next: number[],
  scrollTop: number,
  oldViewport: number,
  newViewport: number,
): number {
  if (previous.length < 2 || next.length < 2 || scrollTop <= 0) return 0;
  const line = scrollTop + oldViewport / 3;
  const page = Math.min(webtoonPageAt(previous, line), next.length - 2);
  const fraction = (line - previous[page]) / (previous[page + 1] - previous[page]);
  return Math.max(0, next[page] + fraction * (next[page + 1] - next[page]) - newViewport / 3);
}
