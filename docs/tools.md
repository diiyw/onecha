# Onecha 模型工具

在聊天中直接描述需求，例如「请解释 main.go 的前十行」。Onecha 将消息和可用工具的 JSON Schema 发给模型。模型可以调用 `use` 读取文件，收到内容后继续回答。输入框中的 `list`、`shell ...` 等文字也作为普通消息发送。

| 模型选择的工具 | 调用参数示例 |
| --- | --- |
| `list` 列出工具、插件和技能 | `{}` |
| `list` 刷新本轮的 MCP 工具列表 | `{"refresh":true}` |
| `use` 调用 MCP 或插件 | `{"uri":"mcp://inventory/lookup?id=1"}` 或 `{"uri":"plugin://example/lookup?id=1"}` |
| `use` 加载技能 | `{"uri":"skill://review"}` |
| `use` 请求网页或接口 | `{"uri":"https://example.com/"}` 或 `{"uri":"https://example.com/api","method":"POST","headers":{"Content-Type":"application/json"},"body":"{\"id\":1}"}` |
| `shell` 运行本机命令 | `{"command":"ps aux | grep linux"}` |

## 用 `use` 操作文件

文件操作有四个入口。用 `stat` 查看信息，用 `read` 读取内容，用 `grep` 搜索文本。所有写操作都通过 `patch` 提交，可以在一次调用中处理多个文件。

| 操作 | `use` 参数 |
| --- | --- |
| 查看文件信息 | `{"uri":"fs://stat?file=notes.txt"}` |
| 读取整个文件 | `{"uri":"fs://read?file=notes.txt"}` |
| 读取指定行 | `{"uri":"fs://read?file=notes.txt&lines=1,2"}` |
| 搜索内容 | `{"uri":"fs://grep?file=notes.txt&keyword=draft"}` |
| 提交补丁（示例新建空文件） | `{"uri":"fs://patch?diff=diff%20--git%20a/empty.txt%20b/empty.txt%0Anew%20file%20mode%20100644%0A"}` |

### 一次提交多个文件

`fs://patch?diff=…` 只接收一个 `diff` 参数，路径来自补丁。可使用 `git diff` 输出或 `git format-patch -1 --stdout` 生成的单封纯文本补丁。下面的示例将 `notes.txt` 第二行改为 `done`，新建 `summary.txt`，把 `draft.txt` 重命名为 `archive.txt`，并删除只有一行的 `obsolete.txt`。

```diff
diff --git a/notes.txt b/notes.txt
--- a/notes.txt
+++ b/notes.txt
@@ -1,2 +1,2 @@
 Notes
-draft
+done
diff --git a/summary.txt b/summary.txt
new file mode 100644
--- /dev/null
+++ b/summary.txt
@@ -0,0 +1 @@
+Ready
diff --git a/draft.txt b/archive.txt
similarity index 100%
rename from draft.txt
rename to archive.txt
diff --git a/obsolete.txt b/obsolete.txt
deleted file mode 100644
--- a/obsolete.txt
+++ /dev/null
@@ -1 +0,0 @@
-old
```

将整段补丁作为一个 UTF-8 字符串进行 URL 编码。例如 JavaScript 用 `{uri: "fs://patch?diff=" + encodeURIComponent(diff)}`，Go 用 `"fs://patch?diff=" + url.QueryEscape(diff)`。手写时将 `+`、换行、空格、`&`、`#`、`%` 分别写成 `%2B`、`%0A`、`%20`、`%26`、`%23`、`%25`。

- 每个文件以 `diff --git a/旧路径 b/新路径` 开头。路径相对工作空间，父目录须已存在。不得使用绝对路径、`..` 或符号链接。同一条路径只能出现在一个文件段中。新建和重命名不能覆盖现有文件。
- 新建时用 `--- /dev/null`，删除时用 `+++ /dev/null` 并删除全部原文。新建或删除空文件可只写 `diff --git` 及 `new file mode 100644` 或 `deleted file mode 100644`。重命名时 `rename from` 和 `rename to` 后的路径不带 `a/`、`b/` 前缀，可继续附上内容修改。
- `@@ -旧起始行,旧行数 +新起始行,新行数 @@` 指定修改块。行数为 1 时可省略逗号和行数。每行开头的空格表示上下文，`-` 表示删除，`+` 表示新增。末行没有换行符时，在该行后单独加一行 `\ No newline at end of file`。
- 内容补丁只支持 UTF-8 文本，每个文件修改前后均不超过 1 MiB。纯重命名只移动普通文件。暂不支持二进制差异、复制和权限变更。
- 先校验整包。审批模式为「询问」时，一次确认完整补丁。校验失败或拒绝审批不会写入。提交期间出错会尝试回滚。成功后按补丁顺序逐行返回结果。

### 文件信息、读取与搜索

`fs://stat` 可查询普通文件和目录。返回的 JSON 对象包含请求路径 `file`、名称 `name`、类型 `type`、UTC 修改时间 `modifiedAt` 和权限 `mode`。

- `fs://stat?file=notes.txt` 返回 `type: "file"`，另含字节数 `size` 和总行数 `totalLines`。上例中的笔记在修改后有 11 个字节、2 行。
- `fs://stat?file=.` 查询工作空间根目录，`fs://stat?file=docs` 查询子目录。目录返回 `type: "directory"`，不统计大小或行数，也不列出目录内容。`read` 和 `grep` 仍只支持普通文件。

