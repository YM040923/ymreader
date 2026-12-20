// -- i18n Language Switch --
const langStorageKey = 'api-doc-lang';

function readStoredLang() {
  try {
    return localStorage.getItem(langStorageKey) || 'en';
  } catch {
    return 'en';
  }
}

function storeLang(lang) {
  try {
    localStorage.setItem(langStorageKey, lang);
  } catch {
    // Ignore storage errors in private/sandboxed/file contexts.
  }
}

let currentLang = readStoredLang();

function detectBasePath() {
  const pathname = window.location.pathname;
  const suffix = '/api-doc.html';
  if (!pathname.endsWith(suffix)) {
    return '';
  }
  const basePath = pathname.slice(0, -suffix.length).replace(/\/+$/, '');
  return basePath === '/' ? '' : basePath;
}

function updateDeploymentExamples() {
  const basePath = detectBasePath();
  const basePathElement = document.getElementById('current-base-path');
  const healthElement = document.getElementById('current-health-url');
  if (basePathElement) {
    basePathElement.textContent = basePath || '/';
  }
  if (healthElement) {
    healthElement.textContent = window.location.origin + basePath + '/api/health';
  }
}

function setLang(lang) {
  if (lang !== 'en' && lang !== 'zh') {
    return;
  }
  currentLang = lang;
  storeLang(lang);
  // Update toggle buttons
  document.querySelectorAll('.lang-switch button').forEach(btn => {
    btn.classList.toggle('active', btn.dataset.lang === lang);
  });
  // Update all elements with data-en/data-zh
  document.querySelectorAll('[data-' + lang + ']').forEach(el => {
    const text = el.getAttribute('data-' + lang);
    if (text !== null) {
      // For elements that use textContent (summary, description, nav, etc.)
      if (el.tagName === 'INPUT') {
        el.placeholder = text;
      } else {
        el.textContent = text;
      }
    }
  });
  // Update html lang attribute
  document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en';
}

window.setLang = setLang;

function initApiDoc() {
  document.querySelectorAll('.lang-switch button[data-lang]').forEach(btn => {
    btn.addEventListener('click', () => setLang(btn.dataset.lang));
  });

  setLang(currentLang);
  updateDeploymentExamples();
}

