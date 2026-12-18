import { useEffect, useRef, type RefObject } from 'react';

export interface StripPlayback {
  secondsPerScreen: number;
  onPause: () => void;
  onEnd: () => void;
}

// Keep subpixel motion across frames, but never catch up time spent waiting for an image.
export function useStripPlayback(ref: RefObject<HTMLDivElement | null>, axis: 'vertical' | 'ltr' | 'rtl', playback?: StripPlayback) {
  const callbacks = useRef(playback);
  callbacks.current = playback;
  const seconds = playback?.secondsPerScreen ?? 0;
  useEffect(() => {
    const el = ref.current;
    if (!el || seconds <= 0) return;
    const horizontal = axis !== 'vertical';
    let raf = 0, previous = 0, fraction = 0, atEndSince = 0;
    let stopped = false;
    const pause = () => {
      stopped = true;
      cancelAnimationFrame(raf);
      callbacks.current?.onPause();
    };
    const visibility = () => {
      previous = 0;
      atEndSince = 0;
      if (document.hidden) cancelAnimationFrame(raf);
      else if (!stopped) raf = requestAnimationFrame(frame);
    };
    const frame = (now: number) => {
      if (stopped || document.hidden || !callbacks.current) return;
      const elapsed = previous ? Math.min(64, now - previous) : 0;
      previous = now;
      const size = horizontal ? el.clientWidth : el.clientHeight;
      const position = horizontal ? Math.abs(el.scrollLeft) : el.scrollTop;
      const limit = (horizontal ? el.scrollWidth : el.scrollHeight) - size;
      const waiting = el.querySelectorAll<HTMLElement>('[data-reading-pending]');
      const bounds = el.getBoundingClientRect();
      let blocked = false;
      for (const tile of waiting) {
        const rect = tile.getBoundingClientRect();
        if (horizontal ? rect.right <= bounds.left || rect.left >= bounds.right : rect.bottom <= bounds.top || rect.top >= bounds.bottom) continue;
        if (tile.dataset.readingPending === 'error') return pause();
        blocked = true;
        break;
      }
      if (!size || blocked) {
        atEndSince = 0;
      } else if (position >= limit - 0.75) {
        atEndSince ||= now;
        if (now - atEndSince >= 500) {
          stopped = true;
          callbacks.current.onEnd();
          return;
        }
      } else {
        atEndSince = 0;
        fraction += size * elapsed / (1000 * seconds);
        const move = Math.floor(fraction);
        if (move > 0) {
          fraction -= move;
          if (horizontal) el.scrollLeft += axis === 'rtl' ? -move : move;
          else el.scrollTop += move;
        }
      }
      raf = requestAnimationFrame(frame);
    };
    el.addEventListener('pointerdown', pause, { passive: true });
    el.addEventListener('wheel', pause, { passive: true });
    document.addEventListener('visibilitychange', visibility);
    visibility();
    return () => {
      stopped = true;
      cancelAnimationFrame(raf);
      el.removeEventListener('pointerdown', pause);
      el.removeEventListener('wheel', pause);
      document.removeEventListener('visibilitychange', visibility);
    };
  }, [axis, ref, seconds]);
}
