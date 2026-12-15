# 移动端构建和更新

在 GitHub Actions 手动运行 [Build and release mobile apps](../.github/workflows/mobile-release.yml)，填入版本号，例如 `v0.1.0`。运行结果的 `onecha-v0.1.0` artifact 包含 APK、IPA、`update.json`，以及存在对应上一版完整包时的 `.hdiff`。手动构建使用所选分支或标签的代码。

发布正式版时，在含有工作流的提交上创建并推送 `vMAJOR.MINOR.PATCH` 标签。版本号应高于当前 Release，主版本最多 4 位，次版本和补丁版本各最多 2 位。工作流在所有产物就绪后发布到 GitHub Releases。首个版本提供完整包，后续版本为上一份 Release 中同类的完整包生成差异包，并校验还原结果。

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

在 Actions Secrets 中设置 `IOS_P12_BASE64`、`IOS_P12_PASSWORD` 和 `IOS_PROFILE_BASE64`，分别对应证书及私钥的 P12 文件（Base64）、P12 密码和描述文件（Base64）。在 Actions Variables 中设置与描述文件匹配的 `IOS_BUNDLE_ID`，默认值为 `dev.onix.onecha`。配置签名后产出 `onecha.ipa`，默认构建产出 `onecha-unsigned.ipa`，可用于后续签名。

- 企业分发或 Ad Hoc 分发可设置 `IOS_OTA_ENABLED=true`，让工作流同时生成安装清单。设备需要满足描述文件和 Apple 分发条件。[Apple 无线分发文档](https://support.apple.com/guide/deployment/distribute-proprietary-in-house-apps-depce7cefc4d/web)
- 如果通过 App Store 或 TestFlight 分发，设置 `IOS_UPDATE_URL` 为对应的 HTTPS 链接。应用优先打开该链接，提交 App Store Connect 仍通过现有分发流程完成。

## 应用内更新

在 Onecha 进入 **设置 → 关于 → 检查更新**。应用向 [OhMyUpdater](https://omu.diiyw.com/api/update?repo=diiyw%2Fonecha) 发送仓库名 `repo`，正式版还会发送当前版本号 `current`。发现新版本后，应用使用接口返回的 `assets[].downloadUrl` 下载 `update.json` 和更新文件。清单提供补丁所需的原版 APK 哈希和 iOS 分发配置。

Android 优先使用与设备现有 APK 匹配、且比完整包更小的补丁。补丁校验或还原失败时，应用自动下载完整 APK，然后由 Android 系统确认安装。更早的版本可以直接通过完整包更新。

iOS 通过配置的 App Store、TestFlight 或无线分发入口更新。无线分发使用接口返回的 `onecha-ios.plist` 地址，清单中的完整 IPA 也通过 OhMyUpdater 下载。iOS 的 `.hdiff` 可在外部用 `hpatchz 旧版.ipa 补丁.hdiff 新版.ipa` 还原完整包。未配置 iOS 分发入口时，「关于」页提供 GitHub Release 链接。
