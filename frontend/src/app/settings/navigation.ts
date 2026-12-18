// A single role-filtered index drives navigation, URL validation and field search.
export const sections = [
  { title: '个人设置', en: 'Personal', tabs: [
    { id: 'account', label: '我的账户', en: 'Account', fields: {
      nickname: '昵称 账号 角色 profile nickname', password: '修改密码 password', keys: '个人 API 密钥 客户端 访问凭据 api key',
    } },
    { id: 'appearance', label: '外观与浏览', en: 'Appearance', fields: {
      interface: '12 主题色 配色 明暗 浅色 深色 跟随系统 界面语言 中文 English theme palette language',
      shelf: '首页续读书架布局 错落叠放 对称景深 home shelf',
      'work-detail': '作品详情页 封面展示模式 悬浮 平面 动效 前情回看 cover recap',
      privacy: '隐私模式 敏感封面模糊 模糊成人封面 NSFW R18 privacy',
    } },
    { id: 'reader', label: '阅读器偏好', en: 'Reader', fields: {
      reading: '默认阅读模式 翻页方向 从右到左 从左到右 长条 横向 竖向 双页 单页 连续阅读 书库 作品例外 direction webtoon strip rtl ltr',
      display: '阅读背景 夜间 日间 默认缩放模式 适应宽度 高度 仿真 真实翻页效果 zoom page flip',
      tools: '自动保存阅读进度 打开时显示档案 页面翻译按钮 AI 助手 问答 progress translate', defaults: '恢复默认 重置 reset',
    } },
  ] },
  { title: '书库与内容', en: 'Libraries & content', tabs: [
    { id: 'libraries', label: '书库管理', en: 'Libraries', fields: {
      local: '本地 目录 根路径 创建 漫画 小说 混合 自动扫描 library', drive: '115 网盘 云端 绑定 扫码 同步 补齐封面',
      collections: '文件夹 作品层级与归组 排序 版本 权限 公开 启停 单库 一键刮削',
    } },
    { id: 'scan-rules', label: '扫描与整理', en: 'Scan & organize', fields: {
      exclusions: '扫描规则 路径排除 匹配预览 入库前 scan rules', ebook: '电子书类型自动识别策略 MOBI AZW3 EPUB ebook',
      grouping: '作品归组 文件夹', processing: '入库后操作 自动归类 仅手动 仅新增 AI 识别 补全资料 文件整理 硬链接 移动原件 执行 预览', 'scan-logs': '运行日志 操作记录',
    } },
    { id: 'scraper', label: '元数据刮削', en: 'Metadata', fields: {
      scraperEnabled: '全站启用内容刮削 开关 资料语言 元数据语言 scraper language', sources: '七源 刮削源 优先级 跟随全局 继承 单库 覆盖 AniList Bangumi MangaDex MangaUpdates Kitsu 腾讯动漫 哔哩哔哩漫画',
      tasks: '批量刮削 仅补缺 全部重查 候选 115', translation: '全库翻译 批量翻译 引擎 translate',
    } },
  ] },
  { title: '站点与服务', en: 'Site & services', tabs: [
    { id: 'site', label: '站点设置', en: 'Site', fields: { identity: '站点名称 站名 site name', icon: '站点图标 上传 删除 logo favicon' } },
    { id: 'ai', label: 'AI 服务', en: 'AI services', fields: {
      cloud: '云端 默认服务 配置 API 密钥 模型 协议 地址 测试 识图 翻译 推荐 问答 流式 重试 model', localAI: '本地模型 启动 local', advanced: '用量 提示词 调用记录 prompts',
    } },
  ] },
  { title: '用户与权限', en: 'Users & access', tabs: [
    { id: 'users', label: '用户管理', en: 'Users', fields: { registration: '注册策略 邀请 注册模式', users: '账号 新建 角色 重置密码 允许使用 AI 书库权限 直接授权 加入权限组 有效权限 来源 user role' } },
    { id: 'user-groups', label: '权限组', en: 'Groups', fields: { groups: '用户组 成员 书库授权 查看 下载 管理 继承 group access' } },
  ] },
  { title: '系统维护', en: 'Maintenance', tabs: [
    { id: 'diagnostics', label: '系统诊断', en: 'Diagnostics', fields: { '': '健康检查 目录权限 115 工具 渲染 PDF 报告 环境 diagnostics' } },
    { id: 'data-admin', label: '数据管理', en: 'Data management', fields: {
      storage: '存储概览 清理缓存 数据库维护 压缩 空间 cache storage database', thumbnails: '缩略图尺寸 宽度 高度 生成 补缺 重建 封面缓存 thumbnail',
      cleanup: '无效漫画 失效记录 清理', titles: '还原历史分卷标题 修复旧版 AI 重复标题',
    } },
    { id: 'logs', label: '错误日志', en: 'Error logs', fields: { '': '接口异常记录 logs error' } },
    { id: 'data-qa', label: '数据巡检', en: 'Data QA', fields: { '': '一致性检查 安全修复 孤儿标签 异常 页数 health repair dry-run' } },
    { id: 'sync-backup', label: '同步与备份', en: 'Sync & backup', fields: {
      sync: '阅读进度 书签 阅读偏好 同步 sync', exports: '导出 阅读记录 漫画库 JSON CSV export', snapshots: '书库快照 归组 恢复 snapshots restore', backup: '整站备份 backup',
    } },
    { id: 'stats', label: '阅读统计', en: 'Reading stats', fields: { '': '时长 趋势 目标 stats' } },
    { id: 'file-stats', label: '文件统计', en: 'File stats', fields: { '': '文件格式 大小 分布 file' } },
    { id: 'about', label: '关于', en: 'About', fields: {
      project: 'YMReader 项目 GitHub 版本 version', credits: 'Nowen Reader 弄文阅读 原作者 贡献者 致谢 上游 开源 许可证 GPL license',
      connections: '客户端 接入地址 协议 Komga OPDS API upstream', runtime: '运行时间 平台 构建日期 内存 技术栈 API 文档 build runtime',
    } },
  ] },
] as const;

