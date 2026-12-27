"""Only merge a new, verified proposal from this trusted main workflow."""
import knowledge_deletion as deletion
import json
import os
import re
import subprocess
import time


def api(path, *options, publisher=False):
    env = os.environ.copy()
    if publisher:
        env["GH_TOKEN"] = env["KNOWLEDGE_PR_TOKEN"]
    return json.loads(subprocess.check_output(
        ["gh", "api", "repos/" + env["GITHUB_REPOSITORY"] + "/" + path, *options],
        text=True, env=env))


def protected():
    if not os.getenv("KNOWLEDGE_PR_TOKEN"):
        return False
    try:
        status = api("branches/main/protection/required_status_checks", publisher=True)
        return status.get("strict") is True and "evidence" in status.get("contexts", [])
    except (subprocess.CalledProcessError, ValueError, AttributeError):
        return False


def verify(pr, repo, base, head):
    return (pr["state"] == "open" and not pr["draft"] and
            pr["base"]["ref"] == "main" and pr["base"]["sha"] == base and
            pr["head"]["repo"]["full_name"] == repo and pr["head"]["sha"] == head and
            pr["head"]["ref"] == "knowledge/auto-" + base)


def finish(url, base, head, attempts=30, *, before, tree):
    repo = os.environ["GITHUB_REPOSITORY"]
    match = re.fullmatch("https://github.com/" + re.escape(repo) + r"/pull/([0-9]+)", url)
    if not match:
        raise ValueError("Unexpected PR URL")
    number = int(match[1])
    path = "pulls/" + str(number)
    query = "actions/workflows/knowledge-evidence.yml/runs?event=pull_request&head_sha=" + head
    for attempt in range(attempts):
        if attempt:
            time.sleep(10)
        pr = api(path)
        if not verify(pr, repo, base, head):
            raise ValueError("PR changed; refresh and review manually")
        runs = api(query)["workflow_runs"]
        run = next((r for r in runs if r["head_sha"] == head and
                    any(p["number"] == number and p["base"]["sha"] == base and
                        p["head"]["sha"] == head for p in r["pull_requests"])), None)
        if not run or run["status"] != "completed":
            continue
        if run["conclusion"] != "success":
            raise ValueError("Candidate checks failed")
        if pr.get("mergeable_state") != "clean" or pr.get("mergeable") is not True:
            continue
        deletion.enforce(before, base)
        deletion.enforce(base, tree)
        if api("git/commits/" + head)["tree"]["sha"] != tree:
            raise ValueError("Unverified proposal tree")
        if not protected() or api("git/ref/heads/main")["object"]["sha"] != base:
            raise ValueError("Strict protection unavailable or main advanced")
        result = api(path + "/merge", "--method", "PUT", "-f", "sha=" + head,
                     "-f", "merge_method=merge")
        if result.get("merged") is not True:
            raise ValueError("Platform refused merge")
        print("Merged verified knowledge PR", number, result["sha"])
        return
    raise ValueError("Checks or approvals still pending; manual review required")
