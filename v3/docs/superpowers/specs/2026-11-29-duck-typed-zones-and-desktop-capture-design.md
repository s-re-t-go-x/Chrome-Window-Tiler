# 鸭子类型无 ID 排版区与按号桌面布局捕获设计方案

**日期**：2026-11-29  
**更新方式**：破坏性更新（不保留旧版 Hub `Zones`、`zoneId` 及 `"none"` 兼容迁移；各扩展 `WORKSPACE` 网址清单与单扩展独立设置完整保留）  
**范围**：`hub/`（Go 后端与嵌入式前端）+ `extension/hub-bridge.js`（薄桥接层）  
**不变范围**：单扩展核心排版引擎（`extension/layout-core.js`、`extension/layout-engine.js`）与单扩展 UI（`popup.*`、`sidepanel.*`）保持独立，不做功能改动。

---

## 1. 背景与目标（Intent & Why）

目前用户经常先在各个 Chrome Profile 中单独使用扩展排版（例如为不同号分别从屏幕第一行、第二行锁定固定起点进行接龙平铺），然后再打开 Hub 总控台。在现行设计下存在三个痛点：

1. **认知与现状割裂**：Hub 仅从 `hub-settings.json` 读取全局 `Zones` 渲染右侧小地图，标题为「只读布局预览」，容易让人误以为显示的是当前桌面实况，而实际上无法把各号已经排好的桌面位置吸纳进 Hub。
2. **全局持久化 `Zones` 带来的管理包袱**：Hub 把 `Zones` 列表存在本地磁盘、扩展仅存 `zoneId` 引用。一旦引入桌面捕获，覆盖全局 `Zones` 会冲掉原有配置并导致离线 Profile 的旧 `zoneId` 失效；改成追加则会不断堆积无用的僵尸空区。
3. **`selected` 与 `"none"` 双重状态重叠**：`WORKSPACE` 中的 `selected` 与 `HUB_META.placements` 中的 `zoneId: "none"` 同时表达“是否参与排版”，存在状态冲突隐患。

本次改造的核心目标：

1. **鸭子类型无 ID 排版区**：取消 Hub 磁盘持久化 `Zones` 与 `zoneId`，将每个窗口所属的区规则快照（`ZoneRule`）存放在各扩展自己的 `HUB_META` 中；Hub 在线时按规则长相（含合理容差）自动聚合成区。修改某个在线区的规则仅更新当前在线区内的窗口，不强迫离线 Profile 跟进。
2. **按号独立捕获 + 全局规则自动合区 + 手动「合并到…」**：通过 Hub 显式触发「从桌面捕获布局」，按 Profile 各自独立反推出 `stack / cascade / tile / grid / freeform` 区规则并写回各在线 Profile 的 `HUB_META`（绝不改动各扩展网址清单与单扩展独立配置）。捕获完成后，Hub 按规则等价自动合区；规则不同的区可通过「合并到…」手动合并。
3. **自由坐标绑定窗口（`freeform`）**：同一号内尺寸或位置不规整的手摆散窗在各窗口自身的 `CarrierPlacement.FreeformRect` 中保存相对工作区偏移快照，与「不参与排版」明确区分，取消勾选或重新勾选其他窗口不影响其余自由窗口坐标，且随时可切换其他策略覆盖重排。
4. **消除冗余重叠**：以 `WORKSPACE.selected` 作为“是否参与排版”的唯一真相源；移除 `HUB_META` 中 `zoneId` 与 `"none"` 状态，移出时保留原区规则与自由坐标以便重新勾选后恢复原位（注：作为单向兼容旧设计的变化，在 Hub 移入「不参与排版」或删除区会同步取消单扩展内的对应窗口勾选，并在 UI 明确提示）。

---

## 2. 非目标与反目标（Non-Goals & Anti-Goals）

### 非目标（Non-Goals）
- 不保留旧版 `hub-settings.json` 的 `Zones` 列表与扩展旧 `zoneId` / `"none"` 的兼容迁移逻辑，旧 Hub 分区配置从头建立。
- 不在单扩展内增加 `grid / cascade / stack / freeform` 策略或多区管理，单扩展保持轻量单区 `tile` 模型。
- 不在打开 Hub 或扩展上线时自动反推当前桌面布局（所有桌面布局捕获必须手动显式触发）。
- 不在 Hub 磁盘持久化“0 窗口的空区模板”（新建空区仅在当前会话内存中作为草稿存在）。
- 不在 Hub 捕获桌面布局时修改各扩展的网址清单（`independentSlots / groups`）或单扩展自己的 `lockedAnchorBounds / gap / wrapMode`。
- 不在右侧预览区实现“目标预览 / 当前桌面实况”双模式切换，但将卡片标题由「只读布局预览」改为「目标排版预览」，明确传达预览语义。

### 反目标（Anti-Goals）
- **绝不波及离线 Profile**：捕获桌面布局、改区规则、合并区等操作只作用于当前在线且未暂停的 Profile；原本离线或暂停的号保持自己本地的 `HUB_META` 不变。
- **绝不重复叠加 Windows 边框补偿**：从 Chrome API 读取的实时窗口坐标已包含 Windows 约 7px 的隐形阴影边框；`freeform` 回放或 `fixedRect` 捕获绝不能再次施加 7px 偏移，否则每次排版都会产生坐标漂移。
- **绝不做容易误合并的跨号启发式聚类**：捕获时不同 Profile 各自独立反推，不自动把第一行铺满后的第二行号 2 吸进第一行；规则确实相同时自动聚为一区，规则不同且需要混排时由用户通过「合并到…」主动一键合并。

---

## 3. 方案对比与选型（Approaches）

| 维度 | 方案 A（已选定）：鸭子类型无 ID + 按号捕获 + 窗口级 `freeform` + 一键合区 | 方案 B（备选未选）：保留全局 `Zones` + 按号捕获 | 方案 C（已淘汰）：跨号全局纯坐标聚类 |
|---|---|---|---|
| Zone 存储位置 | `HUB_META` 随窗口存储 `ZoneRule`（含单窗 `FreeformRect`）；Hub 仅存全局桌面开关 | Hub `hub-settings.json` 存 `Zones` 列表；扩展存 `zoneId` | 同 A 或 B |
| 离线号影响 | 零波及；修改在线区或捕获不影响离线号，上线各自按自身规则成区 | 捕获若替换全局区，会冲掉旧区并使离线号 `zoneId` 失效 | 同左 |
| 僵尸空区问题 | 无；区随在线窗口聚散 | 追加会持续堆积空区；覆盖会丢旧区 | — |
| 多号同一行误合风险 | 无；捕获按号独立反推，规则等价自动合区，不同可手动「合并到…」 | 取决于反推方式 | 高；第一行铺满时跨号误吸入极难手动拆回 |
| 代价与取舍 | 不支持离线持久化 0 窗口空区；破坏性升级丢弃旧 Hub 分区历史 | 改动面较小，但无法避开全局区冲突问题 | 算法复杂且容错差 |

**选型结论**：采用 **方案 A**。结合破坏性更新清理掉历史 `Zones` / `zoneId` 包袱后，整套架构无状态、无冗余、边界清晰。

