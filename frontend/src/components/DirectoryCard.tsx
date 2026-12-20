"use client";

import { FolderOpen, ChevronRight } from "lucide-react";
import { apiPath } from "@/lib/base-path";
import type { LibraryDirectoryNode } from "@/api/libraries";
import NSFWCoverGuard from "@/components/NSFWCoverGuard";
import { usePrivacyMode } from "@/hooks/usePrivacyMode";
import { isNSFW } from "@/lib/nsfw";

interface DirectoryCardProps {
  node: LibraryDirectoryNode;
  files?: boolean;
  viewMode?: "grid" | "list";
  onOpen: (node: LibraryDirectoryNode) => void;
}

function folderCover(node: LibraryDirectoryNode): string | null {
  if (node.coverUrl) return apiPath(node.coverUrl);
  if (node.coverComicId) {
    return apiPath(`/api/comics/${encodeURIComponent(node.coverComicId)}/thumbnail`);
  }
  return null;
}

export default function DirectoryCard({ node, files, viewMode = "grid", onOpen }: DirectoryCardProps) {
  const cover = folderCover(node);
  const { enabled, blurNSFW } = usePrivacyMode();
  const kind = files || node.hasChildren ? "文件夹" : "作品目录";
  const count = `${node.workCount} ${files ? "个文件" : "部作品"}`;

  return (
    <article className={`library-book-card library-directory ${viewMode === "list" ? "library-book-row" : ""}`}>
      <div className="library-book-cover">
        {cover ? (
          <NSFWCoverGuard src={cover} alt={node.name} fill unoptimized className="object-contain"
            isNSFW={isNSFW({ title: node.name, filename: node.path })} blurEnabled={enabled && blurNSFW} />
        ) : <FolderOpen size={32} strokeWidth={1.4} aria-hidden />}
      </div>
      <div className="library-book-copy">
        <div className="library-book-heading">
          <h3 className="library-book-title">
            <button type="button" className="library-open" title={node.name} aria-label={`打开${kind} ${node.name}，${count}`} onClick={() => onOpen(node)}>
              {node.name}
            </button>
          </h3>
          <ChevronRight className="library-directory-arrow" size={16} aria-hidden />
        </div>
        <p className="library-book-meta flex items-center gap-1.5"><FolderOpen size={14} aria-hidden />{kind}</p>
        <p className="library-book-facts">{count}</p>
      </div>
    </article>
  );
}
