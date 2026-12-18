"""Проверка чтения больших листов без запуска офисных приложений и доступа к сети."""

import runpy
import tempfile
import unittest
from pathlib import Path

READER = Path(__file__).resolve().parents[2] / "services/jobs/agent-runner/internal/codex/document_reader.py"
MODULE = runpy.run_path(str(READER))


class SpreadsheetTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)

    def sheet(self, name, data):
        file = self.root / ("source-" + name + ".csv")
        file.write_text(data, encoding="utf-8")
        return file

    def test_complete_table(self):
        sheet = self.sheet("Роли", 'Иван,"а,б"\n"Много\nстрок",2\n')
        self.assertEqual(MODULE["spreadsheet"]([sheet]), [
            {"text": "[Лист Роли]\n1: Иван\tа,б\n2: Много\nстрок\t2"}
        ])

    def test_large_multisheet_file(self):
        first = self.sheet("Начало", ("товар," + "а" * 100 + "\n") * 1702)
        last = self.sheet("Итоги", "итого,1702")
        result = MODULE["spreadsheet"]([first, last])
        self.assertIn("Неполный лист", result[0]["text"])
        self.assertIn("5: товар", result[0]["text"])
        self.assertTrue(result[0]["text"].endswith("а" * 100))
        self.assertEqual(result[1]["text"], "[Лист Итоги]\n1: итого\t1702")
        self.assertLessEqual(sum(len(it["text"].encode()) + 2 for it in result), MODULE["LIMIT"])

    def test_aggregate_limit_counts_row_numbers(self):
        paths = [self.sheet(str(i), "слово,100\n" * 8000) for i in range(2)]
        self.assertTrue(all(path.stat().st_size < MODULE["LIMIT"] for path in paths))
        self.assertTrue(all("Неполный лист" in part["text"] for part in MODULE["spreadsheet"](paths)))

    def test_missing_or_excessive_sheets(self):
        for sheets in ([], [Path("no-file")] * 129):
            with self.assertRaises(ValueError):
                MODULE["spreadsheet"](sheets)


if __name__ == "__main__":
    unittest.main()
