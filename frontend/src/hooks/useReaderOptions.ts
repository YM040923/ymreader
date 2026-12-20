"use client";

import { useCallback, useMemo } from "react";
import { type ReaderOptions, defaultReaderOptions } from "@/types/reader";
import {
  READER_OPTIONS_BY_WORK_KEY, resolveReaderOptions, splitReaderOptionsUpdate,
} from "@/lib/reader-options-storage";
import { useReaderPreferences } from "./useReaderSync";

function stored(key: string) {
  return JSON.parse(localStorage.getItem(key) || "{}") ?? {};
}

function encode(partial: Partial<ReaderOptions>) {
  const { mode, direction, infiniteScroll, ...fields } = partial;
  const result: Record<string, unknown> = { ...fields };
  if (mode || infiniteScroll !== undefined) {
    result.webMode = mode === "strip" ? mode : infiniteScroll ? "webtoon" : mode ?? "single";
  }
  if (direction) result.webDirection = direction;
  return result;
}

function decode(values: Record<string, unknown>): Partial<ReaderOptions> {
  const result: Partial<ReaderOptions> = {};
  for (const [key, value] of Object.entries(values)) {
    if (!Object.prototype.hasOwnProperty.call(defaultReaderOptions, key)) continue;
    if (key === "detailCoverMode" && value !== "flat" && value !== "floating") continue;
    if (key === "imageFilterPreset" ? typeof value === "string" :
        typeof value === typeof defaultReaderOptions[key as keyof ReaderOptions]) {
      Object.assign(result, { [key]: value });
    }
  }
  const mode = values.webMode ?? values.appMode;
  const dir = values.webDirection ?? values.appDirection;
  if (mode === "webtoon" || mode === "strip" || mode === "single" || mode === "double") {
    result.mode = mode;
    result.infiniteScroll = mode === "webtoon";
  }
  if (dir === "ttb" || dir === "rtl" || dir === "ltr") result.direction = dir;
  return result;
}

export function useReaderOptions(scopeId = "", libraryId = "") {
  const global = useReaderPreferences("comic", "global", () => encode(stored("reader-options")));
  const library = useReaderPreferences("comic", libraryId ? `library:${libraryId}` : "", () => ({}));
  const scoped = useReaderPreferences("comic", scopeId, () =>
    encode(splitReaderOptionsUpdate(stored(READER_OPTIONS_BY_WORK_KEY)[scopeId] ?? {}).scoped));
  const inherited = useMemo(() => ({
    ...defaultReaderOptions, ...decode(global.values), ...decode(library.values),
  }), [global.values, library.values]);
  const options = useMemo(() => resolveReaderOptions(inherited, {}, {
    [scopeId]: decode(scoped.values),
  }, scopeId), [inherited, scopeId, scoped.values]);
  const updateGlobal = global.update;
  const updateScoped = scoped.update;
  const updateOptions = useCallback((partial: Partial<ReaderOptions>) => {
    if (!scopeId) {
      updateGlobal(encode(partial));
      return;
    }
    const parts = splitReaderOptionsUpdate(partial);
    updateGlobal(encode(parts.global));
    updateScoped(encode(parts.scoped));
  }, [scopeId, updateGlobal, updateScoped]);
  // Never clear the global channel: it also owns detail preferences and app-only keys.
  // Encode webMode/webDirection explicitly rather than falling back to the app's values.
  const resetReader = useCallback(() => {
    const { mode, direction, continuousReading, readerBackground, fitMode, containerWidth,
      pageFlipEffect, progressTracking, defaultOverlay, showTranslate, showAIChat } = defaultReaderOptions;
    updateGlobal(encode({ mode, direction, continuousReading, readerBackground, fitMode, containerWidth,
      pageFlipEffect, progressTracking, defaultOverlay, showTranslate, showAIChat }));
  }, [updateGlobal]);
  return {
    options, inherited, updateOptions,
    loaded: global.ready && library.ready && scoped.ready,
    error: global.error || library.error || scoped.error,
    hasOverride: Object.keys(scoped.values).length > 0,
    reset: scopeId ? scoped.reset : resetReader,
  };
}
