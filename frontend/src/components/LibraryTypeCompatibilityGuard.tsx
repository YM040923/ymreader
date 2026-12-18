"use client";

import { useEffect } from "react";

const LEGACY_MIXED_OPTION_SELECTOR = 'select option[value="mixed"]';

/**
 * Removes the retired mixed-library option from legacy forms that may still be
 * present in an older component chunk. The database migration converts stored
 * mixed libraries before the UI loads, while this guard keeps both current and
 * temporarily cached frontend bundles limited to comic and novel choices.
 */
export function LibraryTypeCompatibilityGuard() {
  useEffect(() => {
    const removeLegacyOptions = (root: ParentNode) => {
      root.querySelectorAll(LEGACY_MIXED_OPTION_SELECTOR).forEach((option) => option.remove());
    };

    removeLegacyOptions(document);
    const observer = new MutationObserver((records) => {
      for (const record of records) {
        for (const node of record.addedNodes) {
          if (!(node instanceof Element)) continue;
          // querySelectorAll 不包含根节点，直接插入 select 的 option 也要处理。
          if (node.matches(LEGACY_MIXED_OPTION_SELECTOR)) node.remove();
          else if (node.childElementCount) removeLegacyOptions(node);
        }
      }
    });
    observer.observe(document.body, { childList: true, subtree: true });

    return () => observer.disconnect();
  }, []);

  return null;
}
