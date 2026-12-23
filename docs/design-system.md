# SEC 设计准则 v1.0（Quiet Terminal）

本文档定义 `sec` Web（`sec web`）与 Desktop（`desktop/ui`）界面的统一视觉与交互规范，风格定名为 **Quiet Terminal（静谧投研工作台）**——面向长期价值投资与跨市场研究，追求瑞士排版般的克制精密与零干扰阅读体验。

后续所有 Web / Desktop 新页面、新组件与既有页面迭代均以本文档为唯一事实来源（SSOT）。

---

## 一、五条核心原则（不可突破）

1. **静谧精密（Calm Precision）**：克制留白、低噪层级、杜绝花哨渐变、霓虹发光与看盘软件式视觉轰炸。优先使用表面明度阶梯与 `1px` 低对比分割线区分区块，避免多层卡片嵌套。
2. **数据为王（Data-First）**：所有价格、涨跌幅、金额、比率、证券代码与时间戳强制使用等宽数字（`font-variant-numeric: tabular-nums`）；文字左对齐、数值右对齐；缺失或不适用数据统一显示 `—`，**绝不填 `0`**。
3. **红涨绿跌严格语义隔离**：**`--up`（红）与 `--down`（绿）仅用于行情涨跌、K 线阴阳柱、成交量方向与涨跌幅**（及明确的正向核对通过提示）；主品牌色「研蓝 Cobalt」仅用于交互焦点、选中态与主操作；自选收藏用琥珀金 `--star`；延迟/过期警示用 `--warning`，互不混用。
4. **纯 CSS Token 驱动**：延续零重型 CSS 框架（不引入 Tailwind 等运行时/原子类框架）的轻量架构。所有组件与新页面只允许引用预设 CSS 变量，**禁止在组件样式或内联样式中硬编码色值**。
5. **双主题等权与无障碍**：深色「墨曜 Obsidian」（默认）与浅色「宣纸 Alabaster」严格一一映射，正文对比度满足 **WCAG AA ≥ 4.5:1**；全面遵循 `prefers-reduced-motion: reduce`，提供完整键盘焦点环与方向键导航支持。

---

## 二、固定色板与 CSS Token 表

深色主题通过 `:root`（默认）与 `:root[data-theme="dark"]` 提供，浅色主题通过 `:root[data-theme="light"]` 覆盖；系统跟随模式由前端根据 `prefers-color-scheme` 映射到 `dark` 或 `light`。

### 1. 深浅双主题语义 Token

