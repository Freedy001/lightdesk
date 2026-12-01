#!/usr/bin/env python3
"""Maintainer / CI tool to convert official Qwen3-VL checkpoints into platform-independent GGUF assets.

End users do NOT run this script. Maintainers or CI run it once per model release, then upload the
generated .gguf files and lightdesk-catalog.json to Hugging Face, ModelScope, or an object store so
Lightdesk can download them directly on macOS, Windows, and Linux.
"""

import argparse
import hashlib
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path

EMBEDDING_SHA256 = "c73fa9caeddeb3ff831d46c085a7a5708343248ca777e90f2d486964464509c1"
RERANKER_2B_SHA256 = "466ec01961061e9d7f804b4fb1625fb6f406106cd1567e026096d4736fa9d5b9"


def sha256(path: Path) -> str:
    with path.open("rb") as file:
        return hashlib.file_digest(file, "sha256").hexdigest()


def file_entry(filename: str, role: str, path: Path) -> dict:
    return {
        "filename": filename,
        "role": role,
        "size_bytes": path.stat().st_size,
        "sha256": sha256(path),
        "repo_path": filename,
    }


def artifact_entry(root: Path, path: Path) -> dict:
    return {"path": path.relative_to(root).as_posix(), "sha256": sha256(path)}


def find_quantize(llama_bin: Path) -> Path:
    for name in ("llama-quantize", "llama-quantize.exe"):
        candidate = llama_bin / name
        if candidate.is_file():
            return candidate
    raise ValueError(f"在 {llama_bin} 中未找到 llama-quantize")


def convert_f16(llama_source: Path, checkpoint: Path, output: Path, *extra: str) -> None:
    subprocess.run(
        [sys.executable, llama_source / "convert_hf_to_gguf.py", checkpoint, "--outfile", output, "--outtype", "f16", *extra],
        check=True,
    )


def quantize_gguf(quantize_bin: Path, src_f16: Path, dst: Path, quant: str) -> None:
    subprocess.run([quantize_bin, src_f16, dst, quant], check=True)


def verify_checkpoint(path: Path, expected_sha: str, skip_verify: bool) -> None:
    if skip_verify or not expected_sha:
        return
    weights = path / "model.safetensors"
    if not weights.is_file():
        return
    if sha256(weights) != expected_sha:
        raise ValueError(f"官方权重校验失败：{path}")


