"use client";

import { useState } from 'react';
import { Check, Monitor, Moon, Sun } from 'lucide-react';
import { ShelfPreference } from '@/components/AccountPanel';
import { usePrivacyMode } from '@/hooks/usePrivacyMode';
import { useReaderOptions } from '@/hooks/useReaderOptions';
import { useAuth } from '@/lib/auth-context';
import { useLocale, useTranslation } from '@/lib/i18n';
import { palettes, type Palette, useTheme } from '@/lib/theme-context';
import type { ReaderOptions } from '@/types/reader';

function Switch({ label, note, checked, change }: {
  label: string; note?: string; checked: boolean; change: (value: boolean) => void;
}) {
  return <div className="ys-row">
    <div><strong>{label}</strong>{note && <p>{note}</p>}</div>
    <button type="button" role="switch" className="ys-switch" aria-label={label} aria-checked={checked} onClick={() => change(!checked)}><span /></button>
  </div>;
}

export function AppearancePanel() {
  const { locale, setLocale } = useLocale();
  const en = locale === 'en';
  const { user } = useAuth();
  const { preference, palette, setTheme, setPalette } = useTheme();
  const { enabled, setEnabled, blurNSFW, setBlurNSFW } = usePrivacyMode();
  const { options, loaded, updateOptions, error } = useReaderOptions();
  const t = useTranslation().siteSettings;
  const themes = [['light', t.themeLight, Sun], ['dark', t.themeDark, Moon], ['system', t.themeSystem, Monitor]] as const;
  const covers = [
    ['floating', en ? 'Floating' : '悬浮', en ? 'A book that gently rotates in the light.' : '立体书随光影轻轻转动。'],
    ['flat', en ? 'Flat' : '平面', en ? 'A still cover that lifts on hover.' : '静止封面，鼠标移入时轻微抬升。'],
  ] as const;
  return <div className="ys-stack">
    <section id="interface" className="ys-card">
      <div><h2>{en ? 'Appearance & browsing' : '外观与浏览'}</h2><p>{en ? 'Saved in this browser. Also available in the top bar.' : '界面偏好保存在本浏览器，与顶栏同步。'}</p></div>
      <div className="ys-actions" role="group" aria-label={t.theme}>
        {themes.map(([key, label, Icon]) => <button type="button" key={key} aria-pressed={preference === key} className="ys-choice" onClick={() => setTheme(key)}>
          <Icon size={17} />{label}
        </button>)}
      </div>
      <div><h3>{en ? 'Color palette' : '主题色'}</h3>
        <div className="shell-palettes ys-palettes mt-2" role="group" aria-label={en ? 'Color palette' : '主题色'}>
          {(Object.keys(palettes) as Palette[]).map(key => <button type="button" key={key} data-palette={key} aria-pressed={palette === key} onClick={() => setPalette(key)}>
            <span aria-hidden>{key === palette && <Check />}</span>{palettes[key][en ? 1 : 0]}
          </button>)}
        </div>
      </div>
      <label className="ys-row"><strong>{en ? 'Interface language' : '界面语言'}</strong>
        <select value={locale} onChange={event => setLocale(event.target.value === 'en' ? 'en' : 'zh-CN')}>
          <option value="zh-CN">简体中文</option><option value="en">English</option>
        </select>
      </label>
    </section>
    {user && <section id="shelf" className="ys-card"><ShelfPreference key={user.id} userId={user.id} /></section>}
    <fieldset id="work-detail" className="ys-card" disabled={!loaded} aria-busy={!loaded}>
      <div><h3>{en ? 'Work details' : '作品详情页'}</h3><p>{en ? 'Cover style and recap sync with your account.' : '封面展示与回看偏好随当前账号同步。'}</p></div>
      {error && <p role="alert">{error}</p>}
      <div className="grid gap-3 sm:grid-cols-2" role="group" aria-label={en ? 'Cover style' : '封面展示模式'}>
        {covers.map(([mode, label, note]) => <button type="button" key={mode} aria-label={label} aria-pressed={options.detailCoverMode === mode}
          className="ys-choice w-full flex-col items-start text-left" onClick={() => updateOptions({ detailCoverMode: mode })}>
          <span className="flex items-center gap-2">{options.detailCoverMode === mode && <Check size={16} />}{label}</span>
          <span className="text-sm font-normal text-muted">{note}</span>
        </button>)}
      </div>
      <Switch label={en ? 'Reading recap' : '前情回看'} note={en ? 'Turning this off stops loading recap images.' : '在作品旁显示读过的画面。关闭后不再加载回看图片。'}
        checked={options.detailRecall} change={detailRecall => updateOptions({ detailRecall })} />
    </fieldset>
    <section className="ys-card" id="privacy">
      <Switch label={en ? 'Privacy mode' : '隐私模式'} note={en ? 'Applies to this browser only.' : '仅在本浏览器生效，切换账号后仍保留。'} checked={enabled} change={setEnabled} />
      {enabled && <Switch label={en ? 'Blur sensitive covers' : '模糊敏感封面'} note={en ? 'Blur covers tagged R18 or NSFW.' : '模糊带 R18 或 NSFW 标签的封面。'} checked={blurNSFW} change={setBlurNSFW} />}
    </section>
  </div>;
}

