# Gemini MCP 多段工具结果被转换为空

## 状态与适用范围

2026-10-20：转换缺陷已修复并部署到本机 8092；离线回归通过。
真实 Gemini 子代理复测被渠道额度检查拦截，尚未完成修复后的 MCP 端到端验收。

触发症状：Codex/FastCtx 日志显示读取成功且返回文本，Gemini 却认为工具结果为空；
工具返回的参数错误、安全拒绝文本也可能一并消失。适用于 Responses 入站、
Gemini/Antigravity 出站的文本工具结果，不代表所有 MCP 服务或模型都存在该问题。

## 根因与证据

实际转换链：

```text
function_call_output.output = [input_text(执行信息), input_text(文件正文)]
→ Responses inbound: MessageContent.MultipleContent
→ Gemini outbound: 只读取 MessageContent.Content（此时为 nil）
→ functionResponse.response = {"result":""}
```

- `llm/transformer/openai/responses/inbound.go` 的 `convertToMessageContent`
  正确保留了多段内容；不是入站解析失败。
- `llm/transformer/gemini/outbound_convert.go` 的
  `convertLLMToolResultToGeminiContent` 漏读 `MultipleContent`，是实际丢失点。
- 本机 request 4318 / execution 4364 的两份读文件结果分别有 1,276、790 个字符，
  转换后均变成空字符串。request 4323 / execution 4369 中还包含被清空的替换错误。
- `_placeholder` 参数不合法、零宽替换缺少 `max_replacements` 是真实的工具拒绝；
  它们不是本次代码修复对象，不能通过放宽工具校验掩盖。修复须让这些报错正常可见。

原始证据仅提取已知测试请求的工具内容；不导出请求头、密钥或账户凭据。
本机脱敏诊断目录：`D:\code\anyo\.codex-tmp\cc-switch-diagnostic`。

## 最小修复

1. 存在 `MultipleContent` 时，按原顺序提取非 nil 的 `text` 内容，以换行连接。
2. 与 `MessageContent` 的序列化约定一致，多段表示优先于单字符串表示。
3. 保留已有 JSON 对象解码规则；非对象文本仍包装为 `{"result": ...}`。
4. 保留调用 ID、工具名和已有连续工具结果分组，不改路由、重试、额度或工具参数约束。

未扩大到图片、音频、视频等多模态工具结果；这些类型未完成本次验收。

## 回归测试

新增三个测试文件：

- `llm/transformer/gemini/outbound_tool_result_content_test.go`：10 个内容表示用例，
  覆盖原字符串/JSON、MCP 正文与错误、nil 文本、顺序和多段优先级。
- `llm/transformer/gemini_mcp_tool_output_test.go`：6 个 Responses→Gemini 用例，
  覆盖多段正文、错误和字符串对照，各验证流式/非流式请求。
- `llm/transformer/antigravity_mcp_tool_output_test.go`：真实
  Responses→Antigravity 封装转换，核验最终 Gemini 正文和错误文本。
  仅 OAuth 换令牌响应使用测试替身，不发送模型请求、不消耗额度。

修复前，内容测试中的 5 项及转换链测试中的 4 项稳定失败，实际结果为空或旧字符串；
修复后上述 17 个用例及以下三个包通过：

```powershell
Set-Location D:\code\router\axonhub\llm
go test ./transformer/gemini ./transformer/antigravity ./transformer -count=1 -timeout 60s
```

**不能宣称全仓测试通过**：扩大测试包含 `./transformer/openai/responses` 时，
现有 `TestWebSocketStreamReturnsErrorWhenReusedConnectionClosesBeforeEvent`
在 Windows 返回 `wsarecv` 错误，而断言期待 `websocket closed before response event`。
仅撤回本次补丁后仍连续 3 次复现；已记录为独立基线问题，未改实现、放宽断言或隐藏失败。

## 部署与真实复测

- 用户明确授权构建、备份替换并重启 8092；使用现有 Go 1.26.8、CGO=0 和既有静态资源。
- 安装路径：`D:\code\axonhub-new\axonhub.exe`。
- 原程序备份：`D:\code\axonhub-new\axonhub.exe.backup-mcp-20261020-144225`。
- 新程序 SHA256：`06259CD6F2D6100DBC0542BD56B314CE7A4B432606571CF9B748211DF0B25CE5`。
- PID 从 20324 变为 79504；独立验证 `/health` 返回 HTTP 200、`healthy`；
  已安装程序与候选构建哈希一致，8090 监听状态未变。
- 未执行数据库改写或迁移，也未修改 CC Switch 或 Codex 配置；保留工作区已有用户改动，
  本次修复不包含那些预先存在的改动。

原生 Gemini 子代理 `01a1580f-93ef-75b3-9d50-3752360937b7` 在开始任何工具调用前返回：

```text
503: all channels quota exhausted for model gemini-4-argon-medium
```

本机 AxonHub 运行日志记录了同一错误。随机值读写夹具仍处于 `status=pending`，
不能把离线通过或旧的 PowerShell 原型测试当成此次原生 MCP 验收通过。
未继续重复调用、切换付费模型、调整额度或绕过渠道限制。

## 恢复验收与预防

额度恢复后，沿同一路径运行一次 Gemini MCP-only 测试：

1. 从 `D:\code\anyo\.codex-tmp\gemini-mcp-regression-20261020\input.json`
   读取未提供在提示词中的 nonce 与 numbers。
2. 使用 FastCtx 有界、字面替换更新同目录 `result.txt`，再读回校验。
3. 读取不存在的测试文件，确认 Gemini 能看到真实错误文本。
4. 根代理独立核对磁盘产物，以及入站工具输出和出站 `functionResponse` 的完整文本；
   不仅检查模型自述或标记出现，不使用 shell 文件操作代替 MCP 通过。

再次遇到“工具实际有内容，模型却说为空”，先逐调用 ID 对比入站与最终出站，
检查单字符串与多段文本两种表示；不要先归因于模型能力或 MCP 服务。
本记录从项目 `AGENTS.md` 可发现；未来新会话复用行为尚未验收。
