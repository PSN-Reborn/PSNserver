#!/usr/bin/env python3
"""One bounded request per systemd Accept=yes connection; no shell."""
import fcntl
import re
import subprocess
import sys


def main():
    request = sys.stdin.buffer.readline(96)
    match = re.fullmatch(rb'install (matching|ranking) ([0-9a-f]{64})\n', request)
    if match is None:
        raise ValueError('invalid request')
    with open('/run/psnreborn-registry.lock', 'a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        subprocess.run(['/usr/bin/python3', '/usr/local/libexec/psnreborn/registry-helper.py',
                        'install', match[1].decode('ascii'), match[2].decode('ascii')],
                       check=True, timeout=26, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    sys.stdout.buffer.write(b'OK\n')
    sys.stdout.buffer.flush()


if __name__ == '__main__':
    try:
        main()
    except Exception:
        sys.stdout.buffer.write(b'ERR\n')
        sys.stdout.buffer.flush()
        sys.exit(1)
