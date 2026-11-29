# Chrome Window Tiler 问题记录与连接诊断

记录日期 2026-11-28（JST）

## 连接不稳定

当前插件与 Hub 之间通过本机 `http://127.0.0.1:17890` 上的 HTTP + SSE 通信：扩展通过 `GET /api/ext/stream` 建立下行长连接接收指令，状态上报与执行回执分别通过 `POST /api/ext/report` 和 `POST /api/ext/ack` 发送；Hub 在内存中将 Profile 存活直接绑定到 SSE 连接生命周期，连接断开即清理并触发前端重绘。 [Relay 路由](../hub/internal/relay/relay.go#L82) · [扩展桥接](../extension/hub-bridge.js#L315)

运行中的 Hub 在采样期间持续响应健康检查，进程 PID 为 `38760`。90 秒内每约 2 秒轮询一次，共 45 次，全部返回 `ok=true`。Profile 在线数在 1 至 5 之间波动，约第 14 秒观察到 1 个，第 51 秒回到 5 个，第 81 秒又降到 2 个。 这说明本次在线数波动期间 Hub 仍在运行。健康接口返回的是内存中的 Profile 记录数，单凭这个计数无法定位某个 Profile 的断线时刻及原因。

### P1 Service Worker 空闲回收是首要嫌疑

MV3 扩展的后台在 Service Worker 中运行。扩展用 `fetch` 读取本地 SSE，Hub 每 20 秒发一行 SSE 注释 `: ping`。客户端读到注释后跳过它，既没有产生 Chrome 扩展事件，也没有调用扩展 API。从生命周期规则和当前实现推断，Chrome 在约 30 秒无活动时可能回收 Worker，随之中断 SSE。Hub 收到断开信号后立即移除 Profile。单次连接的关闭原因缺少日志，本次采样未逐个确认 Worker 回收与 SSE 关闭的对应关系。 [扩展入口](../extension/background.js#L268) · [SSE 客户端](../extension/hub-bridge.js#L315) · [Hub 心跳与清理](../hub/internal/relay/relay.go#L265) · [Chrome Service Worker 生命周期](https://developer.chrome.com/docs/extensions/develop/concepts/service-workers/lifecycle#idle-and-shutdown)

断线后有 3 秒起步、最多 30 秒的定时重连。该定时器依赖 Worker 存活，Worker 停止后会消失。此时恢复依赖下一次浏览器事件或 1 分钟的重连闹钟。Worker 每次初始化又会创建同名闹钟，Chrome 会替换并重新排期。因此空闲期间可能反复出现上线、掉线、等唤醒的循环，打开扩展弹窗或切换窗口等事件又可能改变这一过程。 [扩展退避与闹钟](../extension/hub-bridge.js#L154) · [闹钟初始化](../extension/hub-bridge.js#L428) · [Chrome 定时器迁移](https://developer.chrome.com/docs/extensions/develop/migrate/to-service-workers#convert-timers-to-alarms) · [Chrome Alarms API](https://developer.chrome.com/docs/extensions/reference/api/alarms#method-create)

### P1 扩展可能发起重复连接，旧连接能覆盖新连接状态

初始化、`onStartup`、`onInstalled`、闹钟和弹窗都能触发建连。`connectHubStream` 在 `await getOrCreateProfileUid()` 之前检查 `streamAbort`，在 `await` 之后才登记控制器。前一次调用尚未登记时，后一次调用也可越过检查。对于相同 UID，Hub 会顶掉旧流。旧流的 `finally` 仅对清除控制器做了身份判断，随后仍无条件设 `hubConnected = false`。这可能导致新流仍在收命令，弹窗却显示「正在连接」，平时的状态上报也会被跳过。弹窗仅在打开或切换连接开关时查询状态，已打开的弹窗可能一直显示旧状态。 [扩展建连和清理](../extension/hub-bridge.js#L315) · [状态上报门槛](../extension/hub-bridge.js#L135) · [弹窗状态](../extension/popup.js#L57)

### P1 Hub 的旧连接关闭与命令发送存在竞态

命令发送取得旧连接后释放锁，再向旧通道发送数据。若同 UID 的重连在这段间隔关闭通道，发送可能触发 `send on closed channel`，导致 Hub 进程退出。该路径与空闲时 Profile 数下跌是不同场景。本次采样期间 Hub 进程持续运行。 [命令发送](../hub/internal/relay/relay.go#L159) · [连接替换](../hub/internal/relay/relay.go#L243)

### P1 迟到的状态上报可能让离线 Profile 看起来在线

SSE 清理会移除连接及 Profile 记录，但 `/api/ext/report` 可以独立创建 Profile。断开前发出的上报如果在清理之后处理，Hub 会显示该 Profile 并将其计入在线数，此时发送命令会返回不在线。上报和回执需要绑定当前会话，过期会话的消息应被拒绝。 [SSE 清理](../hub/internal/relay/relay.go#L265) · [状态上报](../hub/internal/relay/relay.go#L302) · [命令回执](../hub/internal/relay/relay.go#L347)

### P2 零宽限期清理与重连空壳注册放大界面跳动

SSE 断开时 Hub 会立即执行 `delete(s.profiles, uid)` 并广播状态，导致前端卡片瞬间消失；重连瞬间 `handleStream` 又先插入默认空白的 `DefaultWorkspace()` 记录并推送一次 UI，随后 `handleReport` 覆盖为真实配置并再次广播。同时每次重连都会递增 `profSeq`，导致未设别名的账号依次从 `号1` 跳为 `号2`、`号3` 且色点跟随变化。 [SSE 注册与清理](../hub/internal/relay/relay.go#L249) · [状态上报覆盖](../hub/internal/relay/relay.go#L302)

### P2 窗口焦点切换触发高频全量上报与界面重绘

每次切换普通 Chrome 窗口都会触发 `chrome.windows.onFocusChanged` 与 `notifyWindowFocused()`，向 Hub 发送完整 `/api/ext/report`。Hub 收到后无条件调用 `s.notifyChanged()` 广播整份 `hub:state` 并触发前端重绘，即使工作区与排版区配置并未发生变化。 [焦点监听](../extension/background.js#L53) · [焦点上报](../extension/hub-bridge.js#L384) · [广播变更](../hub/internal/relay/relay.go#L340)

## 其他已发现问题

### P1 排版此区可能影响同一 Profile 的其他区

Hub 只下发目标区坐标，扩展仍按整个预设处理未命中坐标的条目，可能补开窗口、重新归组或导航标签。开启「最小化未选窗口」时，其他排版区的窗口也可能被最小化。应明确传递单区执行范围，只处理该区的条目。 [Hub 分区执行](../hub/main.go#L355) · [扩展执行](../extension/layout-engine.js#L622)

### P1 Hub 界面可能先于扩展保存显示成功

改名、改链接、切预设和拖拽分区先更新 Hub 内存，再异步下发配置。Hub 忽略命令失败和扩展回执。用户可能看到修改已生效，重连后却回到旧值。UI 应根据扩展持久化回执确认成功，超时和断开时明确反馈。 [下发配置](../hub/main.go#L343) · [工作区编辑](../hub/main.go#L667) · [分区保存](../hub/main.go#L729)

### P2 本地 Relay 缺少客户端与会话校验

Relay 使用回环地址，允许任意来源的 CORS，并接受缺少客户端认证的上报和回执。应校验连接身份，并将上报和命令回执与当前会话关联。 [Relay 路由](../hub/internal/relay/relay.go#L77) · [CORS 配置](../hub/internal/relay/relay.go#L199)

## 修复顺序与验收

1. 优先让建连和断开按会话管理。扩展只允许一次在途建连，只有当前连接可以改连接状态。Hub 安全替换旧连接，断开时结束其待确认命令。拒绝过期上报和回执，用已完成首次上报的当前会话驱动在线状态；按 `profileUid` 稳定分配默认序号与色点（避免重连变号变色）；区分「主动断开」（如弹窗点击断开，发送下线信号立即移除）与「异常抖动」（给予 2–3 秒无感重连宽限期，超时清理，保持零磁盘缓存）；对窗口焦点与状态上报增加变更检测，避免无实质变化时高频广播整份状态。
2. 处理 MV3 空闲生命周期。需要 Hub 在浏览器空闲时仍能即时下发命令，可采用 Chrome 116 起有明确支持的 WebSocket，并每约 20 秒交换一条应用层消息。断线后保留重连退避，闹钟仅在缺失时创建。日志记录连接建立、关闭、重连、首次同步和命令超时，便于区分 Worker 回收、Hub 退出和同时建连。 [Chrome 扩展中的 WebSocket](https://developer.chrome.com/docs/extensions/how-to/web-platform/websockets)
3. 验收时关闭扩展 DevTools，使用真实 Chrome 和多个 Profile，连续空闲至少 5 分钟后从 Hub 执行排版。再覆盖 Hub 重启、浏览器关闭重开、扩展断开再连接、系统睡眠唤醒，以及重连和排版同时发生。验收单区命令对其他区无影响，并确认保存失败会提示。Chrome 官方说明，打开扩展 Service Worker 的 DevTools 会使它保持活跃。 [Chrome 扩展调试说明](https://developer.chrome.com/docs/extensions/get-started/tutorial/service-worker-events#debugging-the-service-worker)

## 后续优化建议

### P1 收紧标签自动匹配

已用 Node 调用现有匹配函数复现两种情况。URL 仅修改大小写时，扩展可能判定链接未变。预设链接为 `?project=A` 时，扩展也可能把同一路径下的 `?project=B` 标签当成目标。建议按 URL 组成部分比较，保留路径、查询参数和片段的差异。仅对明确允许忽略的跟踪参数放宽匹配。 [URL 比较](../extension/layout-core.js#L265) · [自动重新绑定](../extension/layout-core.js#L515) · [URL 比较规范](https://www.rfc-editor.org/rfc/rfc3986#section-6.2.2.1)

### P1 串行执行同一 Profile 的窗口操作

Hub 按钮、全局快捷键和扩展都能发起窗口操作，现有忙碌状态只防止重复点击 Hub 的「全部区一键排版」按钮。同时排版和合窗可能交错修改窗口与标签绑定。建议由扩展执行层统一协调，让同一个 Profile 一次只处理一个会修改窗口或标签的操作，不同 Profile 继续并行。 [Hub 按钮](../hub/frontend/app.js#L1368) · [Hub 快捷键](../hub/main.go#L208) · [扩展命令入口](../extension/background.js#L158)

### P2 按实际结果报告排版

扩展会重试调整窗口位置，但失败时仍可能把目标窗口计入成功数。建议以最后一次读取到的窗口位置核对结果，由 Hub 按 Profile 展示成功数、失败数和失败窗口，便于重试。 [窗口位置校验](../extension/layout-engine.js#L40) · [排版计数](../extension/layout-engine.js#L668)

### P2 提高多屏排版的稳定性

排版区按显示器列表序号定位，拔插外接屏后同一序号可能指向另一块屏。建议保存可重新识别的显示器标识，找不到目标屏时明确提示。「跟随活跃窗」也应在窗口边界变化后更新位置，并在执行前重新读取锚点，避免拖动窗口后沿用旧坐标。 [显示器选择](../hub/internal/coordinator/coordinator.go#L96) · [活跃窗口选择](../hub/internal/coordinator/coordinator.go#L115) · [Chrome 窗口事件](https://developer.chrome.com/docs/extensions/reference/api/windows#event-onBoundsChanged)

### P3 补齐本地备份与迁移

扩展已有工作区 JSON 导出。建议增加按需生成的本地备份，覆盖 Hub 排版区规则、Profile 别名和分区归属。导入时允许重新匹配 Profile 和显示器，方便重装或换机后恢复布局。 [扩展导出](../extension/sidepanel.js#L1196) · [排版区和归属数据](../hub/internal/model/model.go#L113)

