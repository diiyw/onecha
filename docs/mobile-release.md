# 移动端构建和更新

在 GitHub Actions 手动运行 [Build and release mobile apps](../.github/workflows/mobile-release.yml)，填入版本号，例如 `v0.1.0`。运行结果的 `oneach-v0.1.0` artifact 包含`oneach.apk`、完整 IPA 和 `oneach-update.json`，启用 iOS 无线分发时还包含 `oneach-ios.plist`。手动构建使用所选分支或标签的代码。

发布正式版时，在含有工作流的提交上创建并推送 `vMAJOR.MINOR.PATCH` 标签。版本号应高于当前 Release，主版本最多 4 位，次版本和补丁版本各最多 2 位。工作流在所有产物就绪后发布到 GitHub Releases。每个版本只提供完整安装包。

## 改名兼容

Go 模块和 Android 代码命名空间已改为 `github.com/diiyw/oneach` 和 `dev.onix.oneach`。GitHub 远程仓库仍为 `diiyw/onecha`，移动端构建会写入实际仓库名。新版更新客户端仅在该官方仓库返回 404 或 502 时尝试另一个名称。校验失败时会停止更新。

为了覆盖安装，Android 的 `applicationId` 和 iOS 打包脚本的默认 Bundle ID 仍为 `dev.onix.onecha`。已使用自定义标识的版本需继续使用原标识与签名。独立安装可设置 `ANDROID_APPLICATION_ID=dev.onix.oneach` 或 `IOS_BUNDLE_ID=dev.onix.oneach`，独立安装无法读取旧应用的私有数据。新版优先读取新名称下的凭据，找不到时读取旧凭据。

构建脚本优先使用 `ONEACH_*` 环境变量和 `oneachAbi`，仍接受原来的 `ONECHA_*` 和 `onechaAbi`。发布脚本会为旧客户端额外生成 `update.json`、`onecha.apk`、对应的旧名 IPA 和可选的 `onecha-ios.plist`。新旧同类型安装包内容相同，两份清单各自记录对应的文件名、大小和哈希值。

## 模型目录

