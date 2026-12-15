import importlib.util
import io
import pathlib
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('registry_socket', pathlib.Path(__file__).with_name('registry-socket.py'))
adapter = importlib.util.module_from_spec(spec)
spec.loader.exec_module(adapter)


class SocketTest(unittest.TestCase):
    def test_fixed_arguments_and_acknowledgement(self):
        request = b'install ranking ' + b'a' * 64 + b'\n'
        output = io.BytesIO()
        with tempfile.TemporaryFile() as lock, patch.object(adapter, 'open', return_value=lock, create=True), patch.object(adapter.sys, 'stdin', SimpleNamespace(buffer=io.BytesIO(request))), patch.object(adapter.sys, 'stdout', SimpleNamespace(buffer=output)), patch.object(adapter.subprocess, 'run') as run:
            adapter.main()
            self.assertEqual(output.getvalue(), b'OK\n')
            self.assertEqual(run.call_args.args[0][-3:], ['install', 'ranking', 'a' * 64])

    def test_bad_requests_never_start_helper(self):
        for request in (b'install arbitrary ' + b'a' * 64 + b'\n', b'install ranking ../path\n', b'x' * 200):
            with patch.object(adapter.sys, 'stdin', SimpleNamespace(buffer=io.BytesIO(request))), patch.object(adapter.subprocess, 'run') as run:
                with self.assertRaises(ValueError):
                    adapter.main()
                run.assert_not_called()


if __name__ == '__main__':
    unittest.main()
