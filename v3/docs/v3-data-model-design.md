# Chrome Window Tiler v3 数据模型与多区编排架构设计

记录日期：2026-11-30（JST）

适用范围：Chrome MV3 扩展（`extension/`）+ Go 桌面总控台（`hub/`）

前置文档：`docs/grid-zone-order-model-analysis.md`

## 一、设计背景与核心目标

当前项目处于未发布阶段，具备一次性完成底层 Schema 破坏性重构的窗口期。结合此前在 `ZoneOrder` 双语义冲突、鸭子类型分桶漂移、多号写放大与多显示器错位中暴露的问题，v3 数据模型确立以下 5 项硬目标：

1. **单扩展是 Hub 的严格真子集**：单扩展模式本质上是「1 个 Profile + 1 个默认 `ZoneRule`」的特例，彻底消灭单扩展与 Hub 两套平行的排版规则语言及翻译层（`inheritRuleForProfile`）。

2. **纯顺序流 + 视图 100% 同构**：不在线（未打开初始窗口）的 Profile 不纳入当前排版；所有策略统一遵循“第 `i` 个单元落第 `i` 个位置”，中间列表与右侧预览消费同一份 Layout IR。

3. **严格等价关系 + 零漂移分桶**：修复 `ZoneRulesEquivalent` 的非传递性漏洞，使鸭子类型聚合退化为 $O(N)$ 哈希分桶，消除桶代表漂移与区 Key 跳变。

4. **单扩展零 Hub 感知 + 零僵尸状态**：通过通用不透明扩展槽 `ext` 承载 Hub 元数据，既守住单扩展架构独立性，又消除 `HUB_META` 双写、跨 Preset 串味与僵尸 key。

5. **底层确定性 + 上层省事**：底层绝不“猜意图”做模糊自动合并；针对单开防重叠多号进 Hub 的高频场景，通过只读几何聚类提供「相似区一键批量合并」。

## 二、SOLID 架构原则映射

| 原则 | v2 架构痛点 | v3 设计落地 | 
| ----- | ----- | ----- | 
| **SRP（单一职责）** | `ZoneOrder` 混用排序号、格号与 `100000+` 继承态；`Rect` 混入运行态 `Overflowed` | `Rank` 纯排序；`Rect`（配置几何）与 `LayoutRect`（计算输出）分离；`Carrier.ext` 隔离单扩展与 Hub 职责 | 
| **OCP（开闭原则）** | 写入路径存在 `if strategy == "grid"` 特判（`shouldCompactGridOrders`）；多处散落 `switch strategy.Type` | 取消策略特判；Go 后端引入 `StrategySpec` 接口统一收口规范化、哈希键与坐标计算 | 
| **LSP（里氏替换）** | `grid` 策略破坏了所有策略共享的“顺序流落位”契约；独立窗与窗口组异构无法互换 | 全策略统一纯顺序流；`IndependentSlots` 与 `Groups` 合并为统一 `Carriers[]` | 
| **ISP（接口隔离）** | `ZoneAnchor` / `ZoneStrategy` 为扁平宽表结构体，残留脏字段易污染合区 | 按类型拆分嵌套子结构体指针，无关策略参数天然为 `nil` | 
| **DIP（依赖倒置）** | `ZoneAnchor` 直接依赖易变的数组下标 `DisplayIndex`；单扩展与 Hub 互相感知边界模糊 | 引入显示器稳定指纹 `DisplayRef`；单扩展只暴露不透明扩展槽 `ext`，不反向依赖 Hub 结构 | 

## 三、底层值对象与统一规则模型

### 1. 纯几何 `Rect`、运行态 `LayoutRect` 与显示器指纹 `DisplayRef`

```
// Rect 仅用于配置持久化，不含任何运行态字段
type Rect struct {
    Left   int `json:"left"`
    Top    int `json:"top"`
    Width  int `json:"width"`
    Height int `json:"height"`
}

// LayoutRect 为布局引擎计算输出，供预览图与扩展执行层消费
type LayoutRect struct {
    Rect
    Overflowed bool `json:"overflowed,omitempty"`
}

// DisplayRef 替代易变的数组下标 DisplayIndex，抵抗外接屏插拔与休眠唤醒
type DisplayRef struct {
    Primary       bool   `json:"primary,omitempty"`
    Label         string `json:"label,omitempty"`
    Width         int    `json:"width,omitempty"`
    Height        int    `json:"height,omitempty"`
    FallbackIndex int    `json:"fallbackIndex"`
}

```

**显示器匹配优先级**：

1. 若 `Primary == true`，优先命中当前主屏；

2. 否则按 `Label` + 逻辑分辨率 `(Width, Height)` 精确匹配；

3. 仍未命中则按 `FallbackIndex` 兜底（越界回退主屏），并在 `ZoneProjection.DisplayMissing` 中标记提示 UI。

