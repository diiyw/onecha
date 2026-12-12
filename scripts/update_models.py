"""Build the Models.dev catalog and package provider logos from LobeHub."""

import argparse
import base64
import hashlib
from http.client import HTTPException
import io
import json
from pathlib import Path
import re
import sys
import tarfile
import tempfile
import time
from urllib.request import Request, urlopen


SOURCE = "https://models.dev/models.json?type=all"
ICONS = "https://registry.npmjs.org/@lobehub/icons-static-png"
ROOT = Path(__file__).resolve().parents[1]
CHAT = ROOT / "resources/chat"
TARGET = CHAT / "models.json"
LOGOS = CHAT / "logos"
LOGO_ALIASES = {
    "allenai": "ai2",
    "amazon": "aws",
    "arcee-ai": "arcee",
    "black-forest-labs": "bfl",
    "bytedance-seed": "bytedance",
    "inclusionai": "ling",
    "meituan": "longcat",
    "moonshotai": "moonshot",
    "rekaai": "reka",
    "typesafe": "typesafeai",
    "xiaomi": "xiaomimimo",
    "zhipuai": "zhipu",
}


def download(url, allow_stale, *, binary=False):
    request = Request(url, headers={"User-Agent": "Onecha/1.0"})
    attempts = 1 if allow_stale else 3
    for attempt in range(attempts):
        try:
            with urlopen(request, timeout=8 if allow_stale else 15) as response:
                return response.read() if binary else json.load(response)
        except (OSError, HTTPException, json.JSONDecodeError) as error:
            if allow_stale:
                print(f"Warning: {url}: {error}. Using local resources.", file=sys.stderr)
                return None
            if attempt + 1 == attempts:
                raise
            time.sleep(attempt + 1)


def build_catalog(source):
    if not isinstance(source, dict) or not source:
        raise ValueError("Expected a non-empty Models.dev catalog")
    models = {}
    seen = set()
    for name, model in source.items():
        provider, _, model_id = name.partition("/")
        if not provider or not model_id or "/" in model_id or model["id"] != name:
            raise ValueError(f"Invalid model ID: {name!r}")
        # The Go catalog looks up short IDs case-insensitively.
        if model_id.lower() in seen:
            raise ValueError(f"Duplicate short model ID: {model_id}")
        seen.add(model_id.lower())
        limit = model["limit"]
        if not isinstance(limit, dict):
            raise ValueError(f"Invalid token limits for {name}")
        context = limit.get("context")
        input_limit = limit.get("input")
        limits = {
            "context": context,
            "input": input_limit if input_limit is not None else context,
            "output": limit.get("output"),
        }
        if any(n is not None and (type(n) is not int or n < 0) for n in limits.values()):
            raise ValueError(f"Invalid token limits for {name}")
        models[model_id] = {
            "id": model_id,
            "provider": provider,
            "limit": limits,
            "modalities": model["modalities"],
            "reasoning": model["reasoning"],
        }
    return models


def write_changed(target, data):
    if target.exists() and target.read_bytes() == data:
        return
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=target.parent) as directory:
        path = Path(directory) / target.name
        path.write_bytes(data)
        path.replace(target)


def icon_package(allow_stale):
    package = download(f"{ICONS}/latest", allow_stale)
    if package is None:
        return None
    checksum = package["dist"]["integrity"]
    cache = ROOT / "dist/lobehub-icons.tgz"

    def verified(data):
        digest = base64.b64encode(hashlib.sha512(data).digest()).decode()
        return checksum == "sha512-" + digest

    if cache.is_file():
        data = cache.read_bytes()
        if verified(data):
            return data
    url = f"{ICONS}/-/icons-static-png-{package['version']}.tgz"
    data = download(url, allow_stale, binary=True)
    if data is None:
        return None
    if not verified(data):
        raise ValueError("LobeHub icon package checksum mismatch")
    write_changed(cache, data)
    return data


def logo_candidates(provider):
    names = [provider, provider.replace("-", ""), LOGO_ALIASES.get(provider)]
    for suffix in ("-color", "-brand-color", ""):
        for name in names:
            if name:
                yield f"package/light/{name}{suffix}.png"


def provider_logos(package, providers):
    candidates = {
        provider: list(logo_candidates(provider)) for provider in sorted(providers)
        if re.fullmatch(r"[a-z0-9][a-z0-9._-]*", provider)
    }
    wanted = {name for names in candidates.values() for name in names}
    files = {}
    with tarfile.open(fileobj=io.BytesIO(package), mode="r|gz") as archive:
        for item in archive:
            if item.isfile() and item.name in wanted:
                data = archive.extractfile(item).read()
                if not data.startswith(b"\x89PNG\r\n\x1a\n"):
                    raise ValueError(f"Invalid PNG in {item.name}")
                files[item.name] = data
    logos = {}
    for provider, names in candidates.items():
        for name in names:
            if name in files:
                logos[provider] = files[name]
                break
    if not logos:
        raise ValueError("No provider logos found in the LobeHub package")
    return logos


def write_logos(logos):
    manifest = CHAT / "mod.json"
    module = json.loads(manifest.read_bytes())
    resources = module["resources"]
    for key, resource in list(resources.items()):
        if key.startswith("provider_") and resource["path"].startswith("logos/"):
            del resources[key]
    for provider, data in logos.items():
        path = LOGOS / f"{provider}.png"
        write_changed(path, data)
        resources[f"provider_{provider}"] = {"kind": "image", "path": f"logos/{path.name}"}
    write_changed(manifest, (json.dumps(module, ensure_ascii=False, indent=2) + "\n").encode())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--allow-stale", action="store_true", help="Use the local catalog if offline")
    args = parser.parse_args()
    source = download(SOURCE, args.allow_stale and TARGET.is_file())
    models = json.loads(TARGET.read_bytes()) if source is None else build_catalog(source)
    providers = {model["provider"] for model in models.values()}
    package = icon_package(args.allow_stale and LOGOS.is_dir())
    if package is not None:
        logos = provider_logos(package, providers)
        write_logos(logos)
        print(f"Synced LobeHub logos for {len(logos)}/{len(providers)} providers")
    if source is not None:
        rows = [f"  {json.dumps(key)}: {json.dumps(models[key])}" for key in sorted(models)]
        write_changed(TARGET, ("{\n" + ",\n".join(rows) + "\n}\n").encode())
        print(f"Synced {len(models)} models from {SOURCE}")


if __name__ == "__main__":
    try:
        main()
    except (OSError, HTTPException, ValueError, KeyError, TypeError, tarfile.TarError) as error:
        sys.exit(f"Could not update model resources: {error}")
