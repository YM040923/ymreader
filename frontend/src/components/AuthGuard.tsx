"use client";

import React, { useEffect, useState } from "react";
import { ArrowRight, Eye, EyeOff } from "lucide-react";
import LanguageSwitcher from "@/components/LanguageSwitcher";
import { displaySiteName, SiteMark, ThemeSwitcher } from "@/components/Navbar";
import { useAuth } from "@/lib/auth-context";
import { useLocale, useTranslation } from "@/lib/i18n";
import { useSiteSettings } from "@/hooks/useSiteSettings";

export function AuthGuard({ children }: { children: React.ReactNode }) {
  const { user, loading, needsSetup } = useAuth();
  const { siteName, siteIcon } = useSiteSettings();
  const t = useTranslation();
  const brand = displaySiteName(siteName);

  useEffect(() => {
    // 路由中的 SiteTitle 使用的是接口原值。仅在默认站名下补上产品显示名。
    if (!loading && !needsSetup && user && siteName !== brand) {
      document.title = `${brand} - Comic Reader`;
    }
    const appTitle = document.querySelector<HTMLMetaElement>('meta[name="apple-mobile-web-app-title"]');
    if (appTitle) appTitle.content = brand;
  }, [user, loading, needsSetup, siteName, brand]);

  if (loading) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-background">
        <div role="status" className="text-muted">{t.common.loading}</div>
      </div>
    );
  }
  if (needsSetup || !user) {
    return <AccessPage key={needsSetup ? "setup" : "login"} setup={needsSetup} brand={brand} siteIcon={siteIcon} />;
  }
  return <>{children}</>;
}

/* 扉页上的双色小版画，不在登录前请求书库封面。 */
function BookshopPrint() {
  return (
    <svg className="auth-print" aria-hidden="true" viewBox="0 0 340 246" fill="currentColor">
      <path d="M322 178H70C39 178 39 222 70 222H322V215H71C51 215 51 185 71 185H322Z" />
      <path d="M43 135H284C313 135 313 174 284 174H43V168H281C301 168 301 141 281 141H43Z" />
      <path fill="var(--color-accent)" d="M232 195H258V244L245 234 232 244Z" />
      <path d="M58 131C35 140 31 163 40 188 44 201 29 208 21 196 2 162 14 126 52 109 53 62 90 27 145 32 175 34 197 48 213 68L215 17 249 49Q260 47 272 51L301 27 294 81C309 107 293 131 269 131H176Q151 121 132 131Z" />
      <path fill="var(--theme-background)" d="M220 89Q231 97 243 89 233 105 220 89ZM263 89Q273 97 284 89 274 105 263 89ZM247 103H257L252 109ZM213 68C193 95 201 124 232 133H221C192 117 190 88 213 68ZM122 132Q163 92 196 132H186Q163 105 133 132Z" />
    </svg>
  );
}

function AccessPage({ setup, brand, siteIcon }: { setup: boolean; brand: string; siteIcon: string }) {
  const { login, register, registrationMode } = useAuth();
  const t = useTranslation();
  const { locale } = useLocale();
  const en = locale === "en";
  const canRegister = !setup && registrationMode === "open";
  const [registering, setRegistering] = useState(false);
  const isRegister = setup || (canRegister && registering);
  const title = setup ? t.auth.setupTitle : isRegister ? t.auth.registerTitle : t.auth.loginTitle;
  const submitLabel = setup ? t.auth.createAccount : isRegister ? t.auth.register : t.auth.login;
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [nickname, setNickname] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    document.title = `${title} · ${brand}`;
  }, [title, brand]);

  const handleSubmit = async (event: React.FormEvent) => {
    event.preventDefault();
    if (submitting) return;
    setError("");
    setSubmitting(true);
    try {
      if (isRegister) {
        await register(username, password, nickname || undefined);
      } else {
        await login(username, password);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : (en ? "Operation failed" : "操作失败"));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <main className="auth-page">
      <div className="auth-tools">
        <ThemeSwitcher />
        <LanguageSwitcher />
      </div>
      <div className="auth-layout">
        <div className="auth-imprint">
          <div className="auth-brand">
            <SiteMark icon={siteIcon} />
            <span className="site-wordmark">{brand}</span>
          </div>
          <BookshopPrint />
        </div>
        <section className="auth-access" aria-labelledby="auth-title">
          <h1 id="auth-title">{title}</h1>
          {setup && <p className="mt-2 text-sm text-muted">{t.auth.setupDesc}</p>}
          <form onSubmit={handleSubmit} aria-busy={submitting}>
            <div>
              <label htmlFor="auth-username">{t.auth.username}</label>
              <input
                id="auth-username"
                type="text"
                name="username"
                autoComplete="username"
                spellCheck={false}
                autoCapitalize="none"
                autoCorrect="off"
                enterKeyHint="next"
                value={username}
                onChange={(event) => setUsername(event.target.value)}
                required
                minLength={3}
                maxLength={setup ? 32 : undefined}
              />
            </div>
            {isRegister && (
              <div>
                <label htmlFor="auth-nickname">{t.auth.nickname}</label>
                <input
                  id="auth-nickname"
                  type="text"
                  name="nickname"
                  autoComplete="nickname"
                  enterKeyHint="next"
                  value={nickname}
                  onChange={(event) => setNickname(event.target.value)}
                />
              </div>
            )}
            <div>
              <label htmlFor="auth-password">{t.auth.password}</label>
              <div className="auth-password">
                <input
                  id="auth-password"
                  type={showPassword ? "text" : "password"}
                  name="password"
                  autoComplete={isRegister ? "new-password" : "current-password"}
                  enterKeyHint="done"
                  value={password}
                  onChange={(event) => setPassword(event.target.value)}
                  required
                  minLength={6}
                />
                <button
                  type="button"
                  className="shell-icon-button"
                  onClick={() => setShowPassword(!showPassword)}
                  aria-label={en ? "Show password" : "显示密码"}
                  aria-pressed={showPassword}
                  aria-controls="auth-password"
                >
                  {showPassword ? <EyeOff aria-hidden="true" /> : <Eye aria-hidden="true" />}
                </button>
              </div>
            </div>
            {error && <p role="alert" className="text-sm text-accent">{error}</p>}
            <button type="submit" disabled={submitting} className="auth-submit bg-accent text-white hover:bg-accent-hover">
              {submitting ? t.common.loading : submitLabel}
              {!submitting && <ArrowRight size={18} aria-hidden="true" />}
            </button>
          </form>
          {canRegister ? (
            <button
              type="button"
              disabled={submitting}
              onClick={() => { setRegistering(!registering); setError(""); }}
              className="mt-2 min-h-11 text-sm text-accent hover:underline"
            >
              {isRegister ? t.auth.hasAccount : t.auth.noAccount}
            </button>
          ) : !setup && (
            <p className="mt-5 text-sm text-muted">
              {registrationMode === "invite"
                ? (en ? "Contact an administrator for an account." : "请联系管理员获取账号")
                : (en ? "Registration is closed." : "注册已关闭")}
            </p>
          )}
        </section>
      </div>
    </main>
  );
}
