# A7C Browser

使用 Go 和 [MyGo 原生 UI](https://github.com/egoist/mygo/blob/v0.10.0/docs/ui/README.md) 的桌面照片浏览器。读取已挂载的相机磁盘或本地文件夹，按 EXIF 拍摄日期浏览并复制原始照片。

## 启动与打包

开发需要 Go 1.27.3 或更新版本。项目固定使用 MyGo v0.10.0。

```sh
go run .
# 开发时自动重启
go tool mygo dev
# 打包本机的 macOS 应用
go tool mygo build -skip-dmg
```

在 Apple Silicon 上，应用输出到 `build/bin/darwin-arm64/A7C Browser.app`。ExifTool 用于读取拍摄日期和提取 RAW 内嵌 JPEG。可用 `brew install exiftool` 安装，图形应用也会搜索 `/opt/homebrew/bin/exiftool` 和 `/usr/local/bin/exiftool`。缺失时日期使用文件修改时间，RAW/HEIC 预览在 macOS 上尝试用系统解码。

## 代码结构

- `main.go` 初始化照片库并启动桌面应用。
- `internal/ui` 管理原生窗口、照片网格、选择、预览和复制队列交互。
- `internal/server` 提供照片扫描、元数据索引、预览提取和文件复制。

## 使用

1. 将 A7C 的 USB 连接模式设为「海量存储器」。点「连接 A7C」扫描 `/Volumes/Untitled`，或在「照片来源」选择其他卷或本地文件夹。目录枚举结束后，全部照片视图按总数显示占位相框。首次读 EXIF 时先处理 8 张，后续每批最多处理 32 张。照片陆续填入网格，已显示的照片可以先浏览和预览。
2. 按日期、文件名或 RAW/JPEG/其他类型筛选，使用排序和缩略图大小控件调整浏览方式。日期依次取 EXIF DateTimeOriginal、CreateDate、文件修改时间，使用修改时间的照片会标 `*`。保留相机记录的本地拍摄时间。
3. 单击选择，⌘/Ctrl 单击多选，Shift 单击连续选择。可从照片或网格空白处拖动框选，拖至边缘时滚动。⌘/Ctrl+A 选择当前筛选中的全部照片。网格按视口加载缩略图。
4. 双击照片或按空格预览，使用 ←/→ 切换，按 Esc 关闭。RAW 预览使用相机内嵌的 JPEG 并应用 EXIF 方向。
5. 在底栏选择复制目标，点击「复制所选」或按 ⌘/Ctrl+C 开始复制。首次复制时会打开系统的目标文件夹选择器。底栏同一行显示复制目标、进度、当前有效传输速度、预计剩余时间和「取消复制」，也可以继续选择照片并点击「追加复制」。取消会停止当前复制并清空尚未开始的队列，已复制完成的文件会保留。
6. 右键拍摄日期可导出当天所有照片。⌘/Ctrl 单击选多个日期，或 Shift 单击选连续日期，随后右键其中一个已选日期，选择「导出所选」。日期导出按 `YYYY-MM-DD` 建立子文件夹。

## 文件保护

- 来源文件只读。扫描跳过隐藏目录和符号链接，支持 ARW、DNG、JPEG、HEIC/HEIF 和 PNG。
- 同名目标一律跳过。目标目录须在当前来源之外，日期子目录不能通过符号链接指向其他位置。
- 复制分块执行。失败或取消时清理当前未完成文件，已完成的文件保留。优先通过硬链接原子发布。FAT/exFAT 使用独占创建，强制结束进程可能留下未完成文件。
- 本地缓存目录为 `~/Library/Caches/a7c-browser/`。扫描索引保存到 SQLite，文件大小及修改时间相同的照片复用拍摄元数据。RAW 和 HEIC 的预览也保存在此目录，ARW 优先直接读取已索引的内嵌 JPEG。
- 缓存保留 30 天，期限由 `internal/server/cache.go` 中的 `CacheRetentionDays` 定义。每次启动自动清理过期项。扫描索引按最近一次成功纳入扫描的时间计，预览按生成时间计。
- 更换设备或添加照片后可手动重新扫描。

## 验证

```sh
go test -race ./...
go vet ./...

# 可选真实相机只读测试
A7C_TEST_SOURCE=/Volumes/Untitled/DCIM go test -v ./internal/server -run 'TestConnected'
```

界面集成测试使用 MyGo 的无窗口测试器和临时照片样本，覆盖原生网格、选择、预览、复制和筛选。真实相机测试只读取来源文件，缓存保存在临时目录。
