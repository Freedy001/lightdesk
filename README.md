# Lightdesk（光桌）

使用 Go 和 [MyGo 原生 UI](https://github.com/egoist/mygo/blob/v0.10.0/docs/ui/README.md) 的本地图片和 RAW 查看器。浏览本地文件夹或相机磁盘，按拍摄日期查看、筛选并复制原始照片。

## 启动与打包

开发需要 Go 1.27.3 或更新版本。项目固定使用 MyGo v0.10.0。

```sh
go run .
# 开发时自动重启
go tool mygo dev
# 打包本机的 macOS 应用
go tool mygo build -skip-dmg
```

若启用内置 Google Drive OAuth 凭证，可将从 Google Cloud 导出的桌面端客户端 JSON 放到 `secrets/gdrive-client-secret.json`（已被 `.gitignore` 排除），使用脚本自动注入凭证：

```sh
./scripts/lightdesk.sh dev          # 热重载开发
./scripts/lightdesk.sh run          # 直接运行
./scripts/lightdesk.sh test         # 运行测试（默认 -race ./...）
./scripts/lightdesk.sh build        # 打包 macOS 应用（默认 -skip-dmg，传 --dmg 生成镜像）
```

在 Apple Silicon 上，应用输出到 `build/bin/darwin-arm64/Lightdesk.app`。ExifTool 用于读取拍摄日期和提取 RAW 内嵌 JPEG。可用 `brew install exiftool` 安装，图形应用也会搜索 `/opt/homebrew/bin/exiftool` 和 `/usr/local/bin/exiftool`。缺失时日期使用文件修改时间，RAW/HEIC 预览在 macOS 上尝试用系统解码。

## 代码结构

- `main.go` 初始化照片库并启动桌面应用。
- `internal/ui` 管理原生窗口、照片网格、选择、预览和复制队列交互。
- `internal/library` 提供照片扫描、元数据索引、预览提取和文件复制。

## 使用

1. 点击左侧「选择相机或文件夹」，从下拉菜单打开最近使用的目录，或点「选择新目录…」浏览本机文件夹或外接磁盘。程序保留最近 10 个成功打开的目录，启动时自动恢复上次打开的目录。连接 A7C 时，将相机的 USB 连接模式设为「海量存储器」，再点「连接 A7C」扫描 `/Volumes/Untitled`。目录枚举完成后，图片分批填入网格，已显示的图片可以先浏览和预览。
2. 按拍摄日期、文件夹或媒体类型筛选。「照片」包含 JPEG、PNG、HEIC 等图片格式，RAW 单独筛选。也可直接在顶部搜索框输入自然语言描述按画面内容查找照片。使用排序和缩略图大小控件调整浏览方式。点击明暗模式按钮右侧的相框按钮，可在真实比例和紧凑正方形之间切换，应用会记住上次选择。日期依次取 EXIF DateTimeOriginal、CreateDate、文件修改时间，使用修改时间的照片会标 `*`。保留相机记录的本地拍摄时间。
3. 单击选择，⌘/Ctrl 单击多选，Shift 单击连续选择。可从照片或网格空白处拖动框选，拖至边缘时滚动。⌘/Ctrl+A 选择当前筛选中的全部照片。网格按视口加载缩略图。
4. 双击照片或按空格预览，使用 ←/→ 切换，按 Esc 关闭。RAW 预览使用相机内嵌的 JPEG 并应用 EXIF 方向。
5. 选中照片后，右键选择「复制到目标文件夹…」或「复制到目标文件夹（按拍摄日期建子文件夹）…」。首次复制时会打开系统的目标文件夹选择器。复制期间可以从同一菜单追加照片。底栏显示进度和「取消复制」，取消时会保留已完成的文件。按 ⌘/Ctrl+C 可复制到剪贴板，再粘贴到 Finder 等支持文件粘贴的应用。
6. 右键拍摄日期可导出当天所有照片。⌘/Ctrl 单击选多个日期，或 Shift 单击选连续日期，随后右键其中一个已选日期，选择「导出所选」。日期导出按 `YYYY-MM-DD` 建立子文件夹。

在左侧可切换「拍摄时间」和「文件夹」。文件夹页显示当前照片来源的目录树，展开箭头可浏览子目录，点文件夹名查看这一层的照片。右键文件夹可选择「重命名…」。「全部照片」清除当前标签的筛选。


### macOS 视频和系统照片图库

网格可浏览 MOV 和 MP4，选「视频」可单独筛选。双击进入窗口内的播放器，空格播放或暂停，拖动进度条跳转，可在播放控件中调节音量。预览栏可切换前后项目，Esc 返回网格。

从打包后的 `Lightdesk.app` 打开左侧来源菜单，选择「系统照片图库」并允许访问。可按日期、相簿或收藏浏览照片和视频。通过照片右键菜单保存原始文件，或按 ⌘C 复制到剪贴板。实况照片会复制静态原图。iCloud 项目会在需要时下载。系统图库的缩略图和照片预览缓存于内存。

Lightdesk 使用 macOS 当前指定的系统照片图库。若要浏览外接盘上的图库，请先在 Apple「照片」中打开它，并通过「设置 → 通用 → 用作系统照片图库」指定；iCloud 照片由 Apple「照片」管理。

### 按内容搜索

打开照片来源后，顶部搜索框直接用于按画面内容描述搜索照片。首次使用时，顶部引导条会根据本机内存与显卡自动推荐合适的本地档位，点击「一键启用推荐」即可自动下载对应平台运行时与模型权重；也可以点击搜索栏右侧的模型胶囊打开「照片索引与模型」弹窗，手动切换「轻量快速 / 均衡 / 高精度」档位、独立开关二次精排（无需重建索引）、指定外接盘存储或离线导入目录，或切换为 Ollama / LM Studio / 局域网 GPU / OpenAI 兼容外部服务。

向量记录保存在现有缓存目录的 `vectors.sqlite3`，与 `index.sqlite3` 同级，支持多模型动态维度与历史模型缓存保留。

系统照片图库也可按画面描述搜索。配置模型后，选择「开始建库」索引已授权的图库照片。各相簿共用同一份索引，搜索范围随当前相簿和日期筛选变化。建库使用 PhotoKit 提供的缩放图像，iCloud 照片会按需加载。选择远程模型时，图片预览和搜索词发送到配置的服务。视频可照常浏览和播放。

## 文件保护

- 来源文件只读。扫描跳过隐藏目录和符号链接，支持 JPEG、PNG、GIF、WebP、BMP、TIFF、HEIC/HEIF、ARW 和 DNG。GIF 预览显示首帧。
- 同名目标一律跳过。目标目录须在当前来源之外，日期子目录不能通过符号链接指向其他位置。
- 复制分块执行。失败或取消时清理当前未完成文件，已完成的文件保留。优先通过硬链接原子发布。FAT/exFAT 使用独占创建，强制结束进程可能留下未完成文件。
- macOS 的应用数据目录为 `~/Library/Application Support/lightdesk/`。外观、最近来源、窗口状态和模型包位置保存在这里。扫描索引 `index.sqlite3` 和向量库 `vectors.sqlite3` 保存在 `cache/`，JPG 网格缩略图及 RAW、HEIC 预览保存在 `cache/images/`。
- 扫描索引按文件大小与修改时间复用拍摄元数据。macOS 使用 Image I/O 生成 JPG 缩略图，ARW 优先直接读取已索引的内嵌 JPEG。
- 扫描元数据和图片缓存保留 30 天，期限由 `internal/library/cache.go` 中的 `CacheRetentionDays` 定义。每次启动自动清理过期项。扫描元数据按最近一次成功纳入扫描的时间计，图片按生成时间计。
- 更换设备或添加照片后可手动重新扫描。

## 验证

```sh
go test -race ./...
# 在 macOS 桌面环境中用 FFmpeg 生成视频样本并验证系统解码
LIGHTDESK_TEST_NATIVE_VIDEO=1 go test ./internal/library -run TestLocalVideoScanCoverAndCopy
go vet ./...

# 可选真实相机只读测试
A7C_TEST_SOURCE=/Volumes/Untitled/DCIM go test -v ./internal/library -run 'TestConnected'
```

界面集成测试使用 MyGo 的无窗口测试器和临时照片样本，覆盖原生网格、选择、预览、复制和筛选。真实相机测试只读取来源文件，缓存保存在临时目录。
