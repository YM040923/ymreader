# 折角 Next · YMReader 客户端

折角 Next 是独立的 Flutter 客户端，以作品书架和详情阅读为主。它使用 YMReader 原生接口，与[折角](../flutter_app/README.md)分开构建，也不是 [Fushi / Mihon 扩展](../fushi-source/README.md)。设计与部分组件参考了 Fushi，详见[本模块声明](./THIRD_PARTY_NOTICES.md)及[仓库第三方许可](../THIRD_PARTY_NOTICES.md)。

## 连接与安装

服务器地址填 YMReader 首页地址，包含实际子路径，不加 `/api` 或 `/upstream`。不同客户端本地缓存独立；跨端续读依赖同一账号及已提交的进度。请以源码和实际安装版本为准，目录存在不代表已有正式 APK。

Next 使用 `com.nowen.reader.zhejiao`；折角新安装使用 `com.ymreader.zhejiao`，原版为 `com.nowen.reader`。旧版 Next 若采用调试签名，不能用另一签名直接覆盖升级。先核对已同步的阅读记录，保存仍需保留的本地数据，不要为尝试安装直接卸载旧版。

## Android 本地构建

安装 Flutter 和 Android 工具链后，从仓库根目录执行：

```sh
cd zhejiao_app
flutter pub get
flutter analyze --no-fatal-infos --no-fatal-warnings
flutter test
flutter run
```

调试可用 `flutter build apk --debug`。正式打包前，在本机的 `android/key.properties` 配置 Next 的私有发布签名，字段为 `storeFile`、`storePassword`、`keyAlias`、`keyPassword`。`storeFile` 可用绝对路径或相对 `android/app/` 的路径。配置、密钥库和密码不得提交或写入日志。

正式构建使用 `flutter build apk --release` 或 `flutter build appbundle --release`。缺少发布签名时构建停止，不回退到调试签名。后续覆盖升级须使用同一签名。根仓库的 Android 发布流程面向折角，不自动发布 Next。
