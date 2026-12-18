import assert from "node:assert/strict";
import fs from "node:fs";

const source = fs.readFileSync(new URL("./ScanRulesPanel.tsx", import.meta.url), "utf8");
const run = source.slice(source.indexOf("const run = async"), source.indexOf("const fetchLogs = async"));

assert.match(run, /dryRun \? "\/preview" : "\/apply", "POST", \{[\s\S]*?rules: requestRules\(rules\)/,
  "preview must POST the current form, not the saved settings");
assert.doesNotMatch(run, /"PUT"|await save\(|await fetchLogs\(/, "preview must not save or rely on persisted logs");
assert.match(run, /scanBatchId: scope === "newOnly" \? latest\?\.batchId/, "pin execution to the displayed scan");
assert.match(run, /!dryRun && dirty/, "don't apply stale saved settings while editing");
assert.match(run, /finally \{[\s\S]*setBusy\(null\)/, "failed requests must release the controls");
assert.match(source, /<ScanExclusionsPanel\s*\/>[\s\S]*appPath\("\/settings\?tab=libraries"\)[\s\S]*启用入库后操作/,
  "pre-import exclusions and the existing grouping editor must remain independent of post-import actions");
assert.match(source, /enabled, mode: "hardlink"/, "enabling organization must not silently restore move mode");
assert.match(source, /dryRun \? result\.aiCandidates : result\.inferred/, "offline candidates are not successful AI writes");
