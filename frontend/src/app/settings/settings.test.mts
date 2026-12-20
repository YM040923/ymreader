// The browser project has no Node declarations. Keep the tested modules type-checked.
// @ts-ignore -- Node built-in, only used by the standalone test runner.
import assert from 'node:assert/strict';
// @ts-ignore -- Node built-in.
import { readFileSync } from 'node:fs';
// @ts-ignore -- Node built-in.
import { test } from 'node:test';
import { settingsGroups, settingsRoute } from './navigation.ts';
import { accessSummary, saveGrants, togglePermission } from './permissions.ts';
import { siteChanges } from './site-fields.ts';
import { formatUptime } from '../../lib/version.ts';

test('maintenance and connection shortcuts respect role boundaries', () => {
  const target = (admin: boolean, query: string) => settingsGroups(admin, query).flatMap(group => group.tabs).map(tab => [tab.id, tab.target]);
  assert.deepEqual(target(false, 'Komga'), [['about', 'connections']]);
  assert.deepEqual(target(true, '书库快照'), [['sync-backup', 'snapshots']]);
  assert.deepEqual(target(false, '书库快照'), []);
  assert.equal(settingsRoute('?tab=data-qa', '', false).active, 'account');
  assert.equal(settingsRoute('?tab=data-qa', '', true).active, 'data-qa');
  assert.equal(formatUptime(2248.382209393, false), '37 分钟 28 秒');
  assert.equal(formatUptime(90000, true), '1d 1h');
  assert.equal(formatUptime(0, false), '0 秒');
});

const source = (relative: string) => readFileSync(new URL(relative, import.meta.url), 'utf8');

test('visible tabs, field search and route permissions share one index', () => {
  const tabs = (admin: boolean, query = '') => settingsGroups(admin, query).flatMap(group => group.tabs);
  assert.equal(settingsGroups(true).length, 5);
  assert.deepEqual(tabs(false).map(tab => tab.id), ['account', 'appearance', 'reader', 'about']);
  for (const tab of tabs(true)) {
    const url = `?tab=${tab.id}`;
    assert.equal(settingsRoute(url, '', true).active, tab.id);
    assert.equal(settingsRoute(url, '', false).active, tabs(false).some(t => t.id === tab.id) ? tab.id : 'account');
  }
  assert.equal(tabs(false, '前情回看')[0].target, 'work-detail');
  assert.equal(tabs(false, '连续阅读')[0].target, 'reading');
  assert.equal(tabs(false, '115').length, 0);
  assert.equal(tabs(true, '  mangadex ')[0].target, 'sources');
  assert.equal(tabs(true, '缩略图')[0].id, 'data-admin');
  assert.equal(tabs(true, '历史分卷标题')[0].target, 'titles');
});

test('legacy links canonicalize once; back/forward can resolve each URL independently', () => {
  const details = settingsRoute('?tab=work-detail&from=books', '', false);
  assert.equal(details.active, 'appearance');
  assert.equal(details.target, 'work-detail');
  const canonical = new URL(details.replace, 'https://example.invalid');
  assert.equal(canonical.searchParams.get('from'), 'books');
  assert.deepEqual(settingsRoute(canonical.search, '', false), { active: 'appearance', target: 'work-detail', replace: '' });
  for (const search of ['?tab=site&highlight=scraperEnabled', '?tab=site']) {
    const route = settingsRoute(search, '#scraperEnabled', true);
    assert.equal(route.active, 'scraper');
    assert.equal(route.target, 'scraperEnabled');
    assert.equal(settingsRoute(search, '#scraperEnabled', false).active, 'account');
  }
  assert.equal(settingsRoute('?tab=site', '', true).active, 'site');
  assert.equal(settingsRoute('?tab=missing', '', true).active, 'account');
});

