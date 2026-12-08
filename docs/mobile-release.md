# 移动端构建和更新

在 GitHub Actions 手动运行 [Build and release mobile apps](../.github/workflows/mobile-release.yml)，填入版本号，例如 `v0.1.0`。运行结果的 `onecha-v0.1.0` artifact 包含 APK、IPA、`update.json`，以及存在对应上一版完整包时的 `.hdiff`。手动构建使用所选分支或标签的代码。

发布正式版时，在含有工作流的提交上创建并推送 `vMAJOR.MINOR.PATCH` 标签。版本号应高于当前 Release，主版本最多 4 位，次版本和补丁版本各最多 2 位。工作流在所有产物就绪后发布到 GitHub Releases。首个版本提供完整包，后续版本为上一份 Release 中同类的完整包生成差异包，并校验还原结果。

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

在 Onecha 进入 **设置 → 关于 → 检查更新**。应用读取公开 GitHub Release 上的 `update.json`。Android 优先使用与设备现有 APK 匹配、且比完整包更小的补丁。补丁校验或还原失败时，应用自动下载完整 APK，然后由 Android 系统确认安装。更早的版本可以直接通过完整包更新。

iOS 通过配置的 App Store、TestFlight 或无线分发入口更新。无线分发由 iOS 安装完整 IPA。iOS 的 `.hdiff` 可在外部用 `hpatchz 旧版.ipa 补丁.hdiff 新版.ipa` 还原完整包。未配置 iOS 分发入口时，「关于」页提供 GitHub Release 链接。
