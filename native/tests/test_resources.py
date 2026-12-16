from hashlib import sha256
from io import BytesIO
import json
import os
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
        self.enterContext(patch.dict(os.environ, APPDATA=str(self.local), LOCALAPPDATA=str(self.local)))
        self.enterContext(patch("tools.resources.winreg.OpenKey", side_effect=FileNotFoundError))
        self.open = self.enterContext(patch("tools.resources.urlopen"))

    def test_desktop_discovery_and_partial_police_download(self):
        data = self.local / "dev.nsgo.vicesub"
        data.mkdir()
        custom = self.local / "自选目录"
        settings = json.dumps({"Directory": str(custom)})
        (data / "storage.json").write_text(json.dumps({"studio": settings}), encoding="utf-8")
        police = custom / "GameSub/police"
        police.mkdir(parents=True)
        installed = police / "unified.tracks.sqlite"
        installed.write_bytes(b"db")
        segment = resources.Segment("police-metadata", 2, sha256(b"ok").hexdigest(), resources.POLICE, 8)
        desktop = {"Police": {"tracks": (2, sha256(b"db").hexdigest())}}
        self.open.return_value = response(b"ok", 206, f"bytes 8-9/{resources.POLICE.size}")
        with patch("tools.resources.PACKS", [resources.POLICE]), \
                patch("tools.resources.POLICE_SEGMENTS", [resources.POLICE_SEGMENTS[1], segment]), \
                patch("tools.resources.DESKTOP_FILES", desktop):
            result = resources.acquire(None, lambda: True)
            self.assertEqual(result["Police"]["tracks"], installed)
            self.assertEqual(result["Police"]["police-metadata"].read_bytes(), b"ok")
            self.assertEqual(self.open.call_args.args[0].get_header("Range"), "bytes=8-9")
            self.assertEqual(resources.acquire(None, lambda: False), result)
            installed.write_bytes(b"xx")
            with self.assertRaises(ValueError):
                resources.acquire(custom, lambda: False)
            self.open.assert_called_once()

    def test_selected_gamesub_can_mix_with_zip_files(self):
        music = self.local / "music"
        music.mkdir()
        (music / "tracks.sqlite").write_bytes(b"data")
        for pack in self.packs[1:]:
            (self.local / pack.filename).write_bytes(pack.kind.encode())
        with patch.dict(resources.DESKTOP_FILES, Music={"tracks": (4, sha256(b"data").hexdigest())}):
            result = resources.acquire(self.local, lambda: False)
            self.assertEqual(result["Music"]["tracks"], music / "tracks.sqlite")
            self.assertEqual(result["Police"], self.local / self.packs[2].filename)
            self.open.assert_not_called()

    def test_segment_resume_rejects_full_archive_and_wrong_range(self):
        segment = resources.Segment("tracks", 3, sha256(b"ice").hexdigest(), self.packs[2], 3)
        partial = self.cache / f"{segment.checksum}.part"
        partial.write_bytes(b"i")
        self.open.side_effect = [response(b"Police"), response(b"ce", 206, "bytes 3-4/6"),
                                 response(b"ce", 206, "bytes 4-5/6")]
        for _ in range(2):
            with self.assertRaises(OSError):
                resources.download(segment, self.cache)
            self.assertEqual(partial.read_bytes(), b"i")
        self.assertEqual(resources.download(segment, self.cache).read_bytes(), b"ice")
        self.assertEqual(self.open.call_args.args[0].get_header("Range"), "bytes=4-5")
        self.assertTrue(self.open.call_args.args[0].full_url.endswith(self.packs[2].filename))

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
