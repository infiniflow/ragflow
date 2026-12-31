"""Check the OSS Docker examples for unsupported metadata database settings."""

import re
from pathlib import Path

DOCKER = Path(__file__).resolve().parents[2] / "docker"


def test_metadata_options():
    env = (DOCKER / ".env").read_text()
    options = re.search(r"^# Available options: (.+)\nDB_TYPE=", env, re.MULTILINE)
    assert options
    advertised = {item.split()[0] for item in options[1].rstrip(".").split(",")}
    assert advertised == {"mysql", "oceanbase", "vastbase"}


def test_gaussdb_metadata_settings():
    for name in (".env", "service_conf.yaml.template"):
        text = (DOCKER / name).read_text()
        for setting in ("GAUSSDB_METADATA_", "DB_TYPE=gaussdb", "METADATA_DB_PROFILE=gaussdb"):
            assert setting not in text, f"{name} advertises {setting}"
