#!/usr/bin/env python3
"""Fixed local adapter. Install root-owned; configure /etc/psnreborn/registry-helper.json.

Configuration: {"root":"/private/generations", "services": {
 "matching":{"destination":"/private/matching.json", "unit":"psnreborn-np-matching2.service", "health":"http://127.0.0.1:PORT/healthz"},
 "ranking":{"destination":"/private/ranking.json", "unit":"psnreborn-np-score.service", "health":"http://127.0.0.1:PORT/healthz"}}}
Destination files must already exist with correct backend ownership. Readiness
URLs must check the restarted adapter, not merely its shared storage service.
"""
import hashlib
import json
import os
import pathlib
import re
import subprocess
import sys
import tempfile
import time
import urllib.request

def main():
    if len(sys.argv) != 4 or sys.argv[1] != 'install' or sys.argv[2] not in ('matching', 'ranking') or not re.fullmatch('[0-9a-f]{64}', sys.argv[3]):
        raise ValueError('invalid invocation')
    config = json.loads(pathlib.Path('/etc/psnreborn/registry-helper.json').read_text())
    service, generation = sys.argv[2:]
    folder = pathlib.Path(config['root']) / generation
    raw = (folder / 'registry.json').read_bytes()
    if hashlib.sha256(raw).hexdigest() != generation:
        raise ValueError('generation digest mismatch')
    registry = json.loads(raw)
    expected = {key: value[service] for key, value in registry.items() if service in value}
    payload = (folder / (service + '.json')).read_bytes()
    if json.loads(payload) != expected:
        raise ValueError('backend generation mismatch')
    target = config['services'][service]
    destination = pathlib.Path(target['destination'])
    stat = destination.stat()
    fd, temporary = tempfile.mkstemp(prefix='.registry-', dir=destination.parent)
    try:
        with os.fdopen(fd, 'wb') as out:
            os.fchmod(out.fileno(), stat.st_mode & 0o777)
            os.fchown(out.fileno(), stat.st_uid, stat.st_gid)
            out.write(payload)
            out.flush()
            os.fsync(out.fileno())
        os.replace(temporary, destination)
        directory = os.open(destination.parent, os.O_RDONLY | os.O_DIRECTORY)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)
    subprocess.run(['systemctl', 'restart', target['unit']], check=True, timeout=20, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, *args, **kwargs):
            return None
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect)
    deadline = time.monotonic() + 5
    while True:
        try:
            with opener.open(target['health'], timeout=1) as response:
                if response.status == 200:
                    return
        except Exception:
            pass
        if time.monotonic() >= deadline:
            raise RuntimeError('adapter readiness failed') from None
        time.sleep(0.2)

if __name__ == '__main__':
    try:
        main()
    except Exception:
        print('registry backend installation failed', file=sys.stderr)
        sys.exit(1)