---

## 4. 核心架构与数据模型设计

### 4.1 存储职责边界

1. **Hub 本地设置 `%AppData%\ChromeWindowTilerHub\hub-settings.json`（升级至 `Version: 3`）**
   - 仅持久化 `GlobalDesktopSettings`（`winBorderComp`、`minimizeUnselected`）。
   - 不再保存 `Zones` 数组，彻底保持“零 Profile、零区模板缓存”。
2. **扩展 `STORAGE_KEYS.WORKSPACE`**
   - 单扩展自有资产：预设方案、独立窗口/窗口组网址、`selected`（是否参与排版）、单扩展 `anchorMode / lockedAnchorBounds / options`。
   - **`selected` 是窗口是否参与排版的唯一真相源**。Hub 仅在以下明确场景写入 `WORKSPACE`：用户主动在抽屉编辑网址/方案、从抽屉捕获当前窗口内容、将窗口移入/拖出「不参与排版」、或删除有窗口的区（包括从单扩展锚点内存继承且尚未显式写回 `HUB_META` 的区）。其中后两类“改写参与状态”操作不再整份覆盖 `WORKSPACE`，而是通过 `selectionPatch` 局部补丁仅改写目标 `carrierKey` 的 `selected` 字段；因此也会同步改变单扩展中该窗口的勾选状态，在任意一端重新勾选均可恢复其保留在 `HUB_META` 中的原区规则与 `FreeformRect`。
3. **扩展 `STORAGE_KEYS.HUB_META`**
   - Hub 寄放的编排元数据：`alias` 与 `placements: map[carrierKey]CarrierPlacement`。
   - 捕获桌面布局、改区规则、拖拽排序、区级合并均只通过 `placementsPatch` 局部补丁改写相关在线 Profile 的 `HUB_META.placements`（保留最新 `alias` 及未涉及窗口配置），不触碰 `WORKSPACE` 的网址清单与单扩展锚点设置（`AssignUnitZone` / `ReorderZoneUnits` 若同时涉及激活 `selected`，则在同一 `SAVE_PROFILE_STATE` 指令中原子下发 `selectionPatch` + `placementsPatch`）。

### 4.2 核心 Go 数据结构（`hub/internal/model/model.go`）

```go
// ZoneRule 描述一个排版区的全部“长相”属性（不含持久化 ID）
type ZoneRule struct {
    Name     string       `json:"name"`
    Anchor   ZoneAnchor   `json:"anchor"`
    Strategy ZoneStrategy `json:"strategy"`
}

type ZoneStrategy struct {
    Type       string `json:"type"`                 // "tile" | "grid" | "cascade" | "stack" | "freeform"
    Gap        int    `json:"gap"`                  // tile / grid 间距
    WrapMode   string `json:"wrapMode"`             // "anchor" | "screenLeft" (tile)
    Cols       int    `json:"cols"`                 // grid 列数
    Rows       int    `json:"rows"`                 // grid 行数
    OffsetX    int    `json:"offsetX"`              // cascade X 步进
    OffsetY    int    `json:"offsetY"`              // cascade Y 步进
    TileWidth  int    `json:"tileWidth,omitempty"`  // monitorArea+tile 时的单窗宽
    TileHeight int    `json:"tileHeight,omitempty"` // monitorArea+tile 时的单窗高
}

type CarrierPlacement struct {
    Zone         *ZoneRule `json:"zone,omitempty"`         // 窗口所属区规则（无 ID）
    ZoneOrder    int       `json:"zoneOrder"`              // 区内排序序号
    FreeformRect *Rect     `json:"freeformRect,omitempty"` // 仅 freeform 窗口使用：相对所属显示器工作区的偏移与尺寸
}

// ZoneMutationResult 供改区规则/合区等可能改变派生 zoneKey 的接口返回最新定位键
type ZoneMutationResult struct {
    State         HubStateView `json:"state"`
    ActiveZoneKey string       `json:"activeZoneKey"`
}
```

- **`FreeformRect` 绑定到窗口本身**：每个 `freeform` 窗口各自把自己的 `Rect{Left, Top, Width, Height}` 存放在自己的 `CarrierPlacement.FreeformRect` 中（同时在投影模型 `WindowUnit` 上携带 `FreeformRect *Rect` 供布局计算与预览使用）。其中 `Left`、`Top` 为**相对该区所属显示器工作区左上角 `(workArea.Left, workArea.Top)` 的偏移量**，`Width`、`Height` 为 Chrome 窗口原始像素尺寸（含 Windows 边框）。
- **运行时 `LayoutZone`**：`HubStateView.ZoneProjections[i].Zone` 继续沿用 `LayoutZone` 供前端渲染与交互，但其 `ID` 为**运行时派生键**（基于规范化后的代表规则及区名计算出的稳定短键，如 `dz-<16位hex>`；内存草稿区使用 `draft-<seq>`），仅在 Hub 视图和当前会话 IPC 中使用，不写回磁盘或 `HUB_META`。同时 `LayoutZone` 新增只读视图字段 `DisplayName`（当 `Name == ""` 时填充自动生成展示名，前端展示用 `DisplayName || Name`，而规则面板输入框仍绑定真实 `Name`，避免打开面板修改其他参数时把自动展示名固化成显式区名）。会引发 `zoneKey` 变化的区级接口（`UpdateZoneRule`、`MergeZoneInto`）统一返回 `ZoneMutationResult`，供前端将规则面板锚定到新键。
- **`HubSettings`（v3）**：仅包含 `Version`（`3`）与 `Global`。读取旧文件时忽略已废弃的 `Zones` 字段，保存时只写出 `Version: 3` 与 `Global`。

### 4.3 初始上线解析与单向继承（无旧版区迁移）

对于每个未暂停在线 Profile 激活方案中的窗口单元（`carrierKey`），按以下优先级解析归属（位于 `hub/internal/coordinator/coordinator.go`）：

1. 若 `WORKSPACE` 中该窗口 `selected == false`：直接归入「不参与排版」（`ZoneID: "none"`, `Selected: false`）。此时**保留** `HUB_META` 中已存的 `pl.Zone` 与 `pl.FreeformRect`，以便用户在单扩展重新勾选时能自动回到原来的区与原自由坐标位置。
2. 若 `pl.Zone != nil`：执行规则归一化后作为该窗口的 `ZoneRule`。
3. **首次进 Hub 或无 `pl.Zone` 时的单向继承（含旧版未带 `pl.Zone` 的扩展）**：
   - 若扩展当前激活方案 `preset.AnchorMode == "lockedBounds"` 且 `IsValidBounds(preset.LockedAnchorBounds)`：推导为 `ZoneRule{ Name: "", Anchor: { Type: "fixedRect", FixedRect: *preset.LockedAnchorBounds }, Strategy: { Type: "tile", Gap: ws.Options.Gap, WrapMode: ws.Options.WrapMode } }`；
   - 否则（单扩展默认 `followActive` 模式）：推导为 `ZoneRule{ Name: "", Anchor: { Type: "followActive" }, Strategy: { Type: "tile", Gap: ws.Options.Gap, WrapMode: ws.Options.WrapMode } }`；
   - 继承出的窗口默认 `ZoneOrder` 遵循单扩展 `ws.Options.OrderPriority`（`groupsFirst` / `independentFirst`）及列表顺序分段递增（`100000 + pIdx*1000 + idx`），不主动写回扩展，直到用户通过捕获、改规则、拖拽或合区操作写入 `HUB_META`。

