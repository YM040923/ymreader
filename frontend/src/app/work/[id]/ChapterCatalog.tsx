import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { ArrowDownNarrowWide, ArrowUpWideNarrow, Bookmark, Grid2X2, LayoutPanelTop, List } from 'lucide-react';
import { useLocale } from '@/lib/i18n';
import { chapterCatalog, chapterTitle, isSupplement, type VolumeCard, type ChapterGroup } from '@/lib/reader/workFolio';
import type { WorkUnit } from '@/types/work';
import styles from './detail.module.css';

export type CatalogView = 'cards' | 'grid' | 'list';

interface Props {
  units: WorkUnit[];
  indexes: Map<string, number>;
  current: number;
  selected: number;
  completed: number;
  percent: number;
  view: CatalogView;
  setView: (value: CatalogView) => void;
  volumes: VolumeCard[];
  renderUnit: (unit: WorkUnit, index: number, highlighted: boolean, volume?: VolumeCard) => ReactNode;
}

export function ChapterCatalog({ units, indexes, current, selected, completed, percent, view, setView, renderUnit, volumes }: Props) {
  const en = useLocale().locale === 'en';
  const [group, setGroup] = useState<ChapterGroup>(volumes.length ? (units[selected] && isSupplement(units[selected]) ? 'supplement' : 'main') : 'all');
  const [reverse, setReverse] = useState(false);
  const { entries, byID } = useMemo(() => {
    const byID = new Map<string, VolumeCard>();
    if (!volumes.length) return { entries: units, byID };
    const entries = volumes.map(volume => {
      for (const unit of volume.units) byID.set(unit.id, volume);
      return volume.units[0];
    });
    return { entries: entries.concat(units.filter(isSupplement)), byID };
  }, [units, volumes]);
  const { visible, counts, active } = useMemo(() => chapterCatalog(entries, group, reverse), [entries, group, reverse]);
  const groups = [ ['all', en ? 'All' : '全部'], ['main', en ? 'Main' : '正篇'], ['supplement', en ? 'Extras & appendices' : '番外与附录'] ] as const;
  const [focus, setFocus] = useState<string | undefined>(units[selected]?.id);
  const [tip, setTip] = useState<number>();
  const shelf = useRef<HTMLDivElement>(null);
  const jump = useRef(0);
  useEffect(() => () => cancelAnimationFrame(jump.current), []);

  useEffect(() => {
    if (!shelf.current || view === 'list') return;
    const tiles = shelf.current.querySelectorAll<HTMLElement>('[data-chapter-cover]');
    const show = (tile: HTMLElement) => {
      const img = tile.querySelector('img');
      if (img && !img.hasAttribute('src') && tile.dataset.chapterCover) img.src = tile.dataset.chapterCover;
      if (tile.dataset.cloudId) tile.dataset.drive115 = tile.dataset.cloudId;
    };
    if (!('IntersectionObserver' in window)) {
      tiles.forEach(show);
      return;
    }
    const observer = new IntersectionObserver(entries => {
      for (const entry of entries) {
        const tile = entry.target as HTMLElement;
        if (entry.isIntersecting) show(tile);
        else delete tile.dataset.drive115;
      }
    }, { rootMargin: '240px 0px' });
    tiles.forEach(tile => observer.observe(tile));
    return () => observer.disconnect();
  }, [visible, view]);

  const title = (index: number) => chapterTitle(units[index], en);
  const locate = (index: number) => {
    setGroup(volumes.length ? (isSupplement(units[index]) ? 'supplement' : 'main') : 'all');
    setTip(undefined);
    const card = byID.get(units[index].id);
    setFocus(units[index].id);
    if (card) index = indexes.get(card.units[0].id)!;
    cancelAnimationFrame(jump.current);
    jump.current = requestAnimationFrame(() => {
      const target = shelf.current?.querySelector<HTMLButtonElement>(`[data-unit-index="${index}"] > button`);
      target?.focus({ preventScroll: true });
      target?.scrollIntoView({ block: 'center', behavior: 'instant' });
    });
  };
  const direction = reverse ? (en ? 'Descending' : '倒序') : (en ? 'Ascending' : '正序');
  const views = [ ['cards', en ? 'Cards' : '章卡', LayoutPanelTop], ['grid', en ? 'Covers' : '原图', Grid2X2], ['list', en ? 'List' : '列表', List] ] as const;
  const cardIndex = (unit?: WorkUnit) => unit ? entries.indexOf(byID.get(unit.id)?.units[0] ?? unit) : -1;
  const stepLabel = (unit: WorkUnit) => {
    const volume = byID.get(unit.id);
    return volume ? (en ? `Vol. ${volume.number}` : `第 ${volume.number} 卷`) : chapterTitle(unit, en);
  };
  const finished = (unit: WorkUnit) => byID.get(unit.id)?.units.every(u => u.readingStatus === 'finished') ?? unit.readingStatus === 'finished';
  const finishedCount = volumes.length ? entries.filter(finished).length : completed;
  const currentCard = cardIndex(units[current]);
  const stride = Math.max(1, Math.ceil(entries.length / 60));
  const steps = Array.from({ length: Math.ceil(entries.length / stride) }, (_, k) => {
    const first = k * stride, last = Math.min(first + stride, entries.length) - 1;
    const reading = currentCard >= first && currentCard <= last;
    const done = entries.slice(first, last + 1).filter(finished).length;
    const anchor = reading ? current : indexes.get(entries[first].id)!;
    return { first, last, anchor, reading, done, label: first === last ? stepLabel(entries[first]) : `${stepLabel(entries[first])} – ${stepLabel(entries[last])}` };
  });
  const focusIndex = focus ? cardIndex(units[indexes.get(focus) ?? -1]) : -1;
  const tiles = visible.map(unit => {
    const card = byID.get(unit.id);
    return renderUnit(unit, indexes.get(unit.id)!, card ? card.units.some(u => u.id === focus) : unit.id === focus, card);
  });
  const countUnit = volumes.length && !visible.some(isSupplement) ? '卷' : counts.supplement ? '项' : '话';
  return <section className={styles.catalog} aria-labelledby="unit-heading">
    {units.length > 0 && <div className={styles.trail}>
      <div className={styles.band}>
        <h2>{en ? 'Reading trail' : '阅读轨迹'}</h2>
        <span>{en ? `${finishedCount} finished` : `已读完 ${finishedCount} ${counts.supplement ? '项' : volumes.length ? '卷' : '话'}`}</span>
        <strong aria-label={`${en ? 'Overall progress' : '整部进度'} ${percent}%`}>{percent}%</strong>
        {current >= 0 && units[current] && <button type="button" onClick={() => locate(current)} title={en ? 'Last read' : '上次读到这里'}>
          <Bookmark size={16} fill="currentColor" /><span>{title(current)}</span>
        </button>}
      </div>
      <div className={styles.steps} aria-label={en ? 'Locate a chapter' : '定位章节'} role="group" onMouseLeave={() => setTip(undefined)}>
        {steps.map(({ first, last, reading, done, label, anchor }, i) => <button type="button" key={first}
          aria-label={label} aria-current={reading ? 'step' : undefined} data-focus={focusIndex >= first && focusIndex <= last}
          data-done={done === last - first + 1 ? 'all' : done ? 'some' : 'none'}
          onMouseEnter={() => setTip(i)} onFocus={() => setTip(i)} onBlur={() => setTip(undefined)} onClick={() => locate(anchor)}>
          {reading && <Bookmark size={18} fill="currentColor" aria-hidden="true" />}
        </button>)}
      </div>
      {tip !== undefined && steps[tip] && <div className={styles.tip} role="tooltip" style={{ left: `${(tip + .5) / steps.length * 100}%`, transform: `translateX(-${(tip + .5) / steps.length * 100}%)` }}>{steps[tip].label}</div>}
    </div>}
    <div className={styles.catalogHeader}>
      <h2 id="unit-heading">{en ? 'Chapters' : '卷话目录'}</h2>
      <span className={styles.count}>{en ? `${visible.length} ${countUnit === '卷' ? 'volumes' : 'total'}` : `共 ${visible.length} ${countUnit}`}</span>
      <button type="button" className={styles.direction} onClick={() => setReverse(value => !value)} title={direction} aria-label={direction}>
        {reverse ? <ArrowUpWideNarrow size={18} /> : <ArrowDownNarrowWide size={18} />}<span>{direction}</span>
      </button>
      <div className={styles.viewSwitch} role="group" aria-label={en ? 'Chapter view' : '目录显示方式'}>
        {views.map(([value, label, Icon]) => <button type="button" key={value} title={label} aria-label={label} aria-pressed={view === value} onClick={() => setView(value)}>
          <Icon size={17} /><span>{label}</span>
        </button>)}
      </div>
      {counts.supplement > 0 && <div className={styles.groups} role="group" aria-label={en ? 'Chapter type' : '章节分类'}>
        {groups.map(([value, label]) => <button key={value} type="button" aria-pressed={active === value} disabled={!counts[value]}
          onClick={() => { setGroup(value); setFocus(undefined); }}>{label} <small>{counts[value]}</small></button>)}
      </div>}
    </div>
    <div className={styles[view]} ref={shelf}>{tiles}</div>
    {!visible.length && <p className={styles.empty}>{en ? 'No chapters available' : '暂无可阅读的卷话'}</p>}
  </section>;
}
