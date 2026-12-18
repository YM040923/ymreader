import type { Work, WorkReadingTarget, WorkUnit } from '@/types/work';

const supplementSection = /^(?:番外(?:篇)?|特典|附[录錄]|附加内容|额外内容|番外与附[录錄]|附赠|extras?|bonus|specials?|appendix|supplements?)$/iu;
const supplementTitle = /(?:番外|特典|附[录錄]|附赠|特别篇|特別篇|加笔|加筆|おまけ|(?:^|[^a-z])(?:extras?|bonus|specials?|appendix|omake)(?![a-z]))/iu;

function labelParts(unit: WorkUnit) {
  const label = unit.displayLabel?.trim() || unit.title?.trim() || '';
  const parts = label.split(/\s+\/\s+/).map(part => part.trim()).filter(Boolean);
  const placeholder = /^(?:正文|全文)(?:\s*(\d+))?$/u;
  const last = parts[parts.length - 1] ?? '';
  if (last && !placeholder.test(last)) return parts;
  const selected = parts.slice(0, -1).reverse().find(part => !placeholder.test(part) && !supplementSection.test(part));
  const file = unit.relativePath?.split(/[\\/]/).filter(Boolean).pop()?.replace(/\.(?:cbz|zip|pdf|rar|cbr|7z|cb7)$/iu, '') ?? '';
  const volume = file.match(/(?:^|[\s._-])vol(?:ume)?[\s._-]*([0-9]+(?:\.\d+)?)(?:$|[\s._-])/iu)?.[1];
  const title = unit.title?.trim();
  const fallback = selected || (volume && `第${volume}卷`) || file.match(/第\s*[零〇一二三四五六七八九十百千万两\d]+\s*[卷册冊]/u)?.[0]
    || (title && !placeholder.test(title) && title !== label && title) || file;
  const segment = last.match(placeholder)?.[1];
  return fallback ? [segment ? `${fallback} · 第${segment}段` : fallback] : [];
}

export function isSupplement(unit: WorkUnit) {
  if (unit.supplement !== undefined) return unit.supplement;
  const parts = labelParts(unit);
  return supplementTitle.test(parts[parts.length - 1] || '') || parts.some(part => supplementSection.test(part)) ||
    (unit.internalPath || '').split(/[\\/]/).some(part => supplementSection.test(part));
}

export type ChapterGroup = 'all' | 'main' | 'supplement';

export type VolumeCard = { number: string; units: WorkUnit[] };

// Only collapse an unambiguous set of numbered volume files; no file or reading ID is synthesized.
export function volumeCatalog(units: WorkUnit[]): VolumeCard[] {
  const files = new Map<string, VolumeCard>();
  const numbers = new Set<string>();
  for (const unit of units) {
    if (isSupplement(unit)) continue;
    if (!unit.comicId) return [];
    const existing = files.get(unit.comicId);
    if (existing) {
      existing.units.push(unit);
      continue;
    }
    const stem = unit.relativePath?.split(/[\\/]/).pop()?.replace(/\.(?:cbz|zip|pdf|cbr|rar|7z|cb7)$/iu, '').trim();
    const number = (stem?.match(/(?:^|[\s._-])(?:vol(?:ume)?|v)[\s._-]*(\d+)$/iu)?.[1]
      ?? stem?.match(/第?\s*([0-9零〇一二三四五六七八九十百两]+)\s*[卷巻册冊]$/u)?.[1])?.replace(/^0+(?=\d)/, '');
    if (!number || numbers.has(number)) return [];
    numbers.add(number);
    files.set(unit.comicId, { number, units: [unit] });
  }
  return files.size > 1 ? Array.from(files.values()) : [];
}

export function shelfQuantity(work: Pick<Work, 'units' | 'itemCount'> | undefined, en: boolean) {
  const volumes = volumeCatalog(work?.units || []);
  if (volumes.length) return { unitCount: volumes.length, unitLabel: en ? 'volumes' : '卷' };
  const unitCount = work?.itemCount ?? 0;
  return { unitCount, unitLabel: en ? (unitCount === 1 ? 'chapter' : 'chapters') : '话/卷' };
}

export function chapterCatalog(units: WorkUnit[], group: ChapterGroup, reverse = false) {
  const supplements = units.filter(isSupplement);
  const active = supplements.length && (group !== 'main' || supplements.length !== units.length) ? group : 'all';
  const grouped = active === 'all' ? units : active === 'supplement' ? supplements : units.filter(unit => !isSupplement(unit));
  return {
    active,
    counts: { all: units.length, main: units.length - supplements.length, supplement: supplements.length },
    visible: reverse ? [...grouped].reverse() : grouped,
  };
}

