"""Локальное распознавание одной рабочей копии по явному вызову сотрудника."""

import argparse
from bisect import bisect_right
from dataclasses import dataclass
from decimal import Decimal
import io
import json
import os
from pathlib import Path
import re
import shutil
import stat
from statistics import median
import subprocess
import sys
import tempfile
import time
import warnings

from PIL import Image, ImageChops, ImageFilter, ImageOps
from openpyxl import Workbook, load_workbook
from openpyxl.styles import PatternFill


MAX_PIXELS = 16_000_000
MAX_BYTES = 24 * 1024 * 1024
MIN_CONFIDENCE = 72
MAX_WORDS = 6000
WARNING = PatternFill(patternType="solid", fgColor="FFFFC857")


class Rejected(Exception):
    """Закрытый код ошибки без имени, содержимого и диагностики внешней программы."""


@dataclass(frozen=True)
class Word:
    x: int
    y: int
    width: int
    height: int
    confidence: float
    text: str

    @property
    def middle(self):
        return self.y + self.height / 2


def read_copy(name):
    # Принимаем command_path из текущего каталога либо относительный путь к копии.
    parts = name.removeprefix(os.getcwd() + "/").split("/")
    if any(p in ("", ".", "..") for p in parts):
        raise Rejected("INVALID_INPUT_PATH")
    parent = os.open(".", os.O_DIRECTORY)
    try:
        for part in parts[:-1]:
            child = os.open(part, os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=parent)
            os.close(parent)
            parent = child
        fd = os.open(parts[-1], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=parent)
        with os.fdopen(fd, "rb") as stream:
            meta = os.fstat(fd)
            if not stat.S_ISREG(meta.st_mode) or meta.st_nlink != 1 or not 0 < meta.st_size <= MAX_BYTES:
                raise Rejected("INVALID_INPUT_FILE")
            data = stream.read(MAX_BYTES + 1)
            if len(data) != meta.st_size or os.fstat(fd).st_mtime_ns != meta.st_mtime_ns:
                raise Rejected("INPUT_CHANGED")
    except FileNotFoundError:
        raise Rejected("INPUT_NOT_FOUND") from None
    except PermissionError:
        raise Rejected("INPUT_ACCESS_DENIED") from None
    except OSError:
        raise Rejected("INVALID_INPUT_PATH") from None
    finally:
        os.close(parent)
    try:
        with Image.open(io.BytesIO(data), formats=["JPEG", "PNG"]) as source:
            if max(source.size) > 10_000 or source.width * source.height > MAX_PIXELS or getattr(source, "is_animated", False):
                raise Rejected("UNSUPPORTED_IMAGE_SIZE_OR_FRAMES")
            image = ImageOps.exif_transpose(source)
            if "A" in image.getbands() or "transparency" in image.info:
                rgba = image.convert("RGBA")
                image = Image.new("RGB", image.size, "white")
                image.paste(rgba, mask=rgba.getchannel("A"))
            return image.convert("L")
    except (OSError, ValueError, Image.DecompressionBombError):
        raise Rejected("INVALID_IMAGE") from None


def straighten(image):
    # Строки текста дают наибольший контраст горизонтальной проекции при нулевом наклоне.
    small = image.copy()
    small.thumbnail((720, 720))
    ink = ImageOps.invert(small)

    def score(angle):
        rotated = ink.rotate(angle, resample=Image.Resampling.BILINEAR)
        strip = rotated.resize((1, rotated.height), Image.Resampling.BOX)
        return sum(value ** 2 for value in strip.tobytes())

    angle = max(range(-7, 8), key=score)
    if angle and score(angle) > 1.04 * score(0):
        return image.rotate(angle, resample=Image.Resampling.BICUBIC, expand=True, fillcolor=255), angle
    return image, 0


def prepare(image, rotation, corners):
    if rotation:
        image = image.rotate(rotation, expand=True)
    if corners:
        # QUAD принимает вершины от верхней левой против часовой стрелки.
        points = list(zip(corners[::2], corners[1::2]))
        if any(not (0 <= x <= image.width and 0 <= y <= image.height) for x, y in points):
            raise Rejected("INVALID_CORNERS")
        for a, b, c in zip(points, points[1:] + points[:1], points[2:] + points[:2]):
            if (b[0]-a[0])*(c[1]-b[1]) >= (b[1]-a[1])*(c[0]-b[0]):
                raise Rejected("INVALID_CORNERS")
        image = image.transform(image.size, Image.Transform.QUAD, corners, Image.Resampling.BICUBIC)
    image.thumbnail((3000, 3000))
    # Локальный порог следует за тенями. Общий порог терял цифры на краю снимка.
    local = image.filter(ImageFilter.BoxBlur(radius=10))
    contrast = ImageChops.subtract(local.point(lambda n: .7 * n), image)
    page, angle = straighten(contrast.point(lambda n: 0 if n else 255))
    if max(page.size) < 1200:
        page = page.resize((page.width * 2, page.height * 2), Image.Resampling.LANCZOS)
    return page, angle


