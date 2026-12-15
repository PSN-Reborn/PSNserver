#!/usr/bin/env python3
"""Unprivileged fixed-protocol client for CommandBackend."""
import re
import socket
import sys


def main():
    if len(sys.argv) != 4 or sys.argv[1] != 'install' or sys.argv[2] not in ('matching', 'ranking') or not re.fullmatch('[0-9a-f]{64}', sys.argv[3]):
        raise ValueError('invalid invocation')
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as client:
        client.settimeout(29)
        client.connect('/run/psnreborn-registry.sock')
        client.sendall(('install ' + sys.argv[2] + ' ' + sys.argv[3] + '\n').encode('ascii'))
        client.shutdown(socket.SHUT_WR)
        reply = bytearray()
        while len(reply) < 4:
            chunk = client.recv(4 - len(reply))
            if not chunk:
                break
            reply.extend(chunk)
        if reply != b'OK\n':
            raise RuntimeError('backend operation failed')


if __name__ == '__main__':
    try:
        main()
    except Exception:
        print('registry backend request failed', file=sys.stderr)
        sys.exit(1)
