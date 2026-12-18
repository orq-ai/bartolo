"""Guard the boundary between the two independent RC jobs."""

import json
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

import rc


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        self.args = SimpleNamespace(sdk=root, artifacts=root, language="python", baseline=root)
        self.config = root / rc.RC / ".speakeasy/gen.yaml"
        self.config.parent.mkdir(parents=True)
        self.config.write_text("python:\n  version: 4.20.0-rc.10\n")
        (root / rc.SCHEMA).write_text("openapi: 3.1.0\n")

    def test_exact_rc(self):
        target = rc.release(self.args.sdk, "python")
        self.assertEqual(target["python"], "4.20.0rc10")
        self.assertGreater(rc.version_key(target), rc.version_key({"node": "4.20.0-rc.9"}))
        for invalid in ("4.20.0", "latest", "4.20.0-rc.10*"):
            self.config.write_text(f"python:\n  version: {invalid}\n")
            with self.assertRaises(SystemExit):
                rc.release(self.args.sdk, "python")

    @patch.object(rc, "lock")
    def test_no_self_seeding(self, lock):
        with self.assertRaisesRegex(SystemExit, "predate"):
            rc.generate(self.args, rc.release(self.args.sdk, "python"))
        lock.assert_not_called()

    @patch.object(rc, "download")
    def test_refuse_unrelated_candidate_before_registry_access(self, download):
        target = rc.release(self.args.sdk, "python")
        proof = {**target, "baseline": {"node": "4.20.0-rc.9"}}
        for change in (
            {"node": "4.20.0-rc.9"},
            {"schema_sha256": "stale"},
            {"language": "typescript"},
            {"baseline": target},
        ):
            with self.subTest(change=change):
                (self.args.artifacts / "candidate.json").write_text(json.dumps({**proof, **change}))
                with self.assertRaises(SystemExit):
                    rc.reference(self.args, target)
        download.assert_not_called()


if __name__ == "__main__":
    unittest.main()
