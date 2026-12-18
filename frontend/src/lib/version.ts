export function formatUptime(seconds: number, en: boolean): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "—";
  const parts = [Math.floor(seconds / 86400), Math.floor(seconds / 3600) % 24, Math.floor(seconds / 60) % 60, Math.floor(seconds) % 60];
  const units = en ? ["d", "h", "m", "s"] : [" 天", " 小时", " 分钟", " 秒"];
  return parts.map((n, i) => n || (i === 3 && seconds < 1) ? `${n}${units[i]}` : "").filter(Boolean).join(" ");
}

export function formatAppVersion(value: string | null | undefined): string {
  const version = value?.trim() ?? "";
  if (!version) return "...";

  const withoutPrefix = version.replace(/^v+/i, "");
  if (/^\d/.test(withoutPrefix)) {
    return `v${withoutPrefix}`;
  }

  return version;
}
