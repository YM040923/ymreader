import type { ReactNode } from "react";

// 纸面只跟随主题，不再把封面复制到全屏背景或绕过隐私遮罩。
export default function DashboardAmbientBackdrop({ children }: { children: ReactNode }) {
  return <div className="dashboard-paper">{children}</div>;
}
