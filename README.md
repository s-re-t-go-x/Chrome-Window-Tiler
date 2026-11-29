# 窗口分组对齐排版器（Chrome Window Tiler）

一个纯本地运行的 **Chrome Manifest V3 扩展 + Go (MyGo + WebView2) 多排版区桌面调度台** 组合工具：

- **扩展端完全独立（`extension/`）**：纯本地单 Profile 窗口排版器，核心引擎零 Hub 感知；可选薄适配层 `hub-bridge.js` 仅在开启总控时接入；
- **桌面总控台零 Profile / 零区缓存（`hub/tiler-hub.exe`）**：仅持久化 2 项全局桌面开关；排版区采用无 ID 鸭子类型规则，随在线 Profile 自己的 `HUB_META` 实时聚散，关闭浏览器即清除；
- **多排版区 × 多显示器联动**：每个排版区可独立组合 **空间基准（显示器整屏/半屏、固定坐标、跟随活跃窗口）** 与 **排列效果（网格均分、左对齐平铺、阶梯叠放、同位叠放、以及按桌面快照捕获的自由坐标 `freeform`）**，支持同号窗口分散入不同区与跨号混排。

---

## 目录结构

```text
chrome-window-tiler/
├── extension/       # Chrome MV3 扩展源码（在 chrome://extensions 加载此目录）
├── hub/             # Go + MyGo (WebView2) 多排版区调度中心源码与 tiler-hub.exe
├── tests/           # 扩展纯算法与 Mock Chrome API 集成测试
└── README.md
```

---

## 一、安装 Chrome 扩展（每个 Profile 操作一次）

1. 在 Chrome 地址栏输入 `chrome://extensions` 并回车。
2. 打开右上角 **「开发者模式」** 开关。
3. 点击左上角 **「加载已解压的扩展程序」**，选择本项目的 `extension` 文件夹：
   `c:\Users\SX\Downloads\01_Projects\Dev\chrome-window-tiler\extension`
4. 在需要参与排版的每个 Chrome Profile 中加载一次即可。

---

## 二、多 Profile 多排版区总控台（Go 单文件）

### 编译单文件 `tiler-hub.exe`

```powershell
cd hub
$env:CGO_ENABLED = '0'
go build -trimpath -ldflags "-H windowsgui -s -w" -o tiler-hub.exe .
```

### 使用流程

1. 随开随用：需要多号排版时双击运行 `hub/tiler-hub.exe`（关闭窗口即干净退出，不在任务栏托盘常驻、无全局快捷键与开机自启）。
2. 已开启并加载扩展的 Chrome Profile 会通过本机 WebSocket **实时在线汇总**在左栏（关闭浏览器即清除，不留僵尸缓存）；扩展内勾选参与排版的窗口按各自规则自动聚合成区（首次默认继承单扩展固定锚点或 3×2 网格），未勾选的进入「不参与排版」（移出或删除区会同步取消单扩展勾选并保留原规则与自由坐标）。
3. 顶栏可点击 **「从桌面捕获布局」**，按 Profile 各自独立反推当前桌面布局（`stack / cascade / tile / grid / freeform`），等价规则自动合区；中栏也可新建内存草稿区、配置各区「⚙ 规则」、使用 **「合并到…」** 跨区合并，或将窗口拖拽排序与跨区分配；若窗口超出屏幕，可直接点击提示条一键适配网格。
4. 右栏提供按显示器切换的**目标排版预览**与全局开关，点击 **「▶ 全部区一键排版」** 或单区的 **「▶ 排版此区」** 即可跨屏跨号一次性归位。
5. **编辑链接**：点击左栏任意 Profile 的 **「编辑链接」** 从右侧滑出抽屉，可直接改网址、捕获当前窗口、增删分组或使用「批量贴 ID」模板（支持一键同步模板到全部在线号）。
6. **手动断开 / 连接**：在 Hub 左栏可随时对某个 Profile 点 **「断开 / 连接」** 暂时将其移出编排；在 Chrome 扩展小弹窗内也可点 **「断开 / 连接」** 控制该浏览器是否接入总控。

---

## 三、单 Profile 独立模式（不启动总控台）

- 单击浏览器工具栏扩展图标即可：
  - **▶ 执行现有配置进行排版**（快捷键 `Alt+Shift+L`）
  - **⚙ 打开控制台窗口**（独立悬浮配置窗，不挤压网页宽度）
  - **一键合回单窗**