在项目根目录执行 `make models`，可用 Python 3 从 [Models.dev](https://models.dev/models.json?type=all) 更新 `resources/chat/models.json`。例如，`openai/gpt-5` 会保存为 `provider: openai` 和 `id: gpt-5`。

本地执行 `make build`（桌面端）、`go run -mod=mod ./.github/mobile android` 或 `go run -mod=mod ./.github/mobile ios` 时，构建前会自动同步。下载失败时会提示并使用已有目录。直接执行 `go build` 会嵌入磁盘上的目录。

同一步骤按 `provider` 从 [LobeHub 官方 PNG 包](https://github.com/lobehub/lobe-icons) 匹配 Logo，依次选用彩色图标、彩色品牌标识和标准图标，跳过没有对应图标的厂商。图片保存到 `resources/chat/logos/<provider>.png`，以 `provider_<provider>` 注册到聊天模块的 `mod.json`。构建会校验并复用 `dist/lobehub-icons.tgz` 缓存。

GitHub Actions 手动构建和标签发布都先同步一次，Android 和 iOS 共用该次生成的模型目录、Logo 和资源清单。同步失败会停止工作流。

## Android 发布包体积

Release 构建使用 R8 移除未使用的代码和资源。当前原生桥接只编译 C 源码，无需打包 C++ 运行库。直接分发的 APK 会压缩原生库，Android 安装时会将它们解压到应用目录。因此下载包更小，安装后会额外保留一份解压后的原生库。

## Android 签名

在仓库的 Actions Secrets 中设置以下值。所有正式版本应继续使用同一个签名证书，以便 Android 覆盖安装并保留应用数据。

| Secret | 值 |
| --- | --- |
| `ANDROID_KEYSTORE_BASE64` | JKS 或 PKCS#12 密钥库文件的 Base64 |
| `ANDROID_KEYSTORE_PASSWORD` | 密钥库密码 |
| `ANDROID_KEY_ALIAS` | 密钥别名 |
| `ANDROID_KEY_PASSWORD` | 密钥密码，默认与密钥库密码相同 |

未配置正式签名时，手动构建使用该次运行独有的测试证书。

## iOS 签名和分发

在 Actions Secrets 中设置 `IOS_P12_BASE64`、`IOS_P12_PASSWORD` 和 `IOS_PROFILE_BASE64`，分别对应证书及私钥的 P12 文件（Base64）、P12 密码和描述文件（Base64）。在 Actions Variables 中设置与描述文件匹配的 `IOS_BUNDLE_ID`，打包脚本的默认值为 `dev.onix.onecha`。配置签名后产出 `oneach.ipa`，默认构建产出 `oneach-unsigned.ipa`，可用于后续签名。

- 企业分发或 Ad Hoc 分发可设置 `IOS_OTA_ENABLED=true`，让工作流同时生成安装清单。设备需要满足描述文件和 Apple 分发条件。[Apple 无线分发文档](https://support.apple.com/guide/deployment/distribute-proprietary-in-house-apps-depce7cefc4d/web)
- 如果通过 App Store 或 TestFlight 分发，设置 `IOS_UPDATE_URL` 为对应的 HTTPS 链接。应用优先打开该链接，提交 App Store Connect 仍通过现有分发流程完成。

## 会话在后台运行

发送消息后，即使切换到其他应用或锁屏，Oneach 也会继续接收文字和图片、处理工具结果，并在每条回复完成时保存到历史记录。接收和保存不依赖界面刷新。后台暂停画面刷新、输入同步和工作空间刷新，回到应用后再显示最新内容。工具审批沿用当前设置，需要手动确认的操作会等待用户处理。

Android 在发送消息时就[启动数据同步前台服务](https://developer.android.com/develop/background-work/services/fgs/launch)，系统可能显示静默的「正在生成回复」通知。多个会话共用一个服务，切到桌面或其他应用再返回时会继续使用它。所有会话都已结束或等待用户确认时，服务自动停止。

Android 仅在后台仍有会话执行时申请 [CPU 唤醒锁](https://developer.android.com/develop/background-work/background-tasks/awake/wakelock/best-practices)，每次申请设有 5 分钟超时。长回复仍在进行时，服务会在到期前检查并续期。回到前台、全部请求完成或等待用户确认时会释放唤醒锁。iOS 申请[有限的后台执行时间](https://developer.apple.com/documentation/uikit/extending-your-app-s-background-execution-time)。如果系统限制后台运行、挂起或终止应用，未完成的回复仍可能中断。

首次发送消息时，应用会按需申请通知权限。允许后，Android 在每条回复成功保存时发送系统通知，切换应用或回到前台不影响通知投递。iOS 在后台完成回复时发送通知。点击提醒可打开对应会话并滚动到最新回复。通知不包含聊天内容。停止、失败或仍需确认的会话不会发出完成提醒。

拒绝通知权限不影响接收和保存回复。可以随时在系统设置中为 Oneach 开启通知。横幅和声音由系统通知设置控制。

## 应用内更新

正式版每次启动时在后台检查一次更新。发现新版本后，Oneach 会在聊天空闲时或进入「关于」页时弹窗提示。选择「稍后」后，本次运行不会再次弹出同一版本的提示。左上角菜单、设置、关于和更新按钮会保留红点，方便稍后更新。确认已是最新版或没有可用版本后，红点消失。

正式版和开发版都可以通过 **左上角菜单 → 设置 → 关于 → 检查更新** 手动检查。开发版不会自动检查。

应用向 [OhMyUpdater](https://omu.diiyw.com/api/update?repo=diiyw%2Fonecha) 发送仓库名 `repo`，正式版还会发送当前版本号 `current`。发现新版本后，应用使用接口返回的 `assets[].downloadUrl` 下载 `oneach-update.json` 和更新文件，旧版发布则读取 `update.json`。清单包含完整 APK 和 IPA 的文件名、大小、SHA-256 校验值及 iOS 分发配置。

Android 直接下载完整 APK，校验文件大小、SHA-256、包名和版本后，由 Android 系统确认安装。

iOS 通过配置的 App Store、TestFlight 或无线分发入口更新。无线分发使用接口返回的 `oneach-ios.plist` 地址，清单中的完整 IPA 也通过 OhMyUpdater 下载。未配置 iOS 分发入口时，「关于」页提供 GitHub Release 链接。
