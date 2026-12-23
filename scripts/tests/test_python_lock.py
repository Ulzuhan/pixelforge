"""Check the direct pins without reaching a package registry."""
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import python_lock


class PythonPins(unittest.TestCase):
    def test_current(self):
        python_lock.check(python_lock.SOURCE.read_text(), python_lock.LOCK.read_text())

    def test_normalized(self):
        python_lock.check("Pillow==13.0.0\nrembg[cpu]==2.0.93",
                          "pillow==13.0.0\nrembg==2.0.93\nonnxruntime==1.26.0")

    def test_drift(self):
        for lock in ("", "urllib3==2.8.0", "urllib3==2.8.1\nurllib3==2.8.0"):
            with self.subTest(lock=lock), self.assertRaises(ValueError):
                python_lock.check("urllib3==2.8.1", lock)

    def test_runtime(self):
        with self.assertRaisesRegex(ValueError, "onnxruntime"):
            python_lock.check("rembg[cpu]==2.0.93", "rembg==2.0.93")

    def test_missing_cpu_extra(self):
        for spec in ("rembg", "rembg[gpu]"):
            with self.subTest(spec=spec), self.assertRaisesRegex(ValueError, "cpu"):
                python_lock.check(f"{spec}==2.0.93", "rembg==2.0.93\nonnxruntime==1.26.0")

    def test_empty_or_duplicate_input(self):
        for spec in ("# no pins", "Some_Pkg==1\nsome-pkg==1"):
            with self.subTest(spec=spec), self.assertRaises(ValueError):
                python_lock.check(spec, "some-pkg==1")

    def test_floating_pin(self):
        with self.assertRaises(ValueError):
            python_lock.check("pillow>=13", "pillow==13")
