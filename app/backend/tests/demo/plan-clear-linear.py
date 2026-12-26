"""A fake Linear GraphQL endpoint holding one plan, for the plan-clear demo.

Usage: plan-clear-linear.py <port>
"""
import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

SLUG = "573761b6c268"
STATES = {"s-ready": "Ready", "s-needs": "Needs Input", "s-done": "Done", "s-cancel": "Canceled"}


def issue(key, kind, title, state, description="", blocks=(), blocked_by=()):
    return dict(key=key, kind=kind, title=title, state=state, description=description,
                blocks=list(blocks), blocked_by=list(blocked_by), comments=[])


ISSUES = [
    issue("DEMO-105", "decision", "Choose the switching model", "Needs Input", blocks=["DEMO-107"],
          description="## Question\nHow should agents be switched between?\n\n## Options\n"
                      "1. **Ship both** - badges stay, Cmd+K jumps\n2. **Sidebar only** - simpler\n\n"
                      "Recommendation: Ship both\n"),
    issue("DEMO-106", "gate", "Approve the rollout", "Needs Input",
          description="Approve the staged rollout to every workspace."),
    issue("DEMO-107", "build", "Build the switcher", "Ready", blocked_by=["DEMO-105"]),
]


def node(i):
    link = lambda key: {"id": "id-" + key, "identifier": key}
    now = "2026-01-01T00:00:00Z"
    return {
        "id": "id-" + i["key"], "identifier": i["key"], "title": i["title"],
        "description": i["description"], "url": "https://linear.app/demo/issue/" + i["key"], "updatedAt": now,
        "team": {"id": "t1", "key": "DEMO"},
        "state": {"id": next(k for k, v in STATES.items() if v == i["state"]), "name": i["state"], "type": "unstarted"},
        "children": {"nodes": []},
        "labels": {"nodes": [{"name": i["kind"], "parent": {"name": "kind"}}]},
        "relations": {"nodes": [{"id": "r" + k, "type": "blocks", "relatedIssue": link(k)} for k in i["blocks"]]},
        "inverseRelations": {"nodes": [{"id": "r" + k, "type": "blocks", "issue": link(k)} for k in i["blocked_by"]]},
        "comments": {"nodes": [{"id": "cm", "body": body, "createdAt": now, "updatedAt": now} for body in i["comments"]]},
    }


def find(ref):
    return next(i for i in ISSUES if ref in (i["key"], "id-" + i["key"]))


def answer(query, variables):
    project = {
        "id": "p1", "name": "Demo plan", "slugId": SLUG, "content": "## Goal\nShip it.\n",
        "url": "https://linear.app/demo/project/demo-" + SLUG, "updatedAt": "2026-01-01T00:00:00Z",
        "teams": {"nodes": [{"id": "t1", "key": "DEMO", "name": "Demo"}]},
    }
    inputs = variables.get("input") or {}
    if "bySlug:" in query:
        return {"bySlug": {"nodes": [project]}}
    if "issues(filter:" in query:
        return {"issues": {"nodes": [node(i) for i in ISSUES], "pageInfo": {"hasNextPage": False}}}
    if "commentCreate" in query:
        find(inputs["issueId"])["comments"].append(inputs["body"])
        return {"commentCreate": {"success": True, "comment": {"id": "cm", "body": inputs["body"]}}}
    if "projectUpdate" in query:
        return {"projectUpdate": {"success": True}}
    if "issueUpdate" in query:
        target = find(variables["id"])
        target["state"] = STATES[inputs["stateId"]]
        return {"issueUpdate": {"success": True, "issue": node(target)}}
    if "issue(id:" in query:
        return {"issue": node(find(variables["id"]))}
    if "team(id:" in query:
        states = [{"id": k, "name": v, "type": "unstarted"} for k, v in STATES.items()]
        return {"team": {"id": "t1", "key": "DEMO", "states": {"nodes": states}, "labels": {"nodes": []}}}
    return None


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        data = answer(body["query"], body.get("variables") or {})
        payload = json.dumps({"data": data} if data else {"errors": [{"message": "unexpected query"}]}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def log_message(self, *args):
        pass


HTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
