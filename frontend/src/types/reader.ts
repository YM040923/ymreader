// Comic reading modes (no "text" — novels use a dedicated reader)
export type ComicReadingMode = "single" | "double" | "webtoon" | "strip";

// Legacy alias — kept for backward compatibility
export type ReadingMode = ComicReadingMode | "text";

export type ReadingDirection = "ltr" | "rtl" | "ttb"; // left-to-right, right-to-left (manga), top-to-bottom (webtoon scroll)

// 适应显示模式
export type FitMode = "container" | "width" | "height";

// 阅读器完整选项（持久化到 localStorage）
export interface ReaderOptions {
  // 适应显示
  fitMode: FitMode;
  // 容器宽度（像素或百分比，如 "1200px" 或 "90%"）
  containerWidth: string;
  // 页面渲染模式
  mode: ComicReadingMode;
  // 双页模式：封面单独显示（错页 1 页），日漫见开页对齐用
  doubleCoverAlone: boolean;
  // 双页模式：贴合（去除中间缝），两页在屏幕中央拼接
  doublePageNoGap: boolean;  // 阅读方向
  direction: ReadingDirection;
  // 预加载图片数量
  preloadCount: number;
  // 头部可见性
  headerVisible: boolean;
  // 默认显示档案覆盖层
  defaultOverlay: boolean;
  // 进度跟踪
  progressTracking: boolean;
  // 无限滚动（webtoon 模式）
  infiniteScroll: boolean;
  // 长条模式下把后续话直接拼接在当前话后面
  continuousReading: boolean;
  // 自动翻页间隔（秒），0 表示禁用
  autoPageInterval: number;
  // 显示页面翻译按钮
  showTranslate: boolean;
  // 显示 AI 助手按钮
  showAIChat: boolean;
  // 图片滤镜
  imageBrightness: number;
  imageContrast: number;
  imageGrayscale: number;
  // 滤镜预设名称（null 表示自定义/手动调整）
  imageFilterPreset: string | null;
  // 真实翻页效果
  pageFlipEffect: "none" | "realistic";
  // 阅读器背景：跟随全站主题，或固定日间/夜间
  readerBackground: "system" | "day" | "night";
  detailCoverMode: "floating" | "flat";
  detailRecall: boolean;
}

export const defaultReaderOptions: ReaderOptions = {
  fitMode: "container",
  containerWidth: "",
  mode: "strip",
  doubleCoverAlone: false,
  doublePageNoGap: true,
  direction: "rtl",
  preloadCount: 6,
  headerVisible: true,
  defaultOverlay: false,
  progressTracking: true,
  infiniteScroll: false,
  continuousReading: true,
  autoPageInterval: 10,
  showTranslate: true,
  showAIChat: true,
  imageBrightness: 100,
  imageContrast: 100,
  imageGrayscale: 0,
  imageFilterPreset: null,
  pageFlipEffect: "none",
  readerBackground: "system",
  detailCoverMode: "floating",
  detailRecall: true,
};

export interface ReaderSettings {
  mode: ComicReadingMode;
  direction: ReadingDirection;
  fitMode: "width" | "height" | "contain";
  showPageNumber: boolean;
}

export const defaultReaderSettings: ReaderSettings = {
  mode: "strip",
  direction: "rtl",
  fitMode: "contain",
  showPageNumber: true,
};
