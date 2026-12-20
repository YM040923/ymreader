import type { MetadataSource, MetadataSourcePreferences } from "@/api/libraries";

// 仅用于手动搜索。未保存全局设置时，接口中的 global 是自动刮削的默认值。
const comicSources = ["bilibili", "tencent", "anilist", "bangumi", "mangadex", "mangaupdates", "kitsu"];
const novelSources = ["googlebooks", "bangumi_novel", "anilist_novel"];

export const metadataSourceNames: Record<string, string> = {
  bilibili: "哔哩哔哩漫画", tencent: "腾讯动漫", anilist: "AniList", bangumi: "Bangumi",
  mangadex: "MangaDex", mangaupdates: "MangaUpdates", kitsu: "Kitsu", comicinfo: "漫画内嵌资料",
};

export function manualMetadataSources(novel: boolean, prefs?: MetadataSourcePreferences, libraryId?: string): MetadataSource[] {
  if (novel) return novelSources.map(id => ({ id, enabled: true }));
  const override = libraryId && prefs?.libraries && Object.prototype.hasOwnProperty.call(prefs.libraries, libraryId)
    ? prefs.libraries[libraryId] : undefined;
  const saved = override ?? (prefs?.configured ? prefs.global : undefined);
  if (!saved) return comicSources.map(id => ({ id, enabled: true }));

  // 只补齐可选项，不擅自开启缺失、关闭或不支持的来源（含整库全部关闭）。
  const remaining = new Set(comicSources);
  const ordered = saved.filter(({ id }) => remaining.delete(id));
  return [...ordered, ...Array.from(remaining, id => ({ id, enabled: false }))];
}

const comicLink = /^(?:(?:(?:https?:)?\/\/)?(?:m\.)?ac\.qq\.com\/|\/)(?:(?:comic\/)?comicinfo\/id\/|comic\/index\/id\/|comic\/detail\/id\/|comic\/|comicview\/index\/id\/)([0-9]{2,18})(?:\/cid\/[0-9]+)?\/?(?:[?#].*)?$/i;
const address = /:\/\/|^\/|ac\.qq\.com\/|^(?:www\.|(?:[a-z0-9-]+\.)+[a-z]{2,}(?:[/:?#]|$))/i;

export function metadataQuery(value: string, enabled: string[], novel: boolean) {
  const query = value.trim();
  const bili = !novel && /^(?:(?:https?:)?\/\/)?manga\.bilibili\.com\/(?:m\/)*detail\/mc([1-9][0-9]{1,8})\/?(?:[?#].*)?$/i.exec(query)?.[1];
  if (bili) return { query: `https://manga.bilibili.com/detail/mc${bili}`, sources: ["bilibili"], direct: true, error: "" };
  const id = !novel && comicLink.exec(query)?.[1];
  if (id) {
    return { query: id, sources: ["tencent"], direct: true, error: "" };
  }
  if (address.test(query)) {
    return { query: "", sources: [], direct: false, error: novel ? "请输入小说书名" : "请输入书名或哔漫、腾讯动漫作品链接" };
  }
  return { query, sources: enabled, direct: !novel && enabled.length === 1 && enabled[0] === "tencent" && /^[0-9]{2,18}$/.test(query), error: "" };
}

export function canOverwriteMetadata(checked: boolean, source: string) {
  return checked && !/^ai(?:[_-]|$)/i.test(source);
}

// 只有实际写入才刷新；部分写入需要刷新，但不能标为重试成功。
export function metadataApplyWarning(ok: boolean, data: {
  status?: string; message?: string; error?: string; syncErrors?: number; changed?: boolean; applied?: boolean;
}) {
  const message = data.message || data.error;
  if (!ok || data.status === "failed") throw new Error(message || "应用失败");
  if (data.status === "skipped" || data.status === "unchanged" || data.changed === false || data.applied === false) {
    throw new Error(message || "没有可更新的字段");
  }
  if (data.status === "warning" || data.status === "partial" || (data.syncErrors ?? 0) > 0) {
    return message || (data.syncErrors ? `部分应用：${data.syncErrors} 个阅读单元同步失败` : "仅部分资料已保存");
  }
}
