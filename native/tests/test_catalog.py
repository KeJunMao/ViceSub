from compression import zstd
from pathlib import Path
import sqlite3
import tempfile
import unittest
from zipfile import ZipFile
from tools.catalog import (AVIATION, BLOCK, CENTRAL, HELI, OFFICER, database, encode, is_officer_radio,
                           joaat, police_group, program_stations, slot_for)


class CatalogTest(unittest.TestCase):
    def test_archives_are_read_only(self):
        with tempfile.TemporaryDirectory() as directory:
            tracks = Path(directory) / "unified.tracks.sqlite"
            db = sqlite3.connect(tracks)
            db.execute("CREATE TABLE example(id INTEGER)")
            db.close()
            source = Path(directory) / "data.zip"
            with ZipFile(source, "w") as archive:
                archive.writestr("GameSub/.distribution/police/unified.tracks.sqlite.zst",
                                 zstd.compress(tracks.read_bytes()))
                archive.write(tracks, "GameSub/music/tracks.sqlite")
            for kind in ("Police", "Music"):
                with database({kind: source}, kind, "tracks") as connection:
                    self.assertEqual(connection.execute("SELECT * FROM example").fetchall(), [])
                    with self.assertRaises(sqlite3.OperationalError):
                        connection.execute("DROP TABLE example")

    def test_station_names(self):
        self.assertEqual(joaat("RADIO_THE_WIPE"), 0xcbca9aa8)
        self.assertEqual(joaat("radio_wwfm"), 0xacbc6409)
        self.assertEqual(joaat("radio_on_u"), 0x2d31ab60)

    def test_shared_advert_stations(self):
        refs = [{"station": name} for name in ("Emotion 98.3", "The Chamber 106.6", "Emotion 98.3")]
        self.assertEqual(program_stations({"refs": refs}), [0x5869fb39, 0x6c585bec])
        self.assertEqual(program_stations({"refs": [{}], "radio_config_keys": ["radio_wwfm"]}), [0xacbc6409])
        self.assertEqual(program_stations({"refs": [{}]}), [0])

    def test_police_sources(self):
        self.assertEqual(police_group("central_approx_v1"), CENTRAL)
        self.assertEqual(police_group("heli_approx_v1"), HELI)
        self.assertEqual(police_group("aviation_atc_heli_v1"), AVIATION)
        self.assertEqual(police_group("officers_heli_candidate_v1"), OFFICER)

    def test_officer_radio_requires_verified_dispatch_context(self):
        info = {"metadata_status": "verified_speech_context",
                "confirmed": {"speech_context_name": "dispatch_update_request_air"}}
        self.assertTrue(is_officer_radio(info))
        self.assertFalse(is_officer_radio({**info, "metadata_status": "unlinked_resource_subtitle"}))
        self.assertFalse(is_officer_radio({**info, "confirmed": {"speech_context_name": "patrol_riff"}}))
        self.assertFalse(is_officer_radio({"category": "police_radio"}))

    def test_repeated_stream_requires_index(self):
        streams = {0x12000: (4, [15, 15, 16])}
        self.assertEqual(slot_for("audio_12000_0000000f_s00001", streams), (5, 15))
        with self.assertRaises(ValueError):
            slot_for("audio_12000_0000000f", streams)
        with self.assertRaises(ValueError):
            slot_for("audio_12000_0000000f_s00002", streams)

    def test_invalid_cue(self):
        with self.assertRaises(ValueError):
            encode([(1, 0.5, "", "错误")], OFFICER)

    def test_bilingual_text(self):
        data = encode([(0, 1, "Hi", "你好")], OFFICER)
        self.assertIn("你好Hi".encode(), data)
        self.assertLess(len(data), BLOCK)
