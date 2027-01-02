#!/usr/bin/env python3
"""Verify RAGFlow Docker Compose security and first-run admin defaults.

Checks that:
1. Backing services stay on the Compose network by default (no published host ports).
2. Application traffic (ports 80/443) is separated from administrative access
   (Admin UI on 8081 and Admin API/CLI on 9381, both bound to 127.0.0.1 by default),
   and Nginx blocks `/api/v1/admin` and `/admin` on the public application listeners.
3. No hardcoded default administrator password is set in `docker/.env` or the
   rendered `ragflow-cpu` Compose environment.
4. Opt-in local development host publishing (`docker-compose-dev.yml`) binds to
   `127.0.0.1` by default and honors `DEV_BIND_ADDR` / `VB_BIND_ADDR` overrides.

Run without `--with-docker` for fast static checks; pass `--with-docker` in CI
to also validate the rendered `docker compose config --format json` output across
default and optional profiles.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from pathlib import Path
from typing import Any

ALL_BACKING_PROFILES = (
    "elasticsearch",
    "opensearch",
    "infinity",
    "serenedb",
    "oceanbase",
    "seekdb",
    "opengauss",
    "vastbase",
    "sandbox",
    "mysql",
    "jaeger",
    "tei-cpu",
    "tei-gpu",
    "kibana",
    "clickhouse",
)

PUBLIC_APP_TARGET_PORTS = {80, 443}
LOOPBACK_ADMIN_TARGET_PORTS = {8081, 9381}
ADMIN_PASSWORD_ENV_VARS = ("ADMIN_DEFAULT_PASSWORD", "DEFAULT_SUPERUSER_PASSWORD")


def _parse_dotenv(text: str) -> dict[str, str]:
    values: dict[str, str] = {}
    for raw_line in text.splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key, value = line.split("=", 1)
        values[key.strip()] = value.strip().strip("\"'")
    return values


def validate_dotenv(env_text: str) -> list[str]:
    errors: list[str] = []
    values = _parse_dotenv(env_text)
    for key in ADMIN_PASSWORD_ENV_VARS:
        if values.get(key, "") != "":
            errors.append(f"docker/.env must not set a hardcoded default for {key} (leave unset for one-time bootstrap password generation)")
    return errors


def _extract_nginx_server_blocks(conf_text: str) -> list[str]:
    blocks: list[str] = []
    idx = 0
    while True:
        match = re.search(r"(?m)^\s*server\s*\{", conf_text[idx:])
        if not match:
            break
        start = idx + match.end() - 1
        depth = 0
        end = start
        for pos in range(start, len(conf_text)):
            ch = conf_text[pos]
            if ch == "{":
                depth += 1
            elif ch == "}":
                depth -= 1
                if depth == 0:
                    end = pos + 1
                    break
        blocks.append(conf_text[start:end])
        idx = end
    return blocks


def _strip_nginx_comments(block: str) -> str:
    return "\n".join(line.split("#", 1)[0] for line in block.splitlines() if line.strip() and not line.lstrip().startswith("#"))


def validate_nginx_separation(conf_text: str, filename: str) -> list[str]:
    errors: list[str] = []
    blocks = _extract_nginx_server_blocks(conf_text)
    if not blocks:
        return [f"{filename}: no nginx server blocks found"]

    app_blocks: list[str] = []
    admin_blocks: list[str] = []
    for raw_block in blocks:
        block = _strip_nginx_comments(raw_block)
        if re.search(r"\blisten\s+8081\b", block):
            admin_blocks.append(block)
        elif re.search(r"\blisten\s+(?:80|443)\b", block):
            if re.search(r"\breturn\s+301\b", block):
                continue
            app_blocks.append(block)

    if not app_blocks:
        errors.append(f"{filename}: missing public application server block (listen 80/443)")
    for block in app_blocks:
        if re.search(r"proxy_pass\s+http://(?:127\.0\.0\.1|localhost):9381\b", block):
            errors.append(f"{filename}: public application server block must not proxy to admin port 9381")
        if not re.search(r"location\s+\^~\s+/api/v1/admin\s*\{[^}]*return\s+403;", block, re.DOTALL):
            errors.append(f"{filename}: public application server block must deny /api/v1/admin with 403")
        if not re.search(r"location\s+=\s+/admin\s*\{[^}]*return\s+403;", block, re.DOTALL):
            errors.append(f"{filename}: public application server block must deny /admin with 403")
        if not re.search(r"location\s+\^~\s+/admin/\s*\{[^}]*return\s+403;", block, re.DOTALL):
            errors.append(f"{filename}: public application server block must deny /admin/ with 403")

    if not admin_blocks:
        errors.append(f"{filename}: missing dedicated admin server block (listen 8081)")
    for block in admin_blocks:
        if not re.search(r"location\s+=\s+/api/v1/admin/reports\s*\{[^}]*return\s+403;", block, re.DOTALL):
            errors.append(f"{filename}: admin server block must deny /api/v1/admin/reports with 403")
        if not re.search(r"proxy_pass\s+http://(?:127\.0\.0\.1|localhost):9381\b", block):
            errors.append(f"{filename}: admin server block must proxy /api/v1/admin to 9381")
        if re.search(r"proxy_pass\s+http://(?:127\.0\.0\.1|localhost):9380\b", block):
            errors.append(f"{filename}: admin server block must not proxy application API port 9380")

    return errors


def _normalize_rendered_port(port: Any) -> tuple[str, int]:
    if isinstance(port, dict):
        host_ip = str(port.get("host_ip") or "")
        target = int(port["target"])
        return host_ip, target
    if isinstance(port, str):
        parts = port.split(":")
        target = int(parts[-1].split("/", 1)[0])
        host_ip = parts[0] if len(parts) == 3 else ""
        return host_ip, target
    raise ValueError(f"unsupported port entry: {port!r}")


def _extract_env_map(env: Any) -> dict[str, str]:
    if isinstance(env, dict):
        return {str(k): "" if v is None else str(v) for k, v in env.items()}
    result: dict[str, str] = {}
    if isinstance(env, list):
        for item in env:
            text = str(item)
            if "=" in text:
                k, v = text.split("=", 1)
                result[k] = v
    return result


def validate_rendered_default_compose(config: dict[str, Any]) -> list[str]:
    errors: list[str] = []
    services = config.get("services") or {}
    if "ragflow-cpu" not in services:
        errors.append("rendered default Compose config is missing ragflow-cpu service")

    for name, svc in services.items():
        ports = svc.get("ports") or []
        if name != "ragflow-cpu":
            if ports:
                errors.append(f"backing service '{name}' must not publish host ports by default (found {ports!r})")
            continue

        seen_targets: set[int] = set()
        for raw_port in ports:
            host_ip, target = _normalize_rendered_port(raw_port)
            seen_targets.add(target)
            if target in PUBLIC_APP_TARGET_PORTS:
                continue
            if target in LOOPBACK_ADMIN_TARGET_PORTS:
                if host_ip != "127.0.0.1":
                    errors.append(f"ragflow-cpu admin port {target} must bind to 127.0.0.1 by default (got {host_ip or '0.0.0.0'!r})")
                continue
            errors.append(f"ragflow-cpu must not publish extra port {target} by default (host_ip={host_ip or '0.0.0.0'!r})")

        for required_port in sorted(PUBLIC_APP_TARGET_PORTS | LOOPBACK_ADMIN_TARGET_PORTS):
            if required_port not in seen_targets:
                errors.append(f"ragflow-cpu is missing expected default port mapping for container port {required_port}")

        env_map = _extract_env_map(svc.get("environment"))
        for key in ADMIN_PASSWORD_ENV_VARS:
            if env_map.get(key, "").strip() != "":
                errors.append(f"ragflow-cpu rendered environment must not set a default value for {key}")

    return errors


def validate_rendered_dev_compose(
    config: dict[str, Any],
    expected_bind_addr: str = "127.0.0.1",
) -> list[str]:
    errors: list[str] = []
    services = config.get("services") or {}
    if not services:
        return ["rendered dev Compose config contains no services"]

    for name, svc in services.items():
        ports = svc.get("ports") or []
        if not ports:
            errors.append(f"dev override service '{name}' has no published ports")
            continue
        for raw_port in ports:
            host_ip, target = _normalize_rendered_port(raw_port)
            effective_ip = host_ip or "0.0.0.0"
            if effective_ip != expected_bind_addr:
                errors.append(f"dev override service '{name}' port {target} binds {effective_ip!r}, want {expected_bind_addr!r}")
    return errors


def _parse_compose_services_static(yaml_text: str) -> dict[str, dict[str, list[str]]]:
    """Extract per-service `ports` and `volumes` string lists without PyYAML."""
    services: dict[str, dict[str, list[str]]] = {}
    in_services = False
    current_service: str | None = None
    current_list_key: str | None = None
    service_indent: int | None = None
    prop_indent: int | None = None

    for raw_line in yaml_text.splitlines():
        stripped = raw_line.strip()
        if not stripped or stripped.startswith("#"):
            continue
        indent = len(raw_line) - len(raw_line.lstrip(" "))

        if indent == 0:
            in_services = stripped == "services:"
            current_service = None
            current_list_key = None
            service_indent = None
            prop_indent = None
            continue
        if not in_services:
            continue

        if service_indent is None or indent <= service_indent:
            if stripped.endswith(":"):
                service_indent = indent
                current_service = stripped[:-1].strip().strip("\"'")
                services.setdefault(current_service, {"ports": [], "volumes": []})
                current_list_key = None
                prop_indent = None
            continue

        if current_service is None:
            continue

        if (prop_indent is None or indent <= prop_indent) and not stripped.startswith("-"):
            prop_indent = indent
            key = stripped.split(":", 1)[0].strip()
            current_list_key = key if key in ("ports", "volumes") else None
            continue

        if current_list_key and stripped.startswith("-"):
            item = stripped[1:].strip()
            if "#" in item:
                # Strip trailing inline comment only outside quotes.
                if item[:1] in ("'", '"'):
                    quote = item[0]
                    end_q = item.find(quote, 1)
                    if end_q != -1:
                        item = item[1:end_q]
                else:
                    item = item.split("#", 1)[0].strip()
            else:
                item = item.strip("\"'")
            if item:
                services[current_service][current_list_key].append(item)

    return services


def validate_static_compose_files(docker_dir: Path) -> list[str]:
    errors: list[str] = []

    base_path = docker_dir / "docker-compose-base.yml"
    compose_path = docker_dir / "docker-compose.yml"
    dev_path = docker_dir / "docker-compose-dev.yml"
    env_path = docker_dir / ".env"

    base_services = _parse_compose_services_static(base_path.read_text(encoding="utf-8"))
    if not base_services:
        errors.append(f"{base_path.name}: no services found")
    for name, svc in base_services.items():
        if svc["ports"]:
            errors.append(f"{base_path.name}: backing service '{name}' must not define ports by default")

    dev_services = _parse_compose_services_static(dev_path.read_text(encoding="utf-8"))
    missing_dev = sorted(set(base_services) - set(dev_services))
    if missing_dev:
        errors.append(f"{dev_path.name}: missing opt-in port definitions for backing services: {', '.join(missing_dev)}")
    for name, svc in dev_services.items():
        ports = svc["ports"]
        if not ports:
            errors.append(f"{dev_path.name}: service '{name}' has empty ports list")
            continue
        for port_str in ports:
            if not port_str.startswith(("${DEV_BIND_ADDR:-127.0.0.1}:", "${VB_BIND_ADDR:-127.0.0.1}:")):
                errors.append(f"{dev_path.name}: service '{name}' port {port_str!r} must default to 127.0.0.1 bind address")

    compose_services = _parse_compose_services_static(compose_path.read_text(encoding="utf-8"))
    ragflow = compose_services.get("ragflow-cpu")
    if not ragflow:
        errors.append(f"{compose_path.name}: missing ragflow-cpu service")
    else:
        for port_str in ragflow["ports"]:
            target = int(port_str.rsplit(":", 1)[-1])
            if target in PUBLIC_APP_TARGET_PORTS:
                continue
            if target in LOOPBACK_ADMIN_TARGET_PORTS:
                if not port_str.startswith("${ADMIN_BIND_ADDR:-127.0.0.1}:"):
                    errors.append(f"{compose_path.name}: ragflow-cpu admin port {port_str!r} must default to 127.0.0.1 via ADMIN_BIND_ADDR")
                continue
            errors.append(f"{compose_path.name}: ragflow-cpu publishes unexpected default port {port_str!r}")

        if not any(v.startswith("./nginx/ragflow.conf:/etc/nginx/conf.d/ragflow.conf") for v in ragflow["volumes"]):
            errors.append(f"{compose_path.name}: ragflow-cpu must mount ./nginx/ragflow.conf:/etc/nginx/conf.d/ragflow.conf")

    errors.extend(validate_dotenv(env_path.read_text(encoding="utf-8")))
    for nginx_file in ("nginx/ragflow.conf", "nginx/ragflow.https.conf"):
        nginx_path = docker_dir / nginx_file
        errors.extend(validate_nginx_separation(nginx_path.read_text(encoding="utf-8"), str(nginx_file)))

    return errors


def _run_compose_config(
    docker_dir: Path,
    compose_files: list[str],
    profiles: list[str] | None = None,
    extra_env: dict[str, str] | None = None,
) -> dict[str, Any]:
    cmd = ["docker", "compose", "--env-file", str(docker_dir / ".env")]
    for file_name in compose_files:
        cmd.extend(["-f", str(docker_dir / file_name)])
    for profile in profiles or []:
        cmd.extend(["--profile", profile])
    cmd.extend(["config", "--format", "json"])

    env = os.environ.copy()
    for key in ("ADMIN_DEFAULT_PASSWORD", "DEFAULT_SUPERUSER_PASSWORD", "ADMIN_BIND_ADDR", "DEV_BIND_ADDR", "VB_BIND_ADDR"):
        env.pop(key, None)
    if extra_env:
        env.update(extra_env)

    proc = subprocess.run(cmd, check=True, capture_output=True, text=True, env=env)
    return json.loads(proc.stdout)


def validate_rendered_with_docker(docker_dir: Path) -> list[str]:
    errors: list[str] = []

    default_cfg = _run_compose_config(docker_dir, ["docker-compose.yml"])
    errors.extend(validate_rendered_default_compose(default_cfg))

    all_profiles_cfg = _run_compose_config(
        docker_dir,
        ["docker-compose.yml"],
        profiles=["cpu", *ALL_BACKING_PROFILES],
    )
    errors.extend(validate_rendered_default_compose(all_profiles_cfg))

    dev_default_cfg = _run_compose_config(
        docker_dir,
        ["docker-compose-base.yml", "docker-compose-dev.yml"],
        profiles=list(ALL_BACKING_PROFILES),
    )
    errors.extend(validate_rendered_dev_compose(dev_default_cfg, expected_bind_addr="127.0.0.1"))

    dev_optin_cfg = _run_compose_config(
        docker_dir,
        ["docker-compose-base.yml", "docker-compose-dev.yml"],
        profiles=list(ALL_BACKING_PROFILES),
        extra_env={"DEV_BIND_ADDR": "0.0.0.0", "VB_BIND_ADDR": "0.0.0.0"},
    )
    errors.extend(validate_rendered_dev_compose(dev_optin_cfg, expected_bind_addr="0.0.0.0"))

    return errors


def main() -> int:
    parser = argparse.ArgumentParser(description="Validate Docker Compose minimal exposure and admin defaults.")
    parser.add_argument(
        "--docker-dir",
        type=Path,
        default=Path(__file__).resolve().parents[2] / "docker",
        help="Path to the repository docker/ directory.",
    )
    parser.add_argument(
        "--with-docker",
        action="store_true",
        help="Also render configurations with `docker compose config --format json`.",
    )
    args = parser.parse_args()

    errors = validate_static_compose_files(args.docker_dir)
    if args.with_docker:
        errors.extend(validate_rendered_with_docker(args.docker_dir))

    if errors:
        for err in errors:
            print(f"ERROR: {err}", file=sys.stderr)
        return 1

    mode = "static + rendered docker compose" if args.with_docker else "static"
    print(f"OK: Docker Compose defaults verified ({mode})")
    return 0


if __name__ == "__main__":
    sys.exit(main())
