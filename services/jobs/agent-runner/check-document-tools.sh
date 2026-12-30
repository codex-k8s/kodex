#!/bin/sh
# Проверяем реальное чтение трёх форматов и распознавание страницы без текстового слоя.
set -eu

scratch=$(mktemp -d)
trap 'rm -r -- "$scratch"' EXIT
cd "$scratch"
export HOME="$scratch" XDG_CONFIG_HOME="$scratch/config" XDG_CACHE_HOME="$scratch/cache"
export LC_ALL=C.UTF-8 OMP_THREAD_LIMIT=1

# Выполняется от UID роли без сети. Обе установки работают в пределах временного
# каталога, с проверкой целостности и без запуска сторонних сценариев установки.
for program in bash rg jq zip unzip git file python python3 pip pip3 node npm npx; do
  command -v "$program" >/dev/null
done
export PIP_NO_INDEX=1 PIP_DISABLE_PIP_VERSION_CHECK=1
python3 -m pip --version
python3 -m venv --copies env
wheel=$(find /usr/share/python-wheels -name 'setuptools-*.whl' -type f -print -quit)
test -s "$wheel"
printf '%s --hash=sha256:%s\n' "$wheel" "$(sha256sum "$wheel" | cut -d ' ' -f 1)" > requirements.txt
env/bin/python -m pip install --no-index --no-deps --force-reinstall --require-hashes -r requirements.txt
env/bin/python -c 'import setuptools'

export NPM_CONFIG_CACHE="$scratch/npm-cache" NPM_CONFIG_OFFLINE=true NPM_CONFIG_UPDATE_NOTIFIER=false
mkdir package
printf '%s\n' '{"name":"offline-fixture","version":"1.0.0","scripts":{"postinstall":"exit 9"}}' > package/package.json
printf '%s\n' 'module.exports = 2519' > package/index.js
tar -czf fixture.tgz package
printf '%s\n' '{"name":"workspace-probe","version":"1.0.0","private":true}' > package.json
npm --version
npm install --ignore-scripts --offline --no-bin-links --no-audit --no-fund ./fixture.tgz
jq -e '.packages["node_modules/offline-fixture"].integrity | startswith("sha512-")' package-lock.json >/dev/null
npm ci --ignore-scripts --offline --no-bin-links --no-audit --no-fund
node -e 'if (require("offline-fixture") !== 2519) process.exit(1)'

python3 -c 'import csv, zipfile, xml.etree.ElementTree, lxml, odf, reportlab, xlsxwriter, PyPDF2'

tesseract --list-langs > languages.txt
grep -Fxq rus languages.txt
grep -Fxq eng languages.txt

convert() {
  timeout 40s libreoffice -env:UserInstallation="file://$scratch/profile" \
    --headless --norestore --convert-to "$@"
}

printf '%s\n' '<html><head><meta charset="UTF-8"></head><body><h1>Сумма 12600 рублей</h1></body></html>' > document.html
printf '%s\n' 'Позиция;Количество' 'Монитор;1478' > sheet.csv
cat > slides.fodp <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"
 xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0"
 office:mimetype="application/vnd.oasis.opendocument.presentation" office:version="1.2">
 <office:body><office:presentation><draw:page draw:name="Slide 1">
  <draw:frame svg:x="2cm" svg:y="2cm" svg:width="18cm" svg:height="4cm">
   <draw:text-box><text:p>Продажи 5927</text:p></draw:text-box>
  </draw:frame>
 </draw:page></office:presentation></office:body>
</office:document>
EOF
convert 'docx:Office Open XML Text' document.html
convert xlsx '--infilter=Text - txt - csv (StarCalc):59,34,76,1' sheet.csv
convert xls sheet.xlsx
convert pptx slides.fodp
convert pdf document.docx sheet.xlsx slides.pptx

# LibreOffice может вернуть успешный код даже при отсутствии выходного файла.
for name in document sheet slides; do
  pdftotext -layout "$name.pdf" "$name.txt"
done
grep -Fq 'Сумма 12600' document.txt
grep -Fq 'Монитор' sheet.txt
grep -Fq '1478' sheet.txt
grep -Fq 'Продажи 5927' slides.txt
pdftoppm -singlefile -f 1 -l 1 -r 200 -png document.pdf page
python3 - <<'PYTHON'
from docx import Document
from openpyxl import load_workbook
import xlrd
from PIL import Image

document = Document("document.docx")
assert any("12600" in p.text for p in document.paragraphs)
assert xlrd.open_workbook("sheet.xls").sheet_by_index(0).cell_value(1, 0) == "Монитор"
sheet = load_workbook("sheet.xlsx").active
assert sheet["A2"].value == "Монитор" and str(sheet["B2"].value) == "1478"
with Image.open("page.png") as page:
    page.verify()
PYTHON
timeout 30s tesseract page.png stdout -l rus+eng --psm 6 > recognized.txt
grep -Fq '12600' recognized.txt
grep -Fq 'рублей' recognized.txt

# Утилита вызывается сотрудником через штатную команду Python.
timeout 35s python3 -I -m kodex_ocr page.png заказ.xlsx --language rus --layout text
python3 -I - <<'PYTHON'
from openpyxl import load_workbook
from pathlib import Path
import stat
result = Path("заказ.xlsx")
info = result.lstat()
assert stat.S_ISREG(info.st_mode) and info.st_nlink == 1
assert (info.st_uid, info.st_gid, stat.S_IMODE(info.st_mode)) == (10002, 29000, 0o640)
book = load_workbook(result)
assert any("12600" in str(cell.value) for cell in book.active["A"])
assert book["Слова"].max_row > 1
book.close()
PYTHON