export function ReaderPreferencesPanel() {
  const { user } = useAuth();
  const { options, updateOptions, loaded, reset, error } = useReaderOptions();
  const [confirm, setConfirm] = useState(false);
  const canAI = user?.role === 'admin' || user?.aiEnabled;
  if (!loaded) return <p role="status">{error || '正在读取阅读器偏好…'}</p>;
  return <div className="ys-stack">
    <div className="ys-heading"><h2>阅读器偏好</h2><p>更改自动保存到当前账号。支持单独设置的选项，优先使用作品设置，其次是书库，最后是账号默认值。</p></div>
    {error && <p role="alert">{error}</p>}
    <section id="reading" className="ys-card">
      <h3>默认阅读方式</h3>
      <label className="ys-row"><strong>默认阅读模式</strong>
        <select value={options.mode} onChange={event => updateOptions({ mode: event.target.value as ReaderOptions['mode'] })}>
          <option value="strip">长条（横向）</option><option value="webtoon">长条（竖向）</option><option value="single">单页</option><option value="double">双页</option>
        </select>
      </label>
      <label className="ys-row"><span><strong>默认阅读方向</strong><span className="block text-sm text-muted">竖向长条始终从上到下。</span></span>
        <select value={options.direction} onChange={event => updateOptions({ direction: event.target.value as ReaderOptions['direction'] })}>
          <option value="rtl">从右到左</option><option value="ltr">从左到右</option>{options.direction === 'ttb' && <option value="ttb">从上到下</option>}
        </select>
      </label>
      <Switch label="连续阅读" note="长条模式衔接下一话；单页和双页读到末尾时自动进入下一话。" checked={options.continuousReading} change={continuousReading => updateOptions({ continuousReading })} />
    </section>
    <section id="display" className="ys-card">
      <h3>画面与翻页</h3>
      <label className="ys-row"><strong>阅读背景</strong>
        <select value={options.readerBackground} onChange={event => updateOptions({ readerBackground: event.target.value as ReaderOptions['readerBackground'] })}>
          <option value="system">跟随全站主题</option><option value="day">固定日间</option><option value="night">固定夜间</option>
        </select>
      </label>
      <label className="ys-row"><strong>默认缩放模式</strong>
        <select value={options.fitMode} onChange={event => {
          const fitMode = event.target.value as ReaderOptions['fitMode'];
          updateOptions(fitMode === 'container' ? { fitMode, containerWidth: '' } : { fitMode });
        }}>
          <option value="container">适应容器</option><option value="width">适应宽度</option><option value="height">适应高度</option>
        </select>
      </label>
      <Switch label="真实翻页（实验）" note="适用于大屏图片漫画单页、双页。仿真翻页时缩放受限；小屏、PDF、小说或减少动态效果时不可用。"
        checked={options.pageFlipEffect === 'realistic'} change={on => updateOptions({ pageFlipEffect: on ? 'realistic' : 'none' })} />
    </section>
    <section id="tools" className="ys-card">
      <h3>阅读与工具</h3>
      <Switch label="自动保存阅读进度" note="记录最后阅读位置，下次继续。" checked={options.progressTracking} change={progressTracking => updateOptions({ progressTracking })} />
      <Switch label="打开时显示档案" checked={options.defaultOverlay} change={defaultOverlay => updateOptions({ defaultOverlay })} />
      <Switch label="页面翻译按钮" checked={options.showTranslate} change={showTranslate => updateOptions({ showTranslate })} />
      <Switch label="AI 助手按钮" checked={options.showAIChat} change={showAIChat => updateOptions({ showAIChat })} />
      <p>{canAI ? '按钮仅在相应服务和阅读格式可用时出现。' : '当前账号没有 AI 权限。可以预设按钮，但需管理员授权并配置服务后才能使用。'}</p>
    </section>
    <section id="defaults" className="ys-card">
      <p>只恢复本页阅读选项，不改变详情页、其他客户端专用设置、书库或单书例外。</p>
      <div className="ys-actions">
        <button type="button" className="ys-secondary" onClick={() => { if (confirm) reset(); setConfirm(!confirm); }}>{confirm ? '确认恢复默认设置' : '恢复默认阅读器设置'}</button>
        {confirm && <button type="button" className="ys-secondary" onClick={() => setConfirm(false)}>取消</button>}
      </div>
    </section>
  </div>;
}
