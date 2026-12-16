"""Чтение одного документа в одноразовом изолированном процессе без сети."""

import base64
import csv
import io
import json
import os
from pathlib import Path
import re
import resource
import subprocess
import sys
import zipfile

# Все имена внутри песочницы фиксированы. Оригинальное имя в команды не попадает.
LIMIT = 256 * 1024
MAX_PAGES = 48
MAX_SCANS = 12
MAX_OUTPUT = 7 * 1024 * 1024
resource.setrlimit(resource.RLIMIT_AS, (1536 << 20, 1536 << 20))
resource.setrlimit(resource.RLIMIT_FSIZE, (64 << 20, 64 << 20))
resource.setrlimit(resource.RLIMIT_CPU, (24, 24))
resource.setrlimit(resource.RLIMIT_CORE, (0, 0))

def tool(command, *args):
    with open("stdout", "wb") as stream:
        program = "/usr/lib/libreoffice/program/soffice.bin" if command == "libreoffice" else "/usr/bin/" + command
        env = os.environ.copy()
        if command == "libreoffice":
            # Обёртка oosplash требует procfs. Вызываем только движок из системного пакета.
            env["LD_LIBRARY_PATH"] = "/usr/lib/libreoffice/program"
        for first in (True, False):
            result = subprocess.run([program, *args], stdin=subprocess.DEVNULL,
                                    stdout=stream, stderr=subprocess.DEVNULL, env=env, timeout=20)
            # Код 81 запрашивает перезапуск после инициализации одноразового профиля.
            if first and command == "libreoffice" and result.returncode == 81:
                continue
            result.check_returncode()
            break
    with open("stdout", "rb") as stream:
        result = stream.read(LIMIT + 1)
    if len(result) > LIMIT:
        raise ValueError("tool output exceeded limit")
    return result.decode("utf-8").strip()

def convert(source, output):
    tool("libreoffice", "-env:UserInstallation=file:///tmp/lo", "--headless",
         "--norestore", "--nodefault", "--nofirststartwizard", "--convert-to",
         output, "--outdir", "/tmp", source.name)

def ocr(path):
    return tool("tesseract", path, "stdout", "-l", "rus+eng", "--psm", "6")

def pages(source, vision):
    info = tool("pdfinfo", source)
    count = int(re.search(r"(?m)^Pages:\s+(\d+)", info)[1])
    if not 0 < count <= MAX_PAGES or re.search(r"(?m)^Encrypted:\s+yes", info):
        raise ValueError("unavailable PDF")
    scans = 0
    size = 0
    for page in range(1, count + 1):
        bounds = ["-f", str(page), "-l", str(page)]
        content = tool("pdftotext", *bounds, "-layout", "-enc", "UTF-8", source, "-")
        title = f"[Страница {page}]"
        if not content:
            scans += 1
            if scans > MAX_SCANS:
                raise ValueError("too many scans")
            tool("pdftoppm", *bounds, "-singlefile", "-scale-to", "2000", "-png", source, "scan")
            if vision:
                image = Path("scan.png").read_bytes()
                size += len(image)
                if size > MAX_OUTPUT:
                    raise ValueError("images exceed limit")
                yield {"page": page, "png": base64.b64encode(image).decode("ascii")}
                content = "[изображение приложено]"
            else:
                content = ocr("scan.png")
                if not content:
                    raise ValueError("empty scan")
                title = f"[Страница {page}, OCR]"
        yield {"text": title + "\n" + content}

def read(ext, vision):
    source = Path("source" + ext)
    source.write_bytes(sys.stdin.buffer.read())
    if ext in (".png", ".jpg", ".jpeg", ".gif", ".webp"):
        content = ocr(source)
        if not content:
            raise ValueError("empty scan")
        yield {"text": "[OCR]\n" + content}
        return
    if ext in (".docx", ".pptx", ".xlsx", ".odt", ".ods"):
        with zipfile.ZipFile(source) as archive:
            items = archive.infolist()
            if len(items) > 512 or sum(i.file_size for i in items) > 48 << 20:
                raise ValueError("archive exceeds limits")
    if ext in (".xls", ".xlsx", ".ods"):
        # При -1 LibreOffice экспортирует каждый лист в свой файл с именем листа.
        convert(source, "csv:Text - txt - csv (StarCalc):44,34,76,1,,0,false,true,true,false,false,-1")
        for sheet in sorted(Path(".").glob("source-*.csv")):
            if sheet.stat().st_size > LIMIT:
                raise ValueError("sheet exceeds limit")
            rows = csv.reader(io.StringIO(sheet.read_text(encoding="utf-8")))
            text = "\n".join(f"{n}: " + "\t".join(row) for n, row in enumerate(rows, 1))
            yield {"text": "[Лист " + sheet.stem[7:] + "]\n" + text}
        return
    if ext != ".pdf":
        convert(source, "pdf")
        source = Path("source.pdf")
    yield from pages(source, vision)

parts = []
total = 0
for part in read(sys.argv[1], sys.argv[2] == "true"):
    total += len(part.get("text", "").encode("utf-8"))
    if total > LIMIT or len(parts) >= 128:
        raise ValueError("document exceeds limits")
    parts.append(part)
if not parts:
    raise ValueError("empty document")
json.dump(parts, sys.stdout, ensure_ascii=False)
