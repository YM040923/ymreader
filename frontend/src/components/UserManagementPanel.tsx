"use client";

import { apiPath } from "@/lib/base-path";
import { apiClient } from "@/lib/apiClient";
import { useDialogA11y } from "@/lib/dialog-a11y";
import { useState, useEffect, useCallback, useRef } from "react";
import Link from 'next/link';
import { loadReaderAccess } from './UserGroupManagementPanel';
import { accessSummary, saveGrants, togglePermission, type GrantStep, type GroupRights } from '@/app/settings/permissions';
import {
  Users,
  Crown,
  UserPlus,
  Trash2,
  Shield,
  ShieldOff,
  RefreshCw,
  AlertTriangle,
  Check,
  X,
  Eye,
  EyeOff,
  Globe,
  Lock,
  UserX,
  Brain,
  BookOpen,
  ChevronDown,
  ChevronRight,
  Settings2,
  Pencil,
} from "lucide-react";
import { useAuth } from "@/lib/auth-context";
import {
  fetchLibraries,
  setUserLibraryAccess,
  type Library,
  type LibraryAccess,
} from "@/api/libraries";
import {
  fetchUserGroups,
  fetchGroupMembers,
  setGroupMembers,
  type UserGroup,
} from "@/api/userGroups";
import { notifyLibraryAccessChanged } from "@/hooks/useComics";

interface UserItem {
  id: string;
  username: string;
  nickname: string;
  role: string;
  aiEnabled: boolean;
}

type RegistrationMode = "open" | "invite" | "closed";
type LibraryPermissionField = 'canView' | 'canDownload' | 'canManage';

const applyLibraryPermissionToggle = togglePermission;

async function updateAiEnabled(userId: string, aiEnabled: boolean) {
  const res = await fetch(apiPath('/api/auth/users'), {
    method: 'PUT', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action: "updateAiEnabled", userId, aiEnabled }),
  });
  const data = await res.json();
  if (!res.ok || !data.success) throw new Error(data.error || '更新 AI 权限失败');
}

// This API replaces the entire membership. Read the latest list just before
// writing so another user's changes made while the form was open are retained.
async function changeMembership(groupId: string, userId: string, join: boolean) {
  const { users } = await fetchGroupMembers(groupId);
  if (!Array.isArray(users)) throw new Error('未取得成员列表');
  const ids = new Set(users.filter(member => member.isMember).map(member => member.id));
  if (ids.has(userId) === join) return;
  if (join) ids.add(userId);
  else ids.delete(userId);
  await setGroupMembers(groupId, [...ids]);
}

function effectiveLibraryAccess(accessList: LibraryAccess[]): LibraryAccess[] {
  return accessList.filter((access) => access.canView || access.canDownload || access.canManage);
}

const REG_MODE_OPTIONS: { value: RegistrationMode; label: string; desc: string; icon: React.ReactNode }[] = [
  { value: "open", label: "开放注册", desc: "任何人都可以自行注册", icon: <Globe className="h-4 w-4" /> },
  { value: "invite", label: "邀请制", desc: "仅管理员可以创建新用户", icon: <UserPlus className="h-4 w-4" /> },
  { value: "closed", label: "关闭注册", desc: "不再允许新用户加入", icon: <Lock className="h-4 w-4" /> },
];

function ReaderPasswordReset({ reader }: { reader: UserItem }) {
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  return <details className="text-sm">
    <summary className="cursor-pointer text-accent">重置读者密码</summary>
    <form className="mt-2 space-y-2" onSubmit={async (event) => {
      event.preventDefault();
      if (busy) return;
      const form = event.currentTarget;
      const data = new FormData(form);
      if (data.get("newPassword") !== data.get("confirmPassword")) {
        setMessage("两次输入的新密码不一致");
        return;
      }
      if (!window.confirm(`确认重置 @${reader.username} 的密码？该读者需要在所有设备重新登录。`)) return;
      setBusy(true);
      setMessage("");
      try {
        await apiClient.put("/api/auth/users", { action: "resetReaderPassword", userId: reader.id,
          oldPassword: data.get("oldPassword"), newPassword: data.get("newPassword") });
        setMessage("密码已重置，读者需重新登录。");
      } catch (reason) {
        setMessage(reason && typeof reason === "object" && "message" in reason ? String(reason.message) : "未能重置，请重试");
      } finally {
        form.reset();
        setBusy(false);
      }
    }}>
      {[["oldPassword", "管理员本人密码"], ["newPassword", "读者新密码（8 至 72 字节）"], ["confirmPassword", "确认读者新密码"]].map(([name, label]) => (
        <label key={name} className="block text-xs text-muted">{label}
          <input className="mt-1 block w-full rounded-lg border border-border bg-background px-3 py-2 text-foreground" type="password" name={name} disabled={busy} required
            autoComplete={name === "oldPassword" ? "current-password" : "new-password"}
            onKeyDown={e => { if (e.key === "Enter" && (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229)) e.preventDefault(); }} />
        </label>
      ))}
      <button type="submit" disabled={busy} className="rounded-lg bg-accent px-3 py-2 text-xs text-white disabled:opacity-50">{busy ? "正在重置…" : "重置密码并退出旧登录"}</button>
      {message && <p role="status" className="text-xs text-foreground">{message}</p>}
    </form>
  </details>;
}