| 语义层级 | CSS Token | 深色 · 墨曜 Obsidian（默认） | 浅色 · 宣纸 Alabaster | 固定用途 |
| --- | --- | --- | --- | --- |
| 应用画布 | `--bg-canvas` | `#0D1015` | `#F6F7F9` | 页面最底层背景（冷调墨岩 / 浅石纸底） |
| 导航与分栏 | `--bg-sidebar` | `#11151C` | `#F1F3F6` | 左侧全局导航栏、研究页左侧证券列表栏 |
| 内容面板 | `--bg-surface` | `#161B22` | `#FFFFFF` | 卡片、主表格、阅读面板、顶部页头 |
| 次级底面 | `--bg-subtle` | `#1A202A` | `#F4F6F9` | 表头、输入框、嵌套摘要桶、AI 工具调用区 |
| 浮层底面 | `--bg-elevated` | `#1D2430` | `#FFFFFF` | Tooltip、悬浮读数卡、下拉与弹出层 |
| 悬停底面 | `--bg-hover` | `#212836` | `#E9EDF4` | 按钮/列表项/次级控件 hover 态 |
| 结构分割线 | `--border-subtle` | `#212835` | `#E6EAF0` | 侧栏/页头分割线、卡片外框、表格细分隔 |
| 控件边框 | `--border-default` | `#2C3545` | `#D5DCE6` | 次要按钮、输入框、选择器边框 |
| 主文字 | `--text-primary` | `#EDF1F7` | `#111827` | 标题、正文、核心数值 |
| 次文字 | `--text-secondary` | `#9AA5B8` | `#4B5563` | 辅助说明、未激活导航、副标签 |
| 弱文字 | `--text-muted` | `#6B778C` | `#7C8594` | 表头、单位、时间戳、占位符、分组眉标 |
| 品牌高亮 | `--accent` | `#5B8CFF` | `#1D4ED8` | 激活指示条、链接、选中文字、焦点环 |
| 主按钮填充 | `--accent-fill` | `#2B62E8` | `#1D4ED8` | Primary 主操作按钮填充底色 |
| 主按钮悬停 | `--accent-hover` | `#3B71F2` | `#1E40AF` | Primary 主操作按钮 hover 底色 |
| 品牌柔底 | `--accent-soft` | `rgba(91, 140, 255, 0.14)` | `rgba(29, 78, 216, 0.08)` | 选中行柔底、选中能力圈标签、币种徽章 |
| 金融涨（红） | `--up` | `#F06472` | `#C8283B` | **仅限**行情上涨、阳线、正涨跌幅 |
| 金融涨柔底 | `--up-soft` | `rgba(240, 100, 114, 0.15)` | `rgba(200, 40, 59, 0.09)` | 正涨跌幅胶囊底色 |
| 金融跌（绿） | `--down` | `#3EC896` | `#0F7B53` | **仅限**行情下跌、阴线、负涨跌幅、数字校验通过 |
| 金融跌柔底 | `--down-soft` | `rgba(62, 200, 150, 0.14)` | `rgba(15, 123, 83, 0.09)` | 负涨跌幅胶囊底色、校验通过提示条底色 |
| 警示色 | `--warning` | `#F5B041` | `#B45309` | 延迟行情、数据过期/不完整、样本不足警示 |
| 自选星标 | `--star` | `#FACC15` | `#B45309` | 已加入自选星标图标与文字 |
| 星标柔底 | `--star-soft` | `rgba(234, 179, 8, 0.13)` | `rgba(217, 138, 26, 0.11)` | 已加入自选按钮柔底 |

### 2. 固定 5 色色盲友好图表色序

所有折线图、柱状图、均线、桑基图与瀑布图的多系列配色严格按 `S1 → S5` 顺序分配，跨页面保持含义稳定：

| 序号 | CSS Token | 色值 | 适用场景示例 |
| --- | --- | --- | --- |
| `S1` | `--series-1` | `#3B82F6` | 主指标 / MA5 / 营业收入 |
| `S2` | `--series-2` | `#E07A38` | 次指标 / MA10 / 营业成本 |
| `S3` | `--series-3` | `#16A37A` | 第三指标 / MA20 / 经营现金流 |
| `S4` | `--series-4` | `#C9931A` | 第四指标 / MA60 / 自由现金流 |
| `S5` | `--series-5` | `#A855F7` | 第五指标 / 布林中轨或对照线 |

### 3. 标准 CSS 变量定义参考

