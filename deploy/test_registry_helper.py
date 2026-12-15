"""Local helper contract tests; no system services are restarted."""
import hashlib
import importlib.util
import json
import pathlib
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('registry_helper', pathlib.Path(__file__).with_name('registry-helper.py'))
helper = importlib.util.module_from_spec(spec)
spec.loader.exec_module(helper)


class HelperTest(unittest.TestCase):
    def test_generation_install_and_readiness(self):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            raw = b'{"NPWR05636_00":{"ranking":{"boards":{}}}}'
            generation = hashlib.sha256(raw).hexdigest()
            folder = root / generation
            folder.mkdir()
            (folder / 'registry.json').write_bytes(raw)
            payload = b'{"NPWR05636_00":{"boards":{}}}'
            (folder / 'ranking.json').write_bytes(payload)
            destination = root / 'score.json'
            destination.write_text('{}')
            config = {'root': str(root), 'services': {'ranking': {'destination': str(destination), 'unit': 'fixture.service', 'health': 'http://127.0.0.1:8533/healthz'}}}
            original = pathlib.Path.read_text

            def read_text(path, *args, **kwargs):
                if str(path) == '/etc/psnreborn/registry-helper.json':
                    return json.dumps(config)
                return original(path, *args, **kwargs)

            with patch.object(helper.sys, 'argv', ['helper', 'install', 'ranking', generation]), patch.object(pathlib.Path, 'read_text', read_text), patch.object(helper.os, 'fchown', create=True), patch.object(helper.os, 'O_DIRECTORY', 0, create=True), patch.object(helper.os, 'fsync'), patch.object(helper.subprocess, 'run') as restart, patch.object(helper.urllib.request, 'build_opener') as opener:
                opener.return_value.open.return_value.__enter__.return_value.status = 200
                # Directory descriptors are POSIX-only; this test runs on Linux CI.
                helper.main()
                self.assertEqual(destination.read_bytes(), payload)
                self.assertEqual(restart.call_args.args[0], ['systemctl', 'restart', 'fixture.service'])
                opener.return_value.open.return_value.__enter__.return_value.status = 204
                with patch.object(helper.time, 'monotonic', side_effect=[0, 6]):
                    with self.assertRaisesRegex(RuntimeError, 'adapter readiness failed'):
                        helper.main()
                opener.return_value.open.return_value.__enter__.return_value.status = 200
                (folder / 'ranking.json').write_text('{}')
                restart.reset_mock()
                with self.assertRaises(ValueError):
                    helper.main()
                restart.assert_not_called()

    def test_invalid_invocation_rejected(self):
        with patch.object(helper.sys, 'argv', ['helper', 'install', 'arbitrary', '../escape']):
            with self.assertRaises(ValueError):
                helper.main()


if __name__ == '__main__':
    unittest.main()
