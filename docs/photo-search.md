# Lightdesk 图片内容检索

Lightdesk 在当前目录或相机盘中直接按照片画面内容搜索（不再保留按文件名搜索）。首次建库覆盖当前来源的子目录，搜索时先应用侧栏的日期或文件夹筛选以及文件格式筛选。本地模式下建库和推理均在本机完成，原件始终只读。

## 跨平台模型架构

为了避免让普通桌面用户手动配置 Python 环境和转换权重，Lightdesk 将**推理运行时**与**纯模型权重**彻底解耦，并同时支持**本地多档预设**与**外部推理服务**：

1. **硬件自动探测与预设推荐**
   - 启动时按 OS / 架构 / 内存与 GPU 后端（macOS Metal、Windows/Linux Vulkan 或 CPU）自动给出推荐档位：
     - `< 12 GB` 内存：推荐「轻量快速（Q4_K_M）」且默认关闭精排；
     - `12–23 GB` 内存：推荐「均衡（Q8_0）」+「精排 2B 轻量（Q4_K_M）」；
     - `24–31 GB` 内存：推荐「高精度（F16）」+「精排 2B 标准（Q8_0）」；
     - `≥ 32 GB` 内存：推荐「高精度（F16）」+「精排 8B 专业（Q4_K_M）」。
   - 用户可在「照片索引与模型」弹窗中按需手动切换任意档位，超出建议内存时仅给出温和提示，不硬性拦截。

2. **运行时与模型权重解耦**
   - **推理运行时（平台相关）**：应用首次启用本地搜索时按 `GOOS/GOARCH/加速模式` 自动下载对应平台的预编译 `llama-server` 压缩包（macOS Metal、Windows Vulkan/CPU、Linux Vulkan/CPU），解压至应用缓存目录 `cache/runtime/`。
   - **模型权重（跨平台通用）**：纯 `.gguf` 文件默认存放在应用数据目录 `models/`，也支持切换至外接硬盘目录。外接盘上的纯权重目录可在 macOS / Windows / Linux 之间直接共享，无需重复下载。
   - **快速启动校验**：下载与离线导入时进行流式 SHA-256 校验并记录校验回执（`.lightdesk-verified.json`）；后续启动仅在文件大小或修改时间变化时重算哈希，避免每次启动全量读取数 GB 文件。

3. **二次精排（Reranker）独立开关**
   - 精排仅在搜索阶段对召回的 Top 20 候选照片临时打分，不写入向量库。
   - 因此开关精排或升级精排档位（2B → 8B）**无需重建照片向量索引**；关闭精排时召回结果直接输出为最终排序。
   - 精排推理模板由 Lightdesk 在运行时通过 `--chat-template-file` 注入，无需使用 Python 改写 GGUF 元数据。

4. **外部服务模式（Ollama / LM Studio / 局域网 GPU / OpenAI 兼容 API）**
   - 在设置的「外部服务」中手动填写服务地址和召回模型名，按需填写 API Key 和精排接口。
   - 点击「测试连接」会自动探测连通性、响应延迟与输出向量维度，并按 URL 自动区分本机/局域网与公网给出隐私提示。

## 向量与缓存设计

| 环节 | 实现 |
|---|---|
| 建库输入 | 每个文件独立索引，保留完整画幅。应用 EXIF 方向并生成最长边 512 px 的图像；RAW 优先使用相机内嵌 JPEG。 |
| 向量存储 | 支持多模型动态维度（SQLite 自动迁移旧版固定 8192 字节约束），L2 归一化后存小端 float32。 |
| 索引版本 | 仅对模型权重哈希与预处理/提示词规范签名，**不包含运行时二进制哈希**，升级运行时或跨平台复用模型时不失效。 |
| 历史缓存保留 | 切换召回模型后自动保留最近 1 份历史模型向量缓存（`maxRetainedVersions = 2`），切回时免重算；弹窗高级设置内支持一键清理旧缓存。 |
| 内存与降级保护 | macOS 通过 `dispatch_source_type_memorypressure`、Linux 通过 `/proc/meminfo`、Windows 通过 `GlobalMemoryStatusEx` 监测内存压力；自动模式下 GPU 启动失败时自动回退 CPU（`--gpu-layers 0`）。 |

## 配置文件位置

- 搜索配置保存于应用数据目录的 `search-config.json`（若存在旧版 `search-models.json`，启动时自动兼容迁移）。
- 向量数据库保存于 `cache/vectors.sqlite3`，与扫描索引 `cache/index.sqlite3` 同级。
- 环境变量覆盖（便于内网镜像或测试）：
  - `LIGHTDESK_MODEL_CATALOG`：指定自定义 `lightdesk-catalog.json` 路径；
  - `LIGHTDESK_MODEL_BASE_URL` / `LIGHTDESK_RUNTIME_BASE_URL`：覆盖模型与运行时下载基地址；
  - `LIGHTDESK_LLAMA_SERVER`：直接指定本机已安装的 `llama-server` 可执行文件路径。

## 维护者 / CI 模型发布流程

终端用户无需运行脚本。维护者或 CI 在发布模型资产时运行 `scripts/prepare-search-models.py` 一次性将官方权重转换为跨平台纯 `.gguf` 文件与 `lightdesk-catalog.json`，随后上传到 Hugging Face / ModelScope 或对象存储：

```sh
python3 scripts/prepare-search-models.py \
  --llama-source /path/to/llama.cpp \
  --llama-bin /path/to/llama-bin \
  --embedding /path/to/Qwen3-VL-Embedding-2B \
  --reranker /path/to/Qwen3-VL-Reranker-2B \
  /path/to/Lightdesk-Models-Release
```

生成的目录同样可直接作为 schema v2 离线模型目录，通过应用内「存储与高级设置 → 离线导入…」导入使用。
