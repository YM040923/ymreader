"use client";

import { useState } from "react";
import { Cog, Monitor, RotateCcw, SlidersHorizontal } from "lucide-react";
import { useLocale, useTranslation } from "@/lib/i18n";
import type { ReaderOptions } from "@/types/reader";
import { ReaderPanel } from "./ReaderPanel";
import styles from "./ReaderPanels.module.css";

interface ReaderOptionsPanelProps {
  options: ReaderOptions;
  onChange: (opts: Partial<ReaderOptions>) => void;
  onClose: () => void;
  onReset?: () => void;
  resetLabel?: string;
}

function Toggle({ checked, label, desc, onToggle }: {
  checked: boolean;
  label: string;
  desc?: string;
  onToggle: (value: boolean) => void;
}) {
  return <button type="button" role="switch" aria-checked={checked} className={styles.toggle} onClick={() => onToggle(!checked)}>
    <span>{label}{desc && <span className={styles.hint}>{desc}</span>}</span>
    <span aria-hidden="true" />
  </button>;
}

function FilterSlider({ label, value, min, max, onChange }: {
  label: string;
  value: number;
  min: number;
  max: number;
  onChange: (value: number) => void;
}) {
  return <label className={styles.slider}>
    <span>{label}</span><b>{value}%</b>
    <input type="range" min={min} max={max} step={1} value={value} aria-label={label} aria-valuetext={`${value}%`}
      onChange={event => onChange(Number(event.target.value))} />
  </label>;
}

// Keep inputs mounted across keystrokes so typing, IME and slider drags retain focus.
function InputWithApply({ label, value, onValueChange, onApply, placeholder, desc }: {
  label: string;
  value: string;
  onValueChange: (value: string) => void;
  onApply: () => void;
  placeholder?: string;
  desc?: string;
}) {
  const ro = useTranslation().readerOptions;
  return <form onSubmit={event => { event.preventDefault(); onApply(); }}>
    <h3>{label}</h3>
    {desc && <p className={styles.hint}>{desc}</p>}
    <div className={styles.field}>
      <input type="text" aria-label={label} value={value} onChange={event => onValueChange(event.target.value)}
        placeholder={placeholder} inputMode={placeholder ? "text" : "numeric"} />
      <button type="submit" className={styles.action}>{ro.apply}</button>
    </div>
  </form>;
}

