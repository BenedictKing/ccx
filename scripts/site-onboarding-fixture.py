#!/usr/bin/env python3
"""Run a built CCX with a disposable state directory and a local fake new-api."""

import argparse
import json
import os
import socket
import subprocess
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from tempfile import TemporaryDirectory
from urllib.parse import parse_qs, urlsplit


GATEWAY_KEY = "local-fixture-gateway-key"
MANAGEMENT_KEY = "local-fixture-management-token"
LIMITED_KEY = "local-fixture-without-reveal"
INFERENCE_KEY = "sk-local-fixture-inference"
GROUPS = {"standard": (0.8, ["gpt-6.2-sol", "gpt-6.3-astra"]), "priority": (2.0, ["gpt-6.3-astra"])}


class Fixture(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def read_json(self):
        return json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))))

    def send_json(self, payload, status=200):
        data = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def reply(self, data=None, message="", status=200):
        self.send_json({"success": not message, "data": data, "message": message}, status)

    def route(self):
        url = urlsplit(self.path)
        path = url.path
        method = self.command
        state = self.server.state
        auth = self.headers.get("Authorization", "")
        token = auth.removeprefix("Bearer ")
        if path == "/_fixture" and method == "GET":
            return self.send_json({"creates": state["creates"], "deletes": state["deletes"],
                                   "active_keys": len(state["keys"]), "probes": state["probes"]})
        if path == "/_fixture" and method == "POST":
            state["reveal_allowed"] = self.read_json()["reveal_allowed"]
            return self.send_json({"reveal_allowed": state["reveal_allowed"]})
        if path == "/v1/models" and method == "GET":
            if token != INFERENCE_KEY:
                return self.send_json({"error": "invalid inference key"}, 401)
            return self.send_json({"data": [{"id": model} for model in GROUPS["standard"][1]]})
        if path == "/v1/responses" and method == "POST":
            model = self.read_json()["model"]
            match = next((key for key in state["keys"].values() if "sk-" + key["key"] == token), None)
            if token != INFERENCE_KEY and (match is None or (match["model_limits_enabled"] and model not in match["model_limits"].split(","))):
                return self.send_json({"error": "model not allowed by inference key"}, 403)
            state["probes"].append({"group": match["group"] if match else "imported", "model": model})
            return self.send_json({"status": "completed", "output": [{"type": "message", "role": "assistant",
                                  "content": [{"type": "output_text", "text": "pong"}]}]})
        if token not in (MANAGEMENT_KEY, LIMITED_KEY):
            return self.reply(message="模拟站点：管理令牌无效", status=401)
        if path == "/api/user/self":
            return self.reply({"id": 101, "username": "fixture-user", "quota": 2750000})
        if path == "/api/user/self/groups":
            return self.reply({name: {"ratio": ratio} for name, (ratio, _) in GROUPS.items()})
        if path == "/api/user/models":
            group = parse_qs(url.query).get("group", ["standard"])[0]
            return self.reply(GROUPS[group][1] if group in GROUPS else [])
        if path == "/api/status":
            return self.reply({"price": 7.3, "quota_per_unit": 500000})
        if path == "/api/pricing":
            return self.reply([])
        if path == "/api/token/":
            if method == "GET":
                return self.reply({"items": [dict(key, key="local-****") for key in state["keys"].values()]})
            if method == "POST":
                body = self.read_json()
                state["creates"] += 1
                key_id = state["creates"]
                key = dict(body, id=key_id, key=f"local-fixture-generated-{key_id}-secret", status=1)
                state["keys"][key_id] = key
                return self.reply(dict(key, key="local-****"))
        if path.startswith("/api/token/"):
            parts = path.split("/")
            if parts[3].isdigit() and (key := state["keys"].get(int(parts[3]))):
                if parts[-1] == "key":
                    if not state["reveal_allowed"] or token == LIMITED_KEY:
                        return self.reply(message="api_key:reveal permission denied", status=403)
                    return self.reply({"key": key["key"]})
                if method == "DELETE":
                    del state["keys"][key["id"]]
                    state["deletes"] += 1
                    return self.reply()
        return self.reply(message=f"未实现的模拟端点：{method} {path}", status=404)

    do_GET = do_POST = do_DELETE = route


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, default=Path("dist/ccx-go"))
    args = parser.parse_args()
    binary = args.binary.resolve(strict=True)
    with TemporaryDirectory(prefix="ccx-onboarding-") as state, ThreadingHTTPServer(("127.0.0.1", 0), Fixture) as site:
        site.state = {"creates": 0, "deletes": 0, "keys": {}, "probes": [], "reveal_allowed": True}
        threading.Thread(target=site.serve_forever, daemon=True).start()
        with socket.socket() as port:
            port.bind(("127.0.0.1", 0))
            gateway_port = port.getsockname()[1]
        env = {"PATH": os.defpath, "HOME": state, "BIND_HOST": "127.0.0.1", "PORT": str(gateway_port),
               "ENV_MODE": "development", "PROXY_ACCESS_KEY": GATEWAY_KEY,
               "CCX_SECRET_KEY": "local-fixture-state-encryption-key"}
        print(json.dumps({"gateway": f"http://127.0.0.1:{gateway_port}/site-onboarding",
                          "site": f"http://127.0.0.1:{site.server_port}", "gateway_key": GATEWAY_KEY,
                          "management_token": MANAGEMENT_KEY, "limited_token": LIMITED_KEY,
                          "inference_key": INFERENCE_KEY, "state": state}), flush=True)
        with (Path(state) / "gateway.log").open("w") as log:
            cmd = [str(binary), "--config", str(Path(state) / "config.json"), "--statedir", state, "--logdir", "none"]
            with subprocess.Popen(cmd, cwd=state, env=env, stdout=log, stderr=log) as gateway:
                try:
                    return gateway.wait()
                except KeyboardInterrupt:
                    gateway.terminate()
                    gateway.wait(timeout=10)
                    return 0


if __name__ == "__main__":
    raise SystemExit(main())
