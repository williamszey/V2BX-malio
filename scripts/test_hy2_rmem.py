import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
import hy2_rmem as h


class Tuning(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        d = Path(tmp.name)
        self.fake = patch.multiple(h, CORE=d, CONFIG=d/'config.json',
                                   BASE=d/'base', BLOCK=d/'pause',
                                   PROGRAM=d/'run.py', UNIT=d/'test.service')
        self.fake.start()
        self.addCleanup(self.fake.stop)
        self.mem = patch.object(h, 'memory', return_value=(800000, 300000))
        self.read_mem = self.mem.start()
        self.addCleanup(self.mem.stop)
        self.configure('hysteria2')
        for key in h.KEYS:
            h.write(key, 212992)

    def configure(self, *types):
        h.CONFIG.write_text(json.dumps({'Nodes': [{'ApiConfig': {'NodeType': t}} for t in types]}))

    def test_scope(self):
        for types in [(), ('vless',), ('anytls',), ('hysteria2', 'vless')]:
            self.configure(*types)
            h.apply()
            self.assertFalse(h.BASE.exists())
        h.CONFIG.write_text('invalid')
        h.apply()
        self.assertEqual(h.read('rmem_default'), 212992)

    def test_repeated_boot(self):
        h.write('rmem_max', 16777216)
        for _ in range(2):
            h.apply()
            h.apply()
            self.assertEqual(h.read('rmem_max'), 16777216)
            self.assertEqual(h.read('rmem_default'), h.TARGET)
            h.restore()
            self.assertEqual(h.read('rmem_default'), 212992)
        h.write('rmem_default', 4194304)
        h.apply()
        self.assertEqual(h.read('rmem_default'), 4194304)

    def test_low_memory(self):
        self.read_mem.return_value = (400000, 300000)
        h.apply()
        self.assertFalse(h.BASE.exists())

    @patch('hy2_rmem.time.sleep')
    def test_guard(self, sleep):
        h.apply()
        self.assertEqual(h.read('rmem_max'), h.TARGET)
        self.read_mem.return_value = (450000, 300000)
        h.guard()
        self.assertEqual(sleep.call_count, 3)
        self.assertTrue(h.BLOCK.exists())
        self.read_mem.return_value = (800000, 300000)
        h.apply()
        self.assertEqual([h.read(k) for k in h.KEYS], [212992, 212992])

    def test_partial_failure(self):
        real = h.write
        def fail(key, value):
            if key == 'rmem_default':
                raise OSError()
            real(key, value)
        with patch.object(h, 'write', fail), self.assertRaises(OSError):
            h.apply()
        self.assertEqual(h.read('rmem_max'), 212992)

    @patch('hy2_rmem.subprocess.run')
    def test_install(self, run):
        h.install()
        self.assertIn('Before=V2bX.service', h.UNIT.read_text())
        self.assertEqual(h.PROGRAM.read_bytes(), Path(h.__file__).read_bytes())
        self.assertEqual(run.call_count, 2)
        self.assertEqual(h.read('rmem_default'), 212992)


if __name__ == '__main__':
    unittest.main()
