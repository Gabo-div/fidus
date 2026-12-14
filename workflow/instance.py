"""Converts the workflow between its shareable form (with __PLACEHOLDERS__) and an instance's form.

    python3 workflow/instance.py export <n8n export> workflow/assistant.json
    python3 workflow/instance.py import workflow/assistant.json <file for n8n import>

The real values live in workflow/instance.json, which is never committed.
"""

import json
import re
import sys
from pathlib import Path

HERE = Path(__file__).parent
VALUES = HERE / "instance.json"
KEPT_KEYS = ("id", "name", "nodes", "connections", "settings", "nodeGroups")
PLACEHOLDER = re.compile(r"__([A-Z0-9_]+)__")
MIN_CHECKED_LENGTH = 4
# Things that identify a person or a machine and must never reach the shared file.
LEAKS = {
    "email address": re.compile(r"[\w.+-]+@[\w-]+\.[a-z]{2,}", re.I),
    "tailnet host": re.compile(r"[\w-]+\.[\w-]+\.ts\.net", re.I),
    "phone number": re.compile(r"\+\d{10,}"),
}


def load_values() -> dict[str, str]:
    if not VALUES.exists():
        sys.exit(f"Missing {VALUES}. Copy instance.example.json to instance.json and fill it in.")
    values = json.loads(VALUES.read_text())
    empty = [name for name, value in values.items() if not str(value).strip()]
    if empty:
        sys.exit(f"Empty values in {VALUES.name}: {', '.join(empty)}")
    return values


def export(raw: dict, values: dict[str, str]) -> str:
    workflow = {key: raw[key] for key in KEPT_KEYS if key in raw}
    workflow["active"] = False
    workflow["pinData"] = {}
    text = json.dumps(workflow, ensure_ascii=False, indent=2) + "\n"
    # Longest first, so a value that contains another is replaced whole.
    for name, value in sorted(values.items(), key=lambda pair: -len(str(pair[1]))):
        text = text.replace(json.dumps(str(value), ensure_ascii=False)[1:-1], f"__{name}__")
    check_redacted(text, values)
    found = [f"{label}: {match}" for label, pattern in LEAKS.items() for match in set(pattern.findall(text))]
    if found:
        sys.exit("Refusing to write; add these to instance.json first:\n  " + "\n  ".join(sorted(found)))
    return text


def check_redacted(text: str, values: dict[str, str]) -> None:
    # Shorter values would match ordinary words, so they are left to the LEAKS patterns.
    rest = PLACEHOLDER.sub("", text)
    left = sorted(
        name
        for name, value in values.items()
        if len(str(value)) >= MIN_CHECKED_LENGTH
        and any(form in rest for form in (str(value), json.dumps(str(value))[1:-1], json.dumps(str(value), ensure_ascii=False)[1:-1]))
    )
    if left:
        sys.exit(f"Refusing to write; instance.json no longer matches the workflow, these values are still in it: {', '.join(left)}")


def restore(text: str, values: dict[str, str]) -> str:
    missing = sorted({name for name in PLACEHOLDER.findall(text) if name not in values})
    if missing:
        sys.exit(f"instance.json has no value for: {', '.join(missing)}")
    return PLACEHOLDER.sub(lambda match: json.dumps(str(values[match.group(1)]))[1:-1], text)


def main() -> None:
    if len(sys.argv) != 4 or sys.argv[1] not in ("export", "import"):
        sys.exit(__doc__)
    mode, source, target = sys.argv[1:]
    values = load_values()
    if mode == "export":
        raw = json.loads(Path(source).read_text())
        Path(target).write_text(export(raw[0] if isinstance(raw, list) else raw, values))
    else:
        Path(target).write_text(restore(Path(source).read_text(), values))


if __name__ == "__main__":
    main()