```css
:root,
:root[data-theme='dark'] {
  color-scheme: dark;
  --bg-canvas: #0D1015;
  --bg-sidebar: #11151C;
  --bg-surface: #161B22;
  --bg-subtle: #1A202A;
  --bg-elevated: #1D2430;
  --bg-hover: #212836;
  --border-subtle: #212835;
  --border-default: #2C3545;
  --text-primary: #EDF1F7;
  --text-secondary: #9AA5B8;
  --text-muted: #6B778C;
  --accent: #5B8CFF;
  --accent-fill: #2B62E8;
  --accent-hover: #3B71F2;
  --accent-soft: rgba(91, 140, 255, 0.14);
  --up: #F06472;
  --up-soft: rgba(240, 100, 114, 0.15);
  --down: #3EC896;
  --down-soft: rgba(62, 200, 150, 0.14);
  --warning: #F5B041;
  --star: #FACC15;
  --star-soft: rgba(234, 179, 8, 0.13);
  --series-1: #3B82F6;
  --series-2: #E07A38;
  --series-3: #16A37A;
  --series-4: #C9931A;
  --series-5: #A855F7;
}

:root[data-theme='light'] {
  color-scheme: light;
  --bg-canvas: #F6F7F9;
  --bg-sidebar: #F1F3F6;
  --bg-surface: #FFFFFF;
  --bg-subtle: #F4F6F9;
  --bg-elevated: #FFFFFF;
  --bg-hover: #E9EDF4;
  --border-subtle: #E6EAF0;
  --border-default: #D5DCE6;
  --text-primary: #111827;
  --text-secondary: #4B5563;
  --text-muted: #7C8594;
  --accent: #1D4ED8;
  --accent-fill: #1D4ED8;
  --accent-hover: #1E40AF;
  --accent-soft: rgba(29, 78, 216, 0.08);
  --up: #C8283B;
  --up-soft: rgba(200, 40, 59, 0.09);
  --down: #0F7B53;
  --down-soft: rgba(15, 123, 83, 0.09);
  --warning: #B45309;
  --star: #B45309;
  --star-soft: rgba(217, 138, 26, 0.11);
  --series-1: #3B82F6;
  --series-2: #E07A38;
  --series-3: #16A37A;
  --series-4: #C9931A;
  --series-5: #A855F7;
}
```

---

## 三、排版与等宽数字阶梯

### 1. 字体栈

- **正文 / 界面无衬线**：`-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Noto Sans CJK SC', 'Microsoft YaHei', sans-serif`
- **代码 / 证券代码 / 等宽标识**：`ui-monospace, 'SF Mono', 'JetBrains Mono', 'Noto Sans Mono', monospace`

### 2. 字号与字重阶梯

| 层级 | 字号 / 字重 | 行高 / 字距 | 用途 |
| --- | --- | --- | --- |
| 行情主价（Quote Hero） | `36px / 700` | `1.1` / `-0.025em` | 个股行情主价（强制 `tabular-nums`） |
| 个股主标题（Stock Title） | `20px / 700` | `1.25` | 研究页当前证券名称 |
| 页面标题（Page Title） | `16px / 650` | `1.3` | 顶部 `56px` 页头主标题 |
| 区块标题（Section Title） | `14px / 650` | `1.4` | 卡片标题、KPI 摘要标题、分组小标题 |
| 正文与表格（Body / Table） | `13px / 400–600` | `1.5` | 表格单元格、正文字段、导航项、AI 回答正文 |
| 标签、表头与元信息（Meta） | `11–12px / 500–600` | `1.4` | 表头、时间与单位标注、市场/能力圈徽章、导航分组眉标 |

### 3. 数字排版规范

- 所有价格、涨跌额、涨跌幅、成交量/成交额、估值倍数、财务金额、百分比、日期与证券代码必须应用 `font-variant-numeric: tabular-nums`。
- 涨跌额与涨跌幅显式保留正负号（`+2.48%` / `-1.16%`），零变动显示平盘色（`--text-secondary` 或 `--text-muted`）。
- 缺失、未披露或不适用指标统一渲染为 `—`（em dash），绝不使用 `0`、`NaN` 或空字符串混淆业务事实。

---

## 四、空间网格、圆角与壳层结构

### 1. 4px 基准空间网格

所有内边距、外边距与栅格间距严格取 `4px` 倍数：`4 / 8 / 12 / 16 / 20 / 24px`。

- 页面内容区内边距：`18–24px`，区块间垂直间距：`16px`
- 卡片内边距：`16px 20px`
- 紧凑指标格 / 控件组间距：`8–12px`

### 2. 固定圆角阶梯

| 组件类别 | 圆角值 | 说明 |
| --- | --- | --- |
| 微控件与涨跌胶囊 | `6px` | 涨跌幅 Pill、分段器激活项、紧凑市场标签 |
| 按钮、输入框与分段器容器 | `8px` | 全部表单控件、操作按钮、导航项、工具调用区 |
| 卡片与表格容器 | `12px` | 主内容面板、摘要卡、表格外容器、图表面板 |
| 徽章与筛选胶囊 | `999px` | 能力圈筛选 Chip、状态胶囊、证券上下文徽章 |

