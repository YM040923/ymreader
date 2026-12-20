"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { useLocale } from "@/lib/i18n";
import Navbar from "@/components/Navbar";

interface DashboardTopBarProps {
  onUpload?: () => void;
  uploading?: boolean;
  onScanLibrary?: () => void;
  scanning?: boolean;
}

/** 首页提交后进入书库；书库自身的输入则直接更新当前筛选。 */
export default function DashboardTopBar(props: DashboardTopBarProps) {
  const [query, setQuery] = useState("");
  const { locale } = useLocale();
  const router = useRouter();

  return (
    <>
      <Navbar
        {...props}
        dashboardTitle={locale === "en" ? "Reading overview" : "阅读概览"}
        searchQuery={query}
        onSearchChange={setQuery}
        onSearchSubmit={() => {
          sessionStorage.setItem("homeFilter:search", query.trim());
          router.push("/books");
        }}
      />
      <div aria-hidden="true" className="h-[var(--shell-topbar-height)]" />
    </>
  );
}
