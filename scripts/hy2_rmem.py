#!/usr/bin/env python3
"""Install a boot-time receive-buffer floor for dedicated V2bX HY2 hosts."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

TARGET = 2 * 1024 * 1024
CONFIG = Path('/etc/V2bX/config.json')
CORE = Path('/proc/sys/net/core')
BASE = Path('/run/v2bx-hy2-rmem.json')
BLOCK = Path('/var/lib/v2bx-hy2-rmem/rollback')
PROGRAM = Path('/usr/local/libexec/v2bx-hy2-rmem.py')
UNIT = Path('/etc/systemd/system/v2bx-hy2-rmem.service')
KEYS = ('rmem_max', 'rmem_default')


def atomic(path, data, mode=0o600):
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as out:
        out.write(data)
        os.fchmod(out.fileno(), mode)
    os.replace(out.name, path)


def dedicated():
    try:
        nodes = json.loads(CONFIG.read_text())['Nodes']
        return isinstance(nodes, list) and bool(nodes) and all(
            n.get('ApiConfig', n)['NodeType'] == 'hysteria2' for n in nodes)
    except (OSError, ValueError, AttributeError, KeyError, TypeError):
        return False


def memory():
    fields = {line.split(':')[0]: int(line.split()[1])
              for line in Path('/proc/meminfo').read_text().splitlines()
              if line.startswith(('MemAvailable:', 'SwapFree:'))}
    return fields['MemAvailable'], fields['SwapFree']


def read(key):
    return int((CORE / key).read_text())


def write(key, value):
    (CORE / key).write_text(str(value))
    if read(key) != value:
        raise RuntimeError('sysctl verification failed: ' + key)


def restore():
    if not BASE.exists():
        return
    old = json.loads(BASE.read_text())
    for key in reversed(KEYS):
        if old[key] < TARGET and read(key) == TARGET:
            if key == 'rmem_max' and read('rmem_default') > old[key]:
                continue
            write(key, old[key])
    BASE.unlink()


def apply():
    if BLOCK.exists() or not dedicated():
        restore()
        return
    if BASE.exists():
        return
    available, swap = memory()
    if available < 512 * 1024:
        print('Low available memory, skipping HY2 tuning')
        return
    old = {key: read(key) for key in KEYS}
    if all(value >= TARGET for value in old.values()):
        return
    atomic(BASE, json.dumps(dict(old, swap=swap)).encode())
    try:
        for key in KEYS:
            if old[key] < TARGET:
                write(key, TARGET)
    except Exception:
        restore()
        raise


def guard():
    if not BASE.exists():
        return
    swap_start = json.loads(BASE.read_text())['swap']
    low = 0
    while BASE.exists():
        time.sleep(60)
        available, swap = memory()
        low = low + 1 if available < 512 * 1024 else 0
        if low >= 3 or available < 256 * 1024 or swap_start - swap > 128 * 1024:
            atomic(BLOCK, b'Memory pressure; review before re-enabling.\n')
            restore()
            print('Memory pressure: reverted HY2 tuning and paused future changes')
            return
        if not dedicated():
            restore()
            return


def install():
    atomic(PROGRAM, Path(__file__).read_bytes(), 0o755)
    atomic(UNIT, f"""[Unit]
Description=V2bX HY2 receive buffer and memory guard
After=systemd-sysctl.service
Before=V2bX.service

[Service]
Type=simple
ExecStartPre=/usr/bin/python3 {PROGRAM} apply
ExecStart=/usr/bin/python3 {PROGRAM} guard
Restart=on-failure
RestartSec=60

[Install]
WantedBy=V2bX.service
""".encode(), 0o644)
    subprocess.run(['systemctl', 'daemon-reload'], check=True)
    subprocess.run(['systemctl', 'enable', UNIT.name], check=True)


if __name__ == '__main__':
    actions = {'install': install, 'apply': apply, 'guard': guard, 'restore': restore}
    if len(sys.argv) != 2 or sys.argv[1] not in actions:
        sys.exit('Usage: hy2_rmem.py install|apply|guard|restore')
    actions[sys.argv[1]]()
