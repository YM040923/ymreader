# Third-party notices

## Snapshot-test font

`test/assets/NotoSansSC-VF.ttf` is used only by widget screenshot tests for deterministic Chinese text rendering. It is the unmodified variable font `NotoSansSC[wght].ttf` from [Google Fonts commit `a85815a42757630ce188fdad368c2dfc444d4773`](https://github.com/google/fonts/tree/a85815a42757630ce188fdad368c2dfc444d4773/ofl/notosanssc), verified against upstream blob `fb0637bafbcd804fe32152370a1225990745b4bc`. Copyright 2014–2021 Adobe; the reserved font name is Source. See the included [OFL 1.1](./test/assets/OFL.txt). The test font is not bundled into the running client.

## Fushi

`zhejiao_app/lib/design/` 的设计 token（间距、圆角、字阶、surface ladder、动效时长与曲线）
和部分组件做法移植自 [Fushi](https://github.com/hajisensai/Fushi)，原项目以 GPL-3.0 发布。
本项目同样以 GPL-3.0 发布，完整许可证见仓库根 `LICENSE`。

未使用 Fushi 的品牌名、logo、截图、模型文件，以及任何非 GPL 授权的素材。