### 4.4 内存草稿区（`draftZones`）

- 点击顶栏 **「+ 新建排版区」** 时，在 Hub 进程内存中创建一条 `draftZone`（自动赋予唯一非空名 `新建区 N` 并避开当前已有在线区等价规则的候选默认模板，保证拖入窗口后不会瞬间与既有区合并弹回）。
- 一旦有任意在线窗口被拖入或分配进该草稿区，该窗口的 `HUB_META` 会写入该草稿区的 `ZoneRule`，Hub 随即从 `draftZones` 中移除该草稿。
- 若关闭 Hub 时草稿区仍为 0 窗口，自然丢弃，不留空区垃圾。

---

## 5. 鸭子类型等价聚合规则

### 5.1 规则归一化（按类型裁剪无效字段）

在比对与生成派生键前，对 `ZoneRule` 执行 `NormalizeZoneRule(r)`，只保留当前类型真正生效的字段，避免无效残留字段干扰等价判定：
- `Name` 执行 `strings.TrimSpace`。
- `freeform` 策略强制约束 `Anchor.Type = "monitorArea"`（仅保留 `DisplayIndex`，将 `AreaPreset` 归为 `"full"`，`FixedRect` 归零值，`Gap / WrapMode / Cols / Rows / OffsetX / OffsetY / TileWidth / TileHeight` 全部归零）。
- `monitorArea` 只保留 `DisplayIndex`、`AreaPreset`（`FixedRect` 归零值）；`followActive` 归零 `DisplayIndex / AreaPreset / FixedRect`；`fixedRect` 归零 `DisplayIndex / AreaPreset`。
- 非 `tile` 策略归零 `WrapMode / TileWidth / TileHeight`；非 `grid` 策略归零 `Cols / Rows`；非 `cascade` 策略归零 `OffsetX / OffsetY`。`Gap` 仅对 `grid` 和 `tile` 保留。

### 5.2 等价判定 `ZoneRulesEquivalent(a, b ZoneRule) bool`

对归一化后的 `a` 和 `b`，全部满足以下条件即视为“同一个区”：

1. **名称规则**：
   - `na = strings.TrimSpace(a.Name)`，`nb = strings.TrimSpace(b.Name)`；
   - 若 `na != ""` 且 `nb != ""` 且 `na != nb` → **不等价**（允许用户通过显式命名刻意区分两个同参数区）；
   - 若至少一方为空 → 忽略名称差异（聚合时优先继承非空名称）。
2. **Anchor 等价**：`a.Anchor.Type == b.Anchor.Type`，且：
   - `monitorArea`：`DisplayIndex == DisplayIndex` 且 `AreaPreset == AreaPreset`（`freeform` 仅比 `DisplayIndex`）；
   - `followActive`：始终等价；
   - `fixedRect`：`Left, Top, Width, Height` 各自绝对差值均 `<= 8`（像素容差，吸收人工微调或不同窗口边框微小误差）。
3. **Strategy 等价**：`a.Strategy.Type == b.Strategy.Type`，且：
   - `grid`：`Cols, Rows, Gap` 完全一致；
   - `tile`：`Gap, WrapMode` 一致；且当 `Anchor.Type == "monitorArea"` 时，额外要求 `TileWidth, TileHeight` 差值均 `<= 8`；
   - `cascade`：`OffsetX, OffsetY` 完全一致；
   - `stack`：始终等价；
   - `freeform`：始终等价（同显示器下的 `freeform` 区规则本身相同，各窗口的自由坐标随窗口自身 `FreeformRect` 携带，不参与区等价对比）。

### 5.3 确定性聚类、命名、代表规则收敛与派生键

1. **确定性排序后聚桶（不依赖 `ConnectedAt`）**：
   - 为避免 `±8px` 容差不满足传递性（如 `0 / 8 / 16px`）导致不同上线顺序分出不同的桶，聚桶前先对所有在线且 `!Paused` 的已选窗口单元按**纯规则规范序**稳定排序：
     `Anchor.Type` → `DisplayIndex` → `AreaPreset` → `FixedRect (Top, Left, Width, Height)` → `Strategy.Type` → 策略参数（`Cols, Rows, Gap, WrapMode, TileWidth, TileHeight, OffsetX, OffsetY`）→ 归一化 `Name` → `ProfileUID` → `CarrierKey`。
   - 按此确定性顺序遍历窗口，与已有桶的代表规则依次执行 `ZoneRulesEquivalent`：
     - 命中第一个等价桶：加入该桶；若桶当前代表名称为空而新窗口名称非空，补全桶名称。
     - 未命中：新建一个桶，以该窗口的规则作为代表规则。
   - 同一批规则无论 Profile 按什么顺序重连，每次聚合结果 100% 确定一致。
2. **未命名区的默认显示名**：若一个桶聚合完成后 `Name` 仍为空，由 Hub 在视图层生成可读展示名填入 `LayoutZone.DisplayName`（例如 `屏1 固定平铺`、`屏1 网格 3×2`、`屏1 自由坐标`），`Name` 保持 `""` 不强行回写进扩展。
3. **区排序与区内窗口排序**：
   - 桶间按：目标显示器 `DisplayIndex` 升序 → 锚点视觉坐标 `Top` 升序 → `Left` 升序 → `Name` 升序 → **代表规则规范序列化串字典序**（对于不同代表规则严格全序，无循环依赖）；内存草稿区排在末尾。
   - 桶内窗口按 **`ZoneOrder` 升序 → `ProfileUID` 升序 → `CarrierKey` 升序**（等价于 `Unit.ID` 升序）稳定排列；**严禁使用每次重连都会变化的 `ConnectedAt`**，确保“自动合区后的区内顺序”与“同一批窗口在任意重连顺序下的布局结果”100% 确定一致。
   - **网格固定格位语义（`grid`）**：当 `Strategy.Type == "grid"` 时，执行排版与预览采用固定格位分配（`ComputeGridPositionsForUnits`）：若窗口的 `ZoneOrder` 落在 `[0, cols*rows)` 且对应格位尚未被占用，则直接固定落入第 `ZoneOrder` 格；冲突、重复或越界（如继承默认 `100000`）的窗口按有序列表依次填入剩余空格位；超出 `cols*rows` 容量的窗口按 `+28px` 阶梯溢出。由此保证部分号离线或未打开时，其余仍在线的号依然稳居自己捕获的网格格位（如第 2 行第 3–5 格），不会整体左移串格。`tile / cascade / stack` 则继续按排序后顺序依次排布。
