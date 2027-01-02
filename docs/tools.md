# Oneach 模型工具

在聊天中直接描述需求，例如「请解释 main.go 的前十行」。Oneach 将消息和可用工具的 JSON Schema 发给模型。模型可以调用 `use` 读取文件，收到内容后继续回答。输入框中的 `list`、`shell ...` 等文字也作为普通消息发送。

| 模型选择的工具 | 调用参数示例 |
| --- | --- |
| `list` 查看扩展工具、服务状态和技能 | `{"command":"extension-tools"}` |
| `list` 重新发现本轮的 MCP 工具并返回更新后的列表 | `{"command":"extension-tools","refresh":true}` |
| `use` 调用 MCP | `{"schema":"mcp","host":"127.0.0.1:8080/mcp","method":"lookup","payload":{"id":1}}` |
| `use` 调用插件 | `{"schema":"plugin","host":"example","method":"lookup","payload":{"id":1}}` |
| `use` 加载技能 | `{"schema":"skill","host":"review"}` |
| `use` 请求网页 | `{"schema":"https","host":"example.com/search","method":"get","payload":{"q":"C++"}}` |
| `use` 提交数据 | `{"schema":"https","host":"example.com/api","method":"post","headers":{"Content-Type":"application/json"},"payload":{"id":1}}` |
| `shell` 运行本机命令 | `{"command":"ps aux | grep linux"}` |

`list extension-tools` 的工具名是 `list`，必填参数 `command` 指定子命令 `extension-tools`。结果包含 MCP 和插件提供的工具及参数、服务状态和可用技能。内置工具的说明由各自的工具定义提供，列表中不再重复。

`use` 用 `schema` 指定协议，`host` 指定完整目标（包含路径，省略协议前缀），`method` 指定操作，`payload` 传入参数对象或字符串。只有文件补丁可以省略 `host`。技能只需 `schema` 和 `host`。旧版 `uri` 调用仍可执行，请勿与新格式混用。

HTTP 和 HTTPS 支持 `headers`，方法名不区分大小写。默认 GET，将 `payload` 对象编码为查询参数并保留地址中原有的查询参数。值可以是字符串、数字、布尔值或这些类型的数组，数组会生成同名参数。字符串形式的 GET 参数按查询串解析，例如 `"q=C%2B%2B"`。POST 将对象作为 JSON 发送，字符串直接作为请求体，默认内容类型为 `application/json`。

## 用 `use` 操作文件

文件操作有四个入口。用 `stat` 查看信息，用 `read` 读取内容，用 `grep` 搜索文本。所有写操作都通过 `patch` 提交，可以在一次调用中处理多个文件。

| 操作 | `use` 参数 |
| --- | --- |
| 查看文件信息 | `{"schema":"fs","host":"notes.txt","method":"stat"}` |
| 读取整个文件 | `{"schema":"fs","host":"notes.txt","method":"read"}` |
| 读取指定行 | `{"schema":"fs","host":"notes.txt","method":"read","payload":{"lines":"1,2"}}` |
| 搜索内容 | `{"schema":"fs","host":"notes.txt","method":"grep","payload":{"keyword":"draft"}}` |
| 提交补丁（示例新建空文件） | `{"schema":"fs","method":"patch","payload":"diff --git a/empty.txt b/empty.txt\nnew file mode 100644\n"}` |

### 一次提交多个文件

`patch` 的文件路径来自补丁，省略 `host`，将完整补丁原文作为 `payload` 字符串传入。可使用 `git diff` 输出或 `git format-patch -1 --stdout` 生成的单封纯文本补丁。下面的示例将 `notes.txt` 第二行改为 `done`，新建 `summary.txt`，把 `draft.txt` 重命名为 `archive.txt`，并删除只有一行的 `obsolete.txt`。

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

文件路径、关键词和补丁都不需要 URL 编码。直接将 UTF-8 文本交给 JSON 序列化器，例如 JavaScript 用 `JSON.stringify({schema: "fs", method: "patch", payload: diff})`。手写 JSON 时将换行写成 `\n`，保留原文中的 `+`、空格、`&`、`#` 和 `%`。

