from hashlib import sha256
from io import BytesIO
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch

from tools import resources


def response(data, status=200, content_range=None):
    body = BytesIO(data)
    body.status = status
    body.headers = {"Content-Range": content_range}
    return body


class ResourceTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.cache = Path(folder.name) / "cache"
        self.local = Path(folder.name) / "local"
        self.cache.mkdir()
        self.local.mkdir()
        self.packs = [resources.Pack(kind, len(kind), sha256(kind.encode()).hexdigest())
                      for kind in ("Music", "NPC", "Police", "Radio")]
        self.enterContext(patch("tools.resources.cache_dir", return_value=self.cache))
        self.enterContext(patch("tools.resources.PACKS", self.packs))
        self.open = self.enterContext(patch("tools.resources.urlopen"))

    def test_offline_mixed_sources_and_unchanged_content_across_versions(self):
        for pos, pack in enumerate(self.packs):
            path = (self.local if pos % 2 else self.cache) / f"Database-{pack.kind}-older.zip"
            path.write_bytes(pack.kind.encode())
        approve = Mock()
        result = resources.acquire(self.local, approve)
        self.assertEqual(len(result), 4)
        approve.assert_not_called()
        self.open.assert_not_called()

    def test_one_damaged_pack_only_downloads_that_pack(self):
        for pack in self.packs:
            (self.cache / pack.filename).write_bytes(pack.kind.encode())
        damaged = self.packs[1]
        (self.cache / damaged.filename).write_bytes(b"bad")
        self.open.return_value = response(b"NPC")
        result = resources.acquire(None, lambda: True)
        self.open.assert_called_once()
        self.assertTrue(self.open.call_args.args[0].full_url.endswith(damaged.filename))
        self.assertTrue(damaged.matches(result["NPC"]))
        resources.acquire(None, lambda: False)
        self.open.assert_called_once()

    def test_offline_missing_pack_fails_without_network(self):
        with self.assertRaises(ValueError):
            resources.acquire(None, lambda: False)
        self.open.assert_not_called()

    def test_interrupted_download_resumes_after_retry(self):
        pack = self.packs[2]
        self.open.side_effect = [response(b"Po"), response(b"lice", 206, "bytes 2-5/6")]
        with self.assertRaises(OSError):
            resources.download(pack, self.cache)
        self.assertFalse((self.cache / pack.filename).exists())
        self.assertTrue(pack.matches(resources.download(pack, self.cache)))
        self.assertEqual(self.open.call_args.args[0].get_header("Range"), "bytes=2-")

    def test_reject_bad_range_and_restart_on_full_response(self):
        pack = self.packs[0]
        partial = self.cache / f"{pack.checksum}.part"
        partial.write_bytes(b"Mu")
        self.open.side_effect = [response(b"usic", 206, "bytes 1-4/5"), response(b"Music")]
        with self.assertRaises(OSError):
            resources.download(pack, self.cache)
        self.assertTrue(pack.matches(resources.download(pack, self.cache)))
        self.assertFalse(partial.exists())

    def test_invalid_digest_is_never_published(self):
        pack = self.packs[0]
        self.open.return_value = response(b"wrong")
        with self.assertRaises(ValueError):
            resources.download(pack, self.cache)
        self.assertFalse(list(self.cache.iterdir()))