4. **运行时派生键 `zoneKey`（必须包含归一化后的 `Name`）**：
   - 将桶的代表规则（**含归一化后的 `Name`**、全部有效 `Anchor` 与 `Strategy` 字段）做确定性规范序列化，计算 **SHA-256 截断 64 位（16 位小写 hex）** 生成 `dz-<16位hex>`；
   - 先按第 3 条完成桶的全局确定性排序后，再依次分配 `zoneKey`（若极小概率发生哈希碰撞，按排序顺序追加 `-2` 等后缀消歧，排序本身不依赖 `zoneKey`，彻底避免循环定义）。
   - 草稿区继续使用 `draft-<seq>`。
5. **代表规则收敛语义**：
   - 每个桶的代表规则固定取规范序首位成员的归一化规则（再补全非空名称）；因此当有新 Profile 上线并带入一个“起点略小几像素但仍在 `±8px` 容差内”的窗口时，代表规则与 `zoneKey` 可能发生平移或变化。
   - 当用户在 Hub 执行任何写区操作（`UpdateZoneRule`、`MergeZoneInto`、`ReorderZoneUnits`）时，Hub 会将该区当前统一后的规范代表规则通过 `placementsPatch` 写回区内所有在线且 `!Paused` 窗口，使 `±8px` 容差漂移收敛为完全一致的规则。

---

## 6. `freeform` 策略执行规则

`ComputeFreeformPositions(workArea Rect, units []model.WindowUnit, winBorderComp bool) []Rect`（位于 `hub/internal/coordinator/coordinator.go`）：

1. **绑定到窗口的原位还原与目标显示器安全钳制**（`unit.FreeformRect != nil`）：
   - 按窗口自身的 `r := *unit.FreeformRect` 计算基准目标矩形：
     - 原始还原：`rawLeft = workArea.Left + r.Left`、`rawTop = workArea.Top + r.Top`、`rawW = max(200, r.Width)`、`rawH = max(150, r.Height)`；
     - 为防止跨显示器切换到更小分辨率屏幕后窗口超出边界丢失，仅以目标 `workArea` 加上边框容差作为**安全钳制范围**（`winBorderComp` 为 true 时 `edgeTolX = 7, edgeTolY = 7, compX = 14, compY = 7`，否则全为 `0`）：
       - `Width = min(rawW, workArea.Width + compX)`
       - `Height = min(rawH, workArea.Height + compY)`
       - `Left = clamp(rawLeft, workArea.Left - edgeTolX, workArea.Left + workArea.Width + edgeTolX - Width)`
       - `Top = clamp(rawTop, workArea.Top, workArea.Top + workArea.Height + edgeTolY - Height)`
     - `Overflowed = false`。
   - **严禁对 `r.Left / r.Top / r.Width / r.Height` 叠加 `winBorderComp` 的 `+14 / +7 / -7` 偏移**：同一显示器上合法坐标（含贴左缘 `-7px` 窗口）不会触发钳制，保证“捕获什么坐标就原样还原什么坐标”。
   - 取消勾选某个 `freeform` 窗口 B 后，其余窗口 C、A 各自仍使用自己的 `FreeformRect`，位置纹丝不动；重新勾选 B 时，B 自动恢复到自己原有的 `FreeformRect` 位置。
2. **新拖入且尚未记录坐标的窗口溢出落位**（`unit.FreeformRect == nil`）：
   - 若用户手动把一个“不参与排版”窗口（尚无 `FreeformRect`）拖入/分配进已有的 `freeform` 区，以该区最后一个有坐标窗口的绝对矩形为起点（若整个区都没有记录过 `FreeformRect`，则取工作区左上角 `640×520`），按每步 `(+28, +28)` 像素在 `workArea` 边界内做阶梯叠放（复用 `ComputeCascadePositions` 的步进边界钳制逻辑），并标记 `Overflowed = true`。（注：从其他已有计划坐标的排版区拖入或合并入 `freeform` 区时，优先继承其当前计划矩形快照，见 §8.2。）
3. **跨显示器平移**：
   - 由于 `FreeformRect` 存的是相对 `workArea` 的偏移，用户在规则面板将 `freeform` 区的显示器从「显示器 1」改选为「显示器 2」时，区内所有窗口坐标会自动平移到目标显示器工作区对应相对位置，并经第 1 条安全钳制保证不会飞出较小显示器的可视边界。
4. **覆盖重排**：
   - 当用户在规则面板将 `freeform` 区的策略切换为 `grid / tile / cascade / stack` 时，Hub 按新策略参数重写该区窗口的 `HUB_META` 并清空这些窗口的 `FreeformRect`，下次执行排版即按新规则覆盖桌面位置。

---

## 7. 桥接层抓坐标协议与按号反推算法

### 7.1 扩展桥接层指令 `CAPTURE_DESKTOP_BOUNDS`（`extension/hub-bridge.js`）

仅在用户于 Hub 点击「从桌面捕获布局」时由 Hub 按需下发，**不附着在日常 `report` / `focus` 心跳中**，避免窗口拖动触发高频无效同步。

返回结构：

```json
{
  "activePresetId": "preset-default",
  "carriers": [
    {
      "carrierKey": "ind-slot-1",
      "selected": true,
      "bound": true,
      "windowState": "normal",
      "windowId": 102,
      "bounds": { "left": -7, "top": 0, "width": 654, "height": 520 }
    }
  ],
  "unboundWindowCount": 1
}
```

提取逻辑：
1. 读取本地 `WORKSPACE` 与 `BINDINGS`，定位当前激活方案 `activePreset` 并记下 `activePresetId`。
2. 调用 `chrome.windows.getAll({ populate: true, windowTypes: ['normal'] })`，建立 `tabId -> window` 映射。
3. 依次遍历 `independentSlots`（`ind-<slot.id>`）和 `groups`（`grp-<grp.id>`, `slots.length > 0`）：
   - 对该载体的 `slots` 顺序查找第一个存在存活 `tabId` 映射的 `win`；
   - 若找到：`bound = true`，`windowState = win.state || 'normal'`（`normal | minimized | maximized | fullscreen`），`windowId = win.id`，`bounds` 直接取 Chrome 返回的原始坐标四舍五入值 `{ left: Math.round(win.left), top: Math.round(win.top), width: Math.round(win.width), height: Math.round(win.height) }`（**不在桥接层强制钳制为 `200×150`**，将合法性过滤交由 Hub 侧 `IsValidBounds` 统一把关）；
   - 若未找到：`bound = false`，`windowState = ''`。
   - `selected` 取自 `WORKSPACE` 中对应 slot/group 的选中状态。
4. 记录所有被已绑定 `carrierKey` 命中的 `windowId` 集合 `boundWinIds`；统计所有 `win.state !== 'minimized'` 且不在 `boundWinIds` 中的普通窗口数量作为 `unboundWindowCount`。

### 7.2 Hub 按号桌面几何反推算法（`hub/internal/coordinator/infer.go`）

**核心原则**：捕获时按 Profile 各自独立反推；捕获后全局按 `ZoneRulesEquivalent` 自动合区；规则不同的区可由用户手动「合并到…」。

**统一容差常量定义**（集中定义于 `coordinator` 包，禁止在函数内散落魔法数字）：

