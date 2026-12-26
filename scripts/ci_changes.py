"""Tells CI which checks a run needs.

A pull request runs the code checks unless each changed file is a doc or a file of the public site.
Such a pull request runs the docs checks instead: the packages in
scripts/docs-tests.txt, whose tests read the docs. The site checks run beside either of them, when
a file that the site or its CI job reads changed.

The macOS, PostgreSQL, web, image and formal checks run for a pull request only when it changes what
they test. A pull request on top of another one gets the same checks, for its own files.

A pull request runs every check when it changes a tool that all checks use, or a file in a place that no
rule knows. So does one that deletes or moves a file in internal/ or api/, because a path rule can miss
the new place. But then the macOS and the formal checks still follow the old and the new path.

The macOS job of a pull request tests only the runner side and the commands. A draft pull request never
runs it, because GitHub has few Macs. It runs when the pull request is ready. The run of each day on main
and the run before a release leave nothing out, on macOS too. After three days without a new commit, the
run of each day has only the docs checks.

Writes code, site, postgres, web and images as true or false to $GITHUB_OUTPUT, macos as the Go
packages to test there, and formal as the names of the formal checks to run.
"""

import os
import pathlib
import re
import subprocess
import sys
import time

ROOT = pathlib.Path(__file__).resolve().parent.parent

# What the site checks read outside site/. They compare each install command with that of README.md.
SITE_INPUTS = {
    ".github/workflows/ci.yml",
    ".tool-versions",
    "README.md",
    "scripts/ci_changes.py",
}


def is_doc(path):
    """A file no build or test reads, except the site checks and the tests in scripts/docs-tests.txt."""
    if path.startswith("docs/design-system/"):
        return False  # the web app's tests read its tokens
    if path.startswith("docs/"):
        return True  # docs/dev/ too, the pages for whoever changes the code
    if path == ".release-please-manifest.json":
        return True  # only release-please reads it, and each release pull request changes it
    return "/" not in path and path.endswith(".md")  # README.md, AGENTS.md, GLOSSARY.md and the other root docs


def in_site(path):
    return path.startswith("site/")


def changes_code(paths):
    """No changed files at all also counts as code, so an empty diff never skips a check."""
    return not paths or not all(is_doc(path) or in_site(path) for path in paths)


def changes_site(paths):
    return not paths or any(in_site(path) or path in SITE_INPUTS for path in paths)


# A change of one of these can change the result of any check.
EVERYTHING = {
    ".github/actions/go/action.yml", ".github/workflows/ci.yml", ".tool-versions", "go.mod", "go.sum", "scripts/ci_changes.py",
}

# The runner side, which starts the macOS job of a pull request: processes, sandboxes, the network of a
# step and the update of the binary.
MACOS = (
    "api/runner/sdk/", "cmd/tsune/", "internal/agentrunner/", "internal/dockerrunner/", "internal/egress/",
    "internal/metrics/prometheus/", "internal/runner/", "internal/runnerconfig/", "internal/sandbox/", "internal/updater/",
)

# The macOS job of a pull request also tests the commands and the screens, with the terminal of their tests. They
# change often and seldom differ there, so they do not start the job.
MACOS_ALSO_TESTED = ("internal/cli/", "internal/terminaltest/", "internal/tui/")

RUNNER_SIDE = [f"./{folder}..." for folder in sorted(MACOS + MACOS_ALSO_TESTED)]


def postgres_packages():
    """The folders whose tests the PostgreSQL job of CI runs, so that the rule and the job agree."""
    ci = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    job = re.search(r"\n  postgres:\n(.*?)(?=\n  [a-z0-9-]+:\n)", ci, re.S)[1]
    return tuple(sorted({f"{folder}/" for folder in re.findall(r"\./([\w./-]+?)(?:/\.\.\.)?(?=\s|$)", job, re.M)}))


POSTGRES = postgres_packages()

WEB = ("docs/design-system/", "web/")

# What decides whether the binary in an image has the web app. The Linux checks build the same code
# outside an image.
IMAGES = (
    ".dockerignore",
    "deploy/docker/",
    "deploy/kubernetes/control-plane.Dockerfile",
    "web/files.go",
    "web/index.html",
    "web/package-lock.json",
    "web/package.json",
    "web/tsconfig.app.json",
    "web/tsconfig.test.json",
    "web/vite.config.ts",
    "web/webapp.go",
    "scripts/check_web_app.py",
)


def macos_packages(paths):
    """The packages to test on macOS. A test fails when a file for macOS is outside the runner side."""
    return RUNNER_SIDE if any(path.startswith(MACOS) or "darwin" in path for path in paths) else []


def changes_postgres(paths):
    return any(
        path.startswith(POSTGRES) or "/store/" in path or path.endswith(".sql")
        for path in paths
    )


def changes_web(paths):
    return any(path.startswith(WEB) for path in paths)


def changes_images(paths):
    return any(path.startswith(IMAGES) for path in paths)


