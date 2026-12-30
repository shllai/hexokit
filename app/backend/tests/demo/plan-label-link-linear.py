"""Fake Linear GraphQL endpoint for the plan-label-link CLI demo.

Usage: plan-label-link-linear.py <port>
"""
import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

PROJECTS = [
    {
        "id": "p-bound",
        "name": "HexoKit Core",
        "slugId": "573761b6c268",
        "state": "started",
        "url": "https://linear.app/demo/project/core-573761b6c268",
        "content": "## Goal\nShip it.\n",
        "updatedAt": "2026-12-30T12:00:00Z",
        "teams": {"nodes": [{"id": "t1", "key": "DEMO", "name": "Demo"}]},
        "labels": [],
    },
    {
        "id": "p-linked",
        "name": "Linked Plan",
        "slugId": "aaaa1111aaaa",
        "state": "started",
        "url": "https://linear.app/demo/project/linked-aaaa1111aaaa",
        "content": "",
        "updatedAt": "2026-12-30T11:00:00Z",
        "teams": {"nodes": []},
        "labels": ["plan"],
    },
    {
        "id": "p-alpha",
        "name": "Alpha Initiative",
        "slugId": "bbbb2222bbbb",
        "state": "planned",
        "url": "https://linear.app/demo/project/alpha-bbbb2222bbbb",
        "content": "",
        "updatedAt": "2026-12-30T10:00:00Z",
        "teams": {"nodes": []},
        "labels": ["roadmap"],
    },
    {
        "id": "p-ops",
        "name": "Company Ops",
        "slugId": "cccc3333cccc",
        "state": "started",
        "url": "https://linear.app/demo/project/ops-cccc3333cccc",
        "content": "",
        "updatedAt": "2026-12-30T09:00:00Z",
        "teams": {"nodes": []},
        "labels": ["ops"],
    },
]

WORKSPACE_LABELS = {
    "plan": {"id": "pl-plan", "name": "plan", "color": "#22c55e"},
    "roadmap": {"id": "pl-roadmap", "name": "roadmap", "color": "#64748b"},
    "ops": {"id": "pl-ops", "name": "ops", "color": "#0ea5e9"},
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
        "teams": p["teams"],
        "labels": {
            "nodes": [
                WORKSPACE_LABELS.get(l, {"id": "pl-" + l, "name": l})
                for l in p["labels"]
            ]
        },
    }


def answer(query, variables):
    inputs = variables.get("input") or {}
    if "eqIgnoreCase: $label" in query:
        want = (variables.get("label") or "").lower()
        nodes = [proj_node(p) for p in PROJECTS if any(l.lower() == want for l in p["labels"])]
        return {"projects": {"nodes": nodes}}
    if "projects(first: 50)" in query:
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
    if "projectLabelCreate(" in query:
        name = inputs.get("name", "plan")
        lbl = {"id": "pl-" + name.lower(), "name": name, "color": inputs.get("color", "#22c55e")}
        WORKSPACE_LABELS[name.lower()] = lbl
        return {"projectLabelCreate": {"success": True, "projectLabel": lbl}}
    if "projectUpdate(" in query:
        pid = variables.get("id")
        target = next((p for p in PROJECTS if p["id"] == pid), None)
        if target and "labelIds" in inputs:
            by_id = {v["id"]: v["name"] for v in WORKSPACE_LABELS.values()}
            target["labels"] = [by_id[lid] for lid in inputs["labelIds"] if lid in by_id]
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