### 3. 壳层、导航分组与 56px 页头

- **左侧全局导航栏**：展开宽 `208px`，收起为 `60px` 图标栏（底色 `--bg-sidebar`，右侧 `1px solid var(--border-subtle)`），顶部品牌区高 `56px`（展开态为 Logo + `SEC` 字标与右侧折叠按钮，收起态居中保留展开按钮；收起后保留全部导航图标并在悬停/键盘聚焦时以自绘浮层提示功能名称）。导航按业务心智固定分为 **3 组 + 底部固定**：
  1. **核心研究**：自选、研究、模拟投资、AI 问答
  2. **披露与发行**：IPO、公告中心
  3. **宏观与大类资产**：宏观、汇率、贵金属、大宗商品
  4. **底部固定区**：设置（独立顶部分割线固定于侧栏底端）
- **导航激活态**：采用柔和底色（深色 `--bg-hover`、浅色 `--bg-surface` 配极轻投影）+ **左侧 `3px` 研蓝竖条（`--accent`）** + 图标切至 `--accent`。
- **56px 紧凑页头**：高度固定为 `56px`（底色 `--bg-surface`，底部 `1px solid var(--border-subtle)`）。左侧放置页面图标、页面标题与轻量上下文/研究页证券面包屑；右侧**仅放本页核心操作（最多 2 项）**。
- **研究页去重嵌套框**：研究页取消外层多余留白与双重圆角边框，左侧 `256px` 证券浏览器使用 `--bg-sidebar` + 右侧 `1px solid var(--border-subtle)` 无缝衔接右侧研究画布，彻底消除「卡片套卡片」视觉噪音。
- **响应式断点**：
  - `≤ 1000px`：研究页证券列表与研究区切换为上下排列；侧栏收束或切换为横向可滚动导航。
  - `≤ 680px`：压缩页头与面板内边距，核心表格保留横向滚动与关键列可读性。

---

## 五、4 级按钮与基础控件规范

### 1. 4 级按钮层级

| 层级 | 样式定义 | 悬停态 | 使用约束 |
| --- | --- | --- | --- |
| **Primary（主操作）** | `--accent-fill` 填充、纯白文字、`8px` 圆角 | `--accent-hover` | 同一操作区（页头/表单/弹窗）**最多 1 个** |
| **Secondary（次操作）** | `--bg-surface` 底面、`1px solid var(--border-default)`、`--text-primary` 文字 | `--bg-hover`（禁止统一染浅蓝） | 刷新、导出、重置、次级切换 |
| **Ghost（幽灵/图标操作）** | 透明底、无边框、`--text-secondary` 文字/图标 | `--bg-hover` + `--text-primary` | 侧栏折叠、行内操作、收起/展开 |
| **Watch（自选星标态）** | 未收藏同 Secondary；已收藏用 `--star-soft` 底色 + `--star` 图标与文字 | 柔和加深不改变语义色 | 专用于「加入自选 / 已加入自选」切换 |

### 2. 基础控件

- **分段控件（Segmented Control）**：容器使用 `--bg-canvas` 或 `--bg-subtle` + `1px solid var(--border-subtle)` + `8px` 圆角、`3px` 内边距；激活项高对比呈现（`6px` 圆角 + `600` 字重）。
- **涨跌幅胶囊（Delta Pill）**：`6px` 圆角、`tabular-nums` 右对齐，上涨用 `--up-soft` 底 + `--up` 字，下跌用 `--down-soft` 底 + `--down` 字。
- **筛选胶囊（Chips）**：`999px` 圆角；默认 `--bg-surface` + `--border-subtle`，激活态 `--accent-soft` + `--accent` 边框与文字。
- **表单与焦点环**：输入框底面 `--bg-subtle`、边框 `--border-default`、`8px` 圆角；所有可交互元素必须保留 `:focus-visible` 焦点环（`2px solid var(--accent)`，`outline-offset: 2–3px`）。

---

## 六、表格与图表规范

### 1. 数据表格