class Reader:
    def __init__(self, languages, deadline):
        self.command = shutil.which("tesseract")
        self.languages = languages
        self.deadline = deadline
        self.calls = 0
        self.seconds = 0
        if not self.command:
            raise Rejected("TESSERACT_MISSING")
        available = self.invoke(["--list-langs"], b"").splitlines()
        if not set(languages.split("+")).issubset(available):
            raise Rejected("LANGUAGE_UNAVAILABLE")

    def invoke(self, arguments, data):
        remaining = self.deadline - time.monotonic()
        if remaining <= 0:
            raise Rejected("OCR_TIMEOUT")
        try:
            result = subprocess.run([self.command, *arguments], input=data, stdout=subprocess.PIPE,
                                    stderr=subprocess.DEVNULL, env={"OMP_THREAD_LIMIT": "1"},
                                    timeout=remaining, check=True)
            return result.stdout.decode("utf-8")
        except subprocess.TimeoutExpired:
            raise Rejected("OCR_TIMEOUT") from None
        except (OSError, subprocess.CalledProcessError, UnicodeError):
            raise Rejected("OCR_FAILED") from None

    def scan(self, image, mode):
        data = io.BytesIO()
        image.save(data, format="PNG", compress_level=1)
        self.calls += 1
        started = time.monotonic()
        result = self.invoke(["stdin", "stdout", "-l", self.languages, "--psm", str(mode), "tsv"], data.getvalue())
        self.seconds += time.monotonic() - started
        words = []
        for line in result.splitlines():
            fields = line.split("\t", 11)
            if len(fields) == 12 and fields[0] == "5" and fields[11].strip():
                words.append(Word(*map(int, fields[6:10]), float(fields[10]), fields[11].strip()))
                if len(words) > MAX_WORDS:
                    raise Rejected("TOO_MANY_WORDS")
        return words


def lines(words):
    rows = []
    for word in sorted(words, key=lambda w: w.middle):
        if not rows or word.middle - rows[-1][0].middle > max(word.height, rows[-1][0].height) * .65:
            rows.append([])
        rows[-1].append(word)
    return [sorted(row, key=lambda w: w.x) for row in rows]