export type SettingsTab = (typeof sections)[number]['tabs'][number]['id'];
type Tab = { id: SettingsTab; label: string; en: string; fields: Record<string, string> };
const personal = new Set<SettingsTab>(sections[0].tabs.map(tab => tab.id));

export function settingsGroups(admin: boolean, query = '', palettes = '') {
  const q = query.toLowerCase().trim();
  return sections.map(group => {
    const tabs: readonly Tab[] = group.tabs;
    return { ...group, tabs: tabs.flatMap(tab => {
      if (!admin && !personal.has(tab.id) && tab.id !== 'about') return [];
      const match = Object.entries(tab.fields).find(([id, words]) =>
        `${words} ${id} ${id === 'interface' ? palettes : ''}`.toLowerCase().includes(q));
      const titleMatch = `${group.title} ${group.en} ${tab.label} ${tab.en} ${tab.id}`.toLowerCase().includes(q);
      if (!titleMatch && !match) return [];
      return [{ ...tab, target: q && match ? match[0] : '', hint: q && match ? match[1].split(' ').find(word => word.toLowerCase().includes(q)) : '' }];
    }) };
  }).filter(group => group.tabs.length);
}

export function settingsRoute(search: string, hash: string, admin: boolean) {
  const params = new URLSearchParams(search);
  const original = params.get('tab');
  let id = original;
  let target = params.get('highlight') || hash.slice(1);
  if (id === 'work-detail') {
    id = 'appearance';
    target = 'work-detail';
  } else if (id === 'site' && target === 'scraperEnabled') {
    id = 'scraper';
  }
  const tab = settingsGroups(admin).flatMap(group => group.tabs).find(tab => tab.id === id);
  const active = tab?.id ?? 'account';
  if (!tab || !Object.prototype.hasOwnProperty.call(tab.fields, target)) target = '';
  if (original === null || active === original) return { active, target, replace: '' };
  params.set('tab', active);
  if (target) params.set('highlight', target);
  else params.delete('highlight');
  return { active, target, replace: `/settings?${params}` };
}