### 2. 嵌套子结构体 `ZoneAnchor`、`ZoneStrategy` 与 `ZoneRule`

```
type ZoneAnchor struct {
    Type        string             `json:"type"` // "monitorArea" | "fixedRect" | "followActive"
    MonitorArea *MonitorAreaAnchor `json:"monitorArea,omitempty"`
    FixedRect   *Rect              `json:"fixedRect,omitempty"`
}

type MonitorAreaAnchor struct {
    Display    DisplayRef `json:"display"`
    AreaPreset string     `json:"areaPreset"` // "full" | "leftHalf" | "rightHalf"
}

type ZoneStrategy struct {
    Type    string           `json:"type"` // "tile" | "grid" | "cascade" | "stack" | "freeform"
    Tile    *TileStrategy    `json:"tile,omitempty"`
    Grid    *GridStrategy    `json:"grid,omitempty"`
    Cascade *CascadeStrategy `json:"cascade,omitempty"`
    // stack / freeform 无专属参数，上述指针均为 nil
}

type TileStrategy struct {
    Gap            int    `json:"gap"`
    WrapMode       string `json:"wrapMode"`                 // "anchor" | "screenLeft"
    Width          int    `json:"width,omitempty"`          // 与 Anchor 解耦，提升鸭子类型合区命中率
    Height         int    `json:"height,omitempty"`
    MaxPerRow      int    `json:"maxPerRow,omitempty"`      // 每行上限（0 表示按屏宽自动换行）
    BreakByProfile bool   `json:"breakByProfile,omitempty"` // 切换 Profile 时强制另起一行
}

type GridStrategy struct {
    Cols int `json:"cols"`
    Rows int `json:"rows"`
    Gap  int `json:"gap"`
}

type CascadeStrategy struct {
    OffsetX int `json:"offsetX"`
    OffsetY int `json:"offsetY"`
}

type ZoneRule struct {
    Name     string       `json:"name,omitempty"` // 显式命名；严格区分空名与具名
    Anchor   ZoneAnchor   `json:"anchor"`
    Strategy ZoneStrategy `json:"strategy"`
}

```

### 3. `StrategySpec` 接口与 `fixedRect + grid` 门槛放宽

Go 后端使用统一策略接口收口散落的 `switch` 分支：

```
type StrategySpec interface {
    Type() string
    Normalize() StrategySpec
    CanonicalString() string
    ComputePositions(ctx LayoutContext, units []WindowUnit) []LayoutRect
}

```

* **`grid` 策略纯顺序流**：直接调用 `ComputeGridPositions(gridContainer, cols, rows, len(units), gap, winBorderComp)`，彻底删除 `ComputeGridPositionsForUnits` 固定格占座逻辑。

* **放宽 `fixedRect + grid` 容器门槛**：将旧版 `startRect.Width >= 400 && startRect.Height >= 300` 调整为 `startRect.Width >= 200 && startRect.Height >= 150`（与最小窗口尺寸对齐），使单行扁条形子网格（例如 `1920 × 208` 的 `4×1` 网格）可以显式生效，不再静默退回满屏。

## 四、核心配置层：单扩展 = Hub 严格真子集

### 1. 统一 `Workspace v3`（持久化于各扩展 `chrome.storage.local`）

```
type TabSlot struct {
    ID   string `json:"id"`
    Name string `json:"name"`
    URL  string `json:"url"`
}

// Carrier 统一单窗与窗口组：len(Tabs)==1 为单窗，len(Tabs)>1 为多标签窗口组
type Carrier struct {
    ID       string         `json:"id"`       // 统一 ID，移除 "ind-" / "grp-" 前缀
    Name     string         `json:"name"`
    Selected bool           `json:"selected"` // 统一 bool，移除 *bool 三态指针
    Tabs     []TabSlot      `json:"tabs"`
    Ext      map[string]any `json:"ext,omitempty"` // 不透明扩展槽，单扩展核心引擎只透传不解析
}

type Preset struct {
    ID          string    `json:"id"`
    Name        string    `json:"name"`
    DefaultRule ZoneRule  `json:"defaultRule"` // 单扩展与 Hub 共用同一套 ZoneRule
    Carriers    []Carrier `json:"carriers"`
}

type ExtensionOptions struct {
    WinBorderComp      bool `json:"winBorderComp"`
    ReuseBlankAnchor   bool `json:"reuseBlankAnchor"`
    MinimizeUnselected bool `json:"minimizeUnselected"`
}

type Workspace struct {
    Version        int              `json:"version"` // 3
    ActivePresetID string           `json:"activePresetId"`
    Presets        []Preset         `json:"presets"`
    URLTemplates   []URLTemplate    `json:"urlTemplates"`
    Options        ExtensionOptions `json:"options"`
}

```

