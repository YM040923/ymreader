"use client";

import { useEffect, useState } from 'react';
import { ChevronDown, ChevronRight, Plus } from 'lucide-react';
import Link from 'next/link';
import { useLocation } from 'react-router-dom';
import {
  fetchUserGroups, createUserGroup, updateUserGroup, deleteUserGroup,
  fetchGroupMembers, setGroupMembers, fetchGroupLibraryAccess, setGroupLibraryAccess,
  type UserGroup, type GroupMember,
} from '@/api/userGroups';
import { fetchUserLibraryAccess } from '@/api/libraries';
import { notifyLibraryAccessChanged } from '@/hooks/useComics';
import { accessSummary, permissions, togglePermission, type Rights } from '@/app/settings/permissions';

type Member = GroupMember & { isMember: boolean };
type LibraryRow = Rights & { id: string; name: string; enabled?: boolean; defaultAccess?: string };

// Group membership alone says nothing about which library or action was granted.
// Both the group inspector and personal editor use the same two API responses.
export async function loadReaderAccess(userId: string, groups: UserGroup[]) {
  const [direct, groupData] = await Promise.all([
    fetchUserLibraryAccess(userId),
    Promise.all(groups.map(async group => {
      const [members, access] = await Promise.all([fetchGroupMembers(group.id), fetchGroupLibraryAccess(group.id)]);
      if (!Array.isArray(members.users) || !Array.isArray(access.libraries)) throw new Error(`无法读取组「${group.name}」`);
      return { ...group, libraries: access.libraries, member: members.users.some(m => m.id === userId && m.isMember) };
    })),
  ]);
  if (!Array.isArray(direct.libraries)) throw new Error('无法读取直接授权');
  return { libraries: direct.libraries, groups: groupData };
}

function reason(err: unknown) { return err instanceof Error ? err.message : '请重试'; }

export default function UserGroupManagementPanel() {
  const location = useLocation();
  const [groups, setGroups] = useState<UserGroup[]>([]);
  const [expanded, setExpanded] = useState<string | null>(() => new URLSearchParams(location.search).get('groupId'));
  const [editing, setEditing] = useState<string | null>(null);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState('');
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    let current = true;
    setBusy(true); setError('');
    fetchUserGroups().then(data => { if (current) setGroups(data); })
      .catch(err => { if (current) setError(`无法读取权限组：${reason(err)}`); })
      .finally(() => { if (current) setBusy(false); });
    return () => { current = false; };
  }, [retry]);

  function edit(group?: UserGroup) {
    setEditing(group?.id ?? '');
    setName(group?.name ?? ''); setDescription(group?.description ?? '');
    setError('');
  }
  async function save(remove?: UserGroup) {
    if (busy || (!remove && !name.trim())) return;
    if (remove && !window.confirm(`删除权限组「${remove.name}」？组内 ${remove.memberCount ?? 0} 名成员将失去来自此组的授权。`)) return;
    setBusy(true); setError('');
    try {
      if (remove) {
        await deleteUserGroup(remove.id);
        notifyLibraryAccessChanged();
        if (expanded === remove.id) setExpanded(null);
      } else if (editing) await updateUserGroup(editing, { name: name.trim(), description });
      else await createUserGroup({ name: name.trim(), description });
      setEditing(null);
      setRetry(n => n + 1);
    } catch (err) { setError(`权限组${remove ? '删除' : '保存'}失败：${reason(err)}`); setBusy(false); }
  }
  const form = <form className="ys-stack" onSubmit={event => { event.preventDefault(); void save(); }}>
    <label className="ys-field">权限组名称<input required value={name} onChange={e => setName(e.target.value)} /></label>
    <label className="ys-field">描述（可选）<input value={description} onChange={e => setDescription(e.target.value)} /></label>
    <div className="ys-actions">
      <button type="submit" className="ys-primary" disabled={!name.trim()}>保存组信息</button>
      <button type="button" className="ys-secondary" onClick={() => setEditing(null)}>取消</button>
    </div>
  </form>;
  return <fieldset id="groups" className="ys-stack" disabled={busy}>
    <div className="ys-heading">
      <div className="ys-row"><h2>权限组</h2><button className="ys-primary" onClick={() => edit()}><Plus size={17} />新建权限组</button></div>
      <p>组名与描述需手动保存。成员和书库权限勾选后立即保存，管理员无需加组。撤销组授权不影响公开、个人或其他组授权。</p>
    </div>
    {busy && !groups.length && <p role="status">正在读取权限组…</p>}
    {error && <div className="ys-actions"><p role="alert">{error}</p><button className="ys-secondary" onClick={() => setRetry(n => n + 1)}>刷新列表</button></div>}
    {editing === '' && <section className="ys-card">{form}</section>}
    {!busy && !error && !groups.length && <p className="text-muted">暂无权限组。</p>}
    {groups.map(group => <section key={group.id} className="ys-card">
      <div className="ys-row">
        <button className="flex min-h-11 items-center gap-2 text-left font-semibold" aria-expanded={expanded === group.id}
          onClick={() => setExpanded(expanded === group.id ? null : group.id)}>
          {expanded === group.id ? <ChevronDown size={18} /> : <ChevronRight size={18} />}
          {group.name} · {group.memberCount || 0} 人
        </button>
        <div className="ys-actions">
          <button className="ys-secondary" onClick={() => edit(group)}>编辑</button>
          <button className="ys-secondary" onClick={() => save(group)}>删除</button>
        </div>
      </div>
      {editing === group.id ? form : group.description && <p>{group.description}</p>}
      {expanded === group.id && <GroupAccess group={group} groups={groups} onBusy={setBusy}
        updateCount={count => setGroups(prev => prev.map(g => g.id === group.id ? { ...g, memberCount: count } : g))} />}
    </section>)}
    <div className="ys-actions"><Link href="/settings?tab=users&highlight=users">管理个人授权</Link></div>
  </fieldset>;
}

