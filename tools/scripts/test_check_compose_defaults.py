"""Unit tests for tools/scripts/check_compose_defaults.py."""

from __future__ import annotations

import unittest
from pathlib import Path

from check_compose_defaults import (
    validate_dotenv,
    validate_nginx_separation,
    validate_rendered_default_compose,
    validate_rendered_dev_compose,
    validate_static_compose_files,
)

REPO_ROOT = Path(__file__).resolve().parents[2]
DOCKER_DIR = REPO_ROOT / "docker"


class CheckComposeDefaultsTest(unittest.TestCase):
    def test_checked_in_docker_files_pass_static_checks(self) -> None:
        errors = validate_static_compose_files(DOCKER_DIR)
        self.assertEqual(errors, [])

    def test_dotenv_rejects_hardcoded_admin_passwords(self) -> None:
        self.assertEqual(validate_dotenv("# ADMIN_DEFAULT_PASSWORD=\nSVR_WEB_HTTP_PORT=80\n"), [])
        self.assertEqual(validate_dotenv("ADMIN_DEFAULT_PASSWORD=\n"), [])

        errors = validate_dotenv("ADMIN_DEFAULT_PASSWORD=admin\n")
        self.assertEqual(len(errors), 1)
        self.assertIn("ADMIN_DEFAULT_PASSWORD", errors[0])

        errors = validate_dotenv("DEFAULT_SUPERUSER_PASSWORD=secret\n")
        self.assertEqual(len(errors), 1)
        self.assertIn("DEFAULT_SUPERUSER_PASSWORD", errors[0])

    def test_rendered_default_compose_accepts_minimal_exposure(self) -> None:
        cfg = {
            "services": {
                "es01": {"networks": {"ragflow": None}},
                "mysql": {"networks": {"ragflow": None}},
                "minio": {"networks": {"ragflow": None}},
                "kvrocks": {"networks": {"ragflow": None}},
                "nats": {"networks": {"ragflow": None}},
                "ragflow-cpu": {
                    "ports": [
                        {"target": 80, "published": "80"},
                        {"target": 443, "published": "443"},
                        {"host_ip": "127.0.0.1", "target": 8081, "published": "8081"},
                        {"host_ip": "127.0.0.1", "target": 9381, "published": "9381"},
                    ],
                    "environment": {
                        "KVROCKS_HOST": "kvrocks",
                        "KVROCKS_PORT": "6379",
                    },
                },
            }
        }
        self.assertEqual(validate_rendered_default_compose(cfg), [])

    def test_rendered_default_compose_rejects_exposed_backing_or_admin_ports_or_secret(self) -> None:
        cfg = {
            "services": {
                "mysql": {"ports": [{"target": 3306, "published": "3306"}]},
                "ragflow-cpu": {
                    "ports": [
                        {"target": 80, "published": "80"},
                        {"target": 443, "published": "443"},
                        {"host_ip": "127.0.0.1", "target": 8081, "published": "8081"},
                        {"target": 9381, "published": "9381"},
                        {"target": 9380, "published": "9380"},
                    ],
                    "environment": {
                        "ADMIN_DEFAULT_PASSWORD": "admin",
                    },
                },
            }
        }
        errors = validate_rendered_default_compose(cfg)
        joined = "\n".join(errors)
        self.assertIn("backing service 'mysql'", joined)
        self.assertIn("admin port 9381", joined)
        self.assertIn("extra port 9380", joined)
        self.assertIn("ADMIN_DEFAULT_PASSWORD", joined)

    def test_rendered_dev_compose_checks_bind_address(self) -> None:
        cfg = {
            "services": {
                "mysql": {"ports": [{"host_ip": "127.0.0.1", "target": 3306, "published": "3306"}]},
                "nats": {
                    "ports": [
                        {"host_ip": "127.0.0.1", "target": 4222, "published": "4222"},
                        {"host_ip": "127.0.0.1", "target": 8222, "published": "8222"},
                    ]
                },
            }
        }
        self.assertEqual(validate_rendered_dev_compose(cfg, expected_bind_addr="127.0.0.1"), [])
        self.assertNotEqual(validate_rendered_dev_compose(cfg, expected_bind_addr="0.0.0.0"), [])

    def test_nginx_separation_rejects_public_admin_proxy(self) -> None:
        bad_conf = """
        server {
            listen 80;
            location ~ ^/api/v1/admin {
                proxy_pass http://127.0.0.1:9381;
            }
            location ~ ^/api/v1 {
                proxy_pass http://127.0.0.1:9380;
            }
        }
        """
        errors = validate_nginx_separation(bad_conf, "ragflow.conf")
        joined = "\n".join(errors)
        self.assertIn("must not proxy to admin port 9381", joined)
        self.assertIn("missing dedicated admin server block", joined)


if __name__ == "__main__":
    unittest.main()