- 每个文件以 `diff --git a/旧路径 b/新路径` 开头。路径相对工作空间，父目录须已存在。不得使用绝对路径、`..` 或符号链接。同一条路径只能出现在一个文件段中。新建和重命名不能覆盖现有文件。
- 新建时用 `--- /dev/null`，删除时用 `+++ /dev/null` 并删除全部原文。新建或删除空文件可只写 `diff --git` 及 `new file mode 100644` 或 `deleted file mode 100644`。重命名时 `rename from` 和 `rename to` 后的路径不带 `a/`、`b/` 前缀，可继续附上内容修改。
- `@@ -旧起始行,旧行数 +新起始行,新行数 @@` 指定修改块。行数为 1 时可省略逗号和行数。每行开头的空格表示上下文，`-` 表示删除，`+` 表示新增。末行没有换行符时，在该行后单独加一行 `\ No newline at end of file`。
- 内容补丁只支持 UTF-8 文本，每个文件修改前后均不超过 1 MiB。纯重命名只移动普通文件。暂不支持二进制差异、复制和权限变更。
- 先校验整包。审批模式为「询问」时，一次确认完整补丁。校验失败或拒绝审批不会写入。提交期间出错会尝试回滚。成功后按补丁顺序逐行返回结果。

### 文件信息、读取与搜索

`stat` 可查询普通文件和目录。返回的 JSON 对象包含请求路径 `file`、名称 `name`、类型 `type`、UTC 修改时间 `modifiedAt` 和权限 `mode`。

- 对 `notes.txt` 调用 `stat` 返回 `type: "file"`，另含字节数 `size` 和总行数 `totalLines`。上例中的笔记在修改后有 11 个字节、2 行。
- 调用 `stat` 时，`host` 填 `.` 查询工作空间根目录，填 `docs` 查询子目录。目录返回 `type: "directory"`，不统计大小或行数，也不列出目录内容。`read` 和 `grep` 仍只支持普通文件。

总行数按 LF 或 CRLF 统计，空文件为 0 行，末行没有换行符也计入总数。统计在后台按 64 KiB 分块扫描整个文件，可随时取消。扫描期间如检测到文件变化，会提示重试。

`"payload":{"lines":"100,200"}` 读取第 100 至 200 行，行号从 1 开始，包含两端。终点超过末行时读到文件结尾。`grep` 按非空关键词逐行做区分大小写的字面匹配，返回行号及原文，例如 `2: done`。文件读取、搜索结果和 HTTP 响应单次最多返回 1 MiB，较大的文件可按行分段读取。

新安装使用系统配置目录下的 `oneach` 子目录。若只有旧版 `onecha` 目录，Oneach 会继续在原目录读写配置、历史记录、密钥和技能。两个目录都存在时优先使用 `oneach`，不会合并或删除旧数据。

在 Oneach 的 `settings.json` 中，`fileRoots` 和 `skillRoots` 都是目录路径数组。相对文件路径从第一个文件根目录解析。读取、搜索和查询信息也支持授权目录内的绝对路径，如 `{"schema":"fs","host":"/work/project/main.go","method":"read"}`。未配置时使用下方的默认工作空间。

## 项目和工作空间

点聊天左上角的菜单，在项目名下方切换「聊天」和「工作空间」。点顶部的项目名可切换或管理项目。原有聊天和文件保留在「默认项目」，无需迁移。

- 点「新建项目」，输入名称，保存后自动切换。下次启动仍使用上次选中的项目。
- 点项目旁的铅笔可改名或归档。归档不会删除聊天和文件，点「恢复」可重新启用项目。默认项目始终保留。
- 聊天列表按当前项目搜索。点聊天行右侧的箭头可移动聊天，嵌入的附件会随聊天保留。工作空间文件仍在原项目，若要继续使用相对路径链接，请同时把对应文件复制到新项目的相同位置。
- 点文件旁的「… → 复制到项目」，把文件复制到目标项目根目录。同名文件不会被覆盖。可切换网格或列表视图，按名称或最近修改排序，搜索范围为当前目录。
- 项目文件夹使用项目名称。桌面及 iOS 保存在 `Documents/Oneach Projects/<项目名称>`，Android 保存在应用私有目录下的 `projects/<项目名称>`。改名会同步重命名文件夹，聊天和相对路径链接保持不变。请在项目内的回复结束后再改名。
- 旧版项目首次访问工作空间时会自动将原标识目录改为项目名称。若名称不适合作为文件夹名，或已有同名文件或文件夹，仍使用原目录。可在项目管理中换一个可用名称。默认项目路径不变。

