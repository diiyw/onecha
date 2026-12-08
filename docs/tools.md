# Onecha 模型工具

在聊天中直接描述需求，例如「请解释 main.go 的前十行」。Onecha 将消息和可用工具的 JSON Schema 发给模型。模型可以调用 `use` 读取文件，收到内容后继续回答。输入框中的 `list`、`shell ...` 等文字也作为普通消息发送。

| 模型选择的工具 | 调用参数示例 |
| --- | --- |
| `list` 列出工具、插件和技能 | `{}` |
| `list` 刷新本轮的 MCP 工具列表 | `{"refresh":true}` |
| `use` 调用 MCP 或插件 | `{"uri":"mcp://inventory/lookup?id=1"}` 或 `{"uri":"plugin://example/lookup?id=1"}` |
| `use` 加载技能 | `{"uri":"skill://review"}` |
| `use` 读取整个文件或指定范围 | `{"uri":"file://main.go/"}`、`{"uri":"file://main.go/?line=1-10"}` 或 `{"uri":"file://main.go/?offset=355-655"}` |
| `edit` 按差异修改单个文本文件 | `{"path":"notes.txt","changes":[{"oldText":"状态：草稿","newText":"状态：完成"}]}` |
| `use` 请求网页或接口 | `{"uri":"https://example.com/"}` 或 `{"uri":"https://example.com/api","method":"POST","headers":{"Content-Type":"application/json"},"body":"{\"id\":1}"}` |
| `shell` 运行本机命令 | `{"command":"ps aux | grep linux"}` |

文件偏移按字节计算，范围为左闭右开。行号从 1 开始，包含两端。也支持绝对路径，如 `file:///work/project/main.go`。在 Onecha 的 `settings.json` 中，`fileRoots` 和 `skillRoots` 都是目录路径数组。相对文件路径从第一个文件根目录解析。桌面默认使用启动目录。文件和 HTTP 响应单次读取上限为 1 MiB，较大的文件可分段读取。

`edit` 每次接受一个允许目录内的 UTF-8 文本文件路径，可提交多处替换。每个 `oldText` 都按原文件精确匹配一次，各处修改的范围须互不重叠。全部匹配成功后一次保存。`newText` 为空表示删除。创建文件或编辑空文件可提交一处 `oldText` 为空的修改，创建时父目录须已存在。编辑前后的文件大小上限均为 1 MiB。

在设置文件所在目录创建 `skills/review/SKILL.md` 即可通过 `skill://review` 加载。技能内容作为工具结果进入本轮模型上下文。插件也可以随包提供技能。

在「设置 → 插件」中添加 MCP。Streamable HTTP 填服务端点，桌面 stdio 填 JSON 数组，如 `["my-mcp-server","--workspace","/work/project"]`。模型通过 `list({})` 可以查看服务器发布的工具及其输入类型。同一个查询参数在整数 Schema 下传递数字，在字符串 Schema 下保留前导零。

## 编写插件

将下列两个文件放在 ZIP 根目录，在「插件 → 添加 → 插件包」填写下载地址。Onecha 显示可执行包的权限，点击「信任并安装」后使用 Ekuma 加载入口脚本。

**manifest.json**

```json
{
  "id": "example",
  "name": "示例插件",
  "version": "1.0.0",
  "entry": "index.js",
  "permissions": {"filesystemWrite": true}
}
```

**index.js**

```js
onecha.registerTool({
  name: "lookup",
  description: "返回输入的整数编号",
  inputSchema: {
    type: "object",
    properties: {id: {type: "integer"}},
    required: ["id"]
  },
  handler: ({id}) => ({id})
})

onecha.registerCommand({
  path: ["file", "edit"],
  description: "替换指定文本文件的内容",
  inputSchema: {
    type: "object",
    properties: {path: {type: "string"}, content: {type: "string"}},
    required: ["path", "content"]
  },
  handler: ({path, content}) => {
    onecha.file.write(path, content)
    return "已保存"
  }
})
```

安装后，模型可以用 `use` 调用 `plugin://example/lookup?id=1`。扩展指令 `file edit` 会注册为带独立名称和输入 Schema 的函数，模型按其声明传入 `{"path":"notes.txt","content":"新的内容"}`。插件注册与已有指令重名时，安装或启用会显示冲突。处理函数可以返回文本、JSON 值或 Promise。

插件可以声明 `filesystemRead`、`filesystemWrite`、`network`、`shell` 权限，对应 `onecha.file.read(path)`、`onecha.file.write(path, text)`、`onecha.http(url, {method, body})`、`onecha.shell(command)`。桌面插件在独立进程中执行，移动端信任的插件在应用内执行。工具审批设为「询问」时，模型调用 `edit`、发起本机 Shell 或 HTTP 请求、调用声明写入、联网或 Shell 权限的插件，都需要在聊天框中确认。
