"use client";

import { useState, type Ref } from "react";
import { BookOpen, ChevronDown, List } from "lucide-react";
import { UnitEditions } from "@/components/EditionPicker";
import { apiPath } from "@/lib/base-path";
import { useLocale, useTranslation } from "@/lib/i18n";
import { calculateStoredReadingProgress } from "@/lib/progress";
import { chapterTitle, isSupplement, type VolumeCard } from "@/lib/reader/workFolio";
import { unitFormat, unitProgress } from "@/lib/work-model";
import type { Work, WorkUnit } from "@/types/work";
import { ReaderPanel } from "./ReaderPanel";
import type { ReaderDirectoryModel } from "./readerPanelModel";
import styles from "./ReaderPanels.module.css";

interface DirectoryProps {
  work: Work;
  directory: ReaderDirectoryModel;
  current?: WorkUnit | null;
  page: number;
  total: number;
  currentRef: Ref<HTMLButtonElement>;
  onOpen: (unit: WorkUnit, page: number) => void;
  onClose: () => void;
}

function Cover({ unit, archive = false }: { unit: WorkUnit; archive?: boolean }) {
  // Cloud chapter covers can point to full pages; only use the archive thumbnail there.
  const cloud = unit.comicId.startsWith('c115_');
  const src = (!archive && !cloud && unit.coverUrl)
    || apiPath(`/api/comics/${encodeURIComponent(unit.comicId)}/thumbnail${cloud ? '?cached=1' : ''}`);
  return <span className={styles.cover} aria-hidden="true">
    <BookOpen />
    <img key={src} src={src} alt="" loading="lazy" decoding="async" onError={event => { event.currentTarget.hidden = true; }} />
  </span>;
}

export default function ReaderDirectory({ work, directory, current, page, total, currentRef, onOpen, onClose }: DirectoryProps) {
  const t = useTranslation();
  const en = useLocale().locale === "en";
  const { volumes, extras, units, volumeIndex } = directory;
  const [showExtras, setShowExtras] = useState(!!extras.length && !!current && isSupplement(current));
  const [expanded, setExpanded] = useState(() => new Set(current ? [current.comicId] : []));
  const toggleVolume = (comicId: string, button: HTMLButtonElement) => {
    const next = new Set(expanded);
    if (next.has(comicId)) next.delete(comicId);
    else {
      next.add(comicId);
      requestAnimationFrame(() => button.nextElementSibling?.firstElementChild?.scrollIntoView({ block: "nearest" }));
    }
    setExpanded(next);
  };
  const volumeName = (volume: VolumeCard) => en ? `Vol. ${volume.number}` : `第 ${volume.number} 卷`;
  const count = volumes.length
    ? (en ? `${volumes.length} volumes` : `共 ${volumes.length} 卷`)
    : (en ? `${units.length} chapters` : `共 ${units.length} 项`);

  function unitRow(unit: WorkUnit, volume?: VolumeCard, nested = false) {
    const active = unit.id === current?.id;
    const stored = calculateStoredReadingProgress(unit.lastReadPage ?? 0, unit.pageCount, unit.lastReadAt, unit.readingStatus);
    const chapter = chapterTitle(unit, en);
    const title = volume ? volumeName(volume) : chapter;
    const parent = showExtras ? volumes[volumeIndex.get(unit.comicId) ?? -1] : undefined;
    const length = active ? total : unit.pageCount;
    const pages = length > 0 ? `${active ? `${page + 1} / ` : ""}${length} ${en ? "pages" : "页"}` : "";
    const range = showExtras && !active && length > 0
      ? `${en ? "pp. " : "第 "}${unit.startPage + 1}–${unit.startPage + length}${en ? "" : " 页"}` : pages;
    const meta = [parent ? volumeName(parent) : !nested && unitFormat(unit), range,
      !active && stored > 0 && `${stored}%`].filter(Boolean).join(" · ");
    return <li key={unit.id} data-volume={volume?.number} data-current={volume ? current?.comicId === unit.comicId : active}>
      <button type="button" className={styles.entry} data-unit-id={unit.id} data-start-page={unit.startPage} ref={active ? currentRef : undefined}
        aria-current={active ? "location" : undefined}
        onClick={() => active ? onClose() : onOpen(unit, unit.editions?.length ? unitProgress(unit, work).page : unit.startPage)}>
        {!nested && <Cover unit={unit} archive={!!volume} />}
        <span className={styles.entryText}>
          <strong>{title}{volume && chapter !== title && ` · ${chapter}`}</strong>
          {meta && <span>{meta}</span>}
        </span>
        {active && <BookOpen className={styles.reading} aria-label={en ? "Reading" : "正在阅读"} />}
      </button>
      {!!unit.editions?.length && <div className={styles.editions}>
        <UnitEditions dark work={work} unit={unit} currentId={current?.id} onOpen={onOpen} />
      </div>}
    </li>;
  }

  return <ReaderPanel name="directory" icon={<List />} title={t.reader.toc} count={count} subtitle={work.title} onClose={onClose}
    toolbar={extras.length > 0 && <div className={styles.segments} role="group" aria-label={en ? "Chapter type" : "章节分类"}>
      <button type="button" aria-pressed={!showExtras} onClick={() => setShowExtras(false)}>{en ? "Main" : "正篇"}</button>
      <button type="button" aria-pressed={showExtras} onClick={() => setShowExtras(true)}>
        {en ? "Extras & appendices" : "番外与附录"} {extras.length}
      </button>
    </div>}>
    <ol className={styles.directory} key={showExtras ? "extras" : "main"}>
      {showExtras ? extras.map(unit => unitRow(unit)) : !volumes.length ? units.map(unit => unitRow(unit)) : volumes.map(volume => {
        const first = volume.units[0];
        if (volume.units.length === 1) return unitRow(first, volume);
        const open = expanded.has(first.comicId);
        const active = current?.comicId === first.comicId;
        const id = `comic-volume-${volume.number}`;
        return <li key={first.comicId} data-volume={volume.number} data-current={active}>
          <button type="button" className={styles.entry} aria-controls={id} aria-expanded={open}
            aria-current={active ? "true" : undefined} onClick={event => toggleVolume(first.comicId, event.currentTarget)}>
            <Cover unit={first} archive />
            <span className={styles.entryText}>
              <strong>{volumeName(volume)}</strong>
              <span>{unitFormat(first)} · {volume.units.length} {en ? "chapters" : "个章节"}</span>
            </span>
            <ChevronDown />
          </button>
          <ol id={id} hidden={!open} className={styles.subchapters}>
            {open && volume.units.map(unit => unitRow(unit, undefined, true))}
          </ol>
        </li>;
      })}
    </ol>
  </ReaderPanel>;
}