function GroupAccess({ group, groups, onBusy, updateCount }: {
  group: UserGroup; groups: UserGroup[]; onBusy: (value: boolean) => void; updateCount: (count: number) => void;
}) {
  const [members, setMembers] = useState<Member[]>([]);
  const [libraries, setLibraries] = useState<LibraryRow[]>([]);
  const [tab, setTab] = useState<'members' | 'libraries'>('members');
  const [loading, setLoading] = useState(true);
  const [retry, setRetry] = useState(0);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [inspected, setInspected] = useState('');
  const [summary, setSummary] = useState<string[]>([]);
  const readers = members.filter(member => member.role !== 'admin');
  const affected = readers.filter(member => member.isMember);
  useEffect(() => {
    let current = true;
    setLoading(true); setError(''); setSummary([]); setInspected('');
    Promise.all([fetchGroupMembers(group.id), fetchGroupLibraryAccess(group.id)]).then(([people, access]) => {
      if (!current) return;
      if (!Array.isArray(people.users) || !Array.isArray(access.libraries)) throw new Error('数据不完整');
      setMembers(people.users); setLibraries(access.libraries);
    }).catch(err => { if (current) setError(`读取组授权失败：${reason(err)}`); })
      .finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }, [group.id, retry]);

  async function commit(label: string, write: () => Promise<void>) {
    setError(''); setNotice('正在保存…'); onBusy(true); setSummary([]); setInspected('');
    try {
      await write();
      notifyLibraryAccessChanged();
      setNotice(`${label}已保存`);
    } catch (err) { setNotice(''); setError(`${label}保存失败：${reason(err)}。请重新读取后核对。`); }
    finally { onBusy(false); }
  }
  function toggleMember(userId: string) {
    const next = members.map(member => member.id === userId ? { ...member, isMember: !member.isMember } : member);
    const ids = next.filter(m => m.isMember).map(m => m.id);
    void commit('成员变更', async () => {
      await setGroupMembers(group.id, ids);
      setMembers(next); updateCount(ids.length);
    });
  }
  function toggleLibrary(id: string, field: keyof Rights) {
    const next = libraries.map(lib => lib.id === id ? togglePermission(lib, field) : lib);
    const access = next.filter(lib => lib.canView || lib.canDownload || lib.canManage)
      .map(({ id: libraryId, canView, canDownload, canManage }) => ({ libraryId, canView, canDownload, canManage }));
    void commit('书库授权', async () => {
      await setGroupLibraryAccess(group.id, access);
      setLibraries(next);
    });
  }
  async function inspect(id: string) {
    setInspected(id); setSummary([]); setNotice('');
    if (!id) return;
    onBusy(true);
    try {
      const data = await loadReaderAccess(id, groups);
      const inherited = data.groups.filter(g => g.member);
      setSummary(data.libraries.map(lib => `${lib.name} · ${accessSummary(lib, lib, inherited)}`));
    } catch (err) { setError(`读取有效权限失败：${reason(err)}`); }
    finally { onBusy(false); }
  }
  if (loading) return <p role="status">正在读取成员与书库…</p>;
  if (error) return <div className="ys-actions"><p role="alert">{error}</p><button className="ys-secondary" onClick={() => setRetry(n => n + 1)}>重新读取</button></div>;
  return <>
    <div className="ys-actions">
      <button className="ys-choice" aria-pressed={tab === 'members'} onClick={() => setTab('members')}>成员管理</button>
      <button className="ys-choice" aria-pressed={tab === 'libraries'} onClick={() => setTab('libraries')}>书库权限</button>
      <p role="status">{notice || '勾选后立即保存'}</p>
    </div>
    {tab === 'members' ? <div className="grid sm:grid-cols-2">
      {!readers.length && <p>暂无普通用户</p>}
      {readers.map(user => <label className="flex min-h-11 items-center gap-2" key={user.id}>
        <input className="accent-[var(--ym-action)]" type="checkbox" checked={user.isMember} onChange={() => toggleMember(user.id)} />
        {user.nickname || user.username} <span className="text-sm text-muted">@{user.username}</span>
      </label>)}
    </div> : <>
      <p>调整本组授权会影响 {affected.length} 名读者{affected.length ? `：${affected.map(m => m.nickname || m.username).join('、')}` : '。'}</p>
      {!libraries.length && <p>暂无书库</p>}
      {libraries.map(lib => <div className="ys-row" key={lib.id}>
        <strong>{lib.name}{lib.enabled === false ? '（已禁用）' : lib.defaultAccess === 'public' ? '（公开可查看）' : ''}</strong>
        <div className="ys-actions">{permissions.map(([field, label]) => <label key={field} className="flex min-h-11 items-center gap-2">
          <input type="checkbox" className="accent-[var(--ym-action)]" aria-label={`${lib.name} ${label}`} checked={lib[field]} onChange={() => toggleLibrary(lib.id, field)} />{label}
        </label>)}</div>
      </div>)}
    </>}
    {!!readers.length && <label className="ys-row"><strong>查看读者有效权限与来源</strong><select value={inspected} onChange={e => inspect(e.target.value)}>
      <option value="">选择读者</option>{readers.map(user => <option key={user.id} value={user.id}>{user.username}{user.isMember ? '（本组）' : ''}</option>)}
    </select></label>}
    {summary.map((text, i) => <p key={i}>{text}</p>)}
  </>;
}
