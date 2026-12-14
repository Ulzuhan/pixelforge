"""Keep editor translations in step with the shared language switcher."""
import json
import unittest
from pathlib import Path

SRC = Path(__file__).resolve().parents[2] / "src"


class EditorLocales(unittest.TestCase):
    def test_catalogues_cover_every_language_and_message(self):
        navigation = json.loads((SRC / "suite/catalog.json").read_text(encoding="utf-8"))
        messages = {
            file.stem: json.loads(file.read_text(encoding="utf-8"))
            for file in (SRC / "locales").glob("*.json")
        }
        self.assertEqual(set(navigation["langs"]), set(messages))
        for lang, catalog in messages.items():
            with self.subTest(lang=lang):
                self.assertEqual(set(messages["en"]), set(catalog))
                for key, value in catalog.items():
                    self.assertIsInstance(value, str, key)
                    self.assertTrue(value.strip(), key)
