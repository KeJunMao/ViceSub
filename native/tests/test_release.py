from hashlib import sha256
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from zipfile import ZipFile

from tools import catalog, notes, release


class ReleaseTest(unittest.TestCase):
    def test_tag_and_inputs(self):
        for tag in ("", "native-v1", "v0.3.2", release.PROGRAM_TAG + "-dev", "native-catalog-v1"):
            with self.assertRaises(ValueError):
                release.validate_release(tag, "catalog.vsc", None)
        release.validate_release(None, None, None)
        release.validate_release(release.PROGRAM_TAG, "catalog.vsc", None)
        with self.assertRaises(ValueError):
            release.validate_release(release.PROGRAM_TAG, None, None)
        with self.assertRaises(ValueError):
            release.validate_release(release.PROGRAM_TAG, "catalog.vsc", "program.exe")
        with patch.dict(release.METADATA, release=release.CATALOG_TAG):
            with self.assertRaises(ValueError):
                release.validate_release(release.CATALOG_TAG, "catalog.vsc", None)
            release.validate_release(release.CATALOG_TAG, "catalog.vsc", "program.exe")

    def test_format_checksum_and_layout_are_pinned(self):
        data = catalog.HEADER.pack(catalog.MAGIC, 1, 0, 0, 1, 0, catalog.BLOCK, 0, 0)
        for metadata in (release.METADATA, {**release.METADATA, "sha256": sha256(data).hexdigest()},
                         {**release.METADATA, "format": "VSNAT04"}, {**release.METADATA, "game": "1.0.2.2"}):
            with self.assertRaises(ValueError):
                release.subtitle_files(data, metadata)

    def test_component_reuse_rejects_extraneous_members(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "test.exe"
            with ZipFile(path, "w") as archive:
                for name in (*release.NOTICES, *release.SUBTITLES, "../bad"):
                    archive.writestr(name, b"")
            with self.assertRaises(ValueError):
                release.read_component(path, release.SUBTITLES)

    def test_program_and_subtitle_payloads_are_disjoint(self):
        self.assertTrue(set(release.PROGRAM).isdisjoint(release.SUBTITLES))
        self.assertEqual(set(release.SUBTITLES), {"ViceSubNative/catalog.vsc", "ViceSubNative/catalog.json"})
        self.assertEqual(set(release.PROGRAM), {"ViceSubNative.asi", "ViceSubNative/settings.ini",
                                                "ViceSubNative/program.json"})

    def test_download_links_use_the_owning_release(self):
        program = "native-v0.3.3"
        for source, tag in ((program, program), ("native-v0.3.2", program),
                            ("native-catalog-v2027.1.1.1", "native-catalog-v2027.1.1.1")):
            metadata = {"release": source, "version": "2027.1.1.1"}
            body = notes.render("https://example.test", tag, "Changes", metadata, "0.3.3")
            self.assertIn(f"/{program}/ViceSubNative-Program-0.3.3.exe)", body)
            self.assertIn(f"/{source}/ViceSubNative-Subtitles-2027.1.1.1.exe)", body)
            self.assertIn(f"/{tag}/ViceSubNative-Full-0.3.3-2027.1.1.1.exe)", body)
            self.assertIn("Changes", body)
            for name in ("ViceSubNative.asi", "catalog.vsc", "SHA256SUMS.txt"):
                self.assertIn(f"/{tag}/{name})", body)
