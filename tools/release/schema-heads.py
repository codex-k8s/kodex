"""Публичные schema pins из закреплённого исходного дерева, без чтения БД."""
import argparse
import json
from pathlib import PurePosixPath
import re
import subprocess

COMPONENTS = ('control-plane', 'internal-rpc-authority', 'email-bridge')
MIGRATION_DIRECTORIES = {
    PurePosixPath('services/internal', name, 'cmd/cli/migrations'): name
    for name in COMPONENTS
}


def heads(repository, source_sha):
    if not re.fullmatch(r'(?!0{40}$)[a-f0-9]{40}', source_sha):
        raise ValueError('Source revision rejected')
    listing = subprocess.run(
        ['git', '--no-replace-objects', '-c', 'protocol.allow=never',
         'ls-tree', '--full-tree', '-rz', source_sha + '^{commit}', '--',
         *(str(path) for path in MIGRATION_DIRECTORIES)],
        cwd=repository, check=True, stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL, timeout=5,
    )
    versions = {name: set() for name in COMPONENTS}
    for entry in listing.stdout.decode('utf-8').split('\0'):
        if not entry:
            continue
        metadata, raw_path = entry.split('\t', 1)
        path = PurePosixPath(raw_path)
        component = MIGRATION_DIRECTORIES.get(path.parent)
        match = re.fullmatch(r'(\d+)_.+\.sql', path.name)
        if component is None or match is None:
            continue
        version = int(match[1])
        mode, kind, _ = metadata.split()
        if mode not in ('100644', '100755') or kind != 'blob' or version in versions[component]:
            raise ValueError('Migration registry rejected')
        versions[component].add(version)
    if not all(versions.values()):
        raise ValueError('Migration registry rejected')
    return {name: max(values) for name, values in versions.items()}


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--repository', required=True)
    parser.add_argument('--source-sha', required=True)
    arguments = parser.parse_args()
    try:
        print(json.dumps(heads(arguments.repository, arguments.source_sha), sort_keys=True))
    except (OSError, ValueError, subprocess.SubprocessError):
        raise SystemExit('Release schema source rejected') from None
