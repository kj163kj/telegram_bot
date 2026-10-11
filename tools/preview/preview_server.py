#!/usr/bin/env python3
"""nmVerify admin frontend preview server (PREVIEW ONLY).

This tool serves the already-built admin frontend (``frontend/dist``) together
with an in-memory mock of the backend ``/api`` surface. It exists so the admin
UI can be previewed on a machine that has no Go/MySQL/Docker runtime.

SAFETY
------
* The demo login (``admin`` / ``admin``) is DISABLED by default. It only turns
  on when ``--enable-demo-login`` is passed (or ``NMVERIFY_PREVIEW=1`` is set),
  so the credential can never be enabled by accident.
* The socket always binds to loopback (``127.0.0.1``); it cannot be exposed on
  a public interface.
* Nothing here is referenced by ``docker-compose.yml`` or any Dockerfile, so
  this file is never shipped to production. It is a local-only preview tool.

Usage::

    python tools/preview/preview_server.py --enable-demo-login

Then open http://127.0.0.1:5173/admin/login and sign in with the demo account.
"""

from __future__ import annotations

import argparse
import functools
import json
import os
import re
import sys
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlparse

TOOLS_DIR = Path(__file__).resolve().parent
REPO_ROOT = TOOLS_DIR.parent.parent
DIST_DIR = REPO_ROOT / "frontend" / "dist"

DEMO_USERNAME = os.environ.get("PREVIEW_ADMIN_USERNAME", "admin")
DEMO_PASSWORD = os.environ.get("PREVIEW_ADMIN_PASSWORD", "admin")

PREVIEW_GROUPS = [
    {"chat_id": -1001111111111, "title": "预览群 · 产品", "enabled": 1},
    {"chat_id": -1002222222222, "title": "预览群 · 社区", "enabled": 1},
]

PREVIEW_USER = {
    "id": 1,
    "username": DEMO_USERNAME,
    "display_name": "预览管理员",
    "role": "super_admin",
    "active": 1,
    "first_login_completed": 1,
    "chat_ids": [group["chat_id"] for group in PREVIEW_GROUPS],
}

APPEARANCE = {
    "site_name": "nmVerify 预览",
    "site_logo_url": "",
    "site_font_family": '"MiSans VF", MiSans, "PingFang SC", "Microsoft Yahei", HanHei SC, Arial, system-ui, sans-serif',
    "site_font_url": "",
}


def _login_response() -> dict:
    return {
        "access_token": "preview-token",
        "token_type": "bearer",
        "requires_setup": False,
        "user": PREVIEW_USER,
    }