export default function ReaderOptionsPanel({ options, onChange, onClose, onReset, resetLabel }: ReaderOptionsPanelProps) {
  const ro = useTranslation().readerOptions;
  const en = useLocale().locale === 'en';
  const [containerWidthInput, setContainerWidthInput] = useState(options.containerWidth);
  const [preloadInput, setPreloadInput] = useState(String(options.preloadCount));
  const [autoPageInput, setAutoPageInput] = useState(String(options.autoPageInterval));
  const groups = [
    ["display", ro.groupDisplay, Monitor],
    ["imageFilters", ro.groupImageFilters, SlidersHorizontal],
    ["advanced", ro.groupAdvanced, Cog],
  ] as const;
  const [group, setGroup] = useState<typeof groups[number][0]>("display");
  const fitModes = [["container", ro.fitContainer], ["width", ro.fitWidth], ["height", ro.fitHeight]] as const;
  const filterPresets = [
    { key: "default", label: ro.presetDefault, brightness: 100, contrast: 100, grayscale: 0 },
    { key: "nightOwl", label: ro.presetNightOwl, brightness: 85, contrast: 95, grayscale: 0 },
    { key: "mangaEnhance", label: ro.presetMangaEnhance, brightness: 105, contrast: 120, grayscale: 0 },
    { key: "bwEnhance", label: ro.presetBWEnhance, brightness: 100, contrast: 125, grayscale: 100 },
  ];
  const applyFilter = (preset: typeof filterPresets[number]) => onChange({
    imageBrightness: preset.brightness,
    imageContrast: preset.contrast,
    imageGrayscale: preset.grayscale,
    imageFilterPreset: preset.key,
  });

  return <ReaderPanel name="options" title={ro.title} onClose={onClose}
    toolbar={<div className={`${styles.segments} ${styles.groups}`} role="group" aria-label={ro.title}>
      {groups.map(([id, label, Icon]) => (
        <button type="button" key={id} aria-pressed={group === id} onClick={() => setGroup(id)}>
          <Icon />{label}
        </button>
      ))}
    </div>}>
    <section className={styles.options} key={group} data-options-group={group}>
      {group === "display" && <>
        <div>
          <h3>{ro.fitMode}</h3>
          <div className={styles.choice} role="group" aria-label={ro.fitMode}>
            {fitModes.map(([value, label]) => <button key={value} type="button" aria-pressed={options.fitMode === value}
              onClick={() => onChange({ fitMode: value })}>{label}</button>)}
          </div>
        </div>
        {options.mode === "double" && <Toggle checked={options.doublePageNoGap} label={ro.doublePageNoGap}
          desc={ro.doublePageNoGapDesc} onToggle={value => onChange({ doublePageNoGap: value })} />}
        <Toggle checked={options.headerVisible} label={ro.header} onToggle={value => onChange({ headerVisible: value })} />
      </>}
      {group === "imageFilters" && <>
        <div>
          <div className={styles.line}>
            <h3>{ro.imageFilterPreset}{!options.imageFilterPreset && ` · ${ro.presetCustom}`}</h3>
            <button type="button" className={styles.textButton} onClick={() => applyFilter(filterPresets[0])}>
              <RotateCcw />{ro.imageFilterReset}
            </button>
          </div>
          <div className={`${styles.choice} ${styles.presets}`} role="group" aria-label={ro.imageFilterPreset}>
            {filterPresets.map(preset => <button type="button" key={preset.key}
              aria-pressed={options.imageFilterPreset === preset.key} onClick={() => applyFilter(preset)}>{preset.label}</button>)}
          </div>
        </div>
        <FilterSlider label={ro.imageBrightness} value={options.imageBrightness} min={50} max={150}
          onChange={value => onChange({ imageBrightness: value, imageFilterPreset: null })} />
        <FilterSlider label={ro.imageContrast} value={options.imageContrast} min={50} max={150}
          onChange={value => onChange({ imageContrast: value, imageFilterPreset: null })} />
        <FilterSlider label={ro.imageGrayscale} value={options.imageGrayscale} min={0} max={100}
          onChange={value => onChange({ imageGrayscale: value, imageFilterPreset: null })} />
      </>}
      {group === "advanced" && <>
        <InputWithApply label={ro.containerWidth} value={containerWidthInput} onValueChange={setContainerWidthInput}
          onApply={() => onChange({ containerWidth: containerWidthInput })} placeholder={ro.containerWidthPlaceholder} />
        <InputWithApply label={ro.preloadCount} desc={en ? '0 disables prefetching. 115 adapts to reading speed, up to 6 images ahead.' : '0 关闭主动预读。115 会按阅读速度调整，最多提前 6 张。'} value={preloadInput} onValueChange={setPreloadInput}
          onApply={() => {
            const n = parseInt(preloadInput, 10);
            if (!isNaN(n) && n >= 0 && n <= 20) {
              onChange({ preloadCount: n });
            }
          }} />
        <InputWithApply label={ro.autoPageInterval} desc={en ? 'Seconds per page turn or per screen at 1× when scrolling. Set to 0 to disable.' : '单页、双页为每次翻页秒数，长条、横向为 1× 速度滚过一屏的秒数。设为 0 关闭。'} value={autoPageInput} onValueChange={setAutoPageInput}
          onApply={() => {
            const n = parseInt(autoPageInput, 10);
            if (!isNaN(n) && n >= 0 && n <= 300) {
              onChange({ autoPageInterval: n });
            }
          }} />
      </>}
    </section>
    <div className={styles.scope}>
      <span className={styles.hint}>{ro.scopedHint}</span>
      {onReset && <button type="button" onClick={onReset} className={styles.textButton}><RotateCcw />{resetLabel}</button>}
    </div>
  </ReaderPanel>;
}
