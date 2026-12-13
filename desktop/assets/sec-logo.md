# sec Logo（方案 A · 棱镜双梁 S）

`sec` 的品牌图标统一由纯矢量源稿 `desktop/assets/sec-logo.svg`（`viewBox="0 0 128 128"`）维护并衍生全平台产物，配套视觉规范见 [`docs/design-system.md`](../../docs/design-system.md)。

## 设计说明

- **几何构成**：深海夜空圆角方砖（`#17233D → #0F172A → #090E1A`，`rx="28"`，内描边 `#FFFFFF` / `stroke-opacity="0.12"`）内嵌两条对称咬合的几何梁构成字母 `S`：上梁为象牙白渐变（`#FFFFFF → #DCE4F2`），下梁为研蓝 Cobalt 渐变（`#78A8FF → #2B62E8`），交界处以 `2.5px` 低透明度深色切线区隔层次。
- **语义隔离**：严格不引入红涨绿跌色彩，与 Quiet Terminal 设计系统保持一致；双色极简几何在 `16px` 浏览器 Favicon、`28–36px` 侧栏与 `1024px` 桌面 Dock 中均无细节粘连或锯齿。

## 资产清单

| 文件 | 规格 | 用途 |
| --- | --- | --- |
| `desktop/assets/sec-logo.svg` | 纯矢量 SVG（`128×128` 网格） | 唯一源稿，同时由 `desktop/ui/src/App.tsx` 直接引入作为侧栏品牌标 |
| `desktop/assets/sec-logo.png` | `1024×1024` RGBA PNG（带透明外边距） | 供 Windows `desktop/winres/winres.json`（`go-winres`）打包多尺寸 `.ico` |
| `desktop/assets/sec.icns` | macOS 多分辨率 ICNS（`16/32/64/128/256/512/1024px`，含 Retina `@2x`） | 供 `desktop/package-macos.sh` 写入 `.app/Contents/Resources/sec.icns` |
| `desktop/ui/public/favicon.svg` | 与 `sec-logo.svg` 字节一致的 SVG | 供 `desktop/ui/index.html` 通过 `/favicon.svg` 加载，随 `go:embed` 内嵌 |

## 再生方式

修改 `desktop/assets/sec-logo.svg` 后，同步更新全部衍生资产：

1. **同步 Web Favicon**：
   ```bash
   cp desktop/assets/sec-logo.svg desktop/ui/public/favicon.svg
   ```
2. **生成 `sec-logo.png`（1024×1024 RGBA）**：
   使用 `librsvg` + `cairo`（或 `rsvg-convert -w 1024 -h 1024 desktop/assets/sec-logo.svg -o desktop/assets/sec-logo.png`）以透明底无损光栅化。
3. **生成 `sec.icns`（macOS 多尺寸图标）**：
   - **macOS**：将 `sec-logo.svg` 按 macOS 应用图标规范渲染为 `icon_16x16.png`、`icon_16x16@2x.png`、`icon_32x32.png`、`icon_32x32@2x.png`、`icon_128x128.png`、`icon_128x128@2x.png`、`icon_256x256.png`、`icon_256x256@2x.png`、`icon_512x512.png`、`icon_512x512@2x.png` 后执行 `iconutil -c icns sec.iconset -o desktop/assets/sec.icns`。
   - **Linux / 跨平台**：使用 `librsvg` + `cairo` 按 `0.86` 画布缩放比（圆角方砖实际占画布约 `80.6%`，对齐 macOS HIG Dock 安全边距）分别渲染标准尺寸 PNG 帧（`icp4` 16、`icp5` 32、`ic11` 32、`ic12` 64、`ic07` 128、`ic13` 256、`ic08` 256、`ic14` 512、`ic09` 512、`ic10` 1024）并按 Apple ICNS 二进制容器格式封装。
