# Lightdesk 图片内容检索

Lightdesk 在当前目录或相机盘中按照片内容搜索。首次建库覆盖当前来源的子目录，搜索时先应用侧栏的日期或文件夹筛选以及文件格式筛选。建库和推理都在本地，只读访问照片原件。

## 向量设计

| 环节 | 实现 |
|---|---|
| 建库输入 | 每个文件独立索引，保留完整画幅。Image I/O 应用 EXIF 方向并生成最长边 512 px 的图像。RAW 优先使用相机内嵌 JPEG。 |
| 向量 | Qwen3-VL-Embedding-2B F16，配套 F16 视觉投影。完整 2048 维，最后一个有效 token 池化，L2 归一化后存小端 float32。 |
| 持久化 | `vectors.sqlite3` 位于 `Library` 的缓存目录，与 `index.sqlite3` 同级。默认路径是 `~/Library/Caches/a7c-browser/vectors.sqlite3`。每张的向量净尺寸为 8 KiB，5 万张约 391 MiB。 |
| 维护 | 来源身份、相对路径及索引版本组成主键，文件大小或修改时间变化后重算。分批提交支持断点续建，清理缺失照片前要求目录扫描完整。缓存文件缺失后可重新建立索引。 |
| 召回 | 中文等描述通过同一模型编码。读取筛选范围中版本匹配的向量，计算余弦相似度并返回最多 20 张候选。 |
| 精排 | Reranker-2B Q8_0 使用 F16 视觉投影，对描述和最长边 1024 px 的候选照片直接打分。每批最多 4 张，全部结束后一次更新顺序，同分沿用召回顺序。 |

索引版本覆盖运行时、Embedding 权重与投影、模板和预处理。新的索引版本可边建边搜，处理完成后清理旧向量。精排超时、失败或手动停止时，网格保留初步结果。

## UI 设计

```text
照片资料库      [按文件名 | 按内容]
[全部 RAW JPEG 其他] [描述照片…                         ] [搜索]
已索引 18,420 / 20,131    仅搜索已建库照片        [暂停建库] [索引详情]
初步结果 20 张 · 正在精排 8 / 20                [停止精排]

日期、文件夹与格式筛选       [照片] [照片] [照片] [照片]
```

- 用 `⌘F` 聚焦当前模式的输入框。按内容搜索时按回车或点击「搜索」。修改筛选会重新运行已提交的描述。
- 索引详情显示覆盖率、模型包路径和失败照片的重试入口。磁盘断开时显示「重新连接」。
- 最终排序保留已选照片、预览对象和滚动位置。框选结束后再应用延迟的排序。复制沿用现有照片 ID。

## 准备模型包

从「按内容」打开「索引详情」，导入包含 `lightdesk-models.json` 的目录。应用校验模型文件和推理运行时，然后按需启动。模型文件较大，可保存在本机或外接盘。

用官方检查点生成模型包时，准备以下版本。

| 文件 | 固定版本 |
|---|---|
| llama.cpp 源码 | [v1.1.0](https://github.com/ggml-org/llama.cpp/releases/tag/v1.1.0) |
| ARM64 运行时 | [b12774 macOS ARM64](https://github.com/ggml-org/llama.cpp/releases/download/b12774/llama-b12774-bin-macos-arm64.tar.gz)，解压后包含 `llama-server`、`llama-quantize` 及 dylib |
| Embedding 检查点 | [Qwen3-VL-Embedding-2B](https://huggingface.co/Qwen/Qwen3-VL-Embedding-2B/tree/9f2f7e710d6d81056aa5c0a4f04764fec6bb7bda) |
| Reranker 检查点 | [Qwen3-VL-Reranker-2B](https://huggingface.co/Qwen/Qwen3-VL-Reranker-2B/tree/4bd860ac4f15ad1897a214615cccc700f8f71818) |

在 Python 虚拟环境安装 llama.cpp 源码中 `requirements/requirements-convert_hf_to_gguf.txt` 的依赖。下载两个目录后从 Lightdesk 仓库运行下面命令，将路径替换为本机实际位置。

```sh
python scripts/prepare-search-models.py \
  --llama-source /path/to/llama.cpp-1.1.0 \
  --llama-bin /path/to/llama-b12774 \
  --embedding /path/to/Qwen3-VL-Embedding-2B \
  --reranker /path/to/Qwen3-VL-Reranker-2B \
  /path/to/Lightdesk-Search-Models
```

建库优先使用 Embedding，前台查询可以在单张照片完成后接手推理。正常内存压力下复用已加载模型，精排空闲 60 秒后卸载。内存警告时暂停建库并切换为单模型驻留。临界压力时释放模型。8B 精排留待 16 GB 真机验证。 [Apple 内存压力事件](https://developer.apple.com/documentation/dispatch/dispatch_source_type_memorypressure)

## 验收

自动化测试覆盖同目录建库、Top 20、先筛选再召回、精排失败时保留初步结果、增量更新、模型版本切换和选中照片的一致性。

在 16 GB M4 上，使用官方 llama.cpp 和小型测试权重验证了文本与图像向量、图像精排及模型卸载。3 万条合成向量的 SQLite 读取和精确打分在三次测试中耗时 636–645 毫秒。正式 2B 权重下载超时，完整模型的质量和端到端性能待验收。

生成模型包后，可在桌面 Mac 上验证本地进程、2048 维向量及候选图片精排调用。

```sh
LIGHTDESK_TEST_MODEL_PACK=/path/to/Lightdesk-Search-Models \
  go test -v ./internal/search -run '^TestLocalModelPack$'
```

真机基准使用至少 100 条标注查询和 1 万、3 万、5 万规模的图库。目标 `Recall@20 ≥ 90%`，至少 40 条多条件查询的精排 `nDCG@10` 提升 0.05。3 万张图库热态初步结果目标 P95 ≤ 1.5 秒，精排目标 P95 ≤ 20 秒，同时记录冷启动、建库吞吐、内存占用和 Swap 变化。