| 常量名 | 值 | 作用域与设计理由 |
|---|---|---|
| `zoneEquivTolPx` | `8` | 跨 Profile 鸭子类型等价判定容差（`fixedRect` / `TileWidth` / `TileHeight`）：足够吸收手动微调和边框微差，同时避免误合并刻意错开的位置 |
| `sizeClusterTolPx` | `12` | 同显示器内窗口尺寸聚类容差：允许整数取整及轻微边框差异，将同一排版器排出的同尺寸窗口归入同一候选桶 |
| `rowGroupTolPx` | `16` | 视觉阅读序同行归并及同列/同行邻居搜索容差 |
| `inferMatchTolPx` | `16` | 实际排版器逐窗全量 4 分量验算容差：略大于 `8px` 以容忍工作区取整、任务栏微调与多步累积的整数舍入误差 |

入口：`InferProfileLayout(profile model.LiveProfile, captured CaptureBoundsPayload, displays []model.DisplayInfo, winBorderComp bool, existingOnlineRules []model.ZoneRule) InferProfileResult`

> 其中 `existingOnlineRules` 为本次捕获开始前由当前在线非暂停区按确定性规范序提取的非 `freeform` 规则快照（仅只读传入），保证并发按号反推时各号顺序无关且结果 100% 确定。

1. **过滤与窗口状态处理**：
   - 仅保留满足 `selected && bound && windowState != "minimized" && windowState != "fullscreen" && IsValidBounds(&bounds)` 的载体参与几何反推。
   - **未打开（`!bound`）、最小化（`minimized`）与全屏（`fullscreen`）窗口**：跳过桌面坐标采样与几何反推，统一交由第 5 步收尾规则决定其最终归属（单区时收编，多区时保持原 `HUB_META` 不变）。
   - **最大化（`maximized`）窗口**：Windows 上 Chrome 最大化窗口会上报超出工作区的伪坐标（约 `(-8, -8, W+16, H+16)`），若直接按原始坐标反推会变成超大的 `fixedRect` 散窗。因此，先将 `windowState == "maximized"` 载体的采样 `bounds` 归一化为所属显示器全工作区标准矩形 `{ Left: wa.Left - edgeTolX, Top: wa.Top, Width: wa.Width + compX, Height: wa.Height + compY }`（`winBorderComp` 为 true 时 `edgeTolX=7, compX=14, compY=7`，否则为 `0`），再参与后续反推（并记录 `isNormalizedMaximized = true` 标记，在单窗或整桶均匹配全工作区时直接映射为 `monitorArea(displayIndex, "full") + stack`）。注：Hub 回放时扩展 `setWindowBounds` 会先将最大化窗口恢复为 `normal` 再设该覆盖工作区坐标，视觉效果一致且无标题栏越界裁剪。
   - 若该 Profile 没有符合条件的几何反推载体：直接返回“无变化”，不修改其 `HUB_META`（避免误改仅有最小化/未打开窗口的号）。
   - 调用 `FindDisplayForBounds(bounds, displays)` 将每个载体归属到具体 `displayIndex`，按 `displayIndex` 分桶各自独立反推（避免跨屏混成一个区）。

2. **同显示器内尺寸聚类**：
   - 在每个显示器内，按“视觉阅读序”（行内 `Top` 差 `<= rowGroupTolPx` 视为同一行，同行按 `Left` 升序，跨行按 `Top` 升序）先排序。
   - 将尺寸相近（`abs(w1 - w2) <= sizeClusterTolPx && abs(h1 - h2) <= sizeClusterTolPx`）的载体聚成同尺寸候选桶，保持各桶内原有的视觉阅读序。

3. **统一实际排版器验算反推（同尺寸桶）**：
   按以下优先级依次生成候选规则，**全部调用 Hub 实际排版算法逐窗验算** `Left`、`Top`、`Width`、`Height` 4 个分量与真实窗口的绝对差值是否**全部 `<= inferMatchTolPx`（16px）**。任何一个窗口、任何一个分量超差，即判定该候选未命中；全部候选均未命中则落入散窗流程。

   - **⓪ 已有规则优先验算（适用于 `m >= 1`，解决参数抖动与多号共享网格部分占格问题）**：
     - 候选列表按固定确定性顺序构造：
       1. 该 Profile 自身在 `HUB_META` 中对该显示器原有且非 `freeform` / 非 `followActive` 的规则（去重）；
       2. 捕获前快照 `existingOnlineRules` 中属于当前 `displayIndex` 的 `grid` 规则（按规范序去重）。
     - 逐一用实际排版器验算当前桶的 `m` 个窗口（其中 `grid` 规则调用 `ComputeGridPositions(area, cols, rows, cols*rows, gap, winBorderComp)` 生成**全部 `cols * rows` 个格位**，允许 `m` 个窗口一一对应到任意不重复格位；其余策略生成对应前项或全量位置逐一匹配）。
     - 若全部 `m` 个窗口均在 `<= 16px` 内无重不漏命中，则**直接原样复用该规则**（保留其 `Name` 与精确的 `Gap / Cols / Rows / OffsetX / OffsetY`），且若为 `grid` 则按命中的**网格格位序号 `cellIndex`（`0 .. cols*rows-1`）赋为 `ZoneOrder`**，否则按命中顺序赋 `ZoneOrder`。
     - 若未命中任何已有规则且 `m == 1`，直接转入第 4 步；若 `m >= 2`，继续按 ① → ④ 盲猜反推：

   - **① `stack`（同位叠放）**：
     - 若桶内窗口均贴合当前显示器全工作区（含归一化后的 `maximized` 窗口）：优先构造 `ZoneRule{ Anchor: monitorArea(displayIndex, "full"), Strategy: stack }`，用 `ResolveZoneRects` 验算全部 `m` 窗均 `<= 16px`；
     - 否则构造 `ZoneRule{ Anchor: fixedRect(首窗), Strategy: stack }`，调用 `ComputeStackPositions(首窗, m)`，校验全部 `m` 个窗口与预测矩形 4 分量差值均 `<= 16px`。
   - **② `cascade`（阶梯叠放）**：
     - 将窗口按 `Left + Top` 升序排列后，计算相邻窗口平均步进 `avgDx`、`avgDy`（限定候选区间 `8 <= avgDx <= 120`、`8 <= avgDy <= 120`）；
     - 优先用默认步进 `(28, 28)` 调用 `ComputeCascadePositions` 验算，通过则优先采用 `(28, 28)`；否则使用 `(round(avgDx), round(avgDy))` 验算。校验全部 `m` 个窗口（非溢出）与预测矩形的 `Left / Top / Width / Height` 差值均 `<= 16px`。
   - **③ `grid`（显示器区域网格，支持仅占网格部分行/列）**：
     - 分别在 `areaPreset` 候选集 `["full", "leftHalf", "rightHalf"]` 中检测：
       - 从桶内同行相邻左右窗口估算 `estGapX`、或同列相邻上下窗口估算 `estGapY`（无相邻对时取 `0`，钳制在 `[-20, 60]`；若 `abs(estGap) <= 4` 则归正为 `0`）。构造候选 `gapList = [0]`（若 `estGap != 0` 再追加 `estGap`），**优先尝试 `gap = 0`** 以消除取整 ±1px 抖动导致的“有缝/无缝”割裂；
       - 根据区域尺寸与窗口可见尺寸（`visW = avgW - compX`，`visH = avgH - compY`）反推总列数与总行数：`cols = clamp(round((area.Width + gap) / (visW + gap)), 1, 12)`，`rows = clamp(round((area.Height + gap) / (visH + gap)), 1, 12)`；要求 `cols*rows >= m` 且 `cols*rows >= 2`；
       - 调用 `ComputeGridPositions(sliceMonitorArea(wa, areaPreset), cols, rows, cols*rows, gap, winBorderComp)` 生成**全量 `cols * rows` 个网格格位**；
       - 为当前 `m` 个实际窗口在全量格位中寻找一一对应（二分匹配/贪心最近格位，禁止多窗共享同一格位），要求全部 `m` 个窗口与对应格位 `Left / Top / Width / Height` 4 分量差值均 `<= 16px`；
       - 命中后生成 `ZoneRule{ Anchor: monitorArea(displayIndex, areaPreset), Strategy: grid(cols, rows, gap) }`，并将每个窗口的 **`ZoneOrder` 设为所命中的网格格位序号 `cellIndex`**（例如仅占 `3×2` 网格第二行的号 2 会获得 `ZoneOrder = 3, 4, 5`，与占第一行 `0, 1, 2` 的号 1 自动合区后严格按 `0..5` 还原，不交错乱序）。
   - **④ `tile`（固定起点接龙平铺）**：
     - 以视觉首窗 `first` 作为 `startRect`。
     - 估算 `gap`：
       - 先找同行（`abs(win.Top - first.Top) <= rowGroupTolPx`）最邻近右侧窗口 `next`，得 `stepX = next.Left - first.Left`，`estGap = stepX - first.Width + compX`（`winBorderComp` 为 true 时 `compX = 14`，否则 `0`）；
       - 若无同行右侧窗口、但有同列下方窗口 `below`（`abs(below.Left - first.Left) <= rowGroupTolPx`），得 `stepY = below.Top - first.Top`，`estGap = stepY - first.Height + compY`（`compY = 7` 或 `0`）；
       - 否则 `estGap = 0`，钳制在 `[-20, 60]`；若 `abs(estGap) <= 4` 则归正为 `0`。构造候选 `gapList = [0]`（若 `estGap != 0` 再追加 `estGap`），优先尝试 `gap = 0`。
     - 对每个 `(gap, wrapMode)` 组合（`wrapMode` 依次尝试 `"anchor"` 和 `"screenLeft"`）调用 `ComputeAlignedPositions(startRect, m, workArea, gap, winBorderComp, wrapMode)`；若所有 `m` 个实际窗口都能与预测矩形在 `Left / Top / Width / Height` 4 分量均 `<= 16px` 内无重不漏匹配，则命中并按预测序赋 `ZoneOrder`。

