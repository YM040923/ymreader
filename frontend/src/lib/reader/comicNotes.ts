type Mark = { comicId: string; pageIndex: number; note?: string };
type Chapter = { comicId: string; startPage: number; pageCount: number; displayLabel: string; title: string };

function plain(value: string): string {
  return value.replace(/\s+/g, " ").trim().replace(/[\\`*_{}[\]()<>!#|~]/g, "\\$&");
}

export function comicNotes(comicId: string, title: string, marks: Mark[], chapters: Chapter[]) {
  const filename = (title.replace(/[\\/:*?"<>|\x00-\x1f]/g, "_").trim().slice(0, 90) || "漫画") + "-书签.md";
  const pages = marks.filter(m => m.comicId === comicId && Number.isSafeInteger(m.pageIndex) && m.pageIndex >= 0)
    .sort((a, b) => a.pageIndex - b.pageIndex);
  if (!pages.length) return null;
  const units = chapters.filter(c => c.comicId === comicId).sort((a, b) => a.startPage - b.startPage);
  const lines = [`# ${plain(title) || "漫画"} · 书签`, ""];
  let at = 0;
  for (const { pageIndex, note } of pages) {
    while (at < units.length && pageIndex >= units[at].startPage + units[at].pageCount) at++;
    const chapter = units[at];
    const label = chapter && pageIndex >= chapter.startPage ? plain(chapter.displayLabel || chapter.title) : "";
    lines.push(`- 第 ${pageIndex + 1} 页${label ? ` · ${label}（话内第 ${pageIndex - chapter.startPage + 1} 页）` : ""}`);
    if (note?.trim()) {
      for (const line of note.trim().split(/\r\n?|\n/)) lines.push(`  > ${plain(line)}`);
    }
  }
  return { filename, text: lines.join("\n") + "\n" };
}
