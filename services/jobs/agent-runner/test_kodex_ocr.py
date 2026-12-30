"""Синтетические снимки без рабочих файлов и обращений к модели."""

import argparse
import json
import os
from pathlib import Path
import stat
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

from PIL import Image, ImageChops, ImageDraw, ImageFont
from openpyxl import load_workbook

import kodex_ocr as ocr


FONT = "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"
TABLE = [
    ["Код", "Продукт", "Цена", "Штук"],
    ["00123", "Молоко", 42.75, 12],
    ["00456", "Хлеб", 35.20, 35],
    ["00789", "Сок", 98.50, 90],
    ["00332", "Чай", 75.40, 20],
]


def sample(rows, size=34, skew=0, shadow=False, glare=False):
    image = Image.new("L", (1260, 100 + 90 * len(rows)), 255)
    draw = ImageDraw.Draw(image)
    for r, row in enumerate(rows):
        for c, value in enumerate(row):
            text = f"{value:.2f}".replace(".", ",") if isinstance(value, float) else str(value)
            draw.text(((80, 320, 800, 1080)[c], 50 + 90*r), text, 0,
                      font=ImageFont.truetype(FONT, size))
    if shadow:
        ramp = Image.linear_gradient("L").rotate(90).resize(image.size).point(lambda n: 65 + n * .74)
        image = ImageChops.multiply(image, ramp)
    if glare:
        draw = ImageDraw.Draw(image)
        draw.ellipse((775, 114, 890, 202), 255)
    return image.rotate(skew, resample=Image.Resampling.BICUBIC, expand=True, fillcolor=255)


def score(rows, result, words):
    # Ошибки символов относительно исходной записи. Пустая ячейка не смещает эталон.
    expected = " ".join(f"{x:.2f}".replace(".", ",") if isinstance(x, float) else str(x)
                        for row in rows for x in row)
    actual = " ".join(w.text for w in words)
    costs = list(range(len(actual) + 1))
    for i, symbol in enumerate(expected, 1):
        next_costs = [i]
        for j, received in enumerate(actual, 1):
            next_costs.append(min(next_costs[-1] + 1, costs[j] + 1, costs[j-1] + (symbol != received)))
        costs = next_costs
    matched = sum(a == b for row, output in zip(rows, result) for a, b in zip(row, output))
    return dict(character_errors=costs[-1], characters=len(expected),
                matched=matched, expected=sum(map(len, rows)))


def evaluate(rows, image, mode, language="rus+eng", retries=2):
    image.save("copy.png")
    started = time.monotonic()
    reader = ocr.Reader(language, started + 20)
    original = ocr.read_copy("copy.png")
    baseline = reader.scan(original, 6)
    if baseline:
        raw, flagged = ocr.assemble(original, baseline, reader, mode, 0)
        ocr.workbook("baseline.xlsx", raw, flagged, baseline)
        old = load_workbook("baseline.xlsx")
        raw = list(old.active.values)
        old.close()
    else:
        raw = []
    before = dict(ocr_ms=round(reader.seconds * 1000), total_ms=round((time.monotonic()-started)*1000),
                  passes=reader.calls, **score(rows, raw, baseline))
    args = argparse.Namespace(input="copy.png", output="output.xlsx", rotate=0, language=language,
                              layout=mode, retries=retries, seconds=20, corners=None)
    metrics = ocr.run(args)
    book = load_workbook(args.output)
    result = [list(row) for row in book.active.values]
    words = [ocr.Word(*row) for row in list(book["Слова"].values)[1:]]
    book.close()
    metrics.update(score(rows, result, words))
    print(mode, json.dumps(dict(before=before, after=metrics)))
    return result, metrics