def build_release(args: argparse.Namespace) -> None:
    output = args.output.resolve()
    if output.exists():
        raise ValueError(f"输出目录已存在：{output}")

    quantize_bin = find_quantize(args.llama_bin)
    verify_checkpoint(args.embedding, EMBEDDING_SHA256, args.skip_verify)
    if args.reranker:
        verify_checkpoint(args.reranker, RERANKER_2B_SHA256, args.skip_verify)

    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".lightdesk-release-", dir=output.parent) as temp:
        scratch = Path(temp)
        out_dir = scratch / "models"
        out_dir.mkdir(parents=True)

        # 1. Convert shared embedding projector + F16 / Q8_0 / Q4_K_M weights (all platform-independent GGUF).
        embed_f16 = out_dir / "Qwen3-VL-Embedding-2B-F16.gguf"
        embed_q8 = out_dir / "Qwen3-VL-Embedding-2B-Q8_0.gguf"
        embed_q4 = out_dir / "Qwen3-VL-Embedding-2B-Q4_K_M.gguf"
        embed_proj = out_dir / "mmproj-Embedding-2B-F16.gguf"

        convert_f16(args.llama_source, args.embedding, embed_f16)
        convert_f16(args.llama_source, args.embedding, embed_proj, "--mmproj")
        quantize_gguf(quantize_bin, embed_f16, embed_q8, "Q8_0")
        quantize_gguf(quantize_bin, embed_f16, embed_q4, "Q4_K_M")

        proj_entry = file_entry(embed_proj.name, "projector", embed_proj)
        tiers = [
            {
                "id": "lite",
                "name": "轻量快速",
                "engine": "llama.cpp",
                "model_name": "Qwen3-VL-Embedding-2B · Q4_K_M",
                "dimensions": 2048,
                "embed_side": 512,
                "size_bytes": embed_q4.stat().st_size + embed_proj.stat().st_size,
                "estimated_ram_gb": 2.2,
                "speed_hint": "建库快，低内存友好",
                "description": "4-bit 量化体积小、内存占用低，8 GB 轻薄本与核显/CPU 也能流畅运行",
                "files": [file_entry(embed_q4.name, "weights", embed_q4), proj_entry],
            },
            {
                "id": "balanced",
                "name": "均衡",
                "engine": "llama.cpp",
                "model_name": "Qwen3-VL-Embedding-2B · Q8_0",
                "dimensions": 2048,
                "embed_side": 512,
                "size_bytes": embed_q8.stat().st_size + embed_proj.stat().st_size,
                "estimated_ram_gb": 3.4,
                "speed_hint": "精度与速度均衡",
                "description": "中文长句、情绪、光影与复杂场景理解出色，16 GB 设备的甜点档位",
                "files": [file_entry(embed_q8.name, "weights", embed_q8), proj_entry],
            },
            {
                "id": "pro",
                "name": "高精度",
                "engine": "llama.cpp",
                "model_name": "Qwen3-VL-Embedding-2B · F16",
                "dimensions": 2048,
                "embed_side": 512,
                "size_bytes": embed_f16.stat().st_size + embed_proj.stat().st_size,
                "estimated_ram_gb": 5.8,
                "speed_hint": "无量化损失，适合大内存/独显",
                "description": "完整 F16 权重精度，配合高档精排提供最高语义召回与排序准确度",
                "files": [file_entry(embed_f16.name, "weights", embed_f16), proj_entry],
            },
        ]

        # 2. Optional 2B and 8B rerankers (standard GGUF; Lightdesk supplies the rerank template at runtime).
        rerankers = []
        default_rerank_pack = None
        if args.reranker:
            rr_f16 = scratch / "reranker-2b-f16.gguf"
            rr_q8 = out_dir / "Qwen3-VL-Reranker-2B-Q8_0.gguf"
            rr_q4 = out_dir / "Qwen3-VL-Reranker-2B-Q4_K_M.gguf"
            rr_proj = out_dir / "mmproj-Reranker-2B-F16.gguf"
            convert_f16(args.llama_source, args.reranker, rr_f16)
            convert_f16(args.llama_source, args.reranker, rr_proj, "--mmproj")
            quantize_gguf(quantize_bin, rr_f16, rr_q8, "Q8_0")
            quantize_gguf(quantize_bin, rr_f16, rr_q4, "Q4_K_M")

            rr_proj_entry = file_entry(rr_proj.name, "projector", rr_proj)
            rerankers.extend([
                {
                    "id": "rerank-2b-q4",
                    "name": "精排 2B · 轻量",
                    "quant": "Q4_K_M",
                    "model_name": "Qwen3-VL-Reranker-2B · Q4_K_M",
                    "rerank_side": 1024,
                    "size_bytes": rr_q4.stat().st_size + rr_proj.stat().st_size,
                    "estimated_ram_gb": 2.0,
                    "files": [file_entry(rr_q4.name, "weights", rr_q4), rr_proj_entry],
                },
                {
                    "id": "rerank-2b-q8",
                    "name": "精排 2B · 标准",
                    "quant": "Q8_0",
                    "model_name": "Qwen3-VL-Reranker-2B · Q8_0",
                    "rerank_side": 1024,
                    "size_bytes": rr_q8.stat().st_size + rr_proj.stat().st_size,
                    "estimated_ram_gb": 2.9,
                    "files": [file_entry(rr_q8.name, "weights", rr_q8), rr_proj_entry],
                },
            ])
            default_rerank_pack = {
                "weights": artifact_entry(out_dir, rr_q8),
                "projector": artifact_entry(out_dir, rr_proj),
            }

        if args.reranker_8b:
            rr8_f16 = scratch / "reranker-8b-f16.gguf"
            rr8_q4 = out_dir / "Qwen3-VL-Reranker-8B-Q4_K_M.gguf"
            rr8_proj = out_dir / "mmproj-Reranker-8B-F16.gguf"
            convert_f16(args.llama_source, args.reranker_8b, rr8_f16)
            convert_f16(args.llama_source, args.reranker_8b, rr8_proj, "--mmproj")
            quantize_gguf(quantize_bin, rr8_f16, rr8_q4, "Q4_K_M")
            rerankers.append({
                "id": "rerank-8b-q4",
                "name": "精排 8B · 专业",
                "quant": "Q4_K_M",
                "model_name": "Qwen3-VL-Reranker-8B · Q4_K_M",
                "rerank_side": 1024,
                "size_bytes": rr8_q4.stat().st_size + rr8_proj.stat().st_size,
                "estimated_ram_gb": 6.4,
                "files": [
                    file_entry(rr8_q4.name, "weights", rr8_q4),
                    file_entry(rr8_proj.name, "projector", rr8_proj),
                ],
            })

        # 3. Emit catalog manifest for hosting (HF / ModelScope / custom CDN) + schema v2 offline manifest.
        catalog = {
            "model_base_hf": args.hf_base,
            "model_base_ms": args.ms_base,
            "tiers": tiers,
            "rerankers": rerankers,
        }
        (out_dir / "lightdesk-catalog.json").write_text(json.dumps(catalog, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

        offline_manifest = {
            "schema": 2,
            "dimensions": 2048,
            "embed_side": 512,
            "rerank_side": 1024,
            "embedding": {
                "weights": artifact_entry(out_dir, embed_q8),
                "projector": artifact_entry(out_dir, embed_proj),
            },
        }
        if default_rerank_pack:
            offline_manifest["reranker"] = default_rerank_pack
        (out_dir / "lightdesk-models.json").write_text(json.dumps(offline_manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

        out_dir.rename(output)
    print(output)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--llama-source", required=True, type=Path, help="llama.cpp source directory containing convert_hf_to_gguf.py")
    parser.add_argument("--llama-bin", required=True, type=Path, help="Directory containing llama-quantize")
    parser.add_argument("--embedding", required=True, type=Path, help="Qwen3-VL-Embedding-2B checkpoint directory")
    parser.add_argument("--reranker", type=Path, help="Optional Qwen3-VL-Reranker-2B checkpoint directory")
    parser.add_argument("--reranker-8b", type=Path, help="Optional Qwen3-VL-Reranker-8B checkpoint directory")
    parser.add_argument("--hf-base", default="https://huggingface.co/lightdesk/search-models/resolve/main")
    parser.add_argument("--ms-base", default="https://modelscope.cn/models/lightdesk/search-models/resolve/master")
    parser.add_argument("--skip-verify", action="store_true", help="Skip official checkpoint SHA-256 verification")
    parser.add_argument("output", type=Path, help="Destination directory for pure platform-independent GGUF assets")
    args = parser.parse_args()
    for name in ("llama_source", "llama_bin", "embedding", "reranker", "reranker_8b"):
        value = getattr(args, name)
        if value is not None:
            setattr(args, name, value.resolve())
    try:
        build_release(args)
    except (OSError, ValueError, subprocess.CalledProcessError) as err:
        parser.exit(1, f"{err}\n")


if __name__ == "__main__":
    main()