# Routes are matched in order; the first regular expression that matches wins.
ROUTES: list[tuple[str, str, object]] = [
    (r"^/api/health$", "GET", lambda m, q, b: {"status": "ok", "preview": True}),
    (r"^/api/admin/login$", "POST", lambda m, q, b: ("__login__", b)),
    (r"^/api/admin/logout$", "POST", lambda m, q, b: {}),
    (r"^/api/admin/me$", "GET", lambda m, q, b: {"user": PREVIEW_USER}),
    (r"^/api/admin/setup-status$", "GET", lambda m, q, b: {"setup_required": False, "values": {}, "has_secret": {}}),
    (r"^/api/admin/groups$", "GET", lambda m, q, b: {"items": PREVIEW_GROUPS}),
    (r"^/api/admin/stats$", "GET", lambda m, q, b: {
        "date_from": "2026-10-04T00:00:00Z",
        "date_to": "2026-10-11T00:00:00Z",
        "totals": {"verifications": 0, "passed": 0, "failed": 0, "pending": 0, "banned": 0},
        "moderation": {},
        "ai_review": {},
    }),
    (r"^/api/admin/pending$", "GET", lambda m, q, b: {"items": []}),
    (r"^/api/admin/reviews$", "GET", lambda m, q, b: {"items": []}),
    (r"^/api/admin/logs$", "GET", lambda m, q, b: {"items": [], "total": 0}),
    (r"^/api/admin/failed-tasks$", "GET", lambda m, q, b: {"items": []}),
    (r"^/api/admin/questions$", "GET", lambda m, q, b: {"items": [], "total": 0, "pages": 0, "page": 1, "page_size": 50}),
    (r"^/api/admin/keyword-rules$", "GET", lambda m, q, b: {"items": []}),
    (r"^/api/admin/keyword-replies$", "GET", lambda m, q, b: {"items": []}),
    (r"^/api/admin/ai-models$", "GET", lambda m, q, b: {"items": []}),
    (r"^/api/admin/admin-users$", "GET", lambda m, q, b: {"items": []}),
    (r"^/api/admin/passkeys$", "GET", lambda m, q, b: {"items": []}),
    (r"^/api/admin/group-guard$", "GET", lambda m, q, b: {"mode": "super_admin_only", "version": 1, "requests": []}),
    (r"^/api/admin/group-guard/requests$", "GET", lambda m, q, b: {"items": []}),
    (r"^/api/admin/settings$", "GET", lambda m, q, b: {"_version": 1, "_overrides": {}}),
    (r"^/api/admin/groups/[^/]+/settings$", "GET", lambda m, q, b: {"_version": 1, "_overrides": {}}),
    (r"^/api/admin/groups/[^/]+/message-control$", "GET", lambda m, q, b: {
        "version": 1,
        "channel_whitelist": [],
        "rate_weights": {},
        "command_delete_mode": "off",
        "auto_delete_enabled": 0,
        "auto_delete_types": {},
        "long_text_reply": "",
        "auto_delete_long_text_length": 1000,
        "long_text_action": "none",
        "long_text_action_duration_seconds": 3600,
        "rate_limit_enabled": 0,
        "rate_limit_notify": 0,
        "rate_limit_media_group_as_one": 0,
        "rate_limit_window_seconds": 60,
        "rate_limit_max_weight": 100,
        "rate_limit_restrict_seconds": 600,
    }),
    (r"^/api/admin/groups/[^/]+/moderation-commands$", "GET", lambda m, q, b: {"version": 1, "commands": [], "enabled": 0}),
    (r"^/api/admin/groups/[^/]+/scheduled-restrictions$", "GET", lambda m, q, b: {"items": []}),
    (r"^/api/admin/groups/[^/]+/bot-admins$", "GET", lambda m, q, b: {"items": []}),
    (r"^/api/admin/groups/[^/]+/spam-filter$", "GET", lambda m, q, b: {"settings": {"version": 1}, "rules": []}),
    (r"^/api/quiz/appearance$", "GET", lambda m, q, b: APPEARANCE),
    (r"^/api/quiz/config$", "GET", lambda m, q, b: {}),
    (r"^/api/quiz/status$", "GET", lambda m, q, b: {}),
    (r"^/api/quiz/questions$", "GET", lambda m, q, b: {"questions": []}),
]

COMPILED_ROUTES = [(re.compile(pattern), method, handler) for pattern, method, handler in ROUTES]