class OCRTests(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        home = os.getcwd()
        os.chdir(scratch.name)
        self.addCleanup(os.chdir, home)

    def test_text(self):
        rows = [["Рабочая ведомость"], ["Сумма 12600 рублей"]]
        actual, metrics = evaluate(rows, sample(rows), "text", "rus")
        self.assertEqual(actual, rows)
        self.assertEqual(metrics["passes"], 1)

    def test_mixed(self):
        rows = [["Заказ номер 407"], ["Модель Monitor Deluxe"]]
        actual, metrics = evaluate(rows, sample(rows, skew=3, shadow=True), "text")
        self.assertEqual(actual, rows)
        self.assertEqual(metrics["angle"], -3)

    def test_table(self):
        actual, metrics = evaluate(TABLE, sample(TABLE, size=28, skew=-3, shadow=True), "auto")
        self.assertEqual(actual, TABLE)
        self.assertFalse(metrics["request_clearer_photo"])

    def test_glare(self):
        actual, metrics = evaluate(TABLE, sample(TABLE, size=28, glare=True), "table")
        self.assertLessEqual(metrics["passes"], 3)
        self.assertIsNone(actual[1][2])
        self.assertGreater(metrics["review"], 0)

    def test_workbook(self):
        row = ["=2+2", "00001", None, "#REF!", "12345678901234567", ocr.value_for("12,35", True)]
        ocr.workbook("book.xlsx", [row], {(0, 2)}, [ocr.Word(1, 2, 3, 4, 50, "=2+2")])
        book = load_workbook("book.xlsx")
        self.assertEqual(book.active["A1"].data_type, "s")
        self.assertEqual(book["Слова"]["F2"].data_type, "s")
        self.assertEqual(book.active["C1"].fill.patternType, "solid")
        self.assertEqual(book.active["F1"].value, 12.35)
        book.close()

    def test_input(self):
        Path("bad").write_bytes(b"not an image")
        Path("shortcut").symlink_to("bad")
        Path("folder").symlink_to(".")
        for path, error in (("bad", "INVALID_IMAGE"), ("missing", "INPUT_NOT_FOUND"),
                            ("../bad", "INVALID_INPUT_PATH"), ("/bad", "INVALID_INPUT_PATH"),
                            ("shortcut", "INVALID_INPUT_PATH"), ("folder/bad", "INVALID_INPUT_PATH")):
            with self.subTest(path=path), self.assertRaisesRegex(ocr.Rejected, error):
                ocr.read_copy(path)

    def test_cli_output_permissions(self):
        sample([["Сумма 12600 рублей"]]).save("лист.png")
        target = Path("заказ.xlsx")
        # Запускаем точку входа с её закрытой umask, как в образе команд.
        command = [sys.executable, "-I", str(Path(ocr.__file__).resolve()), "лист.png",
                   target.name, "--layout", "text", "--language", "rus"]
        subprocess.run(command, check=True, capture_output=True, timeout=35)
        info = target.lstat()
        self.assertTrue(stat.S_ISREG(info.st_mode))
        self.assertEqual(info.st_nlink, 1)
        role = (os.geteuid(), os.getegid()) == (10002, 29000)
        self.assertEqual(stat.S_IMODE(info.st_mode), 0o640 if role else 0o600)
        self.assertEqual(set(os.listdir()), {"лист.png", target.name})
        result = target.read_bytes()
        duplicate = subprocess.run(command, capture_output=True, timeout=10)
        self.assertEqual(duplicate.returncode, 2)
        self.assertIn(b"OUTPUT_EXISTS", duplicate.stderr)
        self.assertEqual(target.read_bytes(), result)

    def test_repeat(self):
        Path("output.xlsx").write_bytes(b"keep")
        with self.assertRaisesRegex(ocr.Rejected, "OUTPUT_EXISTS"):
            ocr.run(argparse.Namespace(output="output.xlsx"))
        self.assertEqual(Path("output.xlsx").read_bytes(), b"keep")

    def test_timeout_and_dependencies(self):
        with patch("shutil.which", return_value=None), self.assertRaisesRegex(ocr.Rejected, "TESSERACT_MISSING"):
            ocr.Reader("rus", time.monotonic()+1)
        with patch.object(ocr.Reader, "invoke", return_value="eng"), self.assertRaisesRegex(ocr.Rejected, "LANGUAGE_UNAVAILABLE"):
            ocr.Reader("rus", time.monotonic()+1)
        with self.assertRaisesRegex(ocr.Rejected, "OCR_TIMEOUT"):
            ocr.Reader("rus", 0)

    def test_limit_retries_to_improving_crops(self):
        image = Image.new("L", (800, 200), 255)
        reader = ocr.Reader("rus", time.monotonic()+10)
        words = [ocr.Word(x, y, 42, 18, 30, "001") for x in (20, 200) for y in (20, 100)]
        improved = [ocr.Word(2, 1, 25, 16, 95, "011")]
        with patch.object(reader, "scan", side_effect=[improved, [words[1]]]) as scan:
            rows, flagged = ocr.assemble(image, words, reader, "table", 3)
            self.assertEqual(scan.call_count, 2)
            self.assertLess(scan.call_args.args[0].width, image.width)
            self.assertEqual(rows[0], ["011", "001"])
            self.assertIn((0, 0), flagged)

    def test_orientation(self):
        image = sample(TABLE)
        image.save("source.jpg", exif=Image.Exif())
        source = ocr.read_copy(str(Path("source.jpg").absolute()))
        self.assertEqual(source.size, image.size)
        tilted = image.rotate(-90, expand=True)
        corners = [0, 0, 0, image.height, image.width, image.height, image.width, 0]
        self.assertEqual(ocr.prepare(tilted, 90, corners)[0].size, image.size)
        with self.assertRaisesRegex(ocr.Rejected, "INVALID_CORNERS"):
            ocr.prepare(image, 0, [0] * 8)

    def test_empty(self):
        with self.assertRaisesRegex(ocr.Rejected, "REQUEST_CLEARER_PHOTO"):
            ocr.assemble(None, [], None, "auto", 2)


if __name__ == "__main__":
    unittest.main()
