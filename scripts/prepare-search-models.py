#!/usr/bin/env python3
"""Build a Lightdesk model pack from pinned Qwen and llama.cpp releases."""

import argparse
import hashlib
import json
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

RUNTIME_TAG = "v1.1.0"
RUNTIME_COMMIT = "171527522"
EMBEDDING_SHA256 = "c73fa9caeddeb3ff831d46c085a7a5708343248ca777e90f2d486964464509c1"
RERANKER_SHA256 = "466ec01961061e9d7f804b4fb1625fb6f406106cd1567e026096d4736fa9d5b9"
RERANK_TEMPLATE = (
    '<|im_start|>system\nJudge whether the Document meets the requirements based on the Query and the Instruct provided. '
    'Note that the answer can only be "yes" or "no".<|im_end|>\n'
    '<|im_start|>user\n<Instruct>: Decide whether the photograph matches the visible subjects, attributes, actions and setting in the description.\n'
    '<Query>: {query}\n<Document>: {document}<|im_end|>\n'
    '<|im_start|>assistant\n<think>\n\n</think>\n\n'
)


def sha256(path: Path) -> str:
    with path.open("rb") as file:
        return hashlib.file_digest(file, "sha256").hexdigest()


def record(root: Path, path: Path) -> dict:
    return {"path": path.relative_to(root).as_posix(), "sha256": sha256(path)}


def convert(source: Path, checkpoint: Path, output: Path, *args: str) -> None:
    subprocess.run(
        [sys.executable, source / "convert_hf_to_gguf.py", checkpoint, "--outfile", output, "--outtype", "f16", *args],
        check=True,
    )


def prepare(args: argparse.Namespace) -> None:
    output = args.output.resolve()
    if output.exists():
        raise ValueError(f"输出目录已存在：{output}")
    server = args.llama_bin / "llama-server"
    quantize = args.llama_bin / "llama-quantize"
    version = subprocess.run([server, "--version"], check=True, text=True, capture_output=True)
    if RUNTIME_COMMIT not in version.stdout + version.stderr:
        raise ValueError(f"需要 llama.cpp {RUNTIME_TAG} 对应的 ARM64 构建")
    for path, expected in ((args.embedding, EMBEDDING_SHA256), (args.reranker, RERANKER_SHA256)):
        if sha256(path / "model.safetensors") != expected:
            raise ValueError(f"官方权重校验失败：{path}")

    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".lightdesk-models-", dir=output.parent) as temp:
        scratch = Path(temp)
        pack = scratch / "pack"
        runtime = pack / "runtime"
        runtime.mkdir(parents=True)
        shutil.copy2(server, runtime / server.name)
        libraries = []
        for library in sorted(args.llama_bin.glob("*.dylib")):
            target = runtime / library.name
            shutil.copy2(library, target, follow_symlinks=False)
            libraries.append(target)
        subprocess.run([runtime / server.name, "--version"], check=True)

        embed = pack / "Qwen3-VL-Embedding-2B-F16.gguf"
        embed_vision = pack / "mmproj-Embedding-2B-F16.gguf"
        rerank = pack / "Qwen3-VL-Reranker-2B-Q8_0.gguf"
        rerank_vision = pack / "mmproj-Reranker-2B-F16.gguf"
        unquantized = scratch / "reranker-f16.gguf"
        quantized = scratch / "reranker-q8.gguf"
        convert(args.llama_source, args.embedding, embed)
        convert(args.llama_source, args.embedding, embed_vision, "--mmproj")
        convert(args.llama_source, args.reranker, unquantized)
        convert(args.llama_source, args.reranker, rerank_vision, "--mmproj")
        subprocess.run([quantize, unquantized, quantized, "Q8_0"], check=True)

        # The endpoint uses the named rerank template from the GGUF metadata.
        metadata = args.llama_source / "gguf-py" / "gguf" / "scripts" / "gguf_new_metadata.py"
        template = json.dumps([{"name": "rerank", "template": RERANK_TEMPLATE}])
        subprocess.run([sys.executable, metadata, quantized, rerank, "--chat-template", template], check=True)
        manifest = {
            "schema": 1,
            "llama_cpp": RUNTIME_TAG,
            "server": record(pack, runtime / server.name),
            "libraries": [record(pack, library) for library in libraries],
            "embedding": {"weights": record(pack, embed), "projector": record(pack, embed_vision)},
            "reranker": {"weights": record(pack, rerank), "projector": record(pack, rerank_vision)},
        }
        (pack / "lightdesk-models.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
        pack.rename(output)
    print(output)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--llama-source", required=True, type=Path)
    parser.add_argument("--llama-bin", required=True, type=Path)
    parser.add_argument("--embedding", required=True, type=Path)
    parser.add_argument("--reranker", required=True, type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    for name in ("llama_source", "llama_bin", "embedding", "reranker"):
        setattr(args, name, getattr(args, name).resolve())
    try:
        prepare(args)
    except (OSError, ValueError, subprocess.CalledProcessError) as err:
        parser.exit(1, f"{err}\n")


if __name__ == "__main__":
    main()