4. **散窗兜底（未命中规律的桶 + 未命中已有网格的 `m == 1` 单窗桶）**：
   - 将同显示器内所有未归入上述规律区的载体合并为散窗列表（按视觉阅读序排列）：
   - 若散窗数 `== 1`：
     - 若该窗为全工作区窗口（包括归一化后的 `maximized` 窗口）：生成 `ZoneRule{ Anchor: monitorArea(displayIndex, "full"), Strategy: stack }`（`FreeformRect = nil`），使多号各自只有一个最大化窗口时也能自动聚合进同一个全屏叠放区；
     - 否则：生成 `ZoneRule{ Anchor: fixedRect(该窗), Strategy: tile(Gap: 0, WrapMode: "anchor") }`（`FreeformRect = nil`），后续拖入第 2 窗可直接向右接龙。
   - 若散窗数 `>= 2`：归入 `ZoneRule{ Anchor: monitorArea(displayIndex, "full"), Strategy: freeform }`；并为每个散窗在其自己的 `CarrierPlacement` 中写入 `FreeformRect: &Rect{ Left: win.Left - wa.Left, Top: win.Top - wa.Top, Width: win.Width, Height: win.Height }`，按视觉阅读序赋 `ZoneOrder = 0, 1, ...`。

5. **收尾处理“已勾选但未参与几何反推（未打开 / 最小化 / 全屏）”的载体**：
   - **情况 1**：本次该 Profile 恰好反推出 **1 个** 区 → 将该 Profile 所有 `selected == true` 但未参与几何反推的载体（含未打开、最小化、全屏），统一改写为该区的 `ZoneRule`（`FreeformRect = nil`；若该区是 `freeform`，这些未参与几何反推的窗口下次执行走溢出落位），`ZoneOrder` 紧接在该区当前最大 `ZoneOrder + 1` 之后，避免额外残留旧区。
   - **情况 2**：本次该 Profile 反推出 **2 个及以上** 区 → 这些未参与几何反推的载体保持各自原有的 `HUB_META` 规则与 `FreeformRect` 不变。

6. **合并同一物理窗的重合槽位**：
   - 若两个独立槽位当前被用户拖进了同一个 Chrome 物理窗，两者读取到相同的 `bounds`：在 `stack` 或 `freeform` 里都能合法存下；之后在 Hub 点「排版」时引擎会自动将它们拆回各自独立窗口按区规则排好。

---

## 8. 桥接局部写回、区级操作与 Hub 前端交互

### 8.1 桥接层局部写回与并发校验（`extension/hub-bridge.js`）

扩展 `SAVE_PROFILE_STATE` 指令支持以下可选字段，防止捕获或批量写回期间覆盖用户在单扩展里的并发编辑：

- `expectedActivePresetId`（可选）：若传入，扩展先校验本地当前 `WORKSPACE.activePresetId === expectedActivePresetId`；若期间用户已在扩展切换了方案，拒绝本次写回并返回明确错误（Hub 捕获或写回流程跳过该 Profile 并向用户提示），避免把旧方案的捕获或编排结果写到新方案上。
- `placementsPatch`（可选）：传入 `{ [carrierKey]: CarrierPlacement }` 的局部映射。扩展读取存储中**最新的** `HUB_META`，保留其最新 `alias` 及本次未涉及的其他 `carrierKey` 项，仅替换或写入 `placementsPatch` 中包含的键。
- `selectionPatch`（可选）：传入 `{ [carrierKey]: boolean }` 的局部映射（例如 `{ "ind-slot-1": false, "grp-g1": true }`）。扩展读取存储中**最新的** `WORKSPACE`，定位当前激活方案 `activePreset`，仅更新命中的 `independentSlots` / `groups` 的 `selected` 布尔字段，**绝不覆盖**网址、名称、其他方案或单扩展锚点配置。
- **单次原子落盘**：当同时传入 `selectionPatch` 与 `placementsPatch`（如 `AssignUnitZone` 或 `ReorderZoneUnits` 从「不参与排版」拖入排版区）时，扩展在读取最新存储并完成校验后，将更新后的 `WORKSPACE` 与 `HUB_META` 放进**同一次 `chrome.storage.local.set(updates)` 调用**中原子提交，避免仅写回一半。
- `CaptureDesktopLayout`、`UpdateZoneRule`、`MergeZoneInto`、`DeleteZone`、`AssignUnitZone`、`ReorderZoneUnits` 均只使用 `placementsPatch` / `selectionPatch` 局部补丁，不再整份覆写 `WORKSPACE`；且针对当前激活方案载体的写回均携带 `expectedActivePresetId` 校验。