### 2. Hub 编排扩展元数据（挂载于 `carrier.Ext["hub"]`）

```
type HubCarrierMeta struct {
    Rule         *ZoneRule `json:"rule,omitempty"`         // 为 nil 时直接继承 Preset.DefaultRule
    Rank         string    `json:"rank"`                   // Fractional Indexing 稠密排序键（Base62）
    FreeformRect *Rect     `json:"freeformRect,omitempty"` // 仅 freeform 策略有效
}

// 账号级轻量元数据（替代旧版包含 placements 的 HubMeta）
type HubProfileMeta struct {
    Alias string `json:"alias"`
}

```

### 3. Fractional Indexing（分数索引）排序规范

* `Rank` 采用 Base62 字典序字符串（字符集 `0-9A-Za-z`），替代整数 `ZoneOrder`。

* **单点写入**：拖拽某窗口到相邻两项 `prevRank` 与 `nextRank` 之间时，仅计算 `midpoint(prevRank, nextRank)` 并更新**被拖动窗口所属的 1 个 Profile**，不再全区广播重写。

* **确定性全序**：区内所有窗口严格按四元组 `(hasRankDesc, Rank, ProfileUID, CarrierID)` 排序，彻底消除 `100000+` 魔法数字与并发合区冲突。

## 五、鸭子类型实时聚散与排版区记忆机制

### 1. 严格等价类与 $O(N)$ 分桶

* **8px 量化规范化**：`NormalizeZoneRule` 对 `fixedRect` 的 `Left / Top / Width / Height` 统一量化到 8px 网格（`round(v / 8) * 8`），将容差比对转为规范形式精确相等。

* **命名不混并**：`ZoneRule.Name` 参与规范化字符串生成，空名仅与空名合并，具名仅与同名合并，彻底恢复数学等价关系的自反性、对称性与传递性。

* **哈希分桶**：`CanonicalZoneKey(rule)` 对规范化字符串取 SHA256 前 16 位 hex，作为唯一 `ZoneKey`。分桶退化为 `map[ZoneKey][]WindowUnit` 的 $O(N)$ 聚合，彻底移除预排序防漂移和 `usedKeys` 加 `-2` 后缀补丁。

### 2. 「实时鸭子匹配」与「本地记忆」的生命周期

Hub 保持零盘缓存，不持久化“排版区表”。**记忆存在扩展端（记的是每个窗口的规则值，而非区 ID），聚散算在 Hub 端（每次状态变更实时重算）**：

| 场景时刻 | 是否写入 `carrier.ext.hub` | Hub 实时投影表现 | 
| ----- | ----- | ----- | 
| **首次连上 Hub（仅预览或一键排版，未改区）** | 不写入 | 读取 `Preset.DefaultRule`，按 `CanonicalZoneKey` 实时聚散 | 
| **在 Hub 内改区规则 / 合并区 / 拖窗换区 / 调序** | 写入受影响窗口的 `ext.hub.rule` 与 `ext.hub.rank` | 下次重开 Hub 时，各扩展上报记住的 `ext.hub.rule`，鸭子匹配实时聚回同一区 | 
| **手动把 B 区规则改成与 A 区完全一致** | 更新 B 区窗口的 `ext.hub.rule` | 生效规则相同，立刻实时自动合入同一区 | 
| **点击「恢复跟随默认规则」** | 清空 `ext.hub.rule` | 立刻回归 `Preset.DefaultRule` 重新参与鸭子匹配 | 

### 3. 单扩展与 Hub 双模式联动收益

* **单开防重叠 + Hub 统一排兼得**：多账号单开时在各自 `Preset.DefaultRule` 设置错开起点（互不重叠）；进 Hub 一键合并后仅写入 `ext.hub.rule`，不改写 `DefaultRule`。不开 Hub 时单扩展照常互不重叠，开 Hub 时自动聚入统一大区。

* **多 Preset 瞬切隔离**：`DefaultRule` 与 `carrier.ext.hub` 均归属各自 `Preset`，切换 `ActivePresetID` 时分区结构自动切换，互不污染。

* **跨号复制与迁移可控**：仅同步网址模板时剥离 `ext.hub`；整机迁移或克隆多区布局时原样保留 `ext.hub`。

## 六、统一 Layout IR（视图同构）

Coordinator 一次性产出完整的布局中间表示，中间卡片列表（`#1..#N`）、右侧迷你预览图与扩展执行指令全部直接消费同一份 `ZoneProjection`：

