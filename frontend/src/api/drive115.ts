import { apiPath } from "@/lib/base-path";

export interface Drive115Status {
  connected: boolean;
  userName?: string;
  mismatch?: string[];
  tasks?: Record<string, Drive115Sync>;
  libraries: Array<{ libraryId: string; folderName: string; needsSync?: boolean }>;
}

export interface Drive115Folder {
  id: string;
  name: string;
}

export interface Drive115Sync {
  running: boolean;
  folders: number;
  files: number;
  added: number;
  updated: number;
  missing: number;
  error?: string;
  complete: boolean; // 书架快照已发布，补齐可能仍在进行或已暂停
  limited?: boolean; // 仅指目录扫描达到限额
  preparing?: boolean;
  prepared?: number;
  prepareTotal?: number;
  chapterCovers?: number;
  failed?: number;
  paused?: boolean;
  conflicts?: string[];
  conflictCount?: number;
}

type AuthorizeState = "waiting" | "scanned" | "connected" | "expired" | "cancelled";

function request<T>(path: string, method: "GET" | "POST", signal: AbortSignal, body?: object): Promise<T>;
function request<T>(path: string, method: "DELETE", signal: AbortSignal): Promise<T | void>;
async function request<T>(path: string, method: "GET" | "POST" | "DELETE", signal: AbortSignal, body?: object): Promise<T | void> {
  const res = await fetch(apiPath(`/api/admin/drive115${path}`), {
    method,
    signal,
    mode: "same-origin",
    cache: "no-store",
    ...(body && { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
  });
  if (!res.ok) {
    const data = await res.json().catch(() => null);
    throw new Error(data?.error || `HTTP ${res.status}`);
  }
  if (method === "DELETE") {
    const text = await res.text();
    return text ? JSON.parse(text) : undefined;
  }
  return res.json();
}

const syncPath = (id: string) => `/libraries/${encodeURIComponent(id)}/sync`;

export const drive115 = {
  status: (signal: AbortSignal) => request<Drive115Status>("/status", "GET", signal),
  authorize: (signal: AbortSignal) =>
    request<{ id: string; qrcode: string; expiresIn: number }>("/authorize", "POST", signal),
  check: (id: string, signal: AbortSignal) =>
    request<{ state: AuthorizeState }>("/authorize/check", "POST", signal, { id }),
  disconnect: (signal: AbortSignal) => request<void>("/authorization", "DELETE", signal),
  folders(cid: string, offset: number, signal: AbortSignal) {
    const query = new URLSearchParams({ cid, offset: String(offset) });
    return request<{ folders: Drive115Folder[]; nextOffset?: number }>(`/folders?${query}`, "GET", signal);
  },
  create: (name: string, folder: Drive115Folder, signal: AbortSignal) =>
    request<{ id: string }>("/libraries", "POST", signal, {
      name, folderId: folder.id, folderName: folder.name,
    }),
  start: (id: string, signal: AbortSignal) => request<Drive115Sync>(syncPath(id), "POST", signal),
  prepare: (id: string, signal: AbortSignal) =>
    request<Drive115Sync>(`/libraries/${encodeURIComponent(id)}/prepare`, "POST", signal),
  progress: (id: string, signal: AbortSignal) => request<Drive115Sync>(syncPath(id), "GET", signal),
  stop: (id: string, signal: AbortSignal) => request<Drive115Sync | void>(syncPath(id), "DELETE", signal),
};
