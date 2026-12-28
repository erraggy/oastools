"""Record what the Python jsonschema package says of the schema pairs in a case file.

usage: outside-verdicts.py [--check] CASES VERDICTS

With --check nothing is written: it fails, printing the difference, when VERDICTS is
not what recording it again gives.

Each case holds an old and a new set of schemas by name. The schema judged is S, and
REF stands for the start of a reference to another. For every "verdict" case and
value, VERDICTS says whether the old S accepts the value and whether the new one does.
A "spec rule" case gets no verdict: OpenAPI gives a keyword there a meaning that JSON
Schema does not. VERDICTS also carries the SHA-256 digests of CASES, of this script and
of the verdicts themselves, as JSON without white space.
"""

import argparse
import difflib
import hashlib
import json
import sys
from pathlib import Path

JSONSCHEMA_VERSION = "4.26.0"
INSTALL = f"""install it with
  python3 -m venv ~/.venvs/outside
  ~/.venvs/outside/bin/python -m pip install jsonschema=={JSONSCHEMA_VERSION}
and run make again with OUTSIDE_PYTHON=$HOME/.venvs/outside/bin/python"""

try:
    from importlib.metadata import version

    from jsonschema import Draft4Validator, Draft202012Validator
except ImportError:
    sys.exit(f"{sys.executable} has no jsonschema package: {INSTALL}")

# The validator of each draft, and the keyword its schemas are defined under.
DRAFTS = {
    "draft4": (Draft4Validator, "definitions"),
    "2020-12": (Draft202012Validator, "$defs"),
}


# The keywords whose value is data, and those that hold schemas by name.
LITERAL = {"enum", "const", "default", "example", "examples"}
NAMED = {"properties", "patternProperties", "definitions", "$defs", "dependentSchemas"}


def place_refs(schema, prefix):
    """Return a schema with each $ref that begins REF/ pointing below prefix.

    Only a reference is rewritten: an enum member, a const or any other value
    that happens to hold a $ref is data and stays as written, and so does a
    property that happens to be named as a keyword is.
    """
    if isinstance(schema, list):
        return [place_refs(item, prefix) for item in schema]
    if not isinstance(schema, dict):
        return schema
    placed = {}
    for key, item in schema.items():
        if key in LITERAL:
            placed[key] = item
        elif key == "$ref" and isinstance(item, str) and item.startswith("REF/"):
            placed[key] = prefix + item[len("REF/"):]
        elif key in NAMED and isinstance(item, dict):
            placed[key] = {name: place_refs(named, prefix) for name, named in item.items()}
        else:
            placed[key] = place_refs(item, prefix)
    return placed


def validator_of(schemas, draft):
    """Return a validator of the schema S among schemas."""
    validator, keyword = DRAFTS[draft]
    prefix = f"#/{keyword}"
    placed = {name: place_refs(schema, prefix + "/") for name, schema in schemas.items()}
    for schema in placed.values():
        validator.check_schema(schema)
    return validator({"$ref": prefix + "/S", keyword: placed})


def record(cases_path):
    """Return the text of the verdict file for a case file."""
    if version("jsonschema") != JSONSCHEMA_VERSION:
        sys.exit(f"jsonschema is {version('jsonschema')}, not {JSONSCHEMA_VERSION}: {INSTALL}")
    raw = Path(cases_path).read_bytes()
    seen, verdicts = set(), {}
    for case in json.loads(raw)["cases"]:
        name, draft, kind = case["name"], case["draft"], case["kind"]
        if (draft, name) in seen:
            sys.exit(f"{cases_path}: two {draft} cases are named {name!r}")
        seen.add((draft, name))
        if kind == "spec rule":
            continue
        if kind != "verdict":
            sys.exit(f"{cases_path}: {name!r} is of the unknown kind {kind!r}")
        old, new = validator_of(case["old"], draft), validator_of(case["new"], draft)
        verdicts.setdefault(draft, {})[name] = [
            {"value": value, "old": old.is_valid(value), "new": new.is_valid(value)}
            for value in case["values"]
        ]
    recorded = {
        "cases_sha256": hashlib.sha256(raw).hexdigest(),
        "jsonschema": JSONSCHEMA_VERSION,
        "script_sha256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
        "verdicts": verdicts,
        "verdicts_sha256": hashlib.sha256(
            json.dumps(verdicts, sort_keys=True, separators=(",", ":")).encode()
        ).hexdigest(),
    }
    return json.dumps(recorded, indent=2, sort_keys=True) + "\n"


def main():
    parser = argparse.ArgumentParser(description="Record outside verdicts.")
    parser.add_argument("--check", action="store_true", help="compare, write nothing")
    parser.add_argument("cases", type=Path)
    parser.add_argument("verdicts", type=Path)
    args = parser.parse_args()
    text = record(args.cases)
    if not args.check:
        args.verdicts.write_bytes(text.encode())
        return
    committed = args.verdicts.read_bytes().decode()
    if committed != text:
        sys.stdout.writelines(
            difflib.unified_diff(
                committed.splitlines(True), text.splitlines(True), str(args.verdicts), "recorded again"
            )
        )
        sys.exit(f"{args.verdicts} differs: run make outside-record and review the change")


if __name__ == "__main__":
    main()
