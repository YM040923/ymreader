"use client";

import { useCallback, useEffect, useRef, useState, type SetStateAction } from "react";
import { apiClient } from "@/lib/apiClient";
import { useAuth } from "@/lib/auth-context";
import { getBasePath } from "@/lib/base-path";

type Values = Record<string, unknown>;
type Mark = { id: string; timestamp?: number; updatedAt?: number };
type Delta = { id: string; updatedAt: number; item?: Mark };
type Snapshot = {
  items: Mark[];
  values: Values;
  imported?: Mark[];
  defaults?: Values;
  pending: Delta[];
  patch?: { values: Values; reset: boolean };
  clock: number;
};
type View = { key: string; data: Snapshot; ready: boolean; error: string };
type Channel = {
  view: View;
  url: string;
  marks: boolean;
  listeners: Set<(view: View) => void>;
  running: boolean;
  again: boolean;
};

const channels = new Map<string, Channel>();
const empty: Snapshot = { items: [], values: {}, pending: [], clock: 0 };
const options = { timeout: 6000 };
const ownerKey = "ymreader:legacy-reader-owner:v1";

function read(key: string): Snapshot | null {
  try {
    const raw = localStorage.getItem(key);
    return raw && JSON.parse(raw) || null;
  } catch { return null; }
}

function notify(channel: Channel, data: Snapshot, error = "") {
  const { key } = channel.view;
  try { localStorage.setItem(key, JSON.stringify(data)); }
  catch { if (error) error = "本地存储不可用，请保持页面打开并恢复连接"; }
  channel.view = { key, data, ready: true, error };
  channel.listeners.forEach(listener => listener(channel.view));
}

function applyPatch(base: Values, changes: Values) {
  const result = { ...base };
  for (const [key, value] of Object.entries(changes)) {
    if (value === null) delete result[key];
    else result[key] = value;
  }
  return result;
}

async function exchange(channel: Channel, data: Snapshot): Promise<Snapshot> {
  const { url } = channel;
  if (!channel.marks) {
    let result: { values: Values } | undefined;
    if (data.defaults) {
      result = await apiClient.put(url, { values: data.defaults, importOnly: true }, options);
    }
    if (data.patch) result = await apiClient.put(url, data.patch, options);
    result ??= await apiClient.get<{ values: Values }>(url, options);
    if (!result?.values) throw new Error("Invalid reader preferences");
    return { ...empty, values: result.values };
  }

  const imported = data.imported ?? [];
  for (let i = 0; i < imported.length; i += 20) {
    await apiClient.post(url, { items: imported.slice(i, i + 20), importOnly: true }, options);
  }
  for (let i = 0; i < data.pending.length; i += 20) {
    const batch = data.pending.slice(i, i + 20);
    await apiClient.post(url, {
      items: batch.flatMap(d => d.item ? [d.item] : []),
      deleted: batch.filter(d => !d.item),
    }, options);
  }
  const items: Mark[] = [];
  let after = "";
  do {
    const page = await apiClient.get<{ items: Mark[]; next: string }>(
      url + (after ? `&after=${encodeURIComponent(after)}` : ""), options,
    );
    if (!Array.isArray(page.items) || (page.next && page.next === after)) throw new Error("Invalid bookmarks");
    items.push(...page.items);
    after = page.next;
  } while (after);
  return { ...empty, items, clock: data.clock };
}

function release(channel: Channel) {
  if (!channel.running && !channel.listeners.size) channels.delete(channel.view.key);
}

async function sync(channel: Channel) {
  if (channel.running) {
    channel.again = true;
    return;
  }
  channel.running = true;
  do {
    channel.again = false;
    const sent = channel.view.data;
    try {
      const result = await exchange(channel, sent);
      // Edits made during a request stay in the durable queue until their own response.
      if (channel.view.data === sent) notify(channel, result);
    } catch {
      notify(channel, channel.view.data, "连接失败，重新联网或下次打开时重试");
    }
  } while (channel.again);
  channel.running = false;
  release(channel);
}

