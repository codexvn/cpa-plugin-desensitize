# CPA 请求脱敏插件

独立的 CLIProxyAPI 原生插件，在凭证选择后、供应商请求转换前扫描客户端 JSON 请求中的文本，并以 `[REDACTED:别名]` 替换登记的内容。页面提供单条登记、批量导入预览、启停、删除、测试和 WebDAV 备份恢复。文件导入由浏览器读取，插件不读取用户选择的客户端路径。

详细设计见 [docs/技术方案.md](docs/技术方案.md)。

## 构建与接入

需要 Go 1.26 和目标平台的 C 编译器。Windows 示例：

```powershell
go test -race ./...
go build -buildmode=c-shared -o cpa-plugin-desensitize.dll .
```

将动态库放入 CPA 的插件目录，启用全局插件和 `plugins.configs.cpa-plugin-desensitize.enabled`。需要支持 schema 8 的 CPA 宿主及其插件管理路由。打开 CPA 插件菜单中的「请求脱敏」，使用现有 CPA 管理密钥连接；插件不监听额外端口。

页面会复用 CPAMC/CPAMP 面板保存在浏览器中的管理密钥；在 OMC plugin-host 路径下由宿主会话鉴权，不显式携带密钥。独立打开且没有面板密钥时，首次手输并仅保存在当前浏览器会话中。CPA 管理接口本身的认证方式不变。

WebDAV 参数保存在 CPA 插件配置的 `webdav` 对象中，可在页面修改。保存后等待 CPA 重载配置；空密码输入保留已保存密码。自动备份开启时，在条目添加、删除或状态变更后备份；本地保存和自动备份的结果分别反馈。立即备份覆盖远程目录中的 `entries.json`；恢复先验证备份再覆盖本地条目。备份时会尝试创建远程目录。

## 数据与边界

本地 `plugins/cpa-plugin-desensitize/entries.json`（相对 CPA 工作目录）和备份只包含别名、状态、UTF-8 字节长度、SHA-256 和滚动指纹，不保存登记内容。别名会作为替换文本发送给上游，不要把敏感内容写进别名。哈希不是加密，低熵内容可以被猜测；本地文件、CPA 配置以及 WebDAV 备份的访问权限仍然重要。WebDAV 密码存放在 CPA 插件配置中。

匹配区分大小写和 Unicode 编码，不做 Unicode 规范化。相同起点的重叠匹配优先选择较长项。插件只从 CPA 收到原始请求 body，不读取宿主解析后的对象；它自行解析 JSON，并按客户端请求形状定向扫描：

- `messages`（OpenAI Chat / Claude）：`system`、消息文本与文本块、`tool_calls`/`function_call` 的 `arguments`、`tool_use.input`、`tool_result.content`。
- `input`（OpenAI Responses）：`instructions`、输入文本项、`function_call.arguments`、`function_call_output.output`、`custom_tool_call.input`。
- `contents`（Gemini）：`systemInstruction.parts[].text`、`contents[].parts[].text`、`functionCall.args`、`functionResponse.response`。
- `prompt`（旧 Completions）：字符串或字符串数组。

工具定义只扫描自然语言 `description`；`name`、`parameters`/`input_schema`/`parametersJsonSchema` 等 schema、模型名、ID、签名、加密内容和媒体载荷（`image_url`、`inlineData`、`file_data`、`b64_json` 等）不会被改写。无法识别的请求形状退回“扫描所有字符串”，但仍跳过上述不透明字段。只替换发生变化的字符串字面量，保留键顺序、数字字面量和原格式。文本字段只做字面替换：不识别、不解码、不重编码 Base64 或其他编码。媒体载荷依赖上面按请求结构跳过，因此不会再往图片、音频等 Base64 字段里插入占位符；但如果一个 Base64 字符串本身出现在文本字段中，且其中包含登记值的字面片段，仍会被替换，可能使该字符串不再是合法 Base64。非 JSON、二进制、被其他方式编码的内容不在支持范围内。匹配区分大小写和 Unicode 编码，不做 Unicode 规范化；匹配成本随请求大小和登记条目的不同长度数量增加。

宿主在转换和用户 payload 规则前调用插件，之后新增或恢复的内容不受本插件保证。插件未加载、被禁用、熔断或插件调用失败时，宿主可能继续处理原请求；CPA 的请求日志或其他前置处理也可能在脱敏之前看到或记录原文。不要将此插件作为绝对防泄漏边界。

已验证本地模拟上游的 OpenAI 非流式、流式、gzip 请求，Claude 和 Gemini HTTP 入口，以及 Responses WebSocket 的单次 `response.create`；这不是对所有上游实现和传输的保证。WebSocket 后续帧和会话续接、图片、音频、非 JSON 及其他特殊路径未完成端到端验证。

