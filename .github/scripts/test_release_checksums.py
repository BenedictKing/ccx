import hashlib
from pathlib import Path
import runpy
from tempfile import TemporaryDirectory
import unittest


assemble = runpy.run_path(str(Path(__file__).with_name("release-checksums.py")))["assemble"]


class ReleaseChecksumsTest(unittest.TestCase):
    def setUp(self):
        temp = TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.stage = Path(temp.name) / "stage"
        self.output = Path(temp.name) / "output"
        self.linux_arm = "CCX-Desktop-2.11.0-rc2-linux-arm64.AppImage"
        for arch in ("arm64", "amd64"):
            desktop = "CCX-Desktop-2.11.0-rc2-"
            for name in [
                f"ccx-linux-{arch}", f"ccx-darwin-{arch}", f"ccx-windows-{arch}.exe",
                f"{desktop}linux-{arch}.AppImage", f"{desktop}darwin-{arch}.zip",
                f"{desktop}darwin-{arch}.dmg", f"{desktop}windows-{arch}-setup.exe",
                f"{desktop}windows-{arch}-store.msix",
            ]:
                path = self.stage / arch / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(name)
                path.with_name(name + ".sha256").write_text(hashlib.sha256(name.encode()).hexdigest() + "\n")

    def test_complete(self):
        assemble("v2.11.0-rc2", self.stage, self.output)
        lines = []
        for platform, count in [("macos", 6), ("windows", 6), ("linux", 4)]:
            manifest = (self.output / f"checksums-{platform}.txt").read_text().splitlines()
            self.assertEqual(len(manifest), count)
            if platform == "linux":
                self.assertIn(self.linux_arm, [line.split()[1] for line in manifest])
            lines.extend(manifest)
        self.assertEqual((self.output / "checksums.txt").read_text().splitlines(), lines)
        for line in lines:
            digest, name = line.split("  ")
            self.assertEqual((self.output / name).read_text(), name)
            self.assertEqual((self.output / (name + ".sha256")).read_text().strip(), digest)

    def test_reject_incomplete(self):
        with self.assertRaisesRegex(ValueError, "Missing release assets"):
            assemble("v2.11.0-rc2", self.stage / "amd64", self.output)

    def test_reject_duplicate(self):
        (self.stage / self.linux_arm).write_text("duplicate")
        with self.assertRaisesRegex(ValueError, "Duplicate"):
            assemble("v2.11.0-rc2", self.stage, self.output)

    def test_reject_other_version(self):
        with self.assertRaisesRegex(ValueError, "unexpected"):
            assemble("v2.11.0", self.stage, self.output)

    def test_reject_wrong_digest(self):
        (self.stage / "arm64" / self.linux_arm).write_text("changed")
        with self.assertRaisesRegex(ValueError, "Checksum mismatch"):
            assemble("v2.11.0-rc2", self.stage, self.output)


if __name__ == "__main__":
    unittest.main()