async function initialize(channel: Channel, owner: string, load: () => Promise<Mark[] | Values>) {
  if (channel.view.data === empty) {
    let data = empty;
    try {
      if (!localStorage.getItem(ownerKey)) localStorage.setItem(ownerKey, owner);
      if (localStorage.getItem(ownerKey) === owner) {
        const legacy = await load();
        if (Array.isArray(legacy)) {
          if (legacy.length) data = { ...empty, imported: legacy, items: legacy };
        } else if (Object.keys(legacy).length) {
          data = { ...empty, defaults: legacy, values: legacy };
        }
      }
    } catch { /* A disabled legacy store must not block account sync. */ }
    if (channels.get(channel.view.key) !== channel) return;
    channel.view = { ...channel.view, data };
  }
  void sync(channel);
}

function useChannel(marks: boolean, kind: string, scope: string, legacy: () => Promise<Mark[] | Values>) {
  const { user } = useAuth();
  const account = user?.id ?? "";
  const owner = JSON.stringify([getBasePath(), account]);
  const key = account && scope ? `ymreader:sync:v1:${JSON.stringify([owner, marks, kind, scope])}` : "";
  const load = useRef(legacy);
  load.current = legacy;
  const [view, setView] = useState<View>({ key: "", data: empty, ready: false, error: "" });
  useEffect(() => {
    if (!key) return;
    let channel = channels.get(key);
    if (!channel) {
      const query = new URLSearchParams({ kind, account });
      if (!marks) query.set("scope", scope);
      const path = marks ? `${encodeURIComponent(scope)}/marks` : "preferences";
      const cached = read(key);
      channel = {
        view: { key, data: cached ?? empty, ready: false, error: "" },
        marks, url: `/reading/${path}?${query}`, listeners: new Set(), running: false, again: false,
      };
      channels.set(key, channel);
      void initialize(channel, owner, load.current);
    }
    const current = channel;
    current.listeners.add(setView);
    setView(current.view);
    const reconnect = () => { if (!current.running) void sync(current); };
    window.addEventListener("online", reconnect);
    return () => {
      window.removeEventListener("online", reconnect);
      current.listeners.delete(setView);
      release(current);
    };
  }, [account, key, kind, marks, owner, scope]);

  const change = useCallback((modify: (data: Snapshot) => Snapshot) => {
    const channel = channels.get(key);
    if (!channel?.view.ready) return;
    const next = modify(channel.view.data);
    if (next === channel.view.data) return;
    notify(channel, next, channel.view.error);
    void sync(channel);
  }, [key]);
  return { ...(key && view.key === key ? view : { data: empty, ready: !scope, error: "" }), change };
}

export function useReaderMarks<T extends Mark>(comicId: string, kind: "comic" | "novel" | "highlight", loadLegacy: () => Promise<T[]>) {
  const { data, ready, error, change } = useChannel(true, kind, comicId, loadLegacy);
  const setItems = useCallback((action: SetStateAction<T[]>) => change(current => {
    const before = current.items as T[];
    const after = typeof action === "function" ? action(before) : action;
    const old = new Map(before.map(item => [item.id, item]));
    const pending = new Map(current.pending.map(d => [d.id, d]));
    let clock = current.clock;
    const items = after.map(item => {
      const previous = old.get(item.id);
      old.delete(item.id);
      if (item === previous || JSON.stringify(item) === JSON.stringify(previous)) return item;
      clock = Math.max(Date.now(), clock + 1, (previous?.updatedAt ?? 0) + 1, item.timestamp ?? 0);
      const next = { ...item, updatedAt: clock };
      pending.set(item.id, { id: item.id, updatedAt: clock, item: next });
      return next;
    });
    old.forEach((item, id) => {
      clock = Math.max(Date.now(), clock + 1, (item.updatedAt ?? item.timestamp ?? 0) + 1);
      pending.set(id, { id, updatedAt: clock });
    });
    return { ...current, items, pending: [...pending.values()], clock };
  }), [change]);
  return { items: data.items as T[], setItems, ready, error };
}

export function useReaderPreferences(kind: "comic" | "novel", scope: string, legacy: () => Values) {
  const { data, ready, error, change } = useChannel(false, kind, scope, async () => legacy());
  const update = useCallback((patch: Values) => {
    if (!Object.keys(patch).length) return;
    change(current => ({
      ...current, values: applyPatch(current.values, patch),
      patch: { reset: current.patch?.reset ?? false, values: { ...current.patch?.values, ...patch } },
    }));
  }, [change]);
  const reset = useCallback(() => change(() => ({ ...empty, patch: { reset: true, values: {} } })), [change]);
  return { values: data.values, ready, update, reset, error };
}