def dividers(rows, height, width):
    # Общие вертикальные полосы между словами. Пропущенная ячейка не сдвигает соседей.
    occupied = bytearray(width)
    for row in rows:
        for word in row:
            occupied[word.x:word.x+word.width] = b"\x01" * word.width
    edges = [m for m in re.finditer(rb"\x00+", occupied)
             if m.start() and m.end() < width and m.end() - m.start() > 1.6 * height]
    return [(m.start() + m.end()) // 2 for m in edges]


def value_for(text, table):
    # Серийные номера, коды и значения за пределами точности Excel остаются текстом.
    if table and re.fullmatch(r"-?(?:0|[1-9][0-9]*)(?:[.,][0-9]+)?", text):
        normalized = text.replace(",", ".")
        if len(normalized.replace(".", "").lstrip("-")) <= 15:
            return Decimal(normalized)
    return text or None


def cell_data(row, table):
    text = " ".join(w.text for w in row)
    if len(text) > 32767:
        raise Rejected("CELL_TOO_LONG")
    confidence = min((w.confidence for w in row), default=0)
    return value_for(text, table), confidence


def assemble(image, words, reader, layout, retries):
    if not words:
        raise Rejected("REQUEST_CLEARER_PHOTO")
    rows = lines(words)
    height = median(w.height for w in words)
    cuts = dividers(rows, height, image.width) if layout != "text" and len(rows) > 1 else []
    if len(cuts) > 63 or len(rows) * (len(cuts) + 1) > 12000:
        raise Rejected("TABLE_TOO_LARGE")
    result, flagged = [], set()
    edges = [0, *cuts, image.width]
    for r, row in enumerate(rows):
        columns = [[] for _ in edges[1:]]
        for word in row:
            columns[bisect_right(cuts, word.x)].append(word)
        values = []
        top = min(w.y for w in row)
        bottom = max(w.y + w.height for w in row)
        for c, column in enumerate(columns):
            value, confidence = cell_data(column, bool(cuts))
            if confidence < MIN_CONFIDENCE:
                flagged.add((r, c))
                # Один вариант на фрагмент. Новые символы не подставляем в пустые ячейки.
                if column and retries and reader.deadline - time.monotonic() > 2:
                    box = (max(edges[c], column[0].x - 6), max(0, top - 4),
                           min(edges[c+1], column[-1].x + column[-1].width + 6), min(image.height, bottom + 4))
                    crop = image.crop(box)
                    if crop.width * crop.height < min(500000, image.width * image.height // 2):
                        variant = ImageOps.autocontrast(crop.resize((crop.width * 2, crop.height * 2)))
                        alternative, quality = cell_data(reader.scan(variant, 7), bool(cuts))
                        retries -= 1
                        if quality <= confidence:
                            retries = 0
                        elif quality >= MIN_CONFIDENCE:
                            if alternative == value:
                                flagged.discard((r, c))
                            else:
                                # Расхождение требует проверки. Первый вариант остаётся на листе «Слова».
                                value = alternative
            values.append(value)
        result.append(values)
    if layout == "table" and not cuts:
        flagged.update((r, 0) for r in range(len(rows)))
    return result, flagged


def workbook(path, rows, flagged, words):
    book = Workbook()
    sheet = book.active
    sheet.title = "Таблица" if len(rows[0]) > 1 else "Текст"
    for r, values in enumerate(rows):
        for c, value in enumerate(values):
            cell = sheet.cell(r + 1, c + 1, value)
            if isinstance(value, str):
                cell.data_type = "s"
            if (r, c) in flagged:
                cell.fill = WARNING
    geometry = book.create_sheet("Слова")
    geometry.append(["X", "Y", "Ширина", "Высота", "Уверенность", "Первый проход"])
    for i, word in enumerate(words, 2):
        geometry.append([word.x, word.y, word.width, word.height, word.confidence, word.text])
        geometry.cell(i, 6).data_type = "s"
    book.save(path)
    checked = load_workbook(path, data_only=False)
    try:
        page = checked.active
        if (page.max_row, page.max_column) != (len(rows), len(rows[0])):
            raise Rejected("INVALID_WORKBOOK_SIZE")
        metadata = checked["Слова"]
        for i, word in enumerate(words, 2):
            cell = metadata.cell(i, 6)
            if cell.data_type != "s" or cell.value != word.text:
                raise Rejected("INVALID_WORKBOOK_WORD")
        for r, values in enumerate(rows):
            for c, value in enumerate(values):
                cell = page.cell(r + 1, c + 1)
                if isinstance(value, Decimal):
                    valid = cell.data_type == "n" and Decimal(str(cell.value)) == value
                else:
                    valid = cell.value == value and (value is None or cell.data_type == "s")
                if not valid or (cell.fill.patternType == "solid") != ((r, c) in flagged):
                    raise Rejected("INVALID_WORKBOOK_CELL")
    finally:
        checked.close()


def share_checked_workbook(path):
    # В рабочей области команду и выдачу выполняют разные UID.
    # Даём группе чтение только проверенной книги перед её появлением в work.
    writer = (10002, 29000)
    if (os.geteuid(), os.getegid()) != writer:
        return
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    try:
        info = os.fstat(fd)
        if (not stat.S_ISREG(info.st_mode) or info.st_nlink != 1
                or (info.st_uid, info.st_gid) != writer):
            raise Rejected("INVALID_OUTPUT_FILE")
        os.fchmod(fd, 0o640)
    finally:
        os.close(fd)


def run(args):
    started = time.monotonic()
    if Path(args.output).name != args.output or not args.output.endswith(".xlsx"):
        raise Rejected("INVALID_OUTPUT_PATH")
    if os.path.lexists(args.output):
        raise Rejected("OUTPUT_EXISTS")
    image = read_copy(args.input)
    reader = Reader(args.language, started + args.seconds)
    image, angle = prepare(image, args.rotate, args.corners)
    words = reader.scan(image, 6)
    rows, flagged = assemble(image, words, reader, args.layout, args.retries)
    with tempfile.TemporaryDirectory(dir=".") as scratch:
        # openpyxl пишет промежуточный XML через tempfile.
        previous = tempfile.tempdir
        try:
            tempfile.tempdir = os.path.abspath(scratch)
            path = Path(scratch) / "checked.xlsx"
            workbook(path, rows, flagged, words)
            share_checked_workbook(path)
            os.link(path, args.output, follow_symlinks=False)
        finally:
            tempfile.tempdir = previous
    return {"rows": len(rows), "columns": len(rows[0]), "words": len(words),
            "review": len(flagged), "angle": angle, "passes": reader.calls,
            "ocr_ms": round(reader.seconds * 1000), "total_ms": round((time.monotonic() - started) * 1000),
            "request_clearer_photo": len(flagged) * 2 > len(rows) * len(rows[0])}


def main():
    parser = argparse.ArgumentParser(description="Read one working copy into a new local XLSX file.")
    parser.add_argument("input")
    parser.add_argument("output")
    parser.add_argument("--layout", choices=["auto", "table", "text"], default="auto")
    parser.add_argument("--language", choices=["rus", "rus+eng", "eng"], default="rus+eng")
    parser.add_argument("--rotate", type=int, choices=[0, 90, 180, 270], default=0)
    parser.add_argument("--corners", type=int, nargs=8, help="TL BL BR TR pairs after orientation")
    parser.add_argument("--retries", type=int, choices=range(4), default=2)
    parser.add_argument("--seconds", type=int, choices=range(1, 41), default=20, metavar="1..40")
    os.umask(0o077)
    warnings.simplefilter("ignore", UserWarning)
    try:
        print(json.dumps(run(parser.parse_args())))
    except FileExistsError:
        print("OUTPUT_EXISTS", file=sys.stderr)
        return 2
    except PermissionError:
        print("OUTPUT_ACCESS_DENIED", file=sys.stderr)
        return 2
    except Rejected as error:
        print(str(error), file=sys.stderr)
        return 2
    except Exception:
        print("LOCAL_PROCESSING_FAILED", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