export function UserManagementPanel() {
  const { user: currentUser } = useAuth();
  const [users, setUsers] = useState<UserItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState("");

  const toggleLibAccess = (libId: string, field: LibraryPermissionField, isEdit: boolean) => {
    const setAccess = isEdit ? setEditLibAccess : setSelectedLibAccess;

    setAccess(prev => {
      const existingIdx = prev.findIndex(a => a.libraryId === libId);
      if (existingIdx >= 0) {
        const next = [...prev];
        next[existingIdx] = applyLibraryPermissionToggle(next[existingIdx], field);
        return next;
      } else {
        return [...prev, applyLibraryPermissionToggle({ libraryId: libId, canView: false, canDownload: false, canManage: false }, field)];
      }
    });
  };

  const getLibAccess = (libId: string, isEdit: boolean) => {
    const list = isEdit ? editLibAccess : selectedLibAccess;
    return list.find(a => a.libraryId === libId) || { canView: false, canDownload: false, canManage: false };
  };

  // 注册策略
  const [registrationMode, setRegistrationMode] = useState<RegistrationMode>();
  const [registrationError, setRegistrationError] = useState(false);
  const [savingMode, setSavingMode] = useState(false);

  // 创建用户表单
  const [showCreateForm, setShowCreateForm] = useState(false);
  const [newUsername, setNewUsername] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [newNickname, setNewNickname] = useState("");
  const [newRole, setNewRole] = useState<"user" | "admin">("user");
  const [newAiEnabled, setNewAiEnabled] = useState(false);
  const [showPassword, setShowPassword] = useState(false);
  const [creating, setCreating] = useState(false);

  // 书库和权限组
  const [libraries, setLibraries] = useState<Library[]>([]);
  const [userGroups, setUserGroups] = useState<UserGroup[]>([]);
  const [selectedLibAccess, setSelectedLibAccess] = useState<LibraryAccess[]>([]);
  const [selectedGroupIds, setSelectedGroupIds] = useState<string[]>([]);
  const [showAdvanced, setShowAdvanced] = useState(false);

  // 编辑用户
  const [editingUser, setEditingUser] = useState<UserItem | null>(null);
  const [editLibAccess, setEditLibAccess] = useState<LibraryAccess[]>([]);
  const [editGroupIds, setEditGroupIds] = useState<string[]>([]);
  const [editGroups, setEditGroups] = useState<(GroupRights & { member: boolean })[]>([]);
  const [editLibraries, setEditLibraries] = useState<(Library & LibraryAccess)[]>([]);
  const [editAi, setEditAi] = useState(false);
  const [editError, setEditError] = useState('');
  const [editLoading, setEditLoading] = useState(false);
  const [editSaving, setEditSaving] = useState(false);
  const [accessError, setAccessError] = useState('');
  const editRequest = useRef(0);
  const [aiSaving, setAiSaving] = useState(false);
  const closeEdit = () => {
    if (editSaving) return;
    editRequest.current++;
    setEditingUser(null);
  };
  useDialogA11y(!!editingUser, "edit-reader", closeEdit);

  // 确认删除
  const [deletingId, setDeletingId] = useState<string | null>(null);

  const showMessage = useCallback((msg: string, isError = false) => {
    if (isError) {
      setError(msg);
      setSuccess("");
    } else {
      setSuccess(msg);
      setError("");
    }
    // Keep failures visible until the next action, including after a partial save.
  }, []);

  const fetchUsers = useCallback(async () => {
    try {
      const res = await fetch(apiPath("/api/auth/users"));
      if (!res.ok) throw new Error("Failed to fetch users");
      const data = await res.json();
      setUsers(data.users || []);
    } catch {
      showMessage("获取用户列表失败", true);
    } finally {
      setLoading(false);
    }
  }, [showMessage]);

  const fetchSettings = useCallback(async () => {
    setRegistrationError(false);
    try {
      const res = await fetch(apiPath('/api/site-settings'));
      const data = await res.json();
      if (!res.ok || !REG_MODE_OPTIONS.some(option => option.value === data.registrationMode)) throw new Error();
      setRegistrationMode(data.registrationMode);
    } catch { setRegistrationError(true); }
  }, []);

  const fetchLibsAndGroups = useCallback(async () => {
    try {
      const [libs, groups] = await Promise.all([fetchLibraries(), fetchUserGroups()]);
      setLibraries(libs);
      setUserGroups(groups);
      setAccessError('');
    } catch { setAccessError('无法读取书库或权限组，请刷新后重试。'); }
  }, []);

  useEffect(() => {
    fetchUsers();
    fetchSettings();
    fetchLibsAndGroups();
  }, [fetchUsers, fetchSettings, fetchLibsAndGroups]);

  // 更新注册策略
  const updateRegistrationMode = async (mode: RegistrationMode) => {
    setSavingMode(true);
    try {
      const res = await fetch(apiPath("/api/site-settings"), {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ registrationMode: mode }),
      });
      if (!res.ok) throw new Error();
      setRegistrationMode(mode);
      showMessage("注册策略已更新");
    } catch {
      showMessage("更新注册策略失败", true);
    } finally {
      setSavingMode(false);
    }
  };

  // 创建用户
  const handleCreateUser = async (e: React.FormEvent) => {
    e.preventDefault();
    setCreating(true);
    try {
      // 1. 创建用户
      const res = await fetch(apiPath("/api/auth/users"), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          username: newUsername,
          password: newPassword,
          nickname: newNickname || undefined,
          role: newRole,
        }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || "创建失败");

      const userId = data.user.id;

      const steps: GrantStep[] = [];
      if (newRole === 'user') {
        if (newAiEnabled !== !!data.user.aiEnabled) {
          steps.push({ label: 'AI 权限', save: () => updateAiEnabled(userId, newAiEnabled) });
        }
        const selectedAccess = effectiveLibraryAccess(selectedLibAccess);
        if (selectedAccess.length) steps.push({ label: '直接书库授权', save: () => setUserLibraryAccess(userId, selectedAccess) });
        for (const groupId of selectedGroupIds) {
          const group = userGroups.find(g => g.id === groupId);
          steps.push({ label: `加入组「${group?.name || groupId}」`, save: () => changeMembership(groupId, userId, true) });
        }
      }
      const failures = await saveGrants(steps);
      if (steps.length) notifyLibraryAccessChanged();

      // 重置表单
      setShowCreateForm(false);
      setNewUsername("");
      setNewPassword("");
      setNewNickname("");
      setNewRole("user");
      setNewAiEnabled(false);
      setSelectedLibAccess([]);
      setSelectedGroupIds([]);
      setShowAdvanced(false);
      if (failures.length) showMessage(`用户「${data.user.username}」已创建，以下授权未确认：${failures.join('；')}。请编辑该用户核对，不要重复创建。`, true);
      else showMessage(`用户「${data.user.username}」创建成功`);
      fetchUsers();
    } catch (err) {
      showMessage(err instanceof Error ? err.message : "创建用户失败", true);
    } finally {
      setCreating(false);
    }
  };

  // 打开编辑用户弹窗
  const handleOpenEdit = async (user: UserItem) => {
    const request = ++editRequest.current;
    setEditingUser(user);
    setEditAi(user.aiEnabled);
    setEditError('');
    setEditLoading(true);
    try {
      if (user.role === 'admin') return;
      const data = await loadReaderAccess(user.id, await fetchUserGroups());
      if (request !== editRequest.current) return;
      setEditLibraries(data.libraries);
      setEditLibAccess(data.libraries.map(l => ({
        libraryId: l.id, canView: !!l.canView, canDownload: !!l.canDownload, canManage: !!l.canManage,
      })));
      setEditGroups(data.groups);
      setEditGroupIds(data.groups.filter(g => g.member).map(g => g.id));
    } catch (err) {
      if (request === editRequest.current) setEditError(`授权读取不完整，已禁止保存。${err instanceof Error ? err.message : ''}`);
    } finally {
      if (request === editRequest.current) setEditLoading(false);
    }
  };

  const handleSaveEdit = async () => {
    if (!editingUser || editingUser.role === 'admin' || editLoading || editSaving || editError) return;
    const userId = editingUser.id;
    const steps: GrantStep[] = [];
    if (editAi !== editingUser.aiEnabled) steps.push({ label: 'AI 权限', save: () => updateAiEnabled(userId, editAi) });
    if (editLibAccess.some((access, index) => {
      const original = editLibraries[index];
      return access.canView !== original.canView || access.canDownload !== original.canDownload || access.canManage !== original.canManage;
    })) steps.push({ label: '直接书库授权', save: () => setUserLibraryAccess(userId, effectiveLibraryAccess(editLibAccess)) });
    for (const group of editGroups) {
      const join = editGroupIds.includes(group.id);
      if (join !== group.member) steps.push({ label: `${join ? '加入' : '退出'}组「${group.name}」`, save: () => changeMembership(group.id, userId, join) });
    }
    setEditSaving(true);
    const failures = await saveGrants(steps);
    setEditSaving(false);
    if (steps.length) {
      notifyLibraryAccessChanged();
      void fetchUsers();
    }
    if (failures.length) {
      setEditError(`以下授权未确认：${failures.join('；')}。其他修改可能已生效，请关闭并重新打开核对。`);
      return;
    }
    showMessage(steps.length ? '用户权限已更新' : '权限未改变');
    setEditingUser(null);
  };

  // 更新角色
  const handleUpdateRole = async (userId: string, newRole: string) => {
    try {
      const res = await fetch(apiPath("/api/auth/users"), {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action: "updateRole", userId, role: newRole }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || "更新失败");
      showMessage("角色已更新");
      fetchUsers();
    } catch (err) {
      showMessage(err instanceof Error ? err.message : "更新角色失败", true);
    }
  };

  // 更新 AI 权限
  const handleUpdateAiEnabled = async (userId: string, aiEnabled: boolean) => {
    setAiSaving(true);
    try {
      await updateAiEnabled(userId, aiEnabled);
      showMessage(aiEnabled ? '已启用 AI 权限' : '已关闭 AI 权限');
      await fetchUsers();
    } catch (err) {
      showMessage(err instanceof Error ? err.message : '更新 AI 权限失败', true);
    } finally { setAiSaving(false); }
  };

  // 删除用户
  const handleDeleteUser = async (userId: string) => {
    try {
      const res = await fetch(apiPath("/api/auth/users"), {
        method: "DELETE",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ userId }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || "删除失败");
      setDeletingId(null);
      showMessage("用户已删除");
      fetchUsers();
    } catch (err) {
      showMessage(err instanceof Error ? err.message : "删除用户失败", true);
    }
  };

  // 切换权限组选择
  const toggleGroup = (groupId: string, isCreate: boolean) => {
    if (isCreate) {
      setSelectedGroupIds((prev) =>
        prev.includes(groupId) ? prev.filter((id) => id !== groupId) : [...prev, groupId]
      );
    } else {
      setEditGroupIds((prev) =>
        prev.includes(groupId) ? prev.filter((id) => id !== groupId) : [...prev, groupId]
      );
    }
  };

  const inherited = editGroups.filter(group => editGroupIds.includes(group.id));

  if (currentUser?.role !== "admin") {
    return (
      <div className="text-center py-12 text-muted">
        <Shield className="h-12 w-12 mx-auto mb-3 opacity-40" />
        <p>仅管理员可以访问用户管理</p>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      {/* 消息提示 */}
      <div className="ys-heading">
        <h2>用户管理</h2>
        <p>注册策略、列表中的角色和 AI 开关立即保存。创建用户或编辑权限时，表单内的授权在提交后生效。</p>
        <div className="ys-actions mt-3"><Link href="/settings?tab=user-groups">管理权限组</Link><Link href="/settings?tab=ai">配置 AI 服务</Link><Link href="/settings?tab=account&highlight=password">修改自己的密码</Link></div>
      </div>
      {accessError && <div className="ys-actions"><p role="alert">{accessError}</p><button className="ys-secondary" onClick={fetchLibsAndGroups}>重试</button></div>}
      {(error || success) && (
        <div role={error ? 'alert' : 'status'} className={`sticky top-1 z-10 flex items-center gap-2 rounded-xl bg-card shadow-sm px-4 py-3 text-sm ${
          error
            ? "text-red-400"
            : "text-green-400"
        }`}>
          {error ? <AlertTriangle className="h-4 w-4 shrink-0" /> : <Check className="h-4 w-4 shrink-0" />}
          {error || success}
        </div>
      )}

      <section id="registration" className="rounded-2xl bg-card shadow-sm overflow-hidden">
        <div className="px-5 py-4 border-b border-border/30">
          <h3 className="text-sm font-semibold text-foreground flex items-center gap-2">
            <Shield className="h-4 w-4 text-accent" />
            注册策略
          </h3>
          <p className="text-xs text-muted mt-1">控制新用户如何加入系统，选择后立即保存。</p>
          {registrationError && <div className="ys-actions"><p role="alert">无法读取注册策略。</p><button className="ys-secondary" onClick={fetchSettings}>重试</button></div>}
        </div>
        <div className="p-4 grid gap-2">
          {REG_MODE_OPTIONS.map((opt) => (
            <button
              key={opt.value}
              disabled={!registrationMode || savingMode}
              aria-pressed={registrationMode === opt.value}
              onClick={() => { if (registrationMode !== opt.value) void updateRegistrationMode(opt.value); }}
              className={`relative flex items-center gap-3.5 rounded-xl border px-4 py-3.5 text-left transition-all ${
                registrationMode === opt.value
                  ? "border-accent/50 bg-accent/5"
                  : "border-border/30 hover:border-border/60 hover:bg-card-hover/50"
              }`}
            >
              <span className={`flex h-9 w-9 items-center justify-center rounded-lg shrink-0 ${
                registrationMode === opt.value
                  ? "bg-accent/15 text-accent"
                  : "bg-card text-muted"
              }`}>
                {opt.icon}
              </span>
              <div className="min-w-0 flex-1">
                <div className={`text-sm font-medium ${
                  registrationMode === opt.value ? "text-accent" : "text-foreground"
                }`}>
                  {opt.label}
                </div>
                <div className="text-xs text-muted mt-0.5">{opt.desc}</div>
              </div>
              {registrationMode === opt.value && (
                <Check className="h-4 w-4 text-accent shrink-0" />
              )}
            </button>
          ))}
        </div>
      </section>

      <section id="users" className="rounded-2xl bg-card shadow-sm overflow-hidden">
        <div className="px-5 py-4 border-b border-border/30 flex items-center justify-between">
          <div>
            <h3 className="text-sm font-semibold text-foreground flex items-center gap-2">
              <Users className="h-4 w-4 text-accent" />
              用户列表
              <span className="ml-1 text-xs text-muted font-normal">({users.length})</span>
            </h3>
          </div>
          <div className="flex items-center gap-2">
            <button
              onClick={fetchUsers}
              className="flex h-8 w-8 items-center justify-center rounded-lg text-muted hover:text-foreground hover:bg-card-hover transition-colors"
              title="刷新"
            >
              <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
            </button>
            <button
              onClick={() => setShowCreateForm(!showCreateForm)}
              className="flex items-center gap-1.5 rounded-lg bg-accent px-3 py-1.5 text-xs font-medium text-white hover:bg-accent/90 transition-colors"
            >
              <UserPlus className="h-3.5 w-3.5" />
              添加用户
            </button>
          </div>
        </div>

        {/* 创建用户表单 */}
        {showCreateForm && (
          <div className="border-b border-border/30 bg-accent/5 p-4">
            <form onSubmit={handleCreateUser} className="space-y-4">
              {/* 基本信息 */}
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="text-xs text-muted mb-1 block">用户名 *</label>
                  <input
                    type="text"
                    value={newUsername}
                    onChange={(e) => setNewUsername(e.target.value)}
                    placeholder="3-32 个字符"
                    required
                    minLength={3}
                    maxLength={32}
                    className="w-full rounded-lg border border-border/50 bg-card px-3 py-2 text-sm text-foreground placeholder:text-muted/50 focus:outline-none focus:border-accent"
                  />
                </div>
                <div>
                  <label className="text-xs text-muted mb-1 block">密码 *</label>
                  <div className="relative">
                    <input
                      type={showPassword ? "text" : "password"}
                      value={newPassword}
                      onChange={(e) => setNewPassword(e.target.value)}
                      placeholder="至少 6 个字符"
                      required
                      minLength={6}
                      className="w-full rounded-lg border border-border/50 bg-card px-3 py-2 pr-9 text-sm text-foreground placeholder:text-muted/50 focus:outline-none focus:border-accent"
                    />
                    <button
                      type="button"
                      onClick={() => setShowPassword(!showPassword)}
                      className="absolute right-2 top-1/2 -translate-y-1/2 text-muted hover:text-foreground"
                    >
                      {showPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                    </button>
                  </div>
                </div>
                <div>
                  <label className="text-xs text-muted mb-1 block">昵称</label>
                  <input
                    type="text"
                    value={newNickname}
                    onChange={(e) => setNewNickname(e.target.value)}
                    placeholder="留空则使用用户名"
                    className="w-full rounded-lg border border-border/50 bg-card px-3 py-2 text-sm text-foreground placeholder:text-muted/50 focus:outline-none focus:border-accent"
                  />
                </div>
                <div>
                  <label className="text-xs text-muted mb-1 block">权限角色</label>
                  <select
                    value={newRole}
                    onChange={(e) => setNewRole(e.target.value as "user" | "admin")}
                    className="w-full rounded-lg border border-border/50 bg-card px-3 py-2 text-sm text-foreground focus:outline-none focus:border-accent"
                  >
                    <option value="user">普通用户</option>
                    <option value="admin">管理员</option>
                  </select>
                  {newRole === "admin" && (
                    <p className="text-xs text-amber-500 mt-1">
                      管理员默认拥有所有书库权限，无需单独分配
                    </p>
                  )}
                </div>
              </div>

              {/* AI 权限（仅普通用户） */}
              {newRole === "user" && (
                <div className="flex items-center gap-3">
                  <label className="flex items-center gap-2 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={newAiEnabled}
                      onChange={(e) => setNewAiEnabled(e.target.checked)}
                      className="rounded border-border text-accent focus:ring-accent"
                    />
                    <Brain className="h-4 w-4 text-purple-400" />
                    <span className="text-sm text-foreground">启用 AI 功能</span>
                  </label>
                </div>
              )}

              {/* 可访问的库（仅普通用户） */}
              {newRole === "user" && libraries.length > 0 && (
                <div>
                  <p className="text-sm text-muted mb-2">直接书库授权 · 公开书库无需勾选也可查看，下载或管理需单独授予。</p>
                  <div className="grid grid-cols-1 gap-2">
                    {libraries.filter((l) => l.enabled).map((lib) => {
                      const access = getLibAccess(lib.id, false);
                      const isPublic = lib.defaultAccess === "public";
                      return (
                      <div
                        key={lib.id}
                        className="flex flex-col gap-2 rounded-lg border px-3 py-2 border-border/30"
                      >
                        <div className="flex items-center gap-2.5">
                          <BookOpen className="h-3.5 w-3.5 shrink-0 text-muted" />
                          <div className="min-w-0 flex-1">
                            <div className="text-sm text-foreground truncate">{lib.name}</div>
                            {isPublic && (
                              <div className="text-[10px] text-green-500">公开书库默认可查看</div>
                            )}
                          </div>
                        </div>
                        <div className="flex flex-wrap gap-4 ml-6 text-sm">
                          <label className="flex items-center gap-1.5 cursor-pointer">
                            <input type="checkbox" checked={access.canView} onChange={() => toggleLibAccess(lib.id, 'canView', false)} className="rounded border-border text-accent focus:ring-accent" /> 查看
                          </label>
                          <label className="flex items-center gap-1.5 cursor-pointer">
                            <input type="checkbox" checked={access.canDownload} onChange={() => toggleLibAccess(lib.id, 'canDownload', false)} className="rounded border-border text-accent focus:ring-accent" /> 下载
                          </label>
                          <label className="flex items-center gap-1.5 cursor-pointer">
                            <input type="checkbox" checked={access.canManage} onChange={() => toggleLibAccess(lib.id, 'canManage', false)} className="rounded border-border text-accent focus:ring-accent" /> 管理
                          </label>
                        </div>
                      </div>
                    )})}
                  </div>
                </div>
              )}

              {/* 权限组（高级选项，仅普通用户） */}
              {newRole === "user" && userGroups.length > 0 && (
                <div>
                  <button
                    type="button"
                    onClick={() => setShowAdvanced(!showAdvanced)}
                    className="flex items-center gap-1.5 text-xs text-muted hover:text-foreground transition-colors"
                  >
                    {showAdvanced ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
                    <Settings2 className="h-3.5 w-3.5" />
                    高级：加入权限组
                  </button>
                  {showAdvanced && (
                    <div className="mt-2 grid grid-cols-1 sm:grid-cols-2 gap-2">
                      {userGroups.map((group) => (
                        <label
                          key={group.id}
                          className={`flex items-center gap-2.5 rounded-lg border px-3 py-2 cursor-pointer transition-all ${
                            selectedGroupIds.includes(group.id)
                              ? "border-accent/50 bg-accent/5"
                              : "border-border/30 hover:border-border/60"
                          }`}
                        >
                          <input
                            type="checkbox"
                            checked={selectedGroupIds.includes(group.id)}
                            onChange={() => toggleGroup(group.id, true)}
                            className="rounded border-border text-accent focus:ring-accent"
                          />
                          <Users className={`h-3.5 w-3.5 shrink-0 ${
                            selectedGroupIds.includes(group.id) ? "text-accent" : "text-muted"
                          }`} />
                          <div className="min-w-0 flex-1">
                            <div className="text-sm text-foreground truncate">{group.name}</div>
                            {group.description && (
                              <div className="text-[10px] text-muted truncate">{group.description}</div>
                            )}
                          </div>
                        </label>
                      ))}
                    </div>
                  )}
                </div>
              )}

              <div className="flex items-center gap-2 justify-end">
                <button
                  type="button"
                  onClick={() => {
                    setShowCreateForm(false);
                    setSelectedLibAccess([]);
                    setSelectedGroupIds([]);
                    setShowAdvanced(false);
                  }}
                  className="rounded-lg px-3 py-1.5 text-xs text-muted hover:text-foreground hover:bg-card-hover transition-colors"
                >
                  取消
                </button>
                <button
                  type="submit"
                  disabled={creating}
                  className="flex items-center gap-1.5 rounded-lg bg-accent px-4 py-1.5 text-xs font-medium text-white hover:bg-accent/90 disabled:opacity-50 transition-colors"
                >
                  {creating ? <RefreshCw className="h-3.5 w-3.5 animate-spin" /> : <Check className="h-3.5 w-3.5" />}
                  创建
                </button>
              </div>
            </form>
          </div>
        )}

        {/* 用户列表 */}
        {loading ? (
          <div className="p-8 text-center text-muted animate-pulse">加载中...</div>
        ) : users.length === 0 ? (
          <div className="p-8 text-center text-muted">暂无用户</div>
        ) : (
          <div className="divide-y divide-border/20">
            {users.map((u) => {
              const isCurrentUser = u.id === currentUser?.id;
              const isAdmin = u.role === "admin";
              return (
                <div
                  key={u.id}
                  className="flex items-center gap-3 px-5 py-3.5 hover:bg-card-hover/30 transition-colors"
                >
                  {/* 头像 */}
                  <div className={`flex h-9 w-9 items-center justify-center rounded-full shrink-0 text-sm font-bold ${
                    isAdmin
                      ? "bg-amber-500/15 text-amber-500"
                      : "bg-accent/10 text-accent"
                  }`}>
                    {u.nickname?.charAt(0)?.toUpperCase() || u.username.charAt(0).toUpperCase()}
                  </div>

                  {/* 用户信息 */}
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2">
                      <span className="text-sm font-medium text-foreground truncate">
                        {u.nickname || u.username}
                      </span>
                      {isAdmin && (
                        <span className="inline-flex items-center gap-1 rounded-full bg-amber-500/15 px-2 py-0.5 text-[10px] font-medium text-amber-500">
                          <Crown className="h-3 w-3" />
                          管理员
                        </span>
                      )}
                      {isCurrentUser && (
                        <span className="text-[10px] text-muted bg-card px-1.5 py-0.5 rounded-full">
                          当前
                        </span>
                      )}
                      {(isAdmin || u.aiEnabled) && (
                        <span className="inline-flex items-center gap-0.5 rounded-full bg-purple-500/10 px-1.5 py-0.5 text-[10px] font-medium text-purple-400" title="AI 已启用">
                          <Brain className="h-2.5 w-2.5" />
                          AI
                        </span>
                      )}
                    </div>
                    <div className="text-xs text-muted truncate">@{u.username}</div>
                  </div>

                  {/* 操作按钮 */}
                  {!isCurrentUser && (
                    <div className="flex items-center gap-1.5 shrink-0">
                      {/* 编辑权限 */}
                      <button
                        disabled={aiSaving}
                        onClick={() => handleOpenEdit(u)}
                        className="flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-xs text-muted hover:bg-accent/10 hover:text-accent transition-colors"
                        title="编辑权限"
                      >
                        <Pencil className="h-3.5 w-3.5" />
                        <span className="hidden sm:inline">权限</span>
                      </button>

                      {/* AI 权限开关 */}
                      {!isAdmin && (
                        <button
                          disabled={aiSaving}
                          aria-pressed={u.aiEnabled}
                          onClick={() => handleUpdateAiEnabled(u.id, !u.aiEnabled)}
                          className={`flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-xs transition-colors ${
                            u.aiEnabled
                              ? "text-purple-400 hover:bg-purple-500/10"
                              : "text-muted hover:bg-purple-500/10 hover:text-purple-400"
                          }`}
                          title={u.aiEnabled ? "关闭 AI 权限" : "开启 AI 权限"}
                        >
                          <Brain className="h-3.5 w-3.5" />
                          <span className="hidden sm:inline">{u.aiEnabled ? "AI" : "AI"}</span>
                        </button>
                      )}
                      {/* 切换角色 */}
                      <button
                        onClick={() => handleUpdateRole(u.id, isAdmin ? "user" : "admin")}
                        className={`flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-xs transition-colors ${
                          isAdmin
                            ? "text-amber-500 hover:bg-amber-500/10"
                            : "text-muted hover:bg-accent/10 hover:text-accent"
                        }`}
                        title={isAdmin ? "降为普通用户" : "升为管理员"}
                      >
                        {isAdmin ? <ShieldOff className="h-3.5 w-3.5" /> : <Shield className="h-3.5 w-3.5" />}
                        <span className="hidden sm:inline">{isAdmin ? "降权" : "升权"}</span>
                      </button>

                      {/* 删除 */}
                      {deletingId === u.id ? (
                        <div className="flex items-center gap-1">
                          <button
                            onClick={() => handleDeleteUser(u.id)}
                            className="flex h-7 w-7 items-center justify-center rounded-lg bg-red-500/15 text-red-500 hover:bg-red-500/25 transition-colors"
                            title="确认删除"
                          >
                            <Check className="h-3.5 w-3.5" />
                          </button>
                          <button
                            onClick={() => setDeletingId(null)}
                            className="flex h-7 w-7 items-center justify-center rounded-lg text-muted hover:bg-card-hover transition-colors"
                            title="取消"
                          >
                            <X className="h-3.5 w-3.5" />
                          </button>
                        </div>
                      ) : (
                        <button
                          onClick={() => setDeletingId(u.id)}
                          className="flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-xs text-muted hover:text-red-500 hover:bg-red-500/10 transition-colors"
                          title="删除用户"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                          <span className="hidden sm:inline">删除</span>
                        </button>
                      )}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* ══════ 编辑用户弹窗 ══════ */}
      {editingUser && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div id="edit-reader" role="dialog" aria-modal="true" aria-labelledby="edit-reader-title" className="w-full max-w-lg max-h-[80vh] overflow-y-auto rounded-2xl bg-card border border-border shadow-xl">
            <div className="sticky top-0 bg-card border-b border-border/30 px-5 py-4 flex items-center justify-between">
              <div>
                <h3 id="edit-reader-title" className="text-sm font-semibold text-foreground">编辑用户</h3>
                <p className="text-xs text-muted mt-0.5">
                  {editingUser.nickname || editingUser.username} (@{editingUser.username})
                </p>
              </div>
              <button
                disabled={editSaving} onClick={closeEdit}
                className="p-1.5 rounded-lg text-muted hover:text-foreground hover:bg-card-hover transition-colors"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            {editLoading ? (
              <div className="p-8 text-center text-muted animate-pulse">加载中...</div>
            ) : editError ? (
              <div className="p-5 space-y-4">
                <p role="alert" className="text-sm text-[color:var(--color-danger)]">{editError}</p>
                <button type="button" className="ys-secondary" onClick={closeEdit}>关闭并核对</button>
              </div>
            ) : (
              <fieldset className="min-w-0 p-5 space-y-4" disabled={editSaving}>
                {/* 角色信息 */}
                <div className="flex items-center gap-2">
                  {editingUser.role === "admin" ? (
                    <>
                      <Crown className="h-4 w-4 text-amber-500" />
                      <span className="text-sm font-medium text-amber-500">管理员</span>
                      <span className="text-xs text-muted">— 拥有全部书库权限，无需单独配置</span>
                    </>
                  ) : (
                    <>
                      <Users className="h-4 w-4 text-accent" />
                      <span className="text-sm font-medium text-foreground">普通用户</span>
                    </>
                  )}
                </div>

                {editingUser.role === "user" && editingUser.id !== currentUser.id && (
                  <ReaderPasswordReset key={editingUser.id} reader={editingUser} />
                )}

                {/* 管理员提示 */}
                {editingUser.role === "admin" && (
                  <div className="rounded-lg border border-amber-500/30 bg-amber-500/5 px-4 py-3 text-xs text-amber-600 dark:text-amber-400">
                    管理员默认拥有所有已启用书库的访问权限，不需要配置可访问书库或加入权限组。
                  </div>
                )}

                {editingUser.role !== 'admin' && <>
                  <label className="flex min-h-11 items-center gap-2"><input type="checkbox" className="accent-[var(--ym-action)]" checked={editAi} onChange={e => setEditAi(e.target.checked)} />允许使用 AI</label>
                  <p className="text-sm text-muted">勾选项只代表直接授权。下方预览合并公开权限和已选权限组，点击保存后生效。</p>
                </>}
                {editingUser.role !== "admin" && editLibraries.length > 0 && (
                  <div>
                    <h4 className="mb-2 text-sm font-semibold">直接授权与有效权限预览</h4>
                    <div className="grid grid-cols-1 gap-2">
                      {editLibraries.map((lib) => {
                        const access = getLibAccess(lib.id, true);
                        return (
                        <div
                          key={lib.id}
                          className="flex flex-col gap-2 rounded-lg border px-3 py-2 border-border/30"
                        >
                          <div className="flex items-center gap-2.5">
                            <BookOpen className="h-3.5 w-3.5 shrink-0 text-muted" />
                            <div className="min-w-0 flex-1">
                              <div className="text-sm text-foreground truncate">{lib.name}</div>
                              <p className="mt-1 text-sm leading-relaxed text-muted">{accessSummary(lib, access, inherited)}</p>
                            </div>
                          </div>
                          <div className="flex flex-wrap gap-4 ml-6 text-sm">
                            <label className="flex items-center gap-1.5 cursor-pointer">
                              <input type="checkbox" checked={access.canView} onChange={() => toggleLibAccess(lib.id, 'canView', true)} className="rounded border-border text-accent focus:ring-accent" /> 查看
                            </label>
                            <label className="flex items-center gap-1.5 cursor-pointer">
                              <input type="checkbox" checked={access.canDownload} onChange={() => toggleLibAccess(lib.id, 'canDownload', true)} className="rounded border-border text-accent focus:ring-accent" /> 下载
                            </label>
                            <label className="flex items-center gap-1.5 cursor-pointer">
                              <input type="checkbox" checked={access.canManage} onChange={() => toggleLibAccess(lib.id, 'canManage', true)} className="rounded border-border text-accent focus:ring-accent" /> 管理
                            </label>
                          </div>
                        </div>
                      )})}
                    </div>
                  </div>
                )}

                {/* 权限组（仅普通用户） */}
                {editingUser.role !== "admin" && editGroups.length > 0 && (
                  <div>
                    <h4 className="text-sm font-semibold mb-2">所属权限组</h4>
                    <p className="text-sm text-muted mb-2">允许同时加入多个组。取消一项不会撤销其他来源授予的权限。</p>
                    {inherited.length > 0 && <div className="ys-actions mb-3">
                      {inherited.map(group => <Link key={group.id} target="_blank" rel="noreferrer" href={`/settings?tab=user-groups&groupId=${encodeURIComponent(group.id)}`}>查看「{group.name}」授权</Link>)}
                    </div>}
                    <div className="grid grid-cols-1 gap-2">
                      {editGroups.map((group) => (
                        <label
                          key={group.id}
                          className={`flex items-center gap-2.5 rounded-lg border px-3 py-2 cursor-pointer transition-all ${
                            editGroupIds.includes(group.id)
                              ? "border-accent/50 bg-accent/5"
                              : "border-border/30 hover:border-border/60"
                          }`}
                        >
                          <input
                            type="checkbox"
                            checked={editGroupIds.includes(group.id)}
                            onChange={() => toggleGroup(group.id, false)}
                            className="rounded border-border text-accent focus:ring-accent"
                          />
                          <Users className={`h-3.5 w-3.5 shrink-0 ${
                            editGroupIds.includes(group.id) ? "text-accent" : "text-muted"
                          }`} />
                          <div className="min-w-0 flex-1">
                            <div className="text-sm text-foreground truncate">{group.name}</div>
                            {group.description && (
                              <div className="text-[10px] text-muted truncate">{group.description}</div>
                            )}
                          </div>
                        </label>
                      ))}
                    </div>
                  </div>
                )}

                {/* 操作按钮 */}
                <div className="flex items-center gap-2 justify-end pt-2 border-t border-border/30">
                  <button
                    disabled={editSaving} onClick={closeEdit}
                    className="rounded-lg px-3 py-1.5 text-xs text-muted hover:text-foreground hover:bg-card-hover transition-colors"
                  >
                    取消
                  </button>
                  {editingUser.role !== "admin" && (
                    <button
                      onClick={handleSaveEdit}
                      disabled={editSaving}
                      className="flex items-center gap-1.5 rounded-lg bg-accent px-4 py-1.5 text-xs font-medium text-white hover:bg-accent/90 disabled:opacity-50 transition-colors"
                    >
                      {editSaving ? <RefreshCw className="h-3.5 w-3.5 animate-spin" /> : <Check className="h-3.5 w-3.5" />}
                      保存
                    </button>
                  )}
                </div>
              </fieldset>
            )}
          </div>
        </div>
      )}

      {/* ══════ 说明 ══════ */}
      <div className="rounded-xl border border-border/30 bg-card/50 px-5 py-4 text-xs text-muted space-y-1.5">
        <p className="flex items-center gap-1.5">
          <Crown className="h-3.5 w-3.5 shrink-0" />
          管理员默认拥有所有书库权限，不需要单独配置
        </p>
        <p className="flex items-center gap-1.5">
          <BookOpen className="h-3.5 w-3.5 shrink-0" />
          公开书库对所有登录用户可见，私密书库需要单独授权
        </p>
        <p className="flex items-center gap-1.5">
          <Users className="h-3.5 w-3.5 shrink-0" />
          权限组用于批量管理普通用户的书库访问权限
        </p>
        <p className="flex items-center gap-1.5">
          <Brain className="h-3.5 w-3.5 shrink-0" />
          AI 图标亮起表示该用户可使用 AI 功能，管理员默认拥有 AI 权限
        </p>
        <p className="flex items-center gap-1.5">
          <Shield className="h-3.5 w-3.5 shrink-0" />
          系统至少需要保留一个管理员账号
        </p>
      </div>
    </div>
  );
}