### 工具使用的目录

模型通过 `use` 和插件读写的相对路径都从这里开始。Shell 默认也在这里运行，显式传入的相对 `cwd` 从这里解析。Shell 仍具有当前进程的权限。

| 平台 | 默认位置 |
| --- | --- |
| 桌面 | 用户主目录下的 `Documents/Oneach`。若新目录不存在，继续使用已有的 `Documents/Onecha`。点「文件管理器」可直接打开当前目录。 |
| Android | 系统「文件」侧栏中的 Oneach。通过 Android 文档提供程序读写同一份文件，部分第三方管理器不显示此入口。 |
| iOS | 「文件 → 我的 iPhone（或 iPad）→ Oneach → Workspace」。 |

在默认项目中，已配置 `fileRoots` 时，管理页面使用第一个目录，工具仍可通过绝对路径访问其他已授权目录。其他项目的内置文件工具只使用对应项目目录。切换项目不会改变正在进行的回复所使用的工具目录。Android 的系统文件入口只公开默认工作空间。旧文件留在原位置，设置、密钥和聊天记录不会自动移入共享目录。移动端卸载应用可能清除工作空间，重要文件请提前导出。

- 点「导入」从设备选文件。点「新建文件」可以直接写文本，文件名以 `.md` 结尾即可预览 Markdown。移动端单次导入上限为 16 MiB。
- 在聊天中，点模型回复里的工作空间文件链接即可预览，点左上角的返回箭头可回到原对话。模型通过 `patch` 保存或移动文件后，工具结果和同一条回复中的文件路径也可以点击。
- 点文件名查看 UTF-8 文本、Markdown、HTML 或 SVG、PNG、JPEG、GIF、WebP、BMP、TIFF 图片。文本和 SVG 源码上限为 1 MiB，位图上限为 32 MiB，图片最多 2400 万像素。动图显示首帧，多页 TIFF 显示第一页。
- 图片初始按画布大小完整显示。双指捏合或张开可缩放，放大后单指拖动查看细节。双击可放大指定位置，再次双击或点下方的百分比恢复整图。桌面端可用滚轮缩放、鼠标拖动。缩放范围为整图的 1 至 16 倍，预览缩放不会改变原文件或导出尺寸。
- 点文件右侧或预览页右上角的「…」弹出操作菜单，点菜单外或按返回键收起。菜单中可重命名、移动、另存为、导出或删除。移动时可填写相对路径，如 `docs/笔记.md`，目标目录须已存在。另存为会在工作空间内复制文件，点「选择导出位置」可保存到设备上的其他位置。Android 10 及以上还可点「保存到下载」，直接生成一份位于 `Download/Oneach` 的独立副本。通过单项菜单删除时需要确认，文件夹必须为空。
- 在网格或列表中长按文件或文件夹进入多选，轻点其他项可选中或取消选中。全选范围为当前目录的全部搜索结果，包括尚未展开的结果。点「删除」后可核对清单，取消确认会保留选择。确认后会永久删除所选项目，所选文件夹中的文件和子文件夹也会一并删除。
- Markdown 文件可从菜单直接选择「另存为 PDF」，也可打开预览后点「转 PDF」。确认文件名后，应用离线生成带中文字体的分页文档，默认保存在同一目录。表格按行输出，文内图片显示替代文字。预览页支持切换源码和预览。
- 打开 `.html` 或 `.htm` 文件时，工作空间默认用系统 WebView 预览。点「源码」可查看原文，点「预览」返回网页。编辑和另存为都保留源文件内容。
- 打开 HTML 时会显示加载提示，页面就绪后显示内容。打开文件操作菜单时网页保持可见，点网页区域会收起菜单，页面中的按钮不会被触发。加载失败或长时间未完成时可查看源码。
- HTML 预览支持鼠标点击和触屏点按。点右上角的四角展开图标可全屏查看，点收起图标或按 Android 返回键可退出全屏。切换时保留页面状态。
- HTML 在隔离的沙箱内运行，支持内联样式、内联脚本、事件处理函数和嵌入的图片。可通过相对路径引用工作空间内的图片（`<img src>`）、样式表（`<link rel="stylesheet">`）和独立脚本（`<script src>` 引用的 `.js` 或 `.mjs` 文件）。每页最多尝试读取 64 个本地资源，总计不超过 4 MiB。预览限制外部网络请求，不会进一步加载 CSS 或脚本中的相对路径依赖。
- Android 使用系统 WebView，iOS 和 macOS 使用 WKWebView，Windows 需要 WebView2 运行时，Linux 需要 WebKitGTK 4.1 和 X11 或 XWayland。WebView 不可用时，仍可查看和编辑源码。
- SVG 文件可在预览页切换「源码」和「预览」，也可直接编辑源码。点「转 JPG」或在文件菜单选择「另存为 JPG」，确认文件名后按原图尺寸保存，透明区域填充为白色。预览和导出均使用内置的 Noto Sans SC 字体绘制 `<text>` 和 `<tspan>`。支持常见的字号、颜色、对齐和位置设置，不加载外部字体或图片。

