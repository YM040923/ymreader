export interface SiteFields {
  siteName: string;
  thumbnailWidth: number;
  thumbnailHeight: number;
  language: string;
  scraperEnabled: boolean;
  ebookTypeAutoDetect: 'off' | 'comics' | 'all';
}

const owned = {
  site: ['siteName'],
  scraper: ['language', 'scraperEnabled'],
  ebook: ['ebookTypeAutoDetect'],
  thumbnails: ['thumbnailWidth', 'thumbnailHeight'],
} as const satisfies Record<string, readonly (keyof SiteFields)[]>;

export type SiteSection = keyof typeof owned;

// The GET includes legacy paths, registration, theme and other unrelated values.
// The PUT accepts individual fields. Never round-trip the GET body, even on retry.
export function siteChanges(section: SiteSection, saved: SiteFields, draft: SiteFields) {
  const patch: Partial<SiteFields> = {};
  for (const key of owned[section]) {
    if (saved[key] !== draft[key]) Object.assign(patch, { [key]: draft[key] });
  }
  return patch;
}