总行数按 LF 或 CRLF 统计，空文件为 0 行，末行没有换行符也计入总数。统计在后台按 64 KiB 分块扫描整个文件，可随时取消。扫描期间如检测到文件变化，会提示重试。

`lines=100,200` 读取第 100 至 200 行，行号从 1 开始，包含两端。终点超过末行时读到文件结尾。`grep` 按非空关键词逐行做区分大小写的字面匹配，返回行号及原文，例如 `2: done`。文件读取、搜索结果和 HTTP 响应单次最多返回 1 MiB，较大的文件可按行分段读取。

在 Onecha 的 `settings.json` 中，`fileRoots` 和 `skillRoots` 都是目录路径数组。相对文件路径从第一个文件根目录解析。读取、搜索和查询信息也支持授权目录内的绝对路径，如 `fs://read?file=/work/project/main.go`。未配置时使用下方的默认工作空间。

## 工作空间

点聊天左上角的菜单，选择底部的「工作空间」。模型通过 `use` 和插件读写的相对路径都从这里开始。Shell 默认也在这里运行，显式传入的相对 `cwd` 从这里解析。Shell 仍具有当前进程的权限。

| 平台 | 默认位置 |
| --- | --- |
| 桌面 | 用户主目录下的 `Documents/Onecha`，点「文件管理器」可直接打开当前目录。 |
| Android | 系统「文件」侧栏中的 Onecha。通过 Android 文档提供程序读写同一份文件，部分第三方管理器不显示此入口。 |
| iOS | 「文件 → 我的 iPhone（或 iPad）→ Onecha → Workspace」。 |

已配置 `fileRoots` 时，管理页面使用第一个目录，工具仍可通过绝对路径访问其他已授权目录。移动端的系统入口只公开默认工作空间。旧文件留在原位置，设置、密钥和聊天记录不会自动移入共享目录。移动端卸载应用可能清除工作空间，重要文件请提前导出。

- 点「导入」从设备选文件。点「新建文件」可以直接写文本，文件名以 `.md` 结尾即可预览 Markdown。移动端单次导入上限为 16 MiB。
- 在聊天中，点模型回复里的工作空间文件链接即可预览，点左上角的返回箭头可回到原对话。模型通过 `fs://patch` 保存或移动文件后，工具结果和同一条回复中的文件路径也可以点击。
- 点文件名查看 UTF-8 文本、Markdown 或 SVG、PNG、JPEG、GIF、WebP、BMP、TIFF 图片。文本和 SVG 源码上限为 1 MiB，位图上限为 32 MiB，图片最多 2400 万像素。动图显示首帧，多页 TIFF 显示第一页。
- 图片初始按画布大小完整显示。双指捏合或张开可缩放，放大后单指拖动查看细节。双击可放大指定位置，再次双击或点下方的百分比恢复整图。桌面端可用滚轮缩放、鼠标拖动。缩放范围为整图的 1 至 16 倍，预览缩放不会改变原文件或导出尺寸。
- 点文件右侧或预览页右上角的「…」弹出操作菜单，点菜单外或按返回键收起。菜单中可重命名、移动、另存为、导出或删除。移动时可填写相对路径，如 `docs/笔记.md`，目标目录须已存在。另存为会在工作空间内复制文件，点「选择导出位置」可保存到设备上的其他位置。Android 10 及以上还可点「保存到下载」，直接生成一份位于 `Download/Onecha` 的独立副本。删除需确认，文件夹必须为空。
- Markdown 文件可从菜单直接选择「另存为 PDF」，也可打开预览后点「转 PDF」。确认文件名后，应用离线生成带中文字体的分页文档，默认保存在同一目录。表格按行输出，文内图片显示替代文字。预览页支持切换源码和预览。
- SVG 文件可在预览页切换「源码」和「预览」，也可直接编辑源码。点「转 JPG」或在文件菜单选择「另存为 JPG」，确认文件名后按原图尺寸保存，透明区域填充为白色。预览和导出均使用内置的 Noto Sans SC 字体绘制 `<text>` 和 `<tspan>`。支持常见的字号、颜色、对齐和位置设置，不加载外部字体或图片。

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
  path: ["file", "save"],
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

安装后，模型可以用 `use` 调用 `plugin://example/lookup?id=1`。扩展指令 `file save` 会注册为带独立名称和输入 Schema 的函数，模型按其声明传入 `{"path":"notes.txt","content":"新的内容"}`。插件注册与已有指令重名时，安装或启用会显示冲突。处理函数可以返回文本、JSON 值或 Promise。

插件可以声明 `filesystemRead`、`filesystemWrite`、`network`、`shell` 权限，对应 `onecha.file.read(path)`、`onecha.file.write(path, text)`、`onecha.http(url, {method, body})`、`onecha.shell(command)`。桌面插件在独立进程中执行，移动端信任的插件在应用内执行。工具审批设为「询问」时，模型通过 `fs://` 新建、修改、移动或删除文件，发起本机 Shell 或 HTTP 请求、调用声明写入、联网或 Shell 权限的插件，都需要在聊天框中确认。
