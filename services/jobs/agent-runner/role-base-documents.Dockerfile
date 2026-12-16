ARG AGENT_RUNNER_IMAGE
FROM ${AGENT_RUNNER_IMAGE}

USER 10001:10001

# Производный профиль требует готовых средств чтения документов в базовом образе.
RUN --network=none python3 -c 'import csv, zipfile, xml.etree.ElementTree' \
	&& test -x /usr/bin/libreoffice \
	&& test -r /etc/libreoffice/registry/writer.xcd \
	&& test -r /etc/libreoffice/registry/calc.xcd \
	&& test -r /etc/libreoffice/registry/impress.xcd \
	&& pdftotext -v && pdftoppm -v \
	&& tesseract --list-langs | grep -Fxq rus \
	&& tesseract --list-langs | grep -Fxq eng