FORMAL_TOOLS = {"Justfile", "scripts/tlc.sh", "scripts/verify-mutants.sh"}


def searches(check):
    """The test files that hold the search of a formal check in Go, from the recipe that runs it. `covers`
    cannot list them, because `tsune verify` would then hold each change of a test for a person."""
    recipe = re.search(rf"^verify-{check}:\n    go test (.+?) -run '([^']+)'", (ROOT / "Justfile").read_text(encoding="utf-8"), re.M)
    if not recipe:
        return set()
    folders, tests = recipe[1].split(), recipe[2]
    return {
        path.relative_to(ROOT).as_posix() for folder in folders for path in (ROOT / folder).glob("*_test.go")
        if any(re.search(tests, name) for name in re.findall(r"^func (Test\w+)", path.read_text(encoding="utf-8"), re.M))
    }


def formal_checks():
    """The files and folders that start each formal check: what the front matter of its skill covers, and
    the search itself."""
    covers = {}
    for skill in sorted(ROOT.glob(".tsune/verify/*/SKILL.md")):
        front = skill.read_text(encoding="utf-8").split("\n---\n")[0]
        listed = front.split("\ncovers:\n")[1]
        covers[skill.parent.name] = set(re.findall(r"^  - ([^#\n]+)", listed, re.M)) | searches(skill.parent.name)
    return covers


def changes_formal(paths):
    checks = formal_checks()
    if FORMAL_TOOLS.intersection(paths):
        return list(checks)
    return [
        name for name, covers in checks.items()
        if any(f"{path}/".startswith(f"{cover.rstrip('/')}/") for path in paths for cover in covers | {f".tsune/verify/{name}"})
    ]


def full_run():
    return {
        "code": True, "site": True, "macos": ["./..."], "postgres": True, "web": True, "images": True,
        "formal": list(formal_checks()),
    }


def quiet_day():
    return dict.fromkeys(full_run(), False) | {"macos": [], "formal": []}


MOVES = ("internal/", "api/")

# The places of code where the rules above say all that a change needs. A file in any other place runs
# every check, so a new kind of file gets too many checks at first and never too few.
PLACES = (
    ".devcontainer/", ".github/ISSUE_TEMPLATE/", ".github/assets/", ".github/workflows/", ".tsune/", "api/", "cmd/",
    "deploy/", "examples/", "internal/", "scripts/", "skills/", "web/",
)
FILES = {
    ".github/PULL_REQUEST_TEMPLATE.md", ".github/dependabot.yml", ".gitignore", "Justfile", "LICENSE", "buf.gen.yaml",
    "buf.yaml", "install.sh", "release-please-config.json", "sqlc.yaml",
}


def is_known(path):
    return path in FILES or path.startswith(PLACES + IMAGES + WEB) or is_doc(path) or in_site(path)


def pull_request(paths, deleted=(), draft=False):
    if draft:
        return pull_request(paths, deleted) | {"macos": []}
    if not paths or EVERYTHING.intersection(paths) or not all(map(is_known, paths)):
        return full_run() | {"macos": RUNNER_SIDE}
    if any(path.startswith(MOVES) for path in deleted):
        return full_run() | {"macos": macos_packages(paths), "formal": changes_formal(paths)}
    return {
        "code": changes_code(paths),
        "site": changes_site(paths),
        "macos": macos_packages(paths),
        "postgres": changes_postgres(paths),
        "web": changes_web(paths),
        "images": changes_images(paths),
        "formal": changes_formal(paths),
    }


def changed_files(base, head, only=""):
    out = subprocess.run(
        ["git", "diff", "--name-only", "--no-renames", f"--diff-filter={only}", "-z", f"{base}...{head}"],
        check=True, capture_output=True, text=True,
    ).stdout
    return [path for path in out.split("\0") if path]


def new_commits(hours):
    out = subprocess.run(["git", "log", "-1", "--format=%ct"], check=True, capture_output=True, text=True).stdout
    return time.time() - int(out) < hours * 3600


def output(value):
    if isinstance(value, list):
        return " ".join(value)
    return "true" if value else "false"


def main():
    event = os.environ.get("GITHUB_EVENT_NAME")
    if event == "pull_request":
        base, head = os.environ["BASE_SHA"], os.environ["HEAD_SHA"]
        paths, deleted = changed_files(base, head), changed_files(base, head, only="D")
        print(f"{len(paths)} changed files, {len(deleted)} of them deleted or moved")
        needs = pull_request(paths, deleted, draft=os.environ["DRAFT"] == "true")
    elif event == "schedule" and not new_commits(hours=72):  # GitHub starts runs hours late and repeats no failed one
        needs = quiet_day()
    else:
        needs = full_run()
    lines = [f"{name}={output(value)}" for name, value in needs.items()]
    print("\n".join(lines))
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as out:
        out.write("\n".join(lines) + "\n")


if __name__ == "__main__":
    sys.exit(main())
