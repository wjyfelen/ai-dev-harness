"""Read reviewed intent from the unique merged GitHub PR. No write operations."""
from datetime import datetime
import json
import os
import re
import subprocess

QUERY = """
query($owner:String!, $name:String!, $number:Int!) {
  repository(owner:$owner,name:$name) {
    pullRequest(number:$number) {
      number mergedAt baseRefName headRefOid mergeCommit { oid }
      author { login } createdAt lastEditedAt body
      commits(last:1) { nodes { commit { oid tree { oid } } } }
      closingIssuesReferences(first:2) {
        pageInfo { hasNextPage }
        nodes { number repository { nameWithOwner } createdAt lastEditedAt body }
      }
      reviews(first:100) {
        pageInfo { hasNextPage }
        nodes { databaseId author { __typename login } state submittedAt commit { oid } }
      }
    }
  }
}
"""


def check(ok, code):
    if not ok:
        raise ValueError(code)


def api(*args):
    return json.loads(subprocess.check_output(["gh", "api", *args], timeout=30, stderr=subprocess.PIPE))


def unique(pairs):
    obj = dict(pairs)
    check(len(obj) == len(pairs), "duplicate_field")
    return obj


def block(body, fields):
    body = body.replace("\r\n", "\n")
    matches = re.findall(r"(?ms)^```knowledge-intent[ \t]*\n(.*?)^```[ \t]*$", body)
    check(len(matches) == 1 and body.count("```knowledge-intent") == 1, "missing_or_ambiguous_block")
    check(len(matches[0].encode()) <= 8192, "oversized_block")
    value = json.loads(matches[0], object_pairs_hook=unique)
    check(isinstance(value, dict) and set(value) == set(fields), "invalid_fields")
    for key in fields - {"tests", "issue"}:
        check(isinstance(value[key], str) and value[key].strip() not in ("", "...", "TODO"), "missing_field")
    return value


def time(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


def edited(obj):
    return max(time(obj["createdAt"]), time(obj["lastEditedAt"] or obj["createdAt"]))


def nodes(connection):
    check(connection["pageInfo"]["hasNextPage"] is False, "incomplete_page")
    return connection["nodes"]


def reviewer(pr, allowed, latest):
    opinions = {}
    for review in nodes(pr["reviews"]):
        if review["state"] in ("COMMENTED", "PENDING"):
            continue
        author = review["author"]
        login = author["login"].lower()
        when = time(review["submittedAt"])
        if login in opinions:
            check(when != opinions[login][0], "ambiguous_review")
            if when < opinions[login][0]:
                continue
        opinions[login] = (when, review)
    candidates = []
    for login, (when, review) in opinions.items():
        check(review["state"] != "CHANGES_REQUESTED", "changes_requested")
        if (review["state"] == "APPROVED" and review["author"]["__typename"] == "User"
                and login != pr["author"]["login"].lower() and login in allowed
                and latest < when <= time(pr["mergedAt"])
                and (review["commit"] or {}).get("oid") == pr["headRefOid"]):
            candidates.append((when, login, review["databaseId"]))
    check(candidates, "no_current_approval")
    return max(candidates)


def verify(pr, repo, before, after, parents, tree, allowed):
    head = pr["headRefOid"]
    check(pr["baseRefName"] == "main" and pr["mergedAt"] and pr["mergeCommit"]["oid"] == after
          and parents in ([before], [before, head]), "wrong_merge_range")
    commit = pr["commits"]["nodes"][-1]["commit"]
    check(commit["oid"] == head and commit["tree"]["oid"] == tree, "unreviewed_tree")
    data = block(pr["body"], {"reason", "criteria", "tests", "issue"})
    tests = data["tests"]
    check(isinstance(tests, list) and tests and all(isinstance(t, str) and re.fullmatch(r"[^#\s]+#Test\S+", t)
          for t in tests) and len(set(tests)) == len(tests), "invalid_tests")
    linked = nodes(pr["closingIssuesReferences"])
    latest = edited(pr)
    requirement = f"{repo}#{pr['number']}"
    if data["issue"] is not None or linked:
        check(len(linked) == 1 and type(data["issue"]) is int and linked[0]["number"] == data["issue"]
              and linked[0]["repository"]["nameWithOwner"].lower() == repo.lower(), "issue_mismatch")
        issue = linked[0]
        check(block(issue["body"], {"criteria"})["criteria"] == data["criteria"], "criteria_conflict")
        latest = max(latest, edited(issue))
        requirement = f"{repo}#{issue['number']}"
    when, owner, review = reviewer(pr, allowed, latest)
    return dict(source="github", before=before, after=after, head=head, pr=pr["number"], review=review,
                approved_at=when.isoformat(), owner=owner, requirement=requirement, reason=data["reason"],
                criteria=data["criteria"], tests=sorted(tests))


def fetch_pr(repo, number):
    owner, name = repo.split("/")
    result = api("graphql", "-f", "query=" + QUERY, "-f", "owner=" + owner, "-f", "name=" + name,
                 "-F", "number=" + str(number))
    check(not result.get("errors"), "github_error")
    pr = result["data"]["repository"]["pullRequest"]
    check(pr["number"] == number, "wrong_pr")
    return pr


def collect(before, after, repo, allowed):
    check(all(re.fullmatch("[0-9a-f]{40}", v) for v in (before, after)), "invalid_sha")
    matches = api(f"repos/{repo}/commits/{after}/pulls?per_page=100")
    check(len(matches) == 1, "no_unique_pr")
    number = int(matches[0]["number"])
    pr = fetch_pr(repo, number)
    parts = subprocess.check_output(["git", "show", "-s", "--format=%T %P", after], text=True).split()
    return verify(pr, repo, before, after, parts[1:], parts[0], allowed)


def main():
    allowed = {v.strip().lower() for v in os.getenv("KNOWLEDGE_INTENT_REVIEWERS", "").split(",") if v.strip()}
    result = {"error": "not_configured"}
    if allowed:
        try:
            result = collect(os.environ["BEFORE"], os.environ["AFTER"], os.environ["GITHUB_REPOSITORY"], allowed)
        except (ValueError, TypeError, AttributeError, KeyError, IndexError, subprocess.SubprocessError, OSError) as exc:
            reason = str(exc) if type(exc) is ValueError and re.fullmatch("[a-z_]+", str(exc)) else "unavailable"
            result = {"error": reason}
    with open(os.environ["GITHUB_OUTPUT"], "a") as out:
        print("record=" + json.dumps(result, ensure_ascii=True, separators=(",", ":")), file=out)


if __name__ == "__main__":
    main()