test('section PUTs never round-trip legacy fields, defaults or changes from another owner', () => {
  const saved = { siteName: 'before', language: 'auto', scraperEnabled: false, ebookTypeAutoDetect: 'off' as const,
    thumbnailWidth: 240, thumbnailHeight: 340, extraComicsDirs: ['legacy'], registrationMode: 'closed' };
  const draft = { ...saved, siteName: 'after', scraperEnabled: true, ebookTypeAutoDetect: 'comics' as const,
    thumbnailHeight: 460, registrationMode: 'open', extraComicsDirs: [] };
  assert.deepEqual(siteChanges('site', saved, draft), { siteName: 'after' });
  assert.deepEqual(siteChanges('scraper', saved, draft), { scraperEnabled: true });
  assert.deepEqual(siteChanges('scraper', draft, saved), { scraperEnabled: false });
  assert.deepEqual(siteChanges('ebook', saved, draft), { ebookTypeAutoDetect: 'comics' });
  assert.deepEqual(siteChanges('thumbnails', saved, draft), { thumbnailHeight: 460 });
  assert.deepEqual(siteChanges('site', saved, saved), {});
});

test('public view, direct grants and each group are independent per action', () => {
  const library = { id: 'one', enabled: true, defaultAccess: 'public' };
  const none = { canView: false, canDownload: false, canManage: false };
  const direct = togglePermission(none, 'canDownload');
  const a = { id: 'a', name: 'A', libraries: [{ id: 'one', ...togglePermission(none, 'canManage') }] };
  const b = { id: 'b', name: 'B', libraries: [{ id: 'one', ...direct }] };
  assert.equal(accessSummary(library, none, []), '查看：公开书库');
  assert.equal(accessSummary(library, direct, [a, b]), '查看：公开书库、直接授权、组「A」、组「B」；下载：直接授权、组「B」；管理：组「A」');
  assert.equal(accessSummary(library, none, [b]), '查看：公开书库、组「B」；下载：组「B」');
  assert.equal(accessSummary({ ...library, id: 'two', defaultAccess: 'private' }, none, [a, b]), '无权限');
  assert.match(accessSummary({ ...library, enabled: false }, direct, [a]), /禁用/);
  assert.deepEqual(togglePermission(direct, 'canView'), none);
});

test('independent authorization failures do not skip a later group or report unconditional success', async () => {
  const calls: string[] = [];
  const failures = await saveGrants(['AI', 'direct', 'group A', 'group B'].map(label => ({ label, save: async () => {
    calls.push(label);
    if (label === 'AI' || label === 'group A') throw new Error('failed');
  } })));
  assert.deepEqual(calls, ['AI', 'direct', 'group A', 'group B']);
  assert.deepEqual(failures, ['AI（failed）', 'group A（failed）']);
  assert.match(source('../../components/UserManagementPanel.tsx'), /updateAiEnabled\(userId, newAiEnabled\)/);
});

test('reader reset updates web fields without clearing the shared channel', () => {
  const hook = source('../../hooks/useReaderOptions.ts');
  const reset = hook.slice(hook.indexOf('const resetReader ='), hook.indexOf('}, [updateGlobal]);'));
  assert.match(reset, /updateGlobal\(encode\(\{ mode, direction, continuousReading/);
  assert.doesNotMatch(reset, /detailCoverMode|detailRecall|appMode|appDirection|\.\.\.|updateScoped/);
  assert.doesNotMatch(hook, /global\.reset/);
  assert.match(hook, /reset: scopeId \? scoped.reset : resetReader/);
});

test('batch scraping is not duplicated; full translation still requires a terminal event', () => {
  const panel = source('../../components/SiteSettingsPanel.tsx');
  assert.doesNotMatch(panel, /clear-search|\/api\/metadata\/batch|DefaultReadingModeSelect|FolderBrowser/);
  assert.match(panel, /href="\/scraper"/);
  assert.match(panel, /<MetadataSourceSettings/);
  assert.match(panel, /\/api\/metadata\/translate-batch/);
  assert.match(panel, /consumeBatchSSE\(res, "done"/);
  assert.match(panel, /if \(done\) throw new Error/);
});
