"use client";

import { WorkMetadataSearch } from "./WorkMetadataSearch";

interface Props {
  seriesId: string;
  libraryId?: string;
  groupName: string;
  contentType?: string;
  allowMemberSync?: boolean;
  onApplied?: (warning?: string) => void;
}

// Use one field selector and Apply guard for both grouped metadata dialogs.
export function SeriesMetadataSearch({ seriesId, ...props }: Props) {
  return <WorkMetadataSearch {...props} targetKind="series" workId={seriesId} />;
}
