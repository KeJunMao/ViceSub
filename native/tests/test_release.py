from pathlib import Path
import unittest
from unittest.mock import patch

from tools import build, release


class ReleaseTest(unittest.TestCase):
    def test_version_must_match_exact_tag(self):
        with patch("tools.build.build") as compile_plugin:
            for tag in ("", "native-v1", build.VERSION, f"native-v{build.VERSION}-dev", f"v{build.VERSION}"):
                with self.assertRaises(ValueError):
                    release.release(tag)
            compile_plugin.assert_not_called()

    def test_package_allowlist_excludes_local_data(self):
        allowed = {".md", ".png", ".py", ".asi", ".ini", ".json", ".cmd"}
        for name, source in release.FILES.items():
            self.assertTrue(Path(source).suffix in allowed or Path(source).name == "LICENSE", name)
            self.assertNotIn("..", Path(name).parts)
            self.assertNotIn("..", Path(source).parts)
            self.assertNotIn(Path(source).parts[0], ("local", "build", "resources", ".git"))
        self.assertEqual(sum(name.endswith(".asi") for name in release.FILES), 1)
