import { useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { ChevronLeft, ChevronRight, History, X } from 'lucide-react';
import NSFWCoverGuard from '@/components/NSFWCoverGuard';
import { apiPath } from '@/lib/base-path';
import { useDialogA11y } from '@/lib/dialog-a11y';
import { useLocale } from '@/lib/i18n';
import { chapterHeading, type recallFrames } from '@/lib/reader/workFolio';
import type { WorkUnit } from '@/types/work';
import styles from './detail.module.css';

function fitPage(event: React.SyntheticEvent<HTMLImageElement>) {
  const image = event.currentTarget;
  const ratio = image.naturalHeight / image.naturalWidth;
  image.dataset.portrait = String(ratio > 1);
  image.dataset.strip = String(ratio > 2.3);
}

export function ArtworkDialog({ src, label, close, move, error, prev, next }: {
  src: string; label: string; close: () => void; move?: (by: number) => void; error?: () => void; prev?: boolean; next?: boolean;
}) {
  const en = useLocale().locale === 'en';
  useDialogA11y(true, 'work-picture', close);
  return createPortal(<div className={styles.backdrop} onClick={e => { if (e.target === e.currentTarget) close(); }}>
    <div role="dialog" id="work-picture" aria-modal="true" aria-label={label} className={styles.lightbox}
      onKeyDown={e => {
        if (move && ['ArrowLeft', 'ArrowRight'].includes(e.key)) {
          e.preventDefault();
          move(e.key === 'ArrowRight' ? 1 : -1);
        }
      }}>
      <div><strong aria-live="polite">{label}</strong><button type="button" data-autofocus aria-label={en ? 'Close' : '关闭'} onClick={close}><X size={21} /></button></div>
      <div className={styles.picture} key={src}><img src={src} alt={label} onLoad={fitPage} onError={error ?? close} /></div>
      {move && <Arrows move={move} prev={prev} next={next} />}
    </div>
  </div>, document.body);
}

export function WorkCover({ cover, title, hidden, flat, enlarge }: {
  cover: string; title: string; hidden: boolean; flat: boolean; enlarge: () => void;
}) {
  const en = useLocale().locale === 'en';
  const [failed, setFailed] = useState(false);
  return <div className={styles.space} data-cover-mode={flat ? 'flat' : 'floating'}>
    {!flat && <div className={styles.base} aria-hidden="true"><div className={styles.cast} /><div className={styles.orbit} /></div>}
    <div className={flat ? styles.flat : styles.book}>
      {!flat && <><div className={styles.backCover} /><div className={styles.edges} /><div className={styles.pages} /></>}
      <div className={styles.cover}>
        <NSFWCoverGuard src={cover} alt={title} isNSFW={hidden} blurEnabled={hidden} fill unoptimized onError={() => setFailed(true)} />
        {!hidden && !failed && <button type="button" aria-label={en ? 'Enlarge cover' : '放大封面'} onClick={enlarge} />}
      </div>
    </div>
  </div>;
}

function Arrows({ move, prev, next }: { move: (by: number) => void; prev?: boolean; next?: boolean }) {
  const en = useLocale().locale === 'en';
  return <div className={styles.arrows}>
    <button type="button" aria-label={en ? 'Previous page' : '上一页'} disabled={prev === false} onClick={() => move(-1)}><ChevronLeft size={18} /></button>
    <button type="button" aria-label={en ? 'Next page' : '下一页'} disabled={next === false} onClick={() => move(1)}><ChevronRight size={18} /></button>
  </div>;
}

export function Recall({ frames, units, onEmpty }: {
  frames: ReturnType<typeof recallFrames>; units: WorkUnit[]; onEmpty: () => void;
}) {
  const en = useLocale().locale === 'en';
  const [missing, setMissing] = useState<string[]>([]);
  const [open, show] = useState(false);
  const [selected, select] = useState<string>();
  const origin = useRef(0);
  const available = frames.map(frame => ({ ...frame, src: apiPath(`/api/comics/${encodeURIComponent(frame.comicId)}/page/${frame.page}?recall=1`) }))
    .filter(frame => !missing.includes(frame.src));
  const at = available.findIndex(frame => frame.src === selected);
  const index = at === -1 ? available.length - 1 : at;
  const frame = available[index];
  if (!frame) return null;
  const label = chapterHeading(units[frame.index], en) + (en ? ` · p. ${frame.relative + 1}` : ` · 第 ${frame.relative + 1} 页`);
  const move = (by: number) => { if (available[index + by]) select(available[index + by].src); };
  const skip = () => {
    if (available.length <= 1) { onEmpty(); return; }
    setMissing(prev => [...prev, frame.src]);
    select((available[index - 1] || available[index + 1]).src);
  };
  return <aside className={styles.recall}>
    <h2><History size={20} />{en ? 'Previously' : '前情回看'}</h2>
    <div className={styles.print}>
      <button type="button" aria-label={`${en ? 'Enlarge' : '放大回看'} ${label}`} onClick={() => show(true)}
        onTouchStart={e => { origin.current = e.touches[0].clientX; }}
        onTouchEnd={e => {
          const dx = e.changedTouches[0].clientX - origin.current;
          if (Math.abs(dx) > 38) { e.preventDefault(); move(dx > 0 ? -1 : 1); }
        }}>
        <img key={frame.src} src={frame.src} alt={label} draggable={false} onLoad={fitPage} onError={skip} />
      </button>
    </div>
    <div className={styles.frameFooter}><span aria-live="polite">{label}</span>
      {available.length > 1 && <Arrows move={move} prev={index > 0} next={index < available.length - 1} />}
    </div>
    {open && <ArtworkDialog src={frame.src} label={label} error={skip} close={() => show(false)} move={available.length > 1 ? move : undefined} prev={index > 0} next={index < available.length - 1} />}
  </aside>;
}
