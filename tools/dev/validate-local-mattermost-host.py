#!/usr/bin/env python3
"""Проверяет явный FQDN профиля Mattermost без DNS-запросов."""
import ipaddress
import re
import sys


def valid_host(host):
    """Проверяет тот же канонический LDH-формат, что NormalizeHostname egress."""
    labels = host.split('.')
    if not (len(host) <= 253 and len(labels) >= 2 and all(
        re.fullmatch(r'[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?', label)
        for label in labels
    )):
        return False
    try:
        ipaddress.ip_address(host)
    except ValueError:
        return True
    return False


def main():
    if len(sys.argv) != 3:
        sys.exit('Local Mattermost host validation requires profile and host')
    profile, host = sys.argv[1:]
    if profile == 'web-with-mattermost':
        if not valid_host(host):
            sys.exit('Mattermost host is required and must be an exact lowercase DNS name')
    elif profile != 'web-only' or host:
        sys.exit('Mattermost host is forbidden for the web-only profile')


if __name__ == '__main__':
    main()
