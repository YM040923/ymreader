export type Rights = { canView: boolean; canDownload: boolean; canManage: boolean };
export type GroupRights = { id: string; name: string; description?: string; libraries: (Rights & { id: string })[] };
export const permissions = [['canView', '查看'], ['canDownload', '下载'], ['canManage', '管理']] as const;

// A public library grants view only. Direct and group grants are additive per action.
export function accessSummary(library: { id: string; enabled: boolean; defaultAccess: string }, direct: Rights, groups: GroupRights[]) {
  if (!library.enabled) return '书库已禁用，授权暂不生效';
  const grants = groups.map(group => ({ name: group.name, access: group.libraries.find(row => row.id === library.id) }));
  const result = permissions.flatMap(([field, name]) => {
    const sources: string[] = [];
    if (field === 'canView' && library.defaultAccess === 'public') sources.push('公开书库');
    if (direct[field]) sources.push('直接授权');
    for (const grant of grants) if (grant.access?.[field]) sources.push(`组「${grant.name}」`);
    return sources.length ? [`${name}：${sources.join('、')}`] : [];
  });
  return result.join('；') || '无权限';
}

export function togglePermission<T extends Rights>(access: T, field: keyof Rights): T {
  const next = { ...access, [field]: !access[field] };
  if (field === 'canView' && !next.canView) next.canManage = next.canDownload = false;
  if (next.canDownload || next.canManage) next.canView = true;
  return next;
}

// An account already exists when these independent writes begin. Report partial
// failure without retrying creation or skipping unrelated grants.
export type GrantStep = { label: string; save: () => Promise<void> };
export async function saveGrants(steps: GrantStep[]) {
  const failures: string[] = [];
  for (const step of steps) {
    try { await step.save(); }
    catch (err) { failures.push(`${step.label}${err instanceof Error ? `（${err.message}）` : ''}`); }
  }
  return failures;
}