export function chapterLabel(unit: WorkUnit, en = false) {
  const parts = labelParts(unit);
  const raw = (parts.pop() || (isSupplement(unit) ? (en ? 'Supplement' : '番外与附录') : (en ? 'Full book' : '整本')))
    .replace(/^vol(?:ume)?[\s._-]*(\d+)/iu, '第$1卷');
  const match = raw.match(/^(?:第\s*)?(\d+(?:\.\d+)?)\s*([话話卷章回集册冊])(?:\s*[-_:：.、·—]?\s*)(.*)$/u);
  if (match) {
    const kind = match[2].replace('話', '话').replace('冊', '册');
    const number = match[1].replace(/^0+(?=\d)/, '');
    const name = match[3].replace(/\s+/g, '') === `第${number}${kind}` ? '' : match[3];
    return { number: en ? `${/[卷册]/.test(kind) ? 'Vol.' : 'Ch.'} ${number}` : `第 ${number} ${kind}`, name };
  }
  const nonArabic = raw.match(/^(第[〇零一二三四五六七八九十百千万两]+[话話卷章回集册冊])\s*[-_:：.、·—]?\s*(.*)$/u);
  if (nonArabic) return { number: nonArabic[1], name: nonArabic[2] };
  const simple = raw.match(/^(?:第\s*)?(\d+(?:\.\d+)?)(?:\s*[-_:：、·—]\s*|\s+|$)(.*)$/u);
  if (!simple || isSupplement(unit) || supplementTitle.test(raw)) return { number: '', name: raw };
  const number = simple[1].replace(/^0+(?=\d)/, '');
  const name = simple[2].replace(/\s+/g, '').replace('話', '话') === `第${number}话` ? '' : simple[2];
  return { number: en ? `Ch. ${number}` : `第 ${number} 话`, name };
}

export function chapterTitle(unit: WorkUnit, en = false) {
  const { number, name } = chapterLabel(unit, en);
  return [number, name].filter(Boolean).join(' ');
}

export function chapterHeading(unit: WorkUnit, en = false) {
  const { number, name } = chapterLabel(unit, en);
  if (number && /^(?:第\s*\d+\s*段|[（(][上中下][）)]|番外|特典)/u.test(name)) return `${number} ${name}`;
  return number || name;
}

export type ReadMark = { comicId: string; unitId: string; page: number };

// Keep page references, never image bytes. A skipped page isn't proof of reading.
export function appendMark(previous: ReadMark[], mark: ReadMark) {
  return [...previous.filter(m => m.comicId !== mark.comicId || m.page !== mark.page), mark].slice(-16);
}

export function recallFrames(work: Work, sorted: WorkUnit[], target: WorkReadingTarget | null, recent: ReadMark[]) {
  if (!target?.isContinue || work.readingStatus === 'unread') return [];
  const final = sorted.findIndex(unit => unit.id === target.unit.id || unit.editions?.some(e => e.id === target.unit.id));
  if (final < 0) return [];
  const marks = recent.slice();
  for (const page of work.recallPages || []) {
    const unit = sorted.find(u => u.comicId === target.unit.comicId && page >= u.startPage && page < u.startPage + u.pageCount);
    if (unit) marks.push({ unitId: unit.id, comicId: unit.comicId, page });
  }
  const found = new Map<string, ReadMark & { index: number; relative: number }>();
  for (const mark of marks) {
    if (!Number.isSafeInteger(mark.page)) continue;
    const index = sorted.findIndex(u => u.id === mark.unitId && u.comicId === mark.comicId);
    if (index < 0 || index > final) continue;
    const unit = sorted[index];
    const relative = mark.page - unit.startPage;
    if (relative < 0 || relative >= unit.pageCount) continue;
    if (index === final && (mark.unitId !== target.unit.id || mark.page >= target.page)) continue;
    if (mark.comicId === target.unit.comicId && mark.page >= target.page) continue;
    if (index < final && unit.readingStatus !== 'finished' && (!unit.lastReadAt || relative > (unit.lastReadPage ?? 0))) continue;
    found.set(`${mark.comicId}:${mark.page}`, { ...mark, index, relative });
  }
  return [...found.values()].sort((a,b) => a.index - b.index || a.page - b.page).slice(-6);
}
