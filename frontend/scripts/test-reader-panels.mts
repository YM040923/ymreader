import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { directoryPosition, panelPreviewUrl, readerDirectory } from '../src/components/reader/readerPanelModel.ts';
import { chapterTitle } from '../src/lib/reader/workFolio.ts';
import { buildUnitReaderPath } from '../src/lib/reader/workNavigation.ts';
import type { WorkUnit } from '../src/types/work.ts';

function mixedBook(): WorkUnit[] {
  const units: WorkUnit[] = [];
  let episode = 79;
  for (let n = 1; n <= 12; n++) {
    const comicId = `c115_${n}`;
    const relativePath = `书/书 - Vol.${String(n).padStart(3, '0')}.cbz`;
    let startPage = 0;
    const add = (title: string, pageCount: number, supplement = false) => {
      const sortIndex = units.length;
      units.push({ id: `u${sortIndex}`, workId: 'work', comicId, title, relativePath,
        sortIndex, startPage, pageCount, displayLabel: `第${n}卷 / ${title}`, supplement });
      startPage += pageCount;
    };
    if (n <= 7) add('正文', 135);
    else {
      for (let i = 0; i < (n === 8 ? 14 : 13); i++) {
        add(`第${episode}话 第${episode}话`, 12);
        episode++;
      }
      add('特典', 3, true);
      add('附录', 2, true);
    }
  }
  return units;
}

test('83 physical targets project to 12 main volumes and 10 separate supplements', () => {
  const units = mixedBook();
  const before = structuredClone(units);
  const dir = readerDirectory(units);
  assert.equal(units.length, 83);
  assert.equal(dir.volumes.length, 12);
  assert.equal(dir.extras.length, 10);
  assert.deepEqual(dir.volumes.slice(0, 7).map(v => v.units.length), Array(7).fill(1));
  assert.equal(chapterTitle(dir.volumes[0].units[0]), '第 1 卷');
  assert.equal(chapterTitle(dir.volumes[7].units[0]), '第 79 话');
  assert.equal(chapterTitle(dir.volumes[7].units[1], true), 'Ch. 80');
  const targets = [...dir.volumes.flatMap(v => v.units), ...dir.extras];
  assert.equal(targets.length, units.length);
  assert.deepEqual(new Set(targets), new Set(units));
  for (const unit of targets) {
    assert.equal(unit, units[unit.sortIndex]);
    assert.deepEqual(directoryPosition(dir, unit.sortIndex), { current: Number(unit.comicId.slice(5)), total: 12 });
  }
  const subchapter = dir.volumes[7].units[1];
  assert.equal(buildUnitReaderPath('work', subchapter), '/reader/c115_8?page=12&workId=work&unitId=u8');
  assert.equal(buildUnitReaderPath('work', dir.extras[0]), '/reader/c115_8?page=168&workId=work&unitId=u21');
  assert.deepEqual(units, before);
});

test('flat books and ambiguous files retain their original unit counters and order', () => {
  const units = mixedBook().slice(7, 11);
  const episodes = units.map((unit, i) => ({ ...unit, comicId: `episode${i}`, relativePath: `第${79 + i}话.cbz` }));
  const duplicates = episodes.map(unit => ({ ...unit, relativePath: 'Vol.001.cbz' }));
  for (const flat of [units, episodes, duplicates, episodes.slice(0, 1)]) {
    const dir = readerDirectory(flat);
    assert.equal(dir.units, flat);
    assert.equal(dir.volumes.length, 0);
    assert.equal(dir.extras.length, 0);
    flat.forEach((_, i) => assert.deepEqual(directoryPosition(dir, i), { current: i + 1, total: flat.length }));
  }
});

test('use ordinal position rather than a file number; standalone extras stay reachable', () => {
  const book = mixedBook();
  const extra = { ...book[21], comicId: 'loose', relativePath: '特典.cbz' };
  const dir = readerDirectory([book[2], book[6], extra]);
  assert.deepEqual(dir.volumes.map(v => v.number), ['3', '7']);
  assert.deepEqual(directoryPosition(dir, 1), { current: 2, total: 2 });
  assert.equal(dir.extras[0], extra);
  assert.deepEqual(directoryPosition(dir, 2), { current: 3, total: 3 });
});

test('115 contact sheet never supplies full image URLs for other pages', () => {
  const pages = Array.from({ length: 135 }, (_, i) => `page-${i}`);
  const previews = (id: string) => pages.map((_, i) => panelPreviewUrl(id, pages, i, 77)).filter(Boolean);
  assert.deepEqual(previews('c115_8'), ['page-77']);
  assert.deepEqual(previews('local'), pages);
  const drive = ['/api/comics/c115_8/page/18', '/api/comics/c115_8/page/19'];
  assert.equal(panelPreviewUrl('c115_8', drive, 0, 1), drive[0] + '?preview=1');
  assert.equal(panelPreviewUrl('c115_8', drive, 1, 1), drive[1]);
  assert.equal(panelPreviewUrl('c115_7', drive, 0, 1), undefined);
});

test('reader uses the display counter without replacing physical navigation or page progress', () => {
  const page = readFileSync(new URL('../src/app/reader/[id]/page.tsx', import.meta.url), 'utf8');
  assert.match(page, /directoryPosition\(directory, currentVolumeIdx\)/);
  assert.match(page, /chapterCurrent=\{chapterPosition.current\}\s+chapterTotal=\{chapterPosition.total\}/);
  assert.match(page, /seriesVolumes\[currentVolumeIdx \+ 1\]/);
  assert.match(page, /seriesVolumes\[currentVolumeIdx - 1\]/);
  assert.match(page, /progressPage=\{toolbarProgressPage\}\s+progressTotalPages=\{toolbarProgressTotal\}/);
  assert.match(page, /<ReaderThumbnails[^>]+pages=\{chapterPages\} current=\{visibleRelativePage\}/);
});
