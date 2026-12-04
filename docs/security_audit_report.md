# Chrome Window Tiler 安全审核报告

- **审核日期**：2026-12-02
- **审核对象**：`chrome-window-tiler`（Chrome MV3 扩展 + Go 本地桌面总控 Hub）
- **审核范围**：全量 30 个源码文件（约 23,247 行），涵盖扩展后台、桥接认证、布局引擎、Popup/Sidepanel UI、Go Hub Relay/Store/Coordinator/Backup/Diagnostics、Hub 前端静态资源、依赖清单（`package.json`、`hub/go.mod`、`hub/go.sum`）、`.gitignore` 及全量测试套件。
- **验证环境**：Go 1.27.4、Node v22.14.0、`govulncheck@v1.10.0`

## 1. 项目概况与验证结果

### 1.1 技术栈与依赖规模

| 组件 | 语言 / 运行时 | 框架与核心库 | 依赖规模 |
| :--- | :--- | :--- | :--- |
| Chrome 扩展（`extension/`） | JavaScript（原生 ESM，MV3） | 无第三方前端框架 | `package.json` 0 第三方依赖（仅 Node 内置测试运行器） |
| 本地桌面总控（`hub/`） | Go `1.27.4` | [egoist/mygo](https://github.com/egoist/mygo) `v0.10.0`、`golang.org/x/net/websocket` | 2 个直接依赖 + 2 个关键间接依赖 |
| Hub 前端（`hub/frontend/`） | 原生 HTML / CSS / JS | 无第三方框架，内建严格 CSP | 与扩展共享 `url-batch.js`（字节一致校验） |

### 1.2 修复后构建与测试结果

| 检查项 | 执行命令 | 结果 |
| :--- | :--- | :--- |
| 共享脚本同步校验 | `npm run sync:shared` | 通过（`extension/core/url-batch.js` 与 `hub/frontend/url-batch.js` 字节一致） |
| JS 单元测试（含新增安全回归测试） | `npm test`（Node v22.14.0） | **62 / 62 通过** |
| Go 静态检查 | `go vet ./...` | 通过（0 告警） |
| Go 单元测试与竞态检测 | `go test -race ./...` | **5 / 5 包通过** |
| Windows 跨平台编译验证 | `GOOS=windows GOARCH=amd64 go build` | 通过 |
| Go 漏洞扫描 | `govulncheck ./...` | **0 已知漏洞**（覆盖全部 5 个模块及 Go 1.27.4 标准库） |

## 2. 问题汇总表

| 编号 | 类别 | 严重级别 | 位置 | 状态 |
| :--- | :--- | :--- | :--- | :--- |
| SEC-01 | 代码 | Medium | `hub/internal/relay/relay.go:970-1030`、`hub/internal/store/tokens.go:76-86` | 已修复 |
| SEC-02 | 代码 | Medium | `extension/core/url-batch.js:6`、`hub/frontend/url-batch.js:6` | 已修复 |
| SEC-03 | 代码 | Low | `hub/internal/relay/relay.go:1232-1234`、`hub/profiles.go:194` | 已修复 |
| SEC-04 | 代码 | Low | `hub/internal/relay/relay.go:730-753` | 已修复 |
| SEC-05 | 代码 | Low | `extension/core/layout-core.js:651-653` | 已修复 |
| SEC-06 | 代码 | Low | `extension/core/url-batch.js:6` | 开发者确认保持现状 |
| SEC-07 | 代码 | Low | `extension/manifest.json:6`、`hub/main.go:31` | 开发者确认保持现状 |
| SEC-08 | 依赖 | Low | `hub/go.mod`（`github.com/ebitengine/purego v0.11.1`） | 建议关注 |

## 3. 依赖漏洞核查

本地执行 `govulncheck -show verbose ./...` 并与 Go Vulnerability Database、NVD 及上游 Release 记录交叉核对，未发现 Critical / High / Medium 级别的已知漏洞，亦未发现已停止维护或疑似仿冒的依赖包。

| 依赖项 | 依赖类型 | 当前版本 | 漏洞与维护状态 |
| :--- | :--- | :--- | :--- |
| Go Toolchain | 运行时 | `1.27.4` | 2026-11-10 发布的最新补丁版（见 [Go Release History](https://go.dev/doc/devel/release)），`govulncheck` 无漏洞 |
| [github.com/egoist/mygo](https://github.com/egoist/mygo) | Go 直接依赖 | `v0.10.0` | 最新版本，持续活跃维护，无已知 CVE |
| `golang.org/x/net` | Go 直接依赖 | `v0.63.0` | 最新版本，已高于 [CVE-2026-78659](https://nvd.nist.gov/vuln/detail/CVE-2026-78659) / [GO-2026-6603](https://pkg.go.dev/vuln/GO-2026-6603) 的修复版本 `v0.60.0`，无已知漏洞 |
| `golang.org/x/text` | Go 间接依赖 | `v0.44.0` | 最新版本，已高于 [CVE-2026-56852](https://www.sentinelone.com/vulnerability-database/cve-2026-56852/)（`v0.39.0` 修复）与 [CVE-2026-56851](https://radar.offseq.com/threat/cve-2026-56851-cwe-787-out-of-bounds-write-in-golangorgxtext-golangorgxtextsecureprecis-f502e8e4fee5038c)（`v0.41.0` 修复），无已知漏洞 |
| [github.com/ebitengine/purego](https://github.com/ebitengine/purego/releases) | Go 间接依赖 | `v0.11.1` | 无已知 CVE；上游已有补丁版 `v0.11.3`（稳定性修复，SEC-08），可随后续 `mygo` 升级同步更新 |
| Node / npm 依赖 | JS / 测试 | 无 | `package.json` 零第三方依赖 |

## 4. 已修复的代码安全问题详述

### SEC-01（Medium）：未认证 `pair_request` 缺乏频次限制与配对凭据存储无上限

- **位置**：`hub/internal/relay/relay.go:970-1030`、`hub/internal/store/tokens.go:76-86`
- **风险说明**：单条未认证 WebSocket 连接对 `auth` 尝试已有 `maxAuthAttempts = 5` 限制，但对 `pair_request` 未设次数上限；同时 `TokenStore.Set` 未限制持久化的配对凭据总数。
- **利用条件**：具备允许 `Origin` 的异常或恶意客户端在未认证状态下循环发送 `pair_request`，可触发高频 `s.notifyChanged()` 刷屏 Hub UI；若此时用户开启了「开放 5 分钟」配对窗口，单条连接即可通过不断变换 `profileUid` 无限签发 Token 并反复覆写 `hub-paired-tokens.json`，造成磁盘与内存膨胀。
- **修复改动**：
  1. 在 `hub/internal/relay/relay.go` 新增 `maxPairRequests = 5`，单条未认证连接超过上限即主动关闭连接。
  2. 在 `hub/internal/store/tokens.go` 新增 `MaxPairedTokens = 256` 容量上限，阻止无限制新增 UID 凭据（已有 UID 的重配与轮换不受影响）。
  3. 在 `hub/internal/relay/relay_test.go`（`TestRelayPairRequestRateLimitAndSecurityHeaders`）与 `hub/internal/store/store_test.go`（`TestTokenStoreEnforcesMaxPairedTokensCap`）新增回归测试。

### SEC-02（Medium）：`file:///` 严格模式正则存在 Windows UNC/SMB 路径绕过

- **位置**：`extension/core/url-batch.js:6`、`hub/frontend/url-batch.js:6`
- **风险说明**：`ALLOWED_STRICT_SCHEME_RE` 原本用于放行本地文件并拦截远程 SMB 共享（如 `file://10.0.0.1/share/secret.txt`），但形如 `file:////10.0.0.1/share`（4 斜杠）或 `file:///\\10.0.0.1\share` 的路径仍可命中 `file:///`。
- **利用条件**：用户在 Windows 环境下导入外部配置或批量粘贴恶意 URL 时，Chromium 可能将其解析为 UNC 网络路径，触发非预期 SMB 连接及 NTLM 凭据泄露风险。
- **修复改动**：
  1. 将 `ALLOWED_STRICT_SCHEME_RE` 中本地文件匹配收紧为 `file:\/\/\/[^/\\]` 与 `file:\/\/localhost\/[^/\\]`。
  2. 运行 `npm run sync:shared` 同步 `hub/frontend/url-batch.js`，并在 `tests/layout-engine.test.mjs` 新增 3 组绕过回归用例。

### SEC-03（Low）：认证后快照与重命名路径缺少 `Alias` 清洗与长度限制

- **位置**：`hub/internal/relay/relay.go:1232-1234`、`hub/profiles.go:194`
- **风险说明**：`pair_request` 已通过 `sanitizeAlias` 剔除 ASCII 控制字符并截断至 64 runes，但认证后的 `applySnapshotToProfile` 与 `RenameProfile` 仅调用 `strings.TrimSpace`，允许含换行/控制字符或超长字符串写入 `Alias`。
- **利用条件**：异常或被篡改的扩展快照传入含控制字符或超长的 `hubMeta.alias`，可能导致日志注入、UI 展示异常或导出文件名超长。
- **修复改动**：在 `applySnapshotToProfile` 统一调用 `sanitizeAlias`，并在 `hub/profiles.go` 新增同口径的 `sanitizeProfileAlias` 保护 `RenameProfile`。

### SEC-04（Low）：本地 HTTP 接口缺少基础安全响应头

- **位置**：`hub/internal/relay/relay.go:730-753`
- **风险说明**：`/api/health` 与 `/api/actions/show-window` 未显式下发 `X-Content-Type-Options: nosniff` 与 `Cache-Control: no-store`。
- **修复改动**：在 `withCORS` 中间件统一注入这两个安全响应头，并在 `relay_test.go` 补充断言验证。

### SEC-05（Low）：导入工作区 JSON 时 `carrier.ext` 未过滤原型污染相关键名

- **位置**：`extension/core/layout-core.js:651-653`
- **风险说明**：`validateAndNormalizeWorkspaceImport` 使用 `JSON.parse(JSON.stringify(c.ext))` 保留了导入 JSON 中可能存在的自有 `__proto__`、`constructor`、`prototype` 键；若后续代码对 `ext` 执行深度合并，可能引发原型污染风险。
- **修复改动**：新增 `sanitizePlainObject` 递归剔除 `__proto__`、`constructor`、`prototype` 键并限制递归深度（16 层），并在 `tests/layout-engine.test.mjs` 补充回归测试。

## 5. 开发者确认保持现状的项目

- **SEC-06（默认严格模式放行本地 `file:///` 与 `chrome-extension://`）**：位置 `extension/core/url-batch.js:6`。已通过 SEC-02 阻断 UNC/SMB 绕过，按开发者要求保留对本地文件与扩展页面的默认支持，不移入 `allowExtendedUrlSchemes`。
- **SEC-07（仓库内固定扩展公钥 `key` 与静态 `Origin` 白名单）**：位置 `extension/manifest.json:6`、`hub/main.go:31`。`manifest.json` 中的 `key` 为公开 RSA 公钥（非私钥），用于固定未打包扩展 ID；按开发者要求保持现状（仅需在未来公开发布到 Chrome Web Store 前移除 `key` 并更新 `defaultExtensionOrigin`）。

## 6. 密钥与凭据泄露排查

- **硬编码密钥扫描**：全量排查代码、配置、测试与文档，**未发现硬编码的 API Key、密码、私钥、证书、数据库连接串、云服务 AccessKey 或 Webhook 地址**。
- **误报核实**：
  - `extension/manifest.json:6` 的 `key` 字段为标准 Chrome 扩展 RSA 公钥（SubjectPublicKeyInfo），仓库中不含对应 `.pem` 私钥。
  - `hub/diagnostics_test.go:34` 的 `SUPER_SECRET_TOKEN_999` 为零 URL 脱敏测试专用虚拟夹具。
- **版本控制与凭据持久化**：`.gitignore` 已忽略 `.env`、`.env.*`（保留 `!.env.example`）、`*.pem`、`*.key` 与 `*.exe`。项目无需外部环境变量密钥，配对凭据均在运行时由 `crypto/rand` 生成并以 `0600` 权限落盘于用户配置目录（`hub-paired-tokens.json`），目录权限 `0700`。

## 7. 既有安全亮点与剩余风险建议

### 7.1 项目已具备的良好安全基线
- **认证与防 DNS 重绑定**：本地监听严格绑定 `127.0.0.1:17890`，强制 `isAllowedLoopbackHost` 校验、非空扩展 `Origin` 白名单、双向 HMAC-SHA256 挑战应答与恒定时间比较（`subtle.ConstantTimeCompare`）。
- **前端与备份安全**：Hub 前端配置严格 CSP，全量 `innerHTML` 均为静态常量；ZIP 导入完全在内存中解析并限制单文件 4MB / 总解压体积 32MB / 条目数 256，且导入时强制重置 `allowExtendedUrlSchemes = false`；诊断导出严格零 URL。

### 7.2 剩余风险与后续建议
- **本机同用户信任边界**：`/api/health` 为未认证探活接口（仅返回 `ok`、`onlineCount`、`displaySource`），且同一操作系统用户下的其他本地进程可读取 `0600` 权限的 `hub-paired-tokens.json` 或伪造 `Origin` 头。建议仅在受信任的个人终端运行 Hub，并避免在不可信环境下长期开启「开放 5 分钟」配对窗口。
- **CI 自动化安全门禁**：当前仓库未配置 CI 工作流；后续接入 GitHub Actions 时建议将第三方 Action 按完整 commit SHA 固定版本，并自动执行 `npm test`、`go vet ./...`、`go test -race ./...` 与 `govulncheck ./...`。
