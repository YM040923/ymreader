"use client";

import { useTranslation } from "@/lib/i18n";

interface StatsBarProps {
  totalComics: number;
  filteredCount: number;
  unit?: string;
}

export default function StatsBar({ totalComics, filteredCount, unit }: StatsBarProps) {
  const t = useTranslation();
  return (
    <div className="flex flex-wrap items-baseline gap-x-3 text-xs tabular-nums text-muted" role="status">
      <span>
        <span className="sr-only">{t.statsBar.total} </span>
        <strong className="font-semibold text-foreground">{totalComics.toLocaleString()}</strong> {unit ?? t.statsBar.unit}
      </span>
      {filteredCount !== totalComics && (
        <span>{t.statsBar.filtered} <strong className="text-accent">{filteredCount.toLocaleString()}</strong> {unit ?? t.statsBar.unit}</span>
      )}
    </div>
  );
}
