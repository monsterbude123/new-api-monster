#!/usr/bin/env python
"""special-version-deployment / scripts/scp_upload.py — 用 OpenSSH scp 把文件推到目标机

目标机用**密码认证**时，系统 scp 无法非交互地拿到密码；本脚本用 SSH_ASKPASS
把密码喂给 scp（Windows / MSYS scp 均支持），速度比 paramiko SFTP 快一个量级。

用法:
    python scp_upload.py <本地文件> <远端路径>

配套:
    本地 docker save | gzip -> scp -> 远端 gzip -dc | docker load
"""
import os
import subprocess
import sys
import time
from pathlib import Path

# scripts -> special-version-deployment -> skills -> .agents -> 仓库根
ENV_FILE = Path(__file__).resolve().parents[4] / ".agents" / ".env"
TMP = Path(os.environ.get("TEMP", "/tmp"))


def load_env():
    conf = {}
    if not ENV_FILE.exists():
        return conf
    for line in ENV_FILE.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        conf[k] = v.strip().strip('"').strip("'")
    return conf


def main():
    if len(sys.argv) < 3:
        raise SystemExit("usage: scp_upload.py <local> <remote_path>")
    local, remote = Path(sys.argv[1]), sys.argv[2]
    conf = load_env()
    host = conf.get("SSH_HOST", "")
    user = conf.get("SSH_USER", "")
    port = conf.get("SSH_PORT") or "22"
    password = conf.get("SSH_PASSWORD") or ""
    key_path = conf.get("SSH_KEY_PATH") or ""

    askpass = TMP / "school-deploy-askpass.cmd"
    env = dict(os.environ)
    cmd = [
        "scp", "-P", str(port),
        "-o", "StrictHostKeyChecking=no",
        "-o", "UserKnownHostsFile=/dev/null",
        "-o", "ConnectTimeout=30",
        "-o", "ServerAliveInterval=30",
        "-o", "ServerAliveCountMax=3",
    ]
    if key_path and Path(key_path).exists():
        cmd += ["-i", key_path]
    elif password:
        # 密码认证：走 SSH_ASKPASS（非交互）
        askpass.write_text("@echo off\r\n" f"echo {password}\r\n", encoding="utf-8")
        env.update({
            "SSH_ASKPASS": str(askpass),
            "SSH_ASKPASS_REQUIRE": "force",
            "DISPLAY": ":0",
        })
    cmd += [str(local), f"{user}@{host}:{remote}"]

    started = time.time()
    try:
        proc = subprocess.run(cmd, env=env, capture_output=True, text=True)
    finally:
        askpass.unlink(missing_ok=True)
    elapsed = max(time.time() - started, 0.1)
    if proc.returncode != 0:
        sys.stderr.write((proc.stderr or proc.stdout or "") + "\n")
        raise SystemExit(f"scp failed ({proc.returncode})")
    size = local.stat().st_size
    print(f"uploaded {local.name} {size/1024/1024:.1f} MB in {elapsed:.0f}s "
          f"({size/1024/1024/elapsed:.2f} MB/s)")


if __name__ == "__main__":
    main()
