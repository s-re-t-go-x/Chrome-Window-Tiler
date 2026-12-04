# 开发与架构说明

本文档面向开发者，说明 Chrome Window Tiler（v3）的系统边界、目录结构、统一数据模型、多区编排算法、通信协议、零 URL 诊断体系以及本地构建与测试方法。

---

## 一、系统定位与职责边界

项目采用 **「扩展为核心、Hub 为可选调度面」** 的解耦架构：

1. **Chrome MV3 扩展（`extension/`）—— 独立核心**
   - 核心排版引擎（`core/layout-core.js`、`core/layout-engine.js`）与单账号 UI（`ui/popup.*`、`ui/sidepanel.*`）**零 Hub 感知**，可完全脱离桌面总控台独立运行。
   - 所有配置（`Workspace`）、标签绑定（`Bindings`）及 Hub 附带的扩展元数据（`carrier.ext.hub`）均持久化在各 Chrome Profile 自身的 `chrome.storage.local` 中。
   - 薄桥接层（`bridge/hub-bridge.js`、`bridge/hub-bridge-core.js`）仅在开启总控连接时通过本机 WebSocket 接入 Hub，负责状态同步与命令转发。

2. **Go 桌面总控台（`hub/`）—— 无状态可选联动层**
   - 基于纯 Go + [MyGo](https://github.com/egoist/mygo)（无 CGO，分别调用 Windows WebView2 / macOS WKWebView / Linux GTK 3 + WebKitGTK 4.1）构建的跨平台单文件桌面程序（编译产出位于 `dist/`，支持 Windows `amd64`、macOS `arm64` `.app`、Linux `amd64`）。
   - **零 Profile / 零排版区磁盘缓存**：[`hub/internal/store/store.go`](../hub/internal/store/store.go) 仅持久化 2 项全局桌面开关（`WinBorderComp`、`MinimizeUnselected`），[`hub/internal/store/tokens.go`](../hub/internal/store/tokens.go) 仅以 `0600` 权限持久化已批准 Profile 的随机配对 Token（`hub-paired-tokens.json`，零 URL）。所有在线 Profile、排版区归属与预览坐标均基于各扩展实时上报的内存快照动态投影；关闭浏览器即下线清理。

---

## 二、项目目录结构

```text
chrome-window-tiler/
├── .github/workflows/               # GitHub Actions 自动化 CI 与 Release 工作流
│   ├── ci.yml                       # 手动触发测试与全平台构建校验（push/PR 自动触发已预留注释）
│   └── release.yml                  # 手动触发跨平台打包与 GitHub Release 发布（tag 自动触发已预留注释）
├── extension/                       # Chrome MV3 扩展（必装核心）
│   ├── manifest.json
│   ├── background/
│   │   └── background.js            # Service Worker 入口、快捷键与后台调度队列
│   ├── bridge/
│   │   ├── hub-bridge.js            # 本机 WebSocket 客户端与 Hub 指令分发
│   │   └── hub-bridge-core.js       # 状态补丁、桌面捕获快照与零 URL 诊断快照纯函数
│   ├── core/
│   │   ├── url-batch.js             # 共享 URL 安全校验与批量模板解析（唯一真相源，同步至 hub/frontend/）
│   │   ├── layout-core.js           # Workspace v3 校验、URL 匹配与纯几何布局算法
│   │   ├── layout-engine.js         # Chrome windows/tabs 编排执行、串行队列与落位校验
│   │   └── workspace-store.js       # 后台统一写入队列，防止 UI/Hub 并发写竞态
│   ├── ui/
│   │   ├── popup.html / .js / .css  # 工具栏快捷弹窗
│   │   └── sidepanel.html / .js / .css  # 独立控制台窗口（方案/批量模板/预览/配置导入导出）
│   └── icons/                       # 扩展图标
├── hub/                             # 多 Profile 桌面总控台（可选补充）
│   ├── main.go                      # 桌面应用入口、MyGo 窗口生命周期、显示器与状态视图投影
│   ├── profiles.go                  # 配对与凭据管理、Profile 状态同步、方案/模板与标签页聚焦 IPC
│   ├── zones.go                     # 排版区草稿、规则修改、拖拽排序、跨号合并与全局桌面设置 IPC
│   ├── execute.go                   # 跨 Profile 排版执行、仅对齐、合窗与桌面布局捕获反推
│   ├── backup.go                    # 全量 ZIP / 单号 JSON 备份导出、防 Zip Bomb/Zip Slip 解压与导入
│   ├── diagnostics.go               # 零 URL 诊断束构建与运行轨迹记录
│   ├── diagnostics_test.go          # 端到端零 URL 诊断导出测试
│   ├── main_test.go                 # Hub 业务逻辑与跨号协作集成测试
│   ├── go.mod / go.sum
│   ├── assets/app-icon.png          # 统一矢量重绘的高清桌面端应用图标（256×256）
│   ├── rsrc_windows_*.syso          # Windows 资源对象（多尺寸图标 / PerMonitorV2 清单 / 版本信息）
│   ├── tools/genicons/              # 纯标准库图标与 .syso 资源生成器（go generate）
│   ├── frontend/                    # 嵌入式原生 WebView 前端（index.html / url-batch.js / app.js / app.css）
│   └── internal/
│       ├── model/                   # v3 数据模型、Rank 分数索引、规范化与诊断结构体
│       ├── coordinator/             # 鸭子类型分桶、StrategySpec 布局计算、infer 桌面反推、相似区合并建议
│       ├── relay/                   # 本机 WebSocket 中继、配对与双向 HMAC 鉴权、保活、宽限期与事件环形缓冲区
│       └── store/                   # 全局桌面设置与配对凭据（0600）持久化
├── tests/                           # Node 原生测试（扩展核心、桥接、回归用例）
│   ├── layout-engine.test.mjs
│   ├── chrome-orchestration.test.mjs
│   ├── hub-bridge.test.mjs
│   └── workspace-regressions.test.mjs
├── docs/                            # 文档目录
│   ├── user-guide.md                # 非技术用户详细使用指南
│   ├── architecture.md              # 本文档
│   └── security_audit_report.md     # 安全审核报告
├── build.mjs                        # 跨平台编译、扩展/应用打包与 SHA-256 校验生成脚本
├── package.json
└── README.md
```

---

## 三、统一 Workspace v3 数据模型

### 1. 核心层次：单扩展 = Hub 的严格真子集

单扩展模式与 Hub 模式共享同一套 `Workspace (version: 3)` 结构与规则模型（见 [`hub/internal/model/model.go`](../hub/internal/model/model.go) 与 [`extension/core/layout-core.js`](../extension/core/layout-core.js)）：

```text
Workspace (version: 3)
├── activePresetId: string
├── options: { winBorderComp, reuseBlankAnchor, minimizeUnselected }
├── urlTemplates: URLTemplate[]
└── presets: Preset[]
    ├── id, name
    ├── defaultRule: ZoneRule        # 单扩展默认排版规则（与 Hub 排版区共用同构模型）
    └── carriers: Carrier[]          # 统一抽象：len(tabs)==1 为单窗，len(tabs)>1 为多标签窗口组
        ├── id, name, selected
        ├── tabs: TabSlot[]          # { id, name, url }
        └── ext?: {                  # 不透明扩展槽：单扩展核心引擎只透传、不解析
              hub?: {
                rule?: ZoneRule      # 为空时直接继承所属 Preset.DefaultRule
                rank: string         # Base62 Fractional Indexing 排序键
                freeformRect?: Rect  # 仅 freeform 策略有效，保存相对工作区偏移
              }
            }
```

### 2. 纯几何与显示器指纹

- **`Rect` vs `LayoutRect`**：`Rect`（`left / top / width / height`）仅用于配置持久化；`LayoutRect` 在计算输出层附加运行态 `overflowed` 标记，避免运行态字段污染配置。
- **`ZoneRule` 嵌套结构**：由 `Name`、`ZoneAnchor`（`monitorArea` / `fixedRect` / `followActive`，按类型持对应子结构体指针）与 `ZoneStrategy`（`tile` / `grid` / `cascade` / `stack` / `freeform`）构成，消除扁平宽表残留脏字段。
- **`DisplayRef` 稳定指纹**：替代易变的显示器数组下标，记录 `primary`、`label`、`width`、`height` 与 `fallbackIndex`。匹配优先级为：`Primary` 命中主屏 → `Label` 与逻辑分辨率精确匹配 → 容差匹配与 `FallbackIndex` 兜底。
- **全策略纯顺序流 + Fractional Indexing**：所有策略（含 `grid`）均遵循严格顺序流（第 `i` 个单元映射第 `i` 个计算矩形），不再在 `grid` 中保留隐式空洞槽位；排序键 `Rank` 采用 Base62 字符串字典序，拖拽调序时优先局部生成中点键，减少跨号写入放大。

---

## 四、多区鸭子类型分桶与布局编排

核心实现位于 [`hub/internal/coordinator/`](../hub/internal/coordinator)：

1. **8px 量化与 $O(N)$ 哈希分桶（`coordinator.go` / `model.go`）**
   - `NormalizeZoneRule` 对 `fixedRect` 坐标按 `8px` 网格量化对齐，并将 `ZoneRule.Name` 纳入规范化字符串，使规则等价具备严格自反性、对称性与传递性。
   - `CanonicalZoneKey(rule)` 对规范化字符串计算 SHA256 前 16 位十六进制摘要；`ProjectWindowUnits` 直接按该 Key 进行 $O(N)$ 聚合，生成无状态动态排版区（`ZoneProjection`）。
2. **`StrategySpec` 与统一 Layout IR（`strategy.go` / `coordinator.go`）**
   - 每种策略实现 `StrategySpec` 接口（`gridStrategySpec`、`tileStrategySpec`、`cascadeStrategySpec`、`stackStrategySpec`），统一输出 `[]model.LayoutRect`。
   - `PlanZones` 一次性产出完整的 `ZoneProjection[]`（含 `WindowUnit.TargetRect`），保证 Hub 中栏列表、右栏预览小地图与下发给扩展的执行矩形 100% 同构。
   - `fixedRect + grid` 容器门槛为 `200×150`（对齐最小窗口尺寸），支持单行扁条形子网格布局；密集网格按物理最小单元容量计算有效行列并处理屏内叠放溢出。
3. **按号桌面反推与联合回放校验（`infer.go`）**
   - `InferDesktopLayoutsWithTrace` 对各在线 Profile 采集到的实时窗口先按 `12px` 容差（`sizeClusterTolPx`）做尺寸聚类，再按 `16px` 容差（`inferMatchTolPx`）依次校验先验规则、`stack`、`cascade`、`grid`、`tile`。
   - 无法归入结构化规则且数量 `>= 2` 的散窗降级为带相对工作区偏移的 `freeform`。
   - 反推后通过 `PlanZones` 做跨号联合回放复验；若某块屏发生跨号冲突，仅将冲突涉及的载体回退为 `freeform`，不影响其他屏幕已验证通过的健康规则区。
4. **相似区只读合并建议（`merge_suggest.go`）**
   - `DetectMergeableZoneGroups` 对同显示器上同尺寸（`±16px`）的未命名 `tile` 区进行聚类，依据坐标衔接与行尾剩余宽度推荐「连续平铺」或「按账号换行（`BreakByProfile: true`）」，仅作 UI 提示，由用户点击确认后才写回 `ext.hub`。

---

## 五、扩展与 Hub 通信协议

通信中继与扩展桥接位于 [`hub/internal/relay/relay.go`](../hub/internal/relay/relay.go) 与 [`extension/bridge/hub-bridge.js`](../extension/bridge/hub-bridge.js)：

1. **传输通道、无注册表配对与双向 HMAC 鉴权**
   - 仅监听本机回环地址 `127.0.0.1:17890`（`ws://127.0.0.1:17890/api/ext/ws`），严格校验 `Host` 为本机回环且 `Origin` 命中固定扩展白名单（`chrome-extension://biinkenmgbklndlhpdmgjeohmjkljfmp`）；有副作用的 HTTP 接口（如 `POST /api/actions/show-window`）同样强制校验非空 `Origin` 与 `X-Hub-Token`。
   - **零 Native Messaging / 零系统注册表**：不依赖各家浏览器的注册表路径，原生兼容所有 Chromium 内核浏览器且启动无控制台黑框。新 Profile 首次连接仅发送不含任何网址的 `pair_request`，由用户在 Hub 左侧栏点击「允许接入 / 全部允许 / 开放 5 分钟」后签发每号独立的 64 位随机持久 Token（分别存于 `hub-paired-tokens.json` 与扩展 `chrome.storage.local`）。若已配对 UID 再次发起 `pair_request`，Hub 会标记 `alreadyPaired`（UI 显示「重配」标签）且「开放 5 分钟」不会自动覆盖旧凭据；右侧「桌面全局选项」提供「清空全部」按钮可一键作废所有本地凭据并断开在线会话。
   - 后续每次会话均基于 `auth_challenge` / `auth` / `auth_ok` 完成双向 HMAC-SHA256 挑战-响应握手后才进入 `hello` 同步，并限制未鉴权并发连接上限（`maxUnauthConns = 64`）、绝对鉴权截止时间与 UID/Alias 长度控制字符校验；扩展侧亦拒绝未经请求的 `pair_approved` / `pair_rejected`，阻止伪造本地服务端静默清空或覆盖已配对凭据。
   - Hub 每 `20s` 下发应用层 `ping` 并期待 `pong` 回复（读取超时 `65s`），配合 Chrome 闹钟（`tiler-hub-reconnect`）与指数退避重连，适应 MV3 Service Worker 空闲回收机制。
2. **会话管理与宽限期**
   - 扩展主动断开时发送 `bye` 消息，Hub 立即清理该 Profile；异常断连则进入 `3s` 宽限期，宽限期内重连无感恢复且不丢失前端列表顺序与色点。
   - 同一 `profileUid` 新会话接入时安全替换旧连接，并立即结束旧连接上的待决命令；所有命令回执与状态上报均校验当前活跃会话，防止过期请求回流。
3. **并发安全与写序保证**
   - 扩展侧窗口/标签操作统一经 `runSerializedWindowOp` 串行化执行（[`layout-engine.js`](../extension/core/layout-engine.js)）。
   - 扩展侧配置写入统一经后台 `runWorkspaceWrite` 队列串行提交（[`workspace-store.js`](../extension/core/workspace-store.js)），并通过 `expectedActivePresetId` 校验阻止「Hub 读取后、用户切换方案前」的旧写回覆盖。
4. **Hub 下发指令集（`hub-bridge.js`）**
   - 排版执行：`EXECUTE_BY_KEY`、`ALIGN_BY_KEY`、`FOCUS_CARRIERS`、`FOCUS_PROFILE_WINDOW`、`MERGE_ALL`
   - 状态与配置：`SAVE_PROFILE_STATE`、`SAVE_WORKSPACE`、`SAVE_HUB_META`、`CAPTURE_CURRENT`、`CAPTURE_DESKTOP_BOUNDS`
   - 导航与诊断：`NAVIGATE_SLOT`、`FOCUS_TAB`、`INSPECT_LAYOUT`

---

## 六、零 URL 诊断系统

诊断子系统由 [`hub/diagnostics.go`](../hub/diagnostics.go)、[`hub/internal/model/diagnostics.go`](../hub/internal/model/diagnostics.go) 与扩展侧 [`buildLayoutInspectionSnapshot()`](../extension/bridge/hub-bridge-core.js) 共同构成：

- **严格零 URL 不变量**：`INSPECT_LAYOUT` 与 `DiagnosticsBundle` 在设计及测试层强制排除所有网页 URL、查询参数与标签页地址，仅采集载体 ID、标题、选中状态、窗口 ID/状态、目标几何、本地几何、实际窗口坐标与差值（`RectDelta`）。
- **结构化排错信息**：导出的 `tiler-hub-diagnostics` JSON 包含 `aiGuide`（坐标系与 7px 边框补偿说明）、`anomalies`（自动检出的偏差、未绑定、非 `normal` 状态、重复绑定、显示器不一致等异常）、`comparison`（扩展本地计划 vs Hub 计划 vs 实际坐标三方逐行对照）、`untrackedLiveWindows`、`recentRuns`（最近 20 次排版逐窗验证与反推候选拒绝轨迹）以及 `recentWsEvents`（最近 80 条连接/超时事件）。

---

## 七、本地开发、测试与打包

### 1. 运行扩展侧 Node 测试（Node 22+）

在项目根目录执行：

```powershell
npm test
# 或直接运行：node --test tests/*.test.mjs
```

覆盖布局纯算法、Mock Chrome API 编排、Hub 桥接与配对安全、共享 `url-batch.js` 字节一致校验、以及并发/多屏回归用例。

> 修改共享 URL 校验与批量解析模块 `extension/core/url-batch.js` 后，运行 `npm run sync:shared` 即可将其同步到 `hub/frontend/url-batch.js`。

### 2. 运行 Hub 静态检查与 Go 单测

```powershell
cd hub
go vet ./...
go test -count=1 ./...
```

覆盖 `chrome-window-tiler-hub`（含 `TestDiagnosticsExportEndToEndZeroURLsAndTraces`）、`internal/coordinator`、`internal/model`、`internal/relay` 与 `internal/store`。

### 3. 一键编译与打包产出（`dist/`）

在项目根目录执行：

```powershell
# 仅构建当前宿主机平台 Hub + 扩展压缩包（自动读取 extension/manifest.json 版本号）
npm run build

# 一次性交叉编译 Windows (amd64) / macOS (arm64) / Linux (amd64) 全平台 Hub + 扩展压缩包
npm run build:all

# 跳过测试快速打包，或显式指定目标与版本号
node build.mjs --skip-tests --target=windows-amd64,darwin-arm64,linux-amd64 --version=1.0.0
```

脚本会自动同步共享模块、检查/生成图标资源、运行 Node 与 Go 全量测试，并在根目录 `dist/` 下产出带版本号的发布包与校验文件（以 `1.0.0` 为例）：
- `dist/chrome-window-tiler-ext-1.0.0.zip`（Chrome 扩展完整打包）
- `dist/tiler-hub-1.0.0-windows-amd64.exe`（Windows 单文件桌面端，内嵌图标与高分屏清单）
- `dist/tiler-hub-1.0.0-macos-arm64.zip`（macOS Apple Silicon `TilerHub.app` 应用包，保留可执行权限与 `Info.plist`）
- `dist/tiler-hub-1.0.0-linux-amd64.tar.gz`（Linux `amd64` 可执行程序包，保留 `0755` 权限）
- `dist/SHA256SUMS.txt`（全部产物的 SHA-256 校验清单）

如需手动单独编译某一平台的 Hub（`hub/` 无需 CGO，可直接在任意宿主机交叉编译）：

```powershell
cd hub
# 可选：修改图标后重新生成扩展 PNG、assets/app-icon.png 与 Windows .syso 资源
go generate .

$env:CGO_ENABLED = '0'

# Windows (amd64)
$env:GOOS = 'windows'; $env:GOARCH = 'amd64'
go build -trimpath -ldflags "-H windowsgui -s -w" -o ..\dist\tiler-hub-windows-amd64.exe .

# macOS (arm64)
$env:GOOS = 'darwin'; $env:GOARCH = 'arm64'
go build -trimpath -ldflags "-s -w" -o ..\dist\tiler-hub-darwin-arm64 .

# Linux (amd64)
$env:GOOS = 'linux'; $env:GOARCH = 'amd64'
go build -trimpath -ldflags "-s -w" -o ..\dist\tiler-hub-linux-amd64 .
```

### 4. GitHub Actions 自动化构建与发布

仓库在 `.github/workflows/` 下内置两条工作流：

1. **[`ci.yml`](../.github/workflows/ci.yml)（持续集成校验）**：当前设置为在 GitHub Actions 页面手动触发（`workflow_dispatch`），用于日常验证而不创建正式 Release（如需开启推送/PR 到 `main` 分支自动检查，取消 `ci.yml` 中 `on.push` 与 `on.pull_request` 注释即可）：
   - 校验 `extension/core/url-batch.js` 与 `hub/frontend/url-batch.js` 字节一致；
   - 运行 `npm test`、`go vet ./...` 与 `go test -race -count=1 ./...`；
   - 执行 `node build.mjs --skip-tests --target=all` 验证全平台打包并将产物上传为 Workflow Artifact（保留 14 天）。
2. **[`release.yml`](../.github/workflows/release.yml)（发版工作流）**：
   - **手动触发（`workflow_dispatch`）**：在 GitHub Actions 页面手动触发工作流，自动读取 `extension/manifest.json` 中的 `version`（也可手动覆写版本号），执行全量测试与跨平台打包，上传 Workflow Artifact，并默认通过 `gh` 基于当前提交创建/更新 GitHub Release、上传全部带版本号的扩展/Hub 压缩包与 `SHA256SUMS.txt`（若仅需生成构建产物可取消勾选 `publish_release`；版本号含 `-` 如 `1.0.0-rc.1` 时会自动标记为 Pre-release）。
   - **Tag 自动发布（已预留，默认注释关闭）**：如需开启推送 `v*` 标签自动发布，取消 `release.yml` 中 `on.push.tags` 段落的注释即可；推送 `v<版本号>` 标签时会校验其与 `extension/manifest.json` 一致后自动发布。