- **对齐铁律**：证券名称、代码、类别、文本摘要等非数值列统一**左对齐**；价格、持仓、涨跌、涨跌幅、市值、比率、成交额等数值列统一**右对齐 + `tabular-nums`**。
- **低噪层级**：表头采用 `--bg-subtle` 底色、`11.5–12px` 字号与 `--text-muted` 颜色；行间采用极低对比细线分隔，行悬停轻提亮为 `--bg-subtle`；移除多余纵向网格线。
- **长表滚动**：宽表与多期财报表格限制局部滚动高度，固定表头与首列（指标名称列），保持横向可滚动查看。

### 2. 图表与 K 线规范

- **固定色序**：多系列折线、柱状、桑基、瀑布与均线严格按 `--series-1` → `--series-5` 顺序分配。
- **行情隔离**：仅 K 线实体/影线与成交量副图柱体使用 `--up`（红涨）与 `--down`（绿跌）。
- **低噪画布**：横向辅助参考线使用 `1px` 低对比度虚线（`--border-subtle`），去掉图表内部多余装饰外框；悬停或键盘选择交易日时通过高对比悬浮/吸顶 OHLC 读数条清晰呈现。
- **空值诚实**：遇到缺失周期或上市不足窗口时，折线/均线自然断开并在读数区显示 `—`，绝不插值或填 `0`。

---

## 七、品牌标识规范（Logo 方案 A · 棱镜双梁 S）

`sec` 采用纯矢量 **方案 A（棱镜双梁 S，纯白 × 研蓝）**，以纯白与研蓝两条对称几何梁咬合构成 `S`，不引入红涨绿跌色彩，与 Quiet Terminal 色系完全同源，在 `16px` Favicon、`28–36px` 侧栏与 `1024px` 桌面应用图标下均保持锐利清晰。

- **唯一矢量源稿**：`desktop/assets/sec-logo.svg`（`viewBox="0 0 128 128"`）
- **衍生图标资产**：
  - `desktop/assets/sec-logo.png`（1024×1024 RGBA，供 Windows `desktop/winres/winres.json` 生成多尺寸 `.ico`）
  - `desktop/assets/sec.icns`（多分辨率 macOS ICNS，供 `desktop/package-macos.sh` 打包 `.app`）
  - `desktop/ui/public/favicon.svg`（与源稿同步，供 Web / Desktop 浏览器标签加载 `/favicon.svg`）
- 详细几何规范与再生方式见 [`desktop/assets/sec-logo.md`](../desktop/assets/sec-logo.md)。

---

## 八、新页面接入 8 条硬约束 Checklist

任何新增页面、新增栏目或组件重构在提交 Review 前，必须逐条自检通过：

- [ ] **1. 仅用预设 CSS Token**：所有颜色均引用本文档 CSS 变量，无组件内硬编码色值。
- [ ] **2. 语义色严格隔离**：未在非行情涨跌场景误用 `--up` / `--down`；警告使用 `--warning`，主操作与焦点使用 `--accent` / `--accent-fill`。
- [ ] **3. 表格对齐与等宽数字**：文字左对齐，所有数值列右对齐并启用 `font-variant-numeric: tabular-nums`。
- [ ] **4. 顶栏操作克制**：`56px` 顶栏右侧核心操作按钮数量 **≤ 2 项**。
- [ ] **5. 固定圆角与 4px 网格**：间距取 `4px` 倍数；微控件/涨跌胶囊 `6px`，按钮与输入框 `8px`，卡片与表格容器 `12px`，能力圈与状态胶囊 `999px`。
- [ ] **6. 图表固定 5 色序列**：多系列图表严格按 `--series-1` → `--series-5` 顺序分配，不临时自造颜色。
- [ ] **7. 空值诚实**：缺失或不适用数据统一展示 `—`，图表断点处理，绝不以 `0` 占位。
- [ ] **8. 双主题、无障碍与响应式同步验收**：深色「墨曜」、浅色「宣纸」、`prefers-reduced-motion`、键盘导航以及 `≤ 1000px` / `≤ 680px` 窄屏均验证通过。