## 技能与插件

在当前工作空间创建 `.skills/review/SKILL.md`，无需额外配置。调用 `list({"command":"extension-tools"})` 可查看技能列表，调用 `use({"schema":"skill","host":"review"})` 可加载该技能。技能内容作为工具结果进入本轮模型上下文。配置了多个 `fileRoots` 时，只自动扫描第一个目录下的 `.skills/`。

同名技能按以下顺序取第一个匹配项：`skillRoots` 中的目录（按配置顺序）、设置文件所在目录的 `skills/`、当前工作空间的 `.skills/`、已启用插件提供的技能。

在「设置 → 插件」中添加 MCP。Streamable HTTP 填服务端点，桌面 stdio 填 JSON 数组，如 `["my-mcp-server","--workspace","/work/project"]`。模型通过 `list({"command":"extension-tools"})` 可以查看服务器发布的工具及其输入类型。`host` 可填列表中的服务名称，也可以填已配置 HTTP 服务的主机、端口和路径，例如端点为 `https://example.com/mcp` 时填 `example.com/mcp`。实际连接沿用配置中的完整端点。stdio 服务使用服务名称。

MCP 和插件的 `method` 填工具名，`payload` 按工具声明的输入类型传 JSON 对象，例如 `{"id":1,"code":"001"}`。无参数时可以省略 `payload`。如果工具只声明一个字符串参数（如 `key`），可以将 `{"key":"xxx"}` 简写为 `"xxx"`。

```json
{
  "schema": "mcp",
  "host": "127.0.0.1:8080/mcp",
  "method": "get",
  "payload": "xxx"
}
```

## 编写插件

新插件使用 `oneach`。旧插件中的 `onecha` 仍指向同一个 API 对象，原有工具、命令和权限设置继续生效。

将下列两个文件放在 ZIP 根目录，在「插件 → 添加 → 插件包」填写下载地址。Oneach 显示可执行包的权限，点击「信任并安装」后使用 Ekuma 加载入口脚本。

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
oneach.registerTool({
  name: "lookup",
  description: "返回输入的整数编号",
  inputSchema: {
    type: "object",
    properties: {id: {type: "integer"}},
    required: ["id"]
  },
  handler: ({id}) => ({id})
})

oneach.registerCommand({
  path: ["file", "save"],
  description: "替换指定文本文件的内容",
  inputSchema: {
    type: "object",
    properties: {path: {type: "string"}, content: {type: "string"}},
    required: ["path", "content"]
  },
  handler: ({path, content}) => {
    oneach.file.write(path, content)
    return "已保存"
  }
})
```

安装后，模型可以用 `use` 调用 `{"schema":"plugin","host":"example","method":"lookup","payload":{"id":1}}`。扩展指令 `file save` 会注册为带独立名称和输入 Schema 的函数，模型按其声明传入 `{"path":"notes.txt","content":"新的内容"}`。插件注册与已有指令重名时，安装或启用会显示冲突。处理函数可以返回文本、JSON 值或 Promise。

插件可以声明 `filesystemRead`、`filesystemWrite`、`network`、`shell` 权限，对应 `oneach.file.read(path)`、`oneach.file.write(path, text)`、`oneach.http(url, {method, body})`、`oneach.shell(command)`。桌面插件在独立进程中执行，移动端信任的插件在应用内执行。工具审批设为「询问」时，模型通过 `fs` 的 `patch` 操作新建、修改、移动或删除文件，发起本机 Shell 或 HTTP 请求、调用声明写入、联网或 Shell 权限的插件，都需要在聊天框中确认。
