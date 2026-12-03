#!/usr/bin/env python
"""special-version-deployment / scripts/ssh_run.py — 目标机 SSH 命令执行器（密码认证友好）

复用**仓库根** `.agents/.env` 的 SSH 配置（SSH_HOST / SSH_USER / SSH_PASSWORD /
SSH_PORT / SSH_KEY_PATH），密钥优先、密码兜底。凭据只在本地解析，不打印。

用法:
    python ssh_run.py "docker ps" "df -h /"
    python ssh_run.py "SUDO:systemctl enable --now docker"   # 需要 root 时用
    python ssh_run.py --upload <本地文件> <远端路径>

`SUDO:` 前缀表示用 `sudo -S` 执行，密码经 stdin 送入（不出现在命令行/日志里）。

说明:
- 该链路偶发 "Error reading SSH protocol banner" / 连接重置，脚本内置重试。
- Windows 下 OpenSSH/MSYS scp 的密码认证走 SSH_ASKPASS，见 scp_upload.py。
"""
import os
import shlex
import sys
import time
from pathlib import Path

import paramiko

# scripts -> special-version-deployment -> skills -> .agents -> 仓库根
ENV_FILE = Path(__file__).resolve().parents[4] / ".agents" / ".env"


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


CONF = load_env()


def connect(attempts=6):
    host = CONF.get("SSH_HOST", "")
    user = CONF.get("SSH_USER", "")
    if not host or not user:
        raise SystemExit(f"缺 SSH_HOST/SSH_USER（{ENV_FILE}）")
    last = None
    for attempt in range(1, attempts + 1):
        cli = paramiko.SSHClient()
        cli.set_missing_host_key_policy(paramiko.AutoAddPolicy())
        kw = dict(
            hostname=host,
            port=int(CONF.get("SSH_PORT") or 22),
            username=user,
            timeout=60,
            banner_timeout=120,
            auth_timeout=120,
            look_for_keys=False,
            allow_agent=False,
        )
        key_path = CONF.get("SSH_KEY_PATH") or ""
        pkey = None
        if key_path and Path(key_path).exists():
            for cls in (paramiko.Ed25519Key, paramiko.ECDSAKey, paramiko.RSAKey):
                try:
                    pkey = cls.from_private_key_file(key_path)
                    break
                except Exception:
                    continue
        if pkey is not None:
            kw["pkey"] = pkey
        else:
            kw["password"] = CONF.get("SSH_PASSWORD") or None
        try:
            cli.connect(**kw)
            tr = cli.get_transport()
            if tr:
                tr.set_keepalive(20)
            return cli
        except Exception as exc:  # 链路偶发重置
            last = exc
            print(f"  (connect attempt {attempt}/{attempts} failed: {type(exc).__name__})",
                  file=sys.stderr)
            time.sleep(4)
    raise SystemExit(f"connect failed: {last}")


def main():
    cli = connect()
    argv = sys.argv[1:]
    if argv and argv[0] == "--upload":
        src, dst = Path(argv[1]), argv[2]
        size = src.stat().st_size
        sftp = cli.open_sftp()
        sftp.get_channel().settimeout(600)
        started = time.time()
        sftp.put(str(src), dst)
        elapsed = max(time.time() - started, 0.1)
        sftp.close()
        print(f"uploaded {src.name} {size/1024/1024:.1f} MB in {elapsed:.0f}s "
              f"({size/1024/1024/elapsed:.2f} MB/s)")
        cli.close()
        return 0
    for cmd in argv:
        print(f"\n==== $ {cmd} ====")
        if cmd.startswith("SUDO:"):
            body = cmd[len("SUDO:"):]
            stdin, out, err = cli.exec_command(
                f"sudo -S -p '' bash -lc {shlex.quote(body)}", timeout=1800)
            stdin.write((CONF.get("SSH_PASSWORD") or "") + "\n")
            stdin.flush()
            stdin.channel.shutdown_write()
        else:
            stdin, out, err = cli.exec_command(cmd, timeout=1800)
        stdout = out.read().decode("utf-8", "replace")
        stderr = err.read().decode("utf-8", "replace")
        sys.stdout.write(stdout)
        if stderr.strip():
            sys.stdout.write("[stderr]\n" + stderr)
    cli.close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