class PreviewHandler(SimpleHTTPRequestHandler):
    server_version = "nmVerifyPreview/1.0"
    demo_login_enabled = False

    def log_message(self, fmt, *args):  # noqa: A003 - stdlib signature
        sys.stderr.write("[preview] %s - %s\n" % (self.address_string(), fmt % args))

    # -- routing ----------------------------------------------------------
    def do_GET(self):  # noqa: N802 - stdlib signature
        if self.path.startswith("/api/"):
            return self._handle_api("GET")
        return self._serve_static()

    def do_HEAD(self):  # noqa: N802 - stdlib signature
        return self._serve_static()

    def do_POST(self):  # noqa: N802 - stdlib signature
        return self._handle_api("POST")

    def do_PUT(self):  # noqa: N802 - stdlib signature
        return self._handle_api("PUT")

    def do_PATCH(self):  # noqa: N802 - stdlib signature
        return self._handle_api("PATCH")

    def do_DELETE(self):  # noqa: N802 - stdlib signature
        return self._handle_api("DELETE")

    def do_OPTIONS(self):  # noqa: N802 - stdlib signature
        self.send_response(204)
        self._cors()
        self.end_headers()

    # -- helpers ----------------------------------------------------------
    def _cors(self):
        self.send_header("Access-Control-Allow-Origin", "*")
        self.send_header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Expected-Version")
        self.send_header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")

    def _send_json(self, status: int, payload):
        body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self._cors()
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def _read_body(self):
        length = int(self.headers.get("Content-Length") or 0)
        if length <= 0:
            return {}
        raw = self.rfile.read(length)
        try:
            return json.loads(raw.decode("utf-8"))
        except (ValueError, UnicodeDecodeError):
            return {}

    def _handle_api(self, method: str):
        parsed = urlparse(self.path)
        path = parsed.path.rstrip("/") or "/"
        query = parse_qs(parsed.query)
        body = self._read_body()

        for pattern, route_method, handler in COMPILED_ROUTES:
            if route_method != method or not pattern.match(path):
                continue
            result = handler(path, query, body)
            if isinstance(result, tuple) and result and result[0] == "__login__":
                return self._handle_login(result[1])
            return self._send_json(200, result)

        # Unknown endpoint: keep the SPA alive with empty, well-shaped data.
        if method == "GET":
            return self._send_json(200, {"items": [], "total": 0, "pages": 0, "page": 1, "version": 1})
        return self._send_json(200, {"ok": True, "id": 1, "version": 1})

    def _handle_login(self, body):
        username = str(body.get("username") or "").strip()
        password = str(body.get("password") or "")
        if not self.demo_login_enabled:
            return self._send_json(403, {"detail": "预览服务未启用演示登录（请使用 --enable-demo-login 启动）"})
        if username == DEMO_USERNAME and password == DEMO_PASSWORD:
            return self._send_json(200, _login_response())
        return self._send_json(401, {"detail": "Invalid username or password"})

    def _serve_static(self):
        translated = Path(self.translate_path(self.path))
        if translated.is_file():
            return super().do_GET()
        if translated.is_dir() and (translated / "index.html").is_file():
            return super().do_GET()
        # Single-page-app fallback for client-side routes such as /admin/login.
        index = DIST_DIR / "index.html"
        if not index.is_file():
            return self._send_json(500, {"detail": f"frontend build not found: {DIST_DIR}"})
        body = index.read_bytes()
        self.send_response(200)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)


def main() -> int:
    global DEMO_USERNAME, DEMO_PASSWORD

    parser = argparse.ArgumentParser(description="nmVerify admin frontend preview (preview only)")
    parser.add_argument("--port", type=int, default=5173, help="loopback port to listen on (default: 5173)")
    parser.add_argument(
        "--enable-demo-login",
        action="store_true",
        help="enable the admin/admin demo login (preview only; disabled by default)",
    )
    parser.add_argument("--username", default=DEMO_USERNAME, help="demo login username")
    parser.add_argument("--password", default=DEMO_PASSWORD, help="demo login password")
    args = parser.parse_args()

    DEMO_USERNAME = args.username
    DEMO_PASSWORD = args.password
    PREVIEW_USER["username"] = args.username

    if not (DIST_DIR / "index.html").is_file():
        print(f"error: frontend build not found at {DIST_DIR}", file=sys.stderr)
        print("build it with: cd frontend && npm run build", file=sys.stderr)
        return 1

    demo = args.enable_demo_login or os.environ.get("NMVERIFY_PREVIEW") == "1"
    PreviewHandler.demo_login_enabled = demo

    handler = functools.partial(PreviewHandler, directory=str(DIST_DIR))
    server = ThreadingHTTPServer(("127.0.0.1", args.port), handler)
    url = f"http://127.0.0.1:{args.port}"

    print("=" * 68)
    print(" nmVerify · 后台前端预览 (PREVIEW ONLY)")
    print("=" * 68)
    print(f" 地址       : {url}/admin/login")
    print(f" 静态资源   : {DIST_DIR}")
    print(f" 绑定地址   : 127.0.0.1:{args.port} (仅本机回环，无法从外部访问)")
    if demo:
        print(f" 演示账号   : {DEMO_USERNAME} / {DEMO_PASSWORD}  (仅预览；生产环境永不启用)")
    else:
        print(" 演示账号   : 已禁用（加 --enable-demo-login 开启）")
    print("=" * 68)
    print("按 Ctrl+C 停止。")
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("\n已停止预览。")
    finally:
        server.server_close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