const ymRoutes = [
  ['GET', '/upstream/api/health', 'Nowen Reader · server address ends in /upstream', 'Nowen Reader · 客户端地址填到 /upstream，客户端会追加 /api。'],
  ['GET', '/upstream/api/comics', 'Use seriesView=true for the original app’s series layout. Legacy collections are not supported.', '原版客户端书架。seriesView=true 返回系列视图，不提供旧合集管理。'],
  ['GET', '/upstream/api/series/:id', 'Series and chapters in the original client format.', '原版系列详情，使用返回的章节 ID 阅读。'],
  ['PUT', '/upstream/api/comics/:id/progress', 'Save a zero-based page within a chapter.', '原版阅读进度，按章节内从 0 开始的页码换算。'],
  ['GET', '/upstream/api/comics/:id/bookmarks', 'Current account’s bookmarks within this book or chapter.', '当前账号的书签；合订本按话返回相对页。'],
  ['GET', '/upstream/api/comics/:id/highlights', 'Novel highlights. Unsupported offsets cannot be converted.', '原版小说划线。不能无损转换的精确字符偏移不予保存。'],
  ['GET', '/upstream/api/user/reader-preferences', 'Shared reader preferences. Only equivalent options are translated.', '兼容阅读偏好，仅同步两端语义相同的字段。'],
  ['POST', '/upstream/api/comics/:id/bookmarks', 'Save a bookmark for the current account.', '为当前账号保存书签；漫画 pageIndex 从 0 开始。'],
  ['GET', '/api/v1/libraries', 'Komga · use the site address when the reader appends /api/v1.', 'Komga 书库。客户端会自动追加 /api/v1 时只填站点地址。'],
  ['GET', '/api/v1/series/:id/books', 'Komga books: a chapter or volume can be a separate book.', 'Komga 书目，一个分话或分卷可以单独阅读。'],
  ['GET', '/api/v1/books/:id/pages/:pageNumber', 'Komga chapter pages start at 1.', 'Komga 读取话内图片，页码从 1 开始。'],
  ['GET', '/api/v1/books/:id/read-progress', 'Read chapter progress and completion.', '查看 Komga 分话进度和完读状态。'],
  ['PATCH', '/api/v1/books/:id/read-progress', 'Send a one-based page or completed: true.', 'Komga 保存话内页码 page（从 1 开始）或标记 completed: true。'],
  ['DELETE', '/api/v1/books/:id/read-progress', 'Clear this book’s reading progress.', '清除这本书或这一话的 Komga 进度。'],
  ['GET', '/api/reading/:id/marks', 'Native marks: kind= comic, novel or highlight. Use after to continue.', '原生书签与划线。kind 取 comic、novel 或 highlight，after 用于续查。'],
  ['POST', '/api/reading/:id/marks', 'Sync items and deleted marks for the current account.', '同步当前账号新增及删除的标记。'],
  ['GET', '/api/reading/preferences', 'Read the signed-in reader’s preferences.', '读取当前账号的阅读偏好。'],
  ['PUT', '/api/reading/preferences', 'Update the selected preferences scope.', '更新指定范围的阅读偏好。'],
  ['GET', '/api/admin/drive115/status', 'Admin · 115 connection and library status.', '管理员 · 115 绑定状态与书库信息。'],
  ['GET', '/api/admin/drive115/folders', 'Admin · browse remote folders on demand.', '管理员 · 按需浏览 115 远端目录。'],
  ['GET', '/api/admin/drive115/libraries/:id/sync', 'Admin · check a 115 library job without starting it.', '管理员 · 查询 115 同步状态，不启动任务。'],
  ['POST', '/api/admin/drive115/libraries/:id/sync', 'Admin · start a 115 directory sync. Contacts the provider.', '管理员 · 主动同步 115 目录，会访问网盘。'],
  ['POST', '/api/admin/drive115/libraries/:id/prepare', 'Admin · fill missing 115 covers and indexes.', '管理员 · 主动补齐 115 封面与目录。'],
  ['GET', '/api/admin/data-qa/issues', 'Admin · read issues and summary from one scan.', '管理员 · 一次巡检返回明细与汇总，115 待补项不计入异常。'],
  ['POST', '/api/admin/data-qa/fix-preview', 'Admin · preview selected issueIds without writing.', '管理员 · 指定 issueIds 预览，不写入。'],
  ['POST', '/api/admin/data-qa/fix', 'Admin · submit only reviewed issueIds with confirm: true.', '管理员 · 仅提交已预览并确认的 issueIds，需 confirm: true。'],
  ['GET', '/api/admin/libraries/layout-snapshots', 'Admin · per-library snapshot summaries, not full backups.', '管理员 · 各书库的快照摘要，不是整站备份。'],
  ['GET', '/api/admin/libraries/:id/layout/snapshots/:snapshotId', 'Admin · download a layout and metadata snapshot.', '管理员 · 下载书库归组及作品资料快照。'],
  ['POST', '/api/admin/libraries/:id/layout/preview', 'Admin · send snapshotId to review grouping, metadata and conflicts.', '管理员 · 传 snapshotId 核对文件归属、资料覆盖和冲突。'],
  ['POST', '/api/admin/libraries/:id/layout/apply', 'Admin · send snapshotId and token. Review metadataChanges and explicitly confirm with confirmMetadata: true when nonempty. Preview again if stale.', '管理员 · 提交 snapshotId 和 token。若 metadataChanges 非空，先核对资料覆盖并明确同意，再传 confirmMetadata: true。数据变化后需重新预览。'],
];
for (const [method, path, en, zh] of ymRoutes) {
  const row = document.createElement('div');
  row.className = 'endpoint ' + (path.endsWith('/health') ? 'public-endpoint' : path.startsWith('/api/admin/') ? 'admin-only' : 'auth-required');
  row.dataset.search = [method, path, en, zh].join(' ');
  const header = document.createElement('div');
  header.className = 'endpoint-header';
  const methodLabel = document.createElement('span');
  methodLabel.className = `method method-${method}`;
  methodLabel.textContent = method;
  const route = document.createElement('span');
  route.className = 'path';
  route.textContent = path;
  header.append(methodLabel, route);
  const body = document.createElement('div');
  body.className = 'endpoint-body';
  const note = document.createElement('p');
  note.className = 'description';
  note.dataset.en = en;
  note.dataset.zh = zh;
  note.textContent = en;
  body.append(note);
  row.append(header, body);
  document.getElementById('endpoints-ym').append(row);
}

// Initialize language on load
if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', initApiDoc);
} else {
  initApiDoc();
}

// Toggle endpoint body
document.querySelectorAll('.endpoint-header').forEach(header => {
  header.addEventListener('click', () => {
    header.parentElement.classList.toggle('open');
  });
});

// Count endpoints
const totalEndpoints = document.querySelectorAll('.endpoint').length;
document.getElementById('total-groups').textContent = document.querySelectorAll('.endpoint-group').length;
document.getElementById('total-endpoints').textContent = totalEndpoints;

// Search
const searchInput = document.getElementById('search');
searchInput.addEventListener('input', () => {
  const q = searchInput.value.toLowerCase().trim();
  document.querySelectorAll('.endpoint').forEach(ep => {
    const searchData = (ep.getAttribute('data-search') || '').toLowerCase();
    if (!q || searchData.includes(q)) {
      ep.classList.remove('hidden');
    } else {
      ep.classList.add('hidden');
    }
  });
});

// Sidebar active state on scroll
const sections = document.querySelectorAll('.endpoint-group');
const navLinks = document.querySelectorAll('.nav-group');

function updateActiveNav() {
  let currentId = '';
  sections.forEach(section => {
    const rect = section.getBoundingClientRect();
    if (rect.top <= 100) {
      currentId = section.id;
    }
  });
  navLinks.forEach(link => {
    link.classList.toggle('active', link.getAttribute('href') === '#' + currentId);
  });
}

window.addEventListener('scroll', updateActiveNav);
updateActiveNav();

// Smooth scroll for sidebar links
navLinks.forEach(link => {
  link.addEventListener('click', (e) => {
    e.preventDefault();
    const target = document.querySelector(link.getAttribute('href'));
    if (target) {
      target.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
  });
});