### 8.2 `HubService` 后端接口调整（`hub/main.go`）

| 方法 | 行为说明 |
|---|---|
| `CaptureDesktopLayout() (model.GlobalActionResult, error)` | 在采集前先从当前在线非暂停区提取只读规则快照 `existingOnlineRules`；向所有在线且 `!Paused` Profile 并发下发 `CAPTURE_DESKTOP_BOUNDS`，按号调用 `InferProfileLayout` 并并发通过 `SAVE_PROFILE_STATE`（携带 `expectedActivePresetId` + `placementsPatch`，不传 `workspace`）仅局部写回相关窗口的 `HUB_META`，刷新本地镜像并广播最新 `HubStateView`。汇总返回捕获号数、窗口数、忽略的未在方案中临时窗口数，以及因方案切换被跳过的 Profile（如有）。 |
| `CreateDraftZone() model.HubStateView` | 在 Hub 内存中新建一个带唯一非空默认名且不与既有在线区冲突的草稿区并广播状态。 |
| `ReorderProfiles(profileUIDs []string) (model.HubStateView, error)` | 更新内存中的左侧 Profile 展示顺序，并同步将所有包含 `>= 2` 个不同 Profile 的非草稿排版区按最新 Profile 顺序重排其 `ZoneOrder`（保持各号自身窗口的相对顺序不变，单号独占区不改写），通过 `placementsPatch` 写回相关在线 Profile 后广播视图。 |
| `UpdateZoneRule(zoneKey string, rule model.ZoneRule) (model.ZoneMutationResult, error)` | **过期键校验**：若当前快照中已不存在 `zoneKey`，先广播最新视图并返回明确错误（`"目标排版区已变化，请刷新后重试"`）。**拦截非法切入**：`freeform` 仅能由 `CaptureDesktopLayout` 产生；若目标区当前不是 `freeform`（含草稿区），而请求把 `rule.Strategy.Type` 设为 `"freeform"`，直接返回错误拒绝。若目标区当前已是 `freeform` 且请求保持 `freeform`（例如改区名或切换目标显示器 `DisplayIndex`），允许更新并保留各窗口自身的 `FreeformRect`；若从 `freeform` 切走为其他策略，则更新规则同时将涉及窗口的 `FreeformRect` 置为 `nil`。通过 `placementsPatch` 将统一后的规范规则写回该区内所有在线且 `!Paused` 窗口的 `HUB_META`（收敛任何 `±8px` 漂移）；广播视图并返回 `ZoneMutationResult{ State, ActiveZoneKey }`（携带重算后的最新 `zoneKey`）。 |
| `MergeZoneInto(sourceZoneKey, targetZoneKey string) (model.ZoneMutationResult, error)` | 校验源区与目标区均存在（支持目标是草稿区或在线区；若任一已不存在则广播最新视图并返回错误）。将源区内所有窗口改写为目标区统一规则，`ZoneOrder` 接续在目标区当前末尾序号之后：**若目标区为 `freeform`**，对源窗口中尚无 `FreeformRect` 但当前已有计划 `Rect` 的窗口，将其当前计划矩形按目标显示器 `workArea` 计算相对偏移（并按 §6 第 1 条钳制）后固化为该窗口的 `FreeformRect`（避免普通区窗口并入 `freeform` 后全部退化成 `+28px` 阶梯重叠）；若目标区非 `freeform`，则清空源窗口 `FreeformRect`。通过 `placementsPatch` 并发写回涉及 Profile（如目标为草稿区则消耗掉该草稿），广播视图并返回 `ZoneMutationResult{ State, ActiveZoneKey }`。 |
| `DeleteZone(zoneKey string) (model.HubStateView, error)` | 若为草稿区直接移除；若为在线区（含未显式写回 `HUB_META` 的内存继承区），通过 `selectionPatch` + `expectedActivePresetId` 将区内所有在线窗口的 `WORKSPACE.selected` 置为 `false`（移入「不参与排版」），**保留其 `HUB_META` 中的区规则与 `FreeformRect`**，落盘后广播视图。 |
| `AssignUnitZone(profileUID, carrierKey, targetZoneKey string) (model.HubStateView, error)` | 当 `targetZoneKey == "none"`：仅通过 `selectionPatch`（带 `expectedActivePresetId`）将 `WORKSPACE` 中该载体 `selected` 设为 `false`，保留 `HUB_META.placements[carrierKey]` 中的 `Zone` 与 `FreeformRect`；当 `targetZoneKey` 为某在线区或草稿区：在同一 `SAVE_PROFILE_STATE` 调用中原子下发 `selectionPatch(true)` + `placementsPatch`（写入目标区统一规则与末尾 `ZoneOrder`；若目标为 `freeform` 且该窗口原本处于其他有效排版区且有当前计划 `Rect`，则继承并固化该计划矩形为 `FreeformRect`，若原本来自「不参与排版」且无 `FreeformRect` 则留空走溢出落位；若目标非 `freeform` 则清空 `FreeformRect`；若目标为草稿区则消耗草稿）。 |
| `ReorderZoneUnits(targetZoneKey string, unitIDs []string) (model.HubStateView, error)` | 按 `unitIDs` 顺序通过单次原子 `SAVE_PROFILE_STATE`（`placementsPatch` + 必要的 `selectionPatch(true)`，带 `expectedActivePresetId`）重写涉及在线 Profile 的 `HUB_META`：目标区统一规则 + `ZoneOrder = idx`（原已在 `freeform` 区的窗口保留原 `FreeformRect`；从其他有计划 `Rect` 的排版区拖入 `freeform` 区且尚无 `FreeformRect` 的窗口继承其当前计划 `Rect` 快照；从「不参与排版」拖入且无 `FreeformRect` 则留空走溢出落位）。 |
| `UpdateGlobalSettings(g GlobalDesktopSettings)` | 保留，仅保存全局 2 项桌面开关到 v3 `hub-settings.json`。 |

> **容错约定**：跨 Profile 批量写回中若部分扩展写回失败（如中途断线或捕获期间切换了方案），已完成确认的 Profile 更新保留在本地镜像中，并在错误提示中明确列出失败或被跳过的 Profile 名称。

### 8.3 前端交互与视图变更（`hub/frontend/index.html`, `hub/frontend/app.js`, `hub/frontend/app.css`）

1. **顶栏操作**：
   - 在 `+ 新建排版区` 左侧新增 **「从桌面捕获布局」** 按钮（带 `runBusyAction` 防连点），触发 `CaptureDesktopLayout()` 并 Toast 展示结果。
