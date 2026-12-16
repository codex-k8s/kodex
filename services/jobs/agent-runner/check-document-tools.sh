#!/bin/sh
# Проверяем реальное чтение трёх форматов и распознавание страницы без текстового слоя.
set -eu

scratch=$(mktemp -d)
trap 'rm -r -- "$scratch"' EXIT
cd "$scratch"
export HOME="$scratch" XDG_CONFIG_HOME="$scratch/config" XDG_CACHE_HOME="$scratch/cache"
export LC_ALL=C.UTF-8 OMP_THREAD_LIMIT=1

python3 -c 'import csv, zipfile, xml.etree.ElementTree'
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
timeout 30s tesseract page.png stdout -l rus+eng --psm 6 > recognized.txt
grep -Fq '12600' recognized.txt
grep -Fq 'рублей' recognized.txt
