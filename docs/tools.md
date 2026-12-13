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

文件偏移按字节计算，范围为左闭右开。行号从 1 开始，包含两端。也支持绝对路径，如 `file:///work/project/main.go`。在 Onecha 的 `settings.json` 中，`fileRoots` 和 `skillRoots` 都是目录路径数组。相对文件路径从第一个文件根目录解析。未配置时使用下方的默认工作空间。文件和 HTTP 响应单次读取上限为 1 MiB，较大的文件可分段读取。

`edit` 每次接受一个允许目录内的 UTF-8 文本文件路径，可提交多处替换。每个 `oldText` 都按原文件精确匹配一次，各处修改的范围须互不重叠。全部匹配成功后一次保存。`newText` 为空表示删除。创建文件或编辑空文件可提交一处 `oldText` 为空的修改，创建时父目录须已存在。编辑前后的文件大小上限均为 1 MiB。

## 工作空间

点聊天左上角的菜单，选择底部的「工作空间」。模型通过 `edit`、`use` 和插件读写的相对路径都从这里开始。Shell 默认也在这里运行，显式传入的相对 `cwd` 从这里解析。Shell 仍具有当前进程的权限。

| 平台 | 默认位置 |
| --- | --- |
| 桌面 | 用户主目录下的 `Documents/Onecha`，点「文件管理器」可直接打开当前目录。 |
| Android | 系统「文件」侧栏中的 Onecha。通过 Android 文档提供程序读写同一份文件，部分第三方管理器不显示此入口。 |
| iOS | 「文件 → 我的 iPhone（或 iPad）→ Onecha → Workspace」。 |

已配置 `fileRoots` 时，管理页面使用第一个目录，工具仍可通过绝对路径访问其他已授权目录。移动端的系统入口只公开默认工作空间。旧文件留在原位置，设置、密钥和聊天记录不会自动移入共享目录。移动端卸载应用可能清除工作空间，重要文件请提前导出。

- 点「导入」从设备选文件。点「新建文件」可以直接写文本，文件名以 `.md` 结尾即可预览 Markdown。移动端单次导入上限为 16 MiB。
- 在聊天中，点模型回复里的工作空间文件链接即可预览，点左上角的返回箭头可回到原对话。模型用 `edit` 保存文件后，工具结果和同一条回复中的文件路径也可以点击。
- 点文件名查看 UTF-8 文本、Markdown 或 PNG、JPEG、GIF、WebP 图片。文本上限为 1 MiB，图片上限为 32 MiB 和 2400 万像素，动图显示首帧。
- 点文件右侧或预览页右上角的「…」弹出操作菜单，点菜单外或按返回键收起。菜单中可重命名、移动、另存为、导出或删除。移动时可填写相对路径，如 `docs/笔记.md`，目标目录须已存在。另存为会在工作空间内复制文件，点「选择导出位置」可保存到设备上的其他位置。Android 10 及以上还可点「保存到下载」，直接生成一份位于 `Download/Onecha` 的独立副本。删除需确认，文件夹必须为空。
- Markdown 文件可从菜单直接选择「另存为 PDF」，也可打开预览后点「转 PDF」。确认文件名后，应用离线生成带中文字体的分页文档，默认保存在同一目录。表格按行输出，文内图片显示替代文字。预览页支持切换源码和预览。

## 技能与插件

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