```
type WindowUnit struct {
    ID           string     `json:"id"` // profileUid + "::" + carrierId
    ProfileUID   string     `json:"profileUid"`
    ProfileAlias string     `json:"profileAlias"`
    ProfileColor string     `json:"profileColor"`
    CarrierID    string     `json:"carrierId"`
    Title        string     `json:"title"`
    Sub          string     `json:"sub"`
    TabCount     int        `json:"tabCount"`
    Bound        bool       `json:"bound"`
    Selected     bool       `json:"selected"`
    Rank         string     `json:"rank"`
    ZoneKey      string     `json:"zoneKey"`    // 规范化哈希键，或 "none"
    TargetRect   LayoutRect `json:"targetRect"` // 统一计算写入 IR
}

type ZoneProjection struct {
    ZoneKey        string       `json:"zoneKey"`
    Rule           ZoneRule     `json:"rule"`
    DisplayName    string       `json:"displayName"`
    DisplayIndex   int          `json:"displayIndex"`
    DisplayMissing bool         `json:"displayMissing,omitempty"`
    WorkArea       Rect         `json:"workArea"`
    Units          []WindowUnit `json:"units"` // 严格按 Rank 全序排列，第 i 项即第 i 格
    OverflowCount  int          `json:"overflowCount"`
}

```

## 七、相似区几何检测与一键批量合并

针对“多账号单开时各自设了错开起点、首次进 Hub 后希望一次收编为同一区”的高频场景，在投影层增加**只读建议器** `DetectMergeableZoneGroups([]ZoneProjection) []MergeSuggestion`，绝不自动修改用户数据：

### 1. 三步检测算法

1. **特征提取**：遍历非空、非草稿且未设置不同显式区名的 `tile` 区，提取 `DisplayIndex`、单窗尺寸 `(W, H)`（取首个 `TargetRect`）、`Gap` 及首尾窗口坐标 `(FirstLeft, FirstTop)` / `(LastLeft, LastTop)`。

2. **同屏尺寸聚类**：按 `DisplayIndex` 分组后，使用并查集（或复用 `infer.go` 的 `clusterBySize` 思路）将 `|W1 - W2| <= 16px` 且 `|H1 - H2| <= 16px` 的区聚为一簇；成员数 `>= 2` 即生成一条 `MergeSuggestion`。

3. **自动推荐合并模式**：将簇内各区按 `(FirstTop, FirstLeft)` 排序，计算步长 `stepX` / `stepY`，检查相邻区 `A → B` 的衔接关系：

   * 若 `B` 位于 `A` 下一行（`B.FirstTop - A.LastTop ≈ stepY`）且 `A` 行尾右侧仍有空余空间（`A.LastLeft + stepX + W <= rightLimit`），默认推荐 **「按账号换行（`BreakByProfile: true`）」**；

   * 若 `B` 紧接 `A` 末尾右侧或 `A` 已排满整行，默认推荐 **「连续平铺（`BreakByProfile: false`）」**。

### 2. 一键合并执行动作

用户确认后，取簇内最左上角第 1 个区的规则作为基准（叠加所选 `BreakByProfile`），按阅读序为所有参与窗口生成递增的 `Rank`，批量写入各自的 `carrier.ext.hub.rule` 与 `carrier.ext.hub.rank`，**完全不触碰任何单扩展的 `Preset.DefaultRule`**。

## 八、v2 → v3 删除清单与两阶段实施路线图

### 需彻底删除的旧概念与补丁

* 扩展与模型层：`IndependentSlots` / `Groups` 双分支、`"ind-"` / `"grp-"` 前缀、`Slot.Selected *bool`、`OrderPriority`、`Preset.AnchorMode`、`LockedAnchorBounds`、`HUB_META.placements`。

* Hub 计算与写入层：`inheritRuleForProfile()`、`ComputeGridPositionsForUnits()`、`shouldCompactGridOrders()`、`usedKeys` 冲突后缀补丁、预排序防漂移逻辑。

### 推荐两阶段落地顺序

| 阶段 | 范围 | 核心交付物 | 验收标准 | 
| ----- | ----- | ----- | ----- | 
| **阶段一：Go 后端规则与投影收敛** | `hub/internal/model`、`coordinator`、`main.go` | 纯顺序流、放宽 `fixedRect+grid` 至 `200×150`、8px 量化 $O(N)$ 分桶、`StrategySpec` 嵌套子结构、`DisplayRef`、Fractional Indexing、`DetectMergeableZoneGroups` | `go test ./...` 全部通过；新增单行子网格、传递性分桶、多屏指纹回退与相似区检测单测 | 
| **阶段二：全端 Workspace v3 统一** | `extension/`（`layout-core.js` / `layout-engine.js` / `sidepanel.*` / `hub-bridge.js`）+ `hub/frontend/` | 统一 `Carriers[]` + `DefaultRule` + `carrier.ext.hub`；侧边栏合并为统一窗口列表；Hub 上线相似区一键合并提示条与「恢复跟随默认规则」入口 | `node --test tests/*.mjs` 与 `go test ./...` 全绿；验证冷启动多账号预览、一键拉起排版、单开防重叠与 Hub 合并双模式互不干扰 | 
