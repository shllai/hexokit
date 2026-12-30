"""Fake Linear GraphQL endpoint for the plan-filters CLI demo.

Usage: plan-filters-linear.py <port>
"""
import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

VIEWER = {
    "id": "u-me",
    "name": "Sahil",
    "email": "sahil@shll.ai",
    "organization": {"id": "org-1", "urlKey": "shllai", "name": "shll.ai"},
}

PROJECTS = [
    {
        "id": "p-me-aws1",
        "name": "My AWS-01 Plan",
        "slugId": "111111111111",
        "state": "started",
        "url": "https://linear.app/shllai/project/me-111111111111",
        "content": "## Goal\nRun on aws-01.\n\n## Policy\n- **owner_host:** `aws-01`\n",
        "updatedAt": "2026-12-30T12:00:00Z",
        "lead": {"id": "u-me", "name": "Sahil", "displayName": "sahil", "email": "sahil@shll.ai"},
        "teams": {"nodes": [{"id": "t1", "key": "SHL", "name": "Shll"}]},
        "labels": ["plan"],
    },
    {
        "id": "p-priya-aws2",
        "name": "Priya Remote Plan",
        "slugId": "222222222222",
        "state": "started",
        "url": "https://linear.app/shllai/project/priya-222222222222",
        "content": "## Goal\nRun on aws-02.\n\n## Policy\n- **owner_host:** `aws-02`\n",
        "updatedAt": "2026-12-30T11:00:00Z",
        "lead": {"id": "u-priya", "name": "Priya", "displayName": "priya", "email": "priya@shll.ai"},
        "teams": {"nodes": [{"id": "t1", "key": "SHL", "name": "Shll"}]},
        "labels": ["plan"],
    },
    {
        "id": "p-unassigned",
        "name": "Unassigned Local Plan",
        "slugId": "333333333333",
        "state": "planned",
        "url": "https://linear.app/shllai/project/unassigned-333333333333",
        "content": "## Goal\nLocal plan.\n",
        "updatedAt": "2026-12-30T10:00:00Z",
        "lead": None,
        "teams": {"nodes": []},
        "labels": ["plan"],
    },
]

WORKSPACE_LABELS = {
    "plan": {"id": "pl-plan", "name": "plan", "color": "#22c55e"},
}


def proj_node(p):
    return {
        "id": p["id"],
        "name": p["name"],
        "slugId": p["slugId"],
        "state": p["state"],
        "url": p["url"],
        "content": p["content"],
        "updatedAt": p["updatedAt"],
        "lead": p["lead"],
        "teams": p["teams"],
        "labels": {
            "nodes": [
                WORKSPACE_LABELS.get(l, {"id": "pl-" + l, "name": l})
                for l in p["labels"]
            ]
        },
    }


def answer(query, variables):
    if "viewer {" in query:
        return {"viewer": VIEWER}
    if "eqIgnoreCase: $label" in query:
        want = (variables.get("label") or "").lower()
        nodes = [proj_node(p) for p in PROJECTS if any(l.lower() == want for l in p["labels"])]
        return {"projects": {"nodes": nodes}}
    if "projects(first: 50" in query:
        return {"projects": {"nodes": [proj_node(p) for p in PROJECTS]}}
    if "bySlug:" in query:
        ref = variables.get("ref")
        nodes = [proj_node(p) for p in PROJECTS if p["slugId"] == ref]
        return {"bySlug": {"nodes": nodes}}
    if "project(id:" in query:
        pid = variables.get("id")
        found = next((proj_node(p) for p in PROJECTS if p["id"] == pid), None)
        return {"project": found}
    if "projectLabels(" in query:
        return {"projectLabels": {"nodes": list(WORKSPACE_LABELS.values())}}
    if "projectUpdate(" in query:
        return {"projectUpdate": {"success": True}}
    return None


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        data = answer(body["query"], body.get("variables") or {})
        payload = json.dumps({"data": data} if data is not None else {"errors": [{"message": "unexpected query"}]}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def log_message(self, *args):
        pass


HTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
