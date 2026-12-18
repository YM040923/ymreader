import type { ApiComic } from "@/hooks/useComicTypes";

export interface WorkUnit {
  id: string;
  workId: string;
  comicId: string;
  title: string;
  displayLabel: string;
  supplement?: boolean;
  relativePath?: string;
  internalPath?: string;
  format?: string;
  fileSize?: number;
  copies?: number; // 此版本内容相同的文件总份数，仅多份时返回
  editions?: WorkUnit[];
  editionMode?: ComicEdition["editionMode"];
  startPage: number;
  pageCount: number;
  sortIndex: number;
  coverUrl?: string;
  coverAspectRatio?: number;
  lastReadPage?: number;
  lastReadAt?: string | null;
  readingStatus?: string;
}

export interface Work {
  id: string;
  libraryId: string;
  title: string;
  rootPath: string;
  seriesId?: string;
  metadataHostType?: "work";
  metadataHostId?: string;
  representativeComicId?: string;
  coverComicId: string;
  coverUrl?: string;
  itemCount: number;
  fileCount?: number;
  formats?: string[];
  completedItemCount?: number;
  pageCount: number;
  fileSize: number;
  totalReadTime?: number;
  lastReadAt?: string | null;
  addedAt?: string;
  updatedAt?: string;
  sortOrder?: number;
  author?: string;
  publisher?: string;
  year?: number | null;
  description?: string;
  language?: string;
  genre?: string;
  status?: string;
  metadataSource?: string;
  externalRating?: number;
  externalRatingMax?: number;
  externalRatingSource?: string;
  tags?: Array<{ id?: number; name: string; color?: string }>;
  categories?: Array<{ id?: number; name: string; slug?: string; icon?: string }>;
  coverAspectRatio?: number;
  isFavorite?: boolean;
  rating?: number | null;
  readingStatus?: string;
  manualMembership?: boolean;
  continueComicId?: string;
  continuePage?: number;
  continueUnitId?: string;
  recallPages?: number[];
  units: WorkUnit[];
}

export interface ComicLocation {
  comicId: string;
  libraryId: string;
  relativePath: string;
  directory: string;
  absolutePath?: string;
  exists: boolean;
  isFolder: boolean;
  canDownload: boolean;
}

export interface ComicEdition {
  id: string;
  libraryId: string;
  title: string;
  relativePath: string;
  format: string;
  type: string;
  fileSize: number;
  pageCount: number;
  lastReadPage: number;
  lastReadAt?: string | null;
  coverUrl: string;
  workId?: string;
  unitId?: string;
  editionMode?: "auto" | "separate" | "bound";
}

export type EditionAction = "bind" | "split" | "auto";

export interface WorkQueryOptions {
  search?: string;
  tags?: string[];
  favoritesOnly?: boolean;
  category?: string;
  readingStatus?: string;
  metaFilter?: string;
  uncategorized?: boolean;
  untagged?: boolean;
  libraryIds?: string[];
  directory?: string;
  sortBy?: string;
  sortOrder?: string;
  page?: number;
  pageSize?: number;
  cursor?: string;
  excludeWorkId?: string;
}

export interface WorkListResponse {
  works: Work[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  nextCursor?: string;
  cursorAccepted?: boolean;
}

export type WorkComicState = Pick<
  ApiComic,
  "lastReadPage" | "lastReadAt" | "readingStatus"
>;

export interface WorkReadingTarget {
  unit: WorkUnit;
  page: number;
  isContinue: boolean;
}
