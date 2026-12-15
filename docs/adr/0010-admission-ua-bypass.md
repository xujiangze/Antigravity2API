---
status: accepted
---

# 客户端准入增加标准 Antigravity UA 豁免

2026-12-15 的设计讨论决定，在 [ADR 0008](./0008-independent-client-admission-and-identity-allowlist.md) 确立的独立客户端准入之前，增加一项**默认关闭**的可选例外机制「准入 UA 豁免」：当请求的 `User-Agent` 符合现行标准 Antigravity 官方语言服务格式，且本次提交的原始系统提示不包含任一「豁免触发词」（默认预置 `You are`）时，直接跳过客户端身份白名单判定。请求头可被伪造，因此本机制仍不构成官方来源认证，也不绕过后续提示词清理与五道前置风控关卡。

## Considered Options

- **仅认现行标准 Hub / IDE 格式，而非旧版或宽泛前缀**：严格匹配 `antigravity/hub/<ver> (aidev_client; os_type=<os>; arch=<arch>; cl=<digits>)` 与 `antigravity/ide/<ver> (aidev_client; os_type=<os>; arch=<arch>)`（`os_type` 限 `windows|darwin|linux`，`arch` 限 `amd64|arm64`），只校验版本号与构建号的数字格式而不锁死 `CLIENT_VERSION`。与 `docs/protocol.md` 的官方 UA 定义一致，避免客户端升级失效，同时挡住随意拼接的 `antigravity/...` 前缀。
- **豁免触发词只扫本次原始系统提示，不扫用户消息**：与 ADR 0008 的准入范围一致，只检查 `ClientIdentity`（及 Live 的 `setup.systemInstruction`）。官方无系统提示或纯任务型辅助请求可获豁免，官方主对话（含 `You are Antigravity, ...`）回落身份白名单仍正常放行，伪造标准 UA 且携带第三方 `You are ...` 系统提示的请求回落白名单后被拒绝；不扫用户消息是为了避免日常英文对话高频出现 `you are` 造成误伤。代价是无法拦住伪造标准 UA、清空系统提示并将第三方身份句塞进用户消息的调用。
- **ASCII 边缘整词边界并允许显式清空词表**：触发词忽略大小写、折叠连续空白，并在首尾为 ASCII 字母或数字时要求词边界（避免 `You are` 误伤 `you area`、`you aren't`），非 ASCII 边缘退化为普通包含匹配以兼容中文词。与身份白名单一致，区分「未定制（默认 `["You are"]`）」与「显式清空（`[]`，即所有标准 Antigravity UA 均直接豁免）」。
- **默认关闭**：保持 ADR 0008 的默认严格准入语义，避免升级后在管理员不知情的情况下因可伪造请求头放宽准入；预置 `You are` 触发词，需要时在管理端一键开启即可。
- **开关与触发词同存 `client-identities.json`，不进 `.env`**：沿用仓库中结构化风控规则与开关同存 JSON 文件、不受进程环境变量锁定的先例（ADR 0008 Q11），由 `/api/intercept/client-identities` 统一读写和热更新；`PUT` 对 `identities` 与 `ua_bypass` 均按可选局部更新处理，保持向后兼容。
- **不扩展请求账本放行枚举，不回溯改写历史待审清单**：`prompt_misses` 按系统提示指纹去重且不记录 UA，因此 UA 豁免只对新请求生效，不改变历史待审记录的「已识别」状态；`requests.intercept` 维持 `clean` / `unchecked` 放行枚举，避免改动风控漏斗图表或与后续关卡判定冲突，排查时结合账本已有的 `user_agent` 列与试跑面板复现。

## Consequences

- 准入覆盖范围不变：所有执行客户端准入的公开入口（普通对话、无系统提示字段的补全/图片/音频入口以及 Live WebSocket 握手请求）均可命中准入 UA 豁免；命中时跳过身份白名单、不写入待审清单、在 `observe` 模式下也不产生 `client-prompt` 影子判定，随后继续执行删拒绝句与五道前置风控关卡。
- `RUNTIME_DIR/client-identities.json` 新增可选 `ua_bypass` 结构（`enabled` 布尔值与 `keywords` 字符串切片，单条折叠空白后 1–200 字符、最多 100 条、忽略大小写去重）；文件缺失或缺少 `ua_bypass` 时默认为关闭且触发词为 `["You are"]`。
- 管理端客户端准入页在准入模式与身份白名单之间新增独立的「准入 UA 豁免」卡片（含开关、标准 UA 示例、按行编辑触发词与恢复默认）；白名单试匹配（`POST /api/intercept/client-identities/test`）与全关试跑弹窗（`POST /api/intercept/test`）均新增可选 `user_agent` 输入，前者允许空系统提示试跑并区分「UA 豁免跳过」「命中白名单」「未获准（含触发词回落说明）」，后者在 `client-prompt` 步骤的 `detail` 中标明 `ua-bypass`。
- `GLOSSARY.md` 新增 **准入 UA 豁免（Admission UA Bypass）** 与 **豁免触发词（Bypass Trigger Words）**，并修订 **客户端准入** 的词条边界说明。

## 实施（2026-12-15）

- `ClientDevice`（`internal/intercept/device.go`）在 `ResolveDevice`（含显式设备与复合指纹两条路径）与 `WithExplicit` 中保留原始 `User-Agent`（不对外序列化），使 `Service.Generate` 与 `Service.OpenLive` 均无需改动协议结构体即可将请求头传入 `Engine.Admit`。
- `internal/intercept/identity.go` 新增 `IsStandardAntigravityUA`、`ClientUABypass`、`ClientAdmissionResult`、词边界触发词匹配 `matchUABypassTrigger` 与统一判定函数 `evaluateClientAdmission`；`client-identities.json` 新增 `ua_bypass` 段并保留未定制与显式空列表的区分语义；`SaveClientAdmission` / `SaveClientUABypass` 与 `TestClientAdmission` 支持局部保存与草稿联测。
- `Engine.Test`（`internal/intercept/intercept.go`、`internal/intercept/client_prompt.go`）在 `TestInput` 与 `ClientPrompt` 增加可选 `user_agent`，第 6 关试跑命中豁免时标记 `detail: "ua-bypass"`，触发词回落时标记 `detail: "ua-trigger: <keyword>"`。
- 管理接口（`internal/app/client_identities.go`）扩展 `GET/PUT /api/intercept/client-identities` 支持 `identities` / `ua_bypass` 局部更新，扩展 `POST /api/intercept/client-identities/test` 支持可选 `user_agent` 与草稿 `ua_bypass`。
- 管理端新增 `ClientUABypassCard`（位于客户端准入页模式卡片与身份白名单之间），升级 `ClientIdentityEditor` 试匹配支持可选 `User-Agent`、允许空系统提示并联动未保存的 UA 豁免草稿，升级 `TestInterceptDialog` 增加模拟 `User-Agent` 输入，并补齐 7 种语言文案。