2. **区标题栏「合并到…」与 `zoneKey` 漂移锚定**：
   - 当总区数（含草稿区）`>= 2` 时，每个区标题栏在 `▶ 排版此区`、`⚙ 规则` 旁显示 **「合并到…」** 按钮/选择器，列出其余可并入的目标区名称；选定后直接调用 `MergeZoneInto`。
   - 调用 `UpdateZoneRule` 或 `MergeZoneInto` 后，用返回值中的 `res.activeZoneKey` 更新 `state.expandedZoneId`（若正在编辑规则面板则保持锚定在重算后的新 `zoneKey` 上，不意外折叠）；若后端返回过期键错误，展示 Toast 提示并收起失效面板。
3. **区规则面板支持 `freeform`（仅由捕获产生，不支持从普通区切入）**：
   - `Strategy` 下拉选项**仅在当前区本身已是 `freeform` 时**渲染 `<option value="freeform">自由坐标 (快照)</option>`，供用户查看当前状态并随时切走为 `grid / tile / cascade / stack` 覆盖重排；普通区及新建草稿区的 `Strategy` 下拉框不提供切入 `freeform` 的入口。
   - 当 `strategy.type === 'freeform'` 时：
     - 空间基准仅保留目标显示器选择（隐藏 `monitorArea / fixedRect / followActive` 切换与 `AreaPreset` 控件，避免语义冲突）；
     - 策略参数区展示只读摘要（如 `已记录 N 个独立窗口坐标 · 切换上方策略可覆盖重排`）；
     - 删除/移出区按钮在任意区均可用（不再强制“至少保留一个排版区”）。
4. **左侧 Profile 拖拽排序**：
   - 当在线 Profile 数 `>= 2` 时，左侧「在线 Profile 汇总」卡片支持手柄拖拽排序，松手后调用 `ReorderProfiles` 同步刷新左栏展示顺序及所有多号共享排版区内的号间顺序。
5. **语义文案修正**：
   - 右栏预览卡片标题由「只读布局预览」改为 **「目标排版预览」**。
   - 「不参与排版」空状态文案、移出按钮提示及删除区确认提示同步说明：**移入「不参与排版」或删除区会同步取消单扩展中的勾选状态，但会保留原区规则与自由坐标以便重新勾选恢复**。

---

## 9. 验证策略与留给实现者的事项

### 9.1 验证策略

1. **Go 单元测试（`go test ./...`）**：
   - **`model` / `store`**：`v3` 设置读取与仅写回 `Global`、`ZoneRule` 按类型裁剪归一化、`zoneKey` 确定性 SHA-256 16 位 hex 派生。
   - **`coordinator`**：
     - 鸭子类型等价聚合：`±8px` 容差聚桶、确定性规范序聚桶（如 `0 / 8 / 16px` 在任意 Profile 连接顺序下结果完全一致）、跨号不同起点不误合并、显式命名区生成不同 `zoneKey`、同 `ZoneOrder` 窗口按 `ProfileUID / CarrierKey` 稳定排序（不依赖 `ConnectedAt`）、`WORKSPACE.selected = false` 时保留原规则与 `FreeformRect`、首次上线单向继承 `lockedAnchorBounds`；
     - `freeform` 布局计算：窗口级 `FreeformRect` 原样还原不加 7px 偏移、取消勾选 B 后 C 稳留原位、重新勾选 B 回到原位、无坐标新窗阶梯溢出、切显示器整体平移及小分辨率目标屏幕安全钳制；
     - `InferProfileLayout` 反推：已有规则优先验算与 `gap=0` 优先归正（消除 ±1px 抖动裂区）、**部分占格网格反推**（例如仅占 `3×2` 网格第 2 行的独立号识别为 `grid(3×2)` 并获得 `ZoneOrder = 3, 4, 5`，与占第 1 行的号自动合区且顺序不交错）、`maximized` 窗口归一化为 `monitorArea(full)+stack`、`stack / cascade / tile` 实际排版器逐窗全量验算（`cascade` 累计偏移超差自动退回 `freeform`）、跳过未打开/`minimized`/`fullscreen` 并由第 5 步按单区收编/多区保留处理、单普通散窗转 `fixedRect+tile`、多异形散窗打包 `freeform` 并写入各自 `FreeformRect`。
   - **`main` / 服务层**：`UpdateZoneRule`（拒绝从普通区切入 `freeform`、允许 `freeform` 改名与切显示器、切走清空 `FreeformRect`、过期 `zoneKey` 拒绝、返回 `ActiveZoneKey` 且统一写回代表规则）、`MergeZoneInto`（普通区并入 `freeform` 继承当前计划 `Rect`、并入非 `freeform` 清空 `FreeformRect`）、`AssignUnitZone` / `DeleteZone` / `ReorderZoneUnits` 下发 `selectionPatch` + `placementsPatch` 与并发写回逻辑。
2. **扩展测试（`node --test tests/*.test.mjs`）**：
   - 验证原有单扩展算法与编排测试全部通过；
   - 补充 `hub-bridge.js` 中 `CAPTURE_DESKTOP_BOUNDS`（含 `activePresetId`、`windowState`、原始未钳制 `bounds`、`unboundWindowCount`）和 `SAVE_PROFILE_STATE`（`expectedActivePresetId` 校验、`selectionPatch` 仅改选中态不覆写网址清单、`placementsPatch` 局部合并保留最新 `alias` 及未修改窗口、单次原子 `chrome.storage.local.set` 提交）的测试。
3. **构建与编译验证**：
   - 运行 `go build` 编译 `hub/tiler-hub.exe`，确认嵌入前端资源和 Go 代码编译通过。
4. **手工端到端验证清单（E2E Checklist）**：
   - **多显示器与混合 DPI**：在主副屏不同缩放比下分别捕获与回放 `grid / tile / freeform`，以及将 `freeform` 区从大分辨率主屏切换至小分辨率副屏确认安全钳制。
   - **特殊窗口状态**：桌面同时存在普通、`maximized`、`minimized`、`fullscreen` 窗口时触发「从桌面捕获布局」，核对最大化窗合入全屏叠放区、最小化/全屏窗在单区/多区下的预期归属。
   - **离线与重连**：先断开某 Profile 并捕获/改区，随后重连该离线 Profile，确认其本地 `HUB_META` 未被修改，且按各自规则独立成区或自然合区。
   - **并发冲突防护**：捕获或批量拖拽写回瞬间在单扩展切换预设方案或新增槽位，确认 `expectedActivePresetId` 拦截跨方案误写且 `selectionPatch` / `placementsPatch` 不丢失扩展新编辑的网址。
   - **`freeform` 全生命周期**：捕获散窗 → 取消勾选窗口 B 观察 C 稳留原位且单扩展勾选同步取消 → 重新勾选 B 恢复原自由坐标 → 切换策略为 `grid` 覆盖重排。

### 9.2 留给实现者的事项

- 运行时派生 `zoneKey` 的规范序列化结构（需覆盖全部规范化有效字段及归一化 `Name`，并确保字段顺序稳定以便计算 SHA-256 截断 16 位 hex）。
- 「合并到…」交互采用原生紧凑 `<select>` 下拉还是点击按钮弹出浮层列表。
- 未显式命名的自动派生区展示名的具体中文拼接格式（如 `屏1 固定平铺`、`屏2 自由坐标`）。
- `CaptureDesktopLayout` 前端提示文案中对单扩展内容捕获及方案切换跳过的提示细节。
