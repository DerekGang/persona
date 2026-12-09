"""The default mock (Core Tasks off) must answer tasks/revision like a legacy-manager hub.

#27784: the Windows desktop smoke runs mock_hub without MOCK_CORE_TASKS. The generic 404 left
TodosSplitGate's probe at "unknown" instead of confirmed_legacy, so the legacy To-dos page never
rendered. A real hub whose manager lacks the Task contracts answers 409 tasks_contracts_unavailable.
"""

import json
import os
import socket
import subprocess
import tempfile
import time
import unittest
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen


def _free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class RevisionContractMockTests(unittest.TestCase):
    def _start(self, env_extra):
        port = _free_port()
        log = tempfile.TemporaryFile()
        env = dict(os.environ, PORT=str(port))
        env.pop("MOCK_CORE_TASKS", None)
        env.update(env_extra)
        proc = subprocess.Popen(
            ["python3", "-I", "mock_hub.py"],
            cwd=os.path.dirname(os.path.abspath(__file__)),
            env=env,
            stdout=log,
            stderr=log,
        )
        self.addCleanup(self._stop, proc, log)
        base = f"http://127.0.0.1:{port}"
        for _ in range(60):
            if proc.poll() is not None:
                raise RuntimeError("mock hub exited early")
            try:
                with urlopen(base + "/api/v1/health", timeout=1):
                    return base
            except (URLError, TimeoutError):
                time.sleep(0.1)
        raise RuntimeError("mock hub did not start")

    @staticmethod
    def _stop(proc, log):
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=5)
        log.close()

    def _revision(self, base):
        req = Request(base + "/api/v1/tasks/revision", headers={"Authorization": "Bearer mock"})
        try:
            with urlopen(req, timeout=3) as resp:
                return resp.status, json.load(resp)
        except HTTPError as err:
            return err.code, json.load(err)

    def test_default_mock_refuses_revision_with_contract_code(self):
        base = self._start({})
        status, body = self._revision(base)
        self.assertEqual(409, status)
        self.assertEqual("tasks_contracts_unavailable", body.get("code"))

    def test_core_tasks_mode_serves_revision_200(self):
        base = self._start({"MOCK_CORE_TASKS": "1"})
        status, body = self._revision(base)
        self.assertEqual(200, status)
        self.assertIn("revision", body)


if __name__ == "__main__":
    unittest.main()
