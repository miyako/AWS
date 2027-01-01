"""Smoke vectors against a built awskit; behaviour tests live in cli/protocol_test.go."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))
from build_cli import smoke_test


class AwsKitCLI(unittest.TestCase):
    def test_contract(self):
        with tempfile.TemporaryDirectory() as directory:
            executable = Path(directory) / ("awskit.exe" if os.name == "nt" else "awskit")
            subprocess.run(["go", "build", "-o", str(executable), "."], cwd=ROOT / "cli", check=True, timeout=900)
            version = json.loads((ROOT / "template.json").read_text(encoding="utf-8"))["version"]
            smoke_test(executable, version, ROOT / "tests/cli-contract.json")
            output = subprocess.run([str(executable), "--version"], capture_output=True, check=True).stdout
            self.assertEqual(output, b'{"protocol":1,"version":"21.0.0"}\n')


if __name__ == "__main__":
    unittest.main()
